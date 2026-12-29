#!/usr/bin/env bash
# First-click proof, 20 rounds repaired and 20 rounds before. Run at the top of a checkout
# that has this folder as .proof. Hosted Linux runner with Chrome on PATH; about 45 minutes.
#   bash .proof/start.sh full     (or: trial = one round of the version before)
set -euo pipefail
mode=${1:-full}
fixed=d282edd7e38a811f9ee5c47b0cce874c99c632f6
old=9d0f2ab32acbc626195f74133ef09bac0f37cde1
root=$(pwd -P); p=$root/.proof; t=$(mktemp -d "$RUNNER_TEMP/src.XXXXXXXX")
paths=(pkg src cmd contracts tests internal packages scripts package.json package-lock.json go.mod go.sum)
g() { git -c user.name=proof -c user.email=proof@example.invalid -c core.autocrlf=false "$@"; }
content() { (cd "$t/s"; g ls-files -s -- "${paths[@]}" | sha256sum | cut -d' ' -f1); }
check() { local want; want=$(awk -v v="$1" '$1==v{print $2}' "$p/trees.txt"); [ "$(content)" = "$want" ] || { echo "STOP: source is not the content of $1"; exit 78; }; echo "SOURCE content of $1 confirmed"; }
pack() { (cd "$t/s"; tar --format=pax --pax-option="comment=$2" --exclude=./.git -czf "$p/inputs/$1.tar.gz" .); }
mkdir "$t/s"; tar -cf - --exclude=./.git --exclude=./.proof --exclude=./.heavy --exclude=./node_modules . | tar -xf - -C "$t/s"
(cd "$t/s"; g init -q; g add -A -f)
check "$fixed"; pack fixed "$fixed"
(cd "$t/s"; g apply --index --whitespace=nowarn "$p/old-version.patch")
check "$old"; pack old "$old"
if [ "$mode" = trial ]; then exec bash "$p/job/run-proof.sh" "$p/job" "$p/inputs" trial; fi
exec bash "$p/job/run-proof.sh" "$p/job" "$p/inputs" full "$fixed" 20
