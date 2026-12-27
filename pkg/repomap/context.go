package repomap

import (
	"context"
	"errors"
	"fmt"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

// InvalidDetailLevelError signals an unsupported context detail level.
type InvalidDetailLevelError struct {
	DetailLevel string
}

func (e *InvalidDetailLevelError) Error() string {
	return fmt.Sprintf("invalid detail_level %q: expected signature, outline, or body", e.DetailLevel)
}

type contextCandidate struct {
	item     model.ContextItem
	priority float64
}

type contextAnchor struct {
	file    string
	symbol  string
	line    int
	endLine int
	score   float64
}

// BuildContext assembles a deterministic, token-budgeted cross-file context
// package around explicit targets and/or a query. Detail levels are signature,
// outline (default), and body.
func (idx *Index) BuildContext(ctx context.Context, req model.BuildContextRequest) (model.BuildContextResponse, error) {
	if req.TokenBudget <= 0 {
		return model.BuildContextResponse{}, &InvalidTokenBudgetError{TokenBudget: req.TokenBudget}
	}
	query := strings.TrimSpace(req.Query)
	targets := make([]string, 0, len(req.Targets))
	for _, target := range req.Targets {
		if value := strings.TrimSpace(target); value != "" {
			targets = append(targets, value)
		}
	}
	if query == "" && len(targets) == 0 {
		return model.BuildContextResponse{}, errors.New("query or targets is required")
	}
	detail := strings.ToLower(strings.TrimSpace(req.DetailLevel))
	if detail == "" {
		detail = "outline"
	}
	switch detail {
	case "signature", "outline", "body":
	default:
		return model.BuildContextResponse{}, &InvalidDetailLevelError{DetailLevel: req.DetailLevel}
	}

	changedFiles, err := resolveChangedFiles(ctx, idx.root, req.GitChanged, req.ChangedFiles)
	if err != nil {
		return model.BuildContextResponse{}, fmt.Errorf("query: %w", err)
	}

	idx.mu.Lock()
	snapshot, warnings, err := idx.ensureSnapshotLocked(ctx, false)
	idx.mu.Unlock()
	if err != nil {
		return model.BuildContextResponse{}, err
	}
	warnings = slices.Clone(warnings)
	resultByFile := make(map[string]parser.FileResult, len(snapshot.results))
	for _, result := range snapshot.results {
		resultByFile[filepath.ToSlash(result.Path)] = result
	}

	anchors := make([]contextAnchor, 0, 8)
	seenAnchors := make(map[string]struct{})
	addAnchor := func(file, symbol string, score float64) {
		file = filepath.ToSlash(filepath.Clean(strings.TrimSpace(file)))
		if file == "" || file == "." {
			return
		}
		result, ok := resultByFile[file]
		if !ok {
			return
		}
		line, endLine := 1, 1
		if symbol != "" {
			tag, found := firstDefinition(result.Tags, symbol)
			if !found {
				symbol = ""
			} else {
				line = tag.Line
				endLine = tag.EndLine
				if endLine < line {
					endLine = line
				}
			}
		}
		key := file + "\x00" + symbol
		if _, exists := seenAnchors[key]; exists {
			return
		}
		if len(symbol) > 0 {
			// Prefer the first symbol match when the same file appears again.
		} else {
			for existing := range seenAnchors {
				if strings.HasPrefix(existing, file+"\x00") {
					return
				}
			}
		}
		seenAnchors[key] = struct{}{}
		anchors = append(anchors, contextAnchor{file: file, symbol: symbol, line: line, endLine: endLine, score: score})
	}

	for _, target := range targets {
		targetFiles, targetSymbol, isFileTarget, resolveErr := resolveNeighborhoodTarget(snapshot.results, target)
		if resolveErr != nil {
			return model.BuildContextResponse{}, resolveErr
		}
		for _, file := range targetFiles {
			symbol := targetSymbol
			if isFileTarget {
				symbol = ""
			}
			addAnchor(file, symbol, 1000)
		}
	}

	if query != "" {
		searchIndex := buildSearchIndex(snapshot.results)
		searchBudget := req.TokenBudget * 4
		if searchBudget < 2000 {
			searchBudget = 2000
		}
		searchResp, searchErr := buildSearchResponseFromIndex(searchIndex, warnings, query, searchBudget, false, idx.tok)
		if searchErr != nil {
			return model.BuildContextResponse{}, searchErr
		}
		added := 0
		anchorsPerFile := make(map[string]int)
		addedSymbols := make(map[string]struct{})
		for _, item := range searchResp.Items {
			if added >= 10 {
				break
			}
			if anchorsPerFile[item.File] >= 2 {
				continue
			}
			if item.Kind == model.SearchMatchSymbol && item.Symbol != "" && item.TagKind == model.KindDef {
				if _, seen := addedSymbols[item.Symbol]; seen {
					continue
				}
				addAnchor(item.File, item.Symbol, item.Score)
				addedSymbols[item.Symbol] = struct{}{}
				anchorsPerFile[item.File]++
				added++
				continue
			}
			if item.Kind == model.SearchMatchFile {
				if anchorsPerFile[item.File] > 0 {
					continue
				}
				addAnchor(item.File, "", item.Score)
				anchorsPerFile[item.File]++
				added++
			}
		}
	}

	boostFiles := make(map[string]struct{}, len(req.ChatFiles)+len(changedFiles))
	for _, file := range req.ChatFiles {
		boostFiles[filepath.ToSlash(filepath.Clean(file))] = struct{}{}
	}
	for _, file := range changedFiles {
		boostFiles[filepath.ToSlash(filepath.Clean(file))] = struct{}{}
	}
	for file := range boostFiles {
		addAnchor(file, "", 50)
	}

	slices.SortStableFunc(anchors, func(a, b contextAnchor) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		if a.file != b.file {
			return strings.Compare(a.file, b.file)
		}
		return strings.Compare(a.symbol, b.symbol)
	})
	if len(anchors) > 10 {
		anchors = anchors[:10]
	}

	lineCache := make(map[string][]string, 4)
	readLines := func(rel string) ([]string, error) {
		if lines, ok := lineCache[rel]; ok {
			return lines, nil
		}
		absPath := filepath.Join(idx.root, filepath.FromSlash(rel))
		raw, readErr := containment.ReadFile(idx.root, absPath, idx.maxFileSize)
		if readErr != nil {
			return nil, readErr
		}
		lines := strings.Split(string(raw), "\n")
		lineCache[rel] = lines
		return lines, nil
	}
	appendWarning := func(warning string) {
		if warning == "" {
			return
		}
		for _, existing := range warnings {
			if existing == warning {
				return
			}
		}
		warnings = append(warnings, warning)
	}

	candidates := make([]contextCandidate, 0, len(anchors)*4)
	anchorSymbols := make(map[string]struct{})
	anchorPaths := make(map[string]struct{})
	outlinedFiles := make(map[string]struct{})
	seenCandidates := make(map[string]struct{})
	addCandidate := func(candidate contextCandidate) {
		key := fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", candidate.item.Kind, candidate.item.File, candidate.item.Symbol, candidate.item.Line, candidate.item.EndLine)
		if _, exists := seenCandidates[key]; exists {
			return
		}
		seenCandidates[key] = struct{}{}
		candidates = append(candidates, candidate)
	}
	for _, anchor := range anchors {
		anchorPaths[anchor.file] = struct{}{}
		if anchor.symbol != "" {
			anchorSymbols[anchor.symbol] = struct{}{}
		}
		result := resultByFile[anchor.file]

		if anchor.symbol != "" {
			lines, readErr := readLines(anchor.file)
			if readErr != nil {
				appendWarning(fmt.Sprintf("read %q: %v", anchor.file, readErr))
			} else if len(lines) > 0 {
				start := clampLine(anchor.line, len(lines))
				end := clampLine(anchor.endLine, len(lines))
				if end < start {
					end = start
				}
				bodyLines := lines[start-1 : end]
				text := strings.Join(bodyLines, "\n")
				switch detail {
				case "signature":
					text = signatureFromLines(bodyLines)
				case "outline":
					text = signatureFromLines(bodyLines)
				case "body":
					text = strings.Join(bodyLines, "\n")
				}
				itemDetail := detail
				addCandidate(contextCandidate{
					priority: anchor.score + 100,
					item: model.ContextItem{
						Kind: "symbol", File: anchor.file, Symbol: anchor.symbol,
						Line: start, EndLine: end, Detail: itemDetail, Text: text, Score: roundScore(anchor.score),
					},
				})
			}
		}

		if detail != "signature" && len(result.Tags) > 0 {
			if _, already := outlinedFiles[anchor.file]; already {
				continue
			}
			outlinedFiles[anchor.file] = struct{}{}
			outlineLines := make([]string, 0, 16)
			for _, tag := range result.Tags {
				if tag.Kind != model.KindDef {
					continue
				}
				lineEnd := tag.EndLine
				if lineEnd < tag.Line {
					lineEnd = tag.Line
				}
				label := fmt.Sprintf("%s\t%d-%d", tag.Symbol, tag.Line, lineEnd)
				if tag.Receiver != "" {
					label += " receiver=" + tag.Receiver
				}
				outlineLines = append(outlineLines, label)
			}
			if len(outlineLines) > 0 {
				addCandidate(contextCandidate{
					priority: anchor.score + 50,
					item: model.ContextItem{
						Kind: "file_outline", File: anchor.file, Detail: "outline",
						Text: strings.Join(outlineLines, "\n"), Score: roundScore(anchor.score),
					},
				})
			}
		}
	}

	weightOpts := graph.WeightOptions{ChatFiles: req.ChatFiles, ChangedFiles: changedFiles}
	for i, anchor := range anchors {
		if i >= 2 {
			break
		}
		target := anchor.file
		if anchor.symbol != "" {
			target = anchor.symbol
		}
		neighborhood, nbErr := buildNeighborhoodResponseFromSnapshotWithHints(
			snapshot, warnings, target, 1, 2000, idx.tok, weightOpts, changedFiles,
		)
		if nbErr != nil {
			continue
		}
		nbLines := make([]string, 0, len(neighborhood.Items))
		for _, item := range neighborhood.Items {
			line := fmt.Sprintf("%s\t%s:%d\t%s\t%.2f", item.Direction, item.File, item.Line, item.Symbol, item.Weight)
			if item.Confidence != "" {
				line += "\t" + item.Confidence
			}
			nbLines = append(nbLines, line)
		}
		if len(nbLines) > 0 {
			if len(nbLines) > 25 {
				nbLines = nbLines[:25]
			}
			addCandidate(contextCandidate{
				priority: anchor.score + 20,
				item: model.ContextItem{
					Kind: "neighborhood", File: anchor.file, Symbol: anchor.symbol,
					Detail: "neighborhood", Text: strings.Join(nbLines, "\n"), Score: roundScore(anchor.score),
				},
			})
		}
		addedNeighbors := 0
		for _, nbItem := range neighborhood.Items {
			if addedNeighbors >= 5 {
				break
			}
			if nbItem.File == anchor.file || nbItem.Symbol == "" {
				continue
			}
			nbResult, ok := resultByFile[filepath.ToSlash(nbItem.File)]
			if !ok {
				continue
			}
			var defTag model.Tag
			foundDef := false
			for _, tag := range nbResult.Tags {
				if tag.Kind == model.KindDef && tag.Symbol == nbItem.Symbol {
					defTag = tag
					foundDef = true
					break
				}
			}
			if !foundDef {
				continue
			}
			lines, readErr := readLines(filepath.ToSlash(nbItem.File))
			if readErr != nil {
				continue
			}
			start := clampLine(defTag.Line, len(lines))
			end := clampLine(defTag.EndLine, len(lines))
			if end < start {
				end = start
			}
			bodyLines := lines[start-1 : end]
			text := signatureFromLines(bodyLines)
			if detail == "body" {
				text = strings.Join(bodyLines, "\n")
			}
			addCandidate(contextCandidate{
				priority: anchor.score + 60 - float64(addedNeighbors),
				item: model.ContextItem{
					Kind: "symbol", File: filepath.ToSlash(nbItem.File), Symbol: nbItem.Symbol,
					Line: start, EndLine: end, Detail: "signature", Text: text, Score: roundScore(nbItem.Weight),
					Confidence: nbItem.Confidence,
				},
			})
			addedNeighbors++
		}
	}

	testFiles := make(map[string]float64)
	for _, result := range snapshot.results {
		if !isTestFilePath(result.Path) {
			continue
		}
		for _, tag := range result.Tags {
			if tag.Kind != model.KindRef {
				continue
			}
			if _, ok := anchorSymbols[tag.Symbol]; ok {
				testFiles[result.Path] = 10
			}
		}
	}
	testPaths := make([]string, 0, len(testFiles))
	for path := range testFiles {
		testPaths = append(testPaths, path)
	}
	slices.Sort(testPaths)
	for _, path := range testPaths {
		addCandidate(contextCandidate{
			priority: testFiles[path],
			item: model.ContextItem{
				Kind: "test", File: path, Detail: "path", Text: "test\t" + path,
			},
		})
	}

	slices.SortStableFunc(candidates, func(a, b contextCandidate) int {
		if a.priority != b.priority {
			if a.priority > b.priority {
				return -1
			}
			return 1
		}
		if a.item.Kind != b.item.Kind {
			return strings.Compare(a.item.Kind, b.item.Kind)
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
		if a.item.Symbol != b.item.Symbol {
			return strings.Compare(a.item.Symbol, b.item.Symbol)
		}
		return strings.Compare(a.item.Text, b.item.Text)
	})

	items, truncated, tokenCount, packErr := packContextCandidates(candidates, req.TokenBudget, idx.tok)
	if packErr != nil {
		return model.BuildContextResponse{}, packErr
	}

	responseTargets := slices.Clone(targets)
	if len(responseTargets) == 0 {
		for _, anchor := range anchors {
			label := anchor.file
			if anchor.symbol != "" {
				label = anchor.symbol
			}
			if !slices.Contains(responseTargets, label) {
				responseTargets = append(responseTargets, label)
			}
		}
	}
	return model.BuildContextResponse{
		Query:      query,
		Targets:    responseTargets,
		Items:      items,
		Truncated:  truncated,
		TokenCount: tokenCount,
		Warnings:   warnings,
	}, nil
}

func clampLine(line, total int) int {
	if line < 1 {
		return 1
	}
	if line > total {
		return total
	}
	return line
}

func signatureFromLines(lines []string) string {
	out := make([]string, 0, 4)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" && len(out) == 0 {
			continue
		}
		if trimmed == "" && len(out) >= 3 {
			break
		}
		if trimmed != "" {
			out = append(out, line)
		}
		if strings.Contains(trimmed, "{") || strings.HasSuffix(trimmed, ";") || len(out) >= 4 {
			if len(out) > 0 {
				break
			}
		}
		if len(out) >= 4 {
			break
		}
	}
	return strings.Join(out, "\n")
}

func renderContextItem(item model.ContextItem) string {
	header := "[" + item.Kind
	if item.Detail != "" {
		header += ":" + item.Detail
	}
	header += "] " + item.File
	if item.Line > 0 {
		header += fmt.Sprintf(":%d", item.Line)
		if item.EndLine > item.Line {
			header += fmt.Sprintf("-%d", item.EndLine)
		}
	}
	if item.Symbol != "" {
		header += " " + item.Symbol
	}
	if item.Text == "" {
		return header
	}
	return header + "\n" + item.Text
}

func renderContextItems(items []model.ContextItem) string {
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, renderContextItem(item))
	}
	return strings.Join(parts, "\n")
}

func packContextCandidates(
	candidates []contextCandidate,
	budget int,
	tok interface {
		CountTokens(string) (int, error)
	},
) ([]model.ContextItem, bool, int, error) {
	items := make([]model.ContextItem, 0, len(candidates))
	truncated := false
	countItems := func(candidateItems []model.ContextItem) (int, error) {
		text := renderContextItems(candidateItems)
		if text == "" {
			return 0, nil
		}
		return tok.CountTokens(text)
	}

	for _, candidate := range candidates {
		item := candidate.item
		lines := strings.Split(item.Text, "\n")
		tryItem := item
		trial := append(slices.Clone(items), tryItem)
		count, err := countItems(trial)
		if err != nil {
			return nil, false, 0, fmt.Errorf("context: count tokens: %w", err)
		}
		if count <= budget {
			items = trial
			continue
		}

		if len(lines) <= 1 {
			truncated = true
			continue
		}

		lo, hi := 0, len(lines)-1
		best := 0
		bestCount := 0
		for lo < hi {
			mid := (lo + hi + 1) / 2
			trimmed := item
			trimmed.Text = strings.Join(lines[:mid], "\n")
			trialTrimmed := append(slices.Clone(items), trimmed)
			trialCount, countErr := countItems(trialTrimmed)
			if countErr != nil {
				return nil, false, 0, fmt.Errorf("context: count tokens: %w", countErr)
			}
			if trialCount <= budget {
				lo = mid
				best = mid
				bestCount = trialCount
			} else {
				hi = mid - 1
			}
		}
		if best > 0 {
			trimmed := item
			trimmed.Text = strings.Join(lines[:best], "\n")
			items = append(items, trimmed)
			_ = bestCount
		}
		// Content was dropped for this item whether or not a prefix fit.
		truncated = true
	}

	finalCount, err := countItems(items)
	if err != nil {
		return nil, false, 0, fmt.Errorf("context: count tokens: %w", err)
	}
	for i := range items {
		single, countErr := tok.CountTokens(renderContextItem(items[i]))
		if countErr == nil {
			items[i].Tokens = single
		}
	}
	return items, truncated, finalCount, nil
}

// ImpactAnalysis computes reverse caller impact up to two hops and identifies
// related test files within a token budget.
func (idx *Index) ImpactAnalysis(ctx context.Context, req model.ImpactAnalysisRequest) (model.ImpactAnalysisResponse, error) {
	if req.TokenBudget <= 0 {
		return model.ImpactAnalysisResponse{}, &InvalidTokenBudgetError{TokenBudget: req.TokenBudget}
	}
	if strings.TrimSpace(req.Target) == "" {
		return model.ImpactAnalysisResponse{}, &TargetNotFoundError{Target: req.Target}
	}
	hops := req.Hops
	if hops == 0 {
		hops = 2
	}
	if hops < 1 || hops > 2 {
		return model.ImpactAnalysisResponse{}, &InvalidHopsError{Hops: hops, Max: 2}
	}

	idx.mu.Lock()
	snapshot, warnings, err := idx.ensureSnapshotLocked(ctx, false)
	idx.mu.Unlock()
	if err != nil {
		return model.ImpactAnalysisResponse{}, err
	}
	targetFiles, targetSymbol, isFileTarget, err := resolveNeighborhoodTarget(snapshot.results, req.Target)
	if err != nil {
		return model.ImpactAnalysisResponse{}, err
	}

	type impactInfo struct {
		file        string
		hops        int
		weight      float64
		symbols     map[string]struct{}
		hasExact    bool
		hasInferred bool
	}
	impacted := make(map[string]*impactInfo)
	visited := make(map[string]struct{}, len(targetFiles))
	frontier := make([]string, 0, len(targetFiles))
	for _, file := range targetFiles {
		file = filepath.ToSlash(file)
		visited[file] = struct{}{}
		frontier = append(frontier, file)
	}
	slices.Sort(frontier)

	for hop := 1; hop <= hops; hop++ {
		next := make([]string, 0)
		for _, file := range frontier {
			for _, edge := range snapshot.graph.IncomingEdges(file) {
				src := filepath.ToSlash(edge.Src)
				if _, seen := visited[src]; seen {
					continue
				}
				visited[src] = struct{}{}
				info := &impactInfo{file: src, hops: hop, symbols: make(map[string]struct{})}
				for symbol, weight := range edge.Symbols {
					info.weight += weight
					info.symbols[symbol] = struct{}{}
					if snapshot.edgeConfidence(src, file, symbol) == "exact" {
						info.hasExact = true
					} else {
						info.hasInferred = true
					}
				}
				impacted[src] = info
				next = append(next, src)
			}
		}
		if len(next) == 0 {
			break
		}
		slices.Sort(next)
		frontier = next
	}

	items := make([]model.ImpactItem, 0, len(impacted))
	for _, info := range impacted {
		symbols := make([]string, 0, len(info.symbols))
		for symbol := range info.symbols {
			symbols = append(symbols, symbol)
		}
		slices.Sort(symbols)
		confidence := "inferred"
		switch {
		case info.hasExact && info.hasInferred:
			confidence = "mixed"
		case info.hasExact:
			confidence = "exact"
		}
		items = append(items, model.ImpactItem{
			File:       info.file,
			Hops:       info.hops,
			Weight:     roundScore(info.weight),
			Symbols:    symbols,
			Test:       isTestFilePath(info.file),
			Confidence: confidence,
		})
	}
	slices.SortStableFunc(items, func(a, b model.ImpactItem) int {
		if a.Hops != b.Hops {
			if a.Hops < b.Hops {
				return -1
			}
			return 1
		}
		if a.Weight != b.Weight {
			if a.Weight > b.Weight {
				return -1
			}
			return 1
		}
		return strings.Compare(a.File, b.File)
	})

	selected, tokenCount, truncated, err := fitImpactItems(items, req.TokenBudget, idx.tok)
	if err != nil {
		return model.ImpactAnalysisResponse{}, err
	}
	relatedTests := make([]string, 0)
	for _, item := range selected {
		if item.Test {
			relatedTests = append(relatedTests, item.File)
		}
	}
	slices.Sort(relatedTests)
	targetLabel := req.Target
	if targetSymbol != "" && !isFileTarget {
		targetLabel = targetSymbol
	}
	return model.ImpactAnalysisResponse{
		Target:       targetLabel,
		TargetFiles:  targetFiles,
		Items:        selected,
		RelatedTests: relatedTests,
		Truncated:    truncated,
		TokenCount:   tokenCount,
		Warnings:     warnings,
	}, nil
}

func formatImpactItem(item model.ImpactItem) string {
	line := fmt.Sprintf("impact\t%s\thops=%d", item.File, item.Hops)
	if item.Weight > 0 {
		line += fmt.Sprintf("\tweight=%.2f", item.Weight)
	}
	if len(item.Symbols) > 0 {
		line += "\tsymbols=" + strings.Join(item.Symbols, ",")
	}
	if item.Test {
		line += "\ttest=true"
	}
	if item.Confidence != "" {
		line += "\tconfidence=" + item.Confidence
	}
	return line
}

func fitImpactItems(items []model.ImpactItem, tokenBudget int, tok interface {
	CountTokens(string) (int, error)
}) ([]model.ImpactItem, int, bool, error) {
	format := func(item model.ImpactItem) string { return formatImpactItem(item) }
	lines := make([]string, len(items))
	for i, item := range items {
		lines[i] = format(item)
	}
	countPrefix := func(n int) (int, error) {
		if n == 0 {
			return 0, nil
		}
		return tok.CountTokens(strings.Join(lines[:n], "\n"))
	}
	if len(items) == 0 {
		return []model.ImpactItem{}, 0, false, nil
	}
	full, err := countPrefix(len(items))
	if err != nil {
		return nil, 0, false, fmt.Errorf("impact: count tokens: %w", err)
	}
	if full <= tokenBudget {
		return slices.Clone(items), full, false, nil
	}
	lo, hi := 0, len(items)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		count, countErr := countPrefix(mid)
		if countErr != nil {
			return nil, 0, false, fmt.Errorf("impact: count tokens: %w", countErr)
		}
		if count <= tokenBudget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	count, err := countPrefix(lo)
	if err != nil {
		return nil, 0, false, fmt.Errorf("impact: count tokens: %w", err)
	}
	return slices.Clone(items[:lo]), count, true, nil
}

func isTestFilePath(path string) bool {
	normalized := strings.ToLower(filepath.ToSlash(path))
	base := pathpkg.Base(normalized)
	if strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") {
		return true
	}
	return strings.Contains(normalized, "/tests/") ||
		strings.HasPrefix(normalized, "tests/") ||
		strings.Contains(normalized, "/__tests__/") ||
		strings.HasPrefix(normalized, "__tests__/")
}
