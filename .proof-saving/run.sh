#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
commit=${1:-}
if [[ -z "$commit" ]]; then
  printf 'usage: bash .proof-saving/run.sh <commit> [suite|cells...]\n' >&2
  exit 2
fi
shift
suite=${1:-smoke}

if [[ ! "$commit" =~ ^[0-9a-f]{7,40}$ ]]; then
  printf 'bad commit %q\n' "$commit" >&2
  exit 2
fi

cells=()
if [[ "$suite" == *:* ]]; then
  cells=("$@")
else
  shift || true
  case "$suite" in
    smoke)
      cells=("0:1:1:3:1" "0:4:1:25:1")
      ;;
    key)
      cells=("1:4:1:40:0")
      ;;
    newchats)
      cells=("0:1:1:20:0" "0:4:1:20:0" "0:10:1:20:0")
      ;;
    onemb)
      cells=("1:1:1:20:0" "1:10:1:20:0")
      ;;
    tenmb1)
      cells=("10:1:1:20:0")
      ;;
    tenmb4)
      cells=("10:4:1:5:0")
      ;;
    tenmb10)
      cells=("10:10:1:2:0")
      ;;
    *)
      printf 'unknown suite %q\n' "$suite" >&2
      exit 2
      ;;
  esac
fi

run_start=$(date -u +%FT%TZ)
weight_parent=${RUNNER_TEMP:-/tmp}
if [[ "$weight_parent" == "$PWD" || "$weight_parent" == "$PWD"/* ]]; then
  weight_parent=/tmp
fi
mkdir -p "$weight_parent"
base=$(mktemp -d "$weight_parent/omnipus-count-XXXXXXXX")
printf 'COUNT START utc=%s suite=%s requested_commit=%s\n' "$run_start" "$suite" "$commit"
printf 'WORK=%s\n' "$base"
printf 'pwd=%s host=%s\n' "$PWD" "$(hostname)"
uname -a
if command -v nproc >/dev/null 2>&1; then printf 'nproc='; nproc; fi
if command -v free >/dev/null 2>&1; then free -m | sed -n '1,3p'; fi
df -h "$base" /tmp 2>/dev/null || df -h "$base"
if [[ -d /cache ]]; then df -h /cache || true; fi

if [[ ${#commit} -lt 40 ]]; then
  full=$(curl -fsSL "https://api.github.com/repos/elicify-ai/omnipus/commits/$commit" | python3 -I -c 'import json,sys; print(json.load(sys.stdin)["sha"])')
else
  full=$commit
fi
printf 'COMMIT requested=%s resolved=%s\n' "$commit" "$full"
printf 'go='; go version

mkdir -p "$base/kit"
cp -a "$script_dir/." "$base/kit/"
printf 'KIT SHA256\n'
for f in "$base/kit"/*; do sha256sum "$f"; done

archive="$base/source.tar.gz"
url="https://codeload.github.com/elicify-ai/omnipus/tar.gz/$full"
printf 'DOWNLOAD %s\n' "$url"
curl -fsSL --retry 5 --retry-delay 2 -o "$archive" "$url"
sha256sum "$archive"
mkdir -p "$base/extracted"
tar -xzf "$archive" -C "$base/extracted"
src="$base/extracted/omnipus-$full"
if [[ ! -d "$src" ]]; then
  src=$(python3 -I - "$base/extracted" <<'PY'
import sys
from pathlib import Path
root=Path(sys.argv[1])
ds=[p for p in root.iterdir() if p.is_dir()]
assert len(ds)==1, ds
print(ds[0])
PY
)
fi
printf 'SOURCE=%s\n' "$src"
printf 'SOURCE_TOP=%s\n' "$(basename "$src")"
git_commit_from_archive=${full}
printf 'SOURCE_COMMIT=%s\n' "$git_commit_from_archive"

mkdir -p "$base/overlay"
set +e
python3 -I "$base/kit/overlay.py" "$src" "$base/overlay" "$base/kit" > "$base/overlay.log" 2>&1
overlay_rc=$?
set -e
show() { python3 -I -c 'import sys; sys.stdout.write(open(sys.argv[1], errors="replace").read())' "$1"; }
show "$base/overlay.log"
if [[ $overlay_rc -ne 0 ]]; then
  printf 'OVERLAY FAILED exit=%s\n' "$overlay_rc"
  exit "$overlay_rc"
fi
probes="$base/overlay/probes.json"
if [[ ! -f "$probes" ]]; then
  printf 'OVERLAY missing probes.json\n'
  exit 2
fi

export CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 GOMAXPROCS=2
printf 'BUILD start utc=%s\n' "$(date -u +%FT%TZ)"
set +e
(cd "$src" && go test -c -vet=off -overlay "$base/overlay/overlay.json" -tags goolm,stdjson -p 1 -o "$base/count.test" ./pkg/gateway) > "$base/build.log" 2>&1
build_rc=$?
set -e
printf 'exit=%s\n' "$build_rc" >> "$base/build.log"
if [[ $build_rc -ne 0 ]]; then
  show "$base/build.log"
  printf 'BUILD FAILED exit=%s\n' "$build_rc"
  exit "$build_rc"
fi
binary_sha=$(sha256sum "$base/count.test" | python3 -I -c 'import sys; print(sys.stdin.read().split()[0])')
printf 'BUILD ok utc=%s binary_sha256=%s\n' "$(date -u +%FT%TZ)" "$binary_sha"

ok=0
failed=0
idx=0
for spec in "${cells[@]}"; do
  IFS=: read -r smib sagents scalls srepeats sdiag <<< "$spec"
  smib=${smib:-0}; sagents=${sagents:-1}; scalls=${scalls:-1}; srepeats=${srepeats:-20}; sdiag=${sdiag:-0}
  job="$base/cell-${idx}-m${smib}-a${sagents}-n${scalls}-r${srepeats}"
  mkdir -p "$job"
  export COUNT_SIZES="$smib" COUNT_AGENTS="$sagents" COUNT_CALLS="$scalls" COUNT_REPEATS="$srepeats"
  export COUNT_DIAG="$sdiag" COUNT_PROBES="$probes" COUNT_COMMIT="$full"
  printf 'CELL start utc=%s spec=%s\n' "$(date -u +%FT%TZ)" "$spec"
  set +e
  bash "$base/kit/measure.sh" "$base/count.test" "$job" > "$job/run.log" 2>&1
  rc=$?
  set -e
  if [[ $rc -eq 0 ]]; then
    set +e
    python3 -I "$base/kit/summarize.py" --line-only --commit "$full" --expected "$srepeats" \
      --sizes "$smib" --calls "$scalls" --agents "$sagents" --probes "$probes" \
      --log "$job/run.log" "$job/events.jsonl" > "$job/summary.txt" 2>&1
    sum_rc=$?
    set -e
    if [[ $sum_rc -eq 0 ]]; then
      show "$job/summary.txt"
      ok=$((ok+1))
    else
      printf 'COUNT CELL commit=%s mib=%s calls_per_reply=%s agents=%s repeats=%s status=SUMMARIZE_FAIL exit=%s\n' "$full" "$smib" "$scalls" "$sagents" "$srepeats" "$sum_rc"
      show "$job/summary.txt"
      printf 'RED LOG %s\n' "$job/run.log"
      show "$job/run.log"
      failed=$((failed+1))
    fi
  else
    printf 'COUNT CELL commit=%s mib=%s calls_per_reply=%s agents=%s repeats=%s status=FAIL exit=%s\n' "$full" "$smib" "$scalls" "$sagents" "$srepeats" "$rc"
    printf 'RED LOG %s\n' "$job/run.log"
    show "$job/run.log"
    failed=$((failed+1))
  fi
  idx=$((idx+1))
done
printf 'COUNT JOB DONE utc=%s commit=%s suite=%s cells_ok=%d cells_failed=%d work=%s\n' "$(date -u +%FT%TZ)" "$full" "$suite" "$ok" "$failed" "$base"
if [[ $failed -gt 0 ]]; then exit 1; fi
