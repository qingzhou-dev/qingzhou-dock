package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/qingzhou-dev/qingzhou-dock/internal/auth"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
)

func (s *Server) handleListAccessibleLibraries(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	ids, err := s.store.GetUserLibraryIDs(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	libs, err := s.store.ListLibrariesByIDs(r.Context(), ids)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if libs == nil {
		libs = []model.Library{}
	}
	writeJSON(w, http.StatusOK, libs)
}

func (s *Server) handleContinueWatching(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	libIDs, err := s.store.GetUserLibraryIDs(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit := parseIntQuery(r, "limit", 20)
	items, err := s.store.ListContinueWatching(r.Context(), u.ID, libIDs, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []repository.HomeItem{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleNextUp(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	libIDs, err := s.store.GetUserLibraryIDs(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit := parseIntQuery(r, "limit", 20)
	items, err := s.store.ListNextUp(r.Context(), u.ID, libIDs, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []repository.HomeItem{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleRecentItems(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	libIDs, err := s.store.GetUserLibraryIDs(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit := parseIntQuery(r, "limit", 20)
	items, _, err := s.store.ListMediaItems(r.Context(), repository.ItemFilter{
		LibraryIDs: libIDs,
		SortBy:     "added",
		Limit:      limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.MediaItem{}
	}
	_ = s.store.AttachUserDataToItems(r.Context(), u.ID, items)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListItems(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	allowedIDs, err := s.store.GetUserLibraryIDs(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	reqLibID := parseInt64Query(r, "library_id", 0)
	if reqLibID > 0 && !containsInt64(allowedIDs, reqLibID) {
		writeError(w, http.StatusForbidden, "没有权限访问该媒体库")
		return
	}

	var itemTypes []model.ItemType
	if rawTypes := strings.TrimSpace(r.URL.Query().Get("type")); rawTypes != "" {
		for _, t := range strings.Split(rawTypes, ",") {
			itemTypes = append(itemTypes, model.ItemType(strings.TrimSpace(t)))
		}
	}

	favParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("favorite")))
	favoriteOnly := favParam == "1" || favParam == "true" || favParam == "yes"

	items, total, err := s.store.ListMediaItems(r.Context(), repository.ItemFilter{
		UserID:       u.ID,
		LibraryIDs:   allowedIDs,
		LibraryID:    reqLibID,
		ItemTypes:    itemTypes,
		MatchStatus:  r.URL.Query().Get("match_status"),
		WatchStatus:  strings.TrimSpace(r.URL.Query().Get("watch_status")),
		FavoriteOnly: favoriteOnly,
		GenreID:      parseInt64Query(r, "genre_id", 0),
		Year:        parseIntQuery(r, "year", 0),
		Query:       r.URL.Query().Get("q"),
		SortBy:      r.URL.Query().Get("sort"),
		Limit:       parseIntQuery(r, "limit", 48),
		Offset:      parseIntQuery(r, "offset", 0),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.MediaItem{}
	}
	_ = s.store.AttachUserDataToItems(r.Context(), u.ID, items)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
	})
}

func (s *Server) handleGetItemDetail(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	detail, err := s.store.GetItemDetail(r.Context(), u.ID, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "媒体条目不存在")
		return
	}
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	if !containsInt64(allowedIDs, detail.Item.LibraryID) {
		writeError(w, http.StatusForbidden, "没有权限访问该媒体库")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleIssuePlaybackToken(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sourceID, err := strconv.ParseInt(chi.URLParam(r, "sourceId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体文件 ID")
		return
	}
	src, err := s.store.GetMediaSource(r.Context(), sourceID)
	if err != nil {
		writeError(w, http.StatusNotFound, "媒体文件来源不存在")
		return
	}
	item, err := s.store.GetMediaItem(r.Context(), src.MediaItemID)
	if err != nil {
		writeError(w, http.StatusNotFound, "所属媒体条目不存在")
		return
	}
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	if !containsInt64(allowedIDs, item.LibraryID) {
		writeError(w, http.StatusForbidden, "没有权限播放该媒体库内容")
		return
	}

	plain, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	expiresAt := time.Now().Add(24 * time.Hour)
	if err := s.store.CreatePlaybackToken(r.Context(), u.ID, sourceID, hash, expiresAt); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, u, "stream", "stream.issue_token", "source", sourceID, "success", fmt.Sprintf("expires=%s", expiresAt.Format(time.RFC3339)))
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      plain,
		"expires_at": expiresAt,
		"stream_url": fmt.Sprintf("/api/v1/stream/%d?token=%s", sourceID, plain),
	})
}

func (s *Server) handleReportProgress(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		ItemID      int64 `json:"item_id"`
		PositionSec int   `json:"position_sec"`
		DurationSec int   `json:"duration_sec"`
	}
	if err := decodeJSON(r, &req); err != nil || req.ItemID <= 0 {
		writeError(w, http.StatusBadRequest, "播放进度参数格式错误")
		return
	}
	item, err := s.store.GetMediaItem(r.Context(), req.ItemID)
	if err != nil {
		writeError(w, http.StatusNotFound, "媒体条目不存在")
		return
	}
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	if !containsInt64(allowedIDs, item.LibraryID) {
		writeError(w, http.StatusForbidden, "没有权限操作该媒体库")
		return
	}

	threshold := 0.90
	if raw, err := s.store.GetSetting(r.Context(), "watched_threshold"); err == nil {
		if parsed, pErr := strconv.ParseFloat(raw, 64); pErr == nil && parsed > 0 && parsed <= 1 {
			threshold = parsed
		}
	}

	ud, err := s.store.UpsertPlaybackProgress(r.Context(), u.ID, req.ItemID, req.PositionSec, req.DurationSec, threshold)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.traffic != nil {
		dur := req.DurationSec
		if dur <= 0 {
			dur = ud.DurationSec
		}
		if dur <= 0 {
			dur = item.RuntimeSec
		}
		s.traffic.UpdateProgress(StreamSessionInfo{
			UserID:        u.ID,
			Username:      u.Username,
			ClientIP:      extractClientIP(r),
			UserAgent:     r.UserAgent(),
			MediaItemID:   item.ID,
			Title:         item.Title,
			OriginalTitle: item.OriginalTitle,
			ItemType:      string(item.ItemType),
			SeasonNumber:  item.SeasonNumber,
			EpisodeNumber: item.EpisodeNumber,
			DurationSec:   dur,
		}, ud.PositionSec, dur)
	}
	writeJSON(w, http.StatusOK, ud)
}

func (s *Server) handleSetWatched(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	var req struct {
		Watched bool `json:"watched"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := s.store.SetWatched(r.Context(), u.ID, id, req.Watched); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"watched": req.Watched})
}

func (s *Server) handleSetFavorite(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	var req struct {
		Favorite bool `json:"favorite"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := s.store.SetFavorite(r.Context(), u.ID, id, req.Favorite); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"favorite": req.Favorite})
}

func (s *Server) handleListGenres(w http.ResponseWriter, r *http.Request) {
	genres, err := s.store.ListGenres(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, genres)
}

func (s *Server) handleListCollections(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	cols, err := s.store.ListCollections(r.Context(), allowedIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cols)
}

func (s *Server) handleGetCollectionDetail(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的合集 ID")
		return
	}
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	col, items, err := s.store.GetCollectionDetail(r.Context(), id, allowedIDs)
	if err != nil {
		writeError(w, http.StatusNotFound, "合集不存在")
		return
	}
	if items == nil {
		items = []model.MediaItem{}
	}
	_ = s.store.AttachUserDataToItems(r.Context(), u.ID, items)
	writeJSON(w, http.StatusOK, map[string]any{
		"collection": col,
		"items":      items,
	})
}

func (s *Server) handleListPersons(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	items, total, err := s.store.ListPersons(
		r.Context(),
		allowedIDs,
		r.URL.Query().Get("q"),
		parseIntQuery(r, "limit", 48),
		parseIntQuery(r, "offset", 0),
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
	})
}

func (s *Server) handleGetPersonDetail(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的演职员 ID")
		return
	}
	allowedIDs, _ := s.store.GetUserLibraryIDs(r.Context(), u)
	person, items, err := s.store.GetPersonDetail(r.Context(), id, allowedIDs)
	if err != nil {
		writeError(w, http.StatusNotFound, "演职员信息不存在")
		return
	}
	if items == nil {
		items = []model.MediaItem{}
	}
	_ = s.store.AttachUserDataToItems(r.Context(), u.ID, items)
	writeJSON(w, http.StatusOK, map[string]any{
		"person": person,
		"items":  items,
	})
}

func parseIntQuery(r *http.Request, key string, fallback int) int {
	val := strings.TrimSpace(r.URL.Query().Get(key))
	if val == "" {
		return fallback
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return fallback
	}
	return n
}

func parseInt64Query(r *http.Request, key string, fallback int64) int64 {
	val := strings.TrimSpace(r.URL.Query().Get(key))
	if val == "" {
		return fallback
	}
	n, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return fallback
	}
	return n
}

func containsInt64(slice []int64, target int64) bool {
	for _, v := range slice {
		if v == target {
			return true
		}
	}
	return false
}
