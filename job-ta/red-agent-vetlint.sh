#!/usr/bin/env bash
# job-ta/red-agent-vetlint.sh — one heavy runner job, one package:
# pkg/agent vet + lint for the #1604 step-1 pack. Lint carries the s1seams
# tag per the brief, so the extraction file is in its selection; while
# extractProviderSays is missing its failure names it (the expected red).
# Run as: heavy bash job-ta/red-agent-vetlint.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/agent/
TAGS=goolm,stdjson

go vet -tags "$TAGS" "$PKG" \
  > "$LOGDIR/red-agent.vet.log.txt" 2>&1
echo $? > "$LOGDIR/red-agent.vet.exit"

golangci-lint run --build-tags="$TAGS,s1seams" "$PKG" \
  > "$LOGDIR/red-agent.lint.log.txt" 2>&1
echo $? > "$LOGDIR/red-agent.lint.exit"

echo done
