package imagecache

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
)

func TestCacheDownloadAndThumbnails(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1000, 1500))
	for y := 0; y < 1500; y++ {
		for x := 0; x < 1000; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 180, B: 220, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBuf.Bytes())
	}))
	defer srv.Close()

	cache, err := NewCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	key, err := cache.EnsureDownloaded(context.Background(), srv.Client(), "posters", "movie_1", srv.URL+"/poster.png")
	if err != nil {
		t.Fatalf("EnsureDownloaded: %v", err)
	}
	if key != "posters/movie_1" {
		t.Fatalf("unexpected key %q", key)
	}

	// Second call should hit disk cache without network request.
	if _, err := cache.EnsureDownloaded(context.Background(), srv.Client(), "posters", "movie_1", srv.URL+"/poster.png"); err != nil {
		t.Fatalf("second EnsureDownloaded: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit due to disk deduplication, got %d", hits.Load())
	}

	for _, sz := range []Size{SizeOrig, SizeMedium, SizeThumb} {
		p, ok := cache.ResolveExisting(key, sz)
		if !ok {
			t.Fatalf("expected %s variant to exist", sz)
		}
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 {
			t.Fatalf("expected non-empty file for %s: %v", sz, err)
		}
	}
}
