package repomap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alecnm/struktura/pkg/budget"
	"github.com/alecnm/struktura/pkg/cache"
	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/discovery"
	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/rank"
	"github.com/alecnm/struktura/pkg/render"
	"github.com/alecnm/struktura/pkg/token"
	"github.com/alecnm/struktura/pkg/treecontext"
)

const samplingThreshold = 4096

// Input carries all caller-configurable parameters for GenerateRepoMap.
type Input struct {
	// Root is the absolute or relative path to the repository root. Required.
	Root string

	// ChatFiles receives the highest personalization boost in PageRank.
	ChatFiles []string

	// MentionedFiles receives a mid-level personalization boost.
	MentionedFiles []string

	// OtherFiles receives a mid-level personalization boost, distinct from
	// MentionedFiles, and is wired from the CLI --other-files flag.
	OtherFiles []string

	// MentionedIdents are symbol names whose defining files are boosted.
	MentionedIdents []string

	// TokenLimit is the maximum tokens in the rendered output map.
	// Zero means use MaxContextWindow; if both are zero, no budget is applied.
	TokenLimit int

	// ExcludeUnranked omits files with rank ≤ 1e-10 from PageRank output.
	ExcludeUnranked bool

	// ForceRefresh bypasses cache reads; all files are re-parsed.
	ForceRefresh bool

	// CacheDir is the directory for disk-backed parse result caching.
	// Empty string disables caching.
	CacheDir string

	// CacheMaxBytes caps the approximate disk cache size in bytes. Zero uses
	// cache.DefaultMaxBytes, a negative value disables the cap, and a positive
	// value sets an explicit limit.
	CacheMaxBytes int64

	// MaxContextWindow is the fallback token limit when TokenLimit is zero.
	MaxContextWindow int

	// QueryOverrideDir overrides the embedded query directory in the resolver.
	QueryOverrideDir string

	// MaxFileSize caps the size in bytes of each file read for mapping.
	// Zero or negative uses containment.DefaultMaxReadSize (1 MiB).
	MaxFileSize int64

	// DetailedWarnings keeps per-file unsupported-language warnings instead of
	// summarizing them by extension.
	DetailedWarnings bool

	// IgnoreDirs adds ignored directory names or root-relative directory
	// prefixes during discovery.
	IgnoreDirs []string

	// ChangedFiles are repo-relative file paths receiving a changed-file rank
	// boost and context hint.
	ChangedFiles []string

	// GitChanged detects local git working-tree changes relative to root and
	// merges them into ChangedFiles.
	GitChanged bool

	// Workers controls concurrent file parsing. Zero or negative uses
	// runtime.NumCPU(); 1 forces sequential parsing.
	Workers int

	// MaxLineLength skips files containing any line longer than this many
	// bytes. Zero or negative disables the check. Useful for minified bundles.
	MaxLineLength int

	// Tokenizer overrides the default token counter for budget fitting.
	// Nil uses token.NewSamplingTokenizer(token.TikTokenizer{}, samplingThreshold).
	Tokenizer token.Tokenizer
}

// Report carries diagnostics from a completed GenerateRepoMap call.
type Report struct {
	// FileReports mirrors model.MapResult.Files — one entry per parsed file.
	FileReports []model.FileReport

	// TagCount is the count of RankedTag entries in model.MapResult.RankedTags.
	TagCount int

	// TokenCount is the token count of the rendered winning map.
	TokenCount int

	// TokenLimit is the effective token limit used for budget fitting.
	TokenLimit int

	// Warnings lists all non-fatal diagnostics. Mirrors model.MapResult.Warnings.
	Warnings []string

	// Truncated reports whether budget fitting omitted ranked tags to stay
	// within TokenLimit.
	Truncated bool

	// ChangedFiles are the sorted unique changed files resolved for this call.
	ChangedFiles []string

	// Duration is the wall-clock elapsed time of the GenerateRepoMap call.
	Duration time.Duration

	// RenderedMap is the final rendered map string produced by budget fitting.
	// The CLI writes this value to stdout.
	RenderedMap string
}

// GenerateRepoMap runs the full repository map generation pipeline.
func GenerateRepoMap(ctx context.Context, input Input) (model.MapResult, Report, error) {
	return generateRepoMapWithHooks(ctx, input, nil, nil)
}

func generateRepoMap(ctx context.Context, input Input, onParse func(relPath string)) (model.MapResult, Report, error) {
	return generateRepoMapWithHooks(ctx, input, onParse, nil)
}

func generateRepoMapWithHooks(ctx context.Context, input Input, onParse, onTreeContextParse func(relPath string)) (model.MapResult, Report, error) {
	start := time.Now()

	if err := validateInput(input); err != nil {
		return model.MapResult{}, Report{}, err
	}

	discoverResult, err := discovery.DiscoverWithOptions(input.Root, discovery.Options{IgnoreDirs: input.IgnoreDirs})
	if err != nil {
		return model.MapResult{}, Report{}, fmt.Errorf("repomap: discover: %w", err)
	}

	canonicalRoot, err := containment.CanonicalRoot(discoverResult.Root)
	if err != nil {
		return model.MapResult{}, Report{}, fmt.Errorf("repomap: canonicalize root: %w", err)
	}
	maxFileSize := containment.EffectiveMaxReadSize(input.MaxFileSize)
	changedFiles, err := resolveChangedFiles(ctx, canonicalRoot, input.GitChanged, input.ChangedFiles)
	if err != nil {
		return model.MapResult{}, Report{}, fmt.Errorf("repomap: %w", err)
	}

	var store *cache.DiskStore
	if strings.TrimSpace(input.CacheDir) != "" {
		maxBytes := input.CacheMaxBytes
		if maxBytes == 0 {
			maxBytes = cache.DefaultMaxBytes
		} else if maxBytes < 0 {
			maxBytes = 0
		}
		store, err = cache.NewDiskStoreLimited(input.CacheDir, maxBytes)
		if err != nil {
			return model.MapResult{}, Report{}, fmt.Errorf("repomap: open cache: %w", err)
		}
	}

	resolver := languages.NewResolver(languages.Options{QueryDir: input.QueryOverrideDir})
	engine := parser.NewEngine(resolver)
	defer engine.Close()

	effectiveLimit := effectiveTokenLimit(input)
	treeContextCache := NewTreeContextCache(canonicalRoot, maxFileSize)
	treeContextCache.onParse = onTreeContextParse
	defer treeContextCache.Close()

	warnings := newWarningCollector(input.DetailedWarnings)
	for _, failure := range discoverResult.Failures {
		warnings.add(fmt.Sprintf("discover %q: %v", failure.Path, failure.Err))
	}

	var hookMu sync.Mutex
	callOnParse := func(relPath string) {
		if onParse == nil {
			return
		}
		hookMu.Lock()
		defer hookMu.Unlock()
		onParse(relPath)
	}

	outcomes := make([]mapFileOutcome, len(discoverResult.Files))
	workers := input.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(discoverResult.Files) {
		workers = len(discoverResult.Files)
	}
	if workers <= 1 {
		for i, file := range discoverResult.Files {
			outcomes[i] = processMapFile(ctx, file, canonicalRoot, maxFileSize, input, resolver, engine, store, effectiveLimit, callOnParse)
		}
	} else {
		jobs := make(chan int)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for i := range jobs {
					outcomes[i] = processMapFile(ctx, discoverResult.Files[i], canonicalRoot, maxFileSize, input, resolver, engine, store, effectiveLimit, callOnParse)
				}
			}()
		}
		for i := range discoverResult.Files {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}

	fileResults := make([]parser.FileResult, 0, len(discoverResult.Files))
	for i, outcome := range outcomes {
		for _, event := range outcome.warnings {
			if event.err != nil {
				warnings.addError(event.path, event.err)
			} else {
				warnings.add(event.text)
			}
		}
		if outcome.fatalErr != nil {
			return model.MapResult{}, Report{}, outcome.fatalErr
		}
		if !outcome.hasResult {
			continue
		}
		treeContextCache.Store(discoverResult.Files[i].RelativePath, outcome.treeContext)
		fileResults = append(fileResults, outcome.result)
	}

	g := graph.BuildWithWeights(fileResults, graph.WeightOptions{
		ChatFiles:       input.ChatFiles,
		MentionedIdents: input.MentionedIdents,
		ChangedFiles:    changedFiles,
	})
	scores := rank.Rank(g, fileResults, rank.Options{
		ChatFiles:       input.ChatFiles,
		MentionedFiles:  input.MentionedFiles,
		OtherFiles:      input.OtherFiles,
		ChangedFiles:    changedFiles,
		MentionedIdents: input.MentionedIdents,
		ExcludeUnranked: input.ExcludeUnranked,
	})
	rankedTags := buildRankedTags(fileResults, scores)
	fileReports := make([]model.FileReport, 0, len(fileResults))
	for _, result := range fileResults {
		fileReports = append(fileReports, result.Report)
	}
	g = graph.Graph{}
	scores = nil
	fileResults = nil

	tok := input.Tokenizer
	if tok == nil {
		tok = newDefaultTokenizer()
	}

	loader := fileContentLoader(canonicalRoot, maxFileSize)
	renderer := render.NewRenderer(render.RenderOptions{ASTProvider: treeContextCache})

	fitResult, err := budget.Fit(budget.FitInput{
		Tags:       rankedTags,
		TokenLimit: effectiveLimit,
		Renderer:   renderer,
		Loader:     loader,
		Tokenizer:  tok,
		ChatFiles:  input.ChatFiles,
	})
	if err != nil {
		return model.MapResult{}, Report{}, fmt.Errorf("repomap: budget fit: %w", err)
	}

	if len(fitResult.Warnings) > 0 {
		for _, warning := range fitResult.Warnings {
			warnings.add(warning)
		}
	}
	outputWarnings := warnings.list()

	fitCount := fitResult.TagCount
	if fitCount < 0 {
		fitCount = 0
	}
	if fitCount > len(rankedTags) {
		fitCount = len(rankedTags)
	}

	mapResult := model.MapResult{
		Files:        fileReports,
		RankedTags:   rankedTags[:fitCount],
		Warnings:     outputWarnings,
		ChangedFiles: changedFiles,
	}

	report := Report{
		FileReports:  fileReports,
		TagCount:     fitCount,
		TokenCount:   fitResult.TokenCount,
		TokenLimit:   effectiveLimit,
		Truncated:    fitCount < len(rankedTags),
		ChangedFiles: changedFiles,
		Warnings:     outputWarnings,
		Duration:     time.Since(start),
		RenderedMap:  fitResult.Map,
	}

	return mapResult, report, nil
}

type mapWarningEvent struct {
	text string
	path string
	err  error
}

type mapFileOutcome struct {
	result      parser.FileResult
	treeContext *treecontext.TreeContext
	warnings    []mapWarningEvent
	fatalErr    error
	hasResult   bool
}

func (o *mapFileOutcome) addWarning(format string, args ...any) {
	o.warnings = append(o.warnings, mapWarningEvent{text: fmt.Sprintf(format, args...)})
}

func (o *mapFileOutcome) addError(path string, err error) {
	o.warnings = append(o.warnings, mapWarningEvent{path: path, err: err})
}

func processMapFile(
	ctx context.Context,
	file discovery.File,
	canonicalRoot string,
	maxFileSize int64,
	input Input,
	resolver languages.Resolver,
	engine parser.Engine,
	store *cache.DiskStore,
	effectiveLimit int,
	onParse func(relPath string),
) mapFileOutcome {
	var out mapFileOutcome
	if err := ctx.Err(); err != nil {
		out.fatalErr = fmt.Errorf("repomap: %w", err)
		return out
	}

	realPath, err := containment.ResolveWithin(canonicalRoot, file.AbsolutePath)
	if err != nil {
		out.addWarning("skip %q: %v", file.RelativePath, err)
		return out
	}

	info, err := os.Stat(realPath)
	if err != nil {
		out.addWarning("stat %q: %v", file.RelativePath, err)
		return out
	}
	if err := containment.CheckSize(file.RelativePath, info.Size(), maxFileSize); err != nil {
		out.addWarning("%v", err)
		return out
	}

	_, queryBytes, err := resolver.Resolve(file.RelativePath)
	if err != nil {
		if parser.IsPerFileNonFatal(err) {
			out.addError(file.RelativePath, err)
			return out
		}
		out.fatalErr = fmt.Errorf("repomap: resolve %q: %w", file.RelativePath, err)
		return out
	}

	cacheEnabled := store != nil
	var cachedEntry cache.Entry
	cachedEntryHit := false
	if cacheEnabled && !input.ForceRefresh {
		probeKey := cache.KeyFor(file.RelativePath, info, cache.DefaultParserVersion, queryBytes, "")
		entry, hit, getErr := store.GetEntry(probeKey)
		if getErr != nil {
			out.addWarning("cache get %q: %v", file.RelativePath, getErr)
		} else if hit {
			if entry.Key.ContentHash != "" &&
				entry.Key.Size == info.Size() &&
				entry.Key.ModTime.Equal(info.ModTime().Round(0)) &&
				input.MaxLineLength <= 0 {
				out.result = entry.Result
				out.hasResult = true
				return out
			}
			cachedEntry = entry
			cachedEntryHit = true
		}
	}

	raw, err := containment.ReadFile(canonicalRoot, file.AbsolutePath, maxFileSize)
	if err != nil {
		out.addWarning("read %q: %v", file.RelativePath, err)
		return out
	}
	if lineLength, exceeded := exceedsMaxLineLength(raw, input.MaxLineLength); exceeded {
		out.addWarning("skip %q: line length %d exceeds limit %d", file.RelativePath, lineLength, input.MaxLineLength)
		return out
	}

	var key cache.Key
	if cacheEnabled {
		key = cache.KeyFor(file.RelativePath, info, cache.DefaultParserVersion, queryBytes, cache.ContentHash(raw))
		if cachedEntryHit && cachedEntry.Key.ContentHash == key.ContentHash {
			if putErr := store.Put(key, cachedEntry.Result); putErr != nil {
				out.addWarning("cache put %q: %v", file.RelativePath, putErr)
			}
			out.result = cachedEntry.Result
			out.hasResult = true
			return out
		}
	}

	if onParse != nil {
		onParse(file.RelativePath)
	}

	var result parser.FileResult
	var treeContext *treecontext.TreeContext
	if effectiveLimit > 0 {
		result, treeContext, err = engine.ParseFileWithTreeContext(ctx, file.RelativePath, raw)
	} else {
		result, err = engine.ParseFile(ctx, file.RelativePath, raw)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			out.fatalErr = fmt.Errorf("repomap: context cancelled: %w", err)
			return out
		}
		if parser.IsPerFileNonFatal(err) {
			out.addError(file.RelativePath, err)
			return out
		}
		out.fatalErr = fmt.Errorf("repomap: parse file %q: %w", file.RelativePath, err)
		return out
	}
	if treeContext != nil {
		treeContext.ReleaseLines()
	}

	out.result = result
	out.treeContext = treeContext
	out.hasResult = true
	if cacheEnabled {
		if putErr := store.Put(key, result); putErr != nil {
			out.addWarning("cache put %q: %v", file.RelativePath, putErr)
		}
	}
	return out
}

func validateInput(input Input) error {
	if strings.TrimSpace(input.Root) == "" {
		return errors.New("repomap: input root is required")
	}

	info, err := os.Stat(input.Root)
	if err != nil {
		return fmt.Errorf("repomap: stat root %q: %w", input.Root, err)
	}

	if !info.IsDir() {
		return fmt.Errorf("repomap: root %q is not a directory", input.Root)
	}

	return nil
}

func newDefaultTokenizer() token.Tokenizer {
	return token.NewSamplingTokenizer(token.TikTokenizer{}, samplingThreshold)
}

func effectiveTokenLimit(in Input) int {
	if in.TokenLimit > 0 {
		return in.TokenLimit
	}
	if in.MaxContextWindow > 0 {
		return in.MaxContextWindow
	}
	return 0
}

func exceedsMaxLineLength(raw []byte, maxLineLength int) (int, bool) {
	if maxLineLength <= 0 || len(raw) == 0 {
		return 0, false
	}
	longest := 0
	lineLength := 0
	for _, b := range raw {
		if b == '\n' {
			if lineLength > longest {
				longest = lineLength
			}
			if longest > maxLineLength {
				return longest, true
			}
			lineLength = 0
			continue
		}
		lineLength++
		if lineLength > maxLineLength {
			return lineLength, true
		}
	}
	if lineLength > longest {
		longest = lineLength
	}
	return longest, longest > maxLineLength
}

func fileContentLoader(absRoot string, maxFileSize int64) render.ContentLoader {
	return fileContentLoaderWithRead(absRoot, maxFileSize, os.ReadFile)
}

func fileContentLoaderWithRead(absRoot string, maxFileSize int64, readFile func(path string) ([]byte, error)) render.ContentLoader {
	canonicalRoot, rootErr := containment.CanonicalRoot(absRoot)
	linesCache := make(map[string][]string)

	return func(relPath string) ([]string, error) {
		if lines, ok := linesCache[relPath]; ok {
			return lines, nil
		}
		if rootErr != nil {
			return nil, fmt.Errorf("canonicalize root %q: %w", absRoot, rootErr)
		}

		abs := filepath.Join(absRoot, filepath.FromSlash(relPath))
		raw, err := containment.ReadFileWith(canonicalRoot, abs, maxFileSize, readFile)
		if err != nil {
			return nil, err
		}

		lines := strings.Split(string(raw), "\n")
		linesCache[relPath] = lines
		return lines, nil
	}
}

func buildRankedTags(results []parser.FileResult, scores map[string]float64) []model.RankedTag {
	tags := make([]model.RankedTag, 0)
	for _, result := range results {
		score := scores[result.Path]
		for _, tag := range result.Tags {
			if tag.Kind != model.KindDef {
				continue
			}

			tags = append(tags, model.RankedTag{
				File: result.Path,
				Tag:  tag,
				Rank: score,
			})
		}
	}

	slices.SortStableFunc(tags, func(a, b model.RankedTag) int {
		if a.Rank > b.Rank {
			return -1
		}
		if a.Rank < b.Rank {
			return 1
		}

		if cmp := strings.Compare(a.File, b.File); cmp != 0 {
			return cmp
		}

		if a.Tag.Line != b.Tag.Line {
			if a.Tag.Line < b.Tag.Line {
				return -1
			}
			return 1
		}

		if a.Tag.Column != b.Tag.Column {
			if a.Tag.Column < b.Tag.Column {
				return -1
			}
			return 1
		}

		if cmp := strings.Compare(a.Tag.Symbol, b.Tag.Symbol); cmp != 0 {
			return cmp
		}

		if a.Tag.Kind < b.Tag.Kind {
			return -1
		}
		if a.Tag.Kind > b.Tag.Kind {
			return 1
		}

		return 0
	})

	return tags
}
