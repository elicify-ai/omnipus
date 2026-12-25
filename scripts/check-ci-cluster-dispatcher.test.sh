#!/usr/bin/env bash
# check-ci-cluster-dispatcher.test.sh
#
# Proof-of-failure companion for check-ci-cluster-dispatcher.sh. A guard that
# cannot fail is no guard (docs/internal/false-green-patterns.md): this proves
# the wrapper goes RED on a dispatcher with the 2026-10-11 bug (the machine
# state read through a flag flyctl does not have), GREEN on the real one, and
# exits 2 when the selfcheck it wraps is missing. Since #2256 it also proves
# neither the real run (Test 1) nor the watchdog mutant (Test 4) leaves any
# process behind: every observed run is scoped to its own TMPDIR and its new
# process ids must all be gone afterwards.

set -m   # every background job becomes its own process group — run_guard relies on it (#2256)
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$SCRIPT_DIR/.." && pwd)"
GUARD="$SCRIPT_DIR/check-ci-cluster-dispatcher.sh"
TMP_DIR="$(mktemp -d /tmp/ci-cluster-dispatcher-test.XXXXXX)"

# #2256: the fake console never ends by itself, so a mutant selfcheck run that
# leaks (or an interrupted run) leaves processes behind forever. Every observed
# run below is scoped to its own tmp tree: LEAK_SCOPES lists the tmp prefixes
# handed to the guard, so only processes THIS run created are ever matched —
# never the leftovers of another session or an earlier run of this test.
LEAK_SCOPES=''
leak_pids() {
  local s
  for s in $LEAK_SCOPES; do pgrep -f "$s" 2>/dev/null || true; done | sort -u
}
show_pids() { ps -o pid=,args= -p "$(printf '%s\n' "$1" | paste -sd, -)" 2>/dev/null | sed 's/^/    | /'; }
# assert_no_new_leaks <label> <before-pids>: after the run, a grace for
# sub-second strays, then every scoped pid this run added must be gone.
# Anything left is printed, killed (this run's own leftovers) and fails.
assert_no_new_leaks() {
  local label="$1" before="$2" new count
  sleep 3
  new="$(comm -13 <(printf '%s\n' "$before") <(leak_pids))"
  if [ -n "$new" ]; then
    count="$(printf '%s\n' "$new" | wc -l | tr -d ' ')"
    echo "  FAIL [$label-leaks]: this run left $count process(es) behind:"
    show_pids "$new"
    printf '%s\n' "$new" | xargs kill -9 2>/dev/null || true
    FAIL=$((FAIL + 1))
  else
    echo "  PASS [$label-leaks]: no process left behind"; PASS=$((PASS + 1))
  fi
}
# run_guard <outfile> [ENV=value]...: the guard as a background job — its own
# process group under set -m, its pid recorded for stop_guards — then waited:
# a trapped signal interrupts wait, so the INT/TERM cleanup below runs without
# waiting the guard out, and rc is still the guard's real exit.
GUARD_PIDS=''
rc=0
run_guard() {
  local out="$1"; shift
  env "$@" bash "$GUARD" >"$out" 2>&1 &
  local p=$!
  GUARD_PIDS="$GUARD_PIDS $p"
  wait "$p"; rc=$?
}
# stop_guards: KILL each recorded guard's whole group outright (by pgid —
# never by a name pattern). The machines here are fake and the requirement
# (#2256) is that nothing survives an interrupted run.
# shellcheck disable=SC2329  # invoked indirectly, via `trap ... EXIT`
stop_guards() {
  local g
  for g in $GUARD_PIDS; do
    [ -n "$g" ] || continue
    kill -0 -- "-$g" 2>/dev/null && kill -KILL -- "-$g" 2>/dev/null
  done
}
# Hygiene net for a red or interrupted run: reap whatever the scopes still hold.
# shellcheck disable=SC2329  # invoked indirectly, via `trap ... EXIT`
reap_leaks() {
  local pids
  pids="$(leak_pids)"
  [ -z "$pids" ] && return 0
  echo "  NOTE: reaping processes this run left behind:"
  show_pids "$pids"
  printf '%s\n' "$pids" | xargs kill -9 2>/dev/null || true
}
# One trap per signal (bash keeps only the last): clean the guard trees, the
# scoped leftovers, and this run's tmp dir — on success, failure and interrupt.
# Signal caveat (verified on bash 5.3 and 3.2 with the lead-sigint harness in
# this job's workspace): a shell started with & plainly has SIGINT IGNORED and
# can never trap it — a SIGINT reaches these traps only when this test is
# started with the default INT disposition restored (or from a pty); TERM
# works either way. A group signal (harness group-kill, terminal Ctrl-C into
# an ungrouped chain) reaches the guard trees directly regardless.
trap 'stop_guards; reap_leaks; rm -rf "$TMP_DIR"' EXIT
trap 'stop_guards; reap_leaks; exit 130' INT
trap 'stop_guards; reap_leaks; exit 143' TERM

PASS=0
FAIL=0
# want <n>: run mutant test n. GUARD_TESTS="4 6" runs only those (each mutant test is a
# full selfcheck run, so the whole file takes longer than 20 minutes); unset runs them all.
want() { [ -z "${GUARD_TESTS:-}" ] || [[ " $GUARD_TESTS " == *" $1 "* ]]; }
check() { # label expected actual
  if [ "$3" -eq "$2" ]; then
    echo "  PASS [$1]: exit $3 (expected $2)"; PASS=$((PASS + 1))
  else
    echo "  FAIL [$1]: exit $3 (expected $2)"; FAIL=$((FAIL + 1))
  fi
}

echo "=== check-ci-cluster-dispatcher self-test ==="

echo "Test 1: the real dispatcher passes — and leaves no process behind (#2256)"
LEAK_SCOPES="$TMP_DIR/real-fake"; mkdir -p "$LEAK_SCOPES"
before_real="$(leak_pids)"
run_guard "$TMP_DIR/real.out" "TMPDIR=$LEAK_SCOPES"
[ "$rc" -eq 0 ] || sed 's/^/    | /' "$TMP_DIR/real.out"
check "real-dispatcher" 0 "$rc"
assert_no_new_leaks "real-dispatcher" "$before_real"

echo "Test 2: a dispatcher that reads the machine state with --json is caught, for the intended reason"
# The mutant must live in a tree shaped like the repo (deploy/ci-worker/ci-cluster.sh next to
# runci.sh, two levels under a root git can resolve refs in), or ci-cluster.sh dies with exit 2
# on a missing runci.sh BEFORE it reaches the mutated line and the test proves nothing.
MUT_DIR="$TMP_DIR/mutant/deploy/ci-worker"
mkdir -p "$MUT_DIR" "$TMP_DIR/control/deploy/ci-worker"
cp "$REPO/deploy/ci-worker/runci.sh" "$MUT_DIR/runci.sh"
cp "$REPO/deploy/ci-worker/runci.sh" "$TMP_DIR/control/deploy/ci-worker/runci.sh"
cp "$REPO/deploy/ci-worker/ci-cluster.sh" "$TMP_DIR/control/deploy/ci-worker/ci-cluster.sh"
# shellcheck disable=SC2016 # the pattern is a literal sed regex, not a shell expansion
sed 's|fly machine status "\$1" --app "\$APP" 2>/dev/null|fly machine status "$1" --app "$APP" --json 2>/dev/null|' \
  "$REPO/deploy/ci-worker/ci-cluster.sh" > "$MUT_DIR/ci-cluster.sh"
GIT_DIR_ABS="$(git -C "$REPO" rev-parse --absolute-git-dir)"
if cmp -s "$REPO/deploy/ci-worker/ci-cluster.sh" "$MUT_DIR/ci-cluster.sh"; then
  echo "  FAIL [mutant-built]: the mutation did not change ci-cluster.sh, so this test proves nothing"
  FAIL=$((FAIL + 1))
else
  # Control: an UNMUTATED copy in the same layout must pass, or the layout (not the mutation) is what fails.
  run_guard "$TMP_DIR/control.out" "GIT_DIR=$GIT_DIR_ABS" "CI_CLUSTER_UNDER_TEST=$TMP_DIR/control/deploy/ci-worker/ci-cluster.sh"
  [ "$rc" -eq 0 ] || sed 's/^/    | /' "$TMP_DIR/control.out"
  check "unmutated-copy-in-mutant-layout" 0 "$rc"
  run_guard "$TMP_DIR/mutant.out" "GIT_DIR=$GIT_DIR_ABS" "CI_CLUSTER_UNDER_TEST=$MUT_DIR/ci-cluster.sh"
  check "mutant-dispatcher" 1 "$rc"
  # The reason, not just the exit code: the dispatcher reached the mutated state read, got no
  # state back (the fake flyctl rejects --json), and refused the machine.
  if grep -q 'selfcheck FAIL: (1) expected exit 0, got 2: .*cannot read the state of machine' "$TMP_DIR/mutant.out" \
    && ! grep -q -e 'missing' -e 'cannot resolve ref' -e 'md5' "$TMP_DIR/mutant.out"; then
    echo "  PASS [mutant-reason]: failed on the unreadable machine state, as intended"; PASS=$((PASS + 1))
  else
    echo "  FAIL [mutant-reason]: the mutant failed for some other reason:"; sed 's/^/    | /' "$TMP_DIR/mutant.out"
    FAIL=$((FAIL + 1))
  fi
fi

echo "Test 3: a tree without the selfcheck exits 2 (never a silent green)"
mkdir -p "$TMP_DIR/empty"
run_guard /dev/null "REPO_ROOT=$TMP_DIR/empty"; check "missing-selfcheck" 2 "$rc"

if want 4; then
echo "Test 4: a dispatcher whose watchdog never probes is caught by selfcheck case 8, for the intended reason"
# The 2026-10-18 hang: with no probing the dead-but-open console is never ended. The selfcheck's
# fake console never ends by itself, so the mutant must fail on the case's own 40s cap
# assertion, not on a setup/syntax error.
MUT4_DIR="$TMP_DIR/mutant4/deploy/ci-worker"
mkdir -p "$MUT4_DIR"
cp "$REPO/deploy/ci-worker/runci.sh" "$MUT4_DIR/runci.sh"
# shellcheck disable=SC2016 # literal sed pattern, not a shell expansion
sed 's|\[ "\$watched" -lt "\$WATCH_INTERVAL" \] && continue|continue|' \
  "$REPO/deploy/ci-worker/ci-cluster.sh" > "$MUT4_DIR/ci-cluster.sh"
if cmp -s "$REPO/deploy/ci-worker/ci-cluster.sh" "$MUT4_DIR/ci-cluster.sh"; then
  echo "  FAIL [mutant4-built]: the mutation did not change ci-cluster.sh, so this test proves nothing"
  FAIL=$((FAIL + 1))
else
  # #2256: the same run is observed for leftover processes, scoped to this
  # run's tree — with a broken watchdog the console never ends by itself, so
  # the old cap (which killed only the dispatcher pid) left the console AND an
  # orphaned tier job waiting on it forever. The scope is the mutant4 prefix,
  # so both surfaces match: the console/stand-ins carry
  # $TMP_DIR/mutant4-fake/... (the TMPDIR handed to the guard) and the tier
  # job carries $TMP_DIR/mutant4/... (its mutant tree). On the fixed selfcheck
  # the cap reaps the whole tree.
  LEAK_SCOPES="$LEAK_SCOPES $TMP_DIR/mutant4"; mkdir -p "$TMP_DIR/mutant4-fake"
  before_mut4="$(leak_pids)"
  run_guard "$TMP_DIR/mutant4.out" "SELFCHECK_HANG_CAP=20" "TMPDIR=$TMP_DIR/mutant4-fake" "GIT_DIR=$GIT_DIR_ABS" "CI_CLUSTER_UNDER_TEST=$MUT4_DIR/ci-cluster.sh"
  check "mutant4-no-watchdog" 1 "$rc"
  assert_no_new_leaks "mutant4" "$before_mut4"
  if grep -q 'selfcheck FAIL: (8) expected STALLED exit 1 within the cap, got 143' "$TMP_DIR/mutant4.out" \
    && ! grep -q -e 'missing' -e 'cannot resolve ref' -e 'syntax error' "$TMP_DIR/mutant4.out"; then
    echo "  PASS [mutant4-reason]: failed on case 8's hang assertion, as intended"; PASS=$((PASS + 1))
  else
    echo "  FAIL [mutant4-reason]: the mutant failed for some other reason:"; sed 's/^/    | /' "$TMP_DIR/mutant4.out" | tail -20
    FAIL=$((FAIL + 1))
  fi
fi

fi

if want 5; then
echo "Test 5: a runci.sh without its HUP/INT/TERM traps is caught by selfcheck case 11, for the intended reason"
# The selfcheck takes the trap statements from runci.sh itself and runs them in a child, so a
# runner whose traps were deleted must fail the case's named assertions (not a setup error).
MUT5_DIR="$TMP_DIR/mutant5/deploy/ci-worker"
mkdir -p "$MUT5_DIR"
cp "$REPO/deploy/ci-worker/ci-cluster.sh" "$REPO/deploy/ci-worker/ci-cluster-selfcheck.sh" "$MUT5_DIR/"
sed -E "/^trap '.*' (HUP|INT|TERM)\$/d" "$REPO/deploy/ci-worker/runci.sh" > "$MUT5_DIR/runci.sh"
if cmp -s "$REPO/deploy/ci-worker/runci.sh" "$MUT5_DIR/runci.sh"; then
  echo "  FAIL [mutant5-built]: the mutation did not change runci.sh, so this test proves nothing"
  FAIL=$((FAIL + 1))
else
  run_guard "$TMP_DIR/mutant5.out" "GIT_DIR=$GIT_DIR_ABS" "REPO_ROOT=$TMP_DIR/mutant5"
  check "mutant5-no-traps" 1 "$rc"
  if grep -q 'selfcheck FAIL: (11) runci.sh does not carry exactly the three HUP/INT/TERM trap statements' "$TMP_DIR/mutant5.out" \
    && grep -q 'selfcheck FAIL: (11) the real runci.sh wrote no KILLED trailer for SIGHUP' "$TMP_DIR/mutant5.out" \
    && ! grep -v '^selfcheck FAIL: (18)' "$TMP_DIR/mutant5.out" | grep -q -e 'missing' -e 'cannot resolve ref' -e 'syntax error'; then
    echo "  PASS [mutant5-reason]: failed on case 11's trap assertions, as intended"; PASS=$((PASS + 1))
  else
    echo "  FAIL [mutant5-reason]: the mutant failed for some other reason:"; sed 's/^/    | /' "$TMP_DIR/mutant5.out" | tail -20
    FAIL=$((FAIL + 1))
  fi
fi

fi

# mutant_tree <n> <file-to-mutate> <sed-expr>: copy the three worker scripts into
# $TMP_DIR/mutant<n>/deploy/ci-worker, apply the sed expression to <file-to-mutate>
# only, and fail the test if the copy is identical (a mutation that changes nothing proves nothing).
mutant_tree() {
  local n="$1" target="$2" expr="$3" d="$TMP_DIR/mutant$1/deploy/ci-worker"
  mkdir -p "$d"
  cp "$REPO/deploy/ci-worker/ci-cluster.sh" "$REPO/deploy/ci-worker/ci-cluster-selfcheck.sh" "$REPO/deploy/ci-worker/runci.sh" "$d/"
  sed -E "$expr" "$REPO/deploy/ci-worker/$target" > "$d/$target.new" && mv "$d/$target.new" "$d/$target"
  if cmp -s "$REPO/deploy/ci-worker/$target" "$d/$target"; then
    echo "  FAIL [mutant$n-built]: the mutation did not change $target, so this test proves nothing"
    FAIL=$((FAIL + 1)); return 1
  fi
  run_guard "$TMP_DIR/mutant$n.out" "GIT_DIR=$GIT_DIR_ABS" "REPO_ROOT=$TMP_DIR/mutant$n"
  return 0
}
# expect_named <n> <label> <fixed-string>...: the mutant exited 1 and printed every named line
expect_named() {
  local n="$1" label="$2" ok=1 want; shift 2
  check "$label-exit" 1 "$rc"
  for want in "$@"; do grep -qF -e "$want" "$TMP_DIR/mutant$n.out" || ok=0; done
  if [ "$ok" -eq 1 ] && ! grep -v '^selfcheck FAIL: (18)' "$TMP_DIR/mutant$n.out" | grep -q -e 'missing' -e 'cannot resolve ref' -e 'syntax error'; then
    echo "  PASS [$label-reason]: failed on the named assertion(s), as intended"; PASS=$((PASS + 1))
  else
    echo "  FAIL [$label-reason]: the mutant did not fail on the named assertion(s):"; sed 's/^/    | /' "$TMP_DIR/mutant$n.out" | tail -20
    FAIL=$((FAIL + 1))
  fi
}

echo "Test 6: a runner that resets its traps at run time passes case 11 but is caught by case 18 (the actual runner)"
# POSIX append form ("a\" with the text on the NEXT line): GNU's one-line
# "a text" is a GNU extension BSD sed rejects, which left mutant 6 unbuilt on
# macOS. Both seds build the same mutant from this form.
if want 6 && mutant_tree 6 runci.sh $'/^trap \'.*\' TERM$/a\\\ntrap - HUP INT TERM'; then
  expect_named 6 mutant6-trap-reset "selfcheck FAIL: (18) the ACTUAL runci.sh wrote no KILLED trailer on SIGHUP" \
    "selfcheck FAIL: (18) the ACTUAL runci.sh wrote no KILLED trailer on SIGINT" \
    "selfcheck FAIL: (18) the ACTUAL runci.sh wrote no KILLED trailer on SIGTERM"
  if grep -q 'selfcheck FAIL: (11)' "$TMP_DIR/mutant6.out"; then
    echo "  FAIL [mutant6-case11-blind]: case 11 caught the reset itself, so the mutant no longer shows case 18 is needed"; FAIL=$((FAIL + 1))
  else
    echo "  PASS [mutant6-case11-blind]: case 11 alone does not see the reset; case 18 does"; PASS=$((PASS + 1))
  fi
fi
echo "Test 7: the original shared run-log behaviour (no attempt or pid in the name, no noclobber create) is caught by case 19"
echo "Test 7: a runner log name that omits the attempt and pid (the same-second collision) is caught by case 19"
if want 7 && mutant_tree 7 runci.sh 's/-\$\{safe_attempt\}-\$\$\.log/.log/;/^\( set -C; : > /d'; then
  expect_named 7 mutant7-shared-log "selfcheck FAIL: (19) two attempts in the same second share one run-log path"
fi

echo "Test 8: a dispatcher that accepts a log with two attempt identities is caught by case 20"
if want 8 && mutant_tree 8 ci-cluster.sh 's/-gt 1 \]/-gt 99 ]/'; then
  expect_named 8 mutant8-mixed-log "selfcheck FAIL: (20a) an old attempt's PASS certified the unfinished current attempt" \
    "selfcheck FAIL: (20b) mixed-attempt evidence was accepted as verified"
fi

echo "Test 9: the whole selfcheck passes when it inherits RUNCI_AS_CI=1 (as inside the Fly lint gate)"
if want 9; then
  run_guard "$TMP_DIR/inherit.out" "RUNCI_AS_CI=1" "GIT_DIR=$GIT_DIR_ABS"
  check "inherited-RUNCI_AS_CI" 0 "$rc"
fi

echo "Test 10: a selfcheck that does not clear RUNCI_AS_CI is caught when the variable is inherited"
if want 10 && RUNCI_AS_CI=1 mutant_tree 10 ci-cluster-selfcheck.sh '/^unset RUNCI_AS_CI$/d;s/env -u RUNCI_AS_CI //'; then
  expect_named 10 mutant10-inherited-env "selfcheck FAIL: (19) fixture: a prologue run announced no RUNLOG"
fi

echo ""
echo "Results: ${PASS} passed, ${FAIL} failed"
[ "$FAIL" -eq 0 ] || exit 1
echo "All assertions passed."
exit 0
