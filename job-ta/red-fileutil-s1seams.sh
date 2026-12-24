#!/usr/bin/env bash
# job-ta/red-fileutil-s1seams.sh — one heavy runner job, one package:
# pkg/fileutil's s1seams RED run — the four named disk-observer tests drive
# StartDiskObserver/WriteOutcome/DiskObserverQueueSize/DiskObserverDropped,
# which the second half adds; today the s1seams build's compile error naming
# them is the red. Run as: heavy bash job-ta/red-fileutil-s1seams.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/fileutil/
RUN='TestDiskObserver'
TAGS=goolm,stdjson,s1seams

{
  echo "job=red-fileutil-s1seams package=$PKG run=$RUN tags=$TAGS"
  echo "pwd=$(pwd)"
  go version
  sha256sum pkg/fileutil/disk_observer_test.go
} > "$LOGDIR/red-fileutil-s1seams.meta.log.txt"

go test -tags "$TAGS" -p 1 -count=1 -run "$RUN" "$PKG" \
  > "$LOGDIR/red-fileutil-s1seams.test.log.txt" 2>&1
echo $? > "$LOGDIR/red-fileutil-s1seams.test.exit"

golangci-lint run --build-tags="$TAGS" "$PKG" \
  > "$LOGDIR/red-fileutil-s1seams.lint.log.txt" 2>&1
echo $? > "$LOGDIR/red-fileutil-s1seams.lint.exit"

echo done
