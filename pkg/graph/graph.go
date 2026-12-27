package graph

import "slices"

// Edge represents a directed weighted relationship from one file to another,
// annotated with per-symbol heuristic-adjusted reference weights.
type Edge struct {
	Src     string
	Dst     string
	Symbols map[string]float64
}

// Graph is an immutable directed weighted multigraph of file relationships.
//
// Invariants:
//   - No self-edges are emitted by Build.
//   - Accessor methods return deterministic sorted output.
//   - EdgeCount reports distinct (src, dst) pairs.
type Graph struct {
	adj   map[string]map[string]map[string]float64
	radj  map[string]map[string]map[string]float64
	nodes map[string]struct{}
}

// NodeCount returns the number of distinct file-path nodes.
func (g Graph) NodeCount() int {
	return len(g.nodes)
}

// EdgeCount returns the number of distinct (source, destination) pairs.
func (g Graph) EdgeCount() int {
	count := 0
	for _, byDst := range g.adj {
		count += len(byDst)
	}
	return count
}

// HasEdge reports whether a directed edge from src to dst exists.
func (g Graph) HasEdge(src, dst string) bool {
	byDst, ok := g.adj[src]
	if !ok {
		return false
	}
	_, ok = byDst[dst]
	return ok
}

// Nodes returns all graph nodes in ascending lexicographic order.
func (g Graph) Nodes() []string {
	nodes := make([]string, 0, len(g.nodes))
	for node := range g.nodes {
		nodes = append(nodes, node)
	}
	slices.Sort(nodes)
	return nodes
}

// Edges returns all outbound edges from src sorted by destination path.
//
// Symbols metadata is returned as a defensive copy so callers cannot mutate the
// graph's internal adjacency state.
func (g Graph) Edges(src string) []Edge {
	byDst, ok := g.adj[src]
	if !ok {
		return []Edge{}
	}

	edges := make([]Edge, 0, len(byDst))
	for dst, symbols := range byDst {
		symbolsCopy := make(map[string]float64, len(symbols))
		for symbol, count := range symbols {
			symbolsCopy[symbol] = count
		}

		edges = append(edges, Edge{
			Src:     src,
			Dst:     dst,
			Symbols: symbolsCopy,
		})
	}

	slices.SortFunc(edges, func(a, b Edge) int {
		if a.Dst < b.Dst {
			return -1
		}
		if a.Dst > b.Dst {
			return 1
		}
		return 0
	})

	return edges
}

// IncomingEdges returns all inbound edges to dst sorted by source path.
//
// Symbols metadata is returned as a defensive copy so callers cannot mutate the
// graph's internal adjacency state.
func (g Graph) IncomingEdges(dst string) []Edge {
	bySrc, ok := g.radj[dst]
	if !ok {
		return []Edge{}
	}

	edges := make([]Edge, 0, len(bySrc))
	for src, symbols := range bySrc {
		symbolsCopy := make(map[string]float64, len(symbols))
		for symbol, count := range symbols {
			symbolsCopy[symbol] = count
		}

		edges = append(edges, Edge{
			Src:     src,
			Dst:     dst,
			Symbols: symbolsCopy,
		})
	}

	slices.SortFunc(edges, func(a, b Edge) int {
		if a.Src < b.Src {
			return -1
		}
		if a.Src > b.Src {
			return 1
		}
		return 0
	})

	return edges
}

// PrecisionEdge is an exact reference edge supplied by an external precision
// index (for example an LSP or SCIP bridge).
type PrecisionEdge struct {
	Src    string
	Dst    string
	Symbol string
	Weight float64
}

// WithPrecisionEdges returns a copy of g with exact edges merged in. The
// receiver is not mutated.
func (g Graph) WithPrecisionEdges(edges []PrecisionEdge) Graph {
	if len(edges) == 0 {
		return g
	}
	adj := make(map[string]map[string]map[string]float64, len(g.adj)+len(edges))
	for src, byDst := range g.adj {
		cloned := make(map[string]map[string]float64, len(byDst))
		for dst, symbols := range byDst {
			syms := make(map[string]float64, len(symbols))
			for symbol, weight := range symbols {
				syms[symbol] = weight
			}
			cloned[dst] = syms
		}
		adj[src] = cloned
	}
	nodes := make(map[string]struct{}, len(g.nodes)+len(edges)*2)
	for node := range g.nodes {
		nodes[node] = struct{}{}
	}
	for _, edge := range edges {
		if edge.Src == "" || edge.Dst == "" || edge.Src == edge.Dst || edge.Symbol == "" {
			continue
		}
		weight := edge.Weight
		if weight <= 0 {
			weight = 1
		}
		if adj[edge.Src] == nil {
			adj[edge.Src] = make(map[string]map[string]float64)
		}
		if adj[edge.Src][edge.Dst] == nil {
			adj[edge.Src][edge.Dst] = make(map[string]float64)
		}
		adj[edge.Src][edge.Dst][edge.Symbol] += weight
		nodes[edge.Src] = struct{}{}
		nodes[edge.Dst] = struct{}{}
	}
	radj := make(map[string]map[string]map[string]float64, len(adj))
	for src, byDst := range adj {
		for dst, symbols := range byDst {
			if radj[dst] == nil {
				radj[dst] = make(map[string]map[string]float64)
			}
			radj[dst][src] = symbols
		}
	}
	return Graph{adj: adj, radj: radj, nodes: nodes}
}
