package rank

import (
	"math"

	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

const (
	dampingFactor  = 0.85
	convergenceEps = 1e-6
	maxIterations  = 100
	excludeEps     = 1e-10
)

// Options configures optional personalization boosts for Rank.
// A zero-value Options produces uniform (baseline) PageRank.
type Options struct {
	// ChatFiles are file paths that receive a personalization boost.
	ChatFiles []string

	// MentionedFiles are additional file paths that receive a personalization boost.
	MentionedFiles []string

	// OtherFiles are additional relevant file paths that receive a
	// personalization boost and remain semantically distinct from MentionedFiles.
	OtherFiles []string

	// ChangedFiles are locally changed file paths that receive a context
	// personalization boost.
	ChangedFiles []string

	// MentionedIdents are symbol names whose defining files receive a boost.
	// Resolved by scanning the files []parser.FileResult argument to Rank.
	MentionedIdents []string

	// ExcludeUnranked, when true, omits files with rank ≤ 1e-10 from the returned map.
	ExcludeUnranked bool
}

type adjEntry struct {
	dst    int
	weight float64
}

// Rank computes personalized iterative PageRank over g, returning a map from
// file path to rank score. The sum of all returned scores is approximately 1.0.
//
// files is used only for MentionedIdents resolution (locating KindDef tags).
// Rank does not panic on empty or nil inputs.
func Rank(g graph.Graph, files []parser.FileResult, opts Options) map[string]float64 {
	nodes := g.Nodes()
	if len(nodes) == 0 {
		return make(map[string]float64)
	}
	if len(nodes) == 1 {
		return map[string]float64{nodes[0]: 1.0}
	}

	n := len(nodes)
	idx := buildNodeIndex(nodes)
	outW, adj := buildAdjacency(g, nodes, idx)
	v := buildPersonalizationVector(nodes, idx, files, opts)

	danglingIndices := make([]int, 0, n)
	for i := range n {
		if outW[i] == 0 {
			danglingIndices = append(danglingIndices, i)
		}
	}

	p := make([]float64, n)
	for i := range n {
		p[i] = 1.0 / float64(n)
	}

	for range maxIterations {
		danglingSum := 0.0
		for _, i := range danglingIndices {
			danglingSum += p[i]
		}

		pNew := make([]float64, n)
		for src := range n {
			if outW[src] == 0 {
				continue
			}

			base := dampingFactor * p[src] / outW[src]
			for _, e := range adj[src] {
				pNew[e.dst] += base * e.weight
			}
		}

		maxDelta := 0.0
		for i := range n {
			pNew[i] += dampingFactor*danglingSum*v[i] + (1.0-dampingFactor)*v[i]
			delta := math.Abs(pNew[i] - p[i])
			if delta > maxDelta {
				maxDelta = delta
			}
		}

		p = pNew
		if maxDelta < convergenceEps {
			break
		}
	}

	out := make(map[string]float64, n)
	for i, node := range nodes {
		if opts.ExcludeUnranked && p[i] <= excludeEps {
			continue
		}
		out[node] = p[i]
	}

	return out
}

func buildNodeIndex(nodes []string) map[string]int {
	idx := make(map[string]int, len(nodes))
	for i, node := range nodes {
		idx[node] = i
	}
	return idx
}

func edgeWeight(e graph.Edge) float64 {
	total := 0.0
	for _, weight := range e.Symbols {
		total += weight
	}
	return total
}

func buildAdjacency(g graph.Graph, nodes []string, idx map[string]int) ([]float64, [][]adjEntry) {
	n := len(nodes)
	outW := make([]float64, n)
	adj := make([][]adjEntry, n)

	for i, src := range nodes {
		edges := g.Edges(src)
		adj[i] = make([]adjEntry, 0, len(edges))
		for _, e := range edges {
			weight := edgeWeight(e)
			if weight <= 0 {
				continue
			}

			dst, ok := idx[e.Dst]
			if !ok {
				continue
			}

			adj[i] = append(adj[i], adjEntry{dst: dst, weight: weight})
			outW[i] += weight
		}
	}

	return outW, adj
}

func buildDefIndex(files []parser.FileResult) map[string][]string {
	defIndex := make(map[string][]string)
	for _, file := range files {
		for _, tag := range file.Tags {
			if tag.Kind != model.KindDef {
				continue
			}
			defIndex[tag.Symbol] = append(defIndex[tag.Symbol], file.Path)
		}
	}
	return defIndex
}

func buildPersonalizationVector(nodes []string, idx map[string]int, files []parser.FileResult, opts Options) []float64 {
	n := len(nodes)
	v := make([]float64, n)
	if n == 0 {
		return v
	}

	boosted := make([]bool, n)
	for _, path := range opts.ChatFiles {
		if i, ok := idx[path]; ok {
			boosted[i] = true
		}
	}
	for _, path := range opts.MentionedFiles {
		if i, ok := idx[path]; ok {
			boosted[i] = true
		}
	}
	for _, path := range opts.OtherFiles {
		if i, ok := idx[path]; ok {
			boosted[i] = true
		}
	}
	for _, path := range opts.ChangedFiles {
		if i, ok := idx[path]; ok {
			boosted[i] = true
		}
	}

	if len(opts.MentionedIdents) > 0 {
		defIndex := buildDefIndex(files)
		for _, ident := range opts.MentionedIdents {
			for _, path := range defIndex[ident] {
				if i, ok := idx[path]; ok {
					boosted[i] = true
				}
			}
		}
	}

	total := 0.0
	for i := range nodes {
		if !boosted[i] {
			continue
		}
		v[i] = 1.0
		total += v[i]
	}

	if total == 0 {
		uniform := 1.0 / float64(n)
		for i := range n {
			v[i] = uniform
		}
		return v
	}

	inv := 1.0 / total
	for i := range n {
		v[i] *= inv
	}

	return v
}
