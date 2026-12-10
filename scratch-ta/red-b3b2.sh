# 5f2d6591436a3dc3dd15d8bb887e0b82c332df5b (worktree head; product = release f3b441f5597ce0ccb8952f6a054058db51fa5b39)
# Red proof for #2181 tests 2, 3, 7 (B3/B2): pkg/tools test 3, pkg/agent tests 2+7.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestDelegateDescription_StopAllNamesTree$' ./pkg/tools/ > out-2181-ta-red/tools.log 2>&1
echo "exit=$?" > out-2181-ta-red/tools.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestDelegateQueuedText_(NoStopAdvice|MemoryNamed|ConfiguredLimitNamed)$' ./pkg/agent/ > out-2181-ta-red/agent.log 2>&1
echo "exit=$?" > out-2181-ta-red/agent.exit

go vet -tags goolm,stdjson ./pkg/tools > out-2181-ta-red/vet-tools.log 2>&1
echo "exit=$?" > out-2181-ta-red/vet-tools.exit

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red/vet-agent.log 2>&1
echo "exit=$?" > out-2181-ta-red/vet-agent.exit
