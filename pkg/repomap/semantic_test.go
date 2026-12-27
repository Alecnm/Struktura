package repomap

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

type fakeSemanticProvider struct {
	items []model.SearchItem
	err   error
}

func (p fakeSemanticProvider) Search(context.Context, string, int) ([]model.SearchItem, error) {
	return p.items, p.err
}

func TestHybridSearchFusesLocalModesAndProvider(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "inventory", "tenant_cache.go"), "package inventory\n\ntype TenantCache struct{}\n")

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	local, err := idx.SearchSymbolsWithMode(context.Background(), "tenant cache", 10000, false, model.SearchModeHybrid)
	if err != nil {
		t.Fatalf("local hybrid search returned error: %v", err)
	}
	if local.Mode != model.SearchModeHybrid || len(local.Items) == 0 || local.Items[0].Symbol != "TenantCache" {
		t.Fatalf("unexpected local hybrid results: %+v", local)
	}

	provider := fakeSemanticProvider{items: []model.SearchItem{{
		Kind: model.SearchMatchSymbol, File: "generated/semantic.go", Line: 7, Symbol: "SemanticGem", TagKind: model.KindDef, Score: 0.95,
	}}}
	providerIdx, err := NewIndex(root, IndexOptions{SemanticProvider: provider})
	if err != nil {
		t.Fatalf("NewIndex provider returned error: %v", err)
	}
	defer providerIdx.Close()
	got, err := providerIdx.SearchSymbolsWithMode(context.Background(), "unmatched-query-zzz", 10000, false, model.SearchModeHybrid)
	if err != nil {
		t.Fatalf("provider hybrid search returned error: %v", err)
	}
	found := false
	for _, item := range got.Items {
		if item.Symbol == "SemanticGem" {
			found = true
		}
	}
	if !found {
		t.Fatalf("hybrid search missing semantic provider item: %+v", got.Items)
	}
}

func TestHybridSearchProviderErrorDegradesWithWarning(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc Target() {}\n")
	idx, err := NewIndex(root, IndexOptions{SemanticProvider: fakeSemanticProvider{err: errors.New("provider down")}})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	resp, err := idx.SearchSymbolsWithMode(context.Background(), "Target", 10000, false, model.SearchModeHybrid)
	if err != nil {
		t.Fatalf("hybrid search returned error: %v", err)
	}
	if len(resp.Items) == 0 {
		t.Fatal("expected local matches despite provider error")
	}
	if !containsWarning(resp.Warnings, "semantic provider") {
		t.Fatalf("warnings missing provider error: %v", resp.Warnings)
	}
}
