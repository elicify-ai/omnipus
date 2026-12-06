# 6818766383499bc3b3704df3daaf8c95ad9d3b50
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi' EXIT
set -u
T=/workspace/scratch/l4-redirect-end
COPY=/workspace/scratch/l6-mutant-681876638-r2
O=$T/.reaim/out-2/attempt-2
mkdir -p "$O"
cd "$T" || exit 98
export TMPDIR=/tmp
export CGO_ENABLED=0
printf 'runner start %s script_pid=%s slot=%s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" "$$" "$HEAVY_SLOT" > "$O/runner-start.txt"
printf 'commit 6818766383499bc3b3704df3daaf8c95ad9d3b50; isolated M-L6 copy /workspace/scratch/l6-mutant-681876638-r2; no committed product mutation\n' > "$O/summary.txt"
go version > "$O/toolchain.txt" 2>&1
python3 -I "$T/.reaim/l6-r2-bind-trees.py" check > "$O/binding-before.log" 2>&1
binding_rc=$?
printf 'binding-before exit=%s\n' "$binding_rc" >> "$O/summary.txt"
if [ "$binding_rc" -ne 0 ]; then exit "$binding_rc"; fi
cp "$T/.reaim/l6-r2-current-binding.json" "$O/current-binding.json"
cp "$T/.reaim/l6-r2-copy-binding.json" "$O/copy-binding.json"
TARGET='^(TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped|TestStopRedirect2043_NoticeLinesMatchSpecTableL)$'
L6='^TestStopRedirect2043_NoticeLinesMatchSpecTableL$/^L-6:'
WIDER='Redirect|TaskRun|HO3|Steer|ReviveStopped|L4ExactWindow'
P=$COPY/pkg/agent/stop_redirect_turn_end.go
cp "$P" "$O/M-L6.original.go"
python3 -I "$T/.reaim/l6-r2-mutate.py" > "$O/M-L6.apply.log" 2>&1
apply_rc=$?
if [ "$apply_rc" -ne 0 ]; then cp "$O/M-L6.original.go" "$P"; exit "$apply_rc"; fi
diff -u "$O/M-L6.original.go" "$P" > "$O/M-L6.applied.diff"
diff_rc=$?
if [ "$diff_rc" -ne 1 ]; then cp "$O/M-L6.original.go" "$P"; exit 98; fi
printf 'MUTANT: CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -timeout 60m -run %s -count=1 -v ./pkg/agent/ (in %s)\n' "$L6" "$COPY" > "$O/commands.txt"
(cd "$COPY" && go test -tags goolm,stdjson -p 1 -timeout 60m -run "$L6" -count=1 -v ./pkg/agent/) > "$O/M-L6.log" 2>&1
code=$?
printf '%s\n' "$code" > "$O/M-L6.exit"
printf 'M-L6 exit=%s\n' "$code" >> "$O/summary.txt"
# Restore immediately after the one narrow mutant probe, before any other test.
cp "$O/M-L6.original.go" "$P"
cmp "$O/M-L6.original.go" "$P"
restore_rc=$?
printf '%s\n' "$restore_rc" > "$O/restore-file.exit"
printf 'restore-file cmp exit=%s\n' "$restore_rc" >> "$O/summary.txt"
if [ "$restore_rc" -ne 0 ]; then exit "$restore_rc"; fi
printf 'RESTORED: CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -timeout 60m -run %s -count=1 -v ./pkg/agent/ (in %s)\n' "$L6" "$COPY" >> "$O/commands.txt"
(cd "$COPY" && go test -tags goolm,stdjson -p 1 -timeout 60m -run "$L6" -count=1 -v ./pkg/agent/) > "$O/restored-l6.log" 2>&1
code=$?
printf '%s\n' "$code" > "$O/restored-l6.exit"
printf 'restored-l6 exit=%s\n' "$code" >> "$O/summary.txt"
printf 'GREEN: CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -timeout 60m -run %s -count=3 -v ./pkg/agent/ (in %s)\n' "$TARGET" "$T" >> "$O/commands.txt"
go test -tags goolm,stdjson -p 1 -timeout 60m -run "$TARGET" -count=3 -v ./pkg/agent/ > "$O/green-count3.log" 2>&1
code=$?
printf '%s\n' "$code" > "$O/green-count3.exit"
printf 'green-count3 exit=%s\n' "$code" >> "$O/summary.txt"
printf 'WIDER: CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -timeout 60m -run %s -count=1 -v ./pkg/agent/ (in %s)\n' "$WIDER" "$T" >> "$O/commands.txt"
go test -tags goolm,stdjson -p 1 -timeout 60m -run "$WIDER" -count=1 -v ./pkg/agent/ > "$O/wider-count1.log" 2>&1
code=$?
printf '%s\n' "$code" > "$O/wider-count1.exit"
printf 'wider-count1 exit=%s\n' "$code" >> "$O/summary.txt"
printf 'VET: CGO_ENABLED=0 go vet -tags goolm,stdjson -p 1 ./pkg/agent/ (in %s)\n' "$T" >> "$O/commands.txt"
go vet -tags goolm,stdjson -p 1 ./pkg/agent/ > "$O/vet.log" 2>&1
code=$?
printf '%s\n' "$code" > "$O/vet.exit"
printf 'vet exit=%s\n' "$code" >> "$O/summary.txt"
python3 -I "$T/.reaim/l6-r2-bind-trees.py" check > "$O/binding-after.log" 2>&1
binding_rc=$?
printf 'binding-after exit=%s\n' "$binding_rc" >> "$O/summary.txt"
python3 -I "$T/.reaim/l6-check-proof.py" "$O" > "$O/proof-validation.log" 2>&1
proof_rc=$?
printf 'proof-shape exit=%s (not a product-suite verdict)\n' "$proof_rc" >> "$O/summary.txt"
printf 'runner finished %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" >> "$O/summary.txt"
if [ "$binding_rc" -ne 0 ]; then exit "$binding_rc"; fi
exit "$proof_rc"
