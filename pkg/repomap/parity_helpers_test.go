//go:build parity

// Package repomap parity helpers implement test-only baseline decoding and
// tolerance assertions used by the parity suite. The Spearman correlation helper
// follows ρ = 1 - (6Σd²)/(n(n²-1)) over shared ranked files.
package repomap

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

// ParityBaselineFile represents one entry in the Python baseline ranked list.
type ParityBaselineFile struct {
	Path string  `json:"path"`
	Rank float64 `json:"rank"`
}

// ParityBaseline is the decoded report.json for one snapshot.
type ParityBaseline struct {
	PythonVersion string               `json:"python_repomapper_version"`
	Snapshot      string               `json:"snapshot"`
	TokenLimit    int                  `json:"token_limit"`
	TokenCount    int                  `json:"token_count"`
	Files         []ParityBaselineFile `json:"files"`
	MapText       string               `json:"map_text,omitempty"`
}

func loadBaseline(t *testing.T, baselinesDir, name string) (ParityBaseline, bool) {
	t.Helper()

	path := filepath.Join(baselinesDir, name, "report.json")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ParityBaseline{}, false
		}
		t.Fatalf("open baseline %q: %v", path, err)
	}
	defer f.Close()

	var baseline ParityBaseline
	if err := json.NewDecoder(f).Decode(&baseline); err != nil {
		t.Fatalf("decode baseline %q: %v", path, err)
	}

	if baseline.Snapshot == "" {
		baseline.Snapshot = name
	}

	return baseline, true
}

func goFileSet(result model.MapResult) map[string]struct{} {
	set := make(map[string]struct{}, len(result.RankedTags))
	for _, tag := range result.RankedTags {
		if tag.File == "" {
			continue
		}
		set[tag.File] = struct{}{}
	}
	return set
}

func pyFileSet(baseline ParityBaseline) map[string]struct{} {
	set := make(map[string]struct{}, len(baseline.Files))
	for _, file := range baseline.Files {
		if file.Path == "" {
			continue
		}
		set[file.Path] = struct{}{}
	}
	return set
}

func missingFiles(goFiles, pyFiles map[string]struct{}) []string {
	missing := make([]string, 0)
	for file := range pyFiles {
		if _, ok := goFiles[file]; !ok {
			missing = append(missing, file)
		}
	}
	sort.Strings(missing)
	return missing
}

func assertFileOverlap(t *testing.T, goFiles, pyFiles map[string]struct{}, threshold float64) {
	t.Helper()

	ratio, missing, ok := fileOverlap(goFiles, pyFiles)
	if !ok {
		t.Log("file overlap skipped: baseline file set is empty")
		return
	}

	if ratio < threshold {
		t.Errorf("file overlap %.4f below threshold %.4f: missing=%v", ratio, threshold, missing)
	}
}

func fileOverlap(goFiles, pyFiles map[string]struct{}) (ratio float64, missing []string, ok bool) {
	if len(pyFiles) == 0 {
		return 0, nil, false
	}

	missing = missingFiles(goFiles, pyFiles)
	shared := len(pyFiles) - len(missing)
	ratio = float64(shared) / float64(len(pyFiles))
	return ratio, missing, true
}

func extractTopN(tags []model.RankedTag, n int) []string {
	if n <= 0 {
		return nil
	}

	out := make([]string, 0, n)
	seen := make(map[string]struct{}, n)
	for _, tag := range tags {
		if len(out) >= n {
			break
		}
		if tag.File == "" {
			continue
		}
		if _, ok := seen[tag.File]; ok {
			continue
		}
		seen[tag.File] = struct{}{}
		out = append(out, tag.File)
	}

	return out
}

func topNFromBaseline(baseline ParityBaseline, n int) []string {
	if n <= 0 {
		return nil
	}

	if hasRankTies(baseline.Files) {
		order := topNFromMapText(baseline.MapText, baseline.Files, n)
		if len(order) >= n {
			return order
		}
	}

	out := make([]string, 0, n)
	seen := make(map[string]struct{}, n)
	for _, file := range baseline.Files {
		if len(out) >= n {
			break
		}
		if file.Path == "" {
			continue
		}
		if _, ok := seen[file.Path]; ok {
			continue
		}
		seen[file.Path] = struct{}{}
		out = append(out, file.Path)
	}

	return out
}

func hasRankTies(files []ParityBaselineFile) bool {
	if len(files) < 2 {
		return false
	}
	seen := make(map[float64]struct{}, len(files))
	for _, file := range files {
		if _, ok := seen[file.Rank]; ok {
			return true
		}
		seen[file.Rank] = struct{}{}
	}
	return false
}

func topNFromMapText(mapText string, files []ParityBaselineFile, n int) []string {
	if strings.TrimSpace(mapText) == "" || n <= 0 {
		return nil
	}

	allowed := make(map[string]struct{}, len(files))
	for _, file := range files {
		if file.Path == "" {
			continue
		}
		allowed[file.Path] = struct{}{}
	}

	out := make([]string, 0, n)
	seen := make(map[string]struct{}, n)
	for _, line := range strings.Split(mapText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasSuffix(line, ":") {
			continue
		}
		path := strings.TrimSuffix(line, ":")
		if _, ok := allowed[path]; !ok {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		out = append(out, path)
		if len(out) >= n {
			break
		}
	}

	return out
}

func spearmanRho(pyOrder, goOrder []string) float64 {
	if len(pyOrder) < 2 || len(goOrder) < 2 {
		return math.NaN()
	}

	goSet := make(map[string]struct{}, len(goOrder))
	for _, file := range goOrder {
		goSet[file] = struct{}{}
	}

	shared := make([]string, 0, min(len(pyOrder), len(goOrder)))
	sharedSet := make(map[string]struct{}, len(pyOrder))
	for _, file := range pyOrder {
		if _, ok := goSet[file]; !ok {
			continue
		}
		if _, seen := sharedSet[file]; seen {
			continue
		}
		sharedSet[file] = struct{}{}
		shared = append(shared, file)
	}
	if len(shared) < 2 {
		return math.NaN()
	}

	pyRank := makeSharedRankMap(pyOrder, sharedSet)
	goRank := makeSharedRankMap(goOrder, sharedSet)

	var dSq float64
	for _, file := range shared {
		d := pyRank[file] - goRank[file]
		dSq += d * d
	}

	n := float64(len(shared))
	return 1.0 - (6.0*dSq)/(n*(n*n-1.0))
}

func makeSharedRankMap(order []string, shared map[string]struct{}) map[string]float64 {
	ranks := make(map[string]float64, len(shared))
	next := 1
	for _, file := range order {
		if _, ok := shared[file]; !ok {
			continue
		}
		if _, seen := ranks[file]; seen {
			continue
		}
		ranks[file] = float64(next)
		next++
	}
	return ranks
}

func assertSpearmanRho(t *testing.T, pyOrder, goOrder []string, threshold float64) {
	t.Helper()

	rho := spearmanRho(pyOrder, goOrder)
	if math.IsNaN(rho) {
		t.Log("rank assertion skipped: insufficient shared ranked files")
		return
	}

	if rho < threshold {
		t.Errorf("spearman rho %.4f below threshold %.4f: py=%v go=%v", rho, threshold, pyOrder, goOrder)
	}
}

func assertTokenBudget(t *testing.T, goTokens, pyTokens int, tolerance float64) {
	t.Helper()

	deviation, ok := tokenDeviation(goTokens, pyTokens)
	if !ok {
		t.Log("token budget assertion skipped: baseline token_count <= 0")
		return
	}

	if deviation > tolerance {
		t.Errorf("token deviation %.4f exceeds tolerance %.4f: go=%d py=%d", deviation, tolerance, goTokens, pyTokens)
	}
}

func tokenDeviation(goTokens, pyTokens int) (float64, bool) {
	if pyTokens <= 0 {
		return 0, false
	}
	return math.Abs(float64(goTokens-pyTokens)) / float64(pyTokens), true
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

func TestSpearmanRho(t *testing.T) {
	t.Parallel()

	base := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"}

	tests := []struct {
		name   string
		py     []string
		goOrd  []string
		assert func(float64) bool
	}{
		{
			name:  "perfect correlation",
			py:    base,
			goOrd: append([]string(nil), base...),
			assert: func(v float64) bool {
				return v == 1.0
			},
		},
		{
			name:  "near identical one swap",
			py:    base,
			goOrd: []string{"A", "B", "D", "C", "E", "F", "G", "H", "I", "J"},
			assert: func(v float64) bool {
				return v >= 0.85
			},
		},
		{
			name: "heavily divergent",
			py:   base,
			goOrd: []string{
				"J", "I", "H", "G", "F", "E", "D", "C", "B", "A",
			},
			assert: func(v float64) bool {
				return v < 0.85
			},
		},
		{
			name:  "n less than two",
			py:    []string{"A"},
			goOrd: []string{"A"},
			assert: func(v float64) bool {
				return math.IsNaN(v)
			},
		},
		{
			name:  "no shared files",
			py:    []string{"A", "B", "C"},
			goOrd: []string{"X", "Y", "Z"},
			assert: func(v float64) bool {
				return math.IsNaN(v)
			},
		},
		{
			name:  "partial overlap remains bounded",
			py:    []string{"A", "B", "C", "D", "E", "F"},
			goOrd: []string{"Z", "E", "A", "Y", "D", "X"},
			assert: func(v float64) bool {
				return !math.IsNaN(v) && v >= -1.0 && v <= 1.0
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := spearmanRho(tc.py, tc.goOrd)
			if !tc.assert(got) {
				t.Fatalf("unexpected rho: %v", got)
			}
		})
	}
}

func TestAssertFileOverlap(t *testing.T) {
	t.Parallel()

	makeSet := func(items []string) map[string]struct{} {
		set := make(map[string]struct{}, len(items))
		for _, item := range items {
			set[item] = struct{}{}
		}
		return set
	}

	py20 := make([]string, 0, 20)
	for i := 1; i <= 20; i++ {
		py20 = append(py20, filepath.ToSlash(filepath.Join("pkg", "f", "f"+strconv.Itoa(i)+".go")))
	}

	go19 := append([]string(nil), py20[:19]...)
	go16 := append([]string(nil), py20[:16]...)

	if got := missingFiles(makeSet(go16), makeSet(py20)); !slices.Equal(got, py20[16:]) {
		t.Fatalf("missing file list mismatch: got=%v want=%v", got, py20[16:])
	}

	ratio, _, ok := fileOverlap(makeSet(go19), makeSet(py20))
	if !ok || ratio != 0.95 {
		t.Fatalf("unexpected 19/20 ratio: ok=%t ratio=%.4f", ok, ratio)
	}

	ratio, missing, ok := fileOverlap(makeSet(go16), makeSet(py20))
	if !ok || ratio != 0.80 {
		t.Fatalf("unexpected 16/20 ratio: ok=%t ratio=%.4f", ok, ratio)
	}
	if !slices.Equal(missing, py20[16:]) {
		t.Fatalf("unexpected missing list: got=%v want=%v", missing, py20[16:])
	}

	if ok := t.Run("assert pass at 19/20", func(t *testing.T) {
		assertFileOverlap(t, makeSet(go19), makeSet(py20), 0.95)
	}); !ok {
		t.Fatalf("expected assert pass at 19/20")
	}

	if ok := t.Run("assert pass at 20/20", func(t *testing.T) {
		assertFileOverlap(t, makeSet(py20), makeSet(py20), 0.95)
	}); !ok {
		t.Fatalf("expected assert pass at 20/20")
	}

	if ok := t.Run("assert no-op empty python set", func(t *testing.T) {
		assertFileOverlap(t, makeSet([]string{"a.go"}), map[string]struct{}{}, 0.95)
	}); !ok {
		t.Fatalf("expected empty python set to be no-op pass")
	}
}

func TestAssertTokenBudget(t *testing.T) {
	t.Parallel()

	dev, ok := tokenDeviation(3950, 3800)
	if !ok || math.Abs(dev-0.0394736842) > 0.000001 {
		t.Fatalf("unexpected deviation for 3950/3800: ok=%t deviation=%.8f", ok, dev)
	}

	dev, ok = tokenDeviation(4250, 3800)
	if !ok || dev <= 0.10 {
		t.Fatalf("expected deviation above threshold for 4250/3800, got %.8f", dev)
	}

	dev, ok = tokenDeviation(3300, 3800)
	if !ok || dev <= 0.10 {
		t.Fatalf("expected deviation above threshold for 3300/3800, got %.8f", dev)
	}

	if ok := t.Run("assert pass within tolerance", func(t *testing.T) {
		assertTokenBudget(t, 3950, 3800, 0.10)
	}); !ok {
		t.Fatalf("expected within-tolerance token case to pass")
	}

	if ok := t.Run("assert no-op for zero baseline", func(t *testing.T) {
		assertTokenBudget(t, 3300, 0, 0.10)
	}); !ok {
		t.Fatalf("expected zero-baseline token case to no-op pass")
	}
}
