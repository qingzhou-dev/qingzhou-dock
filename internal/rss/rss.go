package rss

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
)

const (
	defaultUserAgent  = "qingzhou-dock/1.0 (+https://github.com/qingzhou-dev/qingzhou-dock)"
	maxFeedBytes      = 16 * 1024 * 1024
	maxTorrentBytes   = 16 * 1024 * 1024
)

// Item represents a normalized entry parsed from an RSS 2.0 or Atom feed.
type Item struct {
	GUID       string
	Title      string
	TorrentURL string
	InfoHash   string
	Size       int64
	PubDate    string
}

type rssDocument struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title     string `xml:"title"`
	Link      string `xml:"link"`
	GUID      string `xml:"guid"`
	PubDate   string `xml:"pubDate"`
	InfoHash  string `xml:"infoHash"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length int64  `xml:"length,attr"`
		Type   string `xml:"type,attr"`
	} `xml:"enclosure"`
	Torrent struct {
		InfoHash string `xml:"infoHash"`
		Length   int64  `xml:"contentLength"`
	} `xml:"torrent"`
}

type atomDocument struct {
	XMLName xml.Name    `xml:"feed"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Updated string     `xml:"updated"`
	Links   []atomLink `xml:"link"`
}

type atomLink struct {
	Href   string `xml:"href,attr"`
	Rel    string `xml:"rel,attr"`
	Type   string `xml:"type,attr"`
	Length int64  `xml:"length,attr"`
}

// ParseFeed decodes RSS 2.0 or Atom XML bytes into normalized items.
func ParseFeed(data []byte) ([]Item, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("RSS 内容为空")
	}

	var rssDoc rssDocument
	if err := xml.Unmarshal(trimmed, &rssDoc); err == nil && len(rssDoc.Channel.Items) > 0 {
		out := make([]Item, 0, len(rssDoc.Channel.Items))
		for _, it := range rssDoc.Channel.Items {
			dlURL := strings.TrimSpace(it.Enclosure.URL)
			if dlURL == "" {
				dlURL = strings.TrimSpace(it.Link)
			}
			title := strings.TrimSpace(it.Title)
			guid := strings.TrimSpace(it.GUID)
			if guid == "" {
				guid = dlURL
			}
			if guid == "" {
				guid = title
			}
			if dlURL == "" && guid == "" {
				continue
			}
			hash := strings.ToLower(strings.TrimSpace(it.InfoHash))
			if hash == "" {
				hash = strings.ToLower(strings.TrimSpace(it.Torrent.InfoHash))
			}
			if hash == "" {
				hash = ExtractInfoHashFromMagnet(dlURL)
			}
			sz := it.Enclosure.Length
			if sz <= 0 {
				sz = it.Torrent.Length
			}
			out = append(out, Item{
				GUID:       guid,
				Title:      title,
				TorrentURL: dlURL,
				InfoHash:   hash,
				Size:       sz,
				PubDate:    strings.TrimSpace(it.PubDate),
			})
		}
		return out, nil
	}

	var atomDoc atomDocument
	if err := xml.Unmarshal(trimmed, &atomDoc); err == nil && strings.EqualFold(atomDoc.XMLName.Local, "feed") {
		out := make([]Item, 0, len(atomDoc.Entries))
		for _, ent := range atomDoc.Entries {
			var dlURL string
			var sz int64
			for _, lk := range ent.Links {
				href := strings.TrimSpace(lk.Href)
				if href == "" {
					continue
				}
				if strings.EqualFold(lk.Rel, "enclosure") || strings.Contains(strings.ToLower(lk.Type), "bittorrent") || strings.HasPrefix(strings.ToLower(href), "magnet:") {
					dlURL = href
					sz = lk.Length
					break
				}
				if dlURL == "" {
					dlURL = href
					sz = lk.Length
				}
			}
			title := strings.TrimSpace(ent.Title)
			guid := strings.TrimSpace(ent.ID)
			if guid == "" {
				guid = dlURL
			}
			if guid == "" {
				guid = title
			}
			if dlURL == "" && guid == "" {
				continue
			}
			out = append(out, Item{
				GUID:       guid,
				Title:      title,
				TorrentURL: dlURL,
				InfoHash:   ExtractInfoHashFromMagnet(dlURL),
				Size:       sz,
				PubDate:    strings.TrimSpace(ent.Updated),
			})
		}
		return out, nil
	}

	// Valid empty RSS feed (<rss><channel/></rss>) should not fail if it has a channel element.
	if bytes.Contains(bytes.ToLower(trimmed), []byte("<channel")) {
		return nil, nil
	}
	return nil, errors.New("无法解析 RSS/Atom XML 格式")
}

// FetchFeed downloads and parses an RSS or Atom feed URL.
func FetchFeed(ctx context.Context, rawURL, proxyURL, userAgent string) ([]Item, error) {
	body, err := fetchURLBytes(ctx, rawURL, proxyURL, userAgent, maxFeedBytes)
	if err != nil {
		return nil, fmt.Errorf("拉取 RSS 失败: %w", err)
	}
	return ParseFeed(body)
}

// FetchTorrent downloads a .torrent file and validates it via infohash extraction.
func FetchTorrent(ctx context.Context, rawURL, proxyURL, userAgent string) ([]byte, string, error) {
	body, err := fetchURLBytes(ctx, rawURL, proxyURL, userAgent, maxTorrentBytes)
	if err != nil {
		return nil, "", fmt.Errorf("下载种子文件失败: %w", err)
	}
	hash, err := ComputeTorrentInfoHash(body)
	if err != nil {
		return nil, "", fmt.Errorf("返回的不是有效种子文件（可能是 PT 登录页或限流提示）: %w", err)
	}
	return body, hash, nil
}

func fetchURLBytes(ctx context.Context, rawURL, proxyURL, userAgent string, maxBytes int64) ([]byte, error) {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("地址必须为有效的 http:// 或 https:// URL")
	}

	hc, err := scraper.BuildHTTPClient(proxyURL, 30*time.Second)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimmed, nil)
	if err != nil {
		return nil, err
	}
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, application/x-bittorrent, */*")

	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("响应体超过 %d MB 上限", maxBytes/(1024*1024))
	}
	return body, nil
}

// ExtractInfoHashFromMagnet parses a 40-char hex or 32-char base32 btih hash from a magnet URI.
func ExtractInfoHashFromMagnet(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(trimmed), "magnet:?") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	for _, xt := range u.Query()["xt"] {
		lower := strings.ToLower(strings.TrimSpace(xt))
		if !strings.HasPrefix(lower, "urn:btih:") {
			continue
		}
		val := strings.TrimPrefix(lower, "urn:btih:")
		if len(val) == 40 && isHex(val) {
			return val
		}
		if len(val) == 32 {
			if decoded, err := base32.StdEncoding.DecodeString(strings.ToUpper(val)); err == nil && len(decoded) == 20 {
				return hex.EncodeToString(decoded)
			}
		}
	}
	return ""
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// MatchKeywords checks include/exclude rules (comma/newline separated tokens or /regex/).
// Empty includeRaw matches all items unless rejected by excludeRaw.
func MatchKeywords(title, includeRaw, excludeRaw string) bool {
	if strings.TrimSpace(excludeRaw) != "" {
		for _, rule := range splitFilterRules(excludeRaw) {
			if matchesRule(title, rule) {
				return false
			}
		}
	}
	incRules := splitFilterRules(includeRaw)
	if len(incRules) == 0 {
		return true
	}
	for _, rule := range incRules {
		if matchesRule(title, rule) {
			return true
		}
	}
	return false
}

func splitFilterRules(raw string) []string {
	normalized := strings.ReplaceAll(raw, "，", "\n")
	normalized = strings.ReplaceAll(normalized, ",", "\n")
	var out []string
	for _, part := range strings.Split(normalized, "\n") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func matchesRule(title, rule string) bool {
	if len(rule) >= 2 && strings.HasPrefix(rule, "/") && strings.HasSuffix(rule, "/") {
		pat := "(?i)" + rule[1:len(rule)-1]
		if re, err := regexp.Compile(pat); err == nil {
			return re.MatchString(title)
		}
	}
	return strings.Contains(strings.ToLower(title), strings.ToLower(rule))
}

// ComputeTorrentInfoHash scans the top-level Bencode dict for the raw "info" slice
// and returns the lowercase 40-char infohash used by qBittorrent.
func ComputeTorrentInfoHash(data []byte) (string, error) {
	if len(data) < 4 || data[0] != 'd' {
		return "", errors.New("invalid bencode root")
	}
	pos := 1
	for pos < len(data) {
		if data[pos] == 'e' {
			break
		}
		key, nextPos, err := readBencodeBytes(data, pos)
		if err != nil {
			return "", err
		}
		valStart := nextPos
		valEnd, err := skipBencodeValue(data, valStart)
		if err != nil {
			return "", err
		}
		if string(key) == "info" {
			infoSlice := data[valStart:valEnd]
			if len(infoSlice) < 2 || infoSlice[0] != 'd' {
				return "", errors.New("invalid torrent info dictionary")
			}
			// Pure BitTorrent v2 torrents (meta version 2 without v1 pieces) hash with SHA-256 truncated to 20 bytes in qBittorrent.
			if bytes.Contains(infoSlice, []byte("12:meta version")) && !bytes.Contains(infoSlice, []byte("6:pieces")) {
				sum := sha256.Sum256(infoSlice)
				return hex.EncodeToString(sum[:20]), nil
			}
			sum := sha1.Sum(infoSlice)
			return hex.EncodeToString(sum[:]), nil
		}
		pos = valEnd
	}
	return "", errors.New("missing info dictionary")
}

func readBencodeBytes(data []byte, pos int) ([]byte, int, error) {
	colon := bytes.IndexByte(data[pos:], ':')
	if colon <= 0 {
		return nil, 0, errors.New("invalid bencode string length")
	}
	n, err := strconv.Atoi(string(data[pos : pos+colon]))
	if err != nil || n < 0 {
		return nil, 0, errors.New("invalid bencode string length value")
	}
	start := pos + colon + 1
	end := start + n
	if end > len(data) {
		return nil, 0, errors.New("bencode string out of bounds")
	}
	return data[start:end], end, nil
}

func skipBencodeValue(data []byte, pos int) (int, error) {
	return skipBencodeValueDepth(data, pos, 0)
}

func skipBencodeValueDepth(data []byte, pos, depth int) (int, error) {
	if depth > 64 {
		return 0, errors.New("bencode nesting too deep")
	}
	if pos >= len(data) {
		return 0, errors.New("unexpected end of bencode")
	}
	switch data[pos] {
	case 'i':
		end := bytes.IndexByte(data[pos+1:], 'e')
		if end < 1 {
			return 0, errors.New("unterminated bencode integer")
		}
		return pos + 1 + end + 1, nil
	case 'l':
		p := pos + 1
		for {
			if p >= len(data) {
				return 0, errors.New("unterminated bencode list")
			}
			if data[p] == 'e' {
				return p + 1, nil
			}
			var err error
			p, err = skipBencodeValueDepth(data, p, depth+1)
			if err != nil {
				return 0, err
			}
		}
	case 'd':
		p := pos + 1
		for {
			if p >= len(data) {
				return 0, errors.New("unterminated bencode dict")
			}
			if data[p] == 'e' {
				return p + 1, nil
			}
			_, nextPos, err := readBencodeBytes(data, p)
			if err != nil {
				return 0, err
			}
			p, err = skipBencodeValueDepth(data, nextPos, depth+1)
			if err != nil {
				return 0, err
			}
		}
	default:
		_, end, err := readBencodeBytes(data, pos)
		return end, err
	}
}
