#!/usr/bin/env bash
# 13 minutes of quiet, then sound again: release and new version, one after the other. About 45 minutes.
set -euo pipefail
R=0f08c1b993f142c83073a7b780cd2bd06260c8eb
N=9d0f2ab32acbc626195f74133ef09bac0f37cde1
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
check "$R"; pack release-0f08c1b993.tar.gz "$R"
(cd "$t/s"; g apply --index --whitespace=nowarn "$p/new-version.patch")
check "$N"; pack current-9d0f2ab32a.tar.gz "$N"
export GITHUB_WORKSPACE="$root"
exec bash "$p/job/run-pitch-github.sh" "$p/inputs/release-0f08c1b993.tar.gz" "$p/inputs/current-9d0f2ab32a.tar.gz" "$root/pitch-long-receipts"
