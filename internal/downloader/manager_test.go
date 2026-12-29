package downloader

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/qbittorrent"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
)

type fakeTaskTrigger struct {
	mu           sync.Mutex
	conflictOnce bool
	nextID       int64
	scannedLibs  []int64
}

func (f *fakeTaskTrigger) EnqueueLibraryScan(_ context.Context, libraryID int64) (*model.ScanTask, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conflictOnce {
		f.conflictOnce = false
		return nil, errors.New("正在扫描中，请勿重复提交任务")
	}
	f.nextID++
	f.scannedLibs = append(f.scannedLibs, libraryID)
	return &model.ScanTask{ID: f.nextID}, nil
}

func makeTestTorrent(name string) ([]byte, string) {
	infoDict := fmt.Sprintf("d6:lengthi4096e4:name%d:%s12:piece lengthi262144e6:pieces20:12345678901234567890e", len(name), name)
	full := append([]byte("d8:announce19:http://tr.local/ann4:info"), []byte(infoDict)...)
	full = append(full, 'e')
	sum := sha1.Sum([]byte(infoDict))
	return full, hex.EncodeToString(sum[:])
}

func TestRSSPollDedupeProgressAndAutoScan(t *testing.T) {
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "dl.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()

	mount, err := store.CreateMount(ctx, &model.StorageMount{
		Name: "local", DriverType: model.DriverLocal, BasePath: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	lib, err := store.CreateLibrary(ctx, &model.Library{
		Name: "Movies", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""},
	})
	if err != nil {
		t.Fatal(err)
	}

	t1Bytes, t1Hash := makeTestTorrent("Dune.Part.Two.2024.2160p.mkv")
	t2Bytes, t2Hash := makeTestTorrent("Old.Baseline.1080p.mkv")

	var mu sync.Mutex
	rssIncludeT1 := true
	ptSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		incT1 := rssIncludeT1
		mu.Unlock()
		switch r.URL.Path {
		case "/rss":
			item1 := ""
			if incT1 {
				item1 = fmt.Sprintf(`
    <item>
      <title>Dune.Part.Two.2024.2160p</title>
      <guid>pt-101</guid>
      <enclosure url="%s/dl/101.torrent" length="25000000000" type="application/x-bittorrent" />
    </item>`, "http://"+r.Host)
			}
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><rss version="2.0"><channel><title>Favorites</title>%s
    <item>
      <title>Old.Baseline.1080p</title>
      <guid>pt-100</guid>
      <enclosure url="%s/dl/100.torrent" length="8000000000" type="application/x-bittorrent" />
    </item></channel></rss>`, item1, "http://"+r.Host)
		case "/dl/101.torrent":
			_, _ = w.Write(t1Bytes)
		case "/dl/100.torrent":
			_, _ = w.Write(t2Bytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ptSrv.Close()

	var qbMu sync.Mutex
	addedTorrents := 0
	var lastAddedSavePath, lastAddedAutoTMM string
	qbTorrents := make(map[string]qbittorrent.Torrent)
	qbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/add":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				t.Fatal(err)
			}
			f, _, err := r.FormFile("torrents")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(f)
			_ = f.Close()
			qbMu.Lock()
			addedTorrents++
			lastAddedSavePath = r.FormValue("savepath")
			lastAddedAutoTMM = r.FormValue("autoTMM")
			h := t1Hash
			if string(b) == string(t2Bytes) {
				h = t2Hash
			}
			qbTorrents[h] = qbittorrent.Torrent{
				Hash:     h,
				Name:     "Dune.Part.Two.2024.2160p",
				Size:     25000000000,
				Progress: 0.45,
				DlSpeed:  10485760,
				State:    "downloading",
				Category: r.FormValue("category"),
				Tags:     r.FormValue("tags"),
				SavePath: r.FormValue("savepath"),
			}
			qbMu.Unlock()
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			qbMu.Lock()
			list := make([]qbittorrent.Torrent, 0, len(qbTorrents))
			for _, tr := range qbTorrents {
				list = append(list, tr)
			}
			qbMu.Unlock()
			_ = json.NewEncoder(w).Encode(list)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer qbSrv.Close()

	if err := store.SetSettings(ctx, map[string]string{
		"qb_enabled":           "true",
		"qb_url":               qbSrv.URL,
		"qb_username":          "admin",
		"qb_password":          "pw",
		"qb_default_save_path": "/downloads",
	}); err != nil {
		t.Fatal(err)
	}

	qbCli, err := qbittorrent.NewClient(qbittorrent.Config{})
	if err != nil {
		t.Fatal(err)
	}
	trigger := &fakeTaskTrigger{conflictOnce: true}
	mgr := NewManager(store, qbCli, trigger)
	if err := mgr.ReloadConfig(ctx); err != nil {
		t.Fatal(err)
	}

	// Test SkipInitial baseline first (RSS currently only has pt-100).
	mu.Lock()
	rssIncludeT1 = false
	mu.Unlock()
	feed, err := store.CreateRSSFeed(ctx, &model.RSSFeed{
		Name:        "PT Bookmarks",
		URL:         ptSrv.URL + "/rss",
		Enabled:     true,
		LibraryID:   &lib.ID,
		QBCategory:  "movies",
		QBTags:      "pt,favorites",
		SkipInitial: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	res1, err := mgr.PollFeed(ctx, feed.ID)
	if err != nil {
		t.Fatalf("initial PollFeed: %v", err)
	}
	if res1.Queued != 0 || res1.Skipped != 1 {
		t.Fatalf("expected baseline skip: %+v", res1)
	}

	// Now user bookmarks pt-101 in PT site -> appears in RSS!
	mu.Lock()
	rssIncludeT1 = true
	mu.Unlock()
	res2, err := mgr.PollFeed(ctx, feed.ID)
	if err != nil {
		t.Fatalf("second PollFeed: %v", err)
	}
	if res2.Queued != 1 || addedTorrents != 1 {
		t.Fatalf("expected 1 queued download, got res=%+v added=%d", res2, addedTorrents)
	}
	qbMu.Lock()
	gotSavePath, gotAutoTMM := lastAddedSavePath, lastAddedAutoTMM
	qbMu.Unlock()
	if gotSavePath != "/downloads" || gotAutoTMM != "false" {
		t.Fatalf("expected default savepath=/downloads and autoTMM=false, got savepath=%q autoTMM=%q", gotSavePath, gotAutoTMM)
	}

	// Polling again must NOT re-push pt-101.
	res3, err := mgr.PollFeed(ctx, feed.ID)
	if err != nil {
		t.Fatalf("third PollFeed: %v", err)
	}
	if res3.Queued != 0 || addedTorrents != 1 {
		t.Fatalf("expected deduplication on repeat poll: res=%+v added=%d", res3, addedTorrents)
	}

	// Sync progress while downloading
	if err := mgr.SyncQB(ctx); err != nil {
		t.Fatal(err)
	}
	job, err := store.FindDownloadJobByHash(ctx, t1Hash)
	if err != nil || job.Status != model.DownloadDownloading || job.Progress != 0.45 {
		t.Fatalf("expected downloading 45%%, got job=%+v err=%v", job, err)
	}

	// Mark completed in qB; first SyncQB hits scan conflict so status stays completed (pending scan retry)
	qbMu.Lock()
	tr := qbTorrents[t1Hash]
	tr.Progress = 1.0
	tr.AmountLeft = 0
	tr.DlSpeed = 0
	tr.State = "uploading"
	qbTorrents[t1Hash] = tr
	qbMu.Unlock()

	if err := mgr.SyncQB(ctx); err != nil {
		t.Fatal(err)
	}
	job, _ = store.FindDownloadJobByHash(ctx, t1Hash)
	if job.Status != model.DownloadCompleted || job.ScannedAt != nil {
		t.Fatalf("expected completed waiting retry after scan conflict, got %+v", job)
	}

	// Next SyncQB retries scan cleanly and marks job scanned!
	if err := mgr.SyncQB(ctx); err != nil {
		t.Fatal(err)
	}
	job, _ = store.FindDownloadJobByHash(ctx, t1Hash)
	if job.Status != model.DownloadScanned || job.ScannedAt == nil || job.ScanTaskID == nil || *job.ScanTaskID != 1 {
		t.Fatalf("expected scanned job with scan_task_id=1, got %+v", job)
	}
	if len(trigger.scannedLibs) != 1 || trigger.scannedLibs[0] != lib.ID {
		t.Fatalf("expected library %d scanned once, got %v", lib.ID, trigger.scannedLibs)
	}
}
