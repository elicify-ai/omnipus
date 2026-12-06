# d161f5626966615a64442a36b88e6a5ce3b6f7e1
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
T=/workspace/scratch/l4-redirect-end; cd $T || exit 98
O=$T/.red/out-d161f562; mkdir -p $O
echo "start $(date -u '+%Y-%m-%dT%H:%M:%SZ') script_pid=$$ slot=$HEAVY_SLOT" > $O/start.txt
git rev-parse HEAD > $O/head.txt 2>&1 || echo no-git > $O/head.txt
export TMPDIR=/tmp; mkdir -p $TMPDIR
SUM=$O/summary.txt
echo "# d161f5626966615a64442a36b88e6a5ce3b6f7e1 - RED proof at the redirect-end RED commit: cases 1-2 (task chat / scheduled run chat redirect) expected FAIL for the goal-loop + Judge-round reason, cases 3-4 (plain-Stop control / refused answering turn) expected PASS; -count=3" > $SUM
go test -tags goolm,stdjson,s1seams -p 1 -timeout 60m -run '^TestRedirectEnd' -count=3 -v ./pkg/agent/ > $O/red-count3.log 2>&1
echo "red-count3 exit=$?" >> $SUM
grep -E '^(=== RUN|--- (PASS|FAIL)|ok|FAIL|PASS)' $O/red-count3.log | grep -v '=== RUN' | head -40 >> $SUM
grep -E '^    (redirect_end_task_goal_red_test\.go|Error Trace|Error:|Test:|Messages:)' $O/red-count3.log | head -30 >> $SUM
go vet -tags goolm,stdjson,s1seams ./pkg/agent/ > $O/vet.log 2>&1
echo "vet exit=$?" >> $SUM
tail -3 $O/vet.log >> $SUM
echo done >> $SUM
echo "exit=done" > $O/job.exit
