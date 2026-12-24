#!/usr/bin/env bash
# job-ta/red-agent-s1seams.sh — one heavy runner job, one package:
# pkg/agent's s1seams RED run — the extraction dataset drives
# extractProviderSays, which the second half adds; today the s1seams build's
# compile error naming it is the red. Run as:
# heavy bash job-ta/red-agent-s1seams.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/agent/
RUN='TestProviderSaysExtraction'
TAGS=goolm,stdjson,s1seams

{
  echo "job=red-agent-s1seams package=$PKG run=$RUN tags=$TAGS"
  echo "pwd=$(pwd)"
  go version
  sha256sum pkg/agent/provider_says_extraction_test.go
} > "$LOGDIR/red-agent-s1seams.meta.log.txt"

go test -tags "$TAGS" -p 1 -count=1 -run "$RUN" "$PKG" \
  > "$LOGDIR/red-agent-s1seams.test.log.txt" 2>&1
echo $? > "$LOGDIR/red-agent-s1seams.test.exit"

echo done
