package task

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/probe"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scanner"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/robfig/cron/v3"
)

// Event represents an SSE progress notification for connected admin UIs.
type Event struct {
	Type string             `json:"type"`
	Task *model.ScanTask    `json:"task,omitempty"`
	Log  *model.ScanTaskLog `json:"log,omitempty"`
}

const (
	TaskTypeScanLibrary     = "scan_library"
	TaskTypeRescrapeLibrary = "rescrape_library"
)

// MetaTubeScraper abstracts the embedded metatube-sdk-go client for JAV / adult catalog scraping.
type MetaTubeScraper interface {
	Enabled() bool
	UpdateConfig(cfg scraper.MetaTubeConfig) error
	SearchMovie(ctx context.Context, keyword string) ([]scraper.MetaTubeSearchResult, error)
	GetMovie(ctx context.Context, rawProviderID string) (*scraper.MetaTubeMovieDetails, error)
	GetMoviePrimaryPosterBytes(ctx context.Context, rawProviderID string) ([]byte, error)
	GetMovieBackdropBytes(ctx context.Context, rawProviderID string) ([]byte, error)
	LookupActorAvatarAndProfile(ctx context.Context, name string) (*scraper.MetaTubeActorDetails, []byte, error)
}

// Manager orchestrates async scan/scrape tasks, cron schedules, and filesystem watchers.
type Manager struct {
	store          *repository.Store
	tmdb           *scraper.TMDBClient
	metatube       MetaTubeScraper
	imgCache       *imagecache.Cache
	prober         probe.Prober
	frameExtractor probe.FrameExtractor
	cronRunner     *cron.Cron
	watcher        *scanner.Watcher

	queue      chan int64
	mu         sync.Mutex
	activeLibs map[int64]bool

	subMu       sync.RWMutex
	subscribers map[chan Event]struct{}

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager creates a task Manager.
func NewManager(store *repository.Store, tmdb *scraper.TMDBClient, imgCache *imagecache.Cache, prober probe.Prober, frameExtractor probe.FrameExtractor) *Manager {
	return &Manager{
		store:          store,
		tmdb:           tmdb,
		imgCache:       imgCache,
		prober:         prober,
		frameExtractor: frameExtractor,
		cronRunner:     cron.New(),
		queue:          make(chan int64, 64),
		activeLibs:     make(map[int64]bool),
		subscribers:    make(map[chan Event]struct{}),
	}
}

// SetMetaTube attaches the embedded MetaTube scraper engine for catalog/JAV codes.
func (m *Manager) SetMetaTube(mt MetaTubeScraper) {
	m.metatube = mt
}

// Start recovers interrupted tasks, starts worker goroutines, and loads library cron schedules.
func (m *Manager) Start(ctx context.Context) {
	m.ctx, m.cancel = context.WithCancel(ctx)
	if err := m.store.RecoverStuckTasks(m.ctx); err != nil {
		log.Printf("warning: failed to recover stuck tasks: %v", err)
	}
	_ = m.ReloadTMDBConfig(m.ctx)

	m.wg.Add(1)
	go m.workerLoop()

	m.ReloadCron()
	m.cronRunner.Start()
}

// Stop gracefully drains workers and stops cron schedules.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	stopCtx := m.cronRunner.Stop()
	<-stopCtx.Done()
	m.wg.Wait()
}

// Subscribe registers an SSE subscriber channel.
func (m *Manager) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 32)
	m.subMu.Lock()
	m.subscribers[ch] = struct{}{}
	m.subMu.Unlock()
	return ch, func() {
		m.subMu.Lock()
		delete(m.subscribers, ch)
		close(ch)
		m.subMu.Unlock()
	}
}

func (m *Manager) broadcast(evType string, task *model.ScanTask) {
	m.broadcastEvent(Event{Type: evType, Task: task})
}

func (m *Manager) broadcastEvent(ev Event) {
	m.subMu.RLock()
	defer m.subMu.RUnlock()
	for ch := range m.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (m *Manager) emitTaskLog(ctx context.Context, entry *model.ScanTaskLog) {
	if entry == nil {
		return
	}
	saved, err := m.store.InsertScanTaskLog(ctx, entry)
	if err != nil {
		return
	}
	m.broadcastEvent(Event{Type: "task_log", Log: saved})
}

// ReloadTMDBConfig applies TMDB and embedded MetaTube scraper settings from system_settings.
func (m *Manager) ReloadTMDBConfig(ctx context.Context) error {
	settings, err := m.store.GetAllSettings(ctx)
	if err != nil {
		return err
	}
	if err := m.tmdb.UpdateConfig(scraper.TMDBConfig{
		APIKey:       settings["tmdb_api_key"],
		ProxyURL:     settings["tmdb_proxy_url"],
		APIBaseURL:   settings["tmdb_api_base_url"],
		ImageBaseURL: settings["tmdb_image_base_url"],
		PrimaryLang:  "zh-CN",
		FallbackLang: "en-US",
		IncludeAdult: strings.EqualFold(strings.TrimSpace(settings["tmdb_include_adult"]), "true"),
	}); err != nil {
		return err
	}
	if m.metatube != nil {
		mtProxy := strings.TrimSpace(settings["metatube_proxy_url"])
		if mtProxy == "" {
			mtProxy = strings.TrimSpace(settings["tmdb_proxy_url"])
		}
		mtEnabled := !strings.EqualFold(strings.TrimSpace(settings["metatube_enabled"]), "false")
		if err := m.metatube.UpdateConfig(scraper.MetaTubeConfig{
			Enabled:  mtEnabled,
			ProxyURL: mtProxy,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ReloadCron refreshes cron schedules from all configured libraries.
// On failure to read libraries, existing schedules are preserved.
func (m *Manager) ReloadCron() {
	libs, err := m.store.ListLibraries(context.Background())
	if err != nil {
		log.Printf("warning: cron reload failed, keeping existing schedules: %v", err)
		return
	}
	// Only clear old entries after successfully reading the library list.
	for _, entry := range m.cronRunner.Entries() {
		m.cronRunner.Remove(entry.ID)
	}
	for _, lib := range libs {
		if lib.ScanCron == "" {
			continue
		}
		libID := lib.ID
		if _, err := m.cronRunner.AddFunc(lib.ScanCron, func() {
			_, _ = m.EnqueueLibraryScan(context.Background(), libID)
		}); err != nil {
			log.Printf("invalid scan_cron %q for library %d: %v", lib.ScanCron, lib.ID, err)
		}
	}
}

// EnqueueLibraryScan queues an asynchronous scan+probe+scrape task for libraryID.
func (m *Manager) EnqueueLibraryScan(ctx context.Context, libraryID int64) (*model.ScanTask, error) {
	return m.EnqueueLibraryRescan(ctx, libraryID, false)
}

// EnqueueLibraryRescan queues an asynchronous scan task; when force is true,
// existing local/unmatched items are re-queried against TMDB and existing items refresh metadata.
func (m *Manager) EnqueueLibraryRescan(ctx context.Context, libraryID int64, force bool) (*model.ScanTask, error) {
	m.mu.Lock()
	if m.activeLibs[libraryID] {
		m.mu.Unlock()
		return nil, fmt.Errorf("媒体库 #%d 正在扫描中，请勿重复提交任务", libraryID)
	}
	m.activeLibs[libraryID] = true
	m.mu.Unlock()

	taskType := TaskTypeScanLibrary
	if force {
		taskType = TaskTypeRescrapeLibrary
	}

	libIDPtr := libraryID
	t, err := m.store.CreateScanTask(ctx, &model.ScanTask{
		TaskType:  taskType,
		LibraryID: &libIDPtr,
	})
	if err != nil {
		m.mu.Lock()
		delete(m.activeLibs, libraryID)
		m.mu.Unlock()
		return nil, err
	}

	m.broadcast("task_created", t)
	select {
	case m.queue <- t.ID:
	default:
		// If channel full, spawn non-blocking enqueue after worker frees up.
		go func(id int64) {
			select {
			case m.queue <- id:
			case <-m.ctx.Done():
			}
		}(t.ID)
	}
	return t, nil
}

// StartWatcher watches all local library directories when watch_enabled = true.
func (m *Manager) StartWatcher(ctx context.Context) (*scanner.Watcher, error) {
	w, err := scanner.NewWatcher(0, func(libraryID int64) {
		_, _ = m.EnqueueLibraryScan(context.Background(), libraryID)
	})
	if err != nil {
		return nil, err
	}
	m.watcher = w
	m.SyncWatcherRoots(ctx, w)
	go func() {
		_ = w.Run(ctx)
	}()
	return w, nil
}

// SyncWatcher re-registers watcher roots from all configured libraries.
// Call this after library create/update/delete to pick up new watch directories.
func (m *Manager) SyncWatcher() {
	if m.watcher == nil {
		return
	}
	m.SyncWatcherRoots(context.Background(), m.watcher)
}

// SyncWatcherRoots registers local root directories of watch-enabled libraries.
func (m *Manager) SyncWatcherRoots(ctx context.Context, w *scanner.Watcher) {
	if w == nil {
		return
	}
	libs, err := m.store.ListLibraries(ctx)
	if err != nil {
		return
	}
	for _, lib := range libs {
		if !lib.WatchEnabled {
			continue
		}
		mount, err := m.store.GetMount(ctx, lib.MountID)
		if err != nil || mount.DriverType != model.DriverLocal {
			continue
		}
		var absRoots []string
		roots := lib.RootPaths
		if len(roots) == 0 {
			roots = []string{""}
		}
		for _, r := range roots {
			if r == "" {
				absRoots = append(absRoots, mount.BasePath)
			} else {
				absRoots = append(absRoots, mount.BasePath+"/"+r)
			}
		}
		_ = w.WatchLibrary(lib.ID, absRoots)
	}
}

func (m *Manager) workerLoop() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case taskID := <-m.queue:
			m.runTask(taskID)
		}
	}
}

func (m *Manager) runTask(taskID int64) {
	t, err := m.store.GetScanTask(m.ctx, taskID)
	if err != nil || t.LibraryID == nil {
		return
	}
	libID := *t.LibraryID
	defer func() {
		m.mu.Lock()
		delete(m.activeLibs, libID)
		m.mu.Unlock()
	}()

	_ = m.store.MarkTaskRunning(m.ctx, taskID)
	t, _ = m.store.GetScanTask(m.ctx, taskID)
	m.broadcast("task_started", t)

	forceRescrape := t != nil && t.TaskType == TaskTypeRescrapeLibrary
	err = m.executeLibraryScan(m.ctx, taskID, libID, forceRescrape)
	if err != nil {
		m.emitTaskLog(m.ctx, &model.ScanTaskLog{
			TaskID: taskID,
			Level:  "error",
			Action: "error",
			Detail: fmt.Sprintf("扫库任务异常中止: %v", err),
		})
		_ = m.store.FinishTask(m.ctx, taskID, model.TaskFailed, err.Error())
		if updated, gErr := m.store.GetScanTask(m.ctx, taskID); gErr == nil {
			m.broadcast("task_failed", updated)
		}
		return
	}

	_ = m.store.FinishTask(m.ctx, taskID, model.TaskCompleted, "")
	_ = m.store.TouchLibraryScanned(m.ctx, libID)
	if updated, gErr := m.store.GetScanTask(m.ctx, taskID); gErr == nil {
		m.broadcast("task_completed", updated)
	}
}

var _ = json.Marshal
