package qbittorrent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClientAuthRetryUploadAndV4Fallback(t *testing.T) {
	var loginCalls atomic.Int32
	var stopCalls atomic.Int32
	var pauseCalls atomic.Int32
	var addedCategory, addedTags, addedSavePath, addedAutoTMM, addedStopped, addedPaused, addedFilename string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			loginCalls.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "sid-123", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/app/version":
			c, err := r.Cookie("SID")
			if err != nil || c.Value != "sid-123" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte("v4.6.5"))
		case "/api/v2/torrents/categories":
			_, _ = w.Write([]byte(`{"movies":{},"anime":{}}`))
		case "/api/v2/torrents/add":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Fatal(err)
			}
			addedCategory = r.FormValue("category")
			addedTags = r.FormValue("tags")
			addedSavePath = r.FormValue("savepath")
			addedAutoTMM = r.FormValue("autoTMM")
			addedStopped = r.FormValue("stopped")
			addedPaused = r.FormValue("paused")
			f, hdr, err := r.FormFile("torrents")
			if err != nil {
				t.Fatal(err)
			}
			addedFilename = hdr.Filename
			b, _ := io.ReadAll(f)
			_ = f.Close()
			if string(b) != "TORRENT-BYTES" {
				t.Fatalf("unexpected torrent body: %q", string(b))
			}
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/stop":
			stopCalls.Add(1)
			w.WriteHeader(http.StatusNotFound) // simulate qB v4
		case "/api/v2/torrents/pause":
			pauseCalls.Add(1)
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "hashes=abc") {
				t.Fatalf("expected hashes=abc, got %q", string(b))
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli, err := NewClient(Config{
		Enabled:  true,
		BaseURL:  srv.URL,
		Username: "admin",
		Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	ver, cats, err := cli.TestConnection(ctx)
	if err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	if ver != "v4.6.5" || len(cats) != 2 {
		t.Fatalf("unexpected version/categories: ver=%q cats=%v", ver, cats)
	}
	if err := cli.AddTorrentBytes(ctx, "movie.torrent", []byte("TORRENT-BYTES"), AddOptions{
		Category: "movies",
		SavePath: "/downloads/movies",
		Tags:     "qingzhou",
		Paused:   true,
	}); err != nil {
		t.Fatalf("AddTorrentBytes: %v", err)
	}
	if addedCategory != "movies" || addedSavePath != "/downloads/movies" || addedAutoTMM != "false" || addedTags != "qingzhou" || addedStopped != "true" || addedPaused != "true" || addedFilename != "movie.torrent" {
		t.Fatalf("unexpected add form fields: cat=%q savepath=%q autoTMM=%q tags=%q stopped=%q paused=%q file=%q", addedCategory, addedSavePath, addedAutoTMM, addedTags, addedStopped, addedPaused, addedFilename)
	}

	// Without SavePath, autoTMM must be omitted so qBittorrent can use category/default AutoTMM.
	if err := cli.AddTorrentBytes(ctx, "movie.torrent", []byte("TORRENT-BYTES"), AddOptions{
		Category: "movies",
		Tags:     "qingzhou",
	}); err != nil {
		t.Fatalf("AddTorrentBytes without savepath: %v", err)
	}
	if addedSavePath != "" || addedAutoTMM != "" {
		t.Fatalf("expected empty savepath and autoTMM when SavePath unset, got savepath=%q autoTMM=%q", addedSavePath, addedAutoTMM)
	}

	if err := cli.PauseTorrents(ctx, "ABC"); err != nil {
		t.Fatalf("PauseTorrents fallback: %v", err)
	}
	if stopCalls.Load() != 1 || pauseCalls.Load() != 1 {
		t.Fatalf("expected v5->v4 fallback (stop=%d pause=%d)", stopCalls.Load(), pauseCalls.Load())
	}
	if loginCalls.Load() != 1 {
		t.Fatalf("expected 1 login, got %d", loginCalls.Load())
	}
}

func TestIsTorrentCompleted(t *testing.T) {
	cases := []struct {
		name string
		t    Torrent
		want bool
	}{
		{"downloading", Torrent{Progress: 0.5, State: "downloading", Size: 100, AmountLeft: 50}, false},
		{"moving", Torrent{Progress: 1.0, State: "moving", Size: 100, AmountLeft: 0}, false},
		{"seeding", Torrent{Progress: 1.0, State: "uploading", Size: 100, AmountLeft: 0}, true},
		{"stalledUP", Torrent{Progress: 1.0, State: "stalledUP", Size: 100, AmountLeft: 0}, true},
		{"stoppedUP", Torrent{Progress: 1.0, State: "stoppedUP", CompletionOn: 1700000000}, true},
	}
	for _, tc := range cases {
		if got := IsTorrentCompleted(tc.t); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestClientBearerAPIKeyAuth(t *testing.T) {
	var loginCalled atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			loginCalled.Add(1)
			w.WriteHeader(http.StatusBadRequest)
		case "/api/v2/app/version":
			if r.Header.Get("Authorization") != "Bearer qbt_testkey123456" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("v5.2.0"))
		case "/api/v2/torrents/categories":
			_, _ = w.Write([]byte(`{"pt":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli, err := NewClient(Config{
		Enabled: true,
		BaseURL: srv.URL,
		APIKey:  "qbt_testkey123456",
	})
	if err != nil {
		t.Fatal(err)
	}
	ver, cats, err := cli.TestConnection(context.Background())
	if err != nil {
		t.Fatalf("TestConnection with API key: %v", err)
	}
	if ver != "v5.2.0" || len(cats) != 1 || loginCalled.Load() != 0 {
		t.Fatalf("unexpected api key auth behavior: ver=%q cats=%v logins=%d", ver, cats, loginCalled.Load())
	}
}
