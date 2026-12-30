#!/usr/bin/env bash
# #1125 CHECK — lint pkg/gateway on GitHub-hosted Linux (CI flags, 16 GB runner).
# Work area lives under RUNNER_TEMP; source is the checkout that holds this folder.
set -euo pipefail
trap 'rc=$?; printf "exit=%s\n" "$rc"' EXIT

printf 'commit=3343054568db3f00adb12821d34db8a2576632be\n'
printf 'command: golangci-lint run --build-tags=goolm,stdjson,s1seams --timeout 30m ./pkg/gateway\n'

here=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$here/.." && pwd -P)
cd "$root"
printf 'root=%s\n' "$root"
printf 'git_head=%s\n' "$(git rev-parse HEAD 2>&1 || true)"
printf 'git_branch=%s\n' "$(git branch --show-current 2>&1 || true)"
printf 'script_sha256=%s\n' "$(sha256sum "$here/start.sh" | awk '{print $1}')"
printf 'host=%s\n' "$(hostname)"
printf 'go_version=%s\n' "$(go version 2>&1 || true)"
[[ ${GITHUB_ACTIONS:-} == true && -n ${RUNNER_TEMP:-} && -d ${RUNNER_TEMP:-/none} ]] || {
  printf 'STOP: GitHub-hosted runner with RUNNER_TEMP required\n' >&2
  exit 78
}
df -h "$RUNNER_TEMP" /
run=$(mktemp -d "$RUNNER_TEMP/check-1125-lint.XXXXXXXX")
mkdir -p "$run/src" "$run/tmp" "$run/go-tmp" "$run/go-cache" "$run/golangci-cache" "$run/bin"
printf 'RUN=%s\n' "$run"

printf 'source_hashes_at_checkout:\n'
sha256sum docs/browser.md \
  pkg/gateway/browser_sessions_expiry_wait_cap_test.go \
  pkg/gateway/packages_longop_body_ceiling_test.go \
  pkg/tools/browser/form_fill.go \
  pkg/tools/browser/form_fill_reason_test.go \
  pkg/tools/browser/parity_s039_typing_speed_test.go

tar -cf - --exclude=./.git --exclude=./node_modules --exclude=./dist \
  --exclude=./test-results --exclude=./playwright-report --exclude=./pkg/gateway/spa \
  --exclude='./.proof*' . | tar -xf - -C "$run/src"
cd "$run/src"
cat > "$run/hashes.sha256" <<'HASHES'
fe2209c3c91ebb3b2a00afac71636341cab3b34127ffa7f4cb16ca59cba49961  docs/browser.md
df0086c89905ac51d2cddd5f7426d0e19a26d75c5d2baae3b407b34df0525e77  pkg/gateway/browser_sessions_expiry_wait_cap_test.go
a85761c021265273af62b6164ca75f067b14aa2f84aa9405de319ce04cf5cc3a  pkg/gateway/packages_longop_body_ceiling_test.go
e918b10e43bb37af442fdd9373e810a13396231982c6995bae1bd5dce2c3eafe  pkg/tools/browser/form_fill.go
06a82e01117c83064110c2877592e4355419e061719d5c1e7ae0af5b4908f528  pkg/tools/browser/form_fill_reason_test.go
2f6f5bd3fa3828615f806c56abff7e13b05d6394fafcea398baa749814b22062  pkg/tools/browser/parity_s039_typing_speed_test.go
HASHES
printf 'source_hashes_in_work_area:\n'
sha256sum -c "$run/hashes.sha256"
mkdir -p pkg/gateway/spa/assets
printf '<!doctype html>\n' > pkg/gateway/spa/index.html
touch pkg/gateway/spa/assets/.keep

export TMPDIR="$run/tmp" GOTMPDIR="$run/go-tmp" GOCACHE="$run/go-cache"
export GOLANGCI_LINT_CACHE="$run/golangci-cache" GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 GOFLAGS=-p=2
printf 'go_env: %s\n' "$(go env GOCACHE GOMODCACHE GOTMPDIR | tr '\n' ' ')"
printf 'golangci_tarball_sha256=9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea\n'
curl -fsSL -o "$run/golangci.tgz" "https://github.com/golangci/golangci-lint/releases/download/v2.15.0/golangci-lint-2.15.0-linux-amd64.tar.gz"
printf '%s  %s\n' 9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea "$run/golangci.tgz" | sha256sum -c -
tar -xzf "$run/golangci.tgz" -C "$run/bin" --strip-components=1
printf 'golangci_version=%s\n' "$("$run/bin/golangci-lint" version --short 2>&1)"

rc=0
"$run/bin/golangci-lint" run --build-tags=goolm,stdjson,s1seams --timeout 30m --concurrency 2 ./pkg/gateway || rc=$?
printf 'lint_gateway_exit=%s\n' "$rc"
df -h "$RUNNER_TEMP" /
exit "$rc"
