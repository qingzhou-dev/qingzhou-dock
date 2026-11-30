package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// LocalDriver implements Driver against a local or OS-mounted directory.
type LocalDriver struct {
	basePath string
}

// NewLocalDriver creates a LocalDriver rooted at basePath.
func NewLocalDriver(basePath string) (*LocalDriver, error) {
	if strings.TrimSpace(basePath) == "" {
		return nil, errors.New("basePath must not be empty")
	}
	abs, err := filepath.Abs(basePath)
	if err != nil {
		return nil, fmt.Errorf("resolve basePath: %w", err)
	}
	return &LocalDriver{basePath: abs}, nil
}

func (d *LocalDriver) Type() model.DriverType {
	return model.DriverLocal
}

func (d *LocalDriver) resolve(relPath string) (string, string, error) {
	cleaned := path.Clean("/" + filepath.ToSlash(strings.TrimSpace(relPath)))
	trimmed := strings.TrimPrefix(cleaned, "/")
	if trimmed == "." {
		trimmed = ""
	}
	joined := filepath.Join(d.basePath, filepath.FromSlash(trimmed))
	relCheck, err := filepath.Rel(d.basePath, joined)
	if err != nil {
		return "", "", fmt.Errorf("validate path: %w", err)
	}
	if relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path escapes mount root: %q", relPath)
	}
	return joined, filepath.ToSlash(trimmed), nil
}

func (d *LocalDriver) Stat(_ context.Context, relPath string) (FileInfo, error) {
	full, normRel, err := d.resolve(relPath)
	if err != nil {
		return FileInfo{}, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return FileInfo{}, err
	}
	return FileInfo{
		Name:    st.Name(),
		RelPath: normRel,
		Size:    st.Size(),
		IsDir:   st.IsDir(),
		ModTime: st.ModTime(),
	}, nil
}

func (d *LocalDriver) ListDir(_ context.Context, relPath string) ([]FileInfo, error) {
	full, normRel, err := d.resolve(relPath)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	out := make([]FileInfo, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		entryRel := entry.Name()
		if normRel != "" {
			entryRel = normRel + "/" + entry.Name()
		}
		out = append(out, FileInfo{
			Name:    entry.Name(),
			RelPath: entryRel,
			Size:    info.Size(),
			IsDir:   entry.IsDir(),
			ModTime: info.ModTime(),
		})
	}
	return out, nil
}

func (d *LocalDriver) Walk(ctx context.Context, rootRel string, fn WalkFunc) error {
	rootInfo, err := d.Stat(ctx, rootRel)
	if err != nil {
		return fn(FileInfo{RelPath: rootRel}, err)
	}
	return d.walkEntry(ctx, rootInfo, fn)
}

func (d *LocalDriver) walkEntry(ctx context.Context, info FileInfo, fn WalkFunc) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := fn(info, nil)
	if err != nil {
		if errors.Is(err, ErrSkipDir) && info.IsDir {
			return nil
		}
		return err
	}
	if !info.IsDir {
		return nil
	}

	children, err := d.ListDir(ctx, info.RelPath)
	if err != nil {
		return fn(info, err)
	}
	for _, child := range children {
		if err := d.walkEntry(ctx, child, fn); err != nil {
			return err
		}
	}
	return nil
}

func (d *LocalDriver) Open(_ context.Context, relPath string) (io.ReadSeekCloser, error) {
	full, _, err := d.resolve(relPath)
	if err != nil {
		return nil, err
	}
	return os.Open(full)
}

func (d *LocalDriver) DirectURL(_ context.Context, _ string) (string, bool, error) {
	return "", false, nil
}

func (d *LocalDriver) LocalPath(relPath string) (string, bool) {
	full, _, err := d.resolve(relPath)
	if err != nil {
		return "", false
	}
	return full, true
}
