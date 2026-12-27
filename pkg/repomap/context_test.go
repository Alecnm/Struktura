package repomap

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

func writeContextFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"helper.go":      "package main\n\nfunc Helper() {}\n",
		"target.go":      "package main\n\nfunc Target() {\n\tHelper()\n}\n",
		"caller.go":      "package main\n\nfunc Caller() {\n\tTarget()\n}\n",
		"caller_test.go": "package main\n\nimport \"testing\"\n\nfunc TestCaller(t *testing.T) {\n\tTarget()\n}\n",
	}
	for name, content := range files {
		writeFile(t, filepath.Join(root, name), content)
	}
	return root
}

func TestBuildContextBudgetedPackAndDeterminism(t *testing.T) {
	t.Parallel()

	root := writeContextFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	req := model.BuildContextRequest{
		Root:        root,
		Query:       "Target",
		TokenBudget: 600,
		DetailLevel: "outline",
	}
	first, err := idx.BuildContext(context.Background(), req)
	if err != nil {
		t.Fatalf("BuildContext returned error: %v", err)
	}
	if first.TokenCount <= 0 || first.TokenCount > req.TokenBudget {
		t.Fatalf("TokenCount = %d, want in (0, %d]", first.TokenCount, req.TokenBudget)
	}
	if len(first.Items) == 0 {
		t.Fatal("expected context items")
	}
	foundSymbol, foundNeighborhood, foundTest := false, false, false
	for _, item := range first.Items {
		switch item.Kind {
		case "symbol":
			if item.Symbol == "Target" {
				foundSymbol = true
			}
		case "neighborhood":
			foundNeighborhood = true
		case "test":
			foundTest = true
		}
	}
	if !foundSymbol || !foundNeighborhood || !foundTest {
		t.Fatalf("context missing expected item kinds: %+v", first.Items)
	}

	repeat, err := idx.BuildContext(context.Background(), req)
	if err != nil {
		t.Fatalf("repeat BuildContext returned error: %v", err)
	}
	if !reflect.DeepEqual(first, repeat) {
		t.Fatalf("BuildContext output is not deterministic\nfirst: %#v\nrepeat: %#v", first, repeat)
	}

	body, err := idx.BuildContext(context.Background(), model.BuildContextRequest{
		Root:        root,
		Targets:     []string{"Target"},
		TokenBudget: 2000,
		DetailLevel: "body",
	})
	if err != nil {
		t.Fatalf("body BuildContext returned error: %v", err)
	}
	foundBody := false
	for _, item := range body.Items {
		if item.Kind == "symbol" && item.Symbol == "Target" && strings.Contains(item.Text, "func Target()") {
			foundBody = true
		}
	}
	if !foundBody {
		t.Fatalf("body context missing Target body: %+v", body.Items)
	}

	tight, err := idx.BuildContext(context.Background(), model.BuildContextRequest{
		Root:        root,
		Query:       "Target",
		TokenBudget: 1,
	})
	if err != nil {
		t.Fatalf("tight BuildContext returned error: %v", err)
	}
	if tight.TokenCount > 1 {
		t.Fatalf("tight TokenCount = %d, want <= 1", tight.TokenCount)
	}
	if len(tight.Items) > 0 && !tight.Truncated {
		t.Fatal("tight context with items should be truncated")
	}
}

func TestBuildContextValidation(t *testing.T) {
	t.Parallel()

	root := writeContextFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	if _, err := idx.BuildContext(context.Background(), model.BuildContextRequest{Root: root, TokenBudget: 0, Query: "Target"}); err == nil {
		t.Fatal("expected non-positive budget error")
	}
	var detailErr *InvalidDetailLevelError
	if _, err := idx.BuildContext(context.Background(), model.BuildContextRequest{Root: root, TokenBudget: 100, Query: "Target", DetailLevel: "bogus"}); !errors.As(err, &detailErr) {
		t.Fatalf("expected InvalidDetailLevelError, got %v", err)
	}
	if _, err := idx.BuildContext(context.Background(), model.BuildContextRequest{Root: root, TokenBudget: 100}); err == nil {
		t.Fatal("expected query-or-targets error")
	}
}

func TestImpactAnalysisFindsCallersTestsAndBudget(t *testing.T) {
	t.Parallel()

	root := writeContextFixture(t)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	resp, err := idx.ImpactAnalysis(context.Background(), model.ImpactAnalysisRequest{
		Root:        root,
		Target:      "Target",
		Hops:        1,
		TokenBudget: 500,
	})
	if err != nil {
		t.Fatalf("ImpactAnalysis returned error: %v", err)
	}
	if resp.TokenCount <= 0 || resp.TokenCount > 500 {
		t.Fatalf("TokenCount = %d, want in (0, 500]", resp.TokenCount)
	}
	foundCaller := false
	for _, item := range resp.Items {
		if item.File == "caller.go" && item.Hops == 1 {
			foundCaller = true
		}
	}
	if !foundCaller {
		t.Fatalf("impact items missing caller.go: %+v", resp.Items)
	}
	if !slicesContains(resp.RelatedTests, "caller_test.go") {
		t.Fatalf("RelatedTests = %v, want caller_test.go", resp.RelatedTests)
	}

	repeat, err := idx.ImpactAnalysis(context.Background(), model.ImpactAnalysisRequest{
		Root: root, Target: "Target", Hops: 1, TokenBudget: 500,
	})
	if err != nil {
		t.Fatalf("repeat ImpactAnalysis returned error: %v", err)
	}
	if !reflect.DeepEqual(resp, repeat) {
		t.Fatalf("ImpactAnalysis output is not deterministic\nfirst: %#v\nrepeat: %#v", resp, repeat)
	}

	tight, err := idx.ImpactAnalysis(context.Background(), model.ImpactAnalysisRequest{
		Root: root, Target: "Target", Hops: 1, TokenBudget: 1,
	})
	if err != nil {
		t.Fatalf("tight ImpactAnalysis returned error: %v", err)
	}
	if tight.TokenCount > 1 {
		t.Fatalf("tight impact TokenCount = %d, want <= 1", tight.TokenCount)
	}
	if len(tight.Items) > 0 && !tight.Truncated {
		t.Fatal("tight impact with items should be truncated")
	}
}

func slicesContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestBuildContextExpandsNeighborSymbolsAndDiverseAnchors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target.go"), `package main

func Target() {
	Helper()
}
`)
	writeFile(t, filepath.Join(root, "helper.go"), `package main

func Helper() {}
`)
	writeFile(t, filepath.Join(root, "duplicate_test.go"), `package main

func TestTarget() { Target() }
`)

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	defer idx.Close()
	resp, err := idx.BuildContext(context.Background(), model.BuildContextRequest{
		Root: root, Query: "Explain Target and Helper", TokenBudget: 1200, DetailLevel: "outline",
	})
	if err != nil {
		t.Fatalf("BuildContext: %v", err)
	}
	foundHelper := false
	for _, item := range resp.Items {
		if item.File == "helper.go" && item.Symbol == "Helper" {
			foundHelper = true
		}
	}
	if !foundHelper {
		t.Fatalf("BuildContext missing neighbor symbol Helper: %+v", resp.Items)
	}
}
