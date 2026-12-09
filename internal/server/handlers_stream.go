package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/qingzhou-dev/qingzhou-dock/internal/auth"
	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/isoimg"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/storage"
	"github.com/saintfish/chardet"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

func (s *Server) authorizeSourceStream(r *http.Request, sourceID int64) (*model.MediaSource, *model.User, bool) {
	src, err := s.store.GetMediaSource(r.Context(), sourceID)
	if err != nil {
		return nil, nil, false
	}

	if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
		if userID, err := s.store.ValidatePlaybackToken(r.Context(), auth.HashToken(tok), sourceID); err == nil {
			user, uErr := s.store.GetUserByID(r.Context(), userID)
			if uErr != nil || user == nil {
				user = &model.User{ID: userID}
			}
			return src, user, true
		}
	}

	if jwtStr := extractBearerOrQueryToken(r); jwtStr != "" {
		claims, err := auth.ParseJWT(s.jwtSecret, jwtStr)
		if err != nil {
			return nil, nil, false
		}
		user, err := s.store.GetUserByID(r.Context(), claims.UserID)
		if err != nil || !user.IsActive {
			return nil, nil, false
		}
		item, err := s.store.GetMediaItem(r.Context(), src.MediaItemID)
		if err != nil {
			return nil, nil, false
		}
		allowed, _ := s.store.GetUserLibraryIDs(r.Context(), user)
		if containsInt64(allowed, item.LibraryID) {
			return src, user, true
		}
	}

	return nil, nil, false
}

func (s *Server) buildStreamSessionInfo(r *http.Request, user *model.User, src *model.MediaSource) StreamSessionInfo {
	var uid int64
	var username string
	if user != nil {
		uid = user.ID
		username = user.Username
	}
	info := StreamSessionInfo{
		UserID:     uid,
		Username:   username,
		ClientIP:   extractClientIP(r),
		UserAgent:  r.UserAgent(),
		SourceID:   src.ID,
		RelPath:    src.RelPath,
		VideoCodec: src.VideoCodec,
		FileSize:   src.FileSize,
	}
	if src.Width > 0 && src.Height > 0 {
		info.Resolution = fmt.Sprintf("%dx%d", src.Width, src.Height)
	}
	if src.DurationSec > 0 {
		info.DurationSec = src.DurationSec
	}
	if src.MediaItemID > 0 {
		info.MediaItemID = src.MediaItemID
		if item, err := s.store.GetMediaItem(r.Context(), src.MediaItemID); err == nil && item != nil {
			info.Title = item.Title
			info.OriginalTitle = item.OriginalTitle
			info.ItemType = string(item.ItemType)
			info.SeasonNumber = item.SeasonNumber
			info.EpisodeNumber = item.EpisodeNumber
			if info.DurationSec == 0 && item.RuntimeSec > 0 {
				info.DurationSec = item.RuntimeSec
			}
		}
	}
	return info
}

func (s *Server) handleStreamSource(w http.ResponseWriter, r *http.Request) {
	sourceID, err := strconv.ParseInt(chi.URLParam(r, "sourceId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体文件 ID")
		return
	}
	src, user, ok := s.authorizeSourceStream(r, sourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "播放令牌无效、已过期或无访问权限")
		return
	}

	// Plan B for BDMV & ISO: expose internal file manifest & Range-streamable URLs for native clients.
	if src.SourceType == model.SourceBDMV || src.SourceType == model.SourceISO {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		type discEntry struct {
			RelPath string `json:"rel_path"`
			Size    int64  `json:"size"`
			URL     string `json:"url"`
		}

		var entries []discEntry
		if src.SourceType == model.SourceBDMV {
			entries = make([]discEntry, 0, len(src.BDMVFiles))
			for _, f := range src.BDMVFiles {
				u := fmt.Sprintf("/api/v1/stream/%d/bdmv/%s", src.ID, escapePathSegments(f.RelPath))
				if tok != "" {
					u += "?token=" + url.QueryEscape(tok)
				}
				entries = append(entries, discEntry{
					RelPath: f.RelPath,
					Size:    f.Size,
					URL:     u,
				})
			}
		} else {
			img, _, _, isoErr := s.loadISOImage(r.Context(), src)
			if isoErr != nil {
				writeError(w, http.StatusUnprocessableEntity, "无法解析该 ISO 光盘镜像（可能已加密或格式不受支持）")
				return
			}
			entries = make([]discEntry, 0, len(img.Files))
			for _, f := range img.Files {
				u := fmt.Sprintf("/api/v1/stream/%d/iso/%s", src.ID, escapePathSegments(f.RelPath))
				if tok != "" {
					u += "?token=" + url.QueryEscape(tok)
				}
				entries = append(entries, discEntry{
					RelPath: f.RelPath,
					Size:    f.Size,
					URL:     u,
				})
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"source_id":   src.ID,
			"source_type": src.SourceType,
			"rel_path":    src.RelPath,
			"files":       entries,
		})
		return
	}

	sessKey := s.traffic.BeginStream(s.buildStreamSessionInfo(r, user, src))
	defer s.traffic.EndStream(sessKey)
	s.serveDriverFile(w, r, src.MountID, src.RelPath, src.MtimeUnix, sessKey)
}

func escapePathSegments(rel string) string {
	trimmed := strings.TrimPrefix(rel, "/")
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func (s *Server) loadISOImage(ctx context.Context, src *model.MediaSource) (*isoimg.DiscImage, storage.Driver, time.Time, error) {
	mount, err := s.store.GetMount(ctx, src.MountID)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	drv, err := storage.NewDriver(*mount)
	if err != nil {
		return nil, nil, time.Time{}, err
	}

	modTime := time.Unix(src.MtimeUnix, 0)
	if src.MtimeUnix <= 0 {
		if info, sErr := drv.Stat(ctx, src.RelPath); sErr == nil {
			modTime = info.ModTime
		}
	}

	cacheKey := fmt.Sprintf("%d:%d:%d", src.ID, src.MtimeUnix, src.FileSize)
	if s.isoCache != nil {
		s.isoCacheMu.RLock()
		cached, ok := s.isoCache[cacheKey]
		s.isoCacheMu.RUnlock()
		if ok && cached != nil {
			return cached, drv, modTime, nil
		}
	}

	rs, err := drv.Open(ctx, src.RelPath)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	defer rs.Close()

	size := src.FileSize
	if size <= 0 {
		if end, sErr := rs.Seek(0, io.SeekEnd); sErr == nil {
			size = end
		}
	}
	img, err := isoimg.Parse(isoimg.ReaderAtFromReadSeeker(rs), size)
	if err != nil {
		return nil, nil, time.Time{}, err
	}

	if s.isoCache != nil {
		s.isoCacheMu.Lock()
		if len(s.isoCache) >= 64 {
			s.isoCache = make(map[string]*isoimg.DiscImage)
		}
		s.isoCache[cacheKey] = img
		s.isoCacheMu.Unlock()
	}
	return img, drv, modTime, nil
}

func (s *Server) handleStreamISOFile(w http.ResponseWriter, r *http.Request) {
	sourceID, err := strconv.ParseInt(chi.URLParam(r, "sourceId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体文件 ID")
		return
	}
	src, user, ok := s.authorizeSourceStream(r, sourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	if src.SourceType != model.SourceISO {
		writeError(w, http.StatusBadRequest, "该媒体文件不是 ISO 光盘镜像")
		return
	}

	subRel := strings.TrimPrefix(path.Clean("/"+chi.URLParam(r, "*")), "/")
	img, drv, modTime, err := s.loadISOImage(r.Context(), src)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "无法解析该 ISO 光盘镜像")
		return
	}
	entry, found := img.FindFile(subRel)
	if !found {
		writeError(w, http.StatusNotFound, "ISO 镜像中未找到该内部文件")
		return
	}

	rs, err := drv.Open(r.Context(), src.RelPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "存储中未找到该 ISO 镜像文件")
		return
	}
	defer rs.Close()

	sessKey := s.traffic.BeginStream(s.buildStreamSessionInfo(r, user, src))
	defer s.traffic.EndStream(sessKey)

	w.Header().Set("Content-Type", contentTypeForExt(path.Ext(entry.RelPath)))
	targetWriter := http.ResponseWriter(w)
	if sessKey != "" && s.traffic != nil {
		targetWriter = &countingResponseWriter{
			ResponseWriter: w,
			onWrite: func(n uint64) {
				s.traffic.RecordStreamBytes(sessKey, n)
			},
		}
	}
	entryRS := isoimg.OpenEntry(isoimg.ReaderAtFromReadSeeker(rs), entry)
	http.ServeContent(targetWriter, r, path.Base(entry.RelPath), modTime, entryRS)
}

func (s *Server) handleStreamBDMVFile(w http.ResponseWriter, r *http.Request) {
	sourceID, err := strconv.ParseInt(chi.URLParam(r, "sourceId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体文件 ID")
		return
	}
	src, user, ok := s.authorizeSourceStream(r, sourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	if src.SourceType != model.SourceBDMV {
		writeError(w, http.StatusBadRequest, "该媒体文件不是蓝光原盘 (BDMV) 目录")
		return
	}

	subRel := strings.TrimPrefix(path.Clean("/"+chi.URLParam(r, "*")), "/")
	allowed := false
	for _, f := range src.BDMVFiles {
		if f.RelPath == subRel {
			allowed = true
			break
		}
	}
	if !allowed {
		writeError(w, http.StatusNotFound, "蓝光原盘文件不存在")
		return
	}

	fullRel := strings.TrimSuffix(src.RelPath, "/") + "/" + subRel
	if src.RelPath == "" {
		fullRel = subRel
	}
	sessKey := s.traffic.BeginStream(s.buildStreamSessionInfo(r, user, src))
	defer s.traffic.EndStream(sessKey)
	s.serveDriverFile(w, r, src.MountID, fullRel, src.MtimeUnix, sessKey)
}

func (s *Server) handleDownloadSubtitle(w http.ResponseWriter, r *http.Request) {
	streamID, err := strconv.ParseInt(chi.URLParam(r, "streamId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的字幕流 ID")
		return
	}
	st, err := s.store.GetMediaStream(r.Context(), streamID)
	if err != nil || !st.IsExternal || st.RelPath == "" {
		writeError(w, http.StatusNotFound, "外挂字幕文件不存在")
		return
	}
	src, _, ok := s.authorizeSourceStream(r, st.SourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "未授权访问")
		return
	}

	baseName := path.Base(st.RelPath)
	if disp := mime.FormatMediaType("inline", map[string]string{"filename": baseName}); disp != "" {
		w.Header().Set("Content-Disposition", disp)
	}

	if isTextSubtitleExt(path.Ext(st.RelPath)) {
		s.serveTextSubtitle(w, r, src.MountID, st.RelPath, src.MtimeUnix)
		return
	}
	s.serveDriverFile(w, r, src.MountID, st.RelPath, src.MtimeUnix, "")
}

func isTextSubtitleExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".srt", ".ass", ".ssa", ".vtt":
		return true
	default:
		return false
	}
}

func (s *Server) serveTextSubtitle(w http.ResponseWriter, r *http.Request, mountID int64, relPath string, mtimeUnix int64) {
	mount, err := s.store.GetMount(r.Context(), mountID)
	if err != nil {
		writeError(w, http.StatusNotFound, "存储挂载点不存在")
		return
	}
	drv, err := storage.NewDriver(*mount)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if mount.RedirectEnabled {
		if directURL, ok, err := drv.DirectURL(r.Context(), relPath); err == nil && ok && directURL != "" {
			http.Redirect(w, r, directURL, http.StatusFound)
			return
		}
	}

	rs, err := drv.Open(r.Context(), relPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "存储中未找到该字幕文件")
		return
	}
	defer rs.Close()

	modTime := time.Unix(mtimeUnix, 0)
	if info, sErr := drv.Stat(r.Context(), relPath); sErr == nil {
		modTime = info.ModTime
	}

	// Read up to 32 MiB to normalize legacy GBK/GB18030/Big5/UTF-16 subtitles into UTF-8.
	const maxTextSubtitleBytes = 32 * 1024 * 1024
	raw, err := io.ReadAll(io.LimitReader(rs, maxTextSubtitleBytes+1))
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if len(raw) > maxTextSubtitleBytes {
		_, _ = rs.Seek(0, io.SeekStart)
		w.Header().Set("Content-Type", contentTypeForExt(path.Ext(relPath)))
		http.ServeContent(w, r, path.Base(relPath), modTime, rs)
		return
	}

	normalized := normalizeSubtitleToUTF8(raw)
	w.Header().Set("Content-Type", contentTypeForExt(path.Ext(relPath)))
	http.ServeContent(w, r, path.Base(relPath), modTime, bytes.NewReader(normalized))
}

func normalizeSubtitleToUTF8(raw []byte) []byte {
	if len(raw) == 0 {
		return raw
	}
	// Strip UTF-8 BOM if present and content is already valid UTF-8.
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		trimmed := raw[3:]
		if utf8.Valid(trimmed) {
			return trimmed
		}
	}
	// Detect UTF-16 LE / BE BOM explicitly before utf8.Valid check.
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) {
		dec := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder()
		if out, err := dec.Bytes(raw); err == nil && utf8.Valid(out) {
			return out
		}
	}
	if utf8.Valid(raw) {
		return raw
	}

	if res, err := chardet.NewTextDetector().DetectBest(raw); err == nil && res != nil {
		cs := strings.ToLower(res.Charset)
		switch {
		case strings.Contains(cs, "gb"), strings.Contains(cs, "hz"):
			if out, dErr := simplifiedchinese.GB18030.NewDecoder().Bytes(raw); dErr == nil && utf8.Valid(out) {
				return out
			}
		case strings.Contains(cs, "big5"):
			if out, dErr := traditionalchinese.Big5.NewDecoder().Bytes(raw); dErr == nil && utf8.Valid(out) {
				return out
			}
		case strings.Contains(cs, "shift"), strings.Contains(cs, "sjis"):
			if out, dErr := japanese.ShiftJIS.NewDecoder().Bytes(raw); dErr == nil && utf8.Valid(out) {
				return out
			}
		case strings.Contains(cs, "euc-jp"):
			if out, dErr := japanese.EUCJP.NewDecoder().Bytes(raw); dErr == nil && utf8.Valid(out) {
				return out
			}
		case strings.Contains(cs, "utf-16le"):
			if out, dErr := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder().Bytes(raw); dErr == nil && utf8.Valid(out) {
				return out
			}
		case strings.Contains(cs, "utf-16be"):
			if out, dErr := unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder().Bytes(raw); dErr == nil && utf8.Valid(out) {
				return out
			}
		}
	}

	// Fallback to GB18030 (superset of GBK/GB2312) for Chinese subtitle files.
	if out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw); err == nil && utf8.Valid(out) {
		return out
	}
	return raw
}

func (s *Server) serveDriverFile(w http.ResponseWriter, r *http.Request, mountID int64, relPath string, mtimeUnix int64, sessionKey string) {
	mount, err := s.store.GetMount(r.Context(), mountID)
	if err != nil {
		writeError(w, http.StatusNotFound, "存储挂载点不存在")
		return
	}
	drv, err := storage.NewDriver(*mount)
	if err != nil {
		writeInternalError(w, err)
		return
	}

	if mount.RedirectEnabled {
		if directURL, ok, err := drv.DirectURL(r.Context(), relPath); err == nil && ok && directURL != "" {
			http.Redirect(w, r, directURL, http.StatusFound)
			return
		}
	}

	rs, err := drv.Open(r.Context(), relPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "存储中未找到该媒体文件")
		return
	}
	defer rs.Close()

	modTime := time.Unix(mtimeUnix, 0)
	if mtimeUnix <= 0 {
		if info, sErr := drv.Stat(r.Context(), relPath); sErr == nil {
			modTime = info.ModTime
		}
	}
	w.Header().Set("Content-Type", contentTypeForExt(path.Ext(relPath)))
	targetWriter := w
	if sessionKey != "" && s.traffic != nil {
		targetWriter = &countingResponseWriter{
			ResponseWriter: w,
			onWrite: func(n uint64) {
				s.traffic.RecordStreamBytes(sessionKey, n)
			},
		}
	}
	http.ServeContent(targetWriter, r, path.Base(relPath), modTime, rs)
}

func (s *Server) handleServeImage(w http.ResponseWriter, r *http.Request) {
	category := chi.URLParam(r, "category")
	key := chi.URLParam(r, "key")
	size := imagecache.Size(strings.ToLower(r.URL.Query().Get("size")))
	if size != imagecache.SizeOrig && size != imagecache.SizeMedium && size != imagecache.SizeThumb {
		size = imagecache.SizeThumb
	}

	relKey := category + "/" + key
	filePath, ok := s.imgCache.ResolveExisting(relKey, size)
	if !ok {
		writeError(w, http.StatusNotFound, "图片不存在")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, filePath)
}

func contentTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".ts", ".m2ts":
		return "video/mp2t"
	case ".vob", ".mpg", ".mpeg":
		return "video/mpeg"
	case ".avi":
		return "video/x-msvideo"
	case ".iso":
		return "application/x-iso9660-image"
	case ".srt":
		return "application/x-subrip; charset=utf-8"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".ass", ".ssa":
		return "text/x-ssa; charset=utf-8"
	case ".idx":
		return "text/plain; charset=utf-8"
	case ".sup":
		return "application/x-pgs"
	default:
		return "application/octet-stream"
	}
}
