#!/usr/bin/env bash
# check-pre-push-lint-selftest-cleanup.sh
#
# Lasting regression check for the temp-folder rule of
# scripts/hooks/pre-push-lint-changed.selftest.sh (#2252): a passing run
# removes the one temporary folder it created itself; a failing run keeps
# it and prints its path. Found by the #2252 test audit: the rule was
# implemented but nothing asserted it, so a mutant that keeps the folder
# on success survived the whole suite (48 passed, exit 0, folder left
# behind).
#
# Hermetic: every observed run gets its own runs directory under a RESOLVED
# temp parent, never the global TMPDIR contents. (The selftest canonicalizes
# its own mktemp path since #2256, so a slash-terminated or symlinked TMPDIR no
# longer breaks its controls — the resolution here stays as hermetic
# bookkeeping, and the shape rows below prove the selftest passes under all
# three TMPDIR shapes.) Nothing outside the folder this script creates is
# touched or removed.
# The check mirrors the rule it asserts: a run that exits 0 removes the
# one temporary folder it created itself; any other exit keeps it (with
# the run logs) and prints its path.
#
# guards.sh discovers this file as a guard and runs `--self-test` as its
# proof-of-failure companion: two synthetic rule mutants (a passing run
# that keeps its folder; a failing run that removes it) must each be
# caught, or this guard is red.
#
# Run: bash scripts/check-pre-push-lint-selftest-cleanup.sh [selftest-path]
# Exit: 0 both halves of the rule hold; 1 a half failed; 2 could not run.
set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
SELFTEST="${1:-$SCRIPT_DIR/hooks/pre-push-lint-changed.selftest.sh}"

FAILURES=0
CLEANUP_WORK=""

resolved() { (cd "$1" 2>/dev/null && pwd -P) || return 1; }

note_fail() { printf 'FAIL [%s]: %s\n' "$1" "$2" >&2; FAILURES=$((FAILURES + 1)); }
note_ok() { printf 'ok   [%s]: %s\n' "$1" "$2"; }

setup_work() {
  local base
  base="$(resolved "${TMPDIR:-/tmp}")" || { printf 'cannot resolve the temp parent\n' >&2; return 1; }
  CLEANUP_WORK="$(mktemp -d "$base/pre-push-lint-cleanup-check.XXXXXX")" || return 1
  trap cleanup_check_work EXIT
  return 0
}

# Same rule the check asserts on the selftest: exit 0 removes the folder;
# any other exit keeps it (with the run logs) and prints its path.
# shellcheck disable=SC2329  # invoked indirectly, via `trap ... EXIT`
cleanup_check_work() {
  status=$?
  if [[ -z "$CLEANUP_WORK" ]]; then
    return
  fi
  if [[ "$status" -eq 0 ]]; then
    rm -rf -- "$CLEANUP_WORK"
  else
    printf '[check-pre-push-lint-selftest-cleanup] artifacts retained: %s\n' "$CLEANUP_WORK" >&2
  fi
}

# assert_success_cleans <label> <script> [shape]: the script must exit 0 and
# leave no omnipus-lint-hook-selftest.* folder in the TMPDIR it was given.
# shape picks the TMPDIR the run observes (#2256): plain (the runs dir, the old
# behaviour), slash (a slash-terminated value — the macOS default) or symlink
# (a symlink to the runs dir). All three must pass: the selftest canonicalizes
# its mktemp path, so a '//'-carrying or symlinked TMPDIR can no longer break
# its controls' pwd -P comparisons.
assert_success_cleans() {
  local label="$1" script="$2" shape="${3:-plain}" runs out rc leftover
  local tmpdir_value link
  runs="$(mktemp -d "$CLEANUP_WORK/runs-success-$label.XXXXXX")" || { note_fail "$label" "could not create its runs directory"; return; }
  case "$shape" in
    plain) tmpdir_value="$runs" ;;
    slash) tmpdir_value="$runs/" ;;
    symlink)
      link="$CLEANUP_WORK/runs-link-$label"
      ln -sfn "$runs" "$link" || { note_fail "$label" "could not create the symlink"; return; }
      tmpdir_value="$link" ;;
    *) note_fail "$label" "unknown TMPDIR shape: $shape"; return ;;
  esac
  out="$(TMPDIR="$tmpdir_value" bash "$script" 2>&1)"
  rc=$?
  printf '%s\n' "$out" > "$CLEANUP_WORK/out-success-$label.log"
  if [ "$rc" -ne 0 ]; then
    note_fail "$label" "expected exit 0, got $rc (broken or mutant selftest; see $CLEANUP_WORK/out-success-$label.log)"
    return
  fi
  leftover="$(find "$runs" -maxdepth 1 -type d -name 'omnipus-lint-hook-selftest.*' | head -1)"
  if [ -n "$leftover" ]; then
    note_fail "$label" "a passing run kept its temp folder: $leftover"
  else
    note_ok "$label" "exit 0 and no leftover folder"
  fi
}

# assert_failure_keeps <label> <script> <strip-path: yes|no>: the script must
# exit non-zero, keep its folder, and print that folder's path.
assert_failure_keeps() {
  local label="$1" script="$2" strip="$3" runs out rc leftover printed
  local printed_resolved leftover_resolved
  runs="$(mktemp -d "$CLEANUP_WORK/runs-fail-$label.XXXXXX")" || { note_fail "$label" "could not create its runs directory"; return; }
  if [ "$strip" = yes ]; then
    # Deterministic failure through a REAL exit path of the selftest: with
    # seq unreachable the required-utility guard exits 99 after the trap is
    # installed (no repo file is mutated for this). rm remains reachable, so
    # a mutant that removes the folder on failure is still caught.
    out="$(env -i TMPDIR="$runs" PATH="$FAILBIN" HOME="$CLEANUP_WORK" "$(command -v bash)" "$script" 2>&1)"
    rc=$?
  else
    out="$(TMPDIR="$runs" bash "$script" 2>&1)"
    rc=$?
  fi
  printf '%s\n' "$out" > "$CLEANUP_WORK/out-fail-$label.log"
  if [ "$rc" -eq 0 ]; then
    note_fail "$label" "expected a failing run (non-zero), got 0"
    return
  fi
  leftover="$(find "$runs" -maxdepth 1 -type d -name 'omnipus-lint-hook-selftest.*' | head -1)"
  if [ -z "$leftover" ]; then
    note_fail "$label" "a failing run (rc=$rc) removed its temp folder"
    return
  fi
  printed="$(sed -n 's/^\[selftest\] artifacts retained: //p' "$CLEANUP_WORK/out-fail-$label.log" | tail -1)"
  if [ -z "$printed" ]; then
    note_fail "$label" "the failing run printed no retained-folder path"
    return
  fi
  printed_resolved="$(resolved "$printed")" || printed_resolved=""
  leftover_resolved="$(resolved "$leftover")" || leftover_resolved=""
  if [ -z "$printed_resolved" ] || [ "$printed_resolved" != "$leftover_resolved" ]; then
    note_fail "$label" "printed path '$printed' does not match the kept folder '$leftover'"
  else
    note_ok "$label" "exit $rc; folder kept and its path printed"
  fi
}

build_failbin() {
  FAILBIN="$CLEANUP_WORK/failbin"
  mkdir -p "$FAILBIN" || return 1
  local u
  # Every utility the selftest requires, except seq: its absence trips the
  # selftest's real required-utility guard (exit 99). rm stays resolvable —
  # a delete-on-failure mutant must be caught, not silenced by a PATH where
  # rm cannot run.
  for u in bash git dirname basename mktemp mkdir cp chmod grep sort uniq tr cut sed awk xargs wc cat readlink realpath tee env touch find head tail date; do
    ln -s "$(command -v "$u")" "$FAILBIN/$u" || return 1
  done
  ln -s "$(command -v rm)" "$FAILBIN/rm" || return 1
  return 0
}

# --self-test: two synthetic rule mutants must each be caught. A check that
# catches nothing (FAILURES 0) or the wrong number is itself red.
if [ "${1:-}" = "--self-test" ]; then
  setup_work || exit 2
  FAKE_KEEP="$CLEANUP_WORK/fake-keep"
  FAKE_REMOVE="$CLEANUP_WORK/fake-remove"
  cat > "$FAKE_KEEP" <<'FAKE'
#!/usr/bin/env bash
set -u
TMP="$(mktemp -d "${TMPDIR:-/tmp}/omnipus-lint-hook-selftest.XXXXXX")"
trap 'printf "[selftest] artifacts retained: %s\n" "$TMP"' EXIT
exit 0
FAKE
  cat > "$FAKE_REMOVE" <<'FAKE'
#!/usr/bin/env bash
set -u
TMP="$(mktemp -d "${TMPDIR:-/tmp}/omnipus-lint-hook-selftest.XXXXXX")"
trap 'rm -rf -- "$TMP"' EXIT
printf 'boom\n' >&2
exit 3
FAKE
  assert_success_cleans fake-keep "$FAKE_KEEP"
  assert_failure_keeps fake-remove "$FAKE_REMOVE" no
  if [ "$FAILURES" -eq 2 ]; then
    printf 'ok   [--self-test]: both synthetic mutants were caught\n'
    exit 0
  fi
  printf 'FAIL [--self-test]: expected exactly 2 caught mutants, counted %s\n' "$FAILURES" >&2
  exit 1
fi

if [ ! -f "$SELFTEST" ]; then
  printf 'check-pre-push-lint-selftest-cleanup: missing %s\n' "$SELFTEST" >&2
  exit 2
fi
setup_work || exit 2
build_failbin || exit 2

# (a) a passing self-test run removes its own temp folder (the full suite).
assert_success_cleans real "$SELFTEST"
# (c) #2256: the same passing run must also hold under a slash-terminated
# TMPDIR (the default macOS shape) and (d) under a TMPDIR reached through a
# symlink — both made the selftest's own controls fail with exit 99 before the
# selftest canonicalized its mktemp path.
assert_success_cleans tmpdir-slash "$SELFTEST" slash
assert_success_cleans tmpdir-symlink "$SELFTEST" symlink
# (b) a failing run keeps the folder and prints its path (real exit path 99).
assert_failure_keeps real-fail "$SELFTEST" yes

if [ "$FAILURES" -ne 0 ]; then
  printf 'check-pre-push-lint-selftest-cleanup: FAIL - %s assertion(s) failed\n' "$FAILURES" >&2
  exit 1
fi
printf 'ok [pre-push-lint-selftest-cleanup]: the #2252 temp-folder rule holds on both halves\n'
exit 0
