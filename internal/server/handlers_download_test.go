package server

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/downloader"
	imagecache "github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/qbittorrent"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/qingzhou-dev/qingzhou-dock/internal/task"
)

func TestServerDownloadAndRSSAdminWorkflow(t *testing.T) {
	tmp := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmp, "dl_srv.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := repository.NewStore(db)
	ctx := context.Background()
	tmdb, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	taskMgr := task.NewManager(store, tmdb, imgCache, nil, nil)
	taskMgr.Start(ctx)
	defer taskMgr.Stop()

	qbCli, _ := qbittorrent.NewClient(qbittorrent.Config{})
	dlMgr := downloader.NewManager(store, qbCli, taskMgr)
	dlMgr.Start(ctx)
	defer dlMgr.Stop()

	srv := New(store, taskMgr, tmdb, imgCache, "test-jwt-secret-download-1234567890", tmp)
	srv.SetDownloader(dlMgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	infoDict := []byte("d6:lengthi1024e4:name9:movie.mkv12:piece lengthi262144e6:pieces20:12345678901234567890e")
	torrentBytes := append([]byte("d8:announce19:http://tr.local/ann4:info"), infoDict...)
	torrentBytes = append(torrentBytes, 'e')
	sum := sha1.Sum(infoDict)
	hash := hex.EncodeToString(sum[:])

	ptSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss":
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><rss version="2.0"><channel><title>PT</title>
<item><title>Movie.2026.2160p</title><guid>pt-1</guid><enclosure url="http://%s/dl.torrent" length="1024" type="application/x-bittorrent"/></item>
</channel></rss>`, r.Host)
		case "/dl.torrent":
			_, _ = w.Write(torrentBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ptSrv.Close()

	paused := false
	qbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid1", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			_, _ = w.Write([]byte("v5.0.2"))
		case "/api/v2/torrents/categories":
			_, _ = w.Write([]byte(`{"movies":{}}`))
		case "/api/v2/torrents/add":
			_, _ = io.ReadAll(r.Body)
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			state := "downloading"
			if paused {
				state = "stoppedDL"
			}
			_ = json.NewEncoder(w).Encode([]qbittorrent.Torrent{{
				Hash:     hash,
				Name:     "Movie.2026.2160p",
				Size:     1024,
				Progress: 0.5,
				State:    state,
				Category: "movies",
			}})
		case "/api/v2/torrents/stop":
			paused = true
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer qbSrv.Close()

	setupRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "password123",
	}, http.StatusCreated)
	adminToken := setupRes["access_token"].(string)

	// Configure qB settings and verify qb_password is masked on response
	settingsRes := doJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/admin/settings", adminToken, map[string]string{
		"qb_enabled":  "true",
		"qb_url":      qbSrv.URL,
		"qb_username": "admin",
		"qb_password": "my-qb-password-999",
	}, http.StatusOK)
	if settingsRes["qb_password_configured"] != "true" {
		t.Fatalf("expected qb_password_configured=true, got %+v", settingsRes)
	}
	if _, leaked := settingsRes["qb_password"]; leaked {
		t.Fatalf("expected qb_password stripped from response")
	}

	// Verify API Key auth mode and masking
	apiKeySettings := doJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/admin/settings", adminToken, map[string]string{
		"qb_enabled":   "true",
		"qb_url":       qbSrv.URL,
		"qb_auth_mode": "api_key",
		"qb_api_key":   "qbt_secret_bearer_token_123456",
	}, http.StatusOK)
	if apiKeySettings["qb_api_key_configured"] != "true" || apiKeySettings["qb_auth_mode"] != "api_key" {
		t.Fatalf("expected qb_api_key masked and auth mode persisted, got %+v", apiKeySettings)
	}
	if _, leaked := apiKeySettings["qb_api_key"]; leaked {
		t.Fatalf("expected qb_api_key stripped from response")
	}
	// Restore password mode for mock server /api/v2/auth/login flow below
	doJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/admin/settings", adminToken, map[string]string{
		"qb_auth_mode": "password",
	}, http.StatusOK)

	// Test qB connectivity endpoint
	testRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/settings/test-qb", adminToken, nil, http.StatusOK)
	if testRes["version"] != "v5.0.2" {
		t.Fatalf("expected version v5.0.2, got %+v", testRes)
	}

	// Create RSS feed and poll
	mount, _ := store.CreateMount(ctx, &model.StorageMount{Name: "m", DriverType: model.DriverLocal, BasePath: tmp})
	lib, _ := store.CreateLibrary(ctx, &model.Library{Name: "Movies", MediaType: model.MediaTypeMovie, MountID: mount.ID, RootPaths: []string{""}})

	feedRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/rss/feeds", adminToken, map[string]any{
		"name":        "PT Movies",
		"url":         ptSrv.URL + "/rss",
		"library_id":  lib.ID,
		"qb_category": "movies",
	}, http.StatusCreated)
	feedID := int64(feedRes["id"].(float64))

	pollRes := doJSON(t, ts.Client(), http.MethodPost, fmt.Sprintf("%s/api/v1/admin/rss/feeds/%d/poll", ts.URL, feedID), adminToken, nil, http.StatusOK)
	if int(pollRes["queued"].(float64)) != 1 {
		t.Fatalf("expected 1 queued item, got %+v", pollRes)
	}

	// Pause torrent and verify overview returns live torrent + job link
	doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/downloads/torrents/pause", adminToken, map[string]any{
		"hashes": []string{hash},
	}, http.StatusOK)

	ov := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/downloads/overview", adminToken, nil, http.StatusOK)
	torrents := ov["torrents"].([]any)
	if len(torrents) != 1 || torrents[0].(map[string]any)["state"] != "stoppedDL" {
		t.Fatalf("expected stoppedDL torrent in overview, got %+v", ov)
	}
}
