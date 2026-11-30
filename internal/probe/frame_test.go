package probe

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFFmpegExtractFrameAndTimestamp(t *testing.T) {
	if PickFrameTimestamp(0) != 3 || PickFrameTimestamp(50) != 5 || PickFrameTimestamp(3600) != 10 {
		t.Fatalf("unexpected PickFrameTimestamp results")
	}

	fakeBin := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nprintf 'FAKEJPEGDATA'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ff := NewFFmpeg(fakeBin)
	if !ff.Available() {
		t.Fatalf("expected fake ffmpeg to be available")
	}
	data, err := ff.ExtractFrame(context.Background(), "/tmp/video.mp4", 3)
	if err != nil || string(data) != "FAKEJPEGDATA" {
		t.Fatalf("unexpected ExtractFrame output: %q (%v)", string(data), err)
	}
}
