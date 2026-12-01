package task

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/probe"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
)

type stubFrameExtractor struct{}

func (s *stubFrameExtractor) Available() bool { return true }
func (s *stubFrameExtractor) ExtractFrame(_ context.Context, _ string, _ int) ([]byte, error) {
	return []byte("FAKE_JPEG_FRAME"), nil
}

func TestScanAndScrapePipelineWithMockTMDBAndRelocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			q := r.URL.Query().Get("query")
			switch q {
			case "Inception":
				_, _ = w.Write([]byte(`{"results":[{"id":27205,"title":"盗梦空间","original_title":"Inception","release_date":"2010-07-16"}]}`))
			case "Holiday":
				_, _ = w.Write([]byte(`{"results":[{"id":1581,"title":"The Holiday","original_title":"The Holiday","release_date":"2006-12-08"}]}`))
			default:
				_, _ = w.Write([]byte(`{"results":[]}`))
			}
		case "/movie/27205":
			_, _ = w.Write([]byte(`{
				"id":27205,"imdb_id":"tt1375666","title":"盗梦空间","original_title":"Inception",
				"overview":"偷梦","release_date":"2010-07-16","runtime":148,"vote_average":8.4,
				"genres":[{"id":878,"name":"科幻"}],
				"credits":{"cast":[{"id":6193,"name":"莱昂纳多","character":"Cobb","order":0}]}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "media")
	movieDir := filepath.Join(mediaRoot, "Inception.2010")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origFile := filepath.Join(movieDir, "Inception.2010.1080p.mkv")
	if err := os.WriteFile(origFile, []byte("movie-payload-123456"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "Inception.2010.sample.mkv"), []byte("sample-payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := repository.OpenSQLite(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()

	_ = store.SetSettings(ctx, map[string]string{
		"tmdb_api_key":      "test-key",
		"tmdb_api_base_url": srv.URL,
	})
	mount, _ := store.CreateMount(ctx, &model.StorageMount{Name: "local", DriverType: model.DriverLocal, BasePath: mediaRoot})
	lib, _ := store.CreateLibrary(ctx, &model.Library{Name: "Movies", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""}})

	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, nil, &stubFrameExtractor{})
	mgr.Start(ctx)
	defer mgr.Stop()

	taskRec, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatalf("EnqueueLibraryScan: %v", err)
	}

	waitForTask(t, store, taskRec.ID)

	items, total, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID})
	if err != nil || total != 1 {
		t.Fatalf("expected 1 movie item (main + sample grouped), got total=%d err=%v", total, err)
	}
	detail, err := store.GetItemDetail(ctx, 0, items[0].ID)
	if err != nil || len(detail.Sources) != 2 {
		t.Fatalf("expected 2 sources attached to same movie, got %+v (%v)", detail, err)
	}

	// Move movie file to a renamed folder and rescan: fingerprint should relocate without duplicating item.
	renamedDir := filepath.Join(mediaRoot, "Inception_Moved")
	if err := os.MkdirAll(renamedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(origFile, filepath.Join(renamedDir, "Inception.renamed.mkv")); err != nil {
		t.Fatal(err)
	}

	taskRec2, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, taskRec2.ID)

	_, total2, _ := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID})
	if total2 != 1 {
		t.Fatalf("expected relocated movie not to duplicate item, got total=%d", total2)
	}

	// Self-shot personal video with 0 TMDB results should become MatchLocal and extract frame poster automatically.
	// Ambiguous match ("Holiday.mp4" -> "The Holiday" without year) should become MatchUnmatched without false-matching.
	if err := os.WriteFile(filepath.Join(mediaRoot, "My_Trip_2026.mp4"), []byte("home-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaRoot, "Holiday.mp4"), []byte("holiday-clip"), 0o644); err != nil {
		t.Fatal(err)
	}
	taskRec3, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, taskRec3.ID)

	localItems, localTotal, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID, MatchStatus: string(model.MatchLocal)})
	if err != nil || localTotal != 1 {
		t.Fatalf("expected 1 local personal video item, got total=%d err=%v", localTotal, err)
	}
	if localItems[0].PosterPath == "" {
		t.Fatalf("expected extracted video frame poster path, got empty")
	}

	unmatchedItems, unmatchedTotal, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID, MatchStatus: string(model.MatchUnmatched)})
	if err != nil || unmatchedTotal != 1 || unmatchedItems[0].Title != "Holiday" {
		t.Fatalf("expected Holiday to land in unmatched, got total=%d items=%+v err=%v", unmatchedTotal, unmatchedItems, err)
	}
	markedLocal, err := mgr.MarkItemLocal(ctx, unmatchedItems[0].ID)
	if err != nil || markedLocal.MatchStatus != model.MatchLocal || markedLocal.PosterPath == "" {
		t.Fatalf("expected MarkItemLocal to mark local and extract frame poster, got %+v (%v)", markedLocal, err)
	}
	var _ probe.FrameExtractor = (*stubFrameExtractor)(nil)
}

func TestAdultCodeScanAndIncludeAdultPropagation(t *testing.T) {
	var seenIncludeAdult string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			seenIncludeAdult = r.URL.Query().Get("include_adult")
			q := r.URL.Query().Get("query")
			if seenIncludeAdult != "true" {
				_, _ = w.Write([]byte(`{"results":[]}`))
				return
			}
			switch q {
			case "FC2-PPV-1234567":
				_, _ = w.Write([]byte(`{"results":[{"id":9001,"title":"FC2-PPV-1234567 サンプル作品","original_title":"FC2-PPV-1234567","release_date":"2024-01-10"}]}`))
			case "JUQ 2023":
				_, _ = w.Write([]byte(`{"results":[{"id":9002,"title":"JUQ2023 タイトル","original_title":"JUQ-2023","release_date":"2023-05-01"}]}`))
			default:
				_, _ = w.Write([]byte(`{"results":[]}`))
			}
		case "/movie/9001":
			_, _ = w.Write([]byte(`{"id":9001,"title":"FC2-PPV-1234567 サンプル作品","original_title":"FC2-PPV-1234567","release_date":"2024-01-10"}`))
		case "/movie/9002":
			_, _ = w.Write([]byte(`{"id":9002,"title":"JUQ2023 タイトル","original_title":"JUQ-2023","release_date":"2023-05-01"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "adult")
	_ = os.MkdirAll(mediaRoot, 0o755)
	_ = os.WriteFile(filepath.Join(mediaRoot, "FC2-PPV-1234567.mp4"), []byte("fc2"), 0o644)
	_ = os.WriteFile(filepath.Join(mediaRoot, "JUQ-2023.mp4"), []byte("juq"), 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()
	_ = store.SetSettings(ctx, map[string]string{
		"tmdb_api_key":       "test-key",
		"tmdb_api_base_url":  srv.URL,
		"tmdb_include_adult": "true",
	})

	mount, _ := store.CreateMount(ctx, &model.StorageMount{Name: "adult", DriverType: model.DriverLocal, BasePath: mediaRoot})
	lib, _ := store.CreateLibrary(ctx, &model.Library{Name: "Adult", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""}})

	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, nil, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	tk, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk.ID)

	if seenIncludeAdult != "true" {
		t.Fatalf("expected include_adult=true on TMDB request, got %q", seenIncludeAdult)
	}
	matchedItems, total, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID, MatchStatus: string(model.MatchMatched)})
	if err != nil || total != 2 {
		t.Fatalf("expected 2 matched catalog items, got total=%d items=%+v err=%v", total, matchedItems, err)
	}
}

func waitForTask(t *testing.T, store *repository.Store, taskID int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tk, err := store.GetScanTask(context.Background(), taskID)
		if err == nil && (tk.Status == model.TaskCompleted || tk.Status == model.TaskFailed) {
			if tk.Status == model.TaskFailed {
				t.Fatalf("task %d failed: %s", taskID, tk.ErrorMessage)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for task %d", taskID)
}
