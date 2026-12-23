#!/usr/bin/env bash
# job-ta/red-gateway-test.sh — one heavy runner job, one package:
# pkg/gateway's DEFAULT-build RED run (outage-report + preference rows —
# both compile against today's release and fail on behaviour). Run as:
# heavy bash job-ta/red-gateway-test.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/gateway/
RUN='TestOutageReport|TestNotificationPreferencesREST_Landing2Kinds'
TAGS=goolm,stdjson

{
  echo "job=red-gateway-test package=$PKG run=$RUN tags=$TAGS"
  echo "pwd=$(pwd)"
  go version
  sha256sum pkg/gateway/outage_report_test.go pkg/gateway/landing2_prefs_new_kinds_test.go
} > "$LOGDIR/red-gateway-test.meta.log.txt"

go test -tags "$TAGS" -p 1 -count=1 -run "$RUN" "$PKG" \
  > "$LOGDIR/red-gateway-test.test.log.txt" 2>&1
echo $? > "$LOGDIR/red-gateway-test.test.exit"

echo done
