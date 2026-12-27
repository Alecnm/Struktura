# Parity Baselines

These files are static, checked-in fixtures used by the `parity` build-tag test
suite in `pkg/repomap`.

## Purpose

Each baseline directory corresponds to one snapshot in `testdata/parity/repos/`.
Parity tests load the baseline and compare Go output with tolerance-based
assertions.

## `report.json` format

Each `report.json` uses the following schema:

| Field | Type | Required | Description |
|---|---|---|---|
| `python_repomapper_version` | string | Yes | Python RepoMapper version used during baseline generation |
| `snapshot` | string | Yes | Snapshot slug matching `repos/<slug>` |
| `token_limit` | int | Yes | Token budget used for generation |
| `token_count` | int | Yes | Baseline rendered token count |
| `files` | array | Yes | Ranked files (`path`, `rank`) |
| `files[].path` | string | Yes | Snapshot-relative file path |
| `files[].rank` | float | Yes | Rank score |
| `map_text` | string | No | Optional rendered map text |

## `map.txt` format

`map.txt` is raw rendered map text emitted by RepoMapper for the same snapshot
with `--token-limit 4096`.

## Python RepoMapper version

Validated baseline regeneration script target:

- `pdavis68/RepoMapper` CLI version: `0.1.0`

## Regeneration

Use:

```bash
./scripts/update_parity_baselines.sh
```

The script uses a local Python RepoMapper checkout and its Python API to emit
normalized `report.json` + `map.txt` fixtures. It fails fast if the checkout is
missing or if the detected project version is not `0.1.0`.

Set the checkout location with `REPOMAPPER_ROOT`:

- `REPOMAPPER_ROOT=/path/to/RepoMapper`
- `PYTHON_BIN=/path/to/python` (optional, defaults to the checkout's
  `.venv/bin/python` or `python3`)
