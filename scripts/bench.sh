#!/usr/bin/env sh

set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
RESULTS_DIR="${REPO_ROOT}/bench-out"
BENCHTIME="${BENCHTIME:-10s}"
TIMESTAMP="$(date -u +%Y-%m-%dT%H%M%SZ)"
OUTFILE="${RESULTS_DIR}/${TIMESTAMP}.txt"

mkdir -p "${RESULTS_DIR}"

printf 'Running benchmarks (benchtime=%s)...\n' "${BENCHTIME}"
cd "${REPO_ROOT}"

go test \
  -bench . \
  -benchmem \
  -benchtime "${BENCHTIME}" \
  ./pkg/repomap/ 2>&1 | tee "${OUTFILE}"

printf '\nResults saved to: %s\n' "${OUTFILE}"
printf '\nSummary:\n'
grep -E '^Benchmark' "${OUTFILE}" || true
