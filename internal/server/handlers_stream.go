package server

import (
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/qingzhou-dev/qingzhou-dock/internal/auth"
	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/storage"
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
		writeError(w, http.StatusBadRequest, "invalid source id")
		return
	}
	src, user, ok := s.authorizeSourceStream(r, sourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid playback token or unauthorized")
		return
	}

	// Plan B for BDMV: expose the BDMV internal file manifest & streaming URLs for native clients.
	if src.SourceType == model.SourceBDMV {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		type bdmvEntry struct {
			RelPath string `json:"rel_path"`
			Size    int64  `json:"size"`
			URL     string `json:"url"`
		}
		entries := make([]bdmvEntry, 0, len(src.BDMVFiles))
		for _, f := range src.BDMVFiles {
			u := fmt.Sprintf("/api/v1/stream/%d/bdmv/%s", src.ID, strings.TrimPrefix(f.RelPath, "/"))
			if tok != "" {
				u += "?token=" + url.QueryEscape(tok)
			}
			entries = append(entries, bdmvEntry{
				RelPath: f.RelPath,
				Size:    f.Size,
				URL:     u,
			})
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

func (s *Server) handleStreamBDMVFile(w http.ResponseWriter, r *http.Request) {
	sourceID, err := strconv.ParseInt(chi.URLParam(r, "sourceId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid source id")
		return
	}
	src, user, ok := s.authorizeSourceStream(r, sourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if src.SourceType != model.SourceBDMV {
		writeError(w, http.StatusBadRequest, "source is not a BDMV folder")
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
		writeError(w, http.StatusNotFound, "bdmv file not found")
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
		writeError(w, http.StatusBadRequest, "invalid stream id")
		return
	}
	st, err := s.store.GetMediaStream(r.Context(), streamID)
	if err != nil || !st.IsExternal || st.RelPath == "" {
		writeError(w, http.StatusNotFound, "external subtitle not found")
		return
	}
	src, _, ok := s.authorizeSourceStream(r, st.SourceID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.serveDriverFile(w, r, src.MountID, st.RelPath, src.MtimeUnix, "")
}

func (s *Server) serveDriverFile(w http.ResponseWriter, r *http.Request, mountID int64, relPath string, mtimeUnix int64, sessionKey string) {
	mount, err := s.store.GetMount(r.Context(), mountID)
	if err != nil {
		writeError(w, http.StatusNotFound, "storage mount not found")
		return
	}
	drv, err := storage.NewDriver(*mount)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
		writeError(w, http.StatusNotFound, "media file not found on storage")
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
		writeError(w, http.StatusNotFound, "image not found")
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
	case ".avi":
		return "video/x-msvideo"
	case ".iso":
		return "application/x-iso9660-image"
	case ".srt":
		return "application/x-subrip; charset=utf-8"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".ass", ".ssa":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
