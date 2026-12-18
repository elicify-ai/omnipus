#!/usr/bin/env bats
#
# install-check.sh: the pdf-renderer proof (#2054 Stage 3 review item 4).
#
# 0a19c9bbf dropped the Go resolve step; 8826b606e deleted that tool. The
# check must now run the installed binary's OWN doctor pdf-renderer rows
# (WARN-PREVIEW-000 / WARN-PREVIEW-001, pkg/app/internal/doctor/preview.go)
# against the installed prefix, and fail on either. renderer-smoke.py is
# Python and does not prove the binary's own lookup accepts the layout.
#
# Seam (no product code, no change to the script): install-check.sh finds
# install.sh and renderer-smoke.py from its OWN location
# (repo="$(dirname $0)/../.."). Each test copies the unmodified script into
# a sandbox "repo" next to stub install.sh and renderer-smoke.py, and the stub
# install.sh installs a fake omnipus. The fake `omnipus doctor` imitates the
# real one: pdfium resolved from the binary's own path, warnings printed as
# "  [n] CODE: text" on STDERR, exit 1 when any warning exists (command.go
# runDoctor), "omnipus doctor: all checks passed." and exit 0 otherwise.
#
# Rows: T1 good layout passes and ran doctor from the installed prefix;
# T2 planted fault (pdfium folder moved away after the file checks) fails
# and the failure names the doctor row; T3/T4 the binary's own doctor says
# damaged / path unknown, layout files fine: fails; T5 unrelated doctor
# warnings do not fail the check.

SCRIPT_SRC="${INSTALL_CHECK_SRC:-${BATS_TEST_DIRNAME}/install-check.sh}"

setup() {
  SANDBOX="$(mktemp -d)"
  export HOME="$SANDBOX/home"
  mkdir -p "$HOME"
  REPO="$SANDBOX/repo"
  mkdir -p "$REPO/scripts/office-pack"
  cp "$SCRIPT_SRC" "$REPO/scripts/office-pack/install-check.sh"
  DOCTOR_LOG="$SANDBOX/doctor-calls.log"
  export DOCTOR_LOG

  # Stub install.sh: lays out the same folders as the real one.
  cat > "$REPO/scripts/install.sh" <<'STUB'
#!/bin/sh
set -eu
with_renderer=1
for a in "$@"; do
  case "$a" in
    --without-pdf-renderer) with_renderer=0 ;;
    *) echo "install.sh: unknown option '$a'" >&2; exit 1 ;;
  esac
done
rel="${OMNIPUS_INSTALL_BASE_URL#file://}"
bin="$OMNIPUS_INSTALL_DIR"
case "$(uname -s)" in Linux) root="$bin/../share/omnipus" ;; *) root="$bin/.." ;; esac
if [ "$with_renderer" = 1 ]; then
  for f in "$rel"/pdfium_*.tar.gz; do
    [ "$(cat "$f")" = good ] || { echo "install.sh: checksum mismatch" >&2; exit 1; }
  done
fi
mkdir -p "$bin" "$root"
cp "$FAKE_OMNIPUS" "$bin/omnipus"
chmod +x "$bin/omnipus"
# P8 document runtime: always installed (no opt-out), placed only after the
# checksum check above, like the real installer. Fakes only the two entries
# install-check.sh looks for: a manifest file and an executable bin/python3
# (an empty shell script, never a real Python).
mkdir -p "$root/documents/bin"
echo '{}' > "$root/documents/manifest.json"
printf '#!/bin/sh\n' > "$root/documents/bin/python3"
chmod +x "$root/documents/bin/python3"
if [ "$with_renderer" = 1 ]; then
  mkdir -p "$root/pdfium"
  echo '{}' > "$root/pdfium/manifest.json"
  printf '#!/bin/sh\n' > "$root/pdfium/omnipus-pdfium"
  chmod +x "$root/pdfium/omnipus-pdfium"
  if [ "$(uname -s)-$(uname -m)" = Linux-x86_64 ]; then
    c="$root/chromium/chrome-linux64"
    mkdir -p "$c"
    printf '#!/bin/sh\n' > "$c/chrome"; chmod +x "$c/chrome"
    echo 0 > "$c/chrome.sha256"
  fi
else
  rm -rf "$root/pdfium"
fi
STUB

  # Stub renderer-smoke.py: passes. With PLANT_MOVE_PDFIUM=1 it moves the
  # pdfium folder away after the script's own file checks have passed.
  cat > "$REPO/scripts/office-pack/renderer-smoke.py" <<'STUB'
#!/usr/bin/env python3
import os, sys
if os.environ.get("PLANT_MOVE_PDFIUM") == "1":
    os.rename(sys.argv[1], sys.argv[1] + ".moved-away")
sys.exit(0)
STUB

  # Stub P8 smoke (tests/p8/test_native_packaging.py): passes, like the
  # renderer-smoke.py stub. It fakes the whole document-runtime smoke; that
  # smoke is not what these rows test (they test the doctor step).
  mkdir -p "$REPO/tests/p8"
  cat > "$REPO/tests/p8/test_native_packaging.py" <<'STUB'
#!/usr/bin/env python3
import sys
sys.exit(0)
STUB

  # Fake installed binary. Only `doctor` and `version` exist.
  FAKE_OMNIPUS="$SANDBOX/fake-omnipus"
  cat > "$FAKE_OMNIPUS" <<'STUB'
#!/bin/sh
self="$0"
case "$1" in
  version) echo "omnipus fake v0.0.0"; exit 0 ;;
  doctor)
    echo "doctor $self" >> "$DOCTOR_LOG"
    here="$(cd "$(dirname "$self")" && pwd)"
    if [ "$(uname -s)" = Linux ]; then p="$here/../share/omnipus/pdfium"; else p="$here/../pdfium"; fi
    warns=""
    if [ "${FAKE_DOCTOR_PATH_UNKNOWN:-}" = 1 ]; then
      warns="$warns|WARN-PREVIEW-000: Document preview components could not be checked (the Omnipus executable path is unknown: fake)."
    elif [ "${FAKE_DOCTOR_DAMAGED:-}" = 1 ]; then
      warns="$warns|WARN-PREVIEW-001: PDF renderer damaged (fingerprint mismatch): PDF previews send the PDF or its text, without page images."
    elif [ ! -f "$p/manifest.json" ]; then
      warns="$warns|WARN-PREVIEW-001: PDF renderer is not installed."
    fi
    if [ "${FAKE_DOCTOR_OTHER:-}" = 1 ]; then
      warns="$warns|WARN-PREVIEW-003: Document preview memory limit not enforced: fake.|WARN-PREVIEW-004: Office page pictures need Chrome: fake."
    fi
    if [ -z "$warns" ]; then echo "omnipus doctor: all checks passed."; exit 0; fi
    echo "omnipus doctor: warning(s) found:" >&2
    i=0
    echo "$warns" | tr '|' '\n' | while IFS= read -r w; do
      [ -n "$w" ] || continue
      i=$((i+1)); echo "  [$i] $w" >&2
    done
    exit 1 ;;
esac
exit 0
STUB
  chmod +x "$FAKE_OMNIPUS"
  export FAKE_OMNIPUS

  # A fake release folder for this machine.
  REL="$SANDBOX/release"
  mkdir -p "$REL"
  case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; *) arch=arm64 ;; esac
  case "$(uname -s)" in Linux) os=linux ;; *) os=darwin ;; esac
  echo good > "$REL/pdfium_${os}_${arch}.tar.gz"
  echo x > "$REL/omnipus_fake.tar.gz"
  echo x > "$REL/checksums.txt"
  PREFIX="$SANDBOX/prefix"
}

teardown() {
  rm -rf "$SANDBOX"
}

run_check() {
  run bash "$REPO/scripts/office-pack/install-check.sh" "$REL" "$PREFIX"
}

@test "T1 good layout: passes and runs the installed binary's own doctor" {
  run_check
  [ "$status" -eq 0 ] || { echo "$output"; false; }
  [[ "$output" == *"install-check: OK"* ]]
  [ -f "$DOCTOR_LOG" ] || { echo "install-check never ran 'omnipus doctor'"; false; }
  grep -q "^doctor $PREFIX/bin/omnipus\$" "$DOCTOR_LOG" || { cat "$DOCTOR_LOG"; false; }
}

@test "T2 planted fault: pdfium folder moved away after the file checks fails on the doctor row" {
  export PLANT_MOVE_PDFIUM=1
  run_check
  [ "$status" -ne 0 ] || { echo "check passed with the pdfium folder moved away"; false; }
  [ -f "$DOCTOR_LOG" ] || { echo "no doctor run; failed for another reason: $output"; false; }
  [[ "$output" == *"WARN-PREVIEW-001"* ]] || { echo "failure does not name WARN-PREVIEW-001: $output"; false; }
}

@test "T3 doctor reports the renderer damaged (layout files look fine): fails" {
  export FAKE_DOCTOR_DAMAGED=1
  run_check
  [ "$status" -ne 0 ] || { echo "check passed although doctor reported WARN-PREVIEW-001"; false; }
  [[ "$output" == *"WARN-PREVIEW-001"* ]] || { echo "$output"; false; }
}

@test "T4 doctor cannot check the components (WARN-PREVIEW-000): fails" {
  export FAKE_DOCTOR_PATH_UNKNOWN=1
  run_check
  [ "$status" -ne 0 ] || { echo "check passed although doctor reported WARN-PREVIEW-000"; false; }
  [[ "$output" == *"WARN-PREVIEW-000"* ]] || { echo "$output"; false; }
}

@test "T5 unrelated doctor warnings (003, 004; doctor exits 1) do not fail the check" {
  export FAKE_DOCTOR_OTHER=1
  run_check
  [ "$status" -eq 0 ] || { echo "$output"; false; }
  [ -f "$DOCTOR_LOG" ] || { echo "install-check never ran 'omnipus doctor'"; false; }
}
