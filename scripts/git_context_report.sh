#!/usr/bin/env sh

set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
REPO_ROOT="$(CDPATH= cd -- "${SCRIPT_DIR}/.." && pwd)"
FIXTURE_DIR="${REPO_ROOT}/scripts/testdata/task-set/repo"
RESULTS_DIR="${REPO_ROOT}/bench-out"
TIMESTAMP="$(date -u +%Y-%m-%dT%H%M%SZ)"
OUTFILE="${RESULTS_DIR}/${TIMESTAMP}-git-context.txt"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "${TMPDIR}"' EXIT HUP INT TERM

cd "${REPO_ROOT}"
go build -o "${TMPDIR}/repomapper" ./cmd/repomapper

run_map() {
  out="$1"
  shift
  "${TMPDIR}/repomapper" map --root "${FIXTURE_DIR}" --token-limit 512 "$@" \
    > "${out}.map" 2> "${out}.err"
}

run_map "${TMPDIR}/map_base"
run_map "${TMPDIR}/map_changed" --changed-files core/render.go
run_map "${TMPDIR}/map_changed_repeat" --changed-files core/render.go

"${TMPDIR}/repomapper" neighbors \
  --root "${FIXTURE_DIR}" --target Render --hops 1 --token-budget 8192 \
  > "${TMPDIR}/neighbors_base.out" 2> "${TMPDIR}/neighbors_base.err"
"${TMPDIR}/repomapper" neighbors \
  --root "${FIXTURE_DIR}" --target Render --hops 1 --token-budget 8192 \
  --changed-files api/routes.go \
  > "${TMPDIR}/neighbors_changed.out" 2> "${TMPDIR}/neighbors_changed.err"
"${TMPDIR}/repomapper" neighbors \
  --root "${FIXTURE_DIR}" --target Render --hops 1 --token-budget 8192 \
  --changed-files api/routes.go \
  > "${TMPDIR}/neighbors_changed_repeat.out" 2> "${TMPDIR}/neighbors_changed_repeat.err"

GIT_SKIP="no"
if command -v git >/dev/null 2>&1; then
  git_root="${TMPDIR}/git-fixture"
  cp -R "${FIXTURE_DIR}" "${git_root}"
  git -C "${git_root}" init -q
  git -C "${git_root}" config user.email "test@example.com"
  git -C "${git_root}" config user.name "Test"
  git -C "${git_root}" add .
  git -C "${git_root}" commit -qm "fixture baseline"
  printf '\n// working-tree edit\n' >> "${git_root}/api/routes.go"

  "${TMPDIR}/repomapper" map --root "${git_root}" --token-limit 512 --git-changed \
    > "${TMPDIR}/map_git.map" 2> "${TMPDIR}/map_git.err"
  "${TMPDIR}/repomapper" map --root "${git_root}" --token-limit 512 --changed-files api/routes.go \
    > "${TMPDIR}/map_git_explicit.map" 2> "${TMPDIR}/map_git_explicit.err"

  git_report_fixture="$(sha256sum "${TMPDIR}/map_git.map" | awk '{print $1}')"
  git_explicit_hash="$(sha256sum "${TMPDIR}/map_git_explicit.map" | awk '{print $1}')"
  if cmp -s "${TMPDIR}/map_git.map" "${TMPDIR}/map_git_explicit.map"; then
    git_parity="yes"
  else
    git_parity="no"
  fi
else
  GIT_SKIP="yes"
  git_report_fixture="n/a"
  git_explicit_hash="n/a"
  git_parity="n/a"
fi

map_base_hash="$(sha256sum "${TMPDIR}/map_base.map" | awk '{print $1}')"
map_changed_hash="$(sha256sum "${TMPDIR}/map_changed.map" | awk '{print $1}')"
map_changed_repeat_hash="$(sha256sum "${TMPDIR}/map_changed_repeat.map" | awk '{print $1}')"
if cmp -s "${TMPDIR}/map_base.map" "${TMPDIR}/map_changed.map"; then
  map_differs="no"
else
  map_differs="yes"
fi
if cmp -s "${TMPDIR}/map_changed.map" "${TMPDIR}/map_changed_repeat.map"; then
  map_repeatable="yes"
else
  map_repeatable="no"
fi

neighbors_changed_hash="$(sha256sum "${TMPDIR}/neighbors_changed.out" | awk '{print $1}')"
neighbors_repeat_hash="$(sha256sum "${TMPDIR}/neighbors_changed_repeat.out" | awk '{print $1}')"
if cmp -s "${TMPDIR}/neighbors_changed.out" "${TMPDIR}/neighbors_changed_repeat.out"; then
  neighbors_repeatable="yes"
else
  neighbors_repeatable="no"
fi

REPORT="${TMPDIR}/report.txt"
{
  echo "Struktura git-aware context fixture report"
  echo "Date (UTC): ${TIMESTAMP}"
  echo "Fixture: scripts/testdata/task-set/repo"
  echo "Commands:"
  echo "  map base:    repomapper map --root <fixture> --token-limit 512"
  echo "  map changed: repomapper map --root <fixture> --token-limit 512 --changed-files core/render.go"
  echo "  neighbors:   repomapper neighbors --root <fixture> --target Render --hops 1 --token-budget 8192 [--changed-files api/routes.go]"
  echo "  git copy:    copy fixture, git init/commit, edit api/routes.go, map --git-changed"
  echo ""
  echo "Map measurements:"
  echo "  base:          $(wc -c < "${TMPDIR}/map_base.map" | tr -d '[:space:]') bytes, $(sha256sum "${TMPDIR}/map_base.map" | awk '{print $1}')"
  echo "  changed:       $(wc -c < "${TMPDIR}/map_changed.map" | tr -d '[:space:]') bytes, ${map_changed_hash}"
  echo "  changed twice: ${map_changed_repeat_hash}"
  echo "  differs from baseline: ${map_differs}"
  echo "  repeatable output:     ${map_repeatable}"
  echo "  base stderr:    $(tail -n 1 "${TMPDIR}/map_base.err")"
  echo "  changed stderr: $(tail -n 1 "${TMPDIR}/map_changed.err")"
  echo ""
  echo "Neighborhood measurements (Render, one hop):"
  echo "  base callers:"
  sed 's/^/    /' "${TMPDIR}/neighbors_base.out"
  echo "  changed (api/routes.go) callers:"
  sed 's/^/    /' "${TMPDIR}/neighbors_changed.out"
  echo "  repeatable output:     ${neighbors_repeatable}"
  echo "  changed hash:          ${neighbors_changed_hash}"
  echo "  changed repeat hash:   ${neighbors_repeat_hash}"
  echo ""
  echo "Git working-tree detection parity (edited api/routes.go):"
  echo "  git available:         $([ "${GIT_SKIP}" = "no" ] && echo yes || echo no)"
  echo "  git_changed map hash:  ${git_report_fixture}"
  echo "  explicit map hash:     ${git_explicit_hash}"
  echo "  outputs match:         ${git_parity}"
} > "${REPORT}"

mkdir -p "${RESULTS_DIR}"
cp "${REPORT}" "${OUTFILE}"
cat "${OUTFILE}"
printf '\nResults saved to: %s\n' "${OUTFILE}"
