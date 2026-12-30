#!/usr/bin/env bash
# Operator-started #1125 proof; no product/workflow files are written.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${HEAVY_SLOT:-} == github ]] || { printf 'GitHub heavy runner required\n' >&2; exit 2; }
[[ $(id -u) == 1001 && $(uname -m) == x86_64 ]] || { printf 'Expected the GitHub Linux x64 runner as UID 1001\n' >&2; exit 2; }
: "${RUNNER_TEMP:?}" "${GITHUB_WORKSPACE:?}"
kit=$(cd -- "$(dirname -- "$0")" && pwd -P)
root=$(dirname -- "$kit")
cd "$root" || exit 2
# The launcher puts unpushed changes in its own commit on an origin-reachable
# parent. Verify candidate bytes, not the ephemeral job commit or its parent.
sha256sum --check "$kit/inputs-v2.sha256"
python3 -I "$kit/candidate.py" check "$GITHUB_WORKSPACE" "$kit/candidate-tree.sha256" --hosted
sha256sum .github/workflows/pr.yml package.json package-lock.json deploy/ci-worker/{Dockerfile,runci.sh,AGENTS.md,CLAUDE.md} docs/internal/specs/adr-068-providers-ux-spec.md

work=$(mktemp -d "$RUNNER_TEMP/1125-design-system.XXXXXXXX")
evidence=$(mktemp -d "$kit/evidence.XXXXXXXX")
printf 'Evidence (relative to worktree): %s\n' "${evidence#"$root/"}"
src=$work/source
mkdir "$src" "$work/node"
rsync -a --exclude=/.git --exclude=/.heavy --exclude=/node_modules --exclude='/.proof-*' "$root/" "$src/"
cd "$src" || exit 2
snapshots=tests/design-system/screenshot.spec.ts-snapshots
find "$snapshots" -maxdepth 1 -type f -name '*.png' -print0 | sort -z | xargs -0r sha256sum > "$evidence/snapshots-before.sha256"
[[ -s $evidence/snapshots-before.sha256 ]]

# CI sets up Node 24 on both host and container. Mount the same official
# build in both, rather than using the heavy wrapper's Node 22 or image default.
node_archive=node-v24.24.0-linux-x64.tar.xz
curl -fsSLo "$work/$node_archive" "https://nodejs.org/dist/v24.24.0/$node_archive"
printf 'e18f625c59096773a08eabc889e41a9b44a265478ca3ad36441b66f8216dde17  %s\n' "$work/$node_archive" | sha256sum --check
tar -xJf "$work/$node_archive" --strip-components=1 -C "$work/node"
export PATH="$work/node/bin:$PATH" CI=true
printf 'Host Node %s; npm %s\n' "$(node -v)" "$(npm -v)"

run() {
  local name=$1 rc=0
  shift
  printf 'START %s\n' "$name"
  "$@" > "$evidence/$name.log" 2>&1 || rc=$?
  printf '%s exit=%d\n' "$name" "$rc" | tee -a "$evidence/status.txt"
  if ((rc)); then tail -n 40 "$evidence/$name.log"; fi
  return "$rc"
}

image=mcr.microsoft.com/playwright:v1.66.1-noble
browser_container() {
  docker run --init --user 1001 --workdir /__w/omnipus/omnipus \
    --mount "type=bind,src=$src,dst=/__w/omnipus/omnipus" \
    --mount "type=bind,src=$src/$snapshots,dst=/__w/omnipus/omnipus/$snapshots,readonly" \
    --mount "type=bind,src=$work/node,dst=/ci-node,readonly" \
    --env CI=true --env HOME=/tmp --env PLAYWRIGHT_IMAGE_VERSION=1.66.1 \
    "$image" env PATH=/ci-node/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin "$@"
}

run npm-ci npm ci
result=0
run typecheck npm run typecheck || result=1
run image-pull docker pull "$image"
docker image inspect "$image" --format='Playwright image {{json .RepoDigests}} ({{.Id}})'
run image-version browser_container bash -ec '
  node -v
  npm -v
  have=$(node -p "require(\"./node_modules/@playwright/test/package.json\").version")
  printf "Playwright %s; image %s\n" "$have" "$PLAYWRIGHT_IMAGE_VERSION"
  test "$have" = "$PLAYWRIGHT_IMAGE_VERSION"
  ls -d /ms-playwright/{chromium-1260,chromium_headless_shell-1260,firefox-1589,webkit-2413}
'
run build-storybook browser_container npm run build:storybook

# Same four project invocations and the same two spec paths as the CI matrix.
for project in chromium firefox webkit chromium-coarse-pointer; do
  name=browser-$project
  run "$name" browser_container env STORYBOOK_STATIC_DIR=dist/storybook \
    npx playwright test --config=playwright.design-system.config.ts \
    tests/design-system/browser.spec.ts tests/design-system/system-line-layout.browser.spec.ts --project="$project" || result=1
  if [[ -s test-results/design-system-browser.json ]]; then
    cp test-results/design-system-browser.json "$evidence/$name.json"
    node -e 'const p=require(process.argv[1]); console.log(process.argv[2], JSON.stringify(p.stats)); if (!p.stats || p.stats.expected <= 0 || p.stats.unexpected || p.errors?.length) process.exit(1)' "$evidence/$name.json" "$name" | tee -a "$evidence/status.txt" || result=1
  else
    printf '%s missing JSON report\n' "$name" | tee -a "$evidence/status.txt"
    result=1
  fi
  if [[ -d test-results ]]; then mv test-results "$work/$name-results"; fi
done

# Run the shipping screenshot command, not an update or a relaxed comparator.
# Retain the actual/expected/diff PNGs with original relative paths.
screenshot_rc=0
run screenshot browser_container env STORYBOOK_STATIC_DIR=dist/storybook npm run test:design-system:screenshot || screenshot_rc=$?
if ((screenshot_rc)); then result=1; fi
if [[ -d test-results/design-system-browser-artifacts ]]; then
  find test-results/design-system-browser-artifacts -type f -name '*.png' -exec cp --parents -t "$evidence" -- {} +
fi
node "$kit/screenshots.cjs" "$evidence" "$src" "$screenshot_rc" | tee "$evidence/screenshot-summary.txt" || result=1
find "$snapshots" -maxdepth 1 -type f -name '*.png' -print0 | sort -z | xargs -0r sha256sum > "$evidence/snapshots-after.sha256"
cmp "$evidence/snapshots-before.sha256" "$evidence/snapshots-after.sha256" || result=1
printf 'RESULT: %d\n' "$result" | tee -a "$evidence/status.txt"
exit "$result"
