package repomap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/model"
)

func TestSearchSymbolsMatchesSymbolsFilesAndReferences(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	resp, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "target",
		TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("SearchSymbolsWithRequest returned error: %v", err)
	}
	if resp.Query != "target" || resp.Truncated {
		t.Fatalf("unexpected response envelope: %#v", resp)
	}
	if resp.TokenCount <= 0 || resp.TokenCount > 10000 {
		t.Fatalf("TokenCount = %d, want in (0, 10000]", resp.TokenCount)
	}
	if len(resp.Items) == 0 {
		t.Fatal("expected search items")
	}
	if resp.Items[0].Kind != model.SearchMatchSymbol || resp.Items[0].Symbol != "Target" || resp.Items[0].File != "target.go" {
		t.Fatalf("first item = %#v, want exact Target symbol match", resp.Items[0])
	}

	foundFile := false
	foundDef := false
	for _, item := range resp.Items {
		if item.Kind == model.SearchMatchFile && item.File == "target.go" {
			foundFile = true
		}
		if item.Kind == model.SearchMatchSymbol && item.Symbol == "Target" && item.TagKind == model.KindDef && item.File == "target.go" {
			foundDef = true
		}
		if item.TagKind == model.KindRef {
			t.Fatalf("default search should omit references: %#v", item)
		}
	}
	if !foundFile || !foundDef {
		t.Fatalf("search results missing file/def matches: %#v", resp.Items)
	}

	withRefs, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:              root,
		Query:             "Target",
		TokenBudget:       10000,
		IncludeReferences: true,
	})
	if err != nil {
		t.Fatalf("SearchSymbolsWithRequest with refs returned error: %v", err)
	}
	foundRef := false
	for _, item := range withRefs.Items {
		if item.Kind == model.SearchMatchSymbol && item.TagKind == model.KindRef && item.File == "caller.go" && item.Symbol == "Target" {
			foundRef = true
		}
	}
	if !foundRef {
		t.Fatalf("IncludeReferences=true missing caller.go Target ref: %#v", withRefs.Items)
	}

	repeat, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:              root,
		Query:             "Target",
		TokenBudget:       10000,
		IncludeReferences: true,
	})
	if err != nil {
		t.Fatalf("repeat SearchSymbolsWithRequest returned error: %v", err)
	}
	if !reflect.DeepEqual(withRefs, repeat) {
		t.Fatalf("search output is not deterministic\nfirst:  %#v\nrepeat: %#v", withRefs, repeat)
	}

	none, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "NoSuchThing-xyz",
		TokenBudget: 1000,
	})
	if err != nil {
		t.Fatalf("no-match search returned error: %v", err)
	}
	if len(none.Items) != 0 || none.Truncated || none.TokenCount != 0 {
		t.Fatalf("no-match response = %#v, want empty zero response", none)
	}
}

func TestSearchSymbolsVectorModeMultiWordAndTypo(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "inventory", "tenant_cache.go"), "package inventory\n\ntype TenantCache struct{}\n\nfunc (c *TenantCache) Refresh() {}\n")
	writeFile(t, filepath.Join(root, "inventory", "order_repository.go"), "package inventory\n\ntype OrderRepository struct{}\n\nfunc (r *OrderRepository) SaveOrder() {}\n")
	writeFile(t, filepath.Join(root, "inventory", "session_store.go"), "package inventory\n\ntype SessionStore struct{}\n\nfunc (s *SessionStore) SaveSession() {}\n")

	lexical, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "tenant cache",
		TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("lexical SearchSymbolsWithRequest returned error: %v", err)
	}
	if len(lexical.Items) == 0 || lexical.Items[0].Symbol != "TenantCache" {
		t.Fatalf("expected tokenized lexical search to rank TenantCache first, got %#v", lexical.Items)
	}

	vector, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "tenant cache",
		TokenBudget: 10000,
		Mode:        model.SearchModeVector,
	})
	if err != nil {
		t.Fatalf("vector SearchSymbolsWithRequest returned error: %v", err)
	}
	if vector.Mode != model.SearchModeVector || len(vector.Items) == 0 {
		t.Fatalf("expected vector matches for multi-word query, got %#v", vector)
	}
	foundTenant := false
	for _, item := range vector.Items {
		if item.File == "inventory/tenant_cache.go" {
			foundTenant = true
			if item.Score <= 0 {
				t.Fatalf("expected positive score for vector item: %#v", item)
			}
		}
	}
	if !foundTenant {
		t.Fatalf("vector result missing tenant_cache.go: %#v", vector.Items)
	}

	typo, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "tennat",
		TokenBudget: 10000,
		Mode:        model.SearchModeVector,
	})
	if err != nil {
		t.Fatalf("typo vector SearchSymbolsWithRequest returned error: %v", err)
	}
	foundTypo := false
	for _, item := range typo.Items {
		if item.File == "inventory/tenant_cache.go" || item.Symbol == "TenantCache" {
			foundTypo = true
		}
	}
	if !foundTypo {
		t.Fatalf("typo vector search missing tenant cache: %#v", typo.Items)
	}

	repeat, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "tenant cache",
		TokenBudget: 10000,
		Mode:        model.SearchModeVector,
	})
	if err != nil {
		t.Fatalf("repeat vector search returned error: %v", err)
	}
	if !reflect.DeepEqual(vector, repeat) {
		t.Fatalf("vector search not deterministic\nfirst:  %#v\nrepeat: %#v", vector, repeat)
	}

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	indexed, err := idx.SearchSymbolsWithMode(context.Background(), "tenant cache", 10000, false, model.SearchModeVector)
	if err != nil {
		t.Fatalf("Index.SearchSymbolsWithMode returned error: %v", err)
	}
	if !reflect.DeepEqual(indexed, vector) {
		t.Fatalf("index vector search mismatch\n got: %#v\nwant: %#v", indexed, vector)
	}
}

func TestSearchSymbolsVectorBudgetAndModeValidation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for i := 0; i < 8; i++ {
		name := filepath.Join(root, "pkg", "cache_store_"+string(rune('a'+i))+".go")
		writeFile(t, name, "package pkg\n\ntype CacheStore"+string(rune('A'+i))+" struct{}\n\nfunc (c *CacheStore"+string(rune('A'+i))+") Save() {}\n")
	}
	full, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "cache store",
		TokenBudget: 10000,
		Mode:        model.SearchModeVector,
	})
	if err != nil {
		t.Fatalf("full vector search returned error: %v", err)
	}
	if len(full.Items) < 4 {
		t.Fatalf("expected multiple vector items, got %#v", full.Items)
	}
	budget := full.TokenCount / 2
	if budget < 1 {
		budget = 1
	}
	limited, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "cache store",
		TokenBudget: budget,
		Mode:        model.SearchModeVector,
	})
	if err != nil {
		t.Fatalf("limited vector search returned error: %v", err)
	}
	if !limited.Truncated || limited.TokenCount > budget {
		t.Fatalf("limited vector response = truncated:%t tokens:%d budget:%d", limited.Truncated, limited.TokenCount, budget)
	}
	if !reflect.DeepEqual(limited.Items, full.Items[:len(limited.Items)]) {
		t.Fatal("limited vector items are not a deterministic prefix")
	}

	_, err = SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:        root,
		Query:       "cache",
		TokenBudget: 100,
		Mode:        model.SearchMode("bogus"),
	})
	var modeErr *InvalidSearchModeError
	if !errors.As(err, &modeErr) {
		t.Fatalf("expected InvalidSearchModeError, got %T: %v", err, err)
	}
}

func TestSearchSymbolsValidationAndTokenBudget(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	full, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:              root,
		Query:             "Target",
		TokenBudget:       10000,
		IncludeReferences: true,
	})
	if err != nil {
		t.Fatalf("full search returned error: %v", err)
	}
	if len(full.Items) < 2 {
		t.Fatalf("expected multiple search items, got %#v", full.Items)
	}

	budget := full.TokenCount / 2
	if budget < 1 {
		budget = 1
	}
	limited, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:              root,
		Query:             "Target",
		TokenBudget:       budget,
		IncludeReferences: true,
	})
	if err != nil {
		t.Fatalf("limited search returned error: %v", err)
	}
	if !limited.Truncated {
		t.Fatalf("expected Truncated=true for budget %d (full=%d)", budget, full.TokenCount)
	}
	if limited.TokenCount > budget {
		t.Fatalf("TokenCount = %d exceeds budget %d", limited.TokenCount, budget)
	}
	if len(limited.Items) >= len(full.Items) {
		t.Fatalf("limited items = %d, want fewer than full %d", len(limited.Items), len(full.Items))
	}
	if !reflect.DeepEqual(limited.Items, full.Items[:len(limited.Items)]) {
		t.Fatalf("limited items are not a deterministic prefix of full results")
	}

	t.Run("empty query", func(t *testing.T) {
		_, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
			Root:        root,
			Query:       "   ",
			TokenBudget: 100,
		})
		var queryErr *InvalidSearchQueryError
		if !errors.As(err, &queryErr) {
			t.Fatalf("expected InvalidSearchQueryError, got %T: %v", err, err)
		}
	})

	t.Run("non-positive budget", func(t *testing.T) {
		_, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
			Root:        root,
			Query:       "Target",
			TokenBudget: 0,
		})
		var budgetErr *InvalidTokenBudgetError
		if !errors.As(err, &budgetErr) {
			t.Fatalf("expected InvalidTokenBudgetError, got %T: %v", err, err)
		}
	})
}

func TestSearchSymbolsContainmentAndSizeCaps(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	outside := filepath.Join(t.TempDir(), "secret.go")
	writeFile(t, outside, "package main\nfunc SecretOutside() {}\n")
	writeSymlink(t, outside, filepath.Join(root, "secret_link.go"))
	writeFile(t, filepath.Join(root, "big.go"), "package main\nfunc BigSymbol() {}\n"+strings.Repeat("// padding\n", 32))

	ctx := context.Background()
	outsideResp, err := SearchSymbolsWithRequest(ctx, model.SearchSymbolsRequest{
		Root:        root,
		Query:       "SecretOutside",
		TokenBudget: 1000,
	})
	if err != nil {
		t.Fatalf("outside search returned error: %v", err)
	}
	if len(outsideResp.Items) != 0 {
		t.Fatalf("outside symlink leaked into search: %#v", outsideResp.Items)
	}
	if !containsWarning(outsideResp.Warnings, "outside root") {
		t.Fatalf("outside search warnings missing containment failure: %v", outsideResp.Warnings)
	}

	bigResp, err := SearchSymbolsWithRequest(ctx, model.SearchSymbolsRequest{
		Root:        root,
		Query:       "BigSymbol",
		TokenBudget: 1000,
		MaxFileSize: 256,
	})
	if err != nil {
		t.Fatalf("size-limited search returned error: %v", err)
	}
	if len(bigResp.Items) != 0 {
		t.Fatalf("oversized file leaked into search: %#v", bigResp.Items)
	}
	if !containsWarning(bigResp.Warnings, "exceeds limit 256") {
		t.Fatalf("size-limited search warnings missing size failure: %v", bigResp.Warnings)
	}
}

func TestFileOutlineWithRequest(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	resp, err := FileOutlineWithRequest(context.Background(), model.FileOutlineRequest{
		Root:        root,
		File:        "target.go",
		TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("FileOutlineWithRequest returned error: %v", err)
	}
	if resp.File != "target.go" || resp.Truncated {
		t.Fatalf("unexpected outline envelope: %#v", resp)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("target.go outline items = %d, want 1: %#v", len(resp.Items), resp.Items)
	}
	item := resp.Items[0]
	if item.Kind != model.KindDef || item.Symbol != "Target" || item.Line != 3 || item.EndLine != 5 {
		t.Fatalf("outline item = %#v, want Target def lines 3-5", item)
	}
	if resp.TokenCount <= 0 || resp.TokenCount > 10000 {
		t.Fatalf("TokenCount = %d, want in (0, 10000]", resp.TokenCount)
	}

	writeFile(t, filepath.Join(root, "store.go"), `package main

type Store interface {
	Save()
}

type Disk struct{}

func (d *Disk) Save() {}
`)
	complex, err := FileOutline(context.Background(), root, "store.go", 10000)
	if err != nil {
		t.Fatalf("complex FileOutline returned error: %v", err)
	}
	foundDiskSave := false
	foundInterfaceSave := false
	for _, item := range complex.Items {
		if item.Symbol == "Save" && item.Receiver == "Disk" && !item.Interface {
			foundDiskSave = true
		}
		if item.Symbol == "Save" && item.Receiver == "Store" && item.Interface {
			foundInterfaceSave = true
		}
	}
	if !foundDiskSave || !foundInterfaceSave {
		t.Fatalf("outline missing receiver/interface metadata: %#v", complex.Items)
	}

	writeFile(t, filepath.Join(root, "empty.go"), "package main\n\n// only a comment\n")
	empty, err := FileOutline(context.Background(), root, "empty.go", 1000)
	if err != nil {
		t.Fatalf("empty FileOutline returned error: %v", err)
	}
	if len(empty.Items) != 0 || empty.Truncated || empty.TokenCount != 0 {
		t.Fatalf("empty outline = %#v, want empty zero response", empty)
	}

	var many strings.Builder
	many.WriteString("package main\n")
	for i := 0; i < 12; i++ {
		many.WriteString("\nfunc Generated")
		many.WriteByte(byte('A' + i))
		many.WriteString("() {}\n")
	}
	writeFile(t, filepath.Join(root, "many.go"), many.String())
	full, err := FileOutline(context.Background(), root, "many.go", 10000)
	if err != nil {
		t.Fatalf("many FileOutline returned error: %v", err)
	}
	if len(full.Items) != 12 {
		t.Fatalf("many outline items = %d, want 12", len(full.Items))
	}
	budget := full.TokenCount / 2
	if budget < 1 {
		budget = 1
	}
	limited, err := FileOutline(context.Background(), root, "many.go", budget)
	if err != nil {
		t.Fatalf("limited FileOutline returned error: %v", err)
	}
	if !limited.Truncated || limited.TokenCount > budget {
		t.Fatalf("limited outline = truncated:%t tokens:%d budget:%d", limited.Truncated, limited.TokenCount, budget)
	}
	if !reflect.DeepEqual(limited.Items, full.Items[:len(limited.Items)]) {
		t.Fatal("limited outline is not a deterministic prefix of full outline")
	}
}

func TestFileOutlineErrorsAndCaps(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	outside := filepath.Join(t.TempDir(), "secret.go")
	writeFile(t, outside, "package main\nfunc Secret() {}\n")
	writeSymlink(t, outside, filepath.Join(root, "link.go"))
	writeFile(t, filepath.Join(root, "big.go"), "package main\nfunc Big() {}\n"+strings.Repeat("// padding\n", 64))

	ctx := context.Background()
	t.Run("empty file", func(t *testing.T) {
		_, err := FileOutlineWithRequest(ctx, model.FileOutlineRequest{Root: root, File: " ", TokenBudget: 100})
		var outlineErr *InvalidOutlineFileError
		if !errors.As(err, &outlineErr) {
			t.Fatalf("expected InvalidOutlineFileError, got %T: %v", err, err)
		}
	})
	t.Run("non-positive budget", func(t *testing.T) {
		_, err := FileOutlineWithRequest(ctx, model.FileOutlineRequest{Root: root, File: "target.go", TokenBudget: 0})
		var budgetErr *InvalidTokenBudgetError
		if !errors.As(err, &budgetErr) {
			t.Fatalf("expected InvalidTokenBudgetError, got %T: %v", err, err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if _, err := FileOutline(ctx, root, "missing.go", 100); err == nil {
			t.Fatal("expected error for missing file")
		}
	})
	t.Run("outside symlink", func(t *testing.T) {
		_, err := FileOutline(ctx, root, "link.go", 100)
		var outsideErr *containment.OutsideRootError
		if !errors.As(err, &outsideErr) {
			t.Fatalf("expected OutsideRootError, got %T: %v", err, err)
		}
	})
	t.Run("oversized file", func(t *testing.T) {
		_, err := FileOutlineWithRequest(ctx, model.FileOutlineRequest{
			Root:        root,
			File:        "big.go",
			TokenBudget: 100,
			MaxFileSize: 128,
		})
		var tooLargeErr *containment.FileTooLargeError
		if !errors.As(err, &tooLargeErr) {
			t.Fatalf("expected FileTooLargeError, got %T: %v", err, err)
		}
	})
}

func TestIndexSearchAndOutlineMatchStateless(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	wantSearch, err := SearchSymbolsWithRequest(context.Background(), model.SearchSymbolsRequest{
		Root:              root,
		Query:             "Caller",
		TokenBudget:       10000,
		IncludeReferences: true,
	})
	if err != nil {
		t.Fatalf("stateless search returned error: %v", err)
	}
	gotSearch, err := idx.SearchSymbols(context.Background(), "Caller", 10000, true)
	if err != nil {
		t.Fatalf("Index.SearchSymbols returned error: %v", err)
	}
	if !reflect.DeepEqual(gotSearch, wantSearch) {
		t.Fatalf("Index.SearchSymbols mismatch\n got: %#v\nwant: %#v", gotSearch, wantSearch)
	}

	wantOutline, err := FileOutline(context.Background(), root, "target.go", 10000)
	if err != nil {
		t.Fatalf("stateless FileOutline returned error: %v", err)
	}
	gotOutline, err := idx.FileOutline(context.Background(), "target.go", 10000)
	if err != nil {
		t.Fatalf("Index.FileOutline returned error: %v", err)
	}
	if !reflect.DeepEqual(gotOutline, wantOutline) {
		t.Fatalf("Index.FileOutline mismatch\n got: %#v\nwant: %#v", gotOutline, wantOutline)
	}

	writeFile(t, filepath.Join(root, "target.go"), `package main

func Target() {
	Helper()
}

func Extra() {}
`)
	updated, err := idx.FileOutline(context.Background(), "target.go", 10000)
	if err != nil {
		t.Fatalf("updated Index.FileOutline returned error: %v", err)
	}
	foundExtra := false
	for _, item := range updated.Items {
		if item.Symbol == "Extra" {
			foundExtra = true
		}
	}
	if !foundExtra {
		t.Fatalf("updated outline missing Extra definition: %#v", updated.Items)
	}
	statelessUpdated, err := FileOutline(context.Background(), root, "target.go", 10000)
	if err != nil {
		t.Fatalf("stateless updated FileOutline returned error: %v", err)
	}
	if !reflect.DeepEqual(updated, statelessUpdated) {
		t.Fatalf("updated Index.FileOutline mismatch\n got: %#v\nwant: %#v", updated, statelessUpdated)
	}
}

func TestSearchSymbolsIndexValidation(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	var queryErr *InvalidSearchQueryError
	if _, err := idx.SearchSymbols(context.Background(), " ", 100, false); !errors.As(err, &queryErr) {
		t.Fatalf("expected InvalidSearchQueryError, got %v", err)
	}
	var budgetErr *InvalidTokenBudgetError
	if _, err := idx.SearchSymbols(context.Background(), "Target", 0, false); !errors.As(err, &budgetErr) {
		t.Fatalf("expected InvalidTokenBudgetError, got %v", err)
	}
	var outlineErr *InvalidOutlineFileError
	if _, err := idx.FileOutline(context.Background(), "", 100); !errors.As(err, &outlineErr) {
		t.Fatalf("expected InvalidOutlineFileError, got %v", err)
	}
	if _, err := idx.FileOutline(context.Background(), "target.go", 0); !errors.As(err, &budgetErr) {
		t.Fatalf("expected InvalidTokenBudgetError, got %v", err)
	}
}

func TestFileOutlineOutsideSymlinkIndex(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	outside := filepath.Join(t.TempDir(), "secret.go")
	writeFile(t, outside, "package main\nfunc SecretIndex() {}\n")
	writeSymlink(t, outside, filepath.Join(root, "link.go"))
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	_, err = idx.FileOutline(context.Background(), "link.go", 100)
	var outsideErr *containment.OutsideRootError
	if !errors.As(err, &outsideErr) {
		t.Fatalf("expected OutsideRootError, got %T: %v", err, err)
	}
}

func TestSearchSymbolsIndexReflectsEdits(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	if _, err := idx.SearchSymbols(context.Background(), "Target", 10000, false); err != nil {
		t.Fatalf("warm-up search returned error: %v", err)
	}
	writeFile(t, filepath.Join(root, "new.go"), "package main\n\nfunc NewlyAdded() {}\n")
	resp, err := idx.SearchSymbols(context.Background(), "NewlyAdded", 10000, false)
	if err != nil {
		t.Fatalf("post-edit search returned error: %v", err)
	}
	found := false
	for _, item := range resp.Items {
		if item.Kind == model.SearchMatchSymbol && item.Symbol == "NewlyAdded" {
			found = true
		}
	}
	if !found {
		t.Fatalf("post-edit search missing NewlyAdded: %#v", resp.Items)
	}
}

func TestFileOutlineMissingFileDoesNotLeakOutsideContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Main() {}\n")
	if _, err := os.Stat(filepath.Join(root, "nope.go")); err == nil {
		t.Fatal("unexpected nope.go exists")
	}
	if _, err := FileOutline(context.Background(), root, "nope.go", 100); err == nil {
		t.Fatal("expected error for missing outline file")
	}
}
