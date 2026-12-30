package scanner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const defaultWatchDebounce = 20 * time.Second

// Watcher watches local library directories and triggers debounced callbacks on filesystem changes.
type Watcher struct {
	watcher  *fsnotify.Watcher
	debounce time.Duration

	mu       sync.Mutex
	libRoots map[int64][]string
	timers   map[int64]*time.Timer
	onChange func(libraryID int64)
}

// NewWatcher creates a filesystem watcher with the specified debounce interval.
func NewWatcher(debounce time.Duration, onChange func(libraryID int64)) (*Watcher, error) {
	if debounce <= 0 {
		debounce = defaultWatchDebounce
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &Watcher{
		watcher:  fw,
		debounce: debounce,
		libRoots: make(map[int64][]string),
		timers:   make(map[int64]*time.Timer),
		onChange: onChange,
	}, nil
}

// WatchLibrary registers all existing directories under roots for a library.
func (w *Watcher) WatchLibrary(libraryID int64, roots []string) error {
	w.mu.Lock()
	w.libRoots[libraryID] = append([]string(nil), roots...)
	w.mu.Unlock()

	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			// Avoid watching inside BDMV internals.
			if d.Name() == "BDMV" {
				return filepath.SkipDir
			}
			_ = w.watcher.Add(p)
			return nil
		})
	}
	return nil
}

// Run processes fsnotify events until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	defer w.watcher.Close()
	for {
		select {
		case <-ctx.Done():
			w.mu.Lock()
			for _, t := range w.timers {
				t.Stop()
			}
			w.mu.Unlock()
			return nil
		case event, ok := <-w.watcher.Events:
			if !ok {
				return nil
			}
			if !shouldProcessEvent(event) {
				continue
			}
			if event.Has(fsnotify.Create) {
				if st, err := os.Stat(event.Name); err == nil && st.IsDir() {
					if filepath.Base(event.Name) == "BDMV" {
						w.triggerMatchingLibraries(event.Name)
						continue
					}
					if strings.HasPrefix(filepath.Base(event.Name), ".") {
						continue
					}
					if w.addDirTreeAndHasMedia(event.Name) {
						w.triggerMatchingLibraries(event.Name)
					}
					continue
				}
			}
			if isRelevantMediaPath(event.Name) {
				w.triggerMatchingLibraries(event.Name)
			}
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return nil
			}
		}
	}
}

func shouldProcessEvent(event fsnotify.Event) bool {
	// Ignore continuous Write events from downloaders; completed files arrive via
	// Create or Rename (e.g. ".!qB" -> ".mkv") and deletions arrive via Remove.
	return event.Has(fsnotify.Create) || event.Has(fsnotify.Remove) || event.Has(fsnotify.Rename)
}

func isRelevantMediaPath(p string) bool {
	base := filepath.Base(p)
	if base == "" || base == "." || strings.HasPrefix(base, ".") {
		return false
	}
	if base == "BDMV" {
		return true
	}
	return IsVideoFile(base) || IsSubtitleFile(base)
}

func (w *Watcher) addDirTreeAndHasMedia(dir string) bool {
	hasMedia := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "BDMV" {
				hasMedia = true
				return filepath.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			_ = w.watcher.Add(p)
			return nil
		}
		if isRelevantMediaPath(p) {
			hasMedia = true
		}
		return nil
	})
	return hasMedia
}

func (w *Watcher) triggerMatchingLibraries(changedPath string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	for libID, roots := range w.libRoots {
		matched := false
		for _, root := range roots {
			rel, err := filepath.Rel(root, changedPath)
			if err == nil && rel != ".." && !hasParentPrefix(rel) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if t, exists := w.timers[libID]; exists {
			t.Stop()
		}
		id := libID
		w.timers[libID] = time.AfterFunc(w.debounce, func() {
			if w.onChange != nil {
				w.onChange(id)
			}
		})
	}
}

func hasParentPrefix(rel string) bool {
	return len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)
}
