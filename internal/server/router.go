package server

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	webembed "github.com/qingzhou-dev/qingzhou-dock"
	"github.com/qingzhou-dev/qingzhou-dock/internal/auth"
	"github.com/qingzhou-dev/qingzhou-dock/internal/downloader"
	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/isoimg"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/qingzhou-dev/qingzhou-dock/internal/sysinfo"
	"github.com/qingzhou-dev/qingzhou-dock/internal/task"
)

type ctxKey string

const ctxUserKey ctxKey = "auth_user"

// Server exposes the HTTP REST API, video streaming endpoints, and embedded Vue 3 admin UI.
type Server struct {
	store        *repository.Store
	tasks        *task.Manager
	tmdb         *scraper.TMDBClient
	metatube     *scraper.MetaTubeClient
	downloads    *downloader.Manager
	imgCache     *imagecache.Cache
	sysCollector *sysinfo.Collector
	traffic      *TrafficTracker
	loginGuard   *loginGuard
	dataDir      string
	jwtSecret    string
	corsOrigins  map[string]bool
	isoCacheMu   sync.RWMutex
	isoCache     map[string]*isoimg.DiscImage
	router       chi.Router
}

// New constructs a configured HTTP Server.
func New(store *repository.Store, tasks *task.Manager, tmdb *scraper.TMDBClient, imgCache *imagecache.Cache, jwtSecret, dataDir string) *Server {
	s := &Server{
		store:        store,
		tasks:        tasks,
		tmdb:         tmdb,
		imgCache:     imgCache,
		sysCollector: sysinfo.NewCollector(),
		traffic:      NewTrafficTracker(),
		loginGuard:   newLoginGuard(),
		dataDir:      dataDir,
		jwtSecret:    jwtSecret,
		corsOrigins:  parseCORSOrigins(os.Getenv("QINGZHOU_CORS_ORIGINS")),
		isoCache:     make(map[string]*isoimg.DiscImage),
	}
	s.router = s.buildRouter()
	return s
}

// parseCORSOrigins parses a comma-separated list of allowed CORS origins.
// Returns an empty map when the value is empty (same-origin only, no CORS headers sent).
func parseCORSOrigins(raw string) map[string]bool {
	origins := map[string]bool{}
	for _, o := range strings.Split(raw, ",") {
		o = strings.TrimSpace(o)
		if o != "" {
			origins[o] = true
		}
	}
	return origins
}

// SetMetaTube attaches the embedded MetaTube engine for admin search and image preview.
func (s *Server) SetMetaTube(mt *scraper.MetaTubeClient) {
	s.metatube = mt
}

// SetDownloader attaches the RSS & qBittorrent integration manager.
func (s *Server) SetDownloader(dl *downloader.Manager) {
	s.downloads = dl
}

func (s *Server) Handler() http.Handler {
	return s.router
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(s.corsMiddleware)
	r.Use(s.traffic.Middleware)

	r.Get("/api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"service": "qingzhou-dock",
		})
	})

	// Auth bootstrap & login
	r.Get("/api/v1/auth/status", s.handleAuthStatus)
	r.Post("/api/v1/auth/setup", s.handleAuthSetup)
	r.Post("/api/v1/auth/login", s.handleAuthLogin)

	// Media streaming & static image/subtitle delivery (playback token or JWT)
	r.Get("/api/v1/stream/{sourceId}", s.handleStreamSource)
	r.Get("/api/v1/stream/{sourceId}/bdmv/*", s.handleStreamBDMVFile)
	r.Get("/api/v1/stream/{sourceId}/iso/*", s.handleStreamISOFile)
	r.Get("/api/v1/subtitles/{streamId}", s.handleDownloadSubtitle)
	r.Get("/api/v1/subtitles/{streamId}/{filename}", s.handleDownloadSubtitle)
	r.Get("/api/v1/images/{category}/{key}", s.handleServeImage)

	// Authenticated APIs (native/desktop clients + admin)
	r.Group(func(r chi.Router) {
		r.Use(s.requireAuth)

		r.Get("/api/v1/auth/me", s.handleAuthMe)
		r.Get("/api/v1/libraries", s.handleListAccessibleLibraries)

		// Home aggregations
		r.Get("/api/v1/home/continue-watching", s.handleContinueWatching)
		r.Get("/api/v1/home/next-up", s.handleNextUp)
		r.Get("/api/v1/home/recent", s.handleRecentItems)

		// Browse & detail
		r.Get("/api/v1/items", s.handleListItems)
		r.Get("/api/v1/items/{id}", s.handleGetItemDetail)
		r.Post("/api/v1/sources/{sourceId}/playback-token", s.handleIssuePlaybackToken)
		r.Post("/api/v1/playback/progress", s.handleReportProgress)
		r.Post("/api/v1/items/{id}/watched", s.handleSetWatched)
		r.Post("/api/v1/items/{id}/favorite", s.handleSetFavorite)

		r.Get("/api/v1/genres", s.handleListGenres)
		r.Get("/api/v1/collections", s.handleListCollections)
		r.Get("/api/v1/collections/{id}", s.handleGetCollectionDetail)
		r.Get("/api/v1/persons", s.handleListPersons)
		r.Get("/api/v1/persons/{id}", s.handleGetPersonDetail)

		// Admin-only routes (platform config & data management)
		r.Group(func(r chi.Router) {
			r.Use(s.requireAdmin)

			r.Get("/api/v1/admin/fs/browse", s.handleAdminBrowseFS)

			r.Get("/api/v1/admin/mounts", s.handleAdminListMounts)
			r.Post("/api/v1/admin/mounts", s.handleAdminCreateMount)
			r.Put("/api/v1/admin/mounts/{id}", s.handleAdminUpdateMount)
			r.Delete("/api/v1/admin/mounts/{id}", s.handleAdminDeleteMount)
			r.Get("/api/v1/admin/mounts/{id}/browse", s.handleAdminBrowseMount)

			r.Get("/api/v1/admin/libraries", s.handleAdminListLibraries)
			r.Post("/api/v1/admin/libraries", s.handleAdminCreateLibrary)
			r.Put("/api/v1/admin/libraries/{id}", s.handleAdminUpdateLibrary)
			r.Delete("/api/v1/admin/libraries/{id}", s.handleAdminDeleteLibrary)
			r.Post("/api/v1/admin/libraries/{id}/scan", s.handleAdminScanLibrary)

			r.Get("/api/v1/admin/unmatched", s.handleAdminListUnmatched)
			r.Get("/api/v1/admin/tmdb/search", s.handleAdminSearchTMDB)
			r.Get("/api/v1/admin/tmdb/preview-image", s.handleAdminPreviewTMDBImage)
			r.Get("/api/v1/admin/metatube/search", s.handleAdminSearchMetaTube)
			r.Get("/api/v1/admin/metatube/preview-image", s.handleAdminPreviewMetaTubeImage)
			r.Get("/api/v1/admin/metatube/logs", s.handleAdminListMetaTubeLogs)
			r.Delete("/api/v1/admin/metatube/logs", s.handleAdminClearMetaTubeLogs)
			r.Post("/api/v1/admin/items/{id}/reidentify", s.handleAdminReidentifyItem)
			r.Post("/api/v1/admin/items/{id}/mark-local", s.handleAdminMarkItemLocal)
			r.Post("/api/v1/admin/items/{id}/poster", s.handleAdminUploadItemPoster)
			r.Put("/api/v1/admin/items/{id}", s.handleAdminUpdateItem)
			r.Post("/api/v1/admin/persons/{id}/refresh", s.handleAdminRefreshPerson)

			r.Get("/api/v1/admin/roles", s.handleAdminListRoles)
			r.Post("/api/v1/admin/roles", s.handleAdminCreateRole)
			r.Put("/api/v1/admin/roles/{id}", s.handleAdminUpdateRole)
			r.Delete("/api/v1/admin/roles/{id}", s.handleAdminDeleteRole)

			r.Get("/api/v1/admin/users", s.handleAdminListUsers)
			r.Post("/api/v1/admin/users", s.handleAdminCreateUser)
			r.Put("/api/v1/admin/users/{id}", s.handleAdminUpdateUser)
			r.Put("/api/v1/admin/users/{id}/roles", s.handleAdminSetUserRoles)
			r.Put("/api/v1/admin/users/{id}/permissions", s.handleAdminSetUserPermissions)

			r.Get("/api/v1/admin/settings", s.handleAdminGetSettings)
			r.Put("/api/v1/admin/settings", s.handleAdminUpdateSettings)
			r.Post("/api/v1/admin/settings/test-tmdb", s.handleAdminTestTMDB)
			r.Post("/api/v1/admin/settings/test-metatube", s.handleAdminTestMetaTube)
			r.Post("/api/v1/admin/settings/test-qb", s.handleAdminTestQB)

			r.Get("/api/v1/admin/rss/feeds", s.handleAdminListRSSFeeds)
			r.Post("/api/v1/admin/rss/feeds", s.handleAdminCreateRSSFeed)
			r.Put("/api/v1/admin/rss/feeds/{id}", s.handleAdminUpdateRSSFeed)
			r.Delete("/api/v1/admin/rss/feeds/{id}", s.handleAdminDeleteRSSFeed)
			r.Post("/api/v1/admin/rss/feeds/{id}/poll", s.handleAdminPollRSSFeed)

			r.Get("/api/v1/admin/downloads/overview", s.handleAdminDownloadsOverview)
			r.Post("/api/v1/admin/downloads/sync", s.handleAdminSyncDownloads)
			r.Post("/api/v1/admin/downloads/add", s.handleAdminAddDownload)
			r.Post("/api/v1/admin/downloads/torrents/pause", s.handleAdminPauseTorrents)
			r.Post("/api/v1/admin/downloads/torrents/resume", s.handleAdminResumeTorrents)
			r.Post("/api/v1/admin/downloads/torrents/delete", s.handleAdminDeleteTorrents)
			r.Post("/api/v1/admin/downloads/jobs/{id}/scan", s.handleAdminScanDownloadJob)
			r.Delete("/api/v1/admin/downloads/jobs/{id}", s.handleAdminDeleteDownloadJob)

			r.Get("/api/v1/admin/tasks", s.handleAdminListTasks)
			r.Get("/api/v1/admin/tasks/{id}/logs", s.handleAdminListTaskLogs)
			r.Get("/api/v1/admin/tasks/events", s.handleAdminTaskEvents)
			r.Get("/api/v1/admin/system/stats", s.handleAdminSystemStats)
			r.Get("/api/v1/admin/traffic", s.handleAdminTraffic)

			r.Get("/api/v1/admin/audit-logs", s.handleAdminListAuditLogs)
			r.Delete("/api/v1/admin/audit-logs", s.handleAdminPurgeAuditLogs)
			r.Post("/api/v1/admin/backup", s.handleAdminBackupDB)
		})
	})

	// Return JSON 404 for unknown /api/* paths instead of SPA HTML.
	r.NotFound(s.handleSPAOrNotFound)
	return r
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenStr := extractBearerOrQueryToken(r)
		if tokenStr == "" {
			writeError(w, http.StatusUnauthorized, "缺少认证令牌，请先登录")
			return
		}
		claims, err := auth.ParseJWT(s.jwtSecret, tokenStr)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "登录令牌无效或已过期，请重新登录")
			return
		}
		user, err := s.store.GetUserByID(r.Context(), claims.UserID)
		if err != nil || !user.IsActive {
			writeError(w, http.StatusUnauthorized, "账号不存在或已被停用")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u == nil {
			writeError(w, http.StatusForbidden, "需要管理员权限")
			return
		}
		isAdmin, err := s.store.IsUserAdmin(r.Context(), u.ID)
		if err != nil || !isAdmin {
			writeError(w, http.StatusForbidden, "需要管理员权限")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentUser(r *http.Request) *model.User {
	u, _ := r.Context().Value(ctxUserKey).(*model.User)
	return u
}

func extractBearerOrQueryToken(r *http.Request) string {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(hdr), "bearer ") {
		return strings.TrimSpace(hdr[7:])
	}
	if q := strings.TrimSpace(r.URL.Query().Get("access_token")); q != "" {
		return q
	}
	return ""
}

func (s *Server) handleSPAOrNotFound(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "接口地址不存在")
		return
	}
	dist, err := webembed.DistFS()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "内置前端资源不可用")
		return
	}

	reqPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if reqPath == "" {
		reqPath = "index.html"
	}

	if f, err := dist.Open(reqPath); err == nil {
		stat, _ := f.Stat()
		_ = f.Close()
		if stat != nil && !stat.IsDir() {
			http.FileServer(http.FS(dist)).ServeHTTP(w, r)
			return
		}
	}

	// SPA fallback to index.html for Vue Router history routes.
	indexFile, err := dist.Open("index.html")
	if err != nil {
		writeError(w, http.StatusNotFound, "前端首页文件 index.html 缺失")
		return
	}
	defer indexFile.Close()
	data, err := io.ReadAll(indexFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取前端首页文件失败")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeInternalError logs the detailed error and returns a generic message to the client,
// preventing internal details (SQL errors, file paths, etc.) from leaking in API responses.
func writeInternalError(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	writeError(w, http.StatusInternalServerError, "服务器内部错误")
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, 2*1024*1024)).Decode(dst)
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		// If no allowed origins configured, only same-origin requests are permitted.
		// No CORS headers are sent for cross-origin requests, so browsers block them.
		if len(s.corsOrigins) > 0 {
			if origin != "" && s.corsOrigins[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var _ fs.FS
