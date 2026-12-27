package graph

import (
	"math"
	"slices"
	"testing"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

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

func TestBuildEmptyInput(t *testing.T) {
	tests := []struct {
		name    string
		results []parser.FileResult
	}{
		{name: "nil slice", results: nil},
		{name: "empty slice", results: []parser.FileResult{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := Build(tc.results)

			if g.NodeCount() != 0 {
				t.Fatalf("NodeCount() = %d, want 0", g.NodeCount())
			}
			if g.EdgeCount() != 0 {
				t.Fatalf("EdgeCount() = %d, want 0", g.EdgeCount())
			}

			nodes := g.Nodes()
			if nodes == nil {
				t.Fatal("Nodes() returned nil, want non-nil empty slice")
			}
			if len(nodes) != 0 {
				t.Fatalf("len(Nodes()) = %d, want 0", len(nodes))
			}

			edges := g.Edges("missing.go")
			if edges == nil {
				t.Fatal("Edges() returned nil, want non-nil empty slice")
			}
			if len(edges) != 0 {
				t.Fatalf("len(Edges()) = %d, want 0", len(edges))
			}
		})
	}
}

func TestBuildSingleFileOnlyDefsHasNoEdges(t *testing.T) {
	file := "a.go"
	g := Build([]parser.FileResult{makeResult(file, []string{"Init", "Run"}, nil)})

	if g.EdgeCount() != 0 {
		t.Fatalf("EdgeCount() = %d, want 0", g.EdgeCount())
	}
	if g.HasEdge(file, file) {
		t.Fatalf("HasEdge(%q,%q) = true, want false", file, file)
	}
}

func TestBuildSelfReferenceSuppressed(t *testing.T) {
	file := "self.go"
	g := Build([]parser.FileResult{makeResult(file, []string{"Init"}, []string{"Init"})})

	if g.EdgeCount() != 0 {
		t.Fatalf("EdgeCount() = %d, want 0", g.EdgeCount())
	}
	if g.HasEdge(file, file) {
		t.Fatalf("HasEdge(%q,%q) = true, want false", file, file)
	}
}

func TestBuildTwoFileReference(t *testing.T) {
	src, dst := "a.go", "b.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Foo"}),
		makeResult(dst, []string{"Foo"}, nil),
	})

	if !g.HasEdge(src, dst) {
		t.Fatalf("HasEdge(%q,%q) = false, want true", src, dst)
	}
	if g.EdgeCount() != 1 {
		t.Fatalf("EdgeCount() = %d, want 1", g.EdgeCount())
	}
	if g.NodeCount() != 2 {
		t.Fatalf("NodeCount() = %d, want 2", g.NodeCount())
	}

	edges := g.Edges(src)
	if len(edges) != 1 {
		t.Fatalf("len(Edges(%q)) = %d, want 1", src, len(edges))
	}
	if got := edges[0].Symbols["Foo"]; got != 1.0 {
		t.Fatalf("Edges(%q)[0].Symbols[Foo] = %f, want 1.0", src, got)
	}
}

func TestBuildMultipleRefsToSameSymbolAccumulate(t *testing.T) {
	src, dst := "a.go", "b.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Bar", "Bar"}),
		makeResult(dst, []string{"Bar"}, nil),
	})

	edges := g.Edges(src)
	if len(edges) != 1 {
		t.Fatalf("len(Edges(%q)) = %d, want 1", src, len(edges))
	}
	if got := edges[0].Symbols["Bar"]; got != 2.0 {
		t.Fatalf("Edges(%q)[0].Symbols[Bar] = %f, want 2.0", src, got)
	}
}

func TestBuildUnresolvedRefProducesNoEdges(t *testing.T) {
	g := Build([]parser.FileResult{makeResult("a.go", nil, []string{"Unknown"})})

	if g.EdgeCount() != 0 {
		t.Fatalf("EdgeCount() = %d, want 0", g.EdgeCount())
	}
	if g.NodeCount() != 0 {
		t.Fatalf("NodeCount() = %d, want 0", g.NodeCount())
	}
}

func TestBuildAmbiguousDefinitionFanOut(t *testing.T) {
	src, b, c := "a.go", "b.go", "c.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Handler"}),
		makeResult(b, []string{"Handler"}, nil),
		makeResult(c, []string{"Handler"}, nil),
	})

	if !g.HasEdge(src, b) || !g.HasEdge(src, c) {
		t.Fatalf("expected fan-out edges from %q to %q and %q", src, b, c)
	}
	if g.EdgeCount() != 2 {
		t.Fatalf("EdgeCount() = %d, want 2", g.EdgeCount())
	}

	edges := g.Edges(src)
	if len(edges) != 2 {
		t.Fatalf("len(Edges(%q)) = %d, want 2", src, len(edges))
	}
	if got := edges[0].Symbols["Handler"]; got != 1.0 {
		t.Fatalf("first edge Handler count = %f, want 1.0", got)
	}
	if got := edges[1].Symbols["Handler"]; got != 1.0 {
		t.Fatalf("second edge Handler count = %f, want 1.0", got)
	}
}

func TestBuildMultipleRefsToAmbiguousSymbolAccumulatePerEdge(t *testing.T) {
	src, b, c := "a.go", "b.go", "c.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Write", "Write", "Write"}),
		makeResult(b, []string{"Write"}, nil),
		makeResult(c, []string{"Write"}, nil),
	})

	edges := g.Edges(src)
	if len(edges) != 2 {
		t.Fatalf("len(Edges(%q)) = %d, want 2", src, len(edges))
	}
	if got := edges[0].Symbols["Write"]; got != 3.0 {
		t.Fatalf("first edge Write count = %f, want 3.0", got)
	}
	if got := edges[1].Symbols["Write"]; got != 3.0 {
		t.Fatalf("second edge Write count = %f, want 3.0", got)
	}
}

func TestBuildMultiSymbolSamePairHasSingleEdge(t *testing.T) {
	src, dst := "a.go", "b.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Open", "Open", "Close"}),
		makeResult(dst, []string{"Open", "Close"}, nil),
	})

	if g.EdgeCount() != 1 {
		t.Fatalf("EdgeCount() = %d, want 1", g.EdgeCount())
	}

	edges := g.Edges(src)
	if len(edges) != 1 {
		t.Fatalf("len(Edges(%q)) = %d, want 1", src, len(edges))
	}
	if got := edges[0].Symbols["Open"]; got != 2.0 {
		t.Fatalf("Open count = %f, want 2.0", got)
	}
	if got := edges[0].Symbols["Close"]; got != 1.0 {
		t.Fatalf("Close count = %f, want 1.0", got)
	}
}

func TestBuildNodeCountIncludesDestinationOnlyAndDirectionAsymmetry(t *testing.T) {
	src, dst := "a.go", "b.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Foo"}),
		makeResult(dst, []string{"Foo"}, nil),
	})

	if g.NodeCount() != 2 {
		t.Fatalf("NodeCount() = %d, want 2", g.NodeCount())
	}
	if !g.HasEdge(src, dst) {
		t.Fatalf("HasEdge(%q,%q) = false, want true", src, dst)
	}
	if g.HasEdge(dst, src) {
		t.Fatalf("HasEdge(%q,%q) = true, want false", dst, src)
	}
}

func TestNodesSortedAlphabetically(t *testing.T) {
	g := Build([]parser.FileResult{
		makeResult("z.go", []string{"Zed"}, nil),
		makeResult("a.go", nil, []string{"Zed"}),
		makeResult("m.go", nil, []string{"Zed"}),
	})

	want := []string{"a.go", "m.go", "z.go"}
	if got := g.Nodes(); !slices.Equal(got, want) {
		t.Fatalf("Nodes() = %v, want %v", got, want)
	}
}

func TestEdgesSortedByDestinationPath(t *testing.T) {
	src := "A"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Shared", "Shared", "Shared"}),
		makeResult("z.go", []string{"Shared"}, nil),
		makeResult("a.go", []string{"Shared"}, nil),
		makeResult("m.go", []string{"Shared"}, nil),
	})

	edges := g.Edges(src)
	if len(edges) != 3 {
		t.Fatalf("len(Edges(%q)) = %d, want 3", src, len(edges))
	}

	got := []string{edges[0].Dst, edges[1].Dst, edges[2].Dst}
	want := []string{"a.go", "m.go", "z.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("Edges(%q) destinations = %v, want %v", src, got, want)
	}
}

func TestDeterministicNodesAndEdges(t *testing.T) {
	g := Build([]parser.FileResult{
		makeResult("m.go", []string{"M"}, nil),
		makeResult("z.go", []string{"Z"}, nil),
		makeResult("a.go", nil, []string{"M", "Z"}),
	})

	wantNodes := g.Nodes()
	wantEdges := g.Edges("a.go")

	for i := 0; i < 3; i++ {
		if got := g.Nodes(); !slices.Equal(got, wantNodes) {
			t.Fatalf("Nodes() call %d = %v, want %v", i+2, got, wantNodes)
		}

		gotEdges := g.Edges("a.go")
		if len(gotEdges) != len(wantEdges) {
			t.Fatalf("Edges() call %d len = %d, want %d", i+2, len(gotEdges), len(wantEdges))
		}
		for j := range wantEdges {
			if gotEdges[j].Src != wantEdges[j].Src || gotEdges[j].Dst != wantEdges[j].Dst {
				t.Fatalf("Edges() call %d edge %d = %+v, want %+v", i+2, j, gotEdges[j], wantEdges[j])
			}
			if !mapsEqual(gotEdges[j].Symbols, wantEdges[j].Symbols) {
				t.Fatalf("Edges() call %d edge %d symbols = %v, want %v", i+2, j, gotEdges[j].Symbols, wantEdges[j].Symbols)
			}
		}
	}
}

func TestKnownFixtureStructuralCounts(t *testing.T) {
	g := Build([]parser.FileResult{
		makeResult("a.go", nil, []string{"X", "Y"}),
		makeResult("b.go", []string{"X"}, nil),
		makeResult("c.go", []string{"Y"}, nil),
	})

	if g.NodeCount() != 3 {
		t.Fatalf("NodeCount() = %d, want 3", g.NodeCount())
	}
	if g.EdgeCount() != 2 {
		t.Fatalf("EdgeCount() = %d, want 2", g.EdgeCount())
	}
}

func TestEdgesReturnsDefensiveCopyOfSymbols(t *testing.T) {
	src, dst := "a.go", "b.go"
	g := Build([]parser.FileResult{
		makeResult(src, nil, []string{"Foo"}),
		makeResult(dst, []string{"Foo"}, nil),
	})

	edges := g.Edges(src)
	edges[0].Symbols["Foo"] = 99.0
	edges[0].Symbols["Injected"] = 1.0

	readback := g.Edges(src)
	if got := readback[0].Symbols["Foo"]; got != 1.0 {
		t.Fatalf("mutated symbol leaked into graph; Foo = %f, want 1.0", got)
	}
	if _, ok := readback[0].Symbols["Injected"]; ok {
		t.Fatal("mutated symbol leaked into graph; Injected present")
	}
}

func TestBuildWithWeightsZeroOptsEquivalentToBuild(t *testing.T) {
	results := []parser.FileResult{
		makeResult("a.go", nil, []string{"Foo", "Bar", "Bar"}),
		makeResult("b.go", []string{"Foo"}, nil),
		makeResult("c.go", []string{"Bar"}, nil),
	}

	baseline := Build(results)
	weighted := BuildWithWeights(results, WeightOptions{})

	if !slices.Equal(baseline.Nodes(), weighted.Nodes()) {
		t.Fatalf("node sets differ: baseline=%v weighted=%v", baseline.Nodes(), weighted.Nodes())
	}

	for _, src := range baseline.Nodes() {
		baselineEdges := baseline.Edges(src)
		weightedEdges := weighted.Edges(src)
		if len(baselineEdges) != len(weightedEdges) {
			t.Fatalf("len(Edges(%q)) differ: baseline=%d weighted=%d", src, len(baselineEdges), len(weightedEdges))
		}

		for i := range baselineEdges {
			if baselineEdges[i].Src != weightedEdges[i].Src || baselineEdges[i].Dst != weightedEdges[i].Dst {
				t.Fatalf("edge mismatch at %d for %q: baseline=%+v weighted=%+v", i, src, baselineEdges[i], weightedEdges[i])
			}
			if !mapsEqual(baselineEdges[i].Symbols, weightedEdges[i].Symbols) {
				t.Fatalf("symbols mismatch at %d for %q: baseline=%v weighted=%v", i, src, baselineEdges[i].Symbols, weightedEdges[i].Symbols)
			}
		}
	}
}

func TestBuildWithWeightsChatFileSourceBoostsEdgeWeight(t *testing.T) {
	results := []parser.FileResult{
		makeResult("a.go", nil, []string{"Foo"}),
		makeResult("c.go", nil, []string{"Foo"}),
		makeResult("b.go", []string{"Foo"}, nil),
	}

	g := BuildWithWeights(results, WeightOptions{ChatFiles: []string{"a.go"}})

	aEdges := g.Edges("a.go")
	cEdges := g.Edges("c.go")
	if len(aEdges) != 1 || len(cEdges) != 1 {
		t.Fatalf("unexpected edge counts: a=%d c=%d", len(aEdges), len(cEdges))
	}

	aWeight := aEdges[0].Symbols["Foo"]
	cWeight := cEdges[0].Symbols["Foo"]
	if aWeight <= cWeight {
		t.Fatalf("expected chat-source edge weight boost: a=%.6f c=%.6f", aWeight, cWeight)
	}
}

func TestBuildWithWeightsMentionedIdentBoostsSymbolWeight(t *testing.T) {
	results := []parser.FileResult{
		makeResult("a.go", nil, []string{"X", "Y"}),
		makeResult("b.go", []string{"X", "Y"}, nil),
	}

	g := BuildWithWeights(results, WeightOptions{MentionedIdents: []string{"X"}})
	edges := g.Edges("a.go")
	if len(edges) != 1 {
		t.Fatalf("len(Edges(a.go)) = %d, want 1", len(edges))
	}

	if edges[0].Symbols["X"] <= edges[0].Symbols["Y"] {
		t.Fatalf("expected mentioned symbol weight higher: X=%.6f Y=%.6f", edges[0].Symbols["X"], edges[0].Symbols["Y"])
	}
}

func TestBuildWithWeightsPrivateNameLowerWeight(t *testing.T) {
	results := []parser.FileResult{
		makeResult("a.go", nil, []string{"_helper", "Helper"}),
		makeResult("b.go", []string{"_helper", "Helper"}, nil),
	}

	g := BuildWithWeights(results, WeightOptions{ChatFiles: []string{"nonexistent.go"}})
	edges := g.Edges("a.go")
	if len(edges) != 1 {
		t.Fatalf("len(Edges(a.go)) = %d, want 1", len(edges))
	}

	if edges[0].Symbols["_helper"] >= edges[0].Symbols["Helper"] {
		t.Fatalf("expected private symbol lower: _helper=%.6f Helper=%.6f", edges[0].Symbols["_helper"], edges[0].Symbols["Helper"])
	}
}

func TestBuildWithWeightsCommonNameLowerWeight(t *testing.T) {
	results := make([]parser.FileResult, 0, 20)
	results = append(results, makeResult("a.go", nil, []string{"New", "ParseTokens"}))
	results = append(results, makeResult("b.go", []string{"New", "ParseTokens"}, nil))
	for i := 0; i < 17; i++ {
		results = append(results, makeResult(
			"n"+string(rune('a'+i))+".go",
			[]string{"New"},
			nil,
		))
	}
	results = append(results, makeResult("z.go", []string{"Other"}, nil))

	g := BuildWithWeights(results, WeightOptions{ChatFiles: []string{"nonexistent.go"}})
	edges := g.Edges("a.go")
	var edgeToB *Edge
	for i := range edges {
		if edges[i].Dst == "b.go" {
			edgeToB = &edges[i]
			break
		}
	}
	if edgeToB == nil {
		t.Fatalf("expected edge from a.go to b.go, got edges=%v", edges)
	}

	if edgeToB.Symbols["New"] >= edgeToB.Symbols["ParseTokens"] {
		t.Fatalf("expected common symbol lower on edge a.go->b.go: New=%.6f ParseTokens=%.6f", edgeToB.Symbols["New"], edgeToB.Symbols["ParseTokens"])
	}
}

func mapsEqual(a, b map[string]float64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || math.Abs(av-bv) >= 1e-12 {
			return false
		}
	}
	return true
}

func TestBuildImportAwareReferenceResolution(t *testing.T) {
	t.Parallel()

	goDef := func(path string) parser.FileResult {
		return parser.FileResult{
			Path:     path,
			Language: languages.LanguageGo,
			Tags:     []model.Tag{{Kind: model.KindDef, Symbol: "Target", Line: 1}},
		}
	}
	pyDef := func(path string) parser.FileResult {
		return parser.FileResult{
			Path:     path,
			Language: languages.LanguagePython,
			Tags:     []model.Tag{{Kind: model.KindDef, Symbol: "encode", Line: 1}},
		}
	}
	goRef := func(path, qualifier string, imports []model.Import) parser.FileResult {
		return parser.FileResult{
			Path:     path,
			Language: languages.LanguageGo,
			Imports:  imports,
			Tags:     []model.Tag{{Kind: model.KindRef, Symbol: "Target", Line: 4, Qualifier: qualifier}},
		}
	}
	pyRef := func(path, qualifier string, imports []model.Import) parser.FileResult {
		return parser.FileResult{
			Path:     path,
			Language: languages.LanguagePython,
			Imports:  imports,
			Tags:     []model.Tag{{Kind: model.KindRef, Symbol: "encode", Line: 4, Qualifier: qualifier}},
		}
	}

	tests := []struct {
		name      string
		results   []parser.FileResult
		src       string
		wantDsts  []string
		wantNoDst []string
	}{
		{
			name: "go qualified call resolves import",
			results: []parser.FileResult{
				goRef("go/api/handlers.go", "core", []model.Import{{Alias: "core", Path: "example.com/precision/go/core"}}),
				goDef("go/core/target.go"),
				goDef("go/legacy/target.go"),
			},
			src:       "go/api/handlers.go",
			wantDsts:  []string{"go/core/target.go"},
			wantNoDst: []string{"go/legacy/target.go"},
		},
		{
			name: "go unqualified call stays in package",
			results: []parser.FileResult{
				goRef("go/legacy/worker.go", "", nil),
				goDef("go/core/target.go"),
				goDef("go/legacy/target.go"),
			},
			src:       "go/legacy/worker.go",
			wantDsts:  []string{"go/legacy/target.go"},
			wantNoDst: []string{"go/core/target.go"},
		},
		{
			name: "go unresolved reference falls back",
			results: []parser.FileResult{
				goRef("go/api/unknown.go", "", nil),
				goDef("go/core/target.go"),
				goDef("go/legacy/target.go"),
			},
			src:      "go/api/unknown.go",
			wantDsts: []string{"go/core/target.go", "go/legacy/target.go"},
		},
		{
			name: "python from import resolves module",
			results: []parser.FileResult{
				pyRef("python/api/handlers.py", "", []model.Import{{Alias: "encode", Path: "service.encoder", Symbol: "encode"}}),
				pyDef("python/service/encoder.py"),
				pyDef("python/legacy/encoder.py"),
			},
			src:       "python/api/handlers.py",
			wantDsts:  []string{"python/service/encoder.py"},
			wantNoDst: []string{"python/legacy/encoder.py"},
		},
		{
			name: "python module alias resolves import",
			results: []parser.FileResult{
				pyRef("python/api/attributes.py", "encoder", []model.Import{{Alias: "encoder", Path: "service.encoder"}}),
				pyDef("python/service/encoder.py"),
				pyDef("python/legacy/encoder.py"),
			},
			src:       "python/api/attributes.py",
			wantDsts:  []string{"python/service/encoder.py"},
			wantNoDst: []string{"python/legacy/encoder.py"},
		},
		{
			name: "python local call stays in package",
			results: []parser.FileResult{
				pyRef("python/legacy/worker.py", "", nil),
				pyDef("python/service/encoder.py"),
				pyDef("python/legacy/encoder.py"),
			},
			src:       "python/legacy/worker.py",
			wantDsts:  []string{"python/legacy/encoder.py"},
			wantNoDst: []string{"python/service/encoder.py"},
		},
		{
			name: "python unresolved reference falls back",
			results: []parser.FileResult{
				pyRef("python/api/unknown.py", "", nil),
				pyDef("python/service/encoder.py"),
				pyDef("python/legacy/encoder.py"),
			},
			src:      "python/api/unknown.py",
			wantDsts: []string{"python/service/encoder.py", "python/legacy/encoder.py"},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			g := Build(tc.results)
			for _, dst := range tc.wantDsts {
				if !g.HasEdge(tc.src, dst) {
					t.Fatalf("missing edge %s -> %s; edges=%#v", tc.src, dst, g.Edges(tc.src))
				}
			}
			for _, dst := range tc.wantNoDst {
				if g.HasEdge(tc.src, dst) {
					t.Fatalf("unexpected edge %s -> %s; edges=%#v", tc.src, dst, g.Edges(tc.src))
				}
			}
		})
	}
}

func TestBuildGoInterfaceAndMethodResolution(t *testing.T) {
	t.Parallel()

	goFile := func(path string, tags []model.Tag, bindings ...model.TypeBinding) parser.FileResult {
		return parser.FileResult{
			Path:         path,
			Language:     languages.LanguageGo,
			Tags:         tags,
			TypeBindings: bindings,
		}
	}
	def := func(symbol, receiver string, iface bool) model.Tag {
		return model.Tag{Kind: model.KindDef, Symbol: symbol, Line: 1, Receiver: receiver, Interface: iface}
	}
	ref := func(symbol, qualifier string) model.Tag {
		return model.Tag{Kind: model.KindRef, Symbol: symbol, Line: 4, Qualifier: qualifier}
	}

	results := []parser.FileResult{
		goFile("go/storage/iface.go", []model.Tag{
			def("Storer", "", false),
			def("Save", "Storer", true),
			def("Load", "Storer", true),
		}),
		goFile("go/disk/store.go", []model.Tag{
			def("Store", "", false),
			def("Save", "Store", false),
			def("Load", "Store", false),
		}),
		goFile("go/memory/cache.go", []model.Tag{
			def("Cache", "", false),
			def("Save", "Cache", false),
		}),
		goFile("go/disk/temp.go", []model.Tag{
			def("Temp", "", false),
			def("Save", "Temp", false),
		}),
		goFile("go/api/use.go", []model.Tag{ref("Save", "store")}, model.TypeBinding{Name: "store", Type: "Storer"}),
		goFile("go/disk/use.go", []model.Tag{ref("Save", "store")}, model.TypeBinding{Name: "store", Type: "Store"}),
		goFile("go/disk/temp_use.go", []model.Tag{ref("Save", "t")}, model.TypeBinding{Name: "t", Type: "Temp"}),
	}
	g := Build(results)

	assertEdge := func(src, dst string, want bool) {
		t.Helper()
		if got := g.HasEdge(src, dst); got != want {
			t.Fatalf("HasEdge(%q, %q) = %v, want %v; edges=%#v", src, dst, got, want, g.Edges(src))
		}
	}

	assertEdge("go/api/use.go", "go/storage/iface.go", true)
	assertEdge("go/api/use.go", "go/disk/store.go", true)
	assertEdge("go/api/use.go", "go/memory/cache.go", false)
	assertEdge("go/api/use.go", "go/disk/temp.go", false)

	assertEdge("go/disk/use.go", "go/disk/store.go", true)
	assertEdge("go/disk/use.go", "go/disk/temp.go", false)
	assertEdge("go/disk/use.go", "go/memory/cache.go", false)
	assertEdge("go/disk/use.go", "go/storage/iface.go", false)

	assertEdge("go/disk/temp_use.go", "go/disk/temp.go", true)
	assertEdge("go/disk/temp_use.go", "go/disk/store.go", false)
}

func TestBuildScriptAndPHPImportResolution(t *testing.T) {
	t.Parallel()

	def := func(symbol string) model.Tag {
		return model.Tag{Kind: model.KindDef, Symbol: symbol, Line: 1}
	}
	ref := func(symbol, qualifier string) model.Tag {
		return model.Tag{Kind: model.KindRef, Symbol: symbol, Line: 4, Qualifier: qualifier}
	}

	results := []parser.FileResult{
		{Path: "js/core/target.js", Language: languages.LanguageJavaScript, Tags: []model.Tag{def("Target")}},
		{Path: "js/legacy/target.js", Language: languages.LanguageJavaScript, Tags: []model.Tag{def("Target")}},
		{Path: "js/api/use-core.js", Language: languages.LanguageJavaScript, Imports: []model.Import{{Alias: "Target", Path: "../core/target", Symbol: "Target"}}, Tags: []model.Tag{ref("Target", "")}},
		{Path: "js/api/ns-core.js", Language: languages.LanguageJavaScript, Imports: []model.Import{{Alias: "core", Path: "../core/target"}}, Tags: []model.Tag{ref("Target", "core")}},
		{Path: "js/legacy/alias.js", Language: languages.LanguageJavaScript, Imports: []model.Import{{Alias: "LocalTarget", Path: "./target.js", Symbol: "Target"}}, Tags: []model.Tag{ref("LocalTarget", "")}},
		{Path: "ts/core/target.ts", Language: languages.LanguageTypeScript, Tags: []model.Tag{def("Target")}},
		{Path: "ts/legacy/target.ts", Language: languages.LanguageTypeScript, Tags: []model.Tag{def("Target")}},
		{Path: "ts/api/use-core.ts", Language: languages.LanguageTypeScript, Imports: []model.Import{{Alias: "Target", Path: "../core/target", Symbol: "Target"}}, Tags: []model.Tag{ref("Target", "")}},
		{Path: "php/core/Target.php", Language: languages.LanguagePHP, Tags: []model.Tag{def("Run")}},
		{Path: "php/legacy/Target.php", Language: languages.LanguagePHP, Tags: []model.Tag{def("Run")}},
		{Path: "php/api/UseCore.php", Language: languages.LanguagePHP, Imports: []model.Import{{Alias: "Target", Path: `Core\Target`}}, Tags: []model.Tag{ref("Run", "Target")}},
		{Path: "php/api/UseAlias.php", Language: languages.LanguagePHP, Imports: []model.Import{{Alias: "LegacyTarget", Path: `Legacy\Target`}}, Tags: []model.Tag{ref("Run", "LegacyTarget")}},
	}
	g := Build(results)
	assertEdge := func(src, dst string, want bool) {
		t.Helper()
		if got := g.HasEdge(src, dst); got != want {
			t.Fatalf("HasEdge(%q,%q)=%v want %v; edges=%#v", src, dst, got, want, g.Edges(src))
		}
	}

	assertEdge("js/api/use-core.js", "js/core/target.js", true)
	assertEdge("js/api/use-core.js", "js/legacy/target.js", false)
	assertEdge("js/api/ns-core.js", "js/core/target.js", true)
	assertEdge("js/api/ns-core.js", "js/legacy/target.js", false)
	assertEdge("js/legacy/alias.js", "js/legacy/target.js", true)
	assertEdge("js/legacy/alias.js", "js/core/target.js", false)
	assertEdge("ts/api/use-core.ts", "ts/core/target.ts", true)
	assertEdge("ts/api/use-core.ts", "ts/legacy/target.ts", false)
	assertEdge("php/api/UseCore.php", "php/core/Target.php", true)
	assertEdge("php/api/UseCore.php", "php/legacy/Target.php", false)
	assertEdge("php/api/UseAlias.php", "php/legacy/Target.php", true)
	assertEdge("php/api/UseAlias.php", "php/core/Target.php", false)
}

func TestBuildMultiLanguageInterfaceResolution(t *testing.T) {
	t.Parallel()

	type languageCase struct {
		name        string
		language    languages.Language
		dir         string
		method      string
		method2     string
		bindingType string
	}
	cases := []languageCase{
		{name: "java", language: languages.LanguageJava, dir: "java/iface", method: "save", method2: "load", bindingType: "Storer"},
		{name: "csharp", language: languages.LanguageCSharp, dir: "csharp/iface", method: "Save", method2: "Load", bindingType: "Storer"},
		{name: "kotlin", language: languages.LanguageKotlin, dir: "kotlin/iface", method: "save", method2: "load", bindingType: "Storer"},
		{name: "rust", language: languages.LanguageRust, dir: "rust/iface", method: "save", method2: "load", bindingType: "Storer"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			def := func(path string, receiver, symbol string, iface bool) model.Tag {
				return model.Tag{Kind: model.KindDef, Symbol: symbol, Line: 1, Receiver: receiver, Interface: iface}
			}
			ifacePath := tc.dir + "/Storer"
			storePath := tc.dir + "/Store"
			partialPath := tc.dir + "/Partial"
			usePath := tc.dir + "/Use"
			results := []parser.FileResult{
				{Path: ifacePath, Language: tc.language, Tags: []model.Tag{
					def(ifacePath, "Storer", tc.method, true),
					def(ifacePath, "Storer", tc.method2, true),
				}},
				{Path: storePath, Language: tc.language, Tags: []model.Tag{
					def(storePath, "Store", tc.method, false),
					def(storePath, "Store", tc.method2, false),
				}},
				{Path: partialPath, Language: tc.language, Tags: []model.Tag{
					def(partialPath, "Partial", tc.method, false),
				}},
				{Path: usePath, Language: tc.language,
					TypeBindings: []model.TypeBinding{{Name: "store", Type: tc.bindingType}},
					Tags:         []model.Tag{{Kind: model.KindRef, Symbol: tc.method, Line: 4, Qualifier: "store"}},
				},
			}
			g := Build(results)
			assertEdge := func(src, dst string, want bool) {
				t.Helper()
				if got := g.HasEdge(src, dst); got != want {
					t.Fatalf("HasEdge(%q,%q)=%v want %v; edges=%#v", src, dst, got, want, g.Edges(src))
				}
			}
			assertEdge(usePath, ifacePath, true)
			assertEdge(usePath, storePath, true)
			assertEdge(usePath, partialPath, false)
		})
	}
}

func TestBuildJVMAndRustImportResolution(t *testing.T) {
	t.Parallel()

	def := func(path string, lang languages.Language, symbols ...string) parser.FileResult {
		tags := make([]model.Tag, 0, len(symbols))
		for i, symbol := range symbols {
			tags = append(tags, model.Tag{Kind: model.KindDef, Symbol: symbol, Line: i + 1})
		}
		return parser.FileResult{Path: path, Language: lang, Tags: tags}
	}
	ref := func(path string, lang languages.Language, symbol, qualifier string, imports ...model.Import) parser.FileResult {
		return parser.FileResult{
			Path:     path,
			Language: lang,
			Imports:  imports,
			Tags:     []model.Tag{{Kind: model.KindRef, Symbol: symbol, Line: 4, Qualifier: qualifier}},
		}
	}

	results := []parser.FileResult{
		def("java/core/Target.java", languages.LanguageJava, "Target", "Run"),
		def("java/legacy/Target.java", languages.LanguageJava, "Target", "Run"),
		ref("java/api/UseCore.java", languages.LanguageJava, "Run", "Target", model.Import{Alias: "Target", Path: "core.Target"}),
		ref("java/api/UseLegacy.java", languages.LanguageJava, "Run", "Target", model.Import{Alias: "Target", Path: "legacy.Target"}),
		def("csharp/core/Target.cs", languages.LanguageCSharp, "Target", "Run"),
		def("csharp/legacy/Target.cs", languages.LanguageCSharp, "Target", "Run"),
		ref("csharp/api/UseCore.cs", languages.LanguageCSharp, "Run", "CoreTarget", model.Import{Alias: "CoreTarget", Path: "core.Target"}),
		ref("csharp/api/UseLegacy.cs", languages.LanguageCSharp, "Run", "LegacyTarget", model.Import{Alias: "LegacyTarget", Path: "legacy.Target"}),
		def("kotlin/core/Target.kt", languages.LanguageKotlin, "Target", "run"),
		def("kotlin/legacy/Target.kt", languages.LanguageKotlin, "Target", "run"),
		ref("kotlin/api/UseCore.kt", languages.LanguageKotlin, "run", "Target", model.Import{Alias: "Target", Path: "core.Target"}),
		ref("kotlin/api/UseLegacy.kt", languages.LanguageKotlin, "run", "LegacyTarget", model.Import{Alias: "LegacyTarget", Path: "legacy.Target"}),
		def("rust/core.rs", languages.LanguageRust, "Target", "run"),
		def("rust/legacy.rs", languages.LanguageRust, "Target", "run"),
		ref("rust/api_core.rs", languages.LanguageRust, "run", "Target", model.Import{Alias: "Target", Path: "crate::core", Symbol: "Target"}),
		ref("rust/api_legacy.rs", languages.LanguageRust, "run", "LegacyTarget", model.Import{Alias: "LegacyTarget", Path: "crate::legacy", Symbol: "Target"}),
		// Unqualified self-reference inside an impl block must not link sibling modules.
		ref("rust/core.rs", languages.LanguageRust, "Target", ""),
	}
	g := Build(results)
	assertEdge := func(src, dst string, want bool) {
		t.Helper()
		if got := g.HasEdge(src, dst); got != want {
			t.Fatalf("HasEdge(%q,%q)=%v want %v; edges=%#v", src, dst, got, want, g.Edges(src))
		}
	}

	assertEdge("java/api/UseCore.java", "java/core/Target.java", true)
	assertEdge("java/api/UseCore.java", "java/legacy/Target.java", false)
	assertEdge("java/api/UseLegacy.java", "java/legacy/Target.java", true)
	assertEdge("java/api/UseLegacy.java", "java/core/Target.java", false)
	assertEdge("csharp/api/UseCore.cs", "csharp/core/Target.cs", true)
	assertEdge("csharp/api/UseCore.cs", "csharp/legacy/Target.cs", false)
	assertEdge("csharp/api/UseLegacy.cs", "csharp/legacy/Target.cs", true)
	assertEdge("csharp/api/UseLegacy.cs", "csharp/core/Target.cs", false)
	assertEdge("kotlin/api/UseCore.kt", "kotlin/core/Target.kt", true)
	assertEdge("kotlin/api/UseCore.kt", "kotlin/legacy/Target.kt", false)
	assertEdge("kotlin/api/UseLegacy.kt", "kotlin/legacy/Target.kt", true)
	assertEdge("kotlin/api/UseLegacy.kt", "kotlin/core/Target.kt", false)
	assertEdge("rust/api_core.rs", "rust/core.rs", true)
	assertEdge("rust/api_core.rs", "rust/legacy.rs", false)
	assertEdge("rust/api_legacy.rs", "rust/legacy.rs", true)
	assertEdge("rust/api_legacy.rs", "rust/core.rs", false)
	assertEdge("rust/core.rs", "rust/legacy.rs", false)
}

func TestBuildFiltersCrossLanguageDefinitions(t *testing.T) {
	t.Parallel()

	results := []parser.FileResult{
		{Path: "go/core/target.go", Language: languages.LanguageGo, Tags: []model.Tag{{Kind: model.KindDef, Symbol: "Target", Line: 1}}},
		{Path: "js/core/target.js", Language: languages.LanguageJavaScript, Tags: []model.Tag{{Kind: model.KindDef, Symbol: "Target", Line: 1}}},
		{Path: "go/api/use.go", Language: languages.LanguageGo, Tags: []model.Tag{{Kind: model.KindRef, Symbol: "Target", Line: 2}}},
	}
	g := Build(results)
	if !g.HasEdge("go/api/use.go", "go/core/target.go") {
		t.Fatalf("expected same-language edge; edges=%#v", g.Edges("go/api/use.go"))
	}
	if g.HasEdge("go/api/use.go", "js/core/target.js") {
		t.Fatalf("unexpected cross-language edge; edges=%#v", g.Edges("go/api/use.go"))
	}
}

func TestIncomingEdges(t *testing.T) {
	t.Parallel()

	g := Build([]parser.FileResult{
		makeResult("z.go", nil, []string{"Shared", "Shared"}),
		makeResult("a.go", nil, []string{"Shared", "OnlyA"}),
		makeResult("lib.go", []string{"Shared", "OnlyA"}, nil),
	})

	t.Run("SortedBySourceWithDefensiveSymbols", func(t *testing.T) {
		edges := g.IncomingEdges("lib.go")
		if len(edges) != 2 {
			t.Fatalf("len(IncomingEdges) = %d, want 2", len(edges))
		}
		if edges[0].Src != "a.go" || edges[1].Src != "z.go" {
			t.Fatalf("edge order = [%q, %q], want [a.go, z.go]", edges[0].Src, edges[1].Src)
		}
		if edges[0].Dst != "lib.go" {
			t.Fatalf("edges[0].Dst = %q, want lib.go", edges[0].Dst)
		}
		if got := edges[0].Symbols["Shared"]; got != 1 {
			t.Fatalf("Shared weight = %v, want 1", got)
		}
		if got := edges[1].Symbols["Shared"]; got != 2 {
			t.Fatalf("z.go Shared weight = %v, want 2", got)
		}
		edges[0].Symbols["Shared"] = 99
		if got := g.IncomingEdges("lib.go")[0].Symbols["Shared"]; got != 1 {
			t.Fatalf("mutating returned symbols changed graph: got %v, want 1", got)
		}
	})

	t.Run("MissingNodeReturnsEmptySlice", func(t *testing.T) {
		edges := g.IncomingEdges("missing.go")
		if edges == nil || len(edges) != 0 {
			t.Fatalf("IncomingEdges(missing.go) = %#v, want non-nil empty slice", edges)
		}
	})
}

func TestBuildWithWeightsDampAmbiguity(t *testing.T) {
	t.Parallel()

	results := []parser.FileResult{
		makeResult("src.go", nil, []string{"Handle", "Unique"}),
		makeResult("a.go", []string{"Handle"}, nil),
		makeResult("b.go", []string{"Handle", "Unique"}, nil),
	}
	raw := Build(results)
	damped := BuildWithWeights(results, WeightOptions{DampAmbiguity: true})

	rawEdges := raw.Edges("src.go")
	dampedEdges := damped.Edges("src.go")
	if len(rawEdges) != 2 || len(dampedEdges) != 2 {
		t.Fatalf("edges raw=%d damped=%d, want 2", len(rawEdges), len(dampedEdges))
	}
	if got := rawEdges[0].Symbols["Handle"]; got != 1.0 {
		t.Fatalf("raw ambiguous weight = %v, want 1.0", got)
	}
	if got := rawEdges[1].Symbols["Handle"]; got != 1.0 {
		t.Fatalf("raw unique weight = %v, want 1.0", got)
	}
	// Handle resolves to two definitions, so each ambiguous edge is damped by
	// 1/(2*2)=0.25; Unique resolves to one and stays 1.0.
	for _, edge := range dampedEdges {
		if edge.Dst == "a.go" {
			if got := edge.Symbols["Handle"]; got != 0.25 {
				t.Fatalf("damped ambiguous weight = %v, want 0.25", got)
			}
		}
		if edge.Dst == "b.go" {
			if got := edge.Symbols["Handle"]; got != 0.25 {
				t.Fatalf("damped ambiguous weight = %v, want 0.25", got)
			}
			if got := edge.Symbols["Unique"]; got != 1.0 {
				t.Fatalf("damped unique weight = %v, want 1.0", got)
			}
		}
	}
}

func TestBuildPHPTypeBindingsResolveTypedMethods(t *testing.T) {
	t.Parallel()

	results := []parser.FileResult{
		{
			Path: "app/Domain/TicketWorkflow/Services/WorkflowGuardEvaluator.php", Language: languages.LanguagePHP,
			Tags: []model.Tag{{Kind: model.KindDef, Symbol: "evaluateAll", Receiver: "WorkflowGuardEvaluator", Line: 47}},
		},
		{
			Path: "app/Domain/TicketWorkflow/ValueObjects/EffectiveWorkflow.php", Language: languages.LanguagePHP,
			Tags: []model.Tag{{Kind: model.KindDef, Symbol: "status", Receiver: "EffectiveWorkflow", Line: 65}},
		},
		{
			Path: "app/Http/Controllers/OverrideController.php", Language: languages.LanguagePHP,
			Tags: []model.Tag{{Kind: model.KindDef, Symbol: "status", Receiver: "OverrideController", Line: 65}},
		},
		{
			Path: "app/Domain/TicketWorkflow/Services/TicketWorkflowEngine.php", Language: languages.LanguagePHP,
			TypeBindings: []model.TypeBinding{
				{Name: "guards", Type: "WorkflowGuardEvaluator"},
				{Name: "wf", Type: "EffectiveWorkflow"},
			},
			Tags: []model.Tag{
				{Kind: model.KindRef, Symbol: "evaluateAll", Qualifier: "guards", Line: 47},
				{Kind: model.KindRef, Symbol: "status", Qualifier: "wf", Line: 55},
			},
		},
	}
	g := Build(results)
	engine := "app/Domain/TicketWorkflow/Services/TicketWorkflowEngine.php"
	if !g.HasEdge(engine, "app/Domain/TicketWorkflow/Services/WorkflowGuardEvaluator.php") {
		t.Fatalf("typed PHP method edge to evaluator missing: %#v", g.Edges(engine))
	}
	if !g.HasEdge(engine, "app/Domain/TicketWorkflow/ValueObjects/EffectiveWorkflow.php") {
		t.Fatalf("typed PHP method edge to EffectiveWorkflow missing: %#v", g.Edges(engine))
	}
	if g.HasEdge(engine, "app/Http/Controllers/OverrideController.php") {
		t.Fatalf("untyped ambiguous status edge should not resolve to OverrideController: %#v", g.Edges(engine))
	}
}
