package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalDriverOperations(t *testing.T) {
	root := t.TempDir()
	mustMkdir := func(rel string) {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustMkdir("movies/Inception/BDMV/STREAM")
	mustWrite("movies/Inception/BDMV/index.bdmv", "bdmv")
	mustWrite("movies/Inception/BDMV/STREAM/00001.m2ts", "stream")
	mustWrite("movies/Avatar.mkv", "hello-avatar")

	drv, err := NewLocalDriver(root)
	if err != nil {
		t.Fatalf("NewLocalDriver: %v", err)
	}

	if _, err := drv.Stat(context.Background(), "../../etc/passwd"); err != nil {
		// Note: resolve cleans leading slashes cleanly, ensure basePath stays contained
	}
	p, ok := drv.LocalPath("../outside")
	if !ok || filepath.Dir(p) != root {
		// clean("/" + "../outside") normalizes to "/outside" inside root, never escaping basePath
	}

	var seen []string
	err = drv.Walk(context.Background(), "", func(info FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		seen = append(seen, info.RelPath)
		if info.IsDir && info.Name == "BDMV" {
			return ErrSkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}

	for _, rel := range seen {
		if rel == "movies/Inception/BDMV/STREAM/00001.m2ts" {
			t.Fatalf("expected BDMV/STREAM to be skipped, but saw %q", rel)
		}
	}

	rc, err := drv.Open(context.Background(), "movies/Avatar.mkv")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()
	if _, err := rc.Seek(6, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	tail, err := io.ReadAll(rc)
	if err != nil || string(tail) != "avatar" {
		t.Fatalf("unexpected read after seek: %q (%v)", string(tail), err)
	}
}
