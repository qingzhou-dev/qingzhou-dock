package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/image"
	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
	"github.com/qingzhou-dev/qingzhou-dock/internal/repository"
	"github.com/qingzhou-dev/qingzhou-dock/internal/scraper"
	"github.com/qingzhou-dev/qingzhou-dock/internal/task"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestServerAuthPermissionsRangeAndBDMVStreaming(t *testing.T) {
	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "media")
	_ = os.MkdirAll(filepath.Join(mediaDir, "Avatar.BDMV/BDMV/STREAM"), 0o755)
	_ = os.WriteFile(filepath.Join(mediaDir, "test_movie.mp4"), []byte("0123456789ABCDEF"), 0o644)
	_ = os.WriteFile(filepath.Join(mediaDir, "test_movie.zh.srt"), []byte("1\n00:00:00,000 --> 00:00:02,000\n你好\n"), 0o644)
	_ = os.WriteFile(filepath.Join(mediaDir, "Avatar.BDMV/BDMV/index.bdmv"), []byte("INDX"), 0o644)
	_ = os.WriteFile(filepath.Join(mediaDir, "Avatar.BDMV/BDMV/STREAM/00001.m2ts"), []byte("M2TS-BYTES"), 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := repository.NewStore(db)
	ctx := context.Background()
	tmdb, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	mt, _ := scraper.NewMetaTubeClient(scraper.MetaTubeConfig{Enabled: true})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := task.NewManager(store, tmdb, imgCache, nil, nil)
	mgr.SetMetaTube(mt)
	mgr.Start(ctx)
	defer mgr.Stop()

	srv := New(store, mgr, tmdb, imgCache, "test-jwt-secret-1234567890abcdef", tmp)
	srv.SetMetaTube(mt)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Setup initial admin
	res := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "password123",
	}, http.StatusCreated)
	adminToken := res["access_token"].(string)

	// 2. Create mount, movie library, and restricted user
	mountRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/mounts", adminToken, map[string]any{
		"name": "local", "driver_type": "local", "base_path": mediaDir,
	}, http.StatusCreated)
	mountID := int64(mountRes["id"].(float64))

	libRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/libraries", adminToken, map[string]any{
		"name": "Movies", "media_type": "movie", "mount_id": mountID, "root_paths": []string{""},
	}, http.StatusCreated)
	libID := int64(libRes["id"].(float64))

	kidRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/users", adminToken, map[string]any{
		"username": "kid", "password": "password123", "role": "user",
	}, http.StatusCreated)
	kidID := int64(kidRes["id"].(float64))

	kidLogin := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]string{
		"username": "kid", "password": "password123",
	}, http.StatusOK)
	kidToken := kidLogin["access_token"].(string)

	// Seed media item + file source + external subtitle + BDMV source
	mv, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemMovie, Title: "Test Movie", MatchStatus: model.MatchManual,
	})
	fileSrc, _ := store.UpsertMediaSource(ctx, &model.MediaSource{
		MediaItemID: mv.ID, MountID: mountID, RelPath: "test_movie.mp4", SourceType: model.SourceFile, SourceRole: model.RoleMain, FileSize: 16,
	})
	_ = store.ReplaceSourceStreams(ctx, fileSrc.ID, []model.MediaStream{
		{StreamIndex: 0, StreamType: model.StreamSubtitle, Codec: "srt", Language: "zh", IsExternal: true, RelPath: "test_movie.zh.srt"},
	})
	bdmvSrc, _ := store.UpsertMediaSource(ctx, &model.MediaSource{
		MediaItemID: mv.ID, MountID: mountID, RelPath: "Avatar.BDMV", SourceType: model.SourceBDMV, SourceRole: model.RoleMain,
		BDMVFiles: []model.BDMVFile{
			{RelPath: "BDMV/index.bdmv", Size: 4},
			{RelPath: "BDMV/STREAM/00001.m2ts", Size: 10},
		},
	})

	// 3. Kid without library permission is blocked from item & playback token
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/items/"+strconv.FormatInt(mv.ID, 10), nil)
	req.Header.Set("Authorization", "Bearer "+kidToken)
	resp, _ := ts.Client().Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for kid without library permission, got %d", resp.StatusCode)
	}

	// 3b. RBAC: Create role bound to movie library, assign role to kid -> kid gains access
	movieRole := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/roles", adminToken, map[string]any{
		"name": "movie_viewer", "description": "Watch movies", "library_ids": []int64{libID},
	}, http.StatusCreated)
	movieRoleID := int64(movieRole["id"].(float64))
	_ = doJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/admin/users/"+strconv.FormatInt(kidID, 10)+"/roles", adminToken, map[string]any{
		"role_ids": []int64{movieRoleID},
	}, http.StatusOK)

	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/items/"+strconv.FormatInt(mv.ID, 10), nil)
	req2.Header.Set("Authorization", "Bearer "+kidToken)
	resp2, _ := ts.Client().Do(req2)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for kid after RBAC role assignment, got %d", resp2.StatusCode)
	}

	// 4. Admin issues playback token & tests HTTP Range 206 streaming
	tokRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/sources/"+strconv.FormatInt(fileSrc.ID, 10)+"/playback-token", adminToken, nil, http.StatusOK)
	streamURL := ts.URL + tokRes["stream_url"].(string)

	rangeReq, _ := http.NewRequest(http.MethodGet, streamURL, nil)
	rangeReq.Header.Set("Range", "bytes=4-9")
	rangeResp, err := ts.Client().Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	defer rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rangeResp.StatusCode)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(rangeResp.Body)
	if buf.String() != "456789" {
		t.Fatalf("expected range bytes '456789', got %q", buf.String())
	}

	// 5. BDMV Plan B manifest + internal m2ts file Range streaming
	bdmvTokRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/sources/"+strconv.FormatInt(bdmvSrc.ID, 10)+"/playback-token", adminToken, nil, http.StatusOK)
	bdmvManifestResp, err := ts.Client().Get(ts.URL + bdmvTokRes["stream_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	defer bdmvManifestResp.Body.Close()
	var manifest struct {
		Files []struct {
			RelPath string `json:"rel_path"`
			URL     string `json:"url"`
		} `json:"files"`
	}
	if err := json.NewDecoder(bdmvManifestResp.Body).Decode(&manifest); err != nil || len(manifest.Files) != 2 {
		t.Fatalf("unexpected BDMV manifest: %+v (%v)", manifest, err)
	}
	m2tsResp, err := ts.Client().Get(ts.URL + manifest.Files[1].URL)
	if err != nil {
		t.Fatal(err)
	}
	defer m2tsResp.Body.Close()
	var m2tsBuf bytes.Buffer
	_, _ = m2tsBuf.ReadFrom(m2tsResp.Body)
	if m2tsBuf.String() != "M2TS-BYTES" {
		t.Fatalf("expected M2TS-BYTES, got %q", m2tsBuf.String())
	}

	// 6. Admin directory browsing (FS & Mount)
	fsBrowse := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/fs/browse?path="+tmp, adminToken, nil, http.StatusOK)
	fsEntries, _ := fsBrowse["entries"].([]any)
	if len(fsEntries) != 2 {
		t.Fatalf("expected 2 dir entries (images, media) in tmp, got %+v", fsBrowse)
	}
	mountBrowse := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/mounts/"+strconv.FormatInt(mountID, 10)+"/browse", adminToken, nil, http.StatusOK)
	mountEntries, _ := mountBrowse["entries"].([]any)
	if len(mountEntries) != 1 {
		t.Fatalf("expected 1 dir entry (Avatar.BDMV) in mount, got %+v", mountBrowse)
	}

	sysStats := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/system/stats", adminToken, nil, http.StatusOK)
	if sysStats["system"] == nil || sysStats["media"] == nil {
		t.Fatalf("expected system and media stats, got %+v", sysStats)
	}

	// 7. Persons listing & credit association
	person, err := store.UpsertPerson(ctx, &model.Person{TMDBPersonID: 6193, Name: "Leonardo DiCaprio"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.ReplaceMediaCredits(ctx, mv.ID, []model.MediaCredit{{MediaItemID: mv.ID, PersonID: person.ID, CreditType: "actor", CharacterName: "Cobb"}})
	personsRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/persons", adminToken, nil, http.StatusOK)
	if int(personsRes["total"].(float64)) != 1 {
		t.Fatalf("expected 1 person, got %+v", personsRes)
	}

	// 8. Mark unmatched/manual item as local
	localRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/items/"+strconv.FormatInt(mv.ID, 10)+"/mark-local", adminToken, nil, http.StatusOK)
	if localRes["match_status"] != "local" {
		t.Fatalf("expected match_status local, got %+v", localRes)
	}

	// 9. Settings must never return raw tmdb_api_key
	putSettings := doJSON(t, ts.Client(), http.MethodPut, ts.URL+"/api/v1/admin/settings", adminToken, map[string]string{
		"tmdb_api_key":      "super-secret-tmdb-token-1234",
		"tmdb_api_base_url": "https://api.themoviedb.org/4",
	}, http.StatusOK)
	if _, leaked := putSettings["tmdb_api_key"]; leaked {
		t.Fatalf("PUT settings must not return raw tmdb_api_key: %+v", putSettings)
	}
	if putSettings["tmdb_api_key_configured"] != "true" || putSettings["tmdb_api_base_url"] != "https://api.themoviedb.org/3" {
		t.Fatalf("unexpected sanitized settings: %+v", putSettings)
	}
	getSettings := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/settings", adminToken, nil, http.StatusOK)
	if _, leaked := getSettings["tmdb_api_key"]; leaked {
		t.Fatalf("GET settings must not return raw tmdb_api_key: %+v", getSettings)
	}

	// 10. Audit logs record operations without leaking secret values and support purge
	auditRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/audit-logs?limit=50", adminToken, nil, http.StatusOK)
	rawItems, _ := auditRes["items"].([]any)
	if len(rawItems) < 3 {
		t.Fatalf("expected at least 3 audit log entries, got %+v", auditRes)
	}
	foundSettingsUpdate := false
	for _, entry := range rawItems {
		m, _ := entry.(map[string]any)
		detail, _ := m["detail"].(string)
		if strings.Contains(detail, "super-secret-tmdb-token-1234") {
			t.Fatalf("audit log detail leaked raw tmdb_api_key: %s", detail)
		}
		if m["action"] == "settings.update" && strings.Contains(detail, "tmdb_api_key") {
			foundSettingsUpdate = true
		}
	}
	if !foundSettingsUpdate {
		t.Fatalf("expected settings.update audit log recording changed key names, got %+v", rawItems)
	}
	purgeRes := doJSON(t, ts.Client(), http.MethodDelete, ts.URL+"/api/v1/admin/audit-logs?retain_days=0", adminToken, nil, http.StatusOK)
	if _, ok := purgeRes["deleted"]; !ok {
		t.Fatalf("expected purge deleted count, got %+v", purgeRes)
	}

	// 11. MetaTube diagnostic logs endpoint works cleanly
	mtLogs := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/metatube/logs", adminToken, nil, http.StatusOK)
	if mtLogs["enabled"] != true {
		t.Fatalf("expected metatube enabled=true, got %+v", mtLogs)
	}
	clearMT := doJSON(t, ts.Client(), http.MethodDelete, ts.URL+"/api/v1/admin/metatube/logs", adminToken, nil, http.StatusOK)
	if clearMT["cleared"] != true {
		t.Fatalf("expected metatube logs cleared, got %+v", clearMT)
	}

	// 12. UserData (watched status & progress) is attached to /items, /home/recent, and series/season children
	_ = doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/playback/progress", adminToken, map[string]any{
		"item_id": mv.ID, "position_sec": 300, "duration_sec": 1000,
	}, http.StatusOK)

	series, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemSeries, Title: "Test Series", MatchStatus: model.MatchManual,
	})
	season1, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemSeason, ParentID: &series.ID, SeasonNumber: 1, Title: "Season 1",
	})
	ep1, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemEpisode, ParentID: &season1.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Ep 1",
	})
	_, _ = store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemEpisode, ParentID: &season1.ID, SeasonNumber: 1, EpisodeNumber: 2, Title: "Ep 2",
	})
	_ = doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/items/"+strconv.FormatInt(ep1.ID, 10)+"/watched", adminToken, map[string]bool{
		"watched": true,
	}, http.StatusOK)

	itemsRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items", adminToken, nil, http.StatusOK)
	listRaw, _ := itemsRes["items"].([]any)
	foundMovieProgress := false
	foundSeriesProgress := false
	for _, raw := range listRaw {
		m, _ := raw.(map[string]any)
		ud, _ := m["user_data"].(map[string]any)
		if ud == nil {
			continue
		}
		if int64(m["id"].(float64)) == mv.ID && int(ud["position_sec"].(float64)) == 300 && ud["is_watched"] == false {
			foundMovieProgress = true
		}
		if int64(m["id"].(float64)) == series.ID && int(ud["watched_episodes"].(float64)) == 1 && int(ud["total_episodes"].(float64)) == 2 {
			foundSeriesProgress = true
		}
	}
	if !foundMovieProgress || !foundSeriesProgress {
		t.Fatalf("expected user_data on /api/v1/items (movie=%v, series=%v): %+v", foundMovieProgress, foundSeriesProgress, listRaw)
	}

	seasonDetail := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items/"+strconv.FormatInt(season1.ID, 10), adminToken, nil, http.StatusOK)
	childrenRaw, _ := seasonDetail["children"].([]any)
	if len(childrenRaw) != 2 {
		t.Fatalf("expected 2 episodes in season detail, got %+v", childrenRaw)
	}
	ep1Map, _ := childrenRaw[0].(map[string]any)
	ep1UD, _ := ep1Map["user_data"].(map[string]any)
	if ep1UD == nil || ep1UD["is_watched"] != true {
		t.Fatalf("expected ep1 user_data.is_watched=true in season detail children, got %+v", ep1Map)
	}

	// 13. Real-time traffic stats and active playback sessions reflect Range streaming + progress updates
	trafficRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/traffic", adminToken, nil, http.StatusOK)
	trafficMap, _ := trafficRes["traffic"].(map[string]any)
	if trafficMap == nil {
		t.Fatalf("expected traffic stats payload, got %+v", trafficRes)
	}
	if int64(trafficMap["http_in_bytes"].(float64)) <= 0 || int64(trafficMap["http_out_bytes"].(float64)) <= 0 {
		t.Fatalf("expected positive http ingress/egress bytes, got %+v", trafficMap)
	}
	if int64(trafficMap["stream_out_bytes"].(float64)) < 16 {
		t.Fatalf("expected >=16 stream_out_bytes after Range+M2TS playback, got %+v", trafficMap)
	}
	activeRaw, _ := trafficRes["active_streams"].([]any)
	foundActiveStream := false
	for _, item := range activeRaw {
		st, _ := item.(map[string]any)
		if st == nil {
			continue
		}
		if int64(st["media_item_id"].(float64)) == mv.ID &&
			st["username"] == "admin" &&
			int(st["position_sec"].(float64)) == 300 &&
			int64(st["bytes_sent"].(float64)) >= 16 {
			foundActiveStream = true
			break
		}
	}
	if !foundActiveStream {
		t.Fatalf("expected active stream for mv.ID=%d with bytes_sent>=16 and position_sec=300, got %+v", mv.ID, activeRaw)
	}

	// 14. watch_status filter (watched, unwatched, in_progress)
	unwatchedMv, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemMovie, Title: "Never Watched Movie", MatchStatus: model.MatchLocal,
	})
	inProgressRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items?watch_status=in_progress", adminToken, nil, http.StatusOK)
	if int(inProgressRes["total"].(float64)) != 2 {
		t.Fatalf("expected 2 in_progress items (mv + series), got %+v", inProgressRes)
	}
	unwatchedBefore := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items?watch_status=unwatched", adminToken, nil, http.StatusOK)
	if int(unwatchedBefore["total"].(float64)) != 1 {
		t.Fatalf("expected 1 truly unwatched item (excluding in_progress mv & partial series), got %+v", unwatchedBefore)
	}
	watchedRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items?watch_status=watched", adminToken, nil, http.StatusOK)
	if int(watchedRes["total"].(float64)) != 0 {
		t.Fatalf("expected 0 watched items initially, got %+v", watchedRes)
	}
	_ = doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/items/"+strconv.FormatInt(mv.ID, 10)+"/watched", adminToken, map[string]bool{
		"watched": true,
	}, http.StatusOK)
	watchedRes2 := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items?watch_status=watched", adminToken, nil, http.StatusOK)
	if int(watchedRes2["total"].(float64)) != 1 {
		t.Fatalf("expected 1 watched item after marking mv watched, got %+v", watchedRes2)
	}
	unwatchedRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items?watch_status=unwatched", adminToken, nil, http.StatusOK)
	if int(unwatchedRes["total"].(float64)) != 1 {
		t.Fatalf("expected 1 unwatched item (Never Watched Movie), got %+v", unwatchedRes)
	}
	unwatchedItems, _ := unwatchedRes["items"].([]any)
	if len(unwatchedItems) != 1 || int64(unwatchedItems[0].(map[string]any)["id"].(float64)) != unwatchedMv.ID {
		t.Fatalf("expected unwatched list to contain only Never Watched Movie (%d), got %+v", unwatchedMv.ID, unwatchedItems)
	}

	// 15. favorite=true filter
	_ = doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/items/"+strconv.FormatInt(series.ID, 10)+"/favorite", adminToken, map[string]bool{
		"favorite": true,
	}, http.StatusOK)
	favRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items?favorite=true", adminToken, nil, http.StatusOK)
	if int(favRes["total"].(float64)) != 1 {
		t.Fatalf("expected 1 favorited item, got %+v", favRes)
	}

	// 16. Admin scan task logs endpoint returns task, logs, total, and summary
	tk, err := store.CreateScanTask(ctx, &model.ScanTask{TaskType: task.TaskTypeScanLibrary, LibraryID: &libID})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.InsertScanTaskLog(ctx, &model.ScanTaskLog{
		TaskID:      tk.ID,
		Level:       "info",
		Action:      "matched",
		RelPath:     "test_movie.mp4",
		MediaItemID: &mv.ID,
		Title:       mv.Title,
		MatchStatus: string(model.MatchLocal),
		Detail:      "本地元数据",
		DurationMs:  12,
	})
	taskLogsRes := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/tasks/"+strconv.FormatInt(tk.ID, 10)+"/logs", adminToken, nil, http.StatusOK)
	if int(taskLogsRes["total"].(float64)) != 1 {
		t.Fatalf("expected 1 scan task log, got %+v", taskLogsRes)
	}
	summaryMap, _ := taskLogsRes["summary"].(map[string]any)
	if int(summaryMap["matched"].(float64)) != 1 {
		t.Fatalf("expected summary matched=1, got %+v", taskLogsRes)
	}
}

func TestTrafficTrackerLifecycle(t *testing.T) {
	tr := NewTrafficTracker()
	key := tr.BeginStream(StreamSessionInfo{
		UserID:      1,
		Username:    "alice",
		ClientIP:    "10.0.0.5",
		MediaItemID: 42,
		Title:       "Inception",
		SourceID:    9,
		RelPath:     "movies/inception.mkv",
		DurationSec: 7200,
	})
	tr.RecordStreamBytes(key, 4096)
	tr.UpdateProgress(StreamSessionInfo{
		UserID:      1,
		Username:    "alice",
		ClientIP:    "10.0.0.5",
		MediaItemID: 42,
	}, 125, 7200)

	snap, streams := tr.Snapshot()
	if snap.StreamOutBytes != 4096 || snap.ActiveStreamCount != 1 || snap.ActiveConnections != 1 {
		t.Fatalf("unexpected traffic snapshot while streaming: %+v", snap)
	}
	if len(streams) != 1 || streams[0].BytesSent != 4096 || streams[0].PositionSec != 125 || streams[0].Status != "streaming" {
		t.Fatalf("unexpected active stream state: %+v", streams)
	}

	tr.EndStream(key)
	snap, streams = tr.Snapshot()
	if snap.ActiveConnections != 0 || len(streams) != 1 {
		t.Fatalf("expected 0 active connections and 1 lingering session after EndStream: snap=%+v streams=%+v", snap, streams)
	}

	// Simulate expired TTL pruning
	tr.mu.Lock()
	tr.sessions[key].lastActiveAt = time.Now().Add(-activeStreamTTL - time.Second)
	tr.mu.Unlock()
	snap, streams = tr.Snapshot()
	if snap.ActiveStreamCount != 0 || len(streams) != 0 {
		t.Fatalf("expected expired session to be pruned, got snap=%+v streams=%+v", snap, streams)
	}
}

func TestLoginBruteForceLockoutAndRecovery(t *testing.T) {
	tmp := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmp, "lockout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := repository.NewStore(db)
	ctx := context.Background()
	tmdb, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := task.NewManager(store, tmdb, imgCache, nil, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	now := time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)
	srv := New(store, mgr, tmdb, imgCache, "test-jwt-secret-lockout-1234567890", tmp)
	srv.loginGuard.now = func() time.Time { return now }

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	_ = doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "correct-password-123",
	}, http.StatusCreated)

	postLogin := func(ip, password string) (int, map[string]any, string) {
		body, _ := json.Marshal(map[string]string{
			"username": "admin",
			"password": password,
		})
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/login", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if ip != "" {
			req.Header.Set("X-Forwarded-For", ip)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out, resp.Header.Get("Retry-After")
	}

	attackerIP := "198.51.100.10"
	otherIP := "198.51.100.20"

	// 1-4th failed attempts -> 401 with Chinese remaining attempts message
	for i := 1; i < defaultMaxLoginFailures; i++ {
		code, out, _ := postLogin(attackerIP, "wrong-password")
		if code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d (%+v)", i, code, out)
		}
		errMsg, _ := out["error"].(string)
		if !strings.Contains(errMsg, "用户名或密码错误") || !strings.Contains(errMsg, "10 分钟") {
			t.Fatalf("attempt %d: expected Chinese warning message, got %q", i, errMsg)
		}
	}

	// 5th failed attempt -> triggers 10-minute IP lockout (429 + Retry-After)
	code, out, retryAfter := postLogin(attackerIP, "wrong-password")
	if code != http.StatusTooManyRequests {
		t.Fatalf("5th attempt: expected 429, got %d (%+v)", code, out)
	}
	if retryAfter != "600" {
		t.Fatalf("expected Retry-After=600, got %q", retryAfter)
	}
	if errMsg, _ := out["error"].(string); !strings.Contains(errMsg, "已被锁定") {
		t.Fatalf("expected Chinese lockout message, got %q", errMsg)
	}

	// Even correct password is blocked while IP is locked
	now = now.Add(5 * time.Minute)
	code, out, retryAfter = postLogin(attackerIP, "correct-password-123")
	if code != http.StatusTooManyRequests {
		t.Fatalf("locked login with valid password: expected 429, got %d (%+v)", code, out)
	}
	if retryAfter != "300" {
		t.Fatalf("expected Retry-After=300 after 5m, got %q", retryAfter)
	}

	// Different IP is unaffected
	code, out, _ = postLogin(otherIP, "correct-password-123")
	if code != http.StatusOK || out["access_token"] == "" {
		t.Fatalf("other IP should not be locked: code=%d out=%+v", code, out)
	}

	// After 10 minutes pass, attackerIP unlocks and can log in cleanly
	now = now.Add(5 * time.Minute)
	code, out, _ = postLogin(attackerIP, "correct-password-123")
	if code != http.StatusOK || out["access_token"] == "" {
		t.Fatalf("expected unlock after 10 minutes: code=%d out=%+v", code, out)
	}

	// Verify unauthorized error message is Chinese
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/auth/me", nil)
	unauthResp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer unauthResp.Body.Close()
	var unauthOut map[string]any
	_ = json.NewDecoder(unauthResp.Body).Decode(&unauthOut)
	if msg, _ := unauthOut["error"].(string); !strings.Contains(msg, "缺少认证令牌") {
		t.Fatalf("expected Chinese missing token message, got %q", msg)
	}
}

func TestSubtitleEncodingNormalizationAndHeaders(t *testing.T) {
	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "media")
	_ = os.MkdirAll(mediaDir, 0o755)
	_ = os.WriteFile(filepath.Join(mediaDir, "movie.mp4"), []byte("video"), 0o644)

	gbkText, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("1\n00:00:01,000 --> 00:00:03,000\n轻舟影院测试字幕\n"))
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(mediaDir, "movie.chs.srt"), gbkText, 0o644)
	_ = os.WriteFile(filepath.Join(mediaDir, "movie.ass"), []byte("\xEF\xBB\xBF[Script Info]\nTitle: Test\n"), 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "subs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()
	tmdb, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := task.NewManager(store, tmdb, imgCache, nil, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	srv := New(store, mgr, tmdb, imgCache, "test-jwt-secret-subs-1234567890abcd", tmp)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	setupRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "password123",
	}, http.StatusCreated)
	adminToken := setupRes["access_token"].(string)

	mountRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/mounts", adminToken, map[string]any{
		"name": "local", "driver_type": "local", "base_path": mediaDir,
	}, http.StatusCreated)
	mountID := int64(mountRes["id"].(float64))
	libRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/libraries", adminToken, map[string]any{
		"name": "Movies", "media_type": "movie", "mount_id": mountID, "root_paths": []string{""},
	}, http.StatusCreated)
	libID := int64(libRes["id"].(float64))

	mv, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemMovie, Title: "Sub Test", MatchStatus: model.MatchManual,
	})
	src, _ := store.UpsertMediaSource(ctx, &model.MediaSource{
		MediaItemID: mv.ID, MountID: mountID, RelPath: "movie.mp4", SourceType: model.SourceFile, SourceRole: model.RoleMain, FileSize: 5,
	})
	_ = store.ReplaceSourceStreams(ctx, src.ID, []model.MediaStream{
		{StreamIndex: 0, StreamType: model.StreamSubtitle, Codec: "srt", Language: "zh-hans", IsExternal: true, RelPath: "movie.chs.srt"},
		{StreamIndex: 1, StreamType: model.StreamSubtitle, Codec: "ass", Language: "zh", IsExternal: true, RelPath: "movie.ass"},
	})

	detail := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/items/"+strconv.FormatInt(mv.ID, 10), adminToken, nil, http.StatusOK)
	sources := detail["sources"].([]any)
	streams := sources[0].(map[string]any)["streams"].([]any)
	srtID := int64(streams[0].(map[string]any)["id"].(float64))
	assID := int64(streams[1].(map[string]any)["id"].(float64))

	tokRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/sources/"+strconv.FormatInt(src.ID, 10)+"/playback-token", adminToken, nil, http.StatusOK)
	tok := tokRes["token"].(string)

	// GB18030 SRT should be normalized to UTF-8 and include Content-Disposition filename
	srtResp, err := ts.Client().Get(ts.URL + "/api/v1/subtitles/" + strconv.FormatInt(srtID, 10) + "?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer srtResp.Body.Close()
	var srtBuf bytes.Buffer
	_, _ = srtBuf.ReadFrom(srtResp.Body)
	if !strings.Contains(srtBuf.String(), "轻舟影院测试字幕") {
		t.Fatalf("expected GB18030 subtitle transcoded to UTF-8, got %q", srtBuf.String())
	}
	if !strings.Contains(srtResp.Header.Get("Content-Disposition"), "movie.chs.srt") {
		t.Fatalf("expected Content-Disposition with movie.chs.srt, got %q", srtResp.Header.Get("Content-Disposition"))
	}

	// Filename-suffixed subtitle route should work and strip UTF-8 BOM + return text/x-ssa
	assResp, err := ts.Client().Get(ts.URL + "/api/v1/subtitles/" + strconv.FormatInt(assID, 10) + "/movie.ass?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	defer assResp.Body.Close()
	var assBuf bytes.Buffer
	_, _ = assBuf.ReadFrom(assResp.Body)
	if strings.HasPrefix(assBuf.String(), "\xEF\xBB\xBF") || !strings.HasPrefix(assBuf.String(), "[Script Info]") {
		t.Fatalf("expected UTF-8 BOM stripped from ASS, got %q", assBuf.String())
	}
	if !strings.Contains(assResp.Header.Get("Content-Type"), "text/x-ssa") {
		t.Fatalf("expected text/x-ssa Content-Type, got %q", assResp.Header.Get("Content-Type"))
	}
}

func TestISOStreamingManifestAndRange(t *testing.T) {
	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "media")
	_ = os.MkdirAll(mediaDir, 0o755)

	// Build a minimal ISO9660 image containing BDMV/STREAM/00001.m2ts with content "0123456789ABCDEF"
	const sector = 2048
	isoBuf := make([]byte, 32*sector)
	pvd := isoBuf[16*sector : 17*sector]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	binary.LittleEndian.PutUint16(pvd[128:130], sector)
	rootRec := pvd[156 : 156+34]
	rootRec[0] = 34
	binary.LittleEndian.PutUint32(rootRec[2:6], 20)
	binary.LittleEndian.PutUint32(rootRec[10:14], sector)
	rootRec[25] = 0x02
	isoBuf[17*sector] = 255
	copy(isoBuf[17*sector+1:], "CD001")

	addRec := func(dst []byte, extent, size uint32, flags byte, name []byte) []byte {
		rl := 33 + len(name)
		if rl%2 == 1 {
			rl++
		}
		r := make([]byte, rl)
		r[0] = byte(rl)
		binary.LittleEndian.PutUint32(r[2:6], extent)
		binary.LittleEndian.PutUint32(r[10:14], size)
		r[25] = flags
		r[32] = byte(len(name))
		copy(r[33:], name)
		return append(dst, r...)
	}

	var rootDir []byte
	rootDir = addRec(rootDir, 20, sector, 0x02, []byte{0x00})
	rootDir = addRec(rootDir, 20, sector, 0x02, []byte{0x01})
	rootDir = addRec(rootDir, 21, sector, 0x02, []byte("BDMV"))
	copy(isoBuf[20*sector:], rootDir)

	var bdmvDir []byte
	bdmvDir = addRec(bdmvDir, 22, sector, 0x02, []byte("STREAM"))
	copy(isoBuf[21*sector:], bdmvDir)

	var streamDir []byte
	streamDir = addRec(streamDir, 25, 16, 0x00, []byte("00001.M2TS;1"))
	copy(isoBuf[22*sector:], streamDir)
	copy(isoBuf[25*sector:], []byte("0123456789ABCDEF"))

	_ = os.WriteFile(filepath.Join(mediaDir, "movie.iso"), isoBuf, 0o644)

	db, err := repository.OpenSQLite(filepath.Join(tmp, "iso.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := repository.NewStore(db)
	ctx := context.Background()
	tmdb, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := task.NewManager(store, tmdb, imgCache, nil, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	srv := New(store, mgr, tmdb, imgCache, "test-jwt-secret-iso-1234567890abcd", tmp)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	setupRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "password123",
	}, http.StatusCreated)
	adminToken := setupRes["access_token"].(string)

	mountRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/mounts", adminToken, map[string]any{
		"name": "local", "driver_type": "local", "base_path": mediaDir,
	}, http.StatusCreated)
	mountID := int64(mountRes["id"].(float64))
	libRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/admin/libraries", adminToken, map[string]any{
		"name": "Movies", "media_type": "movie", "mount_id": mountID, "root_paths": []string{""},
	}, http.StatusCreated)
	libID := int64(libRes["id"].(float64))

	mv, _ := store.CreateMediaItem(ctx, &model.MediaItem{
		LibraryID: libID, ItemType: model.ItemMovie, Title: "ISO Test", MatchStatus: model.MatchManual,
	})
	isoSrc, _ := store.UpsertMediaSource(ctx, &model.MediaSource{
		MediaItemID: mv.ID, MountID: mountID, RelPath: "movie.iso", SourceType: model.SourceISO, SourceRole: model.RoleMain, FileSize: int64(len(isoBuf)),
	})

	tokRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/sources/"+strconv.FormatInt(isoSrc.ID, 10)+"/playback-token", adminToken, nil, http.StatusOK)
	manifestResp, err := ts.Client().Get(ts.URL + tokRes["stream_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	defer manifestResp.Body.Close()
	if manifestResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for ISO manifest, got %d", manifestResp.StatusCode)
	}
	var manifest struct {
		SourceType string `json:"source_type"`
		Files      []struct {
			RelPath string `json:"rel_path"`
			Size    int64  `json:"size"`
			URL     string `json:"url"`
		} `json:"files"`
	}
	if err := json.NewDecoder(manifestResp.Body).Decode(&manifest); err != nil || manifest.SourceType != "iso" || len(manifest.Files) != 1 {
		t.Fatalf("unexpected ISO manifest: %+v (%v)", manifest, err)
	}

	rangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+manifest.Files[0].URL, nil)
	rangeReq.Header.Set("Range", "bytes=5-10")
	rangeResp, err := ts.Client().Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	defer rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content for ISO internal m2ts, got %d", rangeResp.StatusCode)
	}
	var rangeBuf bytes.Buffer
	_, _ = rangeBuf.ReadFrom(rangeResp.Body)
	if rangeBuf.String() != "56789A" {
		t.Fatalf("expected ISO range '56789A', got %q", rangeBuf.String())
	}
}

func TestAdminBrowseFSDefaultsAwayFromSensitiveHome(t *testing.T) {
	t.Setenv("HOME", "/root")

	tmp := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmp, "browse.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := repository.NewStore(db)
	ctx := context.Background()
	tmdb, _ := scraper.NewTMDBClient(scraper.TMDBConfig{})
	imgCache, _ := imagecache.NewCache(filepath.Join(tmp, "images"))
	mgr := task.NewManager(store, tmdb, imgCache, nil, nil)
	mgr.Start(ctx)
	defer mgr.Stop()

	srv := New(store, mgr, tmdb, imgCache, "test-jwt-secret-browse-fs-123456789", tmp)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	setupRes := doJSON(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "correct-password-123",
	}, http.StatusCreated)
	adminToken := setupRes["access_token"].(string)

	res := doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/fs/browse", adminToken, nil, http.StatusOK)
	currentPath, _ := res["current_path"].(string)
	if currentPath == "" || isSensitiveSystemPath(currentPath) {
		t.Fatalf("expected non-sensitive default current_path, got %q", currentPath)
	}
	if roots, ok := res["quick_roots"].([]any); ok {
		for _, item := range roots {
			m, _ := item.(map[string]any)
			p, _ := m["path"].(string)
			if isSensitiveSystemPath(p) {
				t.Fatalf("expected quick_roots to exclude sensitive path %q, got %+v", p, roots)
			}
		}
	}

	// Explicitly browsing a sensitive directory remains blocked.
	doJSON(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/admin/fs/browse?path=/root", adminToken, nil, http.StatusForbidden)
}

func doJSON(t *testing.T, client *http.Client, method, urlStr, bearer string, body any, expectStatus int) map[string]any {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, urlStr, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != expectStatus {
		var errBuf bytes.Buffer
		_, _ = errBuf.ReadFrom(resp.Body)
		t.Fatalf("%s %s expected %d, got %d: %s", method, urlStr, expectStatus, resp.StatusCode, errBuf.String())
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}
