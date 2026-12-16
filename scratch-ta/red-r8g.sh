# Version-marked round 8g — row-2b rerun after fixing the round-8f DEADLOCK
# in the test's own barrier: the hook used one sync.Once to park the steer's
# revive, but Once.Do's second caller (the resume half's own hook call, the
# redirect's revival) blocks on the Once's mutex until the first caller's
# closure RETURNS — which only happens after the resume half completes.
# Round 8f hung 44m57s inside that cycle (stacks: goroutine 61 in
# sync.(*Once).doSlow ← sr2181ResumeHalf; goroutine 117 in <-release ←
# executeSteer). The barrier is now an atomic CAS: the first caller parks,
# later callers pass at once. Steer sha256 below is the CAS-fixed copy
# (4f63e3fcd2c9cc699641e2e3787d4611139b6a38fe756a48762c08610ef1e4b9);
# vetted clean (runner-b, 184s, exit 0) before this run.
# Fresh worktree /workspace/scratch/2181-tests-r8e, HEAD 30a42b8f2 + the two
# copied test files. The marker proves which copy ran.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red8g

{
  echo "copy marker: worktree 2181-tests-r8e at $(git rev-parse HEAD 2>/dev/null || echo no-git)"
  echo "steer_redirect_2181_test.go sha256: $(sha256sum pkg/agent/steer_redirect_2181_test.go | cut -d' ' -f1)"
  echo "row-2b test-name occurrences in the source: $(grep -c 'row 2b steer saw the stop' pkg/agent/steer_redirect_2181_test.go)"
  echo "row-2b subtest function-line: $(grep -n 'row 2b steer saw the stop' pkg/agent/steer_redirect_2181_test.go | head -1)"
} > out-2181-ta-red8g/marker.log

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red8g/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red8g/vet.exit
if [ "$(cat out-2181-ta-red8g/vet.exit)" != "exit=0" ]; then
  echo "VET FAILED - tests not started" >> out-2181-ta-red8g/marker.log
  echo "VET FAILED - tests not started" > out-2181-ta-red8g/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -race -count=3 -timeout 20m -p 1 -v -run '^TestSteerDuringRedirect_DeliveredOnceNotFailed$' ./pkg/agent/ > out-2181-ta-red8g/steer10-race.log 2>&1
echo "exit=$?" > out-2181-ta-red8g/steer10-race.exit
echo "row_2b RUN-line occurrences in the run log: $(grep -c 'row_2b' out-2181-ta-red8g/steer10-race.log)" >> out-2181-ta-red8g/marker.log
echo "test duration lines:" >> out-2181-ta-red8g/marker.log
grep -E -- "--- (PASS|FAIL):" out-2181-ta-red8g/steer10-race.log >> out-2181-ta-red8g/marker.log 2>/dev/null || true
