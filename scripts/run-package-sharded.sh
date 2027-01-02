#!/usr/bin/env bash
#
# run-package-sharded.sh — compile-once, run-sharded tests of one package.
#
# The one body behind run-gateway-sharded.sh and run-agent-sharded.sh, which
# only name their package and their default timeout, and of the real-Chrome
# job, which calls it with "browser" (pkg/tools/browser). Compiles the package
# once with `go test -c`, partitions the test list into N shards
# (deterministic: SHA-256 of the test name % N), runs the shards in parallel
# with disjoint -run regexes, and merges the logs in shard order. The
# partitioner reads the compiled binary's test list and, when requested,
# the inventory of agent tests run by the dedicated Chrome job.
#
# Options:
#   --shards N     number of shards (default 4)
#   --timeout D    -test.timeout of each binary run
#   --tags T       build tags (default goolm,stdjson)
#   --race         compile with -race (needs cgo, so CGO_ENABLED=1)
#   --part K/P     run only the K-th of P parts of the shards, for a race job
#                  on two machines (#1125). The completeness check then
#                  expects the tests of that part. Without it every shard runs.
#   --serial       run the shards one after the other, each with its own
#                  timeout: the isolated repeat of a part.
#   --exclude-agent-chrome FILE
#                  leave listed agent tests to the dedicated Chrome job
#                  (non-race agent runs only, without --part)
#   --out FILE     also write the combined log to FILE
#   --binary PATH  compile to PATH and keep it
#
# Hardened per the run-test review of 2026-10-30 (review-6b-tests.md):
#   - HIGH 1: every shard runs with the PACKAGE DIRECTORY as its working
#     directory, mirroring `go test` semantics. `go test` runs a package's
#     tests from the package dir; a `go test -c` binary started from the
#     repo root does not, and pkg/agent has tests reading relative paths
#     (e.g. context_todos_q2_test.go's testdata/todo_rule_q2.txt). The
#     binary path and every -test.* flag we pass are absolute/flag-only.
#   - HIGH 2: the partition step can no longer fail silently. The old
#     `mapfile -t REGEXES < <(python3 ...)` ignored the partitioner's exit
#     status (a process substitution's status is never the mapped
#     command's, even under set -euo pipefail): a failed partition meant
#     zero shards, zero tests, and a green exit. The partitioner output is
#     now captured, its exit checked, and the shard count asserted.
#   - After the run, the completeness check requires a top-level result
#     for every runnable test assigned to these shards. The same test list
#     drives partitioning and verification. Tests left to the Chrome job
#     must be in the binary but must not run in these shards.
#   - MEDIUM 5: all temp paths live under a unique `mktemp -d` (the fixed
#     /tmp/agent.test, /tmp/agent-shard-N.log and /tmp/agent-combined.log
#     collided across two invocations on one runner) and are cleaned up on
#     exit; the combined log is what reaches stdout / --out.
#   - MEDIUM 4 (CGO parity): the compile keeps CGO_ENABLED=0 for non-race
#     builds. The review suspected a drift from "runner default"; in fact
#     the pre-sharding step ran under the test-shards JOB env, which pins
#     CGO_ENABLED=0 for every unit shard (pr.yml, test-shards job env), so
#     the effective value never changed — and pkg/agent has no cgo-gated
#     files at all (-test.list is identical under CGO_ENABLED=0 and =1,
#     /workspace/logs/t6/ci4-agent-cgo-parity.log). Keeping the explicit
#     0 makes the script independent of the ambient environment.
#
# The gateway compile, MEDIUM 4 as well: like pkg/agent it keeps the 0 of the
# test-shards job env, with one difference. This forced 0 additionally
# compiles the three `//go:build !cgo` test files of pkg/gateway
# (browser_webrtc_qa_test.go, rest_agent_reload_race_test.go,
# rest_more_reload_race_test.go) that a CGO_ENABLED=1 compile would exclude,
# i.e. the sharded path runs a superset (landed #1487 part 1).
#
# Outputs the combined test log to stdout. Exits non-zero on real failure.
# Exit code and output are suitable for the workflow steps' carve-outs
# (DATA RACE, --- FAIL) and flake filters.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PKG="${1:-}"
case "$PKG" in
  gateway|agent) PKG_DIR="pkg/$PKG"; shift ;;
  browser) PKG_DIR="pkg/tools/browser"; shift ;;
  *) echo "usage: run-package-sharded.sh gateway|agent|browser --timeout D [options]" >&2; exit 64 ;;
esac
SHARDS=4
TIMEOUT=""
TAGS="goolm,stdjson"
OUT_LOG=""
BINARY=""
RACE=0
SERIAL=0
PART_ARGS=()
EXCLUSION_ARGS=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --shards) SHARDS="$2"; shift 2 ;;
    --timeout) TIMEOUT="$2"; shift 2 ;;
    --tags) TAGS="$2"; shift 2 ;;
    --out) OUT_LOG="$2"; shift 2 ;;
    --binary) BINARY="$2"; shift 2 ;;
    --race) RACE=1; shift ;;
    --serial) SERIAL=1; shift ;;
    --part) PART_ARGS=(--part "$2"); shift 2 ;;
    --exclude-agent-chrome)
      if [[ $# -lt 2 || -z "$2" ]]; then echo "--exclude-agent-chrome requires a list file" >&2; exit 64; fi
      EXCLUSION_ARGS=(--exclude-agent-chrome "$2"); shift 2 ;;
    *) echo "unknown arg: $1" >&2; exit 64 ;;
  esac
done

if [ -z "$TIMEOUT" ]; then echo "--timeout is required" >&2; exit 64; fi
if [[ ${#EXCLUSION_ARGS[@]} -gt 0 && ( "$PKG" != agent || "$RACE" -ne 0 || ${#PART_ARGS[@]} -gt 0 ) ]]; then
  echo "--exclude-agent-chrome is only for the non-race agent run without --part" >&2
  exit 64
fi

EXPECTED_FILES="$SHARDS"
if [ "${#PART_ARGS[@]}" -gt 0 ]; then
  # Refuse a wrong part before the long compile, never run something else.
  PART="${PART_ARGS[1]}"
  if ! [[ $PART =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] || [ "${BASH_REMATCH[1]}" -gt "${BASH_REMATCH[2]}" ] ||
    [ $((SHARDS % BASH_REMATCH[2])) -ne 0 ]; then
    echo "invalid --part '$PART': want K/P with K from 1 to P and P dividing the $SHARDS shards" >&2
    exit 64
  fi
  EXPECTED_FILES=$((SHARDS / BASH_REMATCH[2]))
fi

cd "$ROOT"

# Unique per-invocation workspace (MEDIUM 5); everything we create lives and
# dies here. A caller-supplied --binary path is outside it and survives.
WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/$PKG-sharded.XXXXXX")"
trap 'rm -rf "$WORKDIR"' EXIT
if [ -z "$BINARY" ]; then
  BINARY="$WORKDIR/$PKG.test"
fi

if [ "$PKG" = gateway ]; then
  # Ensure SPA stub exists (gateway browser tests need it)
  mkdir -p pkg/gateway/spa/assets
  printf '<!doctype html>\n' > pkg/gateway/spa/index.html || true
  touch pkg/gateway/spa/assets/.keep || true
fi

echo "=== $PKG sharded: compile test binary ===" >&2
COMPILE_START=$(date +%s)
if [ "$RACE" -eq 1 ]; then
  # -race requires cgo; force CGO_ENABLED=1 exactly like the race step does.
  CGO_ENABLED=1 go test -c -race -tags "$TAGS" -o "$BINARY" "./$PKG_DIR/" 2>&1
else
  CGO_ENABLED=0 go test -c -tags "$TAGS" -o "$BINARY" "./$PKG_DIR/" 2>&1
fi
COMPILE_END=$(date +%s)
echo "compile: $((COMPILE_END-COMPILE_START))s" >&2

echo "=== $PKG sharded: partition ${SHARDS} ways ===" >&2
# HIGH 2: capture the partitioner output and CHECK it. The old process
# substitution swallowed a failing partitioner and produced a green
# zero-shard run.
if ! PARTITION_OUT="$(python3 scripts/gateway-test-shards.py chunks "$SHARDS" --binary "$BINARY" --out-dir "$WORKDIR/partitions" "${PART_ARGS[@]}" "${EXCLUSION_ARGS[@]}")"; then
  echo "FATAL: test partitioner failed; refusing to run zero shards (old behavior: green exit with no tests)" >&2
  exit 1
fi
mapfile -t CHUNK_FILES <<< "$PARTITION_OUT"
if [ "${#CHUNK_FILES[@]}" -ne "$EXPECTED_FILES" ]; then
  echo "FATAL: partitioner returned ${#CHUNK_FILES[@]} shard files, expected $EXPECTED_FILES" >&2
  exit 1
fi
# Name each shard by its own number: with --part they are not 0..n-1.
SHARD_IDS=()
for FILE in "${CHUNK_FILES[@]}"; do
  FILE="${FILE##*/shard-}"
  SHARD_IDS+=("${FILE%.regexes}")
done

# Independently check every argument BEFORE starting any shard. Count bytes,
# not characters: Linux's per-string argv ceiling is independent of ARG_MAX.
MAX_RUN_REGEX_BYTES=100000
for i in "${!CHUNK_FILES[@]}"; do
  if [ ! -s "${CHUNK_FILES[$i]}" ] || [ ! -r "${CHUNK_FILES[$i]}" ]; then
    echo "FATAL: shard ${SHARD_IDS[$i]} has no readable regex chunks" >&2
    exit 1
  fi
  while IFS= read -r REGEX || [ -n "$REGEX" ]; do
    if [ -z "$REGEX" ]; then
      echo "FATAL: shard ${SHARD_IDS[$i]} has an empty -test.run regex" >&2
      exit 1
    fi
    REGEX_BYTES=$(printf '%s' "$REGEX" | wc -c)
    if [ "$REGEX_BYTES" -gt "$MAX_RUN_REGEX_BYTES" ]; then
      echo "FATAL: shard ${SHARD_IDS[$i]} -test.run regex is $((REGEX_BYTES)) bytes; limit is $MAX_RUN_REGEX_BYTES bytes" >&2
      exit 1
    fi
  done < "${CHUNK_FILES[$i]}"
done

# Run shards in parallel, or one after the other with --serial
PIDS=()
LOGS=()
RUN_START=$(date +%s)
for i in "${!CHUNK_FILES[@]}"; do
  LOG="$WORKDIR/shard-${SHARD_IDS[$i]}.log"
  LOGS+=("$LOG")
  echo "shard ${SHARD_IDS[$i]}: starting (bounded regex chunks)" >&2
  # Chunks are sequential inside a shard; shards still run in parallel.
  # Each invocation keeps the existing timeout and -test.parallel budget.
  (
    set +e
    # HIGH 1: run from the package directory — `go test` runs a package's
    # tests with the package dir as cwd; the compiled binary must too.
    cd "$ROOT/$PKG_DIR" || exit 1
    SHARD_EXIT=0
    # Read the manifest up front so a test reading stdin cannot consume it.
    mapfile -t REGEXES < "${CHUNK_FILES[$i]}"
    for REGEX in "${REGEXES[@]}"; do
      "$BINARY" -test.v -test.timeout "$TIMEOUT" -test.parallel 1 -test.run "$REGEX" >>"$LOG" 2>&1
      CHUNK_EXIT=$?
      if [ "$CHUNK_EXIT" -ne 0 ]; then
        SHARD_EXIT="$CHUNK_EXIT"
      fi
    done
    echo "SHARD_EXIT=$SHARD_EXIT" >> "$LOG"
  ) &
  PIDS+=($!)
  # Its exit is recorded in its log (SHARD_EXIT) and judged after the merge.
  if [ "$SERIAL" -eq 1 ]; then wait "$!" || true; fi
done

echo "=== $PKG sharded: waiting for ${#PIDS[@]} shards ===" >&2
for pid in "${PIDS[@]}"; do
  wait "$pid" || true
done

# Merge logs in shard order (deterministic for flake filter)
COMBINED="$WORKDIR/combined.log"
: > "$COMBINED"
ANY_FAIL=0
for i in "${!LOGS[@]}"; do
  LOG="${LOGS[$i]}"
  if [ -f "$LOG" ]; then
    # Annotate shard boundaries for diagnostics
    {
      echo "=== SHARD ${SHARD_IDS[$i]} START ==="
      cat "$LOG"
      echo "=== SHARD ${SHARD_IDS[$i]} END ==="
    } >> "$COMBINED"
    # Detect shard-level failure (non-zero exit recorded at end of log)
    if grep -q '^SHARD_EXIT=[^0]' "$LOG" 2>/dev/null; then
      ANY_FAIL=1
    fi
    # Also surface bare FAIL lines and DATA RACE for the carve-outs
    if grep -aq 'DATA RACE' "$LOG" 2>/dev/null; then
      echo "DATA RACE seen in shard ${SHARD_IDS[$i]}" >&2
      ANY_FAIL=1
    fi
  else
    # A shard that produced no log at all is a hard failure, not silence.
    echo "FATAL: shard ${SHARD_IDS[$i]} produced no log file" >&2
    ANY_FAIL=1
  fi
done

# If any shard wrote a package-level FAIL line, treat as failure for the filter
if grep -aq '^FAIL[[:space:]]' "$COMBINED" 2>/dev/null; then
  ANY_FAIL=1
fi

if [ -n "$OUT_LOG" ]; then
  cp "$COMBINED" "$OUT_LOG"
fi

cat "$COMBINED"

# Output contract for the workflow steps' carve-outs: a `go test` invocation
# ends a failing package with `FAIL\t<pkg import path>\t<duration>`, and the
# steps' flake filters extract the package FROM that line
# (`grep -aE '^FAIL[[:space:]]' | awk '{print $2}'`). A test binary run
# prints only a bare `FAIL` — no package path — so without this line every
# sharded step's flake filter (and its isolated re-run) is dead code: a
# hang/contention failure would exit without ever being re-classified. Emit
# the same summary shape on failure so the existing filters keep working
# unchanged (run-test review round 2, finding b).
if [ "$ANY_FAIL" -ne 0 ]; then
  RUN_END=$(date +%s)
  printf 'FAIL\tgithub.com/elicify-ai/omnipus/%s\t%ss\n' "$PKG_DIR" "$((RUN_END - RUN_START))"
fi

# Check completeness after printing the combined log so failures retain
# their evidence. With an exclusion, also verify that no excluded test ran.
if ! python3 scripts/gateway-test-shards.py verify "$SHARDS" --binary "$BINARY" --log "$COMBINED" "${PART_ARGS[@]}" "${EXCLUSION_ARGS[@]}"; then
  if [ "${#EXCLUSION_ARGS[@]}" -gt 0 ]; then
    echo "FATAL: completeness check failed — see the diagnostics above" >&2
  else
    echo "FATAL: completeness check failed — the shards did not produce a result for every runnable listed test" >&2
  fi
  exit 1
fi

# Propagate failure so the workflow step fails and the flake filter runs
if [ "$ANY_FAIL" -ne 0 ]; then
  exit 1
fi
exit 0
