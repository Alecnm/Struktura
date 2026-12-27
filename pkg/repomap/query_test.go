package repomap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/model"
)

func writeQueryFixture(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target.go"), `package main

func Target() {
	Helper()
}
`)
	writeFile(t, filepath.Join(root, "caller.go"), `package main

func Caller() {
	Target()
	Target()
}
`)
	writeFile(t, filepath.Join(root, "caller2.go"), `package main

func Caller2() {
	Caller()
}
`)
	writeFile(t, filepath.Join(root, "helper.go"), `package main

func Helper() {}
`)
	return root
}

func TestNeighborhoodSymbolTarget(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)

	t.Run("OneHopCallersAndCallees", func(t *testing.T) {
		resp, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
		if err != nil {
			t.Fatalf("Neighborhood returned error: %v", err)
		}
		if !reflect.DeepEqual(resp.TargetFiles, []string{"target.go"}) {
			t.Fatalf("TargetFiles = %v, want [target.go]", resp.TargetFiles)
		}
		if len(resp.Items) != 2 {
			t.Fatalf("len(Items) = %d, want 2: %+v", len(resp.Items), resp.Items)
		}
		if resp.Truncated {
			t.Fatalf("Truncated = true, want false")
		}

		first := resp.Items[0]
		if first.Direction != model.NeighborCaller || first.File != "caller.go" || first.Symbol != "Target" || first.Line != 4 || first.Weight != 2 || first.Hops != 1 {
			t.Fatalf("first item = %+v, want caller.go:4 Target caller weight=2 hops=1", first)
		}
		second := resp.Items[1]
		if second.Direction != model.NeighborCallee || second.File != "helper.go" || second.Symbol != "Helper" || second.Line != 4 || second.Weight != 1 || second.Hops != 1 {
			t.Fatalf("second item = %+v, want helper.go:4 Helper callee weight=1 hops=1", second)
		}
		if resp.TokenCount <= 0 {
			t.Fatalf("TokenCount = %d, want > 0", resp.TokenCount)
		}
	})

	t.Run("TwoHopsAddsCallerOfCaller", func(t *testing.T) {
		oneHop, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
		if err != nil {
			t.Fatalf("one-hop Neighborhood returned error: %v", err)
		}
		twoHop, err := Neighborhood(context.Background(), root, "Target", 2, 10000)
		if err != nil {
			t.Fatalf("two-hop Neighborhood returned error: %v", err)
		}
		if len(twoHop.Items) <= len(oneHop.Items) {
			t.Fatalf("two-hop items = %d, want more than one-hop %d", len(twoHop.Items), len(oneHop.Items))
		}

		found := false
		for _, item := range twoHop.Items {
			if item.File == "caller2.go" && item.Symbol == "Caller" && item.Direction == model.NeighborCaller {
				if item.Hops != 2 {
					t.Fatalf("caller2 item Hops = %d, want 2", item.Hops)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("two-hop neighborhood missing caller2 caller item: %+v", twoHop.Items)
		}
	})

	t.Run("DeterministicAcrossCalls", func(t *testing.T) {
		first, err := Neighborhood(context.Background(), root, "Target", 2, 10000)
		if err != nil {
			t.Fatalf("first Neighborhood returned error: %v", err)
		}
		second, err := Neighborhood(context.Background(), root, "Target", 2, 10000)
		if err != nil {
			t.Fatalf("second Neighborhood returned error: %v", err)
		}
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("Neighborhood result is not deterministic\nfirst:  %+v\nsecond: %+v", first, second)
		}
	})
}

func TestNeighborhoodFileTarget(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	resp, err := Neighborhood(context.Background(), root, "target.go", 1, 10000)
	if err != nil {
		t.Fatalf("Neighborhood returned error: %v", err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2: %+v", len(resp.Items), resp.Items)
	}

	wantDirections := map[string]model.NeighborDirection{}
	for _, item := range resp.Items {
		wantDirections[item.File] = item.Direction
	}
	if wantDirections["caller.go"] != model.NeighborCaller {
		t.Fatalf("caller.go direction = %q, want caller", wantDirections["caller.go"])
	}
	if wantDirections["helper.go"] != model.NeighborDependency {
		t.Fatalf("helper.go direction = %q, want dependency", wantDirections["helper.go"])
	}
}

func TestNeighborhoodQualifiedSymbolTarget(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "target.go"), "package a\n\nfunc Target() {\n\tHelperA()\n}\n")
	writeFile(t, filepath.Join(root, "a", "caller.go"), "package a\n\nfunc CallerA() {\n\tTarget()\n}\n")
	writeFile(t, filepath.Join(root, "a", "helper.go"), "package a\n\nfunc HelperA() {}\n")
	writeFile(t, filepath.Join(root, "b", "target.go"), "package b\n\nfunc Target() {\n\tHelperB()\n}\n")
	writeFile(t, filepath.Join(root, "b", "caller.go"), "package b\n\nfunc CallerB() {\n\tTarget()\n}\n")
	writeFile(t, filepath.Join(root, "b", "helper.go"), "package b\n\nfunc HelperB() {}\n")

	unqualified, err := Neighborhood(context.Background(), root, "Target", 1, 10000)
	if err != nil {
		t.Fatalf("unqualified Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(unqualified.TargetFiles, []string{"a/target.go", "b/target.go"}) {
		t.Fatalf("unqualified TargetFiles = %v, want both files", unqualified.TargetFiles)
	}

	qualified, err := Neighborhood(context.Background(), root, "a/target.go:Target", 1, 10000)
	if err != nil {
		t.Fatalf("qualified Neighborhood returned error: %v", err)
	}
	if !reflect.DeepEqual(qualified.TargetFiles, []string{"a/target.go"}) {
		t.Fatalf("qualified TargetFiles = %v, want [a/target.go]", qualified.TargetFiles)
	}
	if qualified.Target != "a/target.go:Target" {
		t.Fatalf("qualified Target = %q", qualified.Target)
	}
	foundCaller := false
	foundCallee := false
	for _, item := range qualified.Items {
		if strings.HasPrefix(item.File, "b/") {
			t.Fatalf("qualified target leaked b package item: %+v", qualified.Items)
		}
		if item.Direction == model.NeighborCaller && item.File == "a/caller.go" && item.Symbol == "Target" {
			foundCaller = true
		}
		if item.Direction == model.NeighborCallee && item.File == "a/helper.go" && item.Symbol == "HelperA" {
			foundCallee = true
		}
	}
	if !foundCaller || !foundCallee {
		t.Fatalf("qualified items missing expected caller/callee: %+v", qualified.Items)
	}

	for _, target := range []string{"missing.go:Target", "a/target.go:Missing"} {
		_, err := Neighborhood(context.Background(), root, target, 1, 10000)
		var notFound *TargetNotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("Neighborhood(%q) error = %T %v, want TargetNotFoundError", target, err, err)
		}
	}
}

func TestNeighborhoodErrors(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	tests := []struct {
		name        string
		target      string
		hops        int
		tokenBudget int
		check       func(error) bool
	}{
		{
			name:        "hops too small",
			target:      "Target",
			hops:        0,
			tokenBudget: 100,
			check: func(err error) bool {
				var target *InvalidHopsError
				return errors.As(err, &target)
			},
		},
		{
			name:        "hops too large",
			target:      "Target",
			hops:        3,
			tokenBudget: 100,
			check: func(err error) bool {
				var target *InvalidHopsError
				return errors.As(err, &target)
			},
		},
		{
			name:        "non-positive token budget",
			target:      "Target",
			hops:        1,
			tokenBudget: 0,
			check: func(err error) bool {
				var target *InvalidTokenBudgetError
				return errors.As(err, &target)
			},
		},
		{
			name:        "missing target",
			target:      "MissingSymbol",
			hops:        1,
			tokenBudget: 100,
			check: func(err error) bool {
				var target *TargetNotFoundError
				return errors.As(err, &target)
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Neighborhood(context.Background(), root, tc.target, tc.hops, tc.tokenBudget)
			if err == nil {
				t.Fatalf("expected error")
			}
			if !tc.check(err) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
		})
	}
}

func TestNeighborhoodTokenBudget(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)
	budgets := []int{1, 5, 10000}
	for _, budget := range budgets {
		budget := budget
		t.Run("budget="+strconv.Itoa(budget), func(t *testing.T) {
			t.Parallel()
			resp, err := Neighborhood(context.Background(), root, "Target", 2, budget)
			if err != nil {
				t.Fatalf("Neighborhood returned error: %v", err)
			}
			if resp.TokenCount > budget {
				t.Fatalf("TokenCount = %d exceeds budget %d", resp.TokenCount, budget)
			}
			if budget >= 10000 && resp.Truncated {
				t.Fatalf("Truncated = true for large budget")
			}
			if budget == 1 && !resp.Truncated {
				t.Fatalf("Truncated = false for tiny budget")
			}
			if len(resp.Items) == 0 && resp.TokenCount != 0 {
				t.Fatalf("empty items with non-zero TokenCount %d", resp.TokenCount)
			}
		})
	}
}

func TestSymbolBody(t *testing.T) {
	t.Parallel()

	root := writeQueryFixture(t)

	t.Run("ExactDefinitionRange", func(t *testing.T) {
		resp, err := SymbolBody(context.Background(), root, "target.go", "Target", 0)
		if err != nil {
			t.Fatalf("SymbolBody returned error: %v", err)
		}
		if resp.StartLine != 3 || resp.EndLine != 5 {
			t.Fatalf("range = %d-%d, want 3-5", resp.StartLine, resp.EndLine)
		}
		want := []string{"func Target() {", "\tHelper()", "}"}
		if !reflect.DeepEqual(resp.Lines, want) {
			t.Fatalf("Lines = %#v, want %#v", resp.Lines, want)
		}
		if resp.Truncated {
			t.Fatalf("Truncated = true, want false")
		}
		if resp.TokenCount <= 0 {
			t.Fatalf("TokenCount = %d, want > 0", resp.TokenCount)
		}
	})

	t.Run("MaxLinesTruncatesBody", func(t *testing.T) {
		resp, err := SymbolBody(context.Background(), root, "target.go", "Target", 2)
		if err != nil {
			t.Fatalf("SymbolBody returned error: %v", err)
		}
		if resp.StartLine != 3 || resp.EndLine != 4 {
			t.Fatalf("range = %d-%d, want 3-4", resp.StartLine, resp.EndLine)
		}
		if len(resp.Lines) != 2 || !resp.Truncated {
			t.Fatalf("Lines=%#v Truncated=%v, want 2 lines and truncated", resp.Lines, resp.Truncated)
		}
	})

	t.Run("MissingSymbolReturnsTypedError", func(t *testing.T) {
		_, err := SymbolBody(context.Background(), root, "target.go", "Missing", 0)
		var notFound *SymbolNotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("expected SymbolNotFoundError, got %T: %v", err, err)
		}
	})

	t.Run("RejectsSymlinkOutsideRoot", func(t *testing.T) {
		root := t.TempDir()
		outside := filepath.Join(t.TempDir(), "secret.go")
		writeFile(t, outside, "package main\nfunc Secret() {}\n")
		if err := os.Symlink(outside, filepath.Join(root, "linked.go")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		_, err := SymbolBody(context.Background(), root, "linked.go", "Secret", 0)
		var outsideErr *containment.OutsideRootError
		if !errors.As(err, &outsideErr) {
			t.Fatalf("expected OutsideRootError, got %T: %v", err, err)
		}
	})

	t.Run("RejectsOversizedFile", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "big.go")
		writeFile(t, path, "package main\nfunc Big() {}\n")
		if err := os.Truncate(path, containment.DefaultMaxReadSize+1); err != nil {
			t.Fatalf("truncate: %v", err)
		}
		_, err := SymbolBody(context.Background(), root, "big.go", "Big", 0)
		var largeErr *containment.FileTooLargeError
		if !errors.As(err, &largeErr) {
			t.Fatalf("expected FileTooLargeError, got %T: %v", err, err)
		}
	})
}
