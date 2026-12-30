#!/usr/bin/env bash
# One numbered part on one GitHub machine: fetches the pinned release, builds once, runs four alternating pairs.
set -Eeuo pipefail
part=$1
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
if [[ $(node -p 'process.versions.node.split(".")[0]') != 24 ]]; then
  exec npm exec --yes --package=node@24 -- bash "$here/part-on-github.sh" "$@"
fi
pin=dbec1bfaf00899cda2df5d41e3399e7003d2d88f
work=$(mktemp -d "$RUNNER_TEMP/webkit-part.XXXXXXXX")
src=$work/src
mkdir "$src" "$work/results"
git init -q "$src"
GIT_TERMINAL_PROMPT=0 git -C "$src" -c credential.helper= fetch -q --depth 1 https://github.com/elicify-ai/omnipus.git "$pin"
git -C "$src" checkout -q --detach FETCH_HEAD
[[ $(git -C "$src" rev-parse HEAD) == "$pin" ]]
printf 'PART %s PIN %s CPUS %s\n' "$part" "$pin" "$(nproc)"
bash "$here/run.sh" build "$src" "$work/build" "$work/binary" > "$work/build.log" 2>&1 || { tail -n 40 "$work/build.log"; printf 'BUILD_FAILED\n'; exit 3; }
rc=0
bash "$here/run.sh" part "$src" "$work/part" "$work/binary" "$part" > "$work/receipt.log" 2>&1 || rc=$?
grep -E '^([0-9a-f]{64} |(ENV|SOURCE|STEP|BROWSER|LAUNCH|HOST-LIBSOUP|REPEAT|CASE|OTHER-FAIL|SUMMARY|UNMEASURED|DIAGNOSTIC) |libsoup)' "$work/receipt.log" || true
for f in "$work"/part/output/r*-*/classified.json; do
  [[ -f $f ]] && printf 'CLASSIFIED %s %s\n' "$(basename "$(dirname "$f")")" "$(python3 -I -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1]))))' "$f")"
done
printf 'measurement_exit=%d\n' "$rc"
exit "$rc"
