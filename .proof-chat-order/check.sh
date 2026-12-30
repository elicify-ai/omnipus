#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || exit 78
kit=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
(cd "$kit" && sha256sum --strict -c inputs.sha256)
work=$(mktemp -d "${RUNNER_TEMP:?}/chat-order.XXXXXX")
failed=0
for spec in c982d971e744510fe154cae03cdd21a68bf5128c:a9d8fd7e86e9e1fa74ec9f44ce9fb6e3234e2bef ad7c7a6e7fa398cfca4a6e0d37fa16ebcc5f1e9c:5d20f876e6bd0c681756c7793c088f8f6336260f; do
  rev=${spec%:*}; expected=${spec#*:}
  curl -fsSL --retry 2 -o "$work/$rev.tgz" "https://codeload.github.com/elicify-ai/omnipus/tar.gz/$rev"
  python3 -I - "$work/$rev.tgz" "$work" <<'PY'
import sys, tarfile
with tarfile.open(sys.argv[1]) as archive:
    archive.extractall(sys.argv[2], filter='data')
PY
  src="$work/omnipus-$rev"
  actual=$(python3 -I "$kit/treehash.py" "$src")
  printf 'CHAT_ORDER_SOURCE commit=%s tree=%s\n' "$rev" "$actual"
  [[ "$actual" == "$expected" ]] || exit 78
  python3 -I "$kit/apply.py" --check "$src"
  python3 -I "$kit/apply.py" "$src"
  (cd "$src" && npm ci --no-audit --no-fund) > "$work/install-$rev.log" 2>&1 || { printf 'CHAT_ORDER_INSTALL failed %s\n' "$rev"; exit 78; }
  for target in picker picture; do
    if [[ "$target" == picker ]]; then
      file=src/components/chat/composer/ModelPicker.delivery-and-recovery.test.tsx
      filter='does not make a Default row before the agent list is ready or when it fails'
      count=1
    else
      file=src/components/chat/createImageDeniedCall.test.tsx
      filter='control: (Stop while the picture is being made|a broken picture result|"Not run" in the middle)'
      count=3
    fi
    rc=0
    log="$work/$rev-$target.log"
    (cd "$src" && NO_COLOR=1 npx --no-install vitest run "$file" -t "$filter") > "$log" 2>&1 || rc=$?
    printf 'CHAT_ORDER_CASE commit=%s target=%s exit=%d expected=%d\n' "$rev" "$target" "$rc" "$count"
    python3 -I - "$log" "$count" "$rc" <<'PY'
import json, re, sys
log=open(sys.argv[1], encoding='utf-8', errors='replace').read()
log=re.sub(r'\x1b\[[0-9;]*m','',log)
summaries=0
for line in log.splitlines():
    if not line.startswith('OMNI2470 '): continue
    row=json.loads(line[len('OMNI2470 '):])
    if row.get('event') in ('summary', 'picker.assert.failure', 'picture.control.failure'):
        print(line)
    summaries += row.get('event') == 'summary'
print('CHAT_ORDER_SUMMARIES', summaries)
for line in log.splitlines():
    if re.match(r'^\s+(Test Files|Tests)\s+',line): print(line)
if int(sys.argv[3]) == 0 and not (summaries == int(sys.argv[2]) and re.search(r'^\s+Tests\s+'+sys.argv[2]+r' passed\b',log,re.M)):
    sys.exit(78)
PY
    if (( rc != 0 )); then failed=1; fi
  done
done
exit "$failed"
