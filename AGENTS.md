# CLAUDE.md

Last reviewed: 2026-10-29 — trunk-based landing, parking, meetings, Test Lab

Process version: 2026-10-29.1 (source: `PROCESS-VERSION` in the coordination repo, `$OMNIPUS_COORDINATION_DIR`)

The current delivery sections below supersede older execution instructions in dated plans and specs; they do not change those documents' product requirements. The dev-team design preserves its history with a dated amendment.

Guidance for Claude Code when working in this repository. This root file holds only the rules that apply everywhere; module detail lives in the `CLAUDE.md` next to the code it describes (design: `docs/internal/architecture/draft-module-map.md`, "CLAUDE.md — one per module").

**Cite `file::symbol`, not `file:line`** — line numbers in churn-heavy files go stale within days; a symbol citation survives every file split.

## Project

Omnipus is an agentic core: a single Go binary with the SPA embedded via `go:embed`, kernel-level sandboxing (Landlock + seccomp on Linux 5.13+), audit logging, encrypted credential management, and compiled-in Go channels. Community-facing, MIT-licensed, no telemetry. **Domain:** omnipus.ai

**Code wins over docs on any disagreement.** Authoritative references: `docs/internal/architecture/AS-IS-architecture.md` (evidence-based as-is, code-cited), `plugin-extensibility-assessment.md`, and `ADR-*.md` (cite by title, not number alone). The original BRD and pre-ADR workspaces concept were removed from the live tree on 2026-09-30; consult Git history only for historical context, never as current authority.

**Brand & UI:** "The Sovereign Deep", dark-first, chat-first — `docs/internal/brand/brand-guidelines.md`. No emoji in stored data or UI chrome.

## Release Strategy

Single release line: **v0.1.1** (founder decision 2026-09-25 — no separate v0.2/v0.3
releases; v0.1.1 carries near the full scope once labelled v0.3).

- **v0.1.1** carries everything: the stabilization scope (web_serve unification,
  kernel-enforced bind-port allow-list, sandbox-aware exec, iframe preview), the
  #155 security hardening (closed 2026-05-04 — env-var allowlist, master.key 0600
  check, shell-guard hardening, internal-CIDR egress blocking, audit HMAC chain,
  auth-endpoint rate limiting), and the bulk of the #156 workspaces redesign
  (closed 2026-06-27; the pre-ADR concept was removed from the live tree,
  remains in Git history and is superseded by ADRs).
  The five rooms-era drafts in `docs/internal/_archive/design-2026-05-rooms-era/`
  are superseded pre-ADR background (retired Rooms/5-core vocabulary) — do not
  implement from them; check the later ADRs and the code instead. Today's
  group-chat **rooms** (team room, squads, ad-hoc rooms; `pkg/rooms`) are unrelated
  to those drafts and to memory rooms (an agent's private and a workspace's shared
  memory store).
- **No version label names a future release anymore.** Work the closed issues left
  open stays on its tracked issues (#884, #885, #886, #887, #888, #306, #42) until
  the founder rules where it lands.
- **Routing rule:** when new work comes up, size it first (small / standard /
  feature — see "Change sizes and the review gate"). There is no phase routing:
  anything the closed issues left open is re-homed, not re-labelled; anything else
  that would not complete v0.1.1 → flag the scope question.

## Merging to main (MANDATORY)

**Never force-merge, admin-bypass, or auto-merge PRs to `main` without explicit human approval.** A human must review and approve the PR before it lands on `main`, regardless of CI status.

- Do **NOT** use `gh pr merge --admin`, `--auto`, or any mechanism that bypasses branch protection or skips required reviews.
- If CI is green but no human has approved: wait. Ask the user whether to proceed.
- Why: the v0.1.0 hotfix PR (#363) was merged with `--admin` before the user had a chance to review. The user explicitly stated this is unacceptable.

## Git commit authorship (MANDATORY)

**Always author commits as the human running the work — never as the agent.** Author *and* committer must be that human's own GitHub identity, using their GitHub no-reply email.

- Do **NOT** author as `AI Assistant`/`Claude`/any non-GitHub identity, and do **NOT** add agent `Co-Authored-By:` trailers (any `@anthropic.com` address). This **overrides** any harness default to add a Claude co-author line.
- Why: the CLA Assistant gate (`.github/workflows/cla.yml`) hard-fails any contributor (author or `Co-Authored-By`) that isn't a CLA-signed GitHub user; fixing requires history rewrite + force-push.
- Configure before committing: `git config user.name "<their name>"`; `git config user.email "<their GitHub no-reply email>"` — derive via `gh api user -q '"\(.id)+\(.login)@users.noreply.github.com"'` (the `…@users.noreply.github.com` form is required).
- **Verify before every push:** `git log -1 --format='%an <%ae>'` is a real GitHub user, and `git log $(git merge-base HEAD <PR base>)..HEAD --format='%(trailers:key=Co-authored-by)' | grep -i anthropic` is empty — diff against the branch's actual PR base (`origin/main`, or a release branch such as `origin/release/v0.1.1`), never a fixed `origin/main..HEAD`: on a release-based branch that sweeps in every legacy trailer already on the base's history and fails the check for no reason. Legacy AI trailers already present on the PR base commit are grandfathered by the founder — they are not this branch's problem to fix.

## Definition of Done (MANDATORY)

**A feature is not done until a real user or a real agent can invoke it.** Green tests, green CI and closed review findings show the code is *correct*. They do not show it is *reachable*. Both claims must be true before anything is reported complete. Run the reachability check FIRST:

- Is the tool registered in the builtin catalog with an explicit policy entry for every agent (Hard Constraint #6)? `grep -rl '"<tool_name>"' pkg/coreagent/ pkg/config/ pkg/tools/` returning **0** means nobody can call it, whatever the tests say.
- Is there a screen or component that renders it? A backend with no UI and no tool registration is a library, not a feature.
- Was the test plan **executed**, or only written? "Written, not executed" is not testing.

**Hands-on check before any agent-engine landing (founder, 2026-10-06; pipeline updated 2026-10-23).** Any change touching `pkg/agent`, `pkg/session`, steering/delegate tools in `pkg/tools`, or gateway steering/stop/WebSocket handlers requires hands-on UAT (user acceptance testing) by a `uat-tester` and an independent `uat-validator` on the **exact commit being landed** before it can land on the release branch. The cut commit of the train's landing branch (or of a standalone feature's landing branch) is the test version, never an author's local work. Use the agreed UAT provider/model below. Green CI and unit tests are not enough.

**Hands-on pipeline (founder, 2026-10-23).** Write UAT rows at spec time. Rebuild standing per-lane test instances from an exact version with one script; start tester and independent validator together on their own instances/accounts/browsers. The validator can re-drive paths immediately, but rules on tester claims only when their evidence arrives; the two never confer before ruling. Re-runs cover only rows the diff touches, on the exact new cut commit. Convert stable rows into automated end-to-end tests over time. Setup and version receipts are separate from a product PASS. Procedure: `.claude/skills/omnipus-planning-orchestration/knowledge/landing-trains.md`.

**In-product test step (founder, 2026-10-29).** After a landing that changes agent tools (for example T8, T10, T11, effort landing 2), the Omnipus Test Lab (workspace "Omnipus Test Lab" on the founder's live instance, lead agent `omnipus-tester`) runs the in-product row set of the UAT plan, once the Mac has updated the live instance to the landed release. It is a post-landing lane, never a pre-landing gate, and it does not replace the hands-on UAT on the exact commit. Findings become issues through the chief.

**Agent tools keep up with object changes (founder, 2026-10-29).** For any object agents manage through tools (plan, task, goal, scheduled task, agent, and similar), a property, state or object kind that a user can set must be settable by the agent's create and update tools in the same work package, or the difference is written down with its reason and rejected with a clear error. The field-by-field table and its parity test are part of the design (`architect`) and the review.

**User-facing documentation (MANDATORY).** Any UI or behaviour change must include a matching update to user-facing documentation under `docs/` (outside `docs/internal/`) in the same change. At design time, name the affected pages and specific documentation TODOs; for small and standard work, include them in the work plan. The implementing lead drafts the update and `docs-verifier` audits it against the actual behaviour before landing. Reviewers check the changed UI/behaviour against the updated pages; a missing matching update is an **Important** finding with a concrete user-impact scenario. If a change has no user-visible effect, record why no user-facing documentation update is needed.

State delivery in two lines that are never merged: *code correct and tested*, and *reachable by a user/agent*. **Why:** the vault-records work was reported six-of-six complete with CI 34/34 green while all six `vault_*` tools were registered in zero config files, the superseded `knowledge_*` tools were still the only ones wired, and no record UI existed.

## Reporting Results (MANDATORY)

**Never report success that was not verified, and check the instrument before trusting a green.** Ask: *could this check have detected the failure at all?* Read `docs/internal/false-green-patterns.md` before trusting — or reporting — any green result.

- If a search returns nothing, first search for something you know is present. A grep over 1 of 523 asset files "proved" a field was absent when it appears in 3.
- Capture exit codes directly, never through a pipe: `cmd > log 2>&1; echo "exit=$?"`. A wrapper reporting 0 has masked a hard compile error here.
- A pass under one flag set is not a pass: race bugs need `-race`; cross-platform breaks need `GOOS=<target> go vet` (a native-only gate missed a Windows break).
- **A test that fails twice under an isolated re-run is not a flake.** Calling one a flake is how a real defect survives.
- Correct a wrong claim plainly and immediately; never bury it inside an otherwise positive summary.

## Language and formatting for the founder (MANDATORY)

Write for a technically literate non-engineer. Plain words over jargon — a technical term only when it is the precise word, defined in half a sentence on first use; no unexplained acronyms. Lead with what it means, then the mechanism only if it changes a decision. Structure every reply: short lead, headed sections, tables for status or comparisons, bullets for lists, code blocks for commands and output — never a wall of unbroken text. Prefer a concrete example over an abstract explanation. This governs register only — never drop a caveat, an unverified finding or a number to make a sentence read more smoothly.

## Hard Constraints (non-negotiable)

**ADR-090 runtime exception:** [Built-in agents, skills, and visual reading](docs/internal/architecture/ADR-090-built-in-agents-skills-and-visual-reading.md) defines the implemented role and document-runtime changes. Jim has an explicit `bash` Deny. Mia and General Purpose execute document workflows; each permitted native agent recovers its own missing document dependencies through the Ask-gated `environment_setup` tool — a generic self-service installer that encodes no packages, versions, or recipes: the agent supplies the installation command or inline script from its skill/task-plan dependency guidance, the exact command is shown in the existing approval, and the job runs as a background session with poll/read; the script sees `OMNIPUS_ENV_PREFIX`, and exit 0 is only command success, not readiness, which the agent verifies in its own sandbox. Dependency knowledge lives in skills and task plans, and document dependencies are optional execution prerequisites, not startup requirements; shared runtimes are application-managed and read-only to agents. Omnipus, which replaced Admin, keeps connector provisioning and cross-workspace filesystem authority over workspace folders (never Omnipus's internal files) without team membership. The Go binary remains standalone. Original Elicify document packages are bundled with their helper assets. Provisioning, dependency readiness, and completed visual inspection are separate claims: check actual probing in the execution environment and real image-reading evidence before claiming a document workflow is ready. Live workflow acceptance and supported-platform certification remain release gates until recorded in the implementation status. **Amended 2026-10-30 — implemented; installer packaging as shipped** ([office-document preview spec](docs/internal/specs/office-preview-spec.md)): A native pdfium renderer (`omnipus-pdfium`) is an optional component outside the standalone Go binary (founder-approved exception to Hard Constraint #1, like the bundled browser) — a separate release download in `checksums.txt` (`pdfium_<os>_<arch>.tar.gz`, `pdfium_windows_amd64.zip`) that `scripts/install.sh` installs by default (`--without-pdf-renderer`), included in the deb/rpm packages and the Debian-slim Docker image; Windows registers it instead (`omnipus pdf-renderer register`). Only the `preview_document` tool runs it, as a separate child process per call with limits; agents never start or choose it, and the document runtime requires no office program. **Amended 2026-12 (#2054 Stage 3):** The office converter was removed in Stage 3 (#2054); Word, Excel and PowerPoint are drawn by the built-in Chrome (page pictures) and in the person's browser (Library). For a PDF, the model catalog alone decides what a model receives (native PDF, page images, or text) — for uploads, `read_file` and previews; the hard-coded PDF model list goes. Chat page thumbnails are stored and deleted like browser screenshots. The four Elicify document skills merge into `elicify-office`.

1. **Single Go binary** — all backend features compile into one binary. No new runtime deps. SPA embedded via `go:embed`.
2. **Pure Go** — no CGo, no external C libs, no shelling out for security-critical paths. Use `golang.org/x/sys/unix` for kernel interfaces.
3. **Minimal footprint** — security-feature RAM overhead < 10MB beyond baseline.
4. **Graceful degradation** — Linux 5.13+ features (Landlock, seccomp) fall back to app-level enforcement on older kernels and non-Linux.
5. **Ecosystem compatibility** — follow Omnipus/OpenClaw conventions (SKILL.md, HEARTBEAT.md, SOUL.md, AGENTS.md, JSON config).
6. **Two stored layers, no third in the open build — the reconciled global ceiling IS the default; per-agent overrides only tighten (ADR-077).** Layer 1: the global ceiling (`cfg.Sandbox.ToolPolicies`), kept complete for the whole static catalog (general + browser + `system.*`-legacy-named sysagent tools) by `config.ReconcileToolPolicyCeiling` (ADR-076) on every load; an old install's ceiling self-heals forward additively — a static builtin tool added to `defaults.go` after an install's `config.json` was last written gets its shipped default added to `sandbox.tool_policies` on the next load — and Reconcile never overwrites an operator-set value or re-adds a retired key; reconciling to the shipped default is intended, not a gap (ADR-077 D2) — since [ADR-092 — Shell permission modes: Ask / Auto / God Mode; drop the block list; one rule format](docs/internal/architecture/ADR-092-shell-permission-modes.md), that shipped default for `bash` is `ask`, and a fresh install also ships `sandbox.auto_approve: true`. Auto-approve is a separate switch, never a policy value: it acts only on a call whose tool resolves to `ask` (no Auto in God Mode), and it never changes an `allow` or a `deny`. **[2026-09-24, founder decision]** Auto-approve no longer additionally requires an enforcing kernel sandbox — it now applies on Windows, when a sandbox failed to start, and in permissive mode, exactly as elsewhere; see [ADR-092](docs/internal/architecture/ADR-092-shell-permission-modes.md)'s 2026-09-24 revision note for the accepted risk (without a kernel sandbox, `bash` under Auto is checked only by the D7/D8 pre-flights and the text-based guards). For `bash`, Auto runs what the pre-flights (and, where a kernel sandbox is enforcing, the sandbox itself) can confine, refuses a write or a delete outside the workspace and the connected folders before the command starts, needs no card for network access, and asks for operator `ask` rules; an install that predates ADR-092 and already persisted `bash: allow` keeps that value, because Reconcile never overwrites an operator-set entry. Layer 2: deliberately sparse per-agent overrides (`AgentConfig.Tools.Builtin.Policies`) that under strictest-wins (`pkg/tools/compositor.go::resolveEffectivePolicyWith`) only ever *tighten* below the ceiling — an agent with no entry riding the ceiling is the normal, intended state, not a gap. There is no hardcoded allow/deny/ask fallback anywhere in the Go code, no `DefaultPolicy`/`GlobalDefaultPolicy` field, and no fail-closed per-agent `deny` backfill or own-coverage boot log — removed by operator decision, do not reintroduce (guard: `scripts/check-no-fail-closed-backfill.sh`). To lock a tool down, set an explicit `deny`, per-agent (tighten one agent) or global (tighten the ceiling for everyone). `bash` is registered for every agent regardless of sandbox mode — the kernel sandbox, where enforcing, is an additional protective layer, not a precondition for Auto — and resolves whatever the ceiling currently holds for an agent with no explicit entry: `ask` on a fresh install (so Auto-approve, when on, decides per command, with or without an enforcing kernel sandbox), or a persisted `allow` on an install that predates ADR-092 (accepted risk, ADR-077 R1; ADR-090 deliberately seeds Jim with `bash: deny`). `config.ValidateToolPolicyCoverage` still runs but is a never-firing correctness tripwire after Reconcile. Exception — MCP tools: MCP-server tool names aren't known until an operator connects the server at runtime, so per-server `mcp_<server>_*` wildcard policies remain available; the no-wildcard rule applies to the static builtin catalog only. ADR-090 also requires an agent's explicit server/tool assignment before discovery and execution. Registration alone grants no access. Policy and assignment checks both apply, including to tools loaded before a binding was removed. **[2026-12-03, architecture decision with binding conditions]** Exception — the tool-source default layer: a build may register one in-memory default layer with `tools.RegisterPolicyDefaults`, for the tools its registered tool source (`agent.RegisterToolSource`) supplies. The compositor consults it only when neither the global nor the agent layer has an exact or wildcard entry for the tool, so every explicit entry wins, a `deny` included (the Judge's `mcp_*: deny` stays); only for a name that source currently has registered and no other tool holds (`tools.SetToolSourceNames`, engine plumbing that `pkg/agent` calls after each refresh); and never under God Mode, except for `set_channel_outbound` and the God Mode list, whose stored settings count (ADR-077, condition 3). It may answer only `ask` or `deny`: any other answer, `allow` included, and a panic resolve to `deny`. Nothing is written to `config.json`, so such a tool's `ask` does not appear in the operator's file; that is the accepted cost. The open build registers no layer: no Go code outside tests may call `RegisterPolicyDefaults`, or its test hook `SetPolicyDefaultsForTest` (guard: `scripts/check-no-fail-closed-backfill.sh`); ADR-077's *Amendment, 2026-12-03* lists the conditions).
   **Changed by #2305, 2 January 2027** (fewer-permission-questions-2305-spec.md): God Mode keeps the stored settings of `set_channel_outbound` and of the tools on the God Mode list; under Auto, a write or a delete outside the workspace and the connected folders is refused before the command starts, and network access needs no card.
7. **Release responsibility — fix everything, no excuses.** Every branch fully green before shipping. Pre-existing failures (lint, vuln, Go test, race, vitest, tsc, Playwright — anything CI runs) are ours to fix regardless of origin. "Pre-existing"/"not mine"/"broken on main too" are NEVER acceptable closure paths. Fix now, or get explicit user approval to defer with a tracked issue + target date. The only qualified CI verdict is the mechanically reported quarantine result defined under "Build, test, and quality gates"; an unlisted failure remains red, and a quarantine is never an unqualified pass.
8. **Contract-first wire formats — single source of truth, runtime-validated.** Every byte crossing the gateway/SPA boundary (REST req/resp, WS frame, persisted JSON the SPA reads) MUST be defined in `contracts/openapi.yaml` or `contracts/asyncapi.yaml` **before** any Go/TS code. Generated types in `pkg/api/generated/` and `src/lib/api/generated/` are the only legal cross-boundary types — committed, regenerated via `scripts/gen-contracts.sh`, verified by `make verify-contracts` (fails on drift). **Hand-written wire-format types are FORBIDDEN and lint-caught** by `scripts/check-no-handwritten-wire-types.sh` (opt out: `// not-wire-format`). AsyncAPI Zod schemas are generated, not hand-written. The 5-step process is under Contract regeneration, below.

## Tech stack and platforms

**Backend:** Go (the `go` directive in `go.mod` is the minimum toolchain; read the checked-out revision rather than a hard-coded number here), pure Go (Hard Constraint #2) — `golang.org/x/sys/unix` for kernel interfaces, `modernc.org/sqlite` (no CGo) for the few SQLite uses. All channels are in-process Go; channels wrapping a non-Go runtime spawn a sidecar from their own `Start()` — there is no generic stdio bridge protocol. **Frontend:** TypeScript, React 19, Vite 8, shadcn/ui (Radix + Tailwind v4), AssistantUI, Phosphor Icons, Zustand, TanStack Query + Router, Framer Motion; Vite builds to `dist/spa/`, copied to `pkg/gateway/spa/`, embedded via `go:embed`. **Storage:** file-based only (JSON/JSONL); no PostgreSQL/Redis — SQLite only for WhatsApp/Matrix sessions and the knowledge base's derived, disposable properties index. Data dir `~/.omnipus/`; atomic writes (`fileutil.WriteFileAtomic`). Credentials in `credentials.json` (AES-256-GCM, Argon2id), never in `config.json` — boot contract: ADR-004.

**Supported platforms (founder decision, 2026-09-16): Linux, macOS, Windows — and nothing else.** The BSDs are explicitly out: no CI leg builds them, no release artifact ships for them, nothing is tested there. Do not add `//go:build freebsd|netbsd|openbsd` terms or BSD branches back — that is a regression against this decision, not portability.

## Build, test, and quality gates

**Build tags are always `goolm,stdjson`; `CGO_ENABLED=0`.** The Matrix channel (`pkg/channels/matrix`) is gated behind `//go:build goolm` and the gateway imports it, so without the tags the package will not even compile — `build constraints exclude all Go files in .../pkg/channels/matrix → [setup failed]` is a missing build tag, not a flake, an OOM, or a real bug. Prefer `make test` / `make build`, which inject the tags.

**SPA embed stub trap:** a fresh clone or new worktree fails to compile `pkg/gateway` with an error that looks like a code defect and is not — `pkg/gateway/spa/` (what `//go:embed all:spa` embeds) is gitignored and absent until the first SPA build. Stub it:

```bash
mkdir -p pkg/gateway/spa/assets && echo '<!doctype html>' > pkg/gateway/spa/index.html && touch pkg/gateway/spa/assets/.keep
```

**Never run the full Go test suite locally — CI is the authority for Go test/build results.** `go test ./...` OOM-kills this environment; the full CI at the cut is where whole suites run ("Landing trains"). At most one narrowly-scoped local test when you must (`CGO_ENABLED=0 go test -tags goolm,stdjson -run '^TestName$' -p 1 ./pkg/<one>/`); never run multiple Go test suites in parallel.

**CI scope and remote pre-flight (founder, 2026-10-23; trunk-based since 2026-10-29).** A plain push to a landing branch (`landing/*`) does not trigger the full CI workflows, by design. Full CI runs once per train or standalone feature, on the cut PR from its landing branch to the release branch; there is no PR before the cut. The implemented workflow filters select PRs by destination base, not source-branch prefix, and eligible release/main pushes remain enabled. A ready PR gets the full run without the browser tests; a draft gets only a small run, and its check is then called `CI small run, not enough for landing` instead of `CI` (founder, 2027-01-02). A standalone feature's landing branch needs no special name prefix for its cut PR to qualify. Exact event eligibility is in `docs/internal/ci-rules.md`. Each cut gets one full run; re-run only failed jobs, not the whole successful matrix. Before a push, authors run only the own-tests rule ("Landing trains": build, linter on the touched packages, the change's targeted tests) within the local limits, or on Fly with the founder's explicit OK; regressions are found by the full CI at the cut. Before any Fly window, local typecheck and the relevant compile check must pass on the pushed version. Text-only work needs no Fly window. This is a narrow compile pre-flight, not permission for a full local Go build. Every heavy local command, including typecheck, uses the slot runner (on a pod, `/usr/local/bin/heavy`); live builds use the release's pinned Go toolchain. **The second run is intended (founder, 2026-10-29):** the browser tests and the paid live-model (llm-*) shards do not run on a PR, but a push to the release branch always runs them, so the push at landing is the run that exercises the browser and live-model tests; do not suppress it. Procedure: `.claude/skills/omnipus-shared-rules/SKILL.md` ("Build and test").

**CI quarantine — implemented (founder, 2026-10-23).** The single tracked list names exact tests/install-step scopes and open issues. Only the required **CI** aggregate may report **"green except quarantined"**, listing the exceptions; raw leaf jobs stay red, and the overall workflow banner can remain red. An unlisted failure, missing/inconsistent evidence, closed or missing issue, or API error blocks the aggregate. The list may shrink without founder approval; adding or broadening an entry needs the founder's yes and Hard Constraint #7's tracked deferral. Never turn a raw failure or a missing check into a test PASS.

**CI implementation pointer (2026-10-23).** Trigger selection and the quarantine aggregate are implemented in `05fa19f85`, integrated as `447c91139`. Use the [CI operating guide](https://github.com/elicify-ai/omnipus/blob/447c91139fd33e8d6d23819b4d4245bc9ec1119c/docs/internal/ci-rules.md), [quarantine list](https://github.com/elicify-ai/omnipus/blob/447c91139fd33e8d6d23819b4d4245bc9ec1119c/.github/ci-quarantine.json) and [aggregate implementation](https://github.com/elicify-ai/omnipus/blob/447c91139fd33e8d6d23819b4d4245bc9ec1119c/scripts/ci-quarantine.py) at that exact revision. This release-based text branch does not copy those workflow/script changes; read the pinned implementation when inspecting an older checkout. Implementation presence is not a passing hosted run on a later cut. Fly raw verdicts are unchanged and do not apply GitHub's aggregate quarantine.

**Remote CI cluster — founder-approved runs only, within the CI scope above.** `ci-omnipus-1` (Fly, `sin`) is
**5 machines**, each with its own `/cache` volume (repo clone, Go build cache,
`node_modules`) and its own `/tmp/runci.lock`; three of them each run one TIER (`go`, `node`, `xplat`) and two shared machines are spare. They are sized per test type on purpose
(founder ruling 2026-10-12, no resizing): ONE `performance` 8x machine (`080d74db170408`)
for the `go` tier (Go gates, then `spa`) and, afterwards, the full `e2e` gate — never in
parallel — and `shared` 8x machines for contracts-only `node` (default `d8d0d90a1e9648`)
and `xplat` (default `78113d4f329908`). Founder decision 2026-10-21 ("ok a") moves the SPA
test gate to performance, sequentially after the Go gates; machine sizes stay unchanged.
A targeted few-spec e2e rerun may use a shared machine; the full e2e gate must not
(measured: 2 h starved on shared; a placement error, not undersizing). Scaled to zero when
idle; a stopped machine bills nothing for compute. One command fans the gates out and stops
every machine it started, on every exit path including Ctrl-C:

```bash
deploy/ci-worker/ci-cluster.sh <git-ref>            # full fan-out (ref must be PUSHED)
deploy/ci-worker/ci-cluster.sh <git-ref> go         # Go gates + SPA only
```

| Tier | Gates | Indicative time (new placement not remeasured) |
|---|---|---|
| `go` | `gofmt go-build go-vet lint go-test go-race spa` | prior Go-only ~43 min (`go-race` alone ~25), plus SPA |
| `node` | `contracts` | contracts-only not measured; former contracts + SPA ~12 min |
| `xplat` | `embed-build records-no-sqlite cli-verb-guard` | prior ~8 min |

`node` stays contracts-only: both `contracts` and `spa` run their own `npm ci`, replacing
`node_modules`, so combining them would not reuse an installed dependency tree. This keeps
every existing per-tier machine override working without adding dispatcher logic.

Gates run **sequentially within a tier** (that machine's warm cache is the point; the lock
would queue a second run for up to 90 min) and **tiers run concurrently**. One tier per
machine is enforced — the dispatcher refuses a map that assigns a machine twice. Do NOT
split a tier across machines: tiers are dependency clusters sharing a warm cache, so
splitting buys N cold caches rebuilding the same thing. Override the whole map with
`CI_CLUSTER_TIERS` (`<name>|<machine-id>|<gates>` per line); the default map points at the
ids above, override them with `CI_CLUSTER_{GO,NODE,XPLAT}_MACHINE`, and check sizes with
`fly machine status <id> --app ci-omnipus-1`.

**`e2e` is deliberately NOT in the default map** — it needs the OpenRouter secret, runs
~20-30 min on the performance machine, and would pin it for the whole run. Run it on the
performance machine (`080d74db170408`) after the entire go tier, including SPA, has finished
(`ci-cluster.sh` with a custom map, or by hand:
`fly ssh console -a ci-omnipus-1 --machine <id> -C "/cache/runci.sh <ref> e2e"`). Inside
that one gate the Playwright suite fans out across the 24 shards in `tests/e2e/shards.json`
— the same plan `.github/workflows/pr.yml` uses, so the two surfaces cannot drift —
capped 2-wide for render-bound shards (a **measured** cap: a 5-wide run failed 17 specs a
1-wide run passed 16/17) and 4-wide for I/O-bound `llm-*`, with `solo` shards strictly
serial and listed last. `all` is refused outright (exit 2): it would serialise every gate
on one machine.

Three traps that produce a **wrong verdict**, not an error: (1) the `fly ssh console`
wrapper's exit code is NOT the gate's — parse the log for `RESULT:` / `GATE FAILURE(S)`;
(2) `/cache/runci.sh` is deployed per machine, so the dispatcher md5-checks every machine
against the repo copy first and refuses on mismatch — `fly ssh sftp put` has silently
written an **empty** file and truncated another, so repair it from the machine's own git
objects (`git show FETCH_HEAD:deploy/ci-worker/runci.sh`) instead; (3) logs live in `/tmp`
and die with the machine — collect before stopping. Full detail and the remaining traps:
`deploy/ci-worker/CLAUDE.md` and `docs/internal/architecture/ci-cluster-design.md`.

**Typecheck trap:** `tsconfig.json` is a project-references root with no `include`/`files` — bare `tsc --noEmit` is a silent no-op that always exits 0. Use `npm run typecheck` (wired to `tsc -b --noEmit`).

**Design system (MANDATORY):** before touching anything under `src/components/`,
`src/styles/`, `design-system/`, or `packages/ui/`, load the `omnipus-design-system`
skill (`.claude/skills/omnipus-design-system/SKILL.md`; `src/components/ui/CLAUDE.md`
carries the two rules that bite hardest). The design-system CI gate teaches by red build
— the skill states each rule with the script or test that fires if you skip it, so you
catch it before CI does, not after. A recurring UI job (tooltip, inline error banner,
copy-to-clipboard, …) uses a catalogued component, preferring a ported shadcn/ui
component over a new local one — skill rule 14.

**Size budgets (founder ruling, 2026-09-15; file fail limit set to 3,000 on 2026-09-22):** one file, one job; one function, one job. A file warns over 2,000 lines and fails over 3,000; a function warns over 120 lines and fails over 240 — same numbers for production and test code, but a React component only warns, never fails. Grandfathered entries (`scripts/budgets/*.txt`) may only shrink — do not add to one, extract first. `make lint-budgets` runs both gates with their self-checks.

**UAT provider/model (founder-set, 2026-10-06; clarified 2026-10-29; changed 2026-11-20):** any agent-driven onboarding or hands-on UAT of the product uses a provider and model the founder has consented to for that run, or a scripted model that makes no paid call — not whatever an onboarding wizard defaults to. DeepSeek (`deepseek/deepseek-v4.1-flash` on OpenRouter) costs extra and is used only with the founder's explicit consent. This is the model the app under test uses. The CI end-to-end shards use the model pair in `tests/e2e/e2e-model.json` (primary MiniMax `MiniMax-M3.1-Flash-Preview`, fallback the same DeepSeek model on OpenRouter); the two rules do not overlap. Omnipus sends tools every request, so a non-tool model (e.g. `google/gemma-2-9b-it`) returns 404.

## Retired surfaces — do NOT reintroduce (operator directive, 2026-07-19)

A merge from a branch cut before a removal can resurrect deleted files/surfaces as ordinary, conflict-free additions — **always resolve by keeping the deletion.** Re-adding any of these is a regression, not a conflict resolution.

- **Command Center screen / Schedules UI / `src/components/command-center/`** — deleted; the `/tasks` and `/automations` route files stay redirect stubs into the workspace Board/Calendar. Scheduled/recurring work lives exclusively in the workspace Calendar tab; per-agent heartbeats are the only agent-level exception. The `/api/v1/schedules` REST entity and the `pkg/cron` engine remain — the engine executes task triggers and heartbeats.
- **Raw cron entry or display in any UI** — forbidden product-wide. All scheduling is UI-driven (calendar recurrence editor; see `docs/internal/specs/calendar-recurrence-redesign-spec.md`). Cron survives under the hood only (engine, API, heartbeats).
- **JPEG live-browser screencast fallback** (ADR-061) — WebRTC is the only live-browser video path; a WebRTC failure must be visible (persistent error + Retry), never a blank panel or a silent degrade. Guard: `scripts/check-no-jpeg-screencast.sh`.
- **Goal confirm-gate machinery** (ADR-088) — goals activate instantly; the working agent authors the record via `set_goal`; steering replaces confirmation. Guard: `scripts/check-no-goal-confirm-gate.sh`.
- **Fail-closed per-agent tool-policy backfill** (ADR-077) — see Hard Constraint #6. Guard: `scripts/check-no-fail-closed-backfill.sh`.
- **Goal-ending-on-lost-UI watchdog** (ADR-082) — a turn never depends on a UI connection; only an explicit Stop/cancel (`RequestCancel`, `InterruptSessionHard`) ends a turn early. Guard: `scripts/check-no-orphan-turn-watchdog.sh`.
- **Shell command-text block list, exec allowlist, and the dead exec-approval manager** (ADR-092) — `defaultDenyPatterns`/`secretGuardPatterns`/`applyDenyPatterns`/`compileDenyPatterns`/`denyPatternMessage`/`operatorDenyPatterns`/`GlobalShellDenyPatterns`, `config.SandboxConfig.ShellDenyPatterns` (wire key `shell_deny_patterns`) and `config.AgentShellPolicy` (wire key `shell_policy`), the per-binary exec allowlist (`HandleExecAllowlist`, `AllowedBinaries`), and `pkg/security/execapproval.go`'s `ExecApprovalManager` are all deleted outright — replaced by the Auto-approve setting (`sandbox.auto_approve`, a per-agent "Never auto-approve" off-switch, a per-chat toggle), the D3 config-file-only `sandbox.command_rules` engine, and D7/D8's kernel-backed pre-flight checks; the unenforced `exec_approval`/`enable_deny_patterns` settings keys and the `/security/exec-allowlist` route are gone too. Guard: `scripts/check-no-shell-deny-patterns.sh`.
- **CLI model providers** (WU-24, founder 2026-10-14) — the subprocess-backed model provider kinds (the Codex CLI and GitHub Copilot CLI driven as model transports), their sign-in mechanism branches, and the Codex auth.json import route are deleted outright; greenfield, no migration, no shim. Only actual model providers remain, and third-party agents stay available as subagent workers. The 3p Codex worker's sign-in pre-check survives on its own runner-owned reader (`pkg/agent/runner/codex_auth.go`). Guard: `scripts/check-no-cli-model-providers.sh`.
- **Ava and Admin agents** (WU-11, omnipus-system-agent spec §6.2) — Omnipus replaced both; no production Go or TS file carries `ava` or `admin` as an agent id (usernames, roles, login placeholders and generated fixtures are not agent ids). Guard: `scripts/check-no-ava-admin-agent-ids.sh`.
- **The default agent** (WU-1/WU-11, spec US-13) — every chat, task and channel names its agent; a leftover `agents.defaults.default_agent_id` is ignored with a warning, never used. Guard: `scripts/check-no-default-agent.sh`.
- **Unbound channel routing** (WU-1, spec FR-253) — a channel message routes only through its bound workspace and main agent and otherwise drops loudly; the legacy binding cascade and default-agent ladder are deleted. Guard: `scripts/check-no-unbound-channel-routing.sh`.

Guards are wired into CI via `scripts/guards.sh` (`make lint-guards`); discovery picks up every `scripts/check-*.sh`, and each guard's banned-name list lives in that script.

## Spec-Driven Workflow

Delivery lanes: see /workspace/omnipus-coordination/PROCESS.md (Process 2026-12-05.4). Hard rules: HARD-RULES.md. Decision record by lane: Feature = new ADR, ADR update or an ADR check; Standard = a short ADR-check paragraph; Small and Hotfix = one line in the PR text, "ADR check: none affected"; Docs = none. One review gate per epic on the frozen commit: Feature 5 reviewers, Standard 3, Small 1. The "ADR always" rule is replaced by this list.

Change delivery is sized — small (build, 1 reviewer), standard (build with tests, 3 reviewers), feature (spec-driven, 5-reviewer gate) — full flow, gates and roles: `docs/internal/design/dev-team-setup-design-2026-09-25.md`. The founder decisions of 2026-09-29 (gate size) and 2026-10-23 (delivery process) amend that dated design; current gate rules are below. `/taskify` is retired; task decomposition is team-lead's planning job (`omnipus-planning-orchestration`).

Feature-size work: founder interview (`interview-me`) → a decision record (new ADR, ADR update or ADR check) (`architect` writes it; 2 grill rounds on the ADR) → spec (`plan-spec`) → 3 `grill-spec` grill-and-fix rounds on the spec; any further round needs a written reason and the founder's approval, with a founder interview after each grill before its fix → any remaining blocking finding escalated to the founder → team-lead plans (including spec-time UAT rows) → RED/GREEN/CHECK, pushed to the train's or standalone feature's landing branch under the own-tests rule → the cut → one 5-reviewer gate, the single full CI run and hands-on evidence on the cut commit → founder's yes → land. `grill-code` reviews the landed code against the spec, complementing the gate. `spec-sync` keeps the spec's `Status:` field current after landing. Skills: `.claude/skills/plan-spec/`, `.claude/skills/grill-spec/`, `.claude/skills/grill-code/`, `.claude/skills/spec-sync/`.

## Issue & Project Board Conventions

Follow `docs/internal/issue-and-board-conventions.md` (applies to lead + every subagent). The rules that have actually bitten:

- **Every PR MUST close its issues via keyword (mandatory), one keyword per issue, in the PR *description*** — `Closes #1, closes #2`, not `Closes #1, #2` (which only closes #1). Auto-close only fires on merge into the default branch (`main`), and on squash-merge commit-message keywords are unreliable — the PR body is what GitHub honors. (Sprint #258 / PR #292 left 8 issues open despite shipping their fixes.) A PR that cannot auto-close must still reference every issue it resolves, and whoever merges closes them with a comment citing the PR. Under trunk-based landing (2026-10-29) the cut PR targets the release branch, where `close-linked-issues.yml` closes only those named on the first lines of the description, before an empty line and the text (exact rule: `docs/internal/ci-rules.md`, "Closing linked issues"); the chief closes the rest after the landing with a comment citing the landed commit.
- Issue Type (Bug / Feature / Task / Epic) is set via GraphQL `updateIssueIssueType` — `gh` has no `--type` flag; the `bug`/`enhancement` labels are retired/deleted, never recreate them. Labels are cross-cutting only (`priority:*`, `area:*`, plus `security`/`tech-debt`/`test-coverage`/`documentation`); `type:*` labels are PR/changelog only, never on issues.
- Board #3 automation adds new issues as Backlog and sets Done on close — do not do either by hand. You do set Sprint and promote Status as work proceeds.
- **Feature Epics with Stage and Horizon (founder, 2026-10-29).** Every product feature has one Epic (plain name, one-line goal, links to requirements/spec/branch/PR) carrying the board fields `Stage` (Idea → Requirements → Design → Spec → Ready to build → Building → In landing queue → Landed) and `Horizon` (Now / Next / Later, set by the founder; at most about five Now). No requirements document, design, spec or long-lived feature branch exists without its Epic; the chief runs the weekly gap check and the plain-English backlog report. **Park, never drop:** work that stops because priorities change is parked the same day with the label `status:parked` and a parking note (built so far with branch and commit, what is missing, drift from the release, the condition to resume, who decides). **Riders:** each work package carries the open hardening issues that touch the same files; the chief confirms them with the architect before the design is final. **Issue hygiene:** a verified-fixed issue is closed without asking, with a comment that cites the commit; a bug a team reports is filed (Type, priority and area labels) by whoever reports it or by the chief. The chief runs the daily standup, weekly planning, weekly review and the weekly stale check (runbook: `meetings/README.md` in the coordination repo). Details: `docs/internal/issue-and-board-conventions.md` ("Feature epics, Stage and Horizon"). Team C keeps its own backlog with the cloud team and is outside this process.

## Subagent Workflow

**Dev team — ten roles** (dev-team design: `docs/internal/design/dev-team-setup-design-2026-09-25.md`, including its 2026-10-28 amendment). The main session runs `team-lead`, the project-wide default agent: it coordinates workers directly, reviews every output against its evidence table, and lands after the founder's yes. **The `squad-lead` role is deleted** (founder, 2026-10-27): a separate, directly addressable session for a truly independent stream is simply another **team-lead** session — for example the Discord team leads on the pods — and it coordinates workers directly under the same rules. The ten role files remain in `.claude/agents/`.

**Feature ownership (founder, 2026-10-23).** One capable implementer owns a feature's whole backend area and, for a small feature, its frontend too when explicitly commissioned for both; that bounded commission applies the frontend/design-system rules before frontend edits. Larger features get one backend and one frontend implementer. Never split a file area by finding or add overlapping sub-workers; parallelism comes from different features. One test author owns every test-authoring phase per feature, including test-side reconciliation; CHECK is always a different instance, as UAT validation is always independent of its tester. Standard work retains tests written with the code. A small feature here means scope, not the Small mechanical-change review size; size it by the gate rule below. Plan ownership before dispatch; capability-based routing stays model-independent here.

Implementing: `backend-lead` (`pkg/`, `cmd/`, `internal/`, plus the `contracts/` spec edits and regeneration, the CI workflows, `deploy/` and the `Makefile` — **all backend trees, the security areas included: backend-lead implements the security code**), `frontend-lead` (`src/`, `packages/ui/`, `design-system/`); design questions and contract shapes → `architect`; tests → `qa-lead` (RED author, CHECK auditor, UAT campaign planner — never fixes production code); UAT lanes → `uat-tester`, each lane's PASS claims checked by an independent `uat-validator`; user-facing docs → drafted by the implementing lead, audited against the code by `docs-verifier`; agent files, dev-team skills and product prompt text → `prometheus-prompt-engineer`. **`security-lead` audits and reviews — never implements:** standing member of the feature-size gate and on-demand reviewer for any change touching its focus areas (`pkg/auth`, `pkg/credentials`, `pkg/fspolicy`, `pkg/identity`, `pkg/pairing`, `pkg/pathsafe`, `pkg/shellrule`, `pkg/security`, `pkg/sandbox`, `pkg/audit`, `pkg/policy`, plus gateway rate limiting and gateway auth). A security finding on the product goes to the founder first, in plain words with options, before an issue or a fix round is started; `backend-lead` then implements the fix and `security-lead` verifies it closes the finding (founder, 2026-10-29).

**Change sizes and the review gate (MANDATORY).** Every change is sized first. **Small** (typo, mechanical edit, no design choice — no RED step): one `code-reviewer` pass. **Standard** (real but non-structural work, built with tests in the same step): the 3 fixed reviewers — `code-reviewer`, `silent-failure-hunter`, `pr-test-analyzer`. **Feature** (structural, security-relevant, cross-tree, or anything needing a spec): RED/GREEN/CHECK, then the **5-reviewer gate** (founder, 2026-09-29) — the 3 mandatory `pr-review-toolkit` plugin reviewers (`code-reviewer`, `silent-failure-hunter`, `pr-test-analyzer`) plus an `architect` cross-cutting pass and a `security-lead` security pass; the plugin's other three reviewers — `type-design-analyzer`, `comment-analyzer`, `code-simplifier` — are optional, not part of the gate, and are dispatched only on explicit request (those three rarely found anything decisive and cost review rounds; `/code-review` is not a substitute — a comparison showed it missing key findings). The `qa-lead` CHECK test-integrity audit is separate, not a reviewer in the gate. Every reviewer dispatch names its model explicitly; model selection stays outside repo assets. "Urgent" is a queue priority (front of the queue), not a fourth size; design-system-only stages keep the lighter `/code-review high` ruling. Each feature gets **one** 5-reviewer gate on its **landing branch (or standalone feature landing branch) at the cut commit**, never per author, stack or finding. Bug fixes and small/standard items ride the train and get their size's reviewer set over the combined train diff at the cut, not separate gates. Re-review only the reviewers whose findings were fixed, at most **5** fix/re-review rounds; remaining findings then escalate to the founder. The whole-epic 5-reviewer gate on the release branch before the `→ main` merge is unchanged — all five clean or each finding explicitly deferred with a tracked issue and founder approval. Security-lead's on-demand focus-area review is unchanged. Agent-text-only changes retain the founder's 2026-09-28 exception: no pre-merge reviewer. Hard release rule, on par with Constraint #7. All reviewer dispatches are read-only; findings go to the implementing lead for fixes. Every reviewer finding carries a failure scenario, evidence, severity and certainty — a style preference with no failure scenario is not a finding.

**Landing trains (founder, 2026-10-23; trunk-based since 2026-10-29).** Each train has ONE landing branch, `landing/<train>` (for example `landing/t6`), created by the chief at planning from the release head, or from the previous train's head while that train is not landed. Teams push to it DIRECTLY. There are no work-package branches (`red/`, `feature/`, `work/`, `spec/`), only an author's local scratch work, and no PR into the landing branch. A standalone feature (for example effort levels, skills, scheduling) has its own landing branch built the same way (`landing/effort`). **No PR and no full CI until the cut.** The cut happens when the team leads say the train is ready (no fixed clock); the chief then schedules it, records the exact commit and opens the one draft PR from the landing branch to the release branch; the full CI run starts when that PR is marked ready. The cut freezes the branch (fixes only), and reviewers, the hands-on test and the single full CI run use exactly that commit (failed-job re-runs only). For small/standard items, ready means implementation, tests and applicable checks are complete for the combined train review; their size gate runs on the cut commit, and the train has one hands-on campaign scoped to rows touched by the train diff. **Own-tests rule before every push (never regression):** the code builds, the linter is clean on the touched packages, and the targeted tests of the change pass. Nobody runs a whole suite before pushing; regressions are found by the full CI at the cut. The failing test goes in together with its fix (or stays with its author until the fix exists); the failing run stays as a saved log. Small commits; pull and rebase before every push; one owner per file area ("no two writers in one file"); a push that breaks the build or its own tests is fixed or reverted by the pusher within the hour. The "own-tests rule" is a team rule; the git hook `scripts/hooks/pre-push-ledger-check` is a different thing (it checks holds and the landing lock on the release branch only). Whoever lands second merges the other and re-checks the result. Only the chief pushes to the release branch; the **chief does mechanical merges and integration directly**, and workers resolve only real conflicts needing a design or code choice. Unchanged: the landing lock, the founder's explicit landing yes, exact-commit hands-on UAT for agent-engine changes and human-only merge to `main`. Procedure: `.claude/skills/omnipus-planning-orchestration/knowledge/landing-trains.md`; lock/ledger formats and the terms "release branch" and "landing branch": that skill's `knowledge/coordination-ledger.md`.

**The how lives in the dev-team skills; this file is the what.** `omnipus-shared-rules` (every role — the plugin reviewers load it with the Skill tool via the dispatch template); `omnipus-backend-rules` / `omnipus-frontend-rules` (their domain owners; the bounded small-feature frontend reference exception is stated above); `omnipus-failure-triage` (loaded on failure dispatches); `omnipus-planning-orchestration` (team-lead, at session start and before every new plan); `elicify-test-writing` / `test-integrity-audit` (qa-lead RED / CHECK; vendored, provenance in each skill's `SOURCE.yaml`). Skills elaborate this file, never contradict it, and link to its sections instead of copying them. The `pr-review-toolkit` reviewers have no repo files of their own — the reviewer discipline and the shared-skill load instruction reach them through `.claude/templates/plugin-reviewer-dispatch.md`, pasted at the head of every plugin-reviewer dispatch.

**Per-session opt-outs from the team-lead default.** The project-wide `"agent"` setting also applies to headless runs (`claude -p …`) started in this repo. A session that must not orchestrate opts out per session: `--agent ""` on the command line, or `"agent": ""` in `.claude/settings.local.json`; an explicit `--agent <worker-role>` names a role directly. Absent positive evidence that a human is present, team-lead behaves as a worker, not an orchestrator (dev-team design, section 5.3).

## Running CLI agents

Start every headless worker with its role agent (`--agent <role>`), streamed input/output and a control channel.
Arm a live watcher at dispatch; put no deadlines or caps in briefs.
Steer through the control channel when a worker drifts, hangs or overreaches.
Resume a stopped or disconnected worker in its own session instead of replacing it.
**Worker safety — implemented (founder, 2026-10-23):** the worker controller and slot runner of the coordination repo (`tools/`; on the founder's Mac the paths under `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus/coordination/`, on a pod `$OMNIPUS_COORDINATION_DIR/tools/`, where heavy commands use `/usr/local/bin/heavy` instead of the Mac slot runner) enforce an output-base lock on every launch and a working-directory lock for ordinary worktrees, using a file lock plus live-PID checks; the controller uses the worker-owned process group for stop/cleanup and refuses new workers while the **1-minute load is over 24**. Exactly the shared launch roots (the Omnipus checkout root and the coordination repo root) are exempt from the working-directory lock, not the output-base lock, load gate or quota gate. Workers launched there still create their own writer worktrees; the exemption never authorizes edits in the shared checkout or duplicate writers. A capacity-monitor OK does not replace controller admission or prove a worker succeeded. Procedure: `.claude/skills/omnipus-planning-orchestration/knowledge/dispatch-and-watch.md`.
**Routing pre-flight:** the implemented controller checks recent local provider receipts/streams for quota or balance failures (default window: four hours; configurable), not a paid endpoint or a live balance API. A recent matching failure refuses the start; no matching receipt means remaining capacity is **Unknown**, not verified healthy. Check reliable provider quota/balance information before long runs when available and retain its receipt. On a quota failure, save the receipt and resume from saved state on the next authorized tier, never from zero. Give big related scopes to the most capable available model and contained jobs/UAT lanes to cheaper models, within the personal-layer routing rules; seek a founder routing exception rather than silently skip the ladder.
Verify every result like any specialist's; follow `omnipus-planning-orchestration` for the procedure.
Model and tool choice for delegated workers is set in the operator's personal delegation rules, not in this repository. Model ladder, Opus sizing and the checker rule are the personal layer; they reach pods through the operator and the Mac through its own sync, never through this repository.

## Contract regeneration

Wire types are generated from `contracts/openapi.yaml` (REST), `contracts/asyncapi.yaml` (WS), `contracts/components/schemas/` (shared schemas). Artifacts — committed, never hand-edit: `pkg/api/generated/` (Go, oapi-codegen) and `src/lib/api/generated/` (TS types + Zod, openapi-typescript / openapi-zod-client). `make gen-contracts` regenerates all; idempotent on a clean tree.

**Add a new wire type (Constraint #8, 5 steps in order):** (1) add the schema to `contracts/components/schemas/<TypeName>.yaml`; (2) reference it from `openapi.yaml` and/or `asyncapi.yaml`; (3) run `scripts/gen-contracts.sh`; (4) commit the generated diff alongside the spec change (one atomic commit); (5) write the handler/consumer using the generated type only — never a parallel struct/interface.

**Discriminated unions are the one exception to step 1:** the `oneOf` + `discriminator` wrapper must be hosted INLINE in `openapi.yaml` over internal `#/components/schemas/...` refs — oapi-codegen inlines external file refs inside a `oneOf` as anonymous structs and emits non-compiling `As*` accessors. Precedent: `AgentCreateRequest` — see ADR-034.

**`verify-contracts` CI failure** = committed generated files are stale: `make gen-contracts`, review `git diff`, commit `pkg/api/generated/ src/lib/api/generated/`, push. Never commit a spec change without regenerated artifacts; never edit generated files directly.

## Code intelligence: GitNexus (graphify is RETIRED)

**graphify is retired — do not run it, do not look for `graphify-out/`; it does not exist here** (subagents have wasted effort discovering that the hard way). The knowledge graph is GitNexus — tools and rules in the auto-generated block below. Tell every dispatched subagent to use the GitNexus MCP tools (`query`, `context`, `impact`, `trace`, `explain`) first, and that falling back to direct Read/Grep when the graph does not cover the file is correct, not non-compliance. Operating notes (per-checkout indexes, re-index command, disk limits) live in `.claude/CLAUDE.md`.

<!-- gitnexus:start -->
# GitNexus — Code Intelligence

This project is indexed by GitNexus as **omnipus** (59425 symbols, 226902 relationships, 300 execution flows). Use the GitNexus MCP tools to understand code, assess impact, and navigate safely.

> Index stale? Run `node .gitnexus/run.cjs analyze` from the project root — it auto-selects an available runner. No `.gitnexus/run.cjs` yet? `npx gitnexus analyze` (npm 11 crash → `npm i -g gitnexus`; #1939).

## Always Do

- **MUST run impact analysis before editing any symbol.** Before modifying a function, class, or method, run `impact({target: "symbolName", direction: "upstream"})` and report the blast radius (direct callers, affected processes, risk level) to the user.
- **MUST run `detect_changes()` before committing** to verify your changes only affect expected symbols and execution flows. For regression review, compare against the default branch: `detect_changes({scope: "compare", base_ref: "main"})`.
- **MUST warn the user** if impact analysis returns HIGH or CRITICAL risk before proceeding with edits.
- When exploring unfamiliar code, use `query({search_query: "concept"})` to find execution flows instead of grepping. It returns process-grouped results ranked by relevance.
- When you need full context on a specific symbol — callers, callees, which execution flows it participates in — use `context({name: "symbolName"})`.
- For security review, `explain({target: "fileOrSymbol"})` lists taint findings (source→sink flows; needs `analyze --pdg`).

## Never Do

- NEVER edit a function, class, or method without first running `impact` on it.
- NEVER ignore HIGH or CRITICAL risk warnings from impact analysis.
- NEVER rename symbols with find-and-replace — use `rename` which understands the call graph.
- NEVER commit changes without running `detect_changes()` to check affected scope.

## Resources

| Resource | Use for |
|----------|---------|
| `gitnexus://repo/omnipus/context` | Codebase overview, check index freshness |
| `gitnexus://repo/omnipus/clusters` | All functional areas |
| `gitnexus://repo/omnipus/processes` | All execution flows |
| `gitnexus://repo/omnipus/process/{name}` | Step-by-step execution trace |

## CLI

| Task | Read this skill file |
|------|---------------------|
| Understand architecture / "How does X work?" | `.claude/skills/gitnexus/gitnexus-exploring/SKILL.md` |
| Blast radius / "What breaks if I change X?" | `.claude/skills/gitnexus/gitnexus-impact-analysis/SKILL.md` |
| Trace bugs / "Why is X failing?" | `.claude/skills/gitnexus/gitnexus-debugging/SKILL.md` |
| Rename / extract / split / refactor | `.claude/skills/gitnexus/gitnexus-refactoring/SKILL.md` |
| Tools, resources, schema reference | `.claude/skills/gitnexus/gitnexus-guide/SKILL.md` |
| Index, status, clean, wiki CLI commands | `.claude/skills/gitnexus/gitnexus-cli/SKILL.md` |

<!-- gitnexus:end -->

### Team rules
Read `/workspace/omnipus-coordination/TEAM-RULES.md` at every start, restart and summary, before work. Put its "Rules-version" in every standup reply. A rule given in chat that is not in that file is not yet a rule: tell the Project Manager.

### Where things live
- Specs: `docs/internal/specs/` in the omnipus repo (or the coordination repo for cross-team specs). A spec counts as done (checkpoint 1) only when it is a committed file and its path is written on the epic.
- ADRs and architecture: `docs/internal/architecture/`.
- Rulings and decisions: `/workspace/omnipus-coordination/decisions/`.
- Work logs and scratch folders are never the home of a spec. The lead moves the spec into the repo before the architect check.
- Test reports, audit results and the evidence file per landing: `/workspace/omnipus-coordination/<epic folder>/`; the audit result (BLOCK/WARN/PASS, score) is a line in it.
