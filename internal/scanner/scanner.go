package scanner

import (
	"context"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/qingzhou-dev/qingzhou-dock/internal/fingerprint"
	"github.com/qingzhou-dev/qingzhou-dock/internal/isoimg"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/storage"
)

var videoExtensions = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true,
	".ts": true, ".m2ts": true, ".mov": true, ".wmv": true,
	".flv": true, ".webm": true, ".mpg": true, ".mpeg": true,
	".rmvb": true, ".vob": true, ".iso": true,
}

var subtitleExtensions = map[string]bool{
	".srt": true, ".ass": true, ".ssa": true, ".vtt": true,
	".sub": true, ".idx": true, ".sup": true,
}

var (
	sampleRe  = regexp.MustCompile(`(?i)(^|[\s._\-\[\(])sample($|[\s._\-\]\)])`)
	trailerRe = regexp.MustCompile(`(?i)(^|[\s._\-\[\(])(trailer|teaser|promo|pv\d*)($|[\s._\-\]\)])`)
	extraRe   = regexp.MustCompile(`(?i)(^|[\s._\-\[\(])(extra|extras|featurette|making[\s._-]?of|behind[\s._-]?the[\s._-]?scenes|deleted[\s._-]?scenes?|interview|bonus|menu|ncop\d*|nced\d*)($|[\s._\-\]\)])`)
)

// ExternalSubtitle represents an external subtitle discovered alongside a video source.
type ExternalSubtitle struct {
	RelPath   string
	Codec     string
	Language  string
	Title     string
	IsDefault bool
}

// DiscoveredSource represents a physical media unit discovered during scanning.
type DiscoveredSource struct {
	DirRel            string
	RelPath           string
	Name              string
	SourceType        model.SourceType
	SourceRole        model.SourceRole
	FileSize          int64
	MtimeUnix         int64
	Fingerprint       string
	BDMVFiles         []model.BDMVFile
	ExternalSubtitles []ExternalSubtitle
}

// IsVideoFile reports whether filename has a recognized video or ISO extension.
func IsVideoFile(name string) bool {
	return videoExtensions[strings.ToLower(path.Ext(name))]
}

// IsSubtitleFile reports whether filename has a recognized subtitle extension.
func IsSubtitleFile(name string) bool {
	return subtitleExtensions[strings.ToLower(path.Ext(name))]
}

// Scan traverses rootPaths on driver, recognizing BDMV folders, ISO images,
// normal video files (with role classification), and external subtitles.
func Scan(ctx context.Context, drv storage.Driver, rootPaths []string) ([]DiscoveredSource, error) {
	if len(rootPaths) == 0 {
		rootPaths = []string{""}
	}

	var rawVideos []DiscoveredSource
	subtitlesByDir := make(map[string][]storage.FileInfo)
	seenPaths := make(map[string]bool)

	for _, root := range rootPaths {
		err := drv.Walk(ctx, root, func(info storage.FileInfo, walkErr error) error {
			if walkErr != nil {
				return nil // continue past unreadable entries
			}
			if !info.IsDir {
				if IsSubtitleFile(info.Name) {
					dirRel := path.Dir(info.RelPath)
					if dirRel == "." {
						dirRel = ""
					}
					subtitlesByDir[dirRel] = append(subtitlesByDir[dirRel], info)
					return nil
				}
				if !IsVideoFile(info.Name) || seenPaths[info.RelPath] {
					return nil
				}
				seenPaths[info.RelPath] = true

				ext := strings.ToLower(path.Ext(info.Name))
				srcType := model.SourceFile
				var discFiles []model.BDMVFile
				if ext == ".iso" {
					srcType = model.SourceISO
					discFiles = discoverISOFiles(ctx, drv, info.RelPath, info.Size)
				}
				fp := computeFileFingerprint(ctx, drv, info)
				dirRel := path.Dir(info.RelPath)
				if dirRel == "." {
					dirRel = ""
				}
				rawVideos = append(rawVideos, DiscoveredSource{
					DirRel:      dirRel,
					RelPath:     info.RelPath,
					Name:        info.Name,
					SourceType:  srcType,
					SourceRole:  classifyRole(strings.TrimSuffix(info.Name, path.Ext(info.Name))),
					FileSize:    info.Size,
					MtimeUnix:   info.ModTime.Unix(),
					Fingerprint: fp,
					BDMVFiles:   discFiles,
				})
				return nil
			}

			// Directory: check if this directory contains a Blu-ray BDMV folder.
			isBDMV, bdmvFiles, totalSize, err := detectBDMVDir(ctx, drv, info.RelPath)
			if err == nil && isBDMV {
				if !seenPaths[info.RelPath] {
					seenPaths[info.RelPath] = true
					parentDir := path.Dir(info.RelPath)
					if parentDir == "." {
						parentDir = ""
					}
					rawVideos = append(rawVideos, DiscoveredSource{
						DirRel:      parentDir,
						RelPath:     info.RelPath,
						Name:        info.Name,
						SourceType:  model.SourceBDMV,
						SourceRole:  model.RoleMain,
						FileSize:    totalSize,
						MtimeUnix:   info.ModTime.Unix(),
						Fingerprint: fingerprint.ComputeBDMV(bdmvFiles),
						BDMVFiles:   bdmvFiles,
					})
				}
				return storage.ErrSkipDir
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// Ensure every directory has at least one primary source if there is no explicit "main"
	// (e.g. a user literally has a movie named "Sample.mkv" alone in a folder).
	hasMainByDir := make(map[string]bool)
	for _, s := range rawVideos {
		if s.SourceRole == model.RoleMain {
			hasMainByDir[s.DirRel] = true
		}
	}
	for i := range rawVideos {
		if !hasMainByDir[rawVideos[i].DirRel] {
			rawVideos[i].SourceRole = model.RoleMain
		}
	}

	mainCountByDir := make(map[string]int)
	stemsByDir := make(map[string][]string)
	for _, s := range rawVideos {
		if s.SourceRole == model.RoleMain {
			mainCountByDir[s.DirRel]++
		}
		stemsByDir[s.DirRel] = append(stemsByDir[s.DirRel], sourceStem(&s))
	}

	// Associate external subtitles to matching video sources in the same dir or Subs/ subdirectory.
	for i := range rawVideos {
		rawVideos[i].ExternalSubtitles = matchSubtitles(
			&rawVideos[i],
			subtitlesByDir,
			mainCountByDir[rawVideos[i].DirRel],
			stemsByDir[rawVideos[i].DirRel],
		)
	}

	sort.Slice(rawVideos, func(i, j int) bool {
		return rawVideos[i].RelPath < rawVideos[j].RelPath
	})
	return rawVideos, nil
}

func detectBDMVDir(ctx context.Context, drv storage.Driver, dirRel string) (bool, []model.BDMVFile, int64, error) {
	entries, err := drv.ListDir(ctx, dirRel)
	if err != nil {
		return false, nil, 0, err
	}
	hasBDMVChild := false
	for _, e := range entries {
		if e.IsDir && strings.EqualFold(e.Name, "BDMV") {
			hasBDMVChild = true
			break
		}
	}
	if !hasBDMVChild {
		return false, nil, 0, nil
	}

	bdmvRel := "BDMV"
	if dirRel != "" {
		bdmvRel = dirRel + "/BDMV"
	}

	var files []model.BDMVFile
	var totalSize int64
	hasIndexOrStream := false

	_ = drv.Walk(ctx, bdmvRel, func(info storage.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir {
			if strings.EqualFold(info.Name, "STREAM") {
				hasIndexOrStream = true
			}
			return nil
		}
		if strings.EqualFold(info.Name, "index.bdmv") {
			hasIndexOrStream = true
		}
		relInsideParent := strings.TrimPrefix(info.RelPath, dirRel+"/")
		if dirRel == "" {
			relInsideParent = info.RelPath
		}
		files = append(files, model.BDMVFile{
			RelPath: relInsideParent,
			Size:    info.Size,
		})
		totalSize += info.Size
		return nil
	})

	if !hasIndexOrStream {
		return false, nil, 0, nil
	}
	return true, files, totalSize, nil
}

func isISODiscVideoExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".m2ts", ".ts", ".vob", ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".mpg", ".mpeg":
		return true
	default:
		return false
	}
}

func discoverISOFiles(ctx context.Context, drv storage.Driver, relPath string, size int64) []model.BDMVFile {
	rs, err := drv.Open(ctx, relPath)
	if err != nil {
		return nil
	}
	defer rs.Close()

	if size <= 0 {
		if end, sErr := rs.Seek(0, io.SeekEnd); sErr == nil {
			size = end
		}
	}
	img, err := isoimg.Parse(isoimg.ReaderAtFromReadSeeker(rs), size)
	if err != nil {
		return nil
	}

	var files []model.BDMVFile
	for _, f := range img.Files {
		lower := strings.ToLower(f.RelPath)
		if strings.HasPrefix(lower, "bdmv/") || strings.HasPrefix(lower, "video_ts/") || isISODiscVideoExt(path.Ext(lower)) {
			files = append(files, model.BDMVFile{
				RelPath: f.RelPath,
				Size:    f.Size,
			})
			if len(files) >= 2000 {
				break
			}
		}
	}
	return files
}

func computeFileFingerprint(ctx context.Context, drv storage.Driver, info storage.FileInfo) string {
	rs, err := drv.Open(ctx, info.RelPath)
	if err != nil {
		return ""
	}
	defer rs.Close()
	fp, err := fingerprint.ComputeFile(rs, info.Size)
	if err != nil {
		return ""
	}
	return fp
}

func classifyRole(stem string) model.SourceRole {
	if sampleRe.MatchString(stem) {
		return model.RoleSample
	}
	if trailerRe.MatchString(stem) {
		return model.RoleTrailer
	}
	if extraRe.MatchString(stem) {
		return model.RoleExtra
	}
	return model.RoleMain
}

func sourceStem(src *DiscoveredSource) string {
	if src.SourceType == model.SourceBDMV {
		return strings.ToLower(src.Name)
	}
	return strings.ToLower(strings.TrimSuffix(src.Name, path.Ext(src.Name)))
}

func hasLongerSiblingStemMatch(subStem, videoStem string, dirStems []string) bool {
	for _, other := range dirStems {
		if len(other) > len(videoStem) && matchesVideoStem(subStem, other) {
			return true
		}
	}
	return false
}

func matchSubtitles(src *DiscoveredSource, subsByDir map[string][]storage.FileInfo, mainCountInDir int, dirStems []string) []ExternalSubtitle {
	videoStem := sourceStem(src)

	subDirNames := []string{"Subs", "subs", "Subtitles", "subtitles"}
	type candidateDir struct {
		dir            string
		isDedicatedSub bool
		isExactVideo   bool
	}

	var candidates []candidateDir
	candidates = append(candidates, candidateDir{dir: src.DirRel})
	for _, name := range subDirNames {
		subRoot := name
		if src.DirRel != "" {
			subRoot = src.DirRel + "/" + name
		}
		candidates = append(candidates, candidateDir{dir: subRoot, isDedicatedSub: true})

		// Support nested per-video folders inside Subs/ (e.g. Subs/<videoStem>/2_English.srt).
		prefix := subRoot + "/"
		for d := range subsByDir {
			if strings.HasPrefix(d, prefix) {
				leaf := strings.ToLower(strings.TrimPrefix(d, prefix))
				if !strings.Contains(leaf, "/") && matchesVideoStem(leaf, videoStem) {
					candidates = append(candidates, candidateDir{
						dir:            d,
						isDedicatedSub: true,
						isExactVideo:   true,
					})
				}
			}
		}
	}
	if src.SourceType == model.SourceBDMV && src.RelPath != "" {
		for _, name := range subDirNames {
			candidates = append(candidates, candidateDir{
				dir:            src.RelPath + "/" + name,
				isDedicatedSub: true,
				isExactVideo:   true,
			})
		}
	}

	allowGenericInSubsDir := src.SourceRole == model.RoleMain && mainCountInDir == 1

	var matched []ExternalSubtitle
	seen := make(map[string]bool)

	for _, cand := range candidates {
		files := subsByDir[cand.dir]
		if len(files) == 0 {
			continue
		}
		idxStems := make(map[string]bool)
		for _, f := range files {
			if strings.EqualFold(path.Ext(f.Name), ".idx") {
				idxStems[strings.ToLower(strings.TrimSuffix(f.Name, path.Ext(f.Name)))] = true
			}
		}

		for _, sub := range files {
			if seen[sub.RelPath] {
				continue
			}
			ext := strings.ToLower(path.Ext(sub.Name))
			subStem := strings.ToLower(strings.TrimSuffix(sub.Name, path.Ext(sub.Name)))
			// VobSub (.idx + .sub): skip companion .sub when matching .idx exists in the same folder.
			if ext == ".sub" && idxStems[subStem] {
				continue
			}

			stemMatches := matchesVideoStem(subStem, videoStem) && !hasLongerSiblingStemMatch(subStem, videoStem, dirStems)
			if stemMatches || cand.isExactVideo || (cand.isDedicatedSub && allowGenericInSubsDir) {
				seen[sub.RelPath] = true
				lang, title, isDef := parseSubtitleMeta(sub.Name, videoStem)
				matched = append(matched, ExternalSubtitle{
					RelPath:   sub.RelPath,
					Codec:     strings.TrimPrefix(ext, "."),
					Language:  lang,
					Title:     title,
					IsDefault: isDef,
				})
			}
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		return matched[i].RelPath < matched[j].RelPath
	})
	return matched
}

func matchesVideoStem(subStem, videoStem string) bool {
	if videoStem == "" || subStem == "" {
		return false
	}
	if subStem == videoStem {
		return true
	}
	if !strings.HasPrefix(subStem, videoStem) {
		return false
	}
	next := subStem[len(videoStem)]
	return next == '.' || next == '_' || next == '-' || next == ' ' || next == '[' || next == '('
}

func parseSubtitleMeta(filename, videoStem string) (lang, title string, isDefault bool) {
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	suffix := stem
	if matchesVideoStem(strings.ToLower(stem), videoStem) {
		suffix = strings.TrimLeft(stem[len(videoStem):], "._- ")
	}
	lower := strings.ToLower(suffix)

	tokens := tokenizeMeta(lower)
	hasToken := func(candidates ...string) bool {
		for _, c := range candidates {
			if tokens[c] {
				return true
			}
		}
		return false
	}

	switch {
	case hasToken("chs", "sc", "gb", "simp", "zh-cn", "zh-hans", "zh_cn", "zh_hans") ||
		strings.Contains(lower, "zh-cn") || strings.Contains(lower, "zh-hans") || strings.Contains(lower, "简"):
		lang = "zh-hans"
	case hasToken("cht", "tc", "big5", "trad", "zh-tw", "zh-hk", "zh-hant", "zh_tw", "zh_hk", "zh_hant") ||
		strings.Contains(lower, "zh-tw") || strings.Contains(lower, "zh-hk") || strings.Contains(lower, "zh-hant") || strings.Contains(lower, "繁"):
		lang = "zh-hant"
	case hasToken("zh", "chi", "zho", "chn", "chinese") || strings.Contains(lower, "中"):
		lang = "zh"
	case hasToken("eng", "en", "english"):
		lang = "en"
	case hasToken("jpn", "ja", "jp", "japanese") || strings.Contains(lower, "日"):
		lang = "ja"
	case hasToken("kor", "ko", "kr", "korean") || strings.Contains(lower, "韩"):
		lang = "ko"
	}

	if hasToken("default", "def") || strings.Contains(lower, "默认") {
		isDefault = true
	}

	if suffix != "" {
		title = suffix
	} else if lang != "" {
		title = lang
	}
	return lang, title, isDefault
}

func tokenizeMeta(lower string) map[string]bool {
	tokens := make(map[string]bool)
	// Split on common delimiters while keeping hyphenated tags (e.g. zh-cn) intact first.
	for _, part := range strings.FieldsFunc(lower, func(r rune) bool {
		return r == '.' || r == '_' || r == ' ' || r == '&' || r == '+' || r == '/' || r == '[' || r == ']' || r == '(' || r == ')'
	}) {
		if part != "" {
			tokens[part] = true
			for _, sub := range strings.Split(part, "-") {
				if sub != "" {
					tokens[sub] = true
				}
			}
		}
	}
	return tokens
}
