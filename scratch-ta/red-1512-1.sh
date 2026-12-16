# 5fc34298e RED round 1, #1512 test 15 (lead order 16 Dec, PM 06:04Z pass value
# from the CA): a message a person sends INSIDE the Stop grace must not run
# after the Stop — dropped and reported discarded like queued steering at Stop.
# Version marker below proves which copy runs: stop_grace_input_1512_test.go
# sha256 must be e4400158903663a78e1df5b8fe9e5103736f928b730b8286e359f63649c42906.
# The two tests: TestStopGraceMessage_DiscardedNotRun_1512 (row 1, the RED
# row) and TestStopGraceMessage_AfterGraceRunsNormally_1512 (row 2, the
# control, must PASS on release). Worktree /workspace/scratch/2181-reaim,
# detached at 5fc34298e; the grace var cancelHardAbortDelay is shrunk to 1 s
# by the test itself (cancel.go:38's own test-shrink covenant).
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-1512red1

{
  echo "copy marker: worktree 2181-reaim at $(git rev-parse HEAD 2>/dev/null || echo no-git)"
  echo "stop_grace_input_1512_test.go sha256: $(sha256sum pkg/agent/stop_grace_input_1512_test.go | cut -d' ' -f1)"
  echo "row markers (1=discarded-not-run, 1=control-runs-normally): $(grep -c 'func TestStopGraceMessage_DiscardedNotRun_1512' pkg/agent/stop_grace_input_1512_test.go)/$(grep -c 'func TestStopGraceMessage_AfterGraceRunsNormally_1512' pkg/agent/stop_grace_input_1512_test.go)"
} > out-2181-ta-1512red1/marker.log

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-1512red1/vet.log 2>&1
echo "exit=$?" > out-2181-ta-1512red1/vet.exit
if [ "$(cat out-2181-ta-1512red1/vet.exit)" != "exit=0" ]; then
  echo "VET FAILED - tests not started" >> out-2181-ta-1512red1/marker.log
  echo "VET FAILED - tests not started" > out-2181-ta-1512red1/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -race -count=3 -timeout 20m -p 1 -v -run '^TestStopGrace' ./pkg/agent/ > out-2181-ta-1512red1/grace15-race.log 2>&1
echo "exit=$?" > out-2181-ta-1512red1/grace15-race.exit
{
  echo "verdict lines:"
  grep -E -- "--- (PASS|FAIL):" out-2181-ta-1512red1/grace15-race.log || true
  echo "race detector lines:"
  grep -c "DATA RACE" out-2181-ta-1512red1/grace15-race.log || true
} >> out-2181-ta-1512red1/marker.log
