# 5f2d6591436a3dc3dd15d8bb887e0b82c332df5b (worktree head; product = release f3b441f5597ce0ccb8952f6a054058db51fa5b39)
# Red proof round 3: attendance tests 9/9b/9c/9d/12 (fixture fixes: direct/task edge
# modes, GlobalPolicies-preserving bash ask), tests 10 (-race -count=3) and 11, test 13.
# vet runs FIRST with early exit so a compile error cannot be mistaken for red tests.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red3

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red3/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red3/vet.exit
VET=$(cat out-2181-ta-red3/vet.exit)
if [ "$VET" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red3/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestAttendance_WhoStartedRoot_Table|TestAttendance_OpenApprovalKeepsWaiting|TestAttendance_ScheduledRootHandBackStaysUnattended|TestAttendance_OrdinaryChatHelperUnchanged|TestHandBackKeepsUnattended_875)$' ./pkg/agent/ > out-2181-ta-red3/attendance.log 2>&1
echo "exit=$?" > out-2181-ta-red3/attendance.exit

go test -tags goolm,stdjson -race -count=3 -timeout 45m -p 1 -v -run '^TestSteerDuringRedirect_DeliveredOnceNotFailed$' ./pkg/agent/ > out-2181-ta-red3/steer10-race.log 2>&1
echo "exit=$?" > out-2181-ta-red3/steer10-race.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestSteerDuringRedirect_NoInternalErrorText$' ./pkg/agent/ > out-2181-ta-red3/steer11.log 2>&1
echo "exit=$?" > out-2181-ta-red3/steer11.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth$' ./pkg/agent/ > out-2181-ta-red3/chatorigin.log 2>&1
echo "exit=$?" > out-2181-ta-red3/chatorigin.exit
