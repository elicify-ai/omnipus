#!/usr/bin/env bash
# average.sh plain|planted|types-lint, on the joined version plus the new test files:
# plain: the three complete test files of the drawn-row average, one after the
#   other, with the project's own settings and time limits
# planted: the same with a planted old rule; expected red, and it stays red
#   fault-average-once: a new average counts at once, also while reading
#   fault-average-load: it counts while reading as soon as other messages are loaded
# types-lint: npm run typecheck, and eslint on the new files
# planted says something only if plain is green in the same run.
set -uo pipefail
here=scripts/proof-1772
joined=64c951af3490228e4651816830b077a88d4cfc64
keep="$(mktemp -d)"
cp "$here"/fault-average-*.patch "$here/unit-files.sha256" "$keep/" || exit 1
mapfile -t files < <(cut -d' ' -f3- "$here/unit-files.sha256")
mkdir "$keep/files" && cp --parents -t "$keep/files" "${files[@]}" || { echo "INVALID: a file is missing"; exit 1; }
git read-tree --reset -u "$joined" && cp -r "$keep/files/." . || { echo "INVALID: the version could not be prepared"; exit 1; }
sha256sum "${files[@]}"
sha256sum -c --quiet "$keep/unit-files.sha256" || { echo "INVALID: files differ from the list"; exit 1; }
git add -A -- src tests
echo "git tree of the joined version plus these files: $(git write-tree)"
git diff --cached --stat "$joined"
git diff --cached --quiet "$joined" -- src ':(exclude,glob)**/*.test.ts' ':(exclude,glob)**/*.test.tsx' || { echo "INVALID: product files differ"; exit 1; }
echo "product files equal to $joined: yes"

results=()
part() { # part NAME: the three files, also after a red one
  local n code bad=0
  for n in average-above-reader average-only measurement-lifecycle; do
    echo "===== $1: $n"
    npx vitest run "src/components/chat/ChatScreen.history-$n.test.tsx" --reporter verbose
    code=$?
    [ "$code" = 0 ] || bad=1
    results+=("$1: $n exit=$code")
  done
  return "$bad"
}
failed=0
case "$1" in
  plain) part "no fault" || failed=1 ;;
  planted)
    for fault in fault-average-once fault-average-load; do
      git checkout -q -- src && git apply -v "$keep/$fault.patch" || { echo "INVALID: $fault could not be planted"; failed=1; continue; }
      sha256sum "$keep/$fault.patch"
      git diff -U0 -- src
      part "$fault (expected red)" || failed=1
    done
    ;;
  types-lint)
    npm run typecheck; code=$?; results+=("types exit=$code"); [ "$code" = 0 ] || failed=1
    npx eslint --max-warnings 0 "${files[@]}"; code=$?; results+=("lint exit=$code"); [ "$code" = 0 ] || failed=1
    ;;
  *) echo "INVALID: unknown part $1"; exit 1 ;;
esac
printf 'RESULT %s\n' "${results[@]}"
exit "$failed"
