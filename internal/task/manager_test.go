package task

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	sum2, err := store.SummarizeScanTaskLogs(ctx, taskRec2.ID)
	if err != nil || sum2["relocated"] != 1 || sum2["scan_start"] != 1 || sum2["scan_end"] != 1 {
		t.Fatalf("expected relocated + start/end logs for task2, got %+v (%v)", sum2, err)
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
	logs3, logTotal3, err := store.ListScanTaskLogs(ctx, taskRec3.ID, "unmatched", "", "", 50, 0)
	if err != nil || logTotal3 != 1 || len(logs3) != 1 || logs3[0].RelPath != "Holiday.mp4" {
		t.Fatalf("expected 1 unmatched scan log for Holiday.mp4, got total=%d logs=%+v (%v)", logTotal3, logs3, err)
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

type stubProber struct{}

func (s *stubProber) Available() bool { return true }
func (s *stubProber) Probe(_ context.Context, _ string) (*probe.Result, error) {
	return &probe.Result{
		Container:   "mp4",
		DurationSec: 120,
		Width:       1920,
		Height:      1080,
		VideoCodec:  "h264",
		Streams: []model.MediaStream{
			{StreamIndex: 0, StreamType: model.StreamVideo, Codec: "h264"},
		},
	}, nil
}

func TestRescrapeLibraryAfterTMDBConfigFix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			if r.URL.Query().Get("include_adult") == "true" && r.URL.Query().Get("query") == "ABP-123" {
				_, _ = w.Write([]byte(`{"results":[{"id":9123,"title":"ABP-123 作品标题","original_title":"ABP-123","release_date":"2024-02-01"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/movie/9123":
			_, _ = w.Write([]byte(`{"id":9123,"title":"ABP-123 作品标题","original_title":"ABP-123","overview":"完整简介","release_date":"2024-02-01","poster_path":"/abp123.jpg"}`))
		case "/t/p/original/abp123.jpg":
			_, _ = w.Write([]byte("TMDB_POSTER_BYTES"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "jav")
	_ = os.MkdirAll(mediaRoot, 0o755)
	_ = os.WriteFile(filepath.Join(mediaRoot, "ABP-123.mp4"), []byte("video-bytes"), 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()

	// Step 1: initial scan with include_adult disabled -> file gets probed & saved as MatchLocal with extracted frame poster.
	_ = store.SetSettings(ctx, map[string]string{
		"tmdb_api_key":        "test-key",
		"tmdb_api_base_url":   srv.URL,
		"tmdb_image_base_url": srv.URL + "/t/p",
		"tmdb_include_adult":  "false",
	})
	mount, _ := store.CreateMount(ctx, &model.StorageMount{Name: "jav", DriverType: model.DriverLocal, BasePath: mediaRoot})
	lib, _ := store.CreateLibrary(ctx, &model.Library{Name: "JAV", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""}})

	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, &stubProber{}, &stubFrameExtractor{})
	mgr.Start(ctx)
	defer mgr.Stop()

	tk1, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk1.ID)

	items1, _, _ := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID})
	if len(items1) != 1 || items1[0].MatchStatus != model.MatchLocal || items1[0].PosterPath == "" {
		t.Fatalf("expected 1 MatchLocal item with frame poster, got %+v", items1)
	}
	origID := items1[0].ID
	origPoster := items1[0].PosterPath

	// Step 2: fix config (enable include_adult) -> normal incremental scan still skips local item,
	// whereas EnqueueLibraryRescan(ctx, lib.ID, true) re-scrapes in place and preserves probed streams.
	_ = store.SetSettings(ctx, map[string]string{"tmdb_include_adult": "true"})
	if err := mgr.ReloadTMDBConfig(ctx); err != nil {
		t.Fatal(err)
	}

	tk2, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk2.ID)
	afterNormal, _ := store.GetMediaItem(ctx, origID)
	if afterNormal.MatchStatus != model.MatchLocal {
		t.Fatalf("expected normal incremental scan to skip MatchLocal, got %+v", afterNormal)
	}

	tk3, err := mgr.EnqueueLibraryRescan(ctx, lib.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk3.ID)

	afterRescrape, err := store.GetMediaItem(ctx, origID)
	if err != nil {
		t.Fatal(err)
	}
	if afterRescrape.MatchStatus != model.MatchMatched || afterRescrape.TMDBID == nil || *afterRescrape.TMDBID != 9123 {
		t.Fatalf("expected rescrape to match TMDB #9123 in place, got %+v", afterRescrape)
	}
	if afterRescrape.PosterPath == origPoster || afterRescrape.PosterPath == "" {
		t.Fatalf("expected TMDB poster to replace frame poster (%s), got %q", origPoster, afterRescrape.PosterPath)
	}
	detail, err := store.GetItemDetail(ctx, 0, origID)
	if err != nil || len(detail.Sources) != 1 || len(detail.Sources[0].Streams) == 0 {
		t.Fatalf("expected probed streams preserved after rescrape, got %+v (%v)", detail, err)
	}
}

type stubMetaTubeScraper struct {
	enabled bool
}

func (s *stubMetaTubeScraper) Enabled() bool { return s.enabled }
func (s *stubMetaTubeScraper) UpdateConfig(cfg scraper.MetaTubeConfig) error {
	s.enabled = cfg.Enabled
	return nil
}
func (s *stubMetaTubeScraper) SearchMovie(_ context.Context, keyword string) ([]scraper.MetaTubeSearchResult, error) {
	if keyword == "SONE-979" {
		return []scraper.MetaTubeSearchResult{
			{
				ProviderID: "JavBus:SONE-979",
				Provider:   "JavBus",
				ID:         "SONE-979",
				Number:     "SONE-979",
				Title:      "サンプル作品タイトル",
				Year:       2026,
			},
		}, nil
	}
	return nil, nil
}
func (s *stubMetaTubeScraper) GetMovie(_ context.Context, rawProviderID string) (*scraper.MetaTubeMovieDetails, error) {
	return &scraper.MetaTubeMovieDetails{
		ProviderID:  rawProviderID,
		Number:      "SONE-979",
		Title:       "サンプル作品タイトル",
		Summary:     "详情简介",
		ReleaseDate: "2026-01-15",
		Year:        2026,
		RuntimeSec:  7200,
		Score:       8.9,
		Director:    "测试导演",
		Maker:       "S1 NO.1 STYLE",
		Actors:      []string{"测试女优A"},
		Genres:      []string{"单体作品", "高清"},
	}, nil
}
func (s *stubMetaTubeScraper) GetMoviePrimaryPosterBytes(_ context.Context, _ string) ([]byte, error) {
	return []byte("MT_POSTER_JPEG"), nil
}
func (s *stubMetaTubeScraper) GetMovieBackdropBytes(_ context.Context, _ string) ([]byte, error) {
	return []byte("MT_BACKDROP_JPEG"), nil
}
func (s *stubMetaTubeScraper) LookupActorAvatarAndProfile(_ context.Context, name string) (*scraper.MetaTubeActorDetails, []byte, error) {
	return &scraper.MetaTubeActorDetails{
		ProviderID: "Gfriends:" + name,
		Name:       name,
		Summary:    "女优简介",
	}, []byte("MT_ACTOR_JPEG"), nil
}

func TestMetaTubeEmbeddedScrapeAndRescrape(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "jav")
	_ = os.MkdirAll(mediaRoot, 0o755)
	_ = os.WriteFile(filepath.Join(mediaRoot, "SONE-979.2026.1080p.DMM.WEB-DL.mkv"), []byte("video-bytes"), 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()

	mount, _ := store.CreateMount(ctx, &model.StorageMount{Name: "jav", DriverType: model.DriverLocal, BasePath: mediaRoot})
	lib, _ := store.CreateLibrary(ctx, &model.Library{Name: "JAV", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""}})

	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, &stubProber{}, &stubFrameExtractor{})
	mgr.SetMetaTube(&stubMetaTubeScraper{enabled: true})
	mgr.Start(ctx)
	defer mgr.Stop()

	tk, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk.ID)

	items, _, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID})
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 MetaTube item, got %+v (%v)", items, err)
	}
	item := items[0]
	if item.MatchStatus != model.MatchMatched || item.IMDBID != "metatube:JavBus:SONE-979" {
		t.Fatalf("expected MatchMatched with metatube provider id, got %+v", item)
	}
	if item.PosterPath == "" || item.BackdropPath == "" {
		t.Fatalf("expected cached MetaTube poster and backdrop, got %+v", item)
	}

	detail, err := store.GetItemDetail(ctx, 0, item.ID)
	if err != nil || len(detail.Genres) != 2 || len(detail.Credits) != 2 {
		t.Fatalf("expected 2 genres and 2 credits (1 actor + 1 director), got genres=%d credits=%d err=%v", len(detail.Genres), len(detail.Credits), err)
	}
}

func TestIncrementalScanSyncsAddedAndDeletedExternalSubtitles(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "movies")
	_ = os.MkdirAll(mediaRoot, 0o755)
	_ = os.WriteFile(filepath.Join(mediaRoot, "Test.2025.mp4"), []byte("video-bytes"), 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "sub_sync.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()

	mount, _ := store.CreateMount(ctx, &model.StorageMount{Name: "local", DriverType: model.DriverLocal, BasePath: mediaRoot})
	lib, _ := store.CreateLibrary(ctx, &model.Library{Name: "Movies", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""}})

	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, &stubProber{}, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	// 1. Initial scan without external subtitle
	tk1, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk1.ID)

	items, _, _ := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID})
	if len(items) != 1 {
		t.Fatalf("expected 1 movie item, got %d", len(items))
	}
	itemID := items[0].ID

	// 2. Add external subtitle without modifying video file -> incremental scan must sync it
	subPath := filepath.Join(mediaRoot, "Test.2025.chs.srt")
	if err := os.WriteFile(subPath, []byte("1\n00:00:00,000 --> 00:00:01,000\n你好\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk2, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk2.ID)

	detail2, err := store.GetItemDetail(ctx, 0, itemID)
	if err != nil || len(detail2.Sources) != 1 || len(detail2.Sources[0].Streams) != 2 {
		t.Fatalf("expected 1 embedded video + 1 added external subtitle, got %+v (%v)", detail2, err)
	}

	// 3. Remove external subtitle without modifying video file -> incremental scan must prune it
	if err := os.Remove(subPath); err != nil {
		t.Fatal(err)
	}
	tk3, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk3.ID)

	detail3, err := store.GetItemDetail(ctx, 0, itemID)
	if err != nil || len(detail3.Sources) != 1 || len(detail3.Sources[0].Streams) != 1 {
		t.Fatalf("expected external subtitle pruned down to 1 embedded video stream, got %+v (%v)", detail3, err)
	}
}

func TestMixedLibraryScanAndScrapeBilingualTVAndMovie(t *testing.T) {
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "mixed")
	tvDir := filepath.Join(mediaRoot, "走马上任.Let's.Go.2026.S01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb")
	_ = os.MkdirAll(tvDir, 0o755)
	_ = os.WriteFile(filepath.Join(tvDir, "走马上任.Let's.Go.2026.S01E01.2160p.WEB-DL.H265.AAC.Clean-AilMWeb.mkv"), []byte("ep1-bytes"), 0o644)
	_ = os.WriteFile(filepath.Join(mediaRoot, "流浪地球2.The.Wandering.Earth.II.2023.2160p.WEB-DL.mkv"), []byte("mv-bytes"), 0o644)

	var searchedTVQuery, searchedMovieQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/tv":
			searchedTVQuery = r.URL.Query().Get("query")
			if searchedTVQuery == "走马上任" {
				_, _ = w.Write([]byte(`{"results":[{"id":9001,"name":"走马上任","original_name":"走马上任","first_air_date":"2026-01-01","vote_average":8.2}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/tv/9001":
			_, _ = w.Write([]byte(`{"id":9001,"name":"走马上任","original_name":"走马上任","first_air_date":"2026-01-01","vote_average":8.2,"seasons":[{"season_number":1}]}`))
		case "/tv/9001/season/1":
			_, _ = w.Write([]byte(`{"id":9101,"season_number":1,"name":"第 1 季","episodes":[{"id":9201,"season_number":1,"episode_number":1,"name":"第一集"}]}`))
		case "/search/movie":
			searchedMovieQuery = r.URL.Query().Get("query")
			if searchedMovieQuery == "流浪地球2" {
				_, _ = w.Write([]byte(`{"results":[{"id":842675,"title":"流浪地球2","original_title":"流浪地球2","release_date":"2023-01-22","vote_average":8.0}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/movie/842675":
			_, _ = w.Write([]byte(`{"id":842675,"title":"流浪地球2","original_title":"流浪地球2","release_date":"2023-01-22","runtime":173,"vote_average":8.0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	db, err := repository.OpenSQLite(filepath.Join(tmp, "mixed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()

	mount, err := store.CreateMount(ctx, &model.StorageMount{Name: "local", DriverType: model.DriverLocal, BasePath: mediaRoot})
	if err != nil {
		t.Fatal(err)
	}
	lib, err := store.CreateLibrary(ctx, &model.Library{Name: "综合媒体库", MediaType: model.MediaTypeMixed, MountID: mount.ID, RootPaths: []string{""}})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.SetSettings(ctx, map[string]string{
		"tmdb_api_key":      "test-key",
		"tmdb_api_base_url": ts.URL,
	}); err != nil {
		t.Fatal(err)
	}
	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, &stubProber{}, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	tk, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk.ID)

	if searchedTVQuery != "走马上任" {
		t.Fatalf("expected TV search query '走马上任', got %q", searchedTVQuery)
	}
	if searchedMovieQuery != "流浪地球2" {
		t.Fatalf("expected Movie search query '流浪地球2', got %q", searchedMovieQuery)
	}

	movies, _, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID, ItemTypes: []model.ItemType{model.ItemMovie}})
	if err != nil || len(movies) != 1 || movies[0].Title != "流浪地球2" || movies[0].TMDBID == nil || *movies[0].TMDBID != 842675 {
		t.Fatalf("unexpected movies in mixed library: %+v (%v)", movies, err)
	}
	series, _, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID, ItemTypes: []model.ItemType{model.ItemSeries}})
	if err != nil || len(series) != 1 || series[0].Title != "走马上任" || series[0].TMDBID == nil || *series[0].TMDBID != 9001 {
		t.Fatalf("unexpected series in mixed library: %+v (%v)", series, err)
	}
}

func TestPickBestSearchResultWordBoundary(t *testing.T) {
	results := []scraper.SearchResult{
		{TMDBID: 890770, Title: "伦纳德·马尔廷精选加拿大国家电影局动画集", OriginalTitle: "Leonard Maltin's Animation Favorites from the Film Board of Canada", Year: 1994},
		{TMDBID: 101, Title: "这个杀手不太冷", OriginalTitle: "Léon: The Professional", Year: 1994},
	}
	if containsQueryWord(strings.ToLower(results[0].OriginalTitle), "leon") {
		t.Fatalf("expected 'leon' not to match word prefix in %q", results[0].OriginalTitle)
	}
	if !containsQueryWord("the professional leon", "leon") {
		t.Fatalf("expected 'leon' to match standalone word")
	}
	if !containsQueryWord("流浪地球2：太空电梯", "流浪地球") {
		t.Fatalf("expected CJK substring match to remain enabled")
	}
	best := pickBestSearchResult(results, "Leon", 1994, false)
	if best == nil || best.TMDBID != 101 {
		t.Fatalf("expected accent-folded 'Leon' to pick TMDB #101 over #890770, got %+v", best)
	}
}

func TestRescrapeRematchesAutoMatchedMovie(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	mediaRoot := filepath.Join(tmp, "media")
	mediaDir := filepath.Join(mediaRoot, "这个杀手不太冷.Leon.1994.Extended.Remastered.BluRay.1080p.x265.10bit.2Audio.MNHD-FRDS")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(mediaDir, "Leon.1994.Extended.Remastered.BluRay.1080p.x265.10bit.2Audio.MNHD-FRDS.mkv")
	if err := os.WriteFile(videoPath, []byte("fake video content"), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeTMDB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/movie":
			q := r.URL.Query().Get("query")
			if q == "这个杀手不太冷" || strings.EqualFold(q, "Leon") {
				_, _ = w.Write([]byte(`{"results":[{"id":101,"title":"这个杀手不太冷","original_title":"Léon","release_date":"1994-09-14"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/movie/101":
			_, _ = w.Write([]byte(`{"id":101,"title":"这个杀手不太冷","original_title":"Léon","release_date":"1994-09-14"}`))
		case "/movie/890770":
			_, _ = w.Write([]byte(`{"id":890770,"title":"伦纳德·马尔廷精选加拿大国家电影局动画集","original_title":"Leonard Maltin's Animation Favorites from the Film Board of Canada","release_date":"1994-06-01"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeTMDB.Close()

	db, err := repository.OpenSQLite(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)

	mount, err := store.CreateMount(ctx, &model.StorageMount{
		Name: "local", DriverType: model.DriverLocal, BasePath: mediaRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	lib, err := store.CreateLibrary(ctx, &model.Library{
		Name: "电影", MediaType: model.MediaTypeMixed, MountID: mount.ID, RootPaths: []string{""},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.SetSettings(ctx, map[string]string{
		"tmdb_api_key":      "test-key",
		"tmdb_api_base_url": fakeTMDB.URL,
	}); err != nil {
		t.Fatal(err)
	}
	tmdbClient, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := NewManager(store, tmdbClient, imgCache, &stubProber{}, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	// Initial scan creates the item, then simulate an earlier wrong auto-match (TMDB #890770).
	tk1, err := mgr.EnqueueLibraryScan(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk1.ID)

	items, _, err := store.ListMediaItems(ctx, repository.ItemFilter{LibraryID: lib.ID})
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 movie, got %+v (%v)", items, err)
	}
	wrongID := int64(890770)
	if err := store.UpdateMediaItemMetadata(ctx, items[0].ID, &model.MediaItem{
		Title: "伦纳德·马尔廷精选加拿大国家电影局动画集", TMDBID: &wrongID, MatchStatus: model.MatchMatched,
	}); err != nil {
		t.Fatal(err)
	}

	// Force rescrape must re-search and correct the auto-matched item from #890770 to #101.
	tk2, err := mgr.EnqueueLibraryRescan(ctx, lib.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk2.ID)

	updated, err := store.GetMediaItem(ctx, items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.TMDBID == nil || *updated.TMDBID != 101 || updated.Title != "这个杀手不太冷" {
		t.Fatalf("expected force rescrape to rematch #890770 -> #101, got %+v", updated)
	}

	// Manual binding must still be preserved on force rescrape.
	if err := store.UpdateMediaItemMetadata(ctx, items[0].ID, &model.MediaItem{
		Title: "手动绑定标题", TMDBID: &wrongID, MatchStatus: model.MatchManual,
	}); err != nil {
		t.Fatal(err)
	}
	tk3, err := mgr.EnqueueLibraryRescan(ctx, lib.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	waitForTask(t, store, tk3.ID)

	manualAfter, err := store.GetMediaItem(ctx, items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if manualAfter.TMDBID == nil || *manualAfter.TMDBID != 890770 || manualAfter.MatchStatus != model.MatchManual {
		t.Fatalf("expected manual binding to be preserved on force rescrape, got %+v", manualAfter)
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
