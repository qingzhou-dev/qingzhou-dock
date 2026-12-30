package parser

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/itsrenoria/ptt-go"
	"github.com/nssteinbrenner/anitogo"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

var (
	tmdbTagRe     = regexp.MustCompile(`(?i)[\{\[]tmdb[-=](\d+)[\}\]]`)
	cnEpisodeRe   = regexp.MustCompile(`第\s*(\d{1,4})\s*[集话話]`)
	cnSeasonRe    = regexp.MustCompile(`第\s*(\d{1,3})\s*季`)
	seasonDirRe       = regexp.MustCompile(`(?i)^(?:season|series|s)[\s._-]*(\d{1,3})$|^specials$`)
	pureEpTitleRe     = regexp.MustCompile(`(?i)^(?:s\d+e\d+|ep?\d+|\d{1,4})$`)
	hanRe             = regexp.MustCompile(`\p{Han}`)
	leadingCJKTitleRe = regexp.MustCompile(`^(\p{Han}[\p{Han}\d·：:！!？?、，,]*)[._\s-]+(.+)$`)

	cjkNoisePrefixes = map[string]bool{
		"国语": true, "粤语": true, "台配": true, "双语": true, "多语": true,
		"国粤": true, "国粤双语": true, "中字": true, "中文字幕": true, "简中": true,
		"繁中": true, "简繁": true, "简繁中字": true, "双语字幕": true, "特效字幕": true,
		"内嵌": true, "内封": true, "外挂": true, "无删减": true, "未删减": true,
		"未分级": true, "加长版": true, "导演剪辑版": true, "重制版": true, "修复版": true,
		"收藏版": true, "高码": true, "高码率": true, "纯享版": true, "抢先版": true,
		"测试": true, "预告": true, "花絮": true, "合集": true, "全集": true,
		"完结": true, "更新": true, "首发": true, "压制": true, "原创": true,
	}

	fc2CodeRe      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])fc2[-_\s]*(?:ppv[-_\s]*)?(\d{5,8})(?:$|[^a-z0-9])`)
	heyzoCodeRe    = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])heyzo[-_\s]*(\d{4})(?:$|[^a-z0-9])`)
	tokyoHotCodeRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])tokyo[-_\s]*hot[-_\s]*([nk]\d{4})(?:$|[^a-z0-9])`)
	datedCodeRe    = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(carib|caribbeancom|1pon|1pondo|pacopacomama|muramura)[-_\s]*(\d{6})[-_](\d{3})(?:$|[^a-z0-9])`)
	stdCodeRe      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([a-z]{2,6})[-_](\d{3,5})(?:[-_ ]?(?:c|ch|uc|u|hd|fhd|uhd|4k))?(?:$|[^a-z0-9])`)

	nonCatalogPrefixes = map[string]bool{
		"web": true, "dvd": true, "iso": true, "cd": true, "ep": true,
		"pt": true, "part": true, "disc": true, "disk": true, "vol": true,
		"track": true, "clip": true, "vid": true, "img": true, "mov": true,
		"cam": true, "hd": true, "uhd": true, "fhd": true, "sdr": true,
		"hdr": true, "avc": true, "hevc": true, "aac": true, "dts": true,
		"ac": true, "mp": true, "fps": true, "sub": true, "dub": true,
		"raw": true, "season": true, "series": true, "ver": true, "rev": true,
	}
)

// ParsedMedia holds normalized title, release year, season/episode numbers, and optional explicit TMDB ID.
type ParsedMedia struct {
	Title      string
	AltTitle   string
	Code       string
	Year       int
	Season     int
	HasSeason  bool
	Episode    int
	TMDBID     *int64
	Edition    string
	Resolution string
}

// IsEpisodic reports whether the parsed media contains explicit season or episode markers.
func (p ParsedMedia) IsEpisodic() bool {
	return p.HasSeason || p.Episode > 0
}

// Parse extracts structured identification clues from a relative media path.
func Parse(mediaType model.MediaType, relPath string) ParsedMedia {
	normPath := strings.ReplaceAll(relPath, "\\", "/")
	var res ParsedMedia

	if m := tmdbTagRe.FindStringSubmatch(normPath); len(m) == 2 {
		if id, err := strconv.ParseInt(m[1], 10, 64); err == nil && id > 0 {
			res.TMDBID = &id
		}
	}

	baseName := path.Base(normPath)
	ext := path.Ext(baseName)
	stem := strings.TrimSuffix(baseName, ext)
	if stem == "" {
		stem = baseName
	}

	cleanedFile := preprocessName(stem)
	dirHint, seasonFromDir := extractDirContext(normPath)

	switch mediaType {
	case model.MediaTypeAnime:
		res = mergeAnime(&res, cleanedFile, dirHint, seasonFromDir)
	default:
		res = mergePTT(&res, cleanedFile, dirHint, seasonFromDir, mediaType)
	}

	// Preserve adult / JAV catalog codes (e.g. FC2-PPV-1234567, JUQ-2023, ABP-123-C) that ptt-go may strip or misread as years/resolutions.
	if (mediaType == model.MediaTypeMovie || (mediaType == model.MediaTypeMixed && !res.IsEpisodic())) && res.TMDBID == nil {
		code := ExtractAdultCode(stem)
		if code == "" && dirHint != "" {
			code = ExtractAdultCode(dirHint)
		}
		if code != "" {
			res.Code = code
			res.Title = code
			res.Year = 0
		}
	}

	if res.Season == 0 && seasonFromDir >= 0 {
		res.Season = seasonFromDir
		res.HasSeason = true
	}
	if (mediaType == model.MediaTypeTV || mediaType == model.MediaTypeAnime || mediaType == model.MediaTypeMixed) && res.Episode > 0 && !res.HasSeason {
		res.Season = 1
		res.HasSeason = true
	}

	res.Title = strings.TrimSpace(res.Title)
	res.AltTitle = strings.TrimSpace(res.AltTitle)
	if res.AltTitle == res.Title {
		res.AltTitle = ""
	}
	return res
}

func parsePTTWithCJK(fileName string) (title, altTitle string, info *ptt.TorrentInfo) {
	info = ptt.Parse(fileName)
	title = cleanTitle(info.Title)

	// ptt-go strips leading CJK titles in bilingual release names such as
	// "走马上任.Let's.Go.2026.S01E01..." (treating them as a zh language tag) and
	// drops "流浪地球" from "流浪地球2.The.Wandering.Earth.II...". Recover the
	// leading CJK title as primary and keep the parsed Latin title as fallback.
	if !hanRe.MatchString(title) {
		if m := leadingCJKTitleRe.FindStringSubmatch(strings.TrimSpace(fileName)); len(m) == 3 {
			cjk := cleanTitle(m[1])
			if cjk != "" && !cjkNoisePrefixes[cjk] {
				rest := strings.TrimSpace(m[2])
				restInfo := ptt.Parse(rest)
				restTitle := cleanTitle(restInfo.Title)
				if restTitle != "" && !pureEpTitleRe.MatchString(restTitle) {
					altTitle = restTitle
				} else if title != "" && !pureEpTitleRe.MatchString(title) {
					altTitle = title
				}
				title = cjk
				if info.Year == 0 && restInfo.Year > 0 {
					info.Year = restInfo.Year
				}
				if len(info.Seasons) == 0 && len(restInfo.Seasons) > 0 {
					info.Seasons = restInfo.Seasons
				}
				if len(info.Episodes) == 0 && len(restInfo.Episodes) > 0 {
					info.Episodes = restInfo.Episodes
				}
				if info.Edition == "" && restInfo.Edition != "" {
					info.Edition = restInfo.Edition
				}
				if info.Resolution == "" && restInfo.Resolution != "" {
					info.Resolution = restInfo.Resolution
				}
			}
		}
	}
	return title, altTitle, info
}

func mergePTT(base *ParsedMedia, fileName, dirHint string, seasonFromDir int, mediaType model.MediaType) ParsedMedia {
	out := *base
	title, altTitle, info := parsePTTWithCJK(fileName)
	out.Title = title
	out.AltTitle = altTitle
	out.Year = info.Year
	out.Edition = info.Edition
	out.Resolution = info.Resolution

	if len(info.Seasons) > 0 {
		out.Season = info.Seasons[0]
		out.HasSeason = true
	}
	if len(info.Episodes) > 0 {
		out.Episode = info.Episodes[0]
	}

	// If file name is just "S01E02" or "E03", pull title & year from parent series directory.
	if (out.Title == "" || pureEpTitleRe.MatchString(out.Title)) && dirHint != "" {
		dirTitle, dirAlt, dirInfo := parsePTTWithCJK(preprocessName(dirHint))
		if dirTitle != "" {
			out.Title = dirTitle
			out.AltTitle = dirAlt
		}
		if out.Year == 0 && dirInfo.Year > 0 {
			out.Year = dirInfo.Year
		}
	} else if dirHint != "" && out.Title != "" && !hanRe.MatchString(out.Title) {
		// When the file only has the English title (e.g. "这个杀手不太冷.Leon.1994.../Leon.1994.mkv")
		// while its parent folder carries the matching bilingual CJK title, prefer the CJK title
		// and retain the English title as fallback.
		dirTitle, dirAlt, dirInfo := parsePTTWithCJK(preprocessName(dirHint))
		if hanRe.MatchString(dirTitle) && dirAlt != "" {
			sameYear := out.Year == 0 || dirInfo.Year == 0 || out.Year == dirInfo.Year
			altLower := strings.ToLower(dirAlt)
			outLower := strings.ToLower(out.Title)
			if strings.EqualFold(dirAlt, out.Title) || (sameYear && out.Year > 0 && dirInfo.Year > 0 && (strings.Contains(altLower, outLower) || strings.Contains(outLower, altLower))) {
				out.AltTitle = out.Title
				out.Title = dirTitle
				if out.Year == 0 && dirInfo.Year > 0 {
					out.Year = dirInfo.Year
				}
			}
		}
	}

	// For movies in a named folder (e.g. "Inception (2010)/movie.mkv"), fallback to folder name if title looks generic.
	if (mediaType == model.MediaTypeMovie || (mediaType == model.MediaTypeMixed && !out.IsEpisodic())) && dirHint != "" && (out.Title == "" || strings.EqualFold(out.Title, "movie") || strings.EqualFold(out.Title, "bdmv")) {
		dirTitle, dirAlt, dirInfo := parsePTTWithCJK(preprocessName(dirHint))
		if dirTitle != "" {
			out.Title = dirTitle
			out.AltTitle = dirAlt
			if out.Year == 0 {
				out.Year = dirInfo.Year
			}
		}
	}

	if seasonFromDir >= 0 && !out.HasSeason {
		out.Season = seasonFromDir
		out.HasSeason = true
	}
	return out
}

func mergeAnime(base *ParsedMedia, fileName, dirHint string, seasonFromDir int) ParsedMedia {
	out := *base
	el := anitogo.Parse(fileName, anitogo.DefaultOptions)
	out.Title = cleanTitle(el.AnimeTitle)
	if el.AnimeYear != "" {
		if y, err := strconv.Atoi(el.AnimeYear); err == nil {
			out.Year = y
		}
	}
	if len(el.AnimeSeason) > 0 {
		if s, err := strconv.Atoi(el.AnimeSeason[0]); err == nil {
			out.Season = s
			out.HasSeason = true
		}
	}
	if len(el.EpisodeNumber) > 0 {
		if ep, err := strconv.Atoi(el.EpisodeNumber[0]); err == nil {
			out.Episode = ep
		}
	}
	out.Resolution = el.VideoResolution

	// Supplement with ptt-go when standard SxxExx notation is used in anime releases.
	pttInfo := ptt.Parse(fileName)
	if len(pttInfo.Seasons) > 0 && !out.HasSeason {
		out.Season = pttInfo.Seasons[0]
		out.HasSeason = true
	}
	if len(pttInfo.Episodes) > 0 && out.Episode == 0 {
		out.Episode = pttInfo.Episodes[0]
	}
	if out.Title == "" {
		out.Title = cleanTitle(pttInfo.Title)
	}
	if out.Year == 0 && pttInfo.Year > 0 {
		out.Year = pttInfo.Year
	}

	if (out.Title == "" || pureEpTitleRe.MatchString(out.Title)) && dirHint != "" {
		dirEl := anitogo.Parse(preprocessName(dirHint), anitogo.DefaultOptions)
		if t := cleanTitle(dirEl.AnimeTitle); t != "" {
			out.Title = t
		} else {
			dirPtt := ptt.Parse(preprocessName(dirHint))
			out.Title = cleanTitle(dirPtt.Title)
			if out.Year == 0 {
				out.Year = dirPtt.Year
			}
		}
		if out.Year == 0 && dirEl.AnimeYear != "" {
			if y, err := strconv.Atoi(dirEl.AnimeYear); err == nil {
				out.Year = y
			}
		}
	}

	if seasonFromDir >= 0 && !out.HasSeason {
		out.Season = seasonFromDir
		out.HasSeason = true
	}
	return out
}

func preprocessName(raw string) string {
	s := tmdbTagRe.ReplaceAllString(raw, " ")
	s = cnSeasonRe.ReplaceAllString(s, " S$1 ")
	s = cnEpisodeRe.ReplaceAllString(s, " EP$1 ")
	return strings.TrimSpace(s)
}

func cleanTitle(t string) string {
	t = tmdbTagRe.ReplaceAllString(t, "")
	t = strings.TrimSpace(strings.Trim(t, "._- "))
	return t
}

func extractDirContext(normPath string) (seriesOrMovieDir string, seasonNum int) {
	seasonNum = -1
	dir := path.Dir(normPath)
	if dir == "." || dir == "/" || dir == "" {
		return "", -1
	}
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	if len(parts) == 0 {
		return "", -1
	}

	last := parts[len(parts)-1]
	if m := seasonDirRe.FindStringSubmatch(last); m != nil {
		if strings.EqualFold(last, "specials") {
			seasonNum = 0
		} else if len(m) >= 2 && m[1] != "" {
			if s, err := strconv.Atoi(m[1]); err == nil {
				seasonNum = s
			}
		}
		if len(parts) >= 2 {
			return parts[len(parts)-2], seasonNum
		}
		return "", seasonNum
	}
	if m := cnSeasonRe.FindStringSubmatch(last); len(m) == 2 {
		if s, err := strconv.Atoi(m[1]); err == nil {
			seasonNum = s
		}
		if len(parts) >= 2 {
			return parts[len(parts)-2], seasonNum
		}
		return "", seasonNum
	}

	return last, -1
}

// ExtractAdultCode extracts normalized JAV / catalog codes (e.g. "ABP-123", "FC2-PPV-1234567") from a filename or folder name.
func ExtractAdultCode(raw string) string {
	s := tmdbTagRe.ReplaceAllString(raw, " ")
	if m := fc2CodeRe.FindStringSubmatch(s); len(m) == 2 {
		return "FC2-PPV-" + m[1]
	}
	if m := heyzoCodeRe.FindStringSubmatch(s); len(m) == 2 {
		return "HEYZO-" + m[1]
	}
	if m := tokyoHotCodeRe.FindStringSubmatch(s); len(m) == 2 {
		return "TOKYO-HOT-" + strings.ToUpper(m[1])
	}
	if m := datedCodeRe.FindStringSubmatch(s); len(m) == 4 {
		return strings.ToUpper(m[1]) + "-" + m[2] + "-" + m[3]
	}
	for _, m := range stdCodeRe.FindAllStringSubmatch(s, -1) {
		if len(m) != 3 {
			continue
		}
		prefix := strings.ToLower(m[1])
		if nonCatalogPrefixes[prefix] {
			continue
		}
		return strings.ToUpper(prefix) + "-" + m[2]
	}
	return ""
}
