# Struktura

Struktura is a deterministic Go library and CLI for repository mapping and
repository-context queries in LLM workflows.

It parses source repositories with tree-sitter, builds a symbol and reference
graph, ranks files, renders token-bounded repository maps, and provides
reusable Level 1 (neighborhood) and Level 2 (symbol body) query APIs.

Struktura contains no LLM calls and holds no model credentials. It returns
deterministic structured context for whichever tool or model loop consumes it.

## Installation

### Prebuilt binaries

Tagged releases (`v*`) publish tar.gz archives for Linux and macOS on amd64
and arm64, and for Windows on amd64. Download the archive for your platform
from the [GitHub Releases](https://github.com/Alecnm/Struktura/releases) page,
verify it against `checksums.txt`, and place `repomapper` and
`struktura-precision-export` on your `PATH`.

### `go install`

With Go 1.24.3 or newer:

```bash
go install github.com/alecnm/struktura/cmd/repomapper@latest
go install github.com/alecnm/struktura/cmd/struktura-precision-export@latest
```

Make sure `$(go env GOPATH)/bin` is on your `PATH`.

### Build from source

```bash
git clone https://github.com/Alecnm/Struktura.git
cd Struktura
go build -o repomapper ./cmd/repomapper
```

Verify the installed build metadata:

```bash
./repomapper --version
```

`go install` and release archives embed the module or tag version; local source
builds report `dev` (or the module pseudo-version) with VCS metadata when
available. Release builds are produced by `.github/workflows/release.yml` with
`-ldflags -X` overrides for the tag version, commit, and UTC build date.

## Features

- Tree-sitter parsing for Arduino, C, C++, C#, D, Dart, Elisp, Elixir, Elm, Go,
  HCL, Java, JavaScript, JSON, Kotlin, Lua, Markdown, OCaml, PHP, Python, QL,
  Ruby, Rust, Scala, Solidity, Swift, TOML, TypeScript, Vue single-file
  components, YAML, and Blade templates.
- Deterministic token-bounded repository maps with chat/mentioned/changed/git
  ranking boosts.
- Reusable `repomap.Index` with parse caches, atomic persistent snapshots,
  TTL-based refresh, incremental `RefreshPaths`, and bounded memory behavior.
- Level 1 neighborhood queries (callers/callees/dependencies), Level 2 symbol
  body extraction, and `file_outline` definitions with line ranges.
- Tokenized BM25 lexical search, deterministic local vector search, and
  `hybrid` fusion.
- `BuildContext` cross-file context packages and `ImpactAnalysis` reverse-caller
  queries with related test discovery.
- Optional precision sidecar (`.struktura/precision.json`) with exact edges from
  an LSP/SCIP bridge or the bundled Go exporter.
- Git-aware changed-file detection and explicit changed/chat file hints.
- Path containment, symlink resolution, and a default 1 MiB per-file read cap.

## Project Structure

- `pkg/model`: canonical domain contracts shared by core mapping stages.
- `pkg/repomap`: map generation, index, queries, context, precision, and watch
  APIs.
- `pkg/parser`, `pkg/languages`, `pkg/graph`, `pkg/rank`, `pkg/render`,
  `pkg/token`, `pkg/budget`, `pkg/treecontext`, `pkg/cache`, `pkg/containment`:
  the mapping pipeline and supporting packages.
- `cmd/repomapper`: thin CLI over the library.
- `cmd/struktura-precision-export`: Go precision sidecar exporter.
- `internal/version`: build metadata reporting for executables.
- `scripts/`: benchmark, precision-gate, parity-baseline, and query-sync
  helpers.
- `docs/`: architecture notes and the MCP integration pointer.
- `testdata/parity`: checked-in Python-parity fixtures.

See [`docs/architecture.md`](docs/architecture.md) for the pipeline and package
boundaries.

## Model Boundaries

The `pkg/model` package is the source of truth for canonical map contracts:

- Discovery produces file-path level inputs consumed by later stages.
- Parser emits canonical `Tag` values using normalized kinds (`def`/`ref`).
- Graph and rank stages consume `Tag` and produce `RankedTag` entries.
- Render and token-budget stages consume `MapResult` and `FileReport`
  diagnostics.

These contracts are intentionally transport-agnostic and reusable across CLI,
library, and MCP wiring.

## MCP Server

MCP delivery lives in the dedicated
[Struktura-mcp](https://github.com/Alecnm/Struktura-mcp) repository, which
provides local stdio (`struktura-mcp`) and remote Streamable HTTP
(`struktura-mcp-http`) servers over the same library and tool contracts. See
[`docs/mcp-architecture.md`](docs/mcp-architecture.md) for a short overview and
link.

## In-Memory Query Index

`repomap.NewIndex` creates a reusable index for repeated Level 1 and Level 2
queries. It caches compiled tree-sitter queries and parsed file tags, refreshes
only changed files, and keeps the same response shapes as the stateless query
functions. `IndexOptions` supports `MaxFileSize`, `QueryOverrideDir`,
`IgnoreDirs`, `CacheDir`, `RefreshTTL`, `Tokenizer`, `PrecisionIndexPath`,
`SemanticProvider`, and `WatchInterval`. Index methods are safe for concurrent
use: cache refresh is serialized while response assembly runs outside the index
lock.

When `CacheDir` is set, `Index` also persists an atomic graph/tag/warnings
snapshot under `CacheDir/index-snapshots/`, so a later process reuses unchanged
tags and the persisted graph without reparsing. `RefreshTTL` makes repeated
queries skip discovery within the TTL; `idx.Invalidate()` forces the next query
to rediscover, and `idx.Refresh(ctx)` refreshes and persists the snapshot
immediately. Default zero TTL refreshes on every query so edits stay visible.

```go
idx, err := repomap.NewIndex(root, repomap.IndexOptions{
	CacheDir:   ".repomapper-cache",
	RefreshTTL: 30 * time.Second,
})
if err != nil {
	return err
}
defer idx.Close()

neighbors, err := idx.Neighborhood(ctx, "Encode", 1, 4096)
if err != nil {
	return err
}
matches, err := idx.SearchSymbols(ctx, "Encode", 4096, false)
vectorMatches, err := idx.SearchSymbolsWithMode(ctx, "encode service", 4096, false, model.SearchModeVector)
outline, err := idx.FileOutline(ctx, "encoder.go", 4096)
idx.Invalidate() // next query rediscovers
body, err := idx.SymbolBody(ctx, "encoder.go", "Encode", 0)
```

`NeighborhoodWithRequest` and `Index.NeighborhoodWithRequest` accept
`ChatFiles`, `ChangedFiles`, and `GitChanged` hints; changed files are detected
from local git working-tree status when requested, merged with explicit paths,
and used to boost edge weights. `GenerateRepoMap` accepts the same changed-file
inputs and returns the resolved list in `Report.ChangedFiles` and
`MapResult.ChangedFiles`.

The stateless `Neighborhood`, `NeighborhoodWithRequest`, `SymbolBody`,
`SymbolBodyWithRequest`, `SearchSymbols`, `SearchSymbolsWithRequest`,
`FileOutline`, and `FileOutlineWithRequest` functions remain available for
one-shot calls.

`Index.BuildContext(ctx, model.BuildContextRequest{...})` assembles a
token-budgeted cross-file context package around explicit targets and/or a
query with `signature`, `outline`, or `body` detail levels, neighborhood hints,
and related tests. `Index.ImpactAnalysis(ctx, model.ImpactAnalysisRequest{...})`
returns reverse callers up to two hops plus related test files within a token
budget. `Index.FileCount()` and `Index.FootprintBytes()` expose a deterministic
heuristic of indexed size for pool eviction and operational metrics.

`IndexOptions.CacheMaxBytes` and `Input.CacheMaxBytes` bound the per-file disk
cache (zero uses the 512 MiB default, negative disables pruning). Cache entries
are pruned oldest-first after writes; index refreshes batch persistent cache
reads concurrently. `WatchOptions.MaxChangedPaths` bounds watcher refresh
batches (default 200, deferred paths are processed on later polls).

## CLI

`cmd/repomapper` exposes the mapping and query levels as thin library wrappers:

```bash
go build ./cmd/repomapper
./repomapper map --root .
./repomapper neighbors --root . --target Encode --hops 1 --token-budget 4096
./repomapper search --root . --query Encode --token-budget 4096
./repomapper outline --root . --file encoder.go --token-budget 4096
./repomapper symbol --root . --file encoder.go --symbol Encode --max-lines 80
```

`map` accepts `--query-override-dir`, `--cache-dir`, repeatable
`--ignore-dir`, `--changed-files`, `--git-changed`, `--workers`, and
`--max-line-length` flags. `--max-line-length N` skips files with any line
longer than N bytes (useful for minified bundles; default 0 disables the
check). `--workers` sets concurrent file parsing workers (0 uses NumCPU,
1 is sequential; output is deterministic). `neighbors`
accepts `--max-file-size`, `--query-override-dir`, `--cache-dir`, repeatable
`--ignore-dir`, `--chat-files`, `--changed-files`, and `--git-changed` flags;
`search` accepts `--include-references`, `--mode lexical|vector`,
`--max-file-size`, `--query-override-dir`, `--cache-dir`, and repeatable
`--ignore-dir` flags; `outline` and `symbol` accept `--max-file-size` and
`--query-override-dir`. Vector search is opt-in and local/deterministic; default
lexical search is unchanged.

Changed-file workflow examples:

```bash
# Boost local working-tree edits detected from git
./repomapper map --root . --git-changed
./repomapper neighbors --root . --target Target --git-changed
# Explicit hints work without git and merge deterministically with git changes
./repomapper map --root . --changed-files core/render.go
./repomapper neighbors --root . --target Render --changed-files api/routes.go --chat-files api/handlers.go
```

Example for large repositories with dependency/workspace directories:

```bash
./repomapper map --root ../project --ignore-dir vendor --ignore-dir node_modules
./repomapper neighbors --root ../project --target TenantCache --ignore-dir vendor
./repomapper neighbors --root ../project --target app/Models/Order.php:Order --hops 1
```

`neighbors --target` accepts a file path, a symbol name, or a
`repo-relative-file:Symbol` form to select one definition when symbols are
duplicated across files.

Unsupported-language warnings are summarized by extension by default. Use
`repomapper map --verbose` to print detailed per-file warnings.

## Language Support

Grammar-backed languages supported by the parser:

Arduino, C, C++, C#, D, Dart, Elisp, Elixir, Elm, Go, HCL, Java, JavaScript,
JSON, Kotlin, Lua, Markdown, OCaml, PHP, Python, QL, Ruby, Rust, Scala,
Solidity, Swift, TOML, TypeScript, Vue single-file components, YAML, and Blade
templates (`.blade.php`).

Vue extraction includes component/template references, `<script>`/
`<script setup>` symbols, `defineProps`/`defineEmits` definitions (typed
literals, interfaces/type aliases, and runtime object/array forms), and
template expression references (`{{ }}`, `:prop`, `@event`, `v-if`, `v-for`,
`v-model`, and related directive expressions). Blade extraction includes
component definitions/references, `@include`/`@extends`/`@component`/
`@livewire` dependencies, echo expressions, inline `@php(...)`, and
`@php...@endphp` blocks; `@verbatim` regions are ignored. Inertia Vue pages use
the same Vue extraction path. Config/document languages extract definition keys
and document sections: JSON object keys, YAML mapping keys (for example
`package.yaml`/CI configs), TOML table/key definitions, and Markdown headings.
Lexical search deprioritizes auxiliary docs/config files unless the query
explicitly mentions docs/config terms, so they do not displace code symbols on
ordinary workflow questions.
Language coverage was expanded from real-corpus unsupported-file reports; see
[`docs/language-coverage.md`](docs/language-coverage.md).

The resolver recognizes only grammar-backed languages. Parsing uses the
maintained `github.com/alexaandru/go-tree-sitter-bare` binding with pinned
`github.com/alexaandru/go-sitter-forest` grammar modules. Every advertised
language compiles its embedded query and parses a minimal fixture in the parser
test suite. Unsupported extensions are skipped with summarized warnings; use
`repomapper map --verbose` for detailed per-file warnings.

## Precision Sidecar

`repomap.Index` can merge exact reference edges from an external precision
source (an LSP/SCIP bridge or the bundled Go exporter) through
`<root>/.struktura/precision.json` or `IndexOptions.PrecisionIndexPath`.
Neighborhood items from precision edges carry `confidence: "exact"`;
tree-sitter-derived edges remain `confidence: "inferred"`. Impact items carry
`confidence: "exact"`, `"inferred"`, or `"mixed"` across contributing edges,
and context items surface surviving neighbor confidence.

The Go exporter writes `.struktura/precision.json` with exact local/package
function calls plus conservative method calls:

```bash
go run ./cmd/struktura-precision-export -root /path/to/go-module
```

Use repeatable `-import <file>` to merge external precision data, or `-skip-go`
to only normalize/merge imports. `-import` auto-detects:

- Native Struktura precision JSON (`{"version":"1","references":[...]}`), a
  JSON array of reference records, or JSONL reference records.
- SCIP JSON (`documents[].occurrences[]`): definition occurrences populate the
  symbol table and reference occurrences resolve to their definition files and
  line numbers.
- LSIF JSONL: document/range/contains edges with `definition`/`reference`/
  `next` links and `item` result edges; symbol names are recovered from target
  definition lines.

## Offline Embedding Provider

`pkg/repomap` includes `FileEmbeddingProvider`, a file-backed
`SemanticSearchProvider` that serves precomputed vectors with no network access
at query time. Load an embeddings file with
`LoadFileEmbeddingProvider(path, embedder)`; a nil embedder uses the built-in
deterministic `HashQueryEmbedder`. Supply a custom `QueryEmbedder` when vectors
were generated by an external/local model.

```json
{
  "version": "1",
  "dimensions": 256,
  "entries": [
    {
      "file": "billing/charge.go",
      "symbol": "ChargeCustomer",
      "line": 3,
      "kind": "symbol",
      "tag_kind": "def",
      "vector": [0.0, 0.1]
    }
  ]
}
```

Hybrid search (`mode: "hybrid"`) fuses BM25 lexical results, local
deterministic vector similarity, and the provider's candidates; provider
failures degrade to warnings.

## Query Assets

Sync external `*-tags.scm` files into embedded query assets used by `pkg/languages`:

```bash
./scripts/sync_queries.sh <source-queries-dir>
```

Optional paths:

```bash
./scripts/sync_queries.sh <source-queries-dir> <dest-query-dir>
```

The source directory should contain `tree-sitter-language-pack` and/or
`tree-sitter-languages` subdirectories. The script normalizes names (for
example, `c_sharp-tags.scm` -> `csharp.scm`) and writes to
`pkg/languages/queries`.

## Parity Test Suite

Run the Python-parity regression suite (build-tag isolated):

```bash
go test -tags parity ./pkg/repomap/
```

All checked-in snapshots (`go-large`, `go-medium`, `go-small`, `multi-lang`)
run without skips. Go top-level `const`/`var` definitions and JavaScript
function extraction are included so file inclusion matches the baselines.

Regenerate checked-in Python baselines against a local Python RepoMapper
checkout (set `REPOMAPPER_ROOT`):

```bash
REPOMAPPER_ROOT=/path/to/RepoMapper ./scripts/update_parity_baselines.sh
```

Parity assertions use tolerant structural thresholds:

- File inclusion overlap: **>= 95%**
- Rank ordering trend (Spearman ρ): **>= 0.60**
- Token count proximity: **within ±45%**

## Benchmarks

Benchmark numbers are hardware- and environment-specific; treat them as
indicative baselines, not SLA guarantees.

### Warm query index

Measured with `./scripts/bench.sh` (`BENCHTIME=10s`) on the `go-medium`
fixture:

| Benchmark | ns/op | B/op | allocs/op |
|-----------|------:|-----:|----------:|
| ColdCache | 30958365 | 2012964 | 20964 |
| NeighborhoodSymbolTarget | 15061682 | 608079 | 5917 |
| SymbolBody | 7484663 | 23626 | 289 |
| IndexNeighborhoodSymbolTarget | 235614 | 36026 | 256 |
| IndexSymbolBody | 75296 | 10336 | 139 |
| IndexNeighborhoodParallel | 182615 | 36045 | 256 |
| IndexSymbolBodyParallel | 30401 | 10336 | 139 |
| SearchSymbols | 12920564 | 580039 | 5696 |
| IndexSearchSymbols | 196525 | 43972 | 474 |
| FileOutline | 7099643 | 20398 | 241 |
| IndexFileOutline | 49092 | 6576 | 89 |

Warm `Index` queries are sub-millisecond on the fixture (for example
`Neighborhood` ~0.18-0.24 ms and `SymbolBody` ~0.075 ms). The first cold query
through a new index is about 12.7 ms. Stateless one-shot calls compile queries
and parse per call.

### Task-set comparison

`./scripts/bench_tasks.sh` compares raw recursive grep plus file reads against
the `neighbors` + `symbol` workflow on the fixture in
`scripts/testdata/task-set/repo`. `bytes_read` and `tokens` count tool output
returned to the agent using the cl100k_base tokenizer with the sampling
threshold of 4096 used by `repomap`.

| Workflow | Tool calls | Bytes read | Tokens |
|----------|-----------:|-----------:|-------:|
| Raw `grep` + file reads | 15 | 5548 | 1235 |
| repomapper (`neighbors` + `symbol`) | 6 | 1181 | 362 |

repomapper uses **60.0% fewer tool calls**, **78.7% fewer bytes read**, and
**70.7% fewer tokens** on this task set.

### Precision gate

`./scripts/precision_gate.sh` measures Level 1 caller precision on the labeled
fixture in `scripts/testdata/precision-gate/repo`: Go, Python, JavaScript,
TypeScript, PHP, Java, C#, Kotlin, and Rust files with duplicate symbol names
across packages/modules, qualified calls, import-based calls, interface
implementations, and same-package method names.

Current fixture: 36 tasks, 49 expected callers, **100.0% precision** (49/49)
and **100.0% recall**.

### Vector search fixture

`./scripts/vector_search_report.sh` measures lexical whole-query gaps against
opt-in deterministic local vector search on
`scripts/testdata/vector-search/repo`, including multi-word and typo queries
with repeatable output hashes.

### Git-aware context fixture

`./scripts/git_context_report.sh` measures changed-file boosts on
`scripts/testdata/task-set/repo`, including parity between `--git-changed` on
a temporary git copy and explicit `--changed-files`.

### Re-run benchmarks

Benchmark wrappers write timestamped output to `bench-out/`:

```bash
./scripts/bench.sh
./scripts/bench_tasks.sh
./scripts/precision_gate.sh
./scripts/vector_search_report.sh
./scripts/git_context_report.sh
```

Or run Go benchmarks directly:

```bash
go test -bench . -benchmem -benchtime 10s ./pkg/repomap/
```

## Validation and CI

`.github/workflows/ci.yml` runs the validation gates on pull requests and pushes
to `main`. Reproduce them locally with:

```bash
go test -race ./... -count=1
go test -tags parity ./pkg/repomap/ -count=1
./scripts/precision_gate.sh
go build ./...
go vet ./...
gofmt -l ./cmd ./internal ./pkg ./scripts
git diff --check
```

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md). Report security issues privately as
described in [`SECURITY.md`](SECURITY.md).

## License

MIT. See [`LICENSE`](LICENSE).
