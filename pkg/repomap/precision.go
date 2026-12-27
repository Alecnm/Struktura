package repomap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alecnm/struktura/pkg/cache"
	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/graph"
)

// PrecisionReference is one exact reference supplied by an external precision
// index (for example an LSP or SCIP adapter). File is the referencing source
// file; TargetFile is the defining file for Symbol.
type PrecisionReference struct {
	File         string  `json:"file"`
	Line         int     `json:"line,omitempty"`
	Symbol       string  `json:"symbol"`
	TargetFile   string  `json:"target_file"`
	Weight       float64 `json:"weight,omitempty"`
	TargetSymbol string  `json:"target_symbol,omitempty"`
}

// PrecisionIndex is the JSON sidecar schema loaded from
// <root>/.struktura/precision.json or IndexOptions.PrecisionIndexPath.
type PrecisionIndex struct {
	Version    string               `json:"version"`
	References []PrecisionReference `json:"references,omitempty"`
}

func loadPrecisionIndex(canonicalRoot, configuredPath string) ([]graph.PrecisionEdge, string, error) {
	path := strings.TrimSpace(configuredPath)
	explicit := path != ""
	if path == "" {
		candidate := filepath.Join(canonicalRoot, ".struktura", "precision.json")
		if _, err := os.Stat(candidate); err != nil {
			if os.IsNotExist(err) {
				return nil, "", nil
			}
			return nil, "", fmt.Errorf("stat precision index: %w", err)
		}
		path = filepath.Join(".struktura", "precision.json")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(canonicalRoot, filepath.FromSlash(path))
	}
	realPath, err := containment.ResolveWithin(canonicalRoot, path)
	if err != nil {
		return nil, "", fmt.Errorf("resolve precision index: %w", err)
	}
	raw, err := os.ReadFile(realPath)
	if err != nil {
		return nil, "", fmt.Errorf("read precision index: %w", err)
	}
	var index PrecisionIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, "", fmt.Errorf("decode precision index: %w", err)
	}
	edges := make([]graph.PrecisionEdge, 0, len(index.References))
	for _, ref := range index.References {
		src := filepath.ToSlash(filepath.Clean(strings.TrimSpace(ref.File)))
		dst := filepath.ToSlash(filepath.Clean(strings.TrimSpace(ref.TargetFile)))
		symbol := strings.TrimSpace(ref.TargetSymbol)
		if symbol == "" {
			symbol = strings.TrimSpace(ref.Symbol)
		}
		if symbol == "" && dst != "" {
			symbol = filepath.Base(dst)
		}
		if src == "" || dst == "" || symbol == "" {
			continue
		}
		edges = append(edges, graph.PrecisionEdge{
			Src:    src,
			Dst:    dst,
			Symbol: symbol,
			Weight: ref.Weight,
		})
	}
	if !explicit {
		return edges, cache.ContentHash(raw), nil
	}
	return edges, cache.ContentHash(raw), nil
}

func buildExactEdgeMap(edges []graph.PrecisionEdge) map[string]map[string]map[string]bool {
	if len(edges) == 0 {
		return nil
	}
	exact := make(map[string]map[string]map[string]bool)
	for _, edge := range edges {
		if edge.Src == "" || edge.Dst == "" || edge.Symbol == "" {
			continue
		}
		if exact[edge.Src] == nil {
			exact[edge.Src] = make(map[string]map[string]bool)
		}
		if exact[edge.Src][edge.Dst] == nil {
			exact[edge.Src][edge.Dst] = make(map[string]bool)
		}
		exact[edge.Src][edge.Dst][edge.Symbol] = true
	}
	return exact
}
