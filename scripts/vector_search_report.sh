#!/usr/bin/env sh

set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="$(CDPATH= cd -- "${SCRIPT_DIR}/.." && pwd)"
FIXTURE_DIR="${REPO_ROOT}/scripts/testdata/vector-search/repo"
QUERIES_FILE="${REPO_ROOT}/scripts/testdata/vector-search/queries.tsv"
RESULTS_DIR="${REPO_ROOT}/bench-out"
TIMESTAMP="$(date -u +%Y-%m-%dT%H%M%SZ)"
OUTFILE="${RESULTS_DIR}/${TIMESTAMP}-vector-search.txt"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "${TMPDIR}"' EXIT HUP INT TERM

cd "${REPO_ROOT}"
go build -o "${TMPDIR}/repomapper" ./cmd/repomapper

ROWS="${TMPDIR}/rows.tsv"
: > "${ROWS}"

TAB="$(printf '\t')"
while IFS="${TAB}" read -r query expected || [ -n "${query:-}" ]; do
  [ -n "${query:-}" ] || continue
  if [ "${query}" = "query" ]; then
    continue
  fi
  id="$(printf '%s' "${query}" | tr ' ' '_')"
  lex_out="${TMPDIR}/${id}.lexical.out"
  vec_out="${TMPDIR}/${id}.vector.out"
  vec_out2="${TMPDIR}/${id}.vector2.out"
  "${TMPDIR}/repomapper" search --root "${FIXTURE_DIR}" --query "${query}" --token-budget 4096 \
    > "${lex_out}" 2> "${TMPDIR}/${id}.lexical.err"
  "${TMPDIR}/repomapper" search --root "${FIXTURE_DIR}" --query "${query}" --mode vector --token-budget 4096 \
    > "${vec_out}" 2> "${TMPDIR}/${id}.vector.err"
  "${TMPDIR}/repomapper" search --root "${FIXTURE_DIR}" --query "${query}" --mode vector --token-budget 4096 \
    > "${vec_out2}" 2> "${TMPDIR}/${id}.vector2.err"

  lex_count="$(awk '/^(file|symbol)[[:space:]]/{n++} END{print n+0}' "${lex_out}")"
  vec_count="$(awk '/^(file|symbol)[[:space:]]/{n++} END{print n+0}' "${vec_out}")"
  top="$(head -n 1 "${vec_out}" | tr '\t' '|')"
  if grep -Fq "${expected}" "${vec_out}"; then
    expected_hit="yes"
  else
    expected_hit="no"
  fi
  if cmp -s "${vec_out}" "${vec_out2}"; then
    repeatable="yes"
  else
    repeatable="no"
  fi
  vec_hash="$(sha256sum "${vec_out}" | awk '{print $1}')"
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
    "${query}" "${lex_count}" "${vec_count}" "${expected_hit}" "${repeatable}" "${vec_hash}" "${expected}" "${top}" >> "${ROWS}"
done < "${QUERIES_FILE}"

REPORT="${TMPDIR}/report.txt"
{
  echo "Struktura vector search fixture report"
  echo "Date (UTC): ${TIMESTAMP}"
  echo "Fixture: scripts/testdata/vector-search/repo"
  echo "Queries: scripts/testdata/vector-search/queries.tsv"
  echo "Commands:"
  echo "  lexical: repomapper search --root <fixture> --query <q> --token-budget 4096"
  echo "  vector:  repomapper search --root <fixture> --query <q> --mode vector --token-budget 4096"
  echo ""
  printf '%-18s %10s %8s %8s %10s %10s  %s\n' "Query" "Lexical" "Vector" "Expected" "Repeatable" "VectorHash" "Top vector result"
  printf '%-18s %10s %8s %8s %10s %10s  %s\n' "-----" "-------" "------" "--------" "----------" "----------" "-----------------"
  while IFS="${TAB}" read -r query lex_count vec_count expected_hit repeatable vec_hash expected top; do
    printf '%-18s %10s %8s %8s %10s %10s  %s\n' "${query}" "${lex_count}" "${vec_count}" "${expected_hit}" "${repeatable}" "${vec_hash}" "${top}"
  done < "${ROWS}"
  echo ""
  echo "Vector search benchmarks (go-medium fixture, benchtime=1s):"
  go test ./pkg/repomap -run '^$' -bench 'SearchSymbolsVector|IndexSearchSymbolsVector' -benchmem -benchtime=1s
} > "${REPORT}"

mkdir -p "${RESULTS_DIR}"
cp "${REPORT}" "${OUTFILE}"
cat "${OUTFILE}"
printf '\nResults saved to: %s\n' "${OUTFILE}"
