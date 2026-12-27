package repomap

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

func TestIndexRefreshPathsUpdatesOnlyRequestedFiles(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	if _, err := idx.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("initial Neighborhood returned error: %v", err)
	}
	parses := 0
	idx.onParse = func(string) { parses++ }

	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
	Target()
}
`)
	if err := idx.RefreshPaths(context.Background(), []string{"caller.go"}); err != nil {
		t.Fatalf("RefreshPaths caller returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("parses after single-file refresh = %d, want 1", parses)
	}
	got, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("post-refresh Neighborhood returned error: %v", err)
	}
	if parses != 1 {
		t.Fatalf("Neighborhood after RefreshPaths reparsed files: parses=%d", parses)
	}
	if weight := callerTargetWeight(got, "caller.go"); weight != 4 {
		t.Fatalf("caller.go weight = %v, want 4", weight)
	}

	writeFile(t, filepath.Join(root, "extra.go"), "package main\n\nfunc Extra() {\n\tTarget()\n}\n")
	if err := idx.RefreshPaths(context.Background(), []string{"extra.go"}); err != nil {
		t.Fatalf("RefreshPaths add returned error: %v", err)
	}
	if parses != 2 {
		t.Fatalf("parses after adding file = %d, want 2", parses)
	}
	got, err = idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after add returned error: %v", err)
	}
	foundExtra := false
	for _, item := range got.Items {
		if item.Direction == "caller" && item.File == "extra.go" && item.Symbol == "Target" {
			foundExtra = true
		}
	}
	if !foundExtra {
		t.Fatalf("added file missing from neighborhood: %+v", got.Items)
	}

	if err := os.Remove(filepath.Join(root, "extra.go")); err != nil {
		t.Fatalf("remove extra.go: %v", err)
	}
	if err := idx.RefreshPaths(context.Background(), []string{"extra.go"}); err != nil {
		t.Fatalf("RefreshPaths delete returned error: %v", err)
	}
	got, err = idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood after delete returned error: %v", err)
	}
	for _, item := range got.Items {
		if item.File == "extra.go" {
			t.Fatalf("deleted file still present in neighborhood: %+v", got.Items)
		}
	}
}

func TestIndexRefreshPathsRejectsOutsideRoot(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	for _, bad := range []string{"", " ", "../outside.go", filepath.Join(t.TempDir(), "outside.go")} {
		if err := idx.RefreshPaths(context.Background(), []string{bad}); err == nil {
			t.Fatalf("RefreshPaths(%q) returned nil error, want error", bad)
		}
	}
}

func TestIndexRefreshPathsPersistsSearchSnapshot(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()
	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex first returned error: %v", err)
	}
	first, err := idx1.SearchSymbolsWithMode(context.Background(), "Target", 2000, true, "lexical")
	if err != nil {
		t.Fatalf("first search returned error: %v", err)
	}
	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
	Target()
}
`)
	if err := idx1.RefreshPaths(context.Background(), []string{"caller.go"}); err != nil {
		t.Fatalf("RefreshPaths returned error: %v", err)
	}
	updated, err := idx1.SearchSymbolsWithMode(context.Background(), "Target", 2000, true, "lexical")
	if err != nil {
		t.Fatalf("updated search returned error: %v", err)
	}
	if len(updated.Items) < len(first.Items) || !hasSearchFile(updated.Items, "caller.go") {
		t.Fatalf("updated search missing caller.go or shrank: first=%d updated=%#v", len(first.Items), updated.Items)
	}
	idx1.Close()

	removePerFileCacheEntries(t, cacheDir)
	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex second returned error: %v", err)
	}
	defer idx2.Close()
	parses := 0
	idx2.onParse = func(string) { parses++ }
	reloaded, err := idx2.SearchSymbolsWithMode(context.Background(), "Target", 2000, true, "lexical")
	if err != nil {
		t.Fatalf("reloaded search returned error: %v", err)
	}
	if parses != 0 {
		t.Fatalf("reloaded persistent search parses = %d, want 0", parses)
	}
	if !reflect.DeepEqual(reloaded.Items, updated.Items) {
		t.Fatalf("reloaded search mismatch\n got: %#v\nwant: %#v", reloaded.Items, updated.Items)
	}
}

func hasSearchFile(items []model.SearchItem, file string) bool {
	for _, item := range items {
		if item.File == file {
			return true
		}
	}
	return false
}
