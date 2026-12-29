#!/usr/bin/env bash
# Sound after opening and changing tabs: release and repaired version in turn, eight rounds each, on one machine.
set -euo pipefail
R=0f08c1b993f142c83073a7b780cd2bd06260c8eb
N=629853241228f5dc2ee0e55cd0261bdb19601438
root=$(pwd -P); p=$root/.proof; t=$(mktemp -d "$RUNNER_TEMP/src.XXXXXXXX")
paths=(pkg src cmd contracts tests internal packages scripts package.json package-lock.json go.mod go.sum)
g() { git -c user.name=proof -c user.email=proof@example.invalid -c core.autocrlf=false "$@"; }
content() { (cd "$t/s"; g ls-files -s -- "${paths[@]}" | sha256sum | cut -d' ' -f1); }
check() { local want; want=$(awk -v v="$1" '$1==v{print $2}' "$p/trees.txt"); [ "$(content)" = "$want" ] || { echo "STOP: source is not the content of $1"; exit 78; }; echo "SOURCE content of $1 confirmed"; }
pack() { (cd "$t/s"; find . -mindepth 1 -maxdepth 1 ! -name .git -printf '%P\n' | LC_ALL=C sort | tar --format=pax --pax-option="comment=$2" -czf "$p/inputs/$1" -T -); }
mkdir -p "$p/inputs"
[ ! -e pkg/gateway/spa ] || mv pkg/gateway/spa "$t/spa-away"
mkdir "$t/s"; tar -cf - --exclude=./.git --exclude=./.github --exclude=./.proof --exclude=./.heavy --exclude=./node_modules . | tar -xf - -C "$t/s"
(cd "$t/s"; g init -q; g add -A -f)
check "$R"; pack release.tar.gz "$R"
(cd "$t/s"; g apply --index --whitespace=nowarn "$p/new-version-629.patch")
check "$N"
(cd "$t/s"; g apply --index "$p/no-wait.patch"; echo "EXPERIMENT on top of $N:"; g diff --cached --stat -- pkg/tools/browser/webrtc/sound_gate.go >/dev/null; cat "$p/no-wait.patch")
pack fixed.tar.gz "$N"
exec bash "$p/job-sound-nowait/run-next.sh" "$p/job-sound-nowait" "$N" "$p/inputs/fixed.tar.gz" "$R" "$p/inputs/release.tar.gz" "$p/stations.patch"
