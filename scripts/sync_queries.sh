#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SOURCE_ROOT="${1:-}"
DEST_DIR="${2:-$ROOT_DIR/pkg/languages/queries}"

if [[ -z "$SOURCE_ROOT" ]]; then
  cat >&2 <<'EOF'
Usage: ./scripts/sync_queries.sh <source-queries-dir> [dest-query-dir]

Expected source layout:
  <source-queries-dir>/tree-sitter-language-pack/
  <source-queries-dir>/tree-sitter-languages/
EOF
  exit 1
fi

PACK_DIR="$SOURCE_ROOT/tree-sitter-language-pack"
LANG_DIR="$SOURCE_ROOT/tree-sitter-languages"

if [[ ! -d "$PACK_DIR" && ! -d "$LANG_DIR" ]]; then
  echo "No source query directories found under: $SOURCE_ROOT" >&2
  exit 1
fi

mkdir -p "$DEST_DIR"

normalize_lang() {
  local lang="$1"
  case "$lang" in
    c_sharp) echo "csharp" ;;
    commonlisp) echo "commonlisp" ;;
    ocaml_interface) echo "ocaml_interface" ;;
    *) echo "$lang" ;;
  esac
}

copy_queries_from_dir() {
  local src_dir="$1"
  [[ -d "$src_dir" ]] || return 0

  while IFS= read -r file; do
    local base lang normalized dest
    base="$(basename "$file")"
    lang="${base%-tags.scm}"
    normalized="$(normalize_lang "$lang")"
    dest="$DEST_DIR/$normalized.scm"
    cp "$file" "$dest"
  done < <(find "$src_dir" -maxdepth 1 -type f -name '*-tags.scm' | sort)
}

# Load broad set first, then let tree-sitter-languages override duplicates.
copy_queries_from_dir "$PACK_DIR"
copy_queries_from_dir "$LANG_DIR"

count="$(find "$DEST_DIR" -maxdepth 1 -type f -name '*.scm' | wc -l | tr -d ' ')"
echo "Synced $count query files into $DEST_DIR"
