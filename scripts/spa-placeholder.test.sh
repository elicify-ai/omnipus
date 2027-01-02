#!/usr/bin/env bash
# Proof for the #687 spa-placeholder make target: it creates a small
# placeholder page only when pkg/gateway/spa/ is missing or empty, and leaves
# a filled folder byte-identical. The placeholder path stays ignored by git.
# Works in a temporary copy of the Makefile; never touches the repo tree.
# Run: bash scripts/spa-placeholder.test.sh   (exit 0 = all cases passed)

set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/spa-placeholder-test.XXXXXX")" || exit 1
trap 'rm -rf "$WORK"' EXIT

fail=0
check() { # name want got
  if [ "$2" != "$3" ]; then
    echo "FAIL $1: want '$2', got '$3'" >&2
    fail=1
  else
    echo "ok   $1"
  fi
}

cp "$REPO_ROOT/Makefile" "$WORK/Makefile" || exit 1
SPA="$WORK/pkg/gateway/spa"

# Command-line overrides keep Makefile's git describe/rev-parse from running.
run_target() {
  make -s -C "$WORK" spa-placeholder VERSION=test GIT_COMMIT=test > "$WORK/make.log" 2>&1
}

# snapshot <dir>: every path below dir plus each regular file's sha256.
snapshot() {
  local dir="$1" f
  (
    cd "$dir" || exit 1
    find . -mindepth 1 | LC_ALL=C sort
    find . -mindepth 1 -type f | LC_ALL=C sort | while IFS= read -r f; do
      printf '%s ' "$f"
      sha256sum "$f" | cut -d' ' -f1
    done
  )
}

# 1. missing folder: placeholder page created.
rm -rf "$WORK/pkg"
run_target; code=$?
check "missing folder exit" 0 "$code"
if [ -f "$SPA/index.html" ] && [ -s "$SPA/index.html" ]; then
  check "missing folder gets a placeholder" yes yes
else
  check "missing folder gets a placeholder" yes no
fi

# 2. empty folder: placeholder page created.
rm -rf "$WORK/pkg"
mkdir -p "$SPA"
run_target; code=$?
check "empty folder exit" 0 "$code"
if [ -f "$SPA/index.html" ] && [ -s "$SPA/index.html" ]; then
  check "empty folder gets a placeholder" yes yes
else
  check "empty folder gets a placeholder" yes no
fi

# 3. filled folder (index, asset, hidden file): left byte-identical.
rm -rf "$WORK/pkg"
mkdir -p "$SPA/assets"
printf '<!doctype html><title>real build</title>\n' > "$SPA/index.html"
printf 'console.log("real");\n' > "$SPA/assets/app.js"
printf 'hidden\n' > "$SPA/.keep"
before="$(snapshot "$SPA")"
run_target; code=$?
after="$(snapshot "$SPA")"
check "filled folder exit" 0 "$code"
if [ "$before" = "$after" ]; then
  check "filled folder unchanged" yes yes
else
  check "filled folder unchanged" yes no
fi

# 4. a folder holding only an asset is not empty: no index.html appears.
rm -rf "$WORK/pkg"
mkdir -p "$SPA/assets"
printf 'console.log("real");\n' > "$SPA/assets/app.js"
before="$(snapshot "$SPA")"
run_target; code=$?
after="$(snapshot "$SPA")"
check "asset-only folder exit" 0 "$code"
if [ "$before" = "$after" ] && [ ! -e "$SPA/index.html" ]; then
  check "asset-only folder unchanged" yes yes
else
  check "asset-only folder unchanged" yes no
fi

# 5. a folder holding only a hidden file is not empty: no index.html appears.
rm -rf "$WORK/pkg"
mkdir -p "$SPA"
printf 'hidden\n' > "$SPA/.keep"
before="$(snapshot "$SPA")"
run_target; code=$?
after="$(snapshot "$SPA")"
check "hidden-only folder exit" 0 "$code"
if [ "$before" = "$after" ] && [ ! -e "$SPA/index.html" ]; then
  check "hidden-only folder unchanged" yes yes
else
  check "hidden-only folder unchanged" yes no
fi

# 6. the placeholder path stays ignored by git.
if grep -qxF 'pkg/gateway/spa/' "$REPO_ROOT/.gitignore"; then
  check "placeholder path ignored by git" yes yes
else
  check "placeholder path ignored by git" yes no
fi

if [ "$fail" -ne 0 ]; then
  echo "spa-placeholder.test: FAILED" >&2
  exit 1
fi
echo "spa-placeholder.test: OK"
