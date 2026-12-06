# 099995d80561a659a8a3aa4a4d2aba4a144523b1
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi' EXIT
set -u
T=/workspace/scratch/l4-redirect-end
OLD=/workspace/scratch/l4-ho3-reaim-old-d161f562
O=$T/.reaim/out-1
mkdir -p "$O"
cd "$T" || exit 98
export TMPDIR=/tmp
export CGO_ENABLED=0
printf 'runner start %s script_pid=%s slot=%s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" "$$" "$HEAVY_SLOT" > "$O/runner-start.txt"
printf 'current commit 099995d80561a659a8a3aa4a4d2aba4a144523b1; old product d161f5626966615a64442a36b88e6a5ce3b6f7e1 plus identical re-aimed test file\n' > "$O/summary.txt"
go version > "$O/toolchain.txt" 2>&1
python3 -I "$T/.reaim/bind-trees.py" check > "$O/binding-before.log" 2>&1
binding_rc=$?
printf 'binding-before exit=%s\n' "$binding_rc" >> "$O/summary.txt"
if [ "$binding_rc" -ne 0 ]; then exit "$binding_rc"; fi
cp "$T/.reaim/current-binding.json" "$O/current-binding.json"
cp "$T/.reaim/old-binding.json" "$O/old-binding.json"
TARGET='^TestHO3_(RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt|TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble|ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive)$'
WIDER='Redirect|TaskRun|HO3|Steer|ReviveStopped|L4ExactWindow'
printf 'OLD: CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -timeout 60m -run %s -count=1 -v ./pkg/agent/ (in %s)\n' "$TARGET" "$OLD" > "$O/commands.txt"
(cd "$OLD" && go test -tags goolm,stdjson -p 1 -timeout 60m -run "$TARGET" -count=1 -v ./pkg/agent/) > "$O/old-red-count1.log" 2>&1
code=$?
printf '%s\n' "$code" > "$O/old-red-count1.exit"
printf 'old-red-count1 exit=%s\n' "$code" >> "$O/summary.txt"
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
python3 -I "$T/.reaim/bind-trees.py" check > "$O/binding-after.log" 2>&1
binding_rc=$?
printf 'binding-after exit=%s\n' "$binding_rc" >> "$O/summary.txt"
python3 -I "$T/.reaim/check-proof.py" "$O" > "$O/proof-validation.log" 2>&1
proof_rc=$?
printf 'proof-shape exit=%s (not a product-suite verdict)\n' "$proof_rc" >> "$O/summary.txt"
cp "$O/proof-validation.log" "$O/result-lines.txt"
printf 'runner finished %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" >> "$O/summary.txt"
if [ "$binding_rc" -ne 0 ]; then exit "$binding_rc"; fi
exit "$proof_rc"
