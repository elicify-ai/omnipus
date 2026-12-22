# Feature Specification: Delegation control and visibility (#2181)

> **Change note, 21 Dec 2026:** after a person Stop, status Cancelled by you, stop handback, no secret line; founder 16:16Z, CA 16:51Z. A Stop in a task run's own chat now ends the task like a board Stop (status read as Cancelled, not Failed; the task's result text is unchanged); the chat that started the run gets the normal stop handback, not an error message; and the "Your secret is saved…" finished-task line is not sent when the task ended by a person's Stop. It is still sent when a task ended any other way. Founder answer in #delivery, 21 Dec 2026 16:16Z (option 1, "only the task status must be properly done", nothing password related); Chief Architect rulings F1 to F3, 21 Dec 2026 16:51Z (coordination repo `decisions/2026-12-16-ca-rulings.md`). See US-4 acceptance scenarios 9 to 11, §6 and §8.

**Spec author**: Team B backend developer and spec author, Claude Opus 5.5 (model `claude-opus-5-5`)
**Created**: 2026-12-10
**Status**: Approved

**Status note (22 Dec 2026):** spec approved; everything below is built on PR #2232 and in landing, except B9 and its contract part, which stay on hold as described here. History: Draft, round 2 (10 Dec 2026). **B9 and its contract part (`current_tool`) ON HOLD** (PM 18:56Z 10 Dec 2026, relayed by the Team B lead): reproduction test first, build only if it shows the harm. **B4 specified** from the founder's answer (Q1 A, 17:59Z) and the Chief Architect's rule (18:01Z); first step is a failing chat-origin test (§11, test 13). Round 4: Chief Architect spec check, 19:53Z 10 Dec 2026 (https://github.com/elicify-ai/omnipus/issues/2181#issuecomment-7598520639) — "fits with these changes"; its three changes are written in (B4 attendance from stored facts, §15 = posted file list, B9 option 0 first). Round 3: Chief Architect answers CA-B4-1 to CA-B4-4 written in (Chief Architect, B4 round-2 answers 18:48Z 10 Dec 2026 (coordination repo `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md`, coord `bc5cdce4`)).
**ADR**: none — design note + CA check: coordination repo `delegation-2181/DESIGN-NOTE-2181-2026-12-10.md` (design note, 10 Dec 2026) and coordination repo `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md` (Chief Architect brief and owner/order, 10 Dec 2026); the Chief Architect's check of the design note (Q3, Q4, B2, B9, B4, B7, #1214, #875) was relayed to the author in the Team B lead's brief of 10 Dec 2026 — see "Chief Architect ruling" below.
**Epic**: #2181 (work package 1: delegation control — B3, B9, B4, B2, B7; **B9 on hold** (reproduction first, §5.0))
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
| Q4 (B2 task board) | First ruled A (one resolved cap, with the macOS reader fix). **Changed to B by the Chief Architect, 18:03Z 10 Dec 2026 (O-1)**, because the reader fix does not happen (§0.3) | **B2 = message fix only.** The delegate queue line names memory as the reason and does not tell the model to change `max_parallel_agents`; the task board keeps its own cap; the macOS floor of 2 stays. Revisit only if a documented pure-Go reader appears (Friday debt list). |
| B2 reader | Pick the option Apple's official documentation supports, cite source and date; otherwise keep the floor of 2 and fix only the message | Neither design-note option is documented by Apple (see §0.3). **Floor kept; message fix only.** |
| B9 contract | Optional `current_tool` `{name: string, started_at: date-time}` on `DelegateStatusResponse` and `DelegatePeekResponse`, omitted when no tool is running; contract written first | Drafted (§5), **ON HOLD** with B9: committed only on the separate local branch `teamb/2181-b9-contract`, not on `teamb/2181-delegation`. |
| B4 | First: option A as written. Superseded by the founder's Q2 answer (NOT A, 17:43Z). **Chief Architect rule, 18:01Z 10 Dec 2026**, after the founder's "Q1 A" (17:59:58Z): a run asks a person only when one can be reached — (a) Run now or Play by a person → its own run chat; (b) started from a chat → that chat, with #1604's "needs you" pop-up linking to it; (c) otherwise (scheduled routine, heartbeat, check, no chat origin) → refuse at once, naming the exact command and rule, reported where the routine already reports (A7 path) | US-4. Changes #1263 R1 from "the kind of root decides" to "who started the root decides", for task and plan roots only; #875 stays for scheduled roots. |
| B4 round 3 (CA-B4-1..4) | Chief Architect, B4 round-2 answers 18:48Z 10 Dec 2026 (coordination repo `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md`, coord `bc5cdce4`): (1) keep `create_task`'s web-chat exclusion; B4 uses the task's `OriginSessionID`; helper depth by carrying the root person chat forward at creation, never walking the chain at approval time; (2) plan `InitiatedBy == nil` is enough, no extra mark (greenfield); (3) run chat exists and is reachable; one failing UI test decides whether a frontend lane opens; (4) agent-started plan or task with no person chat origin is refused under (c) | §4 US-4, §11 tests 13 and 14, §15, §18 |
| Spec check (checkpoint 1) | Chief Architect spec check, 19:53Z 10 Dec 2026 (https://github.com/elicify-ai/omnipus/issues/2181#issuecomment-7598520639): fits, with three changes: (1) B4 attendance decided from stored facts, not from a nil initiator alone, one test per row; (2) §15 must match the file list posted on the epic (issuecomment-7597510946); (3) B9: option 0 (progress-note instruction text) first, owned by the Mac's prompt-and-skill family; option A only if option 0's hands-on rows still fail | §4 US-4 attendance table, §10, §11 test 9, FR-011/012/019, §15, §5.0 |
| B9 single object (A-2) | **Chief Architect, 18:03Z 10 Dec 2026:** if B9 is ever built, `current_tool` is the oldest tool still running (one object, not a list) | §5.3, §7. B9 stays on hold. |
| B7, #1214, #875 | Accepted as written | US-5, US-6, US-7 |
| Memory seam | Ruling 235 (coordination repo `decisions/2026-12-03-ca-1094-b3-b5-rulings.md`, entry "Ruling 235, 00:03Z 10 Dec"): `SetMemoryProviderForTest` pinned only in non-parallel tests, `t.Cleanup` restore, no package-wide pin | Test rule T-R1 in §9 |

### Founder questions

| Id | Question | Assumed for this draft | Status |
|---|---|---|---|
| Q1 | Show "now running: <tool>" in the side panel too? A = agent-facing only, no screen lane; B = side panel (frontend Opus lane, `asyncapi.yaml` field) | **Founder answer: A** (10 Dec 2026, 17:43Z, relayed by the PM to the Team B lead) | **Answered.** No side panel, no screen lane, no `asyncapi.yaml` change. |
| Q2 | B4: what happens when an unattended helper's tool call needs approval? | **Founder answer: NOT A** (10 Dec 2026, 17:43Z, relayed by the PM to the Team B lead): approvals from an unattended helper are redirected to the user. A plan can also be started by hand in the UI, not only from a chat. | **Answered.** |
| B4-Q1 | Chief Architect page "2181 B4 approvals from helpers of plans and tasks" (https://elicify-pod-docs.fly.storage.tigris.dev/d/Z8U8bHSbQMtBXoDMNWw3jx_b/2181-B4-approvals-from-helpers-of-plans-and-tasks.html), Q1 | **Founder answer: "Q1 A"** with a note: "what is about plans an agent started where are thease approvals shown ?" (10 Dec 2026 17:59:58Z, #delivery message 1580645265117945909; record coordination repo `founder-answers/2026-12-10-2181-B4-approvals-q1.md`) | **Answered.** The note is answered by the Chief Architect's rule (b) (18:01Z): an agent-started plan or task from a chat asks in that chat. Whether the chat origin is really carried is the open code point (§4 US-4, test 13). |

### 0.3 B2 reader: what Apple's documentation supports (checked 2026-12-10)

| Source (accessed 2026-12-10) | What it says |
|---|---|
| Apple Developer Documentation, Dispatch, `makeMemoryPressureSource(eventMask:queue:)` — https://developer.apple.com/documentation/dispatch/dispatchsource/makememorypressuresource(eventmask:queue:) and `DISPATCH_SOURCE_TYPE_MEMORYPRESSURE` — https://developer.apple.com/documentation/dispatch/DISPATCH_SOURCE_TYPE_MEMORYPRESSURE | The documented way to learn the system memory-pressure condition is a Dispatch memory-pressure source (normal / warning / critical events). |
| Apple Developer Forums thread 802656, "How to retrieve the memory pressure information from macOS", accepted answer by Apple DTS (Quinn "The Eskimo!"), Oct 2025 — https://developer.apple.com/forums/thread/802656 | "Check out the Dispatch memory pressure source." The `vm.memory_pressure` sysctl "is not the droid you're looking for … Likewise for things like `kern.memorystatus_level`." Advice: assume normal until the Dispatch source reports otherwise. |
| Apple Developer Forums thread 118867, "On Free Memory" (Apple DTS) — https://developer.apple.com/forums/thread/118867 | Use the platform's memory-pressure techniques (including `DISPATCH_SOURCE_TYPE_MEMORYPRESSURE`) rather than any free-memory value. |

Finding: ✅ Verified (sources above, read 2026-12-10). The only Apple-documented signal is the Dispatch memory-pressure source, which lives in libdispatch and is not reachable from pure Go without CGo (Hard Constraint #2 forbids CGo). Design-note option A (a `kern.memorystatus_*` pressure sysctl) is explicitly discouraged by Apple DTS; option B (count compressor pages as reclaimable) has no Apple documentation either. Under the Chief Architect's rule, **`pkg/config/meminfo_darwin.go` is not changed by this epic; the floor of 2 stays; only the message changes.**

Outcome (Chief Architect O-1, 18:03Z 10 Dec 2026): Q4 switches to **B**. The task board keeps its own cap (`pkg/agent/task_executor.go::syncDispatchCapacity` unchanged); only the delegate queue line changes. The macOS reader goes on the Friday debt list, to be revisited only if a documented pure-Go reader appears.

---

## 1. Scope

| Item | In plain words | In scope here |
|---|---|---|
| B3 | Leaving a queue must not lead the model to stop a whole helper tree | Text only: queue line and `delegate` tool description |
| B9 | The parent agent can see which tool a running helper is inside right now | **ON HOLD**: reproduction test first (§5.0); contract field `current_tool` + backend reader only if the test shows the harm and the founder agrees |
| B4 | A run that a person can be reached for asks that person for approval instead of failing as "permanently refused"; a run nobody can be reached for refuses at once and says exactly what to allow | Attendance by "who started the root" for task and plan roots; approval in the run's own chat or the origin chat; refusal text via the A7 path |
| B2 | When memory holds helper launches at 2, the message says so | Delegate queue line only (floor, reader and task-board cap unchanged; Q4 = B) |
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

No user-settable property of any agent-managed object changes, so no create/update parity row is needed. B4 adds no tool field: `create_plan` and `create_task` already stamp the chat origin from the calling turn (`pkg/tools/plan.go`, `pkg/tools/task.go`); B4 only reads it. B4 reads the person chat from the task's `OriginSessionID` (stored for every non-foreign `create_task`) and from the plan's chat origin; `create_task`'s web-chat exclusion for `SourceChatID` stays (it decides where a result is sent; CA-B4-1). If test 13 shows the origin is lost at helper depth, the fix carries the root person chat forward at creation; it is internal and adds no tool field.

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
| `pkg/agent/task_executor.go::syncDispatchCapacity`, `newTaskExecutor` | **unchanged** (Q4 = B) | B2 task-board cap stays as is |
| `pkg/tools/plan.go::PlanExecuteTool.Execute` (two `queued behind cap` notes), `PlanCreateTool.Execute` comment | modifies | B7 |
| `pkg/agent/turn_attendance.go::classifySessionChain`, `::applyTurnAttendance` | modifies | B4: attendance decided by who started the task or plan root, not only the root origin kind |
| `pkg/agent/task_executor.go::StartTaskNowAs`, `::StartOccurrenceRun` (both stamp `tools.WithAutoDenyAsk(ctx, true)`) | modifies | B4 (a): a person's Run now is no longer forced unattended |
| `pkg/agent/plan_engine_play.go::PlayPlan`, `pkg/gateway/rest_plans.go` (approve handler) | calls (reads the person mark) | B4 (a): both clear `Plan.InitiatedBy` to nil when a person approves or plays |
| `pkg/tools/plan.go` (`create_plan` chat origin), `pkg/tools/task.go` (`create_task` chat origin) | modifies only if test 13 is red | B4 (b): chat origin must reach plans and tasks created by helpers |
| `pkg/agent/loop_run_turn_tools.go` (Ask refusal on unattended turns), `pkg/agent/helper_event_delivery.go::upwardWakeDetails` | modifies | B4 (c): refusal names command and rule |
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
3. **Given** memory is the limit for the delegate path, **When** the task board dispatches runs, **Then** its cap is the same as on release (Q4 = B; no change).

### User Story 4 — A run asks a person only when one can be reached (B4) (Priority: P1)

A person starts a task with Run now, or plays a plan, or asks an agent in a chat to make a plan or task. A helper in that run needs a tool whose policy is Ask. Today every task and plan run is unattended by design (#1263 R1 and R5), so the call is refused at once and the person sees "permanently refused" afterwards, with no file produced. The founder (Q2 NOT A, 17:43Z; Q1 A on the Chief Architect's page, 17:59:58Z) wants the approval to reach the person. The Chief Architect's rule (18:01Z) says where:

| Root was started by | Approval goes to | Today |
|---|---|---|
| (a) A person: Run now on a task, Play or approve on a plan | That run's own chat | Refused at once |
| (b) An agent, from a chat (the plan or task carries a chat origin) | That chat; #1604's "needs you" pop-up links to it | Refused at once |
| (c) Nobody reachable: scheduled routine, heartbeat, check, or no chat origin | Nobody: refused at once; the refusal names the exact command and rule and is reported where the routine already reports (A7 path) | Refused at once with "permanently refused" |

**Attendance from stored facts (Chief Architect spec check, 19:53Z):** the case is decided from what is stored on the root, never from a nil initiator alone (a nil `StartTaskNowAs` initiator covers both a person and the scheduler).

| Row | Root and stored facts | Case | Test |
|---|---|---|---|
| T1 | Task run kind `scheduled` (`pkg/task/run_store.go`) | (c) | 9.T1 |
| T2 | Task run kind `manual`, no agent initiator (a person's Run now / Start Task) | (a) | 9.T2 |
| T3 | Task run kind `manual`, agent initiator (`run_task`), a person-chat origin exists (`OriginSessionID`, or carried forward) | (b) | 9.T3 |
| T4 | Task run kind `manual`, agent initiator (`run_task`), no person-chat origin | (c) | 9.T4 |
| P1 | Plan `InitiatedBy == nil` (a person approved or played it) | (a) | 9.P1 |
| P2 | Plan `InitiatedBy` = agent, the plan has a person-chat origin | (b) | 9.P2 |
| P3 | Plan `InitiatedBy` = agent, no person-chat origin (for example a scheduled agent) | (c) | 9.P3 |
| H1 | Heartbeat or check (not a task or plan root) | (c), unchanged | 9.H1 |

This changes #1263 R1 from "the kind of root decides" to "who started the root decides", for task and plan roots only. #875 (unattended mark kept after a hand-back) stays for scheduled roots.

**Superseded rule, named:** #1263 R5 (founder 13 Oct 2026: every task run is unattended, whatever started it) is **superseded for person-started runs by the founder's B4 answer A (10 Dec 2026)**. The two code sites that carry R5 today are `pkg/agent/task_executor.go::StartOccurrenceRun` (lines 1548-1554, calendar Run now) and `pkg/agent/task_executor.go::StartTaskNowAs` (line 1232, board Start Task / Create & Run now; also reached by an agent's `run_task`, which stays unattended unless rule (b) applies). Scheduled runs keep R5.

**Why this priority**: work a person started fails with no way to let it continue.
**Independent Test**: start the same task once by Run now, once by its schedule; a helper calls `bash` under Ask; the first asks in the run chat, the second refuses with the command named.

**Code facts at `f3b441f5` (read-only `git show` / `git grep` by the spec author):**

| Claim | Evidence | Label |
|---|---|---|
| A person's calendar "Run now" is forced unattended | `pkg/agent/task_executor.go::StartOccurrenceRun` calls `executeTask(tools.WithAutoDenyAsk(context.Background(), true), …, task.RunKindManual, …)` with the comment citing #1263 R5 | ✅ Verified (lines 1548-1554) |
| Board "Start Task" / "Create & Run now" and an agent's `run_task` are also forced unattended | `pkg/agent/task_executor.go::StartTaskNowAs` stamps `ctx = tools.WithAutoDenyAsk(ctx, true)` at entry ("a task run never asks a person, whatever started it") | ✅ Verified (line 1232) |
| A task run records whether it was manual or scheduled | `pkg/task/run_store.go`: `RunKindScheduled = "scheduled"`, `RunKindManual = "manual"`; `StartTaskNowAs` opens its run with `RunKindManual`, `ExecuteTask` with `RunKindScheduled` | ✅ Verified |
| `StartTaskNowAs(ctx, id, nil)` means a person | Doc comment: initiator is "nil for a person (the REST Run now / Start handlers) or the scheduler"; the REST handler calls `StartTaskNow` (nil), `run_task` passes the agent | 🔶 Inferred (medium): nil covers both a person and the scheduler, so the run kind, not the initiator, is the reliable mark for tasks |
| A person's plan Play is recorded | `pkg/agent/plan_engine_play.go::PlayPlan` writes `plan.Patch{State: approved, InitiatedBy: nil}` ("A person playing the plan takes over its authority"); `pkg/gateway/rest_plans.go` approve does the same; `pkg/tools/plan.go` (`execute_plan`) writes the agent initiator instead | ✅ Verified |
| That mark is enough to decide attendance | `pkg/plan/plan.go` (lines 634-641): "Nil means a person approved or played the plan"; disk-only. Plans saved before the field would also be nil | ✅ Verified (comment and writers). **CA-B4-2: enough, no extra mark**; old plans do not matter (greenfield, no upgrade path) |
| An agent-created plan from a chat carries the chat origin | `pkg/tools/plan.go` (`create_plan`) sets `SourceChannel`/`SourceChatID` from `ToolChannel(ctx)`/`ToolChatID(ctx)`, `webchat` included | ✅ Verified (lines 461-463) |
| An agent-created task from a web chat carries the chat origin | `pkg/tools/task.go` (`create_task`): `SourceChannel`/`SourceChatID` are copied only when `channel != "webchat"` (lines 1473-1477) — **this gap is about `SourceChatID` only**. The same non-foreign branch always stores `OriginSessionID = ToolTranscriptSessionID(ctx)` (line 1465; field `pkg/task/task.go` line 277, disk-only) | ✅ Verified at `f3b441f5`: a web-chat task has no `SourceChatID` but does have `OriginSessionID` = the creating turn's session. **CA-B4-1: keep the exclusion (it decides where a result is sent); B4 uses `OriginSessionID`** |
| The origin reaches plans or tasks created several helper levels down | A helper's turn is rebuilt with channel `webchat` and the helper's own stream address (`pkg/agent/steer_reconstruct.go`, `wakeStreamAddress(meta)`), and its `ToolTranscriptSessionID` is the helper's own session, so both `SourceChatID` and `OriginSessionID` would name the helper, not the person's chat | ❓ Unknown — likely not carried (🔶 medium). Test 13 decides. **CA-B4-1: if needed, carry the root person chat forward at creation (copy the creating run's root origin into the new task or plan); never walk the chain at approval time** |
| `classifySessionChain` knows only the root origin kind | lead's check; not re-read this round | 🔶 (lead's fact, relayed) |
| #1604's "needs you" pop-up exists on release | not found as a finished feature at `f3b441f5`; #1604 lands with PR #2117 | ❓ Unknown — B4 (b)'s link depends on #2117 landing |
| A run's own chat is reachable in the UI | `src/components/workspaces/TaskDetailPanel.tsx` renders `OpenInChatButton` (line 1173); `src/components/workspaces/TaskRunsList.tsx` has Open in Chat | ✅ Verified (presence). Whether a person not looking at that chat learns a card waits is unproven: test 14 (CA-B4-3) |
| Case (c) report route when the routine has no source chat | Chief Architect 18:06Z: the A7 notice goes to a #1604 notification-centre entry, after #1604 lands; named OPEN on #2181 until then | 🔶 (Chief Architect ruling, relayed) |

**Acceptance Scenarios**:
1. **Given** a task whose helper's `bash` policy is Ask, **When** a person starts it with Run now (or Start Task) and the helper calls `bash`, **Then** the approval request appears in that run's own chat, the helper waits, and approving lets the call run.
2. **Given** a failed plan, **When** a person plays it and a member's helper calls an Ask-policy tool, **Then** the approval request appears in that member run's own chat.
3. **Given** an agent in a person's chat creates a plan (or task) and starts it, **When** a helper of that run, at any depth, calls an Ask-policy tool, **Then** the approval request appears in that person chat (for a task: the chat named by its `OriginSessionID`, or the carried-forward root person chat; for a plan: its chat origin), and #1604's "needs you" pop-up links to it (once #2117 has landed).
4. **Given** a task started by its schedule (or a heartbeat, or a check, or an agent-started plan or task with no person chat origin, for example one made by a scheduled agent — CA-B4-4), **When** a helper calls an Ask-policy tool, **Then** it is refused at once, and the refusal names the tool, the exact command and the rule, and appears where that routine already reports (A7 path; with no source chat, the #1604 notification-centre entry once #1604 lands — OPEN until then).
8. **Given** an approval card raised in a task run's own chat while the person is elsewhere in the app, **When** the person looks at the app, **Then** #1604's pending-approval notice shows, and after Open in Chat the card is visible in that run chat (test 14).
5. **Given** case (a) or (b), **When** nobody answers the approval, **Then** the helper keeps waiting like any attended approval (no new timeout is added by B4).
6. **Given** a scheduled root whose helper hands back (#875), **When** the parent's next turn calls an Ask-policy tool, **Then** it is still refused at once.
7. **Given** a delegate helper launched from an ordinary attended chat (not a task or plan root), **When** it calls an Ask-policy tool, **Then** behaviour is unchanged from release.
9. **Given** a running task (with or without an open secret card), **When** the person presses Stop in the task run's own chat, **Then** the task's status shows the existing "Cancelled" label (the one the board shows after a board Stop), not "Failed", in the task header, on the board and in the pop-up; the task's result text is unchanged; no failed-task notification appears (21 Dec 2026, founder 16:16Z, CA 16:51Z F1).
10. **Given** that Stop, **When** the chat that started the run receives the run's result, **Then** it is the normal stop handback headed "Task run stopped: …" with the task's result text, never an error message (CA 16:51Z F2).
11. **Given** a task the person stopped (in its run chat or on the board), whether or not the person saved a secret before the Stop, **When** the saved secret's follow-up arrives after the task ended, **Then** no chat shows the finished-task secret line and nothing the person is shown mentions the secret; the save itself is not reported as an error. **Given** a task that ended any other way, **Then** the finished-task line still appears once (CA 16:51Z F3; founder 16:16Z).
12. **Given** a running task run, **When** an agent (not a person) stops it, **Then** the task ends as before this change: no "Cancelled" status, the chat that started the run gets the error message, and the finished-task secret line rules for a task that ended any other way apply. Only a Stop whose recorded actor is a person ("human:<id>", or the bare "human" of an install without login) counts; an unreadable record, an empty actor or an agent actor ("agent", "agent:<id>") does not (CA rulings 21 Dec 2026 21:05Z, S-1, and 21:21Z).
13. **Given** a finished task, **When** a saved secret's follow-up arrives and the task, its run or its chain cannot be read, **Then** no finished-task secret line is sent (fail closed) and the read failure is logged (CA ruling 21 Dec 2026 21:05Z, S-4).
14. **Given** a task run a person stopped, **When** the side panel of the chat that started it updates, **Then** the run's row shows the existing "stopped" state, not "failed" (CA ruling 21 Dec 2026 21:05Z, S-6).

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

**Hold (PM 18:56Z 10 Dec 2026, relayed by the Team B lead):** B9 and its contract part are on hold until the founder answers; B9 is proven first with a reproduction test. The contract below was drafted and generated, but is committed **only** on the separate local branch `teamb/2181-b9-contract` (branched from this spec's commit), not on `teamb/2181-delegation`. No other item of this spec changes a contract; B4 is expected to need none (§20, open points CA-B4-2 and CA-B4-3).

Generation receipt (draft contract, branch `teamb/2181-b9-contract`, commit `e050831ff`): `make gen-contracts` with oapi-codegen v2.7.0 on runner-b exit 0; second generation identical to the first (`diff -r` empty), `lint-wire-types` OK, `tsc -b --noEmit` exit 0; `go build -tags goolm,stdjson` of `pkg/api` and `pkg/gateway` exit 0; `npm run typecheck` exit 0. The literal `make verify-contracts` exits 2 on the runner only because its last step (`git diff`) needs a `.git` the runner copy does not have. Logs: Team B run receipts for commit `e050831ff` (kept outside this repository).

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
- **Options for B9 if the harm is shown** (cheapest first; the founder's build decision is unchanged: reproduction first). **Chief Architect spec check (19:53Z): option 0 first.** Option 0 is prompt text, so it belongs to the prompt-and-skill family (owner: the Mac), not Team B's files; option A only if option 0's hands-on rows still show a misjudged helper.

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
- `asyncapi.yaml` is unchanged by B9 (founder Q1 = A). B4 is expected to need no contract change (§20).

### 5.4 Not in the contract (decided)

- No `DelegateStopAction` (Q3 = B). `DelegateActionRequest` unchanged.
- `steer.DispatchResult`'s memory flag (B2) is a Go type inside the process, not a wire type.

---

## 6. Behavioral contract

Primary flows:
- When a helper launch is queued, the system tells the parent its place and that it starts by itself.
- When a running helper is inside a tool call, `peek` returns `current_tool` and `status` shows a now-running line.
- When a task or plan root was started by a person, or by an agent from a chat, an Ask-policy call in that run asks a person: in the run's own chat (a) or the origin chat (b).
- When nobody can be reached (scheduled, heartbeat, check, no chat origin), the call is refused at once and the refusal names tool, command and rule.
- When a person presses Stop in a task run's own chat, the task shows as Cancelled (not Failed), its result text unchanged, and the chat that started the run gets the stop handback, not an error message (21 Dec 2026, CA 16:51Z F1, F2).
- When a task ended by a person's Stop, the finished-task secret line is not sent; when a task ended any other way, it is sent once, unless the task cannot be read, when it is not sent (CA 16:51Z F3; CA 21:05Z S-4).
- An agent's Stop of a task run is not a person's Stop: the task ends as a failure, as before (CA 21:05Z S-1).

Error flows:
- When a steer meets a helper mid-redirect, the system delivers it to the redirected turn or answers with a plain sentence; it never leaks internal error text.
- When the current-tool reader is not wired, `peek` omits `current_tool` and `status` keeps today's text (no failure).

Boundary conditions:
- When memory is the binding limit, the queue text names memory; otherwise it names the configured limit. The task board's cap is not changed (Q4 = B).
- When a tool call ends between the read of state and the read of `current_tool`, the answer may show either, never a tool from a finished turn older than the current one.

## 7. Edge cases

- Tool call with an empty or unknown name → `current_tool` omitted (schema requires `minLength: 1`).
- Clock skew: `started_at` is the gateway clock; duration in `status` never shows a negative value (floored at 0 s).
- Third-party CLI helper (`is_3p`) → no `current_tool` (the gateway does not see the CLI's tool calls); `status` keeps the fixed 3P note.
- Parallel tool calls inside one round → the oldest still-running call is reported (one object, not a list). ✅ Chief Architect A-2, 18:03Z 10 Dec 2026 (B9 still on hold).
- Helper restarted by gateway boot → no `current_tool` until a new call starts.
- B4: a plan saved before `InitiatedBy` existed has a nil initiator and reads as person-started; accepted (CA-B4-2, greenfield).
- B4: an agent-created task in a web chat has no `SourceChatID` (kept, CA-B4-1) but has `OriginSessionID`; B4 uses the latter, so it is case (b), not (c).
- B4: a chat origin whose chat was deleted → case (c), refused with the command named.
- Memory cannot be measured (Windows, gVisor) → same memory-limit text as pressure high (they are the same instruction by design, `admission.go::memoryAdmissionCap`).

## 8. Explicit non-behaviors

- The system must not add a `stop` action or any new delegate action, because the Chief Architect ruled Q3 = B.
- The system must not change `meminfo_darwin.go` or raise the floor of 2, because no Apple-documented signal exists for pure Go (§0.3).
- The system must not change the task board's concurrency cap, because the Chief Architect chose Q4 = B.
- The system must not ask a person for approval on a scheduled routine, heartbeat or check, because nobody is watching (Chief Architect rule (c)).
- The system must not add a timeout or auto-approval for B4 approvals, because nothing in the founder's answer asks for one.
- The system must not push a helper event at every tool boundary, because that adds a status channel (Chief Architect rule: extend peek/status).
- The system must not put tool arguments or output into `current_tool`, because they can hold private data.
- The system must not change `stop_all` behaviour (still a tree stop).
- The system must not tell the model to change `max_parallel_agents` when memory is the limit.
- The system must not tell the person anything about a secret after they stopped the task, and must not add a new status or new text for that case, because the founder asked for the task status only (21 Dec 2026 16:16Z; CA 16:51Z).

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

#### Scenario Outline: who is asked for approval (B4)
**Traces to**: US-4, AS-1/AS-2/AS-3/AS-4 · **Category**: Happy Path / Error Path
- **Given** a `<root>` started by `<starter>` whose helper's `bash` policy is Ask
- **When** the helper calls `bash` with `ls /data`
- **Then** the outcome is `<outcome>`

| row | root and stored facts | outcome |
|---|---|---|
| T1 | task, run kind `scheduled` | refused at once; text names `bash`, `ls /data`, the Ask rule; reported on the A7 path |
| T2 | task, run kind `manual`, no agent initiator (calendar Run now; board Start Task) | approval in the run's own chat; call runs after approve |
| T3 | task, run kind `manual`, agent initiator (`run_task`), person-chat origin (web chat via `OriginSessionID`, or a channel chat) | approval in the origin chat |
| T4 | task, run kind `manual`, agent initiator, no person-chat origin | refused at once, command and rule named |
| P1 | plan, `InitiatedBy` nil (person approve, or Play after a stop) | approval in the member run's chat |
| P2 | plan, `InitiatedBy` agent (`execute_plan`), person-chat origin | approval in the origin chat |
| P3 | plan, `InitiatedBy` agent, no person-chat origin | refused at once, command and rule named |
| H1 | heartbeat | refused at once, command and rule named |

#### Scenario: depth does not lose the origin (B4)
**Traces to**: US-4, AS-3 · **Category**: Edge Case
- **Given** a person's chat where agent A delegates to helper B, and B delegates to helper C
- **When** C creates a plan and a task with `create_plan` / `create_task`
- **Then** both carry the person's chat as their chat origin (not B's or C's own session)

#### Scenario: no answer keeps waiting (B4)
**Traces to**: US-4, AS-5 · **Category**: Edge Case
- **Given** case (a) with an open approval
- **When** 10 minutes pass with no answer
- **Then** the helper is still waiting and nothing was approved or refused automatically

#### Scenario: scheduled root stays unattended after hand-back (B4 + #875)
**Traces to**: US-4, AS-6 · **Category**: Edge Case
- **Given** a scheduled task root whose helper hands back
- **When** the parent turn calls an Ask-policy tool
- **Then** it is refused at once

#### Scenario: ordinary chat helper unchanged (B4)
**Traces to**: US-4, AS-7 · **Category**: Alternate Path
- **Given** a delegate helper of an attended chat (no task or plan root)
- **When** it calls an Ask-policy tool
- **Then** the approval behaves as on release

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
| 9 | `TestAttendance_WhoStartedRoot_Table`: one subtest per stored-facts row T1, T2, T3, T4, P1, P2, P3, H1 (§4 attendance table; Chief Architect spec check: one test per row); real `TaskExecutor` entry points and real stores, fake model | Integration | US-4 AS-1..4 |
| 9b | `TestAttendance_OpenApprovalKeepsWaiting` | Integration | US-4 AS-5 |
| 9c | `TestAttendance_ScheduledRootHandBackStaysUnattended` | Integration | US-4 AS-6 |
| 9d | `TestAttendance_OrdinaryChatHelperUnchanged` | Integration | US-4 AS-7 |
| 10 | `TestSteerDuringRedirect_DeliveredOnceNotFailed` (`-race -count=3`) | Integration | US-6 |
| 11 | `TestSteerDuringRedirect_NoInternalErrorText` | Integration | US-6 AS-2 |
| 12 | `TestHandBackKeepsUnattended_875` (red first; may pass on release) | Integration | US-7 |
| 13 | `TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth` (**first failing test for B4**, written before any B4 change; see below) | Integration | US-4 AS-3 |
| 14 | `RunChatApprovalCard_ShowsPendingNoticeAndCardAfterOpenInChat` (vitest/RTL, failing test per CA-B4-3: a card raised in a task run's chat shows #1604's pending-approval notice, and the card is visible after Open in Chat). Written after #2117 lands (it needs #1604's notice). Red → conditional frontend lane opens (§15) | Integration (SPA) | US-4 AS-8 |

**Test 13, first failing test plan (the Chief Architect's unverified point: "every agent-created plan or task from a chat carries the chat origin, also several helper levels down"):**

| Row | Setup (real `AgentLoop`, scripted model, real plan and task stores) | Expected (the rule) | Expected on release `f3b441f5` |
|---|---|---|---|
| 13.1 | Web chat (channel `webchat`, chat X); the main agent calls `create_plan` | plan `SourceChannel=webchat`, `SourceChatID=X` | ✅ pass (code read) |
| 13.2 | Web chat X; the main agent calls `create_task` | task `OriginSessionID` = X's session (`SourceChatID` stays empty: kept exclusion) | ✅ pass (code read, `task.go` 1465 and 1473) |
| 13.3 | Channel chat (for example Telegram chat T); the main agent calls `create_task` | task carries T (`SourceChatID`) and `OriginSessionID` = that chat's session | ✅ pass (code read) |
| 13.4 | Web chat X; main agent delegates to helper B; B calls `create_plan` and `create_task` | both name X (the person chat), not B's session | ❓ likely fail: B's turn has its own session and stream address |
| 13.5 | Web chat X; A → B → C (two helper levels); C calls `create_plan` and `create_task` | both name X | ❓ likely fail |
| 13.6 | Scheduled task run (no person); its helper calls `create_task`; also a scheduled agent calls `create_plan` | no person chat origin → case (c) (CA-B4-4) | ❓ to observe |

If 13.4 or 13.5 fail, the fix is the Chief Architect's carry-forward: at `create_plan` / `create_task`, copy the creating run's root person chat into the new record; approval routing never walks the session chain (CA-B4-1).

Rules: rows are table-driven in one test; the assertion reads the stored plan and task records, never a mock; each row is labelled with its expectation on release so a pass on 13.4/13.5 is reported, not hidden. The test author writes it on a model other than the developer's (R3); it is committed red with its saved log before any B4 product change (R2).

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
- **FR-010**: The task board's concurrency cap MUST stay as on release (Q4 = B).
- **FR-011**: Attendance for a task or plan root MUST be decided from stored facts: task run kind `manual` with no agent initiator, or plan `InitiatedBy == nil`, is case (a), and an Ask-policy call in that run MUST raise an approval in that run's own chat and wait for it. A nil initiator alone MUST NOT decide it.
- **FR-012**: Task run kind `manual` with an agent initiator (`run_task`), or a plan whose `InitiatedBy` is an agent, MUST be case (b) when a person-chat origin exists: an Ask-policy call in that run, at any helper depth, MUST raise an approval in the origin chat; once #1604 has landed, its "needs you" pop-up MUST link to it.
- **FR-019**: Task run kind `scheduled`, an agent-started root with no person-chat origin, a heartbeat or a check MUST be case (c): an Ask-policy call MUST be refused at once, and the refusal MUST name the tool, the exact command and the rule, and be reported where that routine already reports (A7 path).
- **FR-020**: An agent-created plan or task MUST identify the person chat it came from — for a task through `OriginSessionID`, for a plan through its chat origin — including when created by a helper several levels down; when needed this is done by carrying the root person chat forward at creation, never by walking the chain at approval time. `create_task`'s web-chat exclusion for `SourceChatID` MUST stay (test 13 decides whether a change is needed).
- **FR-023**: An approval card raised in a task or plan member run's own chat MUST be discoverable by a person elsewhere in the app through #1604's pending-approval notice, and visible after Open in Chat (test 14; frontend work only if it is red).
- **FR-021**: Attendance for a scheduled root MUST stay unattended after a hand-back (#875), and an ordinary chat's helpers MUST behave as on release.
- **FR-022**: B4 MUST NOT add a timeout or automatic approval.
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
- **SC-005**: Test 9 passes all 8 stored-facts rows; test 13 passes all rows after the fix.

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
| FR-010 | US-3 | memory named (task board unchanged) | 7, regression |
| FR-011, FR-012, FR-019 | US-4 | who is asked for approval | 9 |
| FR-020 | US-4 | depth does not lose the origin | 13 |
| FR-021 | US-4 | scheduled root stays unattended; ordinary chat helper unchanged | 9c, 9d |
| FR-022 | US-4 | no answer keeps waiting | 9b |
| FR-023 | US-4 | (AS-8) card discoverable after Open in Chat | 14 |
| FR-013 | US-5 | execute_plan note | 8 |
| FR-014, FR-016 | US-6 | steer during redirect delivered once | 10 |
| FR-015 | US-6 | no internal error text reaches the model | 11 |
| FR-017 | US-7 | attendance survives hand-back | 12 |

---

## 15. Parallel map (standing rule 2)

| Lane | Files | Developer | Order |
|---|---|---|---|
| L0 contract (**ON HOLD with B9**; drafted on local branch `teamb/2181-b9-contract`) | `contracts/components/schemas/DelegateCurrentTool.yaml` (new), `DelegateStatusResponse.yaml`, `DelegatePeekResponse.yaml`, `contracts/openapi.yaml` (one registration line); generated `pkg/api/generated/*`, `src/lib/api/generated/*`, `pkg/gateway/inboundschemas/*` | Backend Opus (contract owner = this spec's author) | Only if the B9 reproduction shows the harm and the founder says build |
| L1 delegation control (backend), **now** (posted list, issuecomment-7597510946) | `pkg/tools/delegate.go`, `delegate_run.go`, `delegate_status.go`; `pkg/agent/admission.go`, `steering.go`, `steer_execution_admission.go`, `steer_launcher.go`, `loop_run_turn_tools.go`; `pkg/steer/types.go`, `errors.go`; new tests only `pkg/tools/delegate_2181_test.go`, `pkg/agent/attendance_2181_test.go`, `pkg/agent/steer_redirect_2181_test.go`, `pkg/agent/chat_origin_2181_test.go` (test author) | **Same backend Opus** | After L0 (L0 on hold) |
| L1 **later** (posted list: after the rebase onto #1604 / #2117, and only after asking Team C) | `pkg/agent/task_executor.go` (B4 Run-now entry points `StartOccurrenceRun`, `StartTaskNowAs` only; Team C goes first there), `turn_attendance.go`, `helper_event_delivery.go`, `plan_engine*.go` (B4 attendance); `loop_inbound.go` (only if the #875 test is red); `pkg/tools/task.go`, `pkg/tools/plan.go` (chat-origin carry-forward only if test 13 rows 13.4/13.5 are red; `plan.go` also for the B7 `execute_plan` note) | Same backend Opus | After #2117 and Team C's yes |
| Screens | none up front: B9 has no screen (founder Q1 = A); B4 reuses the run chat's existing approval card and #1604's notice (owned by #1604) | — | — |
| L2 frontend (**conditional**, CA-B4-3) | Opens **only if test 14 stays red** after #2117 lands. Files then decided by the frontend Opus (likely the run-chat entry points `src/components/workspaces/TaskRunsList.tsx`, `OpenInChatButton.tsx`, or the #1604 notice component, coordinated with #1604's owner) | Frontend Opus (standing rule 3), only if opened | After test 14 is red |
| Checks | Test author and checker on models other than the developer's (R3); test-integrity-audit on the final head (R5) | Ladder (GLM first) | Alongside L1 |

One writer per file; the contract has one owner. **Landing date**: set by the Team B lead with the PM (one landing for the epic, standing rule 4). Overlaps (from the design note): rebase after #2117 (`task_executor.go`, `openapi.yaml`) and #2160 (`openapi.yaml`); #1979 starts after this lands.

## 16. Hands-on rows (real model, cost reported; exact landing commit)

| Row | Steps | Pass when |
|---|---|---|
| H-1 (B3) | Set `max_parallel_agents` to 1; ask an agent to start two helpers | Second is queued; the agent's view of the result has no stop advice; no helper is stopped |
| H-2 (B9, on hold) | Ask an agent to delegate a helper that runs `sleep 60` in bash; ask the parent to check on it after 20 s | Parent reports the helper is running `bash` for about 20 s; after the tool ends, no current tool is reported |
| H-3a (B4) | Person presses Run now on a task whose helper needs `bash` under Ask | Approval shows in the run's chat; after approve, the file is produced |
| H-3b (B4) | In a web chat, ask the agent to make and start a plan whose helper needs `bash` under Ask | Approval shows in that chat (and the "needs you" pop-up links to it once #2117 is in) |
| H-3c (B4) | Same task on a schedule | Refused at once; the routine's report names the command and the rule |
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
| O-1 | (resolved) Chief Architect 18:03Z: Q4 = B | — | — |
| A-2 | (resolved) Chief Architect 18:03Z: oldest still running, one object | — | — |
| CA-B4-1 | (closed) Chief Architect, B4 round-2 answers 18:48Z 10 Dec 2026 (coordination repo `decisions/2026-12-10-ca-2181-brief-and-1979-combine.md`, coord `bc5cdce4`): keep `create_task`'s web-chat exclusion; B4 uses `OriginSessionID`; helper depth by carry-forward at creation, never chain walk at approval; test 13 decides | — | — |
| CA-B4-2 | (closed) Chief Architect 18:48Z: `InitiatedBy == nil` is enough; no extra mark; old plans do not matter (greenfield) | — | — |
| CA-B4-3 | (closed) Chief Architect 18:48Z: run chat exists and is reachable; failing test 14 decides; frontend lane only if it stays red (§15 conditional lane); #1263 R5 superseded for person-started runs, named in US-4 | — | — |
| CA-B4-4 | (closed) Chief Architect 18:48Z: agent-started plan or task with no person chat origin is refused at once under (c), naming command and rule, reported via the A7 route | — | — |
| A-3 | Does "running" include the argument-streaming phase? | No; the existing progress line covers it | Accept as written |

## 19. Holdout evaluation scenarios (not in the test plan or matrix)

Kept with the lead for the hands-on validator; not listed here so that the developer and test author do not see them.

## 20. Size (round 2, backend only)

B4 (rule a/b/c), backend developer hours, tests by the test author not included:

| Part | Hours |
|---|---|
| Attendance by "who started the root" for task and plan roots (`turn_attendance.go`), keeping #875 for scheduled roots | 6 |
| Task Run now / Start Task no longer forced unattended (`StartTaskNowAs`, `StartOccurrenceRun`), run kind as the mark | 3 |
| Plan person mark: members of a person-approved/played plan run attended | 4 |
| Approval routed to the origin chat for agent-started roots (case b), reusing the existing approval path | 10 |
| Carry the root person chat forward at creation, only if test 13 rows 13.4/13.5 are red (`create_task` exclusion kept; `OriginSessionID` already stored) | 4 |
| Case (c) refusal text naming command and rule, reported on the A7 path | 4 |
| Developer-side test fixes, race reruns (`-count=3`), review fixes | 6 |
| Case (c) with no source chat: route the refusal notice to #1604's notification-centre entry once #1604 lands (A7 ruling 18:06Z) | 2 |
| **B4 total** | **about 39 (range 33 to 45)** — round 3: unchanged in total (stamping 6 → 4 h, plus 2 h for the no-source-chat notice) |

Conditional frontend lane (only if test 14 is red): about 6 to 10 h of frontend Opus time, not in the total above.

Contract change for B4: 🔶 none expected — the approval card and run chat already exist, `Plan.InitiatedBy` and the task run kind are disk-only, and #1604's pop-up contract is #1604's. CA-B4-2 needs no new mark. If test 14 is red, the conditional frontend lane may need a field on #1604's notice frame, which #1604's contract owner writes first.

Revised epic total without B9 (developer hours, backend):

| Item | Design note | Round 2 | Why |
|---|---|---|---|
| L0 contract | 2 | 0 | Only B9 needed a contract; it is on hold |
| B3 | 8 | 3 | Text only (Q3 = B) |
| B7 | 3 | 3 | — |
| B2 | 12 | 4 | Message only (Q4 = B, reader unchanged) |
| B9 | 10 | 0 (+ reproduction test by the test author) | On hold |
| #1214 | 10 | 10 | — |
| #875 | 4 | 4 (2 if already fixed) | — |
| B4 | 6 | 39 | Founder Q2 NOT A + Chief Architect rule a/b/c |
| **Total** | **about 55** | **about 63 (range 57 to 69)** | plus about 14 to 18 h of test author, checker, review, audit and hands-on alongside |
