#!/bin/sh
# Omnipus installer — POSIX sh, no bashisms.
#
# Downloads the latest GitHub Release binary for the current OS+arch,
# verifies the SHA256 against checksums.txt, and installs to
# ${OMNIPUS_INSTALL_DIR:-/usr/local/bin}/omnipus.
#
# Usage:
#   curl -sSL https://raw.githubusercontent.com/elicify-ai/omnipus/main/scripts/install.sh | sh
#   curl -sSL .../install.sh | sh -s -- --without-pdf-renderer
#
# Options:
#   --without-pdf-renderer   do not install the PDF page renderer
#   A re-run follows the choice: an opted-out component that an earlier run
#   installed is removed. LibreOffice is always installed (there is no
#   --without-office any more; an unknown option stops the installer).
#
# Environment overrides:
#   OMNIPUS_VERSION           tag to install (default: latest GitHub Release)
#   OMNIPUS_INSTALL_DIR       target directory (default: /usr/local/bin)
#   OMNIPUS_INSTALL_BASE_URL  release base for EVERY download (archive,
#                             checksums.txt, components), e.g.
#                             file:///path/to/release-dir — checksums are
#                             still verified (testing a release before it
#                             is published)
#   OMNIPUS_INSTALL_URL       override the binary archive URL only (local
#                             testing, e.g. file:///path/to/omnipus_Linux_x86_64.tar.gz
#                             — checksum verification is skipped and the
#                             Office preview components and the document
#                             runtime are not installed)
#   OMNIPUS_REPO              GitHub repo path (default: elicify-ai/omnipus)
#
# Supported platforms:
#   Linux x86_64, Linux aarch64, macOS arm64 (Apple Silicon), macOS x86_64
#   (Intel) — see docs/operations/platform-support.md.
#
# Office preview components (office-preview spec §10): by default the
# installer also fetches the release's separate downloads
# office_<os>_<arch>.tar.gz (official LibreOffice 26.8 with its packaged
# manifest) and pdfium_<os>_<arch>.tar.gz (the PDF page renderer), checks
# each against checksums.txt (a mismatch refuses the whole install), and
# unpacks them where the binary looks for them:
#   Linux: <install dir>/../share/omnipus/{office,pdfium}
#   macOS: <install dir>/../{office,pdfium}
#
# Document runtime (P8): by default the installer also fetches
# documents_<os>_<arch>.tar.gz — the Python, the document libraries
# (python-docx, openpyxl, python-pptx, reportlab, pypdf) and the font the
# bundled office skills use — checks it the same way and unpacks it into
#   Linux: <install dir>/../share/omnipus/documents
#   macOS: <install dir>/../documents
# There is no option to skip it.
#
# ADR-052 Phase 1 (Bundles + installer):
#   - On Linux, after extracting the archive we verify the bundled Chrome's
#     chrome.sha256 against the binary's actual SHA-256. A mismatch aborts
#     the install (refuse-to-install, no fall-back). Bare-binary users with
#     no chromium/ payload (older archives, hand-built tarballs, linux/arm64
#     archives since CfT publishes no linux-arm64 build) skip this check
#     cleanly.
#   - On Linux, we ensure Chrome's documented host shared libraries are
#     installed (apt or dnf), absent which a bundled full Chrome exits
#     "error while loading shared libraries". This is the C2 host-prereq
#     admission from ADR-052 — a minimal Debian / RHEL install needs this;
#     a stock desktop already has them.
#   - The chromium/ directory is moved to a sibling of the installed binary
#     so the runtime's os.Executable()-based resolver
#     (pkg/tools/browser/exec_resolver.go::packageChromeRoot) finds it. With
#     the default /usr/local/bin install, that is
#     /usr/local/share/omnipus/chromium; with $HOME/.local/bin, that is
#     $HOME/.local/share/omnipus/chromium. The runtime's findPackageChrome
#     looks for chromium/<fullChromeBinaryRelPath()> (linux:
#     chromium/chrome-linux64/chrome) — the install.sh's staged chromium/
#     dir is laid out to match.
#   - macOS Phase 3 (ADR-052 C3 option ii): Chrome IS bundled in the Darwin
#     archive as a Google-signed sibling. On macOS the binary lives inside
#     a .app bundle (Google Chrome for Testing.app/Contents/MacOS/...);
#     chrome.sha256 sits BESIDE the .app at <extract-subdir>/chrome.sha256
#     (NOT inside the .app — writing inside would break the bundle's
#     CodeDirectory signature). The chromium/ dir is laid down at
#     <INSTALL_DIR>/../chromium so the runtime's packageChromeRoot
#     candidate <dir(exe)>/../chromium finds it. macOS needs NO host
#     shared-libraries install — the .app bundle ships its own dylibs per
#     ADR-052 C2 — so the apt/dnf block below is Linux-only (Darwin skips
#     it cleanly via the `OS = Linux` gate).

set -eu

REPO="${OMNIPUS_REPO:-elicify-ai/omnipus}"
INSTALL_DIR="${OMNIPUS_INSTALL_DIR:-/usr/local/bin}"
VERSION="${OMNIPUS_VERSION:-}"
EXPLICIT_URL="${OMNIPUS_INSTALL_URL:-}"
BASE_OVERRIDE="${OMNIPUS_INSTALL_BASE_URL:-}"
# No option turns LibreOffice or the document runtime off; only
# OMNIPUS_INSTALL_URL (binary archive only) sets WITH_OFFICE=0 and
# WITH_DOCUMENTS=0 below.
WITH_OFFICE=1
WITH_RENDERER=1
WITH_DOCUMENTS=1

# ── Helpers ──────────────────────────────────────────────────────────────────

err() {
  printf 'omnipus install: %s\n' "$*" >&2
  exit 1
}

info() {
  printf 'omnipus install: %s\n' "$*"
}

require() {
  command -v "$1" >/dev/null 2>&1 || err "required command '$1' not found"
}

for arg in "$@"; do
  case "$arg" in
    --without-pdf-renderer) WITH_RENDERER=0 ;;
    *) err "unknown option '$arg' (supported: --without-pdf-renderer)" ;;
  esac
done

require uname
require tar
require mkdir
require chmod
require rm

# Need a download tool — prefer curl, fall back to wget.
if command -v curl >/dev/null 2>&1; then
  download() { curl -fsSL -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
  download() { wget -qO "$2" "$1"; }
else
  err "neither curl nor wget is installed"
fi

# Pick the available SHA256 tool.
if command -v sha256sum >/dev/null 2>&1; then
  sha256_of() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
  sha256_of() { shasum -a 256 "$1" | awk '{print $1}'; }
else
  sha256_of() { echo ""; }  # no verifier available
fi

# ── Detect platform ──────────────────────────────────────────────────────────

OS_RAW="$(uname -s)"
ARCH_RAW="$(uname -m)"

case "$OS_RAW" in
  Linux)  OS="Linux";  GOOS="linux"  ;;
  Darwin) OS="Darwin"; GOOS="darwin" ;;
  *)
    err "unsupported OS '$OS_RAW'. The installer supports Linux and macOS; Windows uses Docker. See https://github.com/${REPO}#platform-support"
    ;;
esac

case "$ARCH_RAW" in
  x86_64|amd64)
    ARCH="x86_64"; GOARCH="amd64"
    ;;
  aarch64|arm64)
    ARCH="arm64"; GOARCH="arm64"
    ;;
  *)
    err "unsupported architecture '$ARCH_RAW'. The installer supports x86_64 and arm64. See https://github.com/${REPO}#platform-support"
    ;;
esac

PLATFORM="${OS}_${ARCH}"
ARCHIVE_NAME="omnipus_${PLATFORM}.tar.gz"
OFFICE_NAME="office_${GOOS}_${GOARCH}.tar.gz"
RENDERER_NAME="pdfium_${GOOS}_${GOARCH}.tar.gz"
DOCUMENTS_NAME="documents_${GOOS}_${GOARCH}.tar.gz"

# ── Resolve URL ──────────────────────────────────────────────────────────────

BASE_URL=""
if [ -n "$EXPLICIT_URL" ]; then
  ARCHIVE_URL="$EXPLICIT_URL"
  CHECKSUMS_URL=""
  info "using explicit OMNIPUS_INSTALL_URL — checksum verification skipped"
  if [ "$WITH_OFFICE" -eq 1 ] || [ "$WITH_RENDERER" -eq 1 ] || [ "$WITH_DOCUMENTS" -eq 1 ]; then
    info "(note: OMNIPUS_INSTALL_URL installs the binary archive only — the Office preview components and the document runtime are not installed)"
  fi
  WITH_OFFICE=0
  WITH_RENDERER=0
  WITH_DOCUMENTS=0
  KEEP_COMPONENTS=1
else
  if [ -n "$BASE_OVERRIDE" ]; then
    BASE_URL="${BASE_OVERRIDE%/}"
    info "using OMNIPUS_INSTALL_BASE_URL ${BASE_URL} — checksums are verified"
  elif [ -z "$VERSION" ]; then
    BASE_URL="https://github.com/${REPO}/releases/latest/download"
  else
    BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
  fi
  ARCHIVE_URL="${BASE_URL}/${ARCHIVE_NAME}"
  CHECKSUMS_URL="${BASE_URL}/checksums.txt"
  KEEP_COMPONENTS=0
fi

# ── Download + verify + extract ──────────────────────────────────────────────

WORK_DIR="$(mktemp -d 2>/dev/null || mktemp -d -t omnipus-install)"
trap 'rm -rf "$WORK_DIR"' EXIT INT TERM

# fetch <url> <dest>: file:// URLs aren't supported by curl in all
# environments — strip and cp.
fetch() {
  case "$1" in
    file://*)
      cp "$(printf '%s' "$1" | sed 's|^file://||')" "$2" \
        || err "failed to copy $1"
      ;;
    *)
      download "$1" "$2" || err "failed to download $1"
      ;;
  esac
}

# verify_checksum <name> <path>: refuse anything checksums.txt does not
# vouch for.
verify_checksum() {
  EXPECTED="$(awk -v name="$1" '$2 == name || $2 == "*" name {print $1}' "$CHECKSUMS_PATH")"
  if [ -z "$EXPECTED" ]; then
    err "no checksum entry for $1 in checksums.txt"
  fi
  ACTUAL="$(sha256_of "$2")"
  if [ -z "$ACTUAL" ]; then
    err "no SHA256 tool available (need sha256sum or shasum); refusing to install unverified files. Set OMNIPUS_INSTALL_URL to override."
  fi
  if [ "$EXPECTED" != "$ACTUAL" ]; then
    err "checksum mismatch for $1 (expected $EXPECTED, got $ACTUAL) — refusing to install"
  fi
  info "checksum OK: $1"
}

info "downloading ${ARCHIVE_URL}"
ARCHIVE_PATH="${WORK_DIR}/${ARCHIVE_NAME}"
fetch "$ARCHIVE_URL" "$ARCHIVE_PATH"

if [ -n "$CHECKSUMS_URL" ]; then
  info "verifying checksum"
  CHECKSUMS_PATH="${WORK_DIR}/checksums.txt"
  fetch "$CHECKSUMS_URL" "$CHECKSUMS_PATH"
  verify_checksum "$ARCHIVE_NAME" "$ARCHIVE_PATH"
fi

# ── Office preview components: download + verify all before installing ──────
# Every wanted component is downloaded and checked before anything is
# installed, so a bad component leaves the machine as it was.
fetch_component() { # <name> <label>
  info "downloading ${BASE_URL}/$1 ($2)"
  fetch "${BASE_URL}/$1" "${WORK_DIR}/$1"
  verify_checksum "$1" "${WORK_DIR}/$1"
  STAGED="${WORK_DIR}/component-$1"
  mkdir -p "$STAGED"
  tar -xzf "${WORK_DIR}/$1" -C "$STAGED" || err "cannot unpack $1"
  [ -f "$STAGED/manifest.json" ] || err "$1 is not an Omnipus component (no manifest.json) — refusing to install it"
}
if [ "$WITH_OFFICE" -eq 1 ]; then
  fetch_component "$OFFICE_NAME" "LibreOffice for Office previews"
fi
if [ "$WITH_RENDERER" -eq 1 ]; then
  fetch_component "$RENDERER_NAME" "PDF page renderer; skip with --without-pdf-renderer"
fi
if [ "$WITH_DOCUMENTS" -eq 1 ]; then
  fetch_component "$DOCUMENTS_NAME" "Python and libraries for the office skills"
fi

info "extracting archive"
tar -xzf "$ARCHIVE_PATH" -C "$WORK_DIR"

# ── Verify bundled Chrome integrity (ADR-052 M2) ──────────────────────────────
# A chromium/ directory is present in every Phase 1+ archive that has a
# CfT-published chrome build for its OS+arch (built by the goreleaser
# pre-build hook). When present, refuse to install on hash mismatch — a
# corrupted or substituted Chrome is the exact failure mode SHA-256 pinning
# exists to catch. Bare-binary archives (linux/arm64 today, since CfT
# publishes no linux-arm64 build) skip this check cleanly.
#
# Layout the runtime's findPackageChrome consults:
#   chromium/<fullChromeBinaryRelPath()>
# which on linux resolves to chromium/chrome-linux64/chrome (and would be
# chromium/chrome-linux-arm64/chrome if CfT published one — see cft-bundle.sh
# for the per-arch mapping). We accept either layout defensively.
CHROMIUM_DIR="${WORK_DIR}/chromium"
# darwin .app inner-binary relative path (matches fullChromeBinaryRelPath()
# in pkg/tools/browser/installer.go). Spaces are literal — quote every use.
DARWIN_APP_REL="Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
if [ -d "$CHROMIUM_DIR" ]; then
  # Resolve the chrome binary: linux CfT layouts first, then darwin .app
  # layouts (Phase 3), then a glob fallback for future/alternate layouts.
  if [ -x "$CHROMIUM_DIR/chrome-linux64/chrome" ]; then
    CHROME_BIN="$CHROMIUM_DIR/chrome-linux64/chrome"
  elif [ -x "$CHROMIUM_DIR/chrome-linux-arm64/chrome" ]; then
    CHROME_BIN="$CHROMIUM_DIR/chrome-linux-arm64/chrome"
  elif [ -x "$CHROMIUM_DIR/chrome-mac-arm64/$DARWIN_APP_REL" ]; then
    CHROME_BIN="$CHROMIUM_DIR/chrome-mac-arm64/$DARWIN_APP_REL"
  elif [ -x "$CHROMIUM_DIR/chrome-mac-x64/$DARWIN_APP_REL" ]; then
    CHROME_BIN="$CHROMIUM_DIR/chrome-mac-x64/$DARWIN_APP_REL"
  else
    CHROME_BIN="$(find "$CHROMIUM_DIR" -type f \
      \( -name chrome -o -name 'Google Chrome for Testing' -o -name chrome.exe \) \
      -print 2>/dev/null | head -n 1)"
  fi
  # Validate the chrome binary was found before locating its manifest.
  if [ -z "$CHROME_BIN" ] || [ ! -f "$CHROME_BIN" ]; then
    err "bundled chrome binary missing — refusing to install (corrupted archive)"
  fi
  # chrome.sha256 lives at <extract-subdir>/chrome.sha256 (PERF2-001 /
  # SEC-ADR052-003). On linux the binary is <subdir>/chrome so the manifest
  # is alongside it (dirname gives <subdir>). On darwin the binary is
  # inside a .app bundle and the manifest is BESIDE the .app (outside the
  # signed bundle) at <subdir>/chrome.sha256 — the .app's parent dir.
  # Probe order: alongside-binary (linux) → beside-.app (darwin) →
  # chromium/ root (older flat packages).
  SHA_FILE="$(dirname "$CHROME_BIN")/chrome.sha256"
  if [ ! -f "$SHA_FILE" ]; then
    # darwin .app layout: binary is at <subdir>/<app>.app/Contents/MacOS/<bin>.
    # Walk up to the .app then one more level to <subdir>, where cft-bundle.sh
    # writes chrome.sha256 beside the .app.
    case "$CHROME_BIN" in
      *"Google Chrome for Testing.app/Contents/MacOS/"*)
        MACOS_DIR="$(dirname "$CHROME_BIN")"            # .../MacOS
        APP_DIR="$(dirname "$(dirname "$MACOS_DIR")")"  # .../<app>.app
        SHA_FILE="$(dirname "$APP_DIR")/chrome.sha256"  # <subdir>/chrome.sha256
        ;;
    esac
  fi
  if [ ! -f "$SHA_FILE" ]; then
    SHA_FILE="${CHROMIUM_DIR}/chrome.sha256"
  fi
  if [ ! -f "$SHA_FILE" ]; then
    err "bundled chrome present but chrome.sha256 missing — refusing to install (corrupted archive)"
  fi
  ACTUAL="$(sha256_of "$CHROME_BIN")"
  if [ -z "$ACTUAL" ]; then
    err "no SHA256 tool available (need sha256sum or shasum); refusing to install unverified chrome. Set OMNIPUS_INSTALL_URL to override."
  fi
  EXPECTED="$(awk '
    # SHA-256 parser (ADR-052 SEC-ADR052-004). POSIX-clean awk: no IGNORECASE,
    # no \xHH escapes, no gawk extensions, no `continue` outside loops (use
    # `next` which is valid in any pattern-action context). Tolerates:
    #   - CRLF line endings (CR stripped)
    #   - "sha256: <hex>" / "SHA-256: <hex>" prefix (CORR2-010: some
    #     toolchains emit the uppercase + hyphen form; the parser must
    #     accept both)
    #   - "# comment" lines
    #   - Whitespace-only lines
    #   - sha256sum text mode ("<hex>  filename") AND binary mode ("<hex> *filename")
    # Rejects (no field matches):
    #   - Uppercase hex (sha256sum + shasum both default lowercase; uppercase
    #     indicates a toolchain mismatch and is surfaced as a parse failure
    #     — consistent with the runtime Go readers)
    #   - Wrong-length digests (no "match by chance")
    {
      line = $0
      # Strip CR (CRLF tolerance).
      sub(/\r$/, "", line)
      # Strip leading whitespace.
      sub(/^[[:space:]]+/, "", line)
      if (line == "") next
      # Skip comment lines.
      if (substr(line, 1, 1) == "#") next
      # Strip optional "sha256:" / "SHA-256:" prefix. POSIX awk has no
      # IGNORECASE and no character-class negation in regex, so we
      # expand the prefix explicitly. The two stripped forms are kept
      # adjacent so a reader can verify both are exercised.
      sub(/^sha256:/, "", line)
      sub(/^SHA-256:/, "", line)
      sub(/^[[:space:]]+/, "", line)
      # Push the stripped line back into $0 so NF and $i see the
      # post-prefix text (sub() on a local variable does NOT update
      # $0/NF in POSIX awk — see CORR2-010 fix-up).
      $0 = line
      nf = split($0, parts, /[[:space:]]+/)
      # Walk fields; emit the first 64-char lowercase-hex one.
      for (i = 1; i <= nf; i++) {
        if (length(parts[i]) == 64 && parts[i] ~ /^[0-9a-f]{64}$/) { print parts[i]; exit }
      }
    }
  ' "$SHA_FILE")"
  if [ -z "$EXPECTED" ]; then
    # Per SEC-ADR052-004: uppercase hex or non-hex chars are toolchain
    # mismatches and must fail closed. The above regex only accepts
    # lowercase hex, so an uppercase or non-hex chrome.sha256 lands here.
    err "could not parse SHA256 from $SHA_FILE (non-lowercase hex or unexpected format — toolchain mismatch)"
  fi
  if [ "$EXPECTED" != "$ACTUAL" ]; then
    err "bundled chrome SHA256 mismatch (expected $EXPECTED, got $ACTUAL) — refusing to install"
  fi
  info "bundled chrome SHA256 OK"
fi

# ── Install ──────────────────────────────────────────────────────────────────

mkdir -p "$INSTALL_DIR" || err "cannot create $INSTALL_DIR (try a writable OMNIPUS_INSTALL_DIR, e.g. \$HOME/.local/bin)"
TARGET="${INSTALL_DIR}/omnipus"
# Atomic-ish install: move into place after chmod.
mv "${WORK_DIR}/omnipus" "${TARGET}.new" \
  || err "cannot write to $INSTALL_DIR (you may need sudo, or set OMNIPUS_INSTALL_DIR=\$HOME/.local/bin)"
chmod +x "${TARGET}.new"
mv -f "${TARGET}.new" "$TARGET"

# ── Lay down chromium/ next to the binary (ADR-052 D2) ───────────────────────
# Compute the runtime's package-Chrome root. Linux uses the FHS layout
# <INSTALL_DIR>/../share/omnipus/chromium (packageChromeRootCandidates slot
# #2); macOS (Phase 3 / C3 option ii) places chromium as a sibling at
# <INSTALL_DIR>/../chromium (slot #1) — the .app bundle ships its own
# dylibs so no host-libs install is needed on Darwin.
if [ -d "$CHROMIUM_DIR" ]; then
  PARENT_DIR="$(dirname "$INSTALL_DIR")"
  if [ "$OS" = "Darwin" ]; then
    TARGET_CHROMIUM="${PARENT_DIR}/chromium"
  else
    SHARE_DIR="${PARENT_DIR}/share/omnipus"
    TARGET_CHROMIUM="${SHARE_DIR}/chromium"
    mkdir -p "$SHARE_DIR" || err "cannot create $SHARE_DIR (you may need sudo)"
  fi
  rm -rf "$TARGET_CHROMIUM"
  mv "$CHROMIUM_DIR" "$TARGET_CHROMIUM" \
    || err "cannot move chromium/ to $TARGET_CHROMIUM"
  # Best-effort +x on the chrome binary — it's typically already executable
  # from the tarball, but some filesystems strip the bit during transfer.
  chmod +x "$TARGET_CHROMIUM/chrome-linux64/chrome" 2>/dev/null || true
  chmod +x "$TARGET_CHROMIUM/chrome-linux-arm64/chrome" 2>/dev/null || true
  # darwin .app inner binary (spaces in path require quoting).
  chmod +x "$TARGET_CHROMIUM/chrome-mac-arm64/$DARWIN_APP_REL" 2>/dev/null || true
  chmod +x "$TARGET_CHROMIUM/chrome-mac-x64/$DARWIN_APP_REL" 2>/dev/null || true
  info "bundled chrome installed at $TARGET_CHROMIUM"
fi

# ── Office preview components (office-preview spec §10) and documents (P8) ───
# Linux: <install dir>/../share/omnipus/<slot>; macOS: <install dir>/../<slot>
# — the binary's packaged slots (pkg/preview/component::PackagedCandidates).
# A re-run follows the choice: an opted-out component is removed.
if [ "$OS" = "Darwin" ]; then
  COMPONENT_ROOT="$(dirname "$INSTALL_DIR")"
else
  COMPONENT_ROOT="$(dirname "$INSTALL_DIR")/share/omnipus"
fi
place_component() { # <want 1|0> <release file> <slot> <label>
  target="${COMPONENT_ROOT}/$3"
  if [ "$1" -eq 1 ]; then
    mkdir -p "$COMPONENT_ROOT" || err "cannot create $COMPONENT_ROOT (you may need sudo)"
    rm -rf "${target}.new"
    mv "${WORK_DIR}/component-$2" "${target}.new" \
      || err "cannot write $4 to ${target} (you may need sudo)"
    rm -rf "$target" || err "cannot replace the previous $4 at ${target} (you may need sudo)"
    mv "${target}.new" "$target" || err "cannot move $4 into ${target}"
    info "$4 installed at $target"
  elif [ "$KEEP_COMPONENTS" -eq 0 ] && [ -e "$target" ]; then
    rm -rf "$target" || err "cannot remove the previously installed $4 at $target (you may need sudo)"
    info "removed the previously installed $4 at $target"
  fi
}
place_component "$WITH_OFFICE" "$OFFICE_NAME" office "LibreOffice (Office previews)"
place_component "$WITH_RENDERER" "$RENDERER_NAME" pdfium "PDF page renderer"
place_component "$WITH_DOCUMENTS" "$DOCUMENTS_NAME" documents "document runtime (office skills)"

# ── Linux host shared libraries (ADR-052 C2) ─────────────────────────────────
# The bundled full Chrome dynamically links against a documented set of
# host libraries. They are present on a stock desktop; on a minimal server
# (Debian slim, RHEL minimal, Alpine-without-gcompat) they are absent and
# Chrome exits "error while loading shared libraries". install.sh installs
# them via the host package manager when missing — a one-time install step,
# no daemon, no rebuild. linux/arm64 ships without a bundled chrome (CfT
# has no linux-arm64 build), so the post-install managed download is what
# matters there — runtime will need the same host libs.
SHARE_CHROMIUM="${INSTALL_DIR}/../share/omnipus/chromium"
if [ "$OS" = "Linux" ] && { [ -d "$CHROMIUM_DIR" ] || [ -d "$SHARE_CHROMIUM" ]; }; then
  install_host_libs_apt() {
    HOST_LIBS="libnss3 libnspr4 libatk1.0-0 libatk-bridge2.0-0 libcups2 libdrm2 libgbm1 libxkbcommon0 libxcomposite1 libxdamage1 libxrandr2 libxshmfence1 libasound2 libasound2t64 libpango-1.0-0 libcairo2"
    set --
    for lib in $HOST_LIBS; do
      # libasound2 (Ubuntu ≤ 22.04) and libasound2t64 (Ubuntu ≥ 24.04) are
      # mutually exclusive on a given host — only one is available. Probe
      # for EITHER being installed before deciding the pair needs to be
      # staged for install. The apt-get install line below lists both so
      # apt picks whichever is present.
      case "$lib" in
        libasound2t64)
          if dpkg -s libasound2 >/dev/null 2>&1 || dpkg -s libasound2t64 >/dev/null 2>&1; then
            continue
          fi
          # Neither installed — stage BOTH names so apt can pick whichever
          # the running distro provides.
          set -- "$@" libasound2 libasound2t64
          ;;
        libasound2)
          # Pair partner handled in the libasound2t64 branch above; skip
          # the standalone probe to avoid duplicating the install list.
          ;;
        *)
          if dpkg -s "$lib" >/dev/null 2>&1; then
            continue
          fi
          set -- "$@" "$lib"
          ;;
      esac
    done
    if [ "$#" -gt 0 ]; then
      info "installing Chrome host libraries: $*"
      if [ "$(id -u)" -ne 0 ]; then
        sudo apt-get update >/dev/null 2>&1 || true
        sudo apt-get install -y "$@" \
          || err "failed to install host libraries (try: sudo apt-get install $*)"
      else
        apt-get update >/dev/null 2>&1 || true
        apt-get install -y "$@" \
          || err "failed to install host libraries (try: apt-get install $*)"
      fi
    fi
  }
  install_host_libs_dnf() {
    # dnf package names differ slightly (no version suffix on libdrm2/libgbm1;
    # no .0 suffix on libnss3 etc.). Map the apt set to the corresponding dnf
    # names.
    HOST_LIBS_DNF="nss nspr atk at-spi2-atk cups-libs libdrm mesa-libgbm libxkbcommon libXcomposite libXdamage libXrandr libxshmfence alsa-lib pango cairo"
    set --
    for lib in $HOST_LIBS_DNF; do
      if ! rpm -q "$lib" >/dev/null 2>&1; then
        set -- "$@" "$lib"
      fi
    done
    if [ "$#" -gt 0 ]; then
      info "installing Chrome host libraries: $*"
      if [ "$(id -u)" -ne 0 ]; then
        sudo dnf install -y "$@" \
          || err "failed to install host libraries (try: sudo dnf install $*)"
      else
        dnf install -y "$@" \
          || err "failed to install host libraries (try: dnf install $*)"
      fi
    fi
  }
  if command -v apt-get >/dev/null 2>&1; then
    install_host_libs_apt
  elif command -v dnf >/dev/null 2>&1; then
    install_host_libs_dnf
  else
    info "(note: neither apt-get nor dnf detected — Chrome's host shared libraries must be installed manually)"
  fi
fi

# ── The System Library list: Chrome's host libraries and fonts ────────────
# The system packages Chrome-for-Testing needs to start, plus fonts (the
# deb/rpm packages depend on the same list; LibreOffice is not on it,
# founder 5 Dec 2026). The block below is a verbatim copy of
# scripts/office-pack/libreoffice-host-libs.env — this script is fetched
# on its own, so it cannot read that file; CI's
# scripts/check-office-host-libs-sync.sh fails when the two differ. Entries
# with "|" are package-name alternatives across distribution releases (e.g.
# Ubuntu 24.04's t64 names): the first one apt knows is installed.
# BEGIN libreoffice-host-libs
OFFICE_DEB_LIBS="libasound2t64|libasound2 libatk1.0-0t64|libatk1.0-0 libatk-bridge2.0-0t64|libatk-bridge2.0-0 libatspi2.0-0t64|libatspi2.0-0 libcairo2 libcups2t64|libcups2 libdbus-1-3 libexpat1 libgbm1 libglib2.0-0t64|libglib2.0-0 libnspr4 libnss3 libpango-1.0-0 libudev1 libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2"
OFFICE_DEB_RECOMMENDS="fonts-liberation"
OFFICE_RPM_LIBS="alsa-lib atk at-spi2-atk at-spi2-core cairo cups-libs dbus-libs expat mesa-libgbm glib2 nspr nss pango systemd-libs libX11 libxcb libXcomposite libXdamage libXext libXfixes libxkbcommon libXrandr"
OFFICE_RPM_RECOMMENDS="liberation-fonts"
# END libreoffice-host-libs
if [ "$OS" = "Linux" ] && [ "$WITH_OFFICE" -eq 1 ]; then
  run_root() {
    if [ "$(id -u)" -ne 0 ]; then sudo "$@"; else "$@"; fi
  }
  if command -v apt-get >/dev/null 2>&1; then
    # Entries none of whose alternatives is installed yet.
    MISSING=""
    for entry in $OFFICE_DEB_LIBS $OFFICE_DEB_RECOMMENDS; do
      have=0
      for alt in $(printf '%s' "$entry" | tr '|' ' '); do
        if dpkg -s "$alt" >/dev/null 2>&1; then have=1; break; fi
      done
      [ "$have" -eq 1 ] || MISSING="$MISSING $entry"
    done
    if [ -n "$MISSING" ]; then
      # Package lists first: apt-cache cannot name an alternative without them.
      run_root apt-get update >/dev/null 2>&1 \
        || info "(note: apt-get update failed — trying the existing package lists)"
      set --
      for entry in $MISSING; do
        pick=""
        for alt in $(printf '%s' "$entry" | tr '|' ' '); do
          if apt-cache show "$alt" >/dev/null 2>&1; then pick="$alt"; break; fi
        done
        [ -n "$pick" ] || err "none of $entry is available from apt — Chrome needs it for Office pictures and the live browser"
        set -- "$@" "$pick"
      done
      info "installing system libraries: $*"
      run_root apt-get install -y --no-install-recommends "$@" \
        || err "failed to install system libraries (try: sudo apt-get install $*)"
    fi
  elif command -v dnf >/dev/null 2>&1; then
    set --
    for lib in $OFFICE_RPM_LIBS $OFFICE_RPM_RECOMMENDS; do
      rpm -q "$lib" >/dev/null 2>&1 || set -- "$@" "$lib"
    done
    if [ "$#" -gt 0 ]; then
      info "installing system libraries: $*"
      run_root dnf install -y "$@" \
        || err "failed to install system libraries (try: sudo dnf install $*)"
    fi
  else
    info "(note: neither apt-get nor dnf detected — the system libraries Chrome needs must be installed manually)"
  fi
fi

info "installed to $TARGET"
if ! printf '%s\n' "$PATH" | tr ':' '\n' | grep -Fxq "$INSTALL_DIR"; then
  info "warning: $INSTALL_DIR is not on your PATH — run with full path or add it"
fi

# Quick sanity check.
if "$TARGET" version >/dev/null 2>&1; then
  info "verifying installed binary:"
  "$TARGET" version | head -1
else
  info "(note: '$TARGET version' did not exit 0 — binary may still work; check 'omnipus --help')"
fi

info "next: run 'omnipus start' and open http://localhost:5000/"
