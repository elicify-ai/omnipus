`Status: In review`

`ADR: none, decisions recorded in the CA rulings listed below` (Binding inputs 1–3: `decisions/2026-12-18-ca-1979-map-answers.md`; the settled list S1–S10 in `PARALLEL-MAP-draft.md` section (a); `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md`; `delegation-2181/1979-DESIGN-QUESTION-2026-12-10.md`. Plus the CA pre-ruling of 18 Dec 2026, 14:53Z (#cross-team), applied throughout: **a Stop never removes a copy; a copy is removed only when the child run reaches a final end (done or failed) and has no changes; the run end step owns removal.**)

## Changes in round 2

Applied from grill-spec round 1 (ChatGPT gpt-6-astra, verdict FAIL, 13 findings: 3 critical, 9 major, 1 minor) and the CA pre-ruling of 14:53Z. The review file is not part of this change.

| Finding | What changed | Where |
|---|---|---|
| CRIT-001 | Disposal ownership written as requirements per the CA pre-ruling: the run end step owns removal; borrower and safe-disposal rules; deferred or failed removal is visible | FR-025…FR-027; Behavioral Contract; new scenarios "Final end with a live background writer keeps the copy", "A running inheriting helper defers the parent's clean removal", "Steering before the completion decision defers disposal", "A replaced execution cannot dispose the copy"; dataset D3 rows 7–12; test order rows 11–12 |
| CRIT-002 | Source restricted to project repositories; Omnipus's own record-keeping repositories refused before any copy or grant is made (neutral wording; the formal Sonnet security review stays a separate step) | FR-028; refusal R9 and the refusal order; new scenario "Omnipus's own record area refused as source"; dataset D1 rows 15–16; test order row 13; Security section |
| CRIT-003 | Engine git operations never execute repository-supplied callbacks (hooks, configured helpers) (neutral wording; formal review separate) | FR-029; Integration Boundaries (git); new scenario "Engine git operations run without repository-supplied callbacks"; dataset D5; test order row 14; Security section |
| MAJ-001 | Resolved by the CA pre-ruling (not a CA question anymore): Stop keeps the copy, always; resume reuses it; removal only at a clean final end | US-2 AS2, US-6 AS2, FR-012, FR-015; scenarios "Stop never removes a child's copy" and "stop_all keeps every isolated child's copy, named per child"; hand-back/stop-notice text table |
| MAJ-002 | Pre-launch refusals (no session) separated from deferred admission failures (session exists, visible failure); admission repeats validation, resolves and saves the base once; exact deferred texts | FR-030; new "Deferred admission outcomes" table; US-4 AS6; scenarios "Queued isolated child fails visibly at admission", "Repository changed while queued fails at admission", "Stop during copy creation leaves no partial artifacts"; dataset D6; test order row 15 |
| MAJ-003 | Presence rules per session state (table); the `isolation_changed` description contradiction removed; property-by-property field table; tool schema **and description** updates required; parity test named | FR-031; Contract Changes (field-state table, YAML description fix); Agent tool field table; test order row 16; dataset D1 rows 17–21 |
| MAJ-004 | Goal evidence, machine criteria and verifier turns resolve the isolated copy at the saved base; scanning, authority and read confinement preserved | FR-032; new scenario "Goal evidence reads the isolated copy"; test order row 17; Parallel map input (lane note for the CA) |
| MAJ-005 | Native/external × ordinary/isolated/inherited execution matrix; the per-path lock statement scoped to the external path; "requested or inherited" wording; the copy stated as working-folder separation, not an added boundary, for Claude Code and OpenCode; per-program commit proof, Codex marked to be proven live | FR-033; Execution matrix (API and Data); FR-003 wording; SC-002; scenario outline "A third-party helper commits inside its copy"; test order row 18 |
| MAJ-006 | The four #1261 gaps enumerated with the authority and attendance outcomes each must prove, per D8 A | FR-034; scenario outline "A retry keeps the starter kind of the run it retries"; dataset D7; test order rows 19–20 |
| MAJ-007 | Matrix completed (the two missing scenario references); Docker and independent-install hands-on rows added (H9, H10); restart scenario added; disposition dataset extended (partial removal, tracked changes of every kind, saved-base comparison); outcome assertion note | FR-036; FR-004 matrix row; hands-on rows H6/H9/H10; scenario "A gateway restart keeps the binding and the copy"; datasets D3, D4; test order row 21 |
| MAJ-008 | The "B2 can start alone if #2181 slips" exception removed — the binding order and the CA's final map govern | Parallel map input (overlap); Assumptions |
| MAJ-009 | Requirement, scenario and named test proving every turn without a requested **or inherited** isolation binding keeps today's resolution, with the resolver's served turn types listed from code | FR-035; new scenario "Turns without isolation keep today's resolution"; test order row 22; dataset D4 row 5 |
| MIN-001 | Detached-HEAD fixture split: cached remote default wins over a detached local HEAD; detached HEAD only without a cached default | FR-008 (precedence explicit); dataset D2 rows 4–5 |

# Feature Specification: Delegation — isolated workspace per child (worktree)

**Created**: 2026-12-18
**Input**: GitHub issue #1979 with all comments (`/workspace/logs/1979/issue-1979.txt`); the CA rulings listed in the ADR line above. No interview-me output exists for this lane; the founder's answers of 10 Dec 2026 (FQ-1979-1 B, FQ-1979-2/3 "like worktrees in Claude Code", isolation optional per call) and the Chief Architect's answers of 18 Dec 2026 (CA-1 to CA-10) are the settled decisions this spec writes down. Code facts were verified on release `845209d6597fa7f2dbc2bcf6aa3e1dcafe65f180` (branch `teamb/1979-spec`).
**Epic**: #1979 (Stage: Building; Horizon: Now). Children in scope: #872 (worktree per child), #1050 (environment_setup isolation), #1261 (retry and plan gaps, lane B3 only).
**Riders**: none beyond the epic's own children. The #2181 delegation-control package (B3, B9, B4, B2, B7, #1214, #875) touches the same files but lands first by founder order (10 Dec 2026, 17:20:13Z); it is an overlap, not a rider — see "Parallel map input".
**Agent tool field table** (property by property; agent-tool parity per root `CLAUDE.md`):

| Object | Property | User can set | Agent can set | Read surface | Mutability / refusal |
|---|---|---|---|---|---|
| `delegate` call, `action: run` | `isolation` (object) | Indirectly, by asking its agent in chat | Yes — on the run call only | Tool result; refused otherwise | Present or absent; rejected as schema-invalid on any other action (FR-023) |
| `delegate` call, `action: run` | `isolation.repo` (string, minLength 1) | Indirectly, by asking its agent in chat | Yes | Tool result (refusal text names it) | Validated before the child starts (FR-004); never stored as given if it fails |
| Child session record (server-only, never on the wire) | Copy path (`children/<child-session>`) | No | No — written by Omnipus at admission | `status`/`peek` via `isolation_path` | Written once at admission; no tool sets or changes it |
| Child session record (server-only) | Branch (`worktree-<child-session-id>`) | No | No — written at admission | `status`/`peek` via `isolation_branch` | Written once; immutable |
| Child session record (server-only) | Base commit | No | No — written at admission | Hand-back text; the disposition compares against it | Written once; immutable (FR-030, FR-036) |
| Child session record (server-only) | Source repository (resolved) | No | No — written at admission | Refusal and hand-back texts name it | Written once; immutable |
| Child session record (server-only) | Bound-at time | No | No — written at admission | Operator diagnostics | Written once; immutable |

Server-only fields follow the established not-wire-format pattern of `pkg/session/lifecycle.go::LifecycleRecord` (`ExecutionID`, `Unattended`, …). No agent-managed object changes shape; parity is proven by the named test `TestDelegateIsolationToolParity` (FR-031), which drives the real `delegate` tool execution, not only the generated schemas.

---

## Overview

Today, every helper an agent delegates to works in the same folder. Two helpers asked to change the same project can overwrite each other's files, and third-party helpers (Claude Code, Codex, OpenCode) queue up one at a time because they share one folder.

This feature gives a helper its own **copy** of one git repository when the parent asks for it on the `delegate` call. The copy is a git "worktree": a real folder with its own branch that shares the repository's history. The helper reads, edits and commits inside its copy. When it finishes, Omnipus checks the copy: if the helper changed nothing, the copy and its branch are removed; if it changed anything, the copy is kept and its folder path and branch name are given back to the parent. Nothing is ever merged automatically — a person (or, where the tool rules allow it, an agent working outside Omnipus's guarded folder) brings the changes back.

The default does not change. A `delegate` call without the new `isolation` field behaves exactly as today, for native and third-party helpers alike. The work is owned by Team B, and the #2181 delegation-control fixes land before it starts (founder order, 10 Dec 2026).

## Existing Codebase Context

> GitNexus is not connected in this session (no GitNexus MCP tools available). Per the repo rule, the fallback is a direct Read/Grep sweep; every impact row below is therefore labelled **Inferred**, from a caller sweep on `845209d6597f`, never from a graph run.

### Symbols Involved

| Symbol | Role | Context |
|---|---|---|
| `contracts/components/schemas/DelegateRunAction.yaml` | Extends | The `delegate` `action: run` wire shape. `additionalProperties: false`, so a new field is a contract change (the CA's own correction, 18 Dec). Referenced from `contracts/openapi.yaml` inside the `DelegateActionRequest` one-of/discriminator on `action`. Validated by `pkg/api/generated/adr091_contract_test.go::TestContract_ADR091_DelegateRunActionRejectsWait` |
| `contracts/components/schemas/DelegateStatusResponse.yaml`, `DelegatePeekResponse.yaml` | Extends | The `delegate` `status`/`peek` answers. Both `additionalProperties: false`; the kept-copy fields ride here (CA-6) |
| `pkg/tools/delegate.go::(*DelegateTool).Parameters` | Extends | The tool's own schema mirror of the run fields (task, label, agent_id, action, session_id, criteria, dod, snapshot, requested_skill, critical, …). Gains `isolation` |
| `pkg/tools/delegate_run.go::executeRun` / `::validateRequest` / `::authorizeDelegation` | Modifies | Where a run request is validated and refused today, before any child starts |
| `pkg/agent/steer_launcher.go::SteerLauncher.Launch` / `::SteerLauncher.Dispatch` | Modifies | Launch writes the child's lifecycle record; Dispatch decides admission (`running` / `queued`). The copy is created at admission (D4 table) |
| `pkg/agent/workspace_reroot.go::resolveTurnWorkDirAndWorkspaceOrRefuse` | Modifies | The single shared work-folder gate for native and external-CLI turns; today it returns the workspace's `work/` folder (or a plan-resume override via `WithResumeWorkDirOverride`) |
| `pkg/agent/loop_run_turn.go::resolveWorkspaceAndModel` | Unchanged caller | Sets the turn root: calls the resolver, then `tools.WithTurnWorkspaceDir(turnCtx, wsDir)` |
| `pkg/tools/shell.go::executeRun` / `::turnKernelPolicy` | Unchanged reader, seam for the grant | The shell reads `TurnWorkspaceDir(ctx)` for its base folder; `turnKernelPolicy` derives the per-turn Landlock rules the child runs under — the seam the one `.git` grant rides (S6) |
| `pkg/tools/environment_setup.go::resolveTarget` | Unchanged reader | Installs target the turn's work folder (`TurnWorkspaceDir(ctx)`); with CA-4 A an isolated child's installs land inside its copy (#1050) |
| `pkg/agent/external_dispatch.go::runExternalCLISubTurn` / `::acquireRunSlot` / `::acquireWorkspaceRunLockCtx` | Modifies | Third-party runs resolve the same work folder and take the per-path run lock keyed by `filepath.Clean(workDir)` — with CA-4 A the lock key becomes the copy |
| `pkg/gitevidence/isolation.go` | Extends (new functions) | The existing isolation ladder (`OpenIsolatedCheckout`, `OpenIsolatedCheckoutAtCommit`, `RemoveIsolatedCheckout`). Only production caller: `pkg/agent/plan_engine_commit_resolver.go` (the plan-engine resume path). Its cleanup runs `git worktree remove --force` and its ladder *degrades* to a shared subfolder — both wrong for this feature, so new functions are added, the two existing symbols stay untouched |
| `pkg/sandbox/gitguard.go::decideGit` / `::enclosingProtectedWorkdir` / `::GitGuard.Protect` | Verified, unchanged | The guard protects the evidence repository: `pkg/gitevidence/repo.go` registers the workspace's `work/` folder, and every mutating git command run by an agent shell from *any* folder under `work/` is denied (fail-closed; only `log`, `blame`, `show`, `diff` pass). Copies live outside `work/` (CA-2 A), so the guard needs no change |
| `pkg/session/lifecycle.go::LifecycleRecord` | Extends (server-only field) | Carries the established "not-wire-format" pattern (`ExecutionID`, `Unattended`, …) the new session field follows (CA-5 A) |
| `pkg/agent/stop_session.go::StopDelegatedTree` / `::StopSession` | Modifies | Stop never removes a copy — changed or clean; resume reuses it; only the run end step disposes (CA pre-ruling 14:53Z) |
| `pkg/agent/steer_completion.go::completeSteeredTurnDurably` | Modifies | The completion disposition: clean → remove, changed → keep and name |
| `docker/Dockerfile.goreleaser` | Modifies | The release image installs `ca-certificates tzdata fontconfig` — no git today (S4) |
| `pkg/tools/delegate_run.go::launchAndDispatch` | Verified, unchanged caller | Returns the queued session to the parent before admission runs — why deferred admission failures cannot be synchronous refusals (MAJ-002) |
| `pkg/agent/steer_launcher.go::dispatchSteeredSessionWithReservation` | Verified, unchanged seam | Loads the existing record and can queue before any turn runs; the admission point the deferred outcomes attach to (MAJ-002) |
| `pkg/agent/stop_session.go::stopSessionAccepted` | Verified, unchanged behavior | Plain Stop deliberately leaves the session's background processes alive (`stop_session_background_q13_unix_test.go::TestQ13StopSession_PlainStopEndsTurnLeavesRealBackgroundAlive`); disposal must respect this (CRIT-001) |
| `pkg/agent/steer_completion_commit.go::commitSteeredCompletion` | Verified, unchanged seam | Can refuse a completion for a stale execution or pending steering — the decision the disposal waits for (CRIT-001) |
| `pkg/tools/delegate_status.go::executeDurableStatus` / `::executePeek` | Extends | Status renders prose; peek marshals the generated `DelegatePeekResponse`. Both gain the copy facts; non-isolated output unchanged (MAJ-003) |
| `pkg/agent/verifier_adjudication.go::resolveVerifierDiffText` / `::resolveGoalScopedDiffEmpty` | Verified, extends scope | Goal/verifier evidence opens the workspace work folder directly today; an isolated child's evidence must resolve the copy instead (MAJ-004) |
| `pkg/agent/judge.go::runMachineCheck` | Verified, extends scope | Machine criteria re-resolve the work folder independently of the worker's turn root (MAJ-004) |
| `pkg/agent/runner/driver_claude.go::buildArgs` / `driver_codex.go::buildArgs` / `driver_opencode.go::buildArgs` | Verified, unchanged readers | The three external programs; Claude Code and OpenCode pass permission bypass, Codex passes its own workspace-write mode — the copy is separation, not a boundary (MAJ-005) |
| `pkg/agent/boot_helper_resume.go::resumeRestartHelper` | Verified, unchanged behavior | After a gateway restart only an eligible *native* helper is resumed; external workers are left stopped — restart rows must not assume one stopped-worker rule (MAJ-007) |

### Impact Assessment

| Symbol Modified | Risk Level | d=1 Dependents | d=2 Dependents |
|---|---|---|---|
| `pkg/agent/workspace_reroot.go::resolveTurnWorkDirAndWorkspaceOrRefuse` | **HIGH** | `pkg/agent/loop_run_turn.go::resolveWorkspaceAndModel` (every native turn), `pkg/agent/external_dispatch.go::runExternalCLISubTurn` (every third-party run) | Every tool that reads `TurnWorkspaceDir`: `pkg/tools/shell.go`, `pkg/tools/filesystem.go`, `pkg/tools/grep.go`, `pkg/tools/send_file.go`, `pkg/tools/web_serve.go`, `pkg/tools/shell_child_path.go`, `pkg/tools/shell_blind_preflight.go`, `pkg/tools/resolvepath.go`, `pkg/tools/environment_setup.go` |

**HIGH risk flagged:** the work-folder resolver roots *every* turn of *every* agent. A wrong change re-roots the whole product. This is why CA-4 A is scoped narrowly: an isolated child's turn root becomes its copy through a session-carried override in that one resolver, exactly like the existing plan-resume override (`WithResumeWorkDirOverride`); turns without isolation keep the current branch untouched. Sign-off on this row is part of the CA's spec check, before GREEN starts — and FR-035 plus its named test (`TestTurnRoot_NoIsolation_PreservesExistingResolution`) prove the no-isolation behaviour for every turn type the resolver serves.

| Symbol Modified | Risk Level | d=1 Dependents | d=2 Dependents |
|---|---|---|---|
| `pkg/agent/verifier_adjudication.go::resolveVerifierDiffText` / `::resolveGoalScopedDiffEmpty`; `pkg/agent/judge.go::runMachineCheck` | MEDIUM | Goal adjudication and machine criteria for every goal-bearing session | Judge verdicts on delegated work (isolated and not) |

All other rows are MEDIUM or LOW: the delegate tool and launcher changes are reachable only through `delegate`, and the gitevidence additions are new functions with no existing callers.

---

## Contract Changes (contract-first — Hard Constraint #8)

The B1 owner (see "Parallel map input") writes these changes in one atomic commit — schema edit plus regenerated `pkg/api/generated/` and `src/lib/api/generated/` — before any Go code. `contracts/openapi.yaml` and `contracts/asyncapi.yaml` need no new references: every file below is already referenced from `openapi.yaml`.

This feature extends `DelegateRunAction`, `DelegateStatusResponse` and `DelegatePeekResponse`. It must not collide with `SessionMessageHandback` (unchanged under the default — the hand-back stays text), with `SessionLifecycleRecord` (the isolation bookkeeping stays server-only, CA-5 A), or with the other nine `Delegate*Action` schemas (the `isolation` field belongs to `run` only).

### 1. `DelegateRunAction` — new optional field `isolation`

Add to `contracts/components/schemas/DelegateRunAction.yaml` (which keeps `additionalProperties: false`):

```yaml
  isolation:
    type: object
    additionalProperties: false
    required:
      - repo
    description: >
      Optional (action="run" only). When present, the child works in its own
      linked git worktree copy of the named repository instead of the shared
      workspace folder. When absent, today's behaviour applies unchanged
      (ADR-032): shared folder, per-path lock. There is no "off" value and
      no mode enum — absence is the off switch (CA-3).
    properties:
      repo:
        type: string
        minLength: 1
        description: >
          A path relative to the workspace root naming a git repository
          inside that workspace, for example "work/my-project". Absolute
          paths, ".." segments, paths that resolve outside the workspace,
          and paths inside the isolated-copies folder are refused before
          the child starts.
        example: "work/my-project"
```

### 2. `DelegateStatusResponse` and `DelegatePeekResponse` — kept-copy fields

Add the same three optional fields to both `contracts/components/schemas/DelegateStatusResponse.yaml` and `contracts/components/schemas/DelegatePeekResponse.yaml` (both keep `additionalProperties: false`; plain-optional fields, no `nullable` — the convention `DelegateStatusResponse.last_checkpoint` already documents):

```yaml
  isolation_path:
    type: string
    description: >
      Absolute path of this child's isolated copy. Present while the
      session has an isolation copy bound and that copy still exists on
      disk; absent otherwise (no isolation, or the copy was removed).
  isolation_branch:
    type: string
    description: >
      The branch created for this child's copy. Present under the same
      conditions as isolation_path.
  isolation_changed:
    type: boolean
    description: >
      Result of the end-of-copy check. Absent until that check has run
      (the child is still working, or a Stop has kept the copy without a
      check — a Stop never runs the disposition). true: the check found
      changes and the copy is kept. false: the check found the copy clean
      and the copy is still on disk (its removal was deferred or failed
      visibly — a clean copy whose removal succeeded is gone, so all
      three fields are absent).
```

### Refusal texts (tool error, child not started)

Refusals are **pre-launch**: they fire before any child session record exists. The check order is R1 → R9 → R2 → R3 → R4 → R5 → R6 → R7 → R8; the first match fires, the call fails, and no child session and no copy folder exist afterwards. Failures that happen **later, at admission**, are different: the child session already exists (it was returned as queued), so they are deferred outcomes with their own texts — see "Deferred admission outcomes" below. `<helper>` resolves to the delegated agent's display name for a native child, and to its CLI program name (`claude-code`, `codex`, `opencode`) for a third-party worker. `<given>`, `<repo>`, `<path>`, `<branch>`, `<reason>` are the actual values.

| # | Trigger | Exact text |
|---|---|---|
| R1 | `repo` is absolute, contains a `..` segment, or resolves (symlinks followed) outside the workspace | `delegate: refused — isolation.repo must be a path relative to the workspace root and name a folder inside it. "<given>" does not.` |
| R9 | The named source is, or lives inside, a repository Omnipus itself keeps for its own record-keeping (the workspace evidence repository and its contents) | `delegate: refused — "<repo>" is Omnipus's own record-keeping area, not a project repository. Name a project folder you keep yourself.` |
| R2 | The resolved `repo` is not a git repository (missing folder included); the named folder itself must be the repository — Omnipus does not search parent folders for one | `delegate: refused — "<repo>" is not a git repository, so there are no commits to base a copy on. Initialise or clone the project there first, or delegate without isolation.` |
| R3 | The repository has no commits yet | `delegate: refused — "<repo>" has no commits yet, so a copy has nothing to base on. Make a first commit, or delegate without isolation.` |
| R4 | git is not installed (**S5, verbatim from the CA ruling — not negotiable**) | `<helper> was not started: an isolated copy needs git, which is not installed here.` |
| R5 | The calling session is itself an isolated child (S8: re-isolation refused) | `delegate: refused — this session already works in its own isolated copy (<path>). Its helpers share that copy; ask for isolation only from a session that has none.` |
| R6 | The branch name this copy would use already exists in the repository | `delegate: refused — <repo> already has a branch named <branch>, so a new copy cannot use it. Rename or remove that branch first.` |
| R7 | The resolved `repo` is inside the isolated-copies folder (`children/`) | `delegate: refused — "<repo>" is inside the folder Omnipus keeps isolated copies in. Name a repository you keep yourself.` |
| R8 | `git worktree add` failed | `delegate: refused — the isolated copy of <repo> could not be created: "<git's own output, quoted>". Nothing was started; delegate again without isolation, or fix the repository first.` |

### Deferred admission outcomes (session exists — never a synchronous refusal)

A valid isolated request returns a queued session before admission runs (`pkg/tools/delegate_run.go::launchAndDispatch` calls Launch, then Dispatch; `pkg/agent/steer_launcher.go::dispatchSteeredSessionWithReservation` can queue before any turn). At admission the request is validated again — the same R1–R9 checks on the then-current state — and the base commit is resolved **once, at admission**, and saved on the session record (it never re-resolves later; the disposition compares against this saved base, FR-036). When admission fails, the outcome is always a visible, durable state on the existing session — never a retroactive "no session":

| # | Trigger at admission | Exact outcome and text |
|---|---|---|
| D-A1 | The request no longer passes validation (repository moved, removed, is no longer a project repository, or the branch name is now taken) | The session ends stopped with: `The helper could not start: <repo> no longer meets the isolation rules (<reason>). Nothing was delegated; delegate again.` |
| D-A2 | Copy creation fails (`git worktree add` errors) | The session ends stopped with: `The isolated copy of <repo> could not be created: "<git's own output, quoted>". The helper stopped before starting; nothing was delegated.` |
| D-A3 | The copy is created but the session-record write fails | The admission path removes the just-created copy (it has exactly one owner and no borrowers yet) and the session ends stopped with: `The helper's isolated copy could not be recorded, so it was removed and the helper stopped; delegate again.` |

In all three cases the concurrency slot is released and no partial copy folder or stray branch remains. A Stop that lands while the copy is being created stops the attempt the same way: partial artifacts are removed, and the stop notice reports that no copy exists.

### Kept-copy state and field presence

`isolation_path`, `isolation_branch` and `isolation_changed` follow one presence rule: **present exactly while a copy is bound to the session and still exists on disk.** `isolation_changed` is additionally absent until the first end-of-copy check has run (a Stop never runs it). What the parent reads in each state:

| Session state | `isolation_path` / `isolation_branch` | `isolation_changed` |
|---|---|---|
| Queued | absent (no copy exists — FR-009) | absent |
| Running | present | absent (check not yet run) |
| Stopped (copy kept — a Stop never removes) | present | absent |
| Resumed / redirected / revived (same copy reused) | present (unchanged values) | absent, until a final end |
| Final end, check found clean, removal succeeded | absent (copy and branch gone) | absent (nothing left to describe) |
| Final end, check found changes | present | `true` |
| Final end, check found clean but removal was deferred or failed | present | `false` |
| End-of-copy check could not decide | present (whatever exists) | absent; the hand-back reports the check as failed |

After a gateway restart the binding survives (it is on the session record), so the same values are reported again; facts are written once at admission and at the disposition — they are not re-derived on each read. `status` (its prose form, `pkg/tools/delegate_status.go::executeDurableStatus`) and `peek` (`::executePeek`) both carry exactly these facts; the prose of a non-isolated child is unchanged.

### Hand-back and stop-notice texts

Appended to the child's final hand-back and to stop notices, assembled by Omnipus, neutral voice. A Stop always keeps the copy (CA pre-ruling 14:53Z), so a stop notice always names it; only a final end (done or failed) can remove:

| Situation | Exact text |
|---|---|
| Copy kept (final end, changes found) | `<helper> finished in its own copy of <repo>. Its changes are kept, not merged: folder <path>, branch <branch>, based on <repo> at commit <base>. Your own uncommitted edits in <repo> were not part of the copy. Merge the branch when you are ready, or remove the copy afterwards.` |
| Copy removed (final end, clean) | `<helper> left <repo> unchanged, so its isolated copy and branch were removed.` |
| Removal deferred or failed (visible, copy stays) | `Its isolated copy was not removed (<reason>). It stays at folder <path>.` |
| Partial removal (visible, remains named) | `Its isolated copy was only partly removed (<what remains>). Nothing else was deleted.` |
| Stop notice (every stop; copy kept) | `Its isolated copy is kept for when it resumes: folder <path>, branch <branch>. Nothing was merged.` |

## API and Data

No new endpoint and no new event. The change rides three existing contract shapes (section above). Two data changes at the behavioural level:

- **The child session remembers its copy.** A server-only field on the session's lifecycle record (CA-5 A) stores the copy path, branch, base commit and repository path from admission onward, so redirect, revive, resume and status all resolve the same copy. It never crosses the gateway — the same not-wire-format pattern as `LifecycleRecord.ExecutionID`.
- **The web app shows no new state** under the default (F1 A). The kept copy reaches a person the way everything about a helper does today: the helper's line in chat and the hand-back message.

---

## User Stories & Acceptance Criteria

### User Story 1 — Delegate a helper into its own copy of a project (Priority: P0)

A parent agent coding in a workspace wants two helpers to change the same project without overwriting each other. Today they share one folder and queue or collide. With `isolation: { repo: "work/my-project" }` on the `delegate` call, each helper gets its own linked copy of that repository on its own branch, created when the helper actually starts.

**Why this priority**: this is the epic's core (#872). Everything else exists to make this safe.

**Independent Test**: delegate two helpers with isolation on the same repository; observe two copy folders, two branches, both helpers running at the same time, and no shared-folder writes.

**Acceptance Scenarios**:

1. **Given** a workspace whose `work/my-project` is a git repository with commits, **When** the parent calls `delegate` with `action: run` and `isolation.repo = "work/my-project"`, **Then** the child is admitted with its own copy folder under `workspaces/<workspace>/children/<child-session>/`, on a new branch `worktree-<child-session-id>` based on the repository's cached `origin/HEAD` commit (or its current HEAD when no cached default exists), and the child's file tools, shell and installs operate inside that copy.
2. **Given** a child working in its copy, **When** the child runs `git commit` inside the copy, **Then** the commit lands on the copy's own branch.
3. **Given** two helpers delegated with isolation on the same repository, **When** both are admitted, **Then** both run at the same time in two different copy folders (the per-path lock keys on each copy, not on the shared folder).
4. **Given** a third-party worker (Claude Code, Codex or OpenCode) delegated with isolation, **When** its program starts, **Then** Omnipus has created the copy and started the program with the copy folder as its working folder — one path for all three programs.

### User Story 2 — A clean helper leaves nothing behind (Priority: P0)

A parent asks for isolation for safety, not to collect folders. A helper that changed nothing must not leave a copy or a branch behind when its run reaches a final end (done or failed). A Stop is not a final end — it is resumable, so a Stop never removes the copy (CA pre-ruling 14:53Z).

**Why this priority**: without clean removal, every lookup-style delegation litters the disk and the repository with branches.

**Independent Test**: delegate a read-only task with isolation and let it finish; observe the copy folder and the branch gone. Stop another read-only child; observe the copy kept and the stop notice naming it.

**Acceptance Scenarios**:

1. **Given** a child working in its copy, **When** the child's run reaches a final end having changed no tracked file, added no untracked file and made no new commit, **Then** the copy folder and its branch are removed, and the hand-back says the copy was removed.
2. **Given** a child stopped before its first edit, **When** the stop lands, **Then** the copy folder and its branch still exist, the stop notice names them, and a later resume reuses that same copy.

### User Story 3 — A helper's changes are kept and named, never merged (Priority: P0)

A helper that changed something must never lose its work, and nothing may merge automatically (go-git cannot merge; a wrong merge can overwrite a sibling). The copy is kept, and its folder path, branch and base commit are given back so a person can merge.

**Why this priority**: this is the "clean-up destroys changed work" trap in the current ladder (`git worktree remove --force`), turned into the feature's central promise.

**Independent Test**: delegate a task that edits a file; after completion observe the copy still present, the hand-back text naming folder, branch and base commit, and `status` reporting the three kept-copy fields.

**Acceptance Scenarios**:

1. **Given** a child finishing with a tracked edit, an untracked file or a new commit, **When** the end-of-copy check runs, **Then** the copy is kept, the hand-back names the folder, branch and base commit and states that nothing was merged and that the parent's own uncommitted edits were not part of the copy, and no timer ever removes it.
2. **Given** a completed child with a kept copy, **When** the parent reads `status` or `peek`, **Then** the response carries `isolation_path`, `isolation_branch` and `isolation_changed: true`; a completed child whose copy was removed carries none of the three.
3. **Given** a kept branch for a project repository that lives under the workspace's `work/` folder, **When** the parent agent tries to merge it with a shell git command run from a folder under `work/`, **Then** the command is refused by the existing git-evidence guard — and the parent can still *read* the branch (`git log`, `git diff` are allowed). The merge is a person's step, done outside Omnipus's agent sandbox.

### User Story 4 — Refusals are exact and honest (Priority: P0)

A parent that asks for something impossible must get a clear refusal naming what to do — never a silently shared folder (the ladder's degrade-to-subfolder behaviour) and never a half-started child.

**Why this priority**: the CA's answer to "what if git is missing" rules out any silent fallback; the refusal texts are the feature's contract with the parent agent.

**Independent Test**: for each trigger in the refusal table, make the `delegate` call and observe the exact text and that no child session exists afterwards.

**Acceptance Scenarios**:

1. **Given** `isolation.repo` that is absolute, carries `..`, resolves outside the workspace, or sits inside the copies folder, **When** the parent calls `delegate`, **Then** the call fails with text R1 (or R7 for the copies folder), no child session is created, and no copy folder exists.
2. **Given** `isolation.repo` naming a folder that is not a git repository (or does not exist), or a repository without commits, **When** the parent calls `delegate`, **Then** the call fails with text R2 or R3 and no child session is created.
3. **Given** a machine without git in its PATH, **When** the parent calls `delegate` with isolation, **Then** the call fails with the S5 text, word for word, with `<helper>` replaced by the target's name — and no child session is created.
4. **Given** a parent that is itself an isolated child, **When** it calls `delegate` with isolation for its own helper, **Then** the call fails with text R5; its helper may still be delegated *without* isolation and inherits the parent's copy.
5. **Given** a repository that already has a branch with the copy's name, or a repository where `git worktree add` fails, **When** the parent calls `delegate`, **Then** the call fails with text R6 or R8 (git's own output quoted in R8), no child session is created, and no partial copy folder remains.
6. **Given** a valid isolated request that was returned as queued, **When** admission runs and the request no longer passes (the repository changed, or creation fails), **Then** the existing session ends stopped with the exact deferred outcome text D-A1 or D-A2, the concurrency slot is released, no partial copy folder or stray branch remains, and the parent receives the failure — it is never a retroactive "no session" answer.

### User Story 5 — Without isolation, nothing changes (Priority: P0)

Every existing user and agent keeps today's behaviour byte for byte: shared folder, the ADR-032 per-path lock, the same refusal paths. Isolation is opt-in per call, decided by the parent agent (founder, 10 Dec 2026, 19:30:16Z).

**Why this priority**: the epic must not regress the default delegation path used by every agent today.

**Independent Test**: run the existing delegation regression suite plus one new scenario; observe no copy folder is ever created without the field, and the run lock still serialises same-folder helpers.

**Acceptance Scenarios**:

1. **Given** a `delegate` call with no `isolation` field, **When** the child runs, **Then** no copy folder is created, the child works in the shared workspace folder as today, and two helpers on the same folder still take turns under the per-path lock.
2. **Given** any `delegate` action other than `run`, **When** its arguments carry an `isolation` field, **Then** the call is rejected as schema-invalid (the field exists on the run shape only) and nothing starts.

### User Story 6 — Isolation obeys the delegation controls (Priority: P1)

Stop, redirect, resume, queue and retry must behave on an isolated child exactly as #2181 rules for any child — the copy follows the session, never the turn, and never loses work.

**Why this priority**: the founder's 10 Dec order makes #1979 agree with the #2181 package; a copy that broke stop or resume would fork the control plane.

**Independent Test**: steer, stop, resume, redirect and retry an isolated child through the delegate actions; observe one copy per session throughout.

**Acceptance Scenarios**:

1. **Given** a running isolated child, **When** it is redirected, revived or resumed, **Then** the same copy folder and branch are reused — never a second copy, and the session's server-only record still names the one copy.
2. **Given** `delegate action="stop_all"` over a tree of isolated children, **When** the stops land, **Then** every child's copy is kept — a Stop never removes a copy — and each child's stop notice names its copy folder and branch; a later resume of any child in the tree reuses its own copy.
3. **Given** more delegated children queued than the concurrency limit allows, **When** an isolated child waits in the queue, **Then** no copy folder exists for it until it is admitted.
4. **Given** a completed isolated child with a kept copy, **When** the parent delegates the same task again (a retry), **Then** the retry is a new session with a fresh copy from the current base, and the old kept copy is untouched and still reported by the old session's `status`.

### User Story 7 — An isolated child installs into its own folder (#1050) (Priority: P2)

Workspace-scope environment installs share one folder today. An isolated child's turn root is its copy, so its installs land inside the copy and cannot clobber a sibling's.

**Why this priority**: expected to fall out of CA-4 A with no product code (D7 A); the reproduction test decides — reproduce first, close with the test if it already passes.

**Independent Test**: the RED reproduction test installs in two isolated siblings and asserts two separate install folders; plus one hands-on row.

**Acceptance Scenarios**:

1. **Given** two isolated sibling children, **When** each runs `environment_setup` for the same tool, **Then** each install lands under its own copy folder and neither sees the other's install.

### User Story 8 — git ships in the release image (Priority: P2)

The standard Docker image has no git, so isolation would be refused there forever. The founder chose to add git to the image (FQ-1979-1 B), owned by Team B inside this epic.

**Why this priority**: without it the feature does not exist in the install most cloud users get; the change is one package plus a security read of it.

**Independent Test**: build the image; `git --version` works inside it; an isolation request succeeds in a Docker install.

**Acceptance Scenarios**:

1. **Given** the release image built from this change, **When** a container runs `git --version`, **Then** it prints a version, and a `delegate` call with isolation is not refused with the missing-git text.

---

## UI Screens and States

Removed: no UI surface under the default (F1 A — "no screen"; the kept copy is named in the hand-back message the chat already shows). A frontend lane opens only if the founder answers F1 with B or C; see the F1 section for what would change.

## User Journey

A person watches a helper work in their workspace, as today. The only visible differences, all in chat: the delegation may answer with a refusal sentence when isolation is impossible; the hand-back of a changed helper names a folder, a branch and a base commit instead of only a summary; a helper's stop notice may name a kept copy. A person who wants a kept helper's changes merges the named branch in their own terminal, then deletes the copy folder when done — Omnipus never merges and never deletes a changed copy on a timer.

## Accessibility and Keyboard

Removed: no UI surface (same reason as UI Screens and States).

## Design-System Components

Removed: no UI surface (same reason as UI Screens and States). If F1 opens a frontend lane, the design-system check runs there before any component is chosen.

## Security and User Promises

This feature touches `pkg/sandbox`, `pkg/gitevidence` and the shell's per-turn rules — security-lead focus areas (`pkg/sandbox`, `pkg/security`, `pkg/audit`). Three reviews are named by the rulings and are part of this epic's gate, not extras:

1. **S6 — the one `.git` grant.** An isolated child may run git and commit. The sandbox grants read-write to the *one* named repository's `.git` directory, nothing wider. This rides the existing per-turn policy seam (`pkg/tools/shell.go::turnKernelPolicy` → the filesystem policy and allow-roots the per-turn Landlock rules are derived from). It is a sandbox rule change: the security review (HARD-RULES R9) runs before build, and the result goes to the founder as a security note. Known consequence, accepted in the CA ruling and the same as Claude Code's documented behaviour: the copy shares the repository's `.git`, so a child can change that repository's other branches and refs.
2. **The git package in the release image (S4).** Adding git to `docker/Dockerfile.goreleaser` gets a security read of the added package, and the image-size change is reported on the epic.
3. **The git-guard point — who merges a kept branch (open item the CA left to this spec).** With the guard exactly as it is, no agent shell can run a mutating git command from any folder under a workspace's `work/` (`pkg/sandbox/gitguard.go::decideGit` → `enclosingProtectedWorkdir` keys on the working folder, and the whole `work/` tree is registered; only `log`, `blame`, `show`, `diff` pass). A parent agent therefore **cannot** merge a kept branch into a project repository that lives under `work/` — the epic's main use case. This spec states the rule, and changes no guard code: **a kept branch is merged by a person, outside Omnipus's agent sandbox.** The parent agent may inspect the branch read-only (allowed verbs), and Omnipus never merges (settled: no automatic merge, S2/S3). Any future change that would let an agent merge (narrowing the guard, or an engine-side merge step) is out of scope here, needs the Sonnet security review and the founder's yes, and is not proposed by this spec. A BDD scenario and a test row pin this (Scenario "Parent cannot merge a kept branch under work/", dataset D5).
4. **Sources are project repositories only (defensive requirement).** The isolation source and the one `.git` grant are valid only for a repository that belongs to the workspace's own project files. A repository Omnipus itself keeps for its own record-keeping — the workspace evidence repository, or anything inside it — is refused as a source before any copy is created or any access granted (FR-028, refusal R9). The named folder must itself be the repository; Omnipus resolves where the repository's metadata actually lives and grants only that resolved repository — never a plain folder, and never a different store than the one resolved. The existing guard stays unchanged; this is source and grant validation at admission, not a new shell rule.
5. **Engine git runs without repository-supplied callbacks (defensive requirement).** Every engine git operation on a copy — create, inspect, check, remove — runs with repository-supplied callbacks (hooks, configured helpers) disabled, because those operations carry engine authority and must never hand that authority to code a repository can choose (FR-029). Failures are still reported honestly with git's own output. This boundary is part of the pre-build security review's scope, with a real-git negative test (test order row 14).

Against `docs/security.md` and `docs/tools.md`: the feature widens what a delegated child may write (the one `.git` grant) and adds git to the image; both pages get matching updates (DOC-002, DOC-003). No approval flow changes: who is asked for an approval during an isolated child follows the #2181 B4 rule unchanged.

Also documented, not prevented (same minimalism as CA-8): a child that runs `git stash` in its copy touches the stash ref shared by all worktrees of that repository, and a child could create or move refs in the shared `.git`. These are known consequences of S6, recorded here and in the docs update; no new shell rule is added by this feature.

---

## Behavioral Contract

Primary flows:

- When a `delegate run` call carries `isolation.repo` and every check passes, the system creates the copy at admission and roots the child's turn in it.
- When a child is stopped — by its parent, by `stop_all`, by a redirect's stop half — the system keeps the copy and names it in the stop notice; a Stop never removes a copy (CA pre-ruling 14:53Z), and a resume, redirect or revival reuses that same copy.
- When an isolated child's run reaches a final end (done or failed) and the end-of-copy check finds it clean, the run end step removes the copy and its branch and says so in the hand-back.
- When the check finds changes, the copy is kept, reported in the hand-back and in `status`/`peek`, and never removed on a timer.
- When a third-party helper runs with isolation, the system starts its program with the copy as its working folder — working-folder separation, one path for Claude Code, Codex and OpenCode; for Claude Code and OpenCode this is not an added enforcement boundary (ADR-032), and Codex keeps its own sandbox.
- When a `delegate run` call has neither a requested nor an inherited isolation binding, the system behaves exactly as today.

Error flows:

- When any pre-launch refusal trigger fires (R1, R9, R2–R8, in the fixed order), the system refuses the call, starts no child, and creates no copy folder.
- When admission fails for a session already returned as queued, the system ends that session stopped with the exact deferred outcome text (D-A1…D-A3), releases the slot, and leaves no partial artifacts.
- When `git worktree add` fails, the system reports git's own output quoted and leaves no partial folder.
- When the end-of-copy check cannot decide (for example the copy folder vanished), the system reports the check as failed visibly in the hand-back and keeps whatever exists — it never guesses "clean".
- When removal is deferred or fails, the copy stays, and the hand-back and `status` say so; nothing retries removal automatically.

Boundary conditions:

- When the repository has a cached remote default branch, the copy is based on that commit — even when the local HEAD is detached elsewhere; when it has no cached default, on the repository's current HEAD commit; the hand-back names the base commit either way (CA-7 A — no fetch, ever).
- When the caller is itself an isolated child, isolation for its helpers is refused (R5); a helper call without isolation inherits the parent's copy.
- When a queued isolated child is admitted, the copy is created then — never at queue time.

## Edge Cases

- What happens when two isolated helpers are delegated at the same moment? Expected: two copies, two branches, both admitted — the branch names are derived from unique session ids, and each copy gets its own run-lock key.
- What happens when the named repository is inside another child's copy folder? Expected: refusal R7.
- What happens when the repository path is a symlink pointing outside the workspace? Expected: refusal R1 (the resolved location must stay inside the workspace).
- What happens when the repository is a git repository with an unborn HEAD (no commits)? Expected: refusal R3.
- What happens when only gitignored files changed in the copy? Expected: the copy counts as clean and is removed (gitignored files do not keep a copy — same rule as Claude Code's documented sweep behaviour).
- What happens when the base commit named in a kept hand-back no longer exists (the person reset the repository)? Expected: `status` still reports the kept fields; the copy stays; nothing re-checks the base.
- What happens when a gateway restart cuts an isolated child off? Expected: the copy stays on disk either way (a restart is not a run end). A third-party worker is left stopped by the existing boot rule (`pkg/agent/boot_helper_resume.go::resumeRestartHelper` resumes eligible *native* helpers only), and an eligible native helper is resumed into the same copy; `status` still reports the binding. No sweep touches any copy (CA-9 B — crash leftovers are a debt-list item, not new deletion code).
- What happens when a person deletes the owning session outright (a web or REST delete)? Expected: a delete is not a run end, so the copy is not removed — only the run end step removes, and only a clean final end (CA pre-ruling). The copy becomes an unowned leftover on the disk-use debt list, findable under `children/`; nothing sweeps it.
- What happens when an isolated child is delegated a task with a goal? Expected: goals, criteria and judging work unchanged; isolation changes only where the files are.

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not silently fall back to a shared folder when isolation cannot be delivered, because the CA ruled an explicit request is refused with a clear message, never silently shared (the existing ladder's degrade-to-subfolder rung must be unreachable for isolation requests).
- The system must not merge anything automatically, because go-git cannot merge and a wrong merge can silently overwrite a sibling's work (settled S2/S3).
- The system must not remove any copy — changed or clean — on a Stop, because a Stop is resumable and the copy is what a resume continues in (CA pre-ruling 14:53Z).
- The system must not remove a kept copy on any timer or sweep, because kept work is removed only by the parent agent's or the person's explicit action (settled S3, CA-9 B).
- The system must not accept a source repository that Omnipus itself owns for its own record-keeping, because the isolation grant must never widen to Omnipus's own stores; sources are project repositories only (FR-028; the formal security review covers this boundary).
- The system must not let engine git operations execute programs a repository supplies (hooks, configured helpers), because engine git runs with engine authority, outside the child's confinement (FR-029; covered by the pre-build security review).
- The system must not fetch from any remote, because a network step would add an egress question the rulings did not take (CA-7 A).
- The system must not change the git guard, add a worktree lock, add a `.worktreeinclude` mechanism, or add git-redirection checks, because CA-8 and CA-2 A ruled the minimal set; any guard change needs the Sonnet security review and the founder.
- The system must not reuse or modify the existing `OpenIsolatedCheckoutAtCommit`/`RemoveIsolatedCheckout` symbols for this feature, because the plan-engine resume path depends on their exact degrade-and-force semantics; the feature adds new functions beside them (S9 and the map's risk note).
- The system must not build a fourth worktree implementation, a merge engine, a shared build cache or a new settings key; `pkg/agent/runner/worktree.go` stays on the structural-debt list (CA brief, S9).
- The system must not offer `isolation` on any `delegate` action other than `run` (contract shape: one optional object on the run action only).

### Machine-Verifiable Constraints

**Error codes / messages**: each pre-launch refusal trigger produces exactly its listed text, with the listed substitutions, and no child session record and no copy folder are created. The S5 text is binding verbatim. Deferred admission failures (D-A1…D-A3) produce exactly their listed text on the existing session; a queued session is never retroactively answered with "no session".

**Contract shape**: `DelegateRunAction` gains exactly one optional property `isolation` (object, `additionalProperties: false`, one required property `repo`, string, `minLength: 1`). `DelegateStatusResponse` and `DelegatePeekResponse` each gain exactly the three optional fields `isolation_path`, `isolation_branch`, `isolation_changed`, whose presence follows the state table above. No other contract file changes under the default. The generated types are regenerated; `pkg/api/generated/adr091_contract_test.go::TestContract_ADR091_DelegateRunActionRejectsWait` stays green.

**Copy location**: every copy folder is created at `workspaces/<workspace-id>/children/<child-session-id>/` — never under `work/` (CA-2 A), never inside a repository.

**Branch and base**: the branch is `worktree-<child-session-id>`, created from the repository's cached `origin/HEAD` commit when one exists, else from its current HEAD commit — the cached default wins even when the local HEAD is detached elsewhere (CA-7 A). The hand-back names the base commit, and every later clean/changed comparison runs against the base saved at admission, never against a re-resolved ref.

**Disposal**: only the run end step removes a copy; only after a final end (done or failed); only when the check finds the copy clean; only when no background process of the run and no inheriting helper is still using the copy; and only when no steering or replacement decision on the outcome is pending (FR-025…FR-027). A Stop removes nothing.

**Ordering**: a queued child creates no copy; the copy exists before the child's first turn runs; the end-of-copy check runs before the completion disposition publishes; no disposal happens while the outcome decision is pending.

**Scope boundaries**: the system MUST NOT accept an absolute path, a `..` segment, an out-of-workspace resolution, an engine-owned record-keeping repository, or a `children/`-inside path as `isolation.repo`, and MUST NOT start a child for a refused call.

## Integration Boundaries

### git (system binary)

- **Data in / out**: engine-internal git calls (`git worktree add`, `git worktree remove`, ref and status reads) run from Omnipus's own code with a scrubbed environment — the same pattern the existing ladder uses; the child's *own* git commands run inside its copy through its normal shell. Engine git operations never execute anything a repository supplies — no hooks, no configured helpers (FR-029): a scrubbed environment alone is not a substitute for that rule.
- **Contract**: none (system binary, not a wire surface). Availability is probed before admission (R4).
- **On failure**: refusal R8 or a deferred admission outcome (create), or a visible hand-back line (check); never a silent degrade.
- **Development**: real git in tests (the ladder's tests already do); no git mock.

### The child's runtime (native and third-party)

- **Data in / out**: the turn root (native) or working folder (third-party) is the copy; everything downstream — file tools, shell, Landlock rules, installs — reads it through the existing `TurnWorkspaceDir` seam.
- **Contract**: `DelegateRunAction.yaml` (request), `DelegateStatusResponse.yaml` / `DelegatePeekResponse.yaml` (kept copy), `SessionMessageHandback.yaml` unchanged (hand-back text).
- **On failure**: refusals R1–R8; a lost copy folder is reported, never re-created silently.
- **Development**: real CLIs for third-party rows; the existing runner drivers are the integration seam (lane B2).

---

## Ambiguity Warnings

None. Every point this spec needs is settled by the binding inputs, and the two open founder questions (F1, F3) have their own sections with defaults that keep the spec complete without them. Two proposals made here by the spec author are marked for the CA's spec check, not ambiguities: the exact field names `isolation_path` / `isolation_branch` / `isolation_changed` (CA-6 fixed the *count and meaning*, not the names), and the branch name `worktree-<child-session-id>` (the CA withdrew `omnipus/<child-id>` in favour of the Claude Code `worktree-<name>` shape; the child session id is the only caller-independent name this product has).

---

## BDD Scenarios

### Feature: Delegation — isolated workspace per child (worktree)

#### Scenario: Isolated helper works in its own copy on its own branch

**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a workspace whose `work/my-project` is a git repository with commits and a cached `origin/HEAD`
- **And** the calling agent may delegate to the target
- **When** the agent calls `delegate` with `action: run`, a task, and `isolation.repo` set to `work/my-project`
- **Then** the child is admitted and runs with its copy at `workspaces/<workspace>/children/<child-session>/`
- **And** the copy is on a new branch `worktree-<child-session-id>` based on the repository's cached default-branch commit
- **And** a file the child writes lands inside the copy folder, not in the shared `work/` tree

#### Scenario: Child commits inside its copy

**Traces to**: User Story 1, Acceptance Scenario 2
**Category**: Happy Path

- **Given** a child admitted with an isolated copy of `work/my-project`
- **When** the child's shell runs `git add -A` and `git commit -m "fix"` inside the copy folder
- **Then** the commit succeeds and lands on branch `worktree-<child-session-id>`

#### Scenario: Two isolated helpers on one repository run in parallel

**Traces to**: User Story 1, Acceptance Scenario 3
**Category**: Alternate Path

- **Given** a repository with commits and two helper sessions delegated with isolation on it
- **When** both helpers are admitted
- **Then** two distinct copy folders and two distinct branches exist
- **And** both helpers run at the same time instead of queueing on a shared folder

#### Scenario: Third-party helper starts in the copy (Claude Code, Codex, OpenCode)

**Traces to**: User Story 1, Acceptance Scenario 4
**Category**: Alternate Path

- **Given** a `subagent_3p` worker whose program is one of claude-code, codex or opencode
- **When** the parent delegates to it with isolation on a repository
- **Then** the copy is created before the program starts
- **And** the program's working folder is the copy, for each of the three programs alike

#### Scenario: Clean helper's copy and branch are removed

**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a child finishing its isolated run with no tracked change, no untracked file and no new commit
- **When** the run reaches its final end and the run end step applies the check
- **Then** the copy folder is gone and the branch is gone
- **And** the hand-back contains the exact clean line `…left <repo> unchanged, so its isolated copy and branch were removed.`

#### Scenario: Stop never removes a child's copy

**Traces to**: User Story 2, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a running isolated child whose copy has no changes
- **When** its parent stops it
- **Then** the copy folder and branch still exist on disk
- **And** the stop notice contains the exact line `Its isolated copy is kept for when it resumes: folder <path>, branch <branch>. Nothing was merged.` with the real values
- **But** no branch or folder was deleted by the stop

#### Scenario: Changed helper's copy is kept and named in the hand-back

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a child that edited a tracked file in its copy
- **When** the child finishes
- **Then** the copy folder still exists and the branch still exists
- **And** the hand-back names the folder, the branch and the base commit, and contains the sentences `Its changes are kept, not merged` and `Your own uncommitted edits in <repo> were not part of the copy.`
- **But** no timer or sweep removes the copy afterwards

#### Scenario: Status and peek report a kept copy

**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a completed child with a kept copy
- **When** the parent reads `delegate action="status"` and `delegate action="peek"` for it
- **Then** both responses carry `isolation_path`, `isolation_branch` and `isolation_changed: true`
- **And** for a completed child whose copy was removed, both responses carry none of the three fields

#### Scenario: Parent cannot merge a kept branch under work/ — a person merges

**Traces to**: User Story 3, Acceptance Scenario 3
**Category**: Error Path

- **Given** a kept copy whose repository lives at `work/my-project` inside the workspace
- **When** the parent agent runs a shell command `git merge worktree-<child-session-id>` with its working folder under `work/`
- **Then** the shell refuses the command as a protected-evidence-repo mutation
- **And** a read-only `git log worktree-<child-session-id>` from the same folder is allowed
- **But** Omnipus merges nothing, on any surface

#### Scenario: Absolute repo path refused

**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Error Path

- **Given** a parent calling `delegate` with `isolation.repo` set to an absolute path
- **When** the call is validated
- **Then** the call fails with refusal text R1 exactly
- **And** no child session record exists and no folder exists under `children/`

#### Scenario: Repo path that escapes the workspace refused

**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a symlink inside the workspace pointing to a folder outside it, named as `isolation.repo`
- **When** the call is validated
- **Then** the call fails with refusal text R1 exactly

#### Scenario: Path inside the copies folder refused

**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an earlier child's copy under `children/`
- **When** a parent calls `delegate` with `isolation.repo` naming a path under `children/`
- **Then** the call fails with refusal text R7 exactly

#### Scenario: Not-a-repository refused

**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Error Path

- **Given** a workspace folder `work/notes` that exists but is not a git repository
- **When** a parent delegates with `isolation.repo` set to `work/notes`
- **Then** the call fails with refusal text R2 exactly

#### Scenario: Repository without commits refused

**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Edge Case

- **Given** a freshly initialised repository at `work/empty` with no commits
- **When** a parent delegates with `isolation.repo` set to `work/empty`
- **Then** the call fails with refusal text R3 exactly

#### Scenario: Missing git refused with the S5 text word for word

**Traces to**: User Story 4, Acceptance Scenario 3
**Category**: Error Path

- **Given** a machine where no `git` binary is on the PATH
- **When** a parent delegates with isolation to a helper named Ray
- **Then** the call fails with exactly `Ray was not started: an isolated copy needs git, which is not installed here.`
- **And** no child session record exists

#### Scenario: Re-isolation from an isolated child refused

**Traces to**: User Story 4, Acceptance Scenario 4
**Category**: Error Path

- **Given** a child that itself works in an isolated copy
- **When** it delegates to its own helper with isolation
- **Then** the call fails with refusal text R5 exactly, naming the caller's copy path
- **And** the same call without the `isolation` field is admitted, with the helper working in the caller's copy

#### Scenario: Existing branch name refused

**Traces to**: User Story 4, Acceptance Scenario 5
**Category**: Edge Case

- **Given** a repository that already contains a branch named `worktree-<some-id>`
- **When** a delegation would derive that same branch name
- **Then** the call fails with refusal text R6 exactly
- **And** the existing branch is untouched

#### Scenario: Worktree creation failure refuses the whole call

**Traces to**: User Story 4, Acceptance Scenario 5
**Category**: Error Path

- **Given** a repository where `git worktree add` fails
- **When** a parent delegates with isolation
- **Then** the call fails with refusal text R8, quoting git's own output
- **And** no partial copy folder remains under `children/`

#### Scenario: Default path unchanged without the field

**Traces to**: User Story 5, Acceptance Scenario 1
**Category**: Happy Path

- **Given** two helpers delegated to the same folder without an `isolation` field
- **When** both run
- **Then** no folder exists under `children/` for either
- **And** the helpers take turns on the shared folder under the per-path lock, exactly as today

#### Scenario: isolation on a non-run action is schema-rejected

**Traces to**: User Story 5, Acceptance Scenario 2
**Category**: Error Path

- **Given** the contract set with `isolation` on `DelegateRunAction` only
- **When** a `delegate status` call carries an `isolation` field
- **Then** the call is rejected as schema-invalid before any action runs

#### Scenario: Redirect and resume reuse the same copy

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** a running isolated child with a copy and changes
- **When** its parent redirects it, then stops and resumes it
- **Then** the same copy folder and branch serve all three phases
- **And** no second copy folder or branch is ever created for the session

#### Scenario: stop_all keeps every isolated child's copy, named per child

**Traces to**: User Story 6, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a parent with two isolated helpers, one with changes and one clean
- **When** the parent calls `delegate action="stop_all"`
- **Then** both helpers are stopped and both copies still exist on disk
- **And** each stop notice names that helper's own copy folder and branch

#### Scenario: A queued isolated child creates no copy

**Traces to**: User Story 6, Acceptance Scenario 3
**Category**: Edge Case

- **Given** the concurrency limit is fully used
- **When** an isolated delegation is queued
- **Then** no copy folder exists while the child waits
- **And** the copy exists before the child's first turn runs after admission

#### Scenario: Retry of an isolated child starts fresh

**Traces to**: User Story 6, Acceptance Scenario 4
**Category**: Alternate Path

- **Given** a completed isolated child with a kept copy
- **When** the parent delegates the same task again with isolation
- **Then** a new session, a new copy folder and a new branch are created from the current base
- **And** the old copy is untouched and still reported by the old session's `status`

#### Scenario: Isolated sibling installs are separate (#1050)

**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** two isolated sibling children
- **When** each runs an `environment_setup` install for the same tool
- **Then** each install lands under its own copy folder
- **And** neither sibling's install folder contains the other's files

#### Scenario: Release image contains git

**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** the release image built with this change
- **When** a container runs `git --version`
- **Then** it prints a git version
- **And** an isolation request inside that install is not refused with the missing-git text

#### Scenario: Base is the cached remote default when one exists, else local HEAD

**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Edge Case

- **Given** two repositories, one with a cached `origin/HEAD` and one with no remote tracking refs
- **When** a copy is created in each
- **Then** the first copy is based on the commit `origin/HEAD` points to
- **And** the second is based on the repository's current HEAD commit
- **And** both hand-backs name their base commit

#### Scenario Outline: A third-party helper commits inside its copy

**Traces to**: User Story 1, Acceptance Scenario 4
**Category**: Alternate Path

- **Given** a `<program>` worker delegated with isolation on a repository
- **When** the worker's run makes a change and commits it inside the copy
- **Then** the commit lands on the copy's own branch inside the copy
- **And** the shared workspace tree shows no such change

**Examples**:

| program | note |
|---|---|
| claude-code | runs with its own permission checks off; the copy is working-folder separation, not an added boundary |
| opencode | same posture as claude-code |
| codex | keeps its own `workspace-write` sandbox; that its commit access works inside a linked copy is proven by this test, not assumed |

#### Scenario: Final end with a live background writer keeps the copy

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated child whose run reaches a final end that the check finds clean
- **And** a background process this run started in the copy is still writing there
- **When** the run end step decides the disposition
- **Then** the copy is kept and named, not removed
- **And** the hand-back reports that removal was deferred with the exact deferred line
- **But** the background process is not killed by the disposition

#### Scenario: A running inheriting helper defers the parent's clean removal

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated parent at a clean final end whose copy is still in use by one of its own inheriting helpers
- **When** the run end step decides the disposition
- **Then** the removal is deferred: the copy stays on disk and the deferral is visible in the hand-back
- **And** after the last inheriting helper ends, the run end step runs the check once and applies the one removal rule to the result

#### Scenario: Steering before the completion decision defers disposal

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated child finishing clean while a steering instruction is still pending for it
- **When** its completion decision has not been accepted yet
- **Then** no removal happens while that decision is pending
- **And** the disposal runs only after the outcome decision is final, following the one removal rule

#### Scenario: A replaced execution cannot dispose the copy

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated child whose execution was replaced by a newer one while an older completion attempt was in flight
- **When** the stale attempt reaches its disposal step
- **Then** the stale attempt removes nothing
- **And** the copy's disposition is decided only by the currently accepted execution outcome

#### Scenario: Queued isolated child fails visibly at admission

**Traces to**: User Story 4, Acceptance Scenario 6
**Category**: Error Path

- **Given** an isolated request returned as queued with its session id
- **When** admission runs and the request no longer passes validation
- **Then** the existing session ends stopped with the exact text D-A1
- **And** the concurrency slot is released and no partial copy folder or stray branch remains

#### Scenario: Repository changed while queued fails at admission

**Traces to**: User Story 4, Acceptance Scenario 6
**Category**: Edge Case

- **Given** a queued isolated request whose repository is moved while it waits
- **When** the queued session is promoted
- **Then** the session ends stopped with the exact text D-A1 and the reason names what no longer holds
- **But** the already-returned session id is never retroactively withdrawn

#### Scenario: Stop during copy creation leaves no partial artifacts

**Traces to**: User Story 4, Acceptance Scenario 6
**Category**: Edge Case

- **Given** an isolated child whose copy is being created at admission
- **When** a Stop lands during that creation
- **Then** the creation attempt is aborted and the partial artifacts are removed
- **And** the stop notice reports that no copy exists

#### Scenario: Omnipus's own record area refused as source

**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Error Path

- **Given** a workspace with its own record-keeping repository, or any folder inside it
- **When** a parent names that path as `isolation.repo`
- **Then** the call is refused with text R9 exactly
- **And** no copy is created and no git-metadata access is granted for it

#### Scenario: Engine git operations run without repository-supplied callbacks

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** a project repository that carries its own hook scripts and helper configuration
- **When** Omnipus creates, inspects, checks or removes a copy in it
- **Then** the engine operations complete without running any of those scripts or helpers
- **And** any engine-operation failure is still reported with git's own output quoted

#### Scenario: Turns without isolation keep today's resolution

**Traces to**: User Story 5, Acceptance Scenario 1
**Category**: Edge Case

- **Given** every turn type the work-folder resolver serves, none of them carrying a requested or inherited isolation binding — native top-level and delegated-child turns, external-CLI dispatches initial and resumed, verifier turns rooted at their agent home, Omnipus's own turns, plan-resumed members, and the resolver's refusal and failure branches
- **When** each turn resolves its work folder
- **Then** every answer is exactly today's: the same folder, the same workspace id, the same refusal, the same override precedence
- **And** a turn that follows an isolated turn does not inherit its copy as a root

#### Scenario: Goal evidence reads the isolated copy

**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** a goal-bearing isolated child that wrote its artifact only inside its copy, while the shared folder holds a different file at the same relative path
- **When** the acceptance criteria are checked and the goal is adjudicated
- **Then** the evidence, the machine checks and the verifier read the copy at the saved base — not the shared folder's file
- **And** an equivalent non-isolated goal is judged against the shared folder exactly as today

#### Scenario: A gateway restart keeps the binding and the copy

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated child with a copy when the gateway restarts
- **When** the boot pass runs
- **Then** the copy folder and branch still exist and `status` still reports the same three values
- **And** an eligible native helper is resumed into the same copy, while a third-party worker is left stopped with its copy kept

#### Scenario Outline: A retry keeps the starter kind of the run it retries

**Traces to**: User Story 6, Acceptance Scenario 4
**Category**: Alternate Path

- **Given** a `<run kind>` that ended and is retried under the delegation policy
- **When** the retry's authority and approval attendance are decided
- **Then** the retry records the starter kind of the run it retries — `<expected starter>` — and the attendance outcome is `<expected attendance>`

**Examples**:

| run kind | expected starter | expected attendance | gap |
|---|---|---|---|
| plan member retried after a failure | the failed run's own delegation budget and depth, not a fresh allowance | judged under the plan's own authority facts | #1261 gap 1: a retry must not reset the delegation limit saved from the failed run |
| plan step reassigned after a person approved the plan | the assignee's own permission line governs; the plan approval alone is not standing authority for the new assignee | attendance follows the B4 rule for who started the step | #1261 gap 2 |
| automatic self-created task retried after an ordinary failure | agent, with the self-task exemption it was created with | the exemption is not lost by marking the retry as a fresh direct run | #1261 gap 3 |
| task a person started, retried | person (a person's retry is a person start, D8 A) | attendance follows the B4 rule for a person start; the retry does not depend on the original creating agent's permission line | #1261 gap 4 |

### Test Hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit | Refusal order and texts; path resolution; branch/base selection; clean-vs-changed decision; session record write/read | The contract's exact texts and the decision rules, in isolation |
| Integration | Launch → admission → copy creation → turn root → completion disposition; external-CLI run folder and lock key; stop/resume/redirect over a copy; disposal ownership (background writer, borrower, pending steering, replaced execution); deferred admission outcomes; protected-source refusal; engine git callback policy; goal evidence; restart binding | The seams: launcher, resolver, completion, external dispatch, verifier/judge evidence |
| Contract | `DelegateRunAction`, `DelegateStatusResponse`, `DelegatePeekResponse` against the schemas; regeneration diff; tool-schema and description parity | Hard Constraint #8 |
| E2E | Delegation with isolation on a real repository, native and one third-party CLI | The user-visible behaviour, including the git-guard merge refusal |

Integration assertions must observe the real outcomes — the folder on disk, the branch in the repository, the session binding, the parent notice text and the released slot — never only a function's return value. Race rows (background writer, borrower, steering-in-flight) use deterministic barriers, not timing windows.

### Hands-on UAT rows (written at spec time)

| Row | Acceptance criterion | Steps | Expected result | Affected area | Validator critical path | Automation candidate |
|---|---|---|---|---|---|---|
| H1 | US-1 AS1 | In a workspace with a real project under `work/`, ask an agent to delegate a coding helper with isolation | Helper works in its own copy; the shared tree is untouched; chat shows the delegation line | `delegate` run path (native) | Re-drive the delegation on its own instance; check the copy folder and branch exist while running | Yes — stable after RED |
| H2 | US-2 AS1 | Delegate a read-only helper with isolation, let it finish | Copy and branch gone; hand-back carries the clean line | Completion disposition | Re-drive and inspect the folder list and the hand-back text | Yes |
| H3 | US-3 AS1+AS2 | Delegate a helper that edits a file; read `status` after completion | Copy kept; hand-back names folder, branch, base; `status` shows the three fields | Completion + status/peek | Re-drive; compare the three fields against the folder and branch on disk | Yes |
| H4 | US-1 AS4 | Delegate the same task to a third-party worker with isolation | Program runs with the copy as its working folder; its changes land in the copy | External dispatch (B2) | Re-drive with the same CLI on its own account | Partially — needs a real CLI key |
| H5 | US-4 AS1/AS2 | Ask an agent to delegate with isolation to a folder that is not a repository | Refusal text R2 appears in chat; no helper starts | Refusal surface | Re-drive the same bad call | Yes |
| H6 | US-6 AS1 | Stop a working isolated helper mid-task, then resume it | Same copy folder before and after; work continues where it stopped | Stop/resume over a copy | Re-drive stop and resume; compare folder and branch ids | No — timing-sensitive |
| H7 | US-3 AS3 (git-guard point) | After H3, ask the parent agent to merge the kept branch; then merge it as a person in a terminal | Agent's merge attempt is refused; the person's merge succeeds outside Omnipus; the copy can then be removed | Shell guard + person merge | Re-drive the agent attempt; the person merge is the validator's own terminal | The agent-refusal half: yes |
| H8 | US-5 AS1 | Delegate without isolation; run the pre-change regression set | Behaviour identical to today; no `children/` folder | Default path | Re-drive a plain delegation | Yes — permanent regression row |
| H9 | US-8 AS1 | In a real Docker install of the release image, ask an agent to delegate with isolation | The image's git works; the copy is created; no missing-git refusal | Release image (FR-019) | Validator re-drives on its own Docker install | Partially — needs the built image |
| H10 | US-7 AS1 | In two isolated sibling sessions, run an `environment_setup` install of the same tool | Two separate install folders, one per copy; neither sees the other's | `environment_setup` under a copy | Re-drive one sibling's install and inspect both folders | Yes |

### Test Implementation Order

| Order | Test Name | Level | Traces to BDD Scenario | Description |
|---|---|---|---|---|
| 1 | delegate_run_isolation_refusals | Unit | All R1–R8 scenarios | Exact texts, fixed order, no session record, no folder |
| 2 | delegate_run_isolation_contract | Contract | isolation on a non-run action is schema-rejected | Schema validation incl. `additionalProperties: false` |
| 3 | isolation_branch_and_base | Unit | Base is the cached remote default… | Branch name derivation; base selection both ways; hand-back names the base |
| 4 | isolation_clean_vs_changed | Unit | Clean helper's copy…; Changed helper's copy… | The decision table incl. gitignored-only and check-failure cases |
| 5 | isolation_turn_root | Integration | Isolated helper works in its own copy… | Resolver override roots the child turn in the copy; default turns untouched |
| 6 | isolation_lifecycle | Integration | Redirect and resume…; stop_all…; queued…; retry… | One copy per session across controls; queue creates nothing |
| 7 | external_isolation_lock | Integration | Third-party helper starts in the copy…; Two isolated helpers… | Copy as work folder; lock key per copy |
| 8 | gitguard_merge_refusal | Integration | Parent cannot merge a kept branch under work/… | Agent merge refused; read verbs allowed |
| 9 | environment_setup_isolated_repro | Integration | Isolated sibling installs are separate… | The #1050 reproduction test (D7 A: close with it if green) |
| 10 | isolation_e2e_native_and_3p | E2E | H1/H3 rows | Real repository, real delegation |
| 11 | TestIsolationDisposalOwnership | Integration | Final end with a live background writer…; A running inheriting helper…; Steering before the completion decision…; A replaced execution cannot dispose… | The run end step owns removal; deferral, visibility, no stale disposal |
| 12 | TestIsolationStopKeepsCopy | Integration | Stop never removes a child's copy; stop_all keeps every…; Stop during copy creation… | Stop keeps and names every copy; creation-time stop leaves no partials |
| 13 | TestIsolationProtectedSourceRefused | Integration | Omnipus's own record area refused as source | R9 refusal before any copy or grant; resolved-metadata identity only |
| 14 | TestEngineGit_NoRepositoryCallbacks | Integration | Engine git operations run without repository-supplied callbacks | Real git: engine operations succeed with callbacks disabled; failures honest |
| 15 | TestIsolationDeferredAdmission | Integration | Queued isolated child fails visibly at admission; Repository changed while queued…; (plus the D-A3 record-failure row) | Deferred outcomes D-A1…D-A3; slot release; partial-artifact cleanup |
| 16 | TestDelegateIsolationToolParity | Contract + Integration | Status and peek report a kept copy; isolation on a non-run action is schema-rejected | Real `delegate` execution: schema, description text, presence table, input shapes (null/scalar/empty/wrong-type/unknown field/multi-trigger) |
| 17 | TestGoalEvidenceReadsIsolatedCopy | Integration | Goal evidence reads the isolated copy | Criteria, machine check and verifier resolve the copy at the saved base; conflicting shared-folder artifact cannot pass |
| 18 | TestExternalCommitInCopy | Integration (live CLIs) | A third-party helper commits inside its copy | Per-program commit proof; Codex's live outcome proven here, never assumed |
| 19 | TestRetry1261_MemberRetryKeepsDelegationBudget | Unit | A retry keeps the starter kind… (gap 1) | The retried member keeps the failed run's delegation budget and depth |
| 20 | TestRetry1261_ReassignmentAuthorityAndAttendance; TestRetry1261_SelfTaskRetryKeepsExemption; TestRetry1261_PersonStartedRetryIsPersonStart | Unit | A retry keeps the starter kind… (gaps 2–4) | Authority and attendance per D8 A for each gap; failing-first before RED |
| 21 | TestIsolationRestartBinding | Integration | A gateway restart keeps the binding and the copy | Binding and copy survive; native resume reuses, external stays stopped |
| 22 | TestTurnRoot_NoIsolation_PreservesExistingResolution | Integration | Turns without isolation keep today's resolution | Every resolver-served turn type keeps today's answer; no root leak between turns |

### Test Datasets

#### Dataset D1: isolation.repo validation

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | `work/my-project` (existing git repo) | Valid representative | Child admitted; copy created | BDD Scenario: Isolated helper works in its own copy… | Happy path |
| 2 | Field absent | Null / nil | Today's behaviour exactly | BDD Scenario: Default path unchanged… | The off switch is absence (CA-3) |
| 3 | `/etc` (absolute) | Out of range | Refusal R1, no session | BDD Scenario: Absolute repo path refused | |
| 4 | `work/../secrets` | Traversal | Refusal R1, no session | BDD Scenario: Absolute repo path refused | |
| 5 | Symlink inside the workspace → outside | Special name | Refusal R1, no session | BDD Scenario: Repo path that escapes… | Resolution rule: symlinks followed |
| 6 | `children/<other-session>` | Scope boundary | Refusal R7, no session | BDD Scenario: Path inside the copies folder refused | |
| 7 | `work/notes` (plain folder) | Wrong type | Refusal R2, no session | BDD Scenario: Not-a-repository refused | The named folder itself must be the repository; no upward search |
| 8 | `work/ghost` (does not exist) | Missing file | Refusal R2, no session | BDD Scenario: Not-a-repository refused | Same text, honestly ("is not a git repository") |
| 9 | `work/empty` (repo, unborn HEAD) | Zero state | Refusal R3, no session | BDD Scenario: Repository without commits refused | |
| 10 | `""` (empty string) | Empty | Schema-level rejection (`minLength: 1`) | BDD Scenario: isolation on a non-run action… | Contract, not a runtime text |
| 11 | git not on PATH | Dependency failure | Refusal R4 verbatim, no session | BDD Scenario: Missing git refused… | S5 binding text |
| 12 | `worktree-<id>` branch already in repo | Duplicate | Refusal R6, branch untouched | BDD Scenario: Existing branch name refused | |
| 13 | `git worktree add` fails | Dependency failure | Refusal R8 with git output quoted; no partial folder | BDD Scenario: Worktree creation failure… | |
| 14 | Caller is an isolated child | State | Refusal R5; same call without the field admitted | BDD Scenario: Re-isolation from an isolated child refused | |
| 15 | `work` itself (Omnipus's record-keeping repository) | Scope boundary | Refusal R9, no session, no access granted | BDD Scenario: Omnipus's own record area refused as source | CRIT-002 |
| 16 | A folder inside the record-keeping repository | Scope boundary | Refusal R9, no session, no access granted | BDD Scenario: Omnipus's own record area refused as source | CRIT-002 |
| 17 | `isolation: null` | Wrong type | Schema-level rejection | BDD Scenario: isolation on a non-run action… | Field is absent-or-object |
| 18 | `isolation: "work/my-project"` (scalar) | Wrong type | Schema-level rejection | BDD Scenario: isolation on a non-run action… | |
| 19 | `isolation: { repo: 5 }` (wrong type) | Wrong type | Schema-level rejection | BDD Scenario: isolation on a non-run action… | |
| 20 | `isolation: { repo: "work/my-project", mode: "worktree" }` (unknown nested field) | Additional property | Schema-level rejection (`additionalProperties: false`) | BDD Scenario: isolation on a non-run action… | No mode enum exists (CA-3) |
| 21 | Absolute path on a machine without git (two triggers) | Multiple triggers | R1 fires first — the fixed order decides | BDD Scenario: Absolute repo path refused | One deterministic outcome |

#### Dataset D2: base and branch selection

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Repo with cached `origin/HEAD` | Min (one remote default) | Base = that commit; hand-back names it | BDD Scenario: Base is the cached remote default… | CA-7 A |
| 2 | Repo with remotes but no cached `origin/HEAD` | Missing ref | Base = current HEAD commit | BDD Scenario: Base is the cached remote default… | |
| 3 | Repo with no remote at all | Zero state | Base = current HEAD commit | BDD Scenario: Base is the cached remote default… | |
| 4 | Cached `origin/HEAD` **and** a detached local HEAD elsewhere | Precedence | Base = the cached default commit — the cached default wins (FR-008); assert the exact commit id | BDD Scenario: Base is the cached remote default… | MIN-001 fix |
| 5 | Detached local HEAD with no cached default | Unusual state | Base = the detached HEAD commit; assert the exact commit id | BDD Scenario: Base is the cached remote default… | No fetch ever (CA-7 A) |
| 6 | Two delegations at once | Concurrency | Two distinct branch names, no collision | BDD Scenario: Two isolated helpers… | Session ids are unique |

#### Dataset D3: end-of-copy disposition

| # | Input (state found in the copy) | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Nothing changed | Min | Copy + branch removed; clean hand-back line | BDD Scenario: Clean helper's copy… | Compared against the base saved at admission (FR-036), never a re-resolved ref |
| 2 | Tracked file modified | One change | Kept; hand-back names folder/branch/base | BDD Scenario: Changed helper's copy… | |
| 3 | Untracked file added only | One change | Kept | BDD Scenario: Changed helper's copy… | Untracked counts as changed |
| 4 | New commit only, tree clean | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 5 | Only gitignored files differ | Near-clean | Removed (clean) | BDD Scenario: Clean helper's copy… | Gitignored does not keep a copy |
| 6 | Copy folder vanished before the check | Missing file | Check reported as failed in the hand-back; nothing re-created | BDD Scenario: Changed helper's copy… (never guesses "clean") | Behavioral Contract, error flows |
| 7 | Change staged only (index staged, working tree matches it) | One change | Kept | Dataset D3, compared against the saved base | Staged work is changed work |
| 8 | Tracked file deleted | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 9 | Tracked file renamed | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 10 | Clean copy, but removal fails partway (branch delete fails after the folder is gone, or the reverse) | Partial failure | Remains kept and named; exact partial-removal line; no automatic retry | BDD Scenario: Final end with a live background writer… (visibility rule, FR-027) | |
| 11 | Gateway restart between the check and the removal | Interrupted boundary | Binding survives; the run end step re-decides the disposition; nothing is swept | BDD Scenario: A gateway restart keeps the binding and the copy | |
| 12 | Source ref moved after admission (`origin/HEAD` advanced) | Stale comparison | Disposition still compares against the saved admission base | BDD Scenario: Changed helper's copy… | FR-036 |

#### Dataset D4 (regression): the default delegation path

| # | Input | Previous Behaviour | Must Still Produce | Traces to |
|---|---|---|---|---|
| 1 | `delegate run` without `isolation` | Shared folder, existing refusal paths; native helpers keep their concurrency; the external per-path lock serialises same-folder external runs | Identical, and no `children/` folder | Regression: delegation default |
| 2 | `delegate status` / `peek` on a non-isolated child | Current fields and prose only | No `isolation_*` fields present; prose unchanged | Regression: status/peek shape |
| 3 | Plan-engine resume (`OpenIsolatedCheckoutAtCommit` path) | Existing degrade-and-force semantics | Unchanged — new functions added beside, old symbols untouched | Regression: plan-engine resume |
| 4 | Contract test `TestContract_ADR091_DelegateRunActionRejectsWait` | `wait`/`allow_blocking_question` rejected | Still rejected after the field is added | Regression: contract shape |
| 5 | Any turn with no requested or inherited isolation binding — every resolver-served turn type | Today's folder, workspace id, refusals, override precedence | Identical for each type; no root leak from a preceding isolated turn | Regression: turn-root resolution (FR-035, test order row 22) |

#### Dataset D5: engine git callback policy (CRIT-003)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Project repository carrying its own hook scripts and helper configuration | Repository-supplied callbacks present | Engine create, inspect, check and remove succeed; none of the callbacks run with engine authority | BDD Scenario: Engine git operations run without repository-supplied callbacks | Real git; negative proof, per FR-029 |
| 2 | Same repository, and an engine operation fails for an unrelated reason | Failure honesty | The failure is reported with git's own output quoted | BDD Scenario: Engine git operations… | No silent degrade |

#### Dataset D6: deferred admission outcomes (MAJ-002)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Repository moved or removed while queued | State change at admission | Session ends stopped with D-A1; slot released; no partial artifacts | BDD Scenario: Repository changed while queued fails at admission | |
| 2 | Repository no longer a project repository at admission | State change at admission | D-A1 with the reason named | BDD Scenario: Queued isolated child fails visibly at admission | The R1–R9 checks repeat at admission |
| 3 | `git worktree add` fails at admission | Dependency failure | D-A2 with git's output quoted; slot released | BDD Scenario: Queued isolated child fails visibly at admission | |
| 4 | Session-record write fails after the copy exists | Persistence failure | D-A3: the just-created copy is removed (single owner, no borrowers) and the session ends stopped | BDD Scenario: Queued isolated child fails visibly at admission | |
| 5 | Stop lands during copy creation | Concurrent control | Creation aborted; partial artifacts removed; stop notice reports no copy | BDD Scenario: Stop during copy creation leaves no partial artifacts | |

#### Dataset D7: retry starter kind and attendance (#1261, MAJ-006)

| # | Input | Expected authority / attendance | Traces to | Notes |
|---|---|---|---|---|
| 1 | Plan member retried after failure | Keeps the failed run's delegation budget and depth; no fresh allowance | BDD Scenario Outline: A retry keeps the starter kind… (gap 1) | Failing-first test row 19 |
| 2 | Plan step reassigned after a person approved the plan | The assignee's own permission line governs; attendance per the B4 rule for the step's starter | same outline (gap 2) | Failing-first test row 20 |
| 3 | Automatic self-created task retried after an ordinary failure | Starter kind agent; the self-task exemption is retained (the retry is not a fresh direct run without it) | same outline (gap 3) | Failing-first test row 20 |
| 4 | Person-started task retried | Starter kind person (D8 A); attendance per the B4 person rule; independent of the original creating agent's permission line | same outline (gap 4) | Failing-first test row 20 |

### Regression Test Requirements

| Existing Behaviour | Existing Test | New Regression Test Needed | Notes |
|---|---|---|---|
| `DelegateRunAction` shape | `pkg/api/generated/adr091_contract_test.go::TestContract_ADR091_DelegateRunActionRejectsWait` (+ `…RejectsAllowBlockingQuestion`) | No — existing tests re-run | Must stay green across regeneration |
| Turn-root resolution | Existing resolver tests in `pkg/agent` | Yes — default-path guard asserting no copy is read without isolation | The HIGH-risk row's guard |
| Plan-engine resume checkout | Existing `pkg/gitevidence/isolation_test.go` cases | No — old symbols untouched; suite re-runs | Map risk note |
| Third-party per-path lock | Existing `pkg/agent` external-dispatch tests | Yes — lock key equals the copy when isolated, the work folder otherwise | CA-10 A |

---

## Functional Requirements

- **FR-001**: The system MUST add the optional `isolation` object (one required property `repo`) to `DelegateRunAction` in `contracts/components/schemas/DelegateRunAction.yaml`, regenerated in the same atomic commit, before any Go code (CA-1, CA-3).
- **FR-002**: The system MUST add `isolation_path`, `isolation_branch` and `isolation_changed` to both `DelegateStatusResponse` and `DelegatePeekResponse`, written by the same owner in the same contract commit (CA-6).
- **FR-003**: A `delegate run` call without `isolation` MUST behave exactly as today — shared folder, existing refusal paths, and unchanged concurrency — for native and third-party helpers alike; "without isolation" means neither a requested nor an inherited binding (S1). The external per-path run lock's unchanged behaviour is stated in FR-017.
- **FR-004**: The system MUST validate `isolation.repo` in the fixed order (path shape R1, record-keeping source R9, repository R2/R3, git present R4, caller isolation R5, branch R6, copies-folder R7, copy creation R8) and refuse with exactly the listed text, starting no child (Contract section).
- **FR-005**: The system MUST refuse an isolation request with the S5 text verbatim when git is not installed: `<helper> was not started: an isolated copy needs git, which is not installed here.` (S5).
- **FR-006**: The system MUST refuse re-isolation from a session that already works in an isolated copy (R5); its non-isolated helpers inherit the copy (S8).
- **FR-007**: The system MUST create every copy at `workspaces/<workspace-id>/children/<child-session-id>/`, outside `work/`, with no change to `pkg/sandbox/gitguard.go` (CA-2 A).
- **FR-008**: The system MUST create the copy as a linked git worktree on a new branch `worktree-<child-session-id>`, based on the repository's cached `origin/HEAD` commit when one exists — which takes precedence over any local HEAD state, including a detached HEAD — else on its current HEAD commit, with no network fetch (CA-7 A).
- **FR-009**: The system MUST create the copy at admission — never at queue time — and record it on the child session in a server-only field; the admission re-validates the request (the R1–R9 checks against the then-current state) and resolves and saves the base commit once, at admission (D4 table, CA-5 A, FR-030).
- **FR-010**: The system MUST root an isolated child's turn in its copy through the shared work-folder resolver, so file tools, shell, sandbox rules and installs follow the copy (CA-4 A).
- **FR-011**: The system MUST grant an isolated child read-write access to exactly the one named repository's `.git` directory — nothing wider — so the child can commit; this sandbox rule change gets the security review (HARD-RULES R9) before build and the result goes to the founder as a security note (S6).
- **FR-012**: The system MUST, when an isolated child's run reaches a final end (done or failed), run the end-of-copy check and remove copy and branch when clean (no tracked change, staged change, untracked file, rename, deletion or new commit; gitignored files alone do not count), comparing against the base saved at admission (S2, D6, CA pre-ruling 14:53Z).
- **FR-013**: The system MUST keep a changed copy forever — no timer, no sweep, no reaper — and name its folder, branch and base commit in the hand-back (S2, S3, CA-9 B).
- **FR-014**: The system MUST report a session's surviving copy through `isolation_path`, `isolation_branch` and `isolation_changed` in `status` and `peek`, with presence exactly per the kept-copy state table (CA-6, FR-031).
- **FR-015**: The system MUST keep every copy on a Stop — a Stop never removes a copy, changed or clean, including `stop_all` over the whole tree — and MUST name the copy in each stop notice; a redirect, revive or resume MUST reuse the session's existing copy and never create a second one (CA pre-ruling 14:53Z).
- **FR-016**: The system MUST start a retry of an isolated child as a fresh session with a fresh copy, leaving the old kept copy untouched and still reported (D8 A).
- **FR-017**: The system MUST give a third-party helper with isolation the copy as its program's working folder, one path for Claude Code, Codex and OpenCode, and MUST key the per-path run lock on the copy so isolated third-party siblings run in parallel (S7, CA-10 A). ADR-032 decision 1 gets a dated correction with the #1979 decision record (CA owns it; B2 drafts the text).
- **FR-018**: The system MUST deliver isolation by dedicated new functions beside the existing ladder — never by degrading to a shared subfolder and never by modifying `OpenIsolatedCheckoutAtCommit` / `RemoveIsolatedCheckout` (S9, CA brief trap, map risk note).
- **FR-019**: The system MUST add git to the release image (`docker/Dockerfile.goreleaser`), owned by Team B inside this epic, with the package security read and the image-size change reported on the epic (S4).
- **FR-020**: The system MUST NOT merge automatically on any surface, and a kept branch under `work/` MUST be merged by a person outside Omnipus's agent sandbox; the existing git guard stays unchanged (git-guard point, S2/S3).
- **FR-021**: The system MUST reproduce the #1050 behaviour with a failing-first test before writing any product code for it, and close it with that test if re-rooting alone already fixes it (D7 A).
- **FR-022**: The system MUST implement the #1261 retry and plan gaps (lane B3) under the rule "a retry keeps the starter kind of the run it retries; a person's retry is a person start", with failing-first tests asserting both the authority result and the B4 attendance result, and the gap-3 security review before landing (D8 A).
- **FR-023**: The system MUST NOT offer `isolation` on any `delegate` action other than `run`, and MUST NOT add a mode enum, a `none` value, a worktree lock, a `.worktreeinclude` mechanism or git-redirection checks (CA-3, CA-8).
- **FR-024**: The system MUST fail the end-of-copy check visibly (in the hand-back) when it cannot decide, keeping whatever exists, and MUST report crash-leftover copies as a debt-list item instead of sweeping them (CA-9 B, Behavioral Contract).
- **FR-025**: The system MUST make the run end step the only remover of a copy: the session bound at admission owns the copy, its inheriting helpers are borrowers of the same copy, and removal happens only when the owning run has reached a final end (done or failed), the end-of-copy check finds the copy clean, no background process of that run is still using the copy, and no inheriting helper is still running in it (CA pre-ruling 14:53Z, CRIT-001).
- **FR-026**: The system MUST defer any disposal while the owning run's outcome decision is pending — steering not yet decided, or the execution replaced by a newer one — and only the currently accepted execution outcome may dispose; a stale execution MUST NOT remove anything (CRIT-001).
- **FR-027**: The system MUST report deferred or failed removal visibly: the copy stays, the hand-back and `status` carry the exact deferred or partial-removal line, and nothing retries removal automatically; a clean final end whose background writer is still alive ends as a kept, reported copy (CRIT-001, MAJ-007).
- **FR-028**: The system MUST accept as an isolation source only a git repository that belongs to the workspace's own project files, and MUST refuse — before any copy is created or any access granted — a source that is, or lives inside, a repository Omnipus itself keeps for its own record-keeping; the named folder itself MUST be the repository (no upward search), and the granted access MUST cover only the resolved metadata of that resolved repository (CRIT-002).
- **FR-029**: The system MUST run every engine git operation on a copy — create, inspect, check, remove — with repository-supplied callbacks (hooks, configured helpers) disabled, and MUST still report engine-operation failures honestly with git's own output (CRIT-003).
- **FR-030**: The system MUST separate pre-launch refusals (R1–R9: no session record, no copy) from deferred admission failures (D-A1…D-A3 on the already-returned session), release the concurrency slot on a deferred failure, and leave no partial copy folder or stray branch in any deferred case, including a Stop during creation (MAJ-002).
- **FR-031**: The system MUST implement the kept-copy fields per the presence table in the Contract section, in the tool's own schema **and** its action description text as well as the generated contracts, and MUST prove parity on the real tool execution with the named test `TestDelegateIsolationToolParity` — non-isolated output unchanged (MAJ-003).
- **FR-032**: For a goal-bearing isolated child, the system MUST resolve the goal's evidence, machine acceptance criteria and verifier adjudication against the child's copy at the saved base — never the shared folder — while preserving secret scanning, caller authority and the verifier's read confinement; a non-isolated goal is judged exactly as today (MAJ-004).
- **FR-033**: The system MUST give both native and third-party helpers the copy as their work location when isolated, and the parent's copy when inheriting; for Claude Code and OpenCode this is working-folder separation, not an added enforcement boundary (ADR-032), Codex keeps its own sandbox, and commit-inside-the-copy MUST be proven for each of the three programs by test — the per-path run lock applies to the external path only, keyed on the copy (MAJ-005).
- **FR-034**: The system MUST close the four #1261 gaps (delegation budget retained on a member retry; plan approval is not standing authority for a later-reassigned step; the self-task exemption survives a retry; a person-started retry records the person) with the starter-kind rule of D8 A, each gap proven by a failing-first test asserting both its authority result and its B4 attendance result, and gap-2's security re-check before landing (MAJ-006, D8 A).
- **FR-035**: The system MUST keep every turn with no requested or inherited isolation binding on today's exact resolution — the same folder, workspace id, refusal and override precedence — for every turn type the work-folder resolver serves: native top-level and delegated-child turns (`pkg/agent/loop_run_turn.go::resolveWorkspaceAndModel`), external-CLI dispatches initial and resumed (`pkg/agent/external_dispatch.go::runExternalCLISubTurn`), verifier turns rooted at their agent home (`WithSystemAgentAgentHomeOverride`, produced by `pkg/agent/verifier_adjudication.go::runVerifierAdjudication`), Omnipus's own turns, plan-resumed members (`WithResumeWorkDirOverride`), and the resolver's membership-refusal and work-dir-failure branches — proven by the named test `TestTurnRoot_NoIsolation_PreservesExistingResolution`, with no copy root leaking into a later non-isolated turn (MAJ-009).
- **FR-036**: The system MUST pin every clean/changed comparison to the base commit saved at admission, MUST keep the binding and the copy across a gateway restart (native eligible helpers resume into the same copy; third-party workers stay stopped with the copy kept, per the existing boot rule), and MUST define the durable outcome of every partial side effect (folder removed but branch kept, branch removed but folder kept, a check interrupted by a restart) as a visible, kept-and-named state (MAJ-007, FR-027).

## Success Criteria

- **SC-001**: Every refusal trigger in the contract table produces its exact text with no child session and no copy folder — 14 dataset rows green.
- **SC-002**: Two isolated native helpers on one repository run concurrently, each rooted in its own copy; a third-party pair runs concurrently the same way — working-folder separation, with commit-inside-the-copy proven for each of the three programs (Codex proven live, not assumed).
- **SC-003**: A changed helper's copy survives completion, stop, redirect, resume, retry and a gateway restart, and is reported identically by `status` and `peek`.
- **SC-004**: A clean helper leaves zero trace: no folder under `children/`, no branch in the repository.
- **SC-005**: Without the `isolation` field, the regression dataset (4 rows) is byte-identical to the pre-change behaviour.
- **SC-006**: The release image contains a working git, and the image-size delta is recorded on the epic.

---

## Reachability

- **Tool registration**: none — no new tool. The feature is a new optional parameter on the existing `delegate` tool, which is already registered and policy-covered for every agent that may delegate: the global ceiling entry `"delegate": "allow"` in `pkg/config/defaults.go`, the per-agent seeds in `pkg/coreagent/seed.go`, and the ADR-090 role grants in `pkg/coreagent/role_policies_adr090.go`. Tool policies are per tool, not per field, so no policy file changes and the ceiling reconcile (`config.ReconcileToolPolicyCoverage`) is untouched. An agent that may call `delegate` today can ask for isolation once this lands; an agent whose policy denies `delegate` is unchanged.
- **Screen**: none under the default (F1 A). The feature is reachable end to end from chat: an agent's `delegate` call, the refusal or hand-back text in the conversation, and `delegate status`/`peek` on request. A backend-only change with no screen is correct here because the invoking surface is the existing tool; it is not a library-only change.
- **Test plan execution**: RED fails first on rows 1–10 of the Test Implementation Order (the QA author owns the pack; this spec never edits its assertions); GREEN implements; CHECK audits; the hands-on rows H1–H8 run on the cut commit of the landing branch under the hands-on pipeline, tester and independent validator on separate instances.

## User-facing documentation

| TODO | UI / behaviour change | User-facing page | Matching update |
|---|---|---|---|
| DOC-001 | `delegate` gains the optional `isolation` parameter; hand-backs and stop notices can name a kept copy folder and branch | `docs/reference/built-in-tools.md` (the `delegate` row) | Document the parameter, when a parent agent should use it, the refusal sentences, and that nothing is ever merged automatically |
| DOC-002 | An isolated child may write exactly one repository's `.git`; git-guard behaviour for kept branches (a person merges) | `docs/security.md` | Document the one-grant rule, the known shared-`.git` consequence, and the person-merges rule for copies of projects under `work/` |
| DOC-003 | The release image now ships git | `docs/docker.md` | One line: the image includes git and why (isolated helper copies) |

No other user-visible behaviour changes; `docs/tasks.md` and the delegation pages need no update under the default (F1 A). If F1 answers B or C, DOC-001 grows the screen description and a frontend lane opens (see the F1 section).

## Traceability Matrix

| Requirement | User Story | BDD Scenario(s) | Test Name(s) | Documentation TODO(s) |
|---|---|---|---|---|
| FR-001 | US-5 | isolation on a non-run action is schema-rejected | delegate_run_isolation_contract | DOC-001 |
| FR-002 | US-3 | Status and peek report a kept copy | delegate_run_isolation_contract; isolation_lifecycle | DOC-001 |
| FR-003 | US-5 | Default path unchanged…; Turns without isolation keep today's resolution | external default-path row of isolation_e2e_native_and_3p; TestTurnRoot_NoIsolation_PreservesExistingResolution; dataset D4 | DOC-001 |
| FR-004 | US-4 | Absolute repo path…; Repo path that escapes…; Path inside the copies folder…; Not-a-repository…; Repository without commits refused; Existing branch name refused; Omnipus's own record area refused as source | delegate_run_isolation_refusals; TestIsolationProtectedSourceRefused | DOC-001 |
| FR-005 | US-4 | Missing git refused with the S5 text… | delegate_run_isolation_refusals | DOC-001 |
| FR-006 | US-4 | Re-isolation from an isolated child refused | delegate_run_isolation_refusals | DOC-001 |
| FR-007 | US-1 | Isolated helper works in its own copy… | isolation_turn_root | DOC-002 |
| FR-008 | US-1 | Base is the cached remote default…; Child commits inside its copy | isolation_branch_and_base; isolation_turn_root | DOC-001 |
| FR-009 | US-6 | A queued isolated child creates no copy | isolation_lifecycle | none — server bookkeeping, no user-facing effect |
| FR-010 | US-1 | Isolated helper works in its own copy…; Child commits inside its copy | isolation_turn_root | DOC-001 |
| FR-011 | US-1 | Child commits inside its copy | isolation_turn_root; security review receipt | DOC-002 |
| FR-012 | US-2 | Clean helper's copy… | isolation_clean_vs_changed | DOC-001 |
| FR-013 | US-3 | Changed helper's copy is kept and named… | isolation_clean_vs_changed | DOC-001 |
| FR-014 | US-3 | Status and peek report a kept copy | isolation_lifecycle; TestDelegateIsolationToolParity | DOC-001 |
| FR-015 | US-6 | Stop never removes a child's copy; stop_all keeps every…; Redirect and resume reuse the same copy | TestIsolationStopKeepsCopy; isolation_lifecycle | DOC-001 |
| FR-016 | US-6 | Retry of an isolated child starts fresh | isolation_lifecycle | DOC-001 |
| FR-017 | US-1 | Third-party helper starts in the copy…; Two isolated helpers…; A third-party helper commits inside its copy | external_isolation_lock; TestExternalCommitInCopy | DOC-001 |
| FR-018 | US-4 | Worktree creation failure refuses the whole call | delegate_run_isolation_refusals; isolation_turn_root | none — internal design rule, no user-facing effect |
| FR-019 | US-8 | Release image contains git | image build check (CI); H9 | DOC-003 |
| FR-020 | US-3 | Parent cannot merge a kept branch under work/… | gitguard_merge_refusal; H7 | DOC-002 |
| FR-021 | US-7 | Isolated sibling installs are separate… | environment_setup_isolated_repro; H10 | none — defect-fix verification, no doc change |
| FR-022 | US-6 | Retry of an isolated child starts fresh (fresh-copy rule) | isolation_lifecycle; B3 lane's failing-first tests | none — #1261 gap fix, no doc change |
| FR-023 | US-5 | isolation on a non-run action is schema-rejected | delegate_run_isolation_contract | none — refusal of an unsupported shape, covered by DOC-001's parameter row |
| FR-024 | US-3 | Changed helper's copy… (check cannot decide) | isolation_clean_vs_changed | none — rare-failure reporting, covered by DOC-001's hand-back row |
| FR-025 | US-3 | Final end with a live background writer…; A running inheriting helper…; Clean helper's copy… | TestIsolationDisposalOwnership | DOC-001 (kept/removed/deferred lines) |
| FR-026 | US-3 | Steering before the completion decision…; A replaced execution cannot dispose… | TestIsolationDisposalOwnership | none — internal disposal ordering, covered by DOC-001's hand-back row |
| FR-027 | US-3 | Final end with a live background writer… (deferred line); dataset D3 row 10 | TestIsolationDisposalOwnership | DOC-001 |
| FR-028 | US-4 | Omnipus's own record area refused as source | TestIsolationProtectedSourceRefused | DOC-002 |
| FR-029 | US-3 | Engine git operations run without repository-supplied callbacks | TestEngineGit_NoRepositoryCallbacks | DOC-002 |
| FR-030 | US-4 | Queued isolated child fails visibly at admission; Repository changed while queued…; Stop during copy creation… | TestIsolationDeferredAdmission | DOC-001 (deferred-failure lines) |
| FR-031 | US-3 | Status and peek report a kept copy; isolation on a non-run action is schema-rejected | TestDelegateIsolationToolParity | DOC-001 |
| FR-032 | US-7 | Goal evidence reads the isolated copy | TestGoalEvidenceReadsIsolatedCopy | DOC-001 |
| FR-033 | US-1 | Third-party helper starts in the copy…; A third-party helper commits inside its copy; Two isolated helpers… | TestExternalCommitInCopy; external_isolation_lock | DOC-002 (separation-not-boundary wording) |
| FR-034 | US-6 | A retry keeps the starter kind of the run it retries | TestRetry1261_MemberRetryKeepsDelegationBudget; TestRetry1261_ReassignmentAuthorityAndAttendance; TestRetry1261_SelfTaskRetryKeepsExemption; TestRetry1261_PersonStartedRetryIsPersonStart | none — authority fix, no user-visible surface beyond retry messages already documented |
| FR-035 | US-5 | Turns without isolation keep today's resolution | TestTurnRoot_NoIsolation_PreservesExistingResolution | none — invisible-by-design regression guarantee |
| FR-036 | US-6 | A gateway restart keeps the binding and the copy; dataset D3 rows 10–12 | TestIsolationRestartBinding; TestIsolationDisposalOwnership | DOC-001 |

**Completeness check**: every FR-001…FR-036 appears; every BDD scenario and every scenario-outline example set appears at least once; every behaviour change traces to DOC-001/002/003 or carries an explicit reason why no documentation update applies. (Grill round 1's MAJ-007 gaps — the unborn-repository and branch-collision matrix references, the Docker and install hands-on rows, and the restart row — are closed in FR-004, FR-019, FR-021 and FR-036 above.)

---

## Parallel map input

For the Chief Architect, who writes the final map (standing rule 2: "The real map is written at spec time, after #2181 lands"). Facts only; the CA decides lanes, order and dates. Sources: the Team B draft map of 18 Dec (sections (b)–(e), input only), the CA answers of 18 Dec, and the file facts verified on `845209d6597f` this morning.

### Lanes

| Lane | Scope | Files (✅ verified on `845209d6597f` unless noted) |
|---|---|---|
| **B1 — core isolation + contract owner** | The contract, the run path, the launcher, the resolver, completion, stop, the new gitevidence functions, the `.git` grant, docs | Contracts: `DelegateRunAction.yaml`, `DelegateStatusResponse.yaml`, `DelegatePeekResponse.yaml` (one atomic commit first). Go: `pkg/tools/delegate.go::(*DelegateTool).Parameters`, `pkg/tools/delegate_run.go` (validation + refusals), `pkg/tools/delegate_status.go` (status and peek both live there; kept-copy fields), `pkg/agent/steer_launcher.go` (copy at admission; server-only session field), `pkg/agent/workspace_reroot.go::resolveTurnWorkDirAndWorkspaceOrRefuse` (session-carried copy override, like `WithResumeWorkDirOverride`), `pkg/agent/steer_completion.go` + the end-of-copy check (new file), `pkg/agent/stop_session.go::StopDelegatedTree` / `::StopSession`, `pkg/gitevidence/isolation.go` (new functions beside the ladder), `pkg/tools/shell.go::turnKernelPolicy` seam + the FS-policy grant for `.git` (S6), `docs/reference/built-in-tools.md` |
| **B2 — third-party helpers + image** | Copy as the external work folder, lock key, image | `pkg/agent/external_dispatch.go::runExternalCLISubTurn` / `::acquireRunSlot` (copy as work folder; lock key), `pkg/agent/external_run_session.go` / `external_run_program.go` (preserved work folder on resume — exact symbols at build time), the three runner drivers only if one pins its own folder, `docker/Dockerfile.goreleaser` (add git), ADR-032 dated-correction text (drafted for the CA, who owns the record). Uses B1's new gitevidence functions through their exported names only — B1 writes them first |
| **B3 — #1261 retry and plan gaps** | Retry/plan gap fixes under D8 A | `pkg/agent/task_executor.go`, `pkg/plan/plan.go`, `pkg/tools/task.go`, `pkg/tools/plan.go`, the plan-engine retry files (exact list at build time). Gap 3 is security-labelled: its review precedes landing |
| **T — test author** | RED pack, one CHECK instance | New tests beside each lane's files; the #1050 reproduction test in `pkg/tools/environment_setup` / `pkg/environmentsetup` |
| **F — frontend** | Only if the founder answers F1 with B or C | Not scoped here; opens as its own lane with a backend pair |

No two lanes write one file. B1 owns every contract file; B2 and B3 only read contracts.

### Overlap with #2181 and other open work

- The #2181 delegation-control package touches `pkg/tools/delegate.go`, `delegate_run.go`, `pkg/agent/steer_launcher.go`, `stop_session.go`, `steer_completion_commit.go`, `task_executor.go`, `pkg/plan/plan.go`, `pkg/tools/task.go`, `pkg/tools/plan.go`, `docs/reference/built-in-tools.md`, and (on its on-hold B9 contract branch) `DelegateStatusResponse.yaml` / `DelegatePeekResponse.yaml` — the same files as B1 and B3. Founder order: **#2181 lands first; #1979 branches from the release after that.** No concurrent writers. There is **no early-start exception for any lane**: the binding order and the Chief Architect's final map govern every lane's start (grill round 1, MAJ-008).
- Additional affected paths for the CA's map (grill round 1, MAJ-004/005): goal evidence and verification resolve independently of the worker's turn root — `pkg/agent/verifier_adjudication.go::resolveVerifierDiffText`, `::resolveGoalScopedDiffEmpty`, `pkg/agent/judge.go::runMachineCheck` — and the three external drivers are read-only consumers of the work folder (`pkg/agent/runner/driver_claude.go::buildArgs`, `driver_codex.go::buildArgs`, `driver_opencode.go::buildArgs`).
- B9's on-hold contract branch (`teamb/2181-b9-contract`) edits the same two status/peek files: whoever lands second rebases on the other's contract commit (CA-6).
- No other open branch touches these files as of the draft map's read; re-check at cut time.
- `pkg/agent/plan_engine_commit_resolver.go` (the only production caller of the existing ladder) is touched by no lane; B1 adds functions beside it (FR-018).

### Size, for the CA's planning

Inferred from the draft map, not measured: about 30–35 product files, roughly 1,800–3,000 changed lines with tests; B1 ~16–24 working hours, B2 ~8–12, B3 ~8–12, T alongside, at 20 productive hours a day. One landing for the epic (standing rule 4). The five-reviewer gate, the Sonnet security reviews (S6 grant, git package, B3 gap 3) and the hands-on campaign ride the cut.

---

## Founder question F1 — show a kept copy on screen?

**Context**: when a helper finishes with changes, its copy lives on disk and is named in the hand-back message in chat. The founder decides whether the web app should also *show* the kept copy. This spec is complete with the default (A); a B or C answer opens a frontend lane and extends the sections named below.

| Option | What it means | Trade-off | Spec sections that change |
|---|---|---|---|
| **A — no screen (default, and this spec as written)** | The hand-back message in chat names the folder and branch; `status`/`peek` carry the three fields; the web app renders nothing new | Smallest; no frontend lane; the information reaches the person through the agent, which is how helper state is shown today | None |
| **B — show it read-only on the helper's line** | The helper's row in the chat side panel shows "kept copy: folder, branch" with a way to see the path | A person finds the copy without reading the hand-back; costs a contract field on the wire for the side panel, a frontend lane (backend + frontend Opus per standing rule 3), and one more thing that can drift from disk state | Contract Changes (a field on the side-panel payload, shape decided by the CA); UI Screens and States (re-opened); Reachability (screen named); DOC-001; hands-on row for the panel; Traceability Matrix |
| **C — B plus a "Remove copy" button** | Like B, plus a control that deletes a kept copy (never a changed-branch history — folder and branch) | One-click clean-up; but deletion becomes a UI action with a confirmation path, and the product starts deleting kept work from a screen | Everything in B, plus a new confirmed-action flow in UI Screens and States, a non-behavior rewrite (removal is no longer "parent agent or person only" on that one path), DOC-001, one more hands-on row |

## Founder question F3 — sweep of pushed copies?

**Context**: kept copies are never removed on a timer (settled S3), so copies a person never merges will pile up. The CA put the disk use of kept copies on the debt list (CA-9 B). The founder decides whether Omnipus should later sweep copies whose commits were already pushed. This spec is complete with the default (A).

| Option | What it means | Trade-off | Spec sections that change |
|---|---|---|---|
| **A — keep as ruled (default, and this spec as written)** | No sweep; disk use of kept copies is a debt-list item the PM tracks | No deletion code for a rare case; a person who ignores kept copies pays disk until they clean up | None |
| **B — sweep copies whose commits were pushed** | After N days, remove copies whose branch commits are reachable from the repository's remote (nothing unpushed is ever deleted) — closest to Claude Code's `cleanupPeriodDays` | Reclaims disk automatically; but Omnipus starts deleting kept work on a timer, which S3 forbids today, and "pushed" needs a fetch or a remote check — an egress question CA-7 A avoided | Explicit Non-Behaviors (the no-timer rule gets a dated exception); Behavioral Contract; FR-013; one new BDD scenario + dataset rows; DOC-002; hands-on row |

Both questions go to the founder on one page through the PM.

---

## Open questions after grill round 1

Grill round 1 returned 13 findings. None of them is left open as a question to the Chief Architect after this fix round:

| Finding | Review's concern | Resolution |
|---|---|---|
| MAJ-001 | The review flagged this as probably fixable only by changing a ruling (clean Stop versus same-copy resume) | **Answered by the CA pre-ruling of 18 Dec 2026, 14:53Z** (#cross-team 1583496020480889211), applied throughout: a Stop is resumable, so a Stop never removes a copy; resume reuses it; a copy is removed only at a final end (done or failed) with no changes; with changes it stays as a kept copy (CA-6/CA-8) — "one removal rule: final end, clean" (FR-012, FR-015, FR-016) |
| CRIT-001 | Who owns removal was undefined | **Ownership delegated by the same pre-ruling**: the run end step — the only step that knows nothing uses the copy any more — owns removal; written as FR-025…FR-027 with the borrower scenarios the ruling named (background process, inheriting grandchild, steering or replacement still using it) |
| All others | Fixable within the rulings | Fixed in this round (see **Changes in round 2**) |

The round also checked the one case the "final end, clean" rule does not decide by itself — a clean final end whose removal had to be deferred because a borrower was still using the copy. It stays inside the ruled framework: the copy remains as a kept, reported copy with no automatic retry, exactly like any other kept copy (no timer, debt list, CA-9 B) — FR-027. No further question is raised.

Two defensive additions this round made beyond the CA's original ruled lists stand for the CA's confirmation at the spec check, next to the standing name confirmations: the source-eligibility refusal (R9 / FR-028, added to the CA's R1–R8 refusal order) and the engine-callback requirement (FR-029, alongside the S6 grant). Both were written per the fix-round brief; the CA may reword, move or tighten them at the spec check.

Standing CA confirmations at the spec check (unchanged): field names `isolation_path` / `isolation_branch` / `isolation_changed`; branch name `worktree-<child-session-id>`.

## Assumptions

- The baseline for all code work is the release head **after #2181 lands** (founder order, 10 Dec); this spec's code facts were verified on `845209d6597f`, and where #2181 changed a named file, B1 rebases on the landed version. The refusal texts and field shapes do not depend on which #2181 commit is the base.
- The lane start order is binding: #2181 lands first and no lane starts early — there is no early-start exception for B2 or any other lane (grill round 1, MAJ-008); the Chief Architect's final map governs.
- The CA pre-ruling of 18 Dec 2026, 14:53Z (Stop keeps the copy; removal only at a clean final end; the run end step owns removal) is treated as binding for this spec, like the CA-1…CA-10 answers.
- The branch name `worktree-<child-session-id>` and the field names `isolation_path` / `isolation_branch` / `isolation_changed` are this spec's proposals; the CA confirms or renames them at the spec check (declared in Ambiguity Warnings, not left open).
- "Cached `origin/HEAD`" means the repository's existing remote-tracking state on disk, read without any network call (CA-7 A).
- Sections removed with reasons: UI Screens and States, Accessibility and Keyboard, Design-System Components — no UI surface under the default F1 A. Ambiguity Warnings is kept and answers "none" with its reason.
- GitNexus was unavailable in this session; the Existing Codebase Context impact rows are Inferred from a Grep caller sweep on `845209d6597f` (declared where the rules require it).

## Clarifications

### 2026-12-10 (binding, from the CA rulings and the founder's answers)

- Q: Where does the copy live? → A: Outside `work/`, at `workspaces/<ws>/children/<child-session>/`; no git-guard change (CA-2 A).
- Q: What exactly moves over the wire? → A: `isolation: { repo }` on the run action; three kept-copy fields on status/peek; nothing on the session wire record (CA-1/CA-3/CA-5/CA-6).
- Q: Fetch for the base? → A: No. Cached `origin/HEAD`, else local HEAD; the hand-back names the base commit (CA-7 A).
- Q: Claude Code extras (lock, `.worktreeinclude`, redirection checks)? → A: None of them (CA-8).
- Q: Start-up reaper? → A: None; leftovers go on the debt list (CA-9 B).
- Q: Third-party lock key? → A: The resolved work folder, which becomes the copy (CA-10 A).
- Q: git in the image? → A: Yes (founder FQ-1979-1 B); Team B owns it inside this epic (S4).
- Q: Third-party helpers? → A: They get the copy too — "like worktrees in Claude Code" (founder FQ-1979-2/3); ADR-032 decision 1 gets a dated correction (S7).
- Q: Isolation mandatory? → A: Optional per call, parent decides, default unchanged (founder, 19:30:16Z; S1).
- Q: Who merges a kept branch? → A: A person, outside Omnipus's agent sandbox; an agent cannot merge a repository under `work/` with the guard as it is; no guard change is proposed (git-guard point, stated and tested here).

### 2026-12-18 (this spec)

- Q: Exact refusal texts beyond the S5 binding one? → A: Written in the Contract Changes table from the CA's refusal list, in omnipus-voice register, in the established `delegate: refused — …` shape of `pkg/tools/delegate_run.go`.
- Q: Names for the status/peek fields and the branch? → A: Proposed here (`isolation_path` / `isolation_branch` / `isolation_changed`; `worktree-<child-session-id>`); CA confirms at the spec check.
- Q: F1 / F3? → A: Unanswered founder questions, each with its own section; the spec is complete under both defaults (no screen, no sweep).
- Q: Clean Stop versus same-copy resume; who removes a copy? → A: CA pre-ruling, 14:53Z — a Stop never removes a copy, resume reuses it, removal happens only at a final end with no changes, and the run end step owns removal (FR-012, FR-015, FR-025…FR-027; section "Open questions after grill round 1").
- Q: Grill round 1's 13 findings? → A: All addressed in this round — fixed in the spec or answered by the pre-ruling; none remains an open CA question (section "Open questions after grill round 1").
