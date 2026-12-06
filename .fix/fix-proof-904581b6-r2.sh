# 904581b6b13afdf347085065c530fcff4d92656d
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
T=/workspace/scratch/l4-redirect-end; cd $T || exit 98
O=$T/.fix/out-904581b6-r2; mkdir -p $O
export TMPDIR=/tmp; mkdir -p $TMPDIR
SUM=$O/summary.txt
echo "# 904581b6b13afdf347085065c530fcff4d92656d - fix proof (redirect ends the task goal, CA ruling Q1 A)" > $SUM
echo "runner $(date -u '+%Y-%m-%dT%H:%M:%SZ') slot=$HEAVY_SLOT" >> $SUM
git rev-parse HEAD > $O/head.txt 2>&1 || echo "no-git (runner copy; SHA from line 1)" > $O/head.txt
for L in redirect-end-count3 redirect-end-race-count3 wider vet; do echo "SHA 904581b6b13afdf347085065c530fcff4d92656d" > $O/$L.log; done

go test -tags goolm,stdjson,s1seams -p 1 -timeout 60m -count=3 -v -run '^TestRedirectEnd_' ./pkg/agent/ >> $O/redirect-end-count3.log 2>&1; echo "redirect-end-count3 exit=$?" >> $SUM
grep -E '^(--- (PASS|FAIL)|ok|FAIL)' $O/redirect-end-count3.log >> $SUM

go test -race -tags goolm,stdjson,s1seams -p 1 -timeout 60m -count=3 -v -run '^TestRedirectEnd_' ./pkg/agent/ >> $O/redirect-end-race-count3.log 2>&1; echo "redirect-end-race-count3 exit=$?" >> $SUM
grep -E '^(--- (PASS|FAIL)|ok|FAIL)|WARNING: DATA RACE' $O/redirect-end-race-count3.log >> $SUM

go test -tags goolm,stdjson,s1seams -p 1 -timeout 60m -count=1 -v -run 'Redirect|TaskRun|HO3|Steer|ReviveStopped|L4ExactWindow' ./pkg/agent/ >> $O/wider.log 2>&1; echo "wider exit=$? pattern='Redirect|TaskRun|HO3|Steer|ReviveStopped|L4ExactWindow'" >> $SUM
echo "wider PASS=$(grep -c '^--- PASS' $O/wider.log) FAIL=$(grep -c '^--- FAIL' $O/wider.log)" >> $SUM
grep -E '^--- FAIL|^(ok|FAIL)\s' $O/wider.log >> $SUM

go vet -tags goolm,stdjson,s1seams ./pkg/agent/ >> $O/vet.log 2>&1; echo "vet exit=$?" >> $SUM
tail -3 $O/vet.log >> $SUM
echo "end $(date -u '+%Y-%m-%dT%H:%M:%SZ')" >> $SUM
echo done > $O/job.exit
