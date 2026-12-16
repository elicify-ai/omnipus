# 5f2d6591436a3dc3dd15d8bb887e0b82c332df5b (worktree head; product = release f3b441f5597ce0ccb8952f6a054058db51fa5b39)
# Red proof round 3b: steer test 10 (row-1 final wording: no turn await after the steer)
# under -race -count=3, and the second re-aim (TestDelegateTool_Redirect_3PChild_NotSteerable).
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red3b

go vet -tags goolm,stdjson ./pkg/agent ./pkg/tools > out-2181-ta-red3b/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red3b/vet.exit
VET=$(cat out-2181-ta-red3b/vet.exit)
if [ "$VET" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red3b/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -race -count=3 -timeout 45m -p 1 -v -run '^TestSteerDuringRedirect_DeliveredOnceNotFailed$' ./pkg/agent/ > out-2181-ta-red3b/steer10-race.log 2>&1
echo "exit=$?" > out-2181-ta-red3b/steer10-race.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestDelegateTool_Redirect_3PChild_NotSteerable$' ./pkg/tools/ > out-2181-ta-red3b/redirect3p.log 2>&1
echo "exit=$?" > out-2181-ta-red3b/redirect3p.exit
