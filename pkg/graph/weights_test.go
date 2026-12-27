package graph

import "testing"

func TestSymbolWeightMentionedIdentBoost(t *testing.T) {
	got := SymbolWeight("ParseFile", "src.go", 1, 20, WeightOptions{MentionedIdents: []string{"ParseFile"}})
	if got < MentionedIdentScale {
		t.Fatalf("SymbolWeight(...) = %.6f, want >= %.6f", got, MentionedIdentScale)
	}
}

func TestSymbolWeightStructuredNameBoost(t *testing.T) {
	got := SymbolWeight("build_ranked_tags_map", "src.go", 1, 20, WeightOptions{})
	if got <= 1.0 {
		t.Fatalf("SymbolWeight(...) = %.6f, want > 1.0", got)
	}
	if got > StructuredNameMax {
		t.Fatalf("SymbolWeight(...) = %.6f, want <= %.6f", got, StructuredNameMax)
	}
}

func TestSymbolWeightShortNameNoBoost(t *testing.T) {
	got := SymbolWeight("run", "src.go", 1, 20, WeightOptions{})
	if got != 1.0 {
		t.Fatalf("SymbolWeight(...) = %.6f, want 1.0", got)
	}
}

func TestSymbolWeightPrivateNameDownweight(t *testing.T) {
	got := SymbolWeight("_internal_helper", "src.go", 1, 20, WeightOptions{})
	if got > PrivateNameScale {
		t.Fatalf("SymbolWeight(...) = %.6f, want <= %.6f", got, PrivateNameScale)
	}
}

func TestSymbolWeightCommonNameDownweight(t *testing.T) {
	got := SymbolWeight("init", "src.go", 50, 60, WeightOptions{})
	if got > CommonNameFloor {
		t.Fatalf("SymbolWeight(...) = %.6f, want <= %.6f", got, CommonNameFloor)
	}
}

func TestSymbolWeightChatFileRefBoost(t *testing.T) {
	got := SymbolWeight("someFunc", "pkg/parser/parser.go", 1, 20, WeightOptions{ChatFiles: []string{"pkg/parser/parser.go"}})
	if got < ChatFileRefScale {
		t.Fatalf("SymbolWeight(...) = %.6f, want >= %.6f", got, ChatFileRefScale)
	}
}

func TestSymbolWeightChangedFileRefBoost(t *testing.T) {
	base := SymbolWeight("someFunc", "changed.go", 1, 20, WeightOptions{})
	got := SymbolWeight("someFunc", "changed.go", 1, 20, WeightOptions{ChangedFiles: []string{"changed.go"}})
	if got < base*ChangedFileRefScale || got < ChangedFileRefScale {
		t.Fatalf("SymbolWeight(...) = %.6f (base %.6f), want >= %.6f", got, base, ChangedFileRefScale)
	}
	if got == SymbolWeight("someFunc", "other.go", 1, 20, WeightOptions{ChangedFiles: []string{"changed.go"}}) {
		t.Fatal("changed-file boost should not affect unchanged source files")
	}
}

func TestSymbolWeightCompoundMentionedAndChatFile(t *testing.T) {
	got := SymbolWeight(
		"parse_results",
		"pkg/parser/parser.go",
		1,
		20,
		WeightOptions{MentionedIdents: []string{"parse_results"}, ChatFiles: []string{"pkg/parser/parser.go"}},
	)
	if got < MentionedIdentScale*ChatFileRefScale {
		t.Fatalf("SymbolWeight(...) = %.6f, want >= %.6f", got, MentionedIdentScale*ChatFileRefScale)
	}
}

func TestSymbolWeightAlwaysPositive(t *testing.T) {
	got := SymbolWeight("_x", "src.go", 100, 100, WeightOptions{})
	if got <= 0.0 {
		t.Fatalf("SymbolWeight(...) = %.6f, want > 0", got)
	}
}

func TestSymbolWeightPureFunction(t *testing.T) {
	opts := WeightOptions{MentionedIdents: []string{"parse_results"}, ChatFiles: []string{"a.go"}}
	first := SymbolWeight("parse_results", "a.go", 3, 10, opts)
	second := SymbolWeight("parse_results", "a.go", 3, 10, opts)
	if first != second {
		t.Fatalf("SymbolWeight non-deterministic: first=%.6f second=%.6f", first, second)
	}
}
