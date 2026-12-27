package repomap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

func TestFileEmbeddingProviderConceptQueryAndHybridFusion(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "billing", "charge.go"), "package billing\n\nfunc ChargeCustomer() {}\n")
	embeddings := EmbeddingIndex{
		Version: "1", Dimensions: 2,
		Entries: []EmbeddingEntry{
			{File: "billing/charge.go", Symbol: "ChargeCustomer", Line: 3, Kind: model.SearchMatchSymbol, TagKind: model.KindDef, Vector: []float64{1, 0}},
			{File: "billing/refund.go", Vector: []float64{0, 1}},
		},
	}
	raw, err := json.Marshal(embeddings)
	if err != nil {
		t.Fatalf("marshal embeddings: %v", err)
	}
	path := filepath.Join(root, "embeddings.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write embeddings: %v", err)
	}

	// Simulate an offline/local model producing a concept query vector that
	// shares no lexical tokens with the indexed symbol.
	provider, err := LoadFileEmbeddingProvider(path, QueryEmbedderFunc(func(context.Context, string) ([]float64, error) {
		return []float64{1, 0}, nil
	}))
	if err != nil {
		t.Fatalf("LoadFileEmbeddingProvider: %v", err)
	}
	idx, err := NewIndex(root, IndexOptions{SemanticProvider: provider})
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	defer idx.Close()

	resp, err := idx.SearchSymbolsWithMode(context.Background(), "collect money from customer", 10000, false, model.SearchModeHybrid)
	if err != nil {
		t.Fatalf("hybrid search: %v", err)
	}
	found := false
	for _, item := range resp.Items {
		if item.File == "billing/charge.go" && item.Symbol == "ChargeCustomer" {
			found = true
		}
	}
	if !found {
		t.Fatalf("hybrid search did not include file-backed embedding hit: %+v", resp.Items)
	}
}

func TestHashQueryEmbedderAndDimensionValidation(t *testing.T) {
	t.Parallel()

	vec, err := (HashQueryEmbedder{}).EmbedQuery(context.Background(), "tenant cache")
	if err != nil || len(vec) != vectorDimensions {
		t.Fatalf("HashQueryEmbedder vector len=%d err=%v", len(vec), err)
	}
	if _, err := NewFileEmbeddingProvider(EmbeddingIndex{Entries: []EmbeddingEntry{
		{File: "a.go", Vector: []float64{1, 0}},
		{File: "b.go", Vector: []float64{1}},
	}}, nil); err == nil {
		t.Fatal("expected dimension mismatch error")
	}
}
