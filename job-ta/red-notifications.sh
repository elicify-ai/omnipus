#!/usr/bin/env bash
# job-ta/red-notifications.sh — one heavy runner job, one package:
# pkg/notifications' RED run for the #1604 step-1 centre pack (the
# landing-2 catalogue rows). Run as: heavy bash job-ta/red-notifications.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/notifications/
RUN='TestLanding2Kinds'
TAGS=goolm,stdjson

{
  echo "job=red-notifications package=$PKG run=$RUN tags=$TAGS"
  echo "pwd=$(pwd)"
  go version
  sha256sum pkg/notifications/landing2_kinds_catalogue_test.go
} > "$LOGDIR/red-notifications.meta.log.txt"

go test -tags "$TAGS" -p 1 -count=1 -run "$RUN" "$PKG" \
  > "$LOGDIR/red-notifications.test.log.txt" 2>&1
echo $? > "$LOGDIR/red-notifications.test.exit"

go vet -tags "$TAGS" "$PKG" \
  > "$LOGDIR/red-notifications.vet.log.txt" 2>&1
echo $? > "$LOGDIR/red-notifications.vet.exit"

golangci-lint run --build-tags="$TAGS" "$PKG" \
  > "$LOGDIR/red-notifications.lint.log.txt" 2>&1
echo $? > "$LOGDIR/red-notifications.lint.exit"

echo done
