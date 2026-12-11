# working tree (teamb/2181-tests; product = release f3b441f5597ce0...)
# Red proof round 9 (runner a): attendance (non-fatal settle wait for the
# StartTaskNow rows) and chat-origin (create_plan dod judgment removed).
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red9

go vet -tags goolm,stdjson ./pkg/agent > out-2181-ta-red9/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red9/vet.exit
if [ "$(cat out-2181-ta-red9/vet.exit)" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red9/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestAttendance_WhoStartedRoot_Table|TestAttendance_OpenApprovalKeepsWaiting|TestAttendance_ScheduledRootHandBackStaysUnattended|TestAttendance_OrdinaryChatHelperUnchanged|TestHandBackKeepsUnattended_875)$' ./pkg/agent/ > out-2181-ta-red9/attendance.log 2>&1
echo "exit=$?" > out-2181-ta-red9/attendance.exit

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth$' ./pkg/agent/ > out-2181-ta-red9/chatorigin.log 2>&1
echo "exit=$?" > out-2181-ta-red9/chatorigin.exit
