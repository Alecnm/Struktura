# Contributing

Thanks for helping improve Struktura.

## Development setup

- Go 1.25 or newer.
- A C compiler is required for the tree-sitter bindings during tests and
  builds.

## Before opening a pull request

Run the same checks as CI from the repository root:

```bash
gofmt -l ./cmd ./internal ./pkg ./scripts
go test -race ./... -count=1
go test -tags parity ./pkg/repomap/ -count=1
./scripts/precision_gate.sh
go build ./...
go vet ./...
git diff --check
```

`gofmt -l` should print nothing. `scripts/precision_gate.sh` writes a
timestamped report under `bench-out/` (ignored by Git).

## Language coverage and evaluation

- Language additions are gated on real-corpus unsupported-file reports. Use
  the MCP repository's `go run ./scripts/langreport -corpus <external-corpus>`
  report and record the decision in `docs/language-coverage.md`; add coverage
  only when corpus evidence is material by count and workflow task relevance.
- Keep advertised language fixtures and resolver tests updated when adding a
  grammar or query.

## Code style

- Keep packages focused and behavior deterministic.
- Wrap errors with context using `fmt.Errorf("...: %w", err)`.
- Use table-driven tests with `t.Run` and `t.TempDir` where practical.
- Do not add network calls, model calls, or model credentials to the library.
- Keep parsing, discovery, graph, ranking, token budgeting, rendering,
  containment, and query behavior in the library packages; CLI and MCP adapters
  stay thin.

## Reporting issues

Include the Go version, platform, a minimal reproduction (command or Go test),
and the expected versus actual output. For security issues, use the private
process in [`SECURITY.md`](SECURITY.md).
