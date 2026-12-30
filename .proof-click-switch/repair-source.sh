#!/usr/bin/env bash
set -euo pipefail
baseline=${1:?verified baseline tree}
dest=${2:?new build directory}
kit=${3:?new kit}
head=${4:?exact repair full commit}
prior=${5:?verified prior kit}
BASE=4bd8657a918bcc5f5601bbb0ace135e357e209a1
[[ $head =~ ^[0-9a-f]{40}$ && ! -e $dest ]] || exit 78
mapfile -t scope < "$prior/scope.txt"
if [[ $head == "$BASE" ]]; then
 expected=$(awk -v sha="$BASE" '$1==sha{print $2}' "$kit/../.proof-click/joined-scope.sha256")
else
 [[ -f $kit/$head.patch.gz && ! -L $kit/$head.patch.gz && -f $kit/$head.scope.sha256 && ! -L $kit/$head.scope.sha256 ]] || { printf 'REPAIR_STOP missing_exact_patch_or_scope_digest\n'; exit 78; }
 expected=$(awk -v sha="$head" '$1==sha&&NF==2{print $2}' "$kit/$head.scope.sha256")
fi
[[ $expected =~ ^[0-9a-f]{64}$ ]] || exit 78
mkdir "$dest"
# Archive only the validated baseline index tree, never arbitrary working files.
(cd "$baseline" && git archive "$(git write-tree)") | tar -xf - -C "$dest"
cd "$dest" || exit 78

g() { git -c core.filemode=true -c core.autocrlf=false "$@"; }
g init -q --object-format=sha1
g add -Af -- "${scope[@]}"
if [[ $head != "$BASE" ]]; then gzip -dc "$kit/$head.patch.gz" | g apply --index --whitespace=nowarn -; fi
staged=$(g write-tree)
[[ $(g ls-tree -r "$staged" | sha256sum | cut -d ' ' -f1) == "$expected" ]] || { printf 'REPAIR_STOP staged_scope_digest_mismatch_or_extra_paths\n'; exit 78; }
printf 'REPAIR_SOURCE head=%s verified_scope_sha256=%s\n' "$head" "$expected"
