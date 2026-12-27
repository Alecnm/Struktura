package rank

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"unsafe"

	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

const testEps = 1e-9

func makeResult(path string, defs []string, refs []string) parser.FileResult {
	tags := make([]model.Tag, 0, len(defs)+len(refs))
	line := 1

	for _, sym := range defs {
		tags = append(tags, model.Tag{Kind: model.KindDef, Symbol: sym, Line: line, Column: 1})
		line++
	}
	for _, sym := range refs {
		tags = append(tags, model.Tag{Kind: model.KindRef, Symbol: sym, Line: line, Column: 1})
		line++
	}

	return parser.FileResult{Path: path, Tags: tags}
}

func buildGraph(results []parser.FileResult) graph.Graph {
	return graph.Build(results)
}

func graphWithSingleNode(path string) graph.Graph {
	g := graph.Graph{}

	nodesField := reflect.ValueOf(&g).Elem().FieldByName("nodes")
	nodes := map[string]struct{}{path: {}}
	reflect.NewAt(nodesField.Type(), unsafe.Pointer(nodesField.UnsafeAddr())).Elem().Set(reflect.ValueOf(nodes))

	adjField := reflect.ValueOf(&g).Elem().FieldByName("adj")
	adj := map[string]map[string]map[string]float64{}
	reflect.NewAt(adjField.Type(), unsafe.Pointer(adjField.UnsafeAddr())).Elem().Set(reflect.ValueOf(adj))

	return g
}

func graphWithAdjacency(nodes map[string]struct{}, adj map[string]map[string]map[string]float64) graph.Graph {
	g := graph.Graph{}

	nodesField := reflect.ValueOf(&g).Elem().FieldByName("nodes")
	reflect.NewAt(nodesField.Type(), unsafe.Pointer(nodesField.UnsafeAddr())).Elem().Set(reflect.ValueOf(nodes))

	adjField := reflect.ValueOf(&g).Elem().FieldByName("adj")
	reflect.NewAt(adjField.Type(), unsafe.Pointer(adjField.UnsafeAddr())).Elem().Set(reflect.ValueOf(adj))

	return g
}

func TestRankEmptyGraphReturnsEmptyMap(t *testing.T) {
	got := Rank(graph.Graph{}, nil, Options{})
	if got == nil {
		t.Fatal("Rank(...) returned nil map, want non-nil")
	}
	if len(got) != 0 {
		t.Fatalf("len(Rank(...)) = %d, want 0", len(got))
	}
}

func TestRankSingleNodeReturnsOne(t *testing.T) {
	g := graphWithSingleNode("single.go")

	got := Rank(g, nil, Options{})
	if len(got) != 1 {
		t.Fatalf("len(Rank(...)) = %d, want 1", len(got))
	}
	if math.Abs(got["single.go"]-1.0) >= testEps {
		t.Fatalf("Rank(single.go) = %.12f, want 1.0 ± %g", got["single.go"], testEps)
	}
}

func TestRankUniformNoBoosted_SumApproxOne(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"C"}),
		makeResult("c.go", []string{"C"}, []string{"A"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{})

	sum := 0.0
	for _, v := range got {
		sum += v
	}
	if math.Abs(sum-1.0) >= testEps {
		t.Fatalf("sum(rank) = %.12f, want 1.0 ± %g", sum, testEps)
	}

	want := 1.0 / 3.0
	for _, node := range []string{"a.go", "b.go", "c.go"} {
		if got[node] < want/2.0 || got[node] > want*2.0 {
			t.Fatalf("Rank(%q) = %.12f, want in [%.12f, %.12f]", node, got[node], want/2.0, want*2.0)
		}
	}
}

func TestRankChatFileBoostRaisesRank(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"C"}),
		makeResult("c.go", []string{"C"}, []string{"A"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{ChatFiles: []string{"a.go"}})
	if got["a.go"] <= got["b.go"] || got["a.go"] <= got["c.go"] {
		t.Fatalf("expected boosted a.go to outrank others: a=%.12f b=%.12f c=%.12f", got["a.go"], got["b.go"], got["c.go"])
	}
}

func TestRankMentionedFileBoostRaisesRank(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"A"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{MentionedFiles: []string{"a.go"}})
	if got["a.go"] <= got["b.go"] {
		t.Fatalf("expected mentioned a.go to outrank b.go: a=%.12f b=%.12f", got["a.go"], got["b.go"])
	}
}

func TestRankChangedFileBoostRaisesRank(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"A"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{ChangedFiles: []string{"a.go"}})
	if got["a.go"] <= got["b.go"] {
		t.Fatalf("expected changed a.go to outrank b.go: a=%.12f b=%.12f", got["a.go"], got["b.go"])
	}
}

func TestRankOtherFileBoostRaisesRank(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"A"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{OtherFiles: []string{"a.go"}})
	if got["a.go"] <= got["b.go"] {
		t.Fatalf("expected other-file boosted a.go to outrank b.go: a=%.12f b=%.12f", got["a.go"], got["b.go"])
	}
}

func TestRankOtherAndMentionedFileBoostEquivalent(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"A"}),
	}
	g := buildGraph(files)

	tests := []struct {
		name string
		opts Options
	}{
		{name: "mentioned-files", opts: Options{MentionedFiles: []string{"a.go"}}},
		{name: "other-files", opts: Options{OtherFiles: []string{"a.go"}}},
	}

	results := make(map[string]map[string]float64, len(tests))
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := Rank(g, files, tc.opts)
			if got["a.go"] <= got["b.go"] {
				t.Fatalf("expected a.go to outrank b.go under %s boost: a=%.12f b=%.12f", tc.name, got["a.go"], got["b.go"])
			}
			results[tc.name] = got
		})
	}

	if results["mentioned-files"]["a.go"] != results["other-files"]["a.go"] ||
		results["mentioned-files"]["b.go"] != results["other-files"]["b.go"] {
		t.Fatalf("expected equivalent boosts for MentionedFiles and OtherFiles, got mentioned=%v other=%v", results["mentioned-files"], results["other-files"])
	}
}

func TestRankMentionedIdentsResolvesDefiner(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"MyFunc"}, []string{"Other"}),
		makeResult("b.go", []string{"Other"}, []string{"MyFunc"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{MentionedIdents: []string{"MyFunc"}})
	if got["a.go"] <= got["b.go"] {
		t.Fatalf("expected definer a.go to outrank b.go: a=%.12f b=%.12f", got["a.go"], got["b.go"])
	}
}

func TestRankMentionedIdentsNotFoundUniform(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"A"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{MentionedIdents: []string{"NonExistentSymbol"}})
	if math.Abs(got["a.go"]-got["b.go"]) >= testEps {
		t.Fatalf("expected uniform fallback, got a=%.12f b=%.12f", got["a.go"], got["b.go"])
	}
}

func TestRankExcludeUnrankedOmitsIsolated(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"C"}),
		makeResult("c.go", []string{"C"}, []string{"B"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{ChatFiles: []string{"b.go"}, ExcludeUnranked: true})
	if _, ok := got["a.go"]; ok {
		t.Fatalf("expected a.go to be omitted when ExcludeUnranked=true, got rank %.12f", got["a.go"])
	}
	if _, ok := got["b.go"]; !ok {
		t.Fatal("expected b.go to be present when ExcludeUnranked=true")
	}
	if _, ok := got["c.go"]; !ok {
		t.Fatal("expected c.go to be present when ExcludeUnranked=true")
	}
}

func TestRankExcludeUnrankedFalseIncludesAll(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"C"}),
		makeResult("c.go", []string{"C"}, []string{"B"}),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{ChatFiles: []string{"b.go"}, ExcludeUnranked: false})
	for _, node := range []string{"a.go", "b.go", "c.go"} {
		if _, ok := got[node]; !ok {
			t.Fatalf("expected %s to be present when ExcludeUnranked=false", node)
		}
	}
}

func TestRankDanglingNodeDistribution(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, nil),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{})
	if got["b.go"] <= 0 {
		t.Fatalf("expected dangling node rank to be positive, got %.12f", got["b.go"])
	}
	if got["b.go"] == 1.0 {
		t.Fatalf("expected dangling node rank to not be 1.0, got %.12f", got["b.go"])
	}
}

func TestRankDanglingWithPersonalization(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, nil),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{ChatFiles: []string{"a.go"}})
	if got["a.go"] <= got["b.go"] {
		t.Fatalf("expected personalized a.go to outrank dangling b.go: a=%.12f b=%.12f", got["a.go"], got["b.go"])
	}
}

func TestRankHigherWeightEdgeIncreasesDestRank(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B", "B", "B", "B", "B", "B", "B", "B", "B", "B", "C"}),
		makeResult("b.go", []string{"B"}, nil),
		makeResult("c.go", []string{"C"}, nil),
	}
	g := buildGraph(files)

	got := Rank(g, files, Options{ChatFiles: []string{"a.go"}})
	if got["b.go"] <= got["c.go"] {
		t.Fatalf("expected heavier edge target b.go to outrank c.go: b=%.12f c=%.12f", got["b.go"], got["c.go"])
	}
}

func TestRankDeterminism(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"B"}),
		makeResult("b.go", []string{"B"}, []string{"C"}),
		makeResult("c.go", []string{"C"}, []string{"A"}),
	}
	g := buildGraph(files)
	opts := Options{ChatFiles: []string{"a.go"}, MentionedFiles: []string{"b.go"}, MentionedIdents: []string{"A"}}

	first := Rank(g, files, opts)
	second := Rank(g, files, opts)

	if len(first) != len(second) {
		t.Fatalf("result lengths differ: first=%d second=%d", len(first), len(second))
	}
	for file, v1 := range first {
		v2, ok := second[file]
		if !ok {
			t.Fatalf("second result missing key %q", file)
		}
		if v1 != v2 {
			t.Fatalf("rank mismatch for %q: first=%.12f second=%.12f", file, v1, v2)
		}
	}
}

func TestRankNodeOrderingIsLexicographic(t *testing.T) {
	files := []parser.FileResult{
		makeResult("z/file.go", []string{"Target"}, []string{"Mid"}),
		makeResult("a/file.go", []string{"Mid"}, []string{"Low"}),
		makeResult("m/file.go", []string{"Low"}, []string{"Target"}),
	}
	g := buildGraph(files)

	nodes := g.Nodes()
	wantOrder := []string{"a/file.go", "m/file.go", "z/file.go"}
	if !slices.Equal(nodes, wantOrder) {
		t.Fatalf("graph.Nodes() = %v, want %v", nodes, wantOrder)
	}

	forward := append([]parser.FileResult(nil), files...)
	reversed := append([]parser.FileResult(nil), files...)
	slices.Reverse(reversed)

	opts := Options{MentionedIdents: []string{"Target"}}
	first := Rank(g, forward, opts)
	second := Rank(g, reversed, opts)

	if len(first) != len(second) {
		t.Fatalf("result lengths differ: first=%d second=%d", len(first), len(second))
	}
	for file, v1 := range first {
		v2, ok := second[file]
		if !ok {
			t.Fatalf("second result missing key %q", file)
		}
		if v1 != v2 {
			t.Fatalf("rank mismatch for %q: first=%.12f second=%.12f", file, v1, v2)
		}
	}
}

func TestEdgeWeightFloat64Sum(t *testing.T) {
	got := edgeWeight(graph.Edge{Symbols: map[string]float64{"foo": 2.5, "bar": 7.5}})
	if got != 10.0 {
		t.Fatalf("edgeWeight(...) = %.6f, want 10.0", got)
	}
}

func TestBuildAdjacencyExcludesZeroWeightEdge(t *testing.T) {
	nodes := map[string]struct{}{"a.go": {}, "b.go": {}, "c.go": {}}
	g := graphWithAdjacency(nodes, map[string]map[string]map[string]float64{
		"a.go": {
			"b.go": {"Zero": 0.0},
			"c.go": {"Positive": 2.0},
		},
	})

	ordered := g.Nodes()
	idx := buildNodeIndex(ordered)
	outW, adj := buildAdjacency(g, ordered, idx)

	aIdx := idx["a.go"]
	bIdx := idx["b.go"]
	cIdx := idx["c.go"]

	if outW[aIdx] != 2.0 {
		t.Fatalf("outW[a.go] = %.6f, want 2.0", outW[aIdx])
	}
	if len(adj[aIdx]) != 1 {
		t.Fatalf("adj[a.go] edge count = %d, want 1 (zero-weight edge excluded)", len(adj[aIdx]))
	}
	if adj[aIdx][0].dst != cIdx {
		t.Fatalf("remaining edge dst index = %d, want index for c.go (%d)", adj[aIdx][0].dst, cIdx)
	}
	if adj[aIdx][0].weight != 2.0 {
		t.Fatalf("remaining edge weight = %.6f, want 2.0", adj[aIdx][0].weight)
	}

	for _, e := range adj[aIdx] {
		if e.dst == bIdx {
			t.Fatal("found excluded zero-weight edge to b.go")
		}
	}
}

func TestRankHeuristicBoostedGraphRaisesDestRank(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", nil, []string{"Target", "Other"}),
		makeResult("c.go", nil, []string{"Target", "Other"}),
		makeResult("b.go", []string{"Target"}, nil),
		makeResult("d.go", []string{"Other"}, nil),
	}

	baseGraph := graph.BuildWithWeights(files, graph.WeightOptions{})
	boostedGraph := graph.BuildWithWeights(files, graph.WeightOptions{MentionedIdents: []string{"Target"}})

	baseRanks := Rank(baseGraph, files, Options{})
	boostedRanks := Rank(boostedGraph, files, Options{})

	if boostedRanks["b.go"] <= baseRanks["b.go"] {
		t.Fatalf("expected boosted graph to raise b.go rank: boosted=%.12f base=%.12f", boostedRanks["b.go"], baseRanks["b.go"])
	}
}

func TestRankDoubleApplicationStrongerThanEitherAlone(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", nil, []string{"Target", "Other", "Other"}),
		makeResult("c.go", nil, []string{"Other"}),
		makeResult("b.go", []string{"Target"}, nil),
		makeResult("d.go", []string{"Other"}, nil),
	}

	baseline := Rank(graph.BuildWithWeights(files, graph.WeightOptions{}), files, Options{})
	weightsOnly := Rank(graph.BuildWithWeights(files, graph.WeightOptions{MentionedIdents: []string{"Target"}}), files, Options{})
	personalizationOnly := Rank(graph.BuildWithWeights(files, graph.WeightOptions{}), files, Options{MentionedIdents: []string{"Target"}})
	combined := Rank(graph.BuildWithWeights(files, graph.WeightOptions{MentionedIdents: []string{"Target"}}), files, Options{MentionedIdents: []string{"Target"}})

	if combined["b.go"] <= weightsOnly["b.go"] {
		t.Fatalf("expected combined > weights-only for b.go: combined=%.12f weights=%.12f", combined["b.go"], weightsOnly["b.go"])
	}
	if combined["b.go"] <= personalizationOnly["b.go"] {
		t.Fatalf("expected combined > personalization-only for b.go: combined=%.12f personalization=%.12f", combined["b.go"], personalizationOnly["b.go"])
	}
	if combined["b.go"] <= baseline["b.go"] {
		t.Fatalf("expected combined > baseline for b.go: combined=%.12f baseline=%.12f", combined["b.go"], baseline["b.go"])
	}
}

func TestRankChatFileDoubleApplicationStrongerThanEitherAlone(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", []string{"A"}, []string{"parse_results", "_x"}),
		makeResult("b.go", []string{"parse_results"}, []string{"C"}),
		makeResult("d.go", []string{"_x"}, []string{"C"}),
		makeResult("c.go", []string{"C"}, []string{"A"}),
		makeResult("e.go", []string{"E"}, []string{"A"}),
	}

	baseline := Rank(graph.BuildWithWeights(files, graph.WeightOptions{}), files, Options{})
	weightsOnly := Rank(graph.BuildWithWeights(files, graph.WeightOptions{ChatFiles: []string{"a.go"}}), files, Options{})
	personalizationOnly := Rank(graph.BuildWithWeights(files, graph.WeightOptions{}), files, Options{ChatFiles: []string{"a.go"}})
	combined := Rank(graph.BuildWithWeights(files, graph.WeightOptions{ChatFiles: []string{"a.go"}}), files, Options{ChatFiles: []string{"a.go"}})

	if combined["b.go"] <= weightsOnly["b.go"] {
		t.Fatalf("expected combined > weights-only for b.go: combined=%.12f weights=%.12f baseline=%.12f personalization=%.12f", combined["b.go"], weightsOnly["b.go"], baseline["b.go"], personalizationOnly["b.go"])
	}
	if combined["b.go"] <= personalizationOnly["b.go"] {
		t.Fatalf("expected combined > personalization-only for b.go: combined=%.12f personalization=%.12f baseline=%.12f weights=%.12f", combined["b.go"], personalizationOnly["b.go"], baseline["b.go"], weightsOnly["b.go"])
	}
	if combined["b.go"] <= baseline["b.go"] {
		t.Fatalf("expected combined > baseline for b.go: combined=%.12f baseline=%.12f", combined["b.go"], baseline["b.go"])
	}
}

func TestRankDeterministicAfterFloat64Transition(t *testing.T) {
	files := []parser.FileResult{
		makeResult("a.go", nil, []string{"B", "C", "ParseResults"}),
		makeResult("c.go", nil, []string{"B"}),
		makeResult("b.go", []string{"B"}, nil),
		makeResult("d.go", []string{"C", "ParseResults"}, nil),
	}

	g := graph.BuildWithWeights(files, graph.WeightOptions{
		ChatFiles:       []string{"a.go"},
		MentionedIdents: []string{"ParseResults"},
	})

	opts := Options{ChatFiles: []string{"a.go"}, MentionedIdents: []string{"ParseResults"}}
	first := Rank(g, files, opts)
	second := Rank(g, files, opts)

	if len(first) != len(second) {
		t.Fatalf("result lengths differ: first=%d second=%d", len(first), len(second))
	}
	for file, v1 := range first {
		v2, ok := second[file]
		if !ok {
			t.Fatalf("second result missing key %q", file)
		}
		if v1 != v2 {
			t.Fatalf("rank mismatch for %q: first=%.12f second=%.12f", file, v1, v2)
		}
	}
}
