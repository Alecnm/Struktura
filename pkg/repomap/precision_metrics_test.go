package repomap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPrecisionGatePerLanguage runs the labeled multi-language fixture and
// reports/asserts caller precision and recall per language.
func TestPrecisionGatePerLanguage(t *testing.T) {
	t.Parallel()

	gateDir := filepath.Join("..", "..", "scripts", "testdata", "precision-gate")
	root := filepath.Join(gateDir, "repo")
	if _, err := os.Stat(root); err != nil {
		t.Skipf("precision gate fixture not present: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(gateDir, "tasks.tsv"))
	if err != nil {
		t.Fatalf("read tasks.tsv: %v", err)
	}

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()

	type langStats struct {
		expected, returned, tp int
	}
	stats := make(map[string]*langStats)
	lines := strings.Split(string(raw), "\n")
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		taskID, targetFile := parts[0], parts[1]
		expectedCallers := ""
		if len(parts) >= 3 {
			expectedCallers = parts[2]
		}
		resp, err := idx.Neighborhood(context.Background(), targetFile, 1, 100000)
		if err != nil {
			t.Fatalf("task %s Neighborhood returned error: %v", taskID, err)
		}
		actual := make(map[string]struct{})
		for _, item := range resp.Items {
			if item.Direction == "caller" {
				actual[item.File] = struct{}{}
			}
		}
		expected := make(map[string]struct{})
		for _, caller := range strings.Split(expectedCallers, ",") {
			if value := strings.TrimSpace(caller); value != "" {
				expected[value] = struct{}{}
			}
		}
		lang := strings.Split(targetFile, "/")[0]
		st := stats[lang]
		if st == nil {
			st = &langStats{}
			stats[lang] = st
		}
		st.expected += len(expected)
		st.returned += len(actual)
		for caller := range actual {
			if _, ok := expected[caller]; ok {
				st.tp++
			}
		}
	}

	if len(stats) == 0 {
		t.Fatal("no language metrics collected")
	}
	for lang, st := range stats {
		precision := 1.0
		if st.returned > 0 {
			precision = float64(st.tp) / float64(st.returned)
		}
		recall := 1.0
		if st.expected > 0 {
			recall = float64(st.tp) / float64(st.expected)
		}
		t.Logf("precision gate %-8s expected=%d returned=%d tp=%d precision=%.3f recall=%.3f",
			lang, st.expected, st.returned, st.tp, precision, recall)
		if precision < 0.999 || recall < 0.999 {
			t.Fatalf("%s precision=%.3f recall=%.3f, want ~1.0", lang, precision, recall)
		}
	}
}
