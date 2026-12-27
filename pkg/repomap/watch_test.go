package repomap

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestWatcherAutoRefreshesChangedFile(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{RefreshTTL: time.Hour})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	first, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("initial Neighborhood returned error: %v", err)
	}
	if weight := callerTargetWeight(first, "caller.go"); weight != 2 {
		t.Fatalf("initial caller.go weight = %v, want 2", weight)
	}

	watcher := idx.NewWatcher(WatchOptions{Interval: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watcher.Run(ctx) }()
	t.Cleanup(func() { cancel() })

	// Wait for the watcher's initial scan before mutating the fixture so the
	// change is observed on a later poll.
	for deadline := time.Now().Add(2 * time.Second); watcher.Stats().Polls == 0; {
		if time.Now().After(deadline) {
			t.Fatal("watcher did not perform initial poll")
		}
		time.Sleep(5 * time.Millisecond)
	}

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
	Target()
	Target()
}
`)

	deadline := time.Now().Add(3 * time.Second)
	for {
		got, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
		if err != nil {
			t.Fatalf("Neighborhood returned error: %v", err)
		}
		if weight := callerTargetWeight(got, "caller.go"); weight == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for watcher to refresh changed file")
		}
		time.Sleep(25 * time.Millisecond)
	}

	stats := watcher.Stats()
	if stats.Polls == 0 || stats.Refreshes == 0 || stats.RefreshedPaths == 0 {
		t.Fatalf("unexpected watcher stats: %+v", stats)
	}
	if stats.LastError != "" {
		t.Fatalf("watcher last error = %q", stats.LastError)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Watcher.Run returned error on cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Watcher.Run did not return after cancel")
	}

}

func TestWatcherBoundsChangedPathsPerPoll(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		writeFile(t, filepath.Join(root, name), "package main\n\nfunc F() {}\n")
	}
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	defer idx.Close()
	if err := idx.Refresh(context.Background()); err != nil {
		t.Fatalf("initial Refresh: %v", err)
	}
	watcher := idx.NewWatcher(WatchOptions{Interval: 15 * time.Millisecond, MaxChangedPaths: 1})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watcher.Run(ctx) }()
	t.Cleanup(func() { cancel() })

	deadline := time.Now().Add(2 * time.Second)
	for watcher.Stats().Polls == 0 {
		if time.Now().After(deadline) {
			t.Fatal("watcher did not start polling")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		writeFile(t, filepath.Join(root, name), "package main\n\nfunc F() {}\n\nfunc G() {}\n")
	}
	deadline = time.Now().Add(4 * time.Second)
	for {
		stats := watcher.Stats()
		if stats.Refreshes >= 3 && stats.DeferredPaths > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for bounded watcher refreshes: %+v", stats)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Watcher.Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not stop")
	}
}
