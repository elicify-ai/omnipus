# 7677ab323 + working tree (teamb/2181-tests; product = release f3b441f5597ce0ccb8952f6a058...)
# Red proof round 6: final files — attendance (scenario depth), steer 10/11 (generation
# oracle fix), chat-origin (criteria/dod, edge modes, 13.6 registration), queuetext +
# redirect3p (committed state), plan_note (test 8), and the new #1231 stored-once test.
# vet runs FIRST with early exit so a compile error cannot be mistaken for red tests.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red6

go vet -tags goolm,stdjson ./pkg/agent ./pkg/tools > out-2181-ta-red6/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red6/vet.exit
VET=$(cat out-2181-ta-red6/vet.exit)
if [ "$VET" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red6/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestDelegateTool_Redirect_3PChild_NotSteerable$' ./pkg/tools/ > out-2181-ta-red6/redirect3p.log 2>&1
echo "exit=$?" > out-2181-ta-red6/redirect3p.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestAttendance_WhoStartedRoot_Table|TestAttendance_OpenApprovalKeepsWaiting|TestAttendance_ScheduledRootHandBackStaysUnattended|TestAttendance_OrdinaryChatHelperUnchanged|TestHandBackKeepsUnattended_875)$' ./pkg/agent/ > out-2181-ta-red6/attendance.log 2>&1
echo "exit=$?" > out-2181-ta-red6/attendance.exit

go test -tags goolm,stdjson -race -count=3 -timeout 45m -p 1 -v -run '^TestSteerDuringRedirect_DeliveredOnceNotFailed$' ./pkg/agent/ > out-2181-ta-red6/steer10-race.log 2>&1
echo "exit=$?" > out-2181-ta-red6/steer10-race.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestSteerDuringRedirect_NoInternalErrorText$' ./pkg/agent/ > out-2181-ta-red6/steer11.log 2>&1
echo "exit=$?" > out-2181-ta-red6/steer11.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth$' ./pkg/agent/ > out-2181-ta-red6/chatorigin.log 2>&1
echo "exit=$?" > out-2181-ta-red6/chatorigin.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestDelegateQueuedText_NoStopAdvice|TestDelegateQueuedText_MemoryNamed|TestDelegateQueuedText_ConfiguredLimitNamed)$' ./pkg/agent/ > out-2181-ta-red6/queuetext.log 2>&1
echo "exit=$?" > out-2181-ta-red6/queuetext.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestExecutePlanNote_NoInventedQueue$' ./pkg/tools/ > out-2181-ta-red6/plan_note.log 2>&1
echo "exit=$?" > out-2181-ta-red6/plan_note.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestMessageToStoppedHelper_StoredOnce_1231$' ./pkg/agent/ > out-2181-ta-red6/stored_once_1231.log 2>&1
echo "exit=$?" > out-2181-ta-red6/stored_once_1231.exit
