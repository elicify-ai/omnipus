# CLAUDE.md — CI worker cluster (app `ci-omnipus-1`)

Scoped guidance for the `deploy/ci-worker/` directory. Loaded automatically by Claude Code
whenever a file in this directory (or a descendant) is read.

Last reviewed: 2026-10-23 — text contradictions and implemented tooling

**Before using any recipe below:** apply root `CLAUDE.md` ("CI scope and remote
pre-flight" and "CI quarantine"). These are runner capabilities, not permission to
run full CI on a lane. Use the shared skill's "Build and test" procedure for
approval/pre-flight receipts. GitHub trigger selection and the required CI
aggregate quarantine are implemented at the revision linked from root
"CI implementation pointer"; raw Fly gate verdicts do not apply that aggregate.
PR eligibility is by destination base, not source-branch prefix or draft state.

## ⚠️ "ALL GATES GREEN" from this worker does NOT mean races were checked

The worker runs a FASTER SUBSET of GitHub CI. Two limits that have already caused a
false sense of completeness (2026-07-26 — a green worker verdict was reported upstream
as if it were a full pass):

1. ~~**There is no `-race` gate here at all.**~~ **Fixed 2026-08-10 — there is now a `go-race`
   gate**, and it is included in `all`. It copies pr.yml's package list, `-timeout 2700s`,
   `CGO_ENABLED=1` and DATA RACE carve-out verbatim; keep the two in lockstep, because a worker
   gate that measures something GitHub does not is how a green local verdict stops predicting the
   real one — including pr.yml's **flake filter**, which the gate initially shipped without and which
   made it stricter than GitHub (a PR green upstream could show red here on a timing flake; a
   false-RED gate gets ignored, which is worse than no gate). The filter can never excuse a real race: the carve-out returns before it, AND the
   isolated re-run is itself grepped for `DATA RACE` (checking only its exit code would
   let a race reported in the second run be stamped `FLAKE (passed isolated)` — the
   carve-out's own rationale is that a race can be reported without flipping the exit
   code). The two package lists can no longer diverge, because there is only one: both
   surfaces consume `scripts/race-packages.sh` (the `scripts/e2e-shards.sh` precedent —
   one file, both consumers). Edit that script, never the invocations. This replaced an
   earlier `check-race-package-lockstep.sh` comparator, which could not see the drift class
   that matters most here: it read the repo copy of `runci.sh`, while the worker executes
   `/cache/runci.sh`. The `lint` gate here and pr.yml's guard job still run
   `scripts/check-browser-tests-gated.sh`, which fails if any pkg/tools/browser test
   launches real Chrome without going through the package's own `skipIfNoBrowser(t)`
   convention.
   `pkg/tools`/`pkg/providers` joined the list 2026-08-10, and `pkg/tools/browser` (previously
   excluded — see the `go-race` package-list comment in this file's `run_gorace` for the full
   #615 history: the "launches real Chrome, hits missing dbus" exclusion rationale was wrong,
   the real cause was 17 real-Chrome tests not following the package's own `skipIfNoBrowser`
   convention plus two tight wall-clock assertions) joined 2026-08-11, so `./pkg/tools/...` is
   now fully recursive in both files — nothing under `pkg/tools` or `pkg/providers` is excluded
   from either race surface any more.
   **Two limits remain:**
   (a) `go-test` and `go-race` are separate gates, so running `go-test` alone still carries
   zero race signal — use `all` or run `go-race` explicitly.
   (b) **This worker runs NO real-Chrome tests, in any gate.** Both `run_gotest` and
   `run_gorace` set `CI=true`, which makes `pkg/tools/browser`'s `skipIfNoBrowser(t)` skip
   every test that would launch a browser. That is deliberate and it is what GitHub does —
   GitHub always sets `CI`, so its `Tests` and `-race` steps skip them too. Their coverage
   lives in GitHub's dedicated **`browser-e2e`** job (`.github/workflows/pr.yml`), which sets
   `OMNIPUS_BROWSER_E2E=1`, provisions Chrome via an action, runs WITHOUT `-race`, and fails
   loudly if the tests skip. **There is no `browser-e2e` equivalent here**, so an `all`-green
   verdict on this worker carries zero real-Chrome signal — read GitHub for that. Forcing
   them on here is not the answer: this box has no dbus and a slow shared Chrome, so they
   fail on the environment (`page load failed: context deadline exceeded`) rather than on
   the code, which is precisely how a false RED trains people to ignore a gate.
2. **`run_gotest` and `run_gorace` excuse HANG-SHAPED flakes only — never assertion
   failures.** A package that fails the contended run but passes the isolated `-p 1`
   re-run prints `FLAKE (passed isolated)` and the gate still returns 0. That is
   intentional for timing-sensitive integration tests. **Since 2026-09-12 both gates
   refuse to excuse any output containing `--- FAIL`**: contention causes timeouts and
   hangs, it does not cause a named assertion to fail, so a `--- FAIL` line is real
   under any load and is reported as `REAL FAILURE (assertion failure detected — never
   excused)`. What can still be excused is exclusively a bare `FAIL <pkg>` summary with
   no `--- FAIL` anywhere — the hang/contention signature. This closes the hole that
   absorbed a real `pkg/agent` failure on 2026-07-26 and reported it upstream as an
   unqualified pass; `.github/workflows/pr.yml`'s plain step had the guard, the race
   step and this worker did not. **Still read the log for `FLAKE (passed isolated)`**
   — an excused hang is worth knowing about, and on 2026-09-12 one turned out to be a
   harness port race that needed no contention at all (`pkg/agent/testutil`'s
   `allocatePort` doc comment has the three mechanisms).

   A detected `DATA RACE` is now carved out and can never be flake-excused (mirrors the
   guard in `pr.yml`) — but since nothing here runs with `-race`, that carve-out only
   fires if a race is reported by a test that shells out with `-race` itself.

**Bottom line:** treat this worker as a fast pre-merge smoke gate, not as the authority on
concurrency. For race coverage, push and read GitHub CI.

## Local PR-runner (the `ci-omnipus-1` Fly cluster)

The Go test/build suite is run on a dedicated Fly worker cluster, **never in the dev pod** (linking the full `pkg/gateway` test binary with the pure-Go OLM crypto via the `goolm` tag OOMs the pod — see the root CLAUDE.md's "Build, test, and quality gates" section). The cluster is sized, on-demand boxes with persistent caches, driven via `flyctl ssh console`.

- **App**: `ci-omnipus-1` (`sin` region) — **ONE app, five machines**. Each machine has its own 8-vCPU / 16 GB VM and its own persistent `/cache` volume (go-build/mod cache, npm cache, the cloned repo), and its own `/tmp/runci.lock`. **Placement (founder ruling, 2026-10-12): the machines are sized per test type on purpose; no resizing.** Founder decision 2026-10-21 ("ok a") moves `spa` to the performance machine after the Go gates. The ONE `performance` 8x/16 GB machine, `080d74db170408`, runs the baseline `go` tier in order: `gofmt go-build go-vet lint go-test go-race spa`. The spec-D13 Go gate for the standalone repair command, which once sat between `go-race` and `spa`, was removed with that command (founder decision 2026-10-27, greenfield); the `go` tier is back to the baseline list, and no tier or machine override changed. The full `e2e` gate runs there **after that entire tier, never in parallel**. The `node` tier keeps only `contracts` on shared `d8d0d90a1e9648`; `xplat` keeps `embed-build records-no-sqlite cli-verb-guard` on shared `78113d4f329908`. Both `contracts` and `spa` reinstall `node_modules` with their own `npm ci`, so keeping contracts separate preserves every per-tier override without losing reuse of an installed dependency tree. The other two shared machines, `d8d3977c946558` and `48ee71eb1e9768`, remain spare capacity. A targeted few-spec e2e rerun (`E2E_SPECS=...`) may use a shared machine; the FULL e2e gate must not. On 2026-10-11 the full e2e gate placed on shared machines ran 2 h at load ~21 and starved (even the baseline failed nearly everything), and `embed-build` took ~46 min on a shared machine against minutes on the performance one. That was a PLACEMENT error, not undersizing. The 2026-10-21 SPA decision likewise follows timing-test failures on shared machines and a pass on performance; it does not weaken the tests. Indicative gate times and the unmeasured new totals are in root CLAUDE.md's "Remote CI cluster" table. `fly machine status <id> --app ci-omnipus-1` is the source of truth for sizes. The former standalone worker apps were **destroyed** by founder decision (2026-09-16) — do not reference or recreate them. Machines are addressed **by id**; their ids are DATA in `ci-cluster.sh` / its env vars, never dispatch logic.
- **Source of truth**: `deploy/ci-worker/runci.sh` (in this repo) **and** the deployed copy at `/cache/runci.sh` on **every** machine. **Editing the repo file does NOT update any executing copy** — see "Redeploying runci.sh" below.
- **Trigger — full cluster (preferred)**: `deploy/ci-worker/ci-cluster.sh <ref>` fans the gates out one tier per machine, concurrently, collects every machine's logs (verified, see trap 8), and stops every machine it started on the way out (see "CI cluster dispatcher" below and `docs/internal/architecture/ci-cluster-design.md`).
- **Trigger — one gate on one machine**:
  ```bash
  fly ssh console --app ci-omnipus-1 --machine <id> -C "/cache/runci.sh <ref> <gate>"
  ```
- **Gates** (verified against `runci.sh`'s `case` block 2026-09-16): `all | all-no-e2e | gofmt | go-build | go-vet | lint | go-test | go-race | records-no-sqlite | contracts | spa | quick | embed-build | e2e | cli-verb-guard`. `go-test` includes a flake filter (a package failing the contended `-p4` full run is re-run isolated `-p 1`; "failed twice = REAL FAILURE"). `records-no-sqlite` (added for review finding F7) runs `pkg/gateway/rest_knowledge_find_propindexless_test.go`'s two tests under `-tags goolm,stdjson,records_no_sqlite` — the `records_no_sqlite` build tag otherwise appears nowhere in CI, so this is the only gate (here or in `.github/workflows/pr.yml`'s mirrored step) that ever exercises that honesty-contract carve-out. `e2e` runs the full Playwright matrix (90 spec files across 24 shards; count them with `ls tests/e2e/*.spec.ts | wc -l`) — see "E2E gate" below.
- **When to use it**: only for a founder-approved remote window within root
  `CLAUDE.md`'s CI scope. Use a pushed candidate for authorized integration gates, or
  only the lane's targeted tests/regression after its local pre-flight. Machine
  pressure alone does not authorize a full feature/lane run or a new hotfix branch.

**Chat-history native test prerequisites.** Checkout cleanup removes ignored tool outputs on every worker gate. The `go-test`, `go-race` and `e2e` consumers therefore build the real official session test driver and seed tool before tests, and export `OMNIPUS_CHAT_HISTORY_FIXTURE_BINARY` and `OMNIPUS_CHAT_HISTORY_SEED_BINARY` as absolute native executable paths. Fixture builds keep `CGO_ENABLED=0` and `goolm,stdjson`; the race consumers retain their existing `CGO_ENABLED=1` and `-race` settings. GitHub's gateway test/race shards and cross-platform suite use the same preparation helper, which writes the bindings to `GITHUB_ENV` for later steps. A failed prebuild fails the gate; neither missing tools nor an unset receipt environment may skip or weaken the T18 producer.

**`all-no-e2e` gate (setup once, three parallel groups).** `all` minus `go-race` and `e2e`,
restructured so the shared setup is paid once per run instead of once per gate. Measured
2026-09-15: driving gates one SSH call at a time ran `fetch + checkout` 5× and `npm ci` 4×
against the same warm `/cache`. The gate runs `npm ci` and `verify-contracts` serially first,
then fans the rest out over three concurrent groups — A (go: `go-build → go-vet → go-test`),
B (node: `typecheck → vitest`), C (static: `gofmt → cli-verb-guard → golangci-lint`) — and
runs `records-no-sqlite` after they drain. Two placements are deliberate and load-bearing,
not oversights:
- `verify-contracts` is NOT inside a group: `scripts/gen-contracts.sh` rewrites
  `pkg/api/generated/*.go` in place and `rm -f`s + re-copies
  `pkg/gateway/inboundschemas/*.yaml`, which `pkg/gateway/inboundschemas/schemas.go` embeds
  via `//go:embed *.yaml` — racing that against a concurrent `go build ./...` fails the build
  with "no matching files found" inside the empty window. That is a manufactured false RED,
  so regeneration completes before anything compiles.
- `records-no-sqlite` runs only after every group has drained: it links a second
  `pkg/gateway` test binary under the goolm tags, and `go-test` must never run beside
  another Go test binary (this project's known OOM spike class).

Operational reading notes: while the groups run, the console prints only a once-a-minute
`[all-no-e2e] groups still running` heartbeat — full per-gate output is buffered to
per-group files under `$TMPDIR` and emitted in fixed order (A, then B, then C) after
`wait`, so a ~30+ min quiet phase is EXPECTED, not a wedged run (trap 2 below covers
reconnecting to check `ps` if in doubt). Every gate still prints its
`<gate> -> exit <code>` line and the final `RESULT` verdict in the unchanged format.
Group failures never hide each other: all three groups always run to completion, and any
non-zero group exit fails the run. Full rationale, measured baseline and the rejected
alternatives: `docs/internal/architecture/ci-worker-parallelization.md`.

**Three false-signal traps — read before trusting a verdict** (the first two hit during the
v0.1.0 epic, 2026-06-14; the third on 2026-07-26):

1. **Stale-checkout false-RED.** A bare `git checkout -f <branch>` switches to the *local* branch, which `git fetch` does NOT fast-forward; `reset --hard <branch>` then resets to that stale local commit, silently testing yesterday's code. Symptom: pushed fixes "don't take" — the same tests keep failing across runs. **Fix in runci.sh**: `TARGET="$(git rev-parse --verify --quiet "origin/$REF^{commit}" || git rev-parse --verify --quiet "$REF^{commit}")"`; checkout/reset to that SHA. **Always confirm the `HEAD: <sha> <subject>` line near the top of the run matches the commit you pushed** before trusting the verdict.
2. **Wrapper-exit-code false-GREEN.** `flyctl ssh console -C "…"` and a background-task `<status>completed exit 0</status>` report the **SSH wrapper's** exit code, NOT runci.sh's. A failing gate can still show "exit 0". **Always parse the output** for `GATE FAILURE(S)` / `REAL FAILURE` / `go-test -> exit 1` / the final `RESULT: …` line, never trust the task-completion exit code. Related: the SSH transport itself can drop mid-run (especially during the long e2e gate) even though the actual test process keeps running to completion on the remote worker — if the log goes stale with no final RESULT line, reconnect and check `ps aux | grep -E 'playwright test|omnipus-ci'` on the worker before assuming failure; do NOT `pkill -f` anything with a pattern that could match your own shell's command line (self-kill risk — use exact PIDs).

3. **Missing-browser false-RED (e2e).** The worker image currently bakes in Playwright
   1.66.1: Chromium 1260, Firefox 1589, and WebKit 2413 on Linux. Keep the Dockerfile
   pin aligned with the exact Playwright version in the repo lockfile. A mismatch makes the
   ENTIRE e2e gate fail in a way that reads like a mass code regression. Symptom to
   recognise instantly: **every test fails in 4–6 ms, including all retries**, across
   specs that share nothing (fonts, providers, channel routing, whatsapp), with
   `browserType.launch: Executable doesn't exist at …`. A real assertion failure cannot
   complete in 4 ms — that timing means no browser ever started. On 2026-07-26 this
   produced "48 failed" across 5 shards on a commit whose every other gate (gofmt,
   go-build, go-vet, golangci-lint, verify-contracts, typecheck, vitest, **go-test**) was
   green. Cause: the image then had a pinned GLOBAL playwright (`@playwright/test@1.49.0` →
   chromium 1148) and `_e2e_build` used bare `npx playwright install chromium`, which can
   resolve that global binary, install ITS revision, and exit 0 — leaving the revision the
   repo-local runner actually wants (1223) absent. **`|| return 1` cannot catch this:
   installing the wrong revision also exits 0.** Fixed by installing via
   `./node_modules/.bin/playwright` explicitly, adding the separately-downloaded
   `chromium-headless-shell`, and asserting the resolved revisions exist on disk after the
   install. If the e2e gate ever goes broadly red again, check the failure DURATIONS
   before reading it as a regression.

4. **Missing-display false-RED (headed shard).** `playwright.config.ts`'s `preview-headed`
   project runs `headless: false` on purpose — ADR-067 tests 57/58 measure what a REAL
   browser's PDF viewer does, which headless cannot answer. This box has no X display, so
   without a virtual one every headed test dies inside `browserType.launch` in **2–4 ms**
   with `Target page, context or browser has been closed`, across specs that share
   nothing. Same tell as trap 3: a real assertion cannot finish in 4 ms. Fixed 2026-09-11:
   `run_e2e` starts one `Xvfb :99` and exports `DISPLAY` before any shard launches (NOT
   `xvfb-run`, which needs `xauth`, which this image lacks — measured). If the shard goes
   red this way again, the gate prints a WARNING on stderr naming it as environmental.

5. **Disk-full false-RED (`ENOSPC`).** Each e2e shard's `OMNIPUS_HOME` is ~400 MB and
   there are 24 shards; until 2026-09-11 they were hardcoded to `/tmp`, which shares the
   **7.8 GB root overlay**, and the matrix filled it to 96 % — shards then failed with
   `no space left on device`, which reads as a test failure. Shard state now lives under
   `$E2E_DIR=/cache/e2e` on the 40 GB volume, wiped at the start of every run. If a
   shard log contains `ENOSPC`, it is the environment, not the code: check `df -h /`.

**Where the evidence goes, and how long it lives.** `$E2E_DIR` is wiped at the START of
every e2e run so a stale log can never be mistaken for this run's (two-day-old shard
logs were read as current failures twice on 2026-09-11). Failed shards leave a
`e2e-shard-<name>.FAILED` marker the moment they fail, and the NEXT run copies those
shards' console log, Playwright trace/screenshot/video/error-context and gateway logs to
`$E2E_DIR.last-failed/<shard>/` before wiping — overwritten each run, so it cannot grow.
The `~400 MB` session data is not copied. Read `last-failed` before re-running: on
2026-09-12 a re-run destroyed the only artifacts that would have explained a failure.

**E2E gate (Playwright).** The `e2e` gate (and the `e2e` step inside `all`) builds the SPA + gateway binary once, then **fans the Playwright suite out across the shards defined in `tests/e2e/shards.json`** — the SAME plan `.github/workflows/pr.yml` uses (both consume `scripts/e2e-shards.sh`), so the two CI surfaces can never drift. Each shard boots its OWN isolated gateway (own port `6060`–`6083`, own `OMNIPUS_HOME`, own `credentials.json`, own auth + skip-manifest files), completes onboarding via the public API, runs its slice of the matrix with `--reporter=list --output=$E2E_DIR/e2e-<shard>-results`, and is torn down via a per-shard `trap RETURN`. A whole-run interrupt reaps survivors by **exact pid** from `$E2E_DIR/e2e-shard-*.gwpid` — never pkill-by-pattern (self-kill risk). Concurrency is capped **per shard kind**: render-bound shards fly at most 2 at a time (a proven-safe finding — a 5-wide run failed 17 specs that a 1-wide re-run passed 16/17, CPU starvation flaking timing-sensitive specs; that cap is not caution and must not be raised on a whim), while `llm-*` shards fly at most 4 (they are mostly I/O-bound, parked on OpenRouter HTTP, and do not compete for the cores Chromium needs). Shards marked `solo` in `tests/e2e/shards.json` drain every in-flight shard and run alone in the foreground — they are listed LAST in the plan because a solo shard blocks the launcher while it runs, so an early solo idles every concurrent slot. Wall clock is therefore bounded by the concurrent phase (the 2-wide render blocks, ~4 specs each after the 2026-09-16 rebalance, overlapping the 4-wide LLM shards) plus the strictly serial chain of solo shards — not by any single 15-spec shard, and not "all shards at once". `scripts/e2e-shards.sh check` runs first and **FAILS the gate** if any `tests/e2e/*.spec.ts` is unassigned (it would silently never run) or the plan references a deleted spec. Per-shard PASS/FAIL is printed at the end, and each failing shard's full log (`$E2E_DIR/e2e-shard-<name>.log`) is dumped.

  **Env knobs:** `E2E_SPECS="<space-separated specs>"` runs the OLD single-gateway path for a fast targeted re-verify (keeps the HTML report); `E2E_SHARDED=0` forces the single-gateway path for the full matrix; `E2E_MAX_PARALLEL_RENDER` (default 2) and `E2E_MAX_PARALLEL_LLM` (default 4) set the per-kind caps independently — raise `E2E_MAX_PARALLEL_LLM`, never `E2E_MAX_PARALLEL_RENDER`, when chasing wall clock — and the legacy `E2E_MAX_PARALLEL` still overrides BOTH at once (so old invocations keep their meaning).

  **Fly secrets** (set as `fly secrets set … --app ci-omnipus-1`, never commit the value; secrets are **per app**, so one set applies to every machine in it):
  - `MINIMAX_API_KEY` — **required**; the PRIMARY model key (the MiniMax plan), preflight-checked by `runci.sh` (`${MINIMAX_API_KEY:?…}`). One key for every shard.
  - `OPENROUTER_API_KEY` — **required**; the FALLBACK model key, preflight-checked by `runci.sh` (`${OPENROUTER_API_KEY:?…}`); the gate fails fast with a clear error if it's missing. Every shard uses it (key slot `a`) unless a slot-specific key is set.
  - `OPENROUTER_API_KEY_B`, `OPENROUTER_API_KEY_C` — **optional**; give the concurrent LLM shards (`llm-agents`→B, `llm-light`→C) their own OpenRouter (fallback) rate-limit windows, removing cross-shard 429 contention. Unset ⇒ those shards fall back to `OPENROUTER_API_KEY`, so the gate still runs (at single-key parallelism).

  **Models: primary + fallback, from the checkout.** `run_e2e` reads `tests/e2e/e2e-model.json` ONCE per run through the checkout's `scripts/e2e-model.sh` (`_e2e_resolve_models`), then runs the job-start check (`scripts/e2e-model.sh preflight --strict`): if the primary answers 429 or 5xx, times out or is unreachable, the WHOLE run uses the fallback (`LLM: fallback …` in the log, `$E2E_DIR/llm-route.json`); a rejected key (401/403) or a 2xx that is not an Anthropic message stops the gate. After each shard, `note-fallbacks` counts mid-run fallback notes into `$E2E_DIR/llm-route-<shard>.json`. Each shard seeds the two-row config (`seed-config`), both credentials, onboards, and gives every agent the fallback (`seed-agent-fallbacks`). **A ref cut before the MiniMax switch** has no `scripts/e2e-model.sh` and the old `{"model": …}` file; it is read inline as an OpenRouter primary with no fallback and a `WARN` — this shared runner must still work against such branches until they have landed. The one fact to remember when switching a model: **edit the json (both entries) AND add every new model id and provider id to `PATTERN` in `scripts/check-no-hardcoded-e2e-model.sh`.**

  **Deploy order for the MiniMax key** (it is staged on the app, not yet live): deploy the staged secret in an idle window (no machine holding `/tmp/runci.lock`) BEFORE copying the new `runci.sh` to the five machines — the new script fails fast without `MINIMAX_API_KEY` — then md5-check every machine and run one targeted `E2E_SPECS=` e2e before the full gate.

**Redeploying runci.sh** (after editing the repo file — every machine keeps using its cached copy, and `/cache/runci.sh` is deployed **per machine**, so a redeploy must reach each one; `ci-cluster.sh` md5-checks every machine it uses and refuses to dispatch on a mismatch):
```bash
# per machine — sftp, NOT a base64 pipe through the console (the console does not forward stdin):
fly ssh sftp put deploy/ci-worker/runci.sh /cache/runci.sh --app ci-omnipus-1 --machine <id>
fly ssh console --app ci-omnipus-1 --machine <id> -C 'chmod +x /cache/runci.sh && md5sum /cache/runci.sh'
# confirm each machine's md5 matches `md5 -q deploy/ci-worker/runci.sh` locally (or md5sum on Linux)
# NB: redeploying runci.sh alone is enough for a script-only change. For a Dockerfile change
# (e.g. new Playwright browser, new system dep), you must `fly deploy --app ci-omnipus-1` to
# rebuild the image — `runci.sh` lives at /usr/local/bin/runci.sh inside the image.
```

**⚠️ Each MACHINE is SHARED — runs on one machine are serialised by its mutex (`/tmp/runci.lock`).**
Every session can drive any machine in the app, and run state on a machine is keyed by shard
NAME, not by run, so two overlapping runs on the SAME machine corrupt each other three ways
(all observed 2026-07-26, when a `/home/dev/omnipus3` `e2e` run overlapped a
`/home/dev/omnipus` `all` run on `sendfile-fix`):

1. **`/cache/omnipus`** — both hard-reset the same checkout to different SHAs; the loser
   builds and tests the other run's code. The `HEAD:` line proves what was checked out **at
   start**, not that it survived.
2. **`/tmp/omnipus-ci`** — the gateway binary both e2e gates build to, rebuilt underneath a
   run that is already launching shards from it.
3. **`/tmp/omnipus-e2e-<shard>`** — each shard `rm -rf`s its `OMNIPUS_HOME` and seeds a
   FRESH master key. Doing that under the other run's live gateway produces
   `credentials: decryption failed — wrong master key?` → provider injection rejected →
   `POST /auth/login` 500 → the shard dies at onboarding. **This reads exactly like a code
   regression and is not one** — it cost a full misread of three LLM shards.

`runci.sh` now takes an exclusive `flock` on `/tmp/runci.lock` for the whole run: a second
invocation prints the holder, waits (up to 90 min), then runs automatically. So you no
longer need to pre-check — but if a verdict looks impossible, confirm your run wasn't
queued behind or overlapping another. Never kill another operator's run, and never
pattern-kill (self-kill risk, above). **Redeploying `/cache/runci.sh` while a run is in
flight still mutates the script underneath it** — the lock does not protect against that,
so hold redeploys until the worker is idle.

**CI cluster dispatcher (`ci-cluster.sh`).** `deploy/ci-worker/ci-cluster.sh <ref>` fans the
gates out across the app's machines — one tier per machine, concurrently — and owns the whole
scale-to-zero lifecycle: it starts only the machines the active tiers need, waits until each
is actually SSH-reachable, md5-verifies `/cache/runci.sh` against the repo copy on **every**
machine before dispatching anything (refuses on mismatch — tiers must not run different
script versions), dispatches one tier per machine with each gate's output captured to its own
log file, parses every log for the `RESULT` markers (never the SSH wrapper's exit code),
asserts every machine's `HEAD:` sha matches the requested ref, **collects every dispatched
gate's run log off its machine and verifies the copy (`fly ssh sftp get`; non-zero size +
the run's `HEAD:` line) BEFORE stopping anything — a machine whose evidence cannot be
secured is LEFT RUNNING and named in the summary with its hand-retrieval command (trap
8)**, and **stops every machine it started on every exit path — success, failure,
pre-flight refusal, and Ctrl-C**, but only after that machine's logs are verified local
(machines that were already running when it arrived are used but never stopped — another
session may own them). Tier→machine→gates is data at the top of the script (env: `CI_CLUSTER_APP`,
`CI_CLUSTER_GO_MACHINE`/`_NODE_`/`_XPLAT_`, or a whole-map `CI_CLUSTER_TIERS` override); the
dispatcher works with one, two, or three machines present. Full rationale, tier map, and the
performance-vs-shared-cpu sizing question: `docs/internal/architecture/ci-cluster-design.md`.

Two things to know before trusting a cluster run:

1. **`/cache/runci.sh` is deployed PER MACHINE.** A redeploy to one machine does not reach
   the others; the dispatcher's md5 pre-flight makes a stale machine a hard refusal (exit 2)
   rather than a silent mixed-version run. Use the sftp recipe in "Redeploying runci.sh"
   above — `fly ssh console -C` does not forward stdin, so piping a file through the console
   echoes the payload instead of writing it.
2. **Key slots.** All three OpenRouter keys (`OPENROUTER_API_KEY`, `_B`, `_C`) are set at
   app level (distinct since 2026-09-13), so every machine sees them and the e2e shard
   plan's `key_slot` spread works anywhere in the cluster. What key contention looks like is
   NOT 429s (zero logged on 2026-09-12) but **slow completions**: judge calls of ~80 s, a
   supervisor re-plan turn of 3 min, a goal test taking 5+ min in the matrix and 2 min when
   run alone. The tests with the tightest real-time windows lose the race first —
   `Conformance_t3b_TargetedRetryOnlyE2E` (4 judge rounds inside a 7-min window) failed in
   the matrix and passed in 8.8 min in isolation on the same commit, and the judge's own
   120 s call timeout tripped three times in one conformance-chat shard. Before reading such
   a failure as a regression, re-run the ONE spec with `E2E_SPECS=…` (no contention) and
   compare durations.

Detached runs (`nohup … > /cache/logs/ci-run.log &` over the console — never `/tmp`, which
dies with the machine, trap 8; each run is ALSO tee'd automatically to its own
`/cache/logs/<gate>@<ref>-<stamp>.log`) survive an SSH drop and a session restart; resume by
reading `/cache/logs/ci-run.log` and `ps -eo pid,etime,cmd | grep '[r]unci.sh'`. A second
`runci.sh` pid with the same argv and a younger `etime` is the shard
runner's forked subshell, not a duplicate run.

**Trap 6 — leftover `/cache/tmp/Test*` directories are post-shutdown writers.** Go's
`t.TempDir` removes a test's home dir at cleanup; a directory that still exists after the
run means something wrote into it AFTER the gateway reported stopped (the writer re-created
the path). Usually that is silent — the test passes and the residue accumulates — and
occasionally the write lands mid-`RemoveAll` and fails an otherwise green test with
`directory not empty`. Read the residue as the defect, not the failure as the flake:
`ls -d /cache/tmp/Test*/ | wc -l` should be 0 after a run, and
`find /cache/tmp/Test*/ -type f` names the file, hence the subsystem. On 2026-09-12 it was
130 dirs, all `cache/model_limits.json` (ADR-066 rung 4's fetch on a background context).

**Cost / lifecycle**: machines are stopped when idle (no public service; a stopped machine's `/cache` volume still bills — stopping saves compute, not storage). Prefer `deploy/ci-worker/ci-cluster.sh <ref>`, which starts and stops the machines it needs itself. For a manual single-machine run, if `fly machine status <id> --app ci-omnipus-1` shows `stopped`, run `fly machine start <id> --app ci-omnipus-1` once before invoking `runci.sh` — and remember to stop it again; the SSH console may auto-start a stopped machine, which leaves it running unattended. Watch each machine's persistent `/cache` volume for disk pressure — `fly ssh console --app ci-omnipus-1 --machine <id> -C 'df -h /cache'`.

**Non-root test user, disk pressure, machine ownership (2026-10-11).** Three worker defects found by the first full cluster run, fixed together:

1. **Tests ran as ROOT.** The Fly SSH shell is root, and ~44 tests induce a failure with file permissions (a read-only dir, an unreadable file) that root bypasses, so they could not pass here while passing on GitHub (they self-report `BLOCKED: runner bypasses ... permissions` / `tests must not run as root`). `runci.sh` now re-execs every gate except `e2e`/`all` (browsers, Xvfb, ports) as the `ci` user after the root-only prologue (lock, log tee, checkout, hygiene). The child inherits stdout and the held lock descriptor (`RUNCI_AS_CI=1` skips the prologue). `ci_prepare` creates the user and incrementally chowns the checkout and the caches (`find ! -user ci -exec chown`). A gate that still needs root belongs in the `e2e|all` arm of that `case`. Root's own `git` is told `safe.directory '*'` because the checkout is `ci`-owned after a run, and every run now does `git clean -fdx -e node_modules` after the checkout: `checkout -f` + `reset --hard` leave untracked files, so lock files written into the tree by OLD revisions' tests survived for ever and the gateway TestMain guard ("a test wrote into the package directory") blamed the current run for them (the earlier '.lock leak' was exactly this, in the persistent `/cache/omnipus` checkout).
2. **Disk pressure.** At or above 85% `/cache` use, `runci.sh` runs `go clean -cache` and clears `/cache/tmp/Test*` and logs it (`DISK PRESSURE: ...`). A full `/cache` fails gates with ENOSPC, which reads as a code failure.
3. **`python`.** The document-runtime probe runs `python -m ...`; the image had no `python` (exit 127). The Dockerfile installs `python3 python-is-python3` and `runci.sh` installs them at run time on machines on an older image.

**`ci-cluster.sh` machine ownership.** `preflight_machine` reads the state with `fly machine status <id>` (`State: ...`), because flyctl has no `--json` on that command: the old form always read an empty state, took every machine for one it had just started, and stopped it at exit - killing other sessions' runs. Now: only a machine **stopped on arrival** is started and claimed (and gets the `/tmp/ci-owner` marker); a started or starting machine is used but never claimed; an unreadable state is a pre-flight refusal. At exit a claimed machine is still left running if its owner marker names another dispatcher or a `runci.sh` is active on it. A tier whose machine dies mid-run (no `RESULT` line) fails the tier (`tier ... job exited 1`), never `exited 0`. `deploy/ci-worker/ci-cluster-selfcheck.sh` proves all of this against a fake `fly` (no machines, no cost); run it after any change to the dispatcher.

**Trap 7 — stopping a run: kill the exact pid, never a process group.** `ps -o pgid` can print `0` for a nohup'd `runci.sh`; `kill -TERM -0` then signals every process on the VM, including init, and the Fly machine stops (2026-09-14, observed on a since-destroyed worker app, recovered with `fly machine start <id> --app ci-omnipus-1`; `/cache` survived). Stop a superseded run with `kill -TERM <runci pid>` and, if its children linger, `pkill -TERM -P <runci pid>`. Note also that a GATE FAILURE in `go-build` does not end the run: the remaining gates still execute, so a superseded run holds the machine's lock for the full duration unless stopped.

**Trap 8 — logs in `/tmp` die with the machine; collect before stopping.** A Fly machine's root filesystem — `/tmp` included — is destroyed when the machine stops; only the mounted `/cache` volume survives. On 2026-09-16 three gates ran on three machines and all three failed with real defects (4 data races, 10 SPA test failures, 1 e2e shard); the dispatcher then stopped the machines, and every stack trace, failing test name and race report — all written to `/tmp` — was destroyed before anyone read one. Only the summary counts survived, in a terminal scrollback. Two fixes, both load-bearing since: `runci.sh` tee's each whole run to `/cache/logs/<gate>@<ref>-<stamp>.log` (newest 3 per gate kept, named by gate and ref — a stopped machine can still be interrogated), and `ci-cluster.sh` runs a collection phase before it stops ANY machine it started: `fly ssh sftp get` per gate log, verified non-zero size and carrying the run's `HEAD:` line. A machine whose evidence cannot be secured is LEFT RUNNING and named in the summary with its hand-retrieval command — a running machine costs money; destroyed evidence costs a night. The same rule applies to you: never stop a machine you have not collected from.

**Trap 9 — the WU-23 Landlock receipt tests cannot run on Fly (excluded explicitly, never silently).** Fly's Firecracker VMs run a kernel without usable Landlock (`Landlock not available. Using application-level enforcement. backend=fallback kernel_version=6.12.105-fly` in the worker log), so every WU-23 kernel-receipt test — the eight `TestWU23*…Landlock` tests in `pkg/sandbox/wu23_landlock_linux_test.go`, `wu23_agenthome_creation_linux_test.go`, `wu23_r1_runtime_inventory_linux_test.go` and `pkg/tools/wu23_god_spawns_linux_test.go` — failed here with `BLOCKED: real Landlock unavailable — D8 requires a non-skip Linux receipt`. That made the `go-test` and `go-race` gates permanently red: an instrument that cannot go green proves nothing and hides every OTHER real failure. Since 2026-10-18, `runci.sh`'s `run_gotest`/`run_gorace` pass `-skip '^TestWU23.*Landlock'` to **all four** of their `go test` invocations — the contended run AND the flake filter's isolated re-runs (without it there, a re-run of any package holding a receipt test fails on the BLOCKED fatal and stamps the package `REAL FAILURE (failed twice)`, silently undoing the exclusion). The skip is never silent: each gate prints `NOT RUN ON FLY: WU-23 Landlock receipt tests (no Landlock in Fly VMs; GitHub Linux CI is the authority, amendment §2.2 D8)` in its output, and `-skip` omits the matched tests from the go test output entirely (no `--- SKIP` line is printed — verified on go 1.27; without `-v` the log shows only the package's `ok` line). No `--- PASS` line therefore ever exists for them and no verdict in `runci.sh` can count them as a pass (the only pass-counting anywhere is `records-no-sqlite`'s floor, a different gate whose tests do not match the pattern) — the NOT RUN ON FLY line is the log's only marker that these tests were left out. The LEFT-anchored pattern (WU-23 prefix + "Landlock" anywhere in the name — a right anchor `…Landlock$` would be WRONG: it misses the six `TestWU23_Landlock*` names, which do not end in "Landlock") matches exactly those eight receipt tests, verified against the full repo test inventory — the OTHER 14 Landlock-named tests (`TestLandlock_*`, `TestLandlockRightsForABI_*`, `TestAccessToLandlockRights_*`, `TestSandboxBackend_LandlockFallbackChain`, …) do not start with `TestWU23`, do not match, and do not affect this gate. Coverage honesty: four of them are kernel-dependent subprocess tests that SELF-SKIP on Fly's fallback backend (`TestLandlock_ApplySubprocess`, `TestLandlock_BindAllowedSubprocess`, `TestLandlock_BindBlockedSubprocess`, `TestLandlock_WorkspaceReroot_StaysInsideBootGrant` — `pkg/sandbox/backend_linux_subprocess_test.go` and `pkg/sandbox/workspace_reroot_subprocess_test.go` skip with `Landlock backend not available (backend=…)` whenever the backend is not Landlock), so a Fly green covers less Landlock subprocess confinement than those names suggest; they do run on any kernel where Landlock exists. GitHub's Linux runners DO provide Landlock and `pr.yml` never invokes `runci.sh`, so GitHub CI remains the receipt authority (amendment D8: the Fly cluster is not accepted as kernel evidence — `coordination/designs/L1-AMENDMENTS-20261013.md` §2.2 D8, outside this repo). Failure mode to keep honest: a NEW or renamed receipt test whose name does not mention `Landlock` at all is NOT matched by the pattern, fails here with the BLOCKED message, and turns the gate red — that is the intended visible failure; fix the pattern or the name consciously, never by broadening it blindly.

**Trap 10 — a dead remote session must end in a verdict, never a silent hang (the 3-hour stall).** On 2026-10-18 the session behind a dispatched lint gate was torn down remotely mid-write (every remote process died at 13:59:26Z, 3m20s into the gate; the RUNLOG froze mid-line at 113507 bytes with no RESULT; dmesg had zero OOM traces, flyd logged no event — the killer was session-level and the guest keeps no trace of it). The local `fly ssh console` sat on a half-open flow forever, and the then-synchronous `ci-cluster.sh::dispatch_tier` waited on it ~3 hours with no verdict — an instrument that cannot return proves nothing. Since 2026-10-19: every gate's console runs under a **liveness watchdog** — the tier re-checks verdict-in-log every second and probes the remote gate process (`sh -c "pgrep -f '/cache/[r]unci[.]sh <ref> <gate> <attempt>'; echo PGREP_RC=$?"` — ONE quoted pattern bound to a per-invocation attempt id that the dispatcher passes to `runci.sh` as its third argument, so a co-tenant's run of even the same gate and ref never makes a dead gate look alive; the `PGREP_RC` sentinel, not flyctl's exit status, tells a clean no-match from a failed probe) once per `CI_CLUSTER_WATCH_INTERVAL` (default 30s); the probe, the recovery transfer and the reaping of the killed console are all bounded (`CI_CLUSTER_CONTROL_TIMEOUT` 20s, `CI_CLUSTER_REAP_GRACE` 5s), separately from healthy gate runtime; after `CI_CLUSTER_DEAD_STRIKES` (default 3) consecutive not-alive probes (`gone`, `unreachable` or `timeout`) the console is terminated and either the verdict is **recovered from the remote RUNLOG that THIS attempt announced** (only if the fetched copy carries this attempt's `ATTEMPT:` line and this run's HEAD; there is no 'newest log of the gate' fallback, so an older green run of the same commit is never adopted) or the tier ends with an explicit non-zero **STALLED/DIED** verdict naming the gate, the machine and the last log line — then evidence is collected and machines are stopped exactly as on any failure. Liveness, not a timer: a healthy `go-race` (~25 min) probes alive on every cycle and is never killed. `runci.sh` adds HUP/INT/TERM traps that write a `RUNCI: KILLED by signal …` trailer and exit 129/130/143 (a SIGKILL cannot be trapped — the watchdog is the guarantee for that shape); a trailer yields `FAIL:killed-by-signal`, never a STALLED stamp over it. Verdicts: `FAIL:stalled`, `FAIL:killed-by-signal`, `FAIL:no-result-line` (legacy shape, same recovery logic). Related, easy to rediscover the hard way: `fly ssh console -C` splits its command into argv **without a shell** — pipes, redirects and globs in a bare `-C` command never execute (the dispatcher's owner-marker write has always wrapped in `sh -c`; its run-log fallback `ls` was silently dead until 2026-10-19 for exactly this reason). The selfcheck (`ci-cluster-selfcheck.sh`) proves the watchdog end to end against the fake `fly`: cases 8 (half-open hang: probed, terminated by the dispatcher, STALLED/DIED, exit 1), 9 (transport-only drop → this attempt's verdict RECOVERED, PASS), 10 (healthy slow gate probed alive and survives — liveness, not an idle timer), 11-12 (the REAL `runci.sh` traps run in an isolated child, and their trailer classified as `FAIL:killed-by-signal`), 13-14 (an old same-HEAD PASS or another attempt's log is never adopted), 15 (a failed probe is not a clean no-match), 16-17 (a hung probe, a TERM-ignoring console and a hung transfer are bounded), 18 (the ACTUAL `runci.sh`, path-relocated and executed with a stubbed `git`, writes the KILLED trailer and exits 129/130/143 on HUP/INT/TERM, so a runtime `trap - HUP INT TERM` is caught), 19 (run-log names are unique per invocation: same-second runs never share a file), 20 (a log holding more than one `ATTEMPT:` identity is never adopted or collected); `scripts/check-ci-cluster-dispatcher.test.sh` mutants (watchdog disabled, traps removed, traps reset at run time, shared log name, mixed-attempt acceptance) prove the cases bite. The runner names its log `<gate>@<ref>-<utc-stamp>-<attempt>-<pid>.log` and creates it with noclobber (never `tee -a`); the dispatcher rejects any log with more than one `ATTEMPT:` identity; run it after any dispatcher change.
