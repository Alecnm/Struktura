package repomap

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"unicode"

	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/token"
)

const (
	vectorDimensions    = 256
	vectorTrigramWeight = 0.35
	vectorMinScore      = 0.04
)

// InvalidSearchModeError signals an unsupported search mode value.
type InvalidSearchModeError struct {
	Mode model.SearchMode
}

func (e *InvalidSearchModeError) Error() string {
	return fmt.Sprintf("invalid search mode %q: expected %q or %q", e.Mode, model.SearchModeLexical, model.SearchModeVector)
}

func normalizeSearchMode(mode model.SearchMode) (model.SearchMode, error) {
	switch mode {
	case "", model.SearchModeLexical:
		return model.SearchModeLexical, nil
	case model.SearchModeVector:
		return model.SearchModeVector, nil
	case model.SearchModeHybrid:
		return model.SearchModeHybrid, nil
	default:
		return "", &InvalidSearchModeError{Mode: mode}
	}
}

func buildVectorSearchResponse(
	results []parser.FileResult,
	warnings []string,
	query string,
	tokenBudget int,
	includeReferences bool,
	tok token.Tokenizer,
) (model.SearchSymbolsResponse, error) {
	return buildVectorSearchResponseFromIndex(buildSearchIndex(results), warnings, query, tokenBudget, includeReferences, tok)
}

func roundScore(score float64) float64 {
	return math.Round(score*1e6) / 1e6
}

func vectorizeText(text string) []float64 {
	vec := make([]float64, vectorDimensions)
	for _, token := range tokenizeForVector(text) {
		addHashedFeature(vec, "t:"+token, 1.0)
		runes := []rune(token)
		if len(runes) >= 4 {
			for i := 0; i+2 < len(runes); i++ {
				addHashedFeature(vec, "g:"+string(runes[i:i+3]), vectorTrigramWeight)
			}
		}
	}
	norm := 0.0
	for _, value := range vec {
		norm += value * value
	}
	if norm == 0 {
		return vec
	}
	inv := 1.0 / math.Sqrt(norm)
	for i := range vec {
		vec[i] *= inv
	}
	return vec
}

func tokenizeForVector(text string) []string {
	tokens := make([]string, 0, 8)
	current := make([]rune, 0, 16)
	flush := func() {
		if len(current) > 0 {
			tokens = append(tokens, strings.ToLower(string(current)))
			current = current[:0]
		}
	}
	for _, r := range []rune(text) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(current) > 0 {
			prev := current[len(current)-1]
			if (unicode.IsLower(prev) || unicode.IsDigit(prev)) && unicode.IsUpper(r) {
				flush()
			}
		}
		current = append(current, r)
	}
	flush()
	return tokens
}

func addHashedFeature(vec []float64, key string, weight float64) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	sum := h.Sum32()
	idx := int(sum % vectorDimensions)
	if sum&0x80000000 != 0 {
		vec[idx] -= weight
	} else {
		vec[idx] += weight
	}
}

func cosineSimilarity(a, b []float64) float64 {
	dot := 0.0
	for i := range a {
		dot += a[i] * b[i]
	}
	return dot
}

func (idx *Index) SearchSymbolsWithMode(
	ctx context.Context,
	query string,
	tokenBudget int,
	includeReferences bool,
	mode model.SearchMode,
) (model.SearchSymbolsResponse, error) {
	return idx.searchSymbols(ctx, query, tokenBudget, includeReferences, mode)
}

func (idx *Index) searchSymbols(
	ctx context.Context,
	query string,
	tokenBudget int,
	includeReferences bool,
	mode model.SearchMode,
) (model.SearchSymbolsResponse, error) {
	normalizedMode, err := normalizeSearchMode(mode)
	if err != nil {
		return model.SearchSymbolsResponse{}, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return model.SearchSymbolsResponse{}, &InvalidSearchQueryError{Query: query}
	}
	if tokenBudget <= 0 {
		return model.SearchSymbolsResponse{}, &InvalidTokenBudgetError{TokenBudget: tokenBudget}
	}

	idx.mu.Lock()
	snapshot, warnings, err := idx.ensureSnapshotLocked(ctx, false)
	if err != nil {
		idx.mu.Unlock()
		return model.SearchSymbolsResponse{}, err
	}
	searchIdx := idx.searchCache
	if searchIdx == nil {
		searchIdx = buildSearchIndex(snapshot.results)
		idx.searchCache = searchIdx
	}
	if normalizedMode == model.SearchModeVector || normalizedMode == model.SearchModeHybrid {
		searchIdx.ensureVectors(includeReferences)
	}
	provider := idx.semanticProvider
	idx.mu.Unlock()
	if normalizedMode == model.SearchModeHybrid {
		var semanticItems []model.SearchItem
		if provider != nil {
			items, providerErr := provider.Search(ctx, query, 50)
			if providerErr != nil {
				warnings = append(append([]string{}, warnings...), "semantic provider: "+providerErr.Error())
			} else {
				semanticItems = items
			}
		}
		return buildHybridSearchResponseFromIndex(searchIdx, semanticItems, warnings, query, tokenBudget, includeReferences, idx.tok)
	}
	if normalizedMode == model.SearchModeVector {
		return buildVectorSearchResponseFromIndex(searchIdx, warnings, query, tokenBudget, includeReferences, idx.tok)
	}
	return buildSearchResponseFromIndex(searchIdx, warnings, query, tokenBudget, includeReferences, idx.tok)
}
