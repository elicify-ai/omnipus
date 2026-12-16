# 7677ab323 + working tree (teamb/2181-tests; product = release f3b441f5597ce0ccb8952f6a058...)
# working tree after round 6 (teamb/2181-tests; product = release f3b441f5597ce0...)
# Red proof round 7: attendance (48-text tail for the StartTaskNow rows) and
# chat-origin (criteria/dod object shape). All other files already proven in round 6.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red7

go vet -tags goolm,stdjson ./pkg/agent ./pkg/tools > out-2181-ta-red7/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red7/vet.exit
VET=$(cat out-2181-ta-red7/vet.exit)
if [ "$VET" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red7/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestAttendance_WhoStartedRoot_Table|TestAttendance_OpenApprovalKeepsWaiting|TestAttendance_ScheduledRootHandBackStaysUnattended|TestAttendance_OrdinaryChatHelperUnchanged|TestHandBackKeepsUnattended_875)$' ./pkg/agent/ > out-2181-ta-red7/attendance.log 2>&1
echo "exit=$?" > out-2181-ta-red7/attendance.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth$' ./pkg/agent/ > out-2181-ta-red7/chatorigin.log 2>&1
echo "exit=$?" > out-2181-ta-red7/chatorigin.exit

