`Status: In review`

`ADR: none, decisions recorded in the CA rulings listed below` (Binding inputs 1–3: `decisions/2026-12-18-ca-1979-map-answers.md`; the settled list S1–S10 in `PARALLEL-MAP-draft.md` section (a); `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md`; `delegation-2181/1979-DESIGN-QUESTION-2026-12-10.md`.)

# Feature Specification: Delegation — isolated workspace per child (worktree)

**Created**: 2026-12-18
**Input**: GitHub issue #1979 with all comments (`/workspace/logs/1979/issue-1979.txt`); the CA rulings listed in the ADR line above. No interview-me output exists for this lane; the founder's answers of 10 Dec 2026 (FQ-1979-1 B, FQ-1979-2/3 "like worktrees in Claude Code", isolation optional per call) and the Chief Architect's answers of 18 Dec 2026 (CA-1 to CA-10) are the settled decisions this spec writes down. Code facts were verified on release `845209d6597fa7f2dbc2bcf6aa3e1dcafe65f180` (branch `teamb/1979-spec`).
**Epic**: #1979 (Stage: Building; Horizon: Now). Children in scope: #872 (worktree per child), #1050 (environment_setup isolation), #1261 (retry and plan gaps, lane B3 only).
**Riders**: none beyond the epic's own children. The #2181 delegation-control package (B3, B9, B4, B2, B7, #1214, #875) touches the same files but lands first by founder order (10 Dec 2026, 17:20:13Z); it is an overlap, not a rider — see "Parallel map input".
**Agent tool field table**:

| Object | Property | User can set | Agent can set | Reason if different |
|---|---|---|---|---|
| `delegate` call, `action: run` | `isolation.repo` | Indirectly, by asking its agent in chat | Yes — on the run call | None. It is an ordinary tool parameter, like `label` or `snapshot`; there is no separate user screen (F1 is only about *showing* a kept copy) |
| Child session record | Isolation copy bookkeeping (server-only field) | No | No — written by Omnipus at admission | Server bookkeeping, the same class as the existing not-wire-format lifecycle fields (`pkg/session/lifecycle.go::ExecutionID`) |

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
| `pkg/agent/stop_session.go::StopDelegatedTree` / `::StopSession` | Modifies | Stop never deletes a changed copy; a clean copy is removed (D4 table) |
| `pkg/agent/steer_completion.go::completeSteeredTurnDurably` | Modifies | The completion disposition: clean → remove, changed → keep and name |
| `docker/Dockerfile.goreleaser` | Modifies | The release image installs `ca-certificates tzdata fontconfig` — no git today (S4) |

### Impact Assessment

| Symbol Modified | Risk Level | d=1 Dependents | d=2 Dependents |
|---|---|---|---|
| `pkg/agent/workspace_reroot.go::resolveTurnWorkDirAndWorkspaceOrRefuse` | **HIGH** | `pkg/agent/loop_run_turn.go::resolveWorkspaceAndModel` (every native turn), `pkg/agent/external_dispatch.go::runExternalCLISubTurn` (every third-party run) | Every tool that reads `TurnWorkspaceDir`: `pkg/tools/shell.go`, `pkg/tools/filesystem.go`, `pkg/tools/grep.go`, `pkg/tools/send_file.go`, `pkg/tools/web_serve.go`, `pkg/tools/shell_child_path.go`, `pkg/tools/shell_blind_preflight.go`, `pkg/tools/resolvepath.go`, `pkg/tools/environment_setup.go` |

**HIGH risk flagged:** the work-folder resolver roots *every* turn of *every* agent. A wrong change re-roots the whole product. This is why CA-4 A is scoped narrowly: an isolated child's turn root becomes its copy through a session-carried override in that one resolver, exactly like the existing plan-resume override (`WithResumeWorkDirOverride`); turns without isolation keep the current branch untouched. Sign-off on this row is part of the CA's spec check, before GREEN starts.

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
      (the child is still working). true: the check found changes and the
      copy is kept. false: the check found the copy clean; the copy is
      removed, or its removal failed visibly.
```

### Refusal texts (tool error, child not started)

Refusals are checked in this order; the first match fires and the child is never started. `<helper>` resolves to the delegated agent's display name for a native child, and to its CLI program name (`claude-code`, `codex`, `opencode`) for a third-party worker. `<given>`, `<repo>`, `<path>`, `<branch>`, `<reason>` are the actual values.

| # | Trigger | Exact text |
|---|---|---|
| R1 | `repo` is absolute, contains a `..` segment, or resolves (symlinks followed) outside the workspace | `delegate: refused — isolation.repo must be a path relative to the workspace root and name a folder inside it. "<given>" does not.` |
| R2 | The resolved `repo` is not a git repository (missing folder included) | `delegate: refused — "<repo>" is not a git repository, so there are no commits to base a copy on. Initialise or clone the project there first, or delegate without isolation.` |
| R3 | The repository has no commits yet | `delegate: refused — "<repo>" has no commits yet, so a copy has nothing to base on. Make a first commit, or delegate without isolation.` |
| R4 | git is not installed (**S5, verbatim from the CA ruling — not negotiable**) | `<helper> was not started: an isolated copy needs git, which is not installed here.` |
| R5 | The calling session is itself an isolated child (S8: re-isolation refused) | `delegate: refused — this session already works in its own isolated copy (<path>). Its helpers share that copy; ask for isolation only from a session that has none.` |
| R6 | The branch name this copy would use already exists in the repository | `delegate: refused — <repo> already has a branch named <branch>, so a new copy cannot use it. Rename or remove that branch first.` |
| R7 | The resolved `repo` is inside the isolated-copies folder (`children/`) | `delegate: refused — "<repo>" is inside the folder Omnipus keeps isolated copies in. Name a repository you keep yourself.` |
| R8 | `git worktree add` failed | `delegate: refused — the isolated copy of <repo> could not be created: "<git's own output, quoted>". Nothing was started; delegate again without isolation, or fix the repository first.` |

### Hand-back and stop-notice texts

Appended to the child's final hand-back (and to a stop notice when a copy survives a stop), assembled by Omnipus, neutral voice:

| Situation | Exact text |
|---|---|
| Copy kept (changes found) | `<helper> finished in its own copy of <repo>. Its changes are kept, not merged: folder <path>, branch <branch>, based on <repo> at commit <base>. Your own uncommitted edits in <repo> were not part of the copy. Merge the branch when you are ready, or remove the copy afterwards.` |
| Copy removed (clean) | `<helper> left <repo> unchanged, so its isolated copy and branch were removed.` |
| Stop notice, copy kept | `Its isolated copy is kept: folder <path>, branch <branch>. Nothing was merged.` |
| Stop notice, copy removed | `Its isolated copy was removed — it had no changes.` |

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

A parent asks for isolation for safety, not to collect folders. A helper that changed nothing must not leave a copy or a branch behind.

**Why this priority**: without clean removal, every lookup-style delegation litters the disk and the repository with branches.

**Independent Test**: delegate a read-only task with isolation; after completion observe the copy folder and the branch gone.

**Acceptance Scenarios**:

1. **Given** a child working in its copy, **When** the child finishes having changed no tracked file, added no untracked file and made no new commit, **Then** the copy folder and its branch are removed, and the hand-back says the copy was removed.
2. **Given** a child stopped while its copy is still clean, **When** the stop lands, **Then** the copy folder and its branch are removed, and the stop notice says so.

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
2. **Given** `delegate action="stop_all"` over a tree of isolated children, **When** the stops land, **Then** each child's copy follows the same rule as its own stop: clean removed, changed kept and named in that child's stop notice.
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

Against `docs/security.md` and `docs/tools.md`: the feature widens what a delegated child may write (the one `.git` grant) and adds git to the image; both pages get matching updates (DOC-002, DOC-003). No approval flow changes: who is asked for an approval during an isolated child follows the #2181 B4 rule unchanged.

Also documented, not prevented (same minimalism as CA-8): a child that runs `git stash` in its copy touches the stash ref shared by all worktrees of that repository, and a child could create or move refs in the shared `.git`. These are known consequences of S6, recorded here and in the docs update; no new shell rule is added by this feature.

---

## Behavioral Contract

Primary flows:

- When a `delegate run` call carries `isolation.repo` and every check passes, the system creates the copy at admission and roots the child's turn in it.
- When an isolated child finishes clean, the system removes the copy and its branch and says so in the hand-back.
- When an isolated child finishes with changes, the system keeps the copy, reports it in the hand-back and in `status`/`peek`, and never removes it on a timer.
- When a third-party helper runs with isolation, the system starts its program with the copy as the working folder — the same path for Claude Code, Codex and OpenCode.
- When a `delegate run` call carries no `isolation` field, the system behaves exactly as today.

Error flows:

- When any refusal trigger fires (R1–R8, in the fixed order), the system refuses the call, starts no child, and creates no copy folder.
- When `git worktree add` fails, the system refuses with git's own output quoted and leaves no partial folder.
- When the end-of-copy check cannot decide (for example the copy folder vanished), the system reports the check as failed visibly in the hand-back and keeps whatever exists — it never guesses "clean".

Boundary conditions:

- When the repository has a cached remote default branch, the copy is based on that commit; when it has none, on the repository's current HEAD; the hand-back names the base commit either way (CA-7 A — no fetch, ever).
- When the caller is itself an isolated child, isolation for its helpers is refused (R5); a non-isolated helper call inherits the parent's copy.
- When a queued isolated child is admitted, the copy is created then — never at queue time.

## Edge Cases

- What happens when two isolated helpers are delegated at the same moment? Expected: two copies, two branches, both admitted — the branch names are derived from unique session ids, and each copy gets its own run-lock key.
- What happens when the named repository is inside another child's copy folder? Expected: refusal R7.
- What happens when the repository path is a symlink pointing outside the workspace? Expected: refusal R1 (the resolved location must stay inside the workspace).
- What happens when the repository is a git repository with an unborn HEAD (no commits)? Expected: refusal R3.
- What happens when only gitignored files changed in the copy? Expected: the copy counts as clean and is removed (gitignored files do not keep a copy — same rule as Claude Code's documented sweep behaviour).
- What happens when the base commit named in a kept hand-back no longer exists (the person reset the repository)? Expected: `status` still reports the kept fields; the copy stays; nothing re-checks the base.
- What happens when a gateway restart cuts an isolated child off? Expected: the third-party session is left stopped (existing restart rule); a changed copy stays on disk, still named by `status`; no sweep touches it (CA-9 B — crash leftovers are a debt-list item, not new deletion code).
- What happens when an isolated child is delegated a task with a goal? Expected: goals, criteria and judging work unchanged; isolation changes only where the files are.

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not silently fall back to a shared folder when isolation cannot be delivered, because the CA ruled an explicit request is refused with a clear message, never silently shared (the existing ladder's degrade-to-subfolder rung must be unreachable for isolation requests).
- The system must not merge anything automatically, because go-git cannot merge and a wrong merge can silently overwrite a sibling's work (settled S2/S3).
- The system must not remove a changed copy on any timer or sweep, because kept work is removed only by the parent agent's or the person's explicit action (settled S3, CA-9 B).
- The system must not fetch from any remote, because a network step would add an egress question the rulings did not take (CA-7 A).
- The system must not change the git guard, add a worktree lock, add a `.worktreeinclude` mechanism, or add git-redirection checks, because CA-8 and CA-2 A ruled the minimal set; any guard change needs the Sonnet security review and the founder.
- The system must not reuse or modify the existing `OpenIsolatedCheckoutAtCommit`/`RemoveIsolatedCheckout` symbols for this feature, because the plan-engine resume path depends on their exact degrade-and-force semantics; the feature adds new functions beside them (S9 and the map's risk note).
- The system must not build a fourth worktree implementation, a merge engine, a shared build cache or a new settings key; `pkg/agent/runner/worktree.go` stays on the structural-debt list (CA brief, S9).
- The system must not offer `isolation` on any `delegate` action other than `run` (contract shape: one optional object on the run action only).

### Machine-Verifiable Constraints

**Error codes / messages**: each trigger in the refusal table produces exactly its listed text, with the listed substitutions, and no child session record is created. The S5 text is binding verbatim. When any refusal fires, no folder exists under `workspaces/<workspace>/children/` for the refused call.

**Contract shape**: `DelegateRunAction` gains exactly one optional property `isolation` (object, `additionalProperties: false`, one required property `repo`, string, `minLength: 1`). `DelegateStatusResponse` and `DelegatePeekResponse` each gain exactly the three optional fields `isolation_path`, `isolation_branch`, `isolation_changed`. No other contract file changes under the default. The generated types are regenerated; `pkg/api/generated/adr091_contract_test.go::TestContract_ADR091_DelegateRunActionRejectsWait` stays green.

**Copy location**: every copy folder is created at `workspaces/<workspace-id>/children/<child-session-id>/` — never under `work/` (CA-2 A), never inside a repository.

**Branch and base**: the branch is `worktree-<child-session-id>`, created from the repository's cached `origin/HEAD` commit when one exists, else from its current HEAD commit (CA-7 A). The hand-back names the base commit.

**Ordering**: a queued child creates no copy; the copy exists before the child's first turn runs; the end-of-copy check runs before the completion disposition publishes.

**Scope boundaries**: the system MUST NOT accept an absolute path, a `..` segment, an out-of-workspace resolution or a `children/`-inside path as `isolation.repo`, and MUST NOT start a child for a refused call.

## Integration Boundaries

### git (system binary)

- **Data in / out**: engine-internal git calls (`git worktree add`, `git worktree remove`, ref and status reads) run from Omnipus's own code with a scrubbed environment — the same pattern the existing ladder uses; the child's *own* git commands run inside its copy through its normal shell.
- **Contract**: none (system binary, not a wire surface). Availability is probed before admission (R4).
- **On failure**: refusal R8 (create) or a visible hand-back line (check); never a silent degrade.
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
- **When** the end-of-copy check runs
- **Then** the copy folder is gone and the branch is gone
- **And** the hand-back contains the exact clean line `…left <repo> unchanged, so its isolated copy and branch were removed.`

#### Scenario: Stop of a clean child removes its copy

**Traces to**: User Story 2, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a running isolated child whose copy has no changes
- **When** its parent stops it
- **Then** the copy folder and branch are removed
- **And** the stop notice contains the exact line `Its isolated copy was removed — it had no changes.`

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

#### Scenario: stop_all disposes every isolated child in the tree

**Traces to**: User Story 6, Acceptance Scenario 2
**Category**: Alternate Path

- **Given** a parent with two isolated helpers, one with changes and one clean
- **When** the parent calls `delegate action="stop_all"`
- **Then** the changed helper's copy is kept and named in its stop notice
- **And** the clean helper's copy is removed and its stop notice says so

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

---

## Test-Driven Development Plan

### Test Hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit | Refusal order and texts; path resolution; branch/base selection; clean-vs-changed decision; session record write/read | The contract's exact texts and the decision rules, in isolation |
| Integration | Launch → admission → copy creation → turn root → completion disposition; external-CLI run folder and lock key; stop/resume/redirect over a copy | The seams: launcher, resolver, completion, external dispatch |
| Contract | `DelegateRunAction`, `DelegateStatusResponse`, `DelegatePeekResponse` against the schemas; regeneration diff | Hard Constraint #8 |
| E2E | Delegation with isolation on a real repository, native and one third-party CLI | The user-visible behaviour, including the git-guard merge refusal |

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

### Test Datasets

#### Dataset: isolation.repo validation

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | `work/my-project` (existing git repo) | Valid representative | Child admitted; copy created | BDD Scenario: Isolated helper works in its own copy… | Happy path |
| 2 | Field absent | Null / nil | Today's behaviour exactly | BDD Scenario: Default path unchanged… | The off switch is absence (CA-3) |
| 3 | `/etc` (absolute) | Out of range | Refusal R1, no session | BDD Scenario: Absolute repo path refused | |
| 4 | `work/../secrets` | Traversal | Refusal R1, no session | BDD Scenario: Absolute repo path refused | |
| 5 | Symlink inside the workspace → outside | Special name | Refusal R1, no session | BDD Scenario: Repo path that escapes… | Resolution rule: symlinks followed |
| 6 | `children/<other-session>` | Scope boundary | Refusal R7, no session | BDD Scenario: Path inside the copies folder refused | |
| 7 | `work/notes` (plain folder) | Wrong type | Refusal R2, no session | BDD Scenario: Not-a-repository refused | |
| 8 | `work/ghost` (does not exist) | Missing file | Refusal R2, no session | BDD Scenario: Not-a-repository refused | Same text, honestly ("is not a git repository") |
| 9 | `work/empty` (repo, unborn HEAD) | Zero state | Refusal R3, no session | BDD Scenario: Repository without commits refused | |
| 10 | `""` (empty string) | Empty | Schema-level rejection (`minLength: 1`) | BDD Scenario: isolation on a non-run action… | Contract, not a runtime text |
| 11 | git not on PATH | Dependency failure | Refusal R4 verbatim, no session | BDD Scenario: Missing git refused… | S5 binding text |
| 12 | `worktree-<id>` branch already in repo | Duplicate | Refusal R6, branch untouched | BDD Scenario: Existing branch name refused | |
| 13 | `git worktree add` fails | Dependency failure | Refusal R8 with git output quoted; no partial folder | BDD Scenario: Worktree creation failure… | |
| 14 | Caller is an isolated child | State | Refusal R5; same call without the field admitted | BDD Scenario: Re-isolation from an isolated child refused | |

#### Dataset: base and branch selection

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Repo with cached `origin/HEAD` | Min (one remote default) | Base = that commit; hand-back names it | BDD Scenario: Base is the cached remote default… | CA-7 A |
| 2 | Repo with remotes but no cached `origin/HEAD` | Missing ref | Base = current HEAD commit | BDD Scenario: Base is the cached remote default… | |
| 3 | Repo with no remote at all | Zero state | Base = current HEAD commit | BDD Scenario: Base is the cached remote default… | |
| 4 | Repo itself on a detached HEAD | Unusual state | Base = the detached commit | BDD Scenario: Base is the cached remote default… | No fetch ever (CA-7 A) |
| 5 | Two delegations at once | Concurrency | Two distinct branch names, no collision | BDD Scenario: Two isolated helpers… | Session ids are unique |

#### Dataset: end-of-copy disposition

| # | Input (state found in the copy) | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Nothing changed | Min | Copy + branch removed; clean hand-back line | BDD Scenario: Clean helper's copy… | |
| 2 | Tracked file modified | One change | Kept; hand-back names folder/branch/base | BDD Scenario: Changed helper's copy… | |
| 3 | Untracked file added only | One change | Kept | BDD Scenario: Changed helper's copy… | Untracked counts as changed |
| 4 | New commit only, tree clean | One change | Kept | BDD Scenario: Changed helper's copy… | |
| 5 | Only gitignored files differ | Near-clean | Removed (clean) | BDD Scenario: Clean helper's copy… | Gitignored does not keep a copy |
| 6 | Copy folder vanished before the check | Missing file | Check reported as failed in the hand-back; nothing re-created | BDD Scenario: Changed helper's copy… (never guesses "clean") | Behavioral Contract, error flows |

#### Regression Dataset: the default delegation path

| # | Input | Previous Behaviour | Must Still Produce | Traces to |
|---|---|---|---|---|
| 1 | `delegate run` without `isolation` | Shared folder, per-path lock, existing refusal paths | Identical, and no `children/` folder | Regression: delegation default |
| 2 | `delegate status` / `peek` on a non-isolated child | Current fields only | No `isolation_*` fields present | Regression: status/peek shape |
| 3 | Plan-engine resume (`OpenIsolatedCheckoutAtCommit` path) | Existing degrade-and-force semantics | Unchanged — new functions added beside, old symbols untouched | Regression: plan-engine resume |
| 4 | Contract test `TestContract_ADR091_DelegateRunActionRejectsWait` | `wait`/`allow_blocking_question` rejected | Still rejected after the field is added | Regression: contract shape |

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
- **FR-003**: A `delegate run` call without `isolation` MUST behave exactly as today — shared folder, ADR-032 per-path lock, existing refusal paths — for native and third-party helpers alike (S1).
- **FR-004**: The system MUST validate `isolation.repo` in the fixed order (path shape R1, repository R2/R3, git present R4, caller isolation R5, branch R6, copies-folder R7) and refuse with exactly the listed text, starting no child (Contract section).
- **FR-005**: The system MUST refuse an isolation request with the S5 text verbatim when git is not installed: `<helper> was not started: an isolated copy needs git, which is not installed here.` (S5).
- **FR-006**: The system MUST refuse re-isolation from a session that already works in an isolated copy (R5); its non-isolated helpers inherit the copy (S8).
- **FR-007**: The system MUST create every copy at `workspaces/<workspace-id>/children/<child-session-id>/`, outside `work/`, with no change to `pkg/sandbox/gitguard.go` (CA-2 A).
- **FR-008**: The system MUST create the copy as a linked git worktree on a new branch `worktree-<child-session-id>`, based on the repository's cached `origin/HEAD` commit, else its current HEAD commit, with no network fetch (CA-7 A).
- **FR-009**: The system MUST create the copy at admission — never at queue time — and record it on the child session in a server-only field (D4 table, CA-5 A).
- **FR-010**: The system MUST root an isolated child's turn in its copy through the shared work-folder resolver, so file tools, shell, sandbox rules and installs follow the copy (CA-4 A).
- **FR-011**: The system MUST grant an isolated child read-write access to exactly the one named repository's `.git` directory — nothing wider — so the child can commit; this sandbox rule change gets the security review (HARD-RULES R9) before build and the result goes to the founder as a security note (S6).
- **FR-012**: The system MUST, at the end of an isolated child's work, run the end-of-copy check and remove copy and branch when clean (no tracked change, no untracked file, no new commit; gitignored files alone do not count) (S2, D6).
- **FR-013**: The system MUST keep a changed copy forever — no timer, no sweep, no reaper — and name its folder, branch and base commit in the hand-back (S2, S3, CA-9 B).
- **FR-014**: The system MUST report a session's surviving copy through `isolation_path`, `isolation_branch` and `isolation_changed` in `status` and `peek` (CA-6).
- **FR-015**: The system MUST apply the same clean/changed disposition on stop as on completion, per child, including `stop_all` over the whole tree; a redirect, revive or resume MUST reuse the session's existing copy and never create a second one (D4 table).
- **FR-016**: The system MUST start a retry of an isolated child as a fresh session with a fresh copy, leaving the old kept copy untouched and still reported (D8 A).
- **FR-017**: The system MUST give a third-party helper with isolation the copy as its program's working folder, one path for Claude Code, Codex and OpenCode, and MUST key the per-path run lock on the copy so isolated third-party siblings run in parallel (S7, CA-10 A). ADR-032 decision 1 gets a dated correction with the #1979 decision record (CA owns it; B2 drafts the text).
- **FR-018**: The system MUST deliver isolation by dedicated new functions beside the existing ladder — never by degrading to a shared subfolder and never by modifying `OpenIsolatedCheckoutAtCommit` / `RemoveIsolatedCheckout` (S9, CA brief trap, map risk note).
- **FR-019**: The system MUST add git to the release image (`docker/Dockerfile.goreleaser`), owned by Team B inside this epic, with the package security read and the image-size change reported on the epic (S4).
- **FR-020**: The system MUST NOT merge automatically on any surface, and a kept branch under `work/` MUST be merged by a person outside Omnipus's agent sandbox; the existing git guard stays unchanged (git-guard point, S2/S3).
- **FR-021**: The system MUST reproduce the #1050 behaviour with a failing-first test before writing any product code for it, and close it with that test if re-rooting alone already fixes it (D7 A).
- **FR-022**: The system MUST implement the #1261 retry and plan gaps (lane B3) under the rule "a retry keeps the starter kind of the run it retries; a person's retry is a person start", with failing-first tests asserting both the authority result and the B4 attendance result, and the gap-3 security review before landing (D8 A).
- **FR-023**: The system MUST NOT offer `isolation` on any `delegate` action other than `run`, and MUST NOT add a mode enum, a `none` value, a worktree lock, a `.worktreeinclude` mechanism or git-redirection checks (CA-3, CA-8).
- **FR-024**: The system MUST fail the end-of-copy check visibly (in the hand-back) when it cannot decide, keeping whatever exists, and MUST report crash-leftover copies as a debt-list item instead of sweeping them (CA-9 B, Behavioral Contract).

## Success Criteria

- **SC-001**: Every refusal trigger in the contract table produces its exact text with no child session and no copy folder — 14 dataset rows green.
- **SC-002**: Two isolated helpers on one repository run concurrently, each confined to its own copy; a third-party pair does the same.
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
| FR-003 | US-5 | Default path unchanged… | external default-path row of isolation_e2e_native_and_3p; regression dataset | DOC-001 |
| FR-004 | US-4 | Absolute repo path…; Repo path that escapes…; Path inside the copies folder…; Not-a-repository… | delegate_run_isolation_refusals | DOC-001 |
| FR-005 | US-4 | Missing git refused with the S5 text… | delegate_run_isolation_refusals | DOC-001 |
| FR-006 | US-4 | Re-isolation from an isolated child refused | delegate_run_isolation_refusals | DOC-001 |
| FR-007 | US-1 | Isolated helper works in its own copy… | isolation_turn_root | DOC-002 |
| FR-008 | US-1 | Base is the cached remote default…; Child commits inside its copy | isolation_branch_and_base; isolation_turn_root | DOC-001 |
| FR-009 | US-6 | A queued isolated child creates no copy | isolation_lifecycle | none — server bookkeeping, no user-facing effect |
| FR-010 | US-1 | Isolated helper works in its own copy…; Child commits inside its copy | isolation_turn_root | DOC-001 |
| FR-011 | US-1 | Child commits inside its copy | isolation_turn_root; security review receipt | DOC-002 |
| FR-012 | US-2 | Clean helper's copy…; Stop of a clean child… | isolation_clean_vs_changed | DOC-001 |
| FR-013 | US-3 | Changed helper's copy is kept and named… | isolation_clean_vs_changed | DOC-001 |
| FR-014 | US-3 | Status and peek report a kept copy | isolation_lifecycle | DOC-001 |
| FR-015 | US-6 | Redirect and resume…; stop_all disposes… | isolation_lifecycle | DOC-001 |
| FR-016 | US-6 | Retry of an isolated child starts fresh | isolation_lifecycle | DOC-001 |
| FR-017 | US-1 | Third-party helper starts in the copy…; Two isolated helpers… | external_isolation_lock | DOC-001 |
| FR-018 | US-4 | Worktree creation failure refuses the whole call | delegate_run_isolation_refusals; isolation_turn_root | none — internal design rule, no user-facing effect |
| FR-019 | US-8 | Release image contains git | image build check (CI); H-row via Docker install | DOC-003 |
| FR-020 | US-3 | Parent cannot merge a kept branch under work/… | gitguard_merge_refusal; H7 | DOC-002 |
| FR-021 | US-7 | Isolated sibling installs are separate… | environment_setup_isolated_repro | none — defect-fix verification, no doc change |
| FR-022 | US-6 | Retry of an isolated child starts fresh (starter-kind rule) | B3 lane's failing-first tests (named in RED) | none — #1261 gap fix, no doc change |
| FR-023 | US-5 | isolation on a non-run action is schema-rejected | delegate_run_isolation_contract | none — refusal of an unsupported shape, covered by DOC-001's parameter row |
| FR-024 | US-3 | Changed helper's copy… (check cannot decide) | isolation_clean_vs_changed | none — rare-failure reporting, covered by DOC-001's hand-back row |

**Completeness check**: every FR-001…FR-024 appears; every BDD scenario appears at least once; every behaviour change traces to DOC-001/002/003 or carries an explicit reason why no documentation update applies.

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

- The #2181 delegation-control package touches `pkg/tools/delegate.go`, `delegate_run.go`, `pkg/agent/steer_launcher.go`, `stop_session.go`, `steer_completion_commit.go`, `task_executor.go`, `pkg/plan/plan.go`, `pkg/tools/task.go`, `pkg/tools/plan.go`, `docs/reference/built-in-tools.md`, and (on its on-hold B9 contract branch) `DelegateStatusResponse.yaml` / `DelegatePeekResponse.yaml` — the same files as B1 and B3. Founder order: **#2181 lands first; #1979 branches from the release after that.** No concurrent writers.
- If #2181 slips: B2 can start alone (none of its files overlap); B1 and B3 cannot.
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

## Assumptions

- The baseline for all code work is the release head **after #2181 lands** (founder order, 10 Dec); this spec's code facts were verified on `845209d6597f`, and where #2181 changed a named file, B1 rebases on the landed version. The refusal texts and field shapes do not depend on which #2181 commit is the base.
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
