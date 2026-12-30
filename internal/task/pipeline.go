package task

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"net"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/isoimg"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/parser"
	"github.com/qingzhou-dev/qingzhou-dock/internal/probe"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scanner"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/qingzhou-dev/qingzhou-dock/internal/storage"
)

type processOutcome struct {
	isMatched bool
	action    string // "matched" | "unmatched" | "skipped" | "relocated"
	item      *model.MediaItem
	detail    string
}

func (m *Manager) executeLibraryScan(ctx context.Context, taskID, libraryID int64, forceRescrape bool) error {
	scanStartedAt := time.Now()
	lib, err := m.store.GetLibrary(ctx, libraryID)
	if err != nil {
		return err
	}
	mount, err := m.store.GetMount(ctx, lib.MountID)
	if err != nil {
		return err
	}
	drv, err := storage.NewDriver(*mount)
	if err != nil {
		return err
	}

	discovered, err := scanner.Scan(ctx, drv, lib.RootPaths)
	if err != nil {
		return err
	}

	// Process main sources before extras/samples/trailers so same-dir extras attach cleanly.
	sort.SliceStable(discovered, func(i, j int) bool {
		ri := discovered[i].SourceRole == model.RoleMain
		rj := discovered[j].SourceRole == model.RoleMain
		if ri != rj {
			return ri
		}
		return discovered[i].RelPath < discovered[j].RelPath
	})

	activePaths := make(map[string]bool, len(discovered))
	for _, d := range discovered {
		activePaths[d.RelPath] = true
	}
	if err := m.store.MarkLibrarySourcesMissing(ctx, libraryID, activePaths); err != nil {
		return err
	}

	total := len(discovered)
	processed, matched, unmatched, skipped, relocated, errCount := 0, 0, 0, 0, 0, 0
	seriesCache := make(map[string]*model.MediaItem)
	seasonCache := make(map[string]*scraper.SeasonDetails)

	_ = m.store.UpdateTaskProgress(ctx, taskID, total, 0, 0, 0)
	if t, gErr := m.store.GetScanTask(ctx, taskID); gErr == nil {
		m.broadcast("task_progress", t)
	}

	modeLabel := "增量扫描"
	if forceRescrape {
		modeLabel = "强制重新刮削"
	}
	m.emitTaskLog(ctx, &model.ScanTaskLog{
		TaskID: taskID,
		Level:  "info",
		Action: "scan_start",
		Title:  lib.Name,
		Detail: fmt.Sprintf("开始%s「%s」，共发现 %d 个媒体文件", modeLabel, lib.Name, total),
	})

	lastProgressBroadcast := time.Now()
	for _, src := range discovered {
		if err := ctx.Err(); err != nil {
			return err
		}
		itemStart := time.Now()
		outcome, procErr := m.processDiscoveredSource(ctx, lib, drv, src, seriesCache, seasonCache, forceRescrape)
		elapsedMs := time.Since(itemStart).Milliseconds()

		if procErr != nil {
			errCount++
			m.emitTaskLog(ctx, &model.ScanTaskLog{
				TaskID:     taskID,
				Level:      "error",
				Action:     "error",
				RelPath:    src.RelPath,
				Detail:     procErr.Error(),
				DurationMs: elapsedMs,
			})
		} else {
			if outcome.isMatched {
				matched++
			} else {
				unmatched++
			}
			switch outcome.action {
			case "skipped":
				skipped++
			case "relocated":
				relocated++
			}
			level := "info"
			if outcome.action == "unmatched" {
				level = "warn"
			}
			var itemIDPtr *int64
			title, matchStatus := "", ""
			if outcome.item != nil {
				v := outcome.item.ID
				itemIDPtr = &v
				title = outcome.item.Title
				matchStatus = string(outcome.item.MatchStatus)
			}
			m.emitTaskLog(ctx, &model.ScanTaskLog{
				TaskID:      taskID,
				Level:       level,
				Action:      outcome.action,
				RelPath:     src.RelPath,
				MediaItemID: itemIDPtr,
				Title:       title,
				MatchStatus: matchStatus,
				Detail:      outcome.detail,
				DurationMs:  elapsedMs,
			})
		}
		processed++
		if processed%5 == 0 || processed == total || time.Since(lastProgressBroadcast) >= 400*time.Millisecond {
			lastProgressBroadcast = time.Now()
			_ = m.store.UpdateTaskProgress(ctx, taskID, total, processed, matched, unmatched)
			if t, gErr := m.store.GetScanTask(ctx, taskID); gErr == nil {
				t.CurrentFile = src.RelPath
				m.broadcast("task_progress", t)
			}
		}
	}

	m.emitTaskLog(ctx, &model.ScanTaskLog{
		TaskID:     taskID,
		Level:      "info",
		Action:     "scan_end",
		Title:      lib.Name,
		Detail:     fmt.Sprintf("扫描完成：共 %d 个文件（匹配/已识别 %d · 跳过未变 %d · 重定位 %d · 待确认 %d · 异常 %d）", total, matched, skipped, relocated, unmatched, errCount),
		DurationMs: time.Since(scanStartedAt).Milliseconds(),
	})
	return nil
}

func (m *Manager) processDiscoveredSource(
	ctx context.Context,
	lib *model.Library,
	drv storage.Driver,
	src scanner.DiscoveredSource,
	seriesCache map[string]*model.MediaItem,
	seasonCache map[string]*scraper.SeasonDetails,
	forceRescrape bool,
) (processOutcome, error) {
	existing, err := m.store.FindSourceByMountPath(ctx, lib.MountID, src.RelPath)
	var existingItem *model.MediaItem
	if err == nil && existing != nil {
		if item, iErr := m.store.GetMediaItem(ctx, existing.MediaItemID); iErr == nil {
			existingItem = item
		}
		if !forceRescrape && existing.FileSize == src.FileSize && existing.MtimeUnix == src.MtimeUnix && existing.Fingerprint == src.Fingerprint && existing.ProbedAt != nil {
			if existingItem != nil && existingItem.MatchStatus != model.MatchUnmatched {
				if existing.IsMissing {
					existing.IsMissing = false
					_, _ = m.store.UpsertMediaSource(ctx, existing)
				}
				_ = m.syncExternalSubtitlesOnly(ctx, existing.ID, src.ExternalSubtitles)
				return processOutcome{
					isMatched: true,
					action:    "skipped",
					item:      existingItem,
					detail:    "文件大小、修改时间与指纹未变化，跳过重复刮削",
				}, nil
			}
		}
	}

	// Check fingerprint relocation for moved/renamed files.
	if existing == nil && src.Fingerprint != "" {
		if relocated, rErr := m.store.FindRelocatableSourceByFingerprint(ctx, lib.MountID, src.Fingerprint); rErr == nil {
			oldPath := relocated.RelPath
			relocated.RelPath = src.RelPath
			relocated.MtimeUnix = src.MtimeUnix
			relocated.IsMissing = false
			relocated.BDMVFiles = src.BDMVFiles
			if _, uErr := m.store.UpsertMediaSource(ctx, relocated); uErr == nil {
				_ = m.syncExternalSubtitlesOnly(ctx, relocated.ID, src.ExternalSubtitles)
				item, _ := m.store.GetMediaItem(ctx, relocated.MediaItemID)
				if !forceRescrape {
					return processOutcome{
						isMatched: item != nil && item.MatchStatus != model.MatchUnmatched,
						action:    "relocated",
						item:      item,
						detail:    fmt.Sprintf("指纹重定位：%s -> %s", oldPath, src.RelPath),
					}, nil
				}
				existing = relocated
				existingItem = item
			}
		}
	}

	parsed := parser.Parse(lib.MediaType, src.RelPath)
	var item *model.MediaItem

	isMovie := lib.MediaType == model.MediaTypeMovie || (lib.MediaType == model.MediaTypeMixed && !parsed.IsEpisodic())
	if isMovie {
		if existingItem != nil && existingItem.ItemType != model.ItemMovie {
			existingItem = nil
		}
		item, err = m.resolveMovieItem(ctx, lib, src, parsed, existingItem, forceRescrape)
	} else {
		if existingItem != nil && existingItem.ItemType != model.ItemEpisode {
			existingItem = nil
		}
		item, err = m.resolveEpisodeItem(ctx, lib, src, parsed, existingItem, seriesCache, seasonCache, forceRescrape)
	}
	if err != nil {
		return processOutcome{}, err
	}

	var srcRecord model.MediaSource
	if existing != nil {
		srcRecord = *existing
	}
	srcRecord.MediaItemID = item.ID
	srcRecord.MountID = lib.MountID
	srcRecord.RelPath = src.RelPath
	srcRecord.SourceType = src.SourceType
	srcRecord.SourceRole = src.SourceRole
	srcRecord.Edition = parsed.Edition
	srcRecord.FileSize = src.FileSize
	srcRecord.Fingerprint = src.Fingerprint
	srcRecord.MtimeUnix = src.MtimeUnix
	srcRecord.BDMVFiles = src.BDMVFiles
	srcRecord.IsMissing = false

	alreadyProbed := existing != nil && existing.ProbedAt != nil && existing.FileSize == src.FileSize && existing.MtimeUnix == src.MtimeUnix
	var streams []model.MediaStream
	probedNow := false
	if !alreadyProbed && m.prober != nil && m.prober.Available() {
		var pRes *probe.Result
		var pErr error
		if src.SourceType == model.SourceISO {
			pRes, pErr = m.probeISOPrimaryStream(ctx, drv, src.RelPath, src.FileSize)
		} else {
			probeRel := ""
			if src.SourceType == model.SourceFile {
				probeRel = src.RelPath
			} else if src.SourceType == model.SourceBDMV {
				probeRel = largestBDMVM2TSRel(src.RelPath, src.BDMVFiles)
			}
			if probeRel != "" {
				if localPath, ok := drv.LocalPath(probeRel); ok {
					pRes, pErr = m.prober.Probe(ctx, localPath)
				}
			}
		}
		if pErr == nil && pRes != nil {
			now := time.Now().UTC()
			srcRecord.Container = pRes.Container
			srcRecord.DurationSec = pRes.DurationSec
			srcRecord.Bitrate = pRes.Bitrate
			srcRecord.Width = pRes.Width
			srcRecord.Height = pRes.Height
			srcRecord.VideoCodec = pRes.VideoCodec
			srcRecord.HDRType = pRes.HDRType
			srcRecord.ProbedAt = &now
			streams = append(streams, pRes.Streams...)
			probedNow = true
		}
	}

	savedSrc, err := m.store.UpsertMediaSource(ctx, &srcRecord)
	if err != nil {
		return processOutcome{}, err
	}
	if probedNow || !alreadyProbed {
		nextIdx := nextExternalStreamIndex(streams)
		for i, extSub := range src.ExternalSubtitles {
			streams = append(streams, model.MediaStream{
				StreamIndex: nextIdx + i,
				StreamType:  model.StreamSubtitle,
				Codec:       extSub.Codec,
				Language:    extSub.Language,
				Title:       extSub.Title,
				IsDefault:   extSub.IsDefault,
				IsExternal:  true,
				RelPath:     extSub.RelPath,
			})
		}
		if err := m.store.ReplaceSourceStreams(ctx, savedSrc.ID, streams); err != nil {
			return processOutcome{}, err
		}
	} else {
		_ = m.syncExternalSubtitlesOnly(ctx, savedSrc.ID, src.ExternalSubtitles)
	}

	// If no TMDB poster was scraped (e.g. personal video / unmatched), capture a representative video frame.
	if item.PosterPath == "" && src.SourceType == model.SourceFile && src.SourceRole == model.RoleMain {
		m.tryExtractFramePoster(ctx, drv, item, savedSrc)
	}

	isMatched := item.MatchStatus != model.MatchUnmatched
	action := "matched"
	if !isMatched {
		action = "unmatched"
	}
	detail := buildOutcomeDetail(parsed, item, savedSrc, probedNow, len(src.ExternalSubtitles))
	return processOutcome{
		isMatched: isMatched,
		action:    action,
		item:      item,
		detail:    detail,
	}, nil
}

func buildOutcomeDetail(parsed parser.ParsedMedia, item *model.MediaItem, src *model.MediaSource, probed bool, extSubCount int) string {
	var parts []string
	if item != nil {
		switch item.MatchStatus {
		case model.MatchMatched:
			if strings.HasPrefix(item.IMDBID, "metatube:") {
				parts = append(parts, "MetaTube "+strings.TrimPrefix(item.IMDBID, "metatube:"))
			} else if item.TMDBID != nil {
				parts = append(parts, fmt.Sprintf("TMDB #%d", *item.TMDBID))
			} else {
				parts = append(parts, "自动匹配")
			}
		case model.MatchManual:
			parts = append(parts, "人工匹配")
		case model.MatchLocal:
			parts = append(parts, "本地元数据")
		default:
			if parsed.Title != "" {
				parts = append(parts, fmt.Sprintf("解析片名「%s」未找到精确匹配", parsed.Title))
			} else {
				parts = append(parts, "未匹配到元数据")
			}
		}
	}
	if src != nil && src.Width > 0 && src.Height > 0 {
		res := fmt.Sprintf("%dx%d", src.Width, src.Height)
		if src.VideoCodec != "" {
			res += " " + src.VideoCodec
		}
		if src.HDRType != "" {
			res += " " + src.HDRType
		}
		parts = append(parts, res)
	}
	if probed {
		parts = append(parts, "已探针解析")
	}
	if extSubCount > 0 {
		parts = append(parts, fmt.Sprintf("外挂字幕 %d 条", extSubCount))
	}
	return strings.Join(parts, " · ")
}

func (m *Manager) resolveMovieItem(
	ctx context.Context,
	lib *model.Library,
	src scanner.DiscoveredSource,
	parsed parser.ParsedMedia,
	existingItem *model.MediaItem,
	forceRescrape bool,
) (*model.MediaItem, error) {
	if existingItem != nil {
		if !forceRescrape || src.SourceRole != model.RoleMain {
			return existingItem, nil
		}
		if existingItem.MatchStatus == model.MatchManual {
			if strings.HasPrefix(existingItem.IMDBID, "metatube:") && m.metatube != nil {
				pid := strings.TrimPrefix(existingItem.IMDBID, "metatube:")
				if details, err := m.metatube.GetMovie(ctx, pid); err == nil {
					return m.createOrUpdateMovieFromMetaTube(ctx, lib.ID, existingItem.ID, details, model.MatchManual)
				}
			} else if existingItem.TMDBID != nil {
				if details, err := m.tmdb.GetMovie(ctx, *existingItem.TMDBID); err == nil {
					return m.createOrUpdateMovieFromTMDB(ctx, lib.ID, existingItem.ID, details, model.MatchManual)
				}
			}
			return existingItem, nil
		}
		// MatchMatched (auto), MatchLocal, or MatchUnmatched: re-parse & re-match on forceRescrape
		// so previously mis-matched items are corrected after scraper updates.
		// (MatchManual above always preserves the user's explicit binding.)
		if parsed.TMDBID == nil && parsed.Code != "" && m.metatube != nil && m.metatube.Enabled() {
			if matched, ok := m.tryScrapeMovieWithMetaTube(ctx, lib.ID, existingItem.ID, parsed.Code, src.RelPath, model.MatchMatched); ok {
				return matched, nil
			}
		}
		matchedTMDBID, hadCandidates := m.lookupMovieTMDBID(ctx, parsed, src.RelPath)
		if matchedTMDBID != nil {
			if other, err := m.store.FindMediaItemByTMDB(ctx, lib.ID, model.ItemMovie, *matchedTMDBID); err == nil && other.ID != existingItem.ID {
				return other, nil
			}
			if details, err := m.tmdb.GetMovie(ctx, *matchedTMDBID); err == nil {
				return m.createOrUpdateMovieFromTMDB(ctx, lib.ID, existingItem.ID, details, model.MatchMatched)
			}
		} else if hadCandidates && existingItem.MatchStatus != model.MatchUnmatched {
			_ = m.store.SetMediaItemMatchStatus(ctx, existingItem.ID, model.MatchUnmatched)
			if refreshed, gErr := m.store.GetMediaItem(ctx, existingItem.ID); gErr == nil {
				return refreshed, nil
			}
		} else if !hadCandidates && existingItem.MatchStatus == model.MatchMatched {
			// Transient empty/failed search: keep and refresh existing auto-match.
			if strings.HasPrefix(existingItem.IMDBID, "metatube:") && m.metatube != nil {
				pid := strings.TrimPrefix(existingItem.IMDBID, "metatube:")
				if details, err := m.metatube.GetMovie(ctx, pid); err == nil {
					return m.createOrUpdateMovieFromMetaTube(ctx, lib.ID, existingItem.ID, details, model.MatchMatched)
				}
			} else if existingItem.TMDBID != nil {
				if details, err := m.tmdb.GetMovie(ctx, *existingItem.TMDBID); err == nil {
					return m.createOrUpdateMovieFromTMDB(ctx, lib.ID, existingItem.ID, details, model.MatchMatched)
				}
			}
		}
		return existingItem, nil
	}

	// Attach extra/sample/trailer or same-dir versions to existing main movie item in the same folder.
	if src.DirRel != "" {
		if mainItemID, err := m.store.FindSameDirMainItemID(ctx, lib.ID, lib.MountID, src.DirRel); err == nil {
			return m.store.GetMediaItem(ctx, mainItemID)
		}
	}

	if parsed.TMDBID == nil && parsed.Code != "" && m.metatube != nil && m.metatube.Enabled() {
		if matched, ok := m.tryScrapeMovieWithMetaTube(ctx, lib.ID, 0, parsed.Code, src.RelPath, model.MatchMatched); ok {
			return matched, nil
		}
	}

	matchedTMDBID, hadCandidates := m.lookupMovieTMDBID(ctx, parsed, src.RelPath)
	initialStatus := model.MatchLocal
	if hadCandidates && matchedTMDBID == nil {
		initialStatus = model.MatchUnmatched
	}

	if matchedTMDBID != nil {
		if existing, err := m.store.FindMediaItemByTMDB(ctx, lib.ID, model.ItemMovie, *matchedTMDBID); err == nil {
			return existing, nil
		}
		if details, err := m.tmdb.GetMovie(ctx, *matchedTMDBID); err == nil {
			return m.createOrUpdateMovieFromTMDB(ctx, lib.ID, 0, details, model.MatchMatched)
		}
		initialStatus = model.MatchUnmatched
	}

	fallbackTitle := parsed.Title
	if fallbackTitle == "" {
		fallbackTitle = strings.TrimSuffix(src.Name, path.Ext(src.Name))
	}
	return m.store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID:   lib.ID,
		ItemType:    model.ItemMovie,
		Title:       fallbackTitle,
		Year:        parsed.Year,
		MatchStatus: initialStatus,
	})
}

func (m *Manager) lookupMovieTMDBID(ctx context.Context, parsed parser.ParsedMedia, relPath string) (*int64, bool) {
	if parsed.TMDBID != nil {
		return parsed.TMDBID, false
	}
	if parsed.Title == "" {
		return nil, false
	}
	results, err := m.searchMovieForParsed(ctx, parsed, relPath)
	if err != nil {
		return nil, false
	}
	query := parsed.Title
	if len(results) == 0 && parsed.AltTitle != "" && parsed.AltTitle != parsed.Title {
		if altRes, altErr := m.tmdb.SearchMovie(ctx, parsed.AltTitle, parsed.Year); altErr == nil && len(altRes) > 0 {
			results = altRes
			query = parsed.AltTitle
		} else if altErr != nil {
			log.Printf("tmdb search movie alt title failed (query=%q year=%d path=%s): %v", parsed.AltTitle, parsed.Year, relPath, altErr)
		}
	}
	if len(results) == 0 {
		return nil, false
	}
	best := pickBestSearchResult(results, query, parsed.Year, parsed.Code != "")
	if best == nil {
		return nil, true
	}
	return &best.TMDBID, true
}

func (m *Manager) resolveEpisodeItem(
	ctx context.Context,
	lib *model.Library,
	src scanner.DiscoveredSource,
	parsed parser.ParsedMedia,
	existingItem *model.MediaItem,
	seriesCache map[string]*model.MediaItem,
	seasonCache map[string]*scraper.SeasonDetails,
	forceRescrape bool,
) (*model.MediaItem, error) {
	cacheKey := fmt.Sprintf("%d:%s:%d", lib.ID, strings.ToLower(parsed.Title), parsed.Year)
	if parsed.TMDBID != nil {
		cacheKey = fmt.Sprintf("%d:tmdb:%d", lib.ID, *parsed.TMDBID)
	}

	series, ok := seriesCache[cacheKey]
	if !ok {
		var err error
		series, err = m.findOrCreateSeries(ctx, lib, src, parsed, existingItem, forceRescrape)
		if err != nil {
			return nil, err
		}
		seriesCache[cacheKey] = series
	}

	seasonNum := parsed.Season
	if seasonNum <= 0 && !parsed.HasSeason {
		seasonNum = 1
	}
	epNum := parsed.Episode

	// Fetch season details from TMDB once per series+season during scan.
	var seasonDetails *scraper.SeasonDetails
	if series.TMDBID != nil {
		sKey := fmt.Sprintf("%d:%d", *series.TMDBID, seasonNum)
		if cached, ok := seasonCache[sKey]; ok {
			seasonDetails = cached
		} else if sd, err := m.tmdb.GetSeason(ctx, *series.TMDBID, seasonNum); err == nil {
			seasonCache[sKey] = sd
			seasonDetails = sd
		}
	}

	seasonItem, err := m.store.FindChildItemByNumber(ctx, series.ID, model.ItemSeason, seasonNum, 0)
	if errors.Is(err, repository.ErrNotFound) {
		sTitle := fmt.Sprintf("第 %d 季", seasonNum)
		if seasonNum == 0 {
			sTitle = "特典 / Specials"
		}
		sOverview := ""
		sAirDate := ""
		var sTMDB *int64
		sPoster := ""
		if seasonDetails != nil {
			if seasonDetails.Title != "" {
				sTitle = seasonDetails.Title
			}
			sOverview = seasonDetails.Overview
			sAirDate = seasonDetails.AirDate
			if seasonDetails.TMDBID > 0 {
				v := seasonDetails.TMDBID
				sTMDB = &v
			}
			sPoster = m.cacheTMDBImage(ctx, "posters", fmt.Sprintf("season_%d_%d", *series.TMDBID, seasonNum), seasonDetails.PosterPath)
		}
		seasonItem, err = m.store.CreateMediaItem(ctx, &model.MediaItem{
			LibraryID:    lib.ID,
			ItemType:     model.ItemSeason,
			ParentID:     &series.ID,
			SeasonNumber: seasonNum,
			Title:        sTitle,
			Overview:     sOverview,
			ReleaseDate:  sAirDate,
			TMDBID:       sTMDB,
			PosterPath:   sPoster,
			MatchStatus:  series.MatchStatus,
		})
	} else if err == nil && forceRescrape && seasonDetails != nil {
		sPoster := m.cacheTMDBImage(ctx, "posters", fmt.Sprintf("season_%d_%d", *series.TMDBID, seasonNum), seasonDetails.PosterPath)
		status := series.MatchStatus
		if seasonItem.MatchStatus == model.MatchManual {
			status = model.MatchManual
		}
		var sTMDB *int64
		if seasonDetails.TMDBID > 0 {
			v := seasonDetails.TMDBID
			sTMDB = &v
		}
		_ = m.store.UpdateMediaItemMetadata(ctx, seasonItem.ID, &model.MediaItem{
			Title:       seasonDetails.Title,
			Overview:    seasonDetails.Overview,
			ReleaseDate: seasonDetails.AirDate,
			TMDBID:      sTMDB,
			PosterPath:  sPoster,
			MatchStatus: status,
		})
	}
	if err != nil {
		return nil, err
	}

	epItem, err := m.store.FindChildItemByNumber(ctx, seasonItem.ID, model.ItemEpisode, seasonNum, epNum)
	if err == nil {
		if forceRescrape && seasonDetails != nil && epNum > 0 {
			for _, ep := range seasonDetails.Episodes {
				if ep.EpisodeNumber == epNum {
					still := m.cacheTMDBImage(ctx, "stills", fmt.Sprintf("ep_%d_%d_%d", *series.TMDBID, seasonNum, epNum), ep.StillPath)
					status := series.MatchStatus
					if epItem.MatchStatus == model.MatchManual {
						status = model.MatchManual
					}
					var epTMDB *int64
					if ep.TMDBID > 0 {
						v := ep.TMDBID
						epTMDB = &v
					}
					_ = m.store.UpdateMediaItemMetadata(ctx, epItem.ID, &model.MediaItem{
						Title:       ep.Title,
						Overview:    ep.Overview,
						ReleaseDate: ep.AirDate,
						RuntimeSec:  ep.RuntimeSec,
						Rating:      ep.Rating,
						TMDBID:      epTMDB,
						PosterPath:  still,
						MatchStatus: status,
					})
					if refreshed, gErr := m.store.GetMediaItem(ctx, epItem.ID); gErr == nil {
						return refreshed, nil
					}
					break
				}
			}
		}
		return epItem, nil
	}

	epTitle := fmt.Sprintf("第 %d 集", epNum)
	if epNum == 0 {
		epTitle = strings.TrimSuffix(src.Name, path.Ext(src.Name))
	}
	epOverview, epAirDate, epStill := "", "", ""
	epRuntime := 0
	var epRating float64
	var epTMDB *int64

	if seasonDetails != nil && epNum > 0 {
		for _, ep := range seasonDetails.Episodes {
			if ep.EpisodeNumber == epNum {
				if ep.Title != "" {
					epTitle = ep.Title
				}
				epOverview = ep.Overview
				epAirDate = ep.AirDate
				epRuntime = ep.RuntimeSec
				epRating = ep.Rating
				if ep.TMDBID > 0 {
					v := ep.TMDBID
					epTMDB = &v
				}
				epStill = m.cacheTMDBImage(ctx, "stills", fmt.Sprintf("ep_%d_%d_%d", *series.TMDBID, seasonNum, epNum), ep.StillPath)
				break
			}
		}
	}

	return m.store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID:     lib.ID,
		ItemType:      model.ItemEpisode,
		ParentID:      &seasonItem.ID,
		SeasonNumber:  seasonNum,
		EpisodeNumber: epNum,
		Title:         epTitle,
		Overview:      epOverview,
		ReleaseDate:   epAirDate,
		RuntimeSec:    epRuntime,
		Rating:        epRating,
		TMDBID:        epTMDB,
		PosterPath:    epStill,
		MatchStatus:   series.MatchStatus,
	})
}

func (m *Manager) findOrCreateSeries(
	ctx context.Context,
	lib *model.Library,
	src scanner.DiscoveredSource,
	parsed parser.ParsedMedia,
	existingEpisode *model.MediaItem,
	forceRescrape bool,
) (*model.MediaItem, error) {
	var existingSeries *model.MediaItem
	if existingEpisode != nil && existingEpisode.ParentID != nil {
		if season, sErr := m.store.GetMediaItem(ctx, *existingEpisode.ParentID); sErr == nil && season.ParentID != nil {
			if sr, srErr := m.store.GetMediaItem(ctx, *season.ParentID); srErr == nil {
				existingSeries = sr
			}
		}
	}

	if existingSeries != nil && forceRescrape {
		if existingSeries.MatchStatus == model.MatchManual {
			if existingSeries.TMDBID != nil {
				if details, err := m.tmdb.GetSeries(ctx, *existingSeries.TMDBID); err == nil {
					return m.createOrUpdateSeriesFromTMDB(ctx, lib.ID, existingSeries.ID, details, model.MatchManual)
				}
			}
			return existingSeries, nil
		}
		matchedTMDBID, hadCandidates := m.lookupSeriesTMDBID(ctx, parsed, src.RelPath)
		if matchedTMDBID != nil {
			if details, err := m.tmdb.GetSeries(ctx, *matchedTMDBID); err == nil {
				return m.createOrUpdateSeriesFromTMDB(ctx, lib.ID, existingSeries.ID, details, model.MatchMatched)
			}
		} else if hadCandidates && existingSeries.MatchStatus != model.MatchUnmatched {
			_ = m.store.SetMediaItemMatchStatus(ctx, existingSeries.ID, model.MatchUnmatched)
			if refreshed, gErr := m.store.GetMediaItem(ctx, existingSeries.ID); gErr == nil {
				return refreshed, nil
			}
		} else if !hadCandidates && existingSeries.MatchStatus == model.MatchMatched && existingSeries.TMDBID != nil {
			if details, err := m.tmdb.GetSeries(ctx, *existingSeries.TMDBID); err == nil {
				return m.createOrUpdateSeriesFromTMDB(ctx, lib.ID, existingSeries.ID, details, model.MatchMatched)
			}
		}
		return existingSeries, nil
	}

	matchedTMDBID, hadCandidates := m.lookupSeriesTMDBID(ctx, parsed, src.RelPath)
	initialStatus := model.MatchLocal
	if hadCandidates && matchedTMDBID == nil {
		initialStatus = model.MatchUnmatched
	}

	if matchedTMDBID != nil {
		if existing, err := m.store.FindMediaItemByTMDB(ctx, lib.ID, model.ItemSeries, *matchedTMDBID); err == nil {
			return existing, nil
		}
		if details, err := m.tmdb.GetSeries(ctx, *matchedTMDBID); err == nil {
			return m.createOrUpdateSeriesFromTMDB(ctx, lib.ID, 0, details, model.MatchMatched)
		}
		initialStatus = model.MatchUnmatched
	}

	fallbackTitle := parsed.Title
	if fallbackTitle == "" {
		fallbackTitle = strings.TrimSuffix(src.Name, path.Ext(src.Name))
	}
	if existing, err := m.store.FindUnmatchedSeriesByTitle(ctx, lib.ID, fallbackTitle); err == nil {
		return existing, nil
	}
	return m.store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID:   lib.ID,
		ItemType:    model.ItemSeries,
		Title:       fallbackTitle,
		Year:        parsed.Year,
		MatchStatus: initialStatus,
	})
}

func (m *Manager) lookupSeriesTMDBID(ctx context.Context, parsed parser.ParsedMedia, relPath string) (*int64, bool) {
	if parsed.TMDBID != nil {
		return parsed.TMDBID, false
	}
	if parsed.Title == "" {
		return nil, false
	}
	results, err := m.tmdb.SearchTV(ctx, parsed.Title, parsed.Year)
	if err != nil {
		log.Printf("tmdb search tv failed (query=%q year=%d path=%s): %v", parsed.Title, parsed.Year, relPath, err)
		return nil, false
	}
	query := parsed.Title
	if len(results) == 0 && parsed.AltTitle != "" && parsed.AltTitle != parsed.Title {
		if altRes, altErr := m.tmdb.SearchTV(ctx, parsed.AltTitle, parsed.Year); altErr == nil && len(altRes) > 0 {
			results = altRes
			query = parsed.AltTitle
		} else if altErr != nil {
			log.Printf("tmdb search tv alt title failed (query=%q year=%d path=%s): %v", parsed.AltTitle, parsed.Year, relPath, altErr)
		}
	}
	if len(results) == 0 {
		return nil, false
	}
	best := pickBestSearchResult(results, query, parsed.Year, false)
	if best == nil {
		return nil, true
	}
	return &best.TMDBID, true
}

// ReidentifyItem binds an existing media item (movie or series) to a specific TMDB ID and refreshes metadata.
func (m *Manager) ReidentifyItem(ctx context.Context, itemID, tmdbID int64) (*model.MediaItem, error) {
	item, err := m.store.GetMediaItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	switch item.ItemType {
	case model.ItemMovie:
		details, err := m.tmdb.GetMovie(ctx, tmdbID)
		if err != nil {
			return nil, err
		}
		return m.createOrUpdateMovieFromTMDBWithOptions(ctx, item.LibraryID, item.ID, details, model.MatchManual, true)
	case model.ItemSeries:
		details, err := m.tmdb.GetSeries(ctx, tmdbID)
		if err != nil {
			return nil, err
		}
		updated, err := m.createOrUpdateSeriesFromTMDBWithOptions(ctx, item.LibraryID, item.ID, details, model.MatchManual, true)
		if err != nil {
			return nil, err
		}
		// Refresh season/episode metadata and stills asynchronously so reidentifying a long
		// TV series does not block the HTTP request and trip reverse-proxy/WriteTimeout limits.
		baseCtx := m.ctx
		if baseCtx == nil {
			baseCtx = context.WithoutCancel(ctx)
		}
		m.wg.Add(1)
		go func(seriesCopy model.MediaItem) {
			defer m.wg.Done()
			bgCtx, cancel := context.WithTimeout(baseCtx, 5*time.Minute)
			defer cancel()
			if err := m.refreshSeriesChildrenMetadata(bgCtx, &seriesCopy); err != nil {
				log.Printf("async refresh series children failed (series=%d tmdb=%d): %v", seriesCopy.ID, tmdbID, err)
			}
		}(*updated)
		return updated, nil
	default:
		return nil, fmt.Errorf("仅支持对电影或剧集条目执行重新识别（当前类型：%s）", item.ItemType)
	}
}

// ReidentifyItemByMetaTube binds an existing movie item to a MetaTube provider ID (e.g. "JavBus:SONE-979").
func (m *Manager) ReidentifyItemByMetaTube(ctx context.Context, itemID int64, providerID string) (*model.MediaItem, error) {
	if m.metatube == nil {
		return nil, scraper.ErrMetaTubeDisabled
	}
	item, err := m.store.GetMediaItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if item.ItemType != model.ItemMovie {
		return nil, fmt.Errorf("MetaTube 仅支持对电影条目执行重新识别（当前类型：%s）", item.ItemType)
	}
	details, err := m.metatube.GetMovie(ctx, providerID)
	if err != nil {
		return nil, err
	}
	return m.createOrUpdateMovieFromMetaTube(ctx, item.LibraryID, item.ID, details, model.MatchManual)
}

// MarkItemLocal marks an item (and its children for a series) as local media without TMDB matching,
// and captures a video frame as poster if none exists yet.
func (m *Manager) MarkItemLocal(ctx context.Context, itemID int64) (*model.MediaItem, error) {
	if err := m.store.SetMediaItemMatchStatus(ctx, itemID, model.MatchLocal); err != nil {
		return nil, err
	}
	detail, err := m.store.GetItemDetail(ctx, 0, itemID)
	if err != nil {
		return nil, err
	}
	if detail.Item.PosterPath == "" && len(detail.Sources) > 0 {
		for _, src := range detail.Sources {
			if src.SourceType == model.SourceFile && !src.IsMissing {
				if mount, mErr := m.store.GetMount(ctx, src.MountID); mErr == nil {
					if drv, dErr := storage.NewDriver(*mount); dErr == nil {
						m.tryExtractFramePoster(ctx, drv, &detail.Item, &src.MediaSource)
						break
					}
				}
			}
		}
	}
	return m.store.GetMediaItem(ctx, itemID)
}

func (m *Manager) tryExtractFramePoster(ctx context.Context, drv storage.Driver, item *model.MediaItem, src *model.MediaSource) {
	if m.frameExtractor == nil || !m.frameExtractor.Available() || m.imgCache == nil {
		return
	}
	localPath, ok := drv.LocalPath(src.RelPath)
	if !ok {
		return
	}
	seekSec := probe.PickFrameTimestamp(src.DurationSec)
	frameBytes, err := m.frameExtractor.ExtractFrame(ctx, localPath, seekSec)
	if err != nil {
		return
	}

	category := "posters"
	key := fmt.Sprintf("frame_%d", item.ID)
	if item.ItemType == model.ItemEpisode {
		category = "stills"
	}
	relKey, err := m.imgCache.SaveBytes(category, key, frameBytes)
	if err != nil {
		return
	}
	_ = m.store.SetMediaItemPoster(ctx, item.ID, relKey, false)
	item.PosterPath = relKey

	// Also propagate frame poster up to a local parent series if it doesn't have a poster yet.
	if item.ItemType == model.ItemEpisode && item.ParentID != nil {
		if season, sErr := m.store.GetMediaItem(ctx, *item.ParentID); sErr == nil && season.ParentID != nil {
			if series, srErr := m.store.GetMediaItem(ctx, *season.ParentID); srErr == nil && series.PosterPath == "" && series.MatchStatus == model.MatchLocal {
				_ = m.store.SetMediaItemPoster(ctx, series.ID, relKey, false)
			}
		}
	}
}

// RefreshPerson fetches full biography, birthday, birthplace, and avatar for a person from TMDB or MetaTube.
func (m *Manager) RefreshPerson(ctx context.Context, personID int64) (*model.Person, error) {
	p, _, err := m.store.GetPersonDetail(ctx, personID, nil)
	if err != nil {
		return nil, err
	}
	if p.TMDBPersonID < 0 {
		if m.metatube == nil {
			return nil, scraper.ErrMetaTubeDisabled
		}
		details, avatarBytes, err := m.metatube.LookupActorAvatarAndProfile(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		profile := p.ProfilePath
		if len(avatarBytes) > 0 && m.imgCache != nil {
			if savedKey, sErr := m.imgCache.SaveBytes("persons", fmt.Sprintf("person_mt_%d", -p.TMDBPersonID), avatarBytes); sErr == nil {
				profile = savedKey
			}
		}
		if details == nil {
			details = &scraper.MetaTubeActorDetails{Name: p.Name}
		}
		return m.store.UpsertPerson(ctx, &model.Person{
			TMDBPersonID: p.TMDBPersonID,
			Name:         details.Name,
			ProfilePath:  profile,
			Biography:    details.Summary,
			Birthday:     details.Birthday,
			PlaceOfBirth: details.Birthplace,
		})
	}
	details, err := m.tmdb.GetPerson(ctx, p.TMDBPersonID)
	if err != nil {
		return nil, err
	}
	profile := m.cacheTMDBImage(ctx, "persons", fmt.Sprintf("person_%d", details.TMDBPersonID), details.ProfilePath)
	return m.store.UpsertPerson(ctx, &model.Person{
		TMDBPersonID: details.TMDBPersonID,
		Name:         details.Name,
		ProfilePath:  profile,
		Biography:    details.Biography,
		Birthday:     details.Birthday,
		PlaceOfBirth: details.PlaceOfBirth,
	})
}

func (m *Manager) refreshSeriesChildrenMetadata(ctx context.Context, series *model.MediaItem) error {
	if series.TMDBID == nil {
		return nil
	}
	detail, err := m.store.GetItemDetail(ctx, 0, series.ID)
	if err != nil {
		return err
	}
	for _, season := range detail.Children {
		sd, err := m.tmdb.GetSeason(ctx, *series.TMDBID, season.SeasonNumber)
		if err != nil {
			continue
		}
		sPoster := m.cacheTMDBImage(ctx, "posters", fmt.Sprintf("season_%d_%d", *series.TMDBID, season.SeasonNumber), sd.PosterPath)
		_ = m.store.UpdateMediaItemMetadata(ctx, season.ID, &model.MediaItem{
			Title:       sd.Title,
			Overview:    sd.Overview,
			ReleaseDate: sd.AirDate,
			PosterPath:  sPoster,
			MatchStatus: model.MatchManual,
		})
		sDetail, err := m.store.GetItemDetail(ctx, 0, season.ID)
		if err != nil {
			continue
		}
		epByNum := make(map[int]scraper.EpisodeDetails, len(sd.Episodes))
		for _, ep := range sd.Episodes {
			epByNum[ep.EpisodeNumber] = ep
		}
		for _, epItem := range sDetail.Children {
			if epData, ok := epByNum[epItem.EpisodeNumber]; ok {
				still := m.cacheTMDBImage(ctx, "stills", fmt.Sprintf("ep_%d_%d_%d", *series.TMDBID, season.SeasonNumber, epItem.EpisodeNumber), epData.StillPath)
				_ = m.store.UpdateMediaItemMetadata(ctx, epItem.ID, &model.MediaItem{
					Title:       epData.Title,
					Overview:    epData.Overview,
					ReleaseDate: epData.AirDate,
					RuntimeSec:  epData.RuntimeSec,
					Rating:      epData.Rating,
					PosterPath:  still,
					MatchStatus: model.MatchManual,
				})
			}
		}
	}
	return nil
}

func (m *Manager) createOrUpdateMovieFromTMDB(ctx context.Context, libraryID, existingID int64, d *scraper.MovieDetails, status model.MatchStatus) (*model.MediaItem, error) {
	return m.createOrUpdateMovieFromTMDBWithOptions(ctx, libraryID, existingID, d, status, false)
}

func (m *Manager) createOrUpdateMovieFromTMDBWithOptions(ctx context.Context, libraryID, existingID int64, d *scraper.MovieDetails, status model.MatchStatus, asyncSecondaryImages bool) (*model.MediaItem, error) {
	poster := m.cacheTMDBImage(ctx, "posters", fmt.Sprintf("movie_%d", d.TMDBID), d.PosterPath)
	backdrop := m.cacheTMDBImage(ctx, "backdrops", fmt.Sprintf("movie_%d", d.TMDBID), d.BackdropPath)
	tmdbID := d.TMDBID

	incoming := &model.MediaItem{
		LibraryID:     libraryID,
		ItemType:      model.ItemMovie,
		Title:         d.Title,
		OriginalTitle: d.OriginalTitle,
		SortTitle:     d.Title,
		Overview:      d.Overview,
		Tagline:       d.Tagline,
		ReleaseDate:   d.ReleaseDate,
		Year:          d.Year,
		RuntimeSec:    d.RuntimeSec,
		Rating:        d.Rating,
		TMDBID:        &tmdbID,
		IMDBID:        d.IMDBID,
		PosterPath:    poster,
		BackdropPath:  backdrop,
		MatchStatus:   status,
	}

	var saved *model.MediaItem
	var err error
	if existingID > 0 {
		if err = m.store.UpdateMediaItemMetadata(ctx, existingID, incoming); err != nil {
			return nil, err
		}
		saved, err = m.store.GetMediaItem(ctx, existingID)
	} else {
		saved, err = m.store.CreateMediaItem(ctx, incoming)
	}
	if err != nil {
		return nil, err
	}

	m.syncGenresCreditsAndCollectionWithOptions(ctx, saved.ID, d.Genres, d.Credits, d.Collection, asyncSecondaryImages)
	return saved, nil
}

func (m *Manager) createOrUpdateSeriesFromTMDB(ctx context.Context, libraryID, existingID int64, d *scraper.SeriesDetails, status model.MatchStatus) (*model.MediaItem, error) {
	return m.createOrUpdateSeriesFromTMDBWithOptions(ctx, libraryID, existingID, d, status, false)
}

func (m *Manager) createOrUpdateSeriesFromTMDBWithOptions(ctx context.Context, libraryID, existingID int64, d *scraper.SeriesDetails, status model.MatchStatus, asyncSecondaryImages bool) (*model.MediaItem, error) {
	poster := m.cacheTMDBImage(ctx, "posters", fmt.Sprintf("series_%d", d.TMDBID), d.PosterPath)
	backdrop := m.cacheTMDBImage(ctx, "backdrops", fmt.Sprintf("series_%d", d.TMDBID), d.BackdropPath)
	tmdbID := d.TMDBID

	incoming := &model.MediaItem{
		LibraryID:     libraryID,
		ItemType:      model.ItemSeries,
		Title:         d.Title,
		OriginalTitle: d.OriginalTitle,
		SortTitle:     d.Title,
		Overview:      d.Overview,
		Tagline:       d.Tagline,
		ReleaseDate:   d.ReleaseDate,
		Year:          d.Year,
		Rating:        d.Rating,
		TMDBID:        &tmdbID,
		IMDBID:        d.IMDBID,
		PosterPath:    poster,
		BackdropPath:  backdrop,
		MatchStatus:   status,
	}

	var saved *model.MediaItem
	var err error
	if existingID > 0 {
		if err = m.store.UpdateMediaItemMetadata(ctx, existingID, incoming); err != nil {
			return nil, err
		}
		saved, err = m.store.GetMediaItem(ctx, existingID)
	} else {
		saved, err = m.store.CreateMediaItem(ctx, incoming)
	}
	if err != nil {
		return nil, err
	}

	m.syncGenresCreditsAndCollectionWithOptions(ctx, saved.ID, d.Genres, d.Credits, nil, asyncSecondaryImages)
	return saved, nil
}

func (m *Manager) syncGenresCreditsAndCollection(ctx context.Context, itemID int64, genres []scraper.GenreInfo, credits []scraper.CreditInfo, col *scraper.CollectionInfo) {
	m.syncGenresCreditsAndCollectionWithOptions(ctx, itemID, genres, credits, col, false)
}

func (m *Manager) syncGenresCreditsAndCollectionWithOptions(ctx context.Context, itemID int64, genres []scraper.GenreInfo, credits []scraper.CreditInfo, col *scraper.CollectionInfo, asyncImages bool) {
	if len(genres) > 0 {
		gModels := make([]model.Genre, 0, len(genres))
		for _, g := range genres {
			var gidPtr *int64
			if g.TMDBGenreID > 0 {
				gid := g.TMDBGenreID
				gidPtr = &gid
			}
			gModels = append(gModels, model.Genre{TMDBGenreID: gidPtr, Name: g.Name})
		}
		_ = m.store.SyncMediaGenres(ctx, itemID, gModels)
	}

	if len(credits) > 0 {
		var creditModels []model.MediaCredit
		for _, c := range credits {
			profile := ""
			if !asyncImages {
				profile = m.cacheTMDBImage(ctx, "persons", fmt.Sprintf("person_%d", c.TMDBPersonID), c.ProfilePath)
			}
			person, err := m.store.UpsertPerson(ctx, &model.Person{
				TMDBPersonID: c.TMDBPersonID,
				Name:         c.Name,
				OriginalName: c.OriginalName,
				ProfilePath:  profile,
			})
			if err != nil {
				continue
			}
			creditModels = append(creditModels, model.MediaCredit{
				MediaItemID:   itemID,
				PersonID:      person.ID,
				CreditType:    c.CreditType,
				CharacterName: c.CharacterName,
				SortOrder:     c.SortOrder,
			})
		}
		_ = m.store.ReplaceMediaCredits(ctx, itemID, creditModels)
	}

	if col != nil && col.TMDBCollectionID > 0 {
		var cPoster, cBackdrop string
		if !asyncImages {
			cPoster = m.cacheTMDBImage(ctx, "collections", fmt.Sprintf("col_%d_poster", col.TMDBCollectionID), col.PosterPath)
			cBackdrop = m.cacheTMDBImage(ctx, "collections", fmt.Sprintf("col_%d_backdrop", col.TMDBCollectionID), col.BackdropPath)
		}
		_ = m.store.UpsertCollectionAndLink(ctx, &model.Collection{
			TMDBCollectionID: col.TMDBCollectionID,
			Name:             col.Name,
			Overview:         col.Overview,
			PosterPath:       cPoster,
			BackdropPath:     cBackdrop,
		}, itemID, 0)
	}

	if asyncImages && (len(credits) > 0 || (col != nil && col.TMDBCollectionID > 0)) {
		creditsCopy := append([]scraper.CreditInfo(nil), credits...)
		var colCopy *scraper.CollectionInfo
		if col != nil {
			cp := *col
			colCopy = &cp
		}
		baseCtx := m.ctx
		if baseCtx == nil {
			baseCtx = context.WithoutCancel(ctx)
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			bgCtx, cancel := context.WithTimeout(baseCtx, 5*time.Minute)
			defer cancel()
			for _, c := range creditsCopy {
				if c.ProfilePath == "" {
					continue
				}
				profile := m.cacheTMDBImage(bgCtx, "persons", fmt.Sprintf("person_%d", c.TMDBPersonID), c.ProfilePath)
				if profile == "" {
					continue
				}
				_, _ = m.store.UpsertPerson(bgCtx, &model.Person{
					TMDBPersonID: c.TMDBPersonID,
					Name:         c.Name,
					OriginalName: c.OriginalName,
					ProfilePath:  profile,
				})
			}
			if colCopy != nil && colCopy.TMDBCollectionID > 0 {
				cPoster := m.cacheTMDBImage(bgCtx, "collections", fmt.Sprintf("col_%d_poster", colCopy.TMDBCollectionID), colCopy.PosterPath)
				cBackdrop := m.cacheTMDBImage(bgCtx, "collections", fmt.Sprintf("col_%d_backdrop", colCopy.TMDBCollectionID), colCopy.BackdropPath)
				if cPoster != "" || cBackdrop != "" {
					_ = m.store.UpsertCollectionAndLink(bgCtx, &model.Collection{
						TMDBCollectionID: colCopy.TMDBCollectionID,
						Name:             colCopy.Name,
						Overview:         colCopy.Overview,
						PosterPath:       cPoster,
						BackdropPath:     cBackdrop,
					}, itemID, 0)
				}
			}
		}()
	}
}

func (m *Manager) cacheTMDBImage(ctx context.Context, category, key, tmdbPath string) string {
	if m.imgCache == nil || tmdbPath == "" {
		return ""
	}
	size := "original"
	switch category {
	case "persons":
		size = "w500"
	case "stills":
		size = "w780"
	}
	rawURL := m.tmdb.ImageURL(tmdbPath, size)
	relKey, err := m.imgCache.EnsureDownloaded(ctx, m.tmdb.HTTPClient(), category, key, rawURL)
	if err != nil {
		return ""
	}
	return relKey
}

func nextExternalStreamIndex(streams []model.MediaStream) int {
	maxIdx := -1
	for _, st := range streams {
		if st.StreamIndex > maxIdx {
			maxIdx = st.StreamIndex
		}
	}
	return maxIdx + 1
}

func largestBDMVM2TSRel(baseRel string, files []model.BDMVFile) string {
	var bestRel string
	var bestSize int64 = -1
	for _, f := range files {
		if strings.HasSuffix(strings.ToLower(f.RelPath), ".m2ts") && f.Size > bestSize {
			bestSize = f.Size
			bestRel = f.RelPath
		}
	}
	if bestRel == "" {
		return ""
	}
	if baseRel == "" {
		return bestRel
	}
	return strings.TrimSuffix(baseRel, "/") + "/" + strings.TrimPrefix(bestRel, "/")
}

func pickPrimaryISOEntry(files []isoimg.FileEntry) *isoimg.FileEntry {
	var best *isoimg.FileEntry
	for i := range files {
		f := &files[i]
		lower := strings.ToLower(f.RelPath)
		switch strings.ToLower(path.Ext(lower)) {
		case ".m2ts", ".ts", ".vob", ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".mpg", ".mpeg":
			if best == nil || f.Size > best.Size {
				best = f
			}
		}
	}
	return best
}

func (m *Manager) probeISOPrimaryStream(ctx context.Context, drv storage.Driver, relPath string, size int64) (*probe.Result, error) {
	rs, err := drv.Open(ctx, relPath)
	if err != nil {
		return nil, err
	}
	defer rs.Close()

	if size <= 0 {
		if end, sErr := rs.Seek(0, io.SeekEnd); sErr == nil {
			size = end
		}
	}
	ra := isoimg.ReaderAtFromReadSeeker(rs)
	img, err := isoimg.Parse(ra, size)
	if err != nil {
		return nil, err
	}
	entry := pickPrimaryISOEntry(img.Files)
	if entry == nil || entry.Size <= 0 {
		return nil, errors.New("no playable video entry inside ISO")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, path.Base(entry.RelPath), time.Unix(0, 0), isoimg.OpenEntry(ra, entry))
		}),
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer srv.Close()

	probeURL := fmt.Sprintf("http://%s/%s", ln.Addr().String(), path.Base(entry.RelPath))
	return m.prober.Probe(ctx, probeURL)
}

func (m *Manager) syncExternalSubtitlesOnly(ctx context.Context, sourceID int64, extSubs []scanner.ExternalSubtitle) error {
	rows, err := m.store.DB().QueryContext(ctx, `
		SELECT stream_index, stream_type, codec, language, title, channels, is_default, is_external, rel_path
		FROM media_streams WHERE source_id = ?
		ORDER BY is_external ASC, stream_index ASC, id ASC
	`, sourceID)
	if err != nil {
		return err
	}
	var embedded []model.MediaStream
	var currentExt []model.MediaStream
	for rows.Next() {
		var st model.MediaStream
		var stype string
		var def, ext int
		if err := rows.Scan(&st.StreamIndex, &stype, &st.Codec, &st.Language, &st.Title, &st.Channels, &def, &ext, &st.RelPath); err == nil {
			st.StreamType = model.StreamType(stype)
			st.IsDefault = def == 1
			st.IsExternal = ext == 1
			if st.IsExternal {
				currentExt = append(currentExt, st)
			} else {
				embedded = append(embedded, st)
			}
		}
	}
	rows.Close()

	if externalSubtitlesEqual(currentExt, extSubs) {
		return nil
	}

	nextIdx := nextExternalStreamIndex(embedded)
	streams := make([]model.MediaStream, 0, len(embedded)+len(extSubs))
	streams = append(streams, embedded...)
	for i, s := range extSubs {
		streams = append(streams, model.MediaStream{
			StreamIndex: nextIdx + i,
			StreamType:  model.StreamSubtitle,
			Codec:       s.Codec,
			Language:    s.Language,
			Title:       s.Title,
			IsDefault:   s.IsDefault,
			IsExternal:  true,
			RelPath:     s.RelPath,
		})
	}
	return m.store.ReplaceSourceStreams(ctx, sourceID, streams)
}

func externalSubtitlesEqual(current []model.MediaStream, incoming []scanner.ExternalSubtitle) bool {
	if len(current) != len(incoming) {
		return false
	}
	for i := range incoming {
		c := current[i]
		n := incoming[i]
		if c.RelPath != n.RelPath || c.Codec != n.Codec || c.Language != n.Language || c.Title != n.Title || c.IsDefault != n.IsDefault {
			return false
		}
	}
	return true
}

func (m *Manager) searchMovieForParsed(ctx context.Context, parsed parser.ParsedMedia, relPath string) ([]scraper.SearchResult, error) {
	results, err := m.tmdb.SearchMovie(ctx, parsed.Title, parsed.Year)
	if err != nil {
		log.Printf("tmdb search movie failed (query=%q year=%d path=%s): %v", parsed.Title, parsed.Year, relPath, err)
		return nil, err
	}
	if len(results) > 0 || parsed.Code == "" {
		return results, nil
	}

	var fallbacks []string
	if strings.HasPrefix(parsed.Code, "FC2-PPV-") {
		digits := strings.TrimPrefix(parsed.Code, "FC2-PPV-")
		fallbacks = []string{"FC2 " + digits, "FC2-" + digits}
	} else {
		fallbacks = []string{
			strings.ReplaceAll(parsed.Code, "-", " "),
			strings.ReplaceAll(parsed.Code, "-", ""),
		}
	}
	for _, q := range fallbacks {
		if q == "" || q == parsed.Title {
			continue
		}
		res, fErr := m.tmdb.SearchMovie(ctx, q, 0)
		if fErr != nil {
			log.Printf("tmdb search movie fallback failed (query=%q path=%s): %v", q, relPath, fErr)
			return nil, fErr
		}
		if len(res) > 0 {
			return res, nil
		}
	}
	return results, nil
}

func stripCodeSeparators(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, " ", "")
	return s
}

func codeMatchesNormalized(qLower, tLower, origLower string) bool {
	qNorm := stripCodeSeparators(qLower)
	if qNorm == "" {
		return false
	}
	tNorm := stripCodeSeparators(tLower)
	origNorm := stripCodeSeparators(origLower)
	return strings.Contains(tNorm, qNorm) || strings.Contains(origNorm, qNorm)
}

func containsQueryWord(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	// CJK titles do not use space-separated word boundaries.
	for _, r := range needle {
		if r >= 0x4E00 && r <= 0x9FFF {
			return strings.Contains(haystack, needle)
		}
	}
	isWordChar := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
	}
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(needle)
		leftOK := pos == 0 || !isWordChar(haystack[pos-1])
		rightOK := end == len(haystack) || !isWordChar(haystack[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

func foldLatinAccents(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'à', 'á', 'â', 'ã', 'ä', 'å':
			b.WriteByte('a')
		case 'ç':
			b.WriteByte('c')
		case 'è', 'é', 'ê', 'ë':
			b.WriteByte('e')
		case 'ì', 'í', 'î', 'ï':
			b.WriteByte('i')
		case 'ñ':
			b.WriteByte('n')
		case 'ò', 'ó', 'ô', 'õ', 'ö':
			b.WriteByte('o')
		case 'ù', 'ú', 'û', 'ü':
			b.WriteByte('u')
		case 'ý', 'ÿ':
			b.WriteByte('y')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func pickBestSearchResult(results []scraper.SearchResult, query string, year int, isCatalogCode bool) *scraper.SearchResult {
	if len(results) == 0 {
		return nil
	}
	qLower := foldLatinAccents(strings.ToLower(strings.TrimSpace(query)))
	bestIdx := 0
	bestScore := -1000

	for i, r := range results {
		score := 0
		tLower := foldLatinAccents(strings.ToLower(r.Title))
		origLower := foldLatinAccents(strings.ToLower(r.OriginalTitle))
		if tLower == qLower || origLower == qLower {
			score += 50
		} else if isCatalogCode && codeMatchesNormalized(qLower, tLower, origLower) {
			score += 45
		} else if containsQueryWord(tLower, qLower) || containsQueryWord(origLower, qLower) {
			score += 20
		}
		if year > 0 && r.Year > 0 {
			diff := year - r.Year
			if diff < 0 {
				diff = -diff
			}
			if diff == 0 {
				score += 40
			} else if diff == 1 {
				score += 20
			} else {
				score -= 20
			}
		}
		// Prefer earlier TMDB popularity ordering slightly on ties.
		score -= i
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}

	if bestScore < 30 {
		return nil
	}
	return &results[bestIdx]
}

func (m *Manager) tryScrapeMovieWithMetaTube(ctx context.Context, libraryID, existingID int64, code, relPath string, status model.MatchStatus) (*model.MediaItem, bool) {
	if m.metatube == nil || !m.metatube.Enabled() {
		return nil, false
	}
	results, err := m.metatube.SearchMovie(ctx, code)
	if err != nil {
		log.Printf("metatube search failed (code=%q path=%s): %v", code, relPath, err)
		return nil, false
	}
	candidates := pickMetaTubeCandidates(results, code)
	for _, cand := range candidates {
		details, gErr := m.metatube.GetMovie(ctx, cand.ProviderID)
		if gErr != nil || details == nil || details.Title == "" {
			if gErr != nil {
				log.Printf("metatube get movie failed (pid=%q path=%s): %v", cand.ProviderID, relPath, gErr)
			}
			continue
		}
		saved, sErr := m.createOrUpdateMovieFromMetaTube(ctx, libraryID, existingID, details, status)
		if sErr == nil && saved != nil {
			return saved, true
		}
	}
	return nil, false
}

func pickMetaTubeCandidates(results []scraper.MetaTubeSearchResult, code string) []scraper.MetaTubeSearchResult {
	targetNorm := stripCodeSeparators(code)
	if targetNorm == "" {
		return nil
	}
	var exact []scraper.MetaTubeSearchResult
	for _, r := range results {
		numNorm := stripCodeSeparators(r.Number)
		if numNorm == targetNorm {
			exact = append(exact, r)
		}
	}
	return exact
}

func (m *Manager) createOrUpdateMovieFromMetaTube(ctx context.Context, libraryID, existingID int64, d *scraper.MetaTubeMovieDetails, status model.MatchStatus) (*model.MediaItem, error) {
	var poster, backdrop string
	if m.imgCache != nil {
		if data, err := m.metatube.GetMoviePrimaryPosterBytes(ctx, d.ProviderID); err == nil && len(data) > 0 {
			if key, sErr := m.imgCache.SaveBytes("posters", safeCacheKey("mt_poster_"+d.ProviderID), data); sErr == nil {
				poster = key
			}
		}
		if data, err := m.metatube.GetMovieBackdropBytes(ctx, d.ProviderID); err == nil && len(data) > 0 {
			if key, sErr := m.imgCache.SaveBytes("backdrops", safeCacheKey("mt_backdrop_"+d.ProviderID), data); sErr == nil {
				backdrop = key
			}
		}
	}

	title := strings.TrimSpace(d.Title)
	number := strings.TrimSpace(d.Number)
	if number != "" && title != "" && !strings.Contains(strings.ToUpper(title), strings.ToUpper(number)) {
		title = number + " " + title
	}
	if title == "" {
		title = number
	}
	origTitle := number
	if origTitle == "" {
		origTitle = title
	}
	sortTitle := number
	if sortTitle == "" {
		sortTitle = title
	}

	var taglineParts []string
	for _, p := range []string{d.Maker, d.Label, d.Series} {
		p = strings.TrimSpace(p)
		if p != "" {
			taglineParts = append(taglineParts, p)
		}
	}

	incoming := &model.MediaItem{
		LibraryID:     libraryID,
		ItemType:      model.ItemMovie,
		Title:         title,
		OriginalTitle: origTitle,
		SortTitle:     sortTitle,
		Overview:      strings.TrimSpace(d.Summary),
		Tagline:       strings.Join(taglineParts, " · "),
		ReleaseDate:   d.ReleaseDate,
		Year:          d.Year,
		RuntimeSec:    d.RuntimeSec,
		Rating:        d.Score,
		IMDBID:        "metatube:" + d.ProviderID,
		PosterPath:    poster,
		BackdropPath:  backdrop,
		MatchStatus:   status,
	}

	var saved *model.MediaItem
	var err error
	if existingID > 0 {
		if err = m.store.UpdateMediaItemMetadata(ctx, existingID, incoming); err != nil {
			return nil, err
		}
		saved, err = m.store.GetMediaItem(ctx, existingID)
	} else {
		saved, err = m.store.CreateMediaItem(ctx, incoming)
	}
	if err != nil {
		return nil, err
	}

	// Sync genres (without TMDB genre IDs).
	if len(d.Genres) > 0 {
		var gModels []model.Genre
		seenG := make(map[string]bool)
		for _, gName := range d.Genres {
			gName = strings.TrimSpace(gName)
			if gName == "" || seenG[gName] {
				continue
			}
			seenG[gName] = true
			gModels = append(gModels, model.Genre{Name: gName})
		}
		if len(gModels) > 0 {
			_ = m.store.SyncMediaGenres(ctx, saved.ID, gModels)
		}
	}

	// Sync actors & director with deterministic negative person IDs and best-effort avatars.
	var credits []model.MediaCredit
	seenPersons := make(map[int64]bool)
	for i, actorName := range d.Actors {
		actorName = strings.TrimSpace(actorName)
		if actorName == "" || i >= 12 {
			continue
		}
		pid := metatubePersonID(actorName)
		if seenPersons[pid] {
			continue
		}
		seenPersons[pid] = true

		pModel := &model.Person{
			TMDBPersonID: pid,
			Name:         actorName,
		}
		if m.imgCache != nil {
			aCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			details, avatarBytes, aErr := m.metatube.LookupActorAvatarAndProfile(aCtx, actorName)
			cancel()
			if aErr == nil {
				if details != nil {
					pModel.Biography = details.Summary
					pModel.Birthday = details.Birthday
					pModel.PlaceOfBirth = details.Birthplace
				}
				if len(avatarBytes) > 0 {
					if key, sErr := m.imgCache.SaveBytes("persons", fmt.Sprintf("person_mt_%d", -pid), avatarBytes); sErr == nil {
						pModel.ProfilePath = key
					}
				}
			}
		}
		person, pErr := m.store.UpsertPerson(ctx, pModel)
		if pErr != nil {
			continue
		}
		credits = append(credits, model.MediaCredit{
			MediaItemID: saved.ID,
			PersonID:    person.ID,
			CreditType:  "actor",
			SortOrder:   i,
		})
	}
	if dirName := strings.TrimSpace(d.Director); dirName != "" {
		dirPID := metatubePersonID(dirName)
		if !seenPersons[dirPID] {
			if person, pErr := m.store.UpsertPerson(ctx, &model.Person{
				TMDBPersonID: dirPID,
				Name:         dirName,
			}); pErr == nil {
				credits = append(credits, model.MediaCredit{
					MediaItemID: saved.ID,
					PersonID:    person.ID,
					CreditType:  "director",
					SortOrder:   len(credits),
				})
			}
		}
	}
	if len(credits) > 0 {
		_ = m.store.ReplaceMediaCredits(ctx, saved.ID, credits)
	}

	return saved, nil
}

func metatubePersonID(name string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(name))))
	v := int64(h.Sum64() & 0x3FFFFFFFFFFFFFFF)
	if v == 0 {
		v = 1
	}
	return -v
}

func safeCacheKey(raw string) string {
	r := strings.NewReplacer(":", "_", "/", "_", "\\", "_", "%", "_", "?", "_", "&", "_", " ", "_")
	return r.Replace(raw)
}
