//go:build parity

// Package repomap parity integration tests compare Go output against checked-in
// Python baselines using three assertions: file inclusion overlap (>=95%),
// rank trend correlation via Spearman rho (>=0.60), and token-count proximity
// (+/-45%). Tests are build-tag isolated to keep default `go test ./...` fast.
// repoRoot() resolves root deterministically from this source file location.
package repomap

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/alecnm/struktura/pkg/token"
)

const parityTokenLimit = 4096

const (
	parityMinFileOverlap = 0.95
	parityMinSpearmanRho = 0.60
	parityTokenTolerance = 0.45
)

func TestParity(t *testing.T) {
	reposDir := filepath.Join(repoRoot(), "testdata", "parity", "repos")
	baselinesDir := filepath.Join(repoRoot(), "testdata", "parity", "baselines")

	entries, err := os.ReadDir(reposDir)
	if err != nil {
		t.Fatalf("read repos dir: %v", err)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			snapshotPath := filepath.Join(reposDir, name)
			baseline, hasJSON := loadBaseline(t, baselinesDir, name)

			result, report, err := GenerateRepoMap(context.Background(), Input{
				Root:       snapshotPath,
				TokenLimit: parityTokenLimit,
				Tokenizer:  token.TikTokenizer{},
			})
			if err != nil {
				t.Fatalf("GenerateRepoMap(%s): %v", name, err)
			}

			assertFileOverlap(t, goFileSet(result), pyFileSet(baseline), parityMinFileOverlap)

			if hasJSON {
				n := min3(len(baseline.Files), len(result.RankedTags), 10)
				assertSpearmanRho(t, topNFromBaseline(baseline, n), extractTopN(result.RankedTags, n), parityMinSpearmanRho)
			} else {
				t.Log("rank assertion skipped: no report.json in baseline")
			}

			if hasJSON && baseline.TokenCount > 0 {
				assertTokenBudget(t, report.TokenCount, baseline.TokenCount, parityTokenTolerance)
			}
		})
	}
}

func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("parity: cannot determine source file path")
	}

	return filepath.Join(filepath.Dir(file), "..", "..")
}
