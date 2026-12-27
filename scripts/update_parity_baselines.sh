#!/usr/bin/env bash
# Python RepoMapper version validated against: 0.1.0 (pdavis68/RepoMapper)
#
# The upstream RepoMapper standalone CLI does not expose `--output json`, so
# this script uses RepoMap's Python API to generate report.json and map.txt
# artifacts deterministically.
#
# Important parity note: Python RepoMapper bypasses nx.pagerank when chat_files
# is empty. To exercise the same ranking algorithm path used by Struktura, this
# script passes all discovered files as chat_files (uniform personalization).

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPOS_DIR="${REPO_ROOT}/testdata/parity/repos"
BASELINES_DIR="${REPO_ROOT}/testdata/parity/baselines"
TOKEN_LIMIT=4096
REQUIRED_VERSION="0.1.0"
REPOMAPPER_ROOT="${REPOMAPPER_ROOT:-}"
DEFAULT_VENV_PYTHON="${REPOMAPPER_ROOT}/.venv/bin/python"
if [[ -n "${PYTHON_BIN:-}" ]]; then
	PYTHON_BIN="${PYTHON_BIN}"
elif [[ -x "${DEFAULT_VENV_PYTHON}" ]]; then
	PYTHON_BIN="${DEFAULT_VENV_PYTHON}"
else
	PYTHON_BIN="python3"
fi
PYTHONHASHSEED="${PYTHONHASHSEED:-0}"

if [[ -z "${REPOMAPPER_ROOT}" ]]; then
	printf '%s\n' "Error: set REPOMAPPER_ROOT to a Python RepoMapper checkout." >&2
	exit 1
fi

if [[ ! -d "${REPOMAPPER_ROOT}" ]]; then
	printf '%s\n' "Error: RepoMapper root not found at '${REPOMAPPER_ROOT}' (set REPOMAPPER_ROOT)." >&2
	exit 1
fi

if [[ ! -f "${REPOMAPPER_ROOT}/repomap_class.py" || ! -f "${REPOMAPPER_ROOT}/pyproject.toml" ]]; then
	printf '%s\n' "Error: '${REPOMAPPER_ROOT}' does not look like a valid RepoMapper checkout." >&2
	exit 1
fi

if ! command -v "${PYTHON_BIN}" >/dev/null 2>&1; then
	printf '%s\n' "Error: Python interpreter '${PYTHON_BIN}' not found on PATH." >&2
	exit 1
fi

actual_version="$(${PYTHON_BIN} - <<'PY' "${REPOMAPPER_ROOT}"
from pathlib import Path
import sys

repo = Path(sys.argv[1])
pyproject = repo / "pyproject.toml"
with pyproject.open("rb") as f:
    data = __import__("tomllib").load(f)
print(data.get("project", {}).get("version", ""))
PY
)"

if [[ "${actual_version}" != "${REQUIRED_VERSION}" ]]; then
	printf '%s\n' "Error: expected repomapper ${REQUIRED_VERSION}, got '${actual_version}'" >&2
	exit 1
fi

if ! ${PYTHON_BIN} - <<'PY' "${REPOMAPPER_ROOT}"
import importlib
import importlib.metadata as md
import inspect
import sys

repo_root = sys.argv[1]
sys.path.insert(0, repo_root)

required_modules = ["networkx", "numpy", "scipy", "grep_ast"]
missing = []
for module_name in required_modules:
    try:
        importlib.import_module(module_name)
    except Exception as err:  # pragma: no cover - preflight diagnostic path
        missing.append(f"{module_name}: {type(err).__name__}: {err}")

if missing:
    print("Error: baseline generation requires Python deps: networkx, numpy, scipy, grep_ast", file=sys.stderr)
    for line in missing:
        print(f"  - {line}", file=sys.stderr)
    sys.exit(1)

from grep_ast import TreeContext
import networkx as nx

format_sig = inspect.signature(TreeContext.format)
if len(format_sig.parameters) != 1:
    print(
        "Error: incompatible grep_ast TreeContext.format signature; expected format(self). "
        f"Detected: {format_sig}",
        file=sys.stderr,
    )
    sys.exit(1)

# Validate that pagerank actually executes with the installed numeric stack.
graph = nx.DiGraph()
graph.add_edge("a", "b")
graph.add_edge("b", "a")
try:
    ranks = nx.pagerank(graph, alpha=0.85)
except Exception as err:  # pragma: no cover - preflight diagnostic path
    print(f"Error: nx.pagerank execution failed: {type(err).__name__}: {err}", file=sys.stderr)
    sys.exit(1)

if not ranks or any(value <= 0 for value in ranks.values()):
    print(f"Error: nx.pagerank returned invalid ranks: {ranks}", file=sys.stderr)
    sys.exit(1)

versions = {
    "networkx": md.version("networkx"),
    "numpy": md.version("numpy"),
    "scipy": md.version("scipy"),
    "grep-ast": md.version("grep-ast"),
}
print(
    "Baseline env check passed "
    + " ".join(f"{name}={version}" for name, version in sorted(versions.items()))
)
PY
then
	exit 1
fi

for snapshot_dir in "${REPOS_DIR}"/*/; do
	name="$(basename "${snapshot_dir}")"
	out_dir="${BASELINES_DIR}/${name}"
	mkdir -p "${out_dir}"

	PYTHONHASHSEED="${PYTHONHASHSEED}" ${PYTHON_BIN} - <<'PY' "${REPOMAPPER_ROOT}" "${snapshot_dir}" "${out_dir}" "${TOKEN_LIMIT}" "${REQUIRED_VERSION}" "${name}"
import json
import os
import sys
from pathlib import Path

repomapper_root = Path(sys.argv[1]).resolve()
snapshot_dir = Path(sys.argv[2]).resolve()
out_dir = Path(sys.argv[3]).resolve()
token_limit = int(sys.argv[4])
version = sys.argv[5]
snapshot = sys.argv[6]

sys.path.insert(0, str(repomapper_root))
os.chdir(repomapper_root)

from repomap_class import RepoMap
from utils import count_tokens, read_text


def token_counter(text: str) -> int:
    return count_tokens(text, "gpt-4")


def discover_files(root: Path) -> list[str]:
    files: list[str] = []
    for cur, dirs, names in os.walk(root):
        dirs[:] = sorted(
            d for d in dirs if not d.startswith(".") and d not in {"node_modules", "__pycache__", "venv", "env"}
        )
        for name in sorted(names):
            if name.startswith("."):
                continue
            files.append(str(Path(cur) / name))
    return files


output_handlers = {
    "info": lambda *args, **kwargs: None,
    "warning": lambda *args, **kwargs: None,
    "error": lambda *args, **kwargs: None,
}

other_files = discover_files(snapshot_dir)
repo_map = RepoMap(
    map_tokens=token_limit,
    root=str(snapshot_dir),
    token_counter_func=token_counter,
    file_reader_func=read_text,
    output_handler_funcs=output_handlers,
    verbose=False,
)

chat_files = list(other_files)

map_text, _ = repo_map.get_repo_map(chat_files=chat_files, other_files=other_files)
if map_text is None:
    map_text = ""

ranked_tags, _ = repo_map.get_ranked_tags(chat_fnames=chat_files, other_fnames=other_files)
seen: set[str] = set()
files = []
for rank, tag in ranked_tags:
    if not tag.rel_fname or tag.rel_fname in seen:
        continue
    seen.add(tag.rel_fname)
    files.append({"path": tag.rel_fname, "rank": float(rank)})

files.sort(key=lambda entry: (-entry["rank"], entry["path"]))

payload = {
    "python_repomapper_version": version,
    "snapshot": snapshot,
    "token_limit": token_limit,
    "token_count": int(count_tokens(map_text, "gpt-4")),
    "files": files,
    "map_text": map_text,
}

out_dir.mkdir(parents=True, exist_ok=True)
(out_dir / "report.json").write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
(out_dir / "map.txt").write_text(map_text, encoding="utf-8")
PY

	printf '%s\n' "Updated baseline: ${name}"
done

printf '%s\n' "All baselines updated. Run: go test -tags parity ./pkg/repomap/"
