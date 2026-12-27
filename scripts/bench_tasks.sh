#!/usr/bin/env sh

set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="$(CDPATH= cd -- "${SCRIPT_DIR}/.." && pwd)"
FIXTURE_DIR="${REPO_ROOT}/scripts/testdata/task-set/repo"
TASKS_FILE="${REPO_ROOT}/scripts/testdata/task-set/tasks.tsv"
RESULTS_DIR="${REPO_ROOT}/bench-out"
TIMESTAMP="$(date -u +%Y-%m-%dT%H%M%SZ)"
OUTFILE="${RESULTS_DIR}/${TIMESTAMP}-task-set.txt"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "${TMPDIR}"' EXIT HUP INT TERM

cd "${REPO_ROOT}"

go build -o "${TMPDIR}/repomapper" ./cmd/repomapper
go build -o "${TMPDIR}/tokencount" ./scripts/token_count.go

ROWS="${TMPDIR}/rows.tsv"
: > "${ROWS}"

TAB="$(printf '\t')"

while IFS="${TAB}" read -r task_id symbol file expected_callers || [ -n "${task_id:-}" ]; do
  [ -n "${task_id:-}" ] || continue
  if [ "${task_id}" = "task_id" ]; then
    continue
  fi

  # Raw baseline: one recursive grep for the symbol, then one full file read
  # for every matched .go file.
  raw_stream="${TMPDIR}/${task_id}.raw.txt"
  raw_grep="${TMPDIR}/${task_id}.grep.txt"
  : > "${raw_stream}"

  pattern="(^|[^A-Za-z0-9_])${symbol}([^A-Za-z0-9_]|$)"
  raw_grep_err="${TMPDIR}/${task_id}.grep.err"
  if ! (cd "${FIXTURE_DIR}" && LC_ALL=C grep -R -n --include='*.go' -E "${pattern}" .) \
    > "${raw_grep}" 2> "${raw_grep_err}"; then
    cat "${raw_grep_err}" >&2
    printf 'bench_tasks: raw grep found no matches for %s\n' "${symbol}" >&2
    exit 1
  fi
  LC_ALL=C sort "${raw_grep}" -o "${raw_grep}"

  raw_calls=1
  cat "${raw_grep}" >> "${raw_stream}"
  if [ -s "${raw_grep_err}" ]; then
    cat "${raw_grep_err}" >> "${raw_stream}"
  fi

  matched_files="$(cut -d: -f1 "${raw_grep}" | LC_ALL=C sort -u)"
  for rel in ${matched_files}; do
    full="${FIXTURE_DIR}/${rel}"
    if [ ! -f "${full}" ]; then
      printf 'bench_tasks: grep matched missing file %s\n' "${rel}" >&2
      exit 1
    fi
    cat "${full}" >> "${raw_stream}"
    raw_calls=$((raw_calls + 1))
  done

  # Validate that the raw grep output contains every expected caller.
  old_ifs="${IFS}"
  IFS=,
  for caller in ${expected_callers}; do
    if ! grep -Fq -- "${caller}" "${raw_grep}"; then
      printf 'bench_tasks: raw grep for %s missed caller %s\n' "${symbol}" "${caller}" >&2
      exit 1
    fi
  done
  IFS="${old_ifs}"

  # repomapper workflow: one neighborhood query and one symbol-body query.
  repo_stream="${TMPDIR}/${task_id}.repomapper.txt"
  neighbors_out="${TMPDIR}/${task_id}.neighbors.out"
  neighbors_err="${TMPDIR}/${task_id}.neighbors.err"
  symbol_out="${TMPDIR}/${task_id}.symbol.out"
  symbol_err="${TMPDIR}/${task_id}.symbol.err"
  : > "${repo_stream}"

  if ! "${TMPDIR}/repomapper" neighbors \
    --root "${FIXTURE_DIR}" \
    --target "${symbol}" \
    --hops 1 \
    --token-budget 8192 \
    > "${neighbors_out}" 2> "${neighbors_err}"; then
    cat "${neighbors_err}" >&2
    exit 1
  fi
  cat "${neighbors_out}" "${neighbors_err}" >> "${repo_stream}"

  IFS=,
  for caller in ${expected_callers}; do
    if ! grep -Fq -- "${caller}" "${neighbors_out}"; then
      printf 'bench_tasks: neighbors for %s missed caller %s\n' "${symbol}" "${caller}" >&2
      exit 1
    fi
  done
  IFS="${old_ifs}"

  if ! "${TMPDIR}/repomapper" symbol \
    --root "${FIXTURE_DIR}" \
    --file "${file}" \
    --symbol "${symbol}" \
    --max-lines 200 \
    > "${symbol_out}" 2> "${symbol_err}"; then
    cat "${symbol_err}" >&2
    exit 1
  fi
  cat "${symbol_out}" "${symbol_err}" >> "${repo_stream}"

  if ! grep -Fq -- "func ${symbol}(" "${symbol_out}"; then
    printf 'bench_tasks: symbol query for %s missed its definition\n' "${symbol}" >&2
    exit 1
  fi
  repo_calls=2

  raw_bytes="$(wc -c < "${raw_stream}" | tr -d '[:space:]')"
  raw_tokens="$("${TMPDIR}/tokencount" < "${raw_stream}")"
  repo_bytes="$(wc -c < "${repo_stream}" | tr -d '[:space:]')"
  repo_tokens="$("${TMPDIR}/tokencount" < "${repo_stream}")"

  printf '%s\t%s\t%s\t%s\t%s\n' \
    "${task_id}" "raw_grep" "${raw_calls}" "${raw_bytes}" "${raw_tokens}" >> "${ROWS}"
  printf '%s\t%s\t%s\t%s\t%s\n' \
    "${task_id}" "repomapper" "${repo_calls}" "${repo_bytes}" "${repo_tokens}" >> "${ROWS}"
done < "${TASKS_FILE}"

REPORT="${TMPDIR}/report.txt"
awk -F '\t' '
BEGIN {
  print "Task-set benchmark: raw grep + file reads vs repomapper"
  print "Fixture: scripts/testdata/task-set/repo"
  print "Tasks: scripts/testdata/task-set/tasks.tsv"
  print "Tokenizer: cl100k_base via pkg/token (sampling threshold 4096)"
  print "Metric definitions:"
  print "  tool_calls = process invocations in the simulated workflow"
  print "  bytes_read = bytes of tool output returned to the agent"
  print "  tokens = cl100k token count of all tool output returned to the agent"
  print "Workflows:"
  print "  raw_grep = one recursive grep --include=*.go, then cat for each matched file"
  print "  repomapper = neighbors (1 hop, 8192 token budget) + symbol (max-lines 200)"
  print ""
  printf "%-20s %-12s %10s %12s %10s\n", "Task", "Workflow", "Tool calls", "Bytes read", "Tokens"
  printf "%-20s %-12s %10s %12s %10s\n", "----", "--------", "----------", "----------", "------"
  raw_calls = 0; raw_bytes = 0; raw_tokens = 0
  repo_calls = 0; repo_bytes = 0; repo_tokens = 0
}
{
  task = $1; workflow = $2; calls = $3 + 0; bytes = $4 + 0; tokens = $5 + 0
  printf "%-20s %-12s %10d %12d %10d\n", task, workflow, calls, bytes, tokens
  if (workflow == "raw_grep") {
    raw_calls += calls; raw_bytes += bytes; raw_tokens += tokens
  } else {
    repo_calls += calls; repo_bytes += bytes; repo_tokens += tokens
  }
}
END {
  print ""
  printf "%-20s %-12s %10d %12d %10d\n", "TOTAL", "raw_grep", raw_calls, raw_bytes, raw_tokens
  printf "%-20s %-12s %10d %12d %10d\n", "TOTAL", "repomapper", repo_calls, repo_bytes, repo_tokens
  print ""
  if (raw_calls > 0 && raw_bytes > 0 && raw_tokens > 0) {
    printf "Comparison: repomapper uses %.1f%% fewer tool calls, %.1f%% fewer bytes read, and %.1f%% fewer tokens.\n", \
      (raw_calls - repo_calls) * 100.0 / raw_calls, \
      (raw_bytes - repo_bytes) * 100.0 / raw_bytes, \
      (raw_tokens - repo_tokens) * 100.0 / raw_tokens
  }
}
' "${ROWS}" > "${REPORT}"

mkdir -p "${RESULTS_DIR}"
cp "${REPORT}" "${OUTFILE}"
cat "${OUTFILE}"
printf '\nResults saved to: %s\n' "${OUTFILE}"
