package repomap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/model"
)

func TestNewIndexErrors(t *testing.T) {
	t.Parallel()

	fileRoot := filepath.Join(t.TempDir(), "file.go")
	writeFile(t, fileRoot, "package main\n")

	tests := []struct {
		name string
		root string
	}{
		{name: "empty root", root: "   "},
		{name: "missing root", root: filepath.Join(t.TempDir(), "missing")},
		{name: "file root", root: fileRoot},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := NewIndex(tc.root, IndexOptions{}); err == nil {
				t.Fatalf("NewIndex(%q) returned nil error", tc.root)
			}
		})
	}
}

func TestIndexMatchesStatelessQueries(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	neighborhoodCases := []struct {
		name   string
		target string
		hops   int
		budget int
	}{
		{name: "symbol one hop", target: "Target", hops: 1, budget: 10000},
		{name: "qualified symbol", target: "target.go:Target", hops: 1, budget: 10000},
		{name: "symbol two hops", target: "Target", hops: 2, budget: 10000},
		{name: "file target", target: "target.go", hops: 1, budget: 10000},
		{name: "tight budget", target: "Target", hops: 2, budget: 12},
		{name: "tiny budget", target: "Target", hops: 1, budget: 1},
	}
	for _, tc := range neighborhoodCases {
		tc := tc
		t.Run("Neighborhood/"+tc.name, func(t *testing.T) {
			want, err := Neighborhood(context.Background(), root, tc.target, tc.hops, tc.budget)
			if err != nil {
				t.Fatalf("stateless Neighborhood returned error: %v", err)
			}
			got, err := idx.Neighborhood(context.Background(), tc.target, tc.hops, tc.budget)
			if err != nil {
				t.Fatalf("Index.Neighborhood returned error: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Index.Neighborhood mismatch\n got: %#v\nwant: %#v", got, want)
			}
		})
	}

	symbolCases := []struct {
		name     string
		file     string
		symbol   string
		maxLines int
	}{
		{name: "full body", file: "target.go", symbol: "Target", maxLines: 0},
		{name: "line capped", file: "target.go", symbol: "Target", maxLines: 2},
		{name: "one line", file: "helper.go", symbol: "Helper", maxLines: 1},
	}
	for _, tc := range symbolCases {
		tc := tc
		t.Run("SymbolBody/"+tc.name, func(t *testing.T) {
			want, err := SymbolBody(context.Background(), root, tc.file, tc.symbol, tc.maxLines)
			if err != nil {
				t.Fatalf("stateless SymbolBody returned error: %v", err)
			}
			got, err := idx.SymbolBody(context.Background(), tc.file, tc.symbol, tc.maxLines)
			if err != nil {
				t.Fatalf("Index.SymbolBody returned error: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Index.SymbolBody mismatch\n got: %#v\nwant: %#v", got, want)
			}
		})
	}
}

func TestIndexErrors(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	t.Run("invalid hops", func(t *testing.T) {
		_, err := idx.Neighborhood(context.Background(), "Target", 3, 100)
		var hopsErr *InvalidHopsError
		if !errors.As(err, &hopsErr) {
			t.Fatalf("expected InvalidHopsError, got %T: %v", err, err)
		}
	})
	t.Run("invalid budget", func(t *testing.T) {
		_, err := idx.Neighborhood(context.Background(), "Target", 1, 0)
		var budgetErr *InvalidTokenBudgetError
		if !errors.As(err, &budgetErr) {
			t.Fatalf("expected InvalidTokenBudgetError, got %T: %v", err, err)
		}
	})
	t.Run("missing target", func(t *testing.T) {
		_, err := idx.Neighborhood(context.Background(), "Missing", 1, 100)
		var notFound *TargetNotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("expected TargetNotFoundError, got %T: %v", err, err)
		}
	})
	t.Run("missing symbol", func(t *testing.T) {
		_, err := idx.SymbolBody(context.Background(), "target.go", "Missing", 0)
		var notFound *SymbolNotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("expected SymbolNotFoundError, got %T: %v", err, err)
		}
	})
	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := idx.SymbolBody(ctx, "target.go", "Target", 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %T: %v", err, err)
		}
	})
}

func TestIndexContainmentAndSizeWarningsMatchStateless(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	outside := filepath.Join(t.TempDir(), "secret.go")
	writeFile(t, outside, "package main\nfunc Secret() {}\n")
	writeSymlink(t, outside, filepath.Join(root, "linked.go"))
	writeFile(t, filepath.Join(root, "large.go"), strings.Repeat("x", 2048))

	idx, err := NewIndex(root, IndexOptions{MaxFileSize: 1024})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	want, err := NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root:        root,
		Target:      "Target",
		Hops:        1,
		TokenBudget: 10000,
		MaxFileSize: 1024,
	})
	if err != nil {
		t.Fatalf("stateless Neighborhood returned error: %v", err)
	}
	got, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Index.Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Index response mismatch\n got: %#v\nwant: %#v", got, want)
	}
	joined := strings.Join(got.Warnings, "\n")
	if !strings.Contains(joined, "outside root") {
		t.Fatalf("warnings missing outside-root failure: %v", got.Warnings)
	}
	if !strings.Contains(joined, "exceeds limit 1024") {
		t.Fatalf("warnings missing size failure: %v", got.Warnings)
	}

	t.Run("SymbolBody outside symlink", func(t *testing.T) {
		_, err := idx.SymbolBody(context.Background(), "linked.go", "Secret", 0)
		var outsideErr *containment.OutsideRootError
		if !errors.As(err, &outsideErr) {
			t.Fatalf("expected OutsideRootError, got %T: %v", err, err)
		}
	})
}

func TestIndexNeighborhoodReusesParsedFilesAndInvalidatesChanged(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	parses := 0
	idx.onParse = func(string) { parses++ }

	first, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("parses after first query = %d, want 4", parses)
	}

	second, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("second Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("parses after unchanged repeat = %d, want 4", parses)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("unchanged repeat mismatch\nfirst:  %#v\nsecond: %#v", first, second)
	}

	touched := time.Now().Add(time.Hour)
	for _, name := range []string{"target.go", "caller.go", "caller2.go", "helper.go"} {
		if err := os.Chtimes(filepath.Join(root, name), touched, touched); err != nil {
			t.Fatalf("chtimes %q: %v", name, err)
		}
	}
	afterTouch, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after touch returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("parses after touch-only change = %d, want 4", parses)
	}
	if !reflect.DeepEqual(first, afterTouch) {
		t.Fatalf("touch-only change changed response\nfirst: %#v\nafter: %#v", first, afterTouch)
	}

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
}
`)
	afterChange, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after change returned error: %v", err)
	}
	if parses != 5 {
		t.Fatalf("parses after one-file change = %d, want 5", parses)
	}
	foundWeight := 0.0
	for _, item := range afterChange.Items {
		if item.File == "caller.go" && item.Symbol == "Target" {
			foundWeight = item.Weight
		}
	}
	if foundWeight != 3 {
		t.Fatalf("caller.go Target weight = %v, want 3; items=%+v", foundWeight, afterChange.Items)
	}

	writeFile(t, filepath.Join(root, "extra.go"), "package main\n\nfunc Extra() { Target() }\n")
	if _, err := idx.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("Neighborhood after add returned error: %v", err)
	}
	if parses != 6 {
		t.Fatalf("parses after adding file = %d, want 6", parses)
	}
}

func TestIndexSymbolBodyCachesUntilContentChanges(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	parses := 0
	idx.onParse = func(string) { parses++ }

	first, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0)
	if err != nil {
		t.Fatalf("first SymbolBody returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("parses after first SymbolBody = %d, want 1", parses)
	}
	second, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0)
	if err != nil {
		t.Fatalf("second SymbolBody returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("parses after unchanged SymbolBody = %d, want 1", parses)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("unchanged SymbolBody mismatch\nfirst:  %#v\nsecond: %#v", first, second)
	}

	if err := os.Chtimes(filepath.Join(root, "target.go"), time.Now().Add(time.Hour), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if _, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0); err != nil {
		t.Fatalf("SymbolBody after touch returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("parses after touch-only SymbolBody = %d, want 1", parses)
	}

	writeFile(t, filepath.Join(root, "target.go"), `package main

func Target() {
	Helper()
	Helper()
}
`)
	changed, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0)
	if err != nil {
		t.Fatalf("SymbolBody after content change returned error: %v", err)
	}
	if parses != 2 {
		t.Fatalf("parses after content change = %d, want 2", parses)
	}
	if len(changed.Lines) != 4 || changed.Lines[2] != "\tHelper()" {
		t.Fatalf("changed symbol body lines = %#v", changed.Lines)
	}

	absFile := filepath.Join(root, "target.go")
	absolute, err := idx.SymbolBody(context.Background(), absFile, "Target", 0)
	if err != nil {
		t.Fatalf("SymbolBody with absolute path returned error: %v", err)
	}
	if parses != 2 {
		t.Fatalf("parses after absolute-path cache hit = %d, want 2", parses)
	}
	if absolute.File != filepath.ToSlash(absFile) {
		t.Fatalf("absolute response File = %q, want %q", absolute.File, filepath.ToSlash(absFile))
	}

	wantNeighborhood, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
	if err != nil {
		t.Fatalf("stateless Neighborhood returned error: %v", err)
	}
	gotNeighborhood, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Index.Neighborhood after absolute SymbolBody returned error: %v", err)
	}
	if !reflect.DeepEqual(gotNeighborhood, wantNeighborhood) {
		t.Fatalf("Neighborhood after absolute SymbolBody mismatch\n got: %#v\nwant: %#v", gotNeighborhood, wantNeighborhood)
	}
}

func TestIndexReusesAndInvalidatesNeighborhoodSnapshot(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	if _, err := idx.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	firstSnapshot := idx.snapshot
	if firstSnapshot == nil {
		t.Fatal("snapshot is nil after Neighborhood")
	}
	if _, err := idx.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("second Neighborhood returned error: %v", err)
	}
	if idx.snapshot != firstSnapshot {
		t.Fatal("unchanged Neighborhood rebuilt the cached snapshot")
	}

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
}
`)
	if _, err := idx.SymbolBody(context.Background(), "caller.go", "Caller", 0); err != nil {
		t.Fatalf("SymbolBody after edit returned error: %v", err)
	}
	if idx.snapshot != nil {
		t.Fatal("SymbolBody cache update did not invalidate the snapshot")
	}

	resp, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after SymbolBody edit returned error: %v", err)
	}
	if idx.snapshot == nil || idx.snapshot == firstSnapshot {
		t.Fatal("Neighborhood did not rebuild the snapshot after invalidation")
	}
	foundWeight := 0.0
	for _, item := range resp.Items {
		if item.Direction == model.NeighborCaller && item.File == "caller.go" && item.Symbol == "Target" {
			foundWeight = item.Weight
		}
	}
	if foundWeight != 3 {
		t.Fatalf("caller weight after snapshot rebuild = %v, want 3", foundWeight)
	}

	idx.Close()
	if idx.snapshot != nil {
		t.Fatal("Close did not clear the snapshot")
	}
	if _, err := idx.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("Neighborhood after Close returned error: %v", err)
	}
	if idx.snapshot == nil {
		t.Fatal("Neighborhood after Close did not rebuild the snapshot")
	}
}

func TestIndexConcurrentQueries(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	wantNeighborhood, err := idx.Neighborhood(context.Background(), "Target", 2, 10000)
	if err != nil {
		t.Fatalf("warm-up Neighborhood returned error: %v", err)
	}
	wantBody, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0)
	if err != nil {
		t.Fatalf("warm-up SymbolBody returned error: %v", err)
	}

	const (
		workers = 8
		rounds  = 10
	)
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < rounds; j++ {
				gotNeighborhood, err := idx.Neighborhood(context.Background(), "Target", 2, 10000)
				if err != nil {
					errCh <- err
					return
				}
				if !reflect.DeepEqual(gotNeighborhood, wantNeighborhood) {
					errCh <- errors.New("concurrent Neighborhood response mismatch")
					return
				}
				gotBody, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0)
				if err != nil {
					errCh <- err
					return
				}
				if !reflect.DeepEqual(gotBody, wantBody) {
					errCh <- errors.New("concurrent SymbolBody response mismatch")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent query failed: %v", err)
	}
}

func TestIndexCloseAndReuse(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}

	parses := 0
	idx.onParse = func(string) { parses++ }

	first, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood before Close returned error: %v", err)
	}
	idx.Close()
	if parses != 4 {
		t.Fatalf("parses before Close = %d, want 4", parses)
	}

	after, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after Close returned error: %v", err)
	}
	if parses != 8 {
		t.Fatalf("parses after Close = %d, want 8 (cold cache)", parses)
	}
	if !reflect.DeepEqual(first, after) {
		t.Fatalf("response after Close mismatch\nfirst: %#v\nafter: %#v", first, after)
	}
	idx.Close()
}

func TestIndexOptions(t *testing.T) {
	t.Parallel()

	t.Run("tokenizer override", func(t *testing.T) {
		t.Parallel()

		root := writeQueryFixture(t)
		idx, err := NewIndex(root, IndexOptions{Tokenizer: stubTokenizer{}})
		if err != nil {
			t.Fatalf("NewIndex returned error: %v", err)
		}
		defer idx.Close()

		resp, err := idx.SymbolBody(context.Background(), "target.go", "Target", 0)
		if err != nil {
			t.Fatalf("SymbolBody returned error: %v", err)
		}
		wantTokens := len(strings.Join(resp.Lines, "\n")) / 4
		if resp.TokenCount != wantTokens {
			t.Fatalf("TokenCount = %d, want %d from override tokenizer", resp.TokenCount, wantTokens)
		}
	})

	t.Run("query override dir", func(t *testing.T) {
		t.Parallel()

		root := writeQueryFixture(t)
		queryDir := t.TempDir()
		writeFile(t, filepath.Join(queryDir, "go.scm"), `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

		idx, err := NewIndex(root, IndexOptions{QueryOverrideDir: queryDir})
		if err != nil {
			t.Fatalf("NewIndex returned error: %v", err)
		}
		defer idx.Close()

		resp, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
		if err != nil {
			t.Fatalf("Neighborhood returned error: %v", err)
		}
		if len(resp.Items) != 0 {
			t.Fatalf("override query should emit definitions only and no neighbor edges, got %+v", resp.Items)
		}
	})

	t.Run("max file size", func(t *testing.T) {
		t.Parallel()

		root := writeQueryFixture(t)
		writeFile(t, filepath.Join(root, "large.go"), strings.Repeat("x", 2048))

		idx, err := NewIndex(root, IndexOptions{MaxFileSize: 1024})
		if err != nil {
			t.Fatalf("NewIndex returned error: %v", err)
		}
		defer idx.Close()

		resp, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
		if err != nil {
			t.Fatalf("Neighborhood returned error: %v", err)
		}
		if !strings.Contains(strings.Join(resp.Warnings, "\n"), "exceeds limit 1024") {
			t.Fatalf("warnings missing size cap failure: %v", resp.Warnings)
		}
	})
}

func TestIndexTracksDeletionRenameAndSymlinkRetarget(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	parses := 0
	idx.onParse = func(string) { parses++ }

	assertNeighborhoodParity := func(t *testing.T, target string, hops, budget int) model.NeighborhoodResponse {
		t.Helper()
		want, err := Neighborhood(context.Background(), root, target, hops, budget)
		if err != nil {
			t.Fatalf("stateless Neighborhood(%q) returned error: %v", target, err)
		}
		got, err := idx.Neighborhood(context.Background(), target, hops, budget)
		if err != nil {
			t.Fatalf("Index.Neighborhood(%q) returned error: %v", target, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Index.Neighborhood(%q) mismatch\n got: %#v\nwant: %#v", target, got, want)
		}
		return got
	}

	assertNeighborhoodParity(t, "Target", 2, 10000)
	if parses != 4 {
		t.Fatalf("parses after initial query = %d, want 4", parses)
	}

	if err := os.Remove(filepath.Join(root, "caller2.go")); err != nil {
		t.Fatalf("remove caller2.go: %v", err)
	}
	assertNeighborhoodParity(t, "Target", 2, 10000)
	if parses != 4 {
		t.Fatalf("parses after deletion = %d, want 4", parses)
	}

	if err := os.Rename(filepath.Join(root, "helper.go"), filepath.Join(root, "helper_renamed.go")); err != nil {
		t.Fatalf("rename helper.go: %v", err)
	}
	assertNeighborhoodParity(t, "Target", 1, 10000)
	if parses != 5 {
		t.Fatalf("parses after rename = %d, want 5", parses)
	}

	alias := filepath.Join(root, "alias.go")
	writeSymlink(t, filepath.Join(root, "target.go"), alias)
	assertNeighborhoodParity(t, "Target", 1, 10000)
	if parses != 6 {
		t.Fatalf("parses after adding internal symlink = %d, want 6", parses)
	}

	outside := filepath.Join(t.TempDir(), "secret.go")
	writeFile(t, outside, "package main\n\nfunc Secret() {}\n")
	if err := os.Remove(alias); err != nil {
		t.Fatalf("remove internal symlink: %v", err)
	}
	writeSymlink(t, outside, alias)

	resp := assertNeighborhoodParity(t, "Target", 1, 10000)
	if parses != 6 {
		t.Fatalf("parses after symlink retarget = %d, want 6", parses)
	}
	if !strings.Contains(strings.Join(resp.Warnings, "\n"), "outside root") {
		t.Fatalf("warnings after symlink retarget missing outside-root failure: %v", resp.Warnings)
	}
	if _, err := idx.SymbolBody(context.Background(), "alias.go", "Secret", 0); err == nil {
		t.Fatalf("SymbolBody through outside-root symlink returned nil error")
	} else {
		var outsideErr *containment.OutsideRootError
		if !errors.As(err, &outsideErr) {
			t.Fatalf("expected OutsideRootError, got %T: %v", err, err)
		}
	}
}

func TestIndexReusesSnapshotWithUnsupportedFiles(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	writeFile(t, filepath.Join(root, "notes.txt"), "unsupported\n")
	writeFile(t, filepath.Join(root, "data.xyz"), "unsupported\n")

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	parses := 0
	idx.onParse = func(string) { parses++ }
	first, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("parses after first query = %d, want 4", parses)
	}
	firstSnapshot := idx.snapshot
	parses = 0

	second, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("second Neighborhood returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("parses after warm query = %d, want 0", parses)
	}
	if idx.snapshot != firstSnapshot {
		t.Fatal("warm query with unsupported files rebuilt snapshot")
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("warm responses differ\nfirst:  %#v\nsecond: %#v", first, second)
	}
	joined := strings.Join(second.Warnings, "\n")
	if !strings.Contains(joined, "unsupported language") ||
		!strings.Contains(joined, ".txt") ||
		!strings.Contains(joined, ".xyz") {
		t.Fatalf("warnings missing summarized unsupported files: %v", second.Warnings)
	}
}

func TestIndexReusesDiskCacheAcrossInstances(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()

	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex first returned error: %v", err)
	}
	parses := 0
	idx1.onParse = func(string) { parses++ }
	first, err := idx1.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("first index parses = %d, want 4", parses)
	}
	idx1.Close()

	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex second returned error: %v", err)
	}
	defer idx2.Close()
	parses = 0
	idx2.onParse = func(string) { parses++ }
	second, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("second Neighborhood returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("second index parses = %d, want 0 from disk cache", parses)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("disk-cached response mismatch\nfirst:  %#v\nsecond: %#v", first, second)
	}

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
}
`)
	third, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("third Neighborhood returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("parses after one-file edit = %d, want 1", parses)
	}
	weight := 0.0
	for _, item := range third.Items {
		if item.Direction == model.NeighborCaller && item.File == "caller.go" && item.Symbol == "Target" {
			weight = item.Weight
		}
	}
	if weight != 3 {
		t.Fatalf("caller weight after edit = %v, want 3", weight)
	}
}

func TestIndexIgnoreDirs(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	writeFile(t, filepath.Join(root, "vendor", "vendor_caller.go"), `package vendor

func VendorCaller() {
	Target()
}
`)

	idx, err := NewIndex(root, IndexOptions{IgnoreDirs: []string{"vendor"}})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	got, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Index.Neighborhood returned error: %v", err)
	}
	want, err := NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root:        root,
		Target:      "Target",
		Hops:        1,
		TokenBudget: 10000,
		IgnoreDirs:  []string{"vendor"},
	})
	if err != nil {
		t.Fatalf("stateless Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ignored-index response mismatch\n got: %#v\nwant: %#v", got, want)
	}
	for _, item := range got.Items {
		if strings.HasPrefix(item.File, "vendor/") {
			t.Fatalf("ignored vendor file appeared in response: %#v", got.Items)
		}
	}
}

func TestIndexRefreshUsesDiscoveryMetadataForSymlinkTargets(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	if err := os.Symlink(filepath.Join(root, "target.go"), filepath.Join(root, "alias.go")); err != nil {
		t.Fatalf("symlink alias.go: %v", err)
	}
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	parses := 0
	idx.onParse = func(string) { parses++ }

	first, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	if parses != 5 {
		t.Fatalf("parses after first query = %d, want 5", parses)
	}

	touched := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "target.go"), touched, touched); err != nil {
		t.Fatalf("chtimes target.go: %v", err)
	}
	if _, err := idx.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("Neighborhood after target touch returned error: %v", err)
	}
	if parses != 5 {
		t.Fatalf("parses after target touch = %d, want 5", parses)
	}

	writeFile(t, filepath.Join(root, "target.go"), "package main\n\nfunc Target() {\n\tHelper()\n}\n\nfunc Extra() {}\n")
	afterEdit, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after target edit returned error: %v", err)
	}
	if parses != 7 {
		t.Fatalf("parses after target edit = %d, want 7", parses)
	}
	want, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
	if err != nil {
		t.Fatalf("stateless Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(first, afterEdit) || !reflect.DeepEqual(afterEdit, want) {
		t.Fatalf("neighborhood mismatch after target edit\n got: %#v\nwant: %#v", afterEdit, want)
	}
}

func TestIndexUnsupportedFilesMatchStatelessWarnings(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	writeFile(t, filepath.Join(root, "notes.txt"), "not a supported source file\n")
	writeFile(t, filepath.Join(root, ".hidden.go"), "package main\nfunc Hidden() {}\n")

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	want, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
	if err != nil {
		t.Fatalf("stateless Neighborhood returned error: %v", err)
	}
	got, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Index.Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Index.Neighborhood mismatch\n got: %#v\nwant: %#v", got, want)
	}
	joined := strings.Join(got.Warnings, "\n")
	if !strings.Contains(joined, "unsupported language") || !strings.Contains(joined, `.txt`) {
		t.Fatalf("warnings missing unsupported-language failure for notes.txt: %v", got.Warnings)
	}
	if strings.Contains(joined, ".hidden.go") {
		t.Fatalf("warnings include ignored hidden file: %v", got.Warnings)
	}
}

func TestIndexPersistentSnapshotAcrossInstances(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()

	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex first returned error: %v", err)
	}
	parses := 0
	idx1.onParse = func(string) { parses++ }
	first, err := idx1.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("first parses = %d, want 4", parses)
	}
	snapshotPath := idx1.snapshots.path
	idx1.Close()

	removePerFileCacheEntries(t, cacheDir)
	if _, err := os.Stat(snapshotPath); err != nil {
		t.Fatalf("expected snapshot file %q: %v", snapshotPath, err)
	}

	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex second returned error: %v", err)
	}
	parses = 0
	idx2.onParse = func(string) { parses++ }
	second, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("second Neighborhood returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("second index parses = %d, want 0 from persistent snapshot", parses)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("persistent snapshot response mismatch\nfirst:  %#v\nsecond: %#v", first, second)
	}
	idx2.Close()

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
}
`)
	idx3, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex third returned error: %v", err)
	}
	defer idx3.Close()
	parses = 0
	idx3.onParse = func(string) { parses++ }
	third, err := idx3.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("third Neighborhood returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("third index parses = %d, want 1 for changed caller.go", parses)
	}
	if got := callerTargetWeight(third, "caller.go"); got != 3 {
		t.Fatalf("caller.go weight after edit = %v, want 3", got)
	}
	want, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
	if err != nil {
		t.Fatalf("stateless Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(third, want) {
		t.Fatalf("third response mismatch\n got: %#v\nwant: %#v", third, want)
	}
}

func TestIndexRefreshTTLAndInvalidation(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	now := time.Now()
	idx, err := NewIndex(root, IndexOptions{RefreshTTL: time.Minute})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	idx.now = func() time.Time { return now }

	parses := 0
	idx.onParse = func(string) { parses++ }
	first, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("first parses = %d, want 4", parses)
	}

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
}
`)
	withinTTL, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("within-TTL Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("parses within TTL = %d, want 4", parses)
	}
	if !reflect.DeepEqual(first, withinTTL) {
		t.Fatalf("within-TTL response should reuse snapshot\nfirst:   %#v\nwithin:  %#v", first, withinTTL)
	}

	now = now.Add(2 * time.Minute)
	afterTTL, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("after-TTL Neighborhood returned error: %v", err)
	}
	if parses != 5 {
		t.Fatalf("parses after TTL expiry = %d, want 5", parses)
	}
	if got := callerTargetWeight(afterTTL, "caller.go"); got != 3 {
		t.Fatalf("caller.go weight after TTL = %v, want 3", got)
	}

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
	Target()
}
`)
	idx.Invalidate()
	afterInvalidate, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("after Invalidate Neighborhood returned error: %v", err)
	}
	if parses != 6 {
		t.Fatalf("parses after Invalidate = %d, want 6", parses)
	}
	if got := callerTargetWeight(afterInvalidate, "caller.go"); got != 4 {
		t.Fatalf("caller.go weight after Invalidate = %v, want 4", got)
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
	if err := idx.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh returned error: %v", err)
	}
	if parses != 7 {
		t.Fatalf("parses after Refresh = %d, want 7", parses)
	}
	now = now.Add(30 * time.Second)
	afterRefresh, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("post-Refresh Neighborhood returned error: %v", err)
	}
	if parses != 7 {
		t.Fatalf("parses within TTL after Refresh = %d, want 7", parses)
	}
	if got := callerTargetWeight(afterRefresh, "caller.go"); got != 5 {
		t.Fatalf("caller.go weight after Refresh = %v, want 5", got)
	}
}

func TestIndexInvalidateBypassesPersistentSnapshotTTL(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()

	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir, RefreshTTL: time.Hour})
	if err != nil {
		t.Fatalf("NewIndex first returned error: %v", err)
	}
	first, err := idx1.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	idx1.Close()

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
	Target()
}
`)
	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir, RefreshTTL: time.Hour})
	if err != nil {
		t.Fatalf("NewIndex second returned error: %v", err)
	}
	defer idx2.Close()
	parses := 0
	idx2.onParse = func(string) { parses++ }
	stale, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("fresh-TTL Neighborhood returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("fresh-TTL parses = %d, want 0", parses)
	}
	if !reflect.DeepEqual(stale, first) {
		t.Fatalf("fresh-TTL response should reuse persisted snapshot\n got: %#v\nwant: %#v", stale, first)
	}

	idx2.Invalidate()
	got, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("post-Invalidate Neighborhood returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("parses after Invalidate = %d, want 1", parses)
	}
	if weight := callerTargetWeight(got, "caller.go"); weight != 4 {
		t.Fatalf("caller.go weight after Invalidate = %v, want 4", weight)
	}
}

func TestIndexCorruptSnapshotFallsBack(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()

	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex first returned error: %v", err)
	}
	first, err := idx1.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	snapshotPath := idx1.snapshots.path
	idx1.Close()
	removePerFileCacheEntries(t, cacheDir)
	if err := os.WriteFile(snapshotPath, []byte("not a gob snapshot"), 0o644); err != nil {
		t.Fatalf("corrupt snapshot write: %v", err)
	}

	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex second returned error: %v", err)
	}
	parses := 0
	idx2.onParse = func(string) { parses++ }
	got, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("fallback Neighborhood returned error: %v", err)
	}
	if parses != 4 {
		t.Fatalf("fallback parses = %d, want 4", parses)
	}
	if !containsWarning(got.Warnings, "snapshot load") {
		t.Fatalf("fallback warnings missing snapshot load error: %v", got.Warnings)
	}
	if !reflect.DeepEqual(got.Items, first.Items) || !reflect.DeepEqual(got.TargetFiles, first.TargetFiles) {
		t.Fatalf("fallback response mismatch\n got: %#v\nwant: %#v", got, first)
	}
	idx2.Close()

	idx3, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex third returned error: %v", err)
	}
	defer idx3.Close()
	removePerFileCacheEntries(t, cacheDir)
	parses = 0
	idx3.onParse = func(string) { parses++ }
	third, err := idx3.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("third Neighborhood returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("third parses = %d, want 0 after snapshot rewrite", parses)
	}
	if containsWarning(third.Warnings, "snapshot load") {
		t.Fatalf("rewritten snapshot should not retain load warning: %v", third.Warnings)
	}
	if !reflect.DeepEqual(third.Items, first.Items) {
		t.Fatalf("rewritten snapshot response mismatch\n got: %#v\nwant: %#v", third, first)
	}
}

func TestIndexRefreshPersistsSnapshot(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()
	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex first returned error: %v", err)
	}
	if _, err := idx1.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("first Neighborhood returned error: %v", err)
	}
	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
	Target()
}
`)
	parses := 0
	idx1.onParse = func(string) { parses++ }
	if err := idx1.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("Refresh parses = %d, want 1", parses)
	}
	idx1.Close()

	removePerFileCacheEntries(t, cacheDir)
	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex second returned error: %v", err)
	}
	defer idx2.Close()
	parses = 0
	idx2.onParse = func(string) { parses++ }
	got, err := idx2.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("second Neighborhood returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("second parses = %d, want 0 from Refresh-persisted snapshot", parses)
	}
	if weight := callerTargetWeight(got, "caller.go"); weight != 4 {
		t.Fatalf("caller.go weight = %v, want 4", weight)
	}
}

func TestIndexSnapshotIdentityIsolation(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	otherRoot := writeQueryFixture(t)
	cacheDir := t.TempDir()

	base, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex base returned error: %v", err)
	}
	basePath := base.snapshots.path
	base.Close()
	if basePath == "" {
		t.Fatal("expected snapshot path")
	}

	variants := []struct {
		name string
		root string
		opts IndexOptions
	}{
		{name: "other root", root: otherRoot, opts: IndexOptions{CacheDir: cacheDir}},
		{name: "max file size", root: root, opts: IndexOptions{CacheDir: cacheDir, MaxFileSize: 1024}},
		{name: "ignore dirs", root: root, opts: IndexOptions{CacheDir: cacheDir, IgnoreDirs: []string{"vendor"}}},
		{name: "detailed warnings", root: root, opts: IndexOptions{CacheDir: cacheDir, DetailedWarnings: true}},
		{name: "query override", root: root, opts: IndexOptions{CacheDir: cacheDir, QueryOverrideDir: t.TempDir()}},
	}
	for _, tc := range variants {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			idx, err := NewIndex(tc.root, tc.opts)
			if err != nil {
				t.Fatalf("NewIndex returned error: %v", err)
			}
			defer idx.Close()
			if idx.snapshots.path == basePath {
				t.Fatalf("snapshot path %q collides with base config", idx.snapshots.path)
			}
		})
	}
}

func removePerFileCacheEntries(t *testing.T, cacheDir string) {
	t.Helper()
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(cacheDir, entry.Name())); err != nil {
			t.Fatalf("remove cache entry %q: %v", entry.Name(), err)
		}
	}
}

func callerTargetWeight(resp model.NeighborhoodResponse, file string) float64 {
	for _, item := range resp.Items {
		if item.Direction == model.NeighborCaller && item.File == file && item.Symbol == "Target" {
			return item.Weight
		}
	}
	return 0
}

func TestIndexNeighborhoodContextCancellation(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Neighborhood(ctx, root, "Target", 1, 10000); !errors.Is(err, context.Canceled) {
		t.Fatalf("stateless Neighborhood error = %v, want context.Canceled", err)
	}
	if _, err := idx.Neighborhood(ctx, "Target", 1, 10000); !errors.Is(err, context.Canceled) {
		t.Fatalf("Index.Neighborhood error = %v, want context.Canceled", err)
	}
}

func TestIndexFootprintAndCacheMaxBytes(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()
	idx, err := NewIndex(root, IndexOptions{CacheDir: cacheDir, CacheMaxBytes: 4096})
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	defer idx.Close()
	if idx.store == nil || idx.store.MaxBytes() != 4096 {
		t.Fatalf("cache store max bytes = %v, want 4096", idx.store)
	}
	if err := idx.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got := idx.FileCount(); got == 0 {
		t.Fatal("FileCount = 0 after Refresh")
	}
	if got := idx.FootprintBytes(); got <= 0 {
		t.Fatalf("FootprintBytes = %d, want > 0", got)
	}
}
