#!/usr/bin/env sh

set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="$(CDPATH= cd -- "${SCRIPT_DIR}/.." && pwd)"
FIXTURE_DIR="${REPO_ROOT}/scripts/testdata/precision-gate/repo"
TASKS_FILE="${REPO_ROOT}/scripts/testdata/precision-gate/tasks.tsv"
RESULTS_DIR="${REPO_ROOT}/bench-out"
TIMESTAMP="$(date -u +%Y-%m-%dT%H%M%SZ)"
OUTFILE="${RESULTS_DIR}/${TIMESTAMP}-precision-gate.txt"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "${TMPDIR}"' EXIT HUP INT TERM

cd "${REPO_ROOT}"

go build -o "${TMPDIR}/repomapper" ./cmd/repomapper

ROWS="${TMPDIR}/rows.tsv"
: > "${ROWS}"

TAB="$(printf '\t')"

while IFS="${TAB}" read -r task_id target_file expected_callers || [ -n "${task_id:-}" ]; do
  [ -n "${task_id:-}" ] || continue
  if [ "${task_id}" = "task_id" ]; then
    continue
  fi

  neighbors_out="${TMPDIR}/${task_id}.neighbors.out"
  neighbors_err="${TMPDIR}/${task_id}.neighbors.err"
  if ! "${TMPDIR}/repomapper" neighbors \
    --root "${FIXTURE_DIR}" \
    --target "${target_file}" \
    --hops 1 \
    --token-budget 8192 \
    > "${neighbors_out}" 2> "${neighbors_err}"; then
    cat "${neighbors_err}" >&2
    exit 1
  fi

  expected="${TMPDIR}/${task_id}.expected"
  actual_raw="${TMPDIR}/${task_id}.actual.raw"
  actual="${TMPDIR}/${task_id}.actual"
  : > "${actual_raw}"

  printf '%s\n' "${expected_callers}" | tr ',' '\n' | sed '/^$/d' | LC_ALL=C sort -u > "${expected}"

  while IFS="${TAB}" read -r direction location symbol weight hops || [ -n "${direction:-}" ]; do
    [ -n "${direction:-}" ] || continue
    if [ "${direction}" != "caller" ]; then
      continue
    fi
    printf '%s\n' "${location%:*}" >> "${actual_raw}"
  done < "${neighbors_out}"
  LC_ALL=C sort -u "${actual_raw}" > "${actual}"

  expected_count="$(wc -l < "${expected}" | tr -d '[:space:]')"
  actual_count="$(wc -l < "${actual}" | tr -d '[:space:]')"
  tp="$(comm -12 "${expected}" "${actual}" | wc -l | tr -d '[:space:]')"
  fp="$(comm -13 "${expected}" "${actual}" | wc -l | tr -d '[:space:]')"
  fn="$(comm -23 "${expected}" "${actual}" | wc -l | tr -d '[:space:]')"
  unexpected="$(comm -13 "${expected}" "${actual}" | paste -sd, -)"

  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
    "${task_id}" "${expected_count}" "${actual_count}" "${tp}" "${fp}" "${fn}" "${unexpected}" >> "${ROWS}"
done < "${TASKS_FILE}"

REPORT="${TMPDIR}/report.txt"
awk -F '\t' '
BEGIN {
  print "Precision gate: Level 1 caller precision on labeled multi-language fixture"
  print "Fixture: scripts/testdata/precision-gate/repo"
  print "Tasks: scripts/testdata/precision-gate/tasks.tsv"
  print "Metric definitions:"
  print "  expected = labeled true caller files for the target file"
  print "  returned = unique caller files from one-hop repomapper neighbors"
  print "  true_positives = returned caller files in expected"
  print "  false_positives = returned caller files not in expected"
  print "  false_negatives = expected caller files not returned"
  print ""
  printf "%-18s %8s %8s %6s %6s %6s  %s\n", "Task", "Expected", "Returned", "TP", "FP", "FN", "Unexpected callers"
  printf "%-18s %8s %8s %6s %6s %6s  %s\n", "----", "--------", "--------", "---", "---", "---", "------------------"
}
{
  task = $1; expected = $2 + 0; returned = $3 + 0; tp = $4 + 0; fp = $5 + 0; fn = $6 + 0; unexpected = $7
  printf "%-18s %8d %8d %6d %6d %6d  %s\n", task, expected, returned, tp, fp, fn, unexpected
  total_expected += expected
  total_returned += returned
  total_tp += tp
  total_fp += fp
  total_fn += fn
}
END {
  print ""
  printf "%-18s %8d %8d %6d %6d %6d\n", "TOTAL", total_expected, total_returned, total_tp, total_fp, total_fn
  precision = 0.0
  recall = 0.0
  if (total_tp + total_fp > 0) {
    precision = total_tp * 100.0 / (total_tp + total_fp)
  }
  if (total_tp + total_fn > 0) {
    recall = total_tp * 100.0 / (total_tp + total_fn)
  }
  printf "\nPrecision: %.1f%% (%d/%d returned caller files are true)\n", precision, total_tp, total_tp + total_fp
  printf "Recall: %.1f%% (%d/%d expected caller files returned)\n", recall, total_tp, total_tp + total_fn
}
' "${ROWS}" > "${REPORT}"

mkdir -p "${RESULTS_DIR}"
cp "${REPORT}" "${OUTFILE}"
cat "${OUTFILE}"
printf '\nResults saved to: %s\n' "${OUTFILE}"
