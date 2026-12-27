# Architecture

Struktura is a deterministic repository-context pipeline. It discovers source
files, parses them with tree-sitter, extracts tags and references, builds a
symbol graph, ranks files and symbols, and renders token-bounded output. A
reusable `repomap.Index` keeps parsed results and graph snapshots between
queries.

## Pipeline

```text
repository root
  -> pkg/discovery     walk files, apply ignore dirs, containment and size caps
  -> pkg/parser        tree-sitter parse and embedded query extraction
  -> pkg/languages     language resolver, grammars, and query assets
  -> pkg/graph         symbol/reference graph, imports, type/interface resolution
  -> pkg/rank          deterministic ranking with chat/changed/git boosts
  -> pkg/treecontext   source context extraction with line windows
  -> pkg/render        token-bounded map and query rendering
  -> pkg/token/budget  cl100k-compatible token accounting
```

`pkg/model` defines the canonical request/response and tag contracts shared by
all stages.

## Query Levels

- **Level 0** — `GenerateRepoMap`: token-bounded repository orientation map.
- **Level 1** — `Neighborhood` / `NeighborhoodWithRequest`: callers, callees,
  and dependencies with one or two hops.
- **Level 2** — `SymbolBody` / `FileOutline`: exact definition ranges and file
  outlines.
- **Search** — tokenized BM25 lexical search, deterministic local vector
  search, and `hybrid` fusion.
- **Context** — `BuildContext`: token-budgeted cross-file context packages with
  signature/outline/body detail levels, neighborhood hints, and related tests.
- **Impact** — `ImpactAnalysis`: reverse caller impact up to two hops plus
  related test files.
- **Precision** — optional `.struktura/precision.json` sidecar with exact
  reference edges from an LSP/SCIP bridge or the bundled Go exporter.

## Index Lifecycle

`repomap.NewIndex` owns parsed file state, compiled queries, an immutable graph
snapshot, and optional persistent storage:

- `CacheDir` stores a parse cache and an atomic index snapshot under
  `index-snapshots/`.
- `RefreshTTL` reuses the current snapshot within the TTL; zero TTL refreshes
  on every query.
- `Invalidate()` forces rediscovery on the next query.
- `Refresh(ctx)` refreshes and persists immediately.
- `RefreshPaths(ctx, paths)` refreshes only the requested files.
- `Close()` releases resources; methods are safe for concurrent use.

## Safety Boundaries

- File paths are canonicalized and checked with `pkg/containment` to stay under
  the configured repository root, including symlink resolution.
- Per-file reads default to a 1 MiB cap (`MaxFileSize` overrides it).
- Unsupported files and oversized files are skipped with summarized warnings.
- The library makes no network or model calls; vector search is local and
  deterministic.

## Executables

- `cmd/repomapper` wraps the library map and query APIs.
- `cmd/struktura-precision-export` writes Go precision sidecars and merges
  external LSP/SCIP bridge JSON.
- MCP server binaries live in the dedicated Struktura-mcp repository; see
  [`mcp-architecture.md`](mcp-architecture.md).
