#!/usr/bin/env bash
# Proof that check-chrome-host-libs-sync.sh catches a drifted Chrome
# library list in each consumer, on copies of the real files (the checkout is
# never changed).
set -u

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
CHECK="$SCRIPT_DIR/check-chrome-host-libs-sync.sh"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/chrome-host-libs-test.XXXXXX")" || exit 1
trap 'rm -rf "$WORK"' EXIT

fail=0
fresh() {
  rm -rf "$WORK/c"
  mkdir -p "$WORK/c"
  cp "$REPO_ROOT/scripts/office-pack/chrome-host-libs.env" "$WORK/c/env"
  cp "$REPO_ROOT/scripts/install.sh" "$WORK/c/install.sh"
  cp "$REPO_ROOT/.goreleaser.yaml" "$WORK/c/goreleaser.yaml"
  cp "$REPO_ROOT/docker/Dockerfile.goreleaser" "$WORK/c/Dockerfile"
}
run_check() {
  HOST_LIBS_ENV="$WORK/c/env" INSTALL_SH="$WORK/c/install.sh" \
    GORELEASER_YAML="$WORK/c/goreleaser.yaml" DOCKERFILE="$WORK/c/Dockerfile" \
    bash "$CHECK" > "$WORK/out.log" 2>&1
}
expect() { # <want exit> <case name>
  run_check
  local code=$?
  if [ "$code" -ne "$1" ]; then
    echo "check-chrome-host-libs-sync.test: $2: got exit $code, want $1" >&2
    cat "$WORK/out.log" >&2
    fail=1
  else
    echo "check-chrome-host-libs-sync.test: $2: exit $code as expected"
  fi
}

# add_dependency <deb|rpm> <package>: first entry of that nfpm dependencies list.
add_dependency() {
  python3 - "$WORK/c/goreleaser.yaml" "$1" "$2" <<'PY' || { echo "test setup: cannot add $2 to the $1 dependencies" >&2; exit 1; }
import sys
path, fmt, pkg = sys.argv[1:]
lines = open(path, encoding="utf-8").read().split("\n")
i = lines.index(f"      {fmt}:")
assert lines[i + 1] == "        dependencies:", lines[i + 1]
lines.insert(i + 2, f"          - {pkg}")
open(path, "w", encoding="utf-8").write("\n".join(lines))
PY
}

fresh
expect 0 "real files"

# A library dropped from install.sh's copy of the list.
fresh
sed -i.bak 's/ libgbm1 / /' "$WORK/c/install.sh"
cmp -s "$WORK/c/install.sh" "$WORK/c/install.sh.bak" && { echo "test setup: libgbm1 not found in install.sh" >&2; exit 1; }
expect 1 "install.sh lost a library"

# A library added only to the env file (install.sh, deb and Docker lag).
fresh
sed -i.bak 's/^CHROME_DEB_LIBS="/CHROME_DEB_LIBS="libdrift0 /' "$WORK/c/env"
expect 1 "env file gained a library"

# A deb dependency dropped from .goreleaser.yaml.
fresh
grep -q '^          - libgbm1$' "$WORK/c/goreleaser.yaml" || { echo "test setup: libgbm1 not a deb dependency" >&2; exit 1; }
sed -i.bak '/^          - libgbm1$/d' "$WORK/c/goreleaser.yaml"
expect 1 "deb dependency dropped"

# A library Chrome does not link (it was on the list only for the Office
# program removed in #2054), added consistently to every consumer, is
# refused: the list carries what Chrome-for-Testing links against plus fonts
# (founder, 5 Dec 2026, Q1). In sync is not enough.
fresh
sed -i.bak 's/^CHROME_DEB_LIBS="/CHROME_DEB_LIBS="libxinerama1 /' "$WORK/c/env" "$WORK/c/install.sh"
cmp -s "$WORK/c/install.sh" "$WORK/c/install.sh.bak" && { echo "test setup: CHROME_DEB_LIBS not found in install.sh" >&2; exit 1; }
add_dependency deb libxinerama1
expect 1 "deb library Chrome does not link, in every consumer"
grep -q 'libxinerama1' "$WORK/out.log" || { echo "check-chrome-host-libs-sync.test: the refusal does not name libxinerama1" >&2; cat "$WORK/out.log" >&2; fail=1; }

# The same for the rpm names.
fresh
sed -i.bak 's/^CHROME_RPM_LIBS="/CHROME_RPM_LIBS="libX11-xcb /' "$WORK/c/env" "$WORK/c/install.sh"
cmp -s "$WORK/c/install.sh" "$WORK/c/install.sh.bak" && { echo "test setup: CHROME_RPM_LIBS not found in install.sh" >&2; exit 1; }
add_dependency rpm libX11-xcb
expect 1 "rpm library Chrome does not link, in every consumer"
grep -q 'libX11-xcb' "$WORK/out.log" || { echo "check-chrome-host-libs-sync.test: the refusal does not name libX11-xcb" >&2; cat "$WORK/out.log" >&2; fail=1; }

# The Docker image going back to its own list.
fresh
sed -i.bak '/chrome-host-libs.env/d' "$WORK/c/Dockerfile"
expect 1 "Dockerfile stops reading the env file"

[ "$fail" -eq 0 ] || exit 1
echo "check-chrome-host-libs-sync.test: OK"
