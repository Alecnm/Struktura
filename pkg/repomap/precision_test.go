package repomap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

func TestPrecisionSidecarAddsExactEdgesWithConfidence(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target.go"), "package main\n\nfunc Target() {}\n")
	writeFile(t, filepath.Join(root, "precision_caller.go"), "package main\n\nfunc PrecisionCaller() {\n\tTarget()\n}\n")
	writeFile(t, filepath.Join(root, "heuristic_caller.go"), "package main\n\nfunc HeuristicCaller() {\n\tTarget()\n}\n")

	precisionDir := filepath.Join(root, ".struktura")
	if err := os.MkdirAll(precisionDir, 0o755); err != nil {
		t.Fatalf("mkdir precision dir: %v", err)
	}
	precision := PrecisionIndex{
		Version: "1",
		References: []PrecisionReference{
			{File: "precision_caller.go", Line: 4, Symbol: "Target", TargetFile: "target.go", Weight: 2},
		},
	}
	raw, err := json.Marshal(precision)
	if err != nil {
		t.Fatalf("marshal precision index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(precisionDir, "precision.json"), raw, 0o644); err != nil {
		t.Fatalf("write precision index: %v", err)
	}

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	resp, err := idx.Neighborhood(context.Background(), "Target", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood returned error: %v", err)
	}
	foundExact := false
	for _, item := range resp.Items {
		if item.Direction == model.NeighborCaller && item.File == "precision_caller.go" && item.Symbol == "Target" {
			if item.Confidence != "exact" {
				t.Fatalf("precision caller confidence = %q, want exact; item=%+v", item.Confidence, item)
			}
			foundExact = true
		}
	}
	if !foundExact {
		t.Fatalf("precision caller missing from neighborhood: %+v", resp.Items)
	}
	foundHeuristic := false
	for _, item := range resp.Items {
		if item.Direction == model.NeighborCaller && item.File == "heuristic_caller.go" && item.Symbol == "Target" {
			if item.Confidence != "inferred" {
				t.Fatalf("heuristic caller confidence = %q, want inferred", item.Confidence)
			}
			foundHeuristic = true
		}
	}
	if !foundHeuristic {
		t.Fatalf("heuristic caller missing from neighborhood: %+v", resp.Items)
	}

	// Weighted/hinted graph rebuild must retain precision edges and confidence.
	hinted, err := idx.NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root: root, Target: "Target", Hops: 1, TokenBudget: 10000,
		ChangedFiles: []string{"precision_caller.go"},
	})
	if err != nil {
		t.Fatalf("hinted Neighborhood returned error: %v", err)
	}
	stillExact := false
	for _, item := range hinted.Items {
		if item.File == "precision_caller.go" && item.Symbol == "Target" && item.Confidence == "exact" {
			stillExact = true
		}
	}
	if !stillExact {
		t.Fatalf("hinted neighborhood lost exact confidence: %+v", hinted.Items)
	}
}

func TestPrecisionSidecarExplicitPathValidation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Main() {}\n")
	if _, err := NewIndex(root, IndexOptions{PrecisionIndexPath: "missing.json"}); err == nil {
		t.Fatal("expected error for missing explicit precision index")
	}
	badPath := filepath.Join(root, "bad.json")
	writeFile(t, badPath, "{not json")
	if _, err := NewIndex(root, IndexOptions{PrecisionIndexPath: badPath}); err == nil {
		t.Fatal("expected error for invalid precision index JSON")
	}
}
