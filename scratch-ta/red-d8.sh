# working tree after a3146aa38 (teamb/2181-tests; product = release f3b441f5597ce0...)
# Red proof round 8 (runner d): the steer file with row 2b (the developer's loss
# window, deterministic via reviveBeforeReservationTestHook) — test 10 all three
# rows under -race -count=3. Rows 1/2 proven in round 6; 2b is new.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red8c

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red8c/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red8c/vet.exit
if [ "$(cat out-2181-ta-red8c/vet.exit)" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red8c/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -race -count=3 -timeout 45m -p 1 -v -run '^TestSteerDuringRedirect_DeliveredOnceNotFailed$' ./pkg/agent/ > out-2181-ta-red8c/steer10-race.log 2>&1
echo "exit=$?" > out-2181-ta-red8c/steer10-race.exit
