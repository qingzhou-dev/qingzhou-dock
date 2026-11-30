package scanner

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/qingzhou-dev/qingzhou-dock/internal/fingerprint"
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
	RelPath  string
	Codec    string
	Language string
	Title    string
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
				if ext == ".iso" {
					srcType = model.SourceISO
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

	// Associate external subtitles to matching video sources in the same dir or Subs/ subdirectory.
	for i := range rawVideos {
		if rawVideos[i].SourceType == model.SourceBDMV {
			continue
		}
		rawVideos[i].ExternalSubtitles = matchSubtitles(&rawVideos[i], subtitlesByDir)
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

func matchSubtitles(src *DiscoveredSource, subsByDir map[string][]storage.FileInfo) []ExternalSubtitle {
	videoStem := strings.ToLower(strings.TrimSuffix(src.Name, path.Ext(src.Name)))
	candidateDirs := []string{src.DirRel}
	if src.DirRel == "" {
		candidateDirs = append(candidateDirs, "Subs", "subs", "Subtitles", "subtitles")
	} else {
		candidateDirs = append(candidateDirs,
			src.DirRel+"/Subs", src.DirRel+"/subs",
			src.DirRel+"/Subtitles", src.DirRel+"/subtitles",
		)
	}

	var matched []ExternalSubtitle
	seen := make(map[string]bool)

	for _, dir := range candidateDirs {
		for _, sub := range subsByDir[dir] {
			if seen[sub.RelPath] {
				continue
			}
			subStem := strings.ToLower(strings.TrimSuffix(sub.Name, path.Ext(sub.Name)))
			// Match if subtitle shares the video filename stem, or resides in a dedicated Subs/ directory.
			isDedicatedSubsDir := dir != src.DirRel
			if strings.HasPrefix(subStem, videoStem) || isDedicatedSubsDir {
				seen[sub.RelPath] = true
				lang, title := parseSubtitleMeta(sub.Name, videoStem)
				matched = append(matched, ExternalSubtitle{
					RelPath:  sub.RelPath,
					Codec:    strings.TrimPrefix(strings.ToLower(path.Ext(sub.Name)), "."),
					Language: lang,
					Title:    title,
				})
			}
		}
	}
	return matched
}

func parseSubtitleMeta(filename, videoStem string) (lang, title string) {
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	suffix := stem
	if strings.HasPrefix(strings.ToLower(stem), videoStem) {
		suffix = strings.TrimLeft(stem[len(videoStem):], "._- ")
	}
	lower := strings.ToLower(suffix)

	switch {
	case strings.Contains(lower, "chs") || strings.Contains(lower, "zh-cn") || strings.Contains(lower, "sc") || strings.Contains(lower, "简"):
		lang = "zh-hans"
	case strings.Contains(lower, "cht") || strings.Contains(lower, "zh-tw") || strings.Contains(lower, "tc") || strings.Contains(lower, "繁"):
		lang = "zh-hant"
	case strings.Contains(lower, "zh") || strings.Contains(lower, "chi") || strings.Contains(lower, "zho") || strings.Contains(lower, "中"):
		lang = "zh"
	case strings.Contains(lower, "eng") || strings.Contains(lower, ".en") || lower == "en":
		lang = "en"
	case strings.Contains(lower, "jpn") || strings.Contains(lower, "ja") || strings.Contains(lower, "日"):
		lang = "ja"
	case strings.Contains(lower, "kor") || strings.Contains(lower, "ko"):
		lang = "ko"
	}

	if suffix != "" {
		title = suffix
	} else if lang != "" {
		title = lang
	}
	return lang, title
}
