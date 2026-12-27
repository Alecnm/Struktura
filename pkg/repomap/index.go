package repomap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alecnm/struktura/pkg/cache"
	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/discovery"
	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/token"
)

// IndexOptions configures an in-memory query index.
type IndexOptions struct {
	// MaxFileSize caps the size in bytes of each file read for indexing.
	// Zero or negative uses containment.DefaultMaxReadSize (1 MiB).
	MaxFileSize int64

	// QueryOverrideDir overrides the embedded query directory in the resolver.
	QueryOverrideDir string

	// IgnoreDirs adds ignored directory names or root-relative directory
	// prefixes during discovery refresh.
	IgnoreDirs []string

	// CacheDir enables a disk-backed parse cache and persistent index snapshot
	// storage for Index refresh. Empty disables disk caching.
	CacheDir string

	// CacheMaxBytes caps the approximate per-file disk cache size in bytes.
	// Zero uses cache.DefaultMaxBytes, negative disables the cap, and positive
	// sets an explicit limit.
	CacheMaxBytes int64

	// RefreshTTL reuses the cached index snapshot without rediscovery or
	// parsing for this duration. Zero refreshes on every query. Edits become
	// visible after TTL expiry, Invalidate, or Refresh.
	RefreshTTL time.Duration

	// DetailedWarnings keeps per-file unsupported-language warnings instead of
	// summarizing them by extension.
	DetailedWarnings bool

	// Tokenizer overrides the default token counter for query responses.
	// Nil uses token.NewSamplingTokenizer(token.TikTokenizer{}, samplingThreshold).
	Tokenizer token.Tokenizer

	// PrecisionIndexPath optionally points to a JSON precision sidecar with
	// exact reference edges. Empty auto-loads <root>/.struktura/precision.json
	// when present.
	PrecisionIndexPath string

	// SemanticProvider optionally supplies semantic search candidates for
	// SearchModeHybrid. Nil keeps local deterministic fusion only.
	SemanticProvider SemanticSearchProvider
}

// Index holds an in-memory, incrementally refreshed view of one repository for
// repeated Level 1 and Level 2 queries.
//
// The index compiles each language query once per Index lifetime and reuses
// parsed tags while file metadata and content are unchanged. Index methods are
// safe for concurrent use; cache refresh is serialized by the index lock while
// response assembly runs outside the lock.
type Index struct {
	mu                  sync.Mutex
	root                string
	maxFileSize         int64
	ignoreDirs          []string
	detailedWarnings    bool
	refreshTTL          time.Duration
	resolver            languages.Resolver
	precisionEdges      []graph.PrecisionEdge
	semanticProvider    SemanticSearchProvider
	store               *cache.DiskStore
	engine              parser.Engine
	tok                 token.Tokenizer
	files               map[string]*indexedFile
	snapshot            *neighborhoodSnapshot
	searchCache         *searchIndex
	warnings            []string
	lastRefresh         time.Time
	snapshots           *indexSnapshotStore
	snapshotConfig      snapshotConfig
	snapshotAttempted   bool
	snapshotLoadWarning string
	now                 func() time.Time
	onParse             func(relPath string) // optional test hook invoked before parsing a file
}

type indexedFile struct {
	realPath    string
	size        int64
	modTime     time.Time
	contentHash string
	result      parser.FileResult
}

// NewIndex creates an in-memory query index rooted at root.
func NewIndex(root string, opts IndexOptions) (*Index, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("repomap: input root is required")
	}

	canonicalRoot, err := containment.CanonicalRoot(root)
	if err != nil {
		return nil, fmt.Errorf("repomap: canonicalize root: %w", err)
	}
	info, err := os.Stat(canonicalRoot)
	if err != nil {
		return nil, fmt.Errorf("repomap: stat root %q: %w", canonicalRoot, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("repomap: root %q is not a directory", canonicalRoot)
	}

	tok := opts.Tokenizer
	if tok == nil {
		tok = newDefaultTokenizer()
	}

	resolver := languages.NewResolver(languages.Options{QueryDir: opts.QueryOverrideDir})
	maxFileSize := containment.EffectiveMaxReadSize(opts.MaxFileSize)
	precisionEdges, precisionHash, err := loadPrecisionIndex(canonicalRoot, opts.PrecisionIndexPath)
	if err != nil {
		return nil, fmt.Errorf("repomap: precision index: %w", err)
	}
	cfg := snapshotConfig{
		Root:             canonicalRoot,
		MaxFileSize:      maxFileSize,
		IgnoreDirs:       slices.Clone(opts.IgnoreDirs),
		QueryOverrideDir: opts.QueryOverrideDir,
		DetailedWarnings: opts.DetailedWarnings,
		PrecisionHash:    precisionHash,
	}
	var store *cache.DiskStore
	var snapshots *indexSnapshotStore
	if strings.TrimSpace(opts.CacheDir) != "" {
		var err error
		maxBytes := opts.CacheMaxBytes
		if maxBytes == 0 {
			maxBytes = cache.DefaultMaxBytes
		} else if maxBytes < 0 {
			maxBytes = 0
		}
		store, err = cache.NewDiskStoreLimited(opts.CacheDir, maxBytes)
		if err != nil {
			return nil, fmt.Errorf("repomap: open cache: %w", err)
		}
		snapshots = newIndexSnapshotStore(opts.CacheDir, cfg)
	}
	return &Index{
		root:             canonicalRoot,
		maxFileSize:      maxFileSize,
		ignoreDirs:       slices.Clone(opts.IgnoreDirs),
		detailedWarnings: opts.DetailedWarnings,
		refreshTTL:       opts.RefreshTTL,
		resolver:         resolver,
		precisionEdges:   precisionEdges,
		semanticProvider: opts.SemanticProvider,
		store:            store,
		engine:           parser.NewEngine(resolver),
		tok:              tok,
		files:            make(map[string]*indexedFile),
		snapshots:        snapshots,
		snapshotConfig:   cfg,
		now:              time.Now,
	}, nil
}

// Close releases the index's compiled queries and cached tags. Do not call
// Close concurrently with queries on the same index. The index may be reused
// after Close, starting from a cold cache.
func (idx *Index) Close() {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.engine.Close()
	idx.files = make(map[string]*indexedFile)
	idx.snapshot = nil
	idx.searchCache = nil
	idx.warnings = nil
	idx.lastRefresh = time.Time{}
	idx.snapshotAttempted = false
	idx.snapshotLoadWarning = ""
}

// FileCount returns the number of indexed files currently known to the index.
func (idx *Index) FileCount() int {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return len(idx.files)
}

// FootprintBytes returns a deterministic heuristic estimate of the memory
// retained by the index (parsed tags, sources metadata, graph, and search
// index). It is intended for bounded-pool eviction and operational metrics, not
// as an exact Go heap measurement.
func (idx *Index) FootprintBytes() int64 {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	var bytes int64
	for _, file := range idx.files {
		if file == nil {
			continue
		}
		bytes += 1024 + file.size
		bytes += int64(len(file.result.Tags)) * 128
		bytes += int64(len(file.result.Imports)) * 64
		bytes += int64(len(file.result.TypeBindings)) * 64
	}
	if idx.snapshot != nil {
		bytes += int64(idx.snapshot.graph.EdgeCount()) * 256
		bytes += int64(len(idx.snapshot.precisionEdges)) * 128
	}
	if idx.searchCache != nil {
		bytes += int64(len(idx.searchCache.Entries)) * 160
		bytes += int64(len(idx.searchCache.DocFreq)) * 32
	}
	bytes += int64(len(idx.warnings)) * 64
	if bytes < 0 {
		return 0
	}
	return bytes
}

// Invalidate forces the next query to rediscover the repository, bypassing
// any refresh TTL and preventing a delayed disk snapshot load from restoring
// the old TTL. Cached tags for unchanged files remain reusable.
func (idx *Index) Invalidate() {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.lastRefresh = time.Time{}
	idx.snapshotAttempted = true
}

// Refresh runs discovery and incremental refresh immediately, updates the
// neighborhood snapshot, and persists it when caching is enabled.
func (idx *Index) Refresh(ctx context.Context) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	_, _, err := idx.ensureSnapshotLocked(ctx, true)
	return err
}

// RefreshPaths incrementally refreshes only the specified repository-relative
// files without rediscovering the whole repository. Missing files are removed
// from the index, changed files are re-parsed and cached, and the neighborhood
// snapshot/persistent snapshot are updated. Paths outside the index root are
// rejected.
func (idx *Index) RefreshPaths(ctx context.Context, paths []string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("query: %w", err)
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.loadPersistentSnapshotLocked()

	changed := idx.snapshot == nil
	warnings := slices.Clone(idx.warnings)
	seen := make(map[string]struct{}, len(paths))
	for _, rawPath := range paths {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("query: %w", err)
		}
		relPath, err := idx.normalizeRefreshPath(rawPath)
		if err != nil {
			return err
		}
		if _, duplicate := seen[relPath]; duplicate {
			continue
		}
		seen[relPath] = struct{}{}

		absPath := filepath.Join(idx.root, filepath.FromSlash(relPath))
		realPath, err := containment.ResolveWithin(idx.root, absPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if _, exists := idx.files[relPath]; exists {
					delete(idx.files, relPath)
					changed = true
				}
				continue
			}
			return fmt.Errorf("query: resolve %q: %w", relPath, err)
		}

		info, err := os.Stat(realPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if _, exists := idx.files[relPath]; exists {
					delete(idx.files, relPath)
					changed = true
				}
				continue
			}
			return fmt.Errorf("query: stat %q: %w", relPath, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if err := containment.CheckSize(relPath, info.Size(), idx.maxFileSize); err != nil {
			if _, exists := idx.files[relPath]; exists {
				delete(idx.files, relPath)
				changed = true
			}
			warnings = append(warnings, err.Error())
			continue
		}
		if err := unsupportedIndexFileError(relPath); err != nil {
			if _, exists := idx.files[relPath]; exists {
				delete(idx.files, relPath)
				changed = true
			}
			warnings = append(warnings, err.Error())
			continue
		}

		raw, err := containment.ReadFile(idx.root, absPath, idx.maxFileSize)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if _, exists := idx.files[relPath]; exists {
					delete(idx.files, relPath)
					changed = true
				}
				continue
			}
			warnings = append(warnings, fmt.Sprintf("read %q: %v", relPath, err))
			continue
		}

		modTime := info.ModTime().Round(0)
		hash := cache.ContentHash(raw)
		if prev := idx.files[relPath]; prev != nil && prev.contentHash == hash {
			updated := *prev
			updated.realPath = realPath
			updated.size = info.Size()
			updated.modTime = modTime
			idx.files[relPath] = &updated
			continue
		}

		var queryBytes []byte
		if idx.store != nil {
			_, queryBytes, err = idx.resolver.Resolve(relPath)
			if err != nil {
				if parser.IsPerFileNonFatal(err) {
					warnings = append(warnings, err.Error())
					continue
				}
				return fmt.Errorf("query: resolve %q: %w", relPath, err)
			}
		}

		if idx.onParse != nil {
			idx.onParse(relPath)
		}
		result, parseErr := idx.engine.ParseFile(ctx, relPath, raw)
		if parseErr != nil {
			if errors.Is(parseErr, context.Canceled) || errors.Is(parseErr, context.DeadlineExceeded) {
				return fmt.Errorf("query: context cancelled: %w", parseErr)
			}
			if parser.IsPerFileNonFatal(parseErr) {
				warnings = append(warnings, parseErr.Error())
				continue
			}
			return fmt.Errorf("query: parse %q: %w", relPath, parseErr)
		}

		idx.files[relPath] = &indexedFile{
			realPath:    realPath,
			size:        info.Size(),
			modTime:     modTime,
			contentHash: hash,
			result:      result,
		}
		changed = true

		if idx.store != nil {
			key := cache.Key{
				RelativePath:  relPath,
				ModTime:       modTime,
				Size:          info.Size(),
				ParserVersion: cache.DefaultParserVersion,
				QueryHash:     cache.ContentHash(queryBytes),
				ContentHash:   hash,
			}
			if putErr := idx.store.Put(key, result); putErr != nil {
				warnings = append(warnings, fmt.Sprintf("cache put %q: %v", relPath, putErr))
			}
		}
	}

	idx.warnings = warnings
	if changed {
		results := idx.sortedResultsLocked()
		idx.snapshot = newNeighborhoodSnapshotWithPrecision(results, idx.precisionEdges)
		idx.searchCache = nil
		idx.lastRefresh = idx.now()
		if saveErr := idx.persistSnapshotLocked(results, warnings); saveErr != nil {
			warnings = append(warnings, fmt.Sprintf("snapshot save: %v", saveErr))
			idx.warnings = warnings
		}
	}
	return nil
}

func (idx *Index) normalizeRefreshPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("query: refresh path is required")
	}
	candidate := strings.TrimSpace(raw)
	if filepath.IsAbs(candidate) || filepath.IsAbs(filepath.FromSlash(candidate)) {
		candidate = idx.cacheKey(candidate)
	}
	rel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(candidate)))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("query: refresh path %q is outside index root", raw)
	}
	return rel, nil
}

func (idx *Index) sortedResultsLocked() []parser.FileResult {
	keys := make([]string, 0, len(idx.files))
	for key := range idx.files {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	results := make([]parser.FileResult, 0, len(keys))
	for _, key := range keys {
		if file := idx.files[key]; file != nil {
			results = append(results, file.result)
		}
	}
	return results
}

// ensureSnapshotLocked refreshes the index and returns a neighborhood snapshot
// with warnings, persisting snapshot updates when caching is enabled.
func (idx *Index) ensureSnapshotLocked(ctx context.Context, force bool) (*neighborhoodSnapshot, []string, error) {
	outcome, err := idx.refreshLocked(ctx, force)
	if err != nil {
		return nil, nil, err
	}
	if outcome.changed || idx.snapshot == nil {
		idx.snapshot = newNeighborhoodSnapshotWithPrecision(outcome.results, idx.precisionEdges)
		idx.searchCache = nil
		if outcome.scanned {
			if saveErr := idx.persistSnapshotLocked(outcome.results, outcome.warnings); saveErr != nil {
				outcome.warnings = append(slices.Clone(outcome.warnings), fmt.Sprintf("snapshot save: %v", saveErr))
				idx.warnings = outcome.warnings
			}
		}
	} else if outcome.scanned && (idx.refreshTTL > 0 || force) {
		if saveErr := idx.persistSnapshotLocked(outcome.results, outcome.warnings); saveErr != nil {
			outcome.warnings = append(slices.Clone(outcome.warnings), fmt.Sprintf("snapshot save: %v", saveErr))
			idx.warnings = outcome.warnings
		}
	}
	return idx.snapshot, outcome.warnings, nil
}

// Neighborhood returns Level 1 neighborhood data using the index's cached
// file tags. Results match NeighborhoodWithRequest for the same repository
// state, target, hops, and token budget.
func (idx *Index) Neighborhood(ctx context.Context, target string, hops, tokenBudget int) (model.NeighborhoodResponse, error) {
	return idx.NeighborhoodWithRequest(ctx, model.NeighborhoodRequest{
		Root:        idx.root,
		Target:      target,
		Hops:        hops,
		TokenBudget: tokenBudget,
	})
}

// NeighborhoodWithRequest is the request-struct form of Index.Neighborhood
// supporting chat/changed file hints. Root/max-size/ignore options come from
// the Index configuration; the request supplies target, hops, budget, and
// optional chat/changed files.
func (idx *Index) NeighborhoodWithRequest(ctx context.Context, req model.NeighborhoodRequest) (model.NeighborhoodResponse, error) {
	hops, tokenBudget, target, err := validateNeighborhoodParams(req)
	if err != nil {
		return model.NeighborhoodResponse{}, err
	}
	changedFiles, err := resolveChangedFiles(ctx, idx.root, req.GitChanged, req.ChangedFiles)
	if err != nil {
		return model.NeighborhoodResponse{}, fmt.Errorf("query: %w", err)
	}

	idx.mu.Lock()
	snapshot, warnings, err := idx.ensureSnapshotLocked(ctx, false)
	idx.mu.Unlock()
	if err != nil {
		return model.NeighborhoodResponse{}, err
	}
	return buildNeighborhoodResponseFromSnapshotWithHints(
		snapshot,
		warnings,
		target,
		hops,
		tokenBudget,
		idx.tok,
		graph.WeightOptions{ChatFiles: req.ChatFiles, ChangedFiles: changedFiles},
		changedFiles,
	)
}

// SymbolBody returns the exact definition range for symbol in file using the
// index's cached tags when the file content is unchanged.
func (idx *Index) SymbolBody(ctx context.Context, file, symbol string, maxLines int) (model.SymbolBodyResponse, error) {
	file, symbol, err := normalizeSymbolBodyTarget(file, symbol)
	if err != nil {
		return model.SymbolBodyResponse{}, err
	}
	if err := ctx.Err(); err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: %w", err)
	}

	absPath := file
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(idx.root, filepath.FromSlash(file))
	}
	raw, err := containment.ReadFile(idx.root, absPath, idx.maxFileSize)
	if err != nil {
		return model.SymbolBodyResponse{}, fmt.Errorf("query: read %q: %w", file, err)
	}

	hash := cache.ContentHash(raw)
	cacheKey := idx.cacheKey(file)

	idx.mu.Lock()
	cached := idx.files[cacheKey]
	if cached == nil || cached.contentHash != hash {
		if idx.onParse != nil {
			idx.onParse(file)
		}
		result, parseErr := idx.engine.ParseFile(ctx, file, raw)
		if parseErr != nil {
			idx.mu.Unlock()
			return model.SymbolBodyResponse{}, fmt.Errorf("query: parse %q: %w", file, parseErr)
		}
		if cached == nil {
			cached = &indexedFile{}
		}
		// Keep the cached result's path relative so a later Neighborhood
		// refresh can consume an entry primed through an absolute symbol path.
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

	return symbolBodyFromTags(file, symbol, raw, tags, maxLines, idx.tok)
}

func (idx *Index) cacheKey(file string) string {
	if !filepath.IsAbs(file) {
		return file
	}
	rel, err := filepath.Rel(idx.root, filepath.FromSlash(file))
	if err != nil {
		return file
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return file
	}
	return filepath.ToSlash(rel)
}

type refreshOutcome struct {
	results  []parser.FileResult
	warnings []string
	changed  bool
	scanned  bool
}

func (idx *Index) refreshLocked(ctx context.Context, force bool) (refreshOutcome, error) {
	idx.loadPersistentSnapshotLocked()
	if !force && idx.refreshTTL > 0 && idx.snapshot != nil && !idx.lastRefresh.IsZero() &&
		idx.now().Sub(idx.lastRefresh) < idx.refreshTTL {
		return refreshOutcome{
			results:  idx.snapshot.results,
			warnings: slices.Clone(idx.warnings),
		}, nil
	}

	discoverResult, err := discovery.DiscoverWithOptions(idx.root, discovery.Options{IgnoreDirs: idx.ignoreDirs})
	if err != nil {
		return refreshOutcome{}, fmt.Errorf("query: discover: %w", err)
	}

	changed := idx.snapshot == nil
	warnings := newWarningCollector(idx.detailedWarnings)
	for _, failure := range discoverResult.Failures {
		warnings.add(fmt.Sprintf("discover %q: %v", failure.Path, failure.Err))
	}

	var cacheHits map[string]cache.Entry
	var cacheErrs map[string]error
	queryBytesByPath := make(map[string][]byte, len(discoverResult.Files))
	if idx.store != nil {
		keys := make([]cache.Key, 0, len(discoverResult.Files))
		for _, file := range discoverResult.Files {
			if err := ctx.Err(); err != nil {
				return refreshOutcome{}, fmt.Errorf("query: %w", err)
			}
			if err := containment.CheckSize(file.RelativePath, file.Size, idx.maxFileSize); err != nil {
				continue
			}
			if err := unsupportedIndexFileError(file.RelativePath); err != nil {
				continue
			}
			_, queryBytes, resolveErr := idx.resolver.Resolve(file.RelativePath)
			if resolveErr != nil {
				continue
			}
			queryBytesByPath[file.RelativePath] = queryBytes
			keys = append(keys, cache.Key{
				RelativePath:  file.RelativePath,
				ModTime:       file.ModTime.Round(0),
				Size:          file.Size,
				ParserVersion: cache.DefaultParserVersion,
				QueryHash:     cache.ContentHash(queryBytes),
			})
		}
		cacheHits, cacheErrs = idx.store.GetEntries(keys)
	}

	next := make(map[string]*indexedFile, len(discoverResult.Files))
	results := make([]parser.FileResult, 0, len(discoverResult.Files))
	for _, file := range discoverResult.Files {
		if err := ctx.Err(); err != nil {
			return refreshOutcome{}, fmt.Errorf("query: %w", err)
		}

		realPath := file.RealPath
		if err := containment.CheckSize(file.RelativePath, file.Size, idx.maxFileSize); err != nil {
			warnings.add(err.Error())
			continue
		}

		modTime := file.ModTime.Round(0)
		prev := idx.files[file.RelativePath]
		if prev != nil &&
			prev.realPath == realPath &&
			prev.size == file.Size &&
			prev.modTime.Equal(modTime) &&
			prev.contentHash != "" {
			updated := *prev
			next[file.RelativePath] = &updated
			results = append(results, updated.result)
			continue
		}
		if err := unsupportedIndexFileError(file.RelativePath); err != nil {
			warnings.addError(file.RelativePath, err)
			continue
		}

		var queryBytes []byte
		if idx.store != nil {
			if cachedBytes, ok := queryBytesByPath[file.RelativePath]; ok {
				queryBytes = cachedBytes
			} else {
				_, queryBytes, err = idx.resolver.Resolve(file.RelativePath)
				if err != nil {
					if parser.IsPerFileNonFatal(err) {
						warnings.addError(file.RelativePath, err)
						continue
					}
					return refreshOutcome{}, fmt.Errorf("query: resolve %q: %w", file.RelativePath, err)
				}
			}
		}

		var cachedEntry cache.Entry
		cachedEntryHit := false
		if idx.store != nil {
			if getErr := cacheErrs[file.RelativePath]; getErr != nil {
				warnings.add(fmt.Sprintf("cache get %q: %v", file.RelativePath, getErr))
			}
			if entry, hit := cacheHits[file.RelativePath]; hit {
				if entry.Key.ContentHash != "" &&
					entry.Key.Size == file.Size &&
					entry.Key.ModTime.Equal(modTime) {
					changed = changed || prev == nil || prev.contentHash != entry.Key.ContentHash
					next[file.RelativePath] = &indexedFile{
						realPath:    realPath,
						size:        file.Size,
						modTime:     modTime,
						contentHash: entry.Key.ContentHash,
						result:      entry.Result,
					}
					results = append(results, entry.Result)
					continue
				}
				cachedEntry = entry
				cachedEntryHit = true
			}
		}

		raw, err := containment.ReadFile(idx.root, file.AbsolutePath, idx.maxFileSize)
		if err != nil {
			warnings.add(fmt.Sprintf("read %q: %v", file.RelativePath, err))
			continue
		}
		hash := cache.ContentHash(raw)
		if cachedEntryHit && cachedEntry.Key.ContentHash == hash {
			updated := &indexedFile{
				realPath:    realPath,
				size:        file.Size,
				modTime:     modTime,
				contentHash: hash,
				result:      cachedEntry.Result,
			}
			next[file.RelativePath] = updated
			results = append(results, updated.result)
			changed = changed || prev == nil || prev.contentHash != hash
			if idx.store != nil {
				key := cache.Key{
					RelativePath:  file.RelativePath,
					ModTime:       modTime,
					Size:          file.Size,
					ParserVersion: cache.DefaultParserVersion,
					QueryHash:     cache.ContentHash(queryBytes),
					ContentHash:   hash,
				}
				if putErr := idx.store.Put(key, updated.result); putErr != nil {
					warnings.add(fmt.Sprintf("cache put %q: %v", file.RelativePath, putErr))
				}
			}
			continue
		}
		if prev != nil && prev.contentHash == hash {
			updated := *prev
			updated.realPath = realPath
			updated.size = file.Size
			updated.modTime = modTime
			next[file.RelativePath] = &updated
			results = append(results, updated.result)
			continue
		}

		if idx.onParse != nil {
			idx.onParse(file.RelativePath)
		}
		result, parseErr := idx.engine.ParseFile(ctx, file.RelativePath, raw)
		if parseErr != nil {
			if errors.Is(parseErr, context.Canceled) || errors.Is(parseErr, context.DeadlineExceeded) {
				return refreshOutcome{}, fmt.Errorf("query: context cancelled: %w", parseErr)
			}
			if parser.IsPerFileNonFatal(parseErr) {
				warnings.addError(file.RelativePath, parseErr)
				continue
			}
			return refreshOutcome{}, fmt.Errorf("query: parse %q: %w", file.RelativePath, parseErr)
		}

		next[file.RelativePath] = &indexedFile{
			realPath:    realPath,
			size:        file.Size,
			modTime:     modTime,
			contentHash: hash,
			result:      result,
		}
		results = append(results, result)
		changed = true
		if idx.store != nil {
			key := cache.Key{
				RelativePath:  file.RelativePath,
				ModTime:       modTime,
				Size:          file.Size,
				ParserVersion: cache.DefaultParserVersion,
				QueryHash:     cache.ContentHash(queryBytes),
				ContentHash:   hash,
			}
			if putErr := idx.store.Put(key, result); putErr != nil {
				warnings.add(fmt.Sprintf("cache put %q: %v", file.RelativePath, putErr))
			}
		}
	}

	if len(next) != len(idx.files) {
		changed = true
	}
	idx.files = next
	warningList := warnings.list()
	if idx.snapshotLoadWarning != "" {
		warningList = append(warningList, idx.snapshotLoadWarning)
		idx.snapshotLoadWarning = ""
	}
	idx.warnings = warningList
	idx.lastRefresh = idx.now()
	return refreshOutcome{
		results:  results,
		warnings: warningList,
		changed:  changed,
		scanned:  true,
	}, nil
}

func unsupportedIndexFileError(path string) error {
	lang, err := languages.DetectLanguage(path)
	if err != nil {
		return err
	}
	if parser.LanguageGrammar(lang) == nil {
		return &parser.UnsupportedParserLanguageError{Language: lang}
	}
	return nil
}
