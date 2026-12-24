#!/usr/bin/env bash
# job-ta/red-gateway-vetlint.sh — one heavy runner job, one package:
# pkg/gateway vet + lint for the #1604 step-1 pack. Lint carries the s1seams
# tag per the brief, so the two tracker files are in its selection; while
# the tracker seams are missing its failure names them (the expected red).
# Run as: heavy bash job-ta/red-gateway-vetlint.sh
[ "$HEAVY_SLOT" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)"
LOGDIR=/workspace/logs/1604/l2/ta
mkdir -p "$LOGDIR" "$TREE/job-ta/tmp"
export TMPDIR="$TREE/job-ta/tmp"
export CGO_ENABLED=0
cd "$TREE"
PKG=./pkg/gateway/
TAGS=goolm,stdjson

go vet -tags "$TAGS" "$PKG" \
  > "$LOGDIR/red-gateway.vet.log.txt" 2>&1
echo $? > "$LOGDIR/red-gateway.vet.exit"

golangci-lint run --build-tags="$TAGS,s1seams" "$PKG" \
  > "$LOGDIR/red-gateway.lint.log.txt" 2>&1
echo $? > "$LOGDIR/red-gateway.lint.exit"

echo done
