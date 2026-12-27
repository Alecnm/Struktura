package repomap

import (
	"context"
	"errors"
	goparser "go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/discovery"
	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/rank"
)

type stubTokenizer struct{}

func (stubTokenizer) CountTokens(text string) (int, error) {
	if text == "" || text == "(no map)" {
		return 0, nil
	}
	return len(text) / 4, nil
}

func TestGenerateRepoMap_InputValidation(t *testing.T) {
	t.Parallel()

	fileRoot := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(fileRoot, []byte("x"), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	tests := []struct {
		name  string
		input Input
	}{
		{name: "empty root", input: Input{Root: "", Tokenizer: stubTokenizer{}}},
		{name: "non-existent root", input: Input{Root: "/nonexistent/path/xyz", Tokenizer: stubTokenizer{}}},
		{name: "root is file", input: Input{Root: fileRoot, Tokenizer: stubTokenizer{}}},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotMap, gotReport, err := GenerateRepoMap(context.Background(), tc.input)
			if err == nil {
				t.Fatalf("expected non-nil error")
			}

			if !reflect.DeepEqual(gotMap, model.MapResult{}) {
				t.Fatalf("expected zero-value map result, got %+v", gotMap)
			}

			if !reflect.DeepEqual(gotReport, Report{}) {
				t.Fatalf("expected zero-value report, got %+v", gotReport)
			}
		})
	}
}

func TestGenerateRepoMap_ZeroTokenLimit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:             root,
		TokenLimit:       0,
		MaxContextWindow: 0,
		Tokenizer:        stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	if len(mapResult.RankedTags) != 0 {
		t.Fatalf("expected zero ranked tags, got %d", len(mapResult.RankedTags))
	}
	if report.TokenCount != 0 {
		t.Fatalf("expected TokenCount=0, got %d", report.TokenCount)
	}
	if report.TokenLimit != 0 {
		t.Fatalf("expected TokenLimit=0, got %d", report.TokenLimit)
	}
}

func TestGenerateRepoMap_PartialFailure(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "ok.go"), "package main\nfunc Foo() {}\n")
	writeFile(t, filepath.Join(root, "unknown.xyz"), "n/a")

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	if len(mapResult.RankedTags) == 0 {
		t.Fatalf("expected non-empty ranked tags")
	}
	if len(report.Warnings) < 1 {
		t.Fatalf("expected at least one warning")
	}
	if !reflect.DeepEqual(mapResult.Warnings, report.Warnings) {
		t.Fatalf("expected map/result warnings to match\nmap=%v\nreport=%v", mapResult.Warnings, report.Warnings)
	}
	if len(mapResult.Warnings) > 0 && &mapResult.Warnings[0] != &report.Warnings[0] {
		t.Fatalf("expected map/report warnings to share backing slice")
	}
}

func TestGenerateRepoMap_AllUnsupported(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.xyz"), "x")
	writeFile(t, filepath.Join(root, "b.xyz"), "y")

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	if len(mapResult.RankedTags) != 0 {
		t.Fatalf("expected zero ranked tags, got %d", len(mapResult.RankedTags))
	}
	if len(report.Warnings) != 1 {
		t.Fatalf("expected exactly 1 summarized warning, got %d: %v", len(report.Warnings), report.Warnings)
	}
	if !strings.Contains(report.Warnings[0], "unsupported language") ||
		!strings.Contains(report.Warnings[0], `extension ".xyz"`) ||
		!strings.Contains(report.Warnings[0], "2 files") {
		t.Fatalf("unexpected summary warning: %v", report.Warnings)
	}

	_, detailedReport, err := GenerateRepoMap(context.Background(), Input{
		Root:             root,
		TokenLimit:       8192,
		Tokenizer:        stubTokenizer{},
		DetailedWarnings: true,
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap detailed returned error: %v", err)
	}
	if len(detailedReport.Warnings) != 2 {
		t.Fatalf("expected 2 detailed warnings, got %d: %v", len(detailedReport.Warnings), detailedReport.Warnings)
	}
	if !containsWarning(detailedReport.Warnings, "a.xyz") || !containsWarning(detailedReport.Warnings, "b.xyz") {
		t.Fatalf("detailed warnings missing per-file entries: %v", detailedReport.Warnings)
	}
}

func TestGenerateRepoMap_ForceRefresh(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheDir := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	first, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("first call error: %v", err)
	}

	second, _, err := GenerateRepoMap(context.Background(), Input{
		Root:         root,
		CacheDir:     cacheDir,
		ForceRefresh: true,
		TokenLimit:   8192,
		Tokenizer:    stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}

	assertRankedTagsEqual(t, first.RankedTags, second.RankedTags)

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected cache dir to contain entries")
	}
}

func TestGenerateRepoMap_CacheHit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheDir := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	first, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("first call error: %v", err)
	}

	second, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}

	assertRankedTagsEqual(t, first.RankedTags, second.RankedTags)
}

func TestGenerateRepoMap_ContextCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	_, _, err := GenerateRepoMap(ctx, Input{Root: root, Tokenizer: stubTokenizer{}})
	if err == nil {
		t.Fatalf("expected non-nil error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestGenerateRepoMap_TokenLimitPrecedence(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	tests := []struct {
		name             string
		tokenLimit       int
		maxContextWindow int
		wantLimit        int
	}{
		{name: "token limit preferred", tokenLimit: 4096, maxContextWindow: 8192, wantLimit: 4096},
		{name: "max context window fallback", tokenLimit: 0, maxContextWindow: 8192, wantLimit: 8192},
		{name: "both zero", tokenLimit: 0, maxContextWindow: 0, wantLimit: 0},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			mapResult, report, err := GenerateRepoMap(context.Background(), Input{
				Root:             root,
				TokenLimit:       tc.tokenLimit,
				MaxContextWindow: tc.maxContextWindow,
				Tokenizer:        stubTokenizer{},
			})
			if err != nil {
				t.Fatalf("GenerateRepoMap returned error: %v", err)
			}
			if report.TokenLimit != tc.wantLimit {
				t.Fatalf("TokenLimit mismatch: got %d want %d", report.TokenLimit, tc.wantLimit)
			}
			if tc.wantLimit == 0 && len(mapResult.RankedTags) != 0 {
				t.Fatalf("expected zero ranked tags for zero effective limit")
			}
		})
	}
}

func TestGenerateRepoMap_FixtureTree(t *testing.T) {
	t.Parallel()

	root := fixtureSampleRoot(t)

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	if len(mapResult.RankedTags) == 0 {
		t.Fatalf("expected non-empty ranked tags")
	}
	if report.TokenCount > 8192 {
		t.Fatalf("expected TokenCount <= 8192, got %d", report.TokenCount)
	}
	if report.Duration <= 0 {
		t.Fatalf("expected positive duration, got %v", report.Duration)
	}

	assertSortedByRank(t, mapResult.RankedTags)
}

func TestGenerateRepoMapStructuralOutput(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), `package main

type Server struct {
	name string
}

func (s *Server) Handle() string {
	return s.name
}
`)
	writeFile(t, filepath.Join(root, "helper.go"), `package main

func Helper() {}
`)

	_, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	if !strings.Contains(report.RenderedMap, "│ ") {
		t.Fatalf("expected structural pipe-prefixed output, got:\n%s", report.RenderedMap)
	}
	if !strings.Contains(report.RenderedMap, "type Server struct {") {
		t.Fatalf("expected ancestor type header in output, got:\n%s", report.RenderedMap)
	}
	if strings.Contains(report.RenderedMap, "  (rank:") {
		t.Fatalf("expected AST header format without rank suffix, got:\n%s", report.RenderedMap)
	}
}

func TestGenerateRepoMap_CacheRoundTrip(t *testing.T) {
	t.Parallel()

	root := fixtureSampleRoot(t)
	cacheDir := t.TempDir()

	first, firstReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("first call error: %v", err)
	}

	second, secondReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}

	assertRankedTagsEqual(t, first.RankedTags, second.RankedTags)
	if firstReport.TagCount != secondReport.TagCount {
		t.Fatalf("TagCount mismatch: first=%d second=%d", firstReport.TagCount, secondReport.TagCount)
	}
}

func TestGenerateRepoMap_TransportAgnosticImports(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatalf("runtime.Caller failed")
	}
	repomapPath := filepath.Join(filepath.Dir(thisFile), "repomap.go")

	fset := gotoken.NewFileSet()
	file, err := goparser.ParseFile(fset, repomapPath, nil, goparser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse repomap imports: %v", err)
	}

	for _, imp := range file.Imports {
		path := strings.Trim(imp.Path.Value, "\"")
		if strings.HasPrefix(path, "net/http") || strings.Contains(path, "grpc") || strings.Contains(path, "jsonrpc") {
			t.Fatalf("transport/protocol import not allowed in repomap package: %q", path)
		}
	}
}

func TestGenerateRepoMap_ZeroWarningHappyPathAndReportPopulation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}
	if len(mapResult.Warnings) != 0 {
		t.Fatalf("expected zero map warnings, got %v", mapResult.Warnings)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("expected zero report warnings, got %v", report.Warnings)
	}
	if len(report.FileReports) != len(mapResult.Files) {
		t.Fatalf("FileReports length mismatch: report=%d map=%d", len(report.FileReports), len(mapResult.Files))
	}
	if report.TagCount != len(mapResult.RankedTags) {
		t.Fatalf("TagCount mismatch: report=%d ranked=%d", report.TagCount, len(mapResult.RankedTags))
	}
	if report.Duration <= 0 {
		t.Fatalf("expected positive duration, got %v", report.Duration)
	}
	if strings.TrimSpace(report.RenderedMap) == "" {
		t.Fatalf("expected non-empty rendered map")
	}
}

func TestGenerateRepoMap_OtherFilesBoostWired(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc A() {}\nfunc useB() { B() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc B() {}\nfunc useA() { A() }\n")

	withMentioned, _, err := GenerateRepoMap(context.Background(), Input{
		Root:           root,
		MentionedFiles: []string{"a.go"},
		TokenLimit:     8192,
		Tokenizer:      stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap with MentionedFiles returned error: %v", err)
	}

	withOther, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		OtherFiles: []string{"a.go"},
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap with OtherFiles returned error: %v", err)
	}

	aMentioned, ok := rankedTagForFile(withMentioned.RankedTags, "a.go")
	if !ok {
		t.Fatalf("expected ranked tag for a.go with MentionedFiles")
	}
	bMentioned, ok := rankedTagForFile(withMentioned.RankedTags, "b.go")
	if !ok {
		t.Fatalf("expected ranked tag for b.go with MentionedFiles")
	}
	if aMentioned.Rank <= bMentioned.Rank {
		t.Fatalf("expected MentionedFiles boost for a.go: a=%.12f b=%.12f", aMentioned.Rank, bMentioned.Rank)
	}

	aOther, ok := rankedTagForFile(withOther.RankedTags, "a.go")
	if !ok {
		t.Fatalf("expected ranked tag for a.go with OtherFiles")
	}
	bOther, ok := rankedTagForFile(withOther.RankedTags, "b.go")
	if !ok {
		t.Fatalf("expected ranked tag for b.go with OtherFiles")
	}
	if aOther.Rank <= bOther.Rank {
		t.Fatalf("expected OtherFiles boost for a.go: a=%.12f b=%.12f", aOther.Rank, bOther.Rank)
	}

	if aMentioned.Rank != aOther.Rank || bMentioned.Rank != bOther.Rank {
		t.Fatalf("expected MentionedFiles and OtherFiles boosts to be equivalent, mentioned=(a=%.12f,b=%.12f) other=(a=%.12f,b=%.12f)", aMentioned.Rank, bMentioned.Rank, aOther.Rank, bOther.Rank)
	}
}

func TestGenerateRepoMap_ChatFilesAffectGraphWeightedOutput(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc A() {}\nfunc useB() { B() }\n")
	writeFile(t, filepath.Join(root, "c.go"), "package main\nfunc C() {}\nfunc useBFromC() { B() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc B() {}\n")

	baseline, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap baseline returned error: %v", err)
	}

	withChat, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		ChatFiles:  []string{"a.go"},
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap with ChatFiles returned error: %v", err)
	}

	bBaseline, ok := rankedTagForFile(baseline.RankedTags, "b.go")
	if !ok {
		t.Fatalf("expected ranked tag for b.go in baseline result")
	}
	bWithChat, ok := rankedTagForFile(withChat.RankedTags, "b.go")
	if !ok {
		t.Fatalf("expected ranked tag for b.go in chat result")
	}

	if bWithChat.Rank == bBaseline.Rank {
		t.Fatalf("expected ChatFiles to affect rank values: baseline=%.12f withChat=%.12f", bBaseline.Rank, bWithChat.Rank)
	}
}

func TestGenerateRepoMap_MentionedIdentsReachGraphConstructionWeighting(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc call() { Target(); Helper() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc Target() {}\nfunc Helper() {}\n")

	withMentioned, _, err := GenerateRepoMap(context.Background(), Input{
		Root:            root,
		MentionedIdents: []string{"Target"},
		TokenLimit:      8192,
		Tokenizer:       stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap with MentionedIdents returned error: %v", err)
	}

	discoverResult, err := discovery.Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}

	resolver := languages.NewResolver(languages.Options{})
	engine := parser.NewEngine(resolver)
	fileResults := make([]parser.FileResult, 0, len(discoverResult.Files))
	for _, file := range discoverResult.Files {
		raw, readErr := os.ReadFile(file.AbsolutePath)
		if readErr != nil {
			t.Fatalf("read %q: %v", file.RelativePath, readErr)
		}

		result, parseErr := engine.ParseFile(context.Background(), file.RelativePath, raw)
		if parseErr != nil {
			if parser.IsPerFileNonFatal(parseErr) {
				continue
			}
			t.Fatalf("parse %q: %v", file.RelativePath, parseErr)
		}

		fileResults = append(fileResults, result)
	}

	oldGraph := graph.Build(fileResults)
	newGraph := graph.BuildWithWeights(fileResults, graph.WeightOptions{MentionedIdents: []string{"Target"}})

	oldEdges := oldGraph.Edges("a.go")
	newEdges := newGraph.Edges("a.go")
	if len(oldEdges) != 1 || len(newEdges) != 1 {
		t.Fatalf("expected one edge from a.go in both graphs: old=%d new=%d", len(oldEdges), len(newEdges))
	}
	if newEdges[0].Symbols["Target"] <= newEdges[0].Symbols["Helper"] {
		t.Fatalf("expected mentioned ident to receive stronger graph-stage weight: Target=%.6f Helper=%.6f", newEdges[0].Symbols["Target"], newEdges[0].Symbols["Helper"])
	}
	if oldEdges[0].Symbols["Target"] != oldEdges[0].Symbols["Helper"] {
		t.Fatalf("expected old graph path to keep equal raw counts: Target=%.6f Helper=%.6f", oldEdges[0].Symbols["Target"], oldEdges[0].Symbols["Helper"])
	}

	newPathScores := rank.Rank(
		newGraph,
		fileResults,
		rank.Options{MentionedIdents: []string{"Target"}},
	)
	newPathTags := buildRankedTags(fileResults, newPathScores)

	actualTarget, ok := rankedTagByFileAndSymbol(withMentioned.RankedTags, "b.go", "Target")
	if !ok {
		t.Fatalf("expected Target tag in GenerateRepoMap output")
	}
	newPathTarget, ok := rankedTagByFileAndSymbol(newPathTags, "b.go", "Target")
	if !ok {
		t.Fatalf("expected Target tag in new-path output")
	}

	if actualTarget.Rank != newPathTarget.Rank {
		t.Fatalf("expected GenerateRepoMap rank to match weighted-graph path: actual=%.12f newPath=%.12f", actualTarget.Rank, newPathTarget.Rank)
	}

	assertRankedTagsEqual(t, withMentioned.RankedTags, newPathTags)
}

func TestGenerateRepoMap_EmptySignalsEquivalentToBuildShimPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc A() {}\nfunc useB() { B() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc B() {}\nfunc useA() { A() }\n")

	actual, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	discoverResult, err := discovery.Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}

	resolver := languages.NewResolver(languages.Options{})
	engine := parser.NewEngine(resolver)
	fileResults := make([]parser.FileResult, 0, len(discoverResult.Files))
	for _, file := range discoverResult.Files {
		raw, readErr := os.ReadFile(file.AbsolutePath)
		if readErr != nil {
			t.Fatalf("read %q: %v", file.RelativePath, readErr)
		}

		result, parseErr := engine.ParseFile(context.Background(), file.RelativePath, raw)
		if parseErr != nil {
			if parser.IsPerFileNonFatal(parseErr) {
				continue
			}
			t.Fatalf("parse %q: %v", file.RelativePath, parseErr)
		}

		fileResults = append(fileResults, result)
	}

	expectedGraph := graph.Build(fileResults)
	expectedScores := rank.Rank(expectedGraph, fileResults, rank.Options{})
	expectedTags := buildRankedTags(fileResults, expectedScores)

	assertRankedTagsEqual(t, actual.RankedTags, expectedTags)
}

func TestGenerateRepoMap_NoCacheParsesAllCalls(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mainPath := filepath.Join(root, "main.go")
	writeFile(t, mainPath, "package main\nfunc Foo() {}\n")

	first, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   "",
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("first call error: %v", err)
	}
	if !containsSymbol(first.RankedTags, "Foo") {
		t.Fatalf("expected first result to include symbol Foo")
	}

	info, err := os.Stat(mainPath)
	if err != nil {
		t.Fatalf("stat main.go: %v", err)
	}
	origTime := info.ModTime()

	// Keep content length equivalent and restore mtime to prevent metadata-only
	// differences from masking stale-state bugs.
	writeFile(t, mainPath, "package main\nfunc Bar() {}\n")
	if err := os.Chtimes(mainPath, origTime, origTime); err != nil {
		t.Fatalf("restore main.go mtime: %v", err)
	}

	second, secondReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   "",
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}
	if !containsSymbol(second.RankedTags, "Bar") {
		t.Fatalf("expected second result to include symbol Bar, got %+v", second.RankedTags)
	}
	if len(secondReport.Warnings) != 0 {
		t.Fatalf("expected no cache warnings with CacheDir empty, got %v", secondReport.Warnings)
	}
}

func TestGenerateRepoMap_ForceRefreshBypassesCacheReads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheDir := t.TempDir()
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Foo() {}\n")

	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("warm cache call error: %v", err)
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected cache entry to corrupt")
	}
	entryPath := filepath.Join(cacheDir, entries[0].Name())
	writeFile(t, entryPath, "not-a-valid-gob")

	_, reportWithoutRefresh, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("call without force refresh error: %v", err)
	}
	if !containsWarning(reportWithoutRefresh.Warnings, "cache get") {
		t.Fatalf("expected cache get warning without force refresh, got %v", reportWithoutRefresh.Warnings)
	}

	_, reportWithRefresh, err := GenerateRepoMap(context.Background(), Input{
		Root:         root,
		CacheDir:     cacheDir,
		ForceRefresh: true,
		TokenLimit:   8192,
		Tokenizer:    stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("call with force refresh error: %v", err)
	}
	if containsWarning(reportWithRefresh.Warnings, "cache get") {
		t.Fatalf("expected no cache get warning with force refresh, got %v", reportWithRefresh.Warnings)
	}
}

func TestGenerateRepoMap_FatalDiscoveryFailurePropagates(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission-denied behavior is unreliable as root")
	}

	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatalf("mkdir blocked: %v", err)
	}
	writeFile(t, filepath.Join(blocked, "main.go"), "package main\nfunc Foo() {}\n")

	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatalf("chmod blocked: %v", err)
	}
	defer func() {
		_ = os.Chmod(blocked, 0o755)
	}()

	_, _, err := GenerateRepoMap(context.Background(), Input{Root: root, Tokenizer: stubTokenizer{}})
	if err == nil {
		t.Fatalf("expected non-nil discovery error")
	}
	if !strings.Contains(err.Error(), "repomap: discover") {
		t.Fatalf("expected discover error wrapper, got %v", err)
	}
}

func TestGenerateRepoMap_PipelineOrdering_DiscoveryBeforeCacheSetup(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission-denied behavior is unreliable as root")
	}

	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatalf("mkdir blocked: %v", err)
	}
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatalf("chmod blocked: %v", err)
	}
	defer func() {
		_ = os.Chmod(blocked, 0o755)
	}()

	cacheDir := filepath.Join(t.TempDir(), "cache")
	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:      root,
		CacheDir:  cacheDir,
		Tokenizer: stubTokenizer{},
	})
	if err == nil {
		t.Fatalf("expected non-nil discovery error")
	}

	_, statErr := os.Stat(cacheDir)
	if !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected cache dir to not be created when discovery fails first, statErr=%v", statErr)
	}
}

func TestGenerateRepoMap_CancellationDuringParseLoop(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for i := 0; i < 300; i++ {
		s := strconv.Itoa(i)
		writeFile(t, filepath.Join(root, filepath.Join("pkg", "f"+s+".go")), "package p\nfunc F"+s+"() {}\n")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, _, err := GenerateRepoMap(ctx, Input{Root: root, TokenLimit: 8192, Tokenizer: stubTokenizer{}})
		done <- err
	}()

	time.Sleep(2 * time.Millisecond)
	cancel()

	err := <-done
	if err == nil {
		t.Fatalf("expected cancellation error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled error, got %v", err)
	}
}

func TestGenerateRepoMap_ConcurrentCallsIndependent(t *testing.T) {
	t.Parallel()

	rootA := t.TempDir()
	rootB := t.TempDir()
	writeFile(t, filepath.Join(rootA, "a.go"), "package a\nfunc Alpha() {}\n")
	writeFile(t, filepath.Join(rootB, "b.go"), "package b\nfunc Beta() {}\n")

	type callResult struct {
		result model.MapResult
		report Report
		err    error
	}

	var wg sync.WaitGroup
	wg.Add(2)

	outA := make(chan callResult, 1)
	outB := make(chan callResult, 1)

	go func() {
		defer wg.Done()
		res, rep, err := GenerateRepoMap(context.Background(), Input{Root: rootA, TokenLimit: 8192, Tokenizer: stubTokenizer{}})
		outA <- callResult{result: res, report: rep, err: err}
	}()
	go func() {
		defer wg.Done()
		res, rep, err := GenerateRepoMap(context.Background(), Input{Root: rootB, TokenLimit: 8192, Tokenizer: stubTokenizer{}})
		outB <- callResult{result: res, report: rep, err: err}
	}()

	wg.Wait()
	a := <-outA
	b := <-outB

	if a.err != nil {
		t.Fatalf("call A returned error: %v", a.err)
	}
	if b.err != nil {
		t.Fatalf("call B returned error: %v", b.err)
	}
	if !containsSymbol(a.result.RankedTags, "Alpha") {
		t.Fatalf("call A missing Alpha symbol: %+v", a.result.RankedTags)
	}
	if containsSymbol(a.result.RankedTags, "Beta") {
		t.Fatalf("call A unexpectedly contains Beta symbol: %+v", a.result.RankedTags)
	}
	if !containsSymbol(b.result.RankedTags, "Beta") {
		t.Fatalf("call B missing Beta symbol: %+v", b.result.RankedTags)
	}
	if containsSymbol(b.result.RankedTags, "Alpha") {
		t.Fatalf("call B unexpectedly contains Alpha symbol: %+v", b.result.RankedTags)
	}
	if len(a.report.Warnings) != 0 || len(b.report.Warnings) != 0 {
		t.Fatalf("expected zero warnings in both calls, got A=%v B=%v", a.report.Warnings, b.report.Warnings)
	}
}

func TestGenerateRepoMap_BudgetBoundaryRespected(t *testing.T) {
	t.Parallel()

	root := fixtureSampleRoot(t)

	full, fullReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("full-budget call error: %v", err)
	}
	if len(full.RankedTags) < 2 {
		t.Fatalf("expected at least two ranked tags for boundary test, got %d", len(full.RankedTags))
	}

	tight, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 1,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("tight-budget call error: %v", err)
	}
	if report.TokenCount > report.TokenLimit {
		t.Fatalf("token budget exceeded: count=%d limit=%d", report.TokenCount, report.TokenLimit)
	}
	if len(tight.RankedTags) != report.TagCount {
		t.Fatalf("ranked tags/report tag count mismatch: tags=%d report=%d", len(tight.RankedTags), report.TagCount)
	}
	if len(tight.RankedTags) >= len(full.RankedTags) {
		t.Fatalf("expected tight budget to return a strict subset, got tight=%d full=%d", len(tight.RankedTags), len(full.RankedTags))
	}
	if !report.Truncated {
		t.Fatalf("tight budget report.Truncated = false, want true")
	}
	if fullReport.Truncated {
		t.Fatalf("full budget report.Truncated = true, want false")
	}
}

func TestGenerateRepoMap_TokenCapHoldsAcrossPaths(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc Alpha() { Beta() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc Beta() {}\n")
	writeFile(t, filepath.Join(root, "c.go"), "package main\nfunc Gamma() { Alpha() }\n")

	cacheDir := t.TempDir()
	for _, limit := range []int{1, 5, 20, 8192} {
		limit := limit
		t.Run("limit="+strconv.Itoa(limit), func(t *testing.T) {
			t.Parallel()
			for _, cache := range []string{"", cacheDir} {
				input := Input{Root: root, TokenLimit: limit, CacheDir: cache, Tokenizer: stubTokenizer{}}
				_, report, err := GenerateRepoMap(context.Background(), input)
				if err != nil {
					t.Fatalf("GenerateRepoMap(cache=%q) error: %v", cache, err)
				}
				if report.TokenCount > limit {
					t.Fatalf("token cap breached for cache=%q: count=%d limit=%d", cache, report.TokenCount, limit)
				}
			}
		})
	}
}

func TestBuildRankedTags_RankTieOrdering(t *testing.T) {
	t.Parallel()

	ranked := buildRankedTags([]parser.FileResult{
		{
			Path: "b.go",
			Tags: []model.Tag{{Kind: model.KindDef, Symbol: "Zed", Line: 10, Column: 2}},
		},
		{
			Path: "a.go",
			Tags: []model.Tag{
				{Kind: model.KindDef, Symbol: "Alpha", Line: 10, Column: 2},
				{Kind: model.KindDef, Symbol: "Beta", Line: 10, Column: 1},
			},
		},
	}, map[string]float64{"a.go": 1, "b.go": 1})

	got := make([]string, 0, len(ranked))
	for _, tag := range ranked {
		got = append(got, tag.File+":"+tag.Tag.Symbol+":"+strconv.Itoa(tag.Tag.Line)+":"+strconv.Itoa(tag.Tag.Column))
	}

	want := []string{
		"a.go:Beta:10:1",
		"a.go:Alpha:10:2",
		"b.go:Zed:10:2",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("tie-order mismatch\ngot:  %v\nwant: %v", got, want)
	}
}

func TestFileContentLoader_CachesReadsPerCall(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "line1\nline2")

	var reads atomic.Int32
	loader := fileContentLoaderWithRead(root, 0, func(path string) ([]byte, error) {
		reads.Add(1)
		if path != filepath.Join(root, "a.go") {
			t.Fatalf("unexpected loader path: %q", path)
		}
		return []byte("line1\nline2"), nil
	})

	first, err := loader("a.go")
	if err != nil {
		t.Fatalf("first loader call error: %v", err)
	}
	second, err := loader("a.go")
	if err != nil {
		t.Fatalf("second loader call error: %v", err)
	}
	if reads.Load() != 1 {
		t.Fatalf("expected one underlying read, got %d", reads.Load())
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("cached loader result mismatch: first=%v second=%v", first, second)
	}
}

func TestFileContentLoader_ReadFailureIsolated(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "missing.go"), "x")
	readErr := errors.New("boom")
	loader := fileContentLoaderWithRead(root, 0, func(path string) ([]byte, error) {
		return nil, readErr
	})

	_, err := loader("missing.go")
	if err == nil {
		t.Fatalf("expected loader read error")
	}
	if !errors.Is(err, readErr) {
		t.Fatalf("expected wrapped read error, got %v", err)
	}
}

func TestGenerateRepoMap_ContentLoadFailureIsolatedDuringRendering(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission-denied behavior is unreliable as root")
	}

	root := t.TempDir()
	cacheDir := t.TempDir()
	victim := filepath.Join(root, "main.go")
	writeFile(t, victim, "package main\nfunc Foo() {}\n")

	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("warm-cache call error: %v", err)
	}

	if err := os.Chmod(victim, 0o000); err != nil {
		t.Fatalf("chmod victim unreadable: %v", err)
	}
	defer func() {
		_ = os.Chmod(victim, 0o644)
	}()

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("expected nil error even when render loader cannot read file: %v", err)
	}
	if len(mapResult.RankedTags) == 0 {
		t.Fatalf("expected cached tags to remain available despite content read failure")
	}
	if report.TokenCount < 0 {
		t.Fatalf("unexpected negative token count: %d", report.TokenCount)
	}
}

func TestFileContentLoader_OutsideSymlinkRejected(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.go")
	writeFile(t, secret, "package main\nfunc SecretHelper() {}\n")
	writeSymlink(t, secret, filepath.Join(root, "linked.go"))

	loader := fileContentLoaderWithRead(root, 0, os.ReadFile)
	lines, err := loader("linked.go")
	if lines != nil {
		t.Fatalf("expected nil lines for outside symlink, got %v", lines)
	}
	var outsideErr *containment.OutsideRootError
	if !errors.As(err, &outsideErr) {
		t.Fatalf("expected OutsideRootError, got %v", err)
	}
}

func TestFileContentLoader_FileTooLargeRejected(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "big.go"), strings.Repeat("a", 64))

	loader := fileContentLoaderWithRead(root, 32, os.ReadFile)
	lines, err := loader("big.go")
	if lines != nil {
		t.Fatalf("expected nil lines for oversized file, got %v", lines)
	}
	var tooLargeErr *containment.FileTooLargeError
	if !errors.As(err, &tooLargeErr) {
		t.Fatalf("expected FileTooLargeError, got %v", err)
	}
}

func TestGenerateRepoMap_SymlinkContainment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		setup                func(t *testing.T, root, outside string)
		wantContains         []string
		wantNotContains      []string
		wantWarningSubstring string
		wantFilePresent      string
		wantNoWarnings       bool
	}{
		{
			name: "symlink to file outside root excluded",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Main() {}\n")
				secret := filepath.Join(outside, "secret.go")
				writeFile(t, secret, "package main\nfunc SecretHelper() string { return \"TOPSECRET\" }\n")
				writeSymlink(t, secret, filepath.Join(root, "linked.go"))
			},
			wantContains:         []string{"Main"},
			wantNotContains:      []string{"SecretHelper", "TOPSECRET", "linked.go"},
			wantWarningSubstring: "outside root",
		},
		{
			name: "symlink to directory outside root excluded",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Main() {}\n")
				dir := filepath.Join(outside, "secretdir")
				writeFile(t, filepath.Join(dir, "secret.go"), "package main\nfunc SecretHelper() string { return \"TOPSECRET\" }\n")
				writeSymlink(t, dir, filepath.Join(root, "linkeddir"))
			},
			wantContains:         []string{"Main"},
			wantNotContains:      []string{"SecretHelper", "TOPSECRET", "linkeddir"},
			wantWarningSubstring: "outside root",
		},
		{
			name: "symlink inside root allowed",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Main() {}\n")
				writeFile(t, filepath.Join(root, "target.go"), "package main\nfunc InsideHelper() {}\n")
				writeSymlink(t, filepath.Join(root, "target.go"), filepath.Join(root, "linked.go"))
			},
			wantContains:    []string{"Main", "InsideHelper"},
			wantFilePresent: "linked.go",
			wantNoWarnings:  true,
		},
		{
			name: "symlink chain ending inside root allowed",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc Main() {}\n")
				writeFile(t, filepath.Join(root, "target.go"), "package main\nfunc ChainHelper() {}\n")
				writeSymlink(t, filepath.Join(root, "target.go"), filepath.Join(root, "link1.go"))
				writeSymlink(t, filepath.Join(root, "link1.go"), filepath.Join(root, "link2.go"))
			},
			wantContains:    []string{"ChainHelper"},
			wantFilePresent: "link2.go",
			wantNoWarnings:  true,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			outside := t.TempDir()
			tc.setup(t, root, outside)

			_, report, err := GenerateRepoMap(context.Background(), Input{
				Root:       root,
				TokenLimit: 8192,
				Tokenizer:  stubTokenizer{},
			})
			if err != nil {
				t.Fatalf("GenerateRepoMap returned error: %v", err)
			}

			for _, needle := range tc.wantContains {
				if !strings.Contains(report.RenderedMap, needle) {
					t.Fatalf("expected rendered map to contain %q, got:\n%s", needle, report.RenderedMap)
				}
			}
			for _, needle := range tc.wantNotContains {
				if strings.Contains(report.RenderedMap, needle) {
					t.Fatalf("expected rendered map not to contain %q, got:\n%s", needle, report.RenderedMap)
				}
			}
			if tc.wantWarningSubstring != "" {
				if !containsWarning(report.Warnings, tc.wantWarningSubstring) {
					t.Fatalf("expected warning containing %q, got %v", tc.wantWarningSubstring, report.Warnings)
				}
			}
			if tc.wantNoWarnings && len(report.Warnings) != 0 {
				t.Fatalf("expected no warnings, got %v", report.Warnings)
			}
			if tc.wantFilePresent != "" {
				found := false
				for _, fileReport := range report.FileReports {
					if fileReport.Path == tc.wantFilePresent {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected file report for %q, got %+v", tc.wantFilePresent, report.FileReports)
				}
			}
		})
	}
}

func TestGenerateRepoMap_SymlinkOutsideRootRegression(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.go"), "package main\n\nfunc SecretHelper() string { return \"TOPSECRET\" }\n")
	writeSymlink(t, filepath.Join(outside, "secret.go"), filepath.Join(root, "linked.go"))
	writeFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc Main() {}\n")

	mapResult, report, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}

	if strings.Contains(report.RenderedMap, "TOPSECRET") {
		t.Fatalf("rendered map leaked outside secret content:\n%s", report.RenderedMap)
	}
	if strings.Contains(report.RenderedMap, "SecretHelper") || containsSymbol(mapResult.RankedTags, "SecretHelper") {
		t.Fatalf("outside symbol leaked into map output: %+v", mapResult.RankedTags)
	}
	if !containsSymbol(mapResult.RankedTags, "Main") {
		t.Fatalf("expected Main symbol from repo file to remain")
	}
	if !containsWarning(report.Warnings, "outside root") {
		t.Fatalf("expected outside-root discovery warning, got %v", report.Warnings)
	}
}

func TestGenerateRepoMap_ReadSizeCap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		maxFileSize int64
		bigContent  string
		wantLimit   int64
		bigSymbol   string
	}{
		{
			name:        "custom cap skips oversized file with warning",
			maxFileSize: 64,
			bigContent:  "package main\nfunc BigSecret() {}\n" + strings.Repeat("// padding\n", 16),
			wantLimit:   64,
			bigSymbol:   "BigSecret",
		},
		{
			name:        "default cap skips file over 1 MiB",
			maxFileSize: 0,
			bigContent:  "package main\nfunc BigDefaultSecret() {}\n" + strings.Repeat("// padding\n", (1<<20)/10),
			wantLimit:   containment.DefaultMaxReadSize,
			bigSymbol:   "BigDefaultSecret",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			writeFile(t, filepath.Join(root, "small.go"), "package main\nfunc SmallVisible() {}\n")
			writeFile(t, filepath.Join(root, "big.go"), tc.bigContent)

			mapResult, report, err := GenerateRepoMap(context.Background(), Input{
				Root:        root,
				MaxFileSize: tc.maxFileSize,
				TokenLimit:  8192,
				Tokenizer:   stubTokenizer{},
			})
			if err != nil {
				t.Fatalf("GenerateRepoMap returned error: %v", err)
			}

			if len(report.Warnings) == 0 {
				t.Fatalf("expected oversized-file warning, got none")
			}
			if !containsWarning(report.Warnings, "exceeds limit") {
				t.Fatalf("expected warning to mention size limit, got %v", report.Warnings)
			}
			if !containsWarning(report.Warnings, strconv.FormatInt(tc.wantLimit, 10)) {
				t.Fatalf("expected warning to mention limit %d, got %v", tc.wantLimit, report.Warnings)
			}
			if strings.Contains(report.RenderedMap, tc.bigSymbol) || containsSymbol(mapResult.RankedTags, tc.bigSymbol) {
				t.Fatalf("oversized file symbol %q leaked into output", tc.bigSymbol)
			}
			if !strings.Contains(report.RenderedMap, "SmallVisible") {
				t.Fatalf("expected small file symbol in output, got:\n%s", report.RenderedMap)
			}
			for _, fileReport := range mapResult.Files {
				if fileReport.Path == "big.go" {
					t.Fatalf("oversized file should not be parsed, found report %+v", fileReport)
				}
			}
		})
	}
}

func TestGenerateRepoMap_TouchOnlyBranchSwitchProducesZeroParses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheDir := t.TempDir()
	files := []struct {
		rel     string
		content string
	}{
		{rel: "a.go", content: "package main\nfunc Alpha() {}\n"},
		{rel: "b.go", content: "package main\nfunc Beta() {}\n"},
		{rel: "c.go", content: "package main\nfunc Gamma() {}\n"},
	}
	for _, f := range files {
		writeFile(t, filepath.Join(root, f.rel), f.content)
	}

	input := Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	}
	first, _, err := GenerateRepoMap(context.Background(), input)
	if err != nil {
		t.Fatalf("warm-up GenerateRepoMap returned error: %v", err)
	}

	touched := time.Now().Add(2 * time.Hour)
	for _, f := range files {
		path := filepath.Join(root, f.rel)
		if err := os.Chtimes(path, touched, touched); err != nil {
			t.Fatalf("chtimes %q: %v", path, err)
		}
	}

	var parsed []string
	second, secondReport, err := generateRepoMap(context.Background(), input, func(rel string) {
		parsed = append(parsed, rel)
	})
	if err != nil {
		t.Fatalf("post-touch GenerateRepoMap returned error: %v", err)
	}
	if len(parsed) != 0 {
		t.Fatalf("expected zero parses on touch-only branch switch, parsed: %v", parsed)
	}
	if len(secondReport.Warnings) != 0 {
		t.Fatalf("expected zero warnings after touch-only branch switch, got %v", secondReport.Warnings)
	}
	assertRankedTagsEqual(t, first.RankedTags, second.RankedTags)
}

func TestGenerateRepoMap_OneFileChangeReparsesOnlyThatFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cacheDir := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc Alpha() {}\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc Beta() {}\n")
	writeFile(t, filepath.Join(root, "c.go"), "package main\nfunc Gamma() {}\n")

	input := Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	}
	if _, _, err := GenerateRepoMap(context.Background(), input); err != nil {
		t.Fatalf("warm-up GenerateRepoMap returned error: %v", err)
	}

	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc BetaChanged() {}\n")

	var parsed []string
	mapResult, _, err := generateRepoMap(context.Background(), input, func(rel string) {
		parsed = append(parsed, rel)
	})
	if err != nil {
		t.Fatalf("post-change GenerateRepoMap returned error: %v", err)
	}
	if len(parsed) != 1 || parsed[0] != "b.go" {
		t.Fatalf("expected exactly b.go to be parsed, parsed: %v", parsed)
	}
	if !containsSymbol(mapResult.RankedTags, "BetaChanged") {
		t.Fatalf("expected changed symbol BetaChanged in output, got %+v", mapResult.RankedTags)
	}
	if containsSymbol(mapResult.RankedTags, "Beta") {
		t.Fatalf("stale symbol Beta should not remain after change")
	}
}

func TestGenerateRepoMap_SingleParseReusedForRendering(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\n\nfunc Alpha() { Beta() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\n\nfunc Beta() {}\n")

	input := Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	}

	var tagParsed []string
	var lazyParsed []string
	_, coldReport, err := generateRepoMapWithHooks(context.Background(), input,
		func(rel string) { tagParsed = append(tagParsed, rel) },
		func(rel string) { lazyParsed = append(lazyParsed, rel) },
	)
	if err != nil {
		t.Fatalf("cold GenerateRepoMap returned error: %v", err)
	}
	if len(tagParsed) != 2 {
		t.Fatalf("expected 2 tag parses, got %v", tagParsed)
	}
	if len(lazyParsed) != 0 {
		t.Fatalf("expected rendered files to reuse in-call TreeContexts, lazy parses: %v", lazyParsed)
	}
	if !strings.Contains(coldReport.RenderedMap, "Alpha") || !strings.Contains(coldReport.RenderedMap, "Beta") {
		t.Fatalf("rendered map missing symbols:\n%s", coldReport.RenderedMap)
	}

	t.Run("warm cache parses rendered file once", func(t *testing.T) {
		cacheInput := input
		cacheInput.CacheDir = t.TempDir()
		if _, _, err := GenerateRepoMap(context.Background(), cacheInput); err != nil {
			t.Fatalf("warm-up GenerateRepoMap returned error: %v", err)
		}

		tagParsed = nil
		lazyParsed = nil
		_, warmReport, err := generateRepoMapWithHooks(context.Background(), cacheInput,
			func(rel string) { tagParsed = append(tagParsed, rel) },
			func(rel string) { lazyParsed = append(lazyParsed, rel) },
		)
		if err != nil {
			t.Fatalf("warm GenerateRepoMap returned error: %v", err)
		}
		if len(tagParsed) != 0 {
			t.Fatalf("expected zero tag parses on warm cache, got %v", tagParsed)
		}
		if len(lazyParsed) == 0 {
			t.Fatal("expected lazy TreeContext parse for cache-hit rendered files")
		}
		seen := make(map[string]int, len(lazyParsed))
		for _, rel := range lazyParsed {
			seen[rel]++
			if seen[rel] > 1 {
				t.Fatalf("file %q parsed more than once for TreeContext: %v", rel, lazyParsed)
			}
		}
		if warmReport.RenderedMap != coldReport.RenderedMap {
			t.Fatalf("warm cached map differs from cold map\nwarm:\n%s\ncold:\n%s", warmReport.RenderedMap, coldReport.RenderedMap)
		}
	})
}

func TestGenerateRepoMap_MaxLineLength(t *testing.T) {
	t.Parallel()

	const longLine = `var LongHidden = "` + "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" + `"`
	longest := len(longLine)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "short.go"), "package main\nfunc ShortVisible() {}\n")
	writeFile(t, filepath.Join(root, "long.go"), "package main\n"+longLine+"\n")

	tests := []struct {
		name          string
		maxLineLength int
		wantHidden    bool
		wantWarning   bool
	}{
		{name: "disabled", maxLineLength: 0, wantHidden: true},
		{name: "at limit", maxLineLength: longest, wantHidden: true},
		{name: "below limit", maxLineLength: longest - 1, wantHidden: false, wantWarning: true},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mapResult, report, err := GenerateRepoMap(context.Background(), Input{
				Root:          root,
				TokenLimit:    8192,
				MaxLineLength: tc.maxLineLength,
				Tokenizer:     stubTokenizer{},
			})
			if err != nil {
				t.Fatalf("GenerateRepoMap returned error: %v", err)
			}
			hasHidden := strings.Contains(report.RenderedMap, "LongHidden") || containsSymbol(mapResult.RankedTags, "LongHidden")
			if hasHidden != tc.wantHidden {
				t.Fatalf("LongHidden present = %t, want %t\nmap:\n%s", hasHidden, tc.wantHidden, report.RenderedMap)
			}
			if !strings.Contains(report.RenderedMap, "ShortVisible") {
				t.Fatalf("expected ShortVisible in output:\n%s", report.RenderedMap)
			}
			warned := containsWarning(report.Warnings, "long.go") && containsWarning(report.Warnings, "exceeds limit")
			if warned != tc.wantWarning {
				t.Fatalf("warning present = %t, want %t; warnings: %v", warned, tc.wantWarning, report.Warnings)
			}
		})
	}

	t.Run("cached long file still skipped", func(t *testing.T) {
		t.Parallel()
		cacheDir := t.TempDir()
		first, _, err := GenerateRepoMap(context.Background(), Input{
			Root:       root,
			CacheDir:   cacheDir,
			TokenLimit: 8192,
			Tokenizer:  stubTokenizer{},
		})
		if err != nil {
			t.Fatalf("first GenerateRepoMap returned error: %v", err)
		}
		if !containsSymbol(first.RankedTags, "LongHidden") {
			t.Fatal("expected cached warm-up to include LongHidden")
		}

		second, secondReport, err := GenerateRepoMap(context.Background(), Input{
			Root:          root,
			CacheDir:      cacheDir,
			TokenLimit:    8192,
			MaxLineLength: longest - 1,
			Tokenizer:     stubTokenizer{},
		})
		if err != nil {
			t.Fatalf("second GenerateRepoMap returned error: %v", err)
		}
		if containsSymbol(second.RankedTags, "LongHidden") || strings.Contains(secondReport.RenderedMap, "LongHidden") {
			t.Fatal("expected cached long-line file to be skipped")
		}
		if !containsWarning(secondReport.Warnings, "long.go") {
			t.Fatalf("expected long-line warning, got %v", secondReport.Warnings)
		}
		if !strings.Contains(secondReport.RenderedMap, "ShortVisible") {
			t.Fatalf("expected ShortVisible in second output:\n%s", secondReport.RenderedMap)
		}
	})
}

func TestGenerateRepoMap_CacheOutputMatchesUncached(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc Alpha() { Beta() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc Beta() {}\nfunc CallAlpha() { Alpha() }\n")
	writeFile(t, filepath.Join(root, "c.go"), "package main\nfunc Gamma() { Beta() }\n")

	plainMap, plainReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("uncached GenerateRepoMap returned error: %v", err)
	}

	cacheInput := Input{
		Root:       root,
		CacheDir:   t.TempDir(),
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	}
	coldMap, coldReport, err := GenerateRepoMap(context.Background(), cacheInput)
	if err != nil {
		t.Fatalf("cold cached GenerateRepoMap returned error: %v", err)
	}
	warmMap, warmReport, err := GenerateRepoMap(context.Background(), cacheInput)
	if err != nil {
		t.Fatalf("warm cached GenerateRepoMap returned error: %v", err)
	}

	if coldReport.RenderedMap != plainReport.RenderedMap {
		t.Fatalf("cold cached map differs from uncached map\ncached:\n%s\nuncached:\n%s", coldReport.RenderedMap, plainReport.RenderedMap)
	}
	if warmReport.RenderedMap != plainReport.RenderedMap {
		t.Fatalf("warm cached map differs from uncached map\ncached:\n%s\nuncached:\n%s", warmReport.RenderedMap, plainReport.RenderedMap)
	}
	if coldReport.TokenCount != plainReport.TokenCount || warmReport.TokenCount != plainReport.TokenCount {
		t.Fatalf("token count mismatch: plain=%d cold=%d warm=%d", plainReport.TokenCount, coldReport.TokenCount, warmReport.TokenCount)
	}
	assertRankedTagsEqual(t, plainMap.RankedTags, coldMap.RankedTags)
	assertRankedTagsEqual(t, plainMap.RankedTags, warmMap.RankedTags)
}

func containsWarning(warnings []string, needle string) bool {
	for _, w := range warnings {
		if strings.Contains(w, needle) {
			return true
		}
	}
	return false
}

func containsSymbol(tags []model.RankedTag, symbol string) bool {
	for _, tag := range tags {
		if tag.Tag.Symbol == symbol {
			return true
		}
	}
	return false
}

func rankedTagForFile(tags []model.RankedTag, file string) (model.RankedTag, bool) {
	for _, tag := range tags {
		if tag.File == file {
			return tag, true
		}
	}
	return model.RankedTag{}, false
}

func rankedTagByFileAndSymbol(tags []model.RankedTag, file, symbol string) (model.RankedTag, bool) {
	for _, tag := range tags {
		if tag.File == file && tag.Tag.Symbol == symbol {
			return tag, true
		}
	}
	return model.RankedTag{}, false
}

func assertRankedTagsEqual(t *testing.T, got, want []model.RankedTag) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("ranked tag length mismatch: got=%d want=%d", len(got), len(want))
	}

	for i := range got {
		if got[i].File != want[i].File {
			t.Fatalf("tag[%d] file mismatch: got=%q want=%q", i, got[i].File, want[i].File)
		}
		if got[i].Tag.Symbol != want[i].Tag.Symbol {
			t.Fatalf("tag[%d] symbol mismatch: got=%q want=%q", i, got[i].Tag.Symbol, want[i].Tag.Symbol)
		}
		if got[i].Tag.Line != want[i].Tag.Line || got[i].Tag.Column != want[i].Tag.Column {
			t.Fatalf("tag[%d] position mismatch: got=%d:%d want=%d:%d", i, got[i].Tag.Line, got[i].Tag.Column, want[i].Tag.Line, want[i].Tag.Column)
		}
		if got[i].Rank != want[i].Rank {
			t.Fatalf("tag[%d] rank mismatch: got=%f want=%f", i, got[i].Rank, want[i].Rank)
		}
	}
}

func assertSortedByRank(t *testing.T, tags []model.RankedTag) {
	t.Helper()

	for i := 0; i < len(tags)-1; i++ {
		a := tags[i]
		b := tags[i+1]

		if a.Rank < b.Rank {
			t.Fatalf("expected rank-desc order at [%d]: %f < %f", i, a.Rank, b.Rank)
		}
		if a.Rank == b.Rank {
			if strings.Compare(a.File, b.File) > 0 {
				t.Fatalf("expected file path tie-breaker order at [%d]: %q > %q", i, a.File, b.File)
			}
		}
	}
}

func fixtureSampleRoot(t *testing.T) string {
	t.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatalf("runtime.Caller failed")
	}

	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "render", "testdata", "sample"))
	info, err := os.Stat(root)
	if err != nil {
		t.Fatalf("stat fixture root %q: %v", root, err)
	}
	if !info.IsDir() {
		t.Fatalf("fixture root %q is not a directory", root)
	}

	return root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func writeSymlink(t *testing.T, target, link string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(link), err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %q -> %q: %v", link, target, err)
	}
}
