package downloader

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/qbittorrent"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/rss"
)

// TaskTrigger queues media library scans when downloads finish.
type TaskTrigger interface {
	EnqueueLibraryScan(ctx context.Context, libraryID int64) (*model.ScanTask, error)
}

// FeedPollResult summarizes a single RSS feed sync cycle.
type FeedPollResult struct {
	FeedID     int64 `json:"feed_id"`
	Fetched    int   `json:"fetched"`
	Queued     int   `json:"queued"`
	Skipped    int   `json:"skipped"`
	Failed     int   `json:"failed"`
}

// ManualAddRequest submits a magnet/torrent URL or uploaded .torrent file to qBittorrent.
type ManualAddRequest struct {
	Title       string
	URL         string
	TorrentFile []byte
	Filename    string
	LibraryID   *int64
	Category    string
	SavePath    string
	Tags        string
	Paused      bool
	ProxyURL    string
}

// Manager coordinates PT RSS polling, qBittorrent task submission/monitoring, and post-download scans.
type Manager struct {
	store *repository.Store
	qb    *qbittorrent.Client
	tasks TaskTrigger

	mu              sync.RWMutex
	defaultSavePath string
	pollInterval    time.Duration
	lastQBSync      time.Time

	pollMu sync.Mutex
	syncMu sync.Mutex

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager constructs a Downloader Manager backed by Store and qBittorrent client.
func NewManager(store *repository.Store, qb *qbittorrent.Client, tasks TaskTrigger) *Manager {
	return &Manager{
		store:        store,
		qb:           qb,
		tasks:        tasks,
		pollInterval: 10 * time.Second,
	}
}

// Start loads configuration and launches the background RSS & qBittorrent sync loop.
func (m *Manager) Start(ctx context.Context) {
	m.ctx, m.cancel = context.WithCancel(ctx)
	if err := m.ReloadConfig(m.ctx); err != nil {
		log.Printf("warning: failed to load downloader settings: %v", err)
	}
	m.wg.Add(1)
	go m.loop()
}

// Stop halts background polling cleanly.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
}

// ReloadConfig applies qBittorrent settings from system_settings.
func (m *Manager) ReloadConfig(ctx context.Context) error {
	settings, err := m.store.GetAllSettings(ctx)
	if err != nil {
		return err
	}
	enabled := strings.EqualFold(strings.TrimSpace(settings["qb_enabled"]), "true")
	authMode := strings.ToLower(strings.TrimSpace(settings["qb_auth_mode"]))
	apiKey := strings.TrimSpace(settings["qb_api_key"])
	cfg := qbittorrent.Config{
		Enabled: enabled,
		BaseURL: settings["qb_url"],
	}
	if authMode == "api_key" || (authMode == "" && apiKey != "") {
		cfg.APIKey = apiKey
	} else {
		cfg.Username = settings["qb_username"]
		cfg.Password = settings["qb_password"]
	}
	if err := m.qb.UpdateConfig(cfg); err != nil {
		return err
	}

	intervalSec := 10
	if raw := strings.TrimSpace(settings["qb_poll_interval_sec"]); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			intervalSec = n
		}
	}
	if intervalSec < 5 {
		intervalSec = 5
	}
	if intervalSec > 300 {
		intervalSec = 300
	}

	m.mu.Lock()
	m.defaultSavePath = strings.TrimSpace(settings["qb_default_save_path"])
	m.pollInterval = time.Duration(intervalSec) * time.Second
	m.mu.Unlock()
	return nil
}

// QB returns the configured qBittorrent API client.
func (m *Manager) QB() *qbittorrent.Client {
	return m.qb
}

func (m *Manager) loop() {
	defer m.wg.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	// Initial pass shortly after startup (without blocking server boot).
	select {
	case <-m.ctx.Done():
		return
	case <-time.After(3 * time.Second):
		m.tick()
	}

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.tick()
		}
	}
}

func (m *Manager) tick() {
	now := time.Now()
	feeds, err := m.store.ListRSSFeeds(m.ctx)
	if err == nil {
		for _, feed := range feeds {
			if !feed.Enabled {
				continue
			}
			interval := time.Duration(feed.PollIntervalMin) * time.Minute
			if interval < time.Minute {
				interval = 5 * time.Minute
			}
			if feed.LastPolledAt == nil || now.Sub(*feed.LastPolledAt) >= interval {
				if _, pErr := m.PollFeed(m.ctx, feed.ID); pErr != nil {
					log.Printf("rss poll feed #%d (%s): %v", feed.ID, feed.Name, pErr)
				}
			}
		}
	}

	m.mu.RLock()
	qbInterval := m.pollInterval
	lastSync := m.lastQBSync
	m.mu.RUnlock()

	if m.qb.Configured() && now.Sub(lastSync) >= qbInterval {
		if err := m.SyncQB(m.ctx); err != nil {
			log.Printf("qb sync failed: %v", err)
		}
	}
}

// PollFeed fetches one RSS feed, deduplicates entries, and pushes new matching torrents to qBittorrent.
func (m *Manager) PollFeed(ctx context.Context, feedID int64) (*FeedPollResult, error) {
	m.pollMu.Lock()
	defer m.pollMu.Unlock()

	feed, err := m.store.GetRSSFeed(ctx, feedID)
	if err != nil {
		return nil, err
	}

	items, err := rss.FetchFeed(ctx, feed.URL, feed.ProxyURL, feed.UserAgent)
	if err != nil {
		_ = m.store.RecordRSSFeedPoll(ctx, feed.ID, false, err.Error())
		return nil, err
	}

	res := &FeedPollResult{
		FeedID:  feed.ID,
		Fetched: len(items),
	}
	isInitialBaseline := feed.SkipInitial && !feed.InitialSynced

	m.mu.RLock()
	defSavePath := m.defaultSavePath
	m.mu.RUnlock()

	// Process oldest-to-newest when RSS lists newest first so job history keeps natural order.
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		guid := strings.TrimSpace(it.GUID)
		if guid == "" {
			guid = strings.TrimSpace(it.TorrentURL)
		}
		if guid == "" {
			guid = strings.TrimSpace(it.Title)
		}
		if guid == "" {
			continue
		}

		existing, findErr := m.store.FindDownloadJobByFeedGUID(ctx, feed.ID, guid)
		if findErr == nil && existing != nil && existing.Status != model.DownloadFailed {
			res.Skipped++
			continue
		}

		title := strings.TrimSpace(it.Title)
		if title == "" {
			title = guid
		}

		// Keyword filter (empty include matches everything — ideal for PT favorites RSS).
		if !rss.MatchKeywords(title, feed.IncludeKeywords, feed.ExcludeKeywords) {
			if existing == nil {
				_, _ = m.store.CreateDownloadJob(ctx, &model.DownloadJob{
					FeedID:      &feed.ID,
					LibraryID:   feed.LibraryID,
					ItemGUID:    guid,
					Title:       title,
					TorrentURL:  it.TorrentURL,
					TorrentHash: it.InfoHash,
					QBCategory:  feed.QBCategory,
					QBTags:      feed.QBTags,
					TotalSize:   it.Size,
					Status:      model.DownloadSkipped,
				})
			}
			res.Skipped++
			continue
		}

		// Baseline sync mode: mark existing feed items as seen without queuing downloads.
		if isInitialBaseline {
			if existing == nil {
				_, _ = m.store.CreateDownloadJob(ctx, &model.DownloadJob{
					FeedID:      &feed.ID,
					LibraryID:   feed.LibraryID,
					ItemGUID:    guid,
					Title:       title,
					TorrentURL:  it.TorrentURL,
					TorrentHash: it.InfoHash,
					QBCategory:  feed.QBCategory,
					QBTags:      feed.QBTags,
					TotalSize:   it.Size,
					Status:      model.DownloadSkipped,
				})
			}
			res.Skipped++
			continue
		}

		if it.InfoHash != "" {
			if dup, dErr := m.store.FindDownloadJobByHash(ctx, it.InfoHash); dErr == nil && dup != nil && dup.Status != model.DownloadFailed {
				if existing == nil {
					_, _ = m.store.CreateDownloadJob(ctx, &model.DownloadJob{
						FeedID:      &feed.ID,
						LibraryID:   feed.LibraryID,
						ItemGUID:    guid,
						Title:       title,
						TorrentURL:  it.TorrentURL,
						TorrentHash: it.InfoHash,
						QBCategory:  feed.QBCategory,
						QBTags:      feed.QBTags,
						TotalSize:   it.Size,
						Status:      model.DownloadSkipped,
					})
				}
				res.Skipped++
				continue
			}
		}

		savePath := strings.TrimSpace(feed.QBSavePath)
		if savePath == "" {
			savePath = defSavePath
		}
		tags := ensureTag(feed.QBTags, "qingzhou")
		opts := qbittorrent.AddOptions{
			Category: feed.QBCategory,
			SavePath: savePath,
			Tags:     tags,
			Paused:   feed.QBPaused,
		}

		hash, pushErr := m.pushToQB(ctx, title, it.TorrentURL, nil, "", feed.ProxyURL, feed.UserAgent, opts, func(resolvedHash string) bool {
			dup, dErr := m.store.FindDownloadJobByHash(ctx, resolvedHash)
			return dErr == nil && dup != nil && dup.Status != model.DownloadFailed
		})

		status := model.DownloadQueued
		errMsg := ""
		if errors.Is(pushErr, errDuplicateTorrentHash) {
			status = model.DownloadSkipped
			res.Skipped++
		} else if pushErr != nil {
			status = model.DownloadFailed
			errMsg = pushErr.Error()
			res.Failed++
		} else {
			res.Queued++
		}
		if hash == "" {
			hash = it.InfoHash
		}

		if existing != nil {
			_ = m.store.UpdateDownloadJobSubmission(ctx, existing.ID, hash, status, errMsg)
		} else {
			_, _ = m.store.CreateDownloadJob(ctx, &model.DownloadJob{
				FeedID:       &feed.ID,
				LibraryID:    feed.LibraryID,
				ItemGUID:     guid,
				Title:        title,
				TorrentURL:   it.TorrentURL,
				TorrentHash:  hash,
				QBCategory:   feed.QBCategory,
				QBTags:       tags,
				SavePath:     savePath,
				TotalSize:    it.Size,
				Status:       status,
				ErrorMessage: errMsg,
			})
		}
	}

	_ = m.store.RecordRSSFeedPoll(ctx, feed.ID, feed.SkipInitial && !feed.InitialSynced, "")
	return res, nil
}

// AddManualDownload pushes a manually supplied magnet/URL or .torrent bytes to qBittorrent and tracks it.
func (m *Manager) AddManualDownload(ctx context.Context, req ManualAddRequest) (*model.DownloadJob, error) {
	if !m.qb.Configured() {
		return nil, errors.New("请先在系统设置中启用并配置 qBittorrent")
	}
	if strings.TrimSpace(req.URL) == "" && len(req.TorrentFile) == 0 {
		return nil, errors.New("请提供磁力链接、种子 URL 或上传 .torrent 文件")
	}

	m.mu.RLock()
	defSavePath := m.defaultSavePath
	m.mu.RUnlock()

	savePath := strings.TrimSpace(req.SavePath)
	if savePath == "" {
		savePath = defSavePath
	}
	tags := ensureTag(req.Tags, "qingzhou")
	opts := qbittorrent.AddOptions{
		Category: strings.TrimSpace(req.Category),
		SavePath: savePath,
		Tags:     tags,
		Paused:   req.Paused,
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(req.Filename)
	}
	if title == "" {
		title = summarizeURLTitle(req.URL)
	}

	hash, err := m.pushToQB(ctx, title, req.URL, req.TorrentFile, req.Filename, req.ProxyURL, "", opts, nil)
	if err != nil {
		return nil, err
	}

	job, cErr := m.store.CreateDownloadJob(ctx, &model.DownloadJob{
		LibraryID:   req.LibraryID,
		Title:       title,
		TorrentURL:  strings.TrimSpace(req.URL),
		TorrentHash: hash,
		QBCategory:  opts.Category,
		QBTags:      tags,
		SavePath:    savePath,
		Status:      model.DownloadQueued,
	})
	if cErr != nil {
		return nil, cErr
	}
	_ = m.SyncQB(ctx)
	if updated, gErr := m.store.GetDownloadJob(ctx, job.ID); gErr == nil {
		return updated, nil
	}
	return job, nil
}

var errDuplicateTorrentHash = errors.New("duplicate torrent hash")

func (m *Manager) pushToQB(
	ctx context.Context,
	title, rawURL string,
	torrentFile []byte,
	filename, proxyURL, userAgent string,
	opts qbittorrent.AddOptions,
	isDupHash func(hash string) bool,
) (string, error) {
	if !m.qb.Configured() {
		return "", errors.New("未启用或未配置 qBittorrent")
	}

	if len(torrentFile) > 0 {
		hash, err := rss.ComputeTorrentInfoHash(torrentFile)
		if err != nil {
			return "", fmt.Errorf("无效的种子文件: %w", err)
		}
		if isDupHash != nil && isDupHash(hash) {
			return hash, errDuplicateTorrentHash
		}
		name := strings.TrimSpace(filename)
		if name == "" {
			name = sanitizeTorrentFilename(title)
		}
		if err := m.qb.AddTorrentBytes(ctx, name, torrentFile, opts); err != nil {
			return hash, err
		}
		return hash, nil
	}

	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("下载链接为空")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "magnet:?") {
		hash := rss.ExtractInfoHashFromMagnet(trimmed)
		if hash != "" && isDupHash != nil && isDupHash(hash) {
			return hash, errDuplicateTorrentHash
		}
		if err := m.qb.AddTorrentURL(ctx, trimmed, opts); err != nil {
			return hash, err
		}
		return hash, nil
	}

	// Fetch .torrent bytes via qingzhou-dock so PT cookies/passkeys and proxies configured on the feed work
	// even if qBittorrent has no proxy or different User-Agent.
	data, hash, err := rss.FetchTorrent(ctx, trimmed, proxyURL, userAgent)
	if err != nil {
		return "", err
	}
	if isDupHash != nil && isDupHash(hash) {
		return hash, errDuplicateTorrentHash
	}
	if err := m.qb.AddTorrentBytes(ctx, sanitizeTorrentFilename(title), data, opts); err != nil {
		return hash, err
	}
	return hash, nil
}

// SyncQB refreshes progress for tracked download jobs and triggers library scans upon completion.
func (m *Manager) SyncQB(ctx context.Context) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	if !m.qb.Configured() {
		return nil
	}

	torrents, err := m.qb.ListTorrents(ctx, "")
	if err != nil {
		return err
	}
	byHash := make(map[string]qbittorrent.Torrent, len(torrents))
	for _, t := range torrents {
		if t.Hash != "" {
			byHash[t.Hash] = t
		}
	}

	jobs, err := m.store.ListSyncableDownloadJobs(ctx)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	for i := range jobs {
		j := jobs[i]
		t, ok := byHash[strings.ToLower(j.TorrentHash)]
		if !ok {
			continue
		}

		j.SavePath = t.SavePath
		j.TotalSize = t.Size
		j.Progress = t.Progress
		j.DlSpeed = t.DlSpeed
		j.UpSpeed = t.UpSpeed
		j.EtaSec = t.ETA
		j.QBState = t.State
		if t.Category != "" {
			j.QBCategory = t.Category
		}
		if t.Tags != "" {
			j.QBTags = t.Tags
		}

		completed := qbittorrent.IsTorrentCompleted(t)
		switch {
		case completed:
			j.Status = model.DownloadCompleted
			j.ErrorMessage = ""
			if j.CompletedAt == nil {
				ts := now
				j.CompletedAt = &ts
			}
		case t.State == "error" || t.State == "missingFiles":
			j.Status = model.DownloadDownloading
			j.ErrorMessage = "qBittorrent 状态异常: " + t.State
		default:
			j.Status = model.DownloadDownloading
			j.ErrorMessage = ""
		}

		if err := m.store.UpdateDownloadJobSync(ctx, &j); err != nil {
			continue
		}

		if completed && j.ScannedAt == nil && j.LibraryID != nil && *j.LibraryID > 0 && m.tasks != nil {
			scanTask, sErr := m.tasks.EnqueueLibraryScan(ctx, *j.LibraryID)
			if sErr == nil && scanTask != nil {
				_ = m.store.MarkDownloadJobScanned(ctx, j.ID, scanTask.ID)
			}
			// If a scan for this library is already running, keep status='completed' with scanned_at=nil
			// so the next sync tick triggers the scan cleanly once the active scan completes.
		}
	}

	m.mu.Lock()
	m.lastQBSync = time.Now()
	m.mu.Unlock()
	return nil
}

// TriggerJobScan manually enqueues a library scan for a completed download job.
func (m *Manager) TriggerJobScan(ctx context.Context, jobID int64) (*model.ScanTask, error) {
	j, err := m.store.GetDownloadJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if j.LibraryID == nil || *j.LibraryID <= 0 {
		return nil, errors.New("该下载任务未绑定目标媒体库")
	}
	if m.tasks == nil {
		return nil, errors.New("任务调度器未就绪")
	}
	t, err := m.tasks.EnqueueLibraryScan(ctx, *j.LibraryID)
	if err != nil {
		return nil, err
	}
	_ = m.store.MarkDownloadJobScanned(ctx, j.ID, t.ID)
	return t, nil
}

func ensureTag(raw, required string) string {
	var tags []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		key := strings.ToLower(p)
		if !seen[key] {
			seen[key] = true
			tags = append(tags, p)
		}
	}
	req := strings.TrimSpace(required)
	if req != "" && !seen[strings.ToLower(req)] {
		tags = append(tags, req)
	}
	return strings.Join(tags, ",")
}

func sanitizeTorrentFilename(title string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		default:
			return r
		}
	}, strings.TrimSpace(title))
	if cleaned == "" {
		cleaned = "download"
	}
	if len(cleaned) > 120 {
		cleaned = cleaned[:120]
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".torrent") {
		cleaned += ".torrent"
	}
	return cleaned
}

func summarizeURLTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(trimmed), "magnet:?") {
		if dnIdx := strings.Index(trimmed, "dn="); dnIdx >= 0 {
			rest := trimmed[dnIdx+3:]
			if amp := strings.IndexByte(rest, '&'); amp >= 0 {
				rest = rest[:amp]
			}
			if rest != "" {
				return rest
			}
		}
		return "磁力下载任务"
	}
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 && idx+1 < len(trimmed) {
		name := trimmed[idx+1:]
		if q := strings.IndexByte(name, '?'); q >= 0 {
			name = name[:q]
		}
		if name != "" {
			return name
		}
	}
	return "种子下载任务"
}
