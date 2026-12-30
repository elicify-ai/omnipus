#!/usr/bin/env bash
# One test file, 50 runs each: release (R) and our version (N), side by side on one machine.
# The only product file that differs between c982d971e7 and ad7c7a6e7f is useHistoryViewport.ts.
set -uo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
root=$(pwd)
test_file=src/components/chat/composer/ModelPicker.delivery-and-recovery.test.tsx
hook=src/components/chat/useHistoryViewport.ts
(cd "$root/.proof-picker50" && sha256sum --strict -c inputs.sha256) || exit 78
work=$(mktemp -d "${RUNNER_TEMP:?}/red.XXXXXX")
npm ci --no-audit --no-fund > "$work/npm.log" 2>&1; rc=$?
printf 'RED_SETUP npm=%d cpus=%s node=%s\n' "$rc" "$(nproc)" "$(node --version)"
[[ $rc == 0 ]] || { tail -n 20 "$work/npm.log"; exit 78; }
for v in R N; do
  mkdir "$work/$v"
  tar --exclude=./node_modules --exclude=./.git --exclude=./.proof-app -cf - . | tar -xf - -C "$work/$v"
  cp -a node_modules "$work/$v/node_modules"
done
cp "$root/.proof-picker50/useHistoryViewport.release.txt" "$work/R/$hook"
printf 'RED_HOOK R=%s N=%s\n' "$(sha256sum < "$work/R/$hook" | cut -c1-16)" "$(sha256sum < "$work/N/$hook" | cut -c1-16)"
one() {
  local v=$1 n=$2 log="$work/$1-$2.log" rc
  (cd "$work/$v" && timeout 400 npx vitest run "$test_file" > "$log" 2>&1); rc=$?
  sed -i.orig 's/\x1b\[[0-9;]*m//g' "$log"
  if [[ $rc == 0 ]] && ! grep -Eq 'Tests +[1-9][0-9]* passed' "$log"; then rc=78; fi
  printf 'RED_RUN %s %02d exit=%d %s\n' "$v" "$n" "$rc" "$(grep -E '^ +Tests ' "$log" | tr -s ' ' | tail -n 1)"
  if [[ $rc != 0 ]]; then
    printf 'RED_CASE %s %02d\n' "$v" "$n"
    grep -E '×|→|FAIL|Error:|test.tsx:[0-9]+' "$log" | cut -c1-260 | head -n 14
  fi
}
for ((i=1;i<=25;i++)); do
  one R $((2*i-1)) & one N $((2*i-1)) & one R $((2*i)) & one N $((2*i)) &
  wait
done | tee "$work/all.txt"
for v in R N; do
  printf 'RED_TOTAL %s runs=%d green=%d\n' "$v" "$(grep -cE "^RED_RUN $v " "$work/all.txt")" "$(grep -cE "^RED_RUN $v [0-9]+ exit=0 " "$work/all.txt")"
done
