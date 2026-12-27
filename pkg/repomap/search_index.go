package repomap

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/token"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

type searchTermCount struct {
	Term  string
	Count int
}

type searchIndexEntry struct {
	Item          model.SearchItem
	LowerSymbol   string
	LowerFile     string
	CompactSymbol string
	CompactFile   string
	VectorText    string
	TermCounts    []searchTermCount
	DocLen        int
}

// searchIndex is a deterministic symbol/path search index. Exported fields are
// gob-serialized in the persistent index snapshot; vector fields are built
// lazily and reused across queries.
type searchIndex struct {
	Entries   []searchIndexEntry
	DocFreq   map[string]int
	TotalDocs int
	AvgDocLen float64

	vectorsReady bool
	vectors      [][]float64
}

// tokenizeSearchText splits identifiers and paths into lowercase search tokens
// (camelCase, snake_case, kebab-case, punctuation, and digits).
func tokenizeSearchText(text string) []string {
	tokens := make([]string, 0, 8)
	current := make([]rune, 0, 16)
	flush := func() {
		if len(current) > 0 {
			tokens = append(tokens, strings.ToLower(string(current)))
			current = current[:0]
		}
	}
	runes := []rune(text)
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(current) > 0 {
			prev := current[len(current)-1]
			if unicode.IsLower(prev) && unicode.IsUpper(r) {
				flush()
			} else if i+1 < len(runes) && unicode.IsUpper(prev) && unicode.IsUpper(r) &&
				unicode.IsLower(runes[i+1]) && len(current) > 1 {
				// Split acronym boundary: HTTPServer -> HTTP + Server.
				flush()
			}
		}
		current = append(current, r)
	}
	flush()
	return tokens
}

func compactSearchTokens(tokens []string) string {
	return strings.Join(tokens, "")
}

func termCounts(tokens []string) []searchTermCount {
	if len(tokens) == 0 {
		return nil
	}
	counts := make(map[string]int, len(tokens))
	for _, term := range tokens {
		counts[term]++
	}
	terms := make([]string, 0, len(counts))
	for term := range counts {
		terms = append(terms, term)
	}
	slices.Sort(terms)
	out := make([]searchTermCount, 0, len(terms))
	for _, term := range terms {
		out = append(out, searchTermCount{Term: term, Count: counts[term]})
	}
	return out
}

func buildSearchIndex(results []parser.FileResult) *searchIndex {
	entries := make([]searchIndexEntry, 0, len(results)*4)
	for _, result := range results {
		path := filepath.ToSlash(result.Path)
		lowerPath := strings.ToLower(path)
		pathTokens := tokenizeSearchText(path)
		pathCounts := termCounts(pathTokens)
		compactPath := compactSearchTokens(pathTokens)
		entries = append(entries, searchIndexEntry{
			Item:        model.SearchItem{Kind: model.SearchMatchFile, File: path},
			LowerFile:   lowerPath,
			CompactFile: compactPath,
			VectorText:  path,
			TermCounts:  pathCounts,
			DocLen:      len(pathTokens),
		})
		for _, tag := range result.Tags {
			if tag.Kind != model.KindDef && tag.Kind != model.KindRef {
				continue
			}
			docTokens := tokenizeSearchText(tag.Symbol)
			docTokens = append(docTokens, tokenizeSearchText(tag.Receiver)...)
			docTokens = append(docTokens, tokenizeSearchText(tag.Qualifier)...)
			symbolTokens := tokenizeSearchText(tag.Symbol)
			entries = append(entries, searchIndexEntry{
				Item: model.SearchItem{
					Kind:    model.SearchMatchSymbol,
					File:    path,
					Line:    tag.Line,
					Column:  tag.Column,
					EndLine: tag.EndLine,
					Symbol:  tag.Symbol,
					TagKind: tag.Kind,
				},
				LowerSymbol:   strings.ToLower(tag.Symbol),
				LowerFile:     lowerPath,
				CompactSymbol: compactSearchTokens(symbolTokens),
				CompactFile:   compactPath,
				VectorText:    strings.Join([]string{path, tag.Symbol, tag.Receiver, tag.Qualifier}, " "),
				TermCounts:    termCounts(docTokens),
				DocLen:        len(docTokens),
			})
		}
	}

	docFreq := make(map[string]int)
	totalLen := 0
	for _, entry := range entries {
		totalLen += entry.DocLen
		for _, tc := range entry.TermCounts {
			docFreq[tc.Term]++
		}
	}
	avgDocLen := 0.0
	if len(entries) > 0 {
		avgDocLen = float64(totalLen) / float64(len(entries))
	}
	return &searchIndex{
		Entries:   entries,
		DocFreq:   docFreq,
		TotalDocs: len(entries),
		AvgDocLen: avgDocLen,
	}
}

func (si *searchIndex) ensureVectors(includeReferences bool) {
	if si == nil || len(si.Entries) == 0 {
		return
	}
	if si.vectors == nil {
		si.vectors = make([][]float64, len(si.Entries))
	}
	for i, entry := range si.Entries {
		if si.vectors[i] != nil {
			continue
		}
		if entry.Item.TagKind == model.KindRef && !includeReferences {
			continue
		}
		si.vectors[i] = vectorizeText(entry.VectorText)
	}
	si.vectorsReady = true
}

func (si *searchIndex) lexicalScore(entry searchIndexEntry, queryTokens []string, qLower, qCompact string) float64 {
	score := si.bm25(entry, queryTokens)
	score += searchEntryBoost(entry, qLower, qCompact)
	return score
}

func (si *searchIndex) bm25(entry searchIndexEntry, queryTokens []string) float64 {
	if si.TotalDocs == 0 || len(queryTokens) == 0 || entry.DocLen == 0 || si.AvgDocLen <= 0 {
		return 0
	}
	var counts map[string]int
	score := 0.0
	for _, needle := range queryTokens {
		df := si.DocFreq[needle]
		if df == 0 {
			continue
		}
		if counts == nil {
			counts = make(map[string]int, len(entry.TermCounts))
			for _, tc := range entry.TermCounts {
				counts[tc.Term] = tc.Count
			}
		}
		tf := counts[needle]
		if tf == 0 {
			continue
		}
		idf := math.Log(1 + (float64(si.TotalDocs-df)+0.5)/(float64(df)+0.5))
		denom := float64(tf) + bm25K1*(1-bm25B+bm25B*float64(entry.DocLen)/si.AvgDocLen)
		score += idf * (float64(tf) * (bm25K1 + 1)) / denom
	}
	return score
}

func searchEntryBoost(entry searchIndexEntry, qLower, qCompact string) float64 {
	if qLower == "" {
		return 0
	}
	boost := 0.0
	if entry.Item.Kind == model.SearchMatchSymbol {
		switch {
		case entry.LowerSymbol == qLower || (qCompact != "" && entry.CompactSymbol == qCompact):
			boost += 100
		case strings.HasPrefix(entry.LowerSymbol, qLower) || (qCompact != "" && strings.HasPrefix(entry.CompactSymbol, qCompact)):
			boost += 25
		case strings.Contains(entry.LowerSymbol, qLower) || (qCompact != "" && strings.Contains(entry.CompactSymbol, qCompact)):
			boost += 8
		}
		return boost
	}
	switch {
	case entry.LowerFile == qLower || (qCompact != "" && entry.CompactFile == qCompact):
		boost += 60
	case strings.HasPrefix(entry.LowerFile, qLower) || (qCompact != "" && strings.HasPrefix(entry.CompactFile, qCompact)):
		boost += 12
	case strings.Contains(entry.LowerFile, qLower) || (qCompact != "" && strings.Contains(entry.CompactFile, qCompact)):
		boost += 4
	}
	return boost
}

func buildSearchResponseFromIndex(
	si *searchIndex,
	warnings []string,
	query string,
	tokenBudget int,
	includeReferences bool,
	tok token.Tokenizer,
) (model.SearchSymbolsResponse, error) {
	queryTokens := tokenizeSearchText(query)
	qLower := strings.ToLower(strings.TrimSpace(query))
	qCompact := compactSearchTokens(queryTokens)

	type scoredItem struct {
		item  model.SearchItem
		score float64
	}
	ranked := make([]scoredItem, 0)
	for _, entry := range si.Entries {
		if entry.Item.TagKind == model.KindRef && !includeReferences {
			continue
		}
		score := si.lexicalScore(entry, queryTokens, qLower, qCompact)
		if score <= 0 {
			continue
		}
		item := entry.Item
		item.Score = roundScore(score)
		ranked = append(ranked, scoredItem{item: item, score: score})
	}

	slices.SortStableFunc(ranked, func(a, b scoredItem) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		if a.item.Kind != b.item.Kind {
			return strings.Compare(string(a.item.Kind), string(b.item.Kind))
		}
		if a.item.File != b.item.File {
			return strings.Compare(a.item.File, b.item.File)
		}
		if a.item.Line != b.item.Line {
			if a.item.Line < b.item.Line {
				return -1
			}
			return 1
		}
		if a.item.Column != b.item.Column {
			if a.item.Column < b.item.Column {
				return -1
			}
			return 1
		}
		return strings.Compare(a.item.Symbol, b.item.Symbol)
	})

	items := make([]model.SearchItem, 0, len(ranked))
	for _, entry := range ranked {
		items = append(items, entry.item)
	}
	selected, tokenCount, truncated, err := fitItemPrefix(items, tokenBudget, tok, formatSearchItem)
	if err != nil {
		return model.SearchSymbolsResponse{}, fmt.Errorf("search: count tokens: %w", err)
	}
	return model.SearchSymbolsResponse{
		Query:      query,
		Mode:       model.SearchModeLexical,
		Items:      selected,
		Truncated:  truncated,
		TokenCount: tokenCount,
		Warnings:   warnings,
	}, nil
}

func buildVectorSearchResponseFromIndex(
	si *searchIndex,
	warnings []string,
	query string,
	tokenBudget int,
	includeReferences bool,
	tok token.Tokenizer,
) (model.SearchSymbolsResponse, error) {
	si.ensureVectors(includeReferences)
	queryVec := vectorizeText(query)

	type scoredItem struct {
		item  model.SearchItem
		score float64
	}
	ranked := make([]scoredItem, 0)
	for i, entry := range si.Entries {
		if entry.Item.TagKind == model.KindRef && !includeReferences {
			continue
		}
		score := cosineSimilarity(queryVec, si.vectors[i])
		if score <= vectorMinScore {
			continue
		}
		item := entry.Item
		item.Score = roundScore(score)
		ranked = append(ranked, scoredItem{item: item, score: score})
	}

	slices.SortStableFunc(ranked, func(a, b scoredItem) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		if a.item.Kind != b.item.Kind {
			return strings.Compare(string(a.item.Kind), string(b.item.Kind))
		}
		if a.item.File != b.item.File {
			return strings.Compare(a.item.File, b.item.File)
		}
		if a.item.Line != b.item.Line {
			if a.item.Line < b.item.Line {
				return -1
			}
			return 1
		}
		if a.item.Column != b.item.Column {
			if a.item.Column < b.item.Column {
				return -1
			}
			return 1
		}
		return strings.Compare(a.item.Symbol, b.item.Symbol)
	})

	items := make([]model.SearchItem, 0, len(ranked))
	for _, entry := range ranked {
		items = append(items, entry.item)
	}
	selected, tokenCount, truncated, err := fitItemPrefix(items, tokenBudget, tok, formatSearchItem)
	if err != nil {
		return model.SearchSymbolsResponse{}, fmt.Errorf("search: count tokens: %w", err)
	}
	return model.SearchSymbolsResponse{
		Query:      query,
		Mode:       model.SearchModeVector,
		Items:      selected,
		Truncated:  truncated,
		TokenCount: tokenCount,
		Warnings:   warnings,
	}, nil
}
