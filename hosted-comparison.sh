#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux && ${HEAVY_SLOT:-} == github ]] || exit 78
[[ $# == 3 && $1 == --repair && $2 == f768be5e4d4a769d95376da07260c0d16d601258 && $3 =~ ^[12]$ ]] || exit 78
printf 'Verified release checkout; staging only the comparison scripts and target patch.\n'
place=$(mktemp -d "${RUNNER_TEMP:?}/inputs.XXXXXXXX")
for d in .proof-click-switch .proof-click .proof-return .proof-limit; do
 (cd "$d" && sha256sum --strict --quiet -c inputs.sha256)
 cp -a "$d" "$place/"
done
cd "$place"
exec bash .proof-click-switch/start.sh "$@"
