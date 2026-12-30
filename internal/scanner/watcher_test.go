package scanner

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestWatcherEventAndPathFiltering(t *testing.T) {
	if shouldProcessEvent(fsnotify.Event{Name: "/media/movie.mkv", Op: fsnotify.Write}) {
		t.Fatalf("expected Write event to be ignored")
	}
	if !shouldProcessEvent(fsnotify.Event{Name: "/media/movie.mkv", Op: fsnotify.Create}) {
		t.Fatalf("expected Create event to be processed")
	}
	if !shouldProcessEvent(fsnotify.Event{Name: "/media/movie.mkv", Op: fsnotify.Rename}) {
		t.Fatalf("expected Rename event to be processed")
	}
	if !shouldProcessEvent(fsnotify.Event{Name: "/media/movie.mkv", Op: fsnotify.Remove}) {
		t.Fatalf("expected Remove event to be processed")
	}

	ignored := []string{
		"/media/movie.mkv.!qB",
		"/media/movie.mp4.part",
		"/media/movie.mkv.aria2",
		"/media/movie.tmp",
		"/media/.hidden.mkv",
		"/media/poster.jpg",
		"/media/info.nfo",
	}
	for _, p := range ignored {
		if isRelevantMediaPath(p) {
			t.Fatalf("expected %q to be ignored", p)
		}
	}

	relevant := []string{
		"/media/movie.mkv",
		"/media/movie.MP4",
		"/media/sub.ass",
		"/media/sub.srt",
		"/media/disc/BDMV",
	}
	for _, p := range relevant {
		if !isRelevantMediaPath(p) {
			t.Fatalf("expected %q to be relevant", p)
		}
	}
}

func TestWatcherIgnoresTempDownloadsAndTriggersOnFinalMedia(t *testing.T) {
	root := t.TempDir()
	var triggers atomic.Int32

	w, err := NewWatcher(80*time.Millisecond, func(libraryID int64) {
		if libraryID == 42 {
			triggers.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WatchLibrary(42, []string{root}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = w.Run(ctx) }()

	// Writing temp download file should NOT trigger a scan.
	tempFile := filepath.Join(root, "film.mkv.!qB")
	if err := os.WriteFile(tempFile, []byte("chunk1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tempFile, []byte("chunk1chunk2"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(220 * time.Millisecond)
	if got := triggers.Load(); got != 0 {
		t.Fatalf("expected 0 triggers for temp download writes, got %d", got)
	}

	// Empty directory creation should NOT trigger a scan either.
	emptyDir := filepath.Join(root, "new_empty_dir")
	if err := os.Mkdir(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(220 * time.Millisecond)
	if got := triggers.Load(); got != 0 {
		t.Fatalf("expected 0 triggers for empty dir creation, got %d", got)
	}

	// Renaming temp download to final .mkv MUST trigger exactly one scan.
	finalFile := filepath.Join(root, "film.mkv")
	if err := os.Rename(tempFile, finalFile); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if triggers.Load() > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := triggers.Load(); got != 1 {
		t.Fatalf("expected 1 trigger after renaming to .mkv, got %d", got)
	}

	// Subsequent Write events on the video file should NOT trigger extra scans.
	if err := os.WriteFile(finalFile, []byte("updated-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(220 * time.Millisecond)
	if got := triggers.Load(); got != 1 {
		t.Fatalf("expected Write events not to trigger additional scans, got %d", got)
	}
}
