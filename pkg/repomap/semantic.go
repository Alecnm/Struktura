package repomap

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/token"
)

// SemanticSearchProvider optionally supplies external/local semantic search
// results. The server core remains model-free; callers may implement this hook
// with a local embedding service or another external index without storing
// credentials in this repository.
type SemanticSearchProvider interface {
	Search(ctx context.Context, query string, limit int) ([]model.SearchItem, error)
}

func isHybridMode(mode model.SearchMode) bool {
	return mode == model.SearchModeHybrid
}

func buildHybridSearchResponseFromIndex(
	si *searchIndex,
	semanticItems []model.SearchItem,
	warnings []string,
	query string,
	tokenBudget int,
	includeReferences bool,
	tok token.Tokenizer,
) (model.SearchSymbolsResponse, error) {
	si.ensureVectors(includeReferences)
	queryTokens := tokenizeSearchText(query)
	qLower := strings.ToLower(strings.TrimSpace(query))
	qCompact := compactSearchTokens(queryTokens)
	queryVec := vectorizeText(query)

	merged := make(map[string]model.SearchItem)
	add := func(item model.SearchItem, score float64) {
		if item.File == "" {
			return
		}
		if item.TagKind == model.KindRef && !includeReferences {
			return
		}
		if item.Kind == "" {
			if item.Symbol != "" {
				item.Kind = model.SearchMatchSymbol
			} else {
				item.Kind = model.SearchMatchFile
			}
		}
		key := fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", item.Kind, item.File, item.Symbol, item.Line, item.Column)
		if existing, ok := merged[key]; ok {
			if score > existing.Score {
				existing.Score = roundScore(score)
				merged[key] = existing
			}
			return
		}
		item.Score = roundScore(score)
		merged[key] = item
	}

	for i, entry := range si.Entries {
		if entry.Item.TagKind == model.KindRef && !includeReferences {
			continue
		}
		lexical := si.lexicalScore(entry, queryTokens, qLower, qCompact)
		vectorScore := cosineSimilarity(queryVec, si.vectors[i])
		if vectorScore < 0 {
			vectorScore = 0
		}
		if lexical <= 0 && vectorScore <= vectorMinScore {
			continue
		}
		// Fuse BM25/token boost with local deterministic vector similarity.
		add(entry.Item, lexical+4.0*vectorScore)
	}
	for _, item := range semanticItems {
		score := item.Score
		if score <= 0 {
			score = 1
		}
		// Provider scores are expected to be normalized ~[0,1].
		add(item, 50.0*score)
	}

	items := make([]model.SearchItem, 0, len(merged))
	for _, item := range merged {
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b model.SearchItem) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		if a.Kind != b.Kind {
			return strings.Compare(string(a.Kind), string(b.Kind))
		}
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		if a.Line != b.Line {
			if a.Line < b.Line {
				return -1
			}
			return 1
		}
		if a.Column != b.Column {
			if a.Column < b.Column {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Symbol, b.Symbol)
	})

	selected, tokenCount, truncated, err := fitItemPrefix(items, tokenBudget, tok, formatSearchItem)
	if err != nil {
		return model.SearchSymbolsResponse{}, err
	}
	return model.SearchSymbolsResponse{
		Query:      query,
		Mode:       model.SearchModeHybrid,
		Items:      selected,
		Truncated:  truncated,
		TokenCount: tokenCount,
		Warnings:   warnings,
	}, nil
}
