package parser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	sitter "github.com/alexaandru/go-tree-sitter-bare"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
)

func TestParseFileExtractsCanonicalTags(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function
(call_expression function: (identifier) @name.reference.call) @reference.call`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	source := []byte(`package main

func add(a int, b int) int {
	return a + b
}

func main() {
	_ = add(1, 2)
}
`)

	result, err := engine.ParseFile(context.Background(), "main.go", source)
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	if result.Language != languages.LanguageGo {
		t.Fatalf("ParseFile language got %q, want %q", result.Language, languages.LanguageGo)
	}

	if len(result.Tags) != 3 {
		t.Fatalf("expected 3 tags (2 defs + 1 ref), got %d", len(result.Tags))
	}

	want := []model.Tag{
		{Kind: model.KindDef, Symbol: "add", Line: 3, Column: 6, EndLine: 5},
		{Kind: model.KindDef, Symbol: "main", Line: 7, Column: 6, EndLine: 9},
		{Kind: model.KindRef, Symbol: "add", Line: 8, Column: 6, EndLine: 8},
	}

	for i := range want {
		if result.Tags[i] != want[i] {
			t.Fatalf("tag %d mismatch\n got: %#v\nwant: %#v", i, result.Tags[i], want[i])
		}
	}

	if result.Report.Path != "main.go" {
		t.Fatalf("report path got %q, want %q", result.Report.Path, "main.go")
	}
	if result.Report.DefCount != 2 || result.Report.RefCount != 1 {
		t.Fatalf("unexpected report counts: def=%d ref=%d", result.Report.DefCount, result.Report.RefCount)
	}
}

func TestParseFileWithTreeContext(t *testing.T) {
	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	source := []byte("package main\n\nfunc Alpha() {\n\tBeta()\n}\n")
	result, tc, err := engine.ParseFileWithTreeContext(context.Background(), "main.go", source)
	if err != nil {
		t.Fatalf("ParseFileWithTreeContext returned error: %v", err)
	}
	base, err := engine.ParseFile(context.Background(), "main.go", source)
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	if !reflect.DeepEqual(result, base) {
		t.Fatalf("result differs from ParseFile\n got: %#v\nwant: %#v", result, base)
	}
	if tc == nil {
		t.Fatal("expected non-nil TreeContext for definition-bearing file")
	}
	out := tc.FormatWithLOIs([]int{3})
	if !strings.Contains(out, "func Alpha()") {
		t.Fatalf("TreeContext output missing definition:\n%s", out)
	}

	t.Run("no definitions", func(t *testing.T) {
		refOnly := []byte("package main\n\n// no declarations here\n")
		result, tc, err := engine.ParseFileWithTreeContext(context.Background(), "refs.go", refOnly)
		if err != nil {
			t.Fatalf("ParseFileWithTreeContext returned error: %v", err)
		}
		base, err := engine.ParseFile(context.Background(), "refs.go", refOnly)
		if err != nil {
			t.Fatalf("ParseFile returned error: %v", err)
		}
		if !reflect.DeepEqual(result, base) {
			t.Fatalf("result differs from ParseFile\n got: %#v\nwant: %#v", result, base)
		}
		if tc != nil {
			t.Fatal("expected nil TreeContext for file without definitions")
		}
	})

	t.Run("unsupported language error", func(t *testing.T) {
		_, tc, err := engine.ParseFileWithTreeContext(context.Background(), "main.unknown", []byte("x"))
		if err == nil {
			t.Fatal("expected error for unsupported language")
		}
		if tc != nil {
			t.Fatal("expected nil TreeContext on error")
		}
		var unsupported *languages.UnsupportedLanguageError
		if !errors.As(err, &unsupported) {
			t.Fatalf("expected UnsupportedLanguageError, got %v", err)
		}
	})
}

func TestParseFilesIsolatesPerFileErrors(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	files := []FileInput{
		{Path: "main.go", Content: []byte("package main\nfunc main() {}\n")},
		{Path: "app.unknown", Content: []byte("void main() {}\n")},
	}

	// ParseFiles requires ParseFilesOpts; use Workers=1 for a sequential baseline
	// and Workers>1 for worker-pool behavior in the same assertion harness.
	run := func(t *testing.T, opts ParseFilesOpts) ([]FileResult, []FileFailure) {
		t.Helper()
		results, failures := engine.ParseFiles(context.Background(), files, opts)
		if len(results) != 1 {
			t.Fatalf("expected 1 successful result, got %d", len(results))
		}
		if len(failures) != 1 {
			t.Fatalf("expected 1 failure, got %d", len(failures))
		}

		var unsupported *languages.UnsupportedLanguageError
		if !errors.As(failures[0].Err, &unsupported) {
			t.Fatalf("expected UnsupportedLanguageError, got %T", failures[0].Err)
		}

		if !IsPerFileNonFatal(failures[0].Err) {
			t.Fatalf("unsupported language should be non-fatal")
		}

		return results, failures
	}

	seqResults, seqFailures := run(t, ParseFilesOpts{Workers: 1})
	parResults, parFailures := run(t, ParseFilesOpts{Workers: 2})

	if len(seqResults) != len(parResults) {
		t.Fatalf("sequential/parallel result count mismatch: seq=%d par=%d", len(seqResults), len(parResults))
	}
	if len(seqFailures) != len(parFailures) {
		t.Fatalf("sequential/parallel failure count mismatch: seq=%d par=%d", len(seqFailures), len(parFailures))
	}

	var seqUnsupported *languages.UnsupportedLanguageError
	if !errors.As(seqFailures[0].Err, &seqUnsupported) {
		t.Fatalf("sequential failure type mismatch: %T", seqFailures[0].Err)
	}
	var parUnsupported *languages.UnsupportedLanguageError
	if !errors.As(parFailures[0].Err, &parUnsupported) {
		t.Fatalf("parallel failure type mismatch: %T", parFailures[0].Err)
	}

	if seqResults[0].Path != parResults[0].Path || seqFailures[0].Path != parFailures[0].Path {
		t.Fatalf("sequential/parallel paths differ: seq result=%q failure=%q, par result=%q failure=%q",
			seqResults[0].Path, seqFailures[0].Path, parResults[0].Path, parFailures[0].Path)
	}
}

func TestParseFilesPreservesInputOrder(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	files := []FileInput{
		{Path: "f1.go", Content: []byte("package main\nfunc alpha() {}\n")},
		{Path: "f2.go", Content: []byte("package main\nfunc beta() {}\n")},
		{Path: "f3.go", Content: []byte("package main\nfunc gamma() {}\n")},
		{Path: "f4.go", Content: []byte("package main\nfunc delta() {}\n")},
		{Path: "f5.go", Content: []byte("package main\nfunc epsilon() {}\n")},
		{Path: "f6.go", Content: []byte("package main\nfunc zeta() {}\n")},
	}

	results, failures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 2})
	if got, want := len(results)+len(failures), len(files); got != want {
		t.Fatalf("expected %d total outputs, got %d (results=%d failures=%d)", want, got, len(results), len(failures))
	}
	if len(failures) != 0 {
		t.Fatalf("expected no failures, got %d", len(failures))
	}

	for i := range results {
		if results[i].Path != files[i].Path {
			t.Fatalf("result order mismatch at %d: got %q want %q", i, results[i].Path, files[i].Path)
		}
	}
}

func TestParseFilesWorkerClamp(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	files := []FileInput{{Path: "main.go", Content: []byte("package main\nfunc main() {}\n")}}

	t.Run("workers zero", func(t *testing.T) {
		results, failures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 0})
		if len(results) != 1 || len(failures) != 0 {
			t.Fatalf("workers=0 expected 1 result and 0 failures, got %d results and %d failures", len(results), len(failures))
		}
	})

	t.Run("workers negative", func(t *testing.T) {
		results, failures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: -1})
		if len(results) != 1 || len(failures) != 0 {
			t.Fatalf("workers=-1 expected 1 result and 0 failures, got %d results and %d failures", len(results), len(failures))
		}
	})
}

func TestParseFilesSingleFileEquivalentToParseFile(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function
(call_expression function: (identifier) @name.reference.call) @reference.call`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	input := FileInput{
		Path: "single.go",
		Content: []byte(`package main

func helper() {}

func main() {
	helper()
}
`),
	}

	single, err := engine.ParseFile(context.Background(), input.Path, input.Content)
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	results, failures := engine.ParseFiles(context.Background(), []FileInput{input}, ParseFilesOpts{Workers: 1})
	if len(failures) != 0 {
		t.Fatalf("expected no failures, got %d", len(failures))
	}
	if len(results) != 1 {
		t.Fatalf("expected exactly 1 result, got %d", len(results))
	}

	if !reflect.DeepEqual(results[0], single) {
		t.Fatalf("single-file ParseFiles result differs from ParseFile\n got: %#v\nwant: %#v", results[0], single)
	}
}

func TestParseFilesDeterministicAcrossRepeatedRuns(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	files := []FileInput{
		{Path: "a.go", Content: []byte("package main\nfunc alpha() {}\n")},
		{Path: "bad.xyz", Content: []byte("not a supported language\n")},
		{Path: "b.go", Content: []byte("package main\nfunc beta() {}\n")},
	}

	firstResults, firstFailures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 2})
	secondResults, secondFailures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 2})

	if !reflect.DeepEqual(secondResults, firstResults) {
		t.Fatalf("results are not deterministic across repeated runs\nfirst: %#v\nsecond:%#v", firstResults, secondResults)
	}
	if len(secondFailures) != len(firstFailures) {
		t.Fatalf("failure count mismatch across runs: first=%d second=%d", len(firstFailures), len(secondFailures))
	}
	for i := range firstFailures {
		if secondFailures[i].Path != firstFailures[i].Path {
			t.Fatalf("failure path order mismatch at %d: first=%q second=%q", i, firstFailures[i].Path, secondFailures[i].Path)
		}
		if secondFailures[i].Err.Error() != firstFailures[i].Err.Error() {
			t.Fatalf("failure error mismatch at %d: first=%q second=%q", i, firstFailures[i].Err.Error(), secondFailures[i].Err.Error())
		}
	}
}

func TestParseFilesAllFilesFailInParallel(t *testing.T) {
	engine := NewEngine(languages.NewResolver(languages.Options{}))
	files := []FileInput{
		{Path: "one.unsupported", Content: []byte("x")},
		{Path: "two.unsupported", Content: []byte("x")},
		{Path: "three.unsupported", Content: []byte("x")},
	}

	results, failures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 3})
	if len(results) != 0 {
		t.Fatalf("expected no successful results, got %d", len(results))
	}
	if got, want := len(failures), len(files); got != want {
		t.Fatalf("expected %d failures, got %d", want, got)
	}
	for i := range files {
		if failures[i].Path != files[i].Path {
			t.Fatalf("failure order mismatch at %d: got %q want %q", i, failures[i].Path, files[i].Path)
		}
		var unsupported *languages.UnsupportedLanguageError
		if !errors.As(failures[i].Err, &unsupported) {
			t.Fatalf("expected UnsupportedLanguageError for %q, got %T", failures[i].Path, failures[i].Err)
		}
	}
}

func TestParseFilesQueryCompileFailureIsolationParallel(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration @broken`)
	writeQuery(t, queryDir, "python.scm", `(function_definition name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	files := []FileInput{
		{Path: "broken.go", Content: []byte("package main\nfunc main() {}\n")},
		{Path: "ok.py", Content: []byte("def main():\n    return 1\n")},
	}

	results, failures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 2})
	if len(results) != 1 {
		t.Fatalf("expected 1 successful result, got %d", len(results))
	}
	if len(failures) != 1 {
		t.Fatalf("expected 1 failure, got %d", len(failures))
	}
	if results[0].Path != "ok.py" {
		t.Fatalf("expected python file success, got %q", results[0].Path)
	}
	if failures[0].Path != "broken.go" {
		t.Fatalf("expected go query compile failure path, got %q", failures[0].Path)
	}

	var compileErr *QueryCompileError
	if !errors.As(failures[0].Err, &compileErr) {
		t.Fatalf("expected QueryCompileError, got %T", failures[0].Err)
	}
}

func TestParseFilesCancelPropagates(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	files := []FileInput{
		{Path: "f1.go", Content: []byte("package main\nfunc alpha() {}\n")},
		{Path: "f2.go", Content: []byte("package main\nfunc beta() {}\n")},
		{Path: "f3.go", Content: []byte("package main\nfunc gamma() {}\n")},
		{Path: "f4.go", Content: []byte("package main\nfunc delta() {}\n")},
		{Path: "f5.go", Content: []byte("package main\nfunc epsilon() {}\n")},
		{Path: "f6.go", Content: []byte("package main\nfunc zeta() {}\n")},
	}

	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results, failures := engine.ParseFiles(ctx, files, ParseFilesOpts{Workers: 2})
	if got, want := len(results)+len(failures), len(files); got != want {
		t.Fatalf("expected %d total outputs, got %d (results=%d failures=%d)", want, got, len(results), len(failures))
	}
	if len(results) != 0 {
		t.Fatalf("expected no successful results under pre-cancelled context, got %d", len(results))
	}
	if got, want := len(failures), len(files); got != want {
		t.Fatalf("expected %d failures under pre-cancelled context, got %d", want, got)
	}

	for _, failure := range failures {
		if !errors.Is(failure.Err, context.Canceled) {
			t.Fatalf("expected context canceled failure, got %v", failure.Err)
		}
	}

	time.Sleep(10 * time.Millisecond)
	after := runtime.NumGoroutine()
	delta := after - before
	if delta < 0 {
		delta = -delta
	}
	if delta > 2 {
		t.Fatalf("possible goroutine leak: before=%d after=%d delta=%d", before, after, delta)
	}

	actualPaths := make([]string, 0, len(files))
	for _, result := range results {
		actualPaths = append(actualPaths, result.Path)
	}
	for _, failure := range failures {
		actualPaths = append(actualPaths, failure.Path)
	}
	slices.Sort(actualPaths)

	wantPaths := make([]string, 0, len(files))
	for _, file := range files {
		wantPaths = append(wantPaths, file.Path)
	}
	slices.Sort(wantPaths)

	if !slices.Equal(actualPaths, wantPaths) {
		t.Fatalf("cancellation dropped outputs: got=%v want=%v", actualPaths, wantPaths)
	}
}

func TestParseFileInvalidQueryReturnsTypedError(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration @broken`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	_, err := engine.ParseFile(context.Background(), "main.go", []byte("package main\nfunc main() {}\n"))
	if err == nil {
		t.Fatalf("expected error for invalid query")
	}

	var queryErr *QueryCompileError
	if !errors.As(err, &queryErr) {
		t.Fatalf("expected QueryCompileError, got %T", err)
	}
	if !IsPerFileNonFatal(err) {
		t.Fatalf("query compile error should be non-fatal")
	}
}

func TestIsPerFileNonFatalFalseForUnrelatedErrors(t *testing.T) {
	if IsPerFileNonFatal(sitter.ErrNoLanguage) {
		t.Fatalf("unexpected non-fatal classification")
	}
}

func TestNormalizeTagsDedupesAndRejectsEmpty(t *testing.T) {
	input := []model.Tag{
		{Kind: model.KindDef, Symbol: "main", Line: 1, Column: 1},
		{Kind: model.KindDef, Symbol: "main", Line: 1, Column: 1},
		{Kind: model.KindRef, Symbol: "   ", Line: 2, Column: 3},
		{Kind: model.KindRef, Symbol: "call", Line: 3, Column: 4},
	}

	normalized, report := normalizeTags("sample.go", input)
	if len(normalized) != 2 {
		t.Fatalf("expected 2 normalized tags, got %d", len(normalized))
	}
	if normalized[0].Symbol != "main" || normalized[1].Symbol != "call" {
		t.Fatalf("unexpected normalized symbols: %#v", normalized)
	}
	if report.DefCount != 1 || report.RefCount != 1 {
		t.Fatalf("unexpected report counts: def=%d ref=%d", report.DefCount, report.RefCount)
	}
	if len(report.Errors) != 1 {
		t.Fatalf("expected one normalization error, got %d", len(report.Errors))
	}
}

func writeQuery(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write query %q: %v", path, err)
	}
}

func TestEngineReusesCompiledQuery(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	defer engine.Close()

	source := []byte("package main\nfunc main() {}\n")
	first, err := engine.ParseFile(context.Background(), "first.go", source)
	if err != nil {
		t.Fatalf("first ParseFile returned error: %v", err)
	}
	if got := len(engine.queries.queries); got != 1 {
		t.Fatalf("compiled query count after first parse = %d, want 1", got)
	}
	second, err := engine.ParseFile(context.Background(), "second.go", source)
	if err != nil {
		t.Fatalf("second ParseFile returned error: %v", err)
	}
	if got := len(engine.queries.queries); got != 1 {
		t.Fatalf("compiled query count after second parse = %d, want 1", got)
	}
	if first.Tags[0] != second.Tags[0] {
		t.Fatalf("reused query changed tags: first=%#v second=%#v", first.Tags, second.Tags)
	}
}

func TestEngineConcurrentParseSharesCompiledQuery(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	defer engine.Close()

	files := make([]FileInput, 0, 8)
	for i := 0; i < 8; i++ {
		files = append(files, FileInput{
			Path:    "file" + string(rune('a'+i)) + ".go",
			Content: []byte("package main\nfunc alpha() {}\nfunc beta() {}\n"),
		})
	}

	results, failures := engine.ParseFiles(context.Background(), files, ParseFilesOpts{Workers: 4})
	if len(failures) != 0 {
		t.Fatalf("ParseFiles returned %d failures: %v", len(failures), failures)
	}
	if len(results) != len(files) {
		t.Fatalf("ParseFiles returned %d results, want %d", len(results), len(files))
	}
	if got := len(engine.queries.queries); got != 1 {
		t.Fatalf("compiled query count = %d, want 1", got)
	}
	for i, result := range results {
		if result.Path != files[i].Path {
			t.Fatalf("result %d path = %q, want %q", i, result.Path, files[i].Path)
		}
		if len(result.Tags) != 2 || result.Tags[0].Symbol != "alpha" || result.Tags[1].Symbol != "beta" {
			t.Fatalf("result %d tags = %#v", i, result.Tags)
		}
	}
}

func TestEngineCloseReleasesQueriesAndAllowsReuse(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	source := []byte("package main\nfunc main() {}\n")

	if _, err := engine.ParseFile(context.Background(), "first.go", source); err != nil {
		t.Fatalf("first ParseFile returned error: %v", err)
	}
	if got := len(engine.queries.queries); got != 1 {
		t.Fatalf("compiled query count before Close = %d, want 1", got)
	}

	engine.Close()
	if got := len(engine.queries.queries); got != 0 {
		t.Fatalf("compiled query count after Close = %d, want 0", got)
	}

	result, err := engine.ParseFile(context.Background(), "second.go", source)
	if err != nil {
		t.Fatalf("ParseFile after Close returned error: %v", err)
	}
	if len(result.Tags) != 1 || result.Tags[0].Symbol != "main" {
		t.Fatalf("tags after Close = %#v, want main definition", result.Tags)
	}
	if got := len(engine.queries.queries); got != 1 {
		t.Fatalf("compiled query count after reuse = %d, want 1", got)
	}
	engine.Close()
}

func TestParseFileExtractsImportsAndQualifiers(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	tests := []struct {
		name            string
		path            string
		source          string
		wantImports     []model.Import
		wantQualified   map[string]string // symbol -> qualifier
		wantUnqualified []string
	}{
		{
			name: "go qualified call with default import alias",
			path: "api/handlers.go",
			source: `package api

import "example.com/project/core"

func Handle(input string) string {
	return core.Target(input)
}
`,
			wantImports:   []model.Import{{Alias: "core", Path: "example.com/project/core"}},
			wantQualified: map[string]string{"Target": "core"},
		},
		{
			name: "go qualified call with named import alias",
			path: "api/named.go",
			source: `package api

import c "example.com/project/core"

func Named(input string) string {
	return c.Encode(input)
}
`,
			wantImports:   []model.Import{{Alias: "c", Path: "example.com/project/core"}},
			wantQualified: map[string]string{"Encode": "c"},
		},
		{
			name: "python from import",
			path: "api/handlers.py",
			source: `from service.encoder import encode


def handle(value):
    return encode(value)
`,
			wantImports:     []model.Import{{Alias: "encode", Path: "service.encoder", Symbol: "encode"}},
			wantUnqualified: []string{"encode"},
		},
		{
			name: "python aliased from import",
			path: "api/aliased.py",
			source: `from service.encoder import encode as enc


def aliased_handle(value):
    return enc(value)
`,
			wantImports:     []model.Import{{Alias: "enc", Path: "service.encoder", Symbol: "encode"}},
			wantUnqualified: []string{"enc"},
		},
		{
			name: "python module alias import",
			path: "api/attributes.py",
			source: `import service.encoder as encoder


def attribute_handle(value):
    return encoder.encode(value)
`,
			wantImports:   []model.Import{{Alias: "encoder", Path: "service.encoder"}},
			wantQualified: map[string]string{"encode": "encoder"},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.source))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			if !reflect.DeepEqual(result.Imports, tc.wantImports) {
				t.Fatalf("Imports = %#v, want %#v", result.Imports, tc.wantImports)
			}
			var qualified = make(map[string]string)
			var unqualified = make(map[string]bool)
			for _, tag := range result.Tags {
				if tag.Kind != model.KindRef {
					continue
				}
				if tag.Qualifier != "" {
					qualified[tag.Symbol] = tag.Qualifier
				} else {
					unqualified[tag.Symbol] = true
				}
			}
			for symbol, wantQualifier := range tc.wantQualified {
				if got := qualified[symbol]; got != wantQualifier {
					t.Fatalf("ref %q qualifier = %q, want %q", symbol, got, wantQualifier)
				}
			}
			for _, symbol := range tc.wantUnqualified {
				if !unqualified[symbol] {
					t.Fatalf("missing unqualified ref %q in tags %#v", symbol, result.Tags)
				}
			}
		})
	}
}

func TestParseFileExtractsScriptAndPHPImportsAndQualifiers(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	tests := []struct {
		name            string
		path            string
		source          string
		wantImports     []model.Import
		wantQualified   map[string]string
		wantUnqualified []string
	}{
		{
			name: "js named import",
			path: "js/api/use.js",
			source: `import { Target } from '../core/target';
export function Use() { return Target(); }
`,
			wantImports:     []model.Import{{Alias: "Target", Path: "../core/target", Symbol: "Target"}},
			wantUnqualified: []string{"Target"},
		},
		{
			name: "js aliased named import",
			path: "js/legacy/use.js",
			source: `import { Target as LocalTarget } from './target.js';
export function Use() { return LocalTarget(); }
`,
			wantImports:     []model.Import{{Alias: "LocalTarget", Path: "./target.js", Symbol: "Target"}},
			wantUnqualified: []string{"LocalTarget"},
		},
		{
			name: "js namespace import",
			path: "js/api/ns.js",
			source: `import * as core from '../core/target';
export function Use() { return core.Target(); }
`,
			wantImports:   []model.Import{{Alias: "core", Path: "../core/target"}},
			wantQualified: map[string]string{"Target": "core"},
		},
		{
			name: "ts named import",
			path: "ts/api/use.ts",
			source: `import { Target } from '../core/target';
export function Use(): string { return Target(); }
`,
			wantImports:     []model.Import{{Alias: "Target", Path: "../core/target", Symbol: "Target"}},
			wantUnqualified: []string{"Target"},
		},
		{
			name: "php aliased use and static call",
			path: "php/api/UseAlias.php",
			source: `<?php
namespace Api;
use Legacy\Target as LegacyTarget;
class UseAlias { public function handle(): void { LegacyTarget::Run(); } }
`,
			wantImports:   []model.Import{{Alias: "LegacyTarget", Path: `Legacy\Target`}},
			wantQualified: map[string]string{"Run": "LegacyTarget"},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.source))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			if !reflect.DeepEqual(result.Imports, tc.wantImports) {
				t.Fatalf("Imports = %#v, want %#v", result.Imports, tc.wantImports)
			}
			qualified := make(map[string]string)
			unqualified := make(map[string]bool)
			for _, tag := range result.Tags {
				if tag.Kind != model.KindRef {
					continue
				}
				if tag.Qualifier != "" {
					qualified[tag.Symbol] = tag.Qualifier
				} else {
					unqualified[tag.Symbol] = true
				}
			}
			for symbol, want := range tc.wantQualified {
				if got := qualified[symbol]; got != want {
					t.Fatalf("ref %q qualifier = %q, want %q", symbol, got, want)
				}
			}
			for _, symbol := range tc.wantUnqualified {
				if !unqualified[symbol] {
					t.Fatalf("missing unqualified ref %q in tags %#v", symbol, result.Tags)
				}
			}
		})
	}
}

func TestParseFileExtractsPHPConstantsAndProperties(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()
	result, err := engine.ParseFile(context.Background(), "models/Ticket.php", []byte(`<?php
class Ticket {
    const TYPE_REFURBISH = "refurbish";
    protected $returnItems = [];
    protected function getIsVoidable() {
        return count($this->returnItems) == 0;
    }
}
`))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	want := map[string]bool{"TYPE_REFURBISH": false, "returnItems": false, "getIsVoidable": false}
	for _, tag := range result.Tags {
		if tag.Kind != model.KindDef {
			continue
		}
		if _, ok := want[tag.Symbol]; ok {
			want[tag.Symbol] = true
		}
	}
	for symbol, found := range want {
		if !found {
			t.Fatalf("missing PHP definition %q in tags: %#v", symbol, result.Tags)
		}
	}
}

func TestParseFileExtractsJVMAndRustImportsAndQualifiers(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	tests := []struct {
		name          string
		path          string
		source        string
		wantImports   []model.Import
		wantQualified map[string]string
	}{
		{
			name: "java import and static call",
			path: "java/api/UseCore.java",
			source: `package api;
import core.Target;
public class UseCore {
    public void Handle() { Target.Run(); }
}
`,
			wantImports:   []model.Import{{Alias: "Target", Path: "core.Target"}},
			wantQualified: map[string]string{"Run": "Target"},
		},
		{
			name: "csharp alias import and static call",
			path: "csharp/api/UseCore.cs",
			source: `using CoreTarget = core.Target;
namespace api {
    public class UseCore {
        public void Handle() { CoreTarget.Run(); }
    }
}
`,
			wantImports:   []model.Import{{Alias: "CoreTarget", Path: "core.Target"}},
			wantQualified: map[string]string{"Run": "CoreTarget"},
		},
		{
			name: "kotlin plain import and call",
			path: "kotlin/api/UseCore.kt",
			source: `package api
import core.Target
fun useCore() { Target.run() }
`,
			wantImports:   []model.Import{{Alias: "Target", Path: "core.Target"}},
			wantQualified: map[string]string{"run": "Target"},
		},
		{
			name: "kotlin alias import and call",
			path: "kotlin/api/UseLegacy.kt",
			source: `package api
import legacy.Target as LegacyTarget
fun useLegacy() { LegacyTarget.run() }
`,
			wantImports:   []model.Import{{Alias: "LegacyTarget", Path: "legacy.Target"}},
			wantQualified: map[string]string{"run": "LegacyTarget"},
		},
		{
			name: "rust scoped use and call",
			path: "rust/api_core.rs",
			source: `use crate::core::Target;
pub fn use_core() { Target::run(); }
`,
			wantImports:   []model.Import{{Alias: "Target", Path: "crate::core", Symbol: "Target"}},
			wantQualified: map[string]string{"run": "Target"},
		},
		{
			name: "rust alias use and call",
			path: "rust/api_legacy.rs",
			source: `use crate::legacy::Target as LegacyTarget;
pub fn use_legacy() { LegacyTarget::run(); }
`,
			wantImports:   []model.Import{{Alias: "LegacyTarget", Path: "crate::legacy", Symbol: "Target"}},
			wantQualified: map[string]string{"run": "LegacyTarget"},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.source))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			if !reflect.DeepEqual(result.Imports, tc.wantImports) {
				t.Fatalf("Imports = %#v, want %#v", result.Imports, tc.wantImports)
			}
			qualified := make(map[string]string)
			for _, tag := range result.Tags {
				if tag.Kind == model.KindRef && tag.Qualifier != "" {
					qualified[tag.Symbol] = tag.Qualifier
				}
			}
			for symbol, want := range tc.wantQualified {
				if got := qualified[symbol]; got != want {
					t.Fatalf("ref %q qualifier = %q, want %q; tags=%#v", symbol, got, want, result.Tags)
				}
			}
		})
	}
}

func TestParseFileExtractsMultiLanguageInterfaceMetadata(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	tests := []struct {
		name           string
		path           string
		source         string
		method         string
		interfaceOwner string
		concreteOwner  string
		bindingName    string
		bindingType    string
	}{
		{
			name: "java",
			path: "java/iface/Use.java",
			source: `package iface;
interface Storer { void save(); void load(); }
class Store implements Storer { public void save() {} public void load() {} }
class Use { public void run(Storer store) { store.save(); } }
`,
			method:         "save",
			interfaceOwner: "Storer",
			concreteOwner:  "Store",
			bindingName:    "store",
			bindingType:    "Storer",
		},
		{
			name: "csharp",
			path: "csharp/iface/Use.cs",
			source: `namespace iface {
  interface Storer { void Save(); void Load(); }
  class Store : Storer { public void Save() {} public void Load() {} }
  class Use { public void Run(Storer store) { store.Save(); } }
}`,
			method:         "Save",
			interfaceOwner: "Storer",
			concreteOwner:  "Store",
			bindingName:    "store",
			bindingType:    "Storer",
		},
		{
			name: "kotlin",
			path: "kotlin/iface/Use.kt",
			source: `package iface
interface Storer { fun save(); fun load() }
class Store : Storer { override fun save() {} override fun load() {} }
fun use(store: Storer) { store.save() }
`,
			method:         "save",
			interfaceOwner: "Storer",
			concreteOwner:  "Store",
			bindingName:    "store",
			bindingType:    "Storer",
		},
		{
			name: "rust",
			path: "rust/iface/usage.rs",
			source: `trait Storer { fn save(&self); fn load(&self); }
struct Store;
impl Storer for Store { fn save(&self) {} fn load(&self) {} }
fn usage(store: &Storer) { store.save(); }
`,
			method:         "save",
			interfaceOwner: "Storer",
			concreteOwner:  "Store",
			bindingName:    "store",
			bindingType:    "Storer",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.source))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			foundInterface := false
			foundConcrete := false
			for _, tag := range result.Tags {
				if tag.Kind != model.KindDef || tag.Symbol != tc.method {
					continue
				}
				if tag.Interface && tag.Receiver == tc.interfaceOwner {
					foundInterface = true
				}
				if !tag.Interface && tag.Receiver == tc.concreteOwner {
					foundConcrete = true
				}
			}
			if !foundInterface {
				t.Fatalf("missing interface method %q owner %q: %#v", tc.method, tc.interfaceOwner, result.Tags)
			}
			if !foundConcrete {
				t.Fatalf("missing concrete method %q receiver %q: %#v", tc.method, tc.concreteOwner, result.Tags)
			}
			foundBinding := false
			for _, binding := range result.TypeBindings {
				if binding.Name == tc.bindingName && binding.Type == tc.bindingType {
					foundBinding = true
				}
			}
			if !foundBinding {
				t.Fatalf("missing type binding %s:%s in %#v", tc.bindingName, tc.bindingType, result.TypeBindings)
			}
			foundRef := false
			for _, tag := range result.Tags {
				if tag.Kind == model.KindRef && tag.Symbol == tc.method && tag.Qualifier == tc.bindingName {
					foundRef = true
				}
			}
			if !foundRef {
				t.Fatalf("missing qualified ref %s.%s in %#v", tc.bindingName, tc.method, result.Tags)
			}
		})
	}
}

func TestParseFileExtractsGoMethodsAndTypeBindings(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	source := `package sample

type Storer interface {
	Save(value string) error
	Load(key string) (string, error)
}

type Store struct{}

func (s *Store) Save(value string) error {
	return nil
}

func (s *Store) Load(key string) (string, error) {
	return key, nil
}

func Run(store Storer) error {
	return store.Save("x")
}
`
	result, err := engine.ParseFile(context.Background(), "sample.go", []byte(source))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	type defKey struct {
		symbol          string
		receiver        string
		interfaceMethod bool
	}
	defs := make(map[defKey]bool)
	for _, tag := range result.Tags {
		if tag.Kind == model.KindDef {
			defs[defKey{symbol: tag.Symbol, receiver: tag.Receiver, interfaceMethod: tag.Interface}] = true
		}
	}
	wantDefs := []defKey{
		{symbol: "Storer"},
		{symbol: "Store"},
		{symbol: "Run"},
		{symbol: "Save", receiver: "Storer", interfaceMethod: true},
		{symbol: "Load", receiver: "Storer", interfaceMethod: true},
		{symbol: "Save", receiver: "Store"},
		{symbol: "Load", receiver: "Store"},
	}
	for _, want := range wantDefs {
		if !defs[want] {
			t.Fatalf("missing def tag %+v in tags %#v", want, result.Tags)
		}
	}

	bindings := make(map[model.TypeBinding]bool)
	for _, binding := range result.TypeBindings {
		bindings[binding] = true
	}
	for _, want := range []model.TypeBinding{
		{Name: "store", Type: "Storer"},
		{Name: "s", Type: "Store"},
		{Name: "value", Type: "string"},
	} {
		if !bindings[want] {
			t.Fatalf("missing type binding %+v in %#v", want, result.TypeBindings)
		}
	}

	foundQualified := false
	for _, tag := range result.Tags {
		if tag.Kind == model.KindRef && tag.Symbol == "Save" && tag.Qualifier == "store" {
			foundQualified = true
		}
	}
	if !foundQualified {
		t.Fatalf("missing qualified Save reference with qualifier store in %#v", result.Tags)
	}
}

func TestParseFileExtractsGoTopLevelConstAndVarDefinitions(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	source := `package main

const Version = "0.1.0"

var ErrNotFound = errors.New("not found")

func use() {
	var local = 1
	_ = local
}
`
	result, err := engine.ParseFile(context.Background(), "main.go", []byte(source))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	defs := make(map[string]bool)
	for _, tag := range result.Tags {
		if tag.Kind == model.KindDef {
			defs[tag.Symbol] = true
		}
	}
	for _, want := range []string{"Version", "ErrNotFound", "use"} {
		if !defs[want] {
			t.Fatalf("missing top-level Go definition %q in %#v", want, result.Tags)
		}
	}
	if defs["local"] {
		t.Fatalf("local var shouldn't be extracted as top-level definition: %#v", result.Tags)
	}
}

func TestParseFileExtractsJavaScriptFunctions(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	source := `function ping() {
  return "pong";
}

const handler = (value) => value;

module.exports = { ping, handler };
`
	result, err := engine.ParseFile(context.Background(), "app.js", []byte(source))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	if result.Language != languages.LanguageJavaScript {
		t.Fatalf("language = %q, want javascript", result.Language)
	}
	defs := make(map[string]bool)
	for _, tag := range result.Tags {
		if tag.Kind == model.KindDef {
			defs[tag.Symbol] = true
		}
	}
	for _, want := range []string{"ping", "handler"} {
		if !defs[want] {
			t.Fatalf("missing JavaScript definition %q in %#v", want, result.Tags)
		}
	}
}

func TestEmbeddedQueriesCompileForSupportedGrammars(t *testing.T) {
	t.Parallel()

	resolver := languages.NewResolver(languages.Options{})
	supported := []languages.Language{
		languages.LanguageArduino,
		languages.LanguageC,
		languages.LanguageCPP,
		languages.LanguageCSharp,
		languages.LanguageD,
		languages.LanguageDart,
		languages.LanguageElisp,
		languages.LanguageElixir,
		languages.LanguageElm,
		languages.LanguageGo,
		languages.LanguageHCL,
		languages.LanguageJava,
		languages.LanguageJavaScript,
		languages.LanguageJSON,
		languages.LanguageKotlin,
		languages.LanguageLua,
		languages.LanguageMarkdown,
		languages.LanguageOCaml,
		languages.LanguagePHP,
		languages.LanguagePython,
		languages.LanguageQL,
		languages.LanguageRuby,
		languages.LanguageRust,
		languages.LanguageScala,
		languages.LanguageSolidity,
		languages.LanguageSwift,
		languages.LanguageTOML,
		languages.LanguageTypeScript,
		languages.LanguageYAML,
	}
	for _, lang := range supported {
		queryText, err := resolver.LoadQuery(lang)
		if err != nil {
			t.Fatalf("LoadQuery(%q) returned error: %v", lang, err)
		}
		grammar := LanguageGrammar(lang)
		if grammar == nil {
			t.Fatalf("LanguageGrammar(%q) returned nil", lang)
		}
		if _, err := sitter.NewQuery(grammar, queryText); err != nil {
			t.Fatalf("embedded query for %q does not compile: %v", lang, err)
		}
	}
}

func TestAdvertisedLanguagesParseMinimalFixture(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	fixtures := []struct {
		path    string
		content string
	}{
		{path: "main.ino", content: "void setup() {}\nvoid loop() {}\n"},
		{path: "main.c", content: "int main(void) { return 0; }\n"},
		{path: "main.cpp", content: "int main() { return 0; }\n"},
		{path: "main.cs", content: "class Sample { void Run() {} }\n"},
		{path: "main.d", content: "module sample;\nvoid main() {}\n"},
		{path: "main.dart", content: "void main() {}\n"},
		{path: "main.el", content: "(defun sample () nil)\n"},
		{path: "main.ex", content: "defmodule Sample do\n  def run, do: :ok\nend\n"},
		{path: "main.elm", content: "module Sample exposing (run)\n\nrun = 1\n"},
		{path: "main.go", content: "package main\nfunc main() {}\n"},
		{path: "main.hcl", content: "variable \"name\" {\n  type = string\n}\n"},
		{path: "main.java", content: "class Sample { void run() {} }\n"},
		{path: "main.js", content: "function run() {}\n"},
		{path: "main.kt", content: "fun run() {}\n"},
		{path: "main.lua", content: "function run() end\n"},
		{path: "main.ml", content: "let run () = ()\n"},
		{path: "main.php", content: "<?php\nfunction run() {}\n"},
		{path: "main.py", content: "def run():\n    pass\n"},
		{path: "main.ql", content: "predicate run() { none() }\n"},
		{path: "main.rb", content: "def run\nend\n"},
		{path: "main.rs", content: "fn run() {}\n"},
		{path: "main.scala", content: "object Sample { def run(): Unit = () }\n"},
		{path: "main.sol", content: "contract Sample { function run() public {} }\n"},
		{path: "main.swift", content: "func run() {}\n"},
		{path: "main.ts", content: "function run(): void {}\n"},
		{path: "main.md", content: "# Sample\n"},
		{path: "main.json", content: "{\"name\": \"sample\"}\n"},
		{path: "main.yaml", content: "name: sample\n"},
		{path: "main.toml", content: "name = \"sample\"\n"},
	}

	for _, tc := range fixtures {
		tc := tc
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.content))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			if len(result.Tags) == 0 {
				t.Fatalf("minimal fixture produced no tags: %#v", result)
			}
		})
	}
}

func TestParseFileExtractsCSharpLuaRubyDefinitions(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	tests := []struct {
		name     string
		path     string
		source   string
		wantDefs []string
		wantLang languages.Language
	}{
		{
			name: "csharp",
			path: "Store.cs",
			source: `using System;
namespace Demo {
  public interface IStore : IBase { void Save(string value); }
  public class Store : BaseStore, IStore {
    public void Save(string value) { Console.WriteLine(value); }
  }
}
`,
			wantDefs: []string{"Demo", "IStore", "Store", "Save"},
			wantLang: languages.LanguageCSharp,
		},
		{
			name: "lua",
			path: "store.lua",
			source: `local M = {}
function M.greet(name)
  return "hello " .. name
end
function M:method(name)
  return name
end
local handler = function(x) return x end
M.greet("x")
return M
`,
			wantDefs: []string{"greet", "method", "handler"},
			wantLang: languages.LanguageLua,
		},
		{
			name: "ruby",
			path: "store.rb",
			source: `class Store < Base
  def save(value)
    puts value
  end

  def self.build
    new
  end
end

module Helpers
  def helper
    save("x")
  end
end
`,
			wantDefs: []string{"Store", "save", "build", "Helpers", "helper"},
			wantLang: languages.LanguageRuby,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.source))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			if result.Language != tc.wantLang {
				t.Fatalf("language = %q, want %q", result.Language, tc.wantLang)
			}
			defs := make(map[string]bool)
			for _, tag := range result.Tags {
				if tag.Kind == model.KindDef {
					defs[tag.Symbol] = true
				}
			}
			for _, want := range tc.wantDefs {
				if !defs[want] {
					t.Fatalf("missing def %q in %#v", want, result.Tags)
				}
			}
		})
	}
}

func TestParseFileMinimalQueryLeavesImportsEmpty(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := NewEngine(languages.NewResolver(languages.Options{QueryDir: queryDir}))
	defer engine.Close()

	result, err := engine.ParseFile(context.Background(), "main.go", []byte("package main\nfunc main() {}\n"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	if len(result.Imports) != 0 {
		t.Fatalf("minimal query produced imports: %#v", result.Imports)
	}
	if len(result.Tags) != 1 || result.Tags[0].Qualifier != "" {
		t.Fatalf("minimal query tags = %#v", result.Tags)
	}
}

func TestZeroValueEngineCompilesTransientQuery(t *testing.T) {
	queryDir := t.TempDir()
	writeQuery(t, queryDir, "go.scm", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)

	engine := Engine{resolver: languages.NewResolver(languages.Options{QueryDir: queryDir})}
	defer engine.Close()

	source := []byte("package main\nfunc main() {}\n")
	for i := 0; i < 2; i++ {
		result, err := engine.ParseFile(context.Background(), "main.go", source)
		if err != nil {
			t.Fatalf("ParseFile %d returned error: %v", i, err)
		}
		if len(result.Tags) != 1 || result.Tags[0].Symbol != "main" {
			t.Fatalf("ParseFile %d tags = %#v", i, result.Tags)
		}
	}
}

func TestParseFileExtractsPHPTypeBindingsAndMemberQualifiers(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()
	result, err := engine.ParseFile(context.Background(), "app/Engine.php", []byte(`<?php
class Engine {
    private GuardResolver $resolver;
    public function run(Workflow $wf, GuardContext $ctx): Result {
        return $this->resolver->resolve($wf->status(), $ctx);
    }
}
`))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	bindings := map[string]string{}
	for _, binding := range result.TypeBindings {
		bindings[binding.Name] = binding.Type
	}
	if bindings["resolver"] != "GuardResolver" || bindings["wf"] != "Workflow" || bindings["ctx"] != "GuardContext" {
		t.Fatalf("PHP type bindings = %#v", result.TypeBindings)
	}
	qualified := map[string]string{}
	receivers := map[string]string{}
	for _, tag := range result.Tags {
		if tag.Kind == model.KindDef && tag.Symbol == "run" {
			receivers["run"] = tag.Receiver
		}
		if tag.Kind == model.KindRef && tag.Qualifier != "" {
			qualified[tag.Symbol] = tag.Qualifier
		}
	}
	if receivers["run"] != "Engine" {
		t.Fatalf("PHP method receiver = %q, want Engine", receivers["run"])
	}
	if qualified["resolve"] != "resolver" || qualified["status"] != "wf" {
		t.Fatalf("PHP member call qualifiers = %#v", qualified)
	}
}
