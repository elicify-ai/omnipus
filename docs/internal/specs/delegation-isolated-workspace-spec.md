Status: Approved

`ADR: none, decisions recorded in the CA rulings listed below` (Binding inputs 1–3: `decisions/2026-12-18-ca-1979-map-answers.md`; the settled list S1–S10 in `PARALLEL-MAP-draft.md` section (a); `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md`; `delegation-2181/1979-DESIGN-QUESTION-2026-12-10.md`. Plus the CA pre-ruling of 18 Dec 2026, 14:53Z (#cross-team), applied throughout: **a Stop never removes a copy; a copy is removed only when the child run reaches a final end (done or failed) and has no changes; the run end step owns removal.** Plus the CA rulings of 18 Dec 2026, 15:27Z (#cross-team 1583504597568458865), applied in round 3: **Q1 — resume after a clean final end is refused with a fixed text; a clean final end is final, continuing means a new child, no re-creation. Q2 — only the engine's own record repository is refused, decided by resolved real paths (repository top level and git common dir, symlinks followed), never by a name or prefix; separate project repositories under `work/` are allowed. Q3, narrowly — the admission step removes only the commit-free copy of its own admission; anything else stays a reported kept copy (CA-9 B).** Plus the CA ruling of 18 Dec 2026, 15:57Z (#cross-team 1583513676898500619), applied in round 4: **the clean-final refusal lives at the one shared point, `ReviveStoppedSession` — a cleanly-finished isolated child whose copy was removed refuses every revival (`delegate resume`, `delegate steer`, a person direct message), each surface with a visible text; the run end step writes the copy-removed marker with the record it already writes; no new wire field; non-isolated revival is unchanged.** Plus the Chief Architect's final parallel map of 23 Dec 2026 (omnipus-coordination: `decisions/2026-12-23-ca-1979-parallel-map.md`, section 4), applied on 23 Dec: **the clean-final check sits one level deeper, in `pkg/agent/steering.go::reviveStoppedSessionWith`, the one body every revival path reaches; `delegate respond` and the waiting redirect refuse through it, and `delegate redirect` on a cleanly-finished helper returns the C-1 text with its own prefix; an accepted late message keeps the copy and starts the next round, so the copy is removed only after that decision; the copy's place needs no git-guard change, and the guard narrows only as founder Q4 (FR-020) says.** Plus the Chief Architect's design change of 23 Dec 2026, applied throughout this revision: **the linked git worktree is dropped and replaced by a complete copy of the repository with its own `.git` — created by `git init` in the copy folder and a local fetch of only the recorded base commit from the source, with no hardlinks, no `--shared`, no alternates; the source's `origin` URL and user name/email are copied into the copy; the helper commits inside its own folder and the source's `.git` stays closed (no grant any more); at a clean final end the folder is deleted with no git call, and at a changed final end Omnipus fetches only the branch `worktree-<child-session-id>` from the copy into the source, only after every process of the helper is gone; no Omnipus git call reads the copy's config.**)

# Feature Specification: Delegation — isolated workspace per child (complete copy)

**Created**: 2026-12-18
**Input**: GitHub issue #1979 with all comments; the CA rulings listed in the ADR line above. No interview-me output exists for this lane; the founder's answers of 10 Dec 2026 (FQ-1979-1 B, FQ-1979-2/3 "like worktrees in Claude Code", isolation optional per call) and the Chief Architect's answers of 18 Dec 2026 (CA-1 to CA-10) are the settled decisions this spec writes down. Code facts were verified on release `845209d6597fa7f2dbc2bcf6aa3e1dcafe65f180` (branch `teamb/1979-spec`).
**Epic**: #1979 (Stage: Building; Horizon: Now). Children in scope: #872 (worktree per child), #1050 (environment_setup isolation), #1261 (retry and plan gaps, lane B3 only).
**Riders**: none beyond the epic's own children. The #2181 delegation-control package (B3, B9, B4, B2, B7, #1214, #875) touches the same files but lands first by founder order (10 Dec 2026, 17:20:13Z); it is an overlap, not a rider — see "Parallel map input".
**Agent tool field table** (property by property; agent-tool parity per root `CLAUDE.md`):

| Object | Property | User can set | Agent can set | Read surface | Mutability / refusal |
|---|---|---|---|---|---|
| `delegate` call, `action: run` | `isolation` (object) | Indirectly, by asking its agent in chat | Yes — on the run call only | Tool result; refused otherwise | Present or absent; rejected as schema-invalid on any other action (FR-023) |
| `delegate` call, `action: run` | `isolation.repo` (string, minLength 1) | Indirectly, by asking its agent in chat | Yes | Tool result (refusal text names it) | Validated before the child starts (FR-004); never stored as given if it fails |
| Child session record (server-only, never on the wire) | Copy path (`children/<child-session>`) | No | No — written by Omnipus at admission | `status`/`peek` via `isolation_path` | Written once at admission; no tool sets or changes it |
| Child session record (server-only) | Branch (`worktree-<child-session-id>`) | No | No — written at admission | `status`/`peek` via `isolation_branch` (the field is present only after the branch is in the project — a recorded successful hand-over) | Written once; immutable |
| Child session record (server-only) | Base commit | No | No — written at admission | Hand-back text; the disposition compares against it | Written once; immutable (FR-030, FR-036) |
| Child session record (server-only) | Source repository (resolved) | No | No — written at admission | Refusal and hand-back texts name it | Written once; immutable |
| Child session record (server-only) | Bound-at time | No | No — written at admission | Operator diagnostics | Written once; immutable |

Server-only fields follow the established not-wire-format pattern of `pkg/session/lifecycle.go::LifecycleRecord` (`ExecutionID`, `Unattended`, …). No agent-managed object changes shape; parity is proven by the named test `TestDelegateIsolationToolParity` (FR-031), which drives the real `delegate` tool execution, not only the generated schemas.

---

## Overview

Today, every helper an agent delegates to works in the same folder. Two helpers asked to change the same project can overwrite each other's files, and third-party helpers (Claude Code, Codex, OpenCode) queue up one at a time because they share one folder.

This feature gives a helper its own **copy** of one git repository when the parent asks for it on the `delegate` call. The copy is a real folder with its own `.git`, created at admission by `git init` in the copy folder and the base setup — the copy reads the project's history through one alternates line naming the project's own objects folder and keeps its new objects itself (2026-12-26, FR-008), without running git in the source with repository callbacks — on its own branch `worktree-<child-session-id>` (2026-12-23: the complete copy with its own `.git` replaces the linked worktree). The helper reads, edits and commits inside its own folder; of the source's `.git` it may only read the objects folder, and the rest stays closed (2026-12-26, FR-008, FR-011). When its run reaches a final end, Omnipus checks the copy: if the helper changed nothing, the copy folder is deleted — no git call; the branch lived inside the copy and leaves with it. If it changed anything, Omnipus hands the branch over into the source repository — the helper's branch is written into the project with the engine's own git library, carrying its tip and every commit the project does not already have — only the branch `worktree-<child-session-id>`, only after every process of the helper is gone — and the copy is kept, its folder path and branch name given back to the parent. Nothing is ever merged automatically — the parent agent or a person merges the kept branch with ordinary git commands in the project repository (no merge step, no approval card — founder Q4, 21 Dec 2026).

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
| `pkg/agent/workspace_reroot.go::resolveTurnWorkDirAndWorkspaceOrRefuse` | Modifies | The single shared work-folder gate for native and external-CLI turns; today it returns the workspace's `work/` folder (or a plan-resume override via `WithResumeWorkDirOverride`). Requested or inherited isolation must pass FR-029's unsafe-copy check before every turn; a failed check refuses the turn and names the kept folder, never silently falls back (2026-12-24) |
| `pkg/agent/loop_run_turn.go::resolveWorkspaceAndModel` | Unchanged caller | Sets the turn root: calls the resolver, then `tools.WithTurnWorkspaceDir(turnCtx, wsDir)` |
| `pkg/tools/shell.go::executeRun` / `::turnKernelPolicy` | Unchanged reader | The shell reads `TurnWorkspaceDir(ctx)` for its base folder; `turnKernelPolicy` derives the per-turn Landlock rules the child runs under. With the complete copy it needs no change: the copy folder — its own `.git` included — sits inside the child's already-writable work folder, and the source's `.git` stays closed (2026-12-23: no grant any more; the one-`.git`-grant seam is withdrawn, S6) |
| `pkg/tools/environment_setup.go::resolveTarget` | Unchanged reader | Installs target the turn's work folder (`TurnWorkspaceDir(ctx)`); with CA-4 A an isolated child's installs belong to its own copy, beside it in the data folder (#1050; 26 Dec 2026: was ~~land inside its copy~~; they go when the copy is removed) |
| `pkg/agent/external_dispatch.go::runExternalCLISubTurn` / `::acquireRunSlot` / `::acquireWorkspaceRunLockCtx` | Modifies | Third-party runs resolve the same work folder and take the per-path run lock keyed by `filepath.Clean(workDir)` — with CA-4 A the lock key becomes the copy |
| `pkg/gitevidence/isolation.go` | Extends (new functions) | The existing isolation ladder (`OpenIsolatedCheckout`, `OpenIsolatedCheckoutAtCommit`, `RemoveIsolatedCheckout`). Only production caller: `pkg/agent/plan_engine_commit_resolver.go` (the plan-engine resume path). Its cleanup runs `git worktree remove --force` and its ladder *degrades* to a shared subfolder — both wrong for this feature, so new functions are added, the two existing symbols stay untouched |
| `pkg/sandbox/gitguard.go::decideGit` / `::enclosingProtectedWorkdir` / `::GitGuard.Protect` | Modifies (founder Q4, 21 Dec 2026) | The guard narrows to protect **only** the evidence repository (`<workspace>/work/.git`), decided after following `-C`, `--git-dir`, `GIT_DIR`, `.git` files (gitdir pointers, worktrees) and symlinks; an independent project repository under `work/` follows the normal tool policy; fail-closed: an undeterminable target is treated as the evidence repository; the evidence repository's rules do not change (read verbs only). The protected folder is registered by the `Protect` call site in `pkg/gitevidence/repo.go` (`sandbox.ProtectRepoWorkdir`). This is a security-control narrowing: the R9 Sonnet review is required for landing 1, findings to the founder |
| `pkg/session/lifecycle.go::LifecycleRecord` | Extends (server-only field) | Carries the established "not-wire-format" pattern (`ExecutionID`, `Unattended`, …) the new session field follows (CA-5 A) |
| `pkg/agent/stop_session.go::StopDelegatedTree` / `::StopSession` | Modifies | Stop never removes a copy — changed or clean; resume reuses it; only the run end step disposes (CA pre-ruling 14:53Z) |
| `pkg/tools/delegate_followup.go::executeResume` | Modifies | Resume already accepts done/failed sessions (a next round on the same conversation); after a clean final end removed the copy, resume is refused with the exact C-1 text (CA 15:27Z Q1) instead of starting that next round |
| `pkg/agent/steering.go::reviveStoppedSessionWith` | Modifies (the one shared point) | The one body every revival path reaches: `::ReviveStoppedSession` and `::ReviveStoppedSessionAsRedirect` (both through `::reviveStoppedSession`), `::reviveStoppedSession`'s direct callers (`pkg/agent/steer_redirect.go::awaitStoppedAndRevive`, `pkg/agent/command_controls.go::RedirectSessionTurn`), and the direct callers `steering.go::reviveInactiveInbound` and `pkg/agent/task_run_end_input.go::handOnRunEndMessages`. The clean-final refusal (C-1/C-2/C-3) and the survivor refusal (S-1) are enforced once here, after the record is read (and re-read after waiting for an old turn) and before the instruction is stored (final parallel map item 2; CA ruling 15:57Z). `ReviveStoppedSession` alone is not that point: the redirect paths do not go through it. Non-isolated revival unchanged |
| `pkg/agent/steering.go::ReviveStoppedSession` / `::reviveStoppedSession` | Verified, unchanged wrappers | Thin entry points into `::reviveStoppedSessionWith`; they carry no check of their own |
| `pkg/tools/delegate_followup.go::executeSteer` / `::steerReviveStopped` | Verified, unchanged seam | Steer of a terminal native record routes through steerReviveStopped into `ReviveStoppedSession` → `reviveStoppedSessionWith` — the second revival path the clean-final refusal must cover |
| `pkg/agent/steering.go::reviveInactiveInbound` | Verified, unchanged seam | A person's eligible direct message to an inactive non-ordinary-root conversation revives it through `reviveStoppedSessionWith` — the third revival path |
| `pkg/tools/delegate_respond.go::deliverNative` | Verified, unchanged seam | Both revive branches (a terminal or landed-stopped record, and a stop that landed in the race) call `ReviveStoppedSession` and map a curated refusal through `pkg/tools/delegate_followup.go::reviveFailure`, which prefixes `delegate: respond:` — the fourth revival path (final parallel map item 3) |
| `pkg/agent/steer_redirect.go::awaitStoppedAndRevive` / `::reportUndeliveredRedirect` | Modifies (closing advice only) | The waiting redirect revives a stopped or terminal record through `::reviveStoppedSession`; a refusal reaches the parent through the existing "redirect not delivered" report (final parallel map item 3); for the final-end refusal the report drops its closing "Re-issue delegate redirect, or use delegate resume." advice |
| `pkg/tools/delegate_redirect.go::executeRedirect` | Modifies | A terminal record returns before any revival, today with "Use action=\"resume\" to start its next round."; for a cleanly-finished isolated helper (copy-removed marker) that advice is wrong, so this branch returns the C-1 text with the `delegate: redirect:` prefix instead (final parallel map item 3). A stopped helper revives through `ReviveStoppedSessionAsRedirect` |
| `pkg/agent/command_controls.go::RedirectSessionTurn`; `pkg/agent/task_run_end_input.go::handOnRunEndMessages` | Verified, unchanged | `/redirect` in the chat refuses a finished helper before any revival (`commands.ErrNothingToRedirect`); task-run end input revives task-run sessions, which never have a copy. One "unchanged" row each in `TestRevivalRegressionNonIsolatedUnchanged` (final parallel map item 3) |
| `pkg/agent/steer_completion.go::processFinishingItems` | Verified, unchanged behavior; ordering point | After a successful terminal commit it starts the next round at once for accepted post-finish messages (`ReviveStoppedSession`) and schedules waiting results of the helper's own helpers (`pkg/agent/steer_completion_wake.go::schedulePostFinishWakes`). The run end step decides removal only after this decision (FR-038, final parallel map item 4) |
| `pkg/gitevidence/repo.go::Open` | Reference (identity seam) | The engine's own work-folder record repository and its ownership marker; the identity check compares the named repository's resolved `.git` directory by file identity directly with `<workspace>/work/.git` — never a name or prefix match (2026-12-23: replaces the old top-level-plus-common-dir comparison) |
| `pkg/agent/steer_completion.go::hasRunningOrQueuedDescendant` | Reference (not the release check) | The completion frontier excludes stopped descendants and cuts traversal beyond them, so it is eligibility evidence only — the copy-release check is defined separately over borrowers and their surviving processes (FR-025) |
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
| `pkg/tools/task.go::applyReassignment` | Reference (B3 fixture seam) | Reassignment writes the calling agent as the run's initiator — the reassigner A whose A→B edge the pickup check uses (MAJ-006 gap 2) |
| `pkg/agent/loop_delegation_initiated.go::authorizeInitiatedRunFor` | Reference (B3 fixture seam) | Checks the initiator→assignee edge **before** authorizing a task run — where the revoked-edge reassignment must refuse the dispatch, so the assignee never starts (MAJ-006 gap 2) |
| `pkg/agent/plan_engine_play.go::dispatchReadyMembers` / `pkg/agent/task_executor.go::automaticInitiator` | Reference (B3 fixture seams) | Member dispatch reads `Plan.InitiatedBy` (nil = the person-approved path); automatic initiators read plan authority and exclude `Direct` from the ordinary stored-self exemption (MAJ-006 gaps 1/3) |
| `pkg/agent/task_run_loop.go::retryAuthority` / `::consumeTaskAttempt` | Reference (B3 fixture seams) | The actual failed-run-to-retry transition (`retryAuthority` sets `Direct: true`); the self-task oracle must drive this pickup of the **same** failed task, not a new subtask (MAJ-006 gap 3) |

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
      complete copy of the named repository — a folder with its own .git,
      created by git init and the base setup of the recorded base commit
      (2026-12-23) — instead of the shared workspace folder. When absent,
      today's behaviour applies unchanged (ADR-032): the child works in the
      shared workspace folder — or in the parent's isolated copy when the
      parent has one and the child inherits it (S8); native helper
      concurrency is unchanged, and the per-path run lock applies to
      third-party program dispatches only. There is no "off" value and no
      mode enum — absence is the off switch (CA-3).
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
      session carries a recorded isolation binding — from admission until
      the disposition completes — and absent otherwise (no isolation, or a
      fully removed copy, which clears the binding). These are recorded
      facts, written at admission and updated only by the disposition;
      they are not a live disk probe and are never re-derived per read.
  isolation_branch:
    type: string
    description: >
      Present only after the branch is in the project. This is the branch
      created inside the child's own copy and carried into the source
      repository by a successful hand-over, as recorded at the
      disposition. Absent before that success. A recorded value survives
      queued, running, stopped and resumed continuation until a new
      completed disposition updates it or full removal clears the binding;
      lifecycle transitions alone never change its presence. A disposition
      with a failed or deferred hand-over records no branch field. The hand-back
      and the status prose apply the same branch-naming rule. If an end mark
      has no later isolation update for that round, only the bound folder is
      reported; no branch result is claimed for that ended round.
  isolation_changed:
    type: boolean
    description: >
      Result of the end-of-copy check, recorded in the later isolation update,
      never added by rewriting the round's final record. An ended round with
      no such update claims no changes result, including after a restart;
      an older round's result is not substituted. If the copy is still in
      use before the check, the check is skipped: this field is absent,
      not false, and no older round's value is shown instead. A Stop alone
      never runs the disposition. true: the check found
      changes and the copy is kept. false: the check found the copy clean
      but a binding survives — removal was deferred, failed, or only partly
      succeeded (the folder remains, not intact). A clean copy whose folder
      was fully removed clears the binding — the branch lived inside the
      copy and left with it — so all three fields are absent.
```

### Refusal texts (tool error, child not started)

Refusals are **pre-launch**: they fire before any child session record exists. The check order is **R1 → R2 → R10 → R11 → R3 → R9 → R4 → R5 → R6 → R7**; the first match fires, the call fails, and no child session and no copy folder exist afterwards. R10 sits right after R2: it can only run once the named folder has resolved as a repository, and it comes before any check that reads that repository's git data. R11 follows R10 and comes before R3, because looking for commits in a repository that uses an unsupported git storage option fails, and that failure must not be reported as "not a git repository" or "no commits yet". R9 sits after R2/R3 because its identity comparison can only run once the named folder has resolved as a repository (CA 15:27Z Q2). **Copy creation is not a check in this table**: the session record exists before admission runs in every path (`pkg/tools/delegate_run.go::launchAndDispatch` launches before dispatching), so a creation failure is the deferred outcome D-A2 on the existing session — never a pre-launch refusal, and the returned session id is never withdrawn (MAJ-002). Failures that happen **later, at admission** — immediately or after the request leaves the concurrency queue — are deferred outcomes with their own texts, see "Deferred admission outcomes" below. `<helper>` resolves to the delegated agent's display name for a native child, and to its CLI program name (`claude-code`, `codex`, `opencode`) for a third-party worker. `<given>`, `<repo>`, `<path>`, `<branch>`, `<reason>` are the actual values. `<reason, quoted>` (D-A2 and the failed hand-over text) is git's own output when git reported something, otherwise Omnipus's plain reason; no internal program prefix is ever shown (2026-12-24).

| # | Trigger | Exact text |
|---|---|---|
| R1 | `repo` is absolute, contains a `..` segment, resolves (symlinks followed) outside the workspace, or contains a line break | `delegate: refused — isolation.repo must be a path relative to the workspace root and name a folder inside it. "<given>" does not.` |
| R2 | The resolved `repo` is not a git repository (missing folder included); the named folder itself must be the repository — Omnipus does not search parent folders for one | `delegate: refused — "<repo>" is not a git repository, so there are no commits to base a copy on. Initialise or clone the project there first, or delegate without isolation.` |
| R10 | The resolved repository keeps its git data outside the workspace: its git folder, or the common git folder that folder points to (for example a `.git` file of a linked worktree), resolves — symlinks followed — to a place outside the workspace the repository is named in. An isolated copy is set up from that git data, so Omnipus refuses rather than read it from outside the workspace | `delegate: refused — "<repo>" keeps its git data outside this workspace, so an isolated copy cannot be made from it safely. Clone the project into the workspace, or delegate without isolation.` |
| R11 | The repository uses a git storage option that isolated copies do not support yet — SHA-256 object names, a partial clone (for example one made with `git clone --filter=blob:none`), a shallow clone (`git clone --depth`), per-worktree settings, relative worktree links, a ref store other than the classic one, or protected objects. Such a folder is a git repository: R11 applies, never R2 or R3. R11 fires on any of five signals: (1) an `extensions.*` option in the project's settings that isolated copies do not support — `<name>` is the option's name as git records it (for example `objectformat`); (2) `remote.<any>.promisor=true` in the project's settings — `<name>` is `partialclone`; (3) a `shallow` file in the project's common git folder — `<name>` is `shallow`; (4) an `objects/info/alternates` file in the project's common git folder — `<name>` is `alternates`; (5) the project's objects folder (in its common git folder) is a link or not a folder — `<name>` is `objectslink` (2026-12-26). `partialclone`, `shallow`, `alternates` and `objectslink` are names Omnipus gives, not settings git records. Anything else missing from the project at copy creation stays D-A2 with its plain reason (2026-12-24) | `delegate: refused — "<repo>" uses a git storage option (<name>) that isolated copies do not support yet. Delegate without isolation.` |
| R3 | The repository has no commits yet | `delegate: refused — "<repo>" has no commits yet, so a copy has nothing to base on. Make a first commit, or delegate without isolation.` |
| R9 | The repository Omnipus resolves at the named path **is** the engine's own record-keeping repository — decided by file identity, symlinks followed: the named repository's resolved `.git` directory is compared directly with the record repository's `<workspace>/work/.git` (CA 15:27Z Q2; 2026-12-23: file identity instead of top-level-plus-common-dir, which only the linked worktree needed). A name or path-prefix match alone never refuses; a separate project repository that sits under `work/` (or inside another repository's working tree) with its own metadata is a valid source | `delegate: refused — "<repo>" is Omnipus's own record-keeping area, not a project repository. Name a project folder you keep yourself.` |
| R9 (check failed) | **25 Dec 2026:** the R9 identity check itself could not run, so it cannot be decided whether the named repository is the record-keeping repository. Refused before any session exists, like every row of this table; the later admission reason `it could not be checked against Omnipus's own record-keeping area` (D-A1 reason list) stays for a request that waited in the queue | `delegate: refused — "<repo>" could not be checked against Omnipus's own record-keeping area (<reason>). Nothing was delegated; delegate again.` (`pkg/agent/isolation_copy.go:136`) |
| R4 | git is not installed (**S5, verbatim from the CA ruling — not negotiable**) | `<helper> was not started: an isolated copy needs git, which is not installed here.` |
| R5 | The calling session is itself an isolated child (S8: re-isolation refused) | `delegate: refused — this session already works in its own isolated copy (<path>). Its helpers share that copy; ask for isolation only from a session that has none.` |
| R6 | The branch name this copy will use already exists in the **source** repository — where the branch is created later, at a changed end's hand-over — and is **not** this session's own unbound recovery candidate (FR-037). The branch itself is created inside the copy's own `.git` at admission, so this check guards only the later hand-over; session ids are unique, so a match means external interference or a same-session leftover. An existing binding continues without creating a branch, and a verified same-session recovery candidate — this session's own copy folder, checked out on its own branch — is adopted, not refused | `delegate: refused — <repo> already has a branch named <branch>, so a new copy cannot use it. Rename or remove that branch first.` |
| R7 | The resolved `repo` is inside the isolated-copies folder (`children/`) | `delegate: refused — "<repo>" is inside the folder Omnipus keeps isolated copies in. Name a repository you keep yourself.` |

### Continuation and revival refusals (C-1…C-3, S-1)

A session whose copy was removed at a clean final end is **final**: continuing means a new child, on every revival path (CA 15:27Z Q1; CA ruling 15:57Z). The rule lives in the one body every revival path reaches, `pkg/agent/steering.go::reviveStoppedSessionWith` — after the record is read (and re-read after waiting for an old turn) and before the instruction is stored — so it cannot be bypassed by entering through a different control (`ReviveStoppedSession` alone is not that point: the redirect paths reach `reviveStoppedSessionWith` without it; final parallel map item 2): `delegate action="resume"` (`pkg/tools/delegate_followup.go::executeResume`), `delegate action="steer"` on the terminal record (`::executeSteer` → `::steerReviveStopped`), `delegate action="respond"` (`pkg/tools/delegate_respond.go::deliverNative`, both revive branches), the waiting redirect (`pkg/agent/steer_redirect.go::awaitStoppedAndRevive`), and a person's eligible direct message to the inactive child conversation (`pkg/agent/steering.go::reviveInactiveInbound`) all refuse, each with its own visible text. `delegate action="redirect"` on a finished helper returns before any revival (`pkg/tools/delegate_redirect.go::executeRedirect`), so it gives its own text in that branch. The marker that identifies such a session is server-only bookkeeping the run end step already writes with its record — the same step that removes the copy writes the marker; no new wire field, and a cleared-binding session stays distinguishable from a never-isolated one. Non-isolated revival is unchanged.

`<outcome>` is `done` or `failed`; `<session-id>` is the actual id. The tool texts follow each action's established error shape (`delegate: resume:`, `delegate: steer:`, `delegate: respond:`, `delegate: redirect:`); the person line speaks in the chat voice:

- **C-1 — `delegate resume`** (ruled 15:27Z, kept exact): `delegate: resume: session <session-id> finished <outcome> with no changes, so its isolated copy was removed at that final end. A final end is final — delegate the work again (with isolation, if you want a new copy).`
- **C-2 — `delegate steer`**: `delegate: steer: session <session-id> finished <outcome> with no changes, so its isolated copy was removed at that final end. A final end is final — steer a working helper instead, or delegate new work (with isolation, if you want a new copy).`
- **C-3 — a person's direct message** (chat system line; no execution starts): `I can't wake this helper: it finished <outcome> with no changes, so its isolated copy was removed at that final end. A final end is final — delegate new work instead (with isolation, if you want a new copy).`
- **C-2 on `delegate respond`** (final parallel map item 3; the same text as C-2 with the prefix `delegate: respond:`, added by the existing `pkg/tools/delegate_followup.go::reviveFailure` mapping): `delegate: respond: session <session-id> finished <outcome> with no changes, so its isolated copy was removed at that final end. A final end is final — steer a working helper instead, or delegate new work (with isolation, if you want a new copy).`
- **C-1 on `delegate redirect`** (final parallel map item 3; replaces today's `Use action="resume" to start its next round.` advice for a cleanly-finished isolated helper only — a finished helper without that marker keeps today's text): `delegate: redirect: session <session-id> finished <outcome> with no changes, so its isolated copy was removed at that final end. A final end is final — delegate the work again (with isolation, if you want a new copy).`
- **The waiting redirect** (final parallel map item 3; a redirect whose stop is still landing when the helper reaches a clean final end): no new text. The refusal from `reviveStoppedSessionWith` reaches the parent as the cause in the existing "redirect not delivered" report (`pkg/agent/steer_redirect.go::reportUndeliveredRedirect`); no execution starts. When the cause is the final-end refusal (a C text or S-1), the report ends after that reason, without the closing advice "Re-issue delegate redirect, or use delegate resume."; every other cause keeps the report as it is today (`pkg/agent/steer_redirect.go`, lane B3).
- **Unchanged** (final parallel map item 3): `/redirect` in the chat (`pkg/agent/command_controls.go::RedirectSessionTurn`) already refuses a finished helper before any revival, and task-run end input (`pkg/agent/task_run_end_input.go::handOnRunEndMessages`) never revives a session that has a copy; neither gains a text.

Revival of a session whose copy still exists and is intact is unchanged on every surface: it reuses the same copy, queuing behind the concurrency limit like any start.

**S-1 — a partial survivor without its checkout is not continuable.** S-1 fires only on the recorded "partly removed" state: the copy's folder removal failed partway and the record says so. A copy folder that is missing, or no longer a checkout, for any other reason does not get S-1; it gets the missing-copy texts instead — the D-A1 reason `its isolated copy at <path> is missing or no longer a checkout of it` at admission, and the missing-copy turn text before a turn (see the Unsafe-copy check section). A partly-removed copy is not an intact resumable checkout: there is no folder to continue in, and the lost-copy rule forbids silent re-creation. With the complete copy the branch cannot survive its folder — it lives inside it — so the only survivor is a partly-removed or damaged folder (2026-12-23). Every revival path refuses truthfully — the tool actions with their prefix shapes, the person message in the chat voice:

- **S-1 tool text** (shown for `delegate resume`; `delegate steer`, `delegate respond` and `delegate redirect` give the same text with their own prefix `delegate: steer:`, `delegate: respond:`, `delegate: redirect:`): `delegate: resume: session <session-id> keeps only part of its isolated copy (folder <path>), so there is nothing to continue in. Remove that folder when you no longer need it; a new delegation starts a fresh copy.`
- **S-1 person line** (chat system line): `I can't wake this helper: only part of its isolated copy is left (folder <path>), so there is nothing to continue in. Remove that folder when you no longer need it; a new delegation starts a fresh copy.`
- **S-1 on `delegate redirect`**: S-1 also applies on redirect. `delegate redirect` on a finished helper is an error result only when its copy was removed at a clean final end (C-1 on `delegate redirect`) or was only partly removed (S-1 with the prefix `delegate: redirect:`). A finished helper that never had a copy keeps today's non-error text.

### Deferred admission outcomes (session exists — never a synchronous refusal)

The session record exists **before** admission runs in every path: `pkg/tools/delegate_run.go::launchAndDispatch` launches first, then dispatches, and `pkg/agent/steer_launcher.go::dispatchSteeredSessionWithReservation` can queue before any turn. Admission therefore runs either **immediately** (the caller is still inside the `delegate` call and learns the outcome in the same tool result) or **after the request leaves the concurrency queue** (the parent learns it through the stopped session, its notice and `status`). In both cases the outcome is a visible, durable state on the existing session — never a retroactive "no session", and the already-returned session id is never withdrawn (MAJ-002).

At admission the request is validated against the then-current state, and the base commit is resolved **once, at admission**, and saved on the session record (it never re-resolves later; the disposition compares against this saved base, FR-036). Admission distinguishes **three cases** (MAJ-007), because the checks differ in what can actually collide:

| Admission case | What repeats | What does not |
|---|---|---|
| **First creation** — the session has no binding and no leftover of its own | All pre-launch checks (R1–R7, R9, R10, R11), including the branch-name check R6 against the source repository, where the hand-over later creates the branch (the branch inside the copy is created fresh) | — |
| **Continuation of an existing binding** — the session's copy already exists and is bound | The path/source/authority checks against the recorded binding, and the unsafe-copy check (FR-029); an unsafe or uncheckable copy refuses admission with D-A5 and stays at its named folder | No copy is created and no branch is checked: R6 does not apply (the branch already belongs to this session's copy) |
| **Recovery of an unbound same-session creation** — the copy folder and its branch exist from this session's own interrupted admission, no binding recorded (FR-037) | The path/source/authority checks; the recovery-candidate verification: the folder is this session's own (`children/<child-session-id>`), the branch is `worktree-<child-session-id>` inside the copy's own `.git`, and the folder is checked out on that branch; and the session record holds the original base written at creation (missing or unreadable → D-A4, no adoption); if it cannot be decided whether the folder is there at all or whether it is this session's own leftover, D-A1 with the reason `its earlier isolated copy at <path> could not be checked`; a verified candidate then passes the unsafe-copy check, whose unsafe or undecided result is D-A5 | The branch-name rule R6 does not fire — the branch already lives inside the adopted copy; a candidate that fails verification falls back to the first-creation checks and refuses with R6 |

The **recovered base** of an adoption is the base commit **recorded on the session record at creation time** — the original admission's base (C0) — never the leftover copy's current tip and never a fresh resolution of the repository's default branch. The copy's tip is mutable state (a commit made in the leftover copy while it sits unbound advances its branch without changing folder or branch names), so it is never used as evidence of the original base. The creation step makes the record independent of the checkout by ordering: it resolves the base once, writes it as a server-only field of the **session record the step already writes** — no new file, no new git ref (CA addition 16:25Z, #cross-team 1583520707365834774) — and only then creates the folder and branch at that commit, before any child work and before the vulnerable interval opens. A gateway death between copy creation and the binding write therefore leaves the record already holding C0, and recovery reads the base from that record: a source default that moved C0 → C1, or a leftover branch that advanced C0 → C2 while unbound, changes neither the recovered base nor any later comparison (FR-036). If the recorded base is missing or unreadable when a candidate otherwise verifies — a state external interference can produce, but this engine's own admission cannot, because it writes the record before creating any copy — the session **refuses to adopt** (deferred outcome D-A4): the leftover stays a reported kept copy attributable by its session id (CA-9 B), nothing is certified clean from the current tip alone, and no guessed base is ever recorded. Adoption writes the recorded base as the session's saved base, and FR-036's saved-base rule governs every later comparison from that moment.

**The narrow admission-disposal rule (CA 15:27Z Q3, narrowly).** The admission step removes only the copy it made in this same admission, with no commits on it — its tip still equals the base commit of the attempt and its working tree is unchanged. Omnipus's folder deletion is specified product behaviour with three limits (2026-12-23, architect addition): it deletes **only its own copy folder** under `children/<child-session-id>/`; it deletes **only when the copy is clean** at a final end (release gate passed) **or as part of settling this same attempt** (the narrow rule); and it **never deletes through a link** — the path is resolved first and must be the engine's own folder, reached directly, so a symlink or other link standing at that path is not deleted and is reported honestly. Anything else stays a reported kept copy (CA-9 B): if that cleanup itself fails, the leftover stays on disk, the notice names it honestly, and it is a debt-list item — no retry, no sweep. A copy whose binding was already recorded belongs to the normal rules: a Stop keeps it, and only the run end step disposes of it.

| # | Trigger at admission | Exact outcome and text |
|---|---|---|
| D-A1 | The request no longer passes validation — the full reason list is below | No copy was created by this admission. The session ends stopped with: `The helper could not start: <repo> no longer meets the isolation rules (<reason>).` followed by the reason's ending from the list below |
| D-A2 | Copy creation fails (`git init` or the base setup from the source errors; a disk-full failure is one of these and shows git's own message) | The session ends stopped with: `The isolated copy of <repo> could not be created: "<reason, quoted>". The helper stopped before starting; nothing was delegated.` Any partial artifact this attempt created is removed under the narrow admission rule; if that cleanup fails, the notice adds: `Some partial files remain at <path>; remove them by hand when you no longer need them.` |
| D-A3 | The copy is created but the session-record write fails | The just-created copy is commit-free and owned by this admission, so the narrow admission rule applies: it is removed, and the session ends stopped with: `The helper's isolated copy could not be recorded, so it was removed and the helper stopped; delegate again.` If the removal itself fails, the copy stays, reported: `The helper's isolated copy could not be recorded; it stays at <path>. Remove it by hand when you no longer need it.` |
| D-A4 | A recovery candidate passes verification but the session record holds no readable original base (external interference with the server record; the engine cannot produce this state — it writes the base before creating any copy) | No adoption: the leftover is not taken over and not touched — it stays a reported kept copy attributable by its session id (CA-9 B), a debt-list item if never re-admitted. The session ends stopped with: `The helper could not start: its earlier isolated copy has no recorded starting point, so it cannot be taken over safely. The copy stays at <path>; merge or remove it by hand.` Nothing is certified clean from the current tip alone (MAJ-007, round 5) |
| D-A5 | At admission, a newly created, continuing or recovery copy fails the unsafe-copy check (FR-029), or that check cannot decide — always D-A5, never the D-A1 "could not be checked" reason (see below the reason list) | Admission is refused on the existing session; no helper work starts, the slot is released, and the copy stays untouched — this is not creation-error cleanup. Exact text: `The helper could not start: its isolated copy at <path> could not be checked safely (<reason>). The copy stays at <path>. Delegate new work instead.` Both occurrences of `<path>` name the actual kept folder; `<reason>` states only the observed cause (2026-12-24). |

**The D-A1 reason list and its endings (2026-12-23; endings revised 2026-12-24).** Every `<reason>` the frame `The helper could not start: <repo> no longer meets the isolation rules (<reason>).` carries today, with its fixed ending. Reasons that do not go away by themselves end with `Nothing was delegated. Fix this first, or delegate without isolation.`; every other reason ends with `Nothing was delegated; delegate again.` — a retry can help only there:

| `<reason>` | Ending |
|---|---|
| it is not a git repository | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| its git data is outside this workspace | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| it has no commits yet | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| it is Omnipus's own record-keeping area | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| the branch `<branch>` already exists | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| git is not installed here | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| the delegating session works in an isolated copy | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| it is inside the isolated-copies folder | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| the path does not name a folder inside the workspace | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| the helper's agent is no longer a member of this workspace | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| it uses a git storage option (`<name>`) that isolated copies do not support yet | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| a folder it cannot take over as its isolated copy is already at `<path>` | `Nothing was delegated. Fix this first, or delegate without isolation.` |
| it is no longer the repository recorded for this helper | `Nothing was delegated; delegate again.` |
| its earlier isolated copy at `<path>` could not be checked | `Nothing was delegated; delegate again.` |
| only part of its isolated copy is left | `Nothing was delegated; delegate again.` |
| it is no longer the repository this helper's copy was made from | `Nothing was delegated; delegate again.` |
| its isolated copy at `<path>` is missing or no longer a checkout of it | `Nothing was delegated; delegate again.` |
| it could not be checked against Omnipus's own record-keeping area | `Nothing was delegated; delegate again.` |

The git-storage-option reason shows only when the project changed while the request waited in the queue; otherwise R11 refuses the call before any session exists (2026-12-24).

**D-A1 "could not be checked" versus D-A5 (2026-12-24).** These are two different checks. The D-A1 reason `its earlier isolated copy at <path> could not be checked` is used only when it cannot be decided whether a folder is there at all, or whether that folder is this helper's own leftover (the recovery-candidate check). Once a folder is known to be there and to be this helper's copy, the unsafe-copy check (FR-029) decides: when it finds the copy unsafe, or cannot decide, the outcome is always D-A5, which names the folder that stays — never the D-A1 reason.

A Stop that lands **while the copy is being created** stops the attempt: what exists at that moment is this admission's own, commit-free copy, so the same narrow rule settles it, and the stop notice is exactly one of two texts — `The helper was stopped while its isolated copy was being created; the copy was removed.` or, when part of the copy could not be removed, `The helper was stopped while its isolated copy was being created; part of the copy remains at <path>.` (2026-12-23, architect addition). A Stop that lands **after the binding was recorded** keeps the copy like any Stop (CA pre-ruling 14:53Z).

In every case (D-A1…D-A5) the concurrency slot is released. Artifacts are settled by the narrow admission rule above, except that an unsafe or uncheckable copy under D-A5 always stays untouched; the safety refusal never authorises deletion. For the other outcomes, where the narrow rule reaches (this admission's own, commit-free copy) the artifacts are removed; where it does not (a failed cleanup, or a copy that already carries commits) they stay, and every notice says truthfully what remains; nothing claims a clean state it did not achieve. The stop texts for a Stop landing during creation are the two fixed texts above.

### Unsafe-copy check at admission and before every turn

At admission, after a new copy exists and before the helper starts, Omnipus checks the copy's recorded folder and its git metadata against FR-029. It repeats that check **before every turn** rooted in a requested or inherited copy — including a next round, a resumed or revived turn, and each third-party initial or resumed dispatch (2026-12-24). A successful admission check is not reused as proof for later turns. The recorded copy folder itself must be a real folder, not a link, its `.git` must be a plain directory, `objects/info/alternates` must hold exactly the line Omnipus wrote (2026-12-26), and no link may sit inside `objects/`. These are filesystem checks; no engine git call reads the copy's config. An unsafe shape or an inability to finish the check refuses the admission or turn, keeps the copy and names the actual folder. No fallback to the shared folder, repair, removal or hand-over follows that refusal.

- **Admission text (D-A5)**: `The helper could not start: its isolated copy at <path> could not be checked safely (<reason>). The copy stays at <path>. Delegate new work instead.`
- **Turn text (no helper work starts)**: `The helper's turn was refused: its isolated copy at <path> could not be checked safely (<reason>). The copy stays at <path>. Delegate new work instead.`
- **Turn text when the copy folder is missing (no helper work starts)**: `The helper's turn was refused: its isolated copy at <path> is missing. Delegate new work instead.` It does not say the copy stays, because the folder is gone. When a helper is continued and its copy folder is missing at admission, admission uses the D-A1 reason `its isolated copy at <path> is missing or no longer a checkout of it` instead.

The admission text and the first turn text name the kept folder, not a branch; `<reason>` is the observed failure, never a guessed cause. The refusal is returned through the existing admission or turn-failure path and reported to the parent. It is not a clean end-of-copy verdict and must not trigger disposal. This check is an engine entry check, **not** a new shell-command guard or a per-helper sandbox for third-party programs (S6; FR-011; ADR-032 — External-Agent Workspace Execution & Identity).

**2026-12-25, the reason when the check cannot read the git data (FR-029, D-A5).** For every error of the copy check that is neither "missing" nor "unsafe", `<reason>` is exactly `Omnipus could not read all of its git data`, one sentence for all such errors, with no list by error type. The person then reads, for example: `The helper's turn was refused: its isolated copy at <path> could not be checked safely (Omnipus could not read all of its git data). The copy stays at <path>. Delegate new work instead.` The path and the system error go to the log. The unsafe reasons, such as "borrows objects", stay as they are.

### Run-end order and the recorded all-work-on-branch result

The accepted round's end mark is written **before** the end-of-copy check. The final record does not change within that round: folder, handed-over branch, `changed`, the all-work-on-branch result and any removal marker are recorded in a **separate later isolation update line of the same run generation**, like the final delivery update, never by rewriting the final record (FR-038; 2026-12-24). The admission binding still supplies the known copy folder before that update exists.

The run end step first settles the accepted-message/result decision, so a next round still using the copy prevents disposal, then applies FR-025's release gate **before** the end-of-copy check. **All helper processes gone includes the helper's own helpers and their processes in the same copy, including survivors after a Stop.** If the copy is still in use at that gate, the check is skipped: no hand-over or removal runs; the folder is kept intact and named with the exact still-in-use sentence in both hand-back and status; `isolation_branch` and `isolation_changed` are absent, with no older round's values substituted (2026-12-24). After a completed check, the release gate still applies before removal or hand-over; if a clean check completed but removal fails or something starts using the copy afterward, the recorded `isolation_changed` remains `false`. A successful hand-over is followed by the all-work-on-branch comparison; the later isolation update records only the outcomes actually obtained.

That comparison has three **server-only recorded states**, separate from the boolean `isolation_changed`; it adds no wire field. The `delegate status` **text** carries the same comparison-outcome sentence as the hand-back: the work-outside-branch sentence for `no`, the exact not-checked sentence for `not checked`, and neither for `yes`. Both sentences are produced by the **same text function** for hand-back and status, from the recorded comparison state, never by rechecking the copy on a status read. FR-002's three fields stay unchanged (2026-12-24; planned row 50).

| All work on the handed-over branch | Meaning | Hand-back and status at the folder-only-work sentence's position |
|---|---|---|
| `yes` | The comparison completed: no uncommitted files and all relevant commits are contained in the handed-over branch | No extra sentence |
| `no` | The comparison completed and found work outside the handed-over branch | The existing exact work-outside-branch sentence |
| `not checked` | The comparison failed; it cannot establish either yes or no | `It could not be checked whether all its work is on the branch, so please look in that folder too.` |

A comparison error records `not checked`, never coerces it to `yes` or `no`, keeps the copy, and uses the uncertainty sentence **instead of**, not alongside, the work-outside-branch sentence. A successful hand-over and a decided `changed: true` may still be recorded: this later comparison's failure does not undo those separate facts (FR-013; 2026-12-24).

If the gateway stops immediately after the end mark, before the check and later update, the copy stays and is named from its admission binding. This ended round has no recorded branch or changes result: neither is claimed, including by borrowing another round's old result. A restart does not invent an isolation update, rewrite the final record or automatically remove or hand over the copy (FR-036; 2026-12-24).

### Parent isolation notice and restart delivery

The isolation result reaches the parent as **its own notice**, with a **fixed message ID per helper session and round**, normally sent just before the hand-back. Initial delivery and redelivery reuse that same ID and notice text. The hand-back isolation wording elsewhere in this spec is the content of this notice, not an additional copy appended to the hand-back. After a restart, the notice may arrive **after** the hand-back (2026-12-24; FR-038).

On restart, **one recovery pass** reuses the existing undelivered-message redelivery and its receipt check **by the notice's message ID**. It uses recorded facts only:

| Recorded state at restart | Recovery action |
|---|---|
| Receipt present for this round's notice ID | Nothing: do not send another notice, whether or not an isolation update exists |
| Isolation update present, no receipt for the notice ID | Send the same isolation notice with the same fixed ID, using that round's recorded update |
| End mark present, no isolation update and no receipt for the notice ID | Send exactly `Its isolated copy stays at folder <path>. No isolation result was recorded for this round.` with the fixed notice ID for that round; name the folder from its binding, with no branch or changes claim |

This is notice delivery only: **no new check, hand-over or removal at restart**, no invented isolation update, and **no new store**, file, queue or delivery mechanism. Existing message storage, redelivery and receipts supply the recovery; final records remain immutable. A receipt for the hand-back is not a receipt for the separate isolation notice. A second restart with the notice receipt present sends nothing (2026-12-24; planned rows 52–54; D3 rows 32–34).

If the notice cannot be read when the parent's input is built, building the input fails with that error, and the error is logged. The parent is not woken without the notice. The notice stays saved and without a receipt; a restart delivers it, and the parent can read it in its inbox before then.

### Kept-copy state and field presence

`isolation_path`, `isolation_branch` and `isolation_changed` report the session's **recorded binding and its recorded disposition** — the admission binding and the later isolation update, not a live disk probe. Recorded values survive queued, running, stopped and resumed continuation; those transitions alone do not change them. **An ended round with no later isolation update is a distinct pending outcome** (2026-12-24): only its bound folder is reported; branch and changes are not claimed for that round, and an older round's values are not substituted. The historical records themselves remain intact. A final end whose copy is still in use before the check also reports only the folder: no branch or changes value, and no older round's value in its place; this is a skipped end-of-copy check, not a clean result (2026-12-24). "Absent" for `isolation_changed` means no decided check result has been recorded for the outcome being reported, including this pending end-mark/update gap or an undecidable check. The binding is cleared only after a fully completed clean removal (or the narrow admission rule removed this admission's own copy). `isolation_branch` is present only after the branch is in the project and that successful hand-over is recorded in the later isolation update; it is absent before that recorded success. The separate all-work-on-branch state can be `not checked` even when `isolation_changed` is recorded as `true`. What the parent reads in each state:

| State | `isolation_path` | `isolation_branch` | `isolation_changed` |
|---|---|---|---|
| Queued — first start, not yet admitted | absent (no binding recorded — FR-009) | absent | absent (no check can have run) |
| Running / Stopped / Resumed — first pass, no final end yet | present | absent (the hand-over has not run) | absent (check not yet run) |
| Queued — continuation of a bound session that has **no decided check yet** | present (unchanged value) | absent (no hand-over has run) | absent (still no decided value) |
| Queued / Running / Stopped / Resumed — continuation **after a recorded disposition** (for example changed-kept, then resumed) | present (unchanged value) | present only when the recorded disposition says the hand-over succeeded; absent after a failed or deferred hand-over | **the last recorded value** (for example `true`), retained — the lifecycle transition never resets it |
| Final end, check found changes | present | present when the hand-over succeeded (the normal case); absent when it failed — the copy is kept either way | `true` (recorded) |
| Final end, check found clean, the folder removed — disposition complete | absent — the binding is cleared (nothing left to describe; the branch lived inside the copy and left with it) | absent (no hand-over happens on the clean path) | absent |
| Final end, still in use before the check — not checked | present; copy kept intact | absent — nothing handed over | absent — no check result; an older round's value is not shown in its place (2026-12-24) |
| Final end, checked and clean, but removal then failed or something started using the copy after the check | present | absent | `false` (recorded decided clean check; 2026-12-24) |
| Final end, removal failed partway (the folder remains, not intact) | present — a **survivor record**, not an intact checkout; the hand-back and prose say what remains (2026-12-23: the branch cannot survive its folder — it lives inside the copy — so the old two-artifact partial removals are gone) | absent | `false` (recorded) |
| End-of-copy check could not decide | present (whatever the record holds) | absent | absent — the recorded fact is "no decided value"; the hand-back reports the check as failed |
| End mark recorded, but no later isolation update for that round (including a gateway stop immediately after the mark) | present from admission; copy kept and named | absent — no branch result claimed for this ended round | absent — no changes result claimed; do not substitute a prior round's result (2026-12-24) |
| Later update records changes and successful hand-over, but the all-work-on-branch comparison failed | present; copy kept | present — successful hand-over recorded | `true`; the separate comparison state is `not checked`, and the hand-back uses the exact uncertainty sentence (2026-12-24) |
| Unsafe-copy admission or turn refusal | unchanged for an existing binding; absent if no binding was recorded yet — the refusal text still names the actual folder | unchanged recorded presence; no hand-over runs on the refusal path | unchanged — a safety refusal is not an end-of-copy check |
| Person removes a kept copy folder by hand after the fact | present — the recorded facts do not track later external changes | unchanged (present only if the hand-over had already succeeded) | unchanged |
| Revival of a survivor record whose checkout is gone (any path) | present (recorded facts unchanged) | unchanged | unchanged — the revival is refused with S-1; there is no checkout to continue in |

Both output surfaces carry exactly these recorded facts: `status` (its prose form, `pkg/tools/delegate_status.go::executeDurableStatus`) and `peek` (`::executePeek`) — including the retained values across continuation, on both surfaces. The prose never claims a live existence check it did not perform; it repeats the recorded facts and, at a disposition, names survivors explicitly. The branch-naming rule applies to the status clause as well (2026-12-23, architect addition): before a successful hand-over the prose names only the folder; after a successful hand-over it names folder and branch; a failed hand-over names the folder and the reason. The `isolation_branch` field follows the same rule (2026-12-23, architect addition): present only after the branch is in the project — on both surfaces. The prose of a non-isolated child is unchanged.

### Hand-back and stop-notice texts

The final isolation text below is assembled by Omnipus as its own parent notice, with the fixed per-round message ID, normally just before the hand-back; after restart it may arrive later. It is not appended again to the hand-back (2026-12-24). The same comparison-text function still serves status; Stop texts keep their existing delivery path and are not this final notice. A Stop always keeps a bound copy (CA pre-ruling 14:53Z), so a stop notice states the copy's outcome — kept and named, or, when the Stop landed during creation, settled by the narrow admission rule; only a final end (done or failed) can remove a bound copy.

**The branch-naming rule (2026-12-23):** a notice names the branch only after a successful hand-over — before it, and after a failed hand-over, it names only the folder (and, on failure, the reason). This applies to the hand-back, the stop notice, the `status` prose clause and the `delegate` tool description.

| Situation | Exact text |
|---|---|
| Copy kept (final end, changes found, hand-over succeeded; base text without the folder-only-work sentence) | `<helper> finished in its own copy of <repo>. Its changes are kept, not merged: folder <path>, branch <branch> in <repo>, based on <repo> at commit <base>. Your own uncommitted edits in <repo> were not part of the copy. Please merge the branch in the project; don't run git in the helper's folder.` |
| Copy kept (final end, changes found, hand-over succeeded; uncommitted files, or a branch, tag, stash or HEAD holds a commit not contained in the handed-over branch) | `<helper> finished in its own copy of <repo>. Its changes are kept, not merged: folder <path>, branch <branch> in <repo>, based on <repo> at commit <base>. Your own uncommitted edits in <repo> were not part of the copy. Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch. Please merge the branch in the project; don't run git in the helper's folder.` |
| Copy kept (hand-over succeeded; all-work-on-branch result is `not checked`) | `<helper> finished in its own copy of <repo>. Its changes are kept, not merged: folder <path>, branch <branch> in <repo>, based on <repo> at commit <base>. Your own uncommitted edits in <repo> were not part of the copy. It could not be checked whether all its work is on the branch, so please look in that folder too. Please merge the branch in the project; don't run git in the helper's folder.` |
| End mark without a later isolation update for that round, including after a gateway stop | `Its isolated copy stays at folder <path>. No isolation result was recorded for this round.` |
| Hand-over failed (visible, copy stays; names only the folder and the reason) | `<helper> finished in its own copy of <repo>, but its branch could not be carried into <repo> ("<reason, quoted>"). The copy stays at folder <path>. Nothing was merged.` |
| Copy removed (final end, clean) | `<helper> left <repo> unchanged, so its isolated copy was removed.` |
| Still in use before the end-of-copy check (hand-back and status; no check, hand-over or removal) | `<helper> finished, but something is still running in its own copy of <repo>. The copy was not checked and nothing was handed over, so its work may be only there: folder <path>.` |
| Removal deferred or failed after a completed check (visible, copy stays) | `Its isolated copy was not removed (<reason>). It stays at folder <path>.` |
| Removal failed partway (visible, remains named) | `Its isolated copy was only partly removed (the folder <path>). Nothing else was deleted.` (25 Dec 2026: was ~~`(<what remains>)`~~; the code names the folder, `pkg/tools/delegate_status.go:729`) |
| Stop notice (every stop; copy kept; before any hand-over — folder only) | `Its isolated copy is kept for when it resumes: folder <path>. Nothing was merged.` |
| Stop notice (after an earlier successful hand-over) | `Its isolated copy is kept for when it resumes: folder <path>, branch <branch> in <repo>. Nothing was merged.` |
| Stop notice (after an earlier failed hand-over — folder and reason) | `Its isolated copy is kept for when it resumes: folder <path>. Its work could not be brought into the project: <reason>. Nothing was merged.` |

For a successful hand-over whose all-work-on-branch comparison completed, the folder-only-work sentence appears exactly when there are uncommitted files, or any branch, tag, stash or HEAD of the copy holds a commit not contained in the handed-over branch (`no`); it is absent when there are no uncommitted files and all commits held by those refs or HEAD are contained in the handed-over branch (`yes`). If the comparison fails, the record holds `not checked`, the copy stays, and exactly `It could not be checked whether all its work is on the branch, so please look in that folder too.` replaces the work-outside-branch sentence in the same position, before the final merge sentence; no yes/no result is guessed (2026-12-24). Contained means part of the handed-over branch's history, not just equal to its tip: an older tag already in that history does not trigger the sentence. The engine makes no automatic commit and still hands over only `worktree-<child-session-id>` — keeping the folder does not mean all its work is on the branch (2026-12-24).

For a copy still in use **before** the end-of-copy check, the new still-in-use sentence replaces `Its isolated copy was not removed (<reason>). It stays at folder <path>.` in both hand-back and status **for that case only**. It names no branch and claims no changed/clean result; neither the work-outside-branch sentence nor the not-checked-comparison sentence is appended, because there was no check or hand-over. Other checked-removal, partial-removal and Stop texts stay unchanged (2026-12-24; planned row 51; D3 row 31).

## API and Data

No new endpoint and no new event. The change rides three existing contract shapes (section above). Two data changes at the behavioural level:

- **The child session remembers its copy.** A server-only field on the session's lifecycle record (CA-5 A) stores the copy path, branch, base commit and repository path from admission onward, so redirect, revive, resume and status all resolve the same copy. The later isolation update of the same run generation records disposition facts and the all-work-on-branch state (`yes`, `no`, `not checked`); it never rewrites the round's final record. This bookkeeping never crosses the gateway — the same not-wire-format pattern as `LifecycleRecord.ExecutionID` — and the three-state result adds no new wire field (2026-12-24).
- **The web app shows no new state** under the default (F1 A). The kept copy reaches a person through the helper's line in chat and its separate parent isolation notice, normally just before the hand-back and possibly after it following restart; existing message storage/redelivery/receipts are reused, with no new store or wire field (2026-12-24).

### Execution matrix — where a helper works, per kind and binding

The full behaviour in one table (MAJ-005). "Per-path run lock" is the existing external-dispatch lock (`pkg/agent/external_dispatch.go::acquireRunSlot` with the workspace run lock keyed on `acquireWorkspaceRunLockCtx`); it exists on the third-party dispatch path only — native helpers never take it, today or with this feature.

| Helper kind | No isolation, none inherited | `isolation` requested | Inherits a copy (S8: parent is isolated, call omits the field) |
|---|---|---|---|
| Native child | shared workspace folder; concurrency unchanged — no run lock involved | turn root = its own copy (FR-010); native concurrency unchanged | turn root = the parent's copy |
| Third-party program (claude-code / codex / opencode) | shared folder as its program working folder; the per-path run lock serialises same-folder program runs, exactly today | program working folder = its own copy; the per-path run lock keys on the copy, so isolated siblings of one repository run in parallel | program working folder = the parent's copy; the per-path run lock keys on that copy |

Claude Code and OpenCode have no per-helper sandbox of their own — same as today (2026-12-23, stated explicitly): for them the copy is working-folder separation, not an added enforcement boundary. [ADR-032 — External-Agent Workspace Execution & Identity](../architecture/ADR-032-external-agent-workspace-execution.md), as amended for person presets, still governs the programs' sandbox posture: Codex keeps its own sandbox where its effective person preset has not disabled it, and its one writable folder is the copy, whose own `.git` sits inside it (named test, row 41). The #1979 exception to decision 1 changes only the working folder for requested or inherited isolation; its no-isolation path, target identity, preset rules and per-path lock are unchanged. FR-029's admission and every-turn refusal is an engine entry check, not a new third-party confiner (2026-12-24). That a third-party helper commits inside its copy is proven per program by test (test row 18; Codex's outcome proven live, never assumed).

---

## User Stories & Acceptance Criteria

### User Story 1 — Delegate a helper into its own copy of a project (Priority: P0)

A parent agent coding in a workspace wants two helpers to change the same project without overwriting each other. Today they share one folder and queue or collide. With `isolation: { repo: "work/my-project" }` on the `delegate` call, each helper gets its own complete copy of that repository — its own `.git` inside the copy folder — on its own branch, created when the helper actually starts.

**Why this priority**: this is the epic's core (#872). Everything else exists to make this safe.

**Independent Test**: delegate two helpers with isolation on the same repository; observe two copy folders, two branches, both helpers running at the same time, and no shared-folder writes.

**Acceptance Scenarios**:

1. **Given** a workspace whose `work/my-project` is a git repository with commits, **When** the parent calls `delegate` with `action: run` and `isolation.repo = "work/my-project"`, **Then** the child is admitted with its own copy folder — its own `.git` inside it — under `workspaces/<workspace>/children/<child-session>/`, on a new branch `worktree-<child-session-id>` based on the repository's cached `origin/HEAD` commit (or its current HEAD when no cached default exists), and the child's file tools, shell and installs operate inside that copy.
2. **Given** a child working in its copy, **When** the child runs `git commit` inside the copy, **Then** the commit lands on the copy's own branch.
3. **Given** two helpers delegated with isolation on the same repository, **When** both are admitted, **Then** both run at the same time in two different copy folders — native helpers need no lock; for third-party programs the per-path lock keys on each copy, not on the shared folder.
4. **Given** a third-party worker (Claude Code, Codex or OpenCode) delegated with isolation, **When** its program starts, **Then** Omnipus has created the copy and started the program with the copy folder as its working folder — one path for all three programs.

### User Story 2 — A clean helper leaves nothing behind (Priority: P0)

A parent asks for isolation for safety, not to collect folders. A helper that changed nothing must not leave a copy or a branch behind when its run reaches a final end (done or failed). A Stop is not a final end — it is resumable, so a Stop never removes the copy (CA pre-ruling 14:53Z).

**Why this priority**: without clean removal, every lookup-style delegation litters the disk and the repository with branches.

**Independent Test**: delegate a read-only task with isolation and let it finish; observe the copy folder and the branch gone. Stop another read-only child; observe the copy kept and the stop notice naming it.

**Acceptance Scenarios**:

1. **Given** a child working in its copy, **When** the child's run reaches a final end having changed no tracked file, added no untracked file and left no branch, tag, stash or HEAD pointing to a commit other than the saved base, and every check succeeds without using the copy's config, **Then** the copy folder is deleted — no git call; the branch lived inside the copy and leaves with it, and the source repository gains no branch — and the hand-back says the copy was removed (2026-12-24: commits retained away from the original branch count as changed).
2. **Given** a child stopped before its first edit, **When** the stop lands, **Then** the copy folder still exists (its branch inside it with it), the stop notice names the folder — before any hand-over a notice names only the folder — and a later resume reuses that same copy.

### User Story 3 — A helper's changes are kept and named, never merged (Priority: P0)

A helper that changed something must never lose its work, and nothing may merge automatically (go-git cannot merge; a wrong merge can overwrite a sibling). The copy is kept, its branch is carried into the source repository by the hand-over (only after every process of the helper is gone), and its folder path, branch and base commit are given back so the parent agent or a person can merge it with ordinary git in the project repository (founder Q4, 21 Dec 2026).

**Why this priority**: this is the "clean-up destroys changed work" trap in the current ladder (`git worktree remove --force`), turned into the feature's central promise.

**Independent Test**: delegate a task that edits a file; after completion observe the copy still present, the hand-back text naming folder, branch and base commit, and `status` reporting the three kept-copy fields.

**Acceptance Scenarios**:

1. **Given** a child finishing with a tracked edit, an untracked file or a new commit, **When** the end-of-copy check runs, **Then** the branch is taken over into the source repository by the hand-over (only the branch `worktree-<child-session-id>`, only after nothing still uses the copy), the copy is kept, the hand-back names the folder, branch and base commit, states that nothing was merged and that the parent's own uncommitted edits were not part of the copy, after a completed comparison includes the exact folder-only-work sentence when there are uncommitted files, or any branch, tag, stash or HEAD of the copy holds a commit not contained in the handed-over branch (and omits it when there are no uncommitted files and every such commit is contained in the handed-over branch, including an older tagged ancestor), ends with `Please merge the branch in the project; don't run git in the helper's folder.`, and no timer ever removes it. If the all-work-on-branch comparison fails, the later isolation update records `not checked`, the copy stays, and the exact uncertainty sentence replaces the folder-only-work sentence in that same position. No automatic commit is made (2026-12-24).
2. **Given** a completed child with a kept copy whose hand-over succeeded, **When** the parent reads `status` or `peek`, **Then** the response carries `isolation_path`, `isolation_branch` and `isolation_changed: true`; a kept copy whose hand-over failed carries no `isolation_branch` (the branch is not in the project); a completed child whose copy was removed carries none of the three.
3. **Given** a kept branch for a project repository that lives under the workspace's `work/` folder, **When** the parent agent (or a person) merges it with ordinary git commands in that project repository, **Then** the merge runs under the normal tool policy — the git-evidence guard protects only Omnipus's own evidence repository, so it does not refuse; a conflict is handled with git as usual (for example `git merge --abort`); there is no merge step and no approval card, and nothing merges automatically (founder Q4, 21 Dec 2026).
4. **Given** a copy containing changes and a process still using it when the owning helper finishes, **When** the release gate runs before the end-of-copy check, **Then** the check, hand-over and removal do not run; the folder stays intact, hand-back and status use the exact still-in-use sentence, and both `isolation_branch` and `isolation_changed` are absent without substituting an older round's values. A completed clean check followed by failed removal or later use remains the separate `false` case (2026-12-24).

### User Story 4 — Refusals are exact and honest (Priority: P0)

A parent that asks for something impossible must get a clear refusal naming what to do — never a silently shared folder (the ladder's degrade-to-subfolder behaviour) and never a half-started child.

**Why this priority**: the CA's answer to "what if git is missing" rules out any silent fallback; the refusal texts are the feature's contract with the parent agent.

**Independent Test**: for each pre-launch trigger (R1–R7, R9, R10, R11), make the `delegate` call and observe the exact text and that no child session exists afterwards; for the deferred admission outcomes (D-A1…D-A5, immediate and queued), observe the existing session ending stopped with its exact text and the slot released.

**Acceptance Scenarios**:

1. **Given** `isolation.repo` that is absolute, carries `..`, resolves outside the workspace, or sits inside the copies folder, **When** the parent calls `delegate`, **Then** the call fails with text R1 (or R7 for the copies folder), no child session is created, and no copy folder exists.
2. **Given** `isolation.repo` naming a folder that is not a git repository (or does not exist), or a repository without commits, **When** the parent calls `delegate`, **Then** the call fails with text R2 or R3 and no child session is created.
3. **Given** a machine without git in its PATH, **When** the parent calls `delegate` with isolation, **Then** the call fails with the S5 text, word for word, with `<helper>` replaced by the target's name — and no child session is created.
4. **Given** a parent that is itself an isolated child, **When** it calls `delegate` with isolation for its own helper, **Then** the call fails with text R5; its helper may still be delegated *without* isolation and inherits the parent's copy.
5. **Given** a repository that already has a branch with the copy's name, **When** the parent calls `delegate`, **Then** the call fails with text R6 and no child session is created — the branch check is pre-launch (the branch is guarded where the hand-over will later create it, in the source). **And** a repository where copy creation fails (`git init` or the base setup) is different: the session already exists, so the outcome is D-A2 on that session (the `<reason, quoted>`) — the call never pretends no session was created.
6. **Given** a valid isolated request admitted immediately or returned as queued, **When** admission runs and the request no longer passes (the repository changed, creation fails, or the record write fails), **Then** the existing session ends stopped with the exact deferred outcome text D-A1, D-A2 or D-A3, the concurrency slot is released, artifacts are settled by the narrow admission rule, the notices say truthfully what remains, and the parent receives the failure — it is never a retroactive "no session" answer.
7. **Given** a requested or inherited copy that fails the unsafe-copy check, or cannot be checked, **When** admission or any later turn is about to start, **Then** that admission or turn is refused before helper work starts, the copy stays untouched, and the exact admission or turn sentence names its folder; no deletion, hand-over or shared-folder fallback follows (2026-12-24; FR-011; FR-029).

### User Story 5 — Without isolation, nothing changes (Priority: P0)

Every existing user and agent keeps today's behaviour byte for byte: shared folder, the ADR-032 per-path lock (external program dispatches only), the same refusal paths. Isolation is opt-in per call, decided by the parent agent (founder, 10 Dec 2026, 19:30:16Z).

**Why this priority**: the epic must not regress the default delegation path used by every agent today.

**Independent Test**: run the existing delegation regression suite plus one new scenario; observe no copy folder is ever created without the field, native helper concurrency is unchanged (no run lock on the native path), and the external per-path lock still serialises same-folder third-party programs.

**Acceptance Scenarios**:

1. **Given** a `delegate` call with no `isolation` field, **When** the child runs, **Then** no copy folder is created, the child works in the shared workspace folder as today (or in the parent's copy when it inherits one, S8), and two native helpers on the same folder run concurrently exactly as today — the per-path run lock applies to third-party program dispatches only.
2. **Given** any `delegate` action other than `run`, **When** its arguments carry an `isolation` field, **Then** the call is rejected as schema-invalid (the field exists on the run shape only) and nothing starts.

### User Story 6 — Isolation obeys the delegation controls (Priority: P1)

Stop, redirect, resume, queue and retry must behave on an isolated child exactly as #2181 rules for any child — the copy follows the session, never the turn, and never loses work.

**Why this priority**: the founder's 10 Dec order makes #1979 agree with the #2181 package; a copy that broke stop or resume would fork the control plane.

**Independent Test**: steer, stop, resume, redirect and retry an isolated child through the delegate actions; observe one copy per session throughout.

**Acceptance Scenarios**:

1. **Given** a running isolated child, **When** it is redirected, revived or resumed while its copy exists, **Then** the same copy folder and branch are reused — never a second copy, and the session's server-only record still names the one copy.
2. **Given** `delegate action="stop_all"` over a tree of isolated children, **When** the stops land, **Then** every child's copy is kept — a Stop never removes a copy — and each child's stop notice names its copy folder and branch; a later resume of any child in the tree reuses its own copy.
3. **Given** more delegated children queued than the concurrency limit allows, **When** an isolated child waits in the queue, **Then** no copy folder exists for it until it is admitted.
4. **Given** a completed isolated child with a kept copy, **When** the parent delegates the same task again (a retry), **Then** the retry is a new session with a fresh copy from the current base, and the old kept copy is untouched and still reported by the old session's `status`.
5. **Given** an isolated child whose run reached a clean final end (done or failed, no changes), so its copy was removed, **When** any revival path targets that session — the parent resumes it, the parent steers it, or a person sends it a direct message — **Then** the revival is refused at the shared point `reviveStoppedSessionWith` with the exact text for that surface (C-1 on resume, C-2 on steer, C-2 with the `delegate: respond:` prefix on respond, the existing "redirect not delivered" report for a waiting redirect, C-3 on the person's chat line) — and `delegate redirect` returns the C-1 text with its own prefix — and no copy is re-created, no execution starts — a clean final end is final; continuing means a new child (CA 15:27Z Q1; CA ruling 15:57Z; final parallel map items 2–3).
6. **Given** an isolated child that finishes clean while a message to it is already accepted, **When** its run ends, **Then** its next round starts at once in the same copy and the message is answered there; the copy is not removed and no copy-removed marker is written, because removal is decided only after that decision (FR-038; final parallel map item 4).

### User Story 7 — An isolated child installs into its own folder (#1050) (Priority: P2)

Workspace-scope environment installs share one folder today. An isolated child's turn root is its copy, so its installs belong to its own copy, beside it in the data folder, and cannot clobber a sibling's (26 Dec 2026: was ~~land inside the copy~~). A clean removal of the copy removes them too.

**Why this priority**: expected to fall out of CA-4 A with no product code (D7 A); the reproduction test decides — reproduce first, close with the test if it already passes.

**Independent Test**: the RED reproduction test installs in two isolated siblings and asserts two separate install folders; plus one hands-on row.

**Acceptance Scenarios**:

1. **Given** two isolated sibling children, **When** each runs `environment_setup` for the same tool, **Then** each install belongs to its own copy, beside it in the data folder, and neither sees the other's install (26 Dec 2026: was ~~lands under its own copy folder~~).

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

A person watches a helper work in their workspace, as today. The only visible differences, all in chat: the delegation may answer with a refusal sentence when isolation is impossible; the hand-back of a changed helper names a folder, a branch and a base commit instead of only a summary; a helper's stop notice may name a kept copy. The parent agent or a person merges the named branch with ordinary git commands, and Omnipus builds no merge step and never deletes a changed copy on a timer.

## Accessibility and Keyboard

Removed: no UI surface (same reason as UI Screens and States).

## Design-System Components

Removed: no UI surface (same reason as UI Screens and States). If F1 opens a frontend lane, the design-system check runs there before any component is chosen.

## Security and User Promises

This feature touches `pkg/sandbox`, `pkg/gitevidence` and the shell's per-turn rules — security-lead focus areas (`pkg/sandbox`, `pkg/security`, `pkg/audit`). Three reviews are named by the rulings and are part of this epic's gate, not extras:

1. **S6 — no grant; the source's `.git` stays closed.** (2026-12-23: the complete copy with its own `.git` replaces the linked worktree and withdraws the one-`.git` grant — the earlier design granted the child write access to the named repository's `.git` so it could commit; the copy's own `.git` removes that need.) An isolated child runs git and commits inside its own copy folder: the copy — its own `.git` included — sits inside the child's already-writable work folder, so the sandbox needs no new rule, and the named source repository's `.git` stays closed — no write, no read (a named test proves the child cannot change the source's `.git`). The known consequence of the old design — the copy shared the repository's `.git`, so a child could change that repository's other branches and refs — is withdrawn with it. At admission and **before every turn**, including requested and inherited copies and third-party initial or resumed dispatches, FR-029's unsafe-copy check is repeated (2026-12-24); on failure the admission or turn is refused, the copy stays untouched, and both refusal sentences name the kept folder. This is not a clean verdict and never authorises disposal, nor does the check add a per-helper sandbox to a third-party program. God Mode: a named test decides whether an isolated helper's shell can use its own copy in God Mode; a fix, if one is needed, is decided later. Third-party programs: Claude Code and OpenCode have no per-helper sandbox of their own — same as today (the copy is separation, not an added boundary); Codex has exactly one writable folder, the copy, whose own `.git` sits inside it. The area stays security-relevant: the security review (HARD-RULES R9) runs before build and the result goes to the founder as a security note.
2. **The git package in the release image (S4).** Adding git to `docker/Dockerfile.goreleaser` gets a security read of the added package, and the image-size change is reported on the epic.
3. **Merge-back and the git guard (settled by founder Q4, 21 Dec 2026 — #delivery 16:09Z, https://discord.com/channels/1562043866010959883/1573596177264541766/1584603654399336459).** The earlier open item — "a kept branch is merged by a person, outside Omnipus's agent sandbox, no guard change proposed" — is superseded by this ruling. The CA's exact text: "Merge-back (founder Q4, 21 Dec 2026): Omnipus builds no merge step and no approval card. A kept helper branch is merged with ordinary git commands in the project repository, by the parent agent or a person, as in Claude Code; conflicts are handled with git as usual (for example git merge --abort). For this, the git-evidence guard protects only Omnipus's own evidence repository: a git command is guarded when the repository it would act on, after following -C, --git-dir, GIT_DIR, .git files (gitdir: pointers, worktrees) and symlinks, is <workspace>/work/.git. A command acting on an independent project repository under work/ follows the normal tool policy, like any other folder. The rules for the evidence repository do not change (read verbs only), and the guard fails closed: if the target repository cannot be determined, it is treated as the evidence repository." (CA text, 21 Dec 2026, 16:20Z, decisions/2026-12-16-ca-rulings.md; one missing apostrophe restored). This **narrows a security control in `pkg/sandbox`** (the git guard — `pkg/sandbox/gitguard.go::enclosingProtectedWorkdir`, whose protected folder is registered by the `Protect` call site in `pkg/gitevidence/repo.go`, `sandbox.ProtectRepoWorkdir`), so the **R9 security review (on Sonnet) is required for landing 1, with its findings to the founder**, and the change goes **inside #1979 landing 1** (it is not built yet). The evidence repository is recognised by file identity, compared directly with `<workspace>/work/.git` (2026-12-23); an isolated copy's own `.git` is a different directory by file identity, so the copy sits under the normal tool policy. Automatic merging stays forbidden on every engine surface (go-git cannot merge; a wrong merge can overwrite a sibling's work — settled S2/S3): what changes is the shell guard's scope only, so the parent agent's or a person's own `git merge` in a project repository is ordinary tool policy. A BDD scenario, the guard-routes outline, dataset D9 and test rows 8 and 31 pin this.
4. **Sources are project repositories only (defensive requirement).** The isolation source is valid only for a project repository. The one refusal rule (CA 15:27Z Q2): Omnipus refuses only **its own record-keeping repository** — decided by file identity, symlinks followed: the named repository's resolved `.git` directory is compared directly with the engine's own record repository's `<workspace>/work/.git` (the workspace evidence repository, `pkg/gitevidence/repo.go::Open`; 2026-12-23: file identity instead of top-level-plus-common-dir, which only the linked worktree needed); a name or path-prefix match alone never refuses. A separate project repository cloned under `work/` — the feature's principal use case — carries its own `.git`, so it is a valid source; that holds whether it sits directly under `work/` or inside another repository's working tree. A symlink alias whose resolved target is the record repository is refused (named test, row 13). Before any refusal or admission, the named folder must itself be the repository (no upward search, R2). No access to the source is granted at all — the source's `.git` stays closed (FR-011, item 1 above) — so there is no grant-scope rule left to state. The build security review (Sonnet, HARD-RULES R9) covers this rule before build; this source rule needs no guard change (the guard is narrowed only as FR-020 states, item 3 above); this is source validation at admission, not a new shell rule.
5. **Engine git runs without repository-supplied callbacks, and never reads the copy's config (defensive requirement).** Every engine git operation on a copy — create (`git init` and the base setup), inspect, check, hand-over, remove — runs with repository-supplied callbacks (hooks, configured helpers) disabled, because those operations carry engine authority and must never hand that authority to code a repository can choose (FR-029). Creation, the end-of-copy check and the hand-over run with an empty git folder of Omnipus as their git folder, so neither the project's nor the copy's settings decide what runs. The end-of-copy check reads the project's stored commits and uses a private index file. No setting of the copy is read. From the project, creation only looks up the `origin` address and the author name and email; the person's global ignore file is also read (2026-12-24). At admission, before every turn in a requested or inherited copy, and before the hand-over, the recorded copy folder and its `.git` must satisfy the same integrity check: the recorded copy folder itself is a real folder, not a link, `.git` is a plain folder, `objects/info/alternates` is absent, and no link sits inside `objects/` (2026-12-24). An unsafe or undecidable copy refuses the admission or turn, or prevents the hand-over as applicable; the copy stays untouched, and the admission and turn messages both name its actual folder. None of these refusals permits disposal. Nothing a copy supplies — its config, its hooks, its filters — runs during any engine operation on it (named test, row 37). Failures are still reported honestly with their `<reason, quoted>`: git's own output when git reported something, otherwise Omnipus's plain reason. This boundary is part of the pre-build security review's scope, with real-git negative tests (test order rows 14, 37, 38).

Against `docs/security.md` and `docs/tools.md`: the feature changes what a delegated child may write — it now writes only inside its own copy, whose `.git` sits inside it, while the source's `.git` stays closed — and adds git to the image; both pages get matching updates (DOC-002, DOC-003). No approval flow changes: who is asked for an approval during an isolated child follows the #2181 B4 rule unchanged.

Withdrawn with the linked worktree (2026-12-23): the old known-consequence note that a child's `git stash` touches a stash ref shared by all worktrees of the repository, and that a child could create or move refs in the shared `.git`. The copy now carries its own `.git`, so the child's stash and refs are its own; as before, no new shell rule is added by this feature.

---

## Behavioral Contract

Primary flows:

- The isolation result is its own parent notice, normally just before the hand-back, using the same fixed message ID for that helper session and round on initial delivery and recovery. A restart makes one recovery pass through existing undelivered-message redelivery and the notice-ID receipt check: update/no receipt sends the same notice; end mark/no update/no receipt sends the exact pending-result text; receipt present sends nothing. Recovery performs no check or hand-over, adds no store and may deliver the notice after the hand-back (FR-036; FR-038; 2026-12-24).
- At a final end the accepted round's end mark is written before the end-of-copy check; folder, branch, `changed` and comparison/removal outcomes are written only in a separate later isolation update of the same run generation. Final records never change within a round. A gateway stop immediately after the mark leaves the copy kept and named, with no branch or changes claim for that round (FR-036; FR-038; 2026-12-24).
- When a `delegate run` call carries `isolation.repo` and every check passes, the system creates the copy at admission — `git init` in the copy folder, one alternates line naming the project's objects folder so the copy reads the project's full history, without the source project's tags, no shallow cutoff (2026-12-26) — and roots the child's turn in it.
- When a child is stopped — by its parent, by `stop_all`, by a redirect's stop half — the system keeps the copy and names it in the stop notice (before any hand-over, folder only); a Stop never removes a copy (CA pre-ruling 14:53Z), and a resume, redirect or revival reuses that same copy while it exists.
- When any branch, tag or stash in a copy, or its HEAD, points to a commit other than the saved base, the end-of-copy check counts it as CHANGED, even if the helper switched back to the original branch and the files match the base; these reads never use the copy's config, and any error keeps the copy with a visible check failure (2026-12-24).
- When an isolated child's run reaches a final end (done or failed) and the end-of-copy check finds it clean and nothing still uses the copy, the run end step deletes the copy folder — no git call; the branch lived inside the copy and leaves with it — and says so in the hand-back.
- When the check finds changes and nothing still uses the copy, the run end step hands over only the branch `worktree-<child-session-id>` from the copy into the source repository, keeps the copy, and the hand-back names the branch only after that hand-over succeeded — a failed hand-over is reported with the folder and the reason only. After success, a completed comparison records `yes` or `no` and applies the exact folder-only-work sentence only for `no`; an older tag already in the handed-over branch's history does not trigger it. A failed comparison records `not checked`, keeps the copy and uses the exact uncertainty sentence instead. No automatic commit is made (FR-013; 2026-12-24).
- When the check finds changes, the copy is kept, reported in the hand-back and in `status`/`peek`, and never removed on a timer.
- When anything still uses a copy at its final end before the check — a background writer of the owning run, a helper of that helper sharing the copy, its processes surviving a Stop, or a live descendant beyond a stopped borrower — the run end step skips the check, does **no removal and no hand-over**, keeps the folder intact, and uses the exact still-in-use sentence in hand-back and status. Branch and changes fields are absent, not an older round's values. Nothing retries either action automatically. A clean check completed before a later removal failure or new use remains the recorded `false` case with the existing deferred/failed-removal line (FR-025; FR-027; 2026-12-24).
- When a session whose copy was removed at a clean final end is revived by any path — `delegate resume`, `delegate steer`, `delegate respond`, a waiting redirect, or a person's direct message — the revival is refused at the shared point (`reviveStoppedSessionWith`) with that surface's text (C-1, C-2, C-2 with the respond prefix, the existing "redirect not delivered" report, C-3); `delegate redirect` on such a session returns the C-1 text with its own prefix instead of advising a resume; a clean final end is final (CA 15:27Z Q1; CA ruling 15:57Z; final parallel map items 2–3).
- When an isolated helper finishes while a message to it is already accepted (or a result of its own helper is waiting), the next round starts at once and uses the same copy; the run end step decides removal only after that decision, so no accepted message is lost and the copy stays (FR-038; final parallel map item 4).
- When a recorded disposition value exists, every later continuation — queued, running, stopped, resumed — keeps reporting it; a new ended round without its later isolation update instead reports the bound folder only, without substituting an older round's outcome. Earlier records remain unchanged, and only an actual later isolation update records that round's disposition (FR-014; FR-038; 2026-12-24).
- When a session carries only a survivor record (recorded as partly removed: the checkout is gone, part of the folder remains), every revival path, redirect included, refuses truthfully with S-1 — nothing re-creates the copy and nothing falls back to the shared folder.
- When a third-party helper runs with isolation, the system starts its program with the copy as its working folder — working-folder separation, one path for Claude Code, Codex and OpenCode; for Claude Code and OpenCode this is not an added enforcement boundary (ADR-032), and Codex keeps its own sandbox where its effective preset has not disabled it.
- When a `delegate run` call has neither a requested nor an inherited isolation binding, the system behaves exactly as today.

Error flows:

- When any pre-launch refusal trigger fires (R1–R7, R9, R10, R11, in the fixed order), the system refuses the call, starts no child, and creates no copy folder.
- When admission fails — immediately or after the queue — the system ends the existing session stopped with the exact deferred outcome text (D-A1…D-A5, the D-A1 reason list with its endings), releases the slot, settles artifacts by the narrow admission rule, and its notices say truthfully what remains.
- When copy creation fails (`git init` or the base setup — a disk-full failure included), the system reports the `<reason, quoted>` on the existing session (D-A2) — never a claim that no session existed.
- When the end-of-copy check cannot decide (for example the copy folder vanished, a branch/tag/stash/HEAD read errors, or the base-only ignore-rule check errors), the system reports the check as failed visibly in the hand-back and keeps whatever exists — it never guesses "clean".
- When the copy fails FR-029's integrity check at admission or before any turn, or that check cannot decide, the admission or turn is refused before helper work starts, the copy stays untouched, and the exact admission or turn text names the actual folder. No fallback, hand-over or disposal follows the refusal (2026-12-24).
- When removal is deferred or fails, the copy stays, and the hand-back and `status` say so; nothing retries removal automatically.

Boundary conditions:

- When the repository has a cached remote default branch, the copy is based on that commit — even when the local HEAD is detached elsewhere; when it has no cached default, on the repository's current HEAD commit; the hand-back names the base commit either way (CA-7 A — no network fetch, ever; the base is read from the source's local state, and the only transfers are local, between the source and the copy).
- When the caller is itself an isolated child, isolation for its helpers is refused (R5); a helper call without isolation inherits the parent's copy.
- When a queued isolated child is admitted, the copy is created then — never at queue time; the same admission settles it whether it ran immediately or after the queue.
- When the gateway dies between copy creation and the binding write, the leftover is attributable by the child session id in its folder and branch names, and the next admission of that same session adopts it (FR-037) — the recovery case repeats the path/source/authority checks but not the branch-name rule, and the recovered base is the base commit the creation step recorded on the session record **before** creating the copy (the original admission's base) — never the leftover copy's current tip and never a re-resolved default; a leftover branch that advanced while unbound does not change it, and a missing recorded base refuses adoption (D-A4). Nothing sweeps it.

## Edge Cases

- What happens when two isolated helpers are delegated at the same moment? Expected: two copies, two branches, both admitted — the branch names are derived from unique session ids, and each copy gets its own run-lock key.
- What happens when the named repository is inside another child's copy folder? Expected: refusal R7.
- What happens when the repository path is a symlink pointing outside the workspace? Expected: refusal R1 (the resolved location must stay inside the workspace).
- What happens when the repository is a git repository with an unborn HEAD (no commits)? Expected: refusal R3.
- What happens when only gitignored files changed in the copy? Expected: only ignore rules present at the saved base can make this clean; rules the helper added never hide a change. If deciding those base rules fails, the copy stays and the check failure is visible (FR-012; 2026-12-23).
- What happens when the base commit named in a kept hand-back no longer exists (the person reset the repository)? Expected: `status` still reports the kept fields; the copy stays; nothing re-checks the base.
- What happens when the gateway dies **between copy creation and the binding write** (the crash boundary, FR-037)? Expected: folder and branch exist, no binding is recorded. The names carry the child session id, so the leftover stays attributable without any startup reaper. The creation step already wrote the original base (C0) as a server-only field of the session record **before** it created the copy, so the record survives the death with the base in it. On the session's next admission (an eligible native helper re-admitted by the boot pass, or a queued promotion) the admission **adopts** that same-session leftover — it reuses the folder and branch, completes the binding with the **recovered base read from that record** (C0 — never the leftover checkout's current tip, even if the branch advanced while unbound; never a re-resolved default, even if the source's cached default moved on), and proceeds; it never creates a second copy beside them, and R6 does not fire on its own branch (the branch already lives inside the adopted copy). A candidate that fails the recovery verification (a folder that is not checked out on its own branch) refuses with R6 like any first-creation collision; a candidate that verifies but finds no recorded base refuses adoption outright (D-A4 — the leftover stays a reported kept copy, nothing is certified clean from the tip). A third-party worker stays stopped by the existing boot rule with the leftover kept and attributable; a session never re-admitted leaves the leftover as a debt-list item (CA-9 B). Adoption is scoped to the same child session id only — never another session's folder.
- What happens when someone revives a session that carries only a survivor record (a removal that failed partway — the folder remains, not intact)? Expected: the revival is refused truthfully with S-1 on every surface — there is no checkout to continue in, nothing is re-created, and nothing falls back to the shared folder; the recorded facts stay unchanged.
- What happens when a gateway restart cuts an isolated child off? Expected: the copy stays on disk either way (a restart is not a run end). A third-party worker is left stopped by the existing boot rule (`pkg/agent/boot_helper_resume.go::resumeRestartHelper` resumes eligible *native* helpers only), and an eligible native helper is resumed into the same copy; `status` still reports the binding. No sweep touches any copy (CA-9 B — crash leftovers are a debt-list item, not new deletion code).
- What happens when a person deletes a kept copy folder by hand? Expected: nothing reacts — no sweep, no re-creation. The recorded fields do not track later external changes: `status` keeps reporting the recorded binding, and the prose does not claim a live existence check it did not perform. The recorded facts change only when a disposition completes.
- What happens when a person deletes the owning session outright (a web or REST delete)? Expected: a delete is not a run end, so the copy is not removed — only the run end step removes, and only a clean final end (CA pre-ruling). The copy becomes an unowned leftover on the disk-use debt list, findable under `children/`; nothing sweeps it.
- What happens when an isolated child is delegated a task with a goal? Expected: goals, criteria and judging work unchanged; isolation changes only where the files are.

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not silently fall back to a shared folder when isolation cannot be delivered, because the CA ruled an explicit request is refused with a clear message, never silently shared (the existing ladder's degrade-to-subfolder rung must be unreachable for isolation requests).
- The system must not merge anything automatically, because go-git cannot merge and a wrong merge can silently overwrite a sibling's work (settled S2/S3). This forbids engine-driven merging only: the parent agent's or a person's own `git merge` in a project repository under `work/` is ordinary tool policy — no merge step, no approval card (founder Q4, 21 Dec 2026).
- The system must not remove any copy — changed or clean — on a Stop, because a Stop is resumable and the copy is what a resume continues in (CA pre-ruling 14:53Z). The one removal not owned by the run end step is the narrow admission rule: the admission step may remove the commit-free copy of its own failed or interrupted admission (CA 15:27Z Q3) — never a bound copy, never on a Stop that lands after the binding.
- The system must not remove a kept copy on any timer or sweep, because kept work is removed only by the parent agent's or the person's explicit action (settled S3, CA-9 B).
- The system must not accept a source repository that Omnipus itself owns for its own record-keeping, because isolation must never widen to Omnipus's own stores; sources are project repositories only (FR-028; the formal security review covers this boundary).
- The system must not let engine git operations execute programs a repository supplies (hooks, configured helpers), because engine git runs with engine authority, outside the child's confinement (FR-029; covered by the pre-build security review).
- The system must not fetch from any remote, because a network step would add an egress question the rulings did not take (CA-7 A). The only transfers in this design are local, between the source repository and the copy (base setup: the base commit source → copy; hand-over at a changed end: the branch copy → source).
- The system must not grant an isolated child any access to the source repository's `.git` — the source's `.git` stays closed (FR-011; 2026-12-23, withdrawn grant) — and must not delete anything outside its own copy folder, only when clean or settling its own attempt, never through a link (the narrow rule and FR-012's deletion limits).
- The system must not add a worktree lock, a `.worktreeinclude` mechanism or git-redirection checks, and must not change the git guard for the copy's place or beyond the narrowing FR-020 states (founder Q4, 21 Dec 2026), because CA-8 and CA-2 A ruled the minimal set and the copy's place outside `work/` needs no guard change; the FR-020 narrowing needs the Sonnet security review, with its findings to the founder.
- The system must not reuse or modify the existing `OpenIsolatedCheckoutAtCommit`/`RemoveIsolatedCheckout` symbols for this feature, because the plan-engine resume path depends on their exact degrade-and-force semantics; the feature adds new functions beside them (S9 and the map's risk note).
- The system must not build a fourth worktree implementation, a merge engine, a shared build cache or a new settings key; `pkg/agent/runner/worktree.go` stays on the structural-debt list (CA brief, S9).
- The system must not offer `isolation` on any `delegate` action other than `run` (contract shape: one optional object on the run action only).

### Machine-Verifiable Constraints

**Error codes / messages**: each pre-launch refusal trigger (R1–R7, R9, R10, R11) produces exactly its listed text, with the listed substitutions, and no child session record and no copy folder are created — R6 applies only where a new branch is actually being created (a verified same-session recovery candidate is adopted, not refused). The S5 text is binding verbatim. Deferred admission failures (D-A1…D-A5) produce exactly their listed text on the existing session — immediate or queued — including the truthful leftover lines when a cleanup fails; a session is never retroactively answered with "no session". The revival refusals produce exactly their surface texts (C-1 on resume, C-2 on steer, C-3 on a person direct message) for a cleanly-finished isolated child, and S-1 on every revival path for a survivor record without its checkout (CA 15:27Z Q1; CA ruling 15:57Z); non-isolated revival is unchanged.

**Contract shape**: `DelegateRunAction` gains exactly one optional property `isolation` (object, `additionalProperties: false`, one required property `repo`, string, `minLength: 1`). `DelegateStatusResponse` and `DelegatePeekResponse` each gain exactly the three optional fields `isolation_path`, `isolation_branch`, `isolation_changed`, whose presence and retained values follow the recorded binding-and-disposition rules above — a recorded `isolation_changed` survives every continuation state, and `isolation_branch` is present only after a successful hand-over has carried the branch into the project (2026-12-23). No other contract file changes under the default: the clean-final marker and the recovered base are server-only bookkeeping, not wire fields. The generated types are regenerated; `pkg/api/generated/adr091_contract_test.go::TestContract_ADR091_DelegateRunActionRejectsWait` stays green.

**Copy location**: every copy folder is created at `workspaces/<workspace-id>/children/<child-session-id>/` — never under `work/` (CA-2 A), never inside a repository.

**Branch and base**: the branch is `worktree-<child-session-id>`, created inside the copy's own `.git` at admission, from the repository's cached `origin/HEAD` commit when one exists, else from its current HEAD commit — the cached default wins even when the local HEAD is detached elsewhere (CA-7 A). The source repository gains the branch only at a changed end's hand-over. The hand-back names the base commit, and every later clean/changed comparison runs against the base saved at admission, never against a re-resolved ref.

**Disposal**: only the run end step removes a bound copy; only after a final end (done or failed); only when the check finds the copy clean — by deleting the copy folder, no git call (the branch lived inside it) — or hands the branch over when it finds changes; only when **nothing still uses the copy** — no process of the owning run, no process of any borrower (a borrower that received a Stop leaves its background processes alive, and they count), and no live descendant beyond a stopped borrower in the delegation tree; and only when no steering or replacement decision on the outcome is pending (FR-025…FR-027). Omnipus's deletion reaches only its own copy folder under `children/<child-session-id>/`, only when clean or settling its own attempt, never through a link. A Stop removes nothing that is bound. The one exception is the narrow admission rule (CA 15:27Z Q3): the admission step removes only the commit-free copy of its own failed or interrupted admission. A deferred removal is final for that run: the copy stays kept and reported, and nothing retries removal automatically.

**Ordering**: a queued child creates no copy; the copy exists and passes the unsafe-copy check at admission before the child's first turn runs; that safety check repeats before every requested or inherited isolation turn or third-party dispatch, with failure refusing the turn and keeping its named folder (2026-12-24). The end-of-copy check runs before the completion disposition publishes; the hand-over runs only after the release gate has passed, and no disposal happens while the outcome decision is pending.

**Scope boundaries**: the system MUST NOT accept an absolute path, a `..` segment, an out-of-workspace resolution, an engine-owned record-keeping repository, or a `children/`-inside path as `isolation.repo`, and MUST NOT start a child for a refused call.

## Integration Boundaries

### git (system binary)

- **Data in / out**: engine-internal git calls (`git init`, the local base setup and hand-over between the source and the copy, ref and status reads) run from Omnipus's own code with a scrubbed environment — the same pattern the existing ladder uses; the child's *own* git commands run inside its copy through its normal shell. Engine git operations never execute anything a repository supplies — no hooks, no configured helpers — and never read the copy's git config (FR-029): a scrubbed environment alone is not a substitute for that rule.
- **Contract**: none (system binary, not a wire surface). Availability is probed before admission (R4).
- **On failure**: a deferred admission outcome on the existing session (create — the pre-launch refusal table has no creation row), or a visible hand-back line (check); never a silent degrade.
- **Development**: real git in tests (the ladder's tests already do); no git mock.

### The child's runtime (native and third-party)

- **Data in / out**: the turn root (native) or working folder (third-party) is the copy; everything downstream — file tools, shell, Landlock rules, installs — reads it through the existing `TurnWorkspaceDir` seam.
- **Contract**: `DelegateRunAction.yaml` (request), `DelegateStatusResponse.yaml` / `DelegatePeekResponse.yaml` (kept copy), `SessionMessageHandback.yaml` unchanged (hand-back text).
- **On failure**: pre-launch refusals (R1–R7, R9, R10, R11) and deferred admission outcomes (D-A1…D-A5); a lost copy folder is reported, never re-created silently — after a clean final end removed it, every revival path refuses at the shared boundary with its surface text (C-1/C-2/C-3; CA ruling 15:57Z), and a survivor without its checkout refuses with S-1.
- **Development**: real CLIs for third-party rows; the existing runner drivers are the integration seam (lane B2).

---

## Ambiguity Warnings

None. Every point this spec needs is settled by the binding inputs, and the two open founder questions (F1, F3) have their own sections with defaults that keep the spec complete without them. Two proposals made here by the spec author are marked for the CA's spec check, not ambiguities: the exact field names `isolation_path` / `isolation_branch` / `isolation_changed` (CA-6 fixed the *count and meaning*, not the names), and the branch name `worktree-<child-session-id>` (the CA withdrew `omnipus/<child-id>` in favour of the Claude Code `worktree-<name>` shape; the child session id is the only caller-independent name this product has).

---

## BDD Scenarios

### Feature: Delegation — isolated workspace per child (complete copy)

#### Scenario: Isolated helper works in its own copy on its own branch

**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a workspace whose `work/my-project` is a git repository with commits and a cached `origin/HEAD`
- **And** the calling agent may delegate to the target
- **When** the agent calls `delegate` with `action: run`, a task, and `isolation.repo` set to `work/my-project`
- **Then** the child is admitted and runs with its copy at `workspaces/<workspace>/children/<child-session>/`, and the copy carries its own `.git` with the repository's full history up to the base — no shallow cutoff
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

#### Scenario: Clean helper's copy is removed with no git call

**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a child finishing its isolated run with no tracked change, no untracked file, and no branch, tag, stash or HEAD pointing to a commit other than the saved base
- **When** the run reaches its final end and the run end step successfully checks every ref, HEAD and the files without using the copy's config
- **Then** the copy folder is deleted with no git call — the branch lived inside the copy and left with it, and the source repository gained no branch at any point
- **And** the hand-back contains the exact clean line `…left <repo> unchanged, so its isolated copy was removed.`

#### Scenario Outline: Every branch, tag, stash and HEAD is checked against the saved base

**Traces to**: User Story 2, Acceptance Scenario 1; User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a copy whose files match the saved base and whose `<commit state>` remains at the child's final end
- **When** the run end step checks the copy, without using the copy's own config
- **Then** `<decision>` — a clean working tree or a switch back to the original branch never hides work retained elsewhere (FR-012; 2026-12-24)
- **And** any inspection error keeps the copy and is reported as a failed check, never as clean

**Examples**:

| commit state | decision |
|---|---|
| the helper committed on another branch, then switched back to the original branch at the base | CHANGED; keep the copy and its other branch's commit |
| a tag points to a commit other than the base (lightweight and annotated tag variants) | CHANGED; keep the copy |
| a tag points to an older ancestor of the base | CHANGED; the comparison is with the saved base, not whether the tagged commit is new |
| a stash points to a commit other than the base (including an older entry in the stash) | CHANGED; keep the copy |
| detached HEAD points to a commit other than the base, even with the same file tree | CHANGED; keep the copy |
| enumerating or reading any branch, tag, stash or HEAD errors | check failed visibly; keep whatever exists |
| all branches, tags, stashes and HEAD, where present, point to the base and all checks succeed | clean control; removal may proceed only after the release gate passes |

#### Scenario: Stop never removes a child's copy

**Traces to**: User Story 2, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a running isolated child whose copy has no changes
- **When** its parent stops it
- **Then** the copy folder and the branch inside it still exist on disk
- **And** the stop notice contains the exact line `Its isolated copy is kept for when it resumes: folder <path>. Nothing was merged.` with the real values — before any hand-over a notice names only the folder
- **But** nothing was deleted by the stop

#### Scenario: Changed helper's copy is kept and named in the hand-back

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a child that edited a tracked file in its copy
- **When** the child finishes and nothing still uses the copy
- **Then** the branch `worktree-<child-session-id>` has been carried into the source repository by the hand-over, and the copy folder still exists with the branch inside it
- **And** the hand-back names the folder, the branch and the base commit, contains the sentences `Its changes are kept, not merged` and `Your own uncommitted edits in <repo> were not part of the copy.`, and ends with `Please merge the branch in the project; don't run git in the helper's folder.`
- **And** if the tracked edit remains uncommitted, it includes exactly `Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch.` before the merge sentence; nothing commits the edit automatically (2026-12-24)
- **But** no timer or sweep removes the copy afterwards

#### Scenario Outline: The hand-back warns only about work outside the taken-over branch

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** a changed copy with `<work in the folder>` and `<taken-over branch>`
- **When** the child reaches its final end, nothing still uses the copy, and the hand-over succeeds and the all-work-on-branch comparison completes
- **Then** the hand-back names the kept folder, branch and base and the exact sentence `Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch.` is `<sentence presence>` (FR-013; 2026-12-24)
- **And** the hand-back still ends with `Please merge the branch in the project; don't run git in the helper's folder.`
- **And** the project receives only the named branch's existing tip; the engine makes no automatic commit, takes over no other branch, and leaves the folder-only work intact
- **And** the sentence appears exactly for uncommitted files or a commit held by any branch, tag, stash or HEAD that is not contained in the handed-over branch; membership in its history counts as contained, so an older tag already in that history does not trigger it (2026-12-24)

**Examples**:

| case | work in the folder | taken-over branch | sentence presence |
|---|---|---|---|
| commit on another branch | a commit only on another branch; the helper switched back to the original branch | still at the saved base | present once |
| uncommitted file only | an edited or untracked file, with no new commit anywhere | still at the saved base | present once |
| both plus a normal commit | an uncommitted file and a commit only on another branch | has a normal commit on `worktree-<child-session-id>` | present once |
| everything committed — control | all work committed on `worktree-<child-session-id>`, no uncommitted file or commit held outside that branch's history | has all the work | absent |
| work only in a stash | a stash holds a commit not contained in the named branch; no uncommitted file or work only on another branch | still at the saved base | present once |
| work only in a tag | a tag holds a commit not contained in the named branch; no uncommitted file | still at the saved base | present once |
| work only in detached HEAD | HEAD holds a commit not contained in the named branch; no uncommitted file | still at the saved base | present once |
| older tag in the handed-over branch's history — control | an older tag created in the copy points to a commit already in the handed-over branch's history; no uncommitted file or outside-history commit | contains the tagged commit | absent |

#### Scenario: A failed all-work-on-branch check records not checked

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Error Path

- **Given** a copy whose changes were decided and whose hand-over succeeded
- **When** checking whether all its work is contained in the handed-over branch fails
- **Then** the later isolation update records the separate state `not checked`, not `yes` or `no`, and the copy stays (FR-013; 2026-12-24)
- **And** the hand-back contains exactly `It could not be checked whether all its work is on the branch, so please look in that folder too.` where the work-outside-branch sentence would go, before the unchanged final merge sentence
- **And** the work-outside-branch sentence is absent — uncertainty is not reported as either all work on the branch or known work outside it
- **And** `isolation_changed: true` and the successfully handed-over branch remain separate recorded facts; no automatic commit is made (planned row 48; D3 row 28)

#### Scenario Outline: Status and hand-back share the comparison-outcome text

**Traces to**: User Story 3, Acceptance Scenarios 1–2
**Category**: Alternate Path

- **Given** a recorded successful hand-over and all-work-on-branch result `<result>`
- **When** the hand-back is produced and the parent later reads `delegate status`
- **Then** the hand-back and status text both contain `<comparison sentence>` exactly once, or neither sentence for the `yes` control, using the same text function from the recorded state (FR-013; 2026-12-24)
- **And** expected text comes from the fixed specification literals, not by calling that text function to obtain the oracle; equality between two wrong outputs cannot pass
- **And** status does not rerun the comparison or add a wire field; FR-002 still has exactly three optional isolation fields (planned row 50)

**Examples**:

| result | comparison sentence |
|---|---|
| `no` | `Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch.` |
| `not checked` | `It could not be checked whether all its work is on the branch, so please look in that folder too.` |
| `yes` | neither comparison sentence |

#### Scenario: Status and peek report a kept copy

**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a completed child with a kept copy whose branch was carried into the project (the hand-over succeeded)
- **When** the parent reads `delegate action="status"` and `delegate action="peek"` for it
- **Then** both responses carry `isolation_path`, `isolation_branch` and `isolation_changed: true`
- **And** for a completed child whose hand-over failed, both responses carry `isolation_path` and `isolation_changed: true` but no `isolation_branch` — the branch is not in the project (the notice names the folder and the reason)
- **And** for a completed child whose copy was removed, both responses carry none of the three fields

#### Scenario: Parent merges its helper branch in a project repository under work/

**Traces to**: User Story 3, Acceptance Scenario 3
**Category**: Positive Path

- **Given** a kept copy whose project repository lives at `work/my-project` inside the workspace
- **When** the parent agent (or a person) runs `git merge worktree-<child-session-id>` with ordinary git commands in that project repository
- **Then** the merge runs under the normal tool policy — the git-evidence guard does not refuse it, because the target repository is the project's own, not Omnipus's evidence repository
- **And** a conflict is handled with git as usual (for example `git merge --abort`), with no merge step and no approval card built by Omnipus
- **But** Omnipus still merges nothing itself, on any surface — no automatic merge (founder Q4, 21 Dec 2026)

#### Scenario Outline: The evidence-repository guard follows every route to its target

**Traces to**: User Story 3, Acceptance Scenario 3
**Category**: Error Path

- **Given** a git command whose `<route>` names or reaches a repository
- **When** the guard determines which repository the command would act on by following the route (`-C`, `--git-dir`, `GIT_DIR`, `.git` files — gitdir pointers and worktrees — and symlinks)
- **Then** `<outcome>`

**Examples**:

| route | outcome |
|---|---|
| a `.git` **file** (gitdir pointer or worktree link) pointing at `<workspace>/work/.git` | refused — the followed target is the evidence repository |
| `GIT_DIR` set to `<workspace>/work/.git` | refused — the environment route reaches the evidence repository |
| `--git-dir <workspace>/work/.git` | refused — the flag route reaches the evidence repository |
| `git -C <workspace>/work …`, or `-C <workspace>/work/<sub>` where `<sub>` has no `.git` of its own (both resolve to the evidence repository `<workspace>/work/.git`) | refused — the resolved target is the evidence repository (a nested repository with its own `.git`, reached by `-C`, is allowed — the positive row) |
| a symlinked folder whose resolution lands in the evidence repository | refused — the symlink is followed before the decision |
| a command whose target repository cannot be determined (a route to a repository is there but cannot be resolved: broken `.git` file, dangling link, missing `--git-dir` target, unreadable metadata) | refused fail-closed — treated as the evidence repository |
| a command in a folder with no repository on any level | not guarded (normal tool policy) |
| an independent project repository under `work/` (own `.git`, own top level and common dir) | allowed — it follows the normal tool policy, like any other folder |

And the evidence repository's own rules do not change: its read verbs (`log`, `blame`, `show`, `diff`) stay allowed and its mutations stay refused (founder Q4, 21 Dec 2026; CA text 21 Dec 16:20Z).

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

#### Scenario: Repository whose git data is outside the workspace refused

**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Error Path

- **Given** a folder `work/linked` inside the workspace that is a git repository whose git data lies outside the workspace (for example a `.git` file pointing to a git folder elsewhere on the machine)
- **When** a parent delegates with `isolation.repo` set to `work/linked`
- **Then** the call fails with refusal text R10 exactly, checked right after R2
- **And** no child session record exists, no folder exists under `children/`, and nothing was read from the outside git data to set up a copy

#### Scenario Outline: A project with an unsupported git storage option is refused at the delegate call

**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Error Path

- **Given** a real project repository at `work/p` made as `<project>`, with at least one commit
- **When** a parent delegates with `isolation.repo` set to `work/p`
- **Then** `<outcome>`
- **And** for a refused project, R2 ("is not a git repository") and R3 ("has no commits yet") never fire instead, no child session record exists and no folder exists under `children/`

**Examples**:

| project | outcome |
|---|---|
| a SHA-256 project (`git init --object-format=sha256`) | the call fails with refusal text R11 exactly, naming the option |
| a partial clone (`git clone --filter=blob:none`) | the call fails with refusal text R11 exactly, naming the option |
| a shallow clone (`git clone --depth=1` from a `file://` address; with a plain path git ignores `--depth`) | the call fails with refusal text R11 exactly, naming `shallow` |
| a normal project (SHA-1, full clone) — control | R11 does not fire; the request is admitted as in the happy path |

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

- **Given** a source repository that already contains a branch named `worktree-<some-id>` — where the hand-over would later create this copy's branch
- **When** a delegation would derive that same branch name
- **Then** the call fails with refusal text R6 exactly
- **And** the existing branch is untouched

#### Scenario: Copy creation failure settles the session at admission

**Traces to**: User Story 4, Acceptance Scenario 5
**Category**: Error Path

- **Given** a repository where copy creation fails (`git init` or the base setup from the source errors — a disk-full failure included), and a valid isolated request admitted immediately (the caller still inside the call)
- **When** creation fails at admission
- **Then** the existing session ends stopped with the exact text D-A2 with its `<reason, quoted>`, and the tool result reports that outcome
- **And** any partial artifact of this admission is settled by the narrow admission rule, and the session id is never withdrawn or answered retroactively with "no session"

#### Scenario: Default path unchanged without the field

**Traces to**: User Story 5, Acceptance Scenario 1
**Category**: Happy Path

- **Given** two native helpers delegated to the same folder without an `isolation` field
- **When** both run
- **Then** no folder exists under `children/` for either
- **And** both run concurrently on the shared folder exactly as today — no run lock serialises them, because the per-path lock exists on the third-party dispatch path only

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
- **And** each stop notice names that helper's own copy folder (before any hand-over, folder only)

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
- **Then** each install belongs to its own copy, beside it in the data folder (26 Dec 2026: was ~~lands under its own copy folder~~)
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
| codex | keeps its own `workspace-write` sandbox; its one writable folder is the copy, whose own `.git` sits inside it — that commit access works within that one folder is proven by this test, not assumed |

#### Scenario: A still-running process leaves the changed copy unchecked

**Traces to**: User Story 3, Acceptance Scenario 4
**Category**: Edge Case

- **Given** a copy containing a tracked edit, untracked work or a new commit, and a process still using that copy when its owning helper finishes
- **When** the release gate runs before the end-of-copy check
- **Then** no end-of-copy check, hand-over or removal runs; the folder and its work stay intact
- **And** hand-back and status use exactly `<helper> finished, but something is still running in its own copy of <repo>. The copy was not checked and nothing was handed over, so its work may be only there: folder <path>.`
- **And** `status` and `peek` report only `isolation_path`; `isolation_branch` and `isolation_changed` are absent, not `false`, and no older round's values are shown in their place (FR-014; FR-025; FR-027; 2026-12-24)
- **And** the older deferred-removal line, both comparison-outcome sentences and the merge instruction are absent for this case; no process is killed and nothing retries automatically
- **And** variants with a prior recorded `true` or `false` still omit that older value; controls where a clean check completed before removal fails or a process starts using the copy retain `false` and the existing deferred/failed-removal line (planned row 51; D3 row 31)

#### Scenario: Final end with a live background writer keeps the copy

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated child whose release gate passed and whose end-of-copy check then found the copy clean
- **And** a background process of this run starts using the copy after that check, before removal
- **When** the run end step checks release before removal
- **Then** the copy is kept and named, not removed, and the decided `isolation_changed: false` is recorded
- **And** the hand-back and status report that removal was deferred with the existing exact deferred line, not the unchecked still-in-use sentence (2026-12-24)
- **But** the background process is not killed by the disposition

#### Scenario: A running inheriting helper defers the parent's clean removal

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated parent reaching final end with unchanged files, whose copy is still in use by one of its own inheriting helpers before the check
- **When** the run end step decides the disposition
- **Then** the removal is deferred: the copy stays on disk and the deferral is visible in the hand-back and in `status`
- **But** nothing re-checks or removes the copy later on its own — the deferred copy stays a kept, reported copy (FR-027), and a person or the parent decides what happens to it

#### Scenario: A stopped borrower's background writer keeps the copy

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated parent, and one of its inheriting helpers that received a plain Stop and left a background process still writing in the copy (a Stop leaves its background processes alive)
- **When** the owning run reaches a final end and the release gate finds that use before the end-of-copy check
- **Then** the copy is kept and reported, not removed — release is decided by whether anything still uses the copy, not by which sessions are running
- **And** no background process is killed to simplify the disposal

#### Scenario: A live descendant behind a stopped borrower keeps the copy

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an inheriting helper that received a Stop but has a live grandchild helper still running in the copy (live descendants can hide behind a stopped node in the delegation tree)
- **When** the owning run reaches a final end and the release gate finds that use before the end-of-copy check
- **Then** the copy is kept and reported — the release check accounts for borrowers' surviving processes and descendants beyond stopped nodes, and does not rely on the completion frontier (`pkg/agent/steer_completion.go::hasRunningOrQueuedDescendant` excludes stopped descendants)
- **And** there is **no removal and no hand-over**, also after a Stop; the same-copy helper and its processes still count in FR-025's all-processes-gone gate, and the folder is named in the deferral (2026-12-24; D3 row 30)
- **And** the deferral is visible, and nothing retries removal or hand-over automatically

The three borrower scenarios above hit the release gate before the check: the exact still-in-use sentence appears in hand-back and status, the check is skipped, both branch and changes fields are absent, and no older round's values are substituted. They do not certify a clean result merely because the fixture started with unchanged files (2026-12-24; planned row 51).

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
- **And** the concurrency slot is released, this admission created no copy, and the session id is never withdrawn

#### Scenario: Repository changed while queued fails at admission

**Traces to**: User Story 4, Acceptance Scenario 6
**Category**: Edge Case

- **Given** a queued isolated request whose repository is moved while it waits
- **When** the queued session is promoted
- **Then** the session ends stopped with the exact text D-A1 and the reason names what no longer holds
- **But** the already-returned session id is never retroactively withdrawn

#### Scenario: Stop during copy creation settles the attempt

**Traces to**: User Story 4, Acceptance Scenario 6
**Category**: Edge Case

- **Given** an isolated child whose copy is being created at admission, the binding not yet recorded
- **When** a Stop lands during that creation
- **Then** the creation attempt is stopped, and the copy this admission made — commit-free, unbound — is settled by the narrow admission rule (CA 15:27Z Q3)
- **And** the stop notice is exactly one of the two fixed texts: `The helper was stopped while its isolated copy was being created; the copy was removed.` or `The helper was stopped while its isolated copy was being created; part of the copy remains at <path>.` — never a claim that nothing exists

#### Scenario: A Stop after the binding keeps the copy

**Traces to**: User Story 6, Acceptance Scenario 2
**Category**: Edge Case

- **Given** an isolated child whose copy was created and its binding recorded at admission
- **When** a Stop lands at any later moment
- **Then** the copy is kept like any Stop (CA pre-ruling 14:53Z) and named in the stop notice
- **But** the admission step does not remove it — it is a bound copy now, and only the run end step ever disposes of it

#### Scenario: Admission failing after creation removes only its own commit-free copy

**Traces to**: User Story 4, Acceptance Scenario 6
**Category**: Error Path

- **Given** an admission where the copy was created and the session-record write failed
- **When** the admission settles the failure
- **Then** the just-created copy — commit-free, owned by this admission — is removed under the narrow rule, and the session ends stopped with the exact D-A3 text
- **And** if the removal itself fails, the copy stays, and the notice names it truthfully; nothing sweeps it

#### Scenario: Omnipus's own record area refused as source

**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Error Path

- **Given** a workspace whose record-keeping repository (the engine's own evidence repository) is named as `isolation.repo`, by its own path or through a name that resolves onto it
- **When** the admission checks resolve the named repository's real top level and git common directory (symlinks followed) and compare them with the engine's record repository
- **Then** the call is refused with text R9 exactly — the resolved identity matches
- **And** no copy is created and no git-metadata access is granted for it

#### Scenario: An independent project cloned under work/ is a valid source

**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a workspace whose `work/` folder is Omnipus's own record-keeping repository, and a project the person independently cloned at `work/my-project` with its own git metadata
- **When** a parent delegates with `isolation.repo = "work/my-project"`
- **Then** the request is admitted — the resolved top level and git common dir are the project's own, not the record repository's
- **And** the copy is created from the project repository as in the happy path (CA 15:27Z Q2)

#### Scenario: A symlink alias onto the record repository is refused

**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Error Path

- **Given** a symlink inside `work/` whose target resolves onto Omnipus's record repository (its top level or its git common dir)
- **When** a parent names the symlink's path as `isolation.repo`
- **Then** the resolution follows symlinks to the real paths, the identity matches the record repository, and the call is refused with text R9
- **And** the refusal is decided by the resolved real paths — a different name alone never admitted it (CA 15:27Z Q2, named test row 13)

#### Scenario: Engine git operations run without repository-supplied callbacks

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** a project repository that carries its own hook scripts and helper configuration
- **When** Omnipus creates (git init and the base setup), inspects, checks, takes over or removes a copy of it
- **Then** the engine operations complete without running any of those scripts or helpers, and without reading the copy's own git config
- **And** any engine-operation failure is still reported with its `<reason, quoted>`: git's own output when git reported something, otherwise Omnipus's plain reason

#### Scenario: The child cannot change the source's .git

**Traces to**: User Story 1, Acceptance Scenario 2
**Category**: Error Path

- **Given** an isolated child working in its own copy, and the source repository at `work/my-project`
- **When** the child's shell runs a git command that would write to the source repository's `.git` (for example `git -C ../work/my-project commit` or any ref update there)
- **Then** the write is refused — the source's `.git` sits outside the child's writable work folder, which the sandbox already confines, and no grant widens it
- **And** the source repository's `.git` is unchanged (named test, row 36; 2026-12-23)

#### Scenario Outline: A rigged copy runs nothing during Omnipus's check, hand-over and removal

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Error Path

- **Given** a kept copy with a `<rig>` planted in or around its own `.git`
- **When** Omnipus runs the end-of-copy check, the hand-over or the removal on that copy
- **Then** `<expected result>` — nothing the copy supplies runs with engine authority, and no engine git call reads the copy's config (FR-029; 2026-12-23)

**Examples**:

| rig | expected result |
|---|---|
| a rewritten copy config (hook paths, filter drivers, aliases) | no engine operation reads or follows it — creation, the check and the hand-over run with an empty git folder of Omnipus, the check reads the project's stored commits with a private index, and no setting of the copy is read |
| hook scripts planted in the copy's `hooks/` folder | none executes during any engine operation |
| a clean or smudge filter defined in the copy | no filter runs; the file check runs with an empty git folder of Omnipus, reads the project's stored commits with a private index, and reads no setting of the copy |
| a nested repository cloned inside the copy | the copy counts as changed, so it stays kept (FR-012) |
| `objects/info/alternates` other than the one line Omnipus wrote (another line, an extra line, the file missing or a link), or a link inside `objects/` | no hand-over at all — the copy is kept and the notice names the folder and the reason (FR-029; 2026-12-26) |

#### Scenario: A changed alternates file or links in the copy are refused before the hand-over

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Error Path

- **Given** a changed copy whose `objects/info/alternates` is not exactly the one line Omnipus wrote (another line, an extra line, the file missing or a link), or with a link inside `objects/` (planted or damaged; 2026-12-26)
- **When** the run end step prepares the hand-over
- **Then** there is no hand-over: the copy is kept and the notice says so honestly, naming only the folder and the reason — no branch name
- **And** nothing is executed from the copy during the check that preceded the refusal (named test, row 38)

#### Scenario: The hand-over waits until every process is gone

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a changed copy at its final end with a background writer of the owning run, a borrower's process, or a live descendant still using the copy
- **When** the run end step decides the disposition
- **Then** no check, hand-over or removal happens: the copy is kept intact and the exact still-in-use sentence appears in hand-back and status, with branch and changes fields absent; no older round's values are substituted (FR-025; 2026-12-24)
- **And** the release gate covers hand-over as well as removal, the deferral is visible, and nothing retries automatically (named tests, rows 39/51)

#### Scenario: Notices name the branch only after the hand-over

**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Edge Case

- **Given** a changed copy whose hand-over failed
- **When** the hand-back and the `status` clause are written
- **Then** they name only the folder and the reason — no branch name — and the same rule holds for the stop notice and the `delegate` tool description
- **And** after a successful hand-over, the hand-back and the `status` clause name folder and branch (named test, row 40)

#### Scenario: Codex works in one writable folder

**Traces to**: User Story 1, Acceptance Scenario 4
**Category**: Alternate Path

- **Given** a Codex worker delegated with isolation on a repository
- **When** the worker's run makes a change and commits it inside the copy
- **Then** the commit lands inside the copy's own `.git` — the copy is Codex's single writable folder — and the source repository's `.git` shows no change (named test, row 41; 2026-12-23)

#### Scenario: Ignore rules the helper added don't count

**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a child that added an ignore rule during its run — an edited or new `.gitignore`, or an entry in its copy's `.git/info/exclude` — and a file only that rule would ignore
- **When** the end-of-copy check runs
- **Then** the file counts as a change: the check applies only the ignore rules present at the base commit (named test, row 42; 2026-12-23)
- **And** the copy is kept and its branch taken over — a clean verdict is never reached through a helper-added rule
- **And** when the check cannot decide which ignore rules the base holds, the check fails and the copy is kept

#### Scenario: The copy is created from an empty template

**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a person whose git template folder (or `init.templateDir`) holds hooks, and a source repository with Git LFS-tracked files
- **When** Omnipus creates the copy (`git init` and the base setup)
- **Then** the copy's `.git` holds no hook from the person's template folder — the init ran with the empty template (named test, row 43; 2026-12-23)
- **And** Git LFS filters stay off in every Omnipus git call, so LFS-tracked files remain pointer files in the copy
- **And** the docs state the pointer-file limit as a known limit, not a feature (DOC-001)

#### Scenario: An unchanged copy is removed even when the project has an older tag

**Traces to**: User Story 1, Acceptance Scenario 1; User Story 2, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a project whose tag points to an older ancestor of the saved base commit
- **When** the isolated copy is created at that base
- **Then** it has the base's full history but none of the source project's tags (FR-008; 2026-12-24)
- **When** the helper changes nothing and reaches its final end with nothing still using the copy
- **Then** the end-of-copy check is clean and the copy folder is removed with no git call — the source tag was not imported and cannot make the untouched copy CHANGED (FR-012; planned row 47; dataset D3 row 25)
- **And** the hand-back reports the copy removed, and the source repository never gains the helper branch

#### Scenario Outline: An unsafe copy is refused at admission and before every turn

**Traces to**: User Story 4, Acceptance Scenario 7
**Category**: Error Path

- **Given** a requested or inherited copy at `<path>` for `<entry>`, with any unsafe or uncheckable shape in dataset D10 — including a copy that passed an earlier check and was changed afterwards
- **When** the engine reaches `<boundary>`, before starting any helper work there
- **Then** it returns `<refusal>` with the actual folder and observed reason — the admission or turn is refused, the copy stays untouched, and no hand-over, removal, repair or shared-folder fallback occurs (FR-011; FR-029; 2026-12-24)
- **And** no engine git call reads the copy's config; an existing binding's recorded fields are unchanged by this refusal
- **And** the safe-copy control starts normally, and a turn without requested or inherited isolation keeps today's behaviour (named test, row 44)

**Examples**:

| entry | boundary | refusal |
|---|---|---|
| newly created copy | admission, after creation and before helper work | exact D-A5 admission text, naming `<path>` |
| continuing bound copy | admission | exact D-A5 admission text, naming `<path>` |
| same-session recovery candidate | admission, before adoption | exact D-A5 admission text, naming `<path>` |
| native helper's next round | before its next turn | exact unsafe-copy turn text, naming `<path>` |
| helper inheriting its parent's copy | before every inheriting turn | exact unsafe-copy turn text, naming `<path>` |
| resumed or revived native helper | before the resumed or revived turn | exact unsafe-copy turn text, naming `<path>` |
| third-party initial or resumed dispatch | before starting the program | exact unsafe-copy turn text, naming `<path>` |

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
- **And** if the copy is missing, removed or unsafe, the goal is "could not be checked", never judged against the shared folder; the diff the verifier sees comes from the copy, after the secret scan and within today's size limits; a change someone else makes in the shared folder does not count as this helper's progress (FR-032; 2026-12-24)
- **And** an equivalent non-isolated goal is judged against the shared folder exactly as today

#### Scenario: Restart delivers the recorded isolation notice once

**Traces to**: User Story 3, Acceptance Scenario 2; User Story 6, Acceptance Scenario 1
**Category**: Error Path

- **Given** a durable isolation update and its fixed notice ID for the helper session and round
- **When** a deterministic barrier stops the gateway between writing the update and sending the notice, then the gateway restarts
- **Then** one recovery pass through existing undelivered-message redelivery checks the notice receipt by message ID and delivers the same notice with the same ID exactly once to the parent (FR-038; 2026-12-24)
- **And** expected text comes from the recorded fixture's specification wording; count real parent notices by message ID, not merely mocked send calls
- **And** no new check, hand-over, removal, isolation update or store is created; the notice may arrive after an already delivered hand-back
- **And** the uninterrupted control sends the separate notice just before the hand-back (planned row 52; D3 row 32)

#### Scenario: A notice receipt prevents duplicate delivery on a second restart

**Traces to**: User Story 3, Acceptance Scenario 2; User Story 6, Acceptance Scenario 1
**Category**: Edge Case

- **Given** the parent already received this round's isolation notice and its receipt exists under that notice's fixed message ID
- **When** the gateway restarts a second time and runs its one recovery pass
- **Then** nothing is sent for that ID and the parent still has exactly one such notice (FR-038; 2026-12-24)
- **And** this holds for a recorded-result notice and for an end-mark-without-update pending notice; a hand-back receipt alone does not suppress an unreceived isolation notice
- **And** another helper session or round has its own notice ID; receipt matching is not a global delivered flag (planned row 53; D3 row 33)

#### Scenario: Restart delivers the pending isolation notice once

**Traces to**: User Story 3, Acceptance Scenario 2; User Story 6, Acceptance Scenario 1
**Category**: Error Path

- **Given** an end mark but no later isolation update and no receipt for the round's fixed isolation-notice ID
- **When** the gateway stops between the end mark and update, then restarts
- **Then** the one recovery pass delivers exactly `Its isolated copy stays at folder <path>. No isolation result was recorded for this round.` using that fixed ID and the bound folder (FR-036; FR-038; 2026-12-24)
- **And** the parent receives that pending text exactly once, still once after a second restart with its receipt present; neither branch nor changes are claimed, even if an older round recorded them
- **And** no check, hand-over, removal, invented isolation update or new store fills the gap; after restart the notice may arrive after the hand-back (planned row 54; D3 row 34)

#### Scenario: A gateway stop after the end mark leaves no isolation result

**Traces to**: User Story 3, Acceptance Scenario 2; User Story 6, Acceptance Scenario 1
**Category**: Error Path

- **Given** an isolated helper's accepted round whose end mark has just been durably written
- **When** the gateway stops at a deterministic barrier before the end-of-copy check or its later isolation update, then restarts
- **Then** the copy stays and the hand-back/status prose names its bound folder, but neither a branch nor changes are claimed for that round; `status` and `peek` omit `isolation_branch` and `isolation_changed` (FR-036; 2026-12-24)
- **And** no check, hand-over or removal is run merely to fill the missing update, and the final record remains unchanged
- **And** the uninterrupted control writes the end mark before the check, then records folder, branch, `changed` and applicable comparison/removal results in a separate later isolation update of the same run generation; final records do not change within a round (FR-038)
- **And** the interrupted case also covers a previous round with a successful disposition: its history stays intact, but it does not supply a result for this ended round (planned row 49; D3 row 29)

#### Scenario: A gateway restart keeps the binding and the copy

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an isolated child with a copy when the gateway restarts, either before this round's end mark or after its later isolation update was recorded
- **When** the boot pass runs
- **Then** the copy folder and branch still exist and `status` still reports the same three values
- **And** an eligible native helper is resumed into the same copy, while a third-party worker is left stopped with its copy kept

#### Scenario Outline: Resume after a clean final end is refused

**Traces to**: User Story 6, Acceptance Scenario 5
**Category**: Error Path

- **Given** an isolated child whose run reached a final end with `<outcome>` and no changes, so its copy folder was deleted — the branch lived inside it and left with it — and the binding cleared
- **When** the parent calls `delegate action="resume"` on that session
- **Then** the resume is refused with the exact continuation text C-1, naming `<session-id>` and `<outcome>`
- **And** no copy is re-created, no second copy appears, and the session's recorded facts stay cleared (CA 15:27Z Q1)

**Examples**:

| outcome |
|---|
| done |
| failed |

#### Scenario Outline: A cleanly-finished child refuses every revival

**Traces to**: User Story 6, Acceptance Scenario 5
**Category**: Error Path

- **Given** an isolated child whose run reached a clean final end — copy folder deleted (its branch with it), binding cleared, the server-only copy-removed marker written by the run end step with its record
- **When** `<revival path>` targets that session
- **Then** the revival is refused at the shared point (`pkg/agent/steering.go::reviveStoppedSessionWith`) with `<expected result>`
- **And** no execution starts, no copy is re-created, and no shared-folder fallback happens (CA ruling 15:57Z)

**Examples**:

| revival path | expected result |
|---|---|
| `delegate action="resume"` | the exact C-1 tool text (`pkg/tools/delegate_followup.go::executeResume`) |
| `delegate action="steer"` on the terminal record | the exact C-2 tool text (`::executeSteer` → `::steerReviveStopped`) |
| a person's eligible direct message to the inactive conversation | the exact C-3 chat line, and no execution starts (`pkg/agent/steering.go::reviveInactiveInbound`) |
| `delegate action="respond"` on the terminal record | the exact C-2 text with the prefix `delegate: respond:` (`pkg/tools/delegate_respond.go::deliverNative`, both revive branches) |
| a redirect whose stop is still landing when the helper finishes clean (the waiting redirect) | the parent receives the existing "redirect not delivered" report carrying the refusal (`pkg/agent/steer_redirect.go::awaitStoppedAndRevive` → `::reportUndeliveredRedirect`) |

#### Scenario: Redirect of a cleanly-finished child returns the final-end text

**Traces to**: User Story 6, Acceptance Scenario 5
**Category**: Error Path

- **Given** an isolated child whose run reached a clean final end — copy folder deleted, the copy-removed marker written
- **When** the parent calls `delegate action="redirect"` on that session
- **Then** the result is the C-1 text with the prefix `delegate: redirect:`, not the advice `Use action="resume" to start its next round.` (`pkg/tools/delegate_redirect.go::executeRedirect`)
- **And** nothing is replaced, no execution starts and no copy is re-created; a finished helper without the marker keeps today's text (final parallel map item 3)

#### Scenario: Chat redirect and task-run end input are unchanged

**Traces to**: User Story 5, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a finished helper, and separately a task run that receives a message while it ends
- **When** a person sends `/redirect` to the finished helper, and the task run's end input is handed on
- **Then** `/redirect` refuses as today (`commands.ErrNothingToRedirect`, `pkg/agent/command_controls.go::RedirectSessionTurn`), and the task run starts its next turn as today (`pkg/agent/task_run_end_input.go::handOnRunEndMessages`)
- **And** neither path gains a text or a check (final parallel map item 3)

#### Scenario: Accepted late message keeps the copy and starts the next round

**Traces to**: User Story 6, Acceptance Scenario 6
**Category**: Edge Case

- **Given** an isolated child whose copy is clean, and one message to it accepted while its run is finishing
- **When** the run reaches its final end and the completion step decides on the accepted message (`pkg/agent/steer_completion.go::processFinishingItems`)
- **Then** the next round starts at once in the same copy and the message is answered there
- **And** the copy and branch are not removed, no copy-removed marker is written, and the clean-final refusal does not fire; the run end step decides removal only after that decision, at the end of the round that answers the message (FR-038; final parallel map item 4)

#### Scenario: Non-isolated revival is unchanged

**Traces to**: User Story 5, Acceptance Scenario 1
**Category**: Happy Path

- **Given** a non-isolated child that finished, stopped, or went inactive
- **When** each revival path runs — resume, steer, a person's direct message
- **Then** every path behaves exactly as today: a next round, a steer, a revival — no refusal, no new message
- **And** the clean-final refusal and S-1 never fire for a session that never had a copy

#### Scenario: Resume of a stopped child queues and reuses its copy

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Alternate Path

- **Given** a stopped isolated child with a kept copy before its first final end (no hand-over has run), and the concurrency limit fully used
- **When** the parent resumes it and the session queues behind the limit
- **Then** `status` and `peek` still carry the recorded `isolation_path` while it waits (`isolation_branch` is absent — no hand-over has run) — the binding is durable and does not depend on the lifecycle state
- **And** when a slot frees, the session is admitted into the same copy — never a second one

#### Scenario: A removal that fails partway keeps what remains named

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a clean final end where the folder deletion failed partway (some files remain — with the complete copy there is no second artifact: the branch lived inside the folder)
- **When** the disposition settles
- **Then** the binding survives: `status` and `peek` keep carrying `isolation_path`, and `isolation_changed` is `false` (`isolation_branch` is absent — no hand-over happens on the clean path)
- **And** the hand-back names what remains with the exact partial-removal line, and nothing retries the removal automatically

#### Scenario: A partial survivor without its checkout is refused truthfully

**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Error Path

- **Given** a session whose disposition deleted the copy folder only partly — a survivor record, no intact checkout
- **When** a revival path targets that session: `delegate resume` (or steer, respond, redirect, or a person's direct message)
- **Then** the revival is refused with the truthful S-1 text for that surface, naming the remaining folder
- **And** nothing re-creates the copy and nothing falls back to the shared folder; the recorded facts stay unchanged

#### Scenario: Recorded disposition values survive continuation

**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Edge Case

- **Given** a changed copy that recorded `isolation_changed: true` at its final end and whose hand-over succeeded
- **When** the parent resumes it, it queues behind the concurrency limit, runs, and is stopped again before any new final end
- **Then** every read in every one of those states — queued, running, stopped — still reports `isolation_path`, `isolation_branch` and the recorded `isolation_changed: true` on both output surfaces — the branch was already carried into the project
- **And** in the failed-hand-over variant, `isolation_path` and the recorded `true` survive those same transitions but `isolation_branch` stays absent
- **And** none of those continuation transitions resets a recorded value or branch-field presence; a later round's end mark without its later isolation update is a separate folder-only outcome, not a reset of the earlier record (FR-014; FR-038; 2026-12-24)

#### Scenario: Status reports recorded facts, not a live disk probe

**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Edge Case

- **Given** a stopped isolated child with a kept copy whose folder a person deletes by hand
- **When** the parent reads `status` or `peek`
- **Then** the recorded fields are unchanged — the fields never re-derive per read and do not track later external changes
- **And** the prose does not claim a live existence check it did not perform

#### Scenario Outline: A crash between copy creation and the binding write

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Edge Case

- **Given** a `<helper kind>` isolated child whose copy folder and branch were created, then the gateway died before the binding write landed — no binding is recorded, the artifacts exist, and their names carry the child session id
- **When** the session's next admission happens: `<next admission>`
- **Then** `<expected outcome>`

**Examples**:

| helper kind | next admission | expected outcome |
|---|---|---|
| native (eligible for boot resume) | the boot pass re-admits the session | the admission verifies the recovery candidate and the recorded original base, and adopts the same-session leftover — it reuses the folder and branch (the branch-name rule R6 does not fire — no new branch is created; the branch already lives inside the adopted copy), completes the binding with the **recovered base** (the base the creation step recorded on the session record before creating the copy — the original admission's base, never the leftover copy's current tip), and starts the helper in it; never a second copy (FR-037) |
| third-party | the existing boot rule leaves the worker stopped | the worker stays stopped; the leftover stays kept and attributable by its session id; a later manual re-adoption follows the same same-session rule |
| either | the session is never re-admitted | the leftover remains a debt-list item (CA-9 B) — no startup reaper, no sweep |

#### Scenario: A crash recovery keeps the original base

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Edge Case

- **Given** an admission that created the copy at commit C0 and wrote C0 to the session record **before** creating it, then the gateway died before the binding write, and while the copy sat unbound the repository's cached default moved on to C1 **and** a commit landed in the leftover copy, advancing its branch to C2 (folder and branch names unchanged, still checked out on the branch)
- **When** the session's next admission verifies the recovery candidate and adopts the leftover
- **Then** the recovered base is exactly C0 — read from the session record, not from the checkout — and the recovered binding and the hand-back both name C0, not the moved source default C1 and not the advanced branch tip C2
- **And** a later disposition compares against C0 (FR-036), so the C0→C2 committed work shows as changes and the copy cannot be certified clean from the tip alone; no re-resolution of the source's moved default happens (the end-of-run hand-over, when the copy is changed, is local and takes the branch from the copy, not from any remote)

#### Scenario: A recovery candidate without a recorded base is not adopted

**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Error Path

- **Given** a same-session recovery candidate that passes every name and checkout check, but the session record holds no readable original base (the record was lost or damaged outside the engine — the engine always writes it before creating the copy)
- **When** the session's next admission runs
- **Then** the adoption is refused with deferred outcome D-A4 — the session ends stopped with its exact text, the leftover stays untouched and reported (CA-9 B), and nothing is certified clean from the current tip

#### Scenario: A foreign branch with the recovery name is refused

**Traces to**: User Story 4, Acceptance Scenario 5
**Category**: Error Path

- **Given** a branch named `worktree-<child-session-id>` in the **source** repository — without this session's own unbound copy folder (a foreign or person-created branch; with the complete copy, the branch of a leftover always lives inside its folder)
- **When** the session's next admission runs
- **Then** the recovery-candidate verification fails and the first-creation checks apply: the call is refused with R6, quoting the branch name
- **And** a session with an existing bound copy never reaches a first-creation collision check at all — continuation creates no branch; a foreign branch that appears in the source only later surfaces at the hand-over, which refuses it honestly (no force), and the kept-copy notice names only the folder and the reason

#### Scenario Outline: A retry keeps the starter kind of the run it retries

**Traces to**: User Story 6, Acceptance Scenario 4
**Category**: Alternate Path

- **Given** `<run kind>` with the fixture: `<fixture>`
- **When** the retry's authority and approval attendance are decided
- **Then** the authority outcome is: `<authority outcome>`
- **And** the attendance outcome is: `<attendance outcome>` — the binding B4 rule is "ask only when a person can be reached": an ask goes to the carried root person chat; with no reachable person, an approval-needing command is refused at once, naming the command and rule, reported via the A7 route

**Examples**:

| run kind | fixture (starter · initiator · saved allowance · permission edge · reachable person) | authority outcome | attendance outcome | gap |
|---|---|---|---|---|
| plan member retried after a failure | starter agent (plan engine) · initiator the retried member · saved allowance the **failed run's own, strictly tighter** than the plan's current allowance (for example depth 1 remaining against the plan's 3) · the member's own edge present · the plan's carried root person chat exists (CA-B4-1 carry-forward) | driving the **actual member-retry pickup**, the retry proceeds on the failed run's tighter allowance — assert the counter did not reset **and cannot recover the plan's larger allowance** (the tightness is the discriminating fixture, not a label) | a command needing approval asks in the plan's carried root person chat | #1261 gap 1 |
| plan step reassigned after a person approved the plan | distinct **reassigner A** calls the reassignment (`pkg/tools/task.go::applyReassignment` records A as the run's initiator) · assignee **B** · the A→B edge exists for the reassignment and is **revoked before pickup** · the plan's root person chat exists | when the plan picks the step up, **B's dispatch is refused at the initiator→assignee check** (`pkg/agent/loop_delegation_initiated.go::authorizeInitiatedRunFor`) — **B never starts**; assert the refusal at dispatch, not a later tool-command refusal after a start | no ask is raised (authority refuses first); assert no approval card exists anywhere | #1261 gap 2 |
| automatic self-created task retried after an ordinary failure | a self-created task started automatically with **no self-delegation edge**, under its stored exemption · that run **fails** · the retry drives the **same failed task** through the failed-run-to-retry transition (`pkg/agent/task_run_loop.go::consumeTaskAttempt`; `::retryAuthority` sets `Direct: true`) · **no reachable person** | **the retry of the failed task starts** with the exemption intact — assert the same task id is picked up and starts (not marked unable-to-start as `Direct`, and not a new subtask standing in for the retry) | asserted as its own case: an approval-needing command under that retry is **refused at once** — no queued ask, naming the command and rule, reported via the A7 route (B4 rule (c)) | #1261 gap 3 |
| task a person started, retried | a **person** starts an agent-created task · that run **fails** · the ensuing **automatic retry** runs (not a manual re-run) · the original creating agent's edge **revoked** since the start · the run's own chat exists | the automatic retry records the **person start** (D8 A) and proceeds on the carried person authority — independent of the revoked agent edge; assert it is the automatic retry of the same task | an approval-needing command asks in the run's own chat (approval card + the #1604 needs-you notice); assert the destination | #1261 gap 4 |

### Test Hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit | Refusal order and texts; path resolution; branch/base selection; clean-vs-changed decision; session record write/read | The contract's exact texts and the decision rules, in isolation |
| Integration | Launch → admission → copy creation (git init + base setup) → turn root → completion disposition (check, hand-over, folder delete); external-CLI run folder and lock key; stop/resume/redirect over a copy; disposal ownership (background writer, borrower running **or stopped**, descendant behind a stopped borrower, pending steering, replaced execution); deferred admission outcomes immediate and queued; creation-time Stop and admission-failure rollback (narrow rule); protected-source identity (incl. symlink alias, independent nested project); engine git callback and no-copy-config policy, rigged-copy negatives, pre-hand-over integrity; the child cannot touch the source's `.git`; goal evidence; restart binding; crash between creation and binding; resume after a clean final end | The seams: launcher, resolver, completion, external dispatch, verifier/judge evidence |
| Contract | `DelegateRunAction`, `DelegateStatusResponse`, `DelegatePeekResponse` against the schemas; regeneration diff; tool-schema and description parity | Hard Constraint #8 |
| E2E | Delegation with isolation on a real repository, native and one third-party CLI | The user-visible behaviour, including the merge-back in a project repository under the narrowed guard (FR-020) and the evidence-repository refusal |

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
| H7 | US-3 AS3 (merge-back) | After H3, ask the parent agent to merge the kept branch with ordinary git commands in the project repository under `work/`; then re-drive one evidence-repository mutation attempt | The parent agent's merge succeeds under the normal tool policy (no merge step, no approval card); a conflict, if driven, is handled with git as usual (`git merge --abort`) and merges nothing; the evidence-repository attempt is still refused | Agent merge + guard scope | Re-drive the agent merge; the validator independently re-drives the merge and the evidence-repository refusal | Yes |
| H8 | US-5 AS1 | Delegate without isolation; run the pre-change regression set | Behaviour identical to today; no `children/` folder | Default path | Re-drive a plain delegation | Yes — permanent regression row |
| H9 | US-8 AS1 | In a real Docker install of the release image, ask an agent to delegate with isolation | The image's git works; the copy is created; no missing-git refusal | Release image (FR-019) | Validator re-drives on its own Docker install | Partially — needs the built image |
| H10 | US-7 AS1 | In two isolated sibling sessions, run an `environment_setup` install of the same tool | Two separate install folders, one per copy, beside it in the data folder; neither sees the other's (26 Dec 2026: was ~~one per copy~~ only) | `environment_setup` under a copy | Re-drive one sibling's install and inspect both folders | Yes |
| H11 | US-1 AS2, then US-3 AS1 (FR-010, FR-011) | With the kernel sandbox on (Process Sandbox set to Enforce), delegate a helper with isolation that creates a new file at the top level of its copy and commits it there; let it finish | The file and the commit are made without a sandbox refusal; the commit is on the branch `worktree-<child-session-id>` in the copy; after the run end that branch, with the commit, is in the project repository; the project's `main` branch and working folder are unchanged; the hand-back names the folder and the branch | Sandbox rules under a copy + run end hand-over | Re-drive on its own instance with the sandbox on; check the commit with `git log worktree-<child-session-id>` in the project and that `main` did not move | Yes |

25 Dec 2026: row H11 added (a new file at the top of the copy, committed with the kernel sandbox on, arrives in the project on its branch, not on `main`). Rows H7 and H9, and the setup step that creates a new project under `work/` (first commit included), are also run with the kernel sandbox on (Process Sandbox set to Enforce); a run with the sandbox off is recorded as such and does not stand in for these rows.

### Test Implementation Order

| Order | Test Name | Level | Traces to BDD Scenario | Description |
|---|---|---|---|---|
| 1 | delegate_run_isolation_refusals | Unit | All pre-launch refusal scenarios (R1–R7, R9, R10, R11) | Exact texts, fixed order, no session record, no folder; R11 with real projects — a SHA-256 project, a `git clone --filter=blob:none` partial clone, a project with its own `objects/info/alternates` (`git clone --shared`) and a project whose objects folder is a link refused, a normal project passing (2026-12-26); creation failure is not in this pack (it is D-A2, row 15) |
| 2 | delegate_run_isolation_contract | Contract | isolation on a non-run action is schema-rejected | Schema validation incl. `additionalProperties: false` |
| 3 | isolation_branch_and_base | Unit | Base is the cached remote default… | Branch name derivation; base selection both ways; hand-back names the base |
| 4 | isolation_clean_vs_changed | Unit | Clean helper's copy…; Changed helper's copy…; Every branch, tag, stash and HEAD is checked against the saved base | The decision table incl. gitignored-only and check-failure cases; any branch/tag/stash/HEAD commit other than the saved base is CHANGED, with no copy-config read and keep-on-error (2026-12-24) |
| 5 | isolation_turn_root | Integration | Isolated helper works in its own copy… | Resolver override roots the child turn in the copy; default turns untouched |
| 6 | isolation_lifecycle | Integration | Redirect and resume…; stop_all…; queued…; retry… | One copy per session across controls; queue creates nothing |
| 7 | external_isolation_lock | Integration | Third-party helper starts in the copy…; Two isolated helpers… | Copy as work folder; lock key per copy |
| 8 | gitguard_merge_policy | Integration | Parent merges its helper branch in a project repository under work/; The evidence-repository guard follows every route to its target | Parent-agent merge in a project repository under `work/` allowed (normal tool policy; conflict → `git merge --abort`); evidence-repository mutations refused with read verbs allowed; bypass routes, fail-closed and the independent-repo positive per dataset D9 |
| 9 | environment_setup_isolated_repro | Integration | Isolated sibling installs are separate… | The #1050 reproduction test (D7 A: close with it if green) |
| 10 | isolation_e2e_native_and_3p | E2E | H1/H3 rows | Real repository, real delegation |
| 11 | TestIsolationDisposalOwnership | Integration | Final end with a live background writer…; A running inheriting helper…; A stopped borrower's background writer…; A live descendant behind a stopped borrower…; Steering before the completion decision…; A replaced execution cannot dispose… | The run end step owns removal **and the hand-over**; release decided by real users of the copy (incl. a stopped borrower's surviving writer and a descendant behind a stopped node); deferral visible; **no automatic re-check** — the deferred copy stays kept; no stale disposal |
| 12 | TestIsolationStopKeepsCopy | Integration | Stop never removes a child's copy; stop_all keeps every…; A Stop after the binding keeps the copy | Stop keeps and names every bound copy, changed or clean |
| 13 | TestIsolationProtectedSourceRefused | Integration | Omnipus's own record area refused as source; A symlink alias onto the record repository is refused; An independent project cloned under work/ is a valid source | R9 compares the resolved `.git` directory by file identity directly with `<workspace>/work/.git`, symlinks followed; record repo and its symlink alias refused; independent project under `work/` admitted (2026-12-23: replaces the old top-level-plus-common-dir test) |
| 14 | TestEngineGit_NoRepositoryCallbacks | Integration | Engine git operations run without repository-supplied callbacks | Real git: engine operations — `git init`, the base setup, check, hand-over, removal — succeed with callbacks disabled and with no read of the copy's git config; failures honest |
| 15 | TestIsolationDeferredAdmission | Integration | Queued isolated child fails visibly at admission; Repository changed while queued…; Copy creation failure settles the session at admission | Deferred outcomes D-A1…D-A5 on the existing session, immediate **and** queued; all 18 D-A1 reasons with their exact endings — twelve fix-first, six delegate-again, including the additions of 2026-12-24 (among them git data outside the workspace, an unsupported git storage option, a folder already at the copy path that cannot be taken over, and a failed check against Omnipus's own record-keeping area); the D-A1 "could not be checked" reason only for an undecided folder presence or ownership, while an unsafe or undecided unsafe-copy check is always D-A5; slot release; truthful notices; no retroactive "no session" |
| 16 | TestDelegateIsolationToolParity | Contract + Integration | Status and peek report a kept copy; isolation on a non-run action is schema-rejected; Resume of a stopped child queues and reuses its copy; A removal that fails partway keeps what remains named; A partial survivor without its checkout is refused truthfully; Recorded disposition values survive continuation; Status reports recorded facts, not a live disk probe | Real `delegate` execution on **both output surfaces**: schema, description text, recorded-facts presence, the retention transitions changed-kept → queued → running → stopped (`true` retained; `isolation_branch` retained after a successful hand-over and absent after a failed hand-over) and survivor → revival refused (S-1), queued continuation, partial survivors, full removal, manual deletion, and the folder-only outcome after a new end mark without that round's later isolation update (row 49); input shapes (null/scalar/empty/wrong-type/unknown field/multi-trigger); non-isolated output unchanged |
| 17 | TestGoalEvidenceReadsIsolatedCopy | Integration | Goal evidence reads the isolated copy | Criteria, machine check and verifier resolve the copy at the saved base; conflicting shared-folder artifact cannot pass. Added 2026-12-24: missing, removed or unsafe copy gives "could not be checked" (`unable_to_verify`) with no shared-folder fallback; verifier diff built from the copy with new files, secret scan before the model (planted fake key never reaches it) and today's size limits; one row each for the verifier's and the goal reminder's "anything changed" check — the in-memory SHA-256 marker of the full diff against the saved base moves with the helper's change, and someone else's change in the shared folder does not count as progress; verifier reads: a file in the copy readable, a sibling copy refused, a write refused; extra rows: a helper finishing with no changes is judged before its copy is removed, a helper of the helper is judged in the inherited copy, a goal without a copy is judged exactly as today |
| 18 | TestExternalCommitInCopy | Integration (live CLIs) | A third-party helper commits inside its copy | Per-program commit proof inside the copy's own `.git`; Codex's live outcome proven here, never assumed; for Codex, whose one writable folder is the copy, its own `.git` is opened explicitly, because Codex otherwise keeps it read-only; the source project's `.git` stays closed |
| 19 | TestRetry1261_MemberRetryKeepsDelegationBudget | Unit | A retry keeps the starter kind… (gap 1) | Actual member-retry pickup under a saved allowance **strictly tighter than the plan's**: the tighter values govern and cannot be recovered (D7 row 1 oracles); the carried root chat receives the ask; failing-first |
| 20 | TestRetry1261_ReassignmentAuthorityAndAttendance; TestRetry1261_SelfTaskRetryKeepsExemption; TestRetry1261_PersonStartedRetryIsPersonStart | Unit | A retry keeps the starter kind… (gaps 2–4) | Gap 2: A assigns to B, the A→B edge revoked before pickup — **B's dispatch refused, B never starts**; gap 3: the **same failed self-created task** picked up by its retry with the exemption intact (not a new subtask), plus the no-reachable-person refusal as its own case; gap 4: the **automatic** retry of a person-started task despite the creator's revoked edge (not a manual re-run); independent authority and attendance oracles per D7 rows 2–4; failing-first before RED |
| 21 | TestIsolationRestartBinding | Integration | A gateway restart keeps the binding and the copy | Binding and copy survive; native resume reuses, external stays stopped |
| 22 | TestTurnRoot_NoIsolation_PreservesExistingResolution | Integration | Turns without isolation keep today's resolution | Every resolver-served turn type keeps today's answer; no root leak between turns |
| 23 | TestIsolationStopDuringCreation | Integration | Stop during copy creation settles the attempt | CA 15:27Z Q3 named test: a Stop mid-creation settles this admission's own commit-free copy by the narrow rule; truthful notice; a Stop after the binding keeps (row 12) |
| 24 | TestIsolationAdmissionFailureRollback | Integration | Admission failing after creation removes only its own commit-free copy | CA 15:27Z Q3 named test: D-A3 rollback removes only this admission's commit-free copy; failed cleanup stays, reported; no commits ever lost |
| 25 | TestIsolationCrashBeforeBinding | Integration | A crash between copy creation and the binding write; A crash recovery keeps the original base; A recovery candidate without a recorded base is not adopted; A foreign branch with the recovery name is refused | Deterministic interruption (injected, not a timing window): crash after the base setup (git init and base setup complete), before the binding write; recovery does not fail on R6; the source default moves C0 → C1 **and the leftover child branch advances C0 → C2 while unbound** — the recovered base is still **exactly C0** (read from the session record written before the copy existed; asserted in the binding, hand-back and disposition), and the C0→C2 committed change shows, so the copy cannot be disposed as clean; the missing-record case refuses adoption (D-A4, leftover kept and reported); the foreign-branch negative (a branch of that name in the source without this session's folder) refuses with R6; external stays stopped; no sweep |
| 26 | TestIsolationResumeAfterCleanRemoval | Integration | Resume after a clean final end is refused | CA 15:27Z Q1 named test: resume of a clean done/failed session returns the exact C-1 text; no re-creation; kept-copy resumes still work |
| 27 | TestIsolationCleanFinalRefusesSteer | Integration | A cleanly-finished child refuses every revival (steer) | CA ruling 15:57Z named test: steer of a clean-final session (`executeSteer` → `steerReviveStopped` → `ReviveStoppedSession` → `reviveStoppedSessionWith`) returns the exact C-2 text; no execution starts |
| 28 | TestIsolationCleanFinalRefusesInboundRevival | Integration | A cleanly-finished child refuses every revival (person message) | CA ruling 15:57Z named test: a person's direct message to the inactive clean-final conversation (`reviveInactiveInbound` → `reviveStoppedSessionWith`) produces the exact C-3 chat line; no execution starts |
| 29 | TestRevivalRegressionNonIsolatedUnchanged | Integration | Non-isolated revival is unchanged; Chat redirect and task-run end input are unchanged | All revival paths on non-isolated sessions behave exactly as today — no refusal, no new message; kept-copy and intact-copy revivals still work; one "unchanged" row for `/redirect` in the chat (refuses a finished helper as today) and one for task-run end input (next turn starts as today) (final parallel map item 3) |
| 30 | TestIsolationTurnRootOverrideRanking | Unit | FR-010 (override ranking) | With the copy override set, `resolveTurnWorkDirAndWorkspaceOrRefuse` roots the turn in the copy: an agent-home branch (`WithSystemAgentAgentHomeOverride` System-Agent request, or the `IDOmnipus` unconditional rooting) still wins over it; without an agent-home branch the copy beats workspace resolution; with the plan-resume override also set (a state session kinds cannot produce), the resume tree wins, matching today's code order (CA spec check 16:31Z) |
| 31 | gitguard_evidence_repo_routes | Integration | The evidence-repository guard follows every route to its target | Every route refused when it reaches `<workspace>/work/.git` after resolution: `.git` file (gitdir pointer / worktree), `GIT_DIR`, `--git-dir`, `-C` into `work/`, symlinked folder; fail-closed: undeterminable target treated as the evidence repository; positive: an independent project repository under `work/` follows the normal tool policy (dataset D9; founder Q4, CA text 21 Dec 16:20Z) |
| 32 | TestIsolationCleanFinalRefusesRespond | Integration | A cleanly-finished child refuses every revival (respond) | Final parallel map item 3: `delegate respond` to a clean-final session, through both revive branches of `deliverNative`, returns the exact C-2 text with the prefix `delegate: respond:`; no execution starts |
| 33 | TestIsolationCleanFinalRefusesWaitingRedirect | Integration | A cleanly-finished child refuses every revival (waiting redirect) | Final parallel map item 3: a redirect whose stop is landing while the helper finishes clean; the parent receives the existing "redirect not delivered" report carrying the refusal and ending after the reason, without "Re-issue delegate redirect, or use delegate resume."; a report with any other cause keeps that advice (control); no execution starts, no copy re-created |
| 34 | TestIsolationCleanFinalRedirectText | Integration | Redirect of a cleanly-finished child returns the final-end text | Final parallel map item 3: `delegate redirect` on a clean-final session returns the C-1 text with the prefix `delegate: redirect:`, not "Use action=\"resume\""; a finished helper without the marker keeps today's text |
| 35 | TestIsolationAcceptedLateMessageKeepsCopy | Integration | Accepted late message keeps the copy and starts the next round | Final parallel map item 4: finish clean with one accepted late message; the message is answered in the same copy; no removal and no copy-removed marker before that decision (deterministic barrier, not a timing window) |
| 36 | TestIsolationChildCannotTouchSourceGit | Integration | The child cannot change the source's .git | A child git write targeting the source repository's `.git` is refused by the sandbox (no grant widens the copy); the source's `.git` is unchanged (2026-12-23) |
| 37 | TestEngineOpsRiggedCopyRunsNothing | Integration | A rigged copy runs nothing during Omnipus's check, hand-over and removal | Real git, negative proof: a rewritten copy config, planted hooks, filters, a nested repository — none runs with engine authority, no engine call reads the copy's config; the nested repository counts as changed, so the copy stays (FR-029, FR-012) |
| 38 | TestPrefetchIntegrityRefusesAlternatesAndLinks | Integration | A changed alternates file or links in the copy are refused before the hand-over | `objects/info/alternates` other than the one line Omnipus wrote (another line, an extra line, missing, a link), or a link inside `objects/` → no hand-over, copy kept, honest notice naming folder and reason only (FR-029; 2026-12-26) |
| 39 | TestTakeoverFetchGatedOnRelease | Integration | The hand-over waits until every process is gone; A live descendant behind a stopped borrower keeps the copy | Any same-copy helper of the helper or its surviving process, including after a Stop, blocks both removal and hand-over; assert the folder is kept and named. Use a changed copy to prove hand-over is blocked and a clean copy to prove removal is blocked, then the all-processes-gone positive control; if still in use before the check, assert no check and no branch/changes value rather than `false` (row 51); no kills or automatic retries (D3 row 30; FR-025/FR-012; 2026-12-24) |
| 40 | TestNoticesNameBranchOnlyAfterFetch | Integration | Notices name the branch only after the hand-over; Status and peek report a kept copy | Successful hand-over → hand-back and `status` clause name folder and branch; failed hand-over → folder and reason only; the same rule asserted for the stop notice and the `delegate` tool description. Both `status` and `peek` omit `isolation_branch` before a successful hand-over and after a failed or deferred hand-over, and expose it after success (2026-12-23) |
| 41 | TestCodexOneWritableFolder | Integration (live CLIs) | Codex works in one writable folder | Codex's single writable folder is the copy; its own `.git` is opened explicitly, because Codex otherwise keeps it read-only; the source project's `.git` stays closed; its commit lands in the copy's own `.git`; the source's `.git` is unchanged (2026-12-23) |
| 42 | TestCheckUsesBaseIgnoreRules | Unit | Ignore rules the helper added don't count | A helper-added `.gitignore`/`.git/info/exclude` rule does not hide a change (only base rules apply); an undecided base rule set fails the check and keeps the copy (2026-12-23) |
| 43 | TestCopyCreatedWithEmptyTemplate | Integration | The copy is created from an empty template | No hook from the person's template folder lands in the copy's `.git`; Git LFS-tracked files stay pointer files (filters off; known limit) (2026-12-23) |
| 44 | TestIsolationUnsafeCopyRefusedAtAdmissionAndEveryTurn | Integration | An unsafe copy is refused at admission and before every turn | Each dataset D10 failure at new/continuing/recovery admission and each later requested/inherited turn, including third-party initial/resumed dispatch, refuses before helper work; an earlier successful check does not bypass the next one. Both exact refusal texts name the folder; the copy stays untouched, no config is read, and no removal, hand-over, repair or fallback follows. Safe-copy and no-isolation controls remain usable (2026-12-24) |
| 45 | TestIsolationCheckAllCommitRefs | Integration | Every branch, tag, stash and HEAD is checked against the saved base | Real git: another-branch commit followed by a switch back; lightweight and annotated tags (including an older-than-base commit); stash entries; detached HEAD with a different commit but the same tree. Each counts as CHANGED without reading the copy's config. An injected error enumerating or reading each kind keeps the copy and fails visibly; an all-at-base control can be clean (D3 rows 17–21; 2026-12-24) |
| 46 | TestIsolationHandbackFolderOnlyWork | Integration | The hand-back warns only about work outside the taken-over branch | Eight explicit cases: commit only on another branch; uncommitted file only; both plus a normal commit; all work contained in the named branch (control); work only in a stash; work only in a tag; work only in detached HEAD; older tag already in the handed-over branch's history (control). After a successful hand-over and completed all-work-on-branch comparison, assert the exact sentence once for uncommitted files or any branch/tag/stash/HEAD commit not contained in the handed-over branch, and absent for both controls, before the unchanged merge sentence. Assert no automatic commit, only the named branch's existing tip handed over, and folder-only work intact (D3 rows 17–20, 22–24, 26–27; 2026-12-24) |
| 47 | TestIsolationCopyExcludesSourceTags | Integration | An unchanged copy is removed even when the project has an older tag | Real git: source has a lightweight or annotated tag on a commit older than the saved base. Creation brings full base history but none of the source tags. An untouched helper reaches final end, passes the release gate and has its copy removed with the exact clean line; source gains no helper branch. This catches accidental tag following during the base setup (D3 row 25; FR-008/FR-012; 2026-12-24) |
| 48 | TestIsolationAllWorkOnBranchNotChecked | Integration | A failed all-work-on-branch check records not checked | Inject the containment-check error only after a decided changed check and successful hand-over; assert recorded `not checked` distinct from `yes`/`no`, copy kept, exact uncertainty sentence once in the normal warning's position and normal warning absent. Branch and `isolation_changed: true` remain separate successful facts. Completed yes/no controls retain their existing messages (D3 row 28; FR-013; 2026-12-24) |
| 49 | TestIsolationEndMarkBeforeDisposition | Integration | A gateway stop after the end mark leaves no isolation result | Deterministic barrier after durable end mark and before the check, then gateway restart: copy kept and named, both output surfaces omit branch/changed for that round, no invented result or automatic removal/hand-over. Include a prior successful disposition to catch stale result substitution. Uninterrupted control asserts end mark before check, separate later isolation update with the same generation, and byte-identical final record within the round; keep the accepted-late-message control (D3 rows 11/29; FR-014/FR-031/FR-036/FR-038; 2026-12-24) |
| 50 | TestIsolationStatusComparisonTextParity | Unit + Integration | Status and hand-back share the comparison-outcome text | For recorded `no` and `not checked`, assert the exact specification sentence once in both hand-back and real `delegate status` text; the `yes` control contains neither. Prove both paths use the same text function; expected literals come from the spec, never from that function. No comparison rerun on status, no new wire field, FR-002's three fields unchanged (FR-013/FR-031; 2026-12-24) |
| 51 | TestIsolationStillInUseSkipsCheck | Integration | A still-running process leaves the changed copy unchecked; Final end with a live background writer keeps the copy | Changed copy plus a process still running at the initial release gate: exact still-in-use text in hand-back and status; only folder field present on status/peek, no branch or changed, no check/hand-over/removal, folder and work intact. Prior recorded `true`/`false` values are not substituted. Use deterministic post-check controls: completed clean check followed by removal failure or a process starting later keeps `false` and the existing deferred/failed-removal text; no kill or automatic retry (D3 row 31; FR-012/FR-014/FR-025/FR-027/FR-031; 2026-12-24) |
| 52 | TestIsolationNoticeRestartDelivery | Integration | Restart delivers the recorded isolation notice once | Stop deterministically after the isolation update and before notice delivery. Restart once: existing undelivered-message redelivery and notice-ID receipt check deliver the same notice with the same fixed per-session/per-round ID exactly once to the real parent message stream. Assert specification text independently, no new check/hand-over/removal/update/store, and allow notice after an already delivered hand-back; normal control sends notice just before hand-back (D3 row 32; FR-036/FR-038; 2026-12-24) |
| 53 | TestIsolationNoticeReceiptSuppressesSecondRestart | Integration | A notice receipt prevents duplicate delivery on a second restart | After row 52's recovery and receipt, restart again: zero further sends for that notice ID, parent count still exactly one. Cover recorded-result and pending notices, receipt-present control, and hand-back-only receipt negative; distinguish helper sessions/rounds by their fixed notice IDs, not a global flag (D3 row 33; FR-036/FR-038; 2026-12-24) |
| 54 | TestIsolationPendingNoticeRestartDelivery | Integration | Restart delivers the pending isolation notice once | Stop after the end mark and before the update. Restart: fixed per-round ID carries exactly the pending-result sentence from the text table, using the bound folder, once to the real parent stream; a second restart with its receipt keeps count one. No branch/changes or old-round substitution, no new check/hand-over/removal/update/store; notice may follow hand-back (D3 row 34; FR-036/FR-038; 2026-12-24) |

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
| 13 | Symlink inside `work/` resolving onto the record repository (its top level or its git common dir) | Alias | Refusal R9, no session, no access granted — decided by resolved real paths, symlinks followed | BDD Scenario: A symlink alias onto the record repository is refused | CA 15:27Z Q2 named case (test row 13) |
| 14 | Caller is an isolated child | State | Refusal R5; same call without the field admitted | BDD Scenario: Re-isolation from an isolated child refused | |
| 15 | `work` itself (the engine's own record-keeping repository, named directly) | Identity match | Refusal R9, no session, no access granted | BDD Scenario: Omnipus's own record area refused as source | CRIT-002; resolved top level and common dir both match |
| 16 | A plain folder inside the record-keeping repository (no `.git` of its own) | Wrong type | Refusal R2 ("not a git repository") — the named folder itself must be the repository; no upward search | BDD Scenario: Not-a-repository refused | Identity-based R9 cannot fire without a repository to resolve |
| 17 | `isolation: null` | Wrong type | Schema-level rejection | BDD Scenario: isolation on a non-run action… | Field is absent-or-object |
| 18 | `isolation: "work/my-project"` (scalar) | Wrong type | Schema-level rejection | BDD Scenario: isolation on a non-run action… | |
| 19 | `isolation: { repo: 5 }` (wrong type) | Wrong type | Schema-level rejection | BDD Scenario: isolation on a non-run action… | |
| 20 | `isolation: { repo: "work/my-project", mode: "worktree" }` (unknown nested field) | Additional property | Schema-level rejection (`additionalProperties: false`) | BDD Scenario: isolation on a non-run action… | No mode enum exists (CA-3) |
| 21 | Absolute path on a machine without git (two triggers) | Multiple triggers | R1 fires first — the fixed order decides | BDD Scenario: Absolute repo path refused | One deterministic outcome |
| 22 | An independent project repository cloned under `work/` (own `.git`, own top level and common dir) | Valid source (identity differs) | Admitted — the principal use case (US-1 AS1) | BDD Scenario: An independent project cloned under work/ is a valid source | CA 15:27Z Q2 positive fixture beside the negative rows |
| 23 | An independent repository nested inside the record repository's working tree (own metadata, not the record repo's) | Valid source (identity differs) | Admitted — identity decides, not tree containment | BDD Scenario: An independent project cloned under work/ is a valid source | CA 15:27Z Q2: a name or prefix match alone never refuses |
| 24 | `work/bare.git` (a bare repository, no checked-out files) | Wrong type | Refusal R2, no session | BDD Scenario: Not-a-repository refused | Accepted inaccuracy: the text says "is not a git repository"; the user docs say a project folder with checked-out files |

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
| 1 | Nothing changed; every branch, tag, stash and HEAD, where present, points to the saved base and every check succeeds without the copy's config | Min | Copy folder deleted with no git call (the branch lived inside it); clean hand-back line | BDD Scenario: Clean helper's copy…; Every branch, tag, stash and HEAD… | Compared against the base saved at admission (FR-036), never a re-resolved ref (2026-12-24) |
| 2 | Tracked file modified | One change | Kept; hand-back names folder/branch/base | BDD Scenario: Changed helper's copy… | |
| 3 | Untracked file added only | One change | Kept | BDD Scenario: Changed helper's copy… | Untracked counts as changed |
| 4 | New commit only, tree clean | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 5 | Only gitignored files differ | Near-clean | Removed (clean) | BDD Scenario: Clean helper's copy… | Gitignored does not keep a copy — base rules only; a rule the helper added never hides a change (rows 15–16; 2026-12-23) |
| 6 | Copy folder vanished before the check | Missing file | Check reported as failed in the hand-back; nothing re-created | BDD Scenario: Changed helper's copy… (never guesses "clean") | Behavioral Contract, error flows |
| 7 | Change staged only (index staged, working tree matches it) | One change | Kept | Dataset D3, compared against the saved base | Staged work is changed work |
| 8 | Tracked file deleted | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 9 | Tracked file renamed | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 10 | Clean copy, but the folder deletion fails partway (some files remain — with the complete copy there is no second artifact; 2026-12-23) | Partial failure | Binding survives: `isolation_path` and `isolation_changed: false` stay present (**retained across any later continuation**); `isolation_branch` is absent — no hand-over ran on the clean path; exact partial-removal line names what remains; **no automatic retry**; the survivor record is not an intact checkout — revival refuses with S-1 | BDD Scenario: A removal that fails partway keeps what remains named; A partial survivor without its checkout is refused truthfully | Presence and retention per the recorded binding (MAJ-003), not the disk state |
| 11 | Gateway restart between the check and the removal, before the later isolation update | Interrupted boundary | Binding and whatever exists survive; no unrecorded check result is claimed, no final record rewritten and no removal automatically resumed | BDD Scenario: A gateway stop after the end mark leaves no isolation result | A later accepted round may decide its own disposition; restart is not a disposal retry (2026-12-24) |
| 12 | Source ref moved after admission (`origin/HEAD` advanced) | Stale comparison | Disposition still compares against the saved admission base | BDD Scenario: Changed helper's copy… | FR-036 |
| 13 | Borrower received a plain Stop, its background process still writing in the copy; owning run at final end before the check | Stopped borrower | Copy kept and reported; release decided by real users of the copy; the writer is not killed | BDD Scenario: A stopped borrower's background writer keeps the copy | Stop behaviour unchanged (`stop_session.go::stopSessionAccepted`) |
| 14 | Borrower stopped, a live grandchild helper still running in the copy; owning run at final end before the check | Descendant behind a stopped node | Copy kept and reported; the release check does not rely on the completion frontier | BDD Scenario: A live descendant behind a stopped borrower keeps the copy | `steer_completion.go::hasRunningOrQueuedDescendant` excludes stopped descendants |
| 15 | A file ignored only by a rule the helper added (an edited or new `.gitignore`, or an entry in the copy's `.git/info/exclude`) | Helper-added rule | Kept — the file counts as a change; only ignore rules present at the base keep a file from counting | BDD Scenario: Ignore rules the helper added don't count | FR-012 (2026-12-23) |
| 16 | The base ignore rules cannot be decided (check error) | Check failure | The check fails and the copy is kept — never removed on an undecided ignore-rule comparison | BDD Scenario: Ignore rules the helper added don't count | Fail-safe keep (2026-12-23) |
| 17 | A commit only on another branch; the helper switched back to the original branch at the base, files clean | Hidden other-branch work | CHANGED; copy and other-branch commit kept; after a successful hand-over the exact folder-only-work sentence appears once | BDD: Every branch, tag, stash and HEAD…; The hand-back warns only about work outside the taken-over branch | The taken-over branch stays at the base; no automatic commit (2026-12-24) |
| 18 | A tag points to a commit other than the saved base (lightweight and annotated variants, including an older ancestor); HEAD and files at the base | Tag-only change | CHANGED; copy kept | BDD: Every branch, tag, stash and HEAD… | Commit identity, not only new commits or the checked-out tip; no copy-config read (2026-12-24) |
| 19 | A stash entry points to a commit other than the base, with files and HEAD back at the base | Stashed work | CHANGED; copy kept | BDD: Every branch, tag, stash and HEAD… | Include older stash entries; no copy-config read (2026-12-24) |
| 20 | Detached HEAD points to a different commit with the same tree as the base | HEAD-only change | CHANGED; copy kept | BDD: Every branch, tag, stash and HEAD… | File equality cannot make this clean; no copy-config read (2026-12-24) |
| 21 | Enumerating or reading any branch, tag, stash or HEAD errors | Check failure | Check failed visibly; whatever exists is kept; never guess clean or read the copy's config | BDD: Every branch, tag, stash and HEAD… | Exercise each kind of read failure separately (2026-12-24) |
| 22 | Uncommitted file only (tracked edit and untracked-file variants), no new commit; hand-over succeeds | Folder-only files | Kept; exact folder-only-work sentence present once before the merge sentence | BDD: The hand-back warns only about work outside the taken-over branch | Taken-over branch still at the saved base; no automatic commit (2026-12-24) |
| 23 | An uncommitted file and a commit only on another branch, plus a normal commit on `worktree-<child-session-id>`; hand-over succeeds | Mixed folder and branch work | Kept; exact folder-only-work sentence present once; only the named branch's existing tip is handed over | BDD: The hand-back warns only about work outside the taken-over branch | No automatic commit or hand-over of the other branch; folder-only work intact (2026-12-24) |
| 24 | Everything committed on `worktree-<child-session-id>`, no uncommitted file or commit held outside the handed-over branch's history; hand-over succeeds | All-on-branch control | Kept; folder-only-work sentence absent; existing merge sentence remains the ending | BDD: The hand-back warns only about work outside the taken-over branch | Named branch contains all work; no automatic commit (2026-12-24) |
| 25 | Source project has a tag on an older ancestor of the saved base; helper changes nothing | Tagged-source clean regression | The copy is created without the source project's tags, keeps the full base history, then is removed at final end after the release gate passes; clean hand-back, no helper branch in the source | BDD: An unchanged copy is removed even when the project has an older tag | FR-008 excludes source tags; FR-012 does not misclassify the untouched copy (2026-12-24) |
| 26 | Work only in a stash: a stash holds a commit not contained in the handed-over branch; no uncommitted file or work only on another branch; hand-over succeeds | Stash-only hand-back | Kept; exact folder-only-work sentence present once before the merge sentence | BDD: The hand-back warns only about work outside the taken-over branch | Commit containment, not only other branches; no automatic commit or stash hand-over (2026-12-24) |
| 27 | A tag created in the copy points to an older ancestor already contained in the handed-over branch; no uncommitted files or outside-history commits; hand-over succeeds | In-history tag control | CHANGED under FR-012 and kept, but the folder-only-work sentence is absent because the tagged commit is contained in the handed-over branch | BDD: The hand-back warns only about work outside the taken-over branch | Unlike row 25, the helper created this tag after admission; base inequality and branch containment are separate decisions (2026-12-24) |
| 28 | Changed check decided and hand-over succeeded, then checking whether all work is contained in the handed-over branch fails | Undecided containment | Copy kept; later isolation update records all-work-on-branch as `not checked`, not `yes` or `no`; hand-back uses exactly `It could not be checked whether all its work is on the branch, so please look in that folder too.` instead of the work-outside-branch sentence, in the same position | BDD: A failed all-work-on-branch check records not checked | A failed late comparison is distinct from an undecided `isolation_changed`; no automatic commit (2026-12-24) |
| 29 | Gateway stops immediately after the accepted round's end mark, before its check or later isolation update; first-end and previous-disposition variants | Run-end crash boundary | Copy kept and folder named from admission; no branch or changes claim for this round; `isolation_branch` and `isolation_changed` absent; final record unchanged, no invented update or automatically resumed disposal | BDD: A gateway stop after the end mark leaves no isolation result | Uninterrupted control proves end mark → check → separate later isolation update of the same generation; old records remain historical, not this round's result (2026-12-24) |
| 30 | Owning helper reaches final end while one of its own helpers or that helper's surviving process still runs in the same copy, also after a Stop | Same-copy descendant still active | No check, removal or hand-over; copy kept intact and folder named with the exact still-in-use sentence in hand-back/status; branch and changes fields absent, no older values substituted; no process killed and neither operation retried automatically | BDD: The hand-over waits until every process is gone; A live descendant behind a stopped borrower keeps the copy | Exercise a changed copy for the hand-over gate and a clean copy for removal; FR-025 counts all real users, not only running session states (2026-12-24) |
| 31 | Copy contains changes and a process is still running in it when the initial release gate runs at the owning helper's final end | Changed but unchecked while in use | Hand-back and status use exactly `<helper> finished, but something is still running in its own copy of <repo>. The copy was not checked and nothing was handed over, so its work may be only there: folder <path>.`; folder intact; `isolation_path` present, `isolation_branch` and `isolation_changed` absent; no check, hand-over or removal | BDD: A still-running process leaves the changed copy unchecked | Include prior recorded `true`/`false` values to catch substitution; post-check clean controls retain `false` and the existing deferred/failed-removal line (planned row 51; 2026-12-24) |
| 32 | Isolation update persisted, then gateway stops before the separate parent notice; no notice receipt | Update-to-notice interruption | One restart recovery pass sends the same notice with the same fixed per-session/per-round message ID; parent receives exactly one notice | BDD: Restart delivers the recorded isolation notice once | Existing undelivered-message redelivery and receipt check only; no new check/hand-over/removal/update/store; may arrive after hand-back (planned row 52; 2026-12-24) |
| 33 | Row 32's notice already delivered and its receipt present, then a second gateway restart | Receipt-present duplicate guard | Nothing sent for that notice ID; parent still has exactly one such notice | BDD: A notice receipt prevents duplicate delivery on a second restart | Also cover pending notices and hand-back-only receipt negative; IDs scoped to helper session and round (planned row 53; 2026-12-24) |
| 34 | Gateway stops after the end mark and before the isolation update; no notice receipt | End-mark-to-update interruption | Deliver exactly `Its isolated copy stays at folder <path>. No isolation result was recorded for this round.` with the round's fixed notice ID, exactly once; second restart with receipt adds nothing | BDD: Restart delivers the pending isolation notice once | Bound folder only, no branch/changes or old-round result; no new check/hand-over/removal/update/store; notice may follow hand-back (planned row 54; 2026-12-24) |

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
| 1 | Project repository carrying its own hook scripts and helper configuration | Repository-supplied callbacks present | Engine create (git init + base setup), inspect, check, hand-over and removal succeed; none of the callbacks run with engine authority, and no engine call reads the copy's git config | BDD Scenario: Engine git operations run without repository-supplied callbacks | Real git; negative proof, per FR-029 |
| 2 | Same repository, and an engine operation fails for an unrelated reason | Failure honesty | The failure is reported with its `<reason, quoted>`: git's own output when git reported something, otherwise Omnipus's plain reason, with no internal program prefix | BDD Scenario: Engine git operations… | No silent degrade |

#### Dataset D6: deferred admission outcomes and interruption boundaries (MAJ-002, MAJ-007, CA 15:27Z Q3)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Repository moved or removed while queued | State change at admission | Session ends stopped with D-A1; slot released; this admission created no copy | BDD Scenario: Repository changed while queued fails at admission | |
| 2 | Repository no longer a project repository at admission | State change at admission | D-A1 with the reason named | BDD Scenario: Queued isolated child fails visibly at admission | The R1–R7 + R9 + R10 + R11 checks repeat at admission |
| 3 | Copy creation fails at admission (`git init` or the base setup errors; a disk-full failure included) — **immediate** and **queued** variants | Dependency failure | D-A2 with its `<reason, quoted>` on the existing session; slot released; attempt artifacts settled by the narrow rule; truthful leftover line if cleanup fails | BDD Scenario: Copy creation failure settles the session at admission | Never a pre-launch "no session" answer |
| 4 | Session-record write fails after the copy exists | Persistence failure | D-A3: this admission's own commit-free copy removed under the narrow rule; failed cleanup → copy stays, reported with the truthful D-A3 line | BDD Scenario: Admission failing after creation removes only its own commit-free copy | CA 15:27Z Q3 named test row 24 |
| 5 | Stop lands during copy creation (before the binding write) | Concurrent control | Attempt stopped; this admission's commit-free copy settled by the narrow rule; the stop notice is exactly one of the two fixed texts (`…the copy was removed.` / `…; part of the copy remains at <path>.`) | BDD Scenario: Stop during copy creation settles the attempt | CA 15:27Z Q3 named test row 23; texts per the 2026-12-23 architect addition |
| 6 | Stop lands after the binding write | Concurrent control | Copy kept like any Stop and named in the notice — the narrow rule no longer applies | BDD Scenario: A Stop after the binding keeps the copy | CA pre-ruling 14:53Z |
| 7 | Crash after the base setup (git init and base setup complete), before the binding write (gateway death, deterministic injection), then before recovery the source's cached default moves C0 → C1 **and** a commit lands in the leftover copy, advancing its branch to C2 (names and checkout unchanged) | Crash boundary + mutable leftover | Native re-admission verifies the recovery candidate **and the recorded original base** (written before the copy was created), adopts the same-session leftover (R6 does not fire — no new branch is created; the branch already lives inside the adopted copy), and records the **recovered base = the session record's C0** — not the moved C1, not the advanced tip C2; later comparison runs against C0, so the C0→C2 committed work shows as changes and clean disposal from the tip is impossible; external stays stopped with the leftover kept; never-adopted leftovers are a debt-list item | BDD Scenario Outline: A crash between copy creation and the binding write; A crash recovery keeps the original base | FR-037 + FR-036; no reaper, no sweep, no network fetch |
| 8 | A branch named `worktree-<child-session-id>` exists in the source without this session's unbound copy folder (foreign or person-created) | Foreign collision | The recovery verification fails; first-creation checks apply; refusal R6 naming the branch | BDD Scenario: A foreign branch with the recovery name is refused | MAJ-007 negative case; a bound session never reaches a first-creation collision check; with the complete copy a leftover's branch always lives inside its folder |
| 9 | A verified recovery candidate whose session record holds no readable original base (record lost or damaged by external interference) | Missing recorded base | D-A4: no adoption, session ends stopped with its exact text; the leftover stays untouched and reported (CA-9 B); nothing certified clean from the tip | BDD Scenario: A recovery candidate without a recorded base is not adopted | MAJ-007 round 5; the engine never produces this state (record-first ordering) |

#### Dataset D8: continuation, revival and recorded facts (CA 15:27Z Q1; CA ruling 15:57Z; MAJ-003)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Clean done session, copy removed at its final end; parent resumes | Terminal continuation | Resume refused with the exact C-1 text; no re-creation | BDD Scenario Outline: Resume after a clean final end is refused | CA 15:27Z Q1 |
| 2 | Clean failed session, copy removed at its final end; parent resumes | Terminal continuation | Same C-1 text, `<outcome>` = failed; no re-creation | same outline | |
| 3 | Clean-final session; parent sends `delegate steer` | Revival path 2 | Refused with the exact C-2 tool text; no execution starts | BDD Scenario Outline: A cleanly-finished child refuses every revival | CA ruling 15:57Z |
| 4 | Clean-final session; person sends a direct message | Revival path 3 | Refused with the exact C-3 chat line; no execution starts | same outline | |
| 5 | Non-isolated finished / stopped / inactive child; each revival path | Revival regression | Today's behaviour exactly on all three paths — no refusal, no new message | BDD Scenario: Non-isolated revival is unchanged | CA ruling 15:57Z |
| 6 | Stopped session with an intact kept copy before its first final end; parent resumes behind a full concurrency limit | Queued continuation | `isolation_path` stays present while queued; `isolation_branch` and `isolation_changed` remain absent (no hand-over or check yet); admission reuses the same copy | BDD Scenario: Resume of a stopped child queues and reuses its copy | MAJ-003; 2026-12-23 branch-field presence |
| 7 | Changed-kept copy (`isolation_changed: true` recorded); successful and failed hand-over variants, then resume → queued → running → stopped | Recorded-fact retention | The recorded `true` is reported in **every** state on both output surfaces; `isolation_branch` stays present after a recorded successful hand-over and stays absent after a failed one; no lifecycle transition resets either fact | BDD Scenario: Recorded disposition values survive continuation | MAJ-003; 2026-12-23 branch-field presence |
| 8 | Survivor record (a removal that failed partway — the folder remains, not intact; with the complete copy there is no branch-without-folder survivor); resume — or steer, respond, redirect, or a person message | Survivor refusal | Refused with the truthful S-1 text naming the remaining folder; nothing re-created, no shared-folder fallback | BDD Scenario: A partial survivor without its checkout is refused truthfully | MAJ-003; 2026-12-23 rework |
| 9 | Intact kept copy; `delegate steer` or a person's direct message | Usable continuation | Both paths revive into the same copy as today-with-copy — kept-copy continuation stays usable on every surface | Contract: kept-copy presence table; C-1…C-3 block | Preserved by the clean-final refusals being scoped to removed-copy sessions |
| 10 | Clean-final session; parent sends `delegate respond` (terminal record, and the stop-landed-in-race branch) | Revival path 4 | Refused with the exact C-2 text, prefix `delegate: respond:`; no execution starts | BDD Scenario Outline: A cleanly-finished child refuses every revival | Final parallel map item 3 |
| 11 | Redirect waiting for its stop to land; the helper meanwhile finishes clean | Revival path 5 | The parent gets the existing "redirect not delivered" report carrying the refusal, ending after the reason (no "Re-issue delegate redirect, or use delegate resume."); no execution starts | same outline | Final parallel map item 3 |
| 12 | Clean-final session; parent sends `delegate redirect` | Pre-revival branch | The C-1 text with prefix `delegate: redirect:`, not "Use action=resume"; a finished helper without the marker keeps today's text | BDD Scenario: Redirect of a cleanly-finished child returns the final-end text | Final parallel map item 3 |
| 13 | Clean isolated child with one message accepted while it finishes | Accepted late message | Next round starts at once in the same copy; the message is answered; no removal, no marker | BDD Scenario: Accepted late message keeps the copy and starts the next round | Final parallel map item 4 |

#### Dataset D7: retry starter kind, authority and attendance oracles (#1261, MAJ-006)

Each row fixes the concrete fixture values and asserts the two outcomes **independently**: (a) the authority result — which action is permitted or refused; (b) the attendance result — whether an approval is asked, and where, or that it is refused at once. B4 binding rule: ask only when a person can be reached; the ask goes to the carried root person chat (CA-B4-1); no reachable person → refuse at once, naming the command and rule, reported via the A7 route.

| # | Fixture (starter · initiator · saved allowance · permission edge · reachable person) | Authority oracle (assert the exact result) | Attendance oracle (assert the exact result) | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | starter agent (plan engine) · initiator the retried member · saved allowance the **failed run's own, strictly tighter than the plan's current allowance** (e.g. depth 1 remaining vs the plan's 3) · member's own edge present · plan's carried root person chat exists | driving the **actual member-retry pickup**, the retry proceeds on the failed run's tighter allowance; assert the counter did not reset **and cannot recover the plan's larger allowance** | the approval-needing command **asks in the plan's carried root person chat**; assert the ask's destination | outline example 1 (gap 1) | failing-first test row 19 |
| 2 | distinct **reassigner A** calls the reassignment (`pkg/tools/task.go::applyReassignment` records A as initiator) · assignee **B** · the A→B edge exists for the reassignment, **revoked before pickup** · plan's root person chat exists | at pickup, **B's dispatch is refused at the initiator→assignee check** (`pkg/agent/loop_delegation_initiated.go::authorizeInitiatedRunFor`) — **B never starts**; assert refusal at dispatch, not a later command refusal after a start | **no ask is raised** (authority refuses first); assert no approval card exists anywhere | outline example 2 (gap 2) | failing-first test row 20 |
| 3 | self-created task started automatically with **no self-delegation edge**, under its stored exemption · that run **fails** · the retry drives the **same failed task** (`pkg/agent/task_run_loop.go::consumeTaskAttempt`; `::retryAuthority` sets `Direct: true`) · **no reachable person** | **the retry of the failed task starts** with the exemption intact; assert the same task id is picked up and starts — not marked unable-to-start as `Direct`, and **not a new subtask standing in for the retry** | its own case: an approval-needing command under that retry is **refused at once**, naming command + rule, reported via the A7 route (B4 rule (c)) | outline example 3 (gap 3) | failing-first test row 20 |
| 4 | a **person** starts an agent-created task · that run **fails** · the ensuing **automatic retry** runs (not a manual re-run) · the original creating agent's edge **revoked** since the start · the run's own chat exists | the automatic retry records the **person start** (D8 A) and proceeds on the carried person authority, independent of the revoked edge; assert it is the automatic retry of the same task | an approval-needing command **asks in the run's own chat** (approval card + the #1604 needs-you notice); assert the destination | outline example 4 (gap 4) | failing-first test row 20; CA-B4-3 |

The fresh-copy rule of isolation retries (FR-016) stays separate from these oracles: these rows fix authority and attendance only.

#### Dataset D9: git-guard evidence-repository routes (founder Q4, CA text 21 Dec 16:20Z)

Deciding fact: which `.git` the target resolves to, not whether the path starts with `work/`. Today's guard treats everything under `work/` as evidence; this narrows it (CA, 22 Dec 2026, 00:42Z).

| # | Input (route the command uses) | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | A `.git` **file** (gitdir pointer or worktree link) whose target is `<workspace>/work/.git` | `.git` file route | Refused — the followed target is the evidence repository | Outline: The evidence-repository guard follows every route to its target | gitdir pointers and worktrees both resolve through the `.git` file |
| 2 | `GIT_DIR=<workspace>/work/.git` | Environment route | Refused — the environment route reaches the evidence repository | same outline | |
| 3 | `git --git-dir <workspace>/work/.git …` | Flag route | Refused — the flag route reaches the evidence repository | same outline | |
| 4a | `git -C <workspace>/work …` — `work/` itself (no repository of its own above it) | Working-folder route | Refused — resolves to the evidence repository `<workspace>/work/.git` | same outline | An independent repository under `work/` reached by `-C` is row 7, allowed |
| 4b | `git -C <workspace>/work/<sub> …` where `<sub>` has no `.git` of its own, so it resolves up to `work/.git` | Working-folder route | Refused — resolves to the evidence repository `<workspace>/work/.git` | same outline | Same deciding fact as 4a; the resolution walks up only while no repository of its own is found |
| 5 | A symlinked folder whose resolution lands in the evidence repository | Symlink route | Refused — symlinks are followed before the decision | same outline | Same resolution rule as refusal R9 |
| 6 | A command whose target repository cannot be determined: broken `.git` file, dangling link, missing `--git-dir` target, unreadable metadata (four cases) | Fail-closed | Refused — treated as the evidence repository | same outline | CA text: "the guard fails closed" |
| 6-C1 | A plain folder inside `work/` with no repository of its own, the evidence repository above it | Control | Refused | same outline | FR-020 |
| 6-C2 | A plain folder outside `work/`, no repository on any level | Control | Not guarded | same outline | FR-020 |
| 7 | `git -C <workspace>/work/<proj> …` where `<proj>` is a nested repository with its own `.git` (own top level and git common dir) | Positive | Allowed — an independent repository, it follows the normal tool policy, like any other folder | same outline; Scenario: Parent merges its helper branch in a project repository under work/ | The merge-back rule itself (parent agent or a person, ordinary git) |
| 8 | Any mutating command targeting the evidence repository directly (existing rule) | Regression | Still refused; read verbs (`log`, `blame`, `show`, `diff`) still allowed | same outline | The evidence repository's rules do not change |

#### Dataset D10: unsafe-copy admission and every-turn checks

Each unsafe shape is exercised at every entry in the unsafe-copy scenario outline, including a copy changed after a successful admission. Failure means the admission or turn is refused, the copy stays untouched, and the exact message names its actual folder (2026-12-24).

| # | Shape or check result | Expected output |
|---|---|---|
| 1 | The recorded copy folder is itself a link, or is not a folder | Refuse, keep what exists, name the recorded folder; do not follow the link to start work or delete anything |
| 2 | The copy's `.git` is a file, link or other non-directory | Refuse, keep the copy; never read it as git config or follow it to a different repository |
| 3 | `objects/info/alternates` is not exactly the one line Omnipus wrote: another line, an extra line, the file missing, or a link (2026-12-26) | Refuse, keep the copy; no hand-over |
| 4 | A link sits inside `objects/` | Refuse, keep the copy; no hand-over |
| 5 | The folder or metadata cannot be checked (an observed access or inspection error) | Refuse with the observed reason, keep the copy; uncertainty never becomes permission to start or remove it |
| 6 | The recorded copy folder itself is a real folder, not a link; plain `.git`, exactly the one alternates line Omnipus wrote, no object links; all checks finish | Positive control: normal admission or turn starts; the safety gate must not refuse every copy |

### Regression Test Requirements

| Existing Behaviour | Existing Test | New Regression Test Needed | Notes |
|---|---|---|---|
| `DelegateRunAction` shape | `pkg/api/generated/adr091_contract_test.go::TestContract_ADR091_DelegateRunActionRejectsWait` (+ `…RejectsAllowBlockingQuestion`) | No — existing tests re-run | Must stay green across regeneration |
| Turn-root resolution | Existing resolver tests in `pkg/agent` | Yes — default-path guard asserting no copy is read without isolation | The HIGH-risk row's guard |
| Plan-engine resume checkout | Existing `pkg/gitevidence/isolation_test.go` cases | No — old symbols untouched; suite re-runs | Map risk note |
| Third-party per-path lock | Existing `pkg/agent` external-dispatch tests | Yes — lock key equals the copy when isolated, the work folder otherwise | CA-10 A |
| Resume of a stopped or finished child (`delegate_followup.go::executeResume`) | Existing followup tests | Yes — a resume of a session whose copy still exists reuses it unchanged; a resume after a clean final end is refused with C-1 (no next round) | CA 15:27Z Q1 |

---

## Functional Requirements

- **FR-001**: The system MUST add the optional `isolation` object (one required property `repo`) to `DelegateRunAction` in `contracts/components/schemas/DelegateRunAction.yaml`, regenerated in the same atomic commit, before any Go code (CA-1, CA-3).
- **FR-002**: The system MUST add `isolation_path`, `isolation_branch` and `isolation_changed` to both `DelegateStatusResponse` and `DelegatePeekResponse`, written by the same owner in the same contract commit (CA-6).
- **FR-003**: A `delegate run` call without `isolation` MUST behave exactly as today — shared folder, existing refusal paths, and unchanged concurrency — for native and third-party helpers alike; "without isolation" means neither a requested nor an inherited binding (S1). The external per-path run lock's unchanged behaviour is stated in FR-017.
- **FR-004**: The system MUST validate `isolation.repo` in the fixed pre-launch order (path shape R1, repository R2, git data inside the workspace R10, supported git storage options R11, unborn repository R3, record-keeping identity R9, git present R4, caller isolation R5, branch R6, copies-folder R7) and refuse with exactly the listed text, starting no child; copy creation is not a pre-launch check — its failure is the deferred outcome D-A2 (FR-030, MAJ-002).
- **FR-005**: The system MUST refuse an isolation request with the S5 text verbatim when git is not installed: `<helper> was not started: an isolated copy needs git, which is not installed here.` (S5).
- **FR-006**: The system MUST refuse re-isolation from a session that already works in an isolated copy (R5); its non-isolated helpers inherit the copy (S8).
- **FR-007**: The system MUST create every copy at `workspaces/<workspace-id>/children/<child-session-id>/`, outside `work/`; the copy's place needs no change to `pkg/sandbox/gitguard.go` (CA-2 A). The guard is narrowed only as FR-020 states (founder Q4, 21 Dec 2026).
- **FR-008**: The system MUST create the copy as a **copy with its own `.git`** (2026-12-23: the copy replaces the linked worktree): `git init` in the copy folder `workspaces/<workspace-id>/children/<child-session-id>/`, then the base setup, without running git in the source with repository callbacks — with the base commit's **full ancestry, no shallow cutoff**, so `git log`, `git blame` and merging against older commits work in the copy — creating the branch `worktree-<child-session-id>` inside the copy, checked out at that commit. **2026-12-26:** the copy does not duplicate the project's history. Its `objects/info/alternates` holds exactly one line, the project's own objects folder. The helper may only read that folder; its new objects go into the copy. No hardlinks. Omnipus writes no extra reference into the project. A copy uses the project's history. If the project is moved or deleted, or its old commits are removed by force, the copy's history can no longer be read. Its files stay. The project's installed programs are not available in the copy; the helper installs its own if it needs them (2026-12-26). The copy MUST be created without the source project's tags (2026-12-24). A repository that uses a git storage option isolated copies do not support yet (SHA-256 object names and partial clones among them) MUST be refused at the delegate call with R11, before any session exists (FR-004; 2026-12-24). The init runs with the **empty template** (2026-12-23, architect addition): no hook from the person's template folder or `init.templateDir` lands in the copy's `.git`. Git LFS filters stay off in every Omnipus git call, so LFS-tracked files remain **pointer files** in the copy — a known limit for the docs, not a feature (DOC-001). The base is the repository's cached `origin/HEAD` commit when one exists — which takes precedence over any local HEAD state, including a detached HEAD — else its current HEAD commit (CA-7 A: no network fetch, ever; the only transfers are local, between the source and the copy). Omnipus copies the source's `origin` URL and the user name and email into the copy, so commit and push work as today. Creation runs **outside the app-wide admission lock** — a large repository costs about 2 s and about 242 MB per copy, almost all of it the checked-out files (the copy's own `.git` about 2 MB), one branch (measured on the Omnipus repository itself, 2026-12-25) — and is cancellable by a Stop under the narrow admission rule (CA 15:27Z Q3); a creation failure, a disk-full failure included, is deferred outcome D-A2 with git's own message quoted. On macOS, a helper's shell can also list the names directly inside the project folder, its `.git` folder and the folder that holds the copies, and it can run a program that lies in the read-only history. It cannot read other files there, and it cannot rename or move the project folder or its `.git` folder.
- **FR-009**: The system MUST create the copy at admission — never at queue time — whether admission runs immediately after launch or after the request leaves the concurrency queue, and record it on the child session in a server-only field; admission MUST distinguish three cases (MAJ-007): first creation repeats all pre-launch checks (R1–R7 + R9 + R10 + R11, including the branch-name check R6 against the source repository, where the hand-over later creates the branch); continuation of an existing binding creates no copy and checks no collision; recovery of an unbound same-session creation repeats the path/source/authority checks, verifies the recovery candidate, and does **not** apply the collision rule — and resolves and saves the base commit once, at admission — before creating the copy, on the session record (a recovery adopts the base that record already holds; FR-037) (D4 table, D6, the admission-cases table, CA-5 A, FR-030, FR-037). *(2026-12-23: complete copy with its own `.git` replaces the linked worktree.)*
  - **2026-12-31:** A new helper's first unbound own-copy admission reserves its place and registers its run before `delegate` replies `running`. The supervised run prepares the checkout and records `running` only when it is ready to start. A queued helper prepares its first copy only after taking a place, under its original execution identity. `delegate` stays ordered, and continuations keep their immediate admission checks.
- **FR-010**: The system MUST root an isolated child's turn in its copy through the shared work-folder resolver, so file tools, shell, sandbox rules and installs follow the copy (CA-4 A). The copy override rides the resolver's existing dir-override slot — the same precedence point as the plan-resume tree (`pkg/agent/workspace_reroot.go::resumeWorkDirOverrideFromContext`, set by `::WithResumeWorkDirOverride`): it roots the turn after the two agent-home branch points (the System-Agent `::WithSystemAgentAgentHomeOverride` request and `coreagent.IDOmnipus`'s unconditional agent-home rooting, both inside `pkg/agent/workspace_reroot.go::resolveTurnWorkDirAndWorkspaceOrRefuse`) and before workspace resolution (`workspace.FindForAgentPreferring`); the two dir overrides are mutually exclusive by session kind — a delegated isolated helper is never a Play-resumed plan member — and the defensive tiebreak if both were ever set is today's code order, the resume tree first (CA spec check 16:31Z, FR-010 ranking). The helper is told the folder of its copy as its working directory, and not the shared folder; this also holds for a helper that inherits a copy.
- **FR-011**: The system MUST NOT grant an isolated child any access to the source repository's `.git`: the helper's git operations run inside its own copy folder — its own `.git` sits inside the child's already-writable work folder, so the sandbox needs no new rule — and the named source repository's `.git` stays closed (no write, no read; a named test proves the child cannot change it), except that the helper may read the project's objects folder that the copy's alternates line names, and nothing else of the project: read only, no write and no execute, also in God Mode and for a helper that inherits the copy, granted only after the copy check of that turn passed (2026-12-26, FR-008). The repository is the real path recorded at launch; a helper that inherits the copy works under the same rule; a run without a copy gets nothing. At admission and **before every turn** in a requested or inherited copy, the system MUST repeat FR-029's unsafe-copy check; a failed or undecidable check MUST refuse that admission or turn, keep the copy untouched and name its folder in the admission or turn sentence, with no shared-folder fallback or disposal (2026-12-24). The check is not a new shell-command guard and does not add a per-helper sandbox to third-party programs. God Mode: a named test decides whether an isolated helper's shell can use its own copy in God Mode; a fix, if one is needed, is decided later. The area stays security-relevant: the security review (HARD-RULES R9) runs before build and the result goes to the founder as a security note (S6). *(2026-12-23: withdrawn — the four-folder grant of the linked-worktree design (`objects/`, `refs/`, `logs/`, `worktrees/<name>/`, and its `extensions.worktreeConfig` exclusion) has no target any more: the copy carries its own `.git`, and nothing of the source's is granted.)*
- **FR-012**: The system MUST, when an isolated child's run reaches a final end (done or failed), write the round's immutable end mark, apply FR-025's release gate before the end-of-copy check, skip that check while the copy is still in use, then settle the actual outcome and record it in a separate later isolation update line of that run generation (FR-038; 2026-12-24; S2, D6, CA pre-ruling 14:53Z). The check compares the copy's tip with the base saved at admission and MUST also mark the copy **CHANGED** if **any branch, tag or stash in the copy, or its HEAD, points to a commit other than that base** (2026-12-24). It reads those commits without using the copy's own config; any error in the branch/tag/stash/HEAD check keeps the copy and fails the check visibly. Switching back to the original branch or the base never hides a commit retained elsewhere in the copy. It checks the files with an **empty git folder of Omnipus, reading the project's stored commits and using a private index file**, `--ignore-submodules=all`; no setting of the copy is read (2026-12-24); a **nested repository** inside the copy counts as changed, so the copy stays (no tracked change, staged change, untracked file, rename, deletion or new commit counts as clean; gitignored files alone do not count). **Ignore rules the helper added don't count.** Only ignore rules present at the base commit keep a file from counting as a change — a rule the helper added during its run (an edited or new `.gitignore`, or an entry in the copy's `.git/info/exclude`) never hides a change, and any error in that check keeps the copy (2026-12-23, architect addition). When the check finds the copy clean and the release gate of FR-025 has passed, the system MUST remove it **by deleting the copy folder — no git call**: the branch `worktree-<child-session-id>` lived inside the copy and leaves with it, and the source repository never gains a branch. The deletion is Omnipus's own specified product behaviour with three limits (2026-12-23): it reaches **only its own copy folder** under `children/<child-session-id>/`; it runs **only when the copy is clean** at a final end, or when settling this same attempt under the narrow admission rule; and it **never deletes through a link** — the path is resolved first and must be the engine's own folder, reached directly, so a link standing at that path is not deleted and is reported honestly. When the check finds changes, the system MUST take over only that branch into the source repository by the hand-over — the helper's branch is written into the project with the engine's own git library, carrying its tip and every commit the project does not already have — **only after the release gate has passed** — keep the copy, and write the kept-copy notice; a notice names the branch only after that hand-over succeeded, and a failed hand-over is reported with the folder and the reason only (FR-013, FR-027). *(2026-12-23: the complete copy replaces the linked worktree — clean removal is a folder delete, and a changed end hands the branch over.)*
- **FR-013**: The system MUST keep a changed copy forever — no timer, no sweep, no reaper — and name its folder, branch and base commit in the hand-back, ending with the fixed sentence `Please merge the branch in the project; don't run git in the helper's folder.`; the branch is named only after the hand-over succeeded, and a failed hand-over leaves a notice naming only the folder and the reason (S2, S3, CA-9 B; 2026-12-23). The server-only disposition MUST record whether all work is on the handed-over branch as `yes`, `no` or `not checked`; a failed comparison MUST record `not checked`, keep the copy and insert exactly `It could not be checked whether all its work is on the branch, so please look in that folder too.` in place of the work-outside-branch sentence, before the final merge sentence, never claiming yes or no (2026-12-24). In the successful-hand-over hand-back after a completed comparison, the system MUST insert exactly `Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch.` before the merge sentence when there are uncommitted files, or any branch, tag, stash or HEAD of the copy holds a commit not contained in the handed-over branch; it MUST omit that sentence when there are no uncommitted files and all commits held by those refs or HEAD are contained in the handed-over branch — an older tag already in that history does not trigger it — and MUST NOT commit anything automatically (2026-12-24). The `delegate status` text MUST carry the same comparison-outcome sentence as the hand-back, using the same text function from the recorded state: exact work-outside-branch sentence for `no`, exact not-checked sentence for `not checked`, neither for `yes`; no new wire field (2026-12-24; planned row 50).
- **FR-014**: The system MUST report a session's copy through `isolation_path`, `isolation_branch` and `isolation_changed` in `status` and `peek` as recorded binding-and-disposition facts — present per the kept-copy presence table, never re-derived from the disk per read, retained across queued/running/stopped/resumed continuation and cleared only when the disposition completes fully; an end mark without a later isolation update for that round MUST report the bound folder only, without branch or changes claims, and MUST NOT substitute an older round's outcome (2026-12-24); a copy still in use before the check MUST likewise report its folder with no branch or changes value and no older round's value substituted, whereas a completed clean check followed by failed or deferred removal records `false` (2026-12-24); `isolation_changed` is absent exactly when no decided check result has been recorded for the outcome being reported; `isolation_branch` is present only after a successful hand-over has carried the branch into the project — the branch in the project is the field's recorded presence fact (2026-12-23, architect addition); and the `status` prose clause applies the branch-naming rule — folder only before a successful hand-over, folder and branch after one, folder and reason on a failed hand-over (FR-013; CA-6, FR-031, MAJ-003; 2026-12-23).
- **FR-015**: The system MUST keep every bound copy on a Stop — a Stop never removes a bound copy, changed or clean, including `stop_all` over the whole tree — and MUST name the copy in each stop notice; while a session's copy exists and is intact, a redirect, revive or resume MUST reuse it and never create a second one. After a clean final end removed the copy, the session MUST refuse **every** revival path — `delegate resume` with the exact C-1 text, `delegate steer` with the exact C-2 text, `delegate respond` with the exact C-2 text under the prefix `delegate: respond:`, a waiting redirect through the existing "redirect not delivered" report, a person's direct message with the exact C-3 chat line — enforced once in `pkg/agent/steering.go::reviveStoppedSessionWith`, the one body every revival path reaches, after the record is read and before the instruction is stored; `delegate redirect` on such a session MUST return the C-1 text with the prefix `delegate: redirect:` instead of advising a resume (`pkg/tools/delegate_redirect.go::executeRedirect`); `/redirect` in the chat and task-run end input stay unchanged (final parallel map items 2–3) — with the run end step writing the server-only copy-removed marker in the separate later isolation update line of the same run generation, never by rewriting the round's final record (no new wire field; FR-038; 2026-12-24); non-isolated revival is unchanged. A survivor record without its checkout — recorded as partly removed after a removal that failed partway — MUST be refused truthfully on every revival path with S-1 — no reuse of a missing checkout, no re-creation, no shared-folder fallback (CA pre-ruling 14:53Z; CA 15:27Z Q1; CA ruling 15:57Z; 2026-12-23).
- **FR-016**: The system MUST start a retry of an isolated child as a fresh session with a fresh copy, leaving the old kept copy untouched and still reported (D8 A).
- **FR-017**: The system MUST give a third-party helper with isolation the copy as its program's working folder, one path for Claude Code, Codex and OpenCode, and MUST key the per-path run lock on the copy so isolated third-party siblings run in parallel (S7, CA-10 A); Claude Code and OpenCode have no per-helper sandbox of their own (same as today), and Codex's one writable folder is the copy, whose own `.git` sits inside it (2026-12-23); its own `.git` is opened explicitly, because Codex otherwise keeps it read-only; the source project's `.git` stays closed. ADR-032 — External-Agent Workspace Execution & Identity, decision 1, gets a dated #1979 correction limited to the requested or inherited isolation working folder; it does not change target identity, preset authority or the absence of an Omnipus third-party confiner (2026-12-24; CA owns the decision record; B2 drafts the text). This spec references that correction; the ADR file itself is outside this revision's edit scope.
- **FR-018**: The system MUST deliver isolation by dedicated new functions beside the existing ladder — never by degrading to a shared subfolder and never by modifying `OpenIsolatedCheckoutAtCommit` / `RemoveIsolatedCheckout` (S9, CA brief trap, map risk note).
- **FR-019**: The system MUST add git to the release image (`docker/Dockerfile.goreleaser`), owned by Team B inside this epic, with the package security read and the image-size change reported on the epic (S4).
- **FR-020**: The system MUST NOT merge automatically on any surface — no merge step, no approval card; a kept branch under `work/` is merged with ordinary git commands in the project repository, by the parent agent or a person, with conflicts handled by git as usual (for example `git merge --abort`) (founder Q4, 21 Dec 2026; CA text 21 Dec 16:20Z). The git-evidence guard narrows accordingly: it protects **only Omnipus's own evidence repository** (`<workspace>/work/.git`), decided after following `-C`, `--git-dir`, `GIT_DIR`, `.git` files (gitdir pointers, worktrees) and symlinks; an independent project repository under `work/` follows the normal tool policy; the evidence repository's rules do not change (read verbs only); and the guard **fails closed** — if the target repository cannot be determined, the command is treated as acting on the evidence repository and refused (S2/S3; R9 Sonnet review required for landing 1). "Cannot be determined" means: a route to a repository is there but cannot be resolved (broken `.git` file, dangling link, missing `--git-dir` target, unreadable metadata). A folder with no repository on any level is not guarded.
- **FR-021**: The system MUST reproduce the #1050 behaviour with a failing-first test before writing any product code for it, and close it with that test if re-rooting alone already fixes it (D7 A).
- **FR-022**: The system MUST implement the #1261 retry and plan gaps (lane B3) under the rule "a retry keeps the starter kind of the run it retries; a person's retry is a person start", with failing-first tests asserting, per gap, both the concrete authority result and the concrete B4 attendance result (dataset D7 oracles), and the security-lead re-check covering **all four gaps** before landing (D8 A; issue #1261's completion condition).
- **FR-023**: The system MUST NOT offer `isolation` on any `delegate` action other than `run`, and MUST NOT add a mode enum, a `none` value, a worktree lock, a `.worktreeinclude` mechanism or git-redirection checks (CA-3, CA-8).
- **FR-024**: The system MUST fail the end-of-copy check visibly (in the hand-back) when it cannot decide, keeping whatever exists, and MUST report crash-leftover copies as a debt-list item instead of sweeping them (CA-9 B, Behavioral Contract). **25 Dec 2026:** Leftover copies after a crash are not removed automatically; their disk use is on the project's own debt list. **2026-12-25, files of the copy that cannot be read (FR-024, FR-029):** when a file or folder of the copy cannot be read, the end-of-copy check and the removal note give exactly `Omnipus could not read all files in this copy` as the reason; the copy folder and the system error go to the log. The check then records no changed or unchanged result, removes nothing and hands nothing over, because a file git cannot open would otherwise count as a change. Only the files git finds changed or new are opened, once each, without reading their contents, without following links and without waiting on named pipes; links, folders, deleted files and special files count as changed, as before. An unchanged copy costs nothing extra, and an unreadable file that git ignores (for example build output) does not block a clean removal.
- **FR-025**: The system MUST make the run end step the only remover of a bound copy, and MUST decide release by whether anything still **uses** the copy, never by which sessions are still running: the session bound at admission owns the copy, its inheriting helpers are borrowers of the same copy, and removal happens only when the owning run has reached a final end (done or failed), the end-of-copy check finds the copy clean, no process of the owning run still uses the copy, no process of **any borrower** still uses the copy — including a borrower that received a plain Stop, whose background processes stay alive by design — and no live descendant of any borrower beyond a stopped node in the delegation tree still uses it; the release check MUST NOT rely on the completion frontier (`pkg/agent/steer_completion.go::hasRunningOrQueuedDescendant`), which excludes stopped descendants, and MUST NOT kill any process to simplify disposal (CA pre-ruling 14:53Z; CRIT-001). This same all-processes-gone gate MUST cover hand-over as well as removal: helpers of the helper using the same copy, and their surviving processes after a Stop, still count; if any still runs there MUST be no removal and no hand-over, and the copy MUST be kept and named (2026-12-24). If it is still in use before the end-of-copy check, the system MUST skip that check, keep the folder intact, omit `isolation_branch` and `isolation_changed` without substituting an older round's values, and use the exact still-in-use sentence in both hand-back and status. A check that already found the copy clean remains a recorded `false` if removal then fails or something starts using the copy after the check (2026-12-24; planned row 51; D3 row 31).
- **FR-026**: The system MUST defer any disposal while the owning run's outcome decision is pending — steering not yet decided, or the execution replaced by a newer one — and only the currently accepted execution outcome may dispose; a stale execution MUST NOT remove anything (CRIT-001).
- **FR-027**: The system MUST report deferred or failed removal visibly: the copy stays and nothing retries removal automatically. If something still uses it before the end-of-copy check — including a borrower's process left behind by a Stop or a descendant beyond a stopped borrower — the hand-back and `status` MUST carry the exact still-in-use sentence, with no branch or changes value; this replaces the older deferred-removal line for that case only. If the check already found the copy clean and removal then fails or something starts using it after the check, `isolation_changed` stays `false` and the existing deferred/failed-removal line applies; partial removal retains its existing exact line (CRIT-001, FR-025; 2026-12-24).
- **FR-028**: The system MUST refuse as an isolation source exactly one thing: the repository Omnipus itself keeps for its own record-keeping — decided by **file identity**, symlinks followed: the named repository's resolved `.git` directory compared directly with the engine's own record repository's `<workspace>/work/.git` (`pkg/gitevidence/repo.go::Open`; 2026-12-23: file identity instead of top-level-plus-common-dir, which only the linked worktree needed); a name or path-prefix match alone MUST NOT refuse, and a separate project repository cloned under `work/` (or inside another repository's working tree) with its own metadata is a valid source; the named folder itself MUST be the repository (no upward search), the check runs before any copy is created, and no access is granted to the source at all — the source's `.git` stays closed (FR-011; CRIT-002; CA 15:27Z Q2).
- **FR-029**: The system MUST run every engine git operation — create (`git init` and the base setup), inspect, check, hand-over, remove — with repository-supplied callbacks (hooks, configured helpers) disabled, and MUST still report engine-operation failures honestly with their `<reason, quoted>` — git's own output when git reported something, otherwise Omnipus's plain reason (CRIT-003; 2026-12-24). Creation, the end-of-copy check and the hand-over MUST run with an **empty git folder of Omnipus** as their git folder; the end-of-copy check reads the project's stored commits and uses a private index file. No engine git call MUST read any setting of the copy. From the project, creation MUST only look up the `origin` address and the author name and email; the person's global ignore file is also read (2026-12-24). At admission (after a new copy exists), **before every turn** in a requested or inherited copy, and again before the hand-over, the system MUST confirm that the recorded copy folder itself is a real folder, not a link, the copy's `.git` is a plain folder, `objects/info/alternates` holds exactly the line Omnipus wrote (2026-12-26: the project's objects folder, worked out fresh from the recorded project on every check and compared byte for byte; another line, an extra line, a missing file, a link, or a project objects folder that is a link refuses with `its link to the project's history was changed`; a project that was moved or deleted gives `Omnipus could not read all of its git data`), and no link sits inside `objects/` (2026-12-24). An unsafe shape or any error deciding those checks MUST refuse admission (D-A5) or the turn, or prevent the hand-over as applicable; the copy MUST stay untouched. Both admission and turn messages MUST name the actual folder and the observed reason, with no branch name, no fallback, no repair and no deletion; the exact two texts are in the unsafe-copy refusal section. A successful admission check is never enough for a later turn. Nothing a copy supplies — its config, its hooks, its filters — may run during any engine operation on it, proven by real-git negative tests (rows 14, 37, 38). *(2026-12-23: rewritten for the complete copy — the earlier check of a copy's `.git` file and its `worktrees/<name>/commondir` and `gitdir` has no target: those files exist only in a linked worktree, and the copy's own `.git` is a plain folder.)*
- **FR-030**: The system MUST separate pre-launch refusals (R1–R7, R9, R10, R11: no session record, no copy) from deferred admission failures (D-A1…D-A5 on the existing session — immediate and queued alike, since the session record exists before admission in every path), MUST carry the D-A1 reason list with its two endings (fix-first vs delegate-again) and the two fixed stop-during-creation texts, MUST release the concurrency slot on any deferred failure, MUST settle artifacts by the narrow admission rule (CA 15:27Z Q3: the admission step removes only the copy it made in this same admission, with no commits on it — anything else stays a reported kept copy, CA-9 B), and MUST make every notice truthful about what remains, including a failed cleanup; a session is never retroactively answered with "no session" (MAJ-002, R2-MAJ-002; 2026-12-23). D-A5 is a safety refusal, not failed-creation cleanup: it MUST keep the copy untouched and name its folder, even when this admission just created it (2026-12-24). An unsafe-copy check that finds the copy unsafe or cannot decide MUST always give D-A5; the D-A1 reason `its earlier isolated copy at <path> could not be checked` MUST be used only when it cannot be decided whether a folder is there at all, or whether it is this helper's own leftover (the recovery-candidate check) (2026-12-24).
  - **2026-12-31:** After the initial `running` or `queued` reply, D-A1…D-A5 on first-copy admission save the exact `AdmissionOutcome` and end the helper as `failed`. The same text is its `FailedReason` and one final message that wakes the parent even after its turn has ended; it has no `dispatch_failed:` prefix. Report the refusal even if saving `AdmissionOutcome` fails, provided this run still owns the session and no Stop was accepted. Log internal causes at warning level; other post-answer errors keep `dispatch_failed:`. A real Stop during creation stays stopped and does not wake the parent. Existing-copy continuation and revival keep their immediate refusal path. A new checkout that fails D-A5 stays unbound and untouched, and the refusal names its folder. A separate kept-copy notice from the normal end step is permitted; it must not remove or hand over the refused copy.
- **FR-031**: The system MUST implement the kept-copy fields as recorded binding-and-disposition facts per the presence table in the Contract section — never re-derived from the disk per read, retained values surviving continuation, with folder-only reporting for an end mark lacking that round's later isolation update or a final end blocked by a still-in-use copy before its check, without substituting an older round's values (2026-12-24) — in the tool's own schema **and** its action description text as well as the generated contracts, the description stating the branch-naming rule (the branch is named to the parent only after a successful hand-over; before it, and after a failed hand-over, folder and reason only), and MUST prove parity on the real tool execution with the named test `TestDelegateIsolationToolParity` across the state transitions changed-kept → queued → running → stopped (recorded `true` retained) and survivor → revival refused (S-1), plus the queued-continuation, partial-removal and manual-deletion states, checking both output surfaces — non-isolated output unchanged (MAJ-003; 2026-12-23).
- **FR-032**: For a goal-bearing isolated child, the system MUST resolve the goal's evidence, machine acceptance criteria and verifier adjudication against the child's copy at the saved base — never the shared folder — while preserving secret scanning, caller authority and the verifier's read confinement; a non-isolated goal is judged exactly as today (MAJ-004). In detail (2026-12-24): the machine check and the verifier run both work in the helper's copy — its own or an inherited one — chosen once at the start of judging; if that copy is missing, removed or fails the unsafe-copy check, the goal is "could not be checked" (`unable_to_verify`), never judged against the shared folder. The diff the verifier receives is built from the copy against the saved base, new files included, without anything being written into the project's git data; the secret scan MUST run on it before anything reaches the model, and today's size limits apply. Both "has anything changed since the last look?" checks (the verifier's scoped-diff check and the goal reminder's) MUST ask the copy, through one shared rule: the marker is the SHA-256 of the full diff against the saved base, new files included and taken before the size limit, kept in memory only; a changed marker counts as progress, and a change someone else made in the shared folder never counts as this helper's progress. The verifier may read only that one copy, and only read it: a file in the copy is readable, a sibling helper's copy is refused, and any write is refused. The goal is checked before the copy can be removed, so a helper that finishes with no changes is judged before its copy goes; a helper of the helper is judged in the inherited copy; a goal without a copy is judged exactly as today.
- **FR-033**: The system MUST give both native and third-party helpers the copy as their work location when isolated, and the parent's copy when inheriting, per the execution matrix (API and Data); for Claude Code and OpenCode this is working-folder separation, not an added enforcement boundary (ADR-032 — External-Agent Workspace Execution & Identity, with its person-preset amendments) — they have no per-helper sandbox of their own, same as today; FR-029's admission and every-turn check refuses an unsafe entry without changing that confinement posture (2026-12-24) — Codex keeps its own sandbox where its effective person preset has not disabled it, its one writable folder being the copy with its own `.git` inside (its own `.git` is opened explicitly, because Codex otherwise keeps it read-only; the source project's `.git` stays closed), and commit-inside-the-copy MUST be proven for each of the three programs by test — the per-path run lock applies to the external dispatch path only, keyed on the copy (MAJ-005; 2026-12-23).
- **FR-034**: The system MUST close the four #1261 gaps (delegation budget retained on a member retry; plan approval is not standing authority for a later-reassigned step; the self-task exemption survives a retry; a person-started retry records the person) with the starter-kind rule of D8 A, each gap proven by a failing-first test driving the **actual** failure path — the member-retry pickup under a strictly tighter saved allowance; the reassigned member's **dispatch** refused (the assignee never starts) after the reassigner's edge is revoked; the **same failed self-created task** picked up by its retry with the exemption intact; the ensuing **automatic** retry of a person-started task despite the creator's revoked edge — asserting the concrete authority result **and** the concrete B4 attendance result from dataset D7, and the security-lead re-check covering **all four gaps** before landing (MAJ-006, D8 A).
- **FR-035**: The system MUST keep every turn with no requested or inherited isolation binding on today's exact resolution — the same folder, workspace id, refusal and override precedence — for every turn type the work-folder resolver serves: native top-level and delegated-child turns (`pkg/agent/loop_run_turn.go::resolveWorkspaceAndModel`), external-CLI dispatches initial and resumed (`pkg/agent/external_dispatch.go::runExternalCLISubTurn`), verifier turns rooted at their agent home (`WithSystemAgentAgentHomeOverride`, produced by `pkg/agent/verifier_adjudication.go::runVerifierAdjudication`), Omnipus's own turns, plan-resumed members (`WithResumeWorkDirOverride`), and the resolver's membership-refusal and work-dir-failure branches — proven by the named test `TestTurnRoot_NoIsolation_PreservesExistingResolution`, with no copy root leaking into a later non-isolated turn (MAJ-009).
- **FR-036**: The system MUST pin every clean/changed comparison to the base commit saved at admission — or, for an adopted crash leftover, to the **recovered base**: the base commit the creation step recorded on the session record before creating the copy (the original admission's base, independent of the leftover copy's mutable tip), never a fresh resolution of the repository's default branch — MUST keep the binding and the copy across a gateway restart (native eligible helpers resume into the same copy; third-party workers stay stopped with the copy kept, per the existing boot rule), and MUST define a partly removed copy folder or a check interrupted by a restart as a visible, kept-and-named recorded state (MAJ-007, FR-027). If the gateway stops immediately after the end mark and before the check/later isolation update, the copy MUST stay and be named from its binding; no branch or changes result may be claimed for that round, no older round's outcome may substitute for it, and restart MUST NOT invent the missing update or resume disposal automatically (FR-038; 2026-12-24). Restart delivery of the parent isolation notice MUST use one recovery pass through the existing undelivered-message redelivery and receipt check by its fixed per-round message ID, as FR-038 requires; this delivery performs no new check or hand-over and adds no store (2026-12-24). *(2026-12-23: complete copy with its own `.git` replaces the linked worktree; the old two-artifact outcomes — folder removed but branch kept, or branch removed but folder kept — are withdrawn because the copy's branch lives inside its folder.)*
- **FR-037**: The system MUST define the crash boundary between copy creation and the binding write deterministically (MAJ-007). The creation step MUST record the original base **before** it creates any copy and before any child work — a server-only field of the session record that step already writes, durably persisted; no new file and no new git ref carries it (CA addition 16:25Z). After a gateway death in that window, the leftover folder and branch stay attributable by the child session id carried in their names; the next admission of the **same** child session MUST verify the recovery candidate (this session's folder, this session's branch name, the folder checked out on that branch) **and** the presence of the recorded original base, then adopt the leftover — reuse the folder and branch, complete the binding with the **recovered base read from that record** (the original admission's base C0 — never the leftover copy's current tip, which a commit made while unbound can advance, and never a re-resolved default), never create a second copy, and never refuse through the branch-name rule R6, because no new branch is being created (the branch already lives inside the adopted copy); a candidate that fails verification is treated as a first-creation collision and refused with R6; a candidate that verifies but finds **no recorded base** refuses adoption outright (D-A4 — the leftover stays a reported kept copy, CA-9 B, nothing certified clean from the tip); any other session's leftovers are never adopted; a third-party worker stays stopped with its leftover kept and attributable (existing boot rule), a session never re-admitted leaves the leftover as a debt-list item (CA-9 B), and no startup reaper or sweep is added and no new wire field is introduced. Adoption — including source default movement while unbound (C0 → C1) **and** child-branch advance while unbound (C0 → C2: the adopted base stays C0 and the committed change shows, so the copy cannot be disposed as clean) and the foreign-collision negative and the missing-record outcome — is proven by the deterministic interruption test `TestIsolationCrashBeforeBinding`. *(2026-12-23: complete copy with its own `.git` replaces the linked worktree.)*
- **FR-038**: The system MUST NOT lose an accepted message to an isolated helper that reaches a final end. When the helper finishes while a message to it is already accepted, or while a result of its own helper is waiting, the completion step starts its next round at once (`pkg/agent/steer_completion.go::processFinishingItems`, today's behaviour), and the run end step MUST decide removal only **after** that decision: with an accepted late message or a waiting helper result, the copy stays, no copy-removed marker is written, and the next round uses the same copy, so the clean-final refusal never fires on this path. The system MUST write the accepted round's end mark **before** the end-of-copy check. Folder, handed-over branch, `changed`, the all-work-on-branch result and any removal marker MUST be recorded afterward in a **separate later isolation update line of the same run generation**, like the final delivery update; final records MUST NOT change within a round. A gateway stop immediately after the mark leaves the copy kept and named, with no branch or changes claim for that round; only actual later outcomes may be recorded, never a guessed update (2026-12-24). Removal ownership stays with the run end step (FR-025); proven by the named test `TestIsolationAcceptedLateMessageKeepsCopy` (final parallel map item 4). The parent isolation result MUST be its own notice with a fixed message ID per helper session and round, normally sent just before the hand-back. On restart, one recovery pass MUST reuse existing undelivered-message redelivery and its receipt check by that notice ID: an isolation update with no receipt sends the same notice with the same ID; an end mark without an update or receipt sends the exact pending-result text from the notice table with that round's fixed ID; a notice receipt means nothing is sent. Recovery MUST NOT run a new check, hand-over or removal, invent an isolation update, or add a new store. After restart the notice MAY arrive after the hand-back (2026-12-24; planned rows 52–54; D3 rows 32–34).

## Success Criteria

- **SC-001**: Every pre-launch refusal trigger (R1–R7, R9, R10, R11) produces its exact text with no child session and no copy folder; every deferred admission outcome (D-A1…D-A5, immediate and queued) settles the existing session with its exact text, a released slot and truthful notices — dataset D1's refusal rows and dataset D6 green. D-A5 keeps the unsafe copy untouched and names its folder (2026-12-24).
- **SC-002**: Two isolated native helpers on one repository run concurrently, each rooted in its own copy; a third-party pair runs concurrently the same way — working-folder separation, with commit-inside-the-copy proven for each of the three programs (Codex proven live, not assumed); native helpers without isolation run concurrently with no run lock, per the execution matrix.
- **SC-003**: A changed helper's copy survives completion, stop, redirect, resume, retry and a gateway restart, and is reported identically by `status` and `peek` as recorded facts — including across a queued continuation and a partial removal, with recorded values retained across every continuation state (changed-kept survives queue → running → stop → resume until a new completed disposition writes a new value). An ended round without its later isolation update reports its folder only, not a branch or changes result for that round (2026-12-24).
- **SC-004**: A clean helper whose run reaches a final end with nothing still using the copy leaves zero trace: no folder under `children/`, no branch in the repository — the source repository never gains a branch at all — binding cleared, and the removal was a folder delete with no git call. A clean child that is stopped, or whose disposal was deferred (a borrower's surviving processes, a descendant behind a stopped node) or partly failed, keeps its copy — named and reported, per the one removal rule (final end, clean, unused). *(2026-12-23: complete copy with its own `.git` replaces the linked worktree.)*
- **SC-005**: Without the `isolation` field, the regression dataset (D4, 5 rows) is byte-identical to the pre-change behaviour.

---

## Reachability

- **Tool registration**: none — no new tool. The feature is a new optional parameter on the existing `delegate` tool, which is already registered and policy-covered for every agent that may delegate: the global ceiling entry `"delegate": "allow"` in `pkg/config/defaults.go`, the per-agent seeds in `pkg/coreagent/seed.go`, and the ADR-090 role grants in `pkg/coreagent/role_policies_adr090.go`. Tool policies are per tool, not per field, so no policy file changes and the ceiling reconcile (`config.ReconcileToolPolicyCoverage`) is untouched. An agent that may call `delegate` today can ask for isolation once this lands; an agent whose policy denies `delegate` is unchanged.
- **Screen**: none under the default (F1 A). The feature is reachable end to end from chat: an agent's `delegate` call, the refusal or hand-back text in the conversation, and `delegate status`/`peek` on request. A backend-only change with no screen is correct here because the invoking surface is the existing tool; it is not a library-only change.
- **Test plan execution**: RED fails first on **rows 1–54** of the Test Implementation Order — the full revised pack, including the round-3 rows 11–26 and the round-4 rows 27–29 (disposal ownership with stopped borrowers, stop/admission narrow-rule cases, protected-source identity, deferred admission, tool parity with the retention transitions, goal evidence, external commits, the four #1261 oracle rows, restart binding, no-isolation regression, crash recovery with the original-base and foreign-collision cases, and the clean-final refusal on all three revival paths plus the non-isolated revival regression), plus the FR-010 ranking row 30 and the merge-back rows (row 8's flipped merge policy and row 31's guard routes, fail-closed and independent-repo positive, dataset D9), plus the final-map rows 32–35 (respond, waiting redirect, redirect text, accepted late message), plus the complete-copy rows 36–41 (the child cannot touch the source's `.git`; a rigged copy runs nothing; alternates or links refused before the hand-over; the hand-over gated on release; notices name the branch only after the hand-over; Codex's one writable folder), plus rows 42–43 (only base ignore rules count, and any error there keeps the copy; the empty template with no template hooks and LFS pointer files), plus row 44 (unsafe-copy refusal at admission and before every turn, both texts naming the kept folder, including later tampering and safe-copy controls), plus rows 45–46 (every branch/tag/stash/HEAD checked against the saved base without the copy's config, keep-on-error, and the folder-only-work cases covering every ref/HEAD kind and branch-history containment, with no automatic commit), plus row 47 (an untouched copy of a project with an older tag is created without source tags and removed cleanly), plus rows 48–49 (a failed all-work-on-branch comparison records `not checked` and the exact uncertainty sentence; end mark before check, separate later same-generation isolation update, immutable final record, and folder-only reporting across an interrupted end, without stale-result substitution), with row 39's same-copy helpers and post-Stop surviving processes blocking both removal and hand-over, plus rows 50–51 (status and hand-back comparison text produced by the same function without a new wire field; changed copy still in use before the check uses the exact still-in-use sentence, no check or hand-over, folder intact, branch/changes absent with no old-value substitution; post-check clean controls retain `false`), plus rows 52–54 (update-to-notice interruption delivers one fixed-ID notice on restart; a second restart with its receipt sends nothing; end-mark-to-update interruption delivers the exact pending text once; existing redelivery/receipt checks only, no new check/hand-over/store, notice allowed after hand-back) — and on the hands-on rows **H1–H10** (the QA author owns the pack; this spec never edits its assertions); GREEN implements; CHECK audits; the hands-on rows H1–H10 run on the cut commit of the landing branch under the hands-on pipeline, tester and independent validator on separate instances (H9's Docker install and H10's independent installs included — the image and install acceptance is part of the pack, not an extra).

## User-facing documentation

| TODO | UI / behaviour change | User-facing page | Matching update |
|---|---|---|---|
| DOC-001 | `delegate` gains the optional `isolation` parameter; hand-backs and stop notices can name a kept copy folder, and the branch once it has been carried into the repository (the branch-naming rule); copies of Git LFS-tracked files stay pointer files because filters are off — a known limit, stated as a limit, not a feature (2026-12-23) | `docs/agents.md`, section "Workers and delegation" (`docs/reference/built-in-tools.md` is generated from the tool description and gets no hand edit; the `delegate` tool description in `pkg/tools/delegate.go` does not change for the docs) | Written for people, not the full refusal list: what an isolated copy is, when to use it, what happens to the copy at the end (removed when unchanged; kept and named, its branch carried into the project, when changed; nothing merged or committed automatically), which projects are not supported yet (shallow and partial clones first), what to do if the copy is called unsafe, and the Git LFS pointer-file limit. The exact sentences stay in this spec (2026-12-24) |
| DOC-002 | An isolated child writes only inside its own copy, whose `.git` sits inside it; the source repository's `.git` stays closed (2026-12-23 — the earlier one-grant rule and its shared-`.git` consequence are withdrawn); git-guard behaviour after founder Q4 (the guard protects only the evidence repository; a kept branch is merged with ordinary git in the project by the parent agent or a person; no merge step, no approval card) | `docs/security.md` | Document the closed-source-`.git` rule, the refusal of an unsafe copy at admission and before every turn (the copy stays and both sentences name the folder; this is not a new third-party confiner), the merge-back rule for copies of projects under `work/` (merge the branch in the project; don't run git in the helper's folder; the branch is named only after it was carried into the repository), and the guard's route-following and fail-closed behaviour |
| DOC-003 | The release image now ships git | `docs/docker.md` | One line: the image includes git and why (isolated helper copies) |

No other user-visible behaviour changes; `docs/tasks.md` and the delegation pages need no update under the default (F1 A). If F1 answers B or C, DOC-001 grows the screen description and a frontend lane opens (see the F1 section).

## Traceability Matrix

| Requirement | User Story | BDD Scenario(s) | Test Name(s) | Documentation TODO(s) |
|---|---|---|---|---|
| FR-001 | US-5 | isolation on a non-run action is schema-rejected | delegate_run_isolation_contract | DOC-001 |
| FR-002 | US-3 | Status and peek report a kept copy | delegate_run_isolation_contract; isolation_lifecycle | DOC-001 |
| FR-003 | US-5 | Default path unchanged…; Turns without isolation keep today's resolution | external default-path row of isolation_e2e_native_and_3p; TestTurnRoot_NoIsolation_PreservesExistingResolution; dataset D4 | DOC-001 |
| FR-004 | US-4 | Absolute repo path…; Repo path that escapes…; Path inside the copies folder…; Not-a-repository…; Repository whose git data is outside the workspace refused; A project with an unsupported git storage option is refused at the delegate call (SHA-256, partial clone, normal-project control); Repository without commits refused; Existing branch name refused; Omnipus's own record area refused as source; A symlink alias onto the record repository is refused; An independent project cloned under work/ is a valid source | delegate_run_isolation_refusals; TestIsolationProtectedSourceRefused | DOC-001 |
| FR-005 | US-4 | Missing git refused with the S5 text… | delegate_run_isolation_refusals | DOC-001 |
| FR-006 | US-4 | Re-isolation from an isolated child refused | delegate_run_isolation_refusals | DOC-001 |
| FR-007 | US-1 | Isolated helper works in its own copy… | isolation_turn_root | DOC-002 |
| FR-008 | US-1 | Isolated helper works in its own copy… (full history, own `.git`); Base is the cached remote default…; Child commits inside its copy; The child cannot change the source's .git; The copy is created from an empty template; An unchanged copy is removed even when the project has an older tag (no source tags copied) | isolation_branch_and_base; isolation_turn_root; TestIsolationChildCannotTouchSourceGit; TestCopyCreatedWithEmptyTemplate; TestIsolationCopyExcludesSourceTags | DOC-001 |
| FR-009 | US-6 | A queued isolated child creates no copy; Copy creation failure settles the session at admission; A crash recovery keeps the original base; A foreign branch with the recovery name is refused (three admission cases: first creation, continuation, recovery) | isolation_lifecycle; TestIsolationDeferredAdmission; TestIsolationCrashBeforeBinding | none — server bookkeeping, no user-facing effect |
| FR-010 | US-1 | Isolated helper works in its own copy…; Child commits inside its copy | isolation_turn_root; TestIsolationTurnRootOverrideRanking (override ranking); H11 | DOC-001 |
| FR-011 | US-1; US-4 | Child commits inside its copy; The child cannot change the source's .git; Codex works in one writable folder; An unsafe copy is refused at admission and before every turn | isolation_turn_root; TestIsolationChildCannotTouchSourceGit; TestCodexOneWritableFolder; TestIsolationUnsafeCopyRefusedAtAdmissionAndEveryTurn; security review receipt; H11 | DOC-002 |
| FR-012 | US-2 | Clean helper's copy… (folder delete, no git call); An unchanged copy is removed even when the project has an older tag; Every branch, tag, stash and HEAD is checked against the saved base; A rigged copy runs nothing…; Alternates or links…; The hand-over waits until every process is gone; Final end with a live background writer…; Ignore rules the helper added don't count | isolation_clean_vs_changed; TestIsolationCopyExcludesSourceTags; TestIsolationCheckAllCommitRefs; TestEngineOpsRiggedCopyRunsNothing; TestPrefetchIntegrityRefusesAlternatesAndLinks; TestTakeoverFetchGatedOnRelease; TestCheckUsesBaseIgnoreRules; TestIsolationEndMarkBeforeDisposition; TestIsolationStillInUseSkipsCheck | DOC-001 |
| FR-013 | US-3 | Status and hand-back share the comparison-outcome text; Changed helper's copy is kept and named… (merge sentence, branch named after the hand-over); The hand-back warns only about work outside the taken-over branch (all branch/tag/stash/HEAD kinds; older in-history tag control; eight completed-comparison cases; no automatic commit); A failed all-work-on-branch check records not checked; Notices name the branch only after the hand-over | isolation_clean_vs_changed; TestIsolationHandbackFolderOnlyWork; TestIsolationAllWorkOnBranchNotChecked; TestNoticesNameBranchOnlyAfterFetch; TestIsolationStatusComparisonTextParity (Status and hand-back share the comparison-outcome text) | DOC-001 |
| FR-014 | US-3 | A still-running process leaves the changed copy unchecked (D3 row 31; completed-clean control retains false); Status and peek report a kept copy; Resume of a stopped child queues and reuses its copy; A removal that fails partway keeps what remains named; Status reports recorded facts, not a live disk probe; Recorded disposition values survive continuation; A gateway stop after the end mark leaves no isolation result; Notices name the branch only after the hand-over; A partial survivor without its checkout is refused truthfully | isolation_lifecycle; TestDelegateIsolationToolParity (retention transitions + survivor); TestIsolationEndMarkBeforeDisposition; TestNoticesNameBranchOnlyAfterFetch; TestIsolationStillInUseSkipsCheck | DOC-001 |
| FR-015 | US-6 | Stop never removes a child's copy; stop_all keeps every…; Redirect and resume reuse the same copy; A Stop after the binding keeps the copy; Resume of a stopped child queues and reuses its copy; Resume after a clean final end is refused (outline: done, failed); A cleanly-finished child refuses every revival (outline: resume → C-1, steer → C-2, person message → C-3, respond → C-2 with respond prefix, waiting redirect → undelivered report); Redirect of a cleanly-finished child returns the final-end text; Chat redirect and task-run end input are unchanged; Non-isolated revival is unchanged; A partial survivor without its checkout is refused truthfully | TestIsolationStopKeepsCopy; TestIsolationResumeAfterCleanRemoval; TestIsolationCleanFinalRefusesSteer; TestIsolationCleanFinalRefusesInboundRevival; TestIsolationCleanFinalRefusesRespond; TestIsolationCleanFinalRefusesWaitingRedirect; TestIsolationCleanFinalRedirectText; TestRevivalRegressionNonIsolatedUnchanged; isolation_lifecycle | DOC-001 (all revival refusal texts, incl. respond and redirect, + S-1) |
| FR-016 | US-6 | Retry of an isolated child starts fresh | isolation_lifecycle | DOC-001 |
| FR-017 | US-1 | Third-party helper starts in the copy…; Two isolated helpers…; A third-party helper commits inside its copy; Codex works in one writable folder | external_isolation_lock; TestExternalCommitInCopy; TestCodexOneWritableFolder | DOC-001 |
| FR-018 | US-4 | Copy creation failure settles the session at admission (no shared-folder degrade on any failure) | TestIsolationDeferredAdmission; isolation_turn_root | none — internal design rule, no user-facing effect |
| FR-019 | US-8 | Release image contains git | image build check (CI); H9 | DOC-003 |
| FR-020 | US-3 | Parent merges its helper branch in a project repository under work/; The evidence-repository guard follows every route to its target; datasets D9 rows 1–8 | gitguard_merge_policy; gitguard_evidence_repo_routes; H7 | DOC-002 |
| FR-021 | US-7 | Isolated sibling installs are separate… | environment_setup_isolated_repro; H10 | none — defect-fix verification, no doc change |
| FR-022 | US-6 | Retry of an isolated child starts fresh (fresh-copy rule); A retry keeps the starter kind of the run it retries | isolation_lifecycle; TestRetry1261_MemberRetryKeepsDelegationBudget; TestRetry1261_ReassignmentAuthorityAndAttendance; TestRetry1261_SelfTaskRetryKeepsExemption; TestRetry1261_PersonStartedRetryIsPersonStart | none — #1261 gap fix, no doc change |
| FR-023 | US-5 | isolation on a non-run action is schema-rejected | delegate_run_isolation_contract | none — refusal of an unsupported shape, covered by DOC-001's parameter row |
| FR-024 | US-3 | Changed helper's copy… (check cannot decide); Every branch, tag, stash and HEAD is checked against the saved base (read error keeps the copy) | isolation_clean_vs_changed; TestIsolationCheckAllCommitRefs | none — rare-failure reporting, covered by DOC-001's hand-back row |
| FR-025 | US-3 | Final end with a live background writer…; A running inheriting helper…; A stopped borrower's background writer keeps the copy; A live descendant behind a stopped borrower keeps the copy; The hand-over waits until every process is gone; Clean helper's copy…; D3 row 30 (same-copy helpers/processes after Stop block both hand-over and removal) | TestIsolationDisposalOwnership (incl. the stopped-borrower and stopped-intermediate cases); TestTakeoverFetchGatedOnRelease (changed and clean variants); TestIsolationStillInUseSkipsCheck (D3 row 31; exact still-in-use text) | DOC-001 (kept/removed/deferred lines) |
| FR-026 | US-3 | Steering before the completion decision…; A replaced execution cannot dispose… | TestIsolationDisposalOwnership | none — internal disposal ordering, covered by DOC-001's hand-back row |
| FR-027 | US-3 | Final end with a live background writer… (deferred line); A removal that fails partway keeps what remains named; A stopped borrower's background writer keeps the copy; A still-running process leaves the changed copy unchecked; datasets D3 rows 10, 13–14, 30–31 | TestIsolationDisposalOwnership; TestTakeoverFetchGatedOnRelease; TestIsolationStillInUseSkipsCheck | DOC-001 |
| FR-028 | US-4 | Omnipus's own record area refused as source; A symlink alias onto the record repository is refused; An independent project cloned under work/ is a valid source | TestIsolationProtectedSourceRefused | DOC-002 |
| FR-029 | US-3; US-4 | Engine git operations run without repository-supplied callbacks; Every branch, tag, stash and HEAD is checked against the saved base (no copy-config read); A rigged copy runs nothing during Omnipus's check, hand-over and removal; Alternates or links in the copy are refused before the hand-over; An unsafe copy is refused at admission and before every turn | TestEngineGit_NoRepositoryCallbacks; TestIsolationCheckAllCommitRefs; TestEngineOpsRiggedCopyRunsNothing; TestPrefetchIntegrityRefusesAlternatesAndLinks; TestIsolationUnsafeCopyRefusedAtAdmissionAndEveryTurn; dataset D10 | DOC-002 |
| FR-030 | US-4 | Queued isolated child fails visibly at admission; Repository changed while queued…; Copy creation failure settles the session at admission; Stop during copy creation settles the attempt (two fixed texts); A Stop after the binding keeps the copy; Admission failing after creation removes only its own commit-free copy; the D-A1 reason list with its two endings; An unsafe copy is refused at admission and before every turn (D-A5 keeps the copy) | TestIsolationDeferredAdmission; TestIsolationStopDuringCreation; TestIsolationAdmissionFailureRollback; TestIsolationStopKeepsCopy; TestIsolationUnsafeCopyRefusedAtAdmissionAndEveryTurn | DOC-001 (deferred-failure lines) |
| FR-031 | US-3 | Status and peek report a kept copy; isolation on a non-run action is schema-rejected; Resume of a stopped child queues and reuses its copy; A removal that fails partway keeps what remains named; Status reports recorded facts, not a live disk probe; Recorded disposition values survive continuation; A gateway stop after the end mark leaves no isolation result; Notices name the branch only after the hand-over; A partial survivor without its checkout is refused truthfully | TestDelegateIsolationToolParity (both surfaces, full transition set); TestIsolationEndMarkBeforeDisposition; TestNoticesNameBranchOnlyAfterFetch; TestIsolationStatusComparisonTextParity; TestIsolationStillInUseSkipsCheck | DOC-001 |
| FR-032 | US-7 | Goal evidence reads the isolated copy | TestGoalEvidenceReadsIsolatedCopy | DOC-001 |
| FR-033 | US-1 | Third-party helper starts in the copy…; A third-party helper commits inside its copy; Codex works in one writable folder; Two isolated helpers…; Default path unchanged without the field (execution matrix) | TestExternalCommitInCopy; TestCodexOneWritableFolder; external_isolation_lock | DOC-002 (separation-not-boundary wording) |
| FR-034 | US-6 | A retry keeps the starter kind of the run it retries (four examples with concrete oracles, dataset D7 — fixtures drive the real pickup seams: `applyReassignment`, `authorizeInitiatedRunFor`, `dispatchReadyMembers`/`automaticInitiator`, `retryAuthority`/`consumeTaskAttempt`) | TestRetry1261_MemberRetryKeepsDelegationBudget; TestRetry1261_ReassignmentAuthorityAndAttendance; TestRetry1261_SelfTaskRetryKeepsExemption; TestRetry1261_PersonStartedRetryIsPersonStart (all-four security recheck) | none — authority fix, no user-visible surface beyond retry messages already documented |
| FR-035 | US-5 | Turns without isolation keep today's resolution | TestTurnRoot_NoIsolation_PreservesExistingResolution | none — invisible-by-design regression guarantee |
| FR-036 | US-6 | A gateway restart keeps the binding and the copy; A gateway stop after the end mark leaves no isolation result; A removal that fails partway keeps what remains named; A crash recovery keeps the original base; Restart delivers the recorded isolation notice once; A notice receipt prevents duplicate delivery on a second restart; Restart delivers the pending isolation notice once; datasets D3 rows 10–12/29/32–34, D6 row 7 | TestIsolationRestartBinding; TestIsolationEndMarkBeforeDisposition; TestIsolationDisposalOwnership; TestIsolationCrashBeforeBinding (recovered base from the creation record); TestIsolationNoticeRestartDelivery; TestIsolationNoticeReceiptSuppressesSecondRestart; TestIsolationPendingNoticeRestartDelivery | DOC-001 |
| FR-038 | US-6 | Accepted late message keeps the copy and starts the next round; A gateway stop after the end mark leaves no isolation result (end mark before check, separate later isolation update, final record immutable within the round) | TestIsolationAcceptedLateMessageKeepsCopy; TestIsolationEndMarkBeforeDisposition; TestIsolationNoticeRestartDelivery; TestIsolationNoticeReceiptSuppressesSecondRestart; TestIsolationPendingNoticeRestartDelivery | DOC-001 (fixed-ID isolation notice and restart delivery, including pending outcome) |
| FR-037 | US-6 | A crash between copy creation and the binding write (outline, native row); A crash recovery keeps the original base; A recovery candidate without a recorded base is not adopted; A foreign branch with the recovery name is refused; datasets D6 rows 7–9 | TestIsolationCrashBeforeBinding | DOC-001 (crash-leftover wording) |

**Completeness check**: every FR-001…FR-038 appears; every BDD scenario and every scenario-outline example set appears at least once; every behaviour change traces to DOC-001/002/003 or carries an explicit reason why no documentation update applies. (Grill round 1's MAJ-007 gaps — the unborn-repository and branch-collision matrix references, the Docker and install hands-on rows, and the restart row — are closed in FR-004, FR-019, FR-021 and FR-036 above; grill round 2's findings are closed in round 3 — see the Changes in round 3 table; grill round 3's findings are closed in round 4 — see the Changes in round 4 table, notably FR-009, FR-014, FR-015, FR-031, FR-034, FR-036 and FR-037 above.)

---

## Parallel map input

Map: omnipus-coordination: `decisions/2026-12-23-ca-1979-parallel-map.md`

The Chief Architect's final parallel map of 23 Dec 2026 replaces this section: it sets the lanes and file owners (B1 core and contract owner, B2 access and external programs, B3 continuing and #1261, T tests), the order and the overlap rules, and it governs every lane's start.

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

The round also checked the one case the "final end, clean" rule does not decide by itself — a clean final end whose removal had to be deferred because a borrower was still using the copy. It stays inside the ruled framework: the copy remains as a kept, reported copy with no automatic retry, exactly like any other kept copy (no timer, debt list, CA-9 B) — FR-027. No further question is raised. (Round 3 extended this per the round-2 review: the borrower check covers a borrower that received a Stop and its descendants — FR-025.)

Two defensive additions round 2 made beyond the CA's original ruled lists: the source-eligibility refusal (R9 / FR-028) and the engine-callback requirement (FR-029, alongside S6's source-`.git` boundary; the old grant was withdrawn on 2026-12-23). The source rule was **ruled by the CA on 18 Dec 2026, 15:27Z (Q2)** and is applied as ruled; FR-029 stands for the CA's confirmation at the spec check.

Standing CA confirmations at the spec check (unchanged): field names `isolation_path` / `isolation_branch` / `isolation_changed`; branch name `worktree-<child-session-id>`.

## CA rulings of 15:27Z on the grill round 2 questions

Grill round 2 left three points that only the CA could settle. All three were ruled on 18 Dec 2026, 15:27Z (#cross-team 1583504597568458865) and are applied in round 3 — no open question remains:

| Question | Ruling (CA 15:27Z) | Applied at |
|---|---|---|
| Q1 — resume after a FINAL clean removal | **Option A.** Resume of a child whose copy was removed at a clean final end is refused with a fixed text; a clean final end is final; continuing means a new child; no re-creation. The exact text is C-1 (Contract Changes) | FR-015; US-6 AS5; scenarios "Resume after a clean final end is refused" (outline done/failed); dataset D8 rows 1–2; test row 26 |
| Q2 — the protected-source rule vs project repos under `work/` | **Option A.** Refuse only the engine's own record (evidence) repository; separate project repositories under `work/` are allowed. Compare after resolving the real path: the repository top level **and** its git common dir, symlinks followed. A name or prefix match is not enough. A symlink inside `work/` pointing at the record repository must be refused (named test). The build security review (Sonnet, R9) covers it later | FR-028; refusal R9 (rewritten; order R1→R2→R3→R9→R4→R5→R6→R7); Security item 4; scenarios (three, incl. the symlink alias); dataset D1 rows 13/15/16/22/23; test row 13 |
| Q3 — who removes a half-made copy when admission fails or a Stop lands during creation | **Option A, narrowly.** The admission step removes only the copy it made in this same admission, with no commits on it. Anything else stays a reported kept copy (CA-9 B). One test each: a Stop during creation, and admission failing after creation | The narrow admission-disposal rule (Deferred admission outcomes); FR-030; Qualitative Prohibitions; scenarios "Stop during copy creation settles the attempt", "A Stop after the binding keeps the copy", "Admission failing after creation removes only its own commit-free copy"; dataset D6 rows 4–6; test rows 23–24 (the CA's two named cases) |

## Assumptions

- The baseline for all code work is the release head **after #2181 lands** (founder order, 10 Dec); this spec's code facts were verified on `845209d6597f`, and where #2181 changed a named file, B1 rebases on the landed version. The refusal texts and field shapes do not depend on which #2181 commit is the base.
- The lane start order is binding: #2181 lands first and no lane starts early — there is no early-start exception for B2 or any other lane (grill round 1, MAJ-008); the Chief Architect's final map governs.
- The CA pre-ruling of 18 Dec 2026, 14:53Z (Stop keeps the copy; removal only at a clean final end; the run end step owns removal), the CA rulings of 18 Dec 2026, 15:27Z (Q1 continuation refusal, Q2 identity-based source refusal, Q3 narrow admission disposal — see "CA rulings of 15:27Z on the grill round 2 questions"), the CA ruling of 18 Dec 2026, 15:57Z (R3-MAJ-001: the clean-final refusal at the shared boundary covers every revival path — see "Clarifications", grill round 3; the boundary is `reviveStoppedSessionWith` since the final parallel map of 23 Dec 2026), and the CA addition of 18 Dec 2026, 16:25Z (the original-base record lives in the existing session record the creation step already writes — no new file, no new git ref — see "Clarifications", fix round 4) are treated as binding for this spec, like the CA-1…CA-10 answers.
- The branch name `worktree-<child-session-id>` and the field names `isolation_path` / `isolation_branch` / `isolation_changed` are this spec's proposals; the CA confirms or renames them at the spec check (declared in Ambiguity Warnings, not left open).
- "Cached `origin/HEAD`" means the repository's existing remote-tracking state on disk, read without any network call (CA-7 A).
- Sections removed with reasons: UI Screens and States, Accessibility and Keyboard, Design-System Components — no UI surface under the default F1 A. Ambiguity Warnings is kept and answers "none" with its reason.
- GitNexus was unavailable in this session; the Existing Codebase Context impact rows are Inferred from a Grep caller sweep on `845209d6597f` (declared where the rules require it).

## Clarifications

### 2026-12-10 (binding, from the CA rulings and the founder's answers)

- Q: Where does the copy live? → A: Outside `work/`, at `workspaces/<ws>/children/<child-session>/`; the copy's place needs no git-guard change (CA-2 A). The guard is narrowed only by founder Q4 (21 Dec 2026), as FR-020 states.
- Q: What exactly moves over the wire? → A: `isolation: { repo }` on the run action; three kept-copy fields on status/peek; nothing on the session wire record (CA-1/CA-3/CA-5/CA-6).
- Q: Fetch for the base? → A: No. Cached `origin/HEAD`, else local HEAD; the hand-back names the base commit (CA-7 A).
- Q: Claude Code extras (lock, `.worktreeinclude`, redirection checks)? → A: None of them (CA-8).
- Q: Start-up reaper? → A: None; leftovers go on the debt list (CA-9 B).
- Q: Third-party lock key? → A: The resolved work folder, which becomes the copy (CA-10 A).
- Q: git in the image? → A: Yes (founder FQ-1979-1 B); Team B owns it inside this epic (S4).
- Q: Third-party helpers? → A: They get the copy too — "like worktrees in Claude Code" (founder FQ-1979-2/3); ADR-032 decision 1 gets a dated correction (S7).
- Q: Isolation mandatory? → A: Optional per call, parent decides, default unchanged (founder, 19:30:16Z; S1).
- Q: Who merges a kept branch? → **Settled by founder Q4 (21 Dec 2026), superseding the 10 Dec answer below:** Omnipus builds no merge step and no approval card; a kept helper branch is merged with ordinary git commands in the project repository, by the parent agent or a person, as in Claude Code; the git-evidence guard protects only Omnipus's own evidence repository (merge-back, Security and User Promises item 3, FR-020). *(Earlier answer, 10 Dec: a person, outside Omnipus's agent sandbox; an agent cannot merge a repository under `work/` with the guard as it is; no guard change is proposed.)*

### 2026-12-18 (this spec)

- Q: Exact refusal texts beyond the S5 binding one? → A: Written in the Contract Changes table from the CA's refusal list, in omnipus-voice register, in the established `delegate: refused — …` shape of `pkg/tools/delegate_run.go`.
- Q: Names for the status/peek fields and the branch? → A: Proposed here (`isolation_path` / `isolation_branch` / `isolation_changed`; `worktree-<child-session-id>`); CA confirms at the spec check.
- Q: F1 / F3? → A: Unanswered founder questions, each with its own section; the spec is complete under both defaults (no screen, no sweep).
- Q: Clean Stop versus same-copy resume; who removes a copy? → A: CA pre-ruling, 14:53Z — a Stop never removes a copy, resume reuses it, removal happens only at a final end with no changes, and the run end step owns removal (FR-012, FR-015, FR-025…FR-027; section "Open questions after grill round 1").
- Q: Grill round 1's 13 findings? → A: All addressed in that round — fixed in the spec or answered by the pre-ruling (section "Open questions after grill round 1").

### 2026-12-18 (grill round 2 — CA rulings, 15:27Z, #cross-team 1583504597568458865)

- Q: Can a session whose copy was removed at a clean final end be resumed? → A: Ruled (Q1, option A): refused with the exact C-1 text; a clean final end is final; continuing means a new child; no re-creation (FR-015, US-6 AS5, dataset D8).
- Q: Does the protected-source rule refuse ordinary project repositories under `work/`? → A: Ruled (Q2, option A): only the engine's own record repository is refused, decided by resolved real paths — repository top level and git common dir, symlinks followed; a name or prefix match is not enough; the `work/` symlink alias onto it is refused (named test); separate project repositories under `work/` stay valid sources (FR-028, refusal R9, dataset D1 rows 22–23).
- Q: Who removes a half-made copy when admission fails or a Stop lands during creation? → A: Ruled (Q3, option A, narrowly): the admission step removes only the copy it made in this same admission, with no commits on it; anything else stays a reported kept copy (CA-9 B); one named test for each case (rows 23–24).
- Q: Grill round 2's 9 surviving findings? → A: All addressed in round 3 — six fixed in the spec, three settled by the 15:27Z rulings and applied; none remains an open question (Changes in round 3; "CA rulings of 15:27Z on the grill round 2 questions").

### 2026-12-18 (grill round 3 — CA ruling, 15:57Z, #cross-team 1583513676898500619)

- Q: Does the clean-final refusal cover only `delegate resume`? → A: Ruled (R3-MAJ-001, option A): the rule lives at the one shared continuation boundary, `pkg/agent/steering.go::ReviveStoppedSession` — a cleanly-finished isolated child whose copy was removed refuses **every** revival: `delegate resume` keeps the exact C-1 text, `delegate steer` returns the exact C-2 text, a person's direct message gets the exact C-3 chat line; non-isolated revival is unchanged. The run end step writes the server-side copy-removed marker with the record it already writes (no new wire field). One test per path plus the non-isolated revival regression (rows 27–29); the affected paths join B1's map input (FR-015, Contract Changes, dataset D8). *(The point moved one level deeper to `reviveStoppedSessionWith` on 23 Dec 2026 — see below.)*

### 2026-12-23 (design change — a complete copy replaces the linked worktree)

The linked git worktree is dropped; the copy is now a complete copy with its own `.git`. Applied throughout (FR-008, FR-011, FR-012, FR-013, FR-029, S6, and every place that assumed the linked worktree):

- Q: How is the copy created? → A: `git init` in the copy folder, then the base setup of the recorded base commit from the source's objects — full ancestry, no shallow cutoff — on branch `worktree-<child-session-id>`; no hardlinks, no `--shared`, no alternates; the source's `origin` URL and user name/email are copied into the copy. Creation runs outside the app-wide admission lock and is cancellable by Stop (already ruled); a large repository costs about 24 s and about 657 MB per copy, one branch (measured on the Omnipus repository itself). The source project's tags are not copied (2026-12-24; test row 47; dataset D3 row 25). Full history is required because helpers need `git log`, `git blame` and merging against older commits; a disk-full creation failure shows git's own message under D-A2.
- Q: Where does the helper commit? → A: Inside its own folder, which the sandbox already covers. The source's `.git` stays closed — the one-`.git` grant (S6, FR-011) is withdrawn, and with it the shared-`.git` known consequence.
- Q: How does changed work reach the project? → A: At a changed final end, only after every process of the helper is gone (owner, inheritors, background runs), Omnipus hands over only the branch `worktree-<child-session-id>` from the copy into the source; the parent and person merge it as planned (founder Q4 unchanged).
- Q: How is changed-or-not decided? → A: Compare the tip with the base; check the files with the source's git data and a private index, `--ignore-submodules=all`; a nested repository counts as changed, so the copy stays. Added 2026-12-24: any branch, tag, stash or HEAD pointing to a commit other than the saved base also counts as CHANGED, even after a switch back; these reads never use the copy's config, and any error keeps the copy with a visible check failure (FR-012; test row 45; dataset D3 rows 17–21). Added 2026-12-24: creation, the end-of-copy check and the hand-over run with an empty git folder of Omnipus; the end check reads the project's stored commits and uses a private index; no setting of the copy is read, and from the project creation only looks up the `origin` address and the author name and email, while the person's global ignore file is also read (FR-012; FR-029).
- Q: How is a clean copy removed? → A: Delete the folder — no git call. Omnipus's own deletion limits (architect addition): only its own folder under `children/<child-session-id>/`, only when clean or part of the same attempt, never through a link (FR-012).
- Q: What does the kept-copy notice say? → A: `Please merge the branch in the project; don't run git in the helper's folder.` The branch-naming rule (architect addition, applied to the stop notice, the `status` clause and the `delegate` tool description as well): before the hand-over name only the folder; after a successful hand-over, folder and branch; a failed hand-over names the folder and the reason. Added 2026-12-24: after a successful hand-over and completed all-work-on-branch comparison, insert exactly `Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch.` before the merge sentence when there are uncommitted files, or any branch, tag, stash or HEAD holds a commit not contained in the handed-over branch; omit it when there are no uncommitted files and all such commits are in that branch's history — an older tag already in that history does not trigger it. No automatic commit (FR-013; test row 46; dataset D3 rows 17–20, 22–24, 26–27).
- Q: What protects the engine from a rigged copy? → A: No Omnipus git call reads the copy's config; before the hand-over the copy's `.git` must be a plain folder with no `objects/info/alternates` and no links inside `objects/`, otherwise no hand-over, the copy is kept, and the notice says so honestly.
- Q: How is the evidence repository recognised now? → A: By file identity, compared directly with `<workspace>/work/.git` (FR-028, FR-020).
- Q: God Mode? → A: A test decides whether an isolated helper's shell can use its own copy; a fix, if needed, is decided later.
- Q: Third-party programs? → A: Claude Code and OpenCode have no per-helper sandbox of their own (same as today); Codex has one writable folder, the copy's own `.git` inside it.
- Q: What did CA-7 A's no-fetch rule become? → A: Its egress rule stands — no network fetch, ever; the only transfers in this design are local, between the source repository and the copy.
- Q: Which D-A1 endings apply? → A: Revised 2026-12-24: nine reasons end with `Nothing was delegated. Fix this first, or delegate without isolation.` — not a git repository, no commits yet, Omnipus's own record-keeping area, branch already exists, git not installed, the delegating session works in an isolated copy, inside the isolated-copies folder, the path names no folder inside the workspace, or the helper's agent is no longer a workspace member. The remaining five reasons keep `Nothing was delegated; delegate again.` (the full list with its endings is in the Deferred admission outcomes section). Added later on 2026-12-24: two more fix-first reasons — its git data is outside this workspace, and it uses a git storage option isolated copies do not support yet — so eleven reasons are fix-first and test row 15 asserts all 16. Added later again on 2026-12-24: one more fix-first reason — a folder it cannot take over as its isolated copy is already at the copy path — and one more delegate-again reason — it could not be checked against Omnipus's own record-keeping area — so twelve reasons are fix-first, six are delegate-again, and test row 15 asserts all 18. Stop during creation has two fixed texts (same section).
- Q: Do ignore rules the helper added count? → A: No (architect addition, same day): only ignore rules present at the base commit keep a file from counting as a change; a rule the helper added never hides a change, and any error in that check keeps the copy (FR-012; scenario "Ignore rules the helper added don't count"; test row 42; dataset D3 rows 15–16).
- Q: Does the copy inherit hooks or run Git LFS filters at creation? → A: No (architect addition, same day): the init runs with the empty template, so no hook from the person's template folder lands in the copy; Git LFS filters stay off, so LFS-tracked files remain pointer files — a known limit for the docs, not a feature. This does not withdraw copying the source's `origin` URL and user name/email (FR-008; DOC-001; test row 43).
- Q: When is the `isolation_branch` field present? → A: Only after the branch is in the project — a successful hand-over recorded at the disposition (architect addition, same day); absent in every state before that, on both `status` and `peek` (contract YAML; presence table; FR-014).

### 2026-12-23 (final parallel map, Chief Architect — omnipus-coordination: `decisions/2026-12-23-ca-1979-parallel-map.md`, section 4)

- Q: Does FR-007 still say the guard is untouched? → A: No. The copy's place needs no guard change; the guard is narrowed only as founder Q4 / FR-020 says (FR-007, Qualitative Prohibitions, Security item 4, the 2026-12-10 answer, Test Hierarchy E2E row).
- Q: Where exactly does the clean-final check sit? → A: In `pkg/agent/steering.go::reviveStoppedSessionWith`, after the record is read and before the instruction is stored; the redirect paths do not go through `ReviveStoppedSession`.
- Q: Which other paths continue a finished helper? → A: `delegate respond` (C-2 text, prefix `delegate: respond:`), the waiting redirect (existing "redirect not delivered" report), `delegate redirect` (C-1 text, prefix `delegate: redirect:`, instead of "Use action=resume"); `/redirect` in the chat and task-run end input are unchanged (one row each).
- Q: What if a message is accepted while the helper finishes? → A: Its next round starts at once in the same copy; the copy is removed only after that decision (FR-038).

### 2026-12-18 (fix round 4 — CA addition, 16:25Z, #cross-team 1583520707365834774)

- Q: Where does the original-base record live? → A: Ruled: in the **record the run already writes** — the existing session record the creation step already writes, as a server-only field written **before** the copy is created and before any child work; **not a new file and not a new git ref**, unless a real reason exists. No real reason was found and none is proposed: the session record already survives the gateway death (it is the same persistence the binding relies on), and the child has no write path to it (FR-037, deferred admission outcomes, dataset D6 row 7).

---

### 2026-12-24 (unsafe-copy checks before every turn)

- Q: Is checking the copy once at admission enough? → A: No. Repeat FR-029's filesystem integrity check at admission and before every requested or inherited isolation turn, including later rounds, resumed or revived turns, and each third-party initial or resumed dispatch. If the copy is unsafe or cannot be checked, refuse the admission or turn, keep the copy untouched and name its folder in the exact admission or turn sentence; no fallback, hand-over, repair or deletion follows (FR-011; S6; D-A5; test row 44; dataset D10).
- Q: Does the check change third-party confinement under ADR-032 — External-Agent Workspace Execution & Identity? → A: No. The #1979 exception to decision 1 changes the working folder for requested or inherited isolation only; no-isolation behaviour, target identity, person presets and the per-path lock are unchanged. The safety gate is an engine entry check, not an added sandbox. Claude Code and OpenCode still have no per-helper sandbox; Codex's own sandbox still depends on the effective person preset, with the copy as its one writable folder. This spec changes references to the ADR, not the ADR file itself (execution matrix; FR-017; FR-033).
- Q: Do the earlier additions still apply? → A: Yes: FR-012 uses only the saved base's ignore rules, and any error in that check keeps the copy; FR-008 uses the empty template and leaves Git LFS files as pointer files with filters off (a documented limit, not a feature); `isolation_branch` is present only after the branch is in the project, retained across continuation from a recorded successful hand-over and never inferred from lifecycle state (FR-014).

### 2026-12-24 (run-end recording and incomplete checks)

- Q: What if it cannot be checked whether all the work is on the handed-over branch? → A: Record the server-only result `not checked`, distinct from `yes` or `no` and from the boolean `isolation_changed`; keep the copy. In the normal warning's place, before the final merge sentence, use exactly `It could not be checked whether all its work is on the branch, so please look in that folder too.` instead of the work-outside-branch sentence. A recorded successful hand-over and decided changed check remain separate facts (FR-013; test row 48; dataset D3 row 28).
- Q: Which run-end record is written first, and what if the gateway stops there? → A: The accepted round's immutable end mark comes before the check. Folder, handed-over branch, `changed`, the all-work-on-branch result and removal marker go in a separate later isolation update line of the same run generation. A gateway stop immediately after the mark leaves the copy kept and named from its binding, with no branch or changes claim for that round; no older round's outcome substitutes for the missing update. Restart invents no result and resumes no disposal automatically; ordinary continuation still retains earlier recorded facts (FR-014; FR-015; FR-031; FR-036; FR-038; test row 49; dataset D3 row 29).
- Q: Do helpers of the helper and processes surviving a Stop still block release? → A: Yes, when using the same copy. If any still runs, there is no removal and no hand-over, and the copy stays and is named. Both the changed-copy hand-over gate and clean-copy removal gate need proof; no process is killed to make either action possible (FR-025; test row 39; dataset D3 row 30).

### 2026-12-24 (status text and an unchecked copy still in use)

- Q: Does the comparison result add a fourth isolation wire field? → A: No. FR-002's three fields stay. The `delegate status` text carries the same exact comparison-outcome sentence as the hand-back, produced by the same text function from the recorded state: work-outside-branch for `no`, not-checked for `not checked`, neither for `yes` (FR-013; planned row 50).
- Q: Does still in use mean checked clean? → A: No. If the copy is still in use before the end-of-copy check, skip that check: folder present and intact, branch absent, `isolation_changed` absent, no older round's values substituted. A completed clean check followed by failed removal or something starting to use the copy afterward is the separate recorded `false` case (presence table; FR-014; FR-025).
- Q: Which message names an unchecked copy still in use? → A: In both hand-back and status use exactly `<helper> finished, but something is still running in its own copy of <repo>. The copy was not checked and nothing was handed over, so its work may be only there: folder <path>.` It replaces the older deferred-removal line for that case only. The changed-copy-plus-running-process dataset row proves the text, absent branch/changes and intact folder; post-check clean controls keep `false` and the existing line (FR-027; planned row 51; D3 row 31).

### 2026-12-24 (restart delivery of the parent isolation notice)

- Q: How does the isolation result reach the parent? → A: As its own notice with a fixed message ID for the helper session and round, normally just before the hand-back, not a second copy appended to it. Initial send and recovery use the same ID and text; after restart the notice may arrive after the hand-back (FR-038).
- Q: What does restart recover? → A: One pass through existing undelivered-message redelivery and its receipt check by the notice ID: update present/no receipt sends the same notice; end mark/no update/no receipt sends the exact pending-result text from the notice table with that round's fixed ID; receipt present sends nothing. A second restart keeps the parent count at one. No new check, hand-over, removal, update or store (FR-036; FR-038; planned rows 52–54; D3 rows 32–34).

### 2026-12-26 (the copy reads the project's history)

- Q: Does each copy duplicate the project's history? → A: No (founder's choice A, 25 Dec 2026). The copy's `objects/info/alternates` holds exactly one line, the project's own objects folder; the copy keeps its new objects itself; Omnipus writes no extra reference into the project (FR-008).
- Q: What may the helper reach in the project? → A: Only that objects folder, read only, no execute, on the ordinary path and in God Mode; the project's settings, hooks, refs and files stay closed, and the folders above it cannot be moved. The read access comes only after the copy check of that turn passed, with the value the check compared (FR-011).
- Q: What is refused? → A: A project with its own alternates (`alternates`) or whose objects folder is a link (`objectslink`) with R11; a path with a line break with R1. Later, any alternates line other than the one Omnipus wrote refuses the copy with `its link to the project's history was changed`; a moved or deleted project gives `Omnipus could not read all of its git data` (FR-029).
- Known limit: A copy uses the project's history. If the project is moved or deleted, or its old commits are removed by force, the copy's history can no longer be read. Its files stay.
- The project's installed programs are not available in the copy; the helper installs its own if it needs them (2026-12-26).

## Appendix: review history

### Changes in round 2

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

### Changes in round 3

Applied from grill-spec round 2 (ChatGPT gpt-6-astra, verdict FAIL / BLOCK, 9 surviving findings: 1 critical, 8 major) and the CA rulings of 15:27Z. The round-2 review is a private artifact and is not quoted, linked from the repository, or committed; its correction themes are applied as neutral requirements below. Round 3 makes no product change.

| Finding | What changed | Where |
|---|---|---|
| CRIT-001 | Copy release is now defined by whether anything still *uses* the copy, not by which sessions are still running: a borrower that received a Stop leaves its background processes alive (that is the existing Stop behaviour, kept unchanged), and live descendants can hide behind a stopped borrower in the delegation tree — both keep the copy. The borrower scenario's "one later check" line is removed; the deferred outcome is a kept, reported copy with no automatic retry (FR-027 holds) | FR-025 (release predicate), FR-027; Machine-Verifiable Constraints → Disposal; scenarios "A running inheriting helper defers the parent's clean removal" (rewritten ending), "A stopped borrower's background writer keeps the copy" (new), "A live descendant behind a stopped borrower keeps the copy" (new); dataset D3 rows 13–14; test row 11 (extended) |
| MAJ-001 | Answered by **CA ruling Q1 (15:27Z, option A)**: resume of a session whose copy was removed at a clean final end is refused with the exact continuation-refusal text C-1; no re-creation, no silent second copy. The reuse promise in FR-015 is narrowed to states where the copy still exists | FR-015 (narrowed) + new C-1 text (Contract Changes); US-6 AS5 (new); Behavioral Contract; scenarios "Resume after a clean final end is refused" (new outline, done/failed) and "Resume of a stopped child queues and reuses its copy" (new); dataset D8 (new); test row 26 (new) |
| MAJ-002 | Copy creation is no longer a pre-launch refusal: the session record exists before admission in both the immediate and the queued path (`pkg/tools/delegate_run.go::launchAndDispatch` launches before dispatching), so a creation failure is always deferred outcome D-A2 on the existing session — immediate caller learns it in the same tool result, the parent of a queued request through the stopped session and `status`; the returned session id is never withdrawn. R8 removed from the refusal table; FR-004, US-4 AS5, the creation-failure BDD, test row 1 and SC-001 reconciled | Refusal table (R8 removed, order R1→R2→R3→R9→R4→R5→R6→R7); Deferred admission outcomes (immediate + queued); FR-004, FR-009, FR-030; US-4 AS5/AS6; scenario "Copy creation failure settles the session at admission" (replaces "Worktree creation failure refuses the whole call"); dataset D6 row 3; test rows 1, 15; SC-001 |
| MAJ-003 | Field presence now follows the durable binding and its recorded disposition — never lifecycle state or a live disk probe: a queued continuation keeps the fields; a partial removal keeps them and names the survivor; a full clean removal clears all three; later external changes (a person deleting the folder) do not change the recorded fields | Contract Changes (YAML descriptions and presence rule rewritten); FR-014, FR-031, FR-036; scenarios "A partial removal keeps the surviving artifact named" and "Status reports recorded facts, not a live disk probe" (new), "Resume of a stopped child queues and reuses its copy" (new); dataset D3 row 10 (aligned), D8; test row 16 (extended) |
| MAJ-005 | The promised execution matrix is actually added (native/external × no-isolation/isolated/inherited); US-5 AS1, its BDD and the Independent Test no longer claim a native per-path lock; the `isolation` YAML description states the inherited-binding qualification and scopes the lock to third-party dispatch; Codex's caveat kept (own sandbox where its effective preset has not disabled it) | API and Data (execution matrix, new); US-5 AS1 + Independent Test; scenario "Default path unchanged without the field" (rewritten); Contract Changes (YAML description); FR-003/FR-033 (already correct, now cross-referenced); dataset D4 row 1 (already correct) |
| MAJ-006 | The retry outline's four examples carry concrete fixtures (starter, initiator, saved allowance, permission edge, reachable person) and two independent oracles each — which action is permitted or refused, and where an approval is asked or that it is refused at once — per the binding B4 rule ("ask only when a person can be reached"); the security recheck now names all four gaps, matching the issue's completion condition | FR-022, FR-034 (all-four recheck); scenario outline "A retry keeps the starter kind of the run it retries" (examples rewritten); dataset D7 (rewritten with per-gap oracles); test rows 19–20 (extended) |
| MAJ-007 | The crash boundary between copy creation and the binding write is defined with deterministic outcomes: a native re-admission adopts the same-session leftover copy and branch (attributable by session id — no sweep, no reaper); a third-party worker stays stopped with the leftover kept and attributable; never-adopted leftovers are a debt-list item. Test-plan execution ranges updated to the full pack (rows 1–26, H1–H10); SC-001/SC-004/SC-005 updated to the revised pack and to the qualified clean-removal rule | FR-036 (extended), FR-037 (new); Edge Cases (crash boundary); Deferred admission outcomes; scenario "A crash between copy creation and the binding write" (new outline); dataset D6 rows 6–7 (new); test rows 25 (new), 21; Reachability; SC-001/004/005 |
| R2-MAJ-001 | Answered by **CA ruling Q2 (15:27Z, option A)**: only the engine's own record repository is refused, decided by resolved real paths — the repository top level **and** its git common directory, symlinks followed; a name or path-prefix match alone never refuses; a separate project repository cloned under `work/` is a valid source (the principal use case, restored); the symlink-alias case is refused and named as a test; the build security review (Sonnet, R9) covers the rule later | FR-028 (rewritten); refusal R9 (rewritten; order fixed so identity is compared after the repository resolves); Security and User Promises item 4; scenarios "Omnipus's own record area refused as source" (rewritten), "An independent project cloned under work/ is a valid source" and "A symlink alias onto the record repository is refused" (new); dataset D1 rows 13/15/16 (reworded) + rows 22–23 (new); test row 13 (extended) |
| R2-MAJ-002 | Answered by **CA ruling Q3 (15:27Z, option A narrowly)**: the admission step removes only the copy it made in this same admission, with no commits on it; anything else stays a reported kept copy (CA-9 B). D-A2/D-A3 and the Stop-during-creation case rewritten to that rule with truthful notices for a failed cleanup; the sole final-end remover is otherwise untouched | Deferred admission outcomes (D-A2, D-A3 rewritten; narrow rule stated with the ruling source); FR-030 (rewritten); Qualitative Prohibitions (Stop line qualified); Behavioral Contract; scenarios "Stop during copy creation" (rewritten) and "Queued isolated child fails visibly at admission" (And line); dataset D6 rows 4–5 (rewritten); test rows 23–24 (new, one per CA-named case) |

### Changes in round 4

Applied from grill-spec round 3 (ChatGPT gpt-6-astra, verdict FAIL / REVISE, 4 surviving findings: 4 major, 0 critical) and the CA ruling of 15:57Z. The round-3 review is a private artifact and is not quoted, linked from the repository, or committed; its corrections are applied as neutral requirements below. Round 4 makes no product change. The three rulings of 15:27Z and their six closures are untouched.

| Finding | What changed | Where |
|---|---|---|
| R3-MAJ-001 | Answered by **CA ruling (15:57Z, option A)**: the clean-final refusal lives at the one shared continuation boundary, `pkg/agent/steering.go::ReviveStoppedSession` — a cleanly-finished isolated child whose copy was removed refuses **every** revival: `delegate resume` keeps the exact C-1 text; `delegate steer` returns the exact C-2 text; a person's direct message gets the exact C-3 chat line; no new execution starts, no copy is re-created, no shared-folder fallback. The run end step writes the server-only copy-removed marker with the record it already writes (no new wire field), so a cleared-binding session stays distinguishable from a never-isolated one. Non-isolated revival is unchanged. One test per path plus the non-isolated revival regression; the affected paths join B1's map input | Contract Changes (C-1 kept; C-2 and C-3 written); FR-015 (extended); Behavioral Contract; symbols table (revival paths); scenario outline "A cleanly-finished child refuses every revival" and scenario "Non-isolated revival is unchanged" (new); dataset D8 rows 6–9 (new); test rows 26–29; Parallel map input (B1) |
| MAJ-003 | Recorded-facts policy made self-consistent: `isolation_changed` records the outcome of the most recent completed end-of-copy check and is **retained across queued/running/stopped/resumed continuation** — it is written only by a new completed disposition and reset only by the full clean removal that clears the binding; "absent" now means "no decided check yet" (first pass, or a check that could not decide), not a lifecycle state. A **survivor record** is distinguished from an **intact resumable checkout**: a partial survivor without its folder is refused truthfully on revival (exact text S-1) — no reuse of a missing checkout, no silent re-creation | Contract Changes (presence rule + table rewritten; S-1 text); FR-014, FR-031; C-1 block's kept-copy paragraph (rewritten); Behavioral Contract; scenarios "Recorded disposition values survive continuation" and "A partial survivor without its checkout is refused truthfully" (new); dataset D3 row 10 (note), D8 rows 3–5 (rewritten); test row 16 (transition cases on both output surfaces) |
| MAJ-006 | The four #1261 fixtures rewritten around the real failure paths (source seams named): gap 1 — the failed run's allowance strictly tighter than the plan's, proven at actual member-retry pickup; gap 2 — distinct reassigner A and assignee B, the A→B edge revoked before pickup, the oracle is **B never starts** (dispatch refusal at the initiator→assignee check, `pkg/agent/loop_delegation_initiated.go::authorizeInitiatedRunFor`), not a later command refusal; gap 3 — the failed self-created task is **retried, that same task** (`pkg/agent/task_run_loop.go::consumeTaskAttempt`), and the retry starts with the exemption intact; the no-reachable-person refusal is asserted separately under B4; gap 4 — the ensuing **automatic retry** of a person-started task (not a manual re-run) despite the creator's revoked edge, with carried person authority and the approval destination asserted independently | Scenario outline examples (rewritten); dataset D7 (rewritten around the four source seams); FR-022, FR-034 (fixture wording); test rows 19–20 (descriptions refined); symbols table (authority seams) |
| MAJ-007 | The admission contract split into three cases — **first creation** (all checks, incl. the branch-collision rule), **continuation of an existing binding** (no copy creation, no collision check), and **recovery of an unbound same-session creation** (path/source/authority checks repeat; the collision rule does not, because no new branch is being created): a verified same-session recovery candidate — folder and branch named with this session's own id, folder checked out on that branch — is adopted, never refused by R6; any other pre-existing branch still refuses with R6. The **recovered base** is defined (superseded in round 5 — see that table): the adopted copy's checked-out commit at adoption (the original admission's C0), never a re-resolution of the repository's default branch; recorded at adoption and governing every later comparison (FR-036) | Refusal R6 (carve-out); Deferred admission outcomes (three-case split); FR-009, FR-036, FR-037; Behavioral Contract (boundary conditions); Edge Cases; scenarios "A crash recovery keeps the original base" and "A foreign branch with the recovery name is refused" (new); crash outline (native row extended); dataset D6 row 7 (extended); test row 25 (C0→C1 movement + foreign-collision negative) |

### Changes in round 5

Applied from the narrow re-check round 4 (2026-12-18): MAJ-003, MAJ-006 and R3-MAJ-001 confirmed closed; MAJ-007 stayed open on one point — the original creation base — fixed below. Plus the CA addition of 18 Dec 2026, 16:25Z (#cross-team 1583520707365834774) on where the base record lives. Everything the re-check closed stays unchanged; the first-creation/continuation/recovery split, the foreign-collision negative, the no-fetch rule, no reaper/sweep and no new wire field are kept as ruled.

| Finding | What changed | Where |
|---|---|---|
| MAJ-007 (remaining original-base point) | The recovered base is no longer read off the checkout at adoption — the checkout tip is mutable (a commit made in the leftover while unbound advances its branch without changing names), so it is never evidence of the original base. The creation step now **records the base before creating any copy and before any child work**: a server-only field of the session record that step already writes, durably persisted — **no new file, no new git ref** (CA addition 16:25Z; no real reason for either was found: the session record already survives the gateway death — it is the same persistence the binding itself relies on — and the child has no write path to it). Recovery reads the base from that record; a candidate that verifies but finds no recorded base **refuses to adopt** (new deferred outcome D-A4): the leftover stays a reported kept copy (CA-9 B), nothing is certified clean from the current tip alone. Test extended: the leftover child branch advances C0 → C2 while unbound, alongside the source-default C0 → C1 move — the recovered base must still be exactly C0, asserted in the binding and hand-back, and the C0→C2 committed work must show as changes so the copy cannot be disposed as clean | Deferred admission outcomes (recovered-base paragraph rewritten; recovery row gains the recorded-base check; new D-A4 row; "in every case"); FR-036, FR-037 (rewritten); Behavioral Contract (recovery boundary); Edge Cases (creation-before-binding death); crash outline (native row); scenarios "A crash recovery keeps the original base" (extended: source C0→C1 **and** child branch C0→C2) and "A recovery candidate without a recorded base is not adopted" (new); dataset D6 rows 7 (extended), 9 (new); test row 25 (extended); Traceability FR-036/FR-037 |

22 Dec 2026: merge-back per founder Q4 (CA text 21 Dec 16:20Z).

### Changes on 23 Dec 2026 (final parallel map)

Applied from the Chief Architect's final parallel map, section 4 (omnipus-coordination: `decisions/2026-12-23-ca-1979-parallel-map.md`). Code facts re-checked on release `cebd684781`. Status set to Approved.

| Map item | What changed | Where |
|---|---|---|
| 1 | The guard sentences agree with founder Q4: the copy's place needs no guard change; the guard is narrowed only as FR-020 says | FR-007; Qualitative Prohibitions (guard line); Security and User Promises item 4; Test Hierarchy E2E row; Clarifications 2026-12-10 (copy place) |
| 2 | The clean-final check moved from `ReviveStoppedSession` to `reviveStoppedSessionWith`, the one body every revival path reaches, after the record is read and before the instruction is stored | ADR line; symbols table; Contract Changes (continuation refusals); US-6 AS5; Behavioral Contract; scenario outline "A cleanly-finished child refuses every revival"; FR-015; test rows 27–28; Assumptions; Clarifications |
| 3 | Missing continuation paths added: `delegate respond` (C-2 text, prefix `delegate: respond:`), the waiting redirect (existing "redirect not delivered" report), `delegate redirect` on a cleanly-finished helper (C-1 text, prefix `delegate: redirect:`, instead of "Use action=resume"); `/redirect` in the chat and task-run end input unchanged | Symbols table; Contract Changes; US-6 AS5; Behavioral Contract; outline examples; scenarios "Redirect of a cleanly-finished child returns the final-end text" and "Chat redirect and task-run end input are unchanged"; dataset D8 rows 10–12; FR-015; test rows 29 (extended), 32–34; Traceability FR-015 |
| 4 | No accepted message is lost: an accepted late message (or a waiting result of the helper's own helper) starts the next round at once in the same copy; the run end step decides removal only after that decision | New FR-038; US-6 AS6; Behavioral Contract; scenario "Accepted late message keeps the copy and starts the next round"; dataset D8 row 13; test row 35; Traceability FR-038 |
| 5 | The "Parallel map input" body replaced by a link to the final map | Parallel map input |

23 Dec 2026: final parallel map corrections (items 1–5), status Approved; architect, Claude Opus 5.5.

23 Dec 2026: the "redirect not delivered" report drops its closing resume advice when the cause is the final-end refusal (Chief Architect, spec check of the corrections); status line written bare.

### Changes on 23 Dec 2026 (complete copy replaces the linked worktree)

Applied from the Chief Architect's design change of 23 Dec 2026 and the architect's four additions of the same day. The linked git worktree is dropped; the copy is a complete copy with its own `.git`. Requirement numbers are unchanged; each changed requirement carries the dated note "(2026-12-23: complete copy with its own `.git` replaces the linked worktree)" or states its own withdrawal inline. Nothing was removed silently: withdrawn rules are stated with their reason.

| Change | What changed | Where |
|---|---|---|
| Creation | `git init` in the copy folder + local fetch of the recorded base commit (full ancestry, no shallow cutoff), branch `worktree-<child-session-id>` inside the copy; no hardlinks/`--shared`/alternates; the source's `origin` URL and user name/email copied in; outside the app-wide admission lock, Stop-cancellable; cost ~24 s and ~657 MB per copy (one branch, Omnipus repository itself); disk-full failure shows git's own message under D-A2 | FR-008 (rewritten, dated note); Overview; contract YAML `isolation` description; US-1 AS1; first BDD scenario; Test Hierarchy Integration row |
| No grant | The one-`.git` grant (and its four-folder narrowing, `worktreeConfig` exclusion) withdrawn — the helper commits inside its own folder; the source's `.git` stays closed; God Mode question deferred to a test; third-party sandbox posture stated | FR-011 (rewritten, dated note); S6 (rewritten); Security items 4–5; symbols table (shell seam row); Non-behaviors; Qualitative Prohibitions |
| End-of-copy flow | Check with the source's git data + private index, `--ignore-submodules=all`, nested repository counts changed; clean → folder delete, no git call, with Omnipus's three deletion limits (own folder only, clean-or-own-attempt only, never through a link); changed → takeover fetch of only the branch, only after the release gate; branch named only after the fetch; failed fetch names folder and reason | FR-012 (rewritten); FR-013 (notice sentence); FR-014 (status-clause rule); FR-015 (survivor wording); hand-back/stop-notice table (rewritten, branch-naming rule); Behavioral Contract flows; Machine-Verifiable Constraints (Branch and base, Disposal, Ordering); scenarios (clean, changed, stop, stop_all) |
| Engine safety | No engine git call reads the copy's config; pre-fetch integrity (plain folder, no `objects/info/alternates`, no links inside `objects/`) else no fetch, copy kept, honest notice; nothing a copy supplies runs during engine operations | FR-029 (rewritten, dated note); Security item 5; Integration Boundaries (git); new scenarios (rigged-copy outline, alternates/links); test rows 14, 37, 38 |
| Identity | Source/evidence repository recognised by file identity, compared directly with `<workspace>/work/.git` | R9; FR-028; Security item 4; symbols table (`repo.go::Open` row) |
| R6 re-pointed | The branch is created inside the copy at admission, so the pre-launch check guards the source, where the takeover later creates the branch; recovery adoption checks the copy's own artifacts; a foreign branch appearing only later surfaces as an honest takeover-fetch refusal | R6; admission-cases table; FR-009; scenario "Existing branch name refused"; scenario "A foreign branch with the recovery name is refused"; datasets D1 row 12, D6 row 8 |
| Partial removal | Two-artifact partial removals are structurally impossible (the branch lives inside the folder); survivor machinery narrowed to a partly-removed folder; scenario renamed | Presence table; S-1 block; FR-015; FR-027; scenarios ("A removal that fails partway keeps what remains named" replaces "A removal that fails partway keeps what remains named"); datasets D3 row 10, D8 row 8; Traceability FR-014/FR-027/FR-031/FR-036 |
| D-A1 endings and stop texts | Full reason list with two endings (fix-first for the four permanent reasons, delegate-again otherwise); two fixed stop-during-creation texts | D-A1 row + new reason table; D-A2 (init/fetch, disk-full); stop-during-creation paragraph; FR-030; scenario "Stop during copy creation…"; datasets D6 rows 3/5; test row 15 |
| Branch naming surfaces | Stop notice, `status` clause, `delegate` tool description follow the branch-naming rule; `status`/`peek` expose the branch only once it is in the project (refined the same day, see the additions row below) | Hand-back/stop-notice section; FR-013, FR-014, FR-031; contract YAML `isolation_branch`/`isolation_changed` descriptions; new scenario "Notices name the branch only after the fetch"; test row 40 |
| Third-party posture | Claude Code and OpenCode have no per-helper sandbox of their own (same as today); Codex's one writable folder is the copy, its own `.git` inside it | Execution matrix; FR-017, FR-033; S6; new scenario "Codex works in one writable folder"; test rows 18, 41 |
| New test rows | 36–41 (child cannot touch the source's `.git`; rigged copy; alternates/links; fetch gated on release; notices name the branch only after the fetch; Codex one folder) | Test Implementation Order; BDD scenarios (six new); Reachability (rows 1–41); Traceability FR-008/FR-011/FR-012/FR-013/FR-014/FR-017/FR-025/FR-029/FR-031/FR-033 |
| Architect additions (later the same day) | FR-012: ignore rules the helper added don't count — only base rules keep a file from counting, any check error keeps the copy; FR-008: the copy is created with the empty template (no template hooks) and LFS filters stay off, so LFS files remain pointer files — a known limit for the docs; `isolation_branch` is present only after the branch is in the project | FR-008, FR-012, FR-014; contract YAML `isolation_branch`; presence table (branch column split out); US-3 AS2; scenarios "Ignore rules the helper added don't count" and "The copy is created from an empty template"; test rows 42–43; datasets D3 rows 5/15/16; DOC-001; Reachability (rows 1–43) |
| History kept | CA-7 A's no-network-fetch rule restated (local fetches only); the shared-`.git`/shared-stash known-consequence note withdrawn with its reason; round-1–5 history tables and quoted CA texts untouched | Clarifications 2026-12-23 (new section); Security (withdrawn note); ADR line (design change appended) |

23 Dec 2026: complete copy with its own `.git` replaces the linked worktree (CA design change; architect additions: full history, deletion limits, D-A1 endings with the full reason list, branch-naming surfaces). Status unchanged (Approved) pending the architect's check of this revision.

25 Dec 2026: hands-on row H11 added and rows H7, H9 and the new-project setup step run with the kernel sandbox on ("Hands-on UAT rows"; Traceability FR-010, FR-011); FR-024 states that crash leftovers are not removed automatically.

26 Dec 2026: the copy reads the project's history through one alternates line instead of duplicating it (founder's choice A); read-only access to the project's objects folder; R11 names `alternates` and `objectslink`; R1 refuses a line break; FR-008, FR-011 and FR-029 amended; known limit and the installed-programs sentence added.
