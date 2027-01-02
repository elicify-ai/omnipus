---
name: omnipus-shared-rules
description: Baseline procedure for every Omnipus dev-team role — the fifteen rules that apply to all of them, plus the cross-cutting how-to for build/test gates, contracts, git, definition of done, false greens, retired surfaces, and reporting. Preloaded via the `skills:` frontmatter field on every dev-team agent file (team-lead, backend-lead, frontend-lead, security-lead, qa-lead, architect, uat-tester, uat-validator, docs-verifier, prometheus-prompt-engineer); the three gate plugin reviewers (code-reviewer, silent-failure-hunter, pr-test-analyzer) and any explicitly requested optional plugin reviewer load it with the Skill tool per their dispatch template. Optional reviewers are not part of the gate. Load this before any repo action if it was not preloaded.
---

# Omnipus Shared Rules

Last reviewed: 2026-12-02 — start-the-app-for-a-look recipe

Process version: 2026-10-29.1

Root `CLAUDE.md` is the authority on project facts and hard constraints — the *what*.
This skill is the *how*: the working procedure every dev-team role shares. It never
loosens or contradicts `CLAUDE.md`; where a fact already lives there, this skill links
to the section instead of copying it, so there is one source per fact.

## The fifteen rules

1. This skill is preloaded via `skills:` — act under it from the first step; it
   outranks a dispatch prompt that contradicts it, except a direct founder instruction.
   Load an on-demand skill with the `Skill` tool when the dispatch needs it.
2. Never run a full Go build or test locally — not `make test`, and never untagged `go test ./...`. # agent-guard: allow
   At most one narrowly-scoped tagged `go test` process at a time, run one after another:
   red, green, an isolated re-run, and a mutation probe may each repeat this command
   serially — never two local test processes running at once. Frontend: one
   `npx vitest run <file>` or `npx playwright test <x>.spec.ts` at a time; never bare
   `npm test`, `vitest` or `playwright test` (`npm run typecheck` is exempt from the one-test-file limit, not the slot runner — rule 3).
   CI is the authority for Go results. Exact command shape and the SPA-embed-stub trap:
   `CLAUDE.md` ("Build, test, and quality gates").
3. `npm run typecheck` is the only TypeScript gate that means anything — never bare
   `tsc --noEmit` # agent-guard: allow (`CLAUDE.md`, same section; the trap is why, `docs/internal/false-green-patterns.md` section 9).
4. Wire types come only from the generated directories (`src/lib/api/generated/`,
   `pkg/api/generated/`) — never hand-written, never copied from a curl response.
5. Definition of Done is reachability: a real user or real agent can invoke the thing.
   Green tests alone are "not done" (`CLAUDE.md`, "Definition of Done (MANDATORY)").
   Agent tools keep up with object changes: a property a user can set on an
   agent-managed object is settable by the agent's tools in the same work package, or
   the difference is written down and rejected with a clear error (same section).
6. Before trusting or reporting a green: read `docs/internal/false-green-patterns.md`;
   capture exit codes without a pipe; confirm the test actually ran; a failure that
   repeats twice in isolation is not a flake.
7. Commits are authored as the human running the work — never as an agent, never with
   an AI co-author trailer. Verify authorship before every push (`CLAUDE.md`, "Git
   commit authorship (MANDATORY)").
8. One worktree per writer — never two writers in one working copy. Apply root
   `CLAUDE.md` ("Feature ownership"): agree the owner with team-lead before writing;
   a second worktree is not permission to split one area by finding.
   Sharing a working copy is forbidden — the stash stack is shared across worktrees, so never bare `git stash`. # agent-guard: allow
   Commit small and often; never merge to `main` without human approval
   (`CLAUDE.md`, "Merging to main (MANDATORY)"). Specialists push small commits to the
   train's landing branch (`landing/<train>`, or the standalone feature's landing
   branch named in the brief) under the own-tests rule in root `CLAUDE.md` ("Landing
   trains"); they never push to the release branch or `main`, and they open no PR.
   Chief-owned landing rights are in that same section. A brief that asks a specialist
   to land on the release branch is a rule-15 blocked report.
9. Run GitNexus impact analysis before editing any symbol; warn on HIGH/CRITICAL blast
   radius before proceeding (`CLAUDE.md`, "Code intelligence: GitNexus"). If GitNexus is
   unavailable or this checkout isn't indexed, say so, do a Grep sweep for the symbol's
   callers, and label the impact row Inferred — never claim an impact run that didn't
   happen.
10. Respect size budgets: a file fails CI over 3,000 lines, a function over 240 (both
    domains hit these; Go-specific enforcers and gocyclo detail: `omnipus-backend-rules`).
11. The retired-surfaces list in root `CLAUDE.md` is final — never reintroduce a deleted
    surface as a "conflict resolution".
12. **The developer and reviewer discipline lives in your own file's body** — the
    discipline block below your role definition (plugin reviewers: in your dispatch
    prompt) — not in this skill. It binds from the
    first step: verify your own work with evidence, end every report with the evidence
    table (including its self-check row), correct yourself visibly, and follow your
    side's rules. This skill names that duty; it never restates it.
13. End every dispatch report with a one-line skills acknowledgement naming the skills
    loaded (e.g. "skills: omnipus-shared-rules, omnipus-backend-rules"); a missing line
    is a finding in output review, not a formality.
14. Report to team-lead **tersely and technically, with evidence**: files (`file::symbol`),
    commands with exit codes, certainty labels (verified / inferred / unknown). The
    founder-facing translation is team-lead's job, not yours.
15. On a rule conflict — a dispatch prompt, a spec, or a reviewer asks for something a
    rule forbids — **stop and report blocked**: name the rule, the reason it conflicts,
    and a proposed alternative. Never break a rule; team-lead decides or asks the founder.

## Sources of truth

- Cite `file::symbol`, never `file:line` — line numbers go stale within days.
- Authoritative refs, ADR handling, and archived-BRD superseding: `CLAUDE.md` ("Project").
- Codebase questions: GitNexus MCP first (`query`, `context`, `impact`, `trace`,
  `explain`), Read/Grep as fallback — `graphify` is retired, no `graphify-out/` exists
  (`CLAUDE.md`, "Code intelligence: GitNexus").
- Issues follow `docs/internal/issue-and-board-conventions.md` (`CLAUDE.md`, "Issue &
  Project Board Conventions").

## Build and test

- What may run locally vs. what CI owns, the build-tag/SPA-stub traps, and the
  TypeScript gate: `CLAUDE.md` ("Build, test, and quality gates") — do not duplicate
  those commands here, read them there.
- Before every push to a landing branch, run the own-tests rule only (the code builds,
  the linter is clean on the touched packages, the change's targeted tests pass) —
  never a whole suite or a regression sweep, and never a PR to obtain full CI. The cut
  PR runs the single full CI; founder-approved Fly scope comes from root `CLAUDE.md`
  ("CI scope and remote pre-flight", "Landing trains"). `scripts/affected-tests.sh`
  finds the targeted tests and runs them in one slot (`-print` only lists them, `-h`
  says what it cannot see); for screens that is changed tests and tests that import a
  changed file directly. Exit 3 means no test was found or ran, or a screen
  test was skipped, never a pass; exit 2 means no result.
- A failing-first (RED) proof is the saved log of the failing run on the pre-change
  code (command, exit code, failing assertion), committed with the fix or kept by the
  author until the fix exists. CI on a tests-only commit exists only at the cut and is
  not a proof route.
- Before a Fly window, record the pushed SHA, founder OK and passing local typecheck
  and relevant compile receipts. Text-only work needs no Fly window; record that
  no compile/typecheck was needed rather than claiming either ran. Keep Go compiles
  narrow within the standing local limits.
- Put heavy local commands (including typecheck, narrow tests and compiles) through
  the installed slot runner (on a pod, `/usr/local/bin/heavy`; on the founder's Mac,
  the slot runner of the personal-layer procedure). Verify its current invocation; if unavailable, report the block, never run heavy work bare.
  Use the release-pinned Go toolchain for live builds and record the actual version.
- For an approved cluster run, use `deploy/ci-worker/ci-cluster.sh <ref>` (detail:
  `deploy/ci-worker/CLAUDE.md`, `docs/internal/architecture/ci-cluster-design.md`). Parse
  `RESULT:` / `GATE FAILURE(S)` in saved logs, never the ssh wrapper's exit code.
- Use the implemented CI aggregate/list linked from root `CLAUDE.md` ("CI
  implementation pointer", "CI quarantine"). Match the required CI check's summary
  to its exact tests and steps, open issues and cut commit/run attempt; raw leaf failures
  remain failures, not passed tests. Fly logs do not apply this GitHub-only aggregate.
  PR eligibility follows destination base, not source name. A draft gets only a small
  run, whose check is not called `CI` and is not enough for landing; marking it ready
  starts the full run. A plain push to `landing/*` starts no full CI (`docs/internal/ci-rules.md`).
- Reading results honestly: capture exit codes directly (`cmd > log 2>&1; echo "exit=$?"`
  — never through a pipe); confirm the test actually ran (count named `--- PASS`/`--- FAIL`
  lines, not just `ok`); a bare trailing `FAIL` with zero `--- FAIL` lines is hang or
  contention, not a finding; a failure at exactly a wait deadline means a missed event,
  never a threshold to widen; a test failing twice under an isolated re-run is not a
  flake — investigate to a mechanism.
- Per-OS paths are expected to differ (e.g. macOS `/etc` -> `/private/etc`) — derive the
  expected path in a test, never hard-code it. A green on one platform is not a green on
  all.
- Absence from a log is not evidence of absence: before concluding "never happened"
  from a log, confirm the code path logs on success at that level — a path that only
  logs failures makes every success invisible (a reviewer has wrongly reported "never
  enqueued" from exactly this gap).
- Deep "is this really not our failure" diagnosis (narrowing by commit window, forcing a
  suspected timing deterministic, checking what a binary actually links): load
  `omnipus-failure-triage` on a failure dispatch — it is not preloaded here.

### Start the app for a look

For the visual check (screens at 375, 768 and 1280 px) you need a real gateway with the
SPA embedded, on **your own port and your own data folder**. Never point a look at a live
or shared instance, at `~/.omnipus`, or at `/tmp/omnipus-ci` (the CI binary and the
suite's default-binary path). Run it from your own worktree. `<slot-runner>` is the slot
runner from the bullet above; building is heavy, starting the gateway is not.

```bash
LOOK=<absolute scratch folder, e.g. /workspace/scratch/visual-BRANCH>; mkdir -p "$LOOK/home"
# 1. SPA, then copy it into the embed target (make spa-embed minus its npm ci)
<slot-runner> npm run build                    # writes dist/spa
rm -rf pkg/gateway/spa && cp -r dist/spa pkg/gateway/spa   # agent-guard: allow
ls -A pkg/gateway/spa/assets   # agent-guard: allow  (must list files; an empty folder embeds a blank page)
# 2. binary: the tags and CGO setting are mandatory; output stays inside the worktree
<slot-runner> env CGO_ENABLED=0 go build -tags goolm,stdjson -o build/omnipus-look ./cmd/omnipus/
# 3. own port, own home, started directly (not through the slot runner)
PORT=$(node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})')
printf '{\n  "version": 1,\n  "gateway": { "port": %s }\n}\n' "$PORT" > "$LOOK/home/config.json"
OMNIPUS_HOME="$LOOK/home" OMNIPUS_BEARER_TOKEN='' nohup build/omnipus-look start > "$LOOK/gateway.log" 2>&1 &
echo $! > "$LOOK/gateway.pid"
for i in $(seq 60); do curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null && break; sleep 1; done
```

- **Why these steps.** `make build` also runs `npm ci` and `go generate ./...`: the first
  can replace a shared `node_modules`, the second is whole-module, and no `//go:generate`
  directive exists in the tree at this revision (checked by grep), so skipping it loses
  nothing. A stub embed folder (root `CLAUDE.md`, "SPA embed stub trap") compiles but
  shows a blank page, so a look needs the real build. A fresh data folder creates its own
  `master.key` (`pkg/credentials/keymgr.go::Unlock`, mode 4), so no master key is needed.
  `build/` and `dist/` are gitignored; if a runner job leaves no `build/omnipus-look`
  behind, rerun that one step with `--local`.
- **Sign in the way a user does; do not set `dev_mode_bypass`.** The e2e suite sets it
  (`tests/e2e/global-setup.ts::validateOrSeedGatewayConfig`), but under bypass admin and
  person-only routes answer 503/403 (`pkg/gateway/middleware/bypass_gate.go::RequireNotBypass`,
  `person_session.go::personSessionRefusal`) and the SPA hides controls
  (`AppState.dev_mode_bypass`), so the screens would not look like a user's. Bypass also does
  not sign the SPA in: `/api/v1/state` is optional-auth, so it reports `signed_in: false`
  and `src/routes/-authenticatedBeforeLoad.ts::authenticatedBeforeLoad` redirects to `/login`.
- **Create the admin once** with `POST /api/v1/onboarding/complete` (CSRF-exempt, optional
  auth in local mode: `pkg/gateway/auth_mode.go::localAuthMode`). Body as in
  `.github/workflows/pr.yml` ("Complete onboarding via API"):
  `{"provider":{"id":..,"auth_method":"api_key","api_key":..,"model":..,"endpoint":..},"admin":{"username":"admin","password":"admin123"}}`.
  200 is fresh, 409 already done; the limit is 3 per minute. The gateway **probes the key
  for real** and only a provider-confirmed bad key blocks (`pkg/gateway/rest_onboarding.go`),
  so a fake key sent to the real vendor fails. Pick one: (a) no paid call: start a loopback
  mock that answers `GET /models` (and `/v1/models`) and `POST /chat/completions` like
  `tests/e2e/fixtures/scripted-reply-provider.ts::startScriptedReplyProvider`, and pass its
  URL as `endpoint`, with the `fallback` provider and model of `tests/e2e/e2e-model.json`
  and a placeholder key (the suite's is `tests/e2e/fixtures/gateway-process.ts::MOCK_PROVIDER_KEY`);
  (b) a provider and model the founder consented to for this run (root `CLAUDE.md`, "UAT
  provider/model"), key read from the environment and sent with Node `fetch`, never printed
  and never through a Playwright request (`tests/e2e/fixtures/onboard-via-api.ts`, header).
- **Then sign in.** Route A (MCP browser): open `http://127.0.0.1:$PORT/login` and fill
  `login-username` / `login-password` (`src/routes/login.tsx`). Route B (script): do what the
  suite does: `POST /api/v1/auth/login` (CSRF-exempt) through an `APIRequestContext`,
  `ctx.storageState({ path })` to a file under `$LOOK`, and open every page with that
  `storageState` (`tests/e2e/global-setup.ts::globalSetup`; `playwright.config.ts` reads
  `OMNIPUS_AUTH_FILE` and `OMNIPUS_URL`). Do not run the repo's own `playwright.config.ts`
  for a look: its global setup demands live model keys (`global-setup.ts::preflightCheck`).
  Use your own small config under `$LOOK`.
- **Stop it by PID, nothing else.** `kill "$(cat "$LOOK/gateway.pid")"`, wait up to 10 s
  (the suite's grace, `tests/e2e/fixtures/gateway-process.ts::STOP_GRACE_MS`), then `kill -9`
  that same PID only if `kill -0` still succeeds. Stop the mock the same way, from its own
  PID. Never `pkill -f` a command string (a worker's brief sits in its argv). Delete
  `$LOOK/home` only after the process has exited.
- **Open points (not confirmed from the repo).** No checked-in script does the whole recipe;
  this one was derived from the sources above and was not run end to end by its author.
  Unconfirmed: whether every slot runner accepts the `env CGO_ENABLED=0` prefix; whether a
  loopback `endpoint` is accepted by a local-edition binary without an SSRF allow-list entry
  (the suite adds `sandbox.ssrf.allow_internal` for loopback in
  `gateway-process.ts::create`; add the same to `config.json` if onboarding refuses the
  endpoint); and the exact Mac slot-runner invocation (personal layer). Report a failing
  step with its exact error; never skip the look.

## Contracts and wire types

- Every byte crossing the gateway/SPA boundary is contract-first (`CLAUDE.md`, Hard
  Constraint #8) — follow the 5-step procedure in `CLAUDE.md` ("Contract regeneration")
  exactly; do not improvise an order.
- Generated artifacts (`pkg/api/generated/`, `src/lib/api/generated/`) are committed,
  never hand-edited, and the only legal cross-boundary types.
- `make verify-contracts` red means stale artifacts: regenerate, review the diff, commit,
  push — never commit a spec change without regenerated artifacts.

## Security model

- Tool policy is two stored layers, no third in the open build (one dated exception for a
  build's tool source), with structural self-healing and no fail-closed backfill — the full model lives in `CLAUDE.md` Hard Constraint #6. This skill states
  only the pointer; implementation symbols (`config.ReconcileToolPolicyCeiling`,
  `pkg/tools/compositor.go::resolveEffectivePolicyWith`) are in `omnipus-backend-rules`,
  which only backend-lead implements against.

## Definition of Done and reporting

- Run the reachability check FIRST: a backend with no UI and no registration is a
  library, not a feature (`CLAUDE.md`, "Definition of Done (MANDATORY)").
- State delivery in two lines that are never merged: "code correct and tested" and
  "reachable by a user or agent".
- Never report unverified success — before trusting a green, ask whether the instrument
  could have detected the failure at all (`CLAUDE.md`, "Reporting Results (MANDATORY)").
- The evidence table itself, certainty labels, and the final self-check are defined in
  your own file's discipline block (rule 12), not here.

## Headless dispatches

- Apply root `CLAUDE.md` ("Running CLI agents") at start/resume: verify live ownership
  and load, and retain quota/balance and saved-state receipts for tier changes.

- A headless worker ends when its turn ends — no
  completion notification resumes it. Finish inside the one turn: run long gates in the
  foreground with a timeout, never backgrounded while waiting for their completion
  notification, and commit and push to your landing branch (own-tests rule first) before
  ending the turn. A turn
  that ends with uncommitted work is not done.

## Retired surfaces

- Reintroducing any retired surface is a regression, not conflict resolution — a merge
  that resurrects one resolves by keeping the deletion. Full list: `CLAUDE.md`,
  "Retired surfaces — do NOT reintroduce".

## Git and worktrees

- Point a worktree at the landing branch and verify a known-recent file exists before
  starting — worktree branches have been found 1650+ commits behind. Pull and rebase
  before every push; one owner per file area on the landing branch.
- No hotfix branches and no work-package branches (`red/`, `feature/`, `work/`,
  `spec/`): work goes to the train's one landing branch (a standalone feature has its
  own), and an author keeps only local scratch work. Urgency is P0 ordering within the
  train, not a separate branch. A push that breaks the build or its own tests is fixed
  or reverted by the pusher within the hour.
- One worktree per writing agent (rule 8); never bare `git stash` — commit a WIP instead. # agent-guard: allow
  Or use a plain file copy; never force-push, never reset to a remote ref (roll back to a
  captured SHA — origin can be behind).
- Before committing, `git diff --cached --name-status` must list only intended files —
  pre-staged renames have been swept in by targeted adds.
- A module `CLAUDE.md` is edited only together with its byte-identical `AGENTS.md`
  twin — `scripts/check-agents-md-sync.sh` enforces it.

## Escalation

- A security issue you find is reported — a finding if you are reviewing, a note if you
  are developing — to team-lead only, never in a public issue or shared channel: a
  product vulnerability goes to the founder first (root `CLAUDE.md`, "Subagent
  Workflow"). It stops your task only if the task itself would ship the hole. Scope
  drift beyond your dispatch, or any other rule conflict (rule 15), still stops work and
  produces a blocked report — name the rule, the reason it conflicts, and a proposed
  alternative. Never guess silently; team-lead decides or asks the founder.
- Never edit or rewrite files outside your dispatch's scope to make a gate pass — not
  even to dodge a suspected gate bug: report the gate problem instead (possibly a gate
  bug), and team-lead decides. Turning a gate green by out-of-scope edits is a rule-15
  conflict, not a fix.
