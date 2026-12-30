# All work is a task (#2492)

**Status:** Draft for decisions and review; not authorization to build.

## 1. Open decisions

Only the decided rows of the requirements register are requirements here. An option below is not a default. Do not start a build step that depends on an unresolved row. The design proposals and conditional acceptance cases are included so their effects can be reviewed before a choice is made.

| Requirement | What depends on the decision | Affected sections |
|---|---|---|
| R08 | Remove per-connection depth, retain one global limit of 10, and handle existing settings. | 3, 5, 7–8, 12 |
| R14 | Whether a Board task stays on the Board after admission and completion. | 2, 8–9, 12 |
| R24 | Priority, due date, tags and tries on the form; which priority feeds queue ordering. | 2–3, 7–9, 12 |
| R29 | Retiring stream, second description and action; what to do with existing values. | 5, 7–9, 12 |
| R30 | Workflow-only dependencies and graph; treatment of existing standalone dependencies. | 2, 5, 7–9, 12 |
| R31 | Which fields start expanded and which are behind More options. | 9, 12 |
| R32 | Save and Save and start labels and paths, including failure and any retained draft. | 2, 7–9, 11–12 |
| R36 | Pre-work criteria author and timing; do not treat the proposal as an approved authoring rule. | 2, 7–9, 11–12 |
| R37 | A workflow-level criteria list and conversion of existing workflow criteria. | 3, 5, 7–9, 12 |
| R41 | In-run criteria edits and visible revision history; existing edit restrictions remain until changed. | 2–3, 7–9, 11–12 |
| R46 | Recovery of a running/waiting task; B2 restart tests are specified, not approved for building. | 2, 4, 8–9, 11–12 |
| R48 (partial) | Card, runs, schedules and chats together at the Settings age are the settled portion; uploads, Git copy and child tasks are not. Ownership and preservation of other artifacts need confirmation. | 2, 5–6, 8–9, 12–13 |
| R49 | Eligibility exclusions for live, waiting, blocked and enabled schedules. | 2, 6, 9, 12–13 |
| R50 | Preservation of workspace files, memory, notes and the result in the initiating chat; expired-link behavior. | 6, 9, 12–13 |
| R52 | Always-new recurring chat, last-result handover, old-run-only cleanup and whether the scheduled-only reuse switch is kept. | 2, 4–9, 11–13 |
| R54 | One-time conversion, boot and recovery commands, backup and restore support. | 5, 8, 10–13 |
| R59 | Website login ownership and approval UI; whether #2465 belongs to this change. | 5, 7–9, 11–13 |
| R65 | Automatic retry by origin, attempt settlement and failure reporting. | 2–4, 7–9, 11–12 |
| R66 | Escalation if an agent does not answer in time. | 2, 4, 7–9, 12 |
| R67 | Retention of tasks with Git changes not yet in the project. | 5–6, 9, 12–13 |
| R68 | Question and continuation limits for external workers. | 2–4, 7–9, 12 |
| R69 | Manager cardinality, selection, missing manager, report routing, edit rights and first question recipient. No override to R39, R42, R43, R45 or H04 is approved. | 2–5, 7–9, 12–13 |
| H07 | Open versus Resume from Activity; legacy history and continuation. | 2, 5, 7, 9, 11–12 |
| P10 | Waiting placement and combined finished list details, including rows that cannot show the idle icon by themselves. | 2, 8–9, 12 |

### Scope and source snapshots

One task kind for handed-over work. Assign an agent to a task, not a task to an agent record. A workflow is a separate object composed of tasks. The check is on by default, not another task type. Work too small to hand over stays with the agent and its tools. This is one complete landing, not a series of feature releases; reusable workflows (#2427) follow it. Heartbeat and ordinary chat are not handed-over tasks. Ordinary Stop, Stop All and permission handling retain their existing scope (R01–R07, R51, R53, R55–R56, R60, H04–H05).

Read against release `dbec1bfaf00899cda2df5d41e3399e7003d2d88f`, #2305 / PR #2488 `211f3e04c5148cd9575a6c57a960afe1a351deff`, and #2313 part 1 / PR #2495 `47cc64211e09574bc8395ea27b1de71f52eb920c`. The two PRs are separate source snapshots, not a combined build. Requirements register v1 establishes authority; engine design v5 and screens design v2 guide the solution. B1–B5 and M1–M12 refer to the design review checks. Where implementation and design differ, distinguish today's behavior from proposed behavior. Code and acceptance tests have not been run for this draft.

## 2. Task state and authority

The card owns the saved order, assignment, planning stage and last result. A run owns one execution, including the attempt and its current chat; the chat lifecycle owns the open question and continuation state. A calendar date resolves through the series and occurrence to one run, not the latest chat on the card. If the run cannot be read, show an error, not Done. Keep card ID, run ID, occurrence, attempt and execution generation distinct. Updates from an older generation do not settle the current one (E§2, M2, M7–M8; `pkg/task/run_store.go::RebindOpenRun`).

| State | Entry; actor | Exit and durable effect | Stop, delete, restart or answer |
|---|---|---|---|
| Not started | Person or permitted creator saves a card; it may have no assignee. No run or chat is required. | Authorized start with an assignee opens a run and records the actual starter, chat and origin. Admission sets Queued or Running. Refused immediate agent start leaves no orphan card. | No active run to Stop or answer. Authorized delete starts removal. A restart is not a start. |
| Queued | Start accepted; or a current run has a continuation waiting for capacity. Save run, generation and queue identity, with any answer handoff. | Shared admission rechecks current execution and workflow state before starting; only admission marks Running. | Stop cancels queued work without a running turn. Delete fences it per §6. No ordinary answer unless addressing the still-current question; duplicates refuse. Restart of an open run is R46. |
| Running | Shared queue admits a current generation; save the run/chat binding and Running. | Turns, messages and claims use this chat. A question parks; accepted completion settles once; Stop or failure records its own outcome. | Permitted follow-up queues or interrupts the targeted turn; not an answer to a closed question. Stop settles the current execution; delete uses §6. Host restart recovery is R46. |
| Waiting on its own tasks | Parent turn ends with descendants still open; release capacity without settling the parent. | May run a turn to answer a child even while its own work cannot finish; child settlement or a message can wake it. | Stop uses the existing parent graph. Delete uses §6. Count a parent only while actually running in the chat's running count (H02); Board label proposal in §9. |
| Waiting/Blocked: ordinary question | Assigned agent saves the question and its reason before delivery; run stays open and releases capacity. Starter agent gets it, else the person (R42–R45). | A valid answer for the current question enters §4. Denial as a text answer is not permission denial. A scheduled date skips while this run stays open (R44). | Stop/delete cancels an unstarted answer and closes the wait; stale answer refuses. Retaining the wait through host restart is R46; an agent timeout fallback is R66. |
| Waiting: permission | Existing approval flow requests a decision for a specific action. Preserve permission audience, pending card and Allow/Deny (H05); approval waiting returns capacity as in #2488. | A decision goes through the approval path, not through task text. Explicit or automatic denial is returned as the step result; neither implies task success. | Existing Stop and approval effects remain. Old approval cannot authorize a different step. Restart replay/invalidation is a separate open compatibility question (§14). |
| Done | Current eligible claim and matching verdict, or final answer with Check off and no unfinished children. Save run, card result and report. | Eligible new message can continue prior work in its chat (R04/R10); do not change the settled outcome retroactively. Distinguish continuation from a fresh manual run. | No pending answer or live Stop. Authorized delete uses §6. Host restart does not rerun settled work. Exact run-row semantics for late follow-up: §14. |
| Failed | Current execution settles unsuccessfully with saved reason and result; do not mark a parked task Failed simply for needing an answer. | An authorized Start again opens a new run. Automatic retry origin and eligible same-chat follow-up are not decided by this row (R65; §7). | No open answer or running turn. Delete uses §6. Host restart is not a fresh attempt. |
| Stopped | Authorized Stop wins before terminal settlement. Save Stop reason and close that execution; no late result, answer or queued turn can revive it. | Authorized explicit Start again is a new run; a permitted message continuation is a separate operation, subject to saved chat/runtime and §14. | No late answer, restart or retry defeats Stop. Delete uses §6. Person's Stop and Stop All remain H04. |
| Interrupted by process restart | Distinguish from person's Stop. Use last durable state, not a guessed Done result. | Existing baseline native helper and task recovery differ; proposed continuation is conditional on R46 and §4, with external-worker boundary R68. | If Stop/delete already won, do not recover work. For a live approval see §4. |
| Being removed / removed | Authorized removal reserves the card or selected run artifacts before changes (§6). | Remove in order, finish interrupted reservations before exposing a completed delete. Notify authorized views on commit. | No start, answer, edit or schedule can bind a reserved whole card. Recheck references for selective pruning. |

**Controls and authority.** A person or the creating agent can edit the task definition, within the applicable lifecycle limits; a worker records its sanctioned to-dos, progress, evidence and result, not someone else's order. Tool permissions and validated scope still apply (R39–R40). Creator, verified starter, assignee, origin, approval audience, execution parent and proposed manager are not interchangeable. The display link to a parent task is not a dependency, and is not authority to change the Stop graph. Preserve the actual starter chat for agent starts, and the old no-parent isolation of both manual and scheduled isolated tasks; a worker with no main chat does not gain a Stop edge through a reporting destination. Do not assign new manager rights while R69 is open. See `pkg/agent/task_run_mode.go::deriveTaskRunMode` and `pkg/agent/stop_session.go::stopSessionAccepted` (B5).

**Criteria.** Judge on by default (R05). A checked task cannot be admitted without saved criteria and successful goal activation; return a visible refusal if activation fails rather than doing unchecked work. With Check off, pass any criteria as context and do not call the Judge or run their commands. For tasks and chat goals, keep a single list of plain criteria, with optional command and successful exit zero; remove kinds, exit-code inputs, tool counts and the built-in content floor, not execution permissions (R17/R23/R28/R33–R35/R38). Suggestions can be edited. In-run edits and visible change history are R41; bind any accepted update and corresponding verdict to the matching criteria revision (M4). Workflow-level criteria are R37.

**Retry proposal only (R65).** A retry would preserve run and occurrence while rebinding the attempt chat with a handover; process restart would not consume an attempt. A later manual start would create a new run, and an agent starter would decide its own retry. Define attempt/stop budget and rights before shipping this change (§14).
