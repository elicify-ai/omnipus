#!/usr/bin/env bash
# job-ta/red-gateway-s1seams.sh — one heavy runner job, one package:
# pkg/gateway's s1seams RED run — the incident state-machine and
# resource-incident packs drive startIncidentTracker,
# AgentLoop.SetTurnWaitBudget and notifications.Store.OpenIncidents, which
# the second half adds; today the s1seams build's compile error naming them
# is the red. Run as: heavy bash job-ta/red-gateway-s1seams.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/gateway/
RUN='TestIncidentStateMachine|TestIncidentTracker'
TAGS=goolm,stdjson,s1seams

{
  echo "job=red-gateway-s1seams package=$PKG run=$RUN tags=$TAGS"
  echo "pwd=$(pwd)"
  go version
  sha256sum pkg/gateway/incident_state_machine_test.go pkg/gateway/resource_incident_warn_test.go
} > "$LOGDIR/red-gateway-s1seams.meta.log.txt"

go test -tags "$TAGS" -p 1 -count=1 -run "$RUN" "$PKG" \
  > "$LOGDIR/red-gateway-s1seams.test.log.txt" 2>&1
echo $? > "$LOGDIR/red-gateway-s1seams.test.exit"

echo done
