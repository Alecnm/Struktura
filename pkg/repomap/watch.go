package repomap

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/alecnm/struktura/pkg/discovery"
)

// WatchOptions configures a polling Watcher for one Index.
type WatchOptions struct {
	// Interval is the polling interval. Non-positive values default to 2s.
	Interval time.Duration

	// MaxChangedPaths bounds how many changed paths are refreshed per poll.
	// Zero uses DefaultWatchMaxChangedPaths; a negative value leaves the list
	// unbounded. Deferred paths are picked up on subsequent polls.
	MaxChangedPaths int

	// OnRefresh is called after each change-triggered RefreshPaths call with the
	// changed relative paths and any refresh error.
	OnRefresh func(paths []string, err error)
}

// DefaultWatchMaxChangedPaths bounds one watcher refresh batch.
const DefaultWatchMaxChangedPaths = 200

// WatcherStats is a point-in-time snapshot of watcher activity.
type WatcherStats struct {
	Interval        time.Duration
	MaxChangedPaths int
	Polls           int64
	Refreshes       int64
	RefreshedPaths  int64
	DeferredPaths   int64
	Errors          int64
	LastRefresh     time.Time
	LastError       string
	LastPaths       []string
}

// Watcher polls repository metadata and incrementally refreshes changed paths
// through Index.RefreshPaths without parsing unchanged files.
type Watcher struct {
	index           *Index
	interval        time.Duration
	maxChangedPaths int
	onRefresh       func(paths []string, err error)

	mu    sync.Mutex
	stats WatcherStats
}

type watchStamp struct {
	size    int64
	modTime time.Time
}

// NewWatcher creates a polling watcher bound to this index.
func (idx *Index) NewWatcher(opts WatchOptions) *Watcher {
	interval := opts.Interval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	maxChangedPaths := opts.MaxChangedPaths
	if maxChangedPaths == 0 {
		maxChangedPaths = DefaultWatchMaxChangedPaths
	}
	if maxChangedPaths < 0 {
		maxChangedPaths = 0
	}
	return &Watcher{
		index:           idx,
		interval:        interval,
		maxChangedPaths: maxChangedPaths,
		onRefresh:       opts.OnRefresh,
		stats:           WatcherStats{Interval: interval, MaxChangedPaths: maxChangedPaths},
	}
}

// Stats returns a copy of the watcher's current counters.
func (w *Watcher) Stats() WatcherStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.stats
	out.LastPaths = slices.Clone(w.stats.LastPaths)
	return out
}

func (w *Watcher) recordPoll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stats.Polls++
}

func (w *Watcher) recordDeferred(count int) {
	if count <= 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stats.DeferredPaths += int64(count)
}

func (w *Watcher) recordRefresh(paths []string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stats.Refreshes++
	w.stats.RefreshedPaths += int64(len(paths))
	w.stats.LastRefresh = time.Now()
	w.stats.LastPaths = slices.Clone(paths)
	if err != nil {
		w.stats.Errors++
		w.stats.LastError = err.Error()
	} else {
		w.stats.LastError = ""
	}
}

// Run polls until ctx is canceled, returning nil on cancellation.
func (w *Watcher) Run(ctx context.Context) error {
	if w == nil || w.index == nil {
		return errors.New("watcher: index is required")
	}

	// Ensure the index has an initial snapshot so RefreshPaths updates a
	// complete view rather than a partial one.
	w.index.mu.Lock()
	_, _, err := w.index.ensureSnapshotLocked(ctx, false)
	w.index.mu.Unlock()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		w.recordRefresh(nil, err)
		return err
	}

	stamps, err := w.scanStamps(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		w.recordRefresh(nil, err)
		return err
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		w.recordPoll()
		nextStamps, scanErr := w.scanStamps(ctx)
		if scanErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.recordRefresh(nil, scanErr)
			if w.onRefresh != nil {
				w.onRefresh(nil, scanErr)
			}
			continue
		}
		var allChanged []string
		for path, next := range nextStamps {
			prev, exists := stamps[path]
			if !exists || prev.size != next.size || !prev.modTime.Equal(next.modTime) {
				allChanged = append(allChanged, path)
			}
		}
		for path := range stamps {
			if _, exists := nextStamps[path]; !exists {
				allChanged = append(allChanged, path)
			}
		}
		slices.Sort(allChanged)
		changed := allChanged
		if w.maxChangedPaths > 0 && len(changed) > w.maxChangedPaths {
			w.recordDeferred(len(changed) - w.maxChangedPaths)
			changed = changed[:w.maxChangedPaths]
		}
		if len(changed) == 0 {
			// Keep unchanged stamps current.
			for path, next := range nextStamps {
				if prev, exists := stamps[path]; exists && prev.size == next.size && prev.modTime.Equal(next.modTime) {
					stamps[path] = next
				}
			}
			continue
		}
		processed := make(map[string]struct{}, len(changed))
		for _, path := range changed {
			processed[path] = struct{}{}
		}
		refreshErr := w.index.RefreshPaths(ctx, changed)
		if ctx.Err() != nil && (refreshErr == nil || errors.Is(refreshErr, context.Canceled) || errors.Is(refreshErr, context.DeadlineExceeded)) {
			return nil
		}
		w.recordRefresh(changed, refreshErr)
		if refreshErr == nil {
			for path, next := range nextStamps {
				if _, ok := processed[path]; ok {
					stamps[path] = next
					continue
				}
				if prev, exists := stamps[path]; exists && prev.size == next.size && prev.modTime.Equal(next.modTime) {
					stamps[path] = next
				}
			}
			for path := range stamps {
				if _, exists := nextStamps[path]; exists {
					continue
				}
				if _, ok := processed[path]; ok {
					delete(stamps, path)
				}
			}
		}
		if w.onRefresh != nil {
			w.onRefresh(changed, refreshErr)
		}
	}
}

func (w *Watcher) scanStamps(ctx context.Context) (map[string]watchStamp, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result, err := discovery.DiscoverWithOptions(w.index.root, discovery.Options{IgnoreDirs: w.index.ignoreDirs})
	if err != nil {
		return nil, fmt.Errorf("watcher: discover: %w", err)
	}
	stamps := make(map[string]watchStamp, len(result.Files))
	for _, file := range result.Files {
		rel := filepath.ToSlash(file.RelativePath)
		stamps[rel] = watchStamp{size: file.Size, modTime: file.ModTime.Round(0)}
	}
	return stamps, nil
}
