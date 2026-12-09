package imagecache

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/draw"
)

// Size identifies an image cache variant.
type Size string

const (
	SizeOrig   Size = "orig"
	SizeMedium Size = "medium"
	SizeThumb  Size = "thumb"
)

// Cache downloads remote images locally and generates pure-Go JPEG thumbnails.
type Cache struct {
	BaseDir string

	downloadMu sync.Mutex
	downloadSem chan struct{}
}

// NewCache initializes an image cache rooted at baseDir.
func NewCache(baseDir string) (*Cache, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, err
	}
	return &Cache{
		BaseDir:     baseDir,
		downloadSem: make(chan struct{}, 5), // limit concurrent downloads to 5
	}, nil
}

// EnsureDownloaded downloads rawURL into `<category>/<key>.orig.jpg` (if not already present)
// and generates a compressed thumbnail `<category>/<key>.thumb.jpg` and `<category>/<key>.medium.jpg`.
// Returns the relative key `<category>/<key>`.
func (c *Cache) EnsureDownloaded(ctx context.Context, client *http.Client, category, key, rawURL string) (string, error) {
	if rawURL == "" {
		return "", nil
	}
	relKey := filepath.ToSlash(filepath.Join(sanitizeSegment(category), sanitizeSegment(key)))
	origPath := c.FilePath(relKey, SizeOrig)
	if _, err := os.Stat(origPath); err == nil {
		return relKey, nil
	}

	// Acquire download slot (max 5 concurrent downloads).
	select {
	case c.downloadSem <- struct{}{}:
		defer func() { <-c.downloadSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	if err := os.MkdirAll(filepath.Dir(origPath), 0o755); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download image %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download image %s: status %d", rawURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 25*1024*1024))
	if err != nil {
		return "", err
	}
	return c.saveBytes(category, relKey, origPath, data)
}

// SaveBytes persists raw image bytes (e.g. extracted video frame or uploaded cover) and generates thumbnails.
func (c *Cache) SaveBytes(category, key string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("empty image data")
	}
	relKey := filepath.ToSlash(filepath.Join(sanitizeSegment(category), sanitizeSegment(key)))
	origPath := c.FilePath(relKey, SizeOrig)
	if err := os.MkdirAll(filepath.Dir(origPath), 0o755); err != nil {
		return "", err
	}
	return c.saveBytes(category, relKey, origPath, data)
}

func (c *Cache) saveBytes(category, relKey, origPath string, data []byte) (string, error) {
	tmpOrig := origPath + ".tmp"
	if err := os.WriteFile(tmpOrig, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpOrig, origPath); err != nil {
		return "", err
	}

	// Best-effort thumbnail generation; original image remains available even if decode fails.
	if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		thumbW, medW := 342, 780
		if category == "backdrops" || category == "stills" {
			thumbW, medW = 500, 1280
		}
		_ = writeResizedJPEG(img, thumbW, c.FilePath(relKey, SizeThumb))
		_ = writeResizedJPEG(img, medW, c.FilePath(relKey, SizeMedium))
	}

	return relKey, nil
}

// FilePath returns the local path for a cached image key and size, falling back to orig if resized variant is absent.
func (c *Cache) FilePath(relKey string, size Size) string {
	clean := filepath.FromSlash(strings.TrimPrefix(filepath.Clean("/"+relKey), "/"))
	switch size {
	case SizeThumb:
		p := filepath.Join(c.BaseDir, clean+".thumb.jpg")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	case SizeMedium:
		p := filepath.Join(c.BaseDir, clean+".medium.jpg")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if size == SizeThumb {
		return filepath.Join(c.BaseDir, clean+".thumb.jpg")
	}
	if size == SizeMedium {
		return filepath.Join(c.BaseDir, clean+".medium.jpg")
	}
	return filepath.Join(c.BaseDir, clean+".orig.jpg")
}

// ResolveExisting returns the best existing file path for relKey and requested size.
func (c *Cache) ResolveExisting(relKey string, size Size) (string, bool) {
	if relKey == "" {
		return "", false
	}
	clean := filepath.FromSlash(strings.TrimPrefix(filepath.Clean("/"+relKey), "/"))
	candidates := []string{
		filepath.Join(c.BaseDir, clean+"."+string(size)+".jpg"),
		filepath.Join(c.BaseDir, clean+".orig.jpg"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return "", false
}

func writeResizedJPEG(src image.Image, maxWidth int, outPath string) error {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	targetW := maxWidth
	if w < targetW {
		targetW = w
	}
	targetH := h * targetW / w
	if targetH < 1 {
		targetH = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)

	tmp := outPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = jpeg.Encode(f, dst, &jpeg.Options{Quality: 82})
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, outPath)
}

func sanitizeSegment(s string) string {
	// Whitelist approach: keep only alphanumeric, dash, underscore, and dot.
	// This prevents path traversal (.., /, \) and other special characters.
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
