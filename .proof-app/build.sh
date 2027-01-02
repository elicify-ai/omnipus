#!/bin/bash
# Complete app with the web files inside, for a test by hand.
set -uo pipefail
N=68656028d8422f2e628ac09691f4c84d95cfdfc2; V="scrollbar-${N:0:10}"
echo "HEAD $N"; echo "COMMAND make build VERSION=$V"
export GOTOOLCHAIN=go1.27.5
echo "@@ build start $(date -u +%T)"
make build VERSION="$V" GIT_COMMIT="${N:0:8}" GOFLAGS="-p=4 -tags=goolm,stdjson" > /tmp/build.log 2>&1; rc=$?
tail -n 15 /tmp/build.log; echo "@@ build exit=$rc $(date -u +%T)"; [ $rc = 0 ] || exit 1
B=build/omnipus-linux-amd64
"$B" version | tee /tmp/v.txt; grep -q "$V" /tmp/v.txt || { echo "RED version not shown"; exit 1; }
J=$(ls dist/spa/assets | grep -E "^index-.*[.]js$" | head -1)
[ -n "$J" ] && grep -qaF "$J" "$B" || { echo "RED web files not in the program"; exit 1; }
mkdir -p .proof-app/out; sha256sum "$B"; gzip -6 -c "$B" > .proof-app/out/omnipus-$V-linux-amd64.gz; ls -la .proof-app/out
