# Version-marked round 8f — the row-2b rerun after the real cause was found:
# round 8e's marker proved the runner was NOT stale; the 2b subtest had been
# anchored into test 11 (TestSteerDuringRedirect_NoInternalErrorText) instead
# of test 10, and the -run filter only selects test 10. The block is now
# inside test 10 (steer sha256 below is the post-move copy,
# e6d527592ff562148ab6605bdc47c55443abc5ba42d53e03af5dc9eb51e3b096).
# Fresh worktree /workspace/scratch/2181-tests-r8e, HEAD 30a42b8f2 + the two
# copied test files. The marker proves which copy ran.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red8f

{
  echo "copy marker: worktree 2181-tests-r8e at $(git rev-parse HEAD 2>/dev/null || echo no-git)"
  echo "steer_redirect_2181_test.go sha256: $(sha256sum pkg/agent/steer_redirect_2181_test.go | cut -d' ' -f1)"
  echo "row-2b test-name occurrences in the source: $(grep -c 'row 2b steer saw the stop' pkg/agent/steer_redirect_2181_test.go)"
  echo "row-2b subtest function-line: $(grep -n 'row 2b steer saw the stop' pkg/agent/steer_redirect_2181_test.go | head -1)"
} > out-2181-ta-red8f/marker.log

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red8f/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red8f/vet.exit
if [ "$(cat out-2181-ta-red8f/vet.exit)" != "exit=0" ]; then
  echo "VET FAILED - tests not started" >> out-2181-ta-red8f/marker.log
  echo "VET FAILED - tests not started" > out-2181-ta-red8f/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -race -count=3 -timeout 45m -p 1 -v -run '^TestSteerDuringRedirect_DeliveredOnceNotFailed$' ./pkg/agent/ > out-2181-ta-red8f/steer10-race.log 2>&1
echo "exit=$?" > out-2181-ta-red8f/steer10-race.exit
echo "row_2b RUN-line occurrences in the run log: $(grep -c 'row_2b' out-2181-ta-red8f/steer10-race.log)" >> out-2181-ta-red8f/marker.log
