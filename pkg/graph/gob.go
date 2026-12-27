package graph

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"slices"
)

type graphGobState struct {
	Adj   map[string]map[string]map[string]float64
	Nodes []string
}

// GobEncode encodes the graph's nodes and forward adjacency for snapshots.
func (g Graph) GobEncode() ([]byte, error) {
	nodes := make([]string, 0, len(g.nodes))
	for node := range g.nodes {
		nodes = append(nodes, node)
	}
	slices.Sort(nodes)

	state := graphGobState{Adj: g.adj, Nodes: nodes}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(state); err != nil {
		return nil, fmt.Errorf("encode graph: %w", err)
	}
	return buf.Bytes(), nil
}

// GobDecode restores a graph from GobEncode output, rebuilding reverse edges
// and the node set deterministically.
func (g *Graph) GobDecode(data []byte) error {
	var state graphGobState
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&state); err != nil {
		return fmt.Errorf("decode graph: %w", err)
	}
	if state.Adj == nil {
		state.Adj = make(map[string]map[string]map[string]float64)
	}

	radj := make(map[string]map[string]map[string]float64)
	nodes := make(map[string]struct{}, len(state.Nodes))
	for _, node := range state.Nodes {
		nodes[node] = struct{}{}
	}
	for src, byDst := range state.Adj {
		if _, ok := nodes[src]; !ok {
			nodes[src] = struct{}{}
		}
		for dst, symbols := range byDst {
			if _, ok := nodes[dst]; !ok {
				nodes[dst] = struct{}{}
			}
			if radj[dst] == nil {
				radj[dst] = make(map[string]map[string]float64)
			}
			radj[dst][src] = symbols
		}
	}

	g.adj = state.Adj
	g.radj = radj
	g.nodes = nodes
	return nil
}
