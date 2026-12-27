package parser

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/languages"
)

var update = flag.Bool("update", false, "regenerate golden files")

// goldenFailure is the JSON wire shape for FileFailure.
// Err stores failure.Err.Error() because error interface values are not
// directly stable/marshalable for snapshot comparisons.
type goldenFailure struct {
	Path string `json:"path"`
	Err  string `json:"error"`
}

// goldenSnapshot defines the snapshot contract for ParseFiles golden tests:
// ordered success payloads and ordered stringified failures.
type goldenSnapshot struct {
	Results  []FileResult    `json:"results"`
	Failures []goldenFailure `json:"failures"`
}

func loadFixture(t *testing.T, dir string) []FileInput {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read fixture dir %q: %v", dir, err)
	}

	inputs := make([]FileInput, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if filepath.Ext(entry.Name()) == ".json" && strings.HasSuffix(entry.Name(), ".golden.json") {
			continue
		}

		path := filepath.Join(dir, entry.Name())
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read fixture file %q: %v", path, readErr)
		}

		inputs = append(inputs, FileInput{Path: entry.Name(), Content: content})
	}

	slices.SortFunc(inputs, func(a, b FileInput) int {
		if a.Path < b.Path {
			return -1
		}
		if a.Path > b.Path {
			return 1
		}
		return 0
	})

	return inputs
}

func TestParseFilesGolden(t *testing.T) {
	// Concurrency safety coverage command: go test -race ./pkg/parser
	engine := NewEngine(languages.NewResolver(languages.Options{}))

	fixtures := []struct {
		name        string
		wantFailure bool
		wantSuccess bool
	}{
		{name: "go-sample", wantFailure: true, wantSuccess: true},
		{name: "python-sample", wantFailure: false, wantSuccess: true},
	}

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			ctx := context.Background()
			fixtureDir := filepath.Join("testdata", fixture.name)
			inputs := loadFixture(t, fixtureDir)

			results, failures := engine.ParseFiles(ctx, inputs, ParseFilesOpts{Workers: 2})
			if fixture.wantSuccess && len(results) == 0 {
				t.Fatalf("expected at least one successful result for %q", fixture.name)
			}
			if fixture.wantFailure && len(failures) == 0 {
				t.Fatalf("expected at least one failure for %q", fixture.name)
			}

			wireFailures := make([]goldenFailure, 0, len(failures))
			for _, failure := range failures {
				wireFailures = append(wireFailures, goldenFailure{Path: failure.Path, Err: failure.Err.Error()})
			}

			snap := goldenSnapshot{Results: results, Failures: wireFailures}
			actual, err := json.MarshalIndent(snap, "", "  ")
			if err != nil {
				t.Fatalf("marshal actual snapshot for %q: %v", fixture.name, err)
			}
			actual = append(actual, '\n')

			goldenPath := filepath.Join("testdata", fixture.name+".golden.json")
			if *update {
				if err := os.WriteFile(goldenPath, actual, 0o644); err != nil {
					t.Fatalf("write golden file %q: %v", goldenPath, err)
				}
				return
			}

			expected, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("read golden file %q: %v", goldenPath, err)
			}
			if !bytes.Equal(expected, actual) {
				t.Fatalf("golden mismatch for %q\n--- expected ---\n%s\n--- actual ---\n%s", fixture.name, expected, actual)
			}
		})
	}
}

func TestParseFilesGoldenUpdateRegenerates(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping golden update test in short mode")
	}

	workdir := t.TempDir()
	copyDir(t, filepath.Join("testdata", "go-sample"), filepath.Join(workdir, "testdata", "go-sample"))

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	inputs := loadFixture(t, filepath.Join(workdir, "testdata", "go-sample"))
	results, failures := engine.ParseFiles(context.Background(), inputs, ParseFilesOpts{Workers: 2})

	wireFailures := make([]goldenFailure, 0, len(failures))
	for _, failure := range failures {
		wireFailures = append(wireFailures, goldenFailure{Path: failure.Path, Err: failure.Err.Error()})
	}

	snap := goldenSnapshot{Results: results, Failures: wireFailures}
	expected, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatalf("marshal expected golden content: %v", err)
	}
	expected = append(expected, '\n')

	goldenPath := filepath.Join(workdir, "testdata", "go-sample.golden.json")
	if err := os.WriteFile(goldenPath, []byte("stale\n"), 0o644); err != nil {
		t.Fatalf("seed stale golden file: %v", err)
	}

	originalUpdate := *update
	*update = true
	t.Cleanup(func() { *update = originalUpdate })

	writeOrCompareGolden(t, goldenPath, expected)

	actual, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read regenerated golden file: %v", err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("golden update did not regenerate expected content\n--- expected ---\n%s\n--- actual ---\n%s", expected, actual)
	}

	*update = false
	writeOrCompareGolden(t, goldenPath, expected)
}

func TestParseFilesGoldenRegressionDetection(t *testing.T) {
	workdir := t.TempDir()
	copyDir(t, filepath.Join("testdata", "python-sample"), filepath.Join(workdir, "testdata", "python-sample"))

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	inputs := loadFixture(t, filepath.Join(workdir, "testdata", "python-sample"))
	results, failures := engine.ParseFiles(context.Background(), inputs, ParseFilesOpts{Workers: 2})

	wireFailures := make([]goldenFailure, 0, len(failures))
	for _, failure := range failures {
		wireFailures = append(wireFailures, goldenFailure{Path: failure.Path, Err: failure.Err.Error()})
	}

	snap := goldenSnapshot{Results: results, Failures: wireFailures}
	actual, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatalf("marshal current snapshot: %v", err)
	}
	actual = append(actual, '\n')

	goldenPath := filepath.Join(workdir, "testdata", "python-sample.golden.json")
	if err := os.WriteFile(goldenPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write intentionally stale golden: %v", err)
	}

	originalUpdate := *update
	*update = false
	t.Cleanup(func() { *update = originalUpdate })

	if err := compareGolden(goldenPath, actual); err == nil {
		t.Fatalf("expected regression detection mismatch error, got nil")
	}
}

func writeOrCompareGolden(t *testing.T, goldenPath string, actual []byte) {
	t.Helper()

	if *update {
		if err := os.WriteFile(goldenPath, actual, 0o644); err != nil {
			t.Fatalf("write golden file %q: %v", goldenPath, err)
		}
		return
	}

	if err := compareGolden(goldenPath, actual); err != nil {
		t.Fatalf("%v", err)
	}
}

func compareGolden(goldenPath string, actual []byte) error {
	expected, err := os.ReadFile(goldenPath)
	if err != nil {
		return err
	}
	if !bytes.Equal(expected, actual) {
		return fmt.Errorf("golden mismatch for %q\n--- expected ---\n%s\n--- actual ---\n%s", goldenPath, expected, actual)
	}
	return nil
}

func copyDir(t *testing.T, srcDir, dstDir string) {
	t.Helper()

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatalf("read source dir %q: %v", srcDir, err)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatalf("create destination dir %q: %v", dstDir, err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		srcPath := filepath.Join(srcDir, entry.Name())
		dstPath := filepath.Join(dstDir, entry.Name())

		content, readErr := os.ReadFile(srcPath)
		if readErr != nil {
			t.Fatalf("read source file %q: %v", srcPath, readErr)
		}
		if writeErr := os.WriteFile(dstPath, content, 0o644); writeErr != nil {
			t.Fatalf("write destination file %q: %v", dstPath, writeErr)
		}
	}
}
