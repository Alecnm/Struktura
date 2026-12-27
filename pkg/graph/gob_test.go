package graph

import (
	"bytes"
	"encoding/gob"
	"reflect"
	"testing"

	"github.com/alecnm/struktura/pkg/parser"
)

func TestGraphGobRoundTrip(t *testing.T) {
	g := Build([]parser.FileResult{
		makeResult("a.go", nil, []string{"Foo", "Bar"}),
		makeResult("b.go", []string{"Foo"}, []string{"Baz"}),
		makeResult("c.go", []string{"Baz"}, nil),
		makeResult("isolated.go", []string{"Only"}, nil),
	})
	originalNodes := g.Nodes()
	originalEdges := g.Edges("a.go")
	originalBEdges := g.IncomingEdges("b.go")

	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(g); err != nil {
		t.Fatalf("encode graph: %v", err)
	}
	var decoded Graph
	if err := gob.NewDecoder(&buf).Decode(&decoded); err != nil {
		t.Fatalf("decode graph: %v", err)
	}

	if decoded.NodeCount() != g.NodeCount() {
		t.Fatalf("NodeCount = %d, want %d", decoded.NodeCount(), g.NodeCount())
	}
	if decoded.EdgeCount() != g.EdgeCount() {
		t.Fatalf("EdgeCount = %d, want %d", decoded.EdgeCount(), g.EdgeCount())
	}
	if !reflect.DeepEqual(decoded.Nodes(), originalNodes) {
		t.Fatalf("Nodes mismatch\n got: %v\nwant: %v", decoded.Nodes(), originalNodes)
	}
	if !reflect.DeepEqual(decoded.Edges("a.go"), originalEdges) {
		t.Fatalf("Edges mismatch\n got: %#v\nwant: %#v", decoded.Edges("a.go"), originalEdges)
	}
	if !reflect.DeepEqual(decoded.IncomingEdges("b.go"), originalBEdges) {
		t.Fatalf("IncomingEdges mismatch\n got: %#v\nwant: %#v", decoded.IncomingEdges("b.go"), originalBEdges)
	}
	if !decoded.HasEdge("a.go", "b.go") {
		t.Fatal("decoded graph missing edge a.go -> b.go")
	}
	if !decoded.HasEdge("b.go", "c.go") {
		t.Fatal("decoded graph missing edge b.go -> c.go")
	}
}

func TestGraphGobRoundTripEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(Graph{}); err != nil {
		t.Fatalf("encode empty graph: %v", err)
	}
	var decoded Graph
	if err := gob.NewDecoder(&buf).Decode(&decoded); err != nil {
		t.Fatalf("decode empty graph: %v", err)
	}
	if decoded.NodeCount() != 0 || decoded.EdgeCount() != 0 {
		t.Fatalf("decoded empty graph counts = %d/%d, want 0/0", decoded.NodeCount(), decoded.EdgeCount())
	}
}
