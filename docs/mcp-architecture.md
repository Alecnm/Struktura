# MCP Integration

Struktura is a transport-agnostic library and CLI. MCP delivery is owned by the
dedicated [Struktura-mcp](https://github.com/Alecnm/Struktura-mcp) repository.

That repository provides:

- `struktura-mcp` — local stdio server.
- `struktura-mcp-http` — remote Streamable HTTP server at `/mcp` with bearer
  authentication and canonical allowed-root containment.
- One shared `internal/adapter` implementation that pins a tagged
  `github.com/alecnm/struktura` release in `go.mod` and translates MCP calls
  into deterministic `pkg/repomap`/`pkg/model` calls.

The server does not call AI models and does not hold model credentials. The MCP
host/model loop decides which tools to call and interprets the returned
token-bounded structured context.

The earlier in-repository MCP staging adapters were removed in `v0.3.0`; all
MCP code, deployment assets, and usage documentation live in the Struktura-mcp
repository.
