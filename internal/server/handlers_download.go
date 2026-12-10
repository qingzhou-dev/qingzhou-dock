package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/qingzhou-dev/qingzhou-dock/internal/downloader"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/qbittorrent"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
)

type rssFeedPayload struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	Enabled         *bool  `json:"enabled"`
	LibraryID       *int64 `json:"library_id"`
	QBCategory      string `json:"qb_category"`
	QBSavePath      string `json:"qb_save_path"`
	QBTags          string `json:"qb_tags"`
	QBPaused        bool   `json:"qb_paused"`
	IncludeKeywords string `json:"include_keywords"`
	ExcludeKeywords string `json:"exclude_keywords"`
	ProxyURL        string `json:"proxy_url"`
	UserAgent       string `json:"user_agent"`
	PollIntervalMin int    `json:"poll_interval_min"`
	SkipInitial     bool   `json:"skip_initial"`
}

func validateRSSFeedPayload(req rssFeedPayload) error {
	if strings.TrimSpace(req.Name) == "" {
		return errors.New("订阅名称不能为空")
	}
	rawURL := strings.TrimSpace(req.URL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("RSS 订阅地址必须为有效的 http:// 或 https:// URL")
	}
	return nil
}

func (s *Server) handleAdminTestQB(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	version, categories, err := s.downloads.QB().TestConnection(r.Context())
	if err != nil {
		s.recordAudit(r, nil, "settings", "settings.test_qb", "qbittorrent", "", "failed", err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "settings", "settings.test_qb", "qbittorrent", "", "success", fmt.Sprintf("version=%s, categories=%d", version, len(categories)))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    version,
		"categories": categories,
	})
}

func (s *Server) handleAdminListRSSFeeds(w http.ResponseWriter, r *http.Request) {
	feeds, err := s.store.ListRSSFeeds(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, feeds)
}

func (s *Server) handleAdminCreateRSSFeed(w http.ResponseWriter, r *http.Request) {
	var req rssFeedPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "RSS 订阅参数格式错误")
		return
	}
	if err := validateRSSFeedPayload(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	tags := strings.TrimSpace(req.QBTags)
	if tags == "" {
		tags = "qingzhou"
	}
	created, err := s.store.CreateRSSFeed(r.Context(), &model.RSSFeed{
		Name:            req.Name,
		URL:             req.URL,
		Enabled:         enabled,
		LibraryID:       req.LibraryID,
		QBCategory:      req.QBCategory,
		QBSavePath:      req.QBSavePath,
		QBTags:          tags,
		QBPaused:        req.QBPaused,
		IncludeKeywords: req.IncludeKeywords,
		ExcludeKeywords: req.ExcludeKeywords,
		ProxyURL:        req.ProxyURL,
		UserAgent:       req.UserAgent,
		PollIntervalMin: req.PollIntervalMin,
		SkipInitial:     req.SkipInitial,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "rss", "rss.create", "rss_feed", created.ID, "success", fmt.Sprintf("name=%s, enabled=%v", created.Name, created.Enabled))
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateRSSFeed(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	existing, err := s.store.GetRSSFeed(r.Context(), id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "RSS 订阅不存在")
			return
		}
		writeInternalError(w, err)
		return
	}

	var req rssFeedPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "RSS 订阅参数格式错误")
		return
	}
	if err := validateRSSFeedPayload(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	updated, err := s.store.UpdateRSSFeed(r.Context(), &model.RSSFeed{
		ID:              id,
		Name:            req.Name,
		URL:             req.URL,
		Enabled:         enabled,
		LibraryID:       req.LibraryID,
		QBCategory:      req.QBCategory,
		QBSavePath:      req.QBSavePath,
		QBTags:          req.QBTags,
		QBPaused:        req.QBPaused,
		IncludeKeywords: req.IncludeKeywords,
		ExcludeKeywords: req.ExcludeKeywords,
		ProxyURL:        req.ProxyURL,
		UserAgent:       req.UserAgent,
		PollIntervalMin: req.PollIntervalMin,
		SkipInitial:     req.SkipInitial,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "rss", "rss.update", "rss_feed", updated.ID, "success", fmt.Sprintf("name=%s, enabled=%v", updated.Name, updated.Enabled))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteRSSFeed(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	if err := s.store.DeleteRSSFeed(r.Context(), id); err != nil {
		writeInternalError(w, err)
		return
	}
	s.recordAudit(r, nil, "rss", "rss.delete", "rss_feed", id, "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleAdminPollRSSFeed(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	res, err := s.downloads.PollFeed(r.Context(), id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "RSS 订阅不存在")
			return
		}
		s.recordAudit(r, nil, "rss", "rss.poll", "rss_feed", id, "failed", err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "rss", "rss.poll", "rss_feed", id, "success", fmt.Sprintf("fetched=%d, queued=%d, skipped=%d, failed=%d", res.Fetched, res.Queued, res.Skipped, res.Failed))
	writeJSON(w, http.StatusOK, res)
}

type liveTorrentItem struct {
	qbittorrent.Torrent
	JobID      *int64               `json:"job_id,omitempty"`
	FeedID     *int64               `json:"feed_id,omitempty"`
	LibraryID  *int64               `json:"library_id,omitempty"`
	JobStatus  model.DownloadStatus `json:"job_status,omitempty"`
	ScanTaskID *int64               `json:"scan_task_id,omitempty"`
}

func (s *Server) buildDownloadsOverview(r *http.Request) (map[string]any, error) {
	limit := parseIntQuery(r, "limit", 50)
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := parseIntQuery(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	feedID := int64(parseIntQuery(r, "feed_id", 0))
	if feedID < 0 {
		feedID = 0
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))

	qbConfigured := s.downloads != nil && s.downloads.QB().Configured()
	qbError := ""
	var liveTorrents []liveTorrentItem

	if qbConfigured {
		if syncErr := s.downloads.SyncQB(r.Context()); syncErr != nil {
			qbError = syncErr.Error()
		}
		torrents, listErr := s.downloads.QB().ListTorrents(r.Context(), "")
		if listErr != nil {
			if qbError == "" {
				qbError = listErr.Error()
			}
		} else {
			tracked, _, _ := s.store.ListDownloadJobs(r.Context(), 0, "", 200, 0)
			byHash := make(map[string]model.DownloadJob, len(tracked))
			for _, j := range tracked {
				if j.TorrentHash != "" {
					byHash[strings.ToLower(j.TorrentHash)] = j
				}
			}
			liveTorrents = make([]liveTorrentItem, 0, len(torrents))
			for _, t := range torrents {
				item := liveTorrentItem{Torrent: t}
				if j, ok := byHash[strings.ToLower(t.Hash)]; ok {
					jid := j.ID
					item.JobID = &jid
					item.FeedID = j.FeedID
					item.LibraryID = j.LibraryID
					item.JobStatus = j.Status
					item.ScanTaskID = j.ScanTaskID
				}
				liveTorrents = append(liveTorrents, item)
			}
		}
	}
	if liveTorrents == nil {
		liveTorrents = []liveTorrentItem{}
	}

	jobs, total, err := s.store.ListDownloadJobs(r.Context(), feedID, status, limit, offset)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"qb_configured": qbConfigured,
		"qb_error":      qbError,
		"torrents":      liveTorrents,
		"jobs":          jobs,
		"total_jobs":    total,
	}, nil
}

func (s *Server) handleAdminDownloadsOverview(w http.ResponseWriter, r *http.Request) {
	payload, err := s.buildDownloadsOverview(r)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleAdminSyncDownloads(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	payload, err := s.buildDownloadsOverview(r)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleAdminAddDownload(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}

	var req downloader.ManualAddRequest
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "上传表单格式错误")
			return
		}
		req.Title = r.FormValue("title")
		req.URL = r.FormValue("url")
		req.Category = r.FormValue("category")
		req.SavePath = r.FormValue("save_path")
		req.Tags = r.FormValue("tags")
		req.ProxyURL = r.FormValue("proxy_url")
		req.Paused = strings.EqualFold(strings.TrimSpace(r.FormValue("paused")), "true")
		if rawLib := strings.TrimSpace(r.FormValue("library_id")); rawLib != "" {
			if libID, err := strconv.ParseInt(rawLib, 10, 64); err == nil && libID > 0 {
				req.LibraryID = &libID
			}
		}
		if f, hdr, err := r.FormFile("file"); err == nil {
			defer f.Close()
			data, rErr := io.ReadAll(io.LimitReader(f, 16*1024*1024))
			if rErr != nil {
				writeError(w, http.StatusBadRequest, "读取种子文件失败")
				return
			}
			req.TorrentFile = data
			req.Filename = hdr.Filename
		}
	} else {
		var body struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			LibraryID *int64 `json:"library_id"`
			Category  string `json:"category"`
			SavePath  string `json:"save_path"`
			Tags      string `json:"tags"`
			Paused    bool   `json:"paused"`
			ProxyURL  string `json:"proxy_url"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "下载参数格式错误")
			return
		}
		req.Title = body.Title
		req.URL = body.URL
		req.LibraryID = body.LibraryID
		req.Category = body.Category
		req.SavePath = body.SavePath
		req.Tags = body.Tags
		req.Paused = body.Paused
		req.ProxyURL = body.ProxyURL
	}

	job, err := s.downloads.AddManualDownload(r.Context(), req)
	if err != nil {
		s.recordAudit(r, nil, "download", "download.add", "download_job", "", "failed", err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "download", "download.add", "download_job", job.ID, "success", fmt.Sprintf("title=%s, hash=%s", job.Title, job.TorrentHash))
	writeJSON(w, http.StatusCreated, job)
}

func (s *Server) handleAdminPauseTorrents(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	var req struct {
		Hashes []string `json:"hashes"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.Hashes) == 0 {
		writeError(w, http.StatusBadRequest, "请提供要暂停的种子 Hash")
		return
	}
	if err := s.downloads.QB().PauseTorrents(r.Context(), req.Hashes...); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "download", "torrent.pause", "qb_torrent", strings.Join(req.Hashes, ","), "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminResumeTorrents(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	var req struct {
		Hashes []string `json:"hashes"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.Hashes) == 0 {
		writeError(w, http.StatusBadRequest, "请提供要继续的种子 Hash")
		return
	}
	if err := s.downloads.QB().ResumeTorrents(r.Context(), req.Hashes...); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "download", "torrent.resume", "qb_torrent", strings.Join(req.Hashes, ","), "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminDeleteTorrents(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	var req struct {
		Hashes      []string `json:"hashes"`
		DeleteFiles bool     `json:"delete_files"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.Hashes) == 0 {
		writeError(w, http.StatusBadRequest, "请提供要删除的种子 Hash")
		return
	}
	if err := s.downloads.QB().DeleteTorrents(r.Context(), req.DeleteFiles, req.Hashes...); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, nil, "download", "torrent.delete", "qb_torrent", strings.Join(req.Hashes, ","), "success", fmt.Sprintf("delete_files=%v", req.DeleteFiles))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminScanDownloadJob(w http.ResponseWriter, r *http.Request) {
	if s.downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "下载调度器未初始化")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的任务 ID")
		return
	}
	taskRec, err := s.downloads.TriggerJobScan(r.Context(), id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "下载记录不存在")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, nil, "download", "download.scan", "download_job", id, "success", fmt.Sprintf("scan_task_id=%d", taskRec.ID))
	writeJSON(w, http.StatusOK, taskRec)
}

func (s *Server) handleAdminDeleteDownloadJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的任务 ID")
		return
	}
	if err := s.store.DeleteDownloadJob(r.Context(), id); err != nil {
		writeInternalError(w, err)
		return
	}
	s.recordAudit(r, nil, "download", "download.delete_job", "download_job", id, "success", "")
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
