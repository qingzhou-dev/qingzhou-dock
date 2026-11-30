package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// ErrSkipDir is returned by WalkFunc to skip traversing a directory (e.g. BDMV folders).
var ErrSkipDir = errors.New("skip this directory")

// ErrNotLocal indicates a storage driver does not back files on the local OS filesystem.
var ErrNotLocal = errors.New("storage driver is not local")

// FileInfo describes a file or directory within a storage mount.
type FileInfo struct {
	Name    string
	RelPath string
	Size    int64
	IsDir   bool
	ModTime time.Time
}

// WalkFunc is called for each entry encountered during Walk.
type WalkFunc func(info FileInfo, err error) error

// Driver abstracts filesystem operations across local disks and future remote mounts (WebDAV, Alist).
type Driver interface {
	Type() model.DriverType
	Stat(ctx context.Context, relPath string) (FileInfo, error)
	ListDir(ctx context.Context, relPath string) ([]FileInfo, error)
	Walk(ctx context.Context, rootRel string, fn WalkFunc) error
	Open(ctx context.Context, relPath string) (io.ReadSeekCloser, error)
	DirectURL(ctx context.Context, relPath string) (string, bool, error)
	LocalPath(relPath string) (string, bool)
}

// NewDriver constructs the appropriate Driver for a StorageMount configuration.
func NewDriver(mount model.StorageMount) (Driver, error) {
	switch mount.DriverType {
	case model.DriverLocal:
		return NewLocalDriver(mount.BasePath)
	case model.DriverWebDAV, model.DriverAlist:
		return nil, fmt.Errorf("storage driver %q is reserved for remote mount support and not yet configured", mount.DriverType)
	default:
		return nil, fmt.Errorf("unknown storage driver type: %q", mount.DriverType)
	}
}
