#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
[[ ${RUNNER_ENVIRONMENT:-} == github-hosted && -n ${RUNNER_TEMP:-} ]] || exit 78
(cd "$script_dir" && sha256sum --strict -c inputs.sha256)
commit=c982d971e744510fe154cae03cdd21a68bf5128c
suite=release-only-reconciled
cells=("0:1:1:3:1" "0:4:1:25:1" "1:4:1:40:0")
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

release_base=c982d971e744510fe154cae03cdd21a68bf5128c
release_tree=a9d8fd7e86e9e1fa74ec9f44ce9fb6e3234e2bef
[[ "$commit" == "$release_base" ]] || exit 78
full=$commit
download_ref=$release_base
expected_tree=$release_tree
use_mac_patch=0
export CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 GOMAXPROCS=4
printf 'COMMIT requested=%s resolved=%s download_ref=%s mac_patch=%s expected_tree=%s\n' "$commit" "$full" "$download_ref" "$use_mac_patch" "$expected_tree"
printf 'go='; go version

mkdir -p "$base/kit"
cp -a "$script_dir/." "$base/kit/"
printf 'KIT SHA256\n'
for f in "$base/kit"/*; do if [[ -f "$f" ]]; then sha256sum "$f"; fi; done

archive="$base/source.tar.gz"
url="https://codeload.github.com/elicify-ai/omnipus/tar.gz/$download_ref"
printf 'DOWNLOAD %s\n' "$url"
curl -fsSL --retry 5 --retry-delay 2 -o "$archive" "$url"
sha256sum "$archive"
mkdir -p "$base/extracted"
tar -xzf "$archive" -C "$base/extracted"
src="$base/extracted/omnipus-$download_ref"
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
printf 'SOURCE_COMMIT=%s\n' "$download_ref"

show() { python3 -I -c 'import sys; sys.stdout.write(open(sys.argv[1], errors="replace").read())' "$1"; }

actual_tree=$(python3 -I "$base/kit/treehash.py" "$src")
if [[ "$actual_tree" == "$expected_tree" ]]; then
  tree_match=yes
else
  tree_match=no
fi
printf 'TREE_HASH commit=%s actual=%s expected=%s match=%s\n' "$full" "$actual_tree" "$expected_tree" "$tree_match"
if [[ "$tree_match" != yes ]]; then
  printf 'TREE HASH MISMATCH\n'
  exit 4
fi

mkdir -p "$base/overlay"
set +e
python3 -I "$base/kit/overlay.py" "$src" "$base/overlay" "$base/kit" > "$base/overlay.log" 2>&1
overlay_rc=$?
set -e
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

export CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 GOMAXPROCS=4
python3 -I -c 'import json,sys; sys.exit(1 if json.load(open(sys.argv[1]))["missing"] else 0)' "$probes"
# Build the measurement test binary with all compiler errors shown.
set +e
(cd "$src" && go test -c -vet=off -gcflags='all=-e' -overlay "$base/overlay/overlay.json" -tags goolm,stdjson -p 1 -o "$base/count.test" ./pkg/gateway) > "$base/test-build.log" 2>&1
test_build_rc=$?
set -e
if [[ $test_build_rc -ne 0 ]]; then show "$base/test-build.log"; exit "$test_build_rc"; fi
if [[ ! -x "$base/count.test" ]]; then
  printf 'BUILD FAILED missing test binary %s\n' "$base/count.test"
  exit 1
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
  if [[ -s "$job/events.jsonl" ]]; then
    set +e
    python3 -I -B "$base/kit/failed_events_diag.py" "$job/events.jsonl" > "$job/failed-diag.txt" 2>&1
    diag_rc=$?
    set -e
    printf 'DIAGNOSTIC exit=%s\n' "$diag_rc"
    show "$job/failed-diag.txt"
  else
    printf 'DIAGNOSTIC missing event records\n'
    diag_rc=1
  fi
  python3 -I - "$job/run.log" <<'PYLOG' || rc=1
import re,sys
from pathlib import Path
text = re.sub(r'\x1b\[[0-9;]*m','',Path(sys.argv[1]).read_text(errors='replace'))
if re.search(r'(^|\s)ERR(\s|$)|Failed to publish outbound response',text,re.M):
    print('FIXTURE ERROR: runtime error logged')
    sys.exit(1)
PYLOG
  if [[ $rc -ne 0 ]]; then
    printf 'FIXTURE ERROR: test or log check returned nonzero\n'
  fi
  if [[ $diag_rc -ne 0 ]]; then rc=1; fi
  if [[ $rc -eq 0 ]]; then
    set +e
    python3 -I "$base/kit/summarize.py" --line-only --commit "$full" --expected "$srepeats" \
      --sizes "$smib" --calls "$scalls" --agents "$sagents" --probes "$probes" \
      --log "$job/run.log" "$job/events.jsonl" > "$job/summary.txt" 2>&1
    sum_rc=$?
    set -e
    if [[ $sum_rc -eq 0 ]]; then
      python3 -I - "$job/failed-diag.txt" "$job/summary.txt" <<'PYRECONCILE' || sum_rc=1
import re,sys
from pathlib import Path
diag=Path(sys.argv[1]).read_text()
summary=Path(sys.argv[2]).read_text()
a=re.findall(r'failed_all=(\d+) failed_summary=(\d+) group_sum=(\d+) reconcile=yes',diag)
b=re.findall(r'expected_optional_missing=(\d+) unexpected_file_errors=(\d+)',summary)
if len(a)!=1 or len(b)!=1 or not all(int(n)==int(b[0][0]) for n in a[0]) or int(b[0][1])!=0:
    print('COUNT RECONCILE failed: independent diagnostic and summary disagree')
    sys.exit(1)
print('COUNT RECONCILE expected_optional_missing='+b[0][0]+' unexpected_file_errors=0')
PYRECONCILE
    fi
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
  if (( failed )); then printf 'STOP: measurement cell failed\n'; exit 1; fi
  idx=$((idx+1))
done
printf 'COUNT JOB DONE utc=%s commit=%s suite=%s cells_ok=%d cells_failed=%d work=%s\n' "$(date -u +%FT%TZ)" "$full" "$suite" "$ok" "$failed" "$base"
if [[ $failed -gt 0 ]]; then exit 1; fi
