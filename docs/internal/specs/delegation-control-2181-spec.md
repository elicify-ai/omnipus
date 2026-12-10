# Feature Specification: Delegation control and visibility (#2181)

**Spec author**: Team B backend developer and spec author, Claude Opus 5.5 (model `claude-opus-5-5`)
**Created**: 2026-12-10
**Status**: Draft (base complete; BDD, FR list and test plan are a first pass). **B9 and its contract part (`current_tool`) ON HOLD** (PM 18:56Z 10 Dec 2026, relayed by the Team B lead): reproduction test first, build only if it shows the harm. **B4 ON HOLD** for the Chief Architect's Q2 design.
**ADR**: none — design note + CA check: `/workspace/omnipus-coordination/delegation-2181/DESIGN-NOTE-2181-2026-12-10.md` (design note, 10 Dec 2026) and `/workspace/omnipus-coordination/decisions/2026-12-10-ca-2181-brief-and-1979-combine.md` (Chief Architect brief and owner/order, 10 Dec 2026); the Chief Architect's check of the design note (Q3, Q4, B2, B9, B4, B7, #1214, #875) was relayed to the author in the Team B lead's brief of 10 Dec 2026 — see "Chief Architect ruling" below.
**Epic**: #2181 (work package 1: delegation control — B3, B9, B4, B2, B7; **B9 on hold** (reproduction first, §5.0), **B4 on hold** (Q2))
**Riders**: #1214 (steer racing a redirect), #875 (unattended mark lost after hand-back)
**Base**: release `f3b441f5597ce0ccb8952f6a054058db51fa5b39`
**Process**: 2026-12-05.4 (HARD-RULES R1 to R9 apply)
**Input**: epic #2181 items B3, B9, B4, B2, B7 and riders #1214, #875; design note and Chief Architect check above.

Citations use `file::symbol` (repository rule); line numbers in the design note were valid at `f3b441f5` only.

---

## 0. Decisions recorded

### Chief Architect ruling on the design note (10 Dec 2026)

| Point | Ruling | Effect on this spec |
|---|---|---|
| Q3 (B3 shape) | **B — text only. No new `stop` action.** | `DelegateStopAction` is dropped. No change to `DelegateActionRequest`. B3 is a text fix in the queue line and the `delegate` tool description. |
| Q4 (B2 task board) | **A — one resolved cap for both paths**, with the macOS reader fix landing with it | See the B2 reader finding below: the reader fix has no Apple-documented basis, so Q4's condition is not met. Open point O-1. |
| B2 reader | Pick the option Apple's official documentation supports, cite source and date; otherwise keep the floor of 2 and fix only the message | Neither design-note option is documented by Apple (see §0.3). **Floor kept; message fix only.** |
| B9 contract | Optional `current_tool` `{name: string, started_at: date-time}` on `DelegateStatusResponse` and `DelegatePeekResponse`, omitted when no tool is running; contract written first | Drafted (§5), **ON HOLD** with B9: committed only on the separate local branch `teamb/2181-b9-contract`, not on `teamb/2181-delegation`. |
| B4 | Option A accepted as written | **Superseded by the founder's Q2 answer (NOT A, 10 Dec 2026).** B4 is ON HOLD until the Chief Architect's design of where the approval shows (due 22:00Z 10 Dec 2026). |
| B7, #1214, #875 | Accepted as written | US-5, US-6, US-7 |
| Memory seam | Ruling 235 (`/workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md`, entry "Ruling 235, 00:03Z 10 Dec"): `SetMemoryProviderForTest` pinned only in non-parallel tests, `t.Cleanup` restore, no package-wide pin | Test rule T-R1 in §9 |

### Founder questions (pending founder answer)

| Id | Question | Assumed for this draft | Status |
|---|---|---|---|
| Q1 | Show "now running: <tool>" in the side panel too? A = agent-facing only, no screen lane; B = side panel (frontend Opus lane, `asyncapi.yaml` field) | **Founder answer: A** (10 Dec 2026, 17:43Z, relayed by the PM to the Team B lead) | **Answered.** No side panel, no screen lane, no `asyncapi.yaml` change. |
| Q2 | B4: what happens when an unattended helper's tool call needs approval? | **Founder answer: NOT A** (10 Dec 2026, 17:43Z, relayed by the PM to the Team B lead): approvals from an unattended helper are redirected to the user. A plan can also be started by hand in the UI, not only from a chat, so "the chat that started it" is not always there. | **Answered; design open.** The Chief Architect designs where the approval shows (answer due 22:00Z 10 Dec 2026). **B4 is ON HOLD** until that design; its acceptance scenarios are TBD. |

### 0.3 B2 reader: what Apple's documentation supports (checked 2026-12-10)

| Source (accessed 2026-12-10) | What it says |
|---|---|
| Apple Developer Documentation, Dispatch, `makeMemoryPressureSource(eventMask:queue:)` — https://developer.apple.com/documentation/dispatch/dispatchsource/makememorypressuresource(eventmask:queue:) and `DISPATCH_SOURCE_TYPE_MEMORYPRESSURE` — https://developer.apple.com/documentation/dispatch/DISPATCH_SOURCE_TYPE_MEMORYPRESSURE | The documented way to learn the system memory-pressure condition is a Dispatch memory-pressure source (normal / warning / critical events). |
| Apple Developer Forums thread 802656, "How to retrieve the memory pressure information from macOS", accepted answer by Apple DTS (Quinn "The Eskimo!"), Oct 2025 — https://developer.apple.com/forums/thread/802656 | "Check out the Dispatch memory pressure source." The `vm.memory_pressure` sysctl "is not the droid you're looking for … Likewise for things like `kern.memorystatus_level`." Advice: assume normal until the Dispatch source reports otherwise. |
| Apple Developer Forums thread 118867, "On Free Memory" (Apple DTS) — https://developer.apple.com/forums/thread/118867 | Use the platform's memory-pressure techniques (including `DISPATCH_SOURCE_TYPE_MEMORYPRESSURE`) rather than any free-memory value. |

Finding: ✅ Verified (sources above, read 2026-12-10). The only Apple-documented signal is the Dispatch memory-pressure source, which lives in libdispatch and is not reachable from pure Go without CGo (Hard Constraint #2 forbids CGo). Design-note option A (a `kern.memorystatus_*` pressure sysctl) is explicitly discouraged by Apple DTS; option B (count compressor pages as reclaimable) has no Apple documentation either. Under the Chief Architect's rule, **`pkg/config/meminfo_darwin.go` is not changed by this epic; the floor of 2 stays; only the message changes.**

---

## 1. Scope

| Item | In plain words | In scope here |
|---|---|---|
| B3 | Leaving a queue must not lead the model to stop a whole helper tree | Text only: queue line and `delegate` tool description |
| B9 | The parent agent can see which tool a running helper is inside right now | **ON HOLD**: reproduction test first (§5.0); contract field `current_tool` + backend reader only if the test shows the harm and the founder agrees |
| B4 | An unattended helper's tool call that needs approval reaches the user instead of failing as "permanently refused" | **ON HOLD** pending the Chief Architect's design for the founder's Q2 answer |
| B2 | When memory holds helper launches at 2, the message says so | Message only (floor and reader unchanged); task-board cap per O-1 |
| B7 | `execute_plan` must not claim "queued behind cap" when nothing is queued | `plan.go` note text |
| #1214 | A steer racing a redirect must not leak "stale generation" text or fail the child | Steering routing + error mapping |
| #875 | An unattended run keeps its "nobody watching" mark after a helper hands back | Failing test first; fix only if red |

Out of scope: the side-panel display (founder Q1 = A), a new `stop` action (Q3 ruled B), any change to the macOS memory reader, #1979 items (#872, #1050, #1261), and the other #2181 work packages (judge window, honest messages, provider fallback, prompt and skill text).

---

## 2. Agent tool field table (Definition of Done: agent tools keep up with object changes)

The `delegate` tool's **input** fields do not change (no new action; Q3 = B). Two **output** shapes change.

| Tool / action | Field | Before | After | Contract |
|---|---|---|---|---|
| `delegate` `peek` | `current_tool` (object, optional) | absent | present only while the helper is running and inside a tool call: `{"name": "<tool>", "started_at": "<RFC 3339 UTC>"}` | `DelegatePeekResponse.current_tool` → `DelegateCurrentTool` |
| `delegate` `status` | current-tool line in the status text | absent (only argument-streaming progress and recent assistant text) | one line `  now running: tool "<name>" for <duration> (started <RFC 3339>)` while inside a tool call | `DelegateStatusResponse.current_tool` documents the same value; `status` renders text today (`pkg/tools/delegate_status.go::delegateStatusExtra`), so the line carries exactly the contract's two values |
| `delegate` `run` (queued) | trailing queue sentence | names `stop_all` | names no stop action; says it starts by itself; names memory when memory is the limit | text, not contract (`DelegateSessionResponse` unchanged) |
| `execute_plan` | `note` | always "queued behind cap" | names a queue only when one exists | text inside the existing JSON note |

No user-settable property of any agent-managed object changes, so no create/update parity row is needed.

---

## 3. Existing Codebase Context

### Symbols involved

| Symbol | Role | Context |
|---|---|---|
| `pkg/tools/delegate_run.go` (queued launch sentence after `DelegateSessionResponse` marshal) | modifies | B3/B2 queue text |
| `pkg/tools/delegate.go` (tool description: "stop_all to stop it and its helpers", redirect/3p "stop_all to stop it") | modifies | B3 description text |
| `pkg/tools/delegate_status.go::delegateStatusExtra`, `::executePeek` | modifies | B9 status line and peek field |
| `pkg/tools/delegate_status.go::formatToolCallProgressLine`, `DelegateProgressReader` | calls (pattern) | B9 reader follows the same injected-reader pattern |
| `pkg/agent/admission.go::applyMemoryCap`, `::memoryAdmissionCap`, `::steerAdmission`, `unmeasurableHostAgentFloor` | calls / extends | B2: carry "memory is the limit" to the dispatch result |
| `pkg/steer/types.go::DispatchResult` | extends (Go type, not wire) | B2 flag |
| `pkg/agent/task_executor.go::syncDispatchCapacity`, `newTaskExecutor` | modifies only if O-1 resolves to apply Q4 A | B2 task-board cap |
| `pkg/tools/plan.go::PlanExecuteTool.Execute` (two `queued behind cap` notes), `PlanCreateTool.Execute` comment | modifies | B7 |
| `pkg/agent/loop_run_turn_tools.go` (Ask-policy refusal on unattended turns), `pkg/agent/helper_event_delivery.go::upwardWakeDetails` | TBD (B4 on hold) | B4: which files change depends on the Chief Architect's Q2 design |
| `pkg/agent/turn_attendance.go::classifySessionChain`, `::applyTurnAttendance`, `::unattendedOrigin` | calls | B4, #875 |
| `pkg/agent/steering.go` (`enqueueSteeringFromMessage` → `ReviveStoppedSession`), `pkg/agent/steer_execution_admission.go::checkNewAdmission`, `pkg/steer/errors.go::ErrStaleGeneration` | modifies | #1214 |
| `pkg/agent/loop_inbound.go::processSystemMessage` | modifies only if #875 test is red | #875 |
| `pkg/agent/stop_session.go::StopSession`, `::StopDelegatedTree` | calls, must not change behaviour | B3, #1214 regression |

### Impact assessment (first pass; the developer runs GitNexus `impact` before each edit)

| Symbol modified | Risk | Direct dependents | Indirect |
|---|---|---|---|
| `steer.DispatchResult` (new field) | LOW | `SteerLauncher.Dispatch`, `delegate_run.go` | task `run_task` dispatch |
| `delegateStatusExtra` / `executePeek` | MEDIUM | `delegate` status/peek, the repeat-read warning counter | parent agent prompts |
| steering revival path (#1214) | HIGH | redirect, steer, respond, wake, boot resume | #2043 stop/redirect tests (`stop_redirect_*`) |
| task-board cap (only if O-1 = apply) | HIGH | task dispatch semaphore | plan engine throughput on macOS/Windows |

### Relevant execution flows

| Flow | Relevance |
|---|---|
| `delegate run` → `SteerLauncher.Dispatch` → `steerAdmission.tryAdmitRun` | B2/B3 queue text |
| `delegate status/peek` → lifecycle record + progress reader + transcript | B9 |
| `delegate redirect` → `StopSession{Tree:false}` → revive | #1214 race window |
| unattended plan/task chain → Ask-policy tool call → refusal → helper event to parent | B4 (today's flow; the target flow is the Chief Architect's Q2 design) |
| child hand-back → `processSystemMessage` → attendance | #875 |

---

## 4. User stories and acceptance criteria

### User Story 1 — A queued helper's message never leads to a tree stop (B3) (Priority: P0)

A parent agent launches a helper while the concurrency limit is full. Today the queue line tells it to use `stop_all` to leave the queue; on the founder's live instance that advice stopped 11 helpers. The parent must be told the helper starts by itself, and the tool description must say plainly that `stop_all` stops the helper and every helper under it.

**Why this priority**: verified destructive outcome on a live instance.
**Independent Test**: launch with the limit full; read the tool result text.

**Acceptance Scenarios**:
1. **Given** the concurrency limit is full, **When** the parent calls `delegate run`, **Then** the result says the helper is queued with its position and that it starts by itself when a slot frees, and the text contains no `stop_all` and no other stop advice.
2. **Given** the `delegate` tool description, **When** an agent reads it, **Then** every mention of `stop_all` says it stops the helper and every helper under it, and no sentence offers `stop_all` as the way to stop "it" alone.
3. **Given** a queued helper, **When** the parent later calls `stop_all` on it, **Then** behaviour is unchanged from release (tree stop).

### User Story 2 — The parent sees which tool a helper is inside (B9) (Priority: P0)

A parent checks a helper that has been silent for minutes. Today `status` shows "no live tool-call activity recorded" while the helper sits inside a long tool call, which looks like a hang. The parent must see the tool name and how long it has been running.

**Why this priority**: the parent's wrong "hung" conclusion leads to stops of working helpers.
**Hold**: ON HOLD (PM 18:56Z 10 Dec 2026): reproduction test first (§5.0), build only if it shows the harm.
**Harm status**: 🔶 Inferred, not yet proven: the lead agent cannot tell a busy helper from a stuck one during a long tool call. The developer proves it first with a reproduction test (§5.0 and test 0 in §11: a running helper inside a blocking tool, `status` shows no tool activity today) before any fix.
**Independent Test**: run a helper whose tool blocks; call `peek` and `status`.

**Acceptance Scenarios**:
1. **Given** a running helper inside tool `bash` that started at T, **When** the parent calls `peek`, **Then** the JSON has `current_tool.name = "bash"` and `current_tool.started_at = T` (RFC 3339 UTC).
2. **Given** the same helper, **When** the parent calls `status`, **Then** the text has one line naming `bash` and a duration since T.
3. **Given** a running helper between tool calls (thinking or writing), **When** the parent calls `peek`, **Then** the JSON has no `current_tool` key at all.
4. **Given** a helper that is queued, stopped, completed or failed, **When** the parent calls `peek` or `status`, **Then** no `current_tool` key and no current-tool line appear.
5. **Given** a tool call whose arguments hold secret text, **When** the parent calls `peek`, **Then** the response carries only the tool name and start time, never arguments or output.

### User Story 3 — The memory limit is named (B2) (Priority: P1)

On a 32 GB Mac the helper launch limit drops to 2 because Omnipus cannot see compressed memory as free. The reader stays (no Apple-documented alternative, §0.3); the message must say memory is the reason and must not send the model to `max_parallel_agents`.

**Why this priority**: the founder sees "stuck at 2" with a misleading reason; behaviour itself is a safe floor.
**Independent Test**: pin the memory provider to "pressure high" (ruling 235 rules), launch three helpers.

**Acceptance Scenarios**:
1. **Given** memory pressure is high (or memory cannot be measured), **When** the third helper is launched, **Then** the queue text says memory on this computer is the limit (2 helpers at a time while memory is short), and does not mention `max_parallel_agents` or any setting to raise.
2. **Given** memory is fine and the configured limit is full, **When** a helper is launched, **Then** the queue text names the configured limit, not memory.
3. **Given** O-1 is resolved to apply Q4 A, **When** memory is the limit, **Then** the task board admits no more concurrent runs than the delegate path (one number). *(Pending O-1.)*

### User Story 4 — An unattended helper's approval reaches the user (B4) (Priority: P1) — ON HOLD

**Status: ON HOLD** pending the Chief Architect's design for the founder's Q2 answer (10 Dec 2026, 17:43Z: NOT A — approvals from an unattended helper are redirected to the user; a plan can also be started by hand in the UI, not from a chat). Chief Architect answer due 22:00Z 10 Dec 2026.

A plan or task helper runs unattended. Today a tool call whose policy is Ask is refused at once (#1263; `pkg/agent/turn_attendance.go`, Ask refusal in `pkg/agent/loop_run_turn_tools.go`), and the parent and the person only see "permanently refused" afterwards, with no file produced. The founder wants such an approval to reach the user instead.

**Why this priority**: work fails with no way for the person to let it continue.
**Independent Test**: TBD with the design.

**Context and options (pending founder answer; no design choice in this spec yet):**

- Chief Architect proposal, option A (page "2181 B4 approvals from helpers of plans and tasks", https://elicify-pod-docs.fly.storage.tigris.dev/d/Z8U8bHSbQMtBXoDMNWw3jx_b/2181-B4-approvals-from-helpers-of-plans-and-tasks.html, 10 Dec 2026): a run that a person started asks for approval in that run's own chat, and #1604's "needs you" pop-up links to it; scheduled routines, heartbeats and checks still refuse at once. The spec author has not read the page itself; the summary is the lead's. **Pending founder answer.**
- Facts verified by the Team B lead at `f3b441f5` (relayed 10 Dec 2026; not re-checked by the spec author):
  - Task run records store their kind `manual` or `scheduled` (`pkg/task/run_store.go`, lines 39-42 and 165).
  - A manual "Run now" is made unattended on purpose (`pkg/agent/task_executor.go`, lines 1548-1555; #1263 R5).
  - `pkg/agent/turn_attendance.go::classifySessionChain` knows only the root origin kind.
  - No "started by a person" mark was found for plan runs.
- Consequence for any option that separates "started by a person" from "scheduled": plan runs would need such a mark first, and the manual task path would reverse #1263 R5. Both are design points for the Chief Architect and the founder, not decided here.

**Acceptance Scenarios**: TBD after the founder answers and the Chief Architect's design (where the approval shows, how the helper waits, what happens when nobody answers). No scenario in this draft assumes the earlier option A (refuse at once and only name the rule).

---

### User Story 5 — `execute_plan` does not invent a queue (B7) (Priority: P2)

**Acceptance Scenarios**:
1. **Given** free slots, **When** `execute_plan` approves a plan, **Then** the note says it was approved and the engine starts it, with no "queued behind cap" claim.
2. **Given** the plan engine reports a real queue position, **When** `execute_plan` runs, **Then** the note names that position.
3. **Given** an already-approved plan, **When** `execute_plan` is called again, **Then** the note says it is already approved, with no queue claim.

### User Story 6 — A steer racing a redirect is not lost and does not fail the helper (#1214) (Priority: P1)

**Acceptance Scenarios**:
1. **Given** a helper whose redirect is in progress (stopped, revival pending), **When** a steer arrives for it, **Then** the steer is queued into that helper's steering and delivered in the redirected turn, and no second revival starts.
2. **Given** the same race, **When** any error reaches the calling model, **Then** it is a plain sentence saying what to do, and never contains "stale generation" or "an execution is already registered".
3. **Given** the same race, **When** the helper's turn ends, **Then** its lifecycle state is not `failed` because of the race.

### User Story 7 — An unattended run stays unattended after a hand-back (#875) (Priority: P2)

**Acceptance Scenarios**:
1. **Given** a plan or task chain (unattended root origin) whose helper hands back, **When** the parent's next turn runs from that hand-back, **Then** the turn is classified unattended and an Ask-policy call is refused at once.
2. **Given** the failing test from #875 passes on release, **When** the developer reports, **Then** the issue is closed with that test as evidence and no product change.

---

## 5. Contract (drafted; ON HOLD with B9)

**Hold (PM 18:56Z 10 Dec 2026, relayed by the Team B lead):** B9 and its contract part are on hold until the founder answers; B9 is proven first with a reproduction test. The contract below was drafted and generated, but is committed **only** on the separate local branch `teamb/2181-b9-contract` (branched from this spec's commit), not on `teamb/2181-delegation`. No other item of this spec changes a contract (B4's possible contract need is unknown until the Chief Architect's design).

Generation receipt (draft contract, branch `teamb/2181-b9-contract`, commit `e050831ff`): `make gen-contracts` with oapi-codegen v2.7.0 on runner-b exit 0; second generation identical to the first (`diff -r` empty), `lint-wire-types` OK, `tsc -b --noEmit` exit 0; `go build -tags goolm,stdjson` of `pkg/api` and `pkg/gateway` exit 0; `npm run typecheck` exit 0. The literal `make verify-contracts` exits 2 on the runner only because its last step (`git diff`) needs a `.git` the runner copy does not have. Logs: `/workspace/scratch/2181-delegation/out-2181-gen/`.

### 5.0 B9 reproduction test (first step; build only if it shows the harm)

**Founder, 17:47Z 10 Dec 2026 (relayed by the Team B lead): "yes reproduction first".** B9 stays on hold until a reproduction shows a lead misjudging a busy helper.

What `peek` returns today (`pkg/tools/delegate_status.go::executePeek`, lines 611-669 at `f3b441f5`): the helper's state plus its own last `message_parent` progress text/percentage and checkpoint summary. No running tool and no start time.

Goal: show, with today's code, that a lead cannot tell a helper that is busy inside a long tool call from one that is stuck.

- **Name**: `TestDelegateStatus_LongToolCall_GivesNoSignOfRunningTool_Repro2181B9` in `pkg/tools/` (new file `delegate_status_b9_repro_test.go`; one writer: the test author, not the developer — R3).
- **Harness**: the existing `pkg/tools/delegate_status_quiet_test.go` helpers (`newADR053TestTool`, `fixedProgressReader`, `fakeTranscriptStore`, `SetClock`), so no product code changes.
- **Given** a running native helper (lifecycle record `running`, created 30 s ago) inside a long tool call: its transcript holds one assistant entry for this task (`ParentSpawnCallID` = the spawn call id) with empty text and one tool call `bash` (`sleep 600`) that has no result yet; the helper sent **no** `message_parent` progress or checkpoint note; the progress reader reports nothing (the arguments finished streaming).
- **And** a second, hung helper (same record shape, no tool call, no note) as the control.
- **When** the lead calls `delegate peek` once and `delegate status` twice, 60 s apart on the fake clock, for each helper.
- **Then (today's behaviour the test pins)**: for the busy helper, `peek` shows only `state: running` (no progress, no checkpoint, nothing naming the tool) and both `status` answers carry only "running" plus the quiet note ("no live tool-call activity recorded"), never `bash` or a tool duration; and the busy helper's answers equal the hung helper's answers apart from ids and elapsed time — indistinguishable.
- **Reading the result**: if the test passes on release `f3b441f5`, the harm is shown (the only signal is a quiet note identical to a stuck helper) and B9 is ready for the founder's build decision. If it fails because today's output already names the tool, B9 shrinks or closes with that test as evidence.
- **Options for B9 if the harm is shown** (cheapest first; the founder decides):

| Option | What | Cost | Contract |
|---|---|---|---|
| **0 (cheapest)** | Helper instruction text only: a helper sends a `message_parent` progress note before any long tool call (for example "running the test suite, about 10 minutes"). `peek` and `status` already show that note. | Prompt/tool text in the helper's instructions; no Go change | none |
| A | `current_tool {name, started_at}` on status and peek (Chief Architect shape, §5.1 to §5.3) | Backend reader + tests | `DelegateCurrentTool` (drafted on `teamb/2181-b9-contract`) |

  Option 0 relies on the model following an instruction, so it can still miss a call the helper did not expect to be long; option A is mechanical. The reproduction test applies to both: after option 0 the busy helper's `peek` would show the note (if the helper complied); after option A it would show the tool.
- **Not written this round**: the brief allowed it "only if quick"; it needs a transcript fixture with an unanswered tool call and a runner run, so it is described here and left to the test author. ❓


Owner: this spec's author (backend Opus). Written before any Go or TypeScript product code (Hard Constraint #8).

### 5.1 New shared schema `contracts/components/schemas/DelegateCurrentTool.yaml`

```yaml
type: object
title: DelegateCurrentTool
required: [name, started_at]
additionalProperties: false
properties:
  name:       {type: string, minLength: 1}           # tool name as the helper called it
  started_at: {type: string, format: date-time}      # RFC 3339 UTC, when the call started executing
```

Why a shared file: the same two-field shape appears in two responses; one file means the two cannot drift (the Chief Architect asked for the exact same shape in both). It is also registered under `components.schemas` in `contracts/openapi.yaml` (`DelegateCurrentTool`) so the TypeScript and Zod generators emit a named type, following the `DelegateNotDeliveredSummary` precedent.

### 5.2 Changed schemas

| File | Change |
|---|---|
| `contracts/components/schemas/DelegateStatusResponse.yaml` | new optional property `current_tool: $ref ./DelegateCurrentTool.yaml` |
| `contracts/components/schemas/DelegatePeekResponse.yaml` | new optional property `current_tool: $ref ./DelegateCurrentTool.yaml` |
| `contracts/openapi.yaml` | `components.schemas.DelegateCurrentTool` registration |
| `pkg/gateway/inboundschemas/` | byte-identical copies, written by `scripts/gen-contracts.sh` step 5 (never by hand) |
| `pkg/api/generated/`, `src/lib/api/generated/` | regenerated, never hand-edited |

### 5.3 Rules of the field

- Omitted (key absent) when no tool is running: the helper is not `running`, or is between tool calls. No `nullable: true`, no empty object (same plain-optional rule as `last_checkpoint`).
- Both members required when present. `name` is the registered tool name (including `mcp_<server>_<tool>`).
- Never carries arguments, output, or any part of them.
- Both response objects keep `additionalProperties: false`; adding an optional property is backward compatible for every reader (existing JSON without the key still validates).
- `asyncapi.yaml` is unchanged by B9 (founder Q1 = A). The B4 design (on hold) may need its own contract change; that is not part of this round's contract scope.

### 5.4 Not in the contract (decided)

- No `DelegateStopAction` (Q3 = B). `DelegateActionRequest` unchanged.
- `steer.DispatchResult`'s memory flag (B2) is a Go type inside the process, not a wire type.

---

## 6. Behavioral contract

Primary flows:
- When a helper launch is queued, the system tells the parent its place and that it starts by itself.
- When a running helper is inside a tool call, `peek` returns `current_tool` and `status` shows a now-running line.
- B4 (unattended approval): TBD, on hold for the Chief Architect's Q2 design.

Error flows:
- When a steer meets a helper mid-redirect, the system delivers it to the redirected turn or answers with a plain sentence; it never leaks internal error text.
- When the current-tool reader is not wired, `peek` omits `current_tool` and `status` keeps today's text (no failure).

Boundary conditions:
- When memory is the binding limit, the queue text names memory; otherwise it names the configured limit.
- When a tool call ends between the read of state and the read of `current_tool`, the answer may show either, never a tool from a finished turn older than the current one.

## 7. Edge cases

- Tool call with an empty or unknown name → `current_tool` omitted (schema requires `minLength: 1`).
- Clock skew: `started_at` is the gateway clock; duration in `status` never shows a negative value (floored at 0 s).
- Third-party CLI helper (`is_3p`) → no `current_tool` (the gateway does not see the CLI's tool calls); `status` keeps the fixed 3P note.
- Parallel tool calls inside one round → the earliest-started still-running call is reported (one object, not a list). 🔶 To confirm with the Chief Architect (A-2).
- Helper restarted by gateway boot → no `current_tool` until a new call starts.
- Memory cannot be measured (Windows, gVisor) → same memory-limit text as pressure high (they are the same instruction by design, `admission.go::memoryAdmissionCap`).

## 8. Explicit non-behaviors

- The system must not add a `stop` action or any new delegate action, because the Chief Architect ruled Q3 = B.
- The system must not change `meminfo_darwin.go` or raise the floor of 2, because no Apple-documented signal exists for pure Go (§0.3).
- The system must not push a helper event at every tool boundary, because that adds a status channel (Chief Architect rule: extend peek/status).
- The system must not put tool arguments or output into `current_tool`, because they can hold private data.
- The system must not change `stop_all` behaviour (still a tree stop).
- The system must not tell the model to change `max_parallel_agents` when memory is the limit.

## 9. Integration boundaries

### Steering and admission (`pkg/steer` interfaces, `pkg/agent` implementations)
- **Data in**: dispatch requests; steer/redirect messages. **Data out**: `DispatchResult` (adds the memory flag).
- **On failure**: refusals map to plain sentences (`pkg/steer/errors.go` mapping), never raw error text.
- **Development**: real in-process code; tests use real `AgentLoop` with fakes only for the model provider.

### Host memory provider (`pkg/config` memory seam)
- **Development**: `config.SetMemoryProviderForTest` only, under ruling 235 (T-R1: non-parallel tests only, `t.Cleanup` restore, no package-wide pin, any DATA RACE on the provider stops the work).

### Model provider (hands-on only)
- Hands-on test uses the founder-consented model (TEAM-RULES "Hands-on UI tests"; standing rule 6: DeepSeek via OpenRouter), cost reported.

---

## 10. BDD scenarios (first pass)

#### Scenario: Queued launch text has no stop advice
**Traces to**: US-1, AS-1 · **Category**: Happy Path
- **Given** the configured limit is 1 and one helper is running
- **When** the parent calls `delegate run` for a second helper
- **Then** the result JSON has `state: queued` and `queue_position: 1`
- **And** the trailing text says it starts by itself and contains neither `stop_all` nor `stop`

#### Scenario: Tool description names the tree stop
**Traces to**: US-1, AS-2 · **Category**: Happy Path
- **Given** the `delegate` tool definition
- **When** its description is read
- **Then** each `stop_all` mention is followed by "and every helper under it"

#### Scenario: stop_all unchanged
**Traces to**: US-1, AS-3 · **Category**: Edge Case
- **Given** a queued helper with one running child
- **When** `stop_all` is called on it
- **Then** both sessions are stopped (release behaviour)

#### Scenario Outline: current_tool presence by helper state
**Traces to**: US-2, AS-1/AS-3/AS-4 · **Category**: Happy Path / Edge Case
- **Given** a helper in `<state>` with tool activity `<activity>`
- **When** the parent calls `peek`
- **Then** `current_tool` is `<expected>`

| state | activity | expected |
|---|---|---|
| running | inside `bash` since T | `{name: bash, started_at: T}` |
| running | thinking | absent |
| running | streaming tool arguments (not yet executing) | absent |
| queued | none | absent |
| stopped | was inside `bash` | absent |
| completed | none | absent |

#### Scenario: status shows the now-running line
**Traces to**: US-2, AS-2 · **Category**: Happy Path
- **Given** a running helper inside `web_fetch` for 95 s
- **When** the parent calls `status`
- **Then** the text contains `now running: tool "web_fetch" for 1m35s`

#### Scenario: no arguments leak
**Traces to**: US-2, AS-5 · **Category**: Error Path
- **Given** a running helper inside `bash` with argument text containing `SECRET-123`
- **When** the parent calls `peek` and `status`
- **Then** neither answer contains `SECRET-123`

#### Scenario: memory named as the limit
**Traces to**: US-3, AS-1 · **Category**: Happy Path
- **Given** the memory provider reports pressure high (pinned per ruling 235) and the configured limit is 8
- **When** a third helper is launched
- **Then** it is queued and the text names memory and contains no `max_parallel_agents`

#### Scenario: configured limit named when memory is fine
**Traces to**: US-3, AS-2 · **Category**: Alternate Path
- **Given** memory is fine and the configured limit 2 is full
- **When** a helper is launched
- **Then** the text names the limit 2 and does not mention memory

#### Scenario: unattended approval (B4)
**Traces to**: US-4 · **Category**: TBD
- ON HOLD: written after the Chief Architect's design for the founder's Q2 answer.

#### Scenario Outline: execute_plan note
**Traces to**: US-5, AS-1..3 · **Category**: Happy Path / Alternate Path
| situation | note contains | note does not contain |
|---|---|---|
| free slots | approved | queued behind cap |
| real queue position 2 | position 2 | — |
| already approved | already approved | queued behind cap |

#### Scenario: steer during redirect delivered once
**Traces to**: US-6, AS-1/AS-3 · **Category**: Edge Case
- **Given** a helper whose redirect stop has landed and revival is pending (deterministic hook, no sleeps)
- **When** a steer arrives for it
- **Then** the redirected turn receives the steer text once, exactly one revival ran, and the helper is not `failed`

#### Scenario: no internal error text reaches the model
**Traces to**: US-6, AS-2 · **Category**: Error Path
- **Given** the same race forced into a refusal
- **When** the result reaches the calling model
- **Then** it contains neither "stale generation" nor "an execution is already registered"

#### Scenario: attendance survives hand-back
**Traces to**: US-7, AS-1 · **Category**: Edge Case
- **Given** a task-chain root and a helper that hands back
- **When** the parent turn from the hand-back calls an Ask-policy tool
- **Then** the call is refused at once (unattended)

---

## 11. Test plan (first pass; test author on a different model from the developer, R3)

| Order | Test name | Level | Traces to |
|---|---|---|---|
| 0 | `TestDelegateStatus_LongToolCall_GivesNoSignOfRunningTool_Repro2181B9` (§5.0; pins today's behaviour; passing on release = harm shown) | Unit | US-2 harm |
| 1 | `TestDelegateCurrentToolContract_OptionalAndShape` (generated types: absent key valid, both members required, `additionalProperties:false`) | Unit | US-2 contract |
| 2 | `TestDelegateQueuedText_NoStopAdvice` | Unit | US-1 AS-1 |
| 3 | `TestDelegateDescription_StopAllNamesTree` | Unit | US-1 AS-2 |
| 4 | `TestDelegatePeek_CurrentToolByState` (outline rows) | Unit | US-2 AS-1/3/4 |
| 5 | `TestDelegateStatus_NowRunningLine` | Unit | US-2 AS-2 |
| 6 | `TestDelegatePeekStatus_NoArgumentLeak` | Unit | US-2 AS-5 |
| 7 | `TestDelegateQueuedText_MemoryNamed` / `_ConfiguredLimitNamed` (ruling 235 pin rules) | Unit | US-3 |
| 8 | `TestExecutePlanNote_NoInventedQueue` (3 rows) | Unit | US-5 |
| 9 | B4 tests: TBD (on hold for the Chief Architect's Q2 design) | — | US-4 |
| 10 | `TestSteerDuringRedirect_DeliveredOnceNotFailed` (`-race -count=3`) | Integration | US-6 |
| 11 | `TestSteerDuringRedirect_NoInternalErrorText` | Integration | US-6 AS-2 |
| 12 | `TestHandBackKeepsUnattended_875` (red first; may pass on release) | Integration | US-7 |

Regression: these existing tests must pass unchanged — the #2043 stop/redirect tests (`pkg/agent/stop_redirect_*_test.go`), `pkg/tools/delegate_test.go`, `pkg/tools/delegate_adr053_test.go`, the `pkg/api/generated` contract tests, and repo-wide guard tests per the new-file guard rule. Test datasets: first pass in the BDD outlines above; full datasets next round.

---

## 12. Functional requirements (first pass)

- **FR-001**: The queued `delegate run` result MUST NOT contain stop advice of any kind.
- **FR-002**: The queued result MUST state the queue position and that the helper starts by itself.
- **FR-003**: Every `stop_all` mention in the `delegate` description MUST say it stops the helper and every helper under it.
- **FR-004**: `delegate peek` MUST return `current_tool {name, started_at}` exactly when the helper is running and a tool call is executing, and MUST omit the key otherwise.
- **FR-005**: `delegate status` MUST show one now-running line with tool name and duration under the same condition as FR-004.
- **FR-006**: `current_tool` and the status line MUST NOT contain tool arguments or output.
- **FR-007**: When memory is the binding limit, the queued text MUST name memory and MUST NOT mention `max_parallel_agents`.
- **FR-008**: When the configured limit binds, the queued text MUST name that limit and MUST NOT mention memory.
- **FR-009**: `meminfo_darwin.go` and `unmeasurableHostAgentFloor` MUST stay unchanged.
- **FR-010** *(pending O-1)*: The task board MAY use the same resolved cap as the delegate path.
- **FR-011**: *(ON HOLD)* B4 requirements are written after the Chief Architect's design for the founder's Q2 answer (approvals from an unattended helper are redirected to the user).
- **FR-012**: *(reserved for B4, on hold)*
- **FR-013**: `execute_plan` MUST NOT claim a queue unless the plan engine reports one; when it does, the note MUST include the position.
- **FR-014**: A steer to a helper mid-redirect MUST be delivered once to the redirected turn without a second revival.
- **FR-015**: No model-facing text MUST contain "stale generation" or "an execution is already registered".
- **FR-016**: The #1214 race MUST NOT end the helper `failed`.
- **FR-017**: A turn started by a hand-back in an unattended chain MUST be classified unattended.
- **FR-018**: `stop_all` behaviour MUST be unchanged.

## 13. Success criteria

- **SC-001**: 0 occurrences of `stop_all` in queued-launch text across tests 2 and 7.
- **SC-002**: Hands-on row H-2: `peek` on a helper inside a ≥30 s tool shows the tool name; on the same helper after the tool ends, the key is absent.
- **SC-003**: #1214 test passes 3 of 3 runs under `-race -count=3`.
- **SC-004**: `make verify-contracts` and CI `contracts` job green on the landing head.

## 14. Traceability matrix (first pass)

| FR | US | BDD scenario | Test |
|---|---|---|---|
| FR-001, FR-002 | US-1 | Queued launch text has no stop advice | 2 |
| FR-003 | US-1 | Tool description names the tree stop | 3 |
| FR-018 | US-1 | stop_all unchanged | regression (#2043 tests) |
| FR-004 | US-2 | current_tool presence by helper state | 1, 4 |
| FR-005 | US-2 | status shows the now-running line | 5 |
| FR-006 | US-2 | no arguments leak | 6 |
| FR-007, FR-008, FR-009 | US-3 | memory named / configured limit named | 7 |
| FR-010 | US-3 | (pending O-1) | — |
| FR-011, FR-012 | US-4 | unattended approval (B4) — on hold | 9 (TBD) |
| FR-013 | US-5 | execute_plan note | 8 |
| FR-014, FR-016 | US-6 | steer during redirect delivered once | 10 |
| FR-015 | US-6 | no internal error text reaches the model | 11 |
| FR-017 | US-7 | attendance survives hand-back | 12 |

---

## 15. Parallel map (standing rule 2)

| Lane | Files | Developer | Order |
|---|---|---|---|
| L0 contract (**ON HOLD with B9**; drafted on local branch `teamb/2181-b9-contract`) | `contracts/components/schemas/DelegateCurrentTool.yaml` (new), `DelegateStatusResponse.yaml`, `DelegatePeekResponse.yaml`, `contracts/openapi.yaml` (one registration line); generated `pkg/api/generated/*`, `src/lib/api/generated/*`, `pkg/gateway/inboundschemas/*` | Backend Opus (contract owner = this spec's author) | Only if the B9 reproduction shows the harm and the founder says build |
| L1 delegation control (backend) | `pkg/tools/delegate.go`, `delegate_run.go`, `delegate_status.go`, `plan.go`; `pkg/agent/admission.go`, `steering.go`, `steer_execution_admission.go`, `steer_launcher.go`, `loop_run_turn_tools.go`, `helper_event_delivery.go`, `loop_inbound.go` (only if #875 red), `task_executor.go` (only if O-1 = apply); `pkg/steer/types.go`, `pkg/steer/errors.go`; plus the new tests | **Same backend Opus** | After L0 |
| Screens | none for B9 (founder Q1 = A). B4 may add screen work once the Chief Architect's Q2 design is known (then a frontend Opus joins per standing rule 3) | — | — |
| Checks | Test author and checker on models other than the developer's (R3); test-integrity-audit on the final head (R5) | Ladder (GLM first) | Alongside L1 |

One writer per file; the contract has one owner. **Landing date**: set by the Team B lead with the PM (one landing for the epic, standing rule 4). Overlaps (from the design note): rebase after #2117 (`task_executor.go`, `openapi.yaml`) and #2160 (`openapi.yaml`); #1979 starts after this lands.

## 16. Hands-on rows (real model, cost reported; exact landing commit)

| Row | Steps | Pass when |
|---|---|---|
| H-1 (B3) | Set `max_parallel_agents` to 1; ask an agent to start two helpers | Second is queued; the agent's view of the result has no stop advice; no helper is stopped |
| H-2 (B9, on hold) | Ask an agent to delegate a helper that runs `sleep 60` in bash; ask the parent to check on it after 20 s | Parent reports the helper is running `bash` for about 20 s; after the tool ends, no current tool is reported |
| H-3 (B4) | TBD — on hold for the Chief Architect's Q2 design | TBD |
| H-4 (B7) | `execute_plan` with free slots | Note does not say "queued behind cap" |
| H-5 (#1214) | Redirect a helper and steer it right after | Helper continues with both instructions; no "stale generation" text; helper not failed |
| H-6 (B2) | Founder's Mac only (cannot run on Linux pods): launch three helpers on a busy Mac | If held at 2, the message names memory. ❓ Needs the founder's Mac session (epic step 3) |

"Does it make sense to a person?" line per row is added by the tester (TEAM-RULES).

## 17. User-facing documentation

- `docs/reference/built-in-tools.md` — `delegate` row (tool description text; check whether it is generated by `go run ./cmd/docsref` and regenerate rather than hand-edit).
- `docs/agents.md` or `docs/tools.md` — one sentence: a parent agent can see which tool a helper is running. 🔶 Page to confirm when L1 lands.

## 18. Ambiguity warnings (for the lead and the Chief Architect)

| Id | What is ambiguous | Likely agent assumption | Question to resolve |
|---|---|---|---|
| O-1 | Q4 A ("one resolved cap for both paths") was ruled together with a macOS reader fix that now does not happen. Applying the memory cap to the task board without the reader fix would also hold task-board runs at 2 on most Macs. | Apply it anyway | Chief Architect: keep Q4 A without the reader fix, or take Q4 B (message only, task board unchanged) until a pure-Go Apple-documented signal exists? |
| A-2 | Parallel tool calls in one round: which one is `current_tool`? | Earliest still running | Chief Architect confirm (one object, not a list) |
| A-3 | Does "running" include the argument-streaming phase? | No; the existing progress line covers it | Accept as written |

## 19. Holdout evaluation scenarios (not in the test plan or matrix)

Kept with the lead for the hands-on validator; not listed here so that the developer and test author do not see them.
