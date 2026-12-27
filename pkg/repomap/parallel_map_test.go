package repomap

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

type comparableMapResult struct {
	RenderedMap  string
	Warnings     []string
	RankedTags   []model.RankedTag
	Files        []model.FileReport
	TokenCount   int
	TokenLimit   int
	Truncated    bool
	ChangedFiles []string
}

func TestGenerateRepoMapParallelMatchesSequential(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("f%02d.go", i)
		if i%2 == 0 {
			writeFile(t, filepath.Join(root, name), fmt.Sprintf("package p\nfunc F%02d() { F%02d() }\n", i, i+1))
		} else {
			writeFile(t, filepath.Join(root, name), fmt.Sprintf("package p\nfunc F%02d() {}\n", i))
		}
	}
	writeFile(t, filepath.Join(root, "notes.unknown"), "unsupported fixture\n")
	writeFile(t, filepath.Join(root, "long.go"), "package p\nvar Long = \""+strings.Repeat("x", 80)+"\"\n")

	run := func(workers int, cacheDir string) (comparableMapResult, []string) {
		t.Helper()
		var parsed []string
		result, report, err := generateRepoMapWithHooks(context.Background(), Input{
			Root:          root,
			CacheDir:      cacheDir,
			TokenLimit:    8192,
			MaxLineLength: 64,
			Workers:       workers,
			Tokenizer:     stubTokenizer{},
		}, func(rel string) { parsed = append(parsed, rel) }, nil)
		if err != nil {
			t.Fatalf("GenerateRepoMap(workers=%d) returned error: %v", workers, err)
		}
		return comparableMapResult{
			RenderedMap:  report.RenderedMap,
			Warnings:     report.Warnings,
			RankedTags:   result.RankedTags,
			Files:        result.Files,
			TokenCount:   report.TokenCount,
			TokenLimit:   report.TokenLimit,
			Truncated:    report.Truncated,
			ChangedFiles: report.ChangedFiles,
		}, parsed
	}

	seq, seqParsed := run(1, "")
	par, parParsed := run(4, "")
	if !reflect.DeepEqual(seq, par) {
		t.Fatalf("parallel output differs from sequential\n seq: %#v\n par: %#v", seq, par)
	}
	if len(seqParsed) != len(parParsed) || len(parParsed) == 0 {
		t.Fatalf("parse hook counts differ: seq=%d par=%d", len(seqParsed), len(parParsed))
	}

	// Repeat parallel run with disk cache enabled to cover concurrent cache I/O.
	parCached, _ := run(4, t.TempDir())
	if !reflect.DeepEqual(seq, parCached) {
		t.Fatalf("cached parallel output differs from sequential\n seq: %#v\n par: %#v", seq, parCached)
	}
}
