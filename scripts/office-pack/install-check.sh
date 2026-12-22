#!/usr/bin/env bash
# Install-path check for the packaging dry run (#1713, spec §10; Chrome
# bundle #1913). Runs scripts/install.sh against an unpublished release
# folder on the machine it should install on, then checks what landed:
#
#   1. default install: the binary, pdfium/ and documents/ in the §10
#      folders (Linux <prefix>/share/omnipus/<slot>, macOS <prefix>/<slot>)
#      and the bundled Chrome where the platform carries one;
#   2. the installed renderer answers a real request (its packaged manifest
#      and file fingerprints are checked by renderer-smoke.py), the installed
#      document runtime passes the P8 smoke (tests/p8/test_native_packaging.py)
#      from its installed folder, and the installed binary's own doctor has
#      no pdf-renderer warning (WARN-PREVIEW-000/001) for this prefix;
#   3. the opt-out: an unknown option (--without-office, gone since
#      5 Dec 2026, Q3) is refused and changes nothing;
#      --without-pdf-renderer removes pdfium/ and keeps documents/;
#   4. a tampered component download refuses the install and leaves no
#      component folder behind.
#
# usage: install-check.sh <release-dir> <prefix>
#   <release-dir> holds omnipus_<Os>_<arch>.tar.gz,
#   pdfium_<os>_<arch>.tar.gz, documents_<os>_<arch>.tar.gz and checksums.txt
#   for this machine.
#   <prefix> is created; the binary goes to <prefix>/bin.
set -euo pipefail

[ "$#" -eq 2 ] || { echo "usage: install-check.sh <release-dir> <prefix>" >&2; exit 2; }
rel="$(cd "$1" && pwd)"
mkdir -p "$2"
prefix="$(cd "$2" && pwd)"
repo="$(cd "$(dirname "$0")/../.." && pwd)"
here="$repo/scripts/office-pack"

die() { echo "install-check: FAIL: $*" >&2; exit 1; }
step() { echo; echo "== install-check: $*"; }

case "$(uname -s)" in
  Linux) os=linux; goos_root="$prefix/share/omnipus" ;;
  Darwin) os=darwin; goos_root="$prefix" ;;
  *) die "unsupported OS $(uname -s)" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) die "unsupported architecture $(uname -m)" ;;
esac
pdfium="$goos_root/pdfium"
chromium="$goos_root/chromium"
documents="$goos_root/documents"

run_install() { # <prefix> <release-dir> [flags]
  local p="$1" r="$2"
  shift 2
  OMNIPUS_INSTALL_BASE_URL="file://$r" OMNIPUS_INSTALL_DIR="$p/bin" sh "$repo/scripts/install.sh" "$@"
}

# ── 1. Default install ───────────────────────────────────────────────────────
step "default install from $rel"
run_install "$prefix" "$rel" || die "install.sh exited $?"
step "installed tree (depth 4)"
find "$prefix" -maxdepth 4 | sort | sed "s|^$prefix|<prefix>|"

[ -x "$prefix/bin/omnipus" ] || die "no binary at $prefix/bin/omnipus"
[ -f "$pdfium/manifest.json" ] || die "no pdfium/manifest.json at $pdfium"
[ -x "$pdfium/omnipus-pdfium" ] || die "no renderer program at $pdfium/omnipus-pdfium"
[ -f "$documents/manifest.json" ] || die "no documents/manifest.json at $documents"
[ -x "$documents/bin/python3" ] || die "no document Python at $documents/bin/python3"

# Bundled Chrome (ADR-052): every platform but Linux arm64 carries one.
case "$os-$arch" in
  linux-amd64) chrome="$chromium/chrome-linux64/chrome"; sha="$chromium/chrome-linux64/chrome.sha256" ;;
  darwin-arm64) chrome="$chromium/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"; sha="$chromium/chrome-mac-arm64/chrome.sha256" ;;
  darwin-amd64) chrome="$chromium/chrome-mac-x64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"; sha="$chromium/chrome-mac-x64/chrome.sha256" ;;
  *) chrome=""; sha="" ;;
esac
if [ -n "$chrome" ]; then
  [ -x "$chrome" ] || die "no bundled Chrome at $chrome"
  [ -f "$sha" ] || die "no chrome.sha256 at $sha"
  echo "install-check: bundled Chrome present: $chrome"
else
  [ ! -e "$chromium" ] || die "unexpected chromium/ on $os/$arch at $chromium"
  echo "install-check: no bundled Chrome on $os/$arch, as planned"
fi

# ── 2. The installed renderer works ──────────────────────────────────────────
step "renderer answers a real request"
python3 "$here/renderer-smoke.py" "$pdfium" || die "renderer smoke failed"

step "document runtime passes the P8 smoke from its installed folder"
OMNIPUS_P8_DOCUMENTS_ROOT="$documents" python3 "$repo/tests/p8/test_native_packaging.py" \
  || die "the installed document runtime failed tests/p8/test_native_packaging.py"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# ── 2b. The installed binary's own lookup accepts the layout ─────────────────
# #2054 Stage 3 item 4 (CA ruling 6 Dec 23:50Z): the installed binary's own
# doctor pdf-renderer rows (WARN-PREVIEW-000 / WARN-PREVIEW-001,
# pkg/app/internal/doctor/preview.go) must be clean for this prefix. Runs
# before step 3, which removes pdfium/. doctor exits 1 on ANY warning, so the
# output is read, not the exit code: other rows (e.g. WARN-PREVIEW-003/004)
# depend on the machine, not the install. A fresh OMNIPUS_HOME keeps an
# operator registration from standing in for the packaged slot.
step "installed binary's doctor: pdf-renderer rows (WARN-PREVIEW-000/001)"
doctor_home="$work/doctor-home"
mkdir -p "$doctor_home"
doctor_status=0
doctor_out="$(env -u OMNIPUS_CONFIG OMNIPUS_HOME="$doctor_home" "$prefix/bin/omnipus" doctor 2>&1)" || doctor_status=$?
printf '%s\n' "$doctor_out"
renderer_rows="$(grep -E 'WARN-PREVIEW-00[01]:' <<<"$doctor_out" || true)"
[ -z "$renderer_rows" ] || die "the installed binary's doctor reports a pdf-renderer problem: $renderer_rows"
if [ "$doctor_status" -eq 0 ]; then
  grep -q "all checks passed" <<<"$doctor_out" || die "omnipus doctor exited 0 without 'all checks passed'"
else
  grep -q "warning(s) found" <<<"$doctor_out" || die "omnipus doctor exited $doctor_status without its warning list"
fi
echo "install-check: installed doctor has no pdf-renderer warning"

# ── 3. Opt-outs on re-run ────────────────────────────────────────────────────
step "re-run with an unknown option (--without-office) is refused"
if run_install "$prefix" "$rel" --without-office; then
  die "install.sh accepted --without-office, which no longer exists"
fi
[ -f "$pdfium/manifest.json" ] || die "pdfium/ missing after a refused --without-office"
[ -f "$documents/manifest.json" ] || die "documents/ missing after a refused --without-office"
echo "install-check: --without-office refused, pdfium/ and documents/ kept"

step "re-run with --without-pdf-renderer"
run_install "$prefix" "$rel" --without-pdf-renderer || die "install.sh --without-pdf-renderer exited $?"
[ -x "$prefix/bin/omnipus" ] || die "binary missing after --without-pdf-renderer"
[ ! -e "$pdfium" ] || die "pdfium/ still present after --without-pdf-renderer"
[ -f "$documents/manifest.json" ] || die "documents/ missing after --without-pdf-renderer"
echo "install-check: documents/ kept, pdfium/ removed"

# ── 4. A tampered component refuses the install ──────────────────────────────
step "tampered renderer download is refused"
bad="$work/bad-release"
mkdir -p "$bad"
cp "$rel"/* "$bad"/
printf 'tampered' >> "$bad/pdfium_${os}_${arch}.tar.gz"
if run_install "$work/bad-prefix" "$bad"; then
  die "install.sh accepted a tampered pdfium_${os}_${arch}.tar.gz"
fi
if [ "$os" = linux ]; then bad_root="$work/bad-prefix/share/omnipus"; else bad_root="$work/bad-prefix"; fi
[ ! -e "$bad_root/pdfium" ] || die "a tampered install left $bad_root/pdfium behind"
[ ! -e "$bad_root/documents" ] || die "a tampered install left $bad_root/documents behind"
echo "install-check: tampered download refused, nothing installed"

echo
echo "install-check: OK on $os/$arch"
