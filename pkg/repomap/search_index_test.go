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

func TestNaturalLanguageSearchFiltersMetaTermsAndBoostsIdentifiers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pkg", "calc", "service.go"), `package calc

type Service struct{}

func (s *Service) CalculateTotal(items []int) int { return 0 }
func getIsVoidable() bool { return true }
`)
	writeFile(t, filepath.Join(root, "unrelated", "name.go"), `package unrelated

func name() string { return "" }
func file() string { return "" }
func symbol() string { return "" }
`)

	resp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "Explain how Service calculates total. Name the relevant files and key symbols with repository-relative paths.",
		TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("natural language search error: %v", err)
	}
	if len(resp.Items) == 0 {
		t.Fatal("natural language search returned no items")
	}
	if resp.Items[0].Symbol == "name" || resp.Items[0].Symbol == "file" || resp.Items[0].Symbol == "symbol" {
		t.Fatalf("meta instruction word outranked code symbols: %#v", resp.Items[:min(5, len(resp.Items))])
	}
	foundTotal := false
	for _, item := range resp.Items[:min(10, len(resp.Items))] {
		if item.Symbol == "CalculateTotal" && item.File == "pkg/calc/service.go" {
			foundTotal = true
			break
		}
	}
	if !foundTotal {
		t.Fatalf("CalculateTotal missing from top results: %#v", resp.Items[:min(10, len(resp.Items))])
	}

	identifierResp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "Explain Ticket::getIsVoidable logic in the legacy Ticket model.",
		TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("identifier search error: %v", err)
	}
	if len(identifierResp.Items) == 0 || identifierResp.Items[0].Symbol != "getIsVoidable" {
		t.Fatalf("identifier in long query did not rank first: %#v", identifierResp.Items[:min(5, len(identifierResp.Items))])
	}

	nameResp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root: root, Query: "name", TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("single stopword query error: %v", err)
	}
	if len(nameResp.Items) == 0 || nameResp.Items[0].Symbol != "name" {
		t.Fatalf("single-word query should fall back to its token: %#v", nameResp.Items[:min(5, len(nameResp.Items))])
	}
}

func TestSearchPenalizesTestFilesAndRewardsCoLocatedSymbols(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "aaa_test.go"), "package fixture\n\nfunc CalcTotal() {}\n")
	writeFile(t, filepath.Join(root, "src", "calc.go"), "package fixture\n\nfunc CalcTotal() {}\n\nfunc CalcTotalFast() {}\n\nfunc Helper() {}\n")

	resp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root: root, Query: "CalcTotal", TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("search error: %v", err)
	}
	if len(resp.Items) == 0 {
		t.Fatal("search returned no items")
	}
	if resp.Items[0].File != "src/calc.go" || resp.Items[0].Symbol != "CalcTotal" {
		t.Fatalf("production definition did not outrank test duplicate: %#v", resp.Items[:min(5, len(resp.Items))])
	}
}

func TestSearchDeprioritizesAuxiliaryFilesUnlessRequested(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "src", "release.go"), "package release\n\nfunc ReleaseWindow() {}\n")
	writeFile(t, filepath.Join(root, "docs", "README.md"), "# Release Window\n\nDeployment notes.\n")
	writeFile(t, filepath.Join(root, "config", "app.json"), "{\n  \"release_window\": \"02:00\"\n}\n")

	codeResp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root: root, Query: "release window", TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("code search error: %v", err)
	}
	if len(codeResp.Items) == 0 || codeResp.Items[0].File != "src/release.go" {
		t.Fatalf("code result did not outrank auxiliary files: %#v", codeResp.Items[:min(6, len(codeResp.Items))])
	}

	docResp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root: root, Query: "release window docs json config", TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("doc search error: %v", err)
	}
	foundAuxiliary := false
	for _, item := range docResp.Items[:min(10, len(docResp.Items))] {
		if item.File == "docs/README.md" || item.File == "config/app.json" {
			foundAuxiliary = true
			break
		}
	}
	if !foundAuxiliary {
		t.Fatalf("explicit docs/config query did not include auxiliary files: %#v", docResp.Items[:min(10, len(docResp.Items))])
	}
}
