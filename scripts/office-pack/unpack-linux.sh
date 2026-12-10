#!/usr/bin/env bash
# Unpacks the Linux component release files into the folders .goreleaser.yaml
# reads for the deb/rpm packages and the Docker image:
#
#   <components>/linux_amd64/pdfium/
#   <components>/linux_arm64/pdfium/
#
# usage: unpack-linux.sh <components dir>
#   <components dir>/release/ must hold the files office-components.yml built.
# The packages and images are built from the very files users download.
set -euo pipefail

components="${1:?components dir}"
release="$components/release"
[ -d "$release" ] || { echo "office-pack: $release missing" >&2; exit 1; }

for goarch in amd64 arm64; do
  dest="$components/linux_$goarch"
  rm -rf "$dest"
  file="$release/pdfium_linux_${goarch}.tar.gz"
  [ -f "$file" ] || { echo "office-pack: $(basename "$file") missing from $release" >&2; exit 1; }
  mkdir -p "$dest/pdfium"
  tar -xzf "$file" -C "$dest/pdfium"
  for f in pdfium/manifest.json pdfium/omnipus-pdfium; do
    [ -f "$dest/$f" ] || { echo "office-pack: linux_$goarch/$f missing after unpacking" >&2; exit 1; }
  done
  echo "office-pack: linux_$goarch: $(find "$dest/pdfium" -type f | wc -l | tr -d ' ') renderer files"
done
