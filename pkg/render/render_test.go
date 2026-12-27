package render

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tsgolang "github.com/alexaandru/go-sitter-forest/go"
	sitter "github.com/alexaandru/go-tree-sitter-bare"

	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/treecontext"
)

var update = flag.Bool("update", false, "regenerate render golden files")

func makeLoader(m map[string][]string) ContentLoader {
	return func(path string) ([]string, error) {
		lines, ok := m[path]
		if !ok {
			return nil, errors.New("missing fixture content")
		}
		return lines, nil
	}
}

type fakeASTProvider struct {
	entries map[string]astEntry
	err     error
	called  map[string]int
}

type astEntry struct {
	root sitter.Node
	src  []byte
	tree *sitter.Tree
}

func (p *fakeASTProvider) GetAST(relPath string) (sitter.Node, []byte, error) {
	if p.called == nil {
		p.called = make(map[string]int)
	}
	p.called[relPath]++
	if p.err != nil {
		return sitter.Node{}, nil, p.err
	}
	entry, ok := p.entries[relPath]
	if !ok {
		return sitter.Node{}, nil, nil
	}
	return entry.root, entry.src, nil
}

func parseGoTree(t *testing.T, src []byte) (*sitter.Tree, sitter.Node) {
	t.Helper()
	p := sitter.NewParser()
	if !p.SetLanguage(sitter.NewLanguage(tsgolang.GetLanguage())) {
		t.Fatal("SetLanguage returned false")
	}
	tree, err := p.ParseString(context.Background(), nil, src)
	if err != nil || tree == nil {
		t.Fatalf("parse failed: %v", err)
	}
	root := tree.RootNode()
	if root.IsNull() {
		tree.Close()
		t.Fatal("parse returned null root")
	}
	return tree, root
}

func TestRenderEmptyRanks(t *testing.T) {
	t.Parallel()

	files := []parser.FileResult{{Path: "x.go", Tags: []model.Tag{{Line: 1}}}}
	loader := makeLoader(map[string][]string{"x.go": {"line1"}})

	tests := []struct {
		name  string
		input RenderInput
	}{
		{name: "nil ranks", input: RenderInput{Ranks: nil, Files: files, Loader: loader}},
		{name: "empty ranks", input: RenderInput{Ranks: map[string]float64{}, Files: files, Loader: loader}},
		{name: "none intersect", input: RenderInput{Ranks: map[string]float64{"y.go": 1}, Files: files, Loader: loader}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Render(tc.input)
			if err != nil {
				t.Fatalf("Render returned error: %v", err)
			}
			if got != "(no map)" {
				t.Fatalf("Render output got %q, want %q", got, "(no map)")
			}
		})
	}
}

func TestRenderSingleFileAndTag(t *testing.T) {
	t.Parallel()

	input := RenderInput{
		Ranks: map[string]float64{"pkg/foo.go": 0.08421234},
		Files: []parser.FileResult{{
			Path: "pkg/foo.go",
			Tags: []model.Tag{{Line: 2}},
		}},
		Loader: makeLoader(map[string][]string{"pkg/foo.go": {"package foo", "func Bar() {}"}}),
	}

	got, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if !strings.Contains(got, "pkg/foo.go  (rank: 0.0842)\n") {
		t.Fatalf("missing exact header format in output:\n%s", got)
	}
	if !strings.Contains(got, "func Bar() {}\n") {
		t.Fatalf("missing rendered line-of-interest in output:\n%s", got)
	}
}

func TestRenderGapLogic(t *testing.T) {
	t.Parallel()

	baseLines := []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"}
	baseInput := func(lines []int) RenderInput {
		tags := make([]model.Tag, 0, len(lines))
		for _, line := range lines {
			tags = append(tags, model.Tag{Line: line})
		}
		return RenderInput{
			Ranks:  map[string]float64{"x.go": 1},
			Files:  []parser.FileResult{{Path: "x.go", Tags: tags}},
			Loader: makeLoader(map[string][]string{"x.go": baseLines}),
		}
	}

	tests := []struct {
		name       string
		lines      []int
		wantGap    int
		wantSubset []string
	}{
		{name: "3 and 7 inserts gap", lines: []int{3, 7}, wantGap: 1, wantSubset: []string{"L3", "L7"}},
		{name: "4 and 5 no gap", lines: []int{4, 5}, wantGap: 0, wantSubset: []string{"L4", "L5"}},
		{name: "2 3 8 one gap", lines: []int{2, 3, 8}, wantGap: 1, wantSubset: []string{"L2", "L3", "L8"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Render(baseInput(tc.lines))
			if err != nil {
				t.Fatalf("Render returned error: %v", err)
			}

			if c := strings.Count(got, "⋮...\n"); c != tc.wantGap {
				t.Fatalf("gap marker count got %d, want %d\noutput:\n%s", c, tc.wantGap, got)
			}
			for _, piece := range tc.wantSubset {
				if !strings.Contains(got, piece+"\n") {
					t.Fatalf("missing expected line %q\noutput:\n%s", piece, got)
				}
			}
		})
	}
}

func TestRenderTagDeduplication(t *testing.T) {
	t.Parallel()

	loader := makeLoader(map[string][]string{"x.go": {"L1", "L2", "L3", "L4", "L5", "L6", "L7"}})

	t.Run("same line appears once", func(t *testing.T) {
		input := RenderInput{
			Ranks:  map[string]float64{"x.go": 1},
			Files:  []parser.FileResult{{Path: "x.go", Tags: []model.Tag{{Line: 7}, {Line: 7}, {Line: 7}}}},
			Loader: loader,
		}
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if c := strings.Count(got, "L7\n"); c != 1 {
			t.Fatalf("dedupe failed: L7 count got %d, want 1\noutput:\n%s", c, got)
		}
	})

	t.Run("3 3 7 7 dedupe with gap", func(t *testing.T) {
		input := RenderInput{
			Ranks:  map[string]float64{"x.go": 1},
			Files:  []parser.FileResult{{Path: "x.go", Tags: []model.Tag{{Line: 3}, {Line: 3}, {Line: 7}, {Line: 7}}}},
			Loader: loader,
		}
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if c := strings.Count(got, "L3\n"); c != 1 {
			t.Fatalf("L3 dedupe failed: got %d\noutput:\n%s", c, got)
		}
		if c := strings.Count(got, "L7\n"); c != 1 {
			t.Fatalf("L7 dedupe failed: got %d\noutput:\n%s", c, got)
		}
		if c := strings.Count(got, "⋮...\n"); c != 1 {
			t.Fatalf("gap count got %d, want 1\noutput:\n%s", c, got)
		}
	})
}

func TestRenderMultiFileRankOrder(t *testing.T) {
	t.Parallel()

	loader := makeLoader(map[string][]string{
		"a.go": {"A1"},
		"b.go": {"B1"},
		"c.go": {"C1"},
		"z.go": {"Z1"},
	})

	t.Run("rank descending", func(t *testing.T) {
		input := RenderInput{
			Ranks:  map[string]float64{"a.go": 0.1, "b.go": 0.5, "c.go": 0.3},
			Files:  []parser.FileResult{{Path: "a.go", Tags: []model.Tag{{Line: 1}}}, {Path: "b.go", Tags: []model.Tag{{Line: 1}}}, {Path: "c.go", Tags: []model.Tag{{Line: 1}}}},
			Loader: loader,
		}
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		ib := strings.Index(got, "b.go  (rank:")
		ic := strings.Index(got, "c.go  (rank:")
		ia := strings.Index(got, "a.go  (rank:")
		if !(ib >= 0 && ic >= 0 && ia >= 0 && ib < ic && ic < ia) {
			t.Fatalf("unexpected file order (want b,c,a)\noutput:\n%s", got)
		}
	})

	t.Run("tie breaks path asc", func(t *testing.T) {
		input := RenderInput{
			Ranks:  map[string]float64{"z.go": 0.2, "a.go": 0.2},
			Files:  []parser.FileResult{{Path: "z.go", Tags: []model.Tag{{Line: 1}}}, {Path: "a.go", Tags: []model.Tag{{Line: 1}}}},
			Loader: loader,
		}
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		ia := strings.Index(got, "a.go  (rank:")
		iz := strings.Index(got, "z.go  (rank:")
		if !(ia >= 0 && iz >= 0 && ia < iz) {
			t.Fatalf("unexpected tie order (want a,z)\noutput:\n%s", got)
		}
	})
}

func TestRenderMaxFiles(t *testing.T) {
	t.Parallel()

	files := []parser.FileResult{
		{Path: "1.go", Tags: []model.Tag{{Line: 1}}},
		{Path: "2.go", Tags: []model.Tag{{Line: 1}}},
		{Path: "3.go", Tags: []model.Tag{{Line: 1}}},
		{Path: "4.go", Tags: []model.Tag{{Line: 1}}},
		{Path: "5.go", Tags: []model.Tag{{Line: 1}}},
	}
	ranks := map[string]float64{"1.go": 1, "2.go": 0.8, "3.go": 0.6, "4.go": 0.4, "5.go": 0.2}
	loader := makeLoader(map[string][]string{"1.go": {"1"}, "2.go": {"2"}, "3.go": {"3"}, "4.go": {"4"}, "5.go": {"5"}})

	t.Run("max files 3", func(t *testing.T) {
		r := NewRenderer(RenderOptions{MaxFiles: 3})
		got, err := r.Render(RenderInput{Ranks: ranks, Files: files, Loader: loader})
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if c := strings.Count(got, "  (rank:"); c != 3 {
			t.Fatalf("header count got %d, want 3\noutput:\n%s", c, got)
		}
	})

	t.Run("max files 0 includes all", func(t *testing.T) {
		r := NewRenderer(RenderOptions{MaxFiles: 0})
		got, err := r.Render(RenderInput{Ranks: ranks, Files: files, Loader: loader})
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if c := strings.Count(got, "  (rank:"); c != 5 {
			t.Fatalf("header count got %d, want 5\noutput:\n%s", c, got)
		}
	})
}

func TestRenderFileSeparator(t *testing.T) {
	t.Parallel()

	input := RenderInput{
		Ranks:  map[string]float64{"a.go": 1, "b.go": 0.5},
		Files:  []parser.FileResult{{Path: "a.go", Tags: []model.Tag{{Line: 1}}}, {Path: "b.go", Tags: []model.Tag{{Line: 1}}}},
		Loader: makeLoader(map[string][]string{"a.go": {"A1"}, "b.go": {"B1"}}),
	}

	t.Run("default separator produces blank line", func(t *testing.T) {
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if !strings.Contains(got, "A1\n\nb.go  (rank:") {
			t.Fatalf("expected blank line between sections\noutput:\n%s", got)
		}
	})

	t.Run("custom separator", func(t *testing.T) {
		r := NewRenderer(RenderOptions{FileSeparator: "---\n"})
		got, err := r.Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if !strings.Contains(got, "A1\n---\nb.go  (rank:") {
			t.Fatalf("expected custom separator between sections\noutput:\n%s", got)
		}
	})
}

func TestRenderOutOfRangeLine(t *testing.T) {
	t.Parallel()

	loader := makeLoader(map[string][]string{"x.go": {"L1", "L2", "L3"}})
	tests := []struct {
		name string
		line int
	}{
		{name: "too high", line: 9999},
		{name: "zero", line: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := RenderInput{
				Ranks:  map[string]float64{"x.go": 1},
				Files:  []parser.FileResult{{Path: "x.go", Tags: []model.Tag{{Line: tc.line}}}},
				Loader: loader,
			}
			got, err := Render(input)
			if err != nil {
				t.Fatalf("Render returned error: %v", err)
			}
			if strings.Contains(got, "L1\n") || strings.Contains(got, "L2\n") || strings.Contains(got, "L3\n") {
				t.Fatalf("out-of-range line should render no source lines\noutput:\n%s", got)
			}
		})
	}
}

func TestRenderUnrankedFileOmitted(t *testing.T) {
	t.Parallel()

	input := RenderInput{
		Ranks: map[string]float64{"foo.go": 1},
		Files: []parser.FileResult{
			{Path: "foo.go", Tags: []model.Tag{{Line: 1}}},
			{Path: "bar.go", Tags: []model.Tag{{Line: 1}}},
		},
		Loader: makeLoader(map[string][]string{"foo.go": {"foo"}, "bar.go": {"bar"}}),
	}

	got, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if !strings.Contains(got, "foo.go  (rank:") {
		t.Fatalf("missing ranked file header\noutput:\n%s", got)
	}
	if strings.Contains(got, "bar.go  (rank:") {
		t.Fatalf("unranked file should be omitted\noutput:\n%s", got)
	}
}

func TestRenderLoaderFailure(t *testing.T) {
	t.Parallel()

	loader := func(path string) ([]string, error) {
		if path == "b.go" || path == "a.go" {
			if path == "b.go" {
				return nil, errors.New("boom")
			}
			return []string{"A1"}, nil
		}
		return nil, errors.New("unknown")
	}

	t.Run("one file failure emits warning and continues", func(t *testing.T) {
		input := RenderInput{
			Ranks:  map[string]float64{"a.go": 0.5, "b.go": 0.3},
			Files:  []parser.FileResult{{Path: "a.go", Tags: []model.Tag{{Line: 1}}}, {Path: "b.go", Tags: []model.Tag{{Line: 1}}}},
			Loader: loader,
		}
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if !strings.Contains(got, "a.go  (rank:") || !strings.Contains(got, "A1\n") {
			t.Fatalf("expected normal section for a.go\noutput:\n%s", got)
		}
		if !strings.Contains(got, "b.go  (rank:") || !strings.Contains(got, "# (content unavailable: boom)\n") {
			t.Fatalf("expected warning section for b.go\noutput:\n%s", got)
		}
	})

	t.Run("all files failure still returns map output", func(t *testing.T) {
		allFail := func(path string) ([]string, error) { return nil, errors.New("down") }
		input := RenderInput{
			Ranks:  map[string]float64{"a.go": 0.5, "b.go": 0.3},
			Files:  []parser.FileResult{{Path: "a.go", Tags: []model.Tag{{Line: 1}}}, {Path: "b.go", Tags: []model.Tag{{Line: 1}}}},
			Loader: allFail,
		}
		got, err := Render(input)
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if got == "(no map)" {
			t.Fatalf("all-failed loader should still return structured output, not (no map)")
		}
		if c := strings.Count(got, "# (content unavailable: down)"); c != 2 {
			t.Fatalf("warning count got %d, want 2\noutput:\n%s", c, got)
		}
	})
}

func TestRenderDeterminism(t *testing.T) {
	t.Parallel()

	input := RenderInput{
		Ranks: map[string]float64{"c.go": 0.3, "a.go": 0.5, "b.go": 0.3},
		Files: []parser.FileResult{
			{Path: "a.go", Tags: []model.Tag{{Line: 3}, {Line: 1}}},
			{Path: "b.go", Tags: []model.Tag{{Line: 2}}},
			{Path: "c.go", Tags: []model.Tag{{Line: 2}}},
		},
		Loader: makeLoader(map[string][]string{
			"a.go": {"A1", "A2", "A3"},
			"b.go": {"B1", "B2"},
			"c.go": {"C1", "C2"},
		}),
	}

	first, err := Render(input)
	if err != nil {
		t.Fatalf("Render first call error: %v", err)
	}
	second, err := Render(input)
	if err != nil {
		t.Fatalf("Render second call error: %v", err)
	}
	if first != second {
		t.Fatalf("non-deterministic output\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestRenderNoPanic(t *testing.T) {
	t.Parallel()

	t.Run("nil files with ranked path", func(t *testing.T) {
		got, err := Render(RenderInput{Ranks: map[string]float64{"x.go": 0.5}, Files: nil})
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
		if got != "(no map)" {
			t.Fatalf("got %q, want %q", got, "(no map)")
		}
	})

	t.Run("nil ranks with files", func(t *testing.T) {
		_, err := Render(RenderInput{Ranks: nil, Files: []parser.FileResult{{Path: "x.go"}}})
		if err != nil {
			t.Fatalf("Render returned error: %v", err)
		}
	})
}

func TestMultipleRendererInstancesIndependent(t *testing.T) {
	t.Parallel()

	input := RenderInput{
		Ranks:  map[string]float64{"a.go": 0.9, "b.go": 0.7, "c.go": 0.5},
		Files:  []parser.FileResult{{Path: "a.go", Tags: []model.Tag{{Line: 1}}}, {Path: "b.go", Tags: []model.Tag{{Line: 1}}}, {Path: "c.go", Tags: []model.Tag{{Line: 1}}}},
		Loader: makeLoader(map[string][]string{"a.go": {"A"}, "b.go": {"B"}, "c.go": {"C"}}),
	}

	one := NewRenderer(RenderOptions{MaxFiles: 1})
	all := NewRenderer(RenderOptions{MaxFiles: 0})

	oneOut, err := one.Render(input)
	if err != nil {
		t.Fatalf("renderer one returned error: %v", err)
	}
	allOut, err := all.Render(input)
	if err != nil {
		t.Fatalf("renderer all returned error: %v", err)
	}

	if c := strings.Count(oneOut, "  (rank:"); c != 1 {
		t.Fatalf("renderer one sections got %d, want 1\noutput:\n%s", c, oneOut)
	}
	if c := strings.Count(allOut, "  (rank:"); c != 3 {
		t.Fatalf("renderer all sections got %d, want 3\noutput:\n%s", c, allOut)
	}
}

func TestRenderWithASTProvider(t *testing.T) {
	alphaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "alpha.go"))
	betaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "beta.go"))

	alphaSrc, err := os.ReadFile(alphaPath)
	if err != nil {
		t.Fatalf("read alpha fixture: %v", err)
	}
	betaSrc, err := os.ReadFile(betaPath)
	if err != nil {
		t.Fatalf("read beta fixture: %v", err)
	}

	alphaTree, alphaRoot := parseGoTree(t, alphaSrc)
	defer alphaTree.Close()
	betaTree, betaRoot := parseGoTree(t, betaSrc)
	defer betaTree.Close()

	provider := &fakeASTProvider{entries: map[string]astEntry{
		alphaPath: {tree: alphaTree, root: alphaRoot, src: alphaSrc},
		betaPath:  {tree: betaTree, root: betaRoot, src: betaSrc},
	}}

	input := RenderInput{
		Ranks: map[string]float64{alphaPath: 0.9, betaPath: 0.4},
		Files: []parser.FileResult{
			{Path: alphaPath, Tags: []model.Tag{{Line: 7}}},
			{Path: betaPath, Tags: []model.Tag{{Line: 3}}},
		},
		Loader: makeLoader(map[string][]string{
			alphaPath: strings.Split(strings.TrimSuffix(string(alphaSrc), "\n"), "\n"),
			betaPath:  strings.Split(strings.TrimSuffix(string(betaSrc), "\n"), "\n"),
		}),
		Options: RenderOptions{ASTProvider: provider},
	}

	got, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if !strings.Contains(got, "│ package sample\n") {
		t.Fatalf("expected structural package context in AST output:\n%s", got)
	}
	if !strings.Contains(got, "│ func BuildAlpha() Alpha {") {
		t.Fatalf("expected LOI line in AST output:\n%s", got)
	}
}

func TestRenderASTProviderNilFallback(t *testing.T) {
	input := RenderInput{
		Ranks:  map[string]float64{"x.go": 1},
		Files:  []parser.FileResult{{Path: "x.go", Tags: []model.Tag{{Line: 2}}}},
		Loader: makeLoader(map[string][]string{"x.go": {"package x", "func A() {}"}}),
	}

	naive, err := Render(input)
	if err != nil {
		t.Fatalf("Render naive returned error: %v", err)
	}

	withProvider, err := Render(RenderInput{
		Ranks:   input.Ranks,
		Files:   input.Files,
		Loader:  input.Loader,
		Options: RenderOptions{ASTProvider: &fakeASTProvider{}},
	})
	if err != nil {
		t.Fatalf("Render fallback returned error: %v", err)
	}

	if withProvider != naive {
		t.Fatalf("expected AST nil fallback to match naive\nnaive:\n%s\nwithProvider:\n%s", naive, withProvider)
	}
}

func TestRenderASTProviderErrorFallback(t *testing.T) {
	input := RenderInput{
		Ranks:  map[string]float64{"x.go": 1},
		Files:  []parser.FileResult{{Path: "x.go", Tags: []model.Tag{{Line: 2}}}},
		Loader: makeLoader(map[string][]string{"x.go": {"package x", "func A() {}"}}),
	}

	naive, err := Render(input)
	if err != nil {
		t.Fatalf("Render naive returned error: %v", err)
	}

	withProvider, err := Render(RenderInput{
		Ranks:   input.Ranks,
		Files:   input.Files,
		Loader:  input.Loader,
		Options: RenderOptions{ASTProvider: &fakeASTProvider{err: fmt.Errorf("test error")}},
	})
	if err != nil {
		t.Fatalf("Render error fallback returned error: %v", err)
	}

	if withProvider != naive {
		t.Fatalf("expected AST error fallback to match naive\nnaive:\n%s\nwithProvider:\n%s", naive, withProvider)
	}
}

func TestRenderChatFileExcludedWithASTProvider(t *testing.T) {
	alphaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "alpha.go"))
	betaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "beta.go"))

	alphaSrc, err := os.ReadFile(alphaPath)
	if err != nil {
		t.Fatalf("read alpha fixture: %v", err)
	}
	betaSrc, err := os.ReadFile(betaPath)
	if err != nil {
		t.Fatalf("read beta fixture: %v", err)
	}

	alphaTree, alphaRoot := parseGoTree(t, alphaSrc)
	defer alphaTree.Close()
	betaTree, betaRoot := parseGoTree(t, betaSrc)
	defer betaTree.Close()

	provider := &fakeASTProvider{entries: map[string]astEntry{
		alphaPath: {tree: alphaTree, root: alphaRoot, src: alphaSrc},
		betaPath:  {tree: betaTree, root: betaRoot, src: betaSrc},
	}}

	chat := map[string]struct{}{alphaPath: {}}
	input := RenderInput{
		Ranks: map[string]float64{alphaPath: 0.9, betaPath: 0.4},
		Files: []parser.FileResult{
			{Path: alphaPath, Tags: []model.Tag{{Line: 7}}},
			{Path: betaPath, Tags: []model.Tag{{Line: 3}}},
		},
		Loader: makeLoader(map[string][]string{
			alphaPath: strings.Split(strings.TrimSuffix(string(alphaSrc), "\n"), "\n"),
			betaPath:  strings.Split(strings.TrimSuffix(string(betaSrc), "\n"), "\n"),
		}),
		Options:   RenderOptions{ASTProvider: provider},
		ChatFiles: chat,
	}

	got, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if strings.Contains(got, alphaPath) {
		t.Fatalf("expected chat file to be excluded:\n%s", got)
	}
	if provider.called[alphaPath] != 0 {
		t.Fatalf("expected no GetAST calls for excluded chat file")
	}
}

func TestRenderGoldenAST(t *testing.T) {
	fixtureDir := filepath.Join("testdata", "sample")
	goldenPath := filepath.Join(fixtureDir, "sample.ast.golden.txt")

	alphaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "alpha.go"))
	betaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "beta.go"))

	alphaSrc, err := os.ReadFile(alphaPath)
	if err != nil {
		t.Fatalf("read alpha fixture: %v", err)
	}
	betaSrc, err := os.ReadFile(betaPath)
	if err != nil {
		t.Fatalf("read beta fixture: %v", err)
	}

	alphaTree, alphaRoot := parseGoTree(t, alphaSrc)
	defer alphaTree.Close()
	betaTree, betaRoot := parseGoTree(t, betaSrc)
	defer betaTree.Close()

	provider := &fakeASTProvider{entries: map[string]astEntry{
		alphaPath: {tree: alphaTree, root: alphaRoot, src: alphaSrc},
		betaPath:  {tree: betaTree, root: betaRoot, src: betaSrc},
	}}

	loader := func(path string) ([]string, error) {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text := strings.ReplaceAll(string(content), "\r\n", "\n")
		text = strings.TrimSuffix(text, "\n")
		return strings.Split(text, "\n"), nil
	}

	input := RenderInput{
		Ranks: map[string]float64{alphaPath: 0.9, betaPath: 0.4},
		Files: []parser.FileResult{
			{Path: alphaPath, Tags: []model.Tag{{Line: 7}}},
			{Path: betaPath, Tags: []model.Tag{{Line: 3}}},
		},
		Loader:  loader,
		Options: RenderOptions{ASTProvider: provider},
	}

	actual, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if *update {
		if err := os.WriteFile(goldenPath, []byte(actual), 0o644); err != nil {
			t.Fatalf("write golden file %q: %v", goldenPath, err)
		}
		return
	}

	expected, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %q: %v", goldenPath, err)
	}
	if !bytes.Equal(expected, []byte(actual)) {
		t.Fatalf("golden mismatch\n--- expected ---\n%s\n--- actual ---\n%s", expected, actual)
	}
}

func TestRenderDeterminismASTProvider(t *testing.T) {
	alphaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "alpha.go"))
	betaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "beta.go"))

	alphaSrc, err := os.ReadFile(alphaPath)
	if err != nil {
		t.Fatalf("read alpha fixture: %v", err)
	}
	betaSrc, err := os.ReadFile(betaPath)
	if err != nil {
		t.Fatalf("read beta fixture: %v", err)
	}

	alphaTree, alphaRoot := parseGoTree(t, alphaSrc)
	defer alphaTree.Close()
	betaTree, betaRoot := parseGoTree(t, betaSrc)
	defer betaTree.Close()

	provider := &fakeASTProvider{entries: map[string]astEntry{
		alphaPath: {tree: alphaTree, root: alphaRoot, src: alphaSrc},
		betaPath:  {tree: betaTree, root: betaRoot, src: betaSrc},
	}}

	loader := makeLoader(map[string][]string{
		alphaPath: strings.Split(strings.TrimSuffix(string(alphaSrc), "\n"), "\n"),
		betaPath:  strings.Split(strings.TrimSuffix(string(betaSrc), "\n"), "\n"),
	})

	input := RenderInput{
		Ranks: map[string]float64{alphaPath: 0.9, betaPath: 0.4},
		Files: []parser.FileResult{
			{Path: alphaPath, Tags: []model.Tag{{Line: 7}}},
			{Path: betaPath, Tags: []model.Tag{{Line: 3}}},
		},
		Loader:  loader,
		Options: RenderOptions{ASTProvider: provider},
	}

	first, err := Render(input)
	if err != nil {
		t.Fatalf("Render first call returned error: %v", err)
	}
	second, err := Render(input)
	if err != nil {
		t.Fatalf("Render second call returned error: %v", err)
	}

	if first != second {
		t.Fatalf("expected deterministic AST-aware output\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestRenderUsesTreeContextProvider(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\nfunc B() {}\n")
	tree, root := parseGoTree(t, src)
	defer tree.Close()

	base, err := treecontext.NewTreeContext(src, root, treecontext.Config{})
	if err != nil {
		t.Fatalf("NewTreeContext: %v", err)
	}
	provider := &fakeTreeContextProvider{
		fakeASTProvider: &fakeASTProvider{},
		base:            base,
	}
	files := []parser.FileResult{{Path: "a.go", Tags: []model.Tag{{Line: 3}}}}
	loader := makeLoader(map[string][]string{"a.go": strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")})
	input := RenderInput{
		Ranks:   map[string]float64{"a.go": 1},
		Files:   files,
		Loader:  loader,
		Options: RenderOptions{ASTProvider: provider},
	}

	got, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}
	if provider.tcCalls != 1 || provider.getASTCalls != 0 {
		t.Fatalf("provider calls: tc=%d getAST=%d, want 1 and 0", provider.tcCalls, provider.getASTCalls)
	}
	want, err := Render(RenderInput{
		Ranks:  map[string]float64{"a.go": 1},
		Files:  files,
		Loader: loader,
	})
	if err != nil {
		t.Fatalf("fallback Render returned error: %v", err)
	}
	if !strings.Contains(got, "func A() {}") || !strings.Contains(want, "func A() {}") {
		t.Fatalf("unexpected outputs:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

type fakeTreeContextProvider struct {
	*fakeASTProvider
	base        *treecontext.TreeContext
	tcCalls     int
	getASTCalls int
}

func (p *fakeTreeContextProvider) GetTreeContext(string) (*treecontext.TreeContext, error) {
	p.tcCalls++
	return p.base, nil
}

func (p *fakeTreeContextProvider) GetAST(relPath string) (sitter.Node, []byte, error) {
	p.getASTCalls++
	return p.fakeASTProvider.GetAST(relPath)
}

func TestRenderGolden(t *testing.T) {
	fixtureDir := filepath.Join("testdata", "sample")
	goldenPath := filepath.Join(fixtureDir, "sample.golden.txt")

	alphaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "alpha.go"))
	betaPath := filepath.ToSlash(filepath.Join("testdata", "sample", "beta.go"))

	loader := func(path string) ([]string, error) {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text := strings.ReplaceAll(string(content), "\r\n", "\n")
		text = strings.TrimSuffix(text, "\n")
		return strings.Split(text, "\n"), nil
	}

	input := RenderInput{
		Ranks: map[string]float64{alphaPath: 0.9, betaPath: 0.4},
		Files: []parser.FileResult{
			{Path: alphaPath, Tags: []model.Tag{{Line: 3}, {Line: 7}}},
			{Path: betaPath, Tags: []model.Tag{{Line: 3}}},
		},
		Loader: loader,
	}

	actual, err := Render(input)
	if err != nil {
		t.Fatalf("Render returned error: %v", err)
	}

	if *update {
		if err := os.WriteFile(goldenPath, []byte(actual), 0o644); err != nil {
			t.Fatalf("write golden file %q: %v", goldenPath, err)
		}
		return
	}

	expected, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %q: %v", goldenPath, err)
	}
	if !bytes.Equal(expected, []byte(actual)) {
		t.Fatalf("golden mismatch\n--- expected ---\n%s\n--- actual ---\n%s", expected, actual)
	}
}
