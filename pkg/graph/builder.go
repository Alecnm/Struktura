package graph

import (
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

// WeightOptions carries optional heuristic inputs for BuildWithWeights.
// A zero-value WeightOptions produces weights equal to raw reference counts
// cast to float64.
type WeightOptions struct {
	// ChatFiles are active session file paths whose outgoing references receive
	// a strong boost.
	ChatFiles []string

	// MentionedIdents are symbols explicitly referenced in context whose edges
	// receive a strong boost.
	MentionedIdents []string

	// ChangedFiles are locally changed files whose outgoing references receive
	// a mid-level boost.
	ChangedFiles []string

	// DampAmbiguity downweights references that resolved to multiple candidate
	// definitions (for example untyped receiver calls with many same-name
	// methods). It is opt-in so raw reference-count graphs keep their historical
	// semantics.
	DampAmbiguity bool
}

// Build constructs a Graph from normalized per-file parser results.
//
// Build performs two passes: first it indexes all symbol definitions, then it
// connects each reference tag to every matching definition file (excluding
// self-references) while counting per-symbol occurrences on each edge.
func Build(results []parser.FileResult) Graph {
	return BuildWithWeights(results, WeightOptions{})
}

// BuildWithWeights constructs a Graph from normalized per-file parser results,
// applying per-symbol heuristic multipliers during ref accumulation.
func BuildWithWeights(results []parser.FileResult, opts WeightOptions) Graph {
	adj := make(map[string]map[string]map[string]float64)
	nodes := make(map[string]struct{})
	// Preserve zero-value compatibility: when no contextual signals are provided,
	// BuildWithWeights should behave like legacy raw reference counting.
	applyHeuristics := len(opts.ChatFiles) > 0 || len(opts.MentionedIdents) > 0 || len(opts.ChangedFiles) > 0

	defIndex := make(map[string][]definition)
	for _, result := range results {
		for _, tag := range result.Tags {
			if tag.Kind != model.KindDef {
				continue
			}
			defIndex[tag.Symbol] = append(defIndex[tag.Symbol], definition{
				path:            result.Path,
				language:        result.Language,
				receiver:        tag.Receiver,
				interfaceMethod: tag.Interface,
			})
		}
	}
	totalFiles := len(results)
	resolver := newRefResolver(results)

	for _, result := range results {
		src := result.Path
		for _, tag := range result.Tags {
			if tag.Kind != model.KindRef {
				continue
			}

			candidates := resolver.resolve(result, tag, defIndex)
			for _, def := range candidates {
				dst := def.path
				if dst == src {
					continue
				}

				if _, ok := adj[src]; !ok {
					adj[src] = make(map[string]map[string]float64)
				}
				if _, ok := adj[src][dst]; !ok {
					adj[src][dst] = make(map[string]float64)
				}

				weight := 1.0
				if applyHeuristics {
					weight = SymbolWeight(tag.Symbol, src, len(defIndex[tag.Symbol]), totalFiles, opts)
				}
				if opts.DampAmbiguity && len(candidates) > 1 {
					penalty := 1.0 / float64(len(candidates)*len(candidates))
					if penalty < 0.01 {
						penalty = 0.01
					}
					weight *= penalty
				}
				adj[src][dst][tag.Symbol] += weight
				nodes[src] = struct{}{}
				nodes[dst] = struct{}{}
			}
		}
	}

	radj := make(map[string]map[string]map[string]float64)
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
