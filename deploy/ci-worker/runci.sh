#!/usr/bin/env bash
# Omnipus CI worker entrypoint for a single gate run.
# Usage: runci.sh <git-ref> <gate>
#   gate ∈ { all | all-no-e2e | go-build | go-vet | lint | go-test | go-race | records-no-sqlite | contracts | spa | gofmt | quick | embed-build | e2e }
#   all-no-e2e = `all` minus go-race/e2e, with setup (npm ci + verify-contracts) done once and
#   the remaining checks fanned out over three parallel groups — see run_all_no_e2e.
# Requires env GIT_REMOTE (authenticated clone URL), set as a Fly secret.
#   The `e2e` gate additionally requires MINIMAX_API_KEY (the PRIMARY model key) and
#   OPENROUTER_API_KEY (the FALLBACK model key), both Fly secrets on ci-omnipus-1
#   (`fly secrets set NAME=<value> --app ci-omnipus-1`). The models themselves are named only
#   in tests/e2e/e2e-model.json, read through the checkout's scripts/e2e-model.sh.
#   Optional for faster sharded e2e: OPENROUTER_API_KEY_B / OPENROUTER_API_KEY_C give the
#   concurrent LLM shards their own fallback rate-limit windows; unset ⇒ they fall back to
#   OPENROUTER_API_KEY. See run_e2e below.
set -uo pipefail
# Trailer when the run is killed by a signal (2026-10-18, lint@d52b70bdc: the
# console session's server side tore the run down mid-write — every process
# died at 13:59:26Z, no guest OOM in dmesg, no flyd event — and the log simply
# stopped, so the dispatcher could not tell "killed" from "still going").
# These traps write an explicit KILLED line (through the RUNLOG tee once it is
# up, otherwise to the console capture) and then exit, preserving death-by-
# signal semantics: HUP=129, INT=130, TERM=143. No RESULT line is written —
# a run killed mid-gate HAS no verdict, and ci-cluster.sh treats a missing
# RESULT as an incomplete run and says so explicitly.
# Limits, stated honestly: a SIGKILL (guest OOM killer) cannot be trapped —
# nothing runs on SIGKILL — and a signal delivered to runci.sh ALONE while a
# foreground gate child runs is acted on only after that child exits. The
# guaranteed net for both is the dispatcher's liveness watchdog
# (ci-cluster.sh::dispatch_tier), which ends the tier with an explicit
# STALLED/DIED verdict when the remote gate process is gone without a RESULT.
trap 'echo "RUNCI: KILLED by signal HUP — no verdict written; gate state at death is unknown"; exit 129' HUP
trap 'echo "RUNCI: KILLED by signal INT — no verdict written; gate state at death is unknown"; exit 130' INT
trap 'echo "RUNCI: KILLED by signal TERM — no verdict written; gate state at death is unknown"; exit 143' TERM

REF="${1:-HEAD}"
GATE="${2:-all}"
# Dispatcher-assigned attempt identity (ci-cluster.sh passes a unique id per
# dispatched invocation). Echoed into the run log so evidence recovered or
# collected later can be bound to THIS invocation, never to an older run of the
# same gate and commit. Empty when run by hand.
ATTEMPT="${3:-}"
REPO_DIR=/cache/omnipus   # on the persistent volume → clone survives stop/start

# --- per-run log on the persistent volume ---------------------------------
# /tmp DOES NOT survive a machine stop — Fly destroys the root overlay a
# stopped machine booted from, and with it every log written under /tmp. On
# 2026-09-16 three gates on three machines failed with real defects (4 data
# races, 10 SPA test failures, 1 e2e shard), the dispatcher then stopped the
# machines, and every stack trace, failing test name and race report was
# destroyed unread; only the summary counts survived, in a terminal scrollback.
# /cache is the mounted volume that survives stop/start (the same convention
# as TMPDIR=/cache/tmp and E2E_DIR=/cache/e2e below), so the WHOLE run is
# tee'd to /cache/logs/<gate>@<ref>-<utc-stamp>.log — named by gate and ref so
# a stopped machine can still be interrogated for its last runs. Retention:
# newest 3 per gate (the minimum a post-mortem needs is the last one; two
# older ones allow an A/B comparison). ci-cluster.sh's collection phase copies
# this file off BEFORE stopping the machine; the `RUNLOG:` line below is what
# it parses to find the exact path on the machine.
# RUNCI_AS_CI=1 marks the re-exec'd non-root child (see "Run the test gates as a
# non-root user" below): the root parent already tee'd the run, took the lock and
# synced the checkout, and its stdout/stderr and lock descriptor are inherited.
if [ -z "${RUNCI_AS_CI:-}" ]; then
RUNLOG_DIR=/cache/logs
mkdir -p "$RUNLOG_DIR" || { echo "cannot create $RUNLOG_DIR — no persistent run log possible"; exit 2; }
safe_ref="$(printf '%s' "$REF" | tr -c 'A-Za-z0-9._-' '-')"
# The name carries the attempt id and this process id and the file is created
# with noclobber, never appended to: two invocations in the same UTC second can
# no longer share one file, so a log can never hold an earlier run's verdict
# next to a later run's identity (ci-cluster.sh also rejects any log holding
# more than one ATTEMPT identity).
safe_attempt="$(printf '%s' "${ATTEMPT:-manual}" | tr -c 'A-Za-z0-9._-' '-')"
RUNLOG="$RUNLOG_DIR/${GATE}@${safe_ref}-$(date -u +%Y%m%dT%H%M%SZ)-${safe_attempt}-$$.log"
# Prune BEFORE the tee opens the new file: keep the newest 2 existing logs for
# THIS gate (today's file becomes the 3rd). `@` separates gate from ref — gate
# names contain `-` (go-test), so a `-` there would make `go-*` also match
# go-test's logs. xargs -r is GNU-only; this script runs on the Linux worker.
( cd "$RUNLOG_DIR" && ls -t "${GATE}@"*.log 2>/dev/null | tail -n +3 | xargs -r rm -f -- ) || true
( set -C; : > "$RUNLOG" ) || { echo "cannot create a new run log $RUNLOG (already exists?)"; exit 2; }
exec > >(tee "$RUNLOG") 2>&1
echo "RUNLOG: $RUNLOG"
echo "ATTEMPT: ${ATTEMPT:-none}"
fi

# --- whole-run mutex ------------------------------------------------------
# This worker is SHARED: every operator/session drives the same machine, and a
# run's state is keyed by shard NAME, not by run. Two overlapping runs therefore
# corrupt each other in at least three ways, all observed on 2026-07-26 when a
# `<ref> e2e` run overlapped a `sendfile-fix all` run:
#   1. $REPO_DIR — both hard-reset the SAME checkout to different SHAs, so the
#      loser builds/tests the other run's code. The `HEAD:` line above proves
#      only what was checked out at START, not that it survived the run.
#   2. /tmp/omnipus-ci — the gateway BINARY both e2e gates build to. Rebuilt
#      underneath a run already launching shards from it.
#   3. /tmp/omnipus-e2e-<shard> — each shard `rm -rf`s its OMNIPUS_HOME and
#      seeds a FRESH master key. Doing that under a live gateway from the other
#      run yields exactly `credentials: decryption failed — wrong master key?`
#      → provider injection rejected → `POST /auth/login` 500 → the shard fails
#      at onboarding and reads as a code regression. It is not one.
# Serialising whole runs fixes all three at once, and is far safer than
# per-run path scoping (tests/e2e/setup.ts hardcodes /tmp/omnipus-ci).
# FD 9 is held for the lifetime of this process; the lock releases on exit.
_LOCKFILE=/tmp/runci.lock
if [ -z "${RUNCI_AS_CI:-}" ]; then
exec 9>"$_LOCKFILE" || { echo "cannot open $_LOCKFILE"; exit 2; }
if ! flock -n 9; then
  echo "another runci.sh is already running on this worker (lock: $_LOCKFILE):"
  pgrep -af 'bash /cache/runci.sh' | grep -v "^$$ " || true
  echo "waiting for it to finish (this run will start automatically)…"
  # Bounded wait: better to queue than to silently corrupt both runs. If the
  # holder is wedged, the timeout surfaces it instead of blocking forever.
  if ! flock -w 5400 9; then
    echo "timed out after 90m waiting for the worker lock — is a run wedged?" >&2
    exit 2
  fi
fi
echo "worker lock acquired (pid $$)"
fi
TAGS="goolm,stdjson"
# WU-23 Landlock kernel-receipt tests are EXCLUDED on this worker, explicitly.
#
# The receipt suite (pkg/sandbox/wu23_landlock_linux_test.go,
# wu23_agenthome_creation_linux_test.go, wu23_r1_runtime_inventory_linux_test.go
# and pkg/tools/wu23_god_spawns_linux_test.go) needs a REAL Landlock kernel:
# its shared helper wu23KernelCommand fatals
#   "BLOCKED: real Landlock unavailable — D8 requires a non-skip Linux receipt"
# the moment NewLinuxBackend() fails, and Fly's Firecracker VMs run a kernel
# without a usable Landlock (worker log 2026-10-18: "Landlock not available.
# Using application-level enforcement. backend=fallback
# kernel_version=6.12.105-fly"). Amendment D8 (L1-AMENDMENTS-20261013.md
# §2.2 D8) rules "the Fly cluster is not accepted as kernel evidence", so on
# this worker those tests could never go green — an always-red gate is an
# instrument that proves nothing and hides every OTHER real failure.
#
# This script is the FLY WORKER's gate runner and runs nowhere else (GitHub's
# pr.yml never invokes it), so the exclusion below is Fly-only by
# construction. GitHub's Linux runners DO provide Landlock and still run and
# pass every receipt test there — GitHub CI stays the receipt authority, and
# this is a deliberate, DOCUMENTED divergence of what the two surfaces
# measure (see deploy/ci-worker/CLAUDE.md trap 9).
#
# Never a silent skip:
#   * run_gotest/run_gorace print the NOT RUN ON FLY line below in the gate
#     output, which ci-cluster.sh collects; and
#   * -skip OMITTS the matched tests from the go test output entirely (no
#     `--- SKIP` line is printed — verified on go 1.27; without -v the log
#     shows only the package's `ok` line). So no `--- PASS` line ever exists
#     for them and no verdict in this script can count them as passed (the
#     only pass-counting anywhere is records-no-sqlite's floor, a different
#     gate whose tests do not match this pattern). The NOT RUN ON FLY line is
#     the log's only marker that these tests were left out — keep it.
#
# The pattern is LEFT-anchored on the WU-23 prefix and requires "Landlock"
# somewhere in the name — verified against the full repo test inventory to
# match EXACTLY the eight receipt tests (the six TestWU23_Landlock* tests in
# pkg/sandbox, TestWU23_GodModeNativeSpawns_Landlock in pkg/tools and
# TestWU23R1_RuntimeAllowRootsNeverReopenInventory_Landlock). A right anchor
# would be WRONG here: it would miss the six TestWU23_Landlock* names, which
# do not END in "Landlock". The other 14 Landlock-named tests
# (TestLandlock_*, TestLandlockRightsForABI_*, TestAccessToLandlockRights_*,
# TestSandboxBackend_LandlockFallbackChain, …) do not start with TestWU23,
# do NOT match, and still run here.
# All four `go test` invocations in run_gotest/run_gorace carry the flag —
# the contended run AND the flake filter's isolated re-run: without it there,
# a re-run of any package containing a receipt test would fail on the BLOCKED
# fatal and stamp the package "REAL FAILURE (failed twice)", silently undoing
# the skip.
WU23_LANDLOCK_SKIP='^TestWU23.*Landlock'
# Printed by run_gotest/run_gorace so the exclusion is visible in the gate
# output, never a silent skip.
note_landlock_skip() {
  echo "NOT RUN ON FLY: WU-23 Landlock receipt tests (no Landlock in Fly VMs; GitHub Linux CI is the authority, amendment §2.2 D8)"
}
export PATH=/usr/local/go/bin:/cache/go/bin:$PATH
export HOME="${HOME:-/root}"   # non-login SSH shell has no HOME; gen-contracts.sh uses set -u

# Temp lives on the 40G /cache volume, NOT the 7.8G root overlay that / and
# /tmp share. ADR-052's browser tests download Chromium from chrome-for-testing
# into a t.TempDir() (which honours $TMPDIR), and that filled the overlay to
# 0 bytes — go-test then reported "REAL FAILURE (failed twice)" for
# pkg/tools/browser because the flake filter's isolated re-run hit the same
# full disk, not a real defect. Note `df -h /` shows the small overlay, so
# check `df -h /cache` when diagnosing space here.
export TMPDIR=/cache/tmp
mkdir -p "$TMPDIR"

# E2E SHARD STATE LIVES ON /cache, NOT /tmp.
#
# /tmp shares the 7.8G ROOT OVERLAY; /cache is the 40G volume. Each shard's
# OMNIPUS_HOME is ~400MB and there are 24 shards, so the matrix needs ~10G and
# the root overlay cannot hold it. Measured 2026-09-11: the run filled / to 96%
# and shards began failing with "ENOSPC: no space left on device", which reads
# as a test failure and is not one. TMPDIR above already redirects anything
# honouring it; these paths were hardcoded and bypassed it.
export E2E_DIR=/cache/e2e

log() { printf '\n\033[1;36m=== %s ===\033[0m\n' "$*"; }
rc=0; step() { local name="$1"; shift; log "$name"; "$@"; local e=$?; printf '\033[1m%s -> exit %d\033[0m\n' "$name" "$e"; [ $e -ne 0 ] && rc=1; return 0; }

# --- sync repo ---
# The checkout is owned by the non-root `ci` user after a run (ci_prepare), so root's
# own git must be told that is fine - otherwise the next run's fetch dies with
# "detected dubious ownership". Idempotent.
if [ -z "${RUNCI_AS_CI:-}" ] && ! git config --global --get-all safe.directory 2>/dev/null | grep -qx '\*'; then
  git config --global --add safe.directory '*'
fi
if [ -n "${RUNCI_AS_CI:-}" ]; then
  cd "$REPO_DIR" || exit 2     # the root parent already fetched and checked out
else
if [ ! -d "$REPO_DIR/.git" ]; then
  log "clone"; git clone "${GIT_REMOTE:?GIT_REMOTE not set}" "$REPO_DIR" || exit 2
fi
cd "$REPO_DIR" || exit 2
log "fetch + checkout $REF"
git fetch --all --prune --quiet || exit 2
# Resolve REF to a concrete commit, ALWAYS preferring the freshly-fetched remote
# branch over any stale local branch of the same name. (A bare `git checkout -f
# <branch>` switches to the local branch and `reset --hard <branch>` resets to it,
# which silently tests a stale commit when the local branch isn't fast-forwarded.)
# Fall back to REF-as-given so an explicit SHA or tag still works.
TARGET="$(git rev-parse --verify --quiet "origin/$REF^{commit}" || git rev-parse --verify --quiet "$REF^{commit}")"
[ -z "$TARGET" ] && { echo "cannot resolve ref $REF"; exit 2; }
git checkout -f "$TARGET" || exit 2
git reset --hard "$TARGET" --quiet || true
# `checkout -f` + `reset --hard` leave UNTRACKED files behind, and this checkout
# is persistent: files an older revision's tests wrote into the tree (the gateway
# entities/agents/*.lock) survive for ever, and the package TestMain guard
# ("a test wrote into the package directory") then blames the CURRENT run for
# them. `git clean -fdx` makes every run start from exactly the committed tree.
# Excluded because they are expensive and safe to keep: node_modules (npm ci's
# output; runci still checks it against package-lock.json). The Go/npm/Playwright
# caches live outside the tree (/cache/go-build, /cache/go, /cache/npm).
git clean -fdxq -e node_modules || echo "WARNING: git clean failed - stale untracked files may remain in the checkout"
echo "HEAD: $(git rev-parse --short HEAD) $(git log -1 --format='%s')"
fi

# --- worker hygiene (root, once per run, before any gate) ----------------------------------

# Disk pressure: the Go build cache grows until /cache is full, and a full /cache
# fails gates with "no space left on device", which reads as a code failure and is
# not one (2026-10-11: a go-build died on a 100% full /cache holding a 12.6 GB
# build cache). At or above 85% the cache is cleared (it is only a cache; the next
# build is slower, never wrong) and the run says so.
disk_pressure_check() {
  local pct
  pct="$(df --output=pcent /cache 2>/dev/null | tail -1 | tr -dc '0-9')"
  [ -n "$pct" ] || { echo "disk check: cannot read /cache usage"; return 0; }
  if [ "$pct" -ge 85 ]; then
    echo "DISK PRESSURE: /cache is at ${pct}% (threshold 85%) - clearing the Go build cache and test temp residue"
    GOCACHE=/cache/go-build go clean -cache 2>&1 | tail -3
    rm -rf /cache/tmp/Test* 2>/dev/null
    echo "disk pressure: /cache is now at $(df --output=pcent /cache | tail -1 | tr -dc '0-9')%"
  else
    echo "disk check: /cache at ${pct}% (threshold 85%)"
  fi
}

# The document-runtime probe (pkg/documentruntime.ProbeArgv) runs `python -m ...`;
# the Debian image ships neither, so pkg/agent TestNewAgentInstanceWiresDocumentRuntime...
# got "command exited with code 127" instead of the structured incomplete-dependency
# report it asserts. GitHub's runners have `python`. Installed here (idempotent, root,
# survives for the machine's lifetime) and in the Dockerfile for new images.
ensure_python() {
  if command -v python >/dev/null 2>&1; then return 0; fi
  echo "python not found on the worker - installing python3 + python-is-python3 (the document-runtime probe needs 'python')"
  DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq python3 python-is-python3 >/dev/null 2>&1 \
    || echo "WARNING: could not install python; document-runtime tests will see exit 127 (environment, not code)"
}

# --- Run the test gates as a non-root user --------------------------------------------------
#
# The Fly machine's SSH shell is root, and many tests induce a failure with file
# permissions (a read-only dir, an unreadable file); root bypasses every one of them,
# so they cannot pass: 44 entries of the 2026-10-11 full run were exactly that
# ("BLOCKED: runner bypasses write permissions", "tests must not run as root"). GitHub
# CI runs as a normal user, so this worker measured something GitHub does not. Every
# gate except e2e/all (Xvfb, browsers, ports) is therefore re-exec'd as the `ci`
# user after the root-only work above (lock, log tee, checkout, hygiene): the child
# inherits stdout and the held lock descriptor, skips those steps (RUNCI_AS_CI=1),
# and runs the SAME gate code. Files it creates are owned by ci, so nothing root-owned
# is left behind in the caches or the checkout for the next run to trip over.
CI_USER=ci
ci_prepare() {
  id -u "$CI_USER" >/dev/null 2>&1 || useradd -m -s /bin/bash "$CI_USER" || return 1
  mkdir -p /cache/tmp /cache/go /cache/go-build /cache/npm
  local d
  for d in "$REPO_DIR" /cache/go /cache/go-build /cache/npm /cache/tmp; do
    # Incremental: only entries not already ci's (the first run after the change
    # pays once; later runs touch only what root created in between).
    find "$d" ! -user "$CI_USER" -exec chown -h "$CI_USER:$CI_USER" {} + 2>/dev/null || true
  done
  printf '[safe]\n\tdirectory = *\n' > "/home/$CI_USER/.gitconfig"
  chown "$CI_USER:$CI_USER" "/home/$CI_USER/.gitconfig"
}

if [ -z "${RUNCI_AS_CI:-}" ]; then
  disk_pressure_check
  ensure_python
  case "$GATE" in
    e2e|all) echo "gate $GATE stays root (browsers, Xvfb, shard ports); the Go/node test gates run as '$CI_USER'" ;;
    *)
      if [ "$(id -u)" = 0 ]; then
        ci_prepare || { echo "cannot prepare the non-root test user '$CI_USER'"; exit 2; }
        echo "re-exec as non-root user '$CI_USER' (uid $(id -u "$CI_USER"))"
        exec runuser -u "$CI_USER" -- env RUNCI_AS_CI=1 HOME="/home/$CI_USER" "PATH=$PATH" bash "$0" "$REF" "$GATE" "$ATTEMPT"
      fi
      ;;
  esac
fi

# Go's //go:embed all:spa needs pkg/gateway/spa/ non-empty. For compile/unit gates a stub is enough
# (the real SPA is only needed to produce a servable binary → the embed-build gate).
ensure_spa_stub() {
  if [ ! -e pkg/gateway/spa/index.html ]; then
    mkdir -p pkg/gateway/spa
    printf '<!doctype html><title>ci-stub</title>' > pkg/gateway/spa/index.html
  fi
}
run_spaembed() { npm run build && rm -rf pkg/gateway/spa && cp -r dist/spa pkg/gateway/spa; }

# Checkout cleanup removes ignored build/tools on every gate invocation. Rebuild
# the real native prerequisites in the consuming gate, before any gateway test.
# The helper pins CGO_ENABLED=0/tags for these fixture-only binaries; race test
# consumers keep their own CGO_ENABLED=1 and -race settings unchanged.
prepare_chat_history_fixture_tools() {
  python3 -I deploy/ci-worker/chat-history-ci.py fixtures || return 1
  export OMNIPUS_CHAT_HISTORY_FIXTURE_BINARY="$REPO_DIR/build/tools/chat-history-fixture.test"
  export OMNIPUS_CHAT_HISTORY_SEED_BINARY="$REPO_DIR/build/tools/chat-history-seed"
}

# gofmt's OWN exit code is read before anything counts lines.
#
# The old form was `n=$(gofmt -l . 2>/dev/null | grep -v '^$' | wc -l)`, which
# reports WC's status, not gofmt's — the opening example in
# docs/internal/false-green-patterns.md. A gofmt that died (parse error on a
# malformed file, binary missing, I/O error) printed nothing, `wc` dutifully
# counted 0, and the gate went green having format-checked NOTHING. The
# `2>/dev/null` made it worse by throwing away the one message that would have
# said so.
run_gofmt() {
  local out code n errf="$TMPDIR/gofmt.err"
  out=$(gofmt -l . 2>"$errf"); code=$?
  if [ $code -ne 0 ]; then
    echo "GATE FAILURE: gofmt itself exited $code — NOTHING was format-checked:" >&2
    cat "$errf" >&2
    return 1
  fi
  n=$(printf '%s\n' "$out" | grep -c '[^[:space:]]')
  echo "gofmt unformatted=$n"
  [ "$n" = 0 ] && return 0
  echo "unformatted files:" >&2
  printf '%s\n' "$out" >&2
  return 1
}
run_gobuild()  {
  ensure_spa_stub
  CGO_ENABLED=0 go build -tags "$TAGS" ./... || return 1
  # Lite/mipsle link checks (compile-only, ~seconds with a warm cache). The
  # mipsle targets must strip goolm (its transitive deps don't build on mips
  # softfloat), which is exactly the variant that silently broke when
  # cmd/omnipus/main.go grew a `goolm && stdjson` gate (2026-06-28..07-03,
  # "function main is undeclared") — nothing exercised these tag sets in CI.
  echo "lite/mipsle link checks"
  CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build -tags stdjson,lite -o /dev/null ./cmd/omnipus/ || { echo "GATE FAILURE: mipsle lite build broken"; return 1; }
  CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build -tags stdjson -o /dev/null ./cmd/omnipus/ || { echo "GATE FAILURE: mipsle build broken"; return 1; }
  CGO_ENABLED=0 go build -tags "$TAGS",lite -o /dev/null ./cmd/omnipus/ || { echo "GATE FAILURE: lite build broken"; return 1; }
}
run_govet()    { ensure_spa_stub; CGO_ENABLED=0 go vet -tags "$TAGS" ./...; }
# golangci-lint with CGO_ENABLED=0 (so //go:build !cgo test helpers compile) and the
# canonical build tags. Pinned to the version pr.yml uses. Installed once to the
# persistent /cache/go/bin (already on PATH) so it survives stop/start.
GOLANGCI_VERSION=v2.15.0
run_lint() {
  ensure_spa_stub
  # The size-budget guards discovered by scripts/guards.sh below need the
  # repo's own `typescript` package (scripts/tsfunlen.cjs). A lint-only run
  # never runs the npm-ci step, so make node_modules match this checkout
  # first; the helper skips the install when the lock stamp already matches.
  _e2e_ensure_deps || return 1
  if ! command -v golangci-lint >/dev/null 2>&1; then
    log "install golangci-lint $GOLANGCI_VERSION"
    curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh \
      | sh -s -- -b /cache/go/bin "$GOLANGCI_VERSION" || return 1
  fi
  CGO_ENABLED=0 golangci-lint run --build-tags="$TAGS" || return 1
  # Discovery-based guard suite (ADR-084/085/086 delivery, wave G1,
  # C-19/C-44/C-45/C-92/C-93): scripts/guards.sh discovers every
  # scripts/check-*.sh guard, resolves and runs each one's proof-of-failure
  # companion first, runs every guard regardless of an earlier one's outcome,
  # and fails if any guard or companion failed, if zero guards were
  # discovered, or if a non-exempt guard has no companion. This replaced the
  # ten hand-listed guard invocations that used to live here — pr.yml runs
  # the SAME script in its own job, so omitting it here would let the worker
  # report a green lint while GitHub's is red, exactly as the guards it
  # replaced warned. Adding a guard requires no edit here — see
  # scripts/guards.sh's header for the full mechanism.
  bash scripts/guards.sh || return 1
}
# Full suite with a flake filter: a package that fails the contended full run but passes when
# re-run isolated (-p 1) is a timing flake → not a real failure. Fails both = real.
#
# Contention control (2026-07-17): the worker is performance-8x (8 vCPUs). Plain `-p 4` runs 4
# test binaries EACH defaulting to GOMAXPROCS=8 → ~32 scheduler threads oversubscribing 8 cores
# 4:1, starving wall-clock-deadline timing tests (they complete, just late → a shifting random
# subset hits the flake filter each run). Two failure modes must BOTH be avoided:
#   1. cross-process oversubscription (total threads ≫ cores) → scheduling delays; and
#   2. per-test-binary CPU starvation (too few cores for one heavyweight test) → its own
#      internal deadlines blow (e.g. TestCompactionBoundsMemory, a CPU-bound perf test).
# `-p 2` + GOMAXPROCS=4 satisfies both: 2 × 4 = 8 threads ≈ 8 cores (no oversubscription) AND
# each of the 2 concurrent binaries gets 4 cores. (An earlier `-p 4`+GOMAXPROCS=2 attempt fixed
# only #1 and still flaked long CPU-bound tests by throttling them to 2 cores.) Cost: the run
# phase roughly doubles vs -p4 (build is shared) — fine for a pre-merge gate. The isolated
# re-run below is a single process, so it keeps the default (full) GOMAXPROCS to give a flagged
# package maximum CPU when proving pass-vs-real-failure.
# run_gorace — the data-race gate.
#
# This worker previously had NO race gate at all, so every "ALL GATES GREEN"
# verdict it produced carried zero race signal, and the only place races were
# ever detected was a GitHub Actions run — which requires a PR. That made the
# repo's own standard CI surface structurally incapable of catching the defect
# class it most needed to catch.
#
# The package list is NO LONGER copied from .github/workflows/pr.yml — both
# surfaces now consume scripts/race-packages.sh, the single source of truth,
# on the scripts/e2e-shards.sh precedent. Edit that file, not this one. The
# timeout, CGO_ENABLED=1 and the DATA RACE carve-out are still deliberately
# mirrored from pr.yml's "Run go test -race" step; keep those in step by hand.
#
# pkg/task, pkg/plan, pkg/tools and pkg/providers joined the list on
# 2026-08-10 (both files together, as the rule below demands) after a manual
# scoped run found TWO data races in them on an otherwise fully green commit.
#
# pkg/tools/browser joined the recursive glob on 2026-08-11 (#615). It was
# originally left off `./pkg/tools/...` on the theory that the package
# "launches real Chrome and hits missing dbus headlessly" — that diagnosis
# was WRONG: the package already ran its real-Chrome tests and PASSED in the
# plain (non-race) `go test ./...` gate (run_gotest) on these same runners,
# so dbus availability cannot explain a race-only exclusion. The real cause
# was that its 15 real-Chrome tests (plus two more found ungated entirely
# during the #615 fix — pkg/tools/browser/coordinator_test.go's
# TestCoordinator_OwnershipMarker_RoundTrip and
# coordinator_window_size_test.go's
# TestCoordinator_Register_CreateTargetParams_PinsWindowSize) were only
# gated by `testing.Short()` (or, for those two, not gated at all) instead
# of the package's own `skipIfNoBrowser` convention, and two tight
# wall-clock assertions in coldstart_bound_test.go were exactly the shape
# pkg/task hit above (race instrumentation blowing a <200ms bound). Both are
# fixed: every real-Chrome test now uses skipIfNoBrowser (which also removed
# an undeclared ~100MB Chrome-for-Testing network download from every CI
# gate that reached these tests), and the two wall-clock assertions now use
# a //go:build race / !race split bound (runFirstAttachPromptBound), exactly
# like pkg/task's livenessBound above.
#
# A worker gate that measures something GitHub does not (or vice versa) is
# exactly how a green local verdict stops predicting the real one — which is
# why the package list is now shared rather than duplicated. -race forces cgo,
# which is why CGO_ENABLED=1 here does not weaken the pure-Go guarantee — that
# is proved by the CGO_ENABLED=0 build/test gates, not by this one.
run_gorace() {
  ensure_spa_stub
  prepare_chat_history_fixture_tools || return 1
  note_landlock_skip
  local out
  # CI=true is REQUIRED here, and is the single thing that makes this gate
  # predict GitHub's. GitHub Actions always sets CI, so pkg/tools/browser's
  # skipIfNoBrowser(t) skips every real-Chrome test in GitHub's -race step.
  # This worker is a plain SSH shell with no CI in the environment, so without
  # this line the SAME command runs ~58 real-Chrome e2e tests under -race here
  # and zero of them there.
  #
  # That is not a theoretical divergence — it is what #615's glob widening
  # actually produced on this worker: race instrumentation plus a shared real
  # Chrome made a DIFFERENT handful of browser e2e tests fail on each run
  # (execute/inspect/text-selector), while GitHub's identical step was
  # unaffected. Real-Chrome coverage belongs to the dedicated browser-e2e job
  # (.github/workflows/pr.yml), which runs WITHOUT -race and with Chrome as a
  # declared dependency. This gate's job is the concurrency logic.
  #
  # Contention control, same rationale and same fix as run_gotest above (this
  # worker is performance-8x, 8 vCPUs): plain `go test -race` with no -p/
  # GOMAXPROCS override runs one binary per package at DEFAULT GOMAXPROCS (=
  # NumCPU, 8 here), so N concurrent race binaries oversubscribe 8 cores N:1 —
  # -race's own instrumentation overhead (2-20x CPU) makes that oversubscription
  # bite harder here than in the plain-test case run_gotest already fixed, and
  # starves exactly the wall-clock-deadline tests run_gotest's comment
  # describes (found empirically: TestValidateCLI_BareNameResolvedViaPATH's
  # 15s CLI-handshake probe timeout blown at 16.18s under an untuned, fully
  # concurrent race-packages.sh run — a real, confirmed CI-throttling gap, not
  # an application bug). `-p 2` + GOMAXPROCS=4 mirrors run_gotest's own fix:
  # 2 × 4 = 8 threads ≈ 8 cores (no oversubscription), 4 cores per binary.
  # Deliberately NOT mirrored to pr.yml's "Run go test -race" step: that job
  # runs on ubuntu-latest's smaller default runners, a different oversubscription
  # regime, exactly like run_gotest's own -p2/GOMAXPROCS=4 is worker-only and
  # already not mirrored there either — see this file's redeploy note on
  # keeping detection semantics (timeout, CGO_ENABLED, DATA RACE carve-out) in
  # lockstep with pr.yml, which concurrency-only scheduling knobs are not part
  # of.
  #
  # The package list is read into an ARRAY rather than relying on unquoted
  # command-substitution splitting. The old form carried
  # `# shellcheck disable=SC2046 — intentional word-splitting: …`, i.e. an
  # explanation appended after the rule id ON THE SAME LINE. shellcheck rejects
  # that as malformed (SC1125) and IGNORES THE WHOLE DIRECTIVE — the same trap
  # as a nosec annotation with trailing prose: it reads like a considered
  # suppression and suppresses nothing. pr.yml's race step already switched to
  # mapfile for exactly this reason; this brings the worker back into lockstep.
  local -a race_pkgs
  mapfile -t race_pkgs < <(scripts/race-packages.sh)
  if [ ${#race_pkgs[@]} -eq 0 ]; then
    echo "GATE FAILURE: scripts/race-packages.sh produced no packages." >&2
    echo "Refusing to run: a bare 'go test -race' with no package list would report a pass without" >&2
    echo "testing the intended packages. (Mirrors the same guard in .github/workflows/pr.yml.)" >&2
    return 1
  fi
  out=$(CI=true GOMAXPROCS=4 CGO_ENABLED=1 go test -race -tags "$TAGS" -count=1 -p 2 -timeout 2700s \
    -skip "$WU23_LANDLOCK_SKIP" "${race_pkgs[@]}" 2>&1)
  local code=$?
  echo "$out"
  # Checked BEFORE the exit-code short-circuit, for the same reason pr.yml and
  # run_gotest do it: a race can be reported without flipping go test's exit
  # code. A detected race is NEVER routed through a flake filter or given an
  # isolated second chance — a race that appears under real parallelism and
  # vanishes at -p 1 is the textbook signature of a genuine concurrency bug.
  if [[ $out == *"DATA RACE"* ]]; then
    echo ""
    echo "=== DATA RACE detected — skipping flake filter entirely ==="
    echo "$out" | grep -aE '^FAIL[[:space:]]|DATA RACE' | head -20
    return 1
  fi
  # --- FAIL carve-out, copied from pr.yml's PLAIN test step for parity.
  #
  # The flake filter below exists for ONE signature: CPU/IO contention on a
  # loaded shared runner, which makes a test exceed a wall-clock budget or a
  # package hit its timeout. Contention produces TIMEOUTS and bare `FAIL <pkg>`
  # summaries — it does not produce assertion failures. So an `--- FAIL` line
  # means a test evaluated its own assertion and the assertion was false, and
  # re-running it alone can only ever hide that. Never excused.
  #
  # Same native bash substring match as DATA RACE above, and for the same
  # reason: `echo | grep -q` closes the pipe on the first match, echo dies of
  # SIGPIPE, and under `set -o pipefail` the test silently evaluates FALSE on
  # any multi-MB log — i.e. on every real run.
  if [[ $out == *"--- FAIL"* ]]; then
    echo ""
    echo "=== --- FAIL detected — an assertion failure is never excused by an isolated re-run ==="
    local failed_assert
    failed_assert=$(echo "$out" | grep -aE '^FAIL[[:space:]]' | awk '{print $2}' | grep -a '/' | sort -u)
    if [ -n "$failed_assert" ]; then
      local fp
      for fp in $failed_assert; do
        echo "REAL FAILURE (assertion failure detected — never excused): $fp"
      done
    else
      echo "REAL FAILURE (assertion failure detected — never excused): --- FAIL detected but no package-level FAIL line matched; see full output above"
    fi
    echo "  failing tests:"
    echo "$out" | grep -aoE '^\s*--- FAIL: [A-Za-z0-9_/]+' | awk '{print $3}' | sort -u | sed 's/^/    /'
    return 1
  fi
  # GUARD FAILURE is TestMain's hygiene token. It exits 1 with a package FAIL
  # line and no --- FAIL line, which is the hang shape this filter exists to
  # excuse. Never retry it. The classifier ships in the checkout: a ref that
  # predates it does not print the token, so a missing file keeps the old path.
  if [[ -f scripts/ci-flake-classify.sh ]]; then
    # shellcheck source=scripts/ci-flake-classify.sh
    source scripts/ci-flake-classify.sh || return 1
    if ci_log_has_guard_failure "$out"; then
      echo ""
      echo "=== GUARD FAILURE detected — a test-hygiene guard is never excused by an isolated re-run ==="
      echo "REAL FAILURE (guard failure detected — never excused)"
      return 1
    fi
  fi
  # No race and no assertion failure — now the ordinary short-circuit applies.
  # What reaches the flake filter below is exclusively the hang/contention
  # signature: a bare `FAIL <pkg>` summary with no `--- FAIL` line and no
  # GUARD FAILURE token anywhere.
  [ $code -eq 0 ] && return 0

  # Flake filter — ALSO copied from pr.yml's race step, and required for
  # parity. Without it this gate is STRICTER than GitHub's, so a PR that is
  # green upstream can show red here purely on a timing flake, and a
  # false-RED gate gets ignored, which is worse than no gate.
  #
  # It reached that state once: the first race run on this worker failed on
  # `TempDir RemoveAll cleanup: directory not empty` in pkg/gateway — a test
  # TEARDOWN race (a background goroutine still writing after the test body
  # returned, a window -race widens), not a data race. It passed isolated,
  # and GitHub would have excused it.
  #
  # Note this filter can NEVER excuse a real race: the DATA RACE carve-out
  # above returns before reaching here.
  local failed
  failed=$(echo "$out" | grep -aE '^FAIL[[:space:]]' | awk '{print $2}' | grep -a '/' | sort -u)
  [ -z "$failed" ] && return $code
  echo ""
  echo "=== FLAKE FILTER (-race): re-running failed packages isolated (-p 1): $failed ==="
  local rc=0
  for p in $failed; do
    # The re-run is checked for DATA RACE too, not just its exit code.
    #
    # The carve-out above exists because "a race can be reported without
    # flipping go test's exit code". That is equally true of the isolated
    # re-run — so testing only the exit code here would let a race reported
    # in the SECOND run be stamped "FLAKE (passed isolated)" and excused,
    # which is precisely what the carve-out forbids. pr.yml has the same
    # hole; fix both together or the gates diverge.
    #
    # Timeout is 900s, matching BOTH the contended run above and pr.yml's
    # isolated re-run. It was 600s, which had the asymmetry backwards: the
    # isolated -p 1 re-run is SLOWER than the contended one (no parallelism),
    # yet got less time. With ./pkg/tools/... now in the glob, a slow package
    # that trips the flake filter could time out at 600s and be stamped
    # "REAL FAILURE (failed twice)" — a false RED that reads as a code defect.
    # CI=true for the same reason as the contended run above: the isolated
    # re-run must measure the SAME thing, or a package that only "fails" here
    # because it launched a real Chrome would be re-run without one and
    # stamped a flake — or vice versa.
    # -skip here too (same reason as run_gotest's isolated re-run): the
    # re-run must measure the same thing as the contended run above.
    if CI=true CGO_ENABLED=1 go test -race -tags "$TAGS" -count=1 -timeout 2700s -p 1 -skip "$WU23_LANDLOCK_SKIP" "$p" >"$TMPDIR/rr_race_$(echo "$p" | tr '/' '_').log" 2>&1 \
       && ! grep -aq "DATA RACE" "$TMPDIR/rr_race_$(echo "$p" | tr '/' '_').log"; then
      # Excused — but say WHAT was excused. After the `--- FAIL` carve-out
      # above, reaching this point means the contended run produced a bare
      # `FAIL <pkg>` with NO named test failure (the hang/timeout signature),
      # so the old "contended-run failures" list here would now always be
      # empty. Print the signature that actually occurred instead of an empty
      # list under a heading claiming real bugs.
      echo "FLAKE (passed isolated): $p"
      echo "  contended-run signature (no '--- FAIL' line — hang/timeout under contention, not an assertion):"
      grep -aE "^FAIL[[:space:]]+$p|^panic:|test timed out after" <<<"$out" | head -5 | sed 's/^/    /'
    else
      echo "REAL FAILURE (failed twice): $p"
      # Per-package log: a single shared path was overwritten each iteration,
      # so on a multi-package failure only the last package's output survived
      # for post-mortem.
      grep -aE '^--- FAIL|DATA RACE' "$TMPDIR/rr_race_$(echo "$p" | tr '/' '_').log" | head
      rc=1
    fi
  done
  return $rc
}

run_gotest() {
  ensure_spa_stub
  prepare_chat_history_fixture_tools || return 1
  note_landlock_skip
  # CI=true for the same reason run_gorace sets it: this gate exists to predict
  # GitHub's "Tests" job, and GitHub always sets CI. After #615 converted
  # pkg/tools/browser's real-Chrome tests to the package's own skipIfNoBrowser(t)
  # convention, those tests SKIP in GitHub's Tests job — their coverage moved to
  # the dedicated browser-e2e job, which provisions Chrome as a declared
  # dependency and runs without -race.
  #
  # This worker is a plain SSH shell with no CI set, so without this line it runs
  # ~58 real-Chrome e2e tests that GitHub's Tests job no longer runs at all. This
  # box has no dbus and a slow shared Chrome, so they fail on the environment
  # rather than on the code: the observed failure was
  #   "post-redirect SSRF error must mention redirect/blocked/SSRF/169.254;
  #    got: browser_navigate: page load failed: context deadline exceeded"
  # — a navigation timeout, not a broken SSRF guard. The flake filter correctly
  # refused to excuse it (it failed both runs), which is exactly why the gate
  # must not measure something GitHub does not.
  #
  # -timeout 2700s is REQUIRED: go test's default is 10m PER PACKAGE TEST
  # BINARY, and pkg/agent alone (400+ test files) measured ~19min (1142s) on
  # an UNCONTENDED machine — this gate runs it under -p 2 (two package
  # binaries sharing CPU/disk), which is worse. Without an explicit override
  # the 10m default fires first and panics naming whatever test happened to
  # be in flight at that instant, not the actual slow package — observed on
  # this worker as a false lead that sent an investigation chasing an
  # innocent test with nothing to do with the real timing. 2700s matches
  # run_gorace's 45-minute package budget so a loaded shared worker measures
  # the same finite ceiling as GitHub CI.
  local out; out=$(CI=true GOMAXPROCS=4 CGO_ENABLED=0 go test -tags "$TAGS" -count=1 -timeout 2700s -p 2 -skip "$WU23_LANDLOCK_SKIP" ./... 2>&1)
  local code=$?
  echo "$out"
  # DATA RACE carve-out — checked BEFORE the exit-code short-circuit, because a
  # race can be reported without flipping the overall `go test` exit code (a test
  # that shells out with -race and only reads the child's stdout, for example).
  # A race that vanishes under the isolated `-p 1` re-run is the TEXTBOOK
  # signature of a real concurrency bug, not a flake, so it is never excused.
  # Native bash substring match, NOT `echo | grep -q`: grep -q exits on the first
  # match and closes the pipe, echo dies of SIGPIPE, and under `set -o pipefail`
  # the pipeline status becomes 141 — the test would silently evaluate false on
  # any multi-MB log. (Mirrors the same guard in .github/workflows/pr.yml.)
  #
  # ⚠️ THIS PARTICULAR GREP IS ALL BUT DEAD IN THIS FUNCTION, and that is why
  # the `--- FAIL` carve-out below is the LIVE guard here. The run above is
  # `CGO_ENABLED=0 go test` with NO `-race`, so the detector is not even
  # compiled in: the only way "DATA RACE" can reach $out is the narrow
  # shell-out case the paragraph above describes (a test that itself invokes
  # `go test -race` and echoes the child's stdout). Keep it — it costs nothing
  # and it keeps this function in lockstep with run_gorace and pr.yml — but do
  # not mistake it for this gate's protection against a flake-excused real
  # failure. That is the `--- FAIL` block.
  if [[ $out == *"DATA RACE"* ]]; then
    echo ""
    echo "=== DATA RACE detected — never excused by an isolated re-run ==="
    echo "$out" | grep -aE '^FAIL[[:space:]]|DATA RACE' | head -20
    return 1
  fi
  # --- FAIL carve-out, copied from pr.yml's PLAIN test step for parity.
  #
  # The flake filter below exists for ONE signature: CPU/IO contention on a
  # loaded shared runner, which makes a test exceed a wall-clock budget or a
  # package hit its timeout. Contention produces TIMEOUTS and bare `FAIL <pkg>`
  # summaries — it does not produce assertion failures. So an `--- FAIL` line
  # means a test evaluated its own assertion and the assertion was false, and
  # re-running it alone can only ever hide that. Never excused.
  #
  # Same native bash substring match as DATA RACE above, and for the same
  # reason: `echo | grep -q` closes the pipe on the first match, echo dies of
  # SIGPIPE, and under `set -o pipefail` the test silently evaluates FALSE on
  # any multi-MB log — i.e. on every real run.
  if [[ $out == *"--- FAIL"* ]]; then
    echo ""
    echo "=== --- FAIL detected — an assertion failure is never excused by an isolated re-run ==="
    local failed_assert
    failed_assert=$(echo "$out" | grep -aE '^FAIL[[:space:]]' | awk '{print $2}' | grep -a '/' | sort -u)
    if [ -n "$failed_assert" ]; then
      local fp
      for fp in $failed_assert; do
        echo "REAL FAILURE (assertion failure detected — never excused): $fp"
      done
    else
      echo "REAL FAILURE (assertion failure detected — never excused): --- FAIL detected but no package-level FAIL line matched; see full output above"
    fi
    echo "  failing tests:"
    echo "$out" | grep -aoE '^\s*--- FAIL: [A-Za-z0-9_/]+' | awk '{print $3}' | sort -u | sed 's/^/    /'
    echo "  --- detail ---"
    echo "$out" | grep -aA 12 -E '^\s*--- FAIL' | head -120
    return 1
  fi
  # GUARD FAILURE is TestMain's hygiene token. It exits 1 with a package FAIL
  # line and no --- FAIL line, which is the hang shape this filter exists to
  # excuse. Never retry it. The classifier ships in the checkout: a ref that
  # predates it does not print the token, so a missing file keeps the old path.
  if [[ -f scripts/ci-flake-classify.sh ]]; then
    # shellcheck source=scripts/ci-flake-classify.sh
    source scripts/ci-flake-classify.sh || return 1
    if ci_log_has_guard_failure "$out"; then
      echo ""
      echo "=== GUARD FAILURE detected — a test-hygiene guard is never excused by an isolated re-run ==="
      echo "REAL FAILURE (guard failure detected — never excused)"
      return 1
    fi
  fi
  # No race and no assertion failure — now the ordinary short-circuit applies.
  # What reaches the flake filter below is exclusively the hang/contention
  # signature: a bare `FAIL <pkg>` summary with no `--- FAIL` line and no
  # GUARD FAILURE token anywhere.
  [ $code -eq 0 ] && return 0
  local failed; failed=$(echo "$out" | grep -aE '^FAIL[[:space:]]' | awk '{print $2}' | grep -a '/' | sort -u)
  [ -z "$failed" ] && return $code
  echo ""; echo "=== FLAKE FILTER: re-running failed packages isolated (-p 1): $failed ==="
  local rc=0
  # The old contended-vs-isolated test-name INTERSECTION that used to live here
  # is gone, and deliberately so. It classified a repeat failure as "same test
  # failed BOTH runs" vs "different tests failed each run" by comparing the
  # `--- FAIL:` names of the two runs. After the `--- FAIL` carve-out above,
  # the contended side of that comparison is EMPTY BY CONSTRUCTION — any
  # `--- FAIL` line returns before ever reaching here — so the intersection
  # would always be empty and every repeat failure would have been stamped
  # "different tests failed each run — two independent flakes", which is the
  # precise false label that logic was originally written to eliminate. A
  # comparison whose input is structurally empty does not report a weaker
  # verdict; it reports a WRONG one.
  for p in $failed; do
    # CI=true here too: the isolated re-run must measure the same thing as the
    # contended run, or a package that only failed because it launched a real
    # Chrome would be re-run without one and stamped a flake (or vice versa).
    # -timeout 2700s: same reasoning as the contended run above — an
    # isolated -p 1 re-run of a slow package (e.g. pkg/agent, ~19min
    # uncontended) is just as exposed to go test's 10m-per-binary default,
    # and this IS the exact re-run that would otherwise stamp such a package
    # a REAL FAILURE on a timeout artifact rather than a genuine repeat.
    # -skip here too: the isolated re-run measures the same thing as the
    # contended run, or a receipt test's BLOCKED fatal would stamp a flaky
    # package "REAL FAILURE (failed contended AND isolated)" and silently
    # undo the exclusion.
    if CI=true CGO_ENABLED=0 go test -tags "$TAGS" -count=1 -timeout 2700s -p 1 -skip "$WU23_LANDLOCK_SKIP" "$p" >"$TMPDIR/rr.log" 2>&1; then
      # Excused — but say WHAT was excused. Reaching this point means the
      # contended run produced a bare `FAIL <pkg>` with no named test failure,
      # i.e. the hang/timeout signature, and the package passed alone.
      echo "FLAKE (passed isolated): $p"
      echo "  contended-run signature (no '--- FAIL' line — hang/timeout under contention, not an assertion):"
      echo "$out" | grep -aE "^FAIL[[:space:]]+$p|^panic:|test timed out after" | head -5 | sed 's/^/    /'
    else
      # Failed contended AND failed alone. Whether the isolated run names
      # specific tests or times out again, twice is not a flake.
      echo "REAL FAILURE (failed contended AND isolated): $p"
      local run2; run2=$(grep -aoE '^\s*--- FAIL: [A-Za-z0-9_/]+' "$TMPDIR/rr.log" | awk '{print $3}' | sort -u)
      if [ -n "$run2" ]; then
        echo "  isolated run named these failing tests (the contended run named none — it hung or timed out):"
        echo "$run2" | sed 's/^/    /'
      else
        echo "  isolated run named no tests either — both runs hung or timed out; check the detail below"
      fi
      # Full assertion text, not just the "--- FAIL" header. The header alone
      # discards the indented failure message, which is the only thing that
      # makes a failure diagnosable from CI output.
      echo "  --- isolated-run detail ---"
      grep -aA 12 -E '^\s*--- FAIL|^panic:|test timed out after' "$TMPDIR/rr.log" | head -120
      rc=1
    fi
  done
  return $rc
}

# Review finding F7: pkg/gateway/rest_knowledge_find_propindexless_test.go is
# gated `records_no_sqlite || mipsle || netbsd || (freebsd && arm)` — the
# platform/feature carve-out for a build with no SQLite-backed properties
# index (ADR-081 / MV-9). That tag combination appeared in NEITHER this
# script NOR .github/workflows/pr.yml: run_gotest above (and every other gate
# here) builds/tests with $TAGS ("goolm,stdjson") only, so this build-tag
# branch — and the honesty contract the file exists to pin (a properties-
# index-only request group must refuse HONESTLY, complete:false plus the
# engine's own reason, never a silently bare empty group) — was never
# exercised. Deleting the file's whole attachment carve-out would have left
# every other gate in this script green too.
#
# -run scoped to the file's own two tests (mirrors the exact command in that
# file's own doc comment); -p 1 because both tests flip package-level state
# to simulate the carve-out and must not race a concurrent package binary in
# the same run.
#
# Pass-floor mirrors pr.yml's Landlock step (docs/internal/false-green-
# patterns.md: "ok with zero --- PASS lines" is a build-tag miscompile or a
# silently-skipped suite, not a real pass) — 2 is exact (grep the test file
# for `^func Test` before changing it).
run_records_no_sqlite() {
  # BRANCH-SCOPED GATE. The file this pins — pkg/gateway/rest_knowledge_find_
  # propindexless_test.go — was added on origin/integrate/library-improvements-
  # v0.1.1 and has never been merged to main. This runner is shared by every
  # branch, so on any branch without that feature the gate found 0 of its 2
  # tests and failed forever, reporting "coverage silently lost" about coverage
  # that was never here. That is a false RED, and a false RED trains people to
  # ignore a gate — which would eventually cost the branch that DOES have it.
  #
  # So: skip when the guarded file is absent, and keep the gate at full
  # strength (pass-floor of 2, no softening) when it is present. Deliberately
  # keyed on the FILE, not on a branch name: the day it merges, the gate arms
  # itself with no edit here.
  if [ ! -f pkg/gateway/rest_knowledge_find_propindexless_test.go ]; then
    echo "records-no-sqlite: SKIPPED — pkg/gateway/rest_knowledge_find_propindexless_test.go is not on this branch (the records_no_sqlite carve-out lives on integrate/library-improvements-v0.1.1). The gate arms itself automatically when that file is present."
    return 0
  fi
  ensure_spa_stub
  local out; out=$(CGO_ENABLED=0 go test -v -tags "$TAGS,records_no_sqlite" -count=1 -timeout 300s \
    -run '^TestVaultSearch_Propindexless' -p 1 ./pkg/gateway/ 2>&1)
  local code=$?
  echo "$out"
  local passes; passes=$(echo "$out" | grep -c -- '--- PASS' || true)
  echo "records_no_sqlite propindexless passing tests: $passes"
  if [ "$passes" -lt 2 ]; then
    echo "only $passes of the 2 known records_no_sqlite propindexless tests passed — coverage silently lost (or a test was added/renamed without updating this gate)" >&2
    return 1
  fi
  return $code
}
# CLI removed-verb guard (US-11 AC4 / FR-013).
# Scanned: docker/ .github/ deploy/ scripts/ cmd/omnipus-launcher-tui/
# NOT scanned: docs/ (may discuss history) or the spec file itself.
run_cli_verb_guard() {
  local PATTERN='(omnipus|[A-Za-z0-9_./-]*omnipus|\$[A-Z_]+)[[:space:]]+(agent|auth|status|cron|migrate|model|skills)\b'
  local DIRS="docker .github deploy scripts cmd/omnipus-launcher-tui"
  local FOUND
  FOUND=$(grep -rE "$PATTERN" --include="*.sh" --include="*.yml" --include="*.yaml" \
    --include="Dockerfile*" --include="*.go" \
    $DIRS 2>/dev/null | grep -v "^Binary" || true)
  if [ -n "$FOUND" ]; then
    echo "ERROR: removed CLI verb found in infra. Update callers to use 'omnipus start', 'omnipus credentials', etc." >&2
    echo "" >&2
    echo "$FOUND" >&2
    return 1
  fi
  echo "OK: no removed CLI verbs in infra."
}
# npmLockStamp is written into node_modules after a successful `npm ci` so a
# later gate can tell "node_modules matches THIS checkout" from "node_modules is
# whatever the last run on this SHARED worker left behind". See
# _e2e_ensure_deps.
npmLockStamp="node_modules/.omnipus-ci-lock-stamp"

run_npm() {
  npm ci --no-audit --no-fund || return 1
  # `npm ci` deletes node_modules first, so the stamp can only ever describe
  # the install that just finished.
  md5sum package-lock.json | awk '{print $1}' > "$npmLockStamp"
}
run_typecheck(){ npm run typecheck; }
run_vitest()   { npx vitest run --maxWorkers=4; }  # cap workers: 8 oversubscribe shared vCPUs → perf-test timeouts
run_contracts(){ make verify-contracts; }

# ── End-to-end (Playwright) gate — sharded ────────────────────────────────────
#
# Builds the SPA + gateway binary once, then fans the Playwright suite out across the
# shards defined in tests/e2e/shards.json — the SAME plan .github/workflows/pr.yml uses
# (both go through scripts/e2e-shards.sh), so the two CI surfaces can never drift apart.
# Each shard runs against its OWN isolated gateway: own port, own OMNIPUS_HOME, own
# encrypted credential store, own auth + skip-manifest files. That per-gateway isolation
# is what lets the shards run CONCURRENTLY even though playwright.config.ts pins workers=1
# (which exists to protect a SINGLE gateway's shared config/credentials from concurrent
# writes — a per-gateway constraint, not a global one). This replaces the old single
# sequential run (~3 h with real-LLM latency) with ~one-slowest-shard wall-clock.
#
# Model keys (runner-agnostic — identical on this Fly worker via Fly secrets or on a
# GitHub-hosted / external self-hosted runner via Actions secrets):
#   MINIMAX_API_KEY       (REQUIRED — the primary model key; one key for every shard)
# Per-shard OpenRouter keys — the FALLBACK model key:
#   OPENROUTER_API_KEY    (slot a, REQUIRED)
#   OPENROUTER_API_KEY_B  (slot b, OPTIONAL → falls back to slot a when unset)
#   OPENROUTER_API_KEY_C  (slot c, OPTIONAL → falls back to slot a when unset)
# Pinning each concurrent LLM shard to its own key keeps them off one shared rate-limit
# window (the 429 contention that used to force a single serial run). A worker that sets
# only the one key still runs — every shard just resolves to slot a.
#
# Env knobs:
#   E2E_SPECS      space-separated spec subset → runs the OLD single-gateway path (fast
#                  targeted re-verify; keeps the HTML report). Non-empty ⇒ no sharding.
#   E2E_SHARDED=0  force the single-gateway path for the full matrix (debugging).
#   E2E_MAX_PARALLEL_RENDER  max RENDER-bound shards in flight (default 2 — the
#                  proven-safe number: a 5-wide run failed 17 specs that a
#                  1-wide re-run passed 16/17; render shards compete for the
#                  cores Chromium needs, so this cap is a finding, not caution).
#   E2E_MAX_PARALLEL_LLM     max llm-* shards in flight (default 4 — those are
#                  mostly I/O-bound, parked on OpenRouter HTTP, and do not
#                  compete for the cores Chromium needs).
#   E2E_MAX_PARALLEL         legacy override: caps BOTH of the above at once,
#                  so pre-existing invocations keep their meaning.
#
# Pre-conditions (Fly secrets on the worker): GIT_REMOTE, OPENROUTER_API_KEY.

# Build the SPA, embed it, build the gateway binary to /tmp/omnipus-ci (the path
# tests/e2e/setup.ts hardcodes as DEFAULT_OMNIPUS_BINARY for self-managed-gateway specs),
# and install the matching Chromium. Shared by every shard — run exactly once.
# Make node_modules match THIS checkout before anything builds against it.
#
# The `e2e)` gate runs `run_e2e` ALONE — unlike `all`, it never runs the npm-ci
# step. So a targeted e2e run built against whatever node_modules the previous
# run left behind, and on this SHARED worker (one /cache/omnipus checkout, every
# operator's runs) that is frequently ANOTHER BRANCH's dependency set. A build
# against the wrong dependency tree fails in ways that read as a code defect and
# are not one.
#
# Cheapest correct form: the same `npm ci` that `all` runs, skipped when the
# installed tree already corresponds to this checkout's package-lock.json.
_e2e_ensure_deps() {
  # npm aborts with `uv_os_homedir returned ENOENT` when HOME is empty, which a
  # `fly ssh console -C` session genuinely has. This script sets HOME near the
  # top (`export HOME="${HOME:-/root}"`, which covers empty as well as unset —
  # `:-` not `-`), and nothing between there and here reassigns it, so this
  # check should never fire. It exists because if it ever DOES, npm's own error
  # names neither the variable nor the fix.
  [ -n "${HOME:-}" ] || {
    echo "GATE FAILURE: HOME is empty — npm will abort with 'uv_os_homedir returned ENOENT' before doing anything" >&2
    return 1
  }

  local want
  want=$(md5sum package-lock.json | awk '{print $1}')
  if [ -f "$npmLockStamp" ] && [ "$(cat "$npmLockStamp" 2>/dev/null)" = "$want" ]; then
    log "e2e: node_modules already matches this checkout's package-lock.json ($want) — skipping npm ci"
    return 0
  fi
  if [ -f "$npmLockStamp" ]; then
    log "e2e: node_modules was installed from a DIFFERENT package-lock.json ($(cat "$npmLockStamp")) — reinstalling for $want"
  else
    log "e2e: node_modules missing or unstamped (another run's leftovers?) — installing for package-lock $want"
  fi
  run_npm
}

_e2e_build() {
  _e2e_ensure_deps || return 1

  # SPA + embed sync (the //go:embed in pkg/gateway/embed.go needs pkg/gateway/spa/ non-empty).
  #
  # The build's output is CAPTURED, never discarded. It used to be
  # `npm run build >/dev/null || return 1`, so when the build failed the gate
  # reported a bare non-zero and printed NOTHING about why — measured
  # 2026-09-12: an e2e run died at this step with zero diagnostic, and the
  # cause had to be guessed at. A build step that can fail must be able to say
  # how.
  log "e2e: build SPA + sync to embed"
  local spaBuildLog="$TMPDIR/e2e-spa-build.log"
  if ! npm run build >"$spaBuildLog" 2>&1; then
    echo "GATE FAILURE: 'npm run build' failed during the e2e gate." >&2
    echo "  env: HOME=${HOME:-<empty>} node=$(node --version 2>&1) npm=$(npm --version 2>&1) npm-cache=$(npm config get cache 2>&1)" >&2
    echo "  --- first 40 lines ---" >&2
    head -40 "$spaBuildLog" >&2
    echo "  --- last 20 lines ---" >&2
    tail -20 "$spaBuildLog" >&2
    echo "  full log: $spaBuildLog" >&2
    return 1
  fi
  rm -rf pkg/gateway/spa
  cp -r dist/spa pkg/gateway/spa
  [ -n "$(ls -A pkg/gateway/spa/assets 2>/dev/null)" ] || { echo "SPA sync produced empty assets/" >&2; return 1; }

  # CGO=0 matches the runtime build path. /tmp/omnipus-ci is hardcoded by tests/e2e/setup.ts.
  log "e2e: build gateway binary"
  CGO_ENABLED=0 go build -tags "$TAGS" -o /tmp/omnipus-ci ./cmd/omnipus/ || return 1

  # Once per candidate, before any shard fan-out. The official fixture driver
  # is a session test executable, never a product test endpoint or copied engine.
  prepare_chat_history_fixture_tools || return 1
  export OMNIPUS_CHAT_HISTORY_MEASUREMENT_RECEIPT="$REPO_DIR/build/tools/chat-history-measurements.log"
  python3 -I deploy/ci-worker/chat-history-ci.py measurement --receipt "$OMNIPUS_CHAT_HISTORY_MEASUREMENT_RECEIPT" || return 1

  # Force the chromium revision the installed @playwright/test expects (the caret range in
  # package.json may resolve past the image-baked revision). Cached after the first run;
  # shared by all shards via the image-level $PLAYWRIGHT_BROWSERS_PATH.
  #
  # Use the REPO-LOCAL playwright, never bare `npx` — the image bakes a pinned GLOBAL
  # playwright at /usr/bin/playwright (Dockerfile: npm install -g @playwright/test@1.49.0).
  # `npx playwright` can resolve that global binary, which installs the revision IT wants
  # and exits 0, leaving the revision the test runner actually needs absent. That is not
  # hypothetical: on 2026-07-26 the image held chromium 1148 (global 1.49.0) + 1228 while
  # the local runner wanted 1223, and the whole e2e gate reported 48 phantom "failures"
  # across 5 shards — every one of them `browserType.launch: Executable doesn't exist`,
  # each "failing" in 4-6ms because no browser ever started. Infra noise indistinguishable
  # from a real regression at a glance.
  log "e2e: install matching browsers (chromium, firefox, webkit)"
  local pw=./node_modules/.bin/playwright
  [ -x "$pw" ] || { echo "e2e: $pw missing or not executable — npm ci must run first" >&2; return 1; }
  # chromium_headless_shell is a SEPARATE download from chromium; the suite launches it
  # directly, so installing only `chromium` leaves the headless path broken.
  # ADR-067: the preview-isolation specs run on three engines, so all three must be
  # present here or they fail with the same `Executable doesn't exist` signature this
  # block already documents — 48 phantom failures in 4-6ms, indistinguishable from a
  # real regression. Installing more than the suite needs is cheap; installing less is
  # the failure mode above.
  "$pw" install chromium chromium-headless-shell firefox webkit || return 1

  # A zero exit above is NOT proof the right browser landed — installing the WRONG
  # revision also exits 0. Verify the exact revision this runner resolves is on disk,
  # and fail loudly (naming the path) rather than handing the shards a broken browser.
  node -e '
    const fs = require("fs"), path = require("path");
    const root = process.env.PLAYWRIGHT_BROWSERS_PATH || "";
    const want = require("./node_modules/playwright-core/browsers.json").browsers
      .filter(b => ["chromium", "chromium-headless-shell", "firefox", "webkit"].includes(b.name));
    let bad = 0;
    for (const b of want) {
      const dir = path.join(root, `${b.name.replace(/-/g, "_")}-${b.revision}`);
      if (!fs.existsSync(dir)) { console.error(`MISSING ${b.name} rev ${b.revision} at ${dir}`); bad++; }
      else console.log(`ok ${b.name} rev ${b.revision}`);
    }
    process.exit(bad ? 1 : 0);
  ' || { echo "e2e: required browser revision absent after install — see MISSING above" >&2; return 1; }
}

# Copy the PREVIOUS run's FAILED-shard evidence out of $E2E_DIR before this run
# wipes it.
#
# The wipe exists to kill the stale-log trap (two-day-old logs were twice read
# as the current run's failures), and it must stay. But it also destroyed the
# only copy of a failed shard's Playwright trace, screenshot, video and
# error-context, plus its gateway log — so by the time anyone investigated a
# failure, the next run had already deleted the evidence. One root cause was
# recoverable only because a single value happened to be echoed into the run
# log; that is luck, not a diagnostic process.
#
# What survives is deliberately narrow and clearly labelled: FAILED shards only,
# from the PREVIOUS run only, under $E2E_DIR.last-failed, deleted and rewritten
# at the start of every run so it cannot grow. The current run's own $E2E_DIR
# still starts completely empty, so "no log" still means "this shard did not
# run" and never "it ran two days ago".
#
# Copies the shard's logs and Playwright artifacts, plus the gateway's own
# logs/ subtree — NOT the whole ~400MB OMNIPUS_HOME.
_e2e_preserve_last_failed() {
  local dest="$E2E_DIR.last-failed"
  rm -rf "$dest"
  [ -d "$E2E_DIR" ] || return 0

  local marker name src kept=0
  for marker in "$E2E_DIR"/e2e-shard-*.FAILED; do
    [ -e "$marker" ] || continue
    name=$(basename "$marker"); name=${name#e2e-shard-}; name=${name%.FAILED}
    mkdir -p "$dest/$name"
    for src in "e2e-shard-$name.log" "e2e-$name-results" "omnipus-e2e-$name.gw.log"; do
      [ -e "$E2E_DIR/$src" ] && cp -a "$E2E_DIR/$src" "$dest/$name/"
    done
    [ -d "$E2E_DIR/omnipus-e2e-$name/logs" ] && cp -a "$E2E_DIR/omnipus-e2e-$name/logs" "$dest/$name/gateway-logs"
    kept=$((kept + 1))
  done

  if [ "$kept" -gt 0 ]; then
    log "e2e: PRESERVED evidence from $kept FAILED shard(s) of the PREVIOUS run"
    echo "  location: $dest  (size: $(du -sh "$dest" 2>/dev/null | awk '{print $1}'))"
    echo "  contents per shard: shard console log, Playwright results (trace/screenshot/video/error-context), gateway stdout+stderr, gateway logs/"
    echo "  NOTE: this is the PREVIOUS run. The current run's own logs under $E2E_DIR start empty."
    ls -1 "$dest" | sed 's/^/    /'
  else
    log "e2e: no FAILED shards from the previous run to preserve (nothing kept in $dest)"
  fi
  return 0
}

# Reap any still-running shard gateways by EXACT pid from their pidfiles. Never
# pkill-by-pattern — a pattern can match this very shell (see deploy/ci-worker/CLAUDE.md).
_e2e_reap_pidfiles() {
  local f pid
  for f in "$E2E_DIR"/e2e-shard-*.gwpid; do
    [ -e "$f" ] || continue
    pid="$(cat "$f" 2>/dev/null || true)"
    [ -n "$pid" ] && kill "$pid" 2>/dev/null || true
    rm -f "$f"
  done
}

# Boot one isolated gateway and run one shard's specs against it.
#   $1 name  $2 port  $3 key  $4 space-separated specs ("" = full matrix)
#   $5 extra `playwright test` args ("" keeps config defaults; sharded runs pass
#      --output + --reporter=list so concurrent shards stay off shared report paths)
# Cleans up its own gateway on any return path via a RETURN trap, and drops a pidfile so
# a hard-killed run can still be reaped by _e2e_reap_pidfiles.
_e2e_run_shard() {
  local name="$1" port="$2" key="$3" specs="$4" pwargs="$5"
  local home="$E2E_DIR/omnipus-e2e-$name"
  local logf="$E2E_DIR/omnipus-e2e-$name.gw.log"
  local pidfile="$E2E_DIR/e2e-shard-$name.gwpid"
  local authfile="$E2E_DIR/e2e-$name-auth.json"
  local GATEWAY_PID=

  # Inlined (not a nested fn) so it can see the local GATEWAY_PID under `set -u`.
  #
  # SELF-DISARMING (`trap - RETURN` as the handler's last act), and every local read
  # defensively defaulted. A `trap … RETURN` is GLOBAL shell state, not function-local:
  # installing it here leaves it installed after _e2e_run_shard returns, so it fires
  # AGAIN for whichever function returns next. On the sharded path each _e2e_run_shard
  # runs in a background subshell, so the trap dies with the subshell and the bug is
  # invisible. On the SINGLE-GATEWAY path (E2E_SPECS=… or E2E_SHARDED=0) the call is
  # in-process, so the trap survived into run_e2e and fired on ITS return — by which
  # point GATEWAY_PID/pidfile were out of scope, and `set -u` turned that into
  # "GATEWAY_PID: unbound variable", exit 1, AFTER the results had already printed.
  # That manufactured a false RED on the exact path used for targeted re-verification.
  trap 'if [ -n "${GATEWAY_PID:-}" ]; then kill "$GATEWAY_PID" 2>/dev/null; wait "$GATEWAY_PID" 2>/dev/null; fi; [ -n "${pidfile:-}" ] && rm -f "$pidfile"; trap - RETURN' RETURN

  rm -rf "$home"; mkdir -p "$home"

  # Canonical e2e config with THIS shard's port. Each shard has its own credentials.json
  # under $home, so the shared api_key_ref names resolve to this shard's key values
  # (seeded next; the fallback row's name gets this shard's OpenRouter slot key). See
  # pr.yml "Seed gateway config" for the rationale behind dev_mode_bypass / audit_log.
  #
  # The models are centralized in tests/e2e/e2e-model.json (the guard
  # scripts/check-no-hardcoded-e2e-model.sh fails any hardcoded model or provider id in
  # live config), read once per run by _e2e_resolve_models, fail-closed.
  #
  # C1 fix (ADR-067 FR-034): providers[] rows are keyed by the EXACT (provider, model)
  # pair — `provider` is the catalog id, `model` is the bare
  # catalog model id exactly as stored in tests/e2e/e2e-model.json. The old
  # "<protocol>/<model>" prefix-splitting migration
  # was deleted deliberately (it silently mis-routed vendors), so a row with an empty
  # `provider` now fails ModelConfig.Validate ("provider is required") instead of being
  # guessed. agents.defaults.default_model is the (provider, model) pair — the retired
  # model_name alias is gone (ADR-068 CRIT-001).
  #
  # The models were read ONCE for the run by _e2e_resolve_models (run_e2e): the primary
  # and fallback pairs of tests/e2e/e2e-model.json, the job-start route, and whether the
  # checkout still carries the legacy {"model": ...} file. Each shard seeds from them.
  local onboard_id onboard_model onboard_key
  if [ "$E2E_LEGACY" = 1 ]; then
    # A ref cut before the MiniMax switch: one openrouter row, exactly the old seed.
    cat > "$home/config.json" <<EOF
{
  "version": 1,
  "gateway": { "port": $port, "dev_mode_bypass": true },
  "sandbox": { "audit_log": true, "tool_policies": { "spawn": "allow" } },
  "agents": { "defaults": { "default_model": { "provider": "openrouter", "model": "${E2E_P_MODEL}" }, "auto_recap_enabled": true } },
  "providers": [
    {
      "provider": "openrouter",
      "model": "${E2E_P_MODEL}",
      "api_base": "https://openrouter.ai/api/v1",
      "api_key_ref": "OPENROUTER_API_KEY"
    }
  ]
}
EOF
    OMNIPUS_HOME="$home" /tmp/omnipus-ci credentials set OPENROUTER_API_KEY "$key" >/dev/null || return 1
    onboard_id=openrouter onboard_model="$E2E_P_MODEL" onboard_key="$key"
  else
    # The two-row CI seed (primary + fallback rows, default_model = the primary, or the
    # fallback after a failed job-start check) from the shared template.
    bash scripts/e2e-model.sh seed-config "$port" --route "$E2E_ROUTE" > "$home/config.json" \
      || { echo "[$name] scripts/e2e-model.sh seed-config failed" >&2; return 1; }
    # Credentials: the primary row's api_key_ref gets the primary secret of the same name
    # (MINIMAX_API_KEY); the fallback row's gets this shard's OpenRouter slot key.
    local primary_key="${!E2E_P_KEYREF:-}"
    if [ -n "$primary_key" ]; then
      OMNIPUS_HOME="$home" /tmp/omnipus-ci credentials set "$E2E_P_KEYREF" "$primary_key" >/dev/null || return 1
    elif [ "$E2E_ROUTE" != fallback ]; then
      echo "[$name] the primary key $E2E_P_KEYREF is not set" >&2
      return 1
    fi
    OMNIPUS_HOME="$home" /tmp/omnipus-ci credentials set "$E2E_F_KEYREF" "$key" >/dev/null || return 1
    if [ "$E2E_ROUTE" = fallback ]; then
      onboard_id="$E2E_F_PROVIDER" onboard_model="$E2E_F_MODEL" onboard_key="$key"
    else
      onboard_id="$E2E_P_PROVIDER" onboard_model="$E2E_P_MODEL" onboard_key="$primary_key"
    fi
  fi

  # ADR-082 D1 deleted the ADR-045 orphan-foreground-turn watchdog in full —
  # the old OMNIPUS_GATEWAY_ORPHANED_TURN_GRACE_SECONDS=20 override no longer
  # exists (a turn now runs to completion regardless of UI connectivity).
  OMNIPUS_HOME="$home" \
    /tmp/omnipus-ci start --allow-empty > "$logf" 2>&1 &
  GATEWAY_PID=$!
  echo "$GATEWAY_PID" > "$pidfile"
  sleep 0.5
  if ! kill -0 "$GATEWAY_PID" 2>/dev/null; then
    echo "[$name] gateway died immediately. Panic log:" >&2
    cat "$home/logs/gateway_panic.log" 2>/dev/null || true
    cat "$logf" >&2
    return 1
  fi

  local ready=
  for i in $(seq 1 60); do
    if curl -sf "http://localhost:$port/health" >/dev/null 2>&1; then ready=1; echo "[$name] gateway ready after ${i}s"; break; fi
    if ! kill -0 "$GATEWAY_PID" 2>/dev/null; then echo "[$name] gateway died during startup. Log:" >&2; cat "$logf" >&2; return 1; fi
    sleep 1
  done
  [ -n "$ready" ] || { echo "[$name] gateway not ready within 60s" >&2; cat "$logf" >&2; return 1; }

  # Onboarding must pass the REAL key — the handler appends a second provider entry the
  # agent's model lookup then picks; a placeholder would 401 every LLM call.
  jq -n --arg id "$onboard_id" --arg key "$onboard_key" --arg model "$onboard_model" \
    '{provider:{auth_method:"api_key",id:$id,api_key:$key,model:$model},admin:{username:"admin",password:"admin123"}}' \
    | curl -sf -X POST "http://localhost:$port/api/v1/onboarding/complete" \
        -H 'Content-Type: application/json' -d @- >"$home/onboard.json" \
    || { echo "[$name] onboarding failed" >&2; cat "$logf" >&2; return 1; }

  # The product falls back per agent only (issue #1340): every agent gets the fallback
  # pair in its fallback_models. Not on a legacy ref (no fallback) and not when the job
  # already runs on the fallback.
  if [ "$E2E_LEGACY" != 1 ] && [ "$E2E_ROUTE" != fallback ]; then
    # The bearer is the gateway's CLI token, written to $home/cli.token at start: no
    # sign-in answer carries a token (issue #2229). GET/PUT /api/v1/agents accept it.
    # A missing or empty file stops the shard: no silent fallback.
    if [ ! -s "$home/cli.token" ]; then
      echo "[$name] $home/cli.token is missing or empty: the gateway writes its CLI token there at start, so the agent fallbacks cannot be seeded" >&2
      return 1
    fi
    local cli_tok
    cli_tok="$(tr -d '\r\n' < "$home/cli.token")"
    bash scripts/e2e-model.sh seed-agent-fallbacks "http://localhost:$port" "$cli_tok" \
      || { echo "[$name] seeding the agent fallbacks failed" >&2; cat "$logf" >&2; return 1; }
  fi

  log "e2e[$name]: run specs${specs:+ ($specs)}"
  local primary_secret="${MINIMAX_API_KEY:-}"
  # Per-shard OMNIPUS_AUTH_FILE + OMNIPUS_SKIP_MANIFEST_PATH keep global-setup's session
  # cookie (tests/e2e/global-setup.ts) and global-teardown's manifest (global-teardown.ts)
  # off the shared default paths. The manifest is placed INSIDE the shard's own results dir
  # so the derived soft-skips.json accumulator (skip-tracking.ts softSkipsPath, which lives
  # next to the manifest) is per-shard too — otherwise concurrent shards, sharing one repo
  # CWD, would race on test-results/soft-skips.json. $pwargs (sharded only) adds --output +
  # --reporter=list so concurrent shards don't collide on test-results/ and playwright-report/.
  # A VIRTUAL DISPLAY, because one shard runs a REAL headed browser.
  #
  # playwright.config.ts's `preview-headed` project sets `headless: false`
  # deliberately — ADR-067 tests 57/58 measure what a real browser's own PDF
  # viewer does, which headless cannot answer. This box has no X display, so
  # without a virtual one every headed test dies inside browserType.launch.
  #
  # THAT FAILURE IS INDISTINGUISHABLE FROM A CODE REGRESSION AT A GLANCE, and
  # it is the third trap in this directory's CLAUDE.md: every test fails in
  # 2-4ms, across specs that share nothing, because no browser ever started.
  # Observed 2026-09-11: 7 failed / 1 passed on preview-headed while the other
  # 14 shards were green, on specs the branch had not touched.
  #
  # Xvfb is already installed in the image for exactly this reason and was
  # simply never wired up. run_e2e starts ONE Xvfb and exports DISPLAY before
  # any shard launches, so every shard inherits it: headless Chromium ignores
  # DISPLAY and pays nothing, and a single path means a headed spec added later
  # cannot land in a shard that silently lacks a display.
  #
  # NOT `xvfb-run`, which is also installed: it shells out to `xauth`, which is
  # NOT in this image, and fails with "xauth command not found" (measured).
  # Xvfb itself has no such dependency.
  OMNIPUS_HOME="$home" \
  OMNIPUS_URL="http://localhost:$port" \
  OMNIPUS_AUTH_FILE="$authfile" \
  OMNIPUS_SKIP_MANIFEST_PATH="$E2E_DIR/e2e-$name-results/skip-manifest.json" \
  OPENROUTER_API_KEY="$key" \
  OPENROUTER_API_KEY_CI="$key" \
  MINIMAX_API_KEY="$primary_secret" \
  MINIMAX_API_KEY_CI="$primary_secret" \
  OMNIPUS_E2E_PRIMARY_PROVIDER="$E2E_OVERRIDE_PROVIDER" \
  OMNIPUS_E2E_PRIMARY_MODEL="$E2E_OVERRIDE_MODEL" \
    npx playwright test $specs $pwargs
  local pw_rc=$?
  # Mid-run fallback: the job-start check only saw the primary at the start. Count the
  # product's fallback notes in this shard's transcripts so a primary that failed DURING
  # the tests is visible (::warning:: in the log; this shard's llm-route copy no longer
  # says "primary").
  if [ "$E2E_LEGACY" != 1 ] && [ -f "$E2E_DIR/llm-route.json" ]; then
    cp "$E2E_DIR/llm-route.json" "$E2E_DIR/llm-route-$name.json" 2>/dev/null || true
    bash scripts/e2e-model.sh note-fallbacks "$home/sessions" --route-out "$E2E_DIR/llm-route-$name.json" \
      || echo "[$name] WARNING: could not count mid-run fallback notes" >&2
  fi
  return "$pw_rc"
}

# _e2e_resolve_models reads tests/e2e/e2e-model.json ONCE for the run (the checkout is the
# same for every shard) and runs the job-start check. Sets the globals the shards read:
#   E2E_P_PROVIDER E2E_P_MODEL E2E_P_KEYREF E2E_F_PROVIDER E2E_F_MODEL E2E_F_KEYREF
#   E2E_LEGACY            1 = the checkout predates the MiniMax switch (legacy file)
#   E2E_ROUTE             primary | fallback (the job-start check's verdict)
#   E2E_OVERRIDE_PROVIDER / E2E_OVERRIDE_MODEL  the fallback pair after a failed check
#                         (exported to Playwright as OMNIPUS_E2E_PRIMARY_*), else empty
#
# A checkout WITH scripts/e2e-model.sh is read through it (`env --legacy-ok`). This runner
# is shared across refs, so a checkout cut before the switch — no script, and the legacy
# {"model": ...} file — is read inline as an openrouter primary with NO fallback and a
# WARN. Remove that branch once no in-flight branch predates the switch.
_e2e_resolve_models() {
  E2E_P_PROVIDER="" E2E_P_MODEL="" E2E_P_KEYREF="" E2E_F_PROVIDER="" E2E_F_MODEL="" E2E_F_KEYREF=""
  E2E_LEGACY=0 E2E_ROUTE=primary E2E_OVERRIDE_PROVIDER="" E2E_OVERRIDE_MODEL=""
  if [ -f scripts/e2e-model.sh ]; then
    local lines k v
    lines="$(bash scripts/e2e-model.sh env --legacy-ok)" || {
      echo "e2e: tests/e2e/e2e-model.json failed scripts/e2e-model.sh's shape check (above)" >&2
      return 1
    }
    while IFS='=' read -r k v; do
      case "$k" in
        E2E_PRIMARY_PROVIDER) E2E_P_PROVIDER="$v" ;;
        E2E_PRIMARY_MODEL) E2E_P_MODEL="$v" ;;
        E2E_PRIMARY_KEYREF) E2E_P_KEYREF="$v" ;;
        E2E_FALLBACK_PROVIDER) E2E_F_PROVIDER="$v" ;;
        E2E_FALLBACK_MODEL) E2E_F_MODEL="$v" ;;
        E2E_FALLBACK_KEYREF) E2E_F_KEYREF="$v" ;;
      esac
    done <<<"$lines"
  else
    # --- legacy e2e model read (fail-closed) >>>
    # jq fails (file missing / unreadable / invalid JSON) → the checkout predates the
    # central file; jq succeeds but the trimmed .model is empty → present-but-empty.
    local jq_rc=0 jq_err_file jq_msg
    jq_err_file="$(mktemp "${TMPDIR:-/tmp}/runci-e2e-model-jq.XXXXXX")" || { echo "e2e: tests/e2e/e2e-model.json: mktemp failed — cannot read the e2e model id fail-closed" >&2; return 1; }
    E2E_P_MODEL="$(jq -r '.model // empty | gsub("^\\s+|\\s+$";"")' tests/e2e/e2e-model.json 2>"$jq_err_file")" || jq_rc=$?
    jq_msg="$(tr '\n' ' ' <"$jq_err_file")"
    rm -f "$jq_err_file"
    if [ "$jq_rc" -ne 0 ]; then
      echo "e2e: tests/e2e/e2e-model.json: missing or unreadable/invalid JSON (jq exit $jq_rc: $jq_msg) — the checkout at $(git -C . rev-parse --short HEAD 2>/dev/null || echo '?') predates the central e2e model file" >&2
      return 1
    fi
    if [ -z "$E2E_P_MODEL" ]; then
      echo "e2e: tests/e2e/e2e-model.json: no scripts/e2e-model.sh and no legacy .model — edit that file to set the e2e models" >&2
      return 1
    fi
    echo "e2e: WARN — this checkout has no scripts/e2e-model.sh; reading the legacy tests/e2e/e2e-model.json as an openrouter primary with NO fallback" >&2
    E2E_P_PROVIDER=openrouter E2E_P_KEYREF=OPENROUTER_API_KEY
    # <<< legacy e2e model read (fail-closed)
  fi
  if [ -z "$E2E_F_PROVIDER" ]; then
    E2E_LEGACY=1
    log "e2e: legacy model file — primary $E2E_P_PROVIDER/$E2E_P_MODEL, no fallback, no job-start check"
    return 0
  fi

  # The job-start check: one 1-token call to the primary. Prints LLM_ROUTE=primary|fallback;
  # the ::warning:: on a fallback names the status and error type only, never a key.
  local route
  route="$(bash scripts/e2e-model.sh preflight --strict --route-out "$E2E_DIR/llm-route.json")" || {
    echo "e2e: the job-start check of the primary failed (above) — a rejected key or an unexpected answer is not an outage, so the run does not fall back" >&2
    return 1
  }
  E2E_ROUTE="${route#LLM_ROUTE=}"
  if [ "$E2E_ROUTE" = fallback ]; then
    E2E_OVERRIDE_PROVIDER="$E2E_F_PROVIDER" E2E_OVERRIDE_MODEL="$E2E_F_MODEL"
    log "e2e: LLM: fallback — the whole run uses $E2E_F_PROVIDER/$E2E_F_MODEL (see $E2E_DIR/llm-route.json)"
  else
    log "e2e: LLM: primary $E2E_P_PROVIDER/$E2E_P_MODEL (fallback $E2E_F_PROVIDER/$E2E_F_MODEL per agent)"
  fi
}

run_e2e() {
  local KEY_A KEY_B KEY_C
  : "${MINIMAX_API_KEY:?e2e gate requires MINIMAX_API_KEY Fly secret (the primary model key)}"
  KEY_A="${OPENROUTER_API_KEY:?e2e gate requires OPENROUTER_API_KEY Fly secret (the fallback model key)}"
  KEY_B="${OPENROUTER_API_KEY_B:-$KEY_A}"
  KEY_C="${OPENROUTER_API_KEY_C:-$KEY_A}"

  # Rescue the PREVIOUS run's failed-shard evidence into $E2E_DIR.last-failed
  # before the wipe below deletes it. Clearly labelled as the previous run; see
  # _e2e_preserve_last_failed.
  _e2e_preserve_last_failed

  # WIPE THE SHARD STATE DIR FIRST. Leftovers from a previous run are not
  # harmless: a stale /tmp/e2e-shard-<name>.log is indistinguishable from this
  # run's own, and on 2026-09-11 two-day-old logs were twice read as this run's
  # failures (three CSP failures that did not exist, then a headed-shard result
  # from a different commit). Starting empty makes "no log" mean "did not run"
  # instead of "ran two days ago".
  rm -rf "$E2E_DIR"
  mkdir -p "$E2E_DIR"

  # One virtual display for every shard (see _e2e_run_shard's comment for why).
  # Reaped by exact pid on the way out; never pkill-by-pattern on this box.
  if [ -z "${DISPLAY:-}" ] && command -v Xvfb >/dev/null 2>&1; then
    # 9>&- is load-bearing, not tidiness -- and it is needed on EVERY long-lived
    # child of this gate, not just here. The whole-run mutex is `exec 9>lock;
    # flock -n 9`, and fd 9 is INHERITED by every child. Xvfb is backgrounded
    # and has outlived its parent before (orphaned 2026-09-17 at 10:09), which
    # left it holding the lock after runci.sh exited — wedging every later run
    # on that machine for the full 90-minute flock timeout. Two runs were lost
    # to this in one afternoon, each reading as "is a run wedged?" with nothing
    # actually running. Closing fd 9 in the child means an orphaned Xvfb can no
    # longer hold the worker hostage. Any other long-lived background child
    # added here needs the same treatment.
    # An Xvfb ORPHANED by a killed run keeps display :99 and its /tmp/.X99-lock,
    # and every later run then dies with "Server is already active for display
    # 99" — one ungraceful shutdown wedges the preview-headed shard until the
    # machine is rebuilt. Observed 2026-09-17/18: a stray Xvfb from a killed run
    # failed every subsequent shard at browserType.launch in 2ms.
    #
    # So: ADOPT a healthy existing display rather than failing, and only clear
    # a lock whose owner is genuinely gone. Never pkill-by-pattern on this box.
    _xvfb_display_ok() { command -v xdpyinfo >/dev/null 2>&1 && xdpyinfo -display :99 >/dev/null 2>&1; }
    _XVFB_PID=""
    if [ -f /tmp/.X99-lock ]; then
      _owner=$(tr -dc '0-9' < /tmp/.X99-lock 2>/dev/null)
      if [ -n "$_owner" ] && kill -0 "$_owner" 2>/dev/null; then
        # Live owner. Adopt it if it actually serves; do NOT record a pid we did
        # not start, or the RETURN trap would kill another run's display.
        export DISPLAY=:99
        if _xvfb_display_ok || [ ! -x "$(command -v xdpyinfo 2>/dev/null)" ]; then
          log "e2e: adopting existing virtual display :99 (owner pid $_owner, not started by this run — will not be reaped)"
        else
          echo "WARNING: display :99 is held by pid $_owner but does not answer; leaving it alone and continuing without a display" >&2
          unset DISPLAY
        fi
      else
        log "e2e: clearing a stale X99 lock (owner ${_owner:-unknown} is gone)"
        rm -f /tmp/.X99-lock "/tmp/.X11-unix/X99" 2>/dev/null || true
      fi
    fi
    if [ -z "${DISPLAY:-}" ]; then
      Xvfb :99 -screen 0 1280x1024x24 -nolisten tcp >"$TMPDIR/xvfb.log" 2>&1 9>&- &
      _XVFB_PID=$!
      export DISPLAY=:99
      # Give the server a moment, then confirm it is actually up rather than
      # assuming: a dead Xvfb and no Xvfb look identical to a launching browser.
      sleep 2
      if kill -0 "$_XVFB_PID" 2>/dev/null; then
        log "e2e: virtual display :99 up (pid $_XVFB_PID)"
      else
        echo "WARNING: Xvfb died on startup — the preview-headed shard will fail at browserType.launch, and that is an ENVIRONMENT failure, not a code defect. See $TMPDIR/xvfb.log" >&2
        unset DISPLAY _XVFB_PID
      fi
    fi
  elif [ -z "${DISPLAY:-}" ]; then
    echo "WARNING: no Xvfb on this box — the preview-headed shard will fail at browserType.launch, and that is an ENVIRONMENT failure, not a code defect" >&2
  fi
  # Reap by EXACT pid. A bare `return` inside a RETURN trap is not needed and
  # muddies the function's own exit status, so the trap only kills.
  trap '[ -n "${_XVFB_PID:-}" ] && kill "$_XVFB_PID" 2>/dev/null || true' RETURN

  _e2e_build || return 1
  _e2e_resolve_models || return 1

  # Targeted / opt-out path: the OLD single-gateway flow (keeps the HTML report; no
  # artifact-path isolation needed since only one gateway runs).
  if [ -n "${E2E_SPECS:-}" ] || [ "${E2E_SHARDED:-1}" = 0 ]; then
    log "e2e: single-gateway run${E2E_SPECS:+ (targeted: $E2E_SPECS)}"
    _e2e_run_shard single 6060 "$KEY_A" "${E2E_SPECS:-}" ""
    return $?
  fi

  # Full sharded run — one isolated gateway per shard, all concurrent. `check` fails fast
  # if any spec on disk is unassigned (would never run) or the plan is stale.
  scripts/e2e-shards.sh check || return 1
  # Old runs may have left a soft-skips accumulator at the shared (cwd-relative) path
  # test-results/soft-skips.json; clear it so a stale entry can't taint a shard's teardown.
  rm -f test-results/soft-skips.json 2>/dev/null || true

  # Bounded concurrency, SPLIT BY SHARD KIND. The render-bound cap is a
  # FINDING, not caution: running 5 shards at once (5 gateways + 5 chromium)
  # oversubscribed the 8-core worker, and the resulting CPU starvation failed
  # 17 specs that a single-gateway re-run passed 16/17 — timing-sensitive
  # specs flaking under render contention. That evidence was about RENDER-
  # bound shards, so their cap stays at the proven-safe 2 and must not be
  # raised on this evidence's behalf. LLM shards (llm-*) are a different
  # resource profile: mostly I/O-bound, parked on OpenRouter HTTP while their
  # gateway and browser idle — they are not competing for the cores Chromium
  # needs — so they fly at a higher cap without touching the render finding.
  # (If an LLM co-tenant ever flakes a render shard, lower
  # E2E_MAX_PARALLEL_LLM; do not raise E2E_MAX_PARALLEL_RENDER.) The legacy
  # E2E_MAX_PARALLEL caps BOTH, so pre-existing invocations keep their meaning.
  local RENDER_CAP="${E2E_MAX_PARALLEL_RENDER:-2}"
  local LLM_CAP="${E2E_MAX_PARALLEL_LLM:-4}"
  if [ -n "${E2E_MAX_PARALLEL:-}" ]; then
    RENDER_CAP="$E2E_MAX_PARALLEL"; LLM_CAP="$E2E_MAX_PARALLEL"
  fi
  local -a NAMES=() FAILED=()
  local -A PID2NAME=()
  local group slot port specs key kind cap
  local running=0 shard_rc=0

  # Reap exactly one finished shard: wait for ANY tracked background shard,
  # attribute its exit code to the right shard name via PID2NAME, record
  # PASS/FAIL. `wait -n -p` (bash >= 5.1; worker is 5.2) reports WHICH job
  # finished. Decrements `running`. Relies on bash dynamic scope to mutate
  # run_e2e's locals (running/PID2NAME/FAILED/shard_rc).
  _e2e_reap_one() {
    local finished_pid='' code name
    wait -n -p finished_pid "${!PID2NAME[@]}"; code=$?
    if [ -z "$finished_pid" ]; then
      # No tracked child was reaped (all already gone) — clear bookkeeping so
      # the drain loop can't spin forever on a phantom count.
      running=0; PID2NAME=(); return 0
    fi
    name="${PID2NAME[$finished_pid]:-?}"
    unset 'PID2NAME[$finished_pid]'
    running=$((running - 1))
    if [ "$code" -eq 0 ]; then
      printf '\033[1;32me2e shard %s: PASS\033[0m\n' "$name"
    else
      printf '\033[1;31me2e shard %s: FAIL (exit %d)\033[0m\n' "$name" "$code"
      FAILED+=("$name"); shard_rc=1
      # Marker read by the NEXT run's _e2e_preserve_last_failed. Written the
      # moment the failure is known, not at the end of the run, so a run that
      # is hard-killed mid-matrix still leaves its evidence recoverable.
      : > "$E2E_DIR/e2e-shard-$name.FAILED"
    fi
  }

  # Shard kind for the two caps above. Derived from the GROUP NAME because
  # that is the only kind signal `scripts/e2e-shards.sh list` emits — a
  # shards.json field would be invisible to this consumer without touching
  # that shared script. llm-* groups are exactly the shards that consume an
  # OpenRouter key (see key_slot in shards.json); everything else is
  # render-bound and defaults to the safe render cap.
  _e2e_shard_kind() { [[ "$1" == llm-* ]] && printf llm || printf render; }
  # In-flight count of one kind. Read-only over run_e2e's PID2NAME (dynamic
  # scope), so it is safe to call inside $( ) — unlike _e2e_reap_one, which
  # mutates and must never run in a subshell.
  _e2e_in_flight() {
    local want="$1" pid n=0
    for pid in "${!PID2NAME[@]}"; do
      [ "$(_e2e_shard_kind "${PID2NAME[$pid]}")" = "$want" ] && n=$((n + 1))
    done
    printf '%s\n' "$n"
  }

  # Reap surviving gateways if the whole run is interrupted (exact pids only).
  trap '_e2e_reap_pidfiles' INT TERM

  local soloflag src
  while IFS=$'\t' read -r group slot port soloflag specs; do
    [ -n "$group" ] || continue
    case "$slot" in b) key="$KEY_B" ;; c) key="$KEY_C" ;; *) key="$KEY_A" ;; esac
    if [ "$soloflag" = "true" ]; then
      # Solo shard: drain every in-flight shard, then run THIS one alone in the
      # foreground so its timing-sensitive specs get the whole worker (no CPU
      # contention from a co-tenant gateway+browser — the failure mode that
      # flaked ui specs at MAX_PARALLEL=2 when they overlapped a CPU-heavy shard).
      while [ "$running" -gt 0 ]; do _e2e_reap_one; done
      log "e2e: launch shard $group (port $port, key slot $slot; SOLO)"
      ( _e2e_run_shard "$group" "$port" "$key" "$specs" "--output=$E2E_DIR/e2e-$group-results --reporter=list" ) \
        > "$E2E_DIR/e2e-shard-$group.log" 2>&1 9>&-
      src=$?
      NAMES+=("$group")
      if [ "$src" -eq 0 ]; then
        printf '\033[1;32me2e shard %s: PASS\033[0m\n' "$group"
      else
        printf '\033[1;31me2e shard %s: FAIL (exit %d)\033[0m\n' "$group" "$src"
        FAILED+=("$group"); shard_rc=1
        # Same marker as the concurrent path — see _e2e_reap_one.
        : > "$E2E_DIR/e2e-shard-$group.FAILED"
      fi
      continue
    fi
    # Concurrency gate: block until a slot of THIS shard's kind frees up. A
    # finishing LLM shard opens an LLM slot only — a render shard waiting on
    # the render cap must not slip in on an LLM exit, and vice versa.
    kind="$(_e2e_shard_kind "$group")"
    if [ "$kind" = llm ]; then cap="$LLM_CAP"; else cap="$RENDER_CAP"; fi
    while [ "$(_e2e_in_flight "$kind")" -ge "$cap" ]; do _e2e_reap_one; done
    log "e2e: launch shard $group (port $port, key slot $slot; $(($(_e2e_in_flight "$kind") + 1))/$cap $kind shards in flight)"
    ( _e2e_run_shard "$group" "$port" "$key" "$specs" "--output=$E2E_DIR/e2e-$group-results --reporter=list" ) \
      > "$E2E_DIR/e2e-shard-$group.log" 2>&1 9>&- &
    PID2NAME[$!]="$group"; NAMES+=("$group"); running=$((running + 1))
  done < <(scripts/e2e-shards.sh list 2>/dev/null)

  [ "${#NAMES[@]}" -gt 0 ] || { echo "e2e: no shards launched (empty shard plan?)" >&2; return 1; }

  # Drain the remaining in-flight shards.
  while [ "$running" -gt 0 ]; do _e2e_reap_one; done
  trap - INT TERM

  # Surface each failing shard's full output (redirected per-shard so concurrent shards
  # never interleave in the console).
  if [ "$shard_rc" -ne 0 ]; then
    local n
    for n in "${FAILED[@]}"; do
      log "e2e: FAILED shard '$n' — output"
      cat "$E2E_DIR/e2e-shard-$n.log" 2>/dev/null || echo "(no log for $n)"
    done
    echo "e2e: FAILED shards: ${FAILED[*]}" >&2
    echo "e2e: artifacts for these shards live under $E2E_DIR until the NEXT e2e run starts, at which point" >&2
    echo "     they are moved to $E2E_DIR.last-failed and survive exactly one further run. Copy anything you" >&2
    echo "     need off the worker before a second run begins." >&2
  fi
  return "$shard_rc"
}

# ── all-no-e2e — one setup, three parallel gate groups ──────────────────────
#
# `all` minus go-race and e2e, structured to stop paying the shared setup more
# than once. Measured on this worker 2026-09-15 (full analysis in
# docs/internal/architecture/ci-worker-parallelization.md): driving gates one
# SSH call at a time ran `fetch + checkout` 5 times and `npm ci` 4 times in a
# single evening, all against the same warm /cache volume. This gate does the
# fetch/checkout (top of script, unchanged), then npm ci and verify-contracts
# ONCE in a serial setup phase, then fans the remaining checks out over three
# concurrent groups, then runs records-no-sqlite after they drain.
#
#   Group A (go, RAM-heavy): go-build → go-vet → go-test
#   Group B (node):          typecheck → vitest
#   Group C (static):        gofmt → cli-verb-guard → golangci-lint
#
# Two checks are deliberately NOT inside the fan-out, for reasons measured in
# this repo rather than style:
#   * verify-contracts REGENERATES the very tree group A compiles against:
#     scripts/gen-contracts.sh rewrites pkg/api/generated/*.go in place, gofmt
#     -w's them, and its Step 5 does `rm -f pkg/gateway/inboundschemas/*.yaml`
#     before re-copying — and pkg/gateway/inboundschemas/schemas.go declares
#     `//go:embed *.yaml`, so a concurrent `go build ./...` globbing that
#     directory inside the empty window dies with "no matching files found".
#     Racing it against go-build/go-vet/go-test manufactures false REDs, so it
#     runs in the serial setup phase, before anything compiles.
#   * records-no-sqlite builds and runs a pkg/gateway test binary under the
#     goolm tags — the same OLM-link class whose unbounded concurrency is this
#     project's known OOM spike — so it runs only after every group has
#     drained: go-test must never run beside another Go test binary, and
#     nothing may run beside go-test either.
#
# Scheduling inside group A is run_gotest's own existing `-p 2` + GOMAXPROCS=4
# (2 binaries × 4 threads = 8 Go threads ≈ 8 vCPUs): Go never claims more than
# the whole box, leaving the node lanes (vitest caps itself at --maxWorkers=4)
# to timeshare. The worst combined oversubscription is ~2:1, for the few
# minutes golangci-lint's analysis can overlap go-test's build phase — far
# from the 4:1 that flaked timing tests (run_gotest's 2026-07-17 comment), and
# the flake filter plus the `--- FAIL` carve-out remain as the backstop.
#
# Every group runs to completion regardless of another group's outcome (the
# same contract `step` gives inside one gate). Each group's output is buffered
# to its own file and emitted in a FIXED order (A, then B, then C) after
# `wait` — a bare interleaved log could misattribute a failure — and the
# `<gate> -> exit <code>` lines keep their exact `step` format, which external
# harnesses grep for. While the groups run, a heartbeat prints once a minute:
# the alternative (a silent console for the ~30+ min go-test lane) is the
# stale-log trap in deploy/ci-worker/CLAUDE.md — operators reconnect, see no
# output, and read a live run as wedged.
run_all_no_e2e() {
  local base="$TMPDIR/runci-all-no-e2e"
  local log_a="$base.group-a.log" log_b="$base.group-b.log" log_c="$base.group-c.log"
  local done_sent="$base.groups-done"
  local pid_a pid_b pid_c hb_pid code_a code_b code_c

  # Serial setup phase: node_modules and the regenerated contract artifacts
  # exist BEFORE any group starts (see the verify-contracts note above).
  step npm-ci run_npm
  step verify-contracts run_contracts

  rm -f "$done_sent"

  ( rc=0
    step go-build run_gobuild
    step go-vet run_govet
    step go-test run_gotest
    exit "$rc"
  ) > "$log_a" 2>&1 &
  pid_a=$!
  ( rc=0
    step typecheck run_typecheck
    step vitest run_vitest
    exit "$rc"
  ) > "$log_b" 2>&1 &
  pid_b=$!
  ( rc=0
    step gofmt run_gofmt
    step cli-verb-guard run_cli_verb_guard
    step golangci-lint run_lint
    exit "$rc"
  ) > "$log_c" 2>&1 &
  pid_c=$!

  ( while [ ! -e "$done_sent" ]; do
      sleep 60
      [ -e "$done_sent" ] && break
      printf '[all-no-e2e] groups still running — buffered output so far (bytes): go=%s node=%s static=%s\n' \
        "$(wc -c < "$log_a" | tr -d '[:space:]')" \
        "$(wc -c < "$log_b" | tr -d '[:space:]')" \
        "$(wc -c < "$log_c" | tr -d '[:space:]')"
    done ) &
  hb_pid=$!

  wait "$pid_a"; code_a=$?
  wait "$pid_b"; code_b=$?
  wait "$pid_c"; code_c=$?
  : > "$done_sent"
  kill "$hb_pid" 2>/dev/null || true
  wait "$hb_pid" 2>/dev/null || true
  rm -f "$done_sent"

  log "group A (go: go-build → go-vet → go-test) — buffered output"
  cat "$log_a"
  log "group B (node: typecheck → vitest) — buffered output"
  cat "$log_b"
  log "group C (static: gofmt → cli-verb-guard → golangci-lint) — buffered output"
  cat "$log_c"

  # After the drain: the one gate that may not share the box with a Go test
  # binary (see the header comment).
  step records-no-sqlite run_records_no_sqlite

  if [ "$code_a" -ne 0 ] || [ "$code_b" -ne 0 ] || [ "$code_c" -ne 0 ]; then
    rc=1
  fi
  return 0
}

case "$GATE" in
  gofmt)           step gofmt run_gofmt ;;
  go-build)        step go-build run_gobuild ;;
  go-vet)          step go-vet run_govet ;;
  lint)            step golangci-lint run_lint ;;
  go-test)         step go-build run_gobuild; step go-test run_gotest ;;
  go-race)         step go-race run_gorace ;;
  records-no-sqlite) step records-no-sqlite run_records_no_sqlite ;;
  contracts)       step npm-ci run_npm; step verify-contracts run_contracts ;;
  spa)             step npm-ci run_npm; step typecheck run_typecheck; step vitest run_vitest ;;
  quick)           step gofmt run_gofmt; step go-build run_gobuild ;;
  embed-build)     step npm-ci run_npm; step spa-embed run_spaembed; step go-build run_gobuild ;;
  e2e)             step e2e run_e2e ;;
  cli-verb-guard)  step cli-verb-guard run_cli_verb_guard ;;
  all-no-e2e)      run_all_no_e2e ;;
  all)
    step cli-verb-guard run_cli_verb_guard
    step npm-ci run_npm
    step gofmt run_gofmt
    step go-build run_gobuild
    step go-vet run_govet
    step golangci-lint run_lint
    step verify-contracts run_contracts
    step typecheck run_typecheck
    step vitest run_vitest
    step go-test run_gotest
    step go-race run_gorace
    step records-no-sqlite run_records_no_sqlite
    step e2e run_e2e
    ;;
  *) echo "unknown gate: $GATE"; exit 64 ;;
esac

log "RESULT"; [ $rc -eq 0 ] && echo "ALL GATES GREEN" || echo "GATE FAILURE(S) — see above"
exit $rc
