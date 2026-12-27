package repomap

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/cache"
	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/token"
)

// InvalidSearchQueryError signals that a search query is empty after trimming.
type InvalidSearchQueryError struct {
	Query string
}

func (e *InvalidSearchQueryError) Error() string {
	return fmt.Sprintf("search query %q is required", e.Query)
}

// InvalidOutlineFileError signals that a file outline request has no file path.
type InvalidOutlineFileError struct {
	File string
}

func (e *InvalidOutlineFileError) Error() string {
	return fmt.Sprintf("outline file %q is required", e.File)
}

// SearchSymbols runs a lexical symbol and file search.
func SearchSymbols(ctx context.Context, root, query string, tokenBudget int) (model.SearchSymbolsResponse, error) {
	return SearchSymbolsWithRequest(ctx, model.SearchSymbolsRequest{
		Root:        root,
		Query:       query,
		TokenBudget: tokenBudget,
	})
}

// SearchSymbolsWithRequest is the request-struct form of SearchSymbols.
func SearchSymbolsWithRequest(ctx context.Context, req model.SearchSymbolsRequest) (model.SearchSymbolsResponse, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return model.SearchSymbolsResponse{}, &InvalidSearchQueryError{Query: req.Query}
	}
	if req.TokenBudget <= 0 {
		return model.SearchSymbolsResponse{}, &InvalidTokenBudgetError{TokenBudget: req.TokenBudget}
	}
	mode, err := normalizeSearchMode(req.Mode)
	if err != nil {
		return model.SearchSymbolsResponse{}, err
	}

	results, warnings, err := loadQueryResults(ctx, req.Root, req.MaxFileSize, req.IgnoreDirs)
	if err != nil {
		return model.SearchSymbolsResponse{}, err
	}
	index := buildSearchIndex(results)
	if mode == model.SearchModeHybrid {
		return buildHybridSearchResponseFromIndex(index, nil, warnings, query, req.TokenBudget, req.IncludeReferences, newDefaultTokenizer())
	}
	if mode == model.SearchModeVector {
		return buildVectorSearchResponseFromIndex(index, warnings, query, req.TokenBudget, req.IncludeReferences, newDefaultTokenizer())
	}
	return buildSearchResponseFromIndex(index, warnings, query, req.TokenBudget, req.IncludeReferences, newDefaultTokenizer())
}

type rankedSearchItem struct {
	item  model.SearchItem
	score int
}

func buildSearchResponse(
	results []parser.FileResult,
	warnings []string,
	query string,
	tokenBudget int,
	includeReferences bool,
	tok token.Tokenizer,
) (model.SearchSymbolsResponse, error) {
	return buildSearchResponseFromIndex(buildSearchIndex(results), warnings, query, tokenBudget, includeReferences, tok)
}

func formatSearchItem(item model.SearchItem) string {
	if item.Kind == model.SearchMatchFile {
		return fmt.Sprintf("file\t%s", item.File)
	}
	return fmt.Sprintf("symbol\t%s:%d\t%s\t%s", item.File, item.Line, item.Symbol, item.TagKind)
}

// FileOutline returns the definition outline for one file.
func FileOutline(ctx context.Context, root, file string, tokenBudget int) (model.FileOutlineResponse, error) {
	return FileOutlineWithRequest(ctx, model.FileOutlineRequest{
		Root:        root,
		File:        file,
		TokenBudget: tokenBudget,
	})
}

// FileOutlineWithRequest is the request-struct form of FileOutline.
func FileOutlineWithRequest(ctx context.Context, req model.FileOutlineRequest) (model.FileOutlineResponse, error) {
	file, err := normalizeOutlineFile(req.File)
	if err != nil {
		return model.FileOutlineResponse{}, err
	}
	if req.TokenBudget <= 0 {
		return model.FileOutlineResponse{}, &InvalidTokenBudgetError{TokenBudget: req.TokenBudget}
	}
	if err := ctx.Err(); err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: %w", err)
	}

	canonicalRoot, err := containment.CanonicalRoot(req.Root)
	if err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: canonicalize root: %w", err)
	}
	rootInfo, err := os.Stat(canonicalRoot)
	if err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: stat root %q: %w", canonicalRoot, err)
	}
	if !rootInfo.IsDir() {
		return model.FileOutlineResponse{}, fmt.Errorf("query: root %q is not a directory", canonicalRoot)
	}

	absPath := file
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(canonicalRoot, filepath.FromSlash(file))
	}
	raw, err := containment.ReadFile(canonicalRoot, absPath, containment.EffectiveMaxReadSize(req.MaxFileSize))
	if err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: read %q: %w", file, err)
	}

	resolver := languages.NewResolver(languages.Options{})
	engine := parser.NewEngine(resolver)
	defer engine.Close()
	result, err := engine.ParseFile(ctx, file, raw)
	if err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: parse %q: %w", file, err)
	}
	return buildFileOutlineResponse(file, result.Tags, req.TokenBudget, newDefaultTokenizer())
}

func normalizeOutlineFile(rawFile string) (string, error) {
	file := filepath.ToSlash(filepath.Clean(strings.TrimSpace(rawFile)))
	if file == "" || file == "." {
		return file, &InvalidOutlineFileError{File: rawFile}
	}
	return file, nil
}

func buildFileOutlineResponse(
	file string,
	tags []model.Tag,
	tokenBudget int,
	tok token.Tokenizer,
) (model.FileOutlineResponse, error) {
	items := make([]model.OutlineItem, 0)
	for _, tag := range tags {
		if tag.Kind != model.KindDef {
			continue
		}
		endLine := tag.EndLine
		if endLine < tag.Line {
			endLine = tag.Line
		}
		items = append(items, model.OutlineItem{
			Kind:      tag.Kind,
			Symbol:    tag.Symbol,
			Line:      tag.Line,
			Column:    tag.Column,
			EndLine:   endLine,
			Receiver:  tag.Receiver,
			Interface: tag.Interface,
		})
	}
	slices.SortStableFunc(items, func(a, b model.OutlineItem) int {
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
		if a.Symbol != b.Symbol {
			return strings.Compare(a.Symbol, b.Symbol)
		}
		return strings.Compare(a.Receiver, b.Receiver)
	})

	selected, tokenCount, truncated, err := fitItemPrefix(items, tokenBudget, tok, formatOutlineItem)
	if err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("outline: count tokens: %w", err)
	}
	return model.FileOutlineResponse{
		File:       file,
		Items:      selected,
		Truncated:  truncated,
		TokenCount: tokenCount,
	}, nil
}

func formatOutlineItem(item model.OutlineItem) string {
	line := fmt.Sprintf("%s\t%d-%d\t%s", item.Kind, item.Line, item.EndLine, item.Symbol)
	if item.Receiver != "" {
		line += "\treceiver=" + item.Receiver
	}
	if item.Interface {
		line += "\tinterface=true"
	}
	return line
}

func fitItemPrefix[T any](
	items []T,
	tokenBudget int,
	tok token.Tokenizer,
	format func(T) string,
) ([]T, int, bool, error) {
	if len(items) == 0 {
		return []T{}, 0, false, nil
	}
	if tok == nil {
		tok = newDefaultTokenizer()
	}
	render := func(n int) (int, error) {
		if n == 0 {
			return 0, nil
		}
		lines := make([]string, n)
		for i := range n {
			lines[i] = format(items[i])
		}
		return tok.CountTokens(strings.Join(lines, "\n"))
	}

	fullCount, err := render(len(items))
	if err != nil {
		return nil, 0, false, err
	}
	if fullCount <= tokenBudget {
		return slices.Clone(items), fullCount, false, nil
	}

	lo, hi := 0, len(items)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		count, err := render(mid)
		if err != nil {
			return nil, 0, false, err
		}
		if count <= tokenBudget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	count, err := render(lo)
	if err != nil {
		return nil, 0, false, err
	}
	return slices.Clone(items[:lo]), count, true, nil
}

// SearchSymbols returns lexical symbol/file search results using the index's
// cached tags and refresh TTL/persistent snapshot semantics.
func (idx *Index) SearchSymbols(
	ctx context.Context,
	query string,
	tokenBudget int,
	includeReferences bool,
) (model.SearchSymbolsResponse, error) {
	return idx.SearchSymbolsWithMode(ctx, query, tokenBudget, includeReferences, model.SearchModeLexical)
}

// FileOutline returns the cached or on-demand definition outline for file.
func (idx *Index) FileOutline(ctx context.Context, file string, tokenBudget int) (model.FileOutlineResponse, error) {
	normalizedFile, err := normalizeOutlineFile(file)
	if err != nil {
		return model.FileOutlineResponse{}, err
	}
	if tokenBudget <= 0 {
		return model.FileOutlineResponse{}, &InvalidTokenBudgetError{TokenBudget: tokenBudget}
	}
	if err := ctx.Err(); err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: %w", err)
	}

	absPath := normalizedFile
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(idx.root, filepath.FromSlash(normalizedFile))
	}
	raw, err := containment.ReadFile(idx.root, absPath, idx.maxFileSize)
	if err != nil {
		return model.FileOutlineResponse{}, fmt.Errorf("query: read %q: %w", normalizedFile, err)
	}

	hash := cache.ContentHash(raw)
	cacheKey := idx.cacheKey(normalizedFile)

	idx.mu.Lock()
	idx.loadPersistentSnapshotLocked()
	cached := idx.files[cacheKey]
	if cached == nil || cached.contentHash != hash {
		if idx.onParse != nil {
			idx.onParse(normalizedFile)
		}
		result, parseErr := idx.engine.ParseFile(ctx, normalizedFile, raw)
		if parseErr != nil {
			idx.mu.Unlock()
			return model.FileOutlineResponse{}, fmt.Errorf("query: parse %q: %w", normalizedFile, parseErr)
		}
		if cached == nil {
			cached = &indexedFile{}
		}
		result.Path = cacheKey
		result.Report.Path = cacheKey
		cached.result = result
		cached.contentHash = hash
		idx.files[cacheKey] = cached
		idx.snapshot = nil
		idx.searchCache = nil
	}
	tags := cached.result.Tags
	idx.mu.Unlock()

	return buildFileOutlineResponse(normalizedFile, tags, tokenBudget, idx.tok)
}
