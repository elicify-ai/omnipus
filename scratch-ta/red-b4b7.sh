# 5f2d6591436a3dc3dd15d8bb887e0b82c332df5b (worktree head; product = release f3b441f5597ce0ccb8952f6a054058db51fa5b39)
# Red proof, #2181 round 2: re-aimed launcher check + CA exact queued texts (tests 2/7),
# test 8 (B7 execute_plan note), tests 9/9b/9c/9d (B4 attendance) and test 12 (#875).
# vet runs FIRST with early exit so a compile error cannot be mistaken for red tests.
[ "$HEAVY_SLOT" = remote ] || exit 75
export TMPDIR=/tmp
mkdir -p pkg/gateway/spa/assets
[ -f pkg/gateway/spa/index.html ] || printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep
mkdir -p out-2181-ta-red2

go vet -tags goolm,stdjson ./pkg/tools ./pkg/agent > out-2181-ta-red2/vet.log 2>&1
echo "exit=$?" > out-2181-ta-red2/vet.exit
if [ -s out-2181-ta-red2/vet.log ]; then cp out-2181-ta-red2/vet.log out-2181-ta-red2/vet-copy.log; fi
VET=$(cat out-2181-ta-red2/vet.exit)
if [ "$VET" != "exit=0" ]; then
  echo "VET FAILED - tests not started" > out-2181-ta-red2/ABORTED
  exit 90
fi

go test -tags goolm,stdjson -timeout 30m -p 1 -count=1 -v -run '^(TestDelegateDescription_StopAllNamesTree|TestExecutePlanNote_NoInventedQueue|TestDelegateRun_UsesLauncherAndReportsQueuedDispatch)$' ./pkg/tools/ > out-2181-ta-red2/tools.log 2>&1
echo "exit=$?" > out-2181-ta-red2/tools.exit

go test -tags goolm,stdjson -timeout 45m -p 1 -count=1 -v -run '^(TestDelegateQueuedText_NoStopAdvice|TestDelegateQueuedText_MemoryNamed|TestDelegateQueuedText_ConfiguredLimitNamed|TestAttendance_WhoStartedRoot_Table|TestAttendance_OpenApprovalKeepsWaiting|TestAttendance_ScheduledRootHandBackStaysUnattended|TestAttendance_OrdinaryChatHelperUnchanged|TestHandBackKeepsUnattended_875)$' ./pkg/agent/ > out-2181-ta-red2/agent.log 2>&1
echo "exit=$?" > out-2181-ta-red2/agent.exit
