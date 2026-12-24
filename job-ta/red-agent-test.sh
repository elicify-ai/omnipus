#!/usr/bin/env bash
# job-ta/red-agent-test.sh — one heavy runner job, one package:
# pkg/agent's DEFAULT-build RED run (masking contract, split-value real
# path, missed routine runs — all compile against today's release and fail
# on behaviour). Run as: heavy bash job-ta/red-agent-test.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/agent/
RUN='TestMaskingContract|TestSplitRegisteredValueMaskedThroughRealPath|TestMissedRoutineRun'
TAGS=goolm,stdjson

{
  echo "job=red-agent-test package=$PKG run=$RUN tags=$TAGS"
  echo "pwd=$(pwd)"
  go version
  sha256sum pkg/agent/masking_contract_test.go pkg/agent/split_value_real_path_test.go pkg/agent/missed_run_centre_entry_test.go
} > "$LOGDIR/red-agent-test.meta.log.txt"

go test -tags "$TAGS" -p 1 -count=1 -run "$RUN" "$PKG" \
  > "$LOGDIR/red-agent-test.test.log.txt" 2>&1
echo $? > "$LOGDIR/red-agent-test.test.exit"

echo done
