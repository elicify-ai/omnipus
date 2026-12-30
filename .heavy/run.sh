set -euo pipefail
mkdir -p "$RUNNER_TEMP/heavy-result"
trap 'rc=$?; printf "{\"exit_code\":%d}\n" "$rc" > "$RUNNER_TEMP/heavy-result/result.json"; exit "$rc"' EXIT
GOMAXPROCS=4 CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -run '^TestPlanEngine_PlayPlan_DropsVerdictFromBeforeStopAfterReadmission$' ./pkg/agent
