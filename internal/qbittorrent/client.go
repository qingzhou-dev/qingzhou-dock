package qbittorrent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config holds qBittorrent WebUI connection credentials.
// Provide APIKey (qBittorrent v5.2+) for stateless Bearer authentication,
// or Username/Password for traditional cookie login (v4.x - v5.1).
type Config struct {
	Enabled  bool
	BaseURL  string
	APIKey   string
	Username string
	Password string
}

// Torrent mirrors the subset of fields returned by /api/v2/torrents/info.
type Torrent struct {
	Hash         string  `json:"hash"`
	Name         string  `json:"name"`
	Size         int64   `json:"size"`
	Progress     float64 `json:"progress"`
	DlSpeed      int64   `json:"dlspeed"`
	UpSpeed      int64   `json:"upspeed"`
	ETA          int64   `json:"eta"`
	State        string  `json:"state"`
	Category     string  `json:"category"`
	Tags         string  `json:"tags"`
	SavePath     string  `json:"save_path"`
	ContentPath  string  `json:"content_path"`
	AmountLeft   int64   `json:"amount_left"`
	AddedOn      int64   `json:"added_on"`
	CompletionOn int64   `json:"completion_on"`
}

// AddOptions configures category, save path, tags, and initial state for new torrents.
type AddOptions struct {
	Category string
	SavePath string
	Tags     string
	Paused   bool
}

// Client interacts with qBittorrent WebUI API v2 (compatible with v4.x and v5.x).
type Client struct {
	mu       sync.RWMutex
	loginMu  sync.Mutex
	cfg      Config
	httpCli  *http.Client
	loggedIn bool
}

// NewClient constructs a qBittorrent WebUI API v2 client.
func NewClient(cfg Config) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	c := &Client{
		httpCli: &http.Client{
			Timeout: 20 * time.Second,
			Jar:     jar,
		},
	}
	if err := c.UpdateConfig(cfg); err != nil {
		return nil, err
	}
	return c, nil
}

// UpdateConfig validates and replaces connection settings cleanly, resetting session cookies if endpoints changed.
func (c *Client) UpdateConfig(cfg Config) error {
	trimmedURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if trimmedURL != "" {
		u, err := url.Parse(trimmedURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("qBittorrent 地址必须为有效的 http:// 或 https:// URL")
		}
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.cfg = Config{
		Enabled:  cfg.Enabled,
		BaseURL:  trimmedURL,
		APIKey:   strings.TrimSpace(cfg.APIKey),
		Username: strings.TrimSpace(cfg.Username),
		Password: cfg.Password,
	}
	c.httpCli.Jar = jar
	c.loggedIn = false
	c.mu.Unlock()
	return nil
}

// Configured reports whether qBittorrent integration is enabled and has a non-empty BaseURL.
func (c *Client) Configured() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg.Enabled && c.cfg.BaseURL != ""
}

// IsTorrentCompleted reports whether qBittorrent has finished downloading and moving the torrent.
func IsTorrentCompleted(t Torrent) bool {
	if !isCompletedState(t.State) {
		return false
	}
	if t.Progress >= 0.9999 {
		return true
	}
	if t.Size > 0 && t.AmountLeft == 0 {
		return true
	}
	return t.CompletionOn > 0
}

func isCompletedState(state string) bool {
	switch strings.TrimSpace(state) {
	case "uploading", "stalledUP", "queuedUP", "pausedUP", "stoppedUP", "forcedUP", "checkingUP":
		return true
	default:
		return false
	}
}

func (c *Client) snapshot() (Config, *http.Client, error) {
	c.mu.RLock()
	cfg := c.cfg
	cli := c.httpCli
	c.mu.RUnlock()
	if !cfg.Enabled || cfg.BaseURL == "" {
		return Config{}, nil, errors.New("未启用或未配置 qBittorrent WebUI 地址")
	}
	return cfg, cli, nil
}

func (c *Client) ensureLoggedIn(ctx context.Context, force bool) error {
	cfg, cli, err := c.snapshot()
	if err != nil {
		return err
	}
	if cfg.Username == "" && cfg.Password == "" {
		return nil
	}

	c.loginMu.Lock()
	defer c.loginMu.Unlock()

	c.mu.RLock()
	already := c.loggedIn
	c.mu.RUnlock()
	if already && !force {
		return nil
	}

	form := url.Values{}
	form.Set("username", cfg.Username)
	form.Set("password", cfg.Password)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", cfg.BaseURL)

	resp, err := cli.Do(req)
	if err != nil {
		return fmt.Errorf("连接 qBittorrent 失败: %w", err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	bodyText := strings.TrimSpace(string(bodyBytes))
	if resp.StatusCode == http.StatusForbidden {
		return errors.New("qBittorrent 拒绝登录（IP 已被锁定或凭据错误）")
	}
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(bodyText, "Ok.") {
		return fmt.Errorf("qBittorrent 登录失败 (HTTP %d): %s", resp.StatusCode, bodyText)
	}

	c.mu.Lock()
	c.loggedIn = true
	c.mu.Unlock()
	return nil
}

func (c *Client) doAuthenticated(ctx context.Context, makeReq func(baseURL string) (*http.Request, error)) (*http.Response, error) {
	cfg, cli, err := c.snapshot()
	if err != nil {
		return nil, err
	}

	if cfg.APIKey != "" {
		req, err := makeReq(cfg.BaseURL)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		req.Header.Set("Referer", cfg.BaseURL)
		resp, err := cli.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			_ = resp.Body.Close()
			return nil, errors.New("qBittorrent API Key 无效或已失效，请检查 WebUI 设置中生成的密钥")
		}
		return resp, nil
	}

	if err := c.ensureLoggedIn(ctx, false); err != nil {
		return nil, err
	}

	req, err := makeReq(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", cfg.BaseURL)
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	_ = resp.Body.Close()

	// Session cookie expired or server restarted: force fresh login once.
	if err := c.ensureLoggedIn(ctx, true); err != nil {
		return nil, err
	}
	retryReq, err := makeReq(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	retryReq.Header.Set("Referer", cfg.BaseURL)
	return cli.Do(retryReq)
}

// TestConnection verifies WebUI auth, returns qBittorrent version and configured category names.
func (c *Client) TestConnection(ctx context.Context) (string, []string, error) {
	resp, err := c.doAuthenticated(ctx, func(base string) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2/app/version", nil)
	})
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("qBittorrent 响应异常 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	version := strings.TrimSpace(string(body))
	cats, _ := c.ListCategories(ctx)
	return version, cats, nil
}

// ListCategories returns sorted category names defined in qBittorrent.
func (c *Client) ListCategories(ctx context.Context) ([]string, error) {
	resp, err := c.doAuthenticated(ctx, func(base string) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v2/torrents/categories", nil)
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取 qBittorrent 分类失败 (HTTP %d)", resp.StatusCode)
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw))
	for name := range raw {
		if strings.TrimSpace(name) != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ListTorrents lists active/existing torrents, optionally filtered by category or specific hashes.
func (c *Client) ListTorrents(ctx context.Context, category string, hashes ...string) ([]Torrent, error) {
	q := url.Values{}
	if strings.TrimSpace(category) != "" {
		q.Set("category", strings.TrimSpace(category))
	}
	if len(hashes) > 0 {
		clean := make([]string, 0, len(hashes))
		for _, h := range hashes {
			h = strings.ToLower(strings.TrimSpace(h))
			if h != "" {
				clean = append(clean, h)
			}
		}
		if len(clean) > 0 {
			q.Set("hashes", strings.Join(clean, "|"))
		}
	}

	resp, err := c.doAuthenticated(ctx, func(base string) (*http.Request, error) {
		u := base + "/api/v2/torrents/info"
		if enc := q.Encode(); enc != "" {
			u += "?" + enc
		}
		return http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("查询 qBittorrent 种子失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var list []Torrent
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Hash = strings.ToLower(strings.TrimSpace(list[i].Hash))
	}
	return list, nil
}

// AddTorrentBytes uploads a .torrent file buffer to qBittorrent.
func (c *Client) AddTorrentBytes(ctx context.Context, filename string, data []byte, opts AddOptions) error {
	if len(data) == 0 {
		return errors.New("种子文件为空")
	}
	if strings.TrimSpace(filename) == "" {
		filename = "download.torrent"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("torrents", filename)
	if err != nil {
		return err
	}
	if _, err := fw.Write(data); err != nil {
		return err
	}
	writeAddOptionFields(mw, opts)
	if err := mw.Close(); err != nil {
		return err
	}

	payload := buf.Bytes()
	ct := mw.FormDataContentType()
	return c.postTorrentAdd(ctx, ct, payload)
}

// AddTorrentURL pushes a magnet link or HTTP(S) torrent URL directly to qBittorrent.
func (c *Client) AddTorrentURL(ctx context.Context, rawURL string, opts AddOptions) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("下载链接不能为空")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("urls", trimmed)
	writeAddOptionFields(mw, opts)
	if err := mw.Close(); err != nil {
		return err
	}
	return c.postTorrentAdd(ctx, mw.FormDataContentType(), buf.Bytes())
}

func writeAddOptionFields(mw *multipart.Writer, opts AddOptions) {
	if cat := strings.TrimSpace(opts.Category); cat != "" {
		_ = mw.WriteField("category", cat)
	}
	if sp := strings.TrimSpace(opts.SavePath); sp != "" {
		// Explicitly disable AutoTMM so qBittorrent honors savepath instead of overriding it
		// with the category's or global default path when AutoTMM is enabled by default.
		_ = mw.WriteField("autoTMM", "false")
		_ = mw.WriteField("savepath", sp)
	}
	if tags := strings.TrimSpace(opts.Tags); tags != "" {
		_ = mw.WriteField("tags", tags)
	}
	if opts.Paused {
		// Pass both v4 (`paused`) and v5 (`stopped`) flags so either version honors initial pause state.
		_ = mw.WriteField("paused", "true")
		_ = mw.WriteField("stopped", "true")
	}
}

func (c *Client) postTorrentAdd(ctx context.Context, contentType string, body []byte) error {
	resp, err := c.doAuthenticated(ctx, func(base string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v2/torrents/add", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", contentType)
		return req, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(respBody))
	if resp.StatusCode != http.StatusOK || strings.EqualFold(msg, "Fails.") {
		return fmt.Errorf("qBittorrent 添加任务失败 (HTTP %d): %s", resp.StatusCode, msg)
	}
	return nil
}

// PauseTorrents stops/pauses torrents (tries qB v5 /stop, falls back to v4 /pause).
func (c *Client) PauseTorrents(ctx context.Context, hashes ...string) error {
	return c.postHashActionWithFallback(ctx, "/api/v2/torrents/stop", "/api/v2/torrents/pause", nil, hashes...)
}

// ResumeTorrents starts/resumes torrents (tries qB v5 /start, falls back to v4 /resume).
func (c *Client) ResumeTorrents(ctx context.Context, hashes ...string) error {
	return c.postHashActionWithFallback(ctx, "/api/v2/torrents/start", "/api/v2/torrents/resume", nil, hashes...)
}

// DeleteTorrents removes torrents from qBittorrent (optionally deleting downloaded files).
func (c *Client) DeleteTorrents(ctx context.Context, deleteFiles bool, hashes ...string) error {
	extra := url.Values{}
	if deleteFiles {
		extra.Set("deleteFiles", "true")
	} else {
		extra.Set("deleteFiles", "false")
	}
	return c.postHashActionWithFallback(ctx, "/api/v2/torrents/delete", "", extra, hashes...)
}

func (c *Client) postHashActionWithFallback(ctx context.Context, primaryPath, fallbackPath string, extra url.Values, hashes ...string) error {
	var clean []string
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			clean = append(clean, h)
		}
	}
	if len(clean) == 0 {
		return errors.New("缺少种子 Hash")
	}
	form := url.Values{}
	for k, vals := range extra {
		for _, v := range vals {
			form.Add(k, v)
		}
	}
	form.Set("hashes", strings.Join(clean, "|"))
	encoded := form.Encode()

	send := func(endpoint string) (int, string, error) {
		resp, err := c.doAuthenticated(ctx, func(base string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+endpoint, strings.NewReader(encoded))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return req, nil
		})
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, strings.TrimSpace(string(b)), nil
	}

	code, msg, err := send(primaryPath)
	if err != nil {
		return err
	}
	if code == http.StatusNotFound && fallbackPath != "" {
		code, msg, err = send(fallbackPath)
		if err != nil {
			return err
		}
	}
	if code != http.StatusOK {
		return fmt.Errorf("qBittorrent 操作失败 (HTTP %d): %s", code, msg)
	}
	return nil
}
