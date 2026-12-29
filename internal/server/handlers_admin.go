package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/qingzhou-dev/qingzhou-dock/internal/auth"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/qingzhou-dev/qingzhou-dock/internal/storage"
	"github.com/qingzhou-dev/qingzhou-dock/internal/sysinfo"
)

// --- Storage Mounts ---

func (s *Server) handleAdminListMounts(w http.ResponseWriter, r *http.Request) {
	mounts, err := s.store.ListMounts(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if mounts == nil {
		mounts = []model.StorageMount{}
	}
	writeJSON(w, http.StatusOK, mounts)
}

func (s *Server) handleAdminCreateMount(w http.ResponseWriter, r *http.Request) {
	var req model.StorageMount
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "存储挂载参数格式错误")
		return
	}
	if req.DriverType == "" {
		req.DriverType = model.DriverLocal
	}
	if _, err := storage.NewDriver(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreateMount(r.Context(), &req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "storage", "mount.create", "mount", created.ID, "success", fmt.Sprintf("name=%s, driver=%s, path=%s", created.Name, created.DriverType, created.BasePath))
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateMount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的存储挂载 ID")
		return
	}
	var req model.StorageMount
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "存储挂载参数格式错误")
		return
	}
	req.ID = id
	if err := s.store.UpdateMount(r.Context(), &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, _ := s.store.GetMount(r.Context(), id)
	s.recordAudit(r, nil, "storage", "mount.update", "mount", id, "success", fmt.Sprintf("name=%s, driver=%s", req.Name, req.DriverType))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteMount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的存储挂载 ID")
		return
	}
	if err := s.store.DeleteMount(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "storage", "mount.delete", "mount", id, "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Libraries ---

func (s *Server) handleAdminListLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.store.ListLibraries(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if libs == nil {
		libs = []model.Library{}
	}
	writeJSON(w, http.StatusOK, libs)
}

func (s *Server) handleAdminCreateLibrary(w http.ResponseWriter, r *http.Request) {
	var req model.Library
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "媒体库参数格式错误")
		return
	}
	created, err := s.store.CreateLibrary(r.Context(), &req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.tasks.ReloadCron()
	s.tasks.SyncWatcher()
	s.recordAudit(r, nil, "library", "library.create", "library", created.ID, "success", fmt.Sprintf("name=%s, media_type=%s", created.Name, created.MediaType))
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体库 ID")
		return
	}
	var req model.Library
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "媒体库参数格式错误")
		return
	}
	req.ID = id
	if err := s.store.UpdateLibrary(r.Context(), &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.tasks.ReloadCron()
	s.tasks.SyncWatcher()
	updated, _ := s.store.GetLibrary(r.Context(), id)
	s.recordAudit(r, nil, "library", "library.update", "library", id, "success", fmt.Sprintf("name=%s, media_type=%s", req.Name, req.MediaType))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体库 ID")
		return
	}
	if err := s.store.DeleteLibrary(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.tasks.ReloadCron()
	s.tasks.SyncWatcher()
	s.recordAudit(r, nil, "library", "library.delete", "library", id, "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleAdminScanLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体库 ID")
		return
	}
	lib, err := s.store.GetLibrary(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "媒体库不存在")
		return
	}
	force := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "true") || strings.TrimSpace(r.URL.Query().Get("force")) == "1"
	tk, err := s.tasks.EnqueueLibraryRescan(r.Context(), id, force)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	action := "library.scan"
	if force {
		action = "library.rescrape"
	}
	s.recordAudit(r, nil, "library", action, "library", id, "success", fmt.Sprintf("name=%s, task_id=%d, force=%v", lib.Name, tk.ID, force))
	writeJSON(w, http.StatusAccepted, tk)
}

// --- Unmatched, TMDB Search, Reidentify & Manual Edit ---

func (s *Server) handleAdminListUnmatched(w http.ResponseWriter, r *http.Request) {
	libs, err := s.store.ListLibraries(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	var allLibIDs []int64
	for _, l := range libs {
		allLibIDs = append(allLibIDs, l.ID)
	}
	items, total, err := s.store.ListMediaItems(r.Context(), repository.ItemFilter{
		LibraryIDs:  allLibIDs,
		MatchStatus: string(model.MatchUnmatched),
		Limit:       parseIntQuery(r, "limit", 100),
		Offset:      parseIntQuery(r, "offset", 0),
	})
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if items == nil {
		items = []model.MediaItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) handleAdminSearchTMDB(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "请提供搜索关键词 q")
		return
	}
	year := parseIntQuery(r, "year", 0)
	var includeAdult *bool
	if raw := strings.TrimSpace(r.URL.Query().Get("include_adult")); raw != "" {
		b := strings.EqualFold(raw, "true") || raw == "1"
		includeAdult = &b
	}
	mediaType := strings.ToLower(r.URL.Query().Get("type"))
	if mediaType == "tv" || mediaType == "anime" {
		res, err := s.tmdb.SearchTVOpts(r.Context(), q, year, includeAdult)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	res, err := s.tmdb.SearchMovieOpts(r.Context(), q, year, includeAdult)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminSearchMetaTube(w http.ResponseWriter, r *http.Request) {
	if s.metatube == nil {
		writeError(w, http.StatusServiceUnavailable, "MetaTube 引擎未初始化")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "请提供搜索关键词 q")
		return
	}
	res, err := s.metatube.SearchMovie(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if res == nil {
		res = []scraper.MetaTubeSearchResult{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminPreviewMetaTubeImage(w http.ResponseWriter, r *http.Request) {
	if s.metatube == nil {
		writeError(w, http.StatusServiceUnavailable, "MetaTube 引擎未初始化")
		return
	}
	pid := strings.TrimSpace(r.URL.Query().Get("pid"))
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		writeError(w, http.StatusBadRequest, "请提供图片地址")
		return
	}
	data, ct, err := s.metatube.FetchRawImage(r.Context(), pid, rawURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "image/jpeg")
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(data)
}

func (s *Server) handleAdminReidentifyItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	var req struct {
		TMDBID     int64  `json:"tmdb_id"`
		MetaTubeID string `json:"metatube_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "重新识别参数格式错误")
		return
	}
	mtID := strings.TrimSpace(req.MetaTubeID)
	if mtID != "" {
		updated, rErr := s.tasks.ReidentifyItemByMetaTube(r.Context(), id, mtID)
		if rErr != nil {
			s.recordAudit(r, nil, "media", "media.reidentify", "media_item", id, "failed", fmt.Sprintf("metatube_id=%s, err=%s", mtID, rErr.Error()))
			writeError(w, http.StatusBadGateway, rErr.Error())
			return
		}
		s.recordAudit(r, nil, "media", "media.reidentify", "media_item", id, "success", fmt.Sprintf("title=%s, metatube_id=%s", updated.Title, mtID))
		writeJSON(w, http.StatusOK, updated)
		return
	}
	if req.TMDBID <= 0 {
		writeError(w, http.StatusBadRequest, "请提供有效的 TMDB ID 或 MetaTube ID")
		return
	}
	updated, err := s.tasks.ReidentifyItem(r.Context(), id, req.TMDBID)
	if err != nil {
		s.recordAudit(r, nil, "media", "media.reidentify", "media_item", id, "failed", fmt.Sprintf("tmdb_id=%d, err=%s", req.TMDBID, err.Error()))
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "media", "media.reidentify", "media_item", id, "success", fmt.Sprintf("title=%s, tmdb_id=%d", updated.Title, req.TMDBID))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminUpdateItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	var req struct {
		Title         string   `json:"title"`
		OriginalTitle string   `json:"original_title"`
		Overview      string   `json:"overview"`
		ReleaseDate   string   `json:"release_date"`
		Year          int      `json:"year"`
		LockedFields  []string `json:"locked_fields"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := s.store.UpdateMediaItemManual(r.Context(), id, req.Title, req.OriginalTitle, req.Overview, req.ReleaseDate, req.Year, req.LockedFields); err != nil {
		writeInternalError(w, err)
		return
	}
	item, _ := s.store.GetMediaItem(r.Context(), id)
	s.recordAudit(r, nil, "media", "media.update", "media_item", id, "success", fmt.Sprintf("title=%s", req.Title))
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleAdminMarkItemLocal(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	updated, err := s.tasks.MarkItemLocal(r.Context(), id)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	s.recordAudit(r, nil, "media", "media.mark_local", "media_item", id, "success", fmt.Sprintf("title=%s", updated.Title))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminUploadItemPoster(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的媒体条目 ID")
		return
	}
	if _, err := s.store.GetMediaItem(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "媒体条目不存在")
		return
	}
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "上传表单格式错误")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "请选择要上传的文件")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, 10<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取上传文件失败")
		return
	}
	relKey, err := s.imgCache.SaveBytes("posters", fmt.Sprintf("custom_%d", id), data)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if err := s.store.SetMediaItemPoster(r.Context(), id, relKey, true); err != nil {
		writeInternalError(w, err)
		return
	}
	updated, _ := s.store.GetMediaItem(r.Context(), id)
	s.recordAudit(r, nil, "media", "media.upload_poster", "media_item", id, "success", fmt.Sprintf("bytes=%d", len(data)))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminRefreshPerson(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的演职员 ID")
		return
	}
	updated, err := s.tasks.RefreshPerson(r.Context(), id)
	if err != nil {
		s.recordAudit(r, nil, "media", "person.refresh", "person", id, "failed", err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "media", "person.refresh", "person", id, "success", fmt.Sprintf("name=%s", updated.Name))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminPreviewTMDBImage(w http.ResponseWriter, r *http.Request) {
	imgPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if imgPath == "" || strings.Contains(imgPath, "..") {
		writeError(w, http.StatusBadRequest, "无效的图片路径")
		return
	}
	rawURL := s.tmdb.ImageURL(imgPath, "w300")
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp, err := s.tmdb.HTTPClient().Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeError(w, resp.StatusCode, "TMDB 图片暂时无法访问")
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 10*1024*1024))
}

// --- RBAC: Roles, Users & Permissions ---

func (s *Server) handleAdminListRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := s.store.ListRoles(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if roles == nil {
		roles = []model.Role{}
	}
	writeJSON(w, http.StatusOK, roles)
}

func (s *Server) handleAdminCreateRole(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string  `json:"name"`
		Description  string  `json:"description"`
		IsAdmin      bool    `json:"is_admin"`
		AllLibraries bool    `json:"all_libraries"`
		LibraryIDs   []int64 `json:"library_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "角色参数格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "请填写角色名称")
		return
	}
	created, err := s.store.CreateRole(r.Context(), &model.Role{
		Name:         req.Name,
		Description:  strings.TrimSpace(req.Description),
		IsAdmin:      req.IsAdmin,
		AllLibraries: req.AllLibraries,
		LibraryIDs:   req.LibraryIDs,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "rbac", "role.create", "role", created.ID, "success", fmt.Sprintf("name=%s, is_admin=%v, all_libraries=%v", created.Name, created.IsAdmin, created.AllLibraries))
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateRole(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的角色 ID")
		return
	}
	var req struct {
		Name         string  `json:"name"`
		Description  string  `json:"description"`
		IsAdmin      bool    `json:"is_admin"`
		AllLibraries bool    `json:"all_libraries"`
		LibraryIDs   []int64 `json:"library_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "角色参数格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "请填写角色名称")
		return
	}
	err = s.store.UpdateRole(r.Context(), &model.Role{
		ID:           id,
		Name:         req.Name,
		Description:  strings.TrimSpace(req.Description),
		IsAdmin:      req.IsAdmin,
		AllLibraries: req.AllLibraries,
		LibraryIDs:   req.LibraryIDs,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, _ := s.store.GetRole(r.Context(), id)
	s.recordAudit(r, nil, "rbac", "role.update", "role", id, "success", fmt.Sprintf("name=%s, is_admin=%v, all_libraries=%v", req.Name, req.IsAdmin, req.AllLibraries))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteRole(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的角色 ID")
		return
	}
	if err := s.store.DeleteRole(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "rbac", "role.delete", "role", id, "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	type userWithPerms struct {
		model.User
		IsAdmin    bool    `json:"is_admin"`
		LibraryIDs []int64 `json:"library_ids"`
	}
	out := make([]userWithPerms, 0, len(users))
	for i := range users {
		ids, _ := s.store.GetUserLibraryIDs(r.Context(), &users[i])
		if ids == nil {
			ids = []int64{}
		}
		isAdmin, _ := s.store.IsUserAdmin(r.Context(), users[i].ID)
		out = append(out, userWithPerms{User: users[i], IsAdmin: isAdmin, LibraryIDs: ids})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string         `json:"username"`
		Password string         `json:"password"`
		Role     model.UserRole `json:"role"`
		RoleIDs  []int64        `json:"role_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "用户参数格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "请填写用户名，且密码长度至少为 6 位")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	var u *model.User
	if len(req.RoleIDs) > 0 {
		u, err = s.store.CreateUserWithRoles(r.Context(), req.Username, hash, req.RoleIDs)
	} else {
		if req.Role != model.RoleAdmin {
			req.Role = model.RoleUser
		}
		u, err = s.store.CreateUser(r.Context(), req.Username, hash, req.Role)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "rbac", "user.create", "user", u.ID, "success", fmt.Sprintf("username=%s, role_ids=%v", u.Username, req.RoleIDs))
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的用户 ID")
		return
	}
	var req struct {
		IsActive bool    `json:"is_active"`
		Password string  `json:"password"`
		RoleIDs  []int64 `json:"role_ids"`
		HasRoles bool    `json:"has_roles"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	var pwHash string
	if req.Password != "" {
		if len(req.Password) < 6 {
			writeError(w, http.StatusBadRequest, "密码长度至少为 6 位")
			return
		}
		pwHash, err = auth.HashPassword(req.Password)
		if err != nil {
			writeInternalError(w, err)
			return
		}
	}
	updateRoles := req.HasRoles || req.RoleIDs != nil
	if err := s.store.UpdateUserAccount(r.Context(), id, req.IsActive, pwHash, req.RoleIDs, updateRoles); err != nil {
		writeInternalError(w, err)
		return
	}
	u, _ := s.store.GetUserByID(r.Context(), id)
	s.recordAudit(r, nil, "rbac", "user.update", "user", id, "success", fmt.Sprintf("is_active=%v, password_changed=%v, roles_updated=%v", req.IsActive, req.Password != "", updateRoles))
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleAdminSetUserRoles(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的用户 ID")
		return
	}
	var req struct {
		RoleIDs []int64 `json:"role_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := s.store.SetUserRoles(r.Context(), id, req.RoleIDs); err != nil {
		writeInternalError(w, err)
		return
	}
	u, _ := s.store.GetUserByID(r.Context(), id)
	s.recordAudit(r, nil, "rbac", "user.set_roles", "user", id, "success", fmt.Sprintf("role_ids=%v", req.RoleIDs))
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleAdminSetUserPermissions(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的用户 ID")
		return
	}
	var req struct {
		LibraryIDs []int64 `json:"library_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	if err := s.store.SetUserLibraryPermissions(r.Context(), id, req.LibraryIDs); err != nil {
		writeInternalError(w, err)
		return
	}
	s.recordAudit(r, nil, "rbac", "user.set_permissions", "user", id, "success", fmt.Sprintf("library_ids=%v", req.LibraryIDs))
	writeJSON(w, http.StatusOK, map[string]any{"user_id": id, "library_ids": req.LibraryIDs})
}

// --- Settings & Tasks ---

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetAllSettings(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sanitizeSettingsForResponse(settings))
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req map[string]string
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "系统设置参数格式错误")
		return
	}

	toSave := make(map[string]string)
	for k, v := range req {
		switch k {
		case "tmdb_api_key_configured", "tmdb_api_key_hint", "clear_tmdb_api_key",
			"qb_password_configured", "qb_password_hint", "clear_qb_password",
			"qb_api_key_configured", "qb_api_key_hint", "clear_qb_api_key":
			continue
		case "tmdb_api_key":
			if strings.TrimSpace(v) != "" {
				toSave[k] = strings.TrimSpace(v)
			}
		case "qb_api_key":
			if strings.TrimSpace(v) != "" {
				toSave[k] = strings.TrimSpace(v)
			}
		case "qb_password":
			if v != "" {
				toSave[k] = v
			}
		case "tmdb_api_base_url":
			toSave[k] = scraper.NormalizeTMDBAPIBase(v)
		default:
			toSave[k] = v
		}
	}
	if req["clear_tmdb_api_key"] == "true" {
		toSave["tmdb_api_key"] = ""
	}
	if req["clear_qb_password"] == "true" {
		toSave["qb_password"] = ""
	}
	if req["clear_qb_api_key"] == "true" {
		toSave["qb_api_key"] = ""
	}

	if len(toSave) > 0 {
		if err := s.store.SetSettings(r.Context(), toSave); err != nil {
			writeInternalError(w, err)
			return
		}
	}
	if err := s.tasks.ReloadTMDBConfig(r.Context()); err != nil {
		s.recordAudit(r, nil, "settings", "settings.update", "settings", "", "failed", err.Error())
		writeError(w, http.StatusBadRequest, "TMDB 或代理配置无效："+err.Error())
		return
	}
	if s.downloads != nil {
		if err := s.downloads.ReloadConfig(r.Context()); err != nil {
			s.recordAudit(r, nil, "settings", "settings.update", "settings", "", "failed", err.Error())
			writeError(w, http.StatusBadRequest, "qBittorrent 配置无效："+err.Error())
			return
		}
	}
	changedKeys := make([]string, 0, len(toSave))
	for k := range toSave {
		changedKeys = append(changedKeys, k)
	}
	sort.Strings(changedKeys)
	s.recordAudit(r, nil, "settings", "settings.update", "settings", "", "success", "keys="+strings.Join(changedKeys, ","))
	fresh, err := s.store.GetAllSettings(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sanitizeSettingsForResponse(fresh))
}

func sanitizeSettingsForResponse(raw map[string]string) map[string]string {
	out := make(map[string]string, len(raw)+6)
	for k, v := range raw {
		if k == "tmdb_api_key" || k == "qb_password" || k == "qb_api_key" {
			continue
		}
		if k == "tmdb_api_base_url" {
			out[k] = scraper.NormalizeTMDBAPIBase(v)
			continue
		}
		out[k] = v
	}
	secret := strings.TrimSpace(raw["tmdb_api_key"])
	if secret != "" {
		out["tmdb_api_key_configured"] = "true"
		out["tmdb_api_key_hint"] = maskSecret(secret)
	} else {
		out["tmdb_api_key_configured"] = "false"
		out["tmdb_api_key_hint"] = ""
	}
	qbPass := raw["qb_password"]
	if qbPass != "" {
		out["qb_password_configured"] = "true"
		out["qb_password_hint"] = maskSecret(qbPass)
	} else {
		out["qb_password_configured"] = "false"
		out["qb_password_hint"] = ""
	}
	qbAPIKey := strings.TrimSpace(raw["qb_api_key"])
	if qbAPIKey != "" {
		out["qb_api_key_configured"] = "true"
		out["qb_api_key_hint"] = maskSecret(qbAPIKey)
	} else {
		out["qb_api_key_configured"] = "false"
		out["qb_api_key_hint"] = ""
	}
	if strings.TrimSpace(out["qb_auth_mode"]) == "" {
		if qbAPIKey != "" || (raw["qb_username"] == "" && qbPass == "") {
			out["qb_auth_mode"] = "api_key"
		} else {
			out["qb_auth_mode"] = "password"
		}
	}
	if strings.TrimSpace(out["qb_enabled"]) == "" {
		out["qb_enabled"] = "false"
	}
	if strings.TrimSpace(out["qb_poll_interval_sec"]) == "" {
		out["qb_poll_interval_sec"] = "10"
	}
	if strings.TrimSpace(out["tmdb_include_adult"]) == "" {
		out["tmdb_include_adult"] = "false"
	}
	if strings.TrimSpace(out["metatube_enabled"]) == "" {
		out["metatube_enabled"] = "true"
	}
	return out
}

func maskSecret(s string) string {
	n := len(s)
	if n <= 8 {
		return "••••"
	}
	return s[:4] + "••••••" + s[n-4:]
}

func (s *Server) handleAdminTestTMDB(w http.ResponseWriter, r *http.Request) {
	results, err := s.tmdb.SearchMovie(r.Context(), "Inception", 2010)
	if err != nil {
		s.recordAudit(r, nil, "settings", "settings.test_tmdb", "tmdb", "", "failed", err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "settings", "settings.test_tmdb", "tmdb", "", "success", fmt.Sprintf("results=%d", len(results)))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"results": len(results),
	})
}

func (s *Server) handleAdminTestMetaTube(w http.ResponseWriter, r *http.Request) {
	if s.metatube == nil {
		writeError(w, http.StatusServiceUnavailable, "MetaTube 引擎未初始化")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		q = "SONE-979"
	}
	results, statuses, err := s.metatube.TestConnection(r.Context(), q)
	if err != nil {
		s.recordAudit(r, nil, "settings", "settings.test_metatube", "metatube", "", "failed", fmt.Sprintf("q=%s, err=%s", q, err.Error()))
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	hits, errCount := 0, 0
	for _, st := range statuses {
		if st.Hits > 0 {
			hits++
		}
		if st.Status == "error" {
			errCount++
		}
	}
	s.recordAudit(r, nil, "settings", "settings.test_metatube", "metatube", "", "success", fmt.Sprintf("q=%s, results=%d, hit_providers=%d, error_providers=%d", q, len(results), hits, errCount))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              len(results) > 0,
		"query":           q,
		"results":         len(results),
		"providers_total": len(statuses),
		"hit_providers":   hits,
		"error_providers": errCount,
		"providers":       statuses,
	})
}

func (s *Server) handleAdminListMetaTubeLogs(w http.ResponseWriter, r *http.Request) {
	if s.metatube == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":   false,
			"proxy":     "(未初始化)",
			"providers": []string{},
			"items":     []scraper.MetaTubeLogEntry{},
		})
		return
	}
	limit := parseIntQuery(r, "limit", 200)
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	items := s.metatube.ListLogs(limit, level)
	if items == nil {
		items = []scraper.MetaTubeLogEntry{}
	}
	enabled, proxyMasked, providers := s.metatube.StatusInfo()
	if providers == nil {
		providers = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":   enabled,
		"proxy":     proxyMasked,
		"providers": providers,
		"items":     items,
	})
}

func (s *Server) handleAdminClearMetaTubeLogs(w http.ResponseWriter, r *http.Request) {
	if s.metatube != nil {
		s.metatube.ClearLogs()
	}
	s.recordAudit(r, nil, "settings", "metatube.logs.clear", "metatube_logs", "", "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"cleared": true})
}

func (s *Server) handleAdminListTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListScanTasks(r.Context(), parseIntQuery(r, "limit", 50))
	if err != nil {
		writeInternalError(w, err)
		return
	}
	if tasks == nil {
		tasks = []model.ScanTask{}
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) handleAdminListTaskLogs(w http.ResponseWriter, r *http.Request) {
	taskID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeError(w, http.StatusBadRequest, "无效的任务 ID")
		return
	}
	taskRec, err := s.store.GetScanTask(r.Context(), taskID)
	if err != nil {
		writeError(w, http.StatusNotFound, "任务不存在")
		return
	}
	logs, total, err := s.store.ListScanTaskLogs(
		r.Context(),
		taskID,
		r.URL.Query().Get("action"),
		r.URL.Query().Get("level"),
		r.URL.Query().Get("q"),
		parseIntQuery(r, "limit", 200),
		parseIntQuery(r, "offset", 0),
	)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	summary, _ := s.store.SummarizeScanTaskLogs(r.Context(), taskID)
	if summary == nil {
		summary = map[string]int{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task":    taskRec,
		"items":   logs,
		"total":   total,
		"summary": summary,
	})
}

func (s *Server) handleAdminTaskEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前环境不支持 SSE 实时流推送")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.tasks.Subscribe()
	defer unsub()

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"ok\":true}\n\n")
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(b))
			flusher.Flush()
		}
	}
}

// --- System Stats ---

func (s *Server) handleAdminSystemStats(w http.ResponseWriter, r *http.Request) {
	paths := []sysinfo.MountPath{
		{Name: "平台数据目录", Path: s.dataDir},
	}
	if mounts, err := s.store.ListMounts(r.Context()); err == nil {
		for _, m := range mounts {
			if m.DriverType == model.DriverLocal && m.BasePath != "" {
				paths = append(paths, sysinfo.MountPath{
					Name: "挂载: " + m.Name,
					Path: m.BasePath,
				})
			}
		}
	}

	sysStats := s.sysCollector.Collect(r.Context(), paths)
	mediaStats, err := s.store.GetMediaOverviewStats(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	trafficSnap, activeStreams := s.traffic.Snapshot()

	writeJSON(w, http.StatusOK, map[string]any{
		"system":         sysStats,
		"media":          mediaStats,
		"traffic":        trafficSnap,
		"active_streams": activeStreams,
	})
}

func (s *Server) handleAdminTraffic(w http.ResponseWriter, _ *http.Request) {
	trafficSnap, activeStreams := s.traffic.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"traffic":        trafficSnap,
		"active_streams": activeStreams,
	})
}

// --- Directory Browsing ---

type dirEntryDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (s *Server) handleAdminBrowseFS(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	showHidden := r.URL.Query().Get("show_hidden") == "1" || r.URL.Query().Get("show_hidden") == "true"

	quickRoots := discoverQuickRoots()
	if reqPath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" && !isSensitiveSystemPath(home) {
			reqPath = home
		} else if len(quickRoots) > 0 {
			reqPath = quickRoots[0].Path
		} else {
			reqPath = "/"
		}
	}

	absPath, err := filepath.Abs(reqPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的路径")
		return
	}

	// Block sensitive system directories to prevent information disclosure.
	if isSensitiveSystemPath(absPath) {
		s.recordAudit(r, nil, "settings", "fs.browse", "system_path", absPath, "blocked", "path is a sensitive system directory")
		writeError(w, http.StatusForbidden, "禁止浏览系统敏感目录")
		return
	}

	st, err := os.Stat(absPath)
	if err != nil || !st.IsDir() {
		writeError(w, http.StatusBadRequest, "目录不存在")
		return
	}

	dirEntries, err := os.ReadDir(absPath)
	if err != nil {
		writeError(w, http.StatusForbidden, "无法读取目录")
		return
	}

	entries := make([]dirEntryDTO, 0, len(dirEntries))
	for _, de := range dirEntries {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := filepath.Join(absPath, name)
		if isSensitiveSystemPath(entryPath) {
			continue
		}
		entries = append(entries, dirEntryDTO{
			Name: name,
			Path: entryPath,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := filepath.Dir(absPath)
	if parent == absPath {
		parent = ""
	}

	s.recordAudit(r, nil, "settings", "fs.browse", "directory", absPath, "success", "")

	writeJSON(w, http.StatusOK, map[string]any{
		"current_path": absPath,
		"parent_path":  parent,
		"quick_roots":  quickRoots,
		"entries":      entries,
	})
}

// isSensitiveSystemPath returns true for directories that should not be browsable
// via the admin FS browser (prevents information disclosure).
func isSensitiveSystemPath(absPath string) bool {
	// Normalize: strip trailing slash for consistent comparison.
	clean := strings.TrimSuffix(filepath.Clean(absPath), "/")
	// On Windows, case-insensitive compare.
	if runtime.GOOS == "windows" {
		clean = strings.ToLower(clean)
	}
	sensitive := []string{
		"/proc", "/sys", "/dev", "/etc", "/root", "/boot", "/run", "/snap",
		"/var/lib/docker", "/var/lib/containers",
	}
	for _, s := range sensitive {
		s = strings.TrimSuffix(s, "/")
		if runtime.GOOS == "windows" {
			s = strings.ToLower(s)
		}
		if clean == s || strings.HasPrefix(clean, s+"/") {
			return true
		}
	}
	return false
}

func (s *Server) handleAdminBrowseMount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的存储挂载 ID")
		return
	}
	mount, err := s.store.GetMount(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "存储挂载点不存在")
		return
	}
	drv, err := storage.NewDriver(*mount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	relPath := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(r.URL.Query().Get("rel_path"))), "/")
	if relPath == "." {
		relPath = ""
	}
	showHidden := r.URL.Query().Get("show_hidden") == "1" || r.URL.Query().Get("show_hidden") == "true"

	items, err := drv.ListDir(r.Context(), relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无法列出挂载目录："+err.Error())
		return
	}

	entries := make([]dirEntryDTO, 0, len(items))
	for _, item := range items {
		if !item.IsDir {
			continue
		}
		if !showHidden && strings.HasPrefix(item.Name, ".") {
			continue
		}
		entries = append(entries, dirEntryDTO{
			Name: item.Name,
			Path: item.RelPath,
		})
	}

	parent := ""
	hasParent := relPath != ""
	if hasParent {
		p := path.Dir(relPath)
		if p != "." {
			parent = p
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"mount_id":     mount.ID,
		"current_path": relPath,
		"parent_path":  parent,
		"has_parent":   hasParent,
		"entries":      entries,
	})
}

func discoverQuickRoots() []dirEntryDTO {
	var roots []dirEntryDTO
	seen := make(map[string]bool)
	addIfDir := func(label, p string) {
		if p == "" || seen[p] || isSensitiveSystemPath(p) {
			return
		}
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			seen[p] = true
			roots = append(roots, dirEntryDTO{Name: label, Path: p})
		}
	}

	if home, err := os.UserHomeDir(); err == nil {
		addIfDir("主目录 (~)", home)
	}
	if runtime.GOOS == "darwin" {
		addIfDir("外接卷 (/Volumes)", "/Volumes")
	} else if runtime.GOOS != "windows" {
		addIfDir("挂载点 (/mnt)", "/mnt")
		addIfDir("媒体 (/media)", "/media")
	} else {
		for c := 'C'; c <= 'Z'; c++ {
			drv := fmt.Sprintf("%c:\\", c)
			addIfDir(drv, drv)
		}
	}
	if runtime.GOOS != "windows" {
		addIfDir("根目录 (/)", "/")
	}
	return roots
}
