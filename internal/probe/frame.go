package probe

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// FrameExtractor captures a still JPEG frame from a video file.
type FrameExtractor interface {
	Available() bool
	ExtractFrame(ctx context.Context, videoPath string, seekSec int) ([]byte, error)
}

// FFmpeg extracts video frames using the ffmpeg CLI binary.
type FFmpeg struct {
	BinPath string
	Timeout time.Duration
}

// NewFFmpeg creates an FFmpeg frame extractor.
func NewFFmpeg(binPath string) *FFmpeg {
	if strings.TrimSpace(binPath) == "" {
		binPath = "ffmpeg"
	}
	return &FFmpeg{
		BinPath: binPath,
		Timeout: 25 * time.Second,
	}
}

func (f *FFmpeg) Available() bool {
	_, err := exec.LookPath(f.BinPath)
	return err == nil
}

// ExtractFrame seeks to seekSec and captures 1 JPEG frame into memory.
func (f *FFmpeg) ExtractFrame(ctx context.Context, videoPath string, seekSec int) ([]byte, error) {
	if seekSec < 0 {
		seekSec = 0
	}
	ctx, cancel := context.WithTimeout(ctx, f.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, f.BinPath,
		"-v", "error",
		"-ss", strconv.Itoa(seekSec),
		"-i", videoPath,
		"-vframes", "1",
		"-q:v", "2",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg frame extract %q: %w (%s)", videoPath, err, strings.TrimSpace(stderr.String()))
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("ffmpeg returned empty frame for %q", videoPath)
	}
	return stdout.Bytes(), nil
}

// PickFrameTimestamp selects a representative non-black frame offset in seconds.
func PickFrameTimestamp(durationSec int) int {
	if durationSec <= 0 {
		return 3
	}
	t := durationSec / 10
	if t < 1 {
		return 0
	}
	if t > 10 {
		return 10
	}
	return t
}
