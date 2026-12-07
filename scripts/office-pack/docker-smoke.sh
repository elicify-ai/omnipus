#!/usr/bin/env bash
# Office preview smoke test of one built Docker image (spec T-33, U-L3):
#   - the packaged component folders are at /usr/local/share/omnipus/{office,pdfium}
#     (the resolver's <exe>/../share/omnipus/<slot> for /usr/local/bin/omnipus);
#   - the image's renderer answers a real info and render request;
#   - the image's own Chrome (amd64) starts and takes a picture (Office previews
#     are rendered by this Chrome, not by LibreOffice).
#
# usage: docker-smoke.sh <image>   (a snapshot tag ending in -amd64 or -arm64)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
image="${1:?image}"
case "$image" in
  *-amd64) platform=linux/amd64 ;;
  *-arm64) platform=linux/arm64 ;;
  *) echo "docker-smoke: cannot tell the platform of $image" >&2; exit 2 ;;
esac
share=/usr/local/share/omnipus

work="$(mktemp -d)"
cid=""
cleanup() {
  [ -z "$cid" ] || docker rm -f "$cid" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

# A copy of the image's component folders, for the manifest checks.
cid="$(docker create --platform "$platform" "$image")"
docker cp "$cid:$share/pdfium" "$work/pdfium"
docker cp "$cid:$share/office/manifest.json" "$work/office-manifest.json"
docker rm -f "$cid" >/dev/null
cid=""
python3 - "$work/office-manifest.json" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
assert m["component"] == "office" and m["trust"] == "packaged", m
print("docker-smoke: office manifest packaged, version %s, executable %s" % (m["version"], m["executable"]))
PY

python3 "$here/renderer-smoke.py" \
  --exec "docker run -i --rm --platform $platform --entrypoint $share/pdfium/omnipus-pdfium $image" \
  "$work/pdfium"

mkdir -p "$work/doc"
chmod 0777 "$work/doc"
# The image's own Chrome (linux/amd64 only; the arm64 image has none, as planned)
# starts with the image's libraries and takes a picture. The product renders
# Office pages with this Chrome (pkg/preview/office_chrome.go), not LibreOffice.
if [ "$platform" = linux/amd64 ]; then
  docker run --rm --platform "$platform" -v "$work/doc:/work" --entrypoint /usr/local/chromium/chrome-linux64/chrome "$image" \
    --headless --no-sandbox --disable-gpu --screenshot=/work/page.png --window-size=400,300 "data:text/html,<h1>omnipus smoke</h1>"
  head -c 4 "$work/doc/page.png" | grep -q 'PNG' \
    || { echo "docker-smoke: $image: Chrome took no picture" >&2; exit 1; }
  echo "docker-smoke: OK $image: renderer answered, Chrome took a picture ($(wc -c < "$work/doc/page.png" | tr -d ' ') bytes of PNG)"
else
  echo "docker-smoke: OK $image: renderer answered; no Chrome in the arm64 image, as planned"
fi
