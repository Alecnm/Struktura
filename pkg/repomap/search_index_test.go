package repomap

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

func TestTokenizeSearchTextIdentifierAndPathForms(t *testing.T) {
	t.Parallel()

	cases := map[string][]string{
		"TenantCache":                  {"tenant", "cache"},
		"tenant_cache":                 {"tenant", "cache"},
		"tenant-cache":                 {"tenant", "cache"},
		"HTTPServerConfig":             {"http", "server", "config"},
		"packages/ui/FlashMessage.vue": {"packages", "ui", "flash", "message", "vue"},
		"123abc":                       {"123abc"},
	}
	for input, want := range cases {
		if got := tokenizeSearchText(input); !reflect.DeepEqual(got, want) {
			t.Fatalf("tokenizeSearchText(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestBM25LexicalSearchRanksExactAndTokenMatches(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "inventory", "tenant_cache.go"), "package inventory\n\ntype TenantCache struct{}\n\nfunc (c *TenantCache) RefreshCache() {}\n")
	writeFile(t, filepath.Join(root, "inventory", "cache.go"), "package inventory\n\ntype Cache struct{}\n\nfunc (c *Cache) Refresh() {}\n")

	exact, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root: root, Query: "TenantCache", TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("exact search error: %v", err)
	}
	if len(exact.Items) == 0 || exact.Items[0].Symbol != "TenantCache" {
		t.Fatalf("exact search top = %#v, want TenantCache", exact.Items)
	}

	tokenized, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root: root, Query: "cache refresh", TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("tokenized search error: %v", err)
	}
	if len(tokenized.Items) == 0 {
		t.Fatal("tokenized search returned no items")
	}
	foundRefreshCache, foundRefresh := false, false
	for _, item := range tokenized.Items {
		if item.Symbol == "RefreshCache" && item.File == "inventory/tenant_cache.go" {
			foundRefreshCache = true
		}
		if item.Symbol == "Refresh" && item.File == "inventory/cache.go" {
			foundRefresh = true
		}
	}
	if !foundRefreshCache || !foundRefresh {
		t.Fatalf("tokenized search missing expected matches: %#v", tokenized.Items)
	}
}

func TestPersistentSearchIndexSnapshotReusesIndex(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	cacheDir := t.TempDir()
	idx1, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex first: %v", err)
	}
	if _, err := idx1.Neighborhood(context.Background(), "Target", 1, 10000); err != nil {
		t.Fatalf("warm snapshot: %v", err)
	}
	idx1.Close()

	removePerFileCacheEntries(t, cacheDir)
	idx2, err := NewIndex(root, IndexOptions{CacheDir: cacheDir})
	if err != nil {
		t.Fatalf("NewIndex second: %v", err)
	}
	defer idx2.Close()
	parses := 0
	idx2.onParse = func(string) { parses++ }
	got, err := idx2.SearchSymbolsWithMode(context.Background(), "target cache", 10000, true, model.SearchModeLexical)
	if err != nil {
		t.Fatalf("persistent search: %v", err)
	}
	if parses != 0 {
		t.Fatalf("persistent search parses = %d, want 0", parses)
	}
	if len(got.Items) == 0 || got.Items[0].Symbol != "Target" {
		t.Fatalf("unexpected persistent search results: %#v", got.Items)
	}
	// Vector search should reuse the lazily built vector cache after the first call.
	if _, err := idx2.SearchSymbolsWithMode(context.Background(), "target", 10000, false, model.SearchModeVector); err != nil {
		t.Fatalf("vector search: %v", err)
	}
	idx2.mu.Lock()
	searchIdx := idx2.searchCache
	vectorsReady := searchIdx != nil && searchIdx.vectorsReady
	idx2.mu.Unlock()
	if !vectorsReady {
		t.Fatal("expected vector cache to be built and retained")
	}
}
