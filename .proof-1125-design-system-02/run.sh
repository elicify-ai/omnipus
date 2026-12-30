#!/usr/bin/env bash
# Operator-started #1125 proof; only logs, numbers, and red-case diff PNGs return.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${HEAVY_SLOT:-} == github ]] || { printf 'GitHub heavy runner required\n' >&2; exit 2; }
[[ $(id -u) == 1001 && $(uname -m) == x86_64 ]] || { printf 'Expected the GitHub Linux x64 runner as UID 1001\n' >&2; exit 2; }
: "${RUNNER_TEMP:?}" "${GITHUB_WORKSPACE:?}"
kit=$(cd -- "$(dirname -- "$0")" && pwd -P)
root=$(dirname -- "$kit")
cd "$root" || exit 2
work=$(mktemp -d "$RUNNER_TEMP/1125-design-system.XXXXXXXX")
evidence=$(mktemp -d "$kit/evidence.XXXXXXXX")
printf 'Evidence (relative to worktree): %s\n' "${evidence#"$root/"}"

run() {
  local name=$1 rc=0
  shift
  printf 'START %s\n' "$name"
  "$@" > "$evidence/$name.log" 2>&1 || rc=$?
  printf '%s exit=%d\n' "$name" "$rc" | tee -a "$evidence/status.txt"
  if ((rc)); then tail -n 40 "$evidence/$name.log"; fi
  return "$rc"
}

probe_image() {
  local tag=$1 kind=$2
  printf 'IMAGE %s\n' "$tag"
  docker run --pull=always --user 1001 -i "$tag" /bin/sh -s "$kind" < "$kit/image-tools.sh"
}
old_image=mcr.microsoft.com/playwright:v1.61.1-noble
image=mcr.microsoft.com/playwright:v1.66.1-noble
result=0
run image-tools-old probe_image "$old_image" old || result=1
run image-tools-new probe_image "$image" new || result=1
for file in "$evidence"/image-tools-{old,new}.log; do
  grep -E '^(IMAGE|PYTHON3|NATIVE|TOOL) ' "$file" || result=1
done
printf 'Hosted Ubuntu Python (not in either container): '
command -v python3
python3 --version

# The launcher's ephemeral commit has its own parent. Verify candidate bytes.
sha256sum --check "$kit/inputs.sha256"
python3 -I "$kit/candidate.py" check "$GITHUB_WORKSPACE" "$kit/candidate-tree.sha256" --hosted
sha256sum playwright.design-system.config.ts scripts/design-system/serve-static{,.test}.mjs tests/design-system/ci-storybook-target.test.mjs

src=$work/source
mkdir "$src" "$work/node"
rsync -a --exclude=/.git --exclude=/.heavy --exclude=/node_modules --exclude='/.proof-*' "$root/" "$src/"
cd "$src" || exit 2
snapshots=tests/design-system/screenshot.spec.ts-snapshots
snapshot_hashes() {
  find "$snapshots" -maxdepth 1 -type f -name '*.png' -print0 | sort -z | xargs -0r sha256sum
}
snapshot_hashes > "$work/snapshots-before.sha256"
[[ -s $work/snapshots-before.sha256 ]]

# CI sets up Node 24 on both host and container. Use the same official build
# in both, rather than the heavy wrapper's Node 22 or the image default.
node_archive=node-v24.24.0-linux-x64.tar.xz
curl -fsSLo "$work/$node_archive" "https://nodejs.org/dist/v24.24.0/$node_archive"
printf 'e18f625c59096773a08eabc889e41a9b44a265478ca3ad36441b66f8216dde17  %s\n' "$work/$node_archive" | sha256sum --check
tar -xJf "$work/$node_archive" --strip-components=1 -C "$work/node"
export PATH="$work/node/bin:$PATH" CI=true
printf 'Host Node %s; npm %s\n' "$(node -v)" "$(npm -v)"

browser_container() {
  docker run --init --user 1001 --workdir /__w/omnipus/omnipus \
    --mount "type=bind,src=$src,dst=/__w/omnipus/omnipus" \
    --mount "type=bind,src=$src/$snapshots,dst=/__w/omnipus/omnipus/$snapshots,readonly" \
    --mount "type=bind,src=$work/node,dst=/ci-node,readonly" \
    --env CI=true --env HOME=/tmp --env PLAYWRIGHT_IMAGE_VERSION=1.66.1 \
    "$image" env PATH=/ci-node/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin "$@"
}

run npm-ci npm ci
run typecheck npm run typecheck || result=1
docker image inspect "$image" --format='Playwright image {{json .RepoDigests}} ({{.Id}})'
run image-version browser_container bash -ec '
  node -v
  npm -v
  have=$(node -p "require(\"./node_modules/@playwright/test/package.json\").version")
  printf "Playwright %s; image %s\n" "$have" "$PLAYWRIGHT_IMAGE_VERSION"
  test "$have" = "$PLAYWRIGHT_IMAGE_VERSION"
  ls -d /ms-playwright/{chromium-1260,chromium_headless_shell-1260,firefox-1589,webkit-2413}
'
run server-and-wiring browser_container node --test scripts/design-system/serve-static.test.mjs tests/design-system/ci-storybook-target.test.mjs || result=1
run build-storybook browser_container npm run build:storybook

# Same four project invocations and the same two spec paths as the CI matrix.
for project in chromium firefox webkit chromium-coarse-pointer; do
  name=browser-$project
  run "$name" browser_container env STORYBOOK_STATIC_DIR=dist/storybook \
    npx playwright test --config=playwright.design-system.config.ts \
    tests/design-system/browser.spec.ts tests/design-system/system-line-layout.browser.spec.ts --project="$project" || result=1
  if [[ -s test-results/design-system-browser.json ]]; then
    node -e 'const p=require(process.argv[1]); console.log(process.argv[2], JSON.stringify(p.stats)); if (!p.stats || p.stats.expected <= 0 || p.stats.unexpected || p.errors?.length) process.exit(1)' "$src/test-results/design-system-browser.json" "$name" | tee -a "$evidence/status.txt" || result=1
  else
    printf '%s missing JSON report\n' "$name" | tee -a "$evidence/status.txt"
    result=1
  fi
  if [[ -d test-results ]]; then mv test-results "$work/$name-results"; fi
done

# No snapshot updates or comparator overrides. Copy only failed comparisons'
# generated diff PNGs, not the actual/reference PNGs, HTML, report JSON or traces.
screenshot_rc=0
run screenshot browser_container env STORYBOOK_STATIC_DIR=dist/storybook npm run test:design-system:screenshot || screenshot_rc=$?
if ((screenshot_rc)); then
  result=1
  if [[ -d test-results/design-system-browser-artifacts ]]; then
    find test-results/design-system-browser-artifacts -type f -name '*-diff.png' -exec cp --parents -t "$evidence" -- {} +
  fi
fi
node "$kit/screenshots.cjs" "$evidence" "$src" "$screenshot_rc" | tee "$evidence/screenshot-summary.txt" || result=1
snapshot_hashes > "$work/snapshots-after.sha256"
if cmp "$work/snapshots-before.sha256" "$work/snapshots-after.sha256"; then
  printf 'Screenshot inventory and content hashes unchanged\n' | tee -a "$evidence/status.txt"
else
  result=1
fi
printf 'RESULT: %d\n' "$result" | tee -a "$evidence/status.txt"
exit "$result"
