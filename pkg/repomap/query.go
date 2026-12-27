package repomap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/discovery"
	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/token"
)

// InvalidHopsError signals a neighborhood hop count outside the supported
// range of one to two hops.
type InvalidHopsError struct {
	Hops int
	Max  int
}

func (e *InvalidHopsError) Error() string {
	return fmt.Sprintf("neighborhood hops %d out of range: must be between 1 and %d", e.Hops, e.Max)
}

// InvalidTokenBudgetError signals a non-positive token budget.
type InvalidTokenBudgetError struct {
	TokenBudget int
}

func (e *InvalidTokenBudgetError) Error() string {
	return fmt.Sprintf("token budget %d must be positive", e.TokenBudget)
}

// TargetNotFoundError signals that a neighborhood target matches no file or
// definition in the repository.
type TargetNotFoundError struct {
	Target string
}

func (e *TargetNotFoundError) Error() string {
	return fmt.Sprintf("neighborhood target %q not found", e.Target)
}

// SymbolNotFoundError signals that a symbol has no definition tag in a file.
type SymbolNotFoundError struct {
	File   string
	Symbol string
}

func (e *SymbolNotFoundError) Error() string {
	return fmt.Sprintf("symbol %q not found in file %q", e.Symbol, e.File)
}

// Neighborhood returns Level 1 neighborhood data for target within hops.
//
// target may be a repo-relative file path or a defined symbol name. Results are
// ranked by edge weight with deterministic tie-breaking. The returned item text
// is fitted to tokenBudget, and TokenCount never exceeds the budget.
func Neighborhood(ctx context.Context, root, target string, hops, tokenBudget int) (model.NeighborhoodResponse, error) {
	return NeighborhoodWithRequest(ctx, model.NeighborhoodRequest{
		Root:        root,
		Target:      target,
		Hops:        hops,
		TokenBudget: tokenBudget,
	})
}

// NeighborhoodWithRequest is the request-struct form of Neighborhood.
func NeighborhoodWithRequest(ctx context.Context, req model.NeighborhoodRequest) (model.NeighborhoodResponse, error) {
	hops, tokenBudget, target, err := validateNeighborhoodParams(req)
	if err != nil {
		return model.NeighborhoodResponse{}, err
	}

	changedFiles, err := resolveChangedFiles(ctx, req.Root, req.GitChanged, req.ChangedFiles)
	if err != nil {
		return model.NeighborhoodResponse{}, fmt.Errorf("query: %w", err)
	}
	results, warnings, err := loadQueryResults(ctx, req.Root, req.MaxFileSize, req.IgnoreDirs)
	if err != nil {
		return model.NeighborhoodResponse{}, err
	}

	return buildNeighborhoodResponseWithHints(
		results,
		warnings,
		target,
		hops,
		tokenBudget,
		newDefaultTokenizer(),
		graph.WeightOptions{ChatFiles: req.ChatFiles, ChangedFiles: changedFiles},
		changedFiles,
	)
}

func validateNeighborhoodParams(req model.NeighborhoodRequest) (hops, tokenBudget int, target string, err error) {
	const maxHops = 2
	if req.Hops < 1 || req.Hops > maxHops {
		return 0, 0, "", &InvalidHopsError{Hops: req.Hops, Max: maxHops}
	}
	if req.TokenBudget <= 0 {
		return 0, 0, "", &InvalidTokenBudgetError{TokenBudget: req.TokenBudget}
	}

	target = strings.TrimSpace(req.Target)
	if target == "" {
		return 0, 0, "", &TargetNotFoundError{Target: target}
	}

	return req.Hops, req.TokenBudget, target, nil
}

type neighborhoodSnapshot struct {
	results        []parser.FileResult
	graph          graph.Graph
	refLines       map[string]map[string][]int
	defRanges      map[string]map[string][2]int
	precisionEdges []graph.PrecisionEdge
	exact          map[string]map[string]map[string]bool
}

func newNeighborhoodSnapshot(results []parser.FileResult) *neighborhoodSnapshot {
	refLines := make(map[string]map[string][]int)
	defRanges := make(map[string]map[string][2]int)
	for _, result := range results {
		path := filepath.ToSlash(result.Path)
		if refLines[path] == nil {
			refLines[path] = make(map[string][]int)
		}
		if defRanges[path] == nil {
			defRanges[path] = make(map[string][2]int)
		}
		for _, tag := range result.Tags {
			switch tag.Kind {
			case model.KindRef:
				refLines[path][tag.Symbol] = append(refLines[path][tag.Symbol], tag.Line)
			case model.KindDef:
				if _, exists := defRanges[path][tag.Symbol]; !exists {
					endLine := tag.EndLine
					if endLine < tag.Line {
						endLine = tag.Line
					}
					defRanges[path][tag.Symbol] = [2]int{tag.Line, endLine}
				}
			}
		}
	}

	return &neighborhoodSnapshot{
		results:   results,
		graph:     graph.BuildWithWeights(results, graph.WeightOptions{DampAmbiguity: true}),
		refLines:  refLines,
		defRanges: defRanges,
	}
}

func newNeighborhoodSnapshotWithPrecision(results []parser.FileResult, precisionEdges []graph.PrecisionEdge) *neighborhoodSnapshot {
	snapshot := newNeighborhoodSnapshot(results)
	if len(precisionEdges) == 0 {
		return snapshot
	}
	snapshot.precisionEdges = precisionEdges
	snapshot.exact = buildExactEdgeMap(precisionEdges)
	snapshot.graph = snapshot.graph.WithPrecisionEdges(precisionEdges)
	return snapshot
}

func (s *neighborhoodSnapshot) edgeConfidence(src, dst, symbol string) string {
	if s != nil && s.exact[src] != nil && s.exact[src][dst] != nil && s.exact[src][dst][symbol] {
		return "exact"
	}
	return "inferred"
}

func buildNeighborhoodResponse(
	results []parser.FileResult,
	warnings []string,
	target string,
	hops int,
	tokenBudget int,
	tok token.Tokenizer,
) (model.NeighborhoodResponse, error) {
	return buildNeighborhoodResponseFromSnapshot(newNeighborhoodSnapshot(results), warnings, target, hops, tokenBudget, tok)
}

func buildNeighborhoodResponseWithHints(
	results []parser.FileResult,
	warnings []string,
	target string,
	hops int,
	tokenBudget int,
	tok token.Tokenizer,
	weightOpts graph.WeightOptions,
	changedFiles []string,
) (model.NeighborhoodResponse, error) {
	return buildNeighborhoodResponseFromSnapshotWithHints(
		newNeighborhoodSnapshot(results),
		warnings,
		target,
		hops,
		tokenBudget,
		tok,
		weightOpts,
		changedFiles,
	)
}

func buildNeighborhoodResponseFromSnapshot(
	snapshot *neighborhoodSnapshot,
	warnings []string,
	target string,
	hops int,
	tokenBudget int,
	tok token.Tokenizer,
) (model.NeighborhoodResponse, error) {
	return buildNeighborhoodResponseFromSnapshotWithHints(
		snapshot,
		warnings,
		target,
		hops,
		tokenBudget,
		tok,
		graph.WeightOptions{},
		nil,
	)
}

func buildNeighborhoodResponseFromSnapshotWithHints(
	snapshot *neighborhoodSnapshot,
	warnings []string,
	target string,
	hops int,
	tokenBudget int,
	tok token.Tokenizer,
	weightOpts graph.WeightOptions,
	changedFiles []string,
) (model.NeighborhoodResponse, error) {
	results := snapshot.results
	refLines := snapshot.refLines
	defRanges := snapshot.defRanges
	targetFiles, targetSymbol, isFileTarget, err := resolveNeighborhoodTarget(results, target)
	if err != nil {
		return model.NeighborhoodResponse{}, err
	}

	g := snapshot.graph
	if len(weightOpts.ChatFiles) > 0 || len(weightOpts.ChangedFiles) > 0 || len(weightOpts.MentionedIdents) > 0 {
		weightOpts.DampAmbiguity = true
		g = graph.BuildWithWeights(snapshot.results, weightOpts).WithPrecisionEdges(snapshot.precisionEdges)
	}
	itemsByKey := make(map[string]model.NeighborhoodItem)
	addItem := func(direction model.NeighborDirection, file string, line int, symbol string, weight float64, distance int, confidence string) {
		if line < 1 {
			line = 1
		}
		key := fmt.Sprintf("%s\x00%s\x00%d\x00%s", direction, file, line, symbol)
		if existing, ok := itemsByKey[key]; ok {
			if distance < existing.Hops {
				existing.Hops = distance
			}
			if weight > existing.Weight {
				existing.Weight = weight
			}
			if confidence == "exact" {
				existing.Confidence = "exact"
			}
			itemsByKey[key] = existing
			return
		}
		itemsByKey[key] = model.NeighborhoodItem{
			Direction:  direction,
			File:       file,
			Line:       line,
			Symbol:     symbol,
			Weight:     weight,
			Hops:       distance,
			Confidence: confidence,
		}
	}

	visited := make(map[string]bool, len(targetFiles))
	frontier := make([]string, 0, len(targetFiles))
	for _, file := range targetFiles {
		visited[file] = true
		frontier = append(frontier, file)
	}
	slices.Sort(frontier)
	targetFileSet := make(map[string]struct{}, len(targetFiles))
	for _, file := range targetFiles {
		targetFileSet[file] = struct{}{}
	}

	for depth := 1; depth <= hops && len(frontier) > 0; depth++ {
		nextSet := make(map[string]struct{})
		for _, node := range frontier {
			for _, edge := range g.IncomingEdges(node) {
				for symbol, weight := range edge.Symbols {
					if depth == 1 && !isFileTarget && symbol != targetSymbol {
						continue
					}
					line := firstRefLine(refLines, edge.Src, symbol)
					addItem(model.NeighborCaller, edge.Src, line, symbol, weight, depth, snapshot.edgeConfidence(edge.Src, node, symbol))
				}
				if !visited[edge.Src] {
					nextSet[edge.Src] = struct{}{}
				}
			}

			_, onTarget := targetFileSet[node]
			for _, edge := range g.Edges(node) {
				for symbol, weight := range edge.Symbols {
					line := firstRefLine(refLines, node, symbol)
					if depth == 1 && !isFileTarget && onTarget {
						defRange, ok := defRanges[node][targetSymbol]
						if !ok {
							continue
						}
						bodyLine, found := refLineInRange(refLines, node, symbol, defRange[0], defRange[1])
						if !found {
							continue
						}
						line = bodyLine
					}
					direction := model.NeighborDependency
					if !isFileTarget {
						direction = model.NeighborCallee
					}
					addItem(direction, edge.Dst, line, symbol, weight, depth, snapshot.edgeConfidence(node, edge.Dst, symbol))
				}
				if !visited[edge.Dst] {
					nextSet[edge.Dst] = struct{}{}
				}
			}
		}

		nextFrontier := make([]string, 0, len(nextSet))
		for file := range nextSet {
			if visited[file] {
				continue
			}
			visited[file] = true
			nextFrontier = append(nextFrontier, file)
		}
		slices.Sort(nextFrontier)
		frontier = nextFrontier
	}

	items := make([]model.NeighborhoodItem, 0, len(itemsByKey))
	for _, item := range itemsByKey {
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b model.NeighborhoodItem) int {
		if a.Weight > b.Weight {
			return -1
		}
		if a.Weight < b.Weight {
			return 1
		}
		if a.Hops != b.Hops {
			if a.Hops < b.Hops {
				return -1
			}
			return 1
		}
		if a.Direction != b.Direction {
			return strings.Compare(string(a.Direction), string(b.Direction))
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
		return strings.Compare(a.Symbol, b.Symbol)
	})

	selected, tokenCount, truncated, err := fitNeighborhoodItems(items, tokenBudget, tok)
	if err != nil {
		return model.NeighborhoodResponse{}, fmt.Errorf("query: count neighborhood tokens: %w", err)
	}

	return model.NeighborhoodResponse{
		Target:       target,
		TargetFiles:  targetFiles,
		Items:        selected,
		Truncated:    truncated,
		TokenCount:   tokenCount,
		Warnings:     warnings,
		ChangedFiles: changedFiles,
	}, nil
}

// SymbolBody returns the exact source range for symbol's definition in file.
//
// The range is capped at maxLines (when positive), and Truncated reports
// whether that cap shortened the definition. Reads apply repository-root
// containment and the default per-file size cap.
func SymbolBody(ctx context.Context, root, file, symbol string, maxLines int) (model.SymbolBodyResponse, error) {
	return SymbolBodyWithRequest(ctx, model.SymbolBodyRequest{
		Root:     root,
		File:     file,
		Symbol:   symbol,
		MaxLines: maxLines,
	})
}

// SymbolBodyWithRequest is the request-struct form of SymbolBody.
func SymbolBodyWithRequest(ctx context.Context, req model.SymbolBodyRequest) (model.SymbolBodyResponse, error) {
	canonicalRoot, err := containment.CanonicalRoot(req.Root)
	if err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: canonicalize root: %w", err)
	}
	rootInfo, err := os.Stat(canonicalRoot)
	if err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: stat root %q: %w", canonicalRoot, err)
	}
	if !rootInfo.IsDir() {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: root %q is not a directory", canonicalRoot)
	}

	file, symbol, err := normalizeSymbolBodyTarget(req.File, req.Symbol)
	if err != nil {
		return model.SymbolBodyResponse{}, err
	}

	absPath := file
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(canonicalRoot, filepath.FromSlash(file))
	}
	raw, err := containment.ReadFile(canonicalRoot, absPath, containment.EffectiveMaxReadSize(req.MaxFileSize))
	if err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: read %q: %w", file, err)
	}

	resolver := languages.NewResolver(languages.Options{})
	engine := parser.NewEngine(resolver)
	defer engine.Close()
	result, err := engine.ParseFile(ctx, file, raw)
	if err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: parse %q: %w", file, err)
	}

	return symbolBodyFromTags(file, symbol, raw, result.Tags, req.MaxLines, newDefaultTokenizer())
}

func normalizeSymbolBodyTarget(rawFile, rawSymbol string) (file, symbol string, err error) {
	file = filepath.ToSlash(filepath.Clean(strings.TrimSpace(rawFile)))
	symbol = strings.TrimSpace(rawSymbol)
	if file == "" || file == "." {
		return file, symbol, &SymbolNotFoundError{File: file, Symbol: symbol}
	}
	if symbol == "" {
		return file, symbol, &SymbolNotFoundError{File: file, Symbol: symbol}
	}
	return file, symbol, nil
}

func symbolBodyFromTags(
	file string,
	symbol string,
	raw []byte,
	tags []model.Tag,
	maxLines int,
	tok token.Tokenizer,
) (model.SymbolBodyResponse, error) {
	def, ok := firstDefinition(tags, symbol)
	if !ok {
		return model.SymbolBodyResponse{}, &SymbolNotFoundError{File: file, Symbol: symbol}
	}

	lines := strings.Split(string(raw), "\n")
	startLine := def.Line
	endLine := def.EndLine
	if endLine < startLine {
		endLine = startLine
	}
	if startLine < 1 {
		startLine = 1
	}
	if endLine > len(lines) {
		endLine = len(lines)
	}
	if startLine > len(lines) || startLine > endLine {
		return model.SymbolBodyResponse{}, &SymbolNotFoundError{File: file, Symbol: symbol}
	}

	truncated := false
	if maxLines > 0 && endLine-startLine+1 > maxLines {
		endLine = startLine + maxLines - 1
		truncated = true
	}

	bodyLines := make([]string, endLine-startLine+1)
	copy(bodyLines, lines[startLine-1:endLine])
	if tok == nil {
		tok = newDefaultTokenizer()
	}
	tokenCount, err := tok.CountTokens(strings.Join(bodyLines, "\n"))
	if err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: count symbol body tokens: %w", err)
	}

	return model.SymbolBodyResponse{
		File:       file,
		Symbol:     symbol,
		StartLine:  startLine,
		EndLine:    endLine,
		Lines:      bodyLines,
		Truncated:  truncated,
		TokenCount: tokenCount,
	}, nil
}

func loadQueryResults(ctx context.Context, root string, maxFileSize int64, ignoreDirs []string) ([]parser.FileResult, []string, error) {
	discoverResult, err := discovery.DiscoverWithOptions(root, discovery.Options{IgnoreDirs: ignoreDirs})
	if err != nil {
		return nil, nil, fmt.Errorf("query: discover: %w", err)
	}
	canonicalRoot, err := containment.CanonicalRoot(discoverResult.Root)
	if err != nil {
		return nil, nil, fmt.Errorf("query: canonicalize root: %w", err)
	}

	resolver := languages.NewResolver(languages.Options{})
	engine := parser.NewEngine(resolver)
	defer engine.Close()
	warnings := newWarningCollector(false)
	for _, failure := range discoverResult.Failures {
		warnings.add(fmt.Sprintf("discover %q: %v", failure.Path, failure.Err))
	}

	results := make([]parser.FileResult, 0, len(discoverResult.Files))
	for _, file := range discoverResult.Files {
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("query: %w", err)
		}

		realPath, err := containment.ResolveWithin(canonicalRoot, file.AbsolutePath)
		if err != nil {
			warnings.add(fmt.Sprintf("skip %q: %v", file.RelativePath, err))
			continue
		}
		info, err := os.Stat(realPath)
		if err != nil {
			warnings.add(fmt.Sprintf("stat %q: %v", file.RelativePath, err))
			continue
		}
		if err := containment.CheckSize(file.RelativePath, info.Size(), maxFileSize); err != nil {
			warnings.add(err.Error())
			continue
		}
		raw, err := containment.ReadFile(canonicalRoot, file.AbsolutePath, maxFileSize)
		if err != nil {
			warnings.add(fmt.Sprintf("read %q: %v", file.RelativePath, err))
			continue
		}
		result, err := engine.ParseFile(ctx, file.RelativePath, raw)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, nil, fmt.Errorf("query: context cancelled: %w", err)
			}
			if parser.IsPerFileNonFatal(err) {
				warnings.addError(file.RelativePath, err)
				continue
			}
			return nil, nil, fmt.Errorf("query: parse %q: %w", file.RelativePath, err)
		}
		results = append(results, result)
	}

	return results, warnings.list(), nil
}

func resolveNeighborhoodTarget(results []parser.FileResult, target string) (targetFiles []string, targetSymbol string, isFileTarget bool, err error) {
	normalizedTarget := filepath.ToSlash(filepath.Clean(target))
	for _, result := range results {
		if filepath.ToSlash(result.Path) == normalizedTarget {
			return []string{result.Path}, normalizedTarget, true, nil
		}
	}

	if qualifiedFile, qualifiedSymbol, ok := splitQualifiedTarget(target); ok {
		normalizedFile := filepath.ToSlash(filepath.Clean(qualifiedFile))
		for _, result := range results {
			if filepath.ToSlash(result.Path) != normalizedFile {
				continue
			}
			for _, tag := range result.Tags {
				if tag.Kind == model.KindDef && tag.Symbol == qualifiedSymbol {
					return []string{result.Path}, qualifiedSymbol, false, nil
				}
			}
			return nil, "", false, &TargetNotFoundError{Target: target}
		}
	}

	seen := make(map[string]struct{})
	for _, result := range results {
		for _, tag := range result.Tags {
			if tag.Kind != model.KindDef || tag.Symbol != normalizedTarget {
				continue
			}
			if _, ok := seen[result.Path]; !ok {
				seen[result.Path] = struct{}{}
				targetFiles = append(targetFiles, result.Path)
			}
		}
	}
	if len(targetFiles) == 0 {
		return nil, "", false, &TargetNotFoundError{Target: target}
	}
	slices.Sort(targetFiles)
	return targetFiles, normalizedTarget, false, nil
}

func splitQualifiedTarget(target string) (file, symbol string, ok bool) {
	idx := strings.LastIndex(target, ":")
	if idx <= 0 || idx == len(target)-1 {
		return "", "", false
	}
	file = strings.TrimSpace(target[:idx])
	symbol = strings.TrimSpace(target[idx+1:])
	if file == "" || symbol == "" {
		return "", "", false
	}
	return file, symbol, true
}

func firstRefLine(refLines map[string]map[string][]int, path, symbol string) int {
	bySymbol := refLines[filepath.ToSlash(path)]
	lines := bySymbol[symbol]
	if len(lines) == 0 {
		return 1
	}
	return lines[0]
}

func refLineInRange(refLines map[string]map[string][]int, path, symbol string, start, end int) (int, bool) {
	bySymbol := refLines[filepath.ToSlash(path)]
	for _, line := range bySymbol[symbol] {
		if line >= start && line <= end {
			return line, true
		}
	}
	return 0, false
}

func firstDefinition(tags []model.Tag, symbol string) (model.Tag, bool) {
	for _, tag := range tags {
		if tag.Kind == model.KindDef && tag.Symbol == symbol {
			return tag, true
		}
	}
	return model.Tag{}, false
}

func fitNeighborhoodItems(items []model.NeighborhoodItem, tokenBudget int, tok token.Tokenizer) ([]model.NeighborhoodItem, int, bool, error) {
	if len(items) == 0 {
		return []model.NeighborhoodItem{}, 0, false, nil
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
			lines[i] = formatNeighborhoodItem(items[i])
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

func formatNeighborhoodItem(item model.NeighborhoodItem) string {
	line := fmt.Sprintf("%s\t%s:%d\t%s\tweight=%.4f\thops=%d",
		item.Direction, item.File, item.Line, item.Symbol, item.Weight, item.Hops)
	if item.Confidence == "exact" {
		line += "\tconfidence=exact"
	}
	return line
}
