#!/usr/bin/env bash
# Selftest for the lint-before-push hook; oracle: Team A lead brief, 10 Dec 2026,
# plan v5, rule 4, cases (a)-(j) and failure/wiring requirements.
# Lead clarification Q1 A: allow = exactly 0; block = any non-zero, NOT only 1.
# Run: bash scripts/hooks/pre-push-lint-changed.selftest.sh
# Real git repos/history and hook processes; fake heavy/golangci-lint/make only.
# NO-DELETE on failure: every scratch repo, fixture and receipt is retained on
# any non-zero exit and the folder's path is printed, so a failure can be examined.
# A run that exits 0 removes the one temporary folder it created itself.
# Set TMPDIR to place the temporary folder (and retained failure evidence)
# elsewhere; any shape works — slash-terminated (the macOS default), symlinked
# or plain (#2256).
set -u

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
LINT_SRC="$HERE/pre-push-lint-changed"
WRAPPER_SRC="$HERE/pre-push"
LEDGER_SRC="$HERE/pre-push-ledger-check"
GIT_BIN="$(command -v git)"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/omnipus-lint-hook-selftest.XXXXXX")" || exit 99
# The default macOS TMPDIR ends in a slash and /var is a symlink, so the raw
# mktemp path ('/var/…/T//omnipus-lint-hook-selftest.XXXX') is NOT the path the
# fake linter's `cd … && pwd -P` returns ('/private/var/…/T/omnipus-…'): the
# controls' SELFTEST_WORK comparison mismatched and failed every control with
# exit 99 (#2256). Canonicalize once, here, so every path below compares equal
# — with a slash-terminated, symlinked or plain TMPDIR alike.
TMP="$(cd "$TMP" && pwd -P)" || exit 99
ZERO=0000000000000000000000000000000000000000
PASS_COUNT=0
FAIL_COUNT=0
HARNESS_ERRORS=0
# #2252: a passing run removes the temporary folder this
# run created itself; any other exit keeps it and prints its path (NO-DELETE
# above), so a failure can still be examined.
cleanup_selftest_tmp() {
  status=$?
  if [[ "$status" -eq 0 ]]; then
    rm -rf -- "$TMP"
  else
    printf '[selftest] artifacts retained: %s\n' "$TMP"
  fi
}
trap cleanup_selftest_tmp EXIT

# Isolate scratch repos from the caller's git environment and global hook config.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_CONFIG_COUNT GIT_CONFIG_PARAMETERS
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0
export LC_ALL=C
mkdir -p "$TMP/system-bin" "$TMP/empty-template"
for utility in bash git dirname basename mktemp mkdir cp chmod grep sort uniq tr cut sed awk xargs wc cat readlink realpath tee env touch find head tail date seq; do
  if utility_path="$(command -v "$utility")"; then
    ln -s "$utility_path" "$TMP/system-bin/$utility"
  else
    printf 'HARNESS ERROR: required standard utility missing: %s\n' "$utility" >&2
    exit 99
  fi
done

# These are process-edge doubles, not replacements for either hook under test.
# Full argv, cwd, normalized package targets and heavy ancestry are observable.
cat > "$TMP/fake-tool" <<'FAKE'
#!/usr/bin/env bash
set -u
tool="${0##*/}"
printf '%s' "$tool" >> "$SELFTEST_TRACE/calls.tsv"
printf '\t%s' "$@" >> "$SELFTEST_TRACE/calls.tsv"
printf '\n' >> "$SELFTEST_TRACE/calls.tsv"
case "$tool" in
  heavy)
    if [[ "$SELFTEST_HEAVY_EXIT" -ne 0 ]]; then
      printf 'heavy: SELFTEST_RUNNER_FAILURE\n' >&2
      exit "$SELFTEST_HEAVY_EXIT"
    fi
    SELFTEST_IN_HEAVY=1 "$@"
    exit "$?"
    ;;
  golangci-lint)
    case "${1:-}" in
      version|--version)
        printf 'probe\n' >> "$SELFTEST_TRACE/version-probes"
        if [[ " $* " == *' --short '* ]]; then
          printf '%s\n' "$SELFTEST_VERSION"
        else
          printf 'golangci-lint has version %s built with go1.24.0\n' "$SELFTEST_VERSION"
        fi
        exit 0
        ;;
      run) ;;
      *) printf 'HARNESS ERROR: unexpected golangci-lint argv\n' >&2; exit 99 ;;
    esac
    printf '%s\n' "${SELFTEST_IN_HEAVY:-0}" >> "$SELFTEST_TRACE/run-ancestry"
    printf '%s\n' "$PWD" >> "$SELFTEST_TRACE/run-cwd"
    printf '%s\n' "$*" >> "$SELFTEST_TRACE/run-argv"
    shift
    packages=()
    tags=''
    next=''
    for arg in "$@"; do
      if [[ -n "$next" ]]; then
        [[ "$next" != tags ]] || tags="$arg"
        next=''
        continue
      fi
      case "$arg" in
        --build-tags=*) tags="${arg#*=}" ;;
        --build-tags) next=tags ;;
        --timeout|--config|-c|--concurrency|-j|--max-issues-per-linter|--max-same-issues) next=ignore ;;
        -*) ;;
        *) packages+=("$arg") ;;
      esac
    done
    printf '%s\n' "$tags" >> "$SELFTEST_TRACE/run-tags"
    if [[ ${#packages[@]} -eq 0 ]]; then packages=(.); fi
    first=''
    for package in "${packages[@]}"; do
      if [[ -d "$package" ]]; then
        absolute="$(cd "$package" && pwd -P)"
        case "$absolute" in
          "$SELFTEST_WORK") normalized=. ;;
          "$SELFTEST_WORK"/*) normalized="${absolute#"$SELFTEST_WORK"/}" ;;
          *) normalized="OUTSIDE:$absolute" ;;
        esac
      else
        # Keep non-directory patterns visible: ./... must never look like alpha.
        normalized="$package"
      fi
      printf '%s\n' "$normalized" >> "$SELFTEST_TRACE/run-targets"
      if [[ -z "$first" ]]; then first="$normalized"; fi
    done
    # SELFTEST_GOLANGCI_PKG_EXIT: per-package exit overrides for this run
    # call, as comma-separated 'package=code' entries matched against the
    # first normalized package of the call (e.g. 'pkg/beta=1,pkg/gamma=137').
    # An unset variable or no matching entry leaves SELFTEST_GOLANGCI_EXIT
    # in force. heavy propagates the code, so a non-zero code here is
    # indistinguishable from a runner failure at the hook, by design.
    run_exit="$SELFTEST_GOLANGCI_EXIT"
    if [[ -n "${SELFTEST_GOLANGCI_PKG_EXIT:-}" ]]; then
      entry=''
      for entry in ${SELFTEST_GOLANGCI_PKG_EXIT//,/ }; do
        if [[ "$first" == "${entry%%=*}" ]]; then
          run_exit="${entry#*=}"
        fi
      done
    fi
    if [[ "$run_exit" -ne 0 ]]; then
      printf '%s/fixture.go:1: SELFTEST_GOLANGCI_FINDING\n' "$first" >&2
      exit "$run_exit"
    fi
    printf 'SELFTEST_GOLANGCI_OK\n'
    ;;
  make)
    version_check=0
    tool_check=0
    for arg in "$@"; do
      case "$arg" in
        golangci-lint-version-check) version_check=1 ;;
        lint-tool-error-status) tool_check=1 ;;
      esac
    done
    if [[ "$version_check" -eq 0 && "$tool_check" -eq 0 ]]; then
      printf 'HARNESS ERROR: fake make only supports the two specified targets\n' >&2
      exit 99
    fi
    if [[ "$version_check" -eq 1 ]]; then
      if ! command -v golangci-lint >/dev/null 2>&1; then
        printf 'ERROR: golangci-lint not found on PATH\n' >&2
        exit 1
      fi
      found="$(golangci-lint version --short)"
      if [[ "$found" != 2.15.0 ]]; then
        printf 'ERROR: golangci-lint version mismatch; found %s; wanted 2.15.0\n' "$found" >&2
        exit 1
      fi
    fi
    if [[ "$tool_check" -eq 1 ]]; then
      printf 'target\n' >> "$SELFTEST_TRACE/tool-error-targets"
      if [[ "$SELFTEST_MAKE_EXIT" -ne 0 ]]; then
        printf 'lint-tool-error-status: SELFTEST_TOOL_ERROR_FINDING\n' >&2
        exit "$SELFTEST_MAKE_EXIT"
      fi
      printf 'SELFTEST_TOOL_ERROR_OK\n'
    fi
    ;;
esac
FAKE
chmod +x "$TMP/fake-tool"

fail_assert() { printf 'ASSERTION FAILED: %s\n' "$*" >&2; exit 1; }

require_source() {
  if [[ ! -f "$1" ]]; then
    printf 'BLOCKED: %s not implemented -- required by lead brief plan v5, rule 4\n' "${1##*/}" >&2
    exit 1
  fi
}

make_tool_path() {
  # Missing tools get a NEW profile, never a deletion or a fallback to host PATH.
  local profile="$1" omit="${2:-none}"
  mkdir -p "$CASE_DIR/$profile"
  ln -s "$TMP/fake-tool" "$CASE_DIR/$profile/make"
  if [[ "$omit" != heavy ]]; then ln -s "$TMP/fake-tool" "$CASE_DIR/$profile/heavy"; fi
  if [[ "$omit" != linter ]]; then ln -s "$TMP/fake-tool" "$CASE_DIR/$profile/golangci-lint"; fi
  TEST_PATH="$CASE_DIR/$profile:$TMP/system-bin"
}

init_case() {
  WORK="$CASE_DIR/work"
  REMOTE="$CASE_DIR/remote with spaces.git"
  INPUT="$CASE_DIR/stdin"
  OUTPUT="$CASE_DIR/hook.out"
  export SELFTEST_TRACE="$CASE_DIR/trace" SELFTEST_WORK="$WORK"
  export SELFTEST_VERSION=2.15.0 SELFTEST_HEAVY_EXIT=0 SELFTEST_GOLANGCI_EXIT=0 SELFTEST_MAKE_EXIT=0
  unset SELFTEST_IN_HEAVY SELFTEST_GOLANGCI_PKG_EXIT GOLANGCI_LINT OMNIPUS_SKIP_LINT_HOOK
  mkdir -p "$SELFTEST_TRACE"
  "$GIT_BIN" init --bare -q --template="$TMP/empty-template" "$REMOTE"
  "$GIT_BIN" init -q --template="$TMP/empty-template" --initial-branch=release/v0.1.1 "$WORK"
  "$GIT_BIN" -C "$WORK" config user.name 'Daniel Piatkowski'
  "$GIT_BIN" -C "$WORK" config user.email '10800669+daniel-piatkowski-ai@users.noreply.github.com'
  "$GIT_BIN" -C "$WORK" config core.hooksPath "$WORK/.git/hooks"
  "$GIT_BIN" -C "$WORK" config commit.gpgsign false
  "$GIT_BIN" -C "$WORK" remote add origin "$REMOTE"
  mkdir -p "$WORK/pkg/alpha" "$WORK/pkg/beta" "$WORK/docs" "$WORK/.git/hooks"
  printf 'module selftest.invalid/lint-hook\n\ngo 1.24.0\n' > "$WORK/go.mod"
  printf 'package alpha\nconst Value = 1\n' > "$WORK/pkg/alpha/one.go"
  printf 'package beta\nconst Value = 1\n' > "$WORK/pkg/beta/one.go"
  printf 'fixture docs\n' > "$WORK/docs/guide.md"
  cp "$ROOT/Makefile" "$WORK/Makefile"
  cp "$ROOT/.golangci.yaml" "$WORK/.golangci.yaml"
  "$GIT_BIN" -C "$WORK" add .
  "$GIT_BIN" -C "$WORK" commit -qm fixture-base
  BASE="$("$GIT_BIN" -C "$WORK" rev-parse HEAD)"
  "$GIT_BIN" -C "$WORK" push -q origin HEAD:refs/heads/release/v0.1.1 HEAD:refs/heads/landing/existing
  "$GIT_BIN" -C "$WORK" checkout -qb landing/existing
  [[ "$("$GIT_BIN" -C "$WORK" rev-parse origin/release/v0.1.1)" == "$BASE" ]]
  printf 'SETUP: base=%s remote release and existing ref seeded\n' "$BASE"
  make_tool_path bin
}

commit_fixture() {
  "$GIT_BIN" -C "$WORK" add .
  "$GIT_BIN" -C "$WORK" commit -qm "$1"
  LOCAL="$("$GIT_BIN" -C "$WORK" rev-parse HEAD)"
}

change_alpha() {
  printf 'package alpha\nconst Value = 2\n' > "$WORK/pkg/alpha/one.go"
  commit_fixture alpha-change
}

existing_input() {
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$BASE" > "$INPUT"
}

capture_hook() {
  local hook="$1"
  if (cd "$WORK"; PATH="$TEST_PATH" bash "$hook" origin "$REMOTE" < "$INPUT") > "$OUTPUT" 2>&1; then
    ACTUAL=0
  else
    ACTUAL=$?
  fi
  printf '%s\n' "$ACTUAL" > "$CASE_DIR/hook.exit"
  printf 'HOOK: raw-exit=%s output=%s\n' "$ACTUAL" "$OUTPUT"
}

assert_exit() {
  case "$1" in
    allow) [[ "$ACTUAL" -eq 0 ]] || fail_assert "expected exit=0, actual=$ACTUAL; see $OUTPUT" ;;
    block) [[ "$ACTUAL" -ne 0 ]] || fail_assert "expected non-zero exit, actual=$ACTUAL; see $OUTPUT" ;;
  esac
}

assert_message() {
  grep -Fqi -- "$1" "$OUTPUT" || fail_assert "expected message fragment '$1'; see $OUTPUT"
}

assert_lines() {
  local file="$1" expected="$2" actual=0
  if [[ -f "$file" ]]; then actual="$(wc -l < "$file")"; fi
  [[ "$actual" -eq "$expected" ]] || fail_assert "$file: expected $expected lines, actual $actual"
}

assert_no_run() {
  assert_lines "$SELFTEST_TRACE/run-targets" 0
}

assert_no_checks() {
  assert_lines "$SELFTEST_TRACE/calls.tsv" 0
}

assert_checks() {
  local tag ancestry
  [[ -s "$SELFTEST_TRACE/version-probes" ]] || fail_assert 'no pinned-version probe observed'
  [[ -s "$SELFTEST_TRACE/tool-error-targets" ]] || fail_assert 'make lint-tool-error-status never ran'
  [[ -s "$SELFTEST_TRACE/run-targets" ]] || fail_assert 'golangci-lint run never ran'
  sort "$SELFTEST_TRACE/run-targets" > "$CASE_DIR/actual-targets"
  printf '%s\n' "$@" | sort > "$CASE_DIR/expected-targets"
  cmp -s "$CASE_DIR/expected-targets" "$CASE_DIR/actual-targets" || fail_assert 'lint target list differs (missing, duplicate, whole-tree or unrelated package)'
  while IFS= read -r tag; do
    [[ "$tag" == goolm,stdjson,s1seams ]] || fail_assert "CI build tags differ: '$tag'"
  done < "$SELFTEST_TRACE/run-tags"
  while IFS= read -r ancestry; do
    [[ "$ancestry" == 1 ]] || fail_assert 'golangci-lint run bypassed heavy'
  done < "$SELFTEST_TRACE/run-ancestry"
}

# A missing implementation is an explicit failing row, never an accidental cp/bash
# error that can satisfy a negative assertion. Fixtures are prepared before this guard.
case_a() {
  change_alpha; existing_input; require_source "$LINT_SRC"
  export SELFTEST_GOLANGCI_EXIT=1
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message pkg/alpha; assert_checks pkg/alpha
}

case_b() {
  change_alpha; existing_input; require_source "$LINT_SRC"
  capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha
}

case_c() {
  printf 'docs change\n' >> "$WORK/docs/guide.md"
  commit_fixture docs-only; existing_input
  make_tool_path no-instruments heavy
  # Separate profile with neither heavy nor linter, without deleting anything.
  mkdir -p "$CASE_DIR/docs-bin"
  ln -s "$TMP/fake-tool" "$CASE_DIR/docs-bin/make"
  TEST_PATH="$CASE_DIR/docs-bin:$TMP/system-bin"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks
}

case_d() {
  change_alpha; existing_input; make_tool_path no-heavy heavy
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit block; assert_message heavy; assert_no_run
}

case_e() {
  change_alpha; existing_input; require_source "$LINT_SRC"
  export SELFTEST_VERSION=2.14.0
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message version; assert_message 2.14.0; assert_message 2.15.0
  assert_no_run
}

case_f() {
  change_alpha; existing_input; require_source "$LINT_SRC"
  export SELFTEST_MAKE_EXIT=1
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message lint-tool-error-status
  assert_lines "$SELFTEST_TRACE/tool-error-targets" 1
}

case_g() {
  "$GIT_BIN" -C "$WORK" checkout -q release/v0.1.1
  printf 'package beta\nconst Value = 20\n' > "$WORK/pkg/beta/one.go"
  commit_fixture release-only-beta
  "$GIT_BIN" -C "$WORK" push -q origin HEAD:refs/heads/release/v0.1.1
  RELEASE_TIP="$LOCAL"
  "$GIT_BIN" -C "$WORK" checkout -qb landing/new "$BASE"
  change_alpha
  printf 'refs/heads/landing/new %s refs/heads/landing/new %s\n' "$LOCAL" "$ZERO" > "$INPUT"
  [[ "$("$GIT_BIN" -C "$WORK" merge-base "$LOCAL" origin/release/v0.1.1)" == "$BASE" ]]
  [[ "$RELEASE_TIP" != "$BASE" ]]
  # The hook must use the pushed SHA, not the current checkout's files or HEAD.
  "$GIT_BIN" -C "$WORK" checkout -q release/v0.1.1
  printf 'SETUP: divergent release=%s pushed=%s common-base=%s\n' "$RELEASE_TIP" "$LOCAL" "$BASE"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha
}

case_h() {
  printf '(delete) %s refs/heads/landing/existing %s\n' "$ZERO" "$BASE" > "$INPUT"
  mkdir -p "$CASE_DIR/delete-bin"
  ln -s "$TMP/fake-tool" "$CASE_DIR/delete-bin/make"
  TEST_PATH="$CASE_DIR/delete-bin:$TMP/system-bin"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_no_checks
}

case_i() {
  printf 'package alpha\nconst Other = 2\n' > "$WORK/pkg/alpha/two.go"
  change_alpha; existing_input; require_source "$LINT_SRC"
  capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha
  assert_lines "$SELFTEST_TRACE/run-targets" 1
}

install_wrapper_doubles() {
  require_source "$WRAPPER_SRC"
  cp "$WRAPPER_SRC" "$WORK/.git/hooks/pre-push"
  for child in pre-push-ledger-check pre-push-lint-changed; do
    cat > "$WORK/.git/hooks/$child" <<'CHILD'
#!/usr/bin/env bash
set -u
case "${0##*/}" in
  pre-push-ledger-check) name=ledger; status="$SELFTEST_LEDGER_EXIT" ;;
  pre-push-lint-changed) name=lint; status="$SELFTEST_CHILD_LINT_EXIT" ;;
  *) exit 99 ;;
esac
printf '%s\n' "$name" >> "$SELFTEST_TRACE/order"
printf '%s\n' "$@" > "$SELFTEST_TRACE/$name.args"
cat > "$SELFTEST_TRACE/$name.stdin"
if [[ "$status" -ne 0 ]]; then
  if [[ "$name" == ledger ]]; then printf 'SELFTEST_LEDGER_BLOCK\n' >&2
  else printf 'SELFTEST_LINT_BLOCK\n' >&2; fi
fi
exit "$status"
CHILD
    chmod +x "$WORK/.git/hooks/$child"
  done
  export SELFTEST_LEDGER_EXIT=0 SELFTEST_CHILD_LINT_EXIT=0
}

wrapper_input() {
  change_alpha; existing_input
  printf '(delete) %s refs/heads/work/old %s\n' "$ZERO" "$BASE" >> "$INPUT"
  printf '%s\n' origin "$REMOTE" > "$CASE_DIR/expected-args"
}

assert_child_input() {
  cmp -s "$INPUT" "$SELFTEST_TRACE/$1.stdin" || fail_assert "$1 did not receive byte-identical multi-line stdin"
  cmp -s "$CASE_DIR/expected-args" "$SELFTEST_TRACE/$1.args" || fail_assert "$1 did not receive both unchanged arguments"
}

assert_order() {
  printf '%s\n' "$@" > "$CASE_DIR/expected-order"
  cmp -s "$CASE_DIR/expected-order" "$SELFTEST_TRACE/order" || fail_assert 'wrapper child order/count differs'
}

case_j_ledger() {
  wrapper_input; install_wrapper_doubles
  export SELFTEST_LEDGER_EXIT=23
  capture_hook "$WORK/.git/hooks/pre-push"
  assert_exit block; assert_message SELFTEST_LEDGER_BLOCK
  assert_order ledger; assert_child_input ledger
  [[ ! -e "$SELFTEST_TRACE/lint.stdin" ]] || fail_assert 'lint ran after ledger rejected the push'
}

case_j_lint() {
  wrapper_input; install_wrapper_doubles
  export SELFTEST_CHILD_LINT_EXIT=31
  capture_hook "$WORK/.git/hooks/pre-push"
  assert_exit block; assert_message SELFTEST_LINT_BLOCK
  assert_order ledger lint; assert_child_input ledger; assert_child_input lint
}

case_j_allow() {
  wrapper_input; install_wrapper_doubles
  capture_hook "$WORK/.git/hooks/pre-push"
  assert_exit allow; assert_order ledger lint
  assert_child_input ledger; assert_child_input lint
}

case_j_stdin() {
  wrapper_input; install_wrapper_doubles
  capture_hook "$WORK/.git/hooks/pre-push"
  assert_exit allow; assert_child_input ledger; assert_child_input lint
  assert_lines "$SELFTEST_TRACE/ledger.stdin" 2
  assert_lines "$SELFTEST_TRACE/lint.stdin" 2
  assert_order ledger lint
}

case_wiring() {
  change_alpha
  require_source "$WRAPPER_SRC"; require_source "$LINT_SRC"; require_source "$LEDGER_SRC"
  cp "$WRAPPER_SRC" "$WORK/.git/hooks/pre-push"
  cp "$LINT_SRC" "$WORK/.git/hooks/pre-push-lint-changed"
  cp "$LEDGER_SRC" "$WORK/.git/hooks/pre-push-ledger-check"
  chmod +x "$WORK/.git/hooks/pre-push" "$WORK/.git/hooks/pre-push-lint-changed" "$WORK/.git/hooks/pre-push-ledger-check"
  [[ ! -e "$WORK/scripts/hooks" ]] || fail_assert 'fixture accidentally provides a source-tree hook fallback'
  export OMNIPUS_INTEGRATION_BRANCH=landing/existing OMNIPUS_SQUAD_ID=hook-selftest
  export OMNIPUS_COORDINATION_DIR="$CASE_DIR/coordination"
  mkdir -p "$OMNIPUS_COORDINATION_DIR"
  printf '' > "$OMNIPUS_COORDINATION_DIR/HOLDS.md"
  printf 'squad=hook-selftest branch=landing/existing taken-at=2026-12-10T18:21:00Z\n' > "$OMNIPUS_COORDINATION_DIR/LANDING-LOCK"
  if (cd "$WORK"; PATH="$TEST_PATH" "$GIT_BIN" push origin HEAD:refs/heads/landing/existing) > "$OUTPUT" 2>&1; then
    ACTUAL=0
  else
    ACTUAL=$?
  fi
  printf '%s\n' "$ACTUAL" > "$CASE_DIR/hook.exit"
  printf 'GIT PUSH: raw-exit=%s output=%s\n' "$ACTUAL" "$OUTPUT"
  assert_exit allow; assert_checks pkg/alpha
  [[ "$("$GIT_BIN" --git-dir="$REMOTE" rev-parse refs/heads/landing/existing)" == "$LOCAL" ]] || fail_assert 'installed hook push did not update the remote ref'
}

case_missing_linter() {
  change_alpha; existing_input; make_tool_path no-linter linter
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit block; assert_message golangci-lint; assert_no_run
}

case_runner() {
  change_alpha; existing_input; require_source "$LINT_SRC"
  export SELFTEST_HEAVY_EXIT=42
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message heavy; assert_message SELFTEST_RUNNER_FAILURE
  assert_no_run
}

case_no_bypass() {
  change_alpha; existing_input; require_source "$LINT_SRC"
  export OMNIPUS_SKIP_LINT_HOOK=1 SELFTEST_GOLANGCI_EXIT=1
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message pkg/alpha; assert_checks pkg/alpha
}

case_existing_range() {
  change_alpha
  "$GIT_BIN" -C "$WORK" push -q origin HEAD:refs/heads/landing/existing
  REMOTE_SHA="$LOCAL"
  printf 'package beta\nconst Value = 2\n' > "$WORK/pkg/beta/one.go"
  commit_fixture beta-only-update
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$REMOTE_SHA" > "$INPUT"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/beta
}

case_multi_ref() {
  change_alpha; existing_input
  "$GIT_BIN" -C "$WORK" checkout -qb landing/second "$BASE"
  "$GIT_BIN" -C "$WORK" push -q origin HEAD:refs/heads/landing/second
  printf 'package beta\nconst Value = 2\n' > "$WORK/pkg/beta/one.go"
  commit_fixture second-ref-beta
  printf 'refs/heads/landing/second %s refs/heads/landing/second %s\n' "$LOCAL" "$BASE" >> "$INPUT"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha pkg/beta
}

# Before trusting the harness, demonstrate its instruments can see success AND
# failure, and that absent-tool profiles cannot find a real host heavy/linter.
# This is fixture validation, not a production mutation probe or product GREEN.
controls() {
  init_case
  [[ "$(PATH="$TEST_PATH" command -v heavy)" == "$CASE_DIR/bin/heavy" ]]
  [[ "$(PATH="$TEST_PATH" golangci-lint version --short)" == 2.15.0 ]]
  (cd "$WORK"; PATH="$TEST_PATH" heavy golangci-lint run --build-tags=goolm,stdjson,s1seams ./pkg/alpha)
  (cd "$WORK"; PATH="$TEST_PATH" make lint-tool-error-status)
  assert_checks pkg/alpha
  if (cd "$WORK"; PATH="$TEST_PATH" SELFTEST_GOLANGCI_EXIT=1 heavy golangci-lint run --build-tags=goolm,stdjson,s1seams ./pkg/alpha) > "$CASE_DIR/finding.out" 2>&1; then code=0; else code=$?; fi
  [[ "$code" -eq 1 ]]
  grep -Fq 'pkg/alpha/fixture.go:1: SELFTEST_GOLANGCI_FINDING' "$CASE_DIR/finding.out"
  printf 'CONTROL: fake lint finding raw-exit=%s\n' "$code"
  if (cd "$WORK"; PATH="$TEST_PATH" SELFTEST_MAKE_EXIT=1 make lint-tool-error-status) > "$CASE_DIR/tool-error.out" 2>&1; then code=0; else code=$?; fi
  [[ "$code" -eq 1 ]]
  grep -Fq lint-tool-error-status "$CASE_DIR/tool-error.out"
  printf 'CONTROL: fake tool-error finding raw-exit=%s\n' "$code"
  if (cd "$WORK"; PATH="$TEST_PATH" SELFTEST_VERSION=2.14.0 make golangci-lint-version-check) > "$CASE_DIR/version.out" 2>&1; then code=0; else code=$?; fi
  [[ "$code" -eq 1 ]]
  grep -Fq 'found 2.14.0; wanted 2.15.0' "$CASE_DIR/version.out"
  printf 'CONTROL: fake version mismatch raw-exit=%s\n' "$code"
  before="$(wc -l < "$SELFTEST_TRACE/run-targets")"
  if (cd "$WORK"; PATH="$TEST_PATH" SELFTEST_HEAVY_EXIT=42 heavy golangci-lint run ./pkg/alpha) > "$CASE_DIR/runner.out" 2>&1; then code=0; else code=$?; fi
  [[ "$code" -eq 42 ]]
  [[ "$(wc -l < "$SELFTEST_TRACE/run-targets")" -eq "$before" ]]
  grep -Fq 'heavy: SELFTEST_RUNNER_FAILURE' "$CASE_DIR/runner.out"
  printf 'CONTROL: fake runner failure raw-exit=%s\n' "$code"
  make_tool_path no-heavy heavy
  PATH="$TEST_PATH" command -v git >/dev/null
  if PATH="$TEST_PATH" command -v heavy >/dev/null 2>&1; then fail_assert 'missing-heavy PATH leaked a host heavy'; fi
  make_tool_path no-linter linter
  PATH="$TEST_PATH" command -v git >/dev/null
  if PATH="$TEST_PATH" command -v golangci-lint >/dev/null 2>&1; then fail_assert 'missing-linter PATH leaked a host linter'; fi
  printf 'CONTROL: real git fixture and clean/failing/missing instruments validated\n'
}

# cmp is needed by assertions but must not be a potentially user-supplied fake.
CMP_BIN="$(command -v cmp)"
ln -s "$CMP_BIN" "$TMP/system-bin/cmp"
CASE_DIR="$TMP/controls"
mkdir -p "$CASE_DIR"
(
  set -eE
  trap 'printf "HARNESS ERROR: controls failed at line %s\n" "$LINENO" >&2; exit 99' ERR
  controls
) > "$CASE_DIR/assertions.log" 2>&1
control_exit=$?
printf '[selftest] controls exit=%s log=%s\n' "$control_exit" "$CASE_DIR/assertions.log"
if [[ "$control_exit" -ne 0 ]]; then
  cat "$CASE_DIR/assertions.log"
  exit 99
fi

run_case() {
  local id="$1" expect="$2" fragment="$3" body="$4" code raw kind
  CASE_DIR="$TMP/$id"
  mkdir -p "$CASE_DIR"
  (
    set -eE
    trap 'printf "HARNESS ERROR: unexpected setup/command failure at line %s\n" "$LINENO" >&2; exit 99' ERR
    init_case
    "$body"
  ) > "$CASE_DIR/assertions.log" 2>&1
  code=$?
  printf '%s\n' "$code" > "$CASE_DIR/case.exit"
  raw=NOT_RUN
  if [[ -f "$CASE_DIR/hook.exit" ]]; then raw="$(< "$CASE_DIR/hook.exit")"; fi
  if [[ "$code" -eq 0 ]]; then
    kind=PASS
    PASS_COUNT=$((PASS_COUNT+1))
  else
    FAIL_COUNT=$((FAIL_COUNT+1))
    if grep -q '^BLOCKED:' "$CASE_DIR/assertions.log"; then
      kind=BLOCKED
    elif grep -q 'HARNESS ERROR:' "$CASE_DIR/assertions.log"; then
      kind=HARNESS_ERROR
      HARNESS_ERRORS=$((HARNESS_ERRORS+1))
    else
      kind=FAIL
    fi
  fi
  printf '%s: %s expected-exit=%s raw-hook-exit=%s message-fragment=%s case-exit=%s\n' "$kind" "$id" "$expect" "$raw" "$fragment" "$code"
  if [[ "$code" -ne 0 ]]; then cat "$CASE_DIR/assertions.log"; fi
  printf '    evidence: %s\n' "$CASE_DIR"
}

# Round 2 oracle: lead brief 10 Dec 2026, requirements 1-7; CHECK findings
# m01/m21, m07, m13 and m14. Additions leave the original rows unchanged.
assert_ta2_targets() {
  if [[ -f "$SELFTEST_TRACE/run-targets" ]]; then
    sort "$SELFTEST_TRACE/run-targets" > "$CASE_DIR/ta2-actual-targets"
  else
    printf '' > "$CASE_DIR/ta2-actual-targets"
  fi
  printf '%s\n' "$@" | sort > "$CASE_DIR/ta2-expected-targets"
  if ! cmp -s "$CASE_DIR/ta2-expected-targets" "$CASE_DIR/ta2-actual-targets"; then
    printf 'EXPECTED LINT TARGETS:\n'; cat "$CASE_DIR/ta2-expected-targets"
    printf 'ACTUAL LINT TARGETS:\n'; cat "$CASE_DIR/ta2-actual-targets"
    fail_assert "expected exact lint targets ($*); actual list differs"
  fi
}

case_ta2_non_ascii() {
  mkdir -p "$WORK/pkg/ünï"
  printf 'package unicodefixture\nconst Value = 1\n' > "$WORK/pkg/ünï/x.go"
  commit_fixture non-ascii-go; existing_input
  # Default git quoting is part of the fixture, not an operator workaround.
  [[ "$("$GIT_BIN" -C "$WORK" -c core.quotePath=false diff --name-only "$BASE" "$LOCAL")" == 'pkg/ünï/x.go' ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets 'pkg/ünï'; assert_checks 'pkg/ünï'
}

case_ta2_testdata() {
  mkdir -p "$WORK/pkg/alpha/testdata/broken"
  # Deliberately invalid Go: these fixtures are excluded by CI's ./... scope.
  printf 'package fixture\nfunc broken( { deliberately invalid Go fixture\n' > "$WORK/pkg/alpha/testdata/broken/main.go"
  commit_fixture testdata-only; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == pkg/alpha/testdata/broken/main.go ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
}

case_ta2_heavy_first() {
  change_alpha; existing_input; make_tool_path ta2-no-heavy heavy
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit block; assert_message heavy; assert_message PATH
  # Fake make logs each call in calls.tsv: fail-fast means no make call at all,
  # not merely a non-zero eventual exit from trying to invoke missing heavy.
  assert_no_checks
  assert_lines "$SELFTEST_TRACE/version-probes" 0
  assert_lines "$SELFTEST_TRACE/tool-error-targets" 0
  assert_no_run
}

ta2_divergent_branch() {
  "$GIT_BIN" -C "$WORK" checkout -q release/v0.1.1
  printf 'package beta\nconst Value = 20\n' > "$WORK/pkg/beta/one.go"
  commit_fixture ta2-release-only-beta
  "$GIT_BIN" -C "$WORK" push -q origin HEAD:refs/heads/release/v0.1.1
  local release_tip="$LOCAL"
  "$GIT_BIN" -C "$WORK" checkout -qb landing/new "$BASE"
  change_alpha
  [[ "$("$GIT_BIN" -C "$WORK" rev-parse HEAD)" == "$LOCAL" ]]
  [[ "$LOCAL" != "$release_tip" ]]
  [[ "$("$GIT_BIN" -C "$WORK" merge-base "$LOCAL" origin/release/v0.1.1)" == "$BASE" ]]
  printf 'SETUP: checked-out pushed tip=%s release=%s merge-base=%s\n' "$LOCAL" "$release_tip" "$BASE"
}

case_ta2_new_branch_head() {
  ta2_divergent_branch
  printf 'refs/heads/landing/new %s refs/heads/landing/new %s\n' "$LOCAL" "$ZERO" > "$INPUT"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/alpha; assert_checks pkg/alpha
}

case_ta2_remote_absent() {
  ta2_divergent_branch
  local unavailable=1111111111111111111111111111111111111111
  # Positive control for cat-file, followed by proof that this non-zero SHA
  # cannot be used as the range base in this clone.
  "$GIT_BIN" -C "$WORK" cat-file -e "${BASE}^{commit}"
  if "$GIT_BIN" -C "$WORK" cat-file -e "${unavailable}^{commit}" 2> "$CASE_DIR/absent-remote.out"; then
    fail_assert 'HARNESS ERROR: unavailable remote SHA unexpectedly exists'
  fi
  printf 'SETUP: non-zero remote=%s absent locally; fallback base=%s\n' "$unavailable" "$BASE"
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$unavailable" > "$INPUT"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/alpha; assert_checks pkg/alpha
}

ta2_strict_linter_path() {
  mkdir -p "$CASE_DIR/ta2-strict-bin"
  ln -s "$TMP/fake-tool" "$CASE_DIR/ta2-strict-bin/heavy"
  ln -s "$TMP/fake-tool" "$CASE_DIR/ta2-strict-bin/make"
  export SELFTEST_DELEGATE_LINTER="$CASE_DIR/bin/golangci-lint"
  cat > "$CASE_DIR/ta2-strict-bin/golangci-lint" <<'STRICT'
#!/usr/bin/env bash
set -u
if [[ "${1:-}" == run ]]; then
  for arg in "$@"; do
    case "$arg" in
      .|./*)
        printf '%s\n' "$arg" >> "$SELFTEST_TRACE/strict-targets"
        if [[ ! -d "$arg" ]]; then
          printf 'SELFTEST_MISSING_DIRECTORY: %s\n' "$arg" >&2
          exit 64
        fi
        ;;
    esac
  done
fi
exec "$SELFTEST_DELEGATE_LINTER" "$@"
STRICT
  chmod +x "$CASE_DIR/ta2-strict-bin/golangci-lint"
  TEST_PATH="$CASE_DIR/ta2-strict-bin:$TMP/system-bin"
}

case_ta2_deleted_package() {
  local blob parent_tree remote_sha child_tree probe_code
  # Build a historical parent containing pkg/retired WITHOUT ever creating or
  # deleting that directory. The fixture blob and both index files are retained.
  printf 'package retired\nconst Value = 1\n' > "$CASE_DIR/retired-one.go"
  blob="$("$GIT_BIN" -C "$WORK" hash-object -w "$CASE_DIR/retired-one.go")"
  GIT_INDEX_FILE="$CASE_DIR/with-retired.index" "$GIT_BIN" -C "$WORK" read-tree "$BASE"
  GIT_INDEX_FILE="$CASE_DIR/with-retired.index" "$GIT_BIN" -C "$WORK" update-index --add --cacheinfo "100644,$blob,pkg/retired/one.go"
  parent_tree="$(GIT_INDEX_FILE="$CASE_DIR/with-retired.index" "$GIT_BIN" -C "$WORK" write-tree)"
  remote_sha="$("$GIT_BIN" -C "$WORK" commit-tree "$parent_tree" -p "$BASE" -m historical-retired-package)"
  printf 'package alpha\nconst Value = 2\n' > "$WORK/pkg/alpha/one.go"
  "$GIT_BIN" -C "$WORK" add pkg/alpha/one.go
  child_tree="$("$GIT_BIN" -C "$WORK" write-tree)"
  LOCAL="$("$GIT_BIN" -C "$WORK" commit-tree "$child_tree" -p "$remote_sha" -m delete-retired-and-change-alpha)"
  "$GIT_BIN" -C "$WORK" update-ref HEAD "$LOCAL" "$BASE"
  "$GIT_BIN" -C "$WORK" cat-file -e "$remote_sha:pkg/retired/one.go"
  [[ "$("$GIT_BIN" -C "$WORK" diff --diff-filter=D --name-only "$remote_sha" "$LOCAL")" == pkg/retired/one.go ]]
  [[ ! -e "$WORK/pkg/retired" ]]
  printf 'SETUP: parent=%s child=%s; git reports deleted pkg/retired/one.go; no physical file deleted\n' "$remote_sha" "$LOCAL"
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$remote_sha" > "$INPUT"
  ta2_strict_linter_path
  # Test the additional instrument with its own trace so probe calls cannot
  # satisfy or contaminate the hook assertions. Exit 64 is this fake's contract.
  mkdir -p "$CASE_DIR/strict-probe"
  if (cd "$WORK"; PATH="$TEST_PATH" SELFTEST_TRACE="$CASE_DIR/strict-probe" heavy golangci-lint run --build-tags=goolm,stdjson,s1seams ./pkg/retired) > "$CASE_DIR/strict-missing.out" 2>&1; then
    probe_code=0
  else
    probe_code=$?
  fi
  printf '%s\n' "$probe_code" > "$CASE_DIR/strict-missing.exit"
  [[ "$probe_code" -eq 64 ]] || fail_assert "HARNESS ERROR: strict linter expected missing-directory exit 64, actual $probe_code"
  grep -Fxq 'SELFTEST_MISSING_DIRECTORY: ./pkg/retired' "$CASE_DIR/strict-missing.out"
  (cd "$WORK"; PATH="$TEST_PATH" SELFTEST_TRACE="$CASE_DIR/strict-probe" heavy golangci-lint run --build-tags=goolm,stdjson,s1seams ./pkg/alpha) > "$CASE_DIR/strict-existing.out" 2>&1
  printf 'CONTROL: strict linter rejects missing directory (64) and accepts existing directory (0)\n'
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/alpha; assert_checks pkg/alpha
  assert_lines "$SELFTEST_TRACE/strict-targets" 1
  grep -Fxq './pkg/alpha' "$SELFTEST_TRACE/strict-targets"
}

case_ta2_root_go() {
  # The unqualified changed-.go rule includes the repository root package.
  printf 'package rootfixture\nconst Value = 1\n' > "$WORK/selftest_root.go"
  commit_fixture root-go; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == selftest_root.go ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets .; assert_checks .
}

case_ta2_test_go_only() {
  # _test.go is a .go file. No production source changes in this range, and
  # there is no test-only-change exemption in the original lead requirement.
  printf 'package beta\nimport "testing"\nfunc TestValue(t *testing.T) { if Value != 1 { t.Fatal("Value != 1") } }\n' > "$WORK/pkg/beta/one_test.go"
  commit_fixture only-test-go; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == pkg/beta/one_test.go ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/beta; assert_checks pkg/beta
}

# Round 3: requirements and the D3-D5/n04-n25 inputs are in the lead brief.
# Only process-edge doubles are added; Git history and the hook remain real.
# Strict selection detects the real linter's wrong-module and empty-dir errors.
# Every attempt is logged BEFORE rejection, so a failed run cannot hide its target.
ta3_strict_linter_path() {
  mkdir -p "$CASE_DIR/ta3-strict-bin"
  ln -s "$TMP/fake-tool" "$CASE_DIR/ta3-strict-bin/heavy"
  ln -s "$TMP/fake-tool" "$CASE_DIR/ta3-strict-bin/make"
  export SELFTEST_TA3_DELEGATE="$CASE_DIR/bin/golangci-lint"
  cat > "$CASE_DIR/ta3-strict-bin/golangci-lint" <<'STRICT_TA3'
#!/usr/bin/env bash
set -u
nearest_module() {
  local directory="$1"
  while [[ "$directory" != / && ! -f "$directory/go.mod" ]]; do
    directory="${directory%/*}"
    [[ -n "$directory" ]] || directory=/
  done
  printf '%s\n' "$directory"
}
if [[ "${1:-}" == run ]]; then
  cwd_module="$(nearest_module "$(pwd -P)")"
  next=''
  for arg in "${@:2}"; do
    if [[ -n "$next" ]]; then next=''; continue; fi
    case "$arg" in
      --build-tags|--timeout|--config|-c|--concurrency|-j|--max-issues-per-linter|--max-same-issues) next=ignore; continue ;;
      -*) continue ;;
    esac
    printf '%s\t%s\n' "$PWD" "$arg" >> "$SELFTEST_TRACE/selection-attempts.tsv"
    if [[ ! -d "$arg" ]]; then
      printf 'SELFTEST_MISSING_DIRECTORY: %s\n' "$arg" >&2
      exit 64
    fi
    target="$(cd "$arg" && pwd -P)"
    target_module="$(nearest_module "$target")"
    if [[ "$target_module" != "$cwd_module" ]]; then
      printf '%s\t%s\n' "$PWD" "$arg" >> "$SELFTEST_TRACE/wrong-module-attempts.tsv"
      printf 'typechecking error: main module does not contain package %s (SELFTEST_WRONG_MODULE)\n' "$arg" >&2
      exit 65
    fi
    has_go=0
    for source in "$target"/*.go; do
      if [[ -f "$source" ]]; then has_go=1; break; fi
    done
    if [[ "$has_go" -eq 0 ]]; then
      printf '%s\n' "$arg" >> "$SELFTEST_TRACE/empty-package-attempts"
      printf 'no go files to analyze: %s (SELFTEST_EMPTY_PACKAGE)\n' "$arg" >&2
      exit 66
    fi
  done
fi
exec "$SELFTEST_TA3_DELEGATE" "$@"
STRICT_TA3
  chmod +x "$CASE_DIR/ta3-strict-bin/golangci-lint"
  TEST_PATH="$CASE_DIR/ta3-strict-bin:$TMP/system-bin"
}

ta3_linter_control() {
  local id="$1" cwd="$2" expected="$3" package="$4" code
  mkdir -p "$CASE_DIR/$id-trace"
  if (cd "$cwd"; PATH="$TEST_PATH" SELFTEST_TRACE="$CASE_DIR/$id-trace" heavy golangci-lint run --build-tags=goolm,stdjson,s1seams "$package") > "$CASE_DIR/$id.out" 2>&1; then
    code=0
  else
    code=$?
  fi
  printf '%s\n' "$code" > "$CASE_DIR/$id.exit"
  [[ "$code" -eq "$expected" ]] || fail_assert "HARNESS ERROR: $id expected control exit $expected, actual $code"
  printf 'CONTROL: %s expected=%s actual=%s\n' "$id" "$expected" "$code"
}

case_ta3_nested_module() {
  mkdir -p "$WORK/scripts/nested-tool/cmd/probe"
  printf 'module selftest.invalid/nested-tool\n\ngo 1.24.0\n' > "$WORK/scripts/nested-tool/go.mod"
  printf 'package main\nfunc main() {}\n' > "$WORK/scripts/nested-tool/cmd/probe/main.go"
  commit_fixture ta3-nested-module; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL" -- '*.go')" == scripts/nested-tool/cmd/probe/main.go ]]
  ta3_strict_linter_path
  ta3_linter_control wrong-root "$WORK" 65 ./scripts/nested-tool/cmd/probe
  grep -Fq 'main module does not contain package' "$CASE_DIR/wrong-root.out"
  ta3_linter_control own-module "$WORK/scripts/nested-tool" 0 ./cmd/probe
  ta3_linter_control root-package "$WORK" 0 ./pkg/alpha
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  # OPEN Q-CA-D3: skip with a clear message, or lint from its own module root?
  # The briefs do not choose. Assert ONLY the common safety invariant, never
  # either policy, the skip wording, or that a nested-module lint must occur.
  assert_lines "$SELFTEST_TRACE/wrong-module-attempts.tsv" 0
  if grep -Fq 'main module does not contain package' "$OUTPUT"; then
    fail_assert 'nested module was linted with the root module scope'
  fi
  assert_exit allow
}

case_ta3_last_go_deleted() {
  local blob parent_tree child_tree remote_sha
  mkdir -p "$WORK/pkg/retired"
  printf 'This directory remains after its last Go source is deleted.\n' > "$WORK/pkg/retired/README.md"
  "$GIT_BIN" -C "$WORK" add pkg/retired/README.md
  child_tree="$("$GIT_BIN" -C "$WORK" write-tree)"
  # The historical file exists only in Git, never on disk: NO-DELETE.
  printf 'package retired\nconst Value = 1\n' > "$CASE_DIR/historical-last.go"
  blob="$("$GIT_BIN" -C "$WORK" hash-object -w "$CASE_DIR/historical-last.go")"
  GIT_INDEX_FILE="$CASE_DIR/with-last-go.index" "$GIT_BIN" -C "$WORK" read-tree "$child_tree"
  GIT_INDEX_FILE="$CASE_DIR/with-last-go.index" "$GIT_BIN" -C "$WORK" update-index --add --cacheinfo "100644,$blob,pkg/retired/last.go"
  parent_tree="$(GIT_INDEX_FILE="$CASE_DIR/with-last-go.index" "$GIT_BIN" -C "$WORK" write-tree)"
  remote_sha="$("$GIT_BIN" -C "$WORK" commit-tree "$parent_tree" -p "$BASE" -m ta3-parent-with-last-go)"
  LOCAL="$("$GIT_BIN" -C "$WORK" commit-tree "$child_tree" -p "$remote_sha" -m ta3-delete-last-go-retain-readme)"
  "$GIT_BIN" -C "$WORK" update-ref HEAD "$LOCAL" "$BASE"
  "$GIT_BIN" -C "$WORK" cat-file -e "$remote_sha:pkg/retired/last.go"
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-status "$remote_sha" "$LOCAL")" == $'D\tpkg/retired/last.go' ]]
  [[ -f "$WORK/pkg/retired/README.md" && ! -e "$WORK/pkg/retired/last.go" ]]
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$remote_sha" > "$INPUT"
  ta3_strict_linter_path
  ta3_linter_control empty-directory "$WORK" 66 ./pkg/retired
  grep -Fq 'no go files to analyze' "$CASE_DIR/empty-directory.out"
  ta3_linter_control existing-package "$WORK" 0 ./pkg/alpha
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
  assert_lines "$SELFTEST_TRACE/selection-attempts.tsv" 0
}

case_ta3_rc_root() {
  # rc=0.go is a real changed Go path, not an internal exit-status record.
  printf 'package rootfixture\nconst Value = 1\n' > "$WORK/rc=0.go"
  commit_fixture ta3-rc-root; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == rc=0.go ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets .; assert_checks .
}

case_ta3_bad_local_sha() {
  local bad=1111111111111111111111111111111111111111 code
  "$GIT_BIN" -C "$WORK" cat-file -e "${BASE}^{commit}"
  "$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$BASE" -- '*.go' > "$CASE_DIR/valid-diff.out"
  if "$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$bad" -- '*.go' > "$CASE_DIR/bad-diff.out" 2>&1; then
    code=0
  else
    code=$?
  fi
  printf '%s\n' "$code" > "$CASE_DIR/bad-diff.exit"
  [[ "$code" -ne 0 ]] || fail_assert 'HARNESS ERROR: invalid local SHA unexpectedly accepted by git diff'
  grep -Fq "bad object $bad" "$CASE_DIR/bad-diff.out"
  printf 'CONTROL: valid git diff exit=0; missing-local-object git diff exit=%s\n' "$code"
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$bad" "$BASE" > "$INPUT"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit block; assert_message 'git diff'; assert_message failed; assert_message "$bad"
  assert_no_checks; assert_no_run
}

ta3_ignored_fixture() {
  local directory="$1"
  mkdir -p "$WORK/$directory"
  printf 'deliberately invalid Go fixture: CI must not lint this directory\n' > "$WORK/$directory/main.go"
  commit_fixture ta3-ignored-directory; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL" -- '*.go')" == "$directory/main.go" ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
}

case_ta3_vendor() { ta3_ignored_fixture pkg/alpha/vendor/dependency; }
case_ta3_dot_dir() { ta3_ignored_fixture pkg/alpha/.hidden; }
case_ta3_underscore_dir() { ta3_ignored_fixture pkg/alpha/_hidden; }

ta3_rename_fixture() {
  local keep_old="$1" moved_blob readme_blob stay_blob child_tree parent_tree remote_sha
  mkdir -p "$WORK/pkg/old" "$WORK/pkg/new"
  printf 'The old directory remains present.\n' > "$WORK/pkg/old/README.md"
  printf 'package renamefixture\nconst Moved = 1\n' > "$WORK/pkg/new/moved.go"
  if [[ "$keep_old" == yes ]]; then
    printf 'package renamefixture\nconst Stay = 1\n' > "$WORK/pkg/old/stay.go"
  fi
  "$GIT_BIN" -C "$WORK" add pkg/old pkg/new
  child_tree="$("$GIT_BIN" -C "$WORK" write-tree)"
  moved_blob="$("$GIT_BIN" -C "$WORK" hash-object -w "$WORK/pkg/new/moved.go")"
  readme_blob="$("$GIT_BIN" -C "$WORK" hash-object -w "$WORK/pkg/old/README.md")"
  # Construct the historical old name in an alternate index, not with mv/rm.
  GIT_INDEX_FILE="$CASE_DIR/before-rename.index" "$GIT_BIN" -C "$WORK" read-tree "$BASE"
  GIT_INDEX_FILE="$CASE_DIR/before-rename.index" "$GIT_BIN" -C "$WORK" update-index --add --cacheinfo "100644,$moved_blob,pkg/old/moved.go"
  GIT_INDEX_FILE="$CASE_DIR/before-rename.index" "$GIT_BIN" -C "$WORK" update-index --add --cacheinfo "100644,$readme_blob,pkg/old/README.md"
  if [[ "$keep_old" == yes ]]; then
    stay_blob="$("$GIT_BIN" -C "$WORK" hash-object -w "$WORK/pkg/old/stay.go")"
    GIT_INDEX_FILE="$CASE_DIR/before-rename.index" "$GIT_BIN" -C "$WORK" update-index --add --cacheinfo "100644,$stay_blob,pkg/old/stay.go"
  fi
  parent_tree="$(GIT_INDEX_FILE="$CASE_DIR/before-rename.index" "$GIT_BIN" -C "$WORK" write-tree)"
  remote_sha="$("$GIT_BIN" -C "$WORK" commit-tree "$parent_tree" -p "$BASE" -m ta3-before-rename)"
  LOCAL="$("$GIT_BIN" -C "$WORK" commit-tree "$child_tree" -p "$remote_sha" -m ta3-after-rename)"
  "$GIT_BIN" -C "$WORK" update-ref HEAD "$LOCAL" "$BASE"
  "$GIT_BIN" -C "$WORK" config diff.renames true
  "$GIT_BIN" -C "$WORK" diff --find-renames=100% --name-status "$remote_sha" "$LOCAL" > "$CASE_DIR/rename-control.out"
  printf 'R100\tpkg/old/moved.go\tpkg/new/moved.go\n' > "$CASE_DIR/rename-control.expected"
  cmp -s "$CASE_DIR/rename-control.expected" "$CASE_DIR/rename-control.out" || fail_assert 'HARNESS ERROR: fixture is not an exact-content Git rename'
  [[ -f "$WORK/pkg/old/README.md" && ! -e "$WORK/pkg/old/moved.go" ]]
  printf 'CONTROL: real git detects R100 rename; keep-old-go=%s\n' "$keep_old"
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$remote_sha" > "$INPUT"
}

case_ta3_rename_retains_old() {
  ta3_rename_fixture yes
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/old pkg/new; assert_checks pkg/old pkg/new
}

case_ta3_rename_empties_old() {
  # D4 variant: a README keeps the old directory alive, but it is not a package.
  ta3_rename_fixture no
  ta3_strict_linter_path
  ta3_linter_control renamed-empty-old "$WORK" 66 ./pkg/old
  grep -Fq 'no go files to analyze' "$CASE_DIR/renamed-empty-old.out"
  ta3_linter_control renamed-new-package "$WORK" 0 ./pkg/new
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/new; assert_checks pkg/new
  assert_lines "$SELFTEST_TRACE/selection-attempts.tsv" 1
}

ta3_included_fixture() {
  local directory="$1"
  mkdir -p "$WORK/$directory"
  printf 'package inclusionfixture\nconst Value = 1\n' > "$WORK/$directory/main.go"
  commit_fixture ta3-included-directory; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL" -- '*.go')" == "$directory/main.go" ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets "$directory"; assert_checks "$directory"
}

case_ta3_testdata_substring() { ta3_included_fixture pkg/testdata_x; }
case_ta3_vendor_substring() { ta3_included_fixture pkg/vendorized; }
case_ta3_dot_substring() { ta3_included_fixture pkg/v1.2; }
# Interior underscores are legal. A leading-underscore part (e.g. _x_y)
# belongs to the ignored class already tested by ta3-underscore-dir.
case_ta3_underscore_substring() { ta3_included_fixture pkg/my_pkg; }

case_ta3_target_order() {
  # Characterization test ONLY: requirements specify the set, not its order.
  # Optional n19 calibration pins first-encounter order, not product correctness.
  printf 'package alpha\nconst Other = 2\n' > "$WORK/pkg/alpha/two.go"
  printf 'package beta\nconst Other = 2\n' > "$WORK/pkg/beta/two.go"
  commit_fixture ta3-two-ordered-packages; existing_input
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha pkg/beta
  printf 'pkg/alpha\npkg/beta\n' > "$CASE_DIR/ta3-ordered-targets.expected"
  cmp -s "$CASE_DIR/ta3-ordered-targets.expected" "$SELFTEST_TRACE/run-targets" || fail_assert 'characterization: expected target order pkg/alpha then pkg/beta'
}

# Round 4 oracle: lead brief and CHECK round 3, g02/g03/d04/n07/m23/N1.
# Go's `go help packages` excludes files starting with '_' or '.', and source
# in a child directory does not make its parent a package. Retain the N1 RED.
case_ta4_child_source_not_parent() {
  local blob child_tree parent_tree remote_sha
  mkdir -p "$WORK/pkg/retired/sub"
  printf 'package sub\nconst Value = 1\n' > "$WORK/pkg/retired/sub/x.go"
  "$GIT_BIN" -C "$WORK" add pkg/retired/sub/x.go
  child_tree="$("$GIT_BIN" -C "$WORK" write-tree)"
  # The deleted direct source exists only in Git, never on disk: NO-DELETE.
  printf 'package retired\nconst Value = 1\n' > "$CASE_DIR/historical-last.go"
  blob="$("$GIT_BIN" -C "$WORK" hash-object -w "$CASE_DIR/historical-last.go")"
  GIT_INDEX_FILE="$CASE_DIR/with-parent-source.index" "$GIT_BIN" -C "$WORK" read-tree "$child_tree"
  GIT_INDEX_FILE="$CASE_DIR/with-parent-source.index" "$GIT_BIN" -C "$WORK" update-index --add --cacheinfo "100644,$blob,pkg/retired/last.go"
  parent_tree="$(GIT_INDEX_FILE="$CASE_DIR/with-parent-source.index" "$GIT_BIN" -C "$WORK" write-tree)"
  remote_sha="$("$GIT_BIN" -C "$WORK" commit-tree "$parent_tree" -p "$BASE" -m ta4-parent-with-direct-and-child-source)"
  LOCAL="$("$GIT_BIN" -C "$WORK" commit-tree "$child_tree" -p "$remote_sha" -m ta4-delete-direct-source-retain-child)"
  "$GIT_BIN" -C "$WORK" update-ref HEAD "$LOCAL" "$BASE"
  "$GIT_BIN" -C "$WORK" cat-file -e "$remote_sha:pkg/retired/last.go"
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-status "$remote_sha" "$LOCAL")" == $'D\tpkg/retired/last.go' ]]
  [[ "$("$GIT_BIN" -C "$WORK" rev-parse "$remote_sha:pkg/retired/sub/x.go")" == "$("$GIT_BIN" -C "$WORK" rev-parse "$LOCAL:pkg/retired/sub/x.go")" ]]
  [[ -f "$WORK/pkg/retired/sub/x.go" && ! -e "$WORK/pkg/retired/last.go" ]]
  printf 'refs/heads/landing/existing %s refs/heads/landing/existing %s\n' "$LOCAL" "$remote_sha" > "$INPUT"
  ta3_strict_linter_path
  ta3_linter_control parent-has-no-direct-source "$WORK" 66 ./pkg/retired
  grep -Fq 'no go files to analyze' "$CASE_DIR/parent-has-no-direct-source.out"
  ta3_linter_control child-is-own-package "$WORK" 0 ./pkg/retired/sub
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
  assert_lines "$SELFTEST_TRACE/selection-attempts.tsv" 0
}

case_ta4_test_only_package() {
  # Unlike ta2-test-go-only, this directory has no non-test Go source at all.
  mkdir -p "$WORK/pkg/testonly"
  printf 'package testonly\nimport "testing"\nfunc TestOnly(t *testing.T) {}\n' > "$WORK/pkg/testonly/one_test.go"
  commit_fixture ta4-test-only-package; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" ls-tree --name-only "$LOCAL:pkg/testonly")" == one_test.go ]]
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == pkg/testonly/one_test.go ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/testonly; assert_checks pkg/testonly
}

case_ta4_top_level_module() {
  # Depth one must be excluded just like the deeper nested module in ta3.
  # A main-module change in the same push must still be linted.
  mkdir -p "$WORK/tools"
  printf 'module selftest.invalid/top-level-tool\n\ngo 1.24.0\n' > "$WORK/tools/go.mod"
  printf 'package tool\nconst Value = 1\n' > "$WORK/tools/a.go"
  change_alpha; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL" -- '*.go')" == $'pkg/alpha/one.go\ntools/a.go' ]]
  ta3_strict_linter_path
  ta3_linter_control top-level-wrong-root "$WORK" 65 ./tools
  grep -Fq 'main module does not contain package' "$CASE_DIR/top-level-wrong-root.out"
  ta3_linter_control top-level-own-module "$WORK/tools" 0 .
  ta3_linter_control main-module-still-valid "$WORK" 0 ./pkg/alpha
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/alpha; assert_checks pkg/alpha
  assert_lines "$SELFTEST_TRACE/wrong-module-attempts.tsv" 0
  assert_lines "$SELFTEST_TRACE/selection-attempts.tsv" 1
  assert_message 'skipping nested Go module tools'
  [[ "$(grep -Fc 'skipping nested Go module tools' "$OUTPUT")" -eq 1 ]] || fail_assert 'expected exactly one tools module skip line'
}

case_ta4_status_not_root_path() {
  # A real but unchanged root package must not turn a diff status "0" into '.'.
  printf 'package rootfixture\nconst Value = 1\n' > "$WORK/unchanged_root.go"
  commit_fixture ta4-seed-unchanged-root
  BASE="$LOCAL"
  "$GIT_BIN" -C "$WORK" push -q origin HEAD:refs/heads/landing/existing
  change_alpha; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == pkg/alpha/one.go ]]
  [[ "$("$GIT_BIN" -C "$WORK" rev-parse "$BASE:unchanged_root.go")" == "$("$GIT_BIN" -C "$WORK" rev-parse "$LOCAL:unchanged_root.go")" ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_ta2_targets pkg/alpha; assert_checks pkg/alpha
}

case_ta4_readme_in_package() {
  # Non-Go changes inside an otherwise real Go package must not select it.
  printf 'Only package documentation changes in this push.\n' > "$WORK/pkg/alpha/README.md"
  commit_fixture ta4-readme-in-package; existing_input
  [[ -f "$WORK/pkg/alpha/one.go" ]]
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == pkg/alpha/README.md ]]
  [[ -z "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL" -- '*.go')" ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
}

# N1's oracle is the Go file-name rule, not the current hook's glob behaviour.
# Keep both rows active; an underscore-only regression is a real suite failure.
ta4_ignored_source_fixture() {
  local directory="$1" source="$2"
  mkdir -p "$WORK/$directory"
  printf 'package ignoredfixture\nconst Value = 1\n' > "$WORK/$directory/$source"
  commit_fixture ta4-ignored-source-only; existing_input
  [[ "$("$GIT_BIN" -C "$WORK" ls-tree --name-only "$LOCAL:$directory")" == "$source" ]]
  [[ "$("$GIT_BIN" -C "$WORK" diff --name-only "$BASE" "$LOCAL")" == "$directory/$source" ]]
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow
  if [[ -s "$SELFTEST_TRACE/run-targets" ]]; then
    printf 'ACTUAL LINT TARGETS:\n'; cat "$SELFTEST_TRACE/run-targets"
    fail_assert "Go ignores $source: expected zero lint targets, actual list shown above"
  fi
  assert_message 'nothing to lint'
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
}

case_ta4_underscore_only() { ta4_ignored_source_fixture pkg/underscoreonly _only.go; }
case_ta4_dot_only() { ta4_ignored_source_fixture pkg/dotonly .only.go; }

# Round 5, changed 2 Jan 2027 (Chief Architect): ONE heavy job lints all changed
# packages. Inside it each package gets its own lint call, in collected order; a
# finding never ends the job early, and the last job line names each package that
# is not clean, with its exit code.
assert_targets_sequence() {
  printf '%s\n' "$@" > "$CASE_DIR/seq.expected"
  if [[ -f "$SELFTEST_TRACE/run-targets" ]]; then
    cp "$SELFTEST_TRACE/run-targets" "$CASE_DIR/seq.actual"
  else
    : > "$CASE_DIR/seq.actual"
  fi
  cmp -s "$CASE_DIR/seq.expected" "$CASE_DIR/seq.actual" ||
    fail_assert "lint call targets differ from the expected sequence ($*); see $SELFTEST_TRACE/run-targets"
}

assert_not_clean() {
  # The whole line must match, so a clean package named here fails the row.
  grep -Fxq "pre-push-lint-changed: not clean: $1" "$OUTPUT" ||
    fail_assert "expected the line 'not clean: $1'; see $OUTPUT"
}

assert_one_heavy_job() {
  local jobs
  jobs="$(grep -c '^heavy' "$SELFTEST_TRACE/calls.tsv")"
  [[ "$jobs" -eq 1 ]] || fail_assert "expected exactly 1 heavy job for the whole push, got $jobs"
}

two_changed_packages() {
  printf 'package alpha\nconst Other = 2\n' > "$WORK/pkg/alpha/two.go"
  printf 'package beta\nconst Other = 2\n' > "$WORK/pkg/beta/two.go"
  commit_fixture two-packages; existing_input
  require_source "$LINT_SRC"
}

case_one_job_two_packages() {
  two_changed_packages
  capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha pkg/beta
  # One heavy job; in it two lint calls, one package each, in collection order.
  assert_one_heavy_job
  assert_lines "$SELFTEST_TRACE/run-argv" 2
  assert_targets_sequence pkg/alpha pkg/beta
  grep -Fxq 'run --build-tags=goolm,stdjson,s1seams ./pkg/alpha' "$SELFTEST_TRACE/run-argv" ||
    fail_assert 'first lint call was not exactly one package (pkg/alpha)'
  grep -Fxq 'run --build-tags=goolm,stdjson,s1seams ./pkg/beta' "$SELFTEST_TRACE/run-argv" ||
    fail_assert 'second lint call was not exactly one package (pkg/beta)'
}

case_one_job_first_fails() {
  two_changed_packages
  export SELFTEST_GOLANGCI_PKG_EXIT='pkg/alpha=1'
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message BLOCKED
  assert_not_clean './pkg/alpha (exit 1)'
  # The finding in the first package does not hide the second package.
  assert_targets_sequence pkg/alpha pkg/beta
  assert_one_heavy_job
}

case_one_job_last_fails() {
  two_changed_packages
  export SELFTEST_GOLANGCI_PKG_EXIT='pkg/beta=1'
  capture_hook "$LINT_SRC"
  assert_exit block; assert_message BLOCKED
  assert_not_clean './pkg/beta (exit 1)'
  assert_targets_sequence pkg/alpha pkg/beta
  assert_one_heavy_job
}

case_one_job_all_fail() {
  two_changed_packages
  export SELFTEST_GOLANGCI_PKG_EXIT='pkg/alpha=1,pkg/beta=137'
  capture_hook "$LINT_SRC"
  assert_exit block
  assert_not_clean './pkg/alpha (exit 1) ./pkg/beta (exit 137)'
  assert_message 'pkg/alpha/fixture.go:1: SELFTEST_GOLANGCI_FINDING'
  assert_message 'pkg/beta/fixture.go:1: SELFTEST_GOLANGCI_FINDING'
  assert_targets_sequence pkg/alpha pkg/beta
  assert_one_heavy_job
}

# Round 6 (Chief Architect, 2 Jan 2027): only a push whose branch name ON GITHUB
# is landing/*, release/* or main is linted. Anything else prints one line.
ref_input() {
  # ref_input LOCAL_REF REMOTE_REF: one more pushed ref for the last commit.
  printf '%s %s %s %s\n' "$1" "$LOCAL" "$2" "$BASE" >> "$INPUT"
}

assert_left_out() {
  assert_exit allow; assert_message 'lint left out'; assert_message "$1"; assert_message draft
  assert_lines "$OUTPUT" 1; assert_no_checks; assert_no_run
}

left_out_fixture() {
  # A finding would be reported, and heavy is missing: neither may matter.
  change_alpha; ref_input "$1" "$2"
  export SELFTEST_GOLANGCI_EXIT=1
  make_tool_path ref-no-heavy heavy
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_left_out "$3"
}

linted_fixture() {
  change_alpha; ref_input "$1" "$2"
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha
}

case_ref_other() { left_out_fixture refs/heads/work/x refs/heads/work/x work/x; }
case_ref_local_name() { left_out_fixture refs/heads/landing/x refs/heads/work/x work/x; }
case_ref_inner_name() { left_out_fixture refs/heads/x refs/heads/work/landing/x work/landing/x; }
case_ref_no_slash() { left_out_fixture refs/heads/x refs/heads/landing-x landing-x; }
case_ref_main_prefix() { left_out_fixture refs/heads/x refs/heads/maintenance maintenance; }
case_ref_tag() { left_out_fixture refs/tags/main refs/tags/main refs/tags/main; }
case_ref_remote_name() { linted_fixture refs/heads/work/x refs/heads/landing/x; }
case_ref_release() { linted_fixture refs/heads/x refs/heads/release/v0.1.1; }
case_ref_main() { linted_fixture refs/heads/x refs/heads/main; }

case_ref_mixed() {
  # Only the range of the landing ref counts, also when it comes second.
  change_alpha; ref_input refs/heads/work/x refs/heads/work/x
  "$GIT_BIN" -C "$WORK" checkout -qb landing/second "$BASE"
  printf 'package beta\nconst Value = 2\n' > "$WORK/pkg/beta/one.go"
  commit_fixture landing-beta; ref_input refs/heads/landing/second refs/heads/landing/second
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/beta
}

run_case a nonzero pkg/alpha case_a
run_case b 0 '(no success wording specified; exact check receipts)' case_b
run_case c 0 'nothing to lint' case_c
run_case d nonzero heavy case_d
run_case e nonzero 'version + 2.14.0 + 2.15.0' case_e
run_case f nonzero lint-tool-error-status case_f
run_case g 0 '(no success wording specified; only pkg/alpha)' case_g
run_case h 0 '(no wording specified; no checks)' case_h
run_case i 0 '(no success wording specified; pkg/alpha exactly once)' case_i
run_case j-ledger nonzero SELFTEST_LEDGER_BLOCK case_j_ledger
run_case j-lint nonzero SELFTEST_LINT_BLOCK case_j_lint
run_case j-allow 0 '(no wording specified; both child receipts)' case_j_allow
run_case j-stdin 0 '(no wording specified; byte-identical stdin)' case_j_stdin
run_case wiring 0 '(no wording specified; actual installed-hook push)' case_wiring
run_case missing-linter nonzero golangci-lint case_missing_linter
run_case runner nonzero 'heavy + SELFTEST_RUNNER_FAILURE' case_runner
run_case no-bypass nonzero pkg/alpha case_no_bypass
run_case existing-range 0 '(no wording specified; only pkg/beta)' case_existing_range
run_case multi-ref 0 '(no wording specified; exact package union)' case_multi_ref

printf '[selftest] %s passed, %s failed, %s harness errors; 19 product rows\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"
# Keep the original 19-row summary above accurate and unchanged. These eight
# additional rows count toward the same final exit, including real REDs.
run_case ta2-non-ascii 0 '(exact pkg/ünï target)' case_ta2_non_ascii
run_case ta2-testdata 0 'nothing to lint; no checks' case_ta2_testdata
run_case ta2-heavy-first nonzero 'heavy + PATH; zero make calls' case_ta2_heavy_first
run_case ta2-new-branch-head 0 '(release merge-base, not HEAD)' case_ta2_new_branch_head
run_case ta2-remote-absent 0 '(merge-base fallback; exact pkg/alpha)' case_ta2_remote_absent
run_case ta2-deleted-package 0 '(exact pkg/alpha; no missing directory)' case_ta2_deleted_package
run_case ta2-root-go 0 '(exact repository root target)' case_ta2_root_go
run_case ta2-test-go-only 0 '(exact pkg/beta for _test.go-only change)' case_ta2_test_go_only
printf '[selftest] combined: %s passed, %s failed, %s harness errors; 27 product rows (19 original + 8 additional)\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"
# Keep all 27 previous rows and their summaries byte-identical above.
run_case ta3-nested-module 0 '(OPEN Q-CA-D3 policy; no wrong-module attempt)' case_ta3_nested_module
run_case ta3-last-go-deleted 0 'nothing to lint; README directory is not a package' case_ta3_last_go_deleted
run_case ta3-rc-root 0 '(exact repository root target for rc=0.go)' case_ta3_rc_root
run_case ta3-bad-local-sha nonzero 'git diff + failed + bad SHA; no checks' case_ta3_bad_local_sha
run_case ta3-vendor 0 'nothing to lint; no checks' case_ta3_vendor
run_case ta3-dot-dir 0 'nothing to lint; no checks' case_ta3_dot_dir
run_case ta3-underscore-dir 0 'nothing to lint; no checks' case_ta3_underscore_dir
run_case ta3-rename-retains-old 0 '(exact pkg/old + pkg/new; real R100 rename)' case_ta3_rename_retains_old
run_case ta3-rename-empties-old 0 '(exact pkg/new; no old package remains)' case_ta3_rename_empties_old
run_case ta3-testdata-substring 0 '(exact pkg/testdata_x)' case_ta3_testdata_substring
run_case ta3-vendor-substring 0 '(exact pkg/vendorized)' case_ta3_vendor_substring
run_case ta3-dot-substring 0 '(exact pkg/v1.2)' case_ta3_dot_substring
run_case ta3-underscore-substring 0 '(exact pkg/my_pkg)' case_ta3_underscore_substring
run_case ta3-target-order 0 '(characterization only: pkg/alpha then pkg/beta)' case_ta3_target_order
printf '[selftest] round-3 combined: %s passed, %s failed, %s harness errors; 41 product rows (27 previous + 14 additional)\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"
# All 41 earlier rows and summaries above remain unchanged. The N1 regression
# below must make the combined exit RED until the production writer fixes it.
run_case ta4-child-source-not-parent 0 'nothing to lint; child source is not parent source' case_ta4_child_source_not_parent
run_case ta4-test-only-package 0 '(exact pkg/testonly; no non-test Go files)' case_ta4_test_only_package
run_case ta4-top-level-module 0 '(skip tools; still lint exactly pkg/alpha)' case_ta4_top_level_module
run_case ta4-status-not-root-path 0 '(exact pkg/alpha; unchanged root excluded)' case_ta4_status_not_root_path
run_case ta4-readme-in-package 0 'nothing to lint; README-only inside a Go package' case_ta4_readme_in_package
run_case ta4-underscore-only 0 'nothing to lint; Go ignores _only.go' case_ta4_underscore_only
run_case ta4-dot-only 0 'nothing to lint; Go ignores .only.go' case_ta4_dot_only
printf '[selftest] round-4 combined: %s passed, %s failed, %s harness errors; 48 product rows (41 previous + 7 additional)\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"
# These four rows pin the lint job: one heavy job per push, one lint call per
# package in it, every package linted, every package that is not clean named.
run_case one-job-two-packages 0 '(one heavy job; two lint calls, in order)' case_one_job_two_packages
run_case one-job-first-fails nonzero 'names pkg/alpha; pkg/beta still linted' case_one_job_first_fails
run_case one-job-last-fails nonzero 'names pkg/beta only' case_one_job_last_fails
run_case one-job-all-fail nonzero 'both findings; names both with exit 1 and 137' case_one_job_all_fail
printf '[selftest] round-5 combined: %s passed, %s failed, %s harness errors; 52 product rows (48 previous + 4 additional)\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"
run_case ref-other 0 'lint left out; no tool runs' case_ref_other
run_case ref-local-name 0 'lint left out: a local landing name does not count' case_ref_local_name
run_case ref-inner-name 0 'lint left out: landing/ inside another name' case_ref_inner_name
run_case ref-no-slash 0 'lint left out: landing-x' case_ref_no_slash
run_case ref-main-prefix 0 'lint left out: maintenance' case_ref_main_prefix
run_case ref-tag 0 'lint left out: a tag named main' case_ref_tag
run_case ref-remote-name 0 '(linted: landing name on GitHub only)' case_ref_remote_name
run_case ref-release 0 '(linted: release branch)' case_ref_release
run_case ref-main 0 '(linted: main)' case_ref_main
run_case ref-mixed 0 '(exact pkg/beta; the other ref left out)' case_ref_mixed
printf '[selftest] round-6 combined: %s passed, %s failed, %s harness errors; 62 product rows (52 previous + 10 additional)\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"

# Round 7 (test author, 2 Jan 2027; order of the Chief Architect, job 2): "Several
# refs in one push: only the ranges of the refs that match count", and "Any other
# push: one line that says the lint is left out, exit 0."
case_ref_mixed_linted_first() {
  # The matching ref is listed first; the other one carries its own change.
  change_alpha; ref_input refs/heads/landing/existing refs/heads/landing/existing
  "$GIT_BIN" -C "$WORK" checkout -qb work/x "$BASE"
  printf 'package beta\nconst Value = 2\n' > "$WORK/pkg/beta/one.go"
  commit_fixture work-beta; ref_input refs/heads/work/x refs/heads/work/x
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_exit allow; assert_checks pkg/alpha
}
case_ref_two_left_out() {
  change_alpha; ref_input refs/heads/work/x refs/heads/work/x
  ref_input refs/heads/spike refs/heads/spike
  export SELFTEST_GOLANGCI_EXIT=1
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_left_out work/x; assert_message spike
}
case_ref_deleted_landing_plus_other() {
  # A deleted landing ref pushes nothing; it must not switch the lint on.
  change_alpha
  printf '(delete) %s refs/heads/landing/existing %s\n' "$ZERO" "$BASE" > "$INPUT"
  ref_input refs/heads/work/x refs/heads/work/x
  export SELFTEST_GOLANGCI_EXIT=1
  require_source "$LINT_SRC"; capture_hook "$LINT_SRC"
  assert_left_out work/x
}
run_case ref-mixed-linted-first 0 '(exact pkg/alpha; the later ref left out)' case_ref_mixed_linted_first
run_case ref-two-left-out 0 'one line naming both; no tool runs' case_ref_two_left_out
run_case ref-deleted-landing-plus-other 0 'lint left out; no tool runs' case_ref_deleted_landing_plus_other
printf '[selftest] round-7 combined: %s passed, %s failed, %s harness errors; 65 product rows (62 previous + 3 additional)\n' "$PASS_COUNT" "$FAIL_COUNT" "$HARNESS_ERRORS"
if [[ "$HARNESS_ERRORS" -ne 0 ]]; then exit 99; fi
if [[ "$FAIL_COUNT" -ne 0 ]]; then exit 1; fi
exit 0
