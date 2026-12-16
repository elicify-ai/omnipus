# working tree (teamb/2181-tests; product = release f3b441f5597ce0...)
# Red proof round 10 (runner c): the #1231 file with both rows — stored-once
# and the restart variant (interrupted tool call).
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red11

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red11/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red11/vet.exit
if [ "$(cat out-2181-ta-red11/vet.exit)" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red11/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestMessageToStoppedHelper_StoredOnce_1231|TestMessageToStoppedHelper_InterruptedToolCall_1231)$' ./pkg/agent/ > out-2181-ta-red11/stored_once_1231.log 2>&1
echo "exit=$?" > out-2181-ta-red11/stored_once_1231.exit
