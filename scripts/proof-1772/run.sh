#!/usr/bin/env bash
# Runs one line of runs.txt: every version of the product, one after the other,
# also after a red one. Exit 1 if any version was red or invalid.
set -uo pipefail
here=scripts/proof-1772
name="$1"
base="$(cat "$here/commit.txt")"
release=ceb4f819d5b961b3c9934ebf98058176f604c490
earlier=00f156f25f96dd470de1f1b4bd53927c4cd225be   # version E
previous=18647f1dfbc721bfa81203e0211484170c9f86e0  # version F
joined=64c951af3490228e4651816830b077a88d4cfc64    # version F joined with the later release
swapped=( # the release has these files as they were; src/main.tsx holds the scroll restoring
  src/components/chat/ChatMessageList.tsx
  src/components/chat/HistoryBoundary.tsx
  src/components/chat/useHistoryViewport.ts
  src/lib/chat-history-sizing.ts
  src/components/panel-shell/SidePanelShell.tsx
  src/main.tsx
)
read -r _ versions needs command < <(awk -v n="$name" '$1 == n' "$here/runs.txt")

echo "commit under test: $base (workflow and tests: $(git rev-parse HEAD))"
echo "command: $command"

# Everything except tests and this proof must be byte-identical to the commit.
if ! git fetch -q --depth=1 origin "$base" "$release" "$earlier" "$previous" "$joined"; then
  printf 'INVALID: the commits are not available\nexit=1\n'
  exit 1
fi
if ! changed="$(git diff --name-only "$base" HEAD -- . ':!tests' ":!$here" \
  ':!.github/workflows/proof-1772-chat.yml' ':!scratch-d5-20261227' ':(exclude,glob)**/*.test.ts' ':(exclude,glob)**/*.test.tsx')" || [ -n "$changed" ]; then
  printf 'INVALID: product files differ from %s:\n%s\nexit=1\n' "$base" "$changed"
  exit 1
fi
echo "product files equal to $base: yes"

build_app() {
  # Without the type check of "npm run build": it also reads the newer tests,
  # which do not have to fit the release's files.
  npx vite build && rm -rf pkg/gateway/spa && cp -r dist/spa pkg/gateway/spa &&
    [ -n "$(ls -A pkg/gateway/spa/assets)" ] &&
    CGO_ENABLED=0 go build -tags goolm,stdjson -o /tmp/omnipus-ci ./cmd/omnipus
}

prepare() { # puts the product files of version $1 in place, and builds the app if needed
  local f now want from="$base"
  git checkout -q HEAD -- src || return 1
  case "$1" in
    ours) ;;
    E | F)
      from="$earlier"
      [ "$1" = E ] || from="$previous"
      git checkout -q "$from" -- "${swapped[@]}" || return 1
      ;;
    release)
      from="$release"
      git checkout -q "$release" -- "${swapped[@]}" || return 1
      ;;
    joined | joined-*) # the joined version; joined-NAME also applies NAME.patch
      from="$joined"
      git checkout -q "$joined" -- src pkg || return 1
      git diff --quiet "$joined" -- src pkg || return 1
      echo "src and pkg equal to $joined: yes"
      [ "$1" != joined ] || { sha256sum src/components/chat/ChatMessageList.tsx; return 0; }
      sha256sum "$here/${1#joined-}.patch"
      git apply -v "$here/${1#joined-}.patch" || return 1
      git diff -U0 "$joined" -- src pkg
      ;;
    *)
      sha256sum "$here/$1.patch"
      git apply -v "$here/$1.patch" || return 1
      git diff --stat -- src
      ;;
  esac
  for f in "${swapped[@]}"; do
    now="$(sha256sum < "$f" | cut -d' ' -f1)"
    want="$(git show "$from:$f" | sha256sum | cut -d' ' -f1)"
    if [ "$now" = "$want" ]; then
      echo "sha256 $now $f (equal to ${from:0:10})"
    else
      echo "sha256 $now $f (differs from ${from:0:10})"
      case "$1" in E | F | ours | release) return 1 ;; esac
    fi
  done
  [ "$needs" = gateway ] || return 0
  build_app > "$RUNNER_TEMP/build.log" 2>&1 || { tail -n 40 "$RUNNER_TEMP/build.log"; return 1; }
}

show_servers() { # how each server ended, and the last lines of a few of them
  local f shown=0
  for f in $(ls -r /tmp/proof-servers/*.log 2>/dev/null); do
    echo "server $(basename "$f" .log): $(tr '\n' ' ' < "${f%.log}.end")"
    if [ "$shown" -lt 2 ] || { [ "$shown" -lt 6 ] && grep -q '^exit' "${f%.log}.end"; }; then
      shown=$((shown + 1))
      tail -n 30 "$f" | cut -c1-400 |
        sed -E '/token|authorization|bearer|cookie|password|secret|header|api.?key/I s/.*/[line left out]/; s/^/    /'
    fi
  done
}

if [ "$needs" = gateway ]; then
  export PROOF_SEED_BINARY="$RUNNER_TEMP/proof-seed"
  if ! CGO_ENABLED=0 go build -tags goolm,stdjson -o "$PROOF_SEED_BINARY" "./$here/seed"; then
    printf 'INVALID: the tool that writes the made-up chats was not built\nexit=1\n'
    exit 1
  fi
fi

summary=()
failed=0
IFS=, read -ra list <<< "$versions"
for entry in "${list[@]}"; do
  version="${entry%\**}"
  run="$command"
  [ "$version" = "$entry" ] || run="$command --repeat-each=${entry##*\*}"
  echo "===== $name, version $entry ====="
  if ! prepare "$version"; then
    echo "INVALID: version $version could not be prepared"
    summary+=("$entry: INVALID, not prepared")
    failed=1
    continue
  fi
  if [ "$needs" = gateway ]; then
    export OMNIPUS_BINARY="$PWD/$here/server.sh"
    rm -rf /tmp/proof-servers
  fi
  export PROOF_VERSION="$version"
  log="$RUNNER_TEMP/$version.log"
  echo "$run"
  bash -c "$run" 2>&1 | tee "$log" | cut -c1-9000 # one test prints very long lines
  code="${PIPESTATUS[0]}"
  echo "version $entry exit=$code"
  if [ "$code" -ne 0 ]; then
    failed=1
    [ "$needs" != gateway ] || show_servers
  fi
  counts=""
  [ "$needs" = check ] || [ "$needs" = app ] || [[ "$needs" = unit* ]] || counts="$(python3 -I "$here/count.py" "$log" && python3 -I "$here/tries.py" "$log" && python3 -I "$here/ends.py" "$log")"
  summary+=("$entry: exit=$code $counts")
done

echo "===== summary of $name ====="
printf '%s\n' "${summary[@]}" | tee -a "$GITHUB_STEP_SUMMARY"
echo "exit=$failed"
exit "$failed"
