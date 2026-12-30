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
| R70 | Whether an ordinary local task an agent saves for later waits in Inbox instead of going to auto-starting Next. Existing scheduled and cross-workspace Inbox routing is unchanged. | 2–3, 7–9, 12–13 |
| H07 | Open versus Resume from Activity; legacy history and continuation. | 2, 5, 7, 9, 11–12 |
| P10 | Waiting placement and combined finished list details, including rows that cannot show the idle icon by themselves. | 2, 8–9, 12 |

### Scope and source snapshots

One task kind for handed-over work. Assign an agent to a task, not a task to an agent record. A workflow is a separate object composed of tasks. The check is on by default, not another task type. Work too small to hand over stays with the agent and its tools. This is one complete landing, not a series of feature releases; reusable workflows (#2427) follow it. Heartbeat and ordinary chat are not handed-over tasks. Ordinary Stop, Stop All and permission handling retain their existing scope (R01–R07, R51, R53, R55–R56, R60, H04–H05).

Read against release `dbec1bfaf00899cda2df5d41e3399e7003d2d88f`, #2305 / PR #2488 `211f3e04c5148cd9575a6c57a960afe1a351deff`, and #2313 part 1 / PR #2495 `47cc64211e09574bc8395ea27b1de71f52eb920c`. The two PRs are separate source snapshots, not a combined build. Requirements register v1 establishes authority; engine design v5 and screens design v2 guide the solution, with the subsequent engine/screen clarifications (revision `724f429d36c4bf7ed97f91cd01b8f491437da968`) and open R70 (revision `bf2ac611b3024e55be145be6f87b8680f881d470`). B1–B5 and M1–M12 refer to the design review checks. Where implementation and design differ, distinguish today's behavior from proposed behavior. Code and acceptance tests have not been run for this draft.

## 2. Task state and authority

The card owns the saved order, assignment, planning stage and last result. A run owns one execution, including the attempt and its current chat; the chat lifecycle owns the open question and continuation state. A calendar date resolves through the series and occurrence to one run, not the latest chat on the card. If the run cannot be read, show an error, not Done. Keep card ID, run ID, occurrence, attempt and execution generation distinct. Updates from an older generation do not settle the current one (E§2, M2, M7–M8; `pkg/task/run_store.go::RebindOpenRun`).

| State | Entry; actor | Exit and durable effect | Stop, delete, restart or answer |
|---|---|---|---|
| Not started — Inbox | A person saves a card; it may have no assignee. Existing scheduled and cross-workspace deliveries also use Inbox. No run or chat is required. | Authorized start with an assignee opens a run and records the actual starter, chat and origin. Admission sets Queued or Running. Refused immediate agent start leaves no orphan card. | No active run to Stop or answer. Authorized delete starts removal. A restart is not a start. |
| Up next — Next | A card is made ready; ordinary local agent create lands here today. | The drain checks once a minute, selects by priority and can pick one eligible card per agent per tick. No assignment means no automatic start; a person can start an eligible card now. | No active run to answer or Stop. Delete uses §6. R70 would change only where an agent saves for later, not the Next drain. |
| Queued | Start accepted; or a current run has a continuation waiting for capacity. Save run, generation and queue identity, with any answer handoff. | Shared admission rechecks current execution and workflow state before starting; only admission marks Running. | Stop cancels queued work without a running turn. Delete fences it per §6. No ordinary answer unless addressing the still-current question; duplicates refuse. Restart of an open run is R46. |
| Running | Shared queue admits a current generation; save the run/chat binding and Running. | Turns, messages and claims use this chat. A question parks; accepted completion settles once; Stop or failure records its own outcome. | Permitted follow-up queues or interrupts the targeted turn; not an answer to a closed question. Stop settles the current execution; delete uses §6. Host restart recovery is R46. |
| Waiting on its own tasks | Parent turn ends with descendants still open; release capacity without settling the parent. | May run a turn to answer a child even while its own work cannot finish; child settlement or a message can wake it. | Stop uses the existing parent graph. Delete uses §6. Count a parent only while actually running in the chat's running count (H02); Board label proposal in §9. |
| Waiting/Blocked: ordinary question | Assigned agent saves the question and its reason before delivery; run stays open and releases capacity. Starter agent gets it, else the person (R42–R45). | A valid answer for the current question enters §4. Denial as a text answer is not permission denial. A scheduled date skips while this run stays open (R44). | Stop/delete cancels an unstarted answer and closes the wait; stale answer refuses. Retaining the wait through host restart is R46; an agent timeout fallback is R66. |
| Waiting: permission | Existing approval flow requests a decision for a specific action. Preserve permission audience, pending card and Allow/Deny (H05); approval waiting returns capacity as in #2488. | A decision goes through the approval path, not through task text. Explicit or automatic denial is returned as the step result; neither implies task success. | Existing Stop and approval effects remain. Old approval cannot authorize a different step. On process restart, close the old approval; if the same step is still needed, it must ask again. |
| Done | Current eligible claim and matching verdict, or final answer with Check off and no unfinished children. Save run, card result and report. | Eligible new message can continue prior work in its chat (R04/R10); do not change the settled outcome retroactively. Distinguish continuation from a fresh manual run. | No pending answer or live Stop. Authorized delete uses §6. Host restart does not rerun settled work. Exact run-row semantics for late follow-up: §14. |
| Failed | Current execution settles unsuccessfully with saved reason and result; do not mark a parked task Failed simply for needing an answer. | Start again keeps the existing fresh-run path for an ordinary failed task (`runTask`), not the user-stopped restart endpoint. Automatic retry origin and eligible same-chat follow-up are not decided by this row (R65; §7). | No open answer or running turn. Delete uses §6. Host restart is not a fresh attempt. |
| Stopped | Authorized Stop wins before terminal settlement. Save Stop reason and close that execution; no late result, answer or queued turn can revive it. | Start again on a user-stopped task keeps the existing `restartTask` gate; a permitted message continuation is a separate operation, subject to saved chat/runtime and §14. | No late answer, restart or retry defeats Stop. Delete uses §6. Person's Stop and Stop All remain H04. |
| Interrupted by process restart | Distinguish from person's Stop. Use last durable state, not a guessed Done result. | Existing baseline native helper and task recovery differ; proposed continuation is conditional on R46 and §4, with external-worker boundary R68. | If Stop/delete already won, do not recover work. For a live approval see §4. |
| Being removed / removed | Authorized removal reserves the card or selected run artifacts before changes (§6). | Remove in order, finish interrupted reservations before exposing a completed delete. Notify authorized views on commit. | No start, answer, edit or schedule can bind a reserved whole card. Recheck references for selective pruning. |

**Controls and authority.** A person or the creating agent can edit the task definition, within the applicable lifecycle limits; a worker records its sanctioned to-dos, progress, evidence and result, not someone else's order. Tool permissions and validated scope still apply (R39–R40). Creator, verified starter, assignee, origin, approval audience, execution parent and proposed manager are not interchangeable. The display link to a parent task is not a dependency, and is not authority to change the Stop graph. Preserve the actual starter chat for agent starts, and the old no-parent isolation of both manual and scheduled isolated tasks; a worker with no main chat does not gain a Stop edge through a reporting destination. Do not assign new manager rights while R69 is open. See `pkg/agent/task_run_mode.go::deriveTaskRunMode` and `pkg/agent/stop_session.go::stopSessionAccepted` (B5).

**Criteria.** Judge on by default (R05). A checked task cannot be admitted without saved criteria and successful goal activation; return a visible refusal if activation fails rather than doing unchecked work. With Check off, pass any criteria as context and do not call the Judge or run their commands. For tasks and chat goals, keep a single list of plain criteria, with optional command and successful exit zero; remove kinds, exit-code inputs, tool counts and the built-in content floor, not execution permissions (R17/R23/R28/R33–R35/R38). Suggestions can be edited. In-run edits and visible change history are R41; bind any accepted update and corresponding verdict to the matching criteria revision (M4). Workflow-level criteria are R37.

**Retry proposal only (R65).** A retry would preserve run and occurrence while rebinding the attempt chat with a handover; process restart would not consume an attempt. A later manual start would create a new run, and an agent starter would decide its own retry. Define attempt/stop budget and rights before shipping this change (§14).

## 3. One execution path; four retained jobs (B1)

Reuse steered-session turns and the goal engine. Keep the workflow coordinator, run/card storage, schedule and Board. Do not retain the old dedicated task loop, task queue or per-task Judge caller. Do not move all prior helper features to the old task loop or add a third engine: that would duplicate continuation and wait handling. The sole task-run adapter (`pkg/agent/task_run_edges.go`, proposed) contains the four seams below; shared execution or the goal engine invokes them, not an adapter loop of its own. See **A sub-agent is a session steered by another session**, D1, and **Unified goal / plan / subagent system — one goal core, three bindings** (R01–R05; E§1, B1).

| Retained job | Owner and present integration seam | Retirement proof (given / when / then) |
|---|---|---|
| Recheck workflow dispatch and dependencies at the front of the queue | Task admission edge, called by shared admission. `task_executor.go::requirePlanExecuting`; `admission.go::releaseLocked`. | **B1.1** Given a queued member, when its workflow pauses, stops or dependency ceases to be satisfied before dequeue, that member does not start. No turn or admission claim escapes the gate; a still-eligible member can start. |
| Normalize an external closing line to the same claim used for a native turn | Task claim edge normalizes only; goal engine consumes and judges. `task_run_loop.go::resolveRunClaim`, `task_completion_signal.go::parseTaskCompletionSignal`, `goal_loop.go::checkEligibility`. | **B1.2** Given a checked task with a saved current claim, for native, Claude Code, Codex and OpenCode, then exactly one verdict is requested and applied. No claim is not proof of success; unchecked does not call Judge. |
| Carry accepted steering into the live external conversation | Task edge supplies interruption and routing; `steer_turn_drain.go::continueSteeredTurn` owns consumption before settlement/Judge. Today `external_run_delivery.go::deliverExternalCLIInput` and `task_executor_run.go::processTaskDirectExternalCLI` divide intake and continuation. | **B1.3** Given a message just before external closing, when the native conversation ID is known, then consume the message in that same live conversation before counting the closing line. With no ID yet, don't interrupt early; with a stopped or superseded run, don't resume. Verify all three adapters. |
| Settle the task and preserve the workflow checkpoint | Task terminal edge, fed by goal engine or unchecked completion. Save verdict, save workflow Git checkpoint where applicable, close run, update card, then report. `task_executor_judge.go::completeTaskWithResult` / `recordEvidenceBoundary`, `plan_engine_commit_resolver.go::LastMemberCommit`. | **B1.4** Given a workflow task with materialized checkpoint evidence, when Play continues, then it uses that checkpoint rather than starting from scratch. Force a late verdict racing Stop or a newer instruction; only the current execution settles and reports once. |

**Queue and progress.** One shared capacity setting and no retained task semaphore. A parked run keeps no place; inability to finish while a child lives is not inability to process the child's question. `steer_completion.go::hasRunningOrQueuedDescendant` is a finish check. Test one place with A → B → question to A → answer → both finish, and ten parked runs with two places plus new work. Test that a single pending continuation cannot claim more than one place. Keep the two current orders: pick eligible Next cards by priority then creation age (`pkg/task/store.go::List` and `pkg/agent/task_executor.go::CheckQueuedTasks`); among started work awaiting a place, admit the oldest eligible first (`pkg/agent/admission.go::releaseLocked`). A card in Next can wait behind more urgent cards; an answered task has no special queue. This is independent of which fields R24 exposes. The Next drain is a fifth entry alongside person, agent, calendar and workflow; all use the shared start path.

**Scope of Judge ownership.** One task/goal adjudication path replaces the task-specific caller. Preserve the separate workflow orchestration of its members (R03); any changes to workflow-level adjudication require R37 and the integration clarification in §14. Existing architecture described in **As-Is Architecture**, flows 4, 6, 7 and 9; the code sources above take precedence. Static call-site inventory suggests high impact across tool handoff, workflow Play, calendar dispatch, boot and browser projections; not a measured graph impact.

## 4. From answer to turn (B2)

Save the question, current run/generation and question identity before notifying. Use the actual starting chat for an agent; a person-started or calendar-started task, or a missing starter agent, asks the person on the task chat, card and notification. The visible answer field carries a hidden question identity; the agent echoes it. Authenticate and match it before reserving an open question. Duplicate or stale answers do not answer the next question. A refusal or accepted answer that cannot wake the run is visible to the sender. Current correlation semantics are in `pkg/tools/delegate_respond.go::checkCorrelation` and `pkg/session/message_inbox.go::ReserveAnswer` (R11/R42–R45/R61).

Serialize answer, admission boundary, Stop, delete and calendar fire under the task's lock. An open run owns its occurrence from start to settlement, including after an answer but before admission; each conflicting date records one skip, with no second run, and other tasks progress. A matching answer is accepted only after (a) is durable. E§4 and B2 propose this recovery table; process-restart continuation is conditional on R46.

| Save | Durable record | Restart after the save |
|---|---|---|
| a. Accept | Authorized answer and pending continuation for exact task/run/generation/question. | Rearm this one continuation. If Stop/delete became durable before (b), cancel the wake and tell the sender. A calendar date while this run is open records a skip. |
| b. Admit and append | When capacity is granted, append the answer to the same chat with a fixed message ID derived from run and question; retrying the append is a no-op. | Recognize the message without appending it again. Still carry that same input into the continuation if no worker has consumed it. Transcript presence is not proof of worker delivery. |
| c. Begin | Close the question and save Running for the current execution. | Recover the same pending input by fixed message ID if it was not handed off. Otherwise recover the interrupted turn from durable history; if an external side effect may already have occurred, say it is uncertain and check before repeating. The Running flag alone is not proof of worker delivery. Recheck a later durable Stop before execution. |

**B2 restart test (conditional on R46):** For an answered scheduled task, stop after each of (a), (b), and (c), including precisely after (c) but before the worker sees input; on restart expect one answer message, one continuation that actually receives that answer, and one recorded skip if the calendar fires while the run is open. In a separate branch, save Stop/delete before (b); expect no continuation and a refusal visible to the sender.

Also test a second window with an old question, a reply while the starter is busy, an ordinary message or approval decision incorrectly sent as an answer, and a durable Stop after (c) before worker delivery. Count input at the worker boundary, not just transcript rows. Plant a fault that drops the input after the transcript append and another that starts it twice; the respective assertions must fail. Restart with a settled step and with an uncertain external result: known work is not repeated and unknown effect is not presented as success.

#2488 `pkg/agent/task_run_place.go::askWithPlaceGivenBack` lends capacity around a live approval, not a saved text-question continuation. Keep Allow/Deny and the existing permission checks (H05). E§4 requires closing an outstanding permission card on restart and asking again if needed; the former approval cannot be reused. Prove H05 preservation while the process remains live, separately from this restart case. Native helper boot recovery currently excludes task-origin and external runs (`pkg/agent/boot_helper_resume.go::resumeRestartHelper`). Do not claim that restarting the service automatically resumes the native external conversation. External blocked-at-turn-end and restart behavior remain under R68; assistant-recipient timeout is R66.

## 5. Conditional conversion and naming (B3)

R53 decides the semantic rename. R54 is still open; the offline conversion, backup and startup rule below are a proposal, not a general upgrade policy. Do not silently decide the separate legacy-helper scope (M12), R29/R30, R37, R48/R52, R59 or R69 while converting. Reuse existing validation for typed records and references. Source examples: `pkg/gateway/gateway_boot.go::setupPlans` opens both stores; `pkg/agent/task_interrupted.go::recoverInterruptedTask` does not establish that every run and start order is settled.

1. With the old service stopped and its autostart off, check both facts before writing. Scan cards, runs, chats/lifecycle, questions and approvals, goals, workflows and intent store, calendars and occurrence history together. If anything runs, waits, asks, is queued, or has an outstanding start order, list and refuse; settle it under the old version. Report unreadable/inconsistent input rather than counting it as idle. Enabled schedules with no open execution can be converted.
2. Stage a copy beside the live data folder. Do not mutate the source or reuse an abandoned unmarked copy.
3. Validate IDs, ownership, links and counts across workflows, tasks, runs and chats against the old data, accounting explicitly for representation changes such as moving hidden to-dos. Write the new format stamp into the validated copy and make the copy durable before publication.
4. Persist the sibling switching note with the live, backup and staged names before either rename. Make each rename durable before the next: live to backup, then stamped copy to live. Write the done marker only after the new live name is durable. Never overwrite an unexpected folder or choose from timestamps.
5. Rerunning the same command consults the note and folders; see table. A crash during a retry follows the same table.
6. New-version startup refuses while switching is incomplete, or when the format is unknown or missing on an existing data folder. Fresh setup initializes its own format; it cannot treat an interrupted conversion as a fresh setup. Surface the next authorized action.
7. Keep the backup untouched. To return to it, use the matching old version; new records written after the switch will not be in that backup. On restoring older data, run the same preflight and conversion to move forward (#1094).

| Found | Do |
|---|---|
| No note; old live folder intact, possibly with an abandoned staging copy | Nothing was published: preflight and stage a new copy. |
| Switching note; old live in place, validated staged copy present, backup not yet published | Complete both renames in order. |
| Switching note; no live folder, untouched backup and validated copy present | Publish the copy, then mark done. |
| Switching note; expected stamped live folder in place with untouched backup | Mark done; no second rename. |
| Done note and expected live/backup | No further rename. |
| Any inconsistent, unreadable or ambiguous combination | Refuse, report the observed state and leave folders unchanged. |

**Schedules.** Preserve next date and recorded skips. Reconcile owed dates against the actual occurrence-to-run index: carry a still-owed date only if no run already represents it. Use the same rule after old-backup restore and at first boot. Do not infer either from a terminal-looking card. See `pkg/agent/task_trigger_boot_hold.go::runHeldFire` and `pkg/task/run_store.go::RecordSkippedOccurrence`.

**B3 test (conditional on R54):** Interrupt after each numbered boundary and after each separate write or rename in step 4, including during recovery; rerun the same command and expect one validated live folder, an untouched backup, and no new-version boot before publication completes. Restore the old backup and repeat: a pending workflow start on an otherwise terminal-looking card must block preflight, and after it is settled, an owed occurrence with an existing run must not run again while an owed occurrence with no run must run once.

**Fixture variants:** draft and terminal records; open native and external runs; queued starts; ordinary unanswered question; pending approval and approved-but-not-admitted; workflow start intent; malformed, unreadable and unknown format; unexpected folder at each publication state; on/off recurrence, skipped date, and old and new date-to-run linkage. Assert that refusal leaves the input unchanged. For B5, manually run an old isolated task and an otherwise identical non-isolated task assigned to the same agent with a main chat, before and after conversion; Stop All from that main chat stops only the non-isolated task in both versions. Repeat for scheduled tasks and compare verified origin, attendance and Auto decisions rather than display position.

| Old | New or disposition |
|---|---|
| Product Plans, `plans` store and `plan_intents` store, workflow engine/store, `plan_id`, `plan_phase`, plan list/restart wrappers | Workflows, `workflows`, `workflow_intents`, workflow engine/store, `workflow_id`, `workflow_phase`, `workflows`/`workflow` wrappers. Keep identities, links, validated state and intent history; if a record cannot be carried forward faithfully, stop. Preserve actual workflow owner and origin; those are not the execution starter. |
| Live Workflow guided-setup input (`workflow_start` / `WorkflowStart`) | Guided setup; exact wire-name proposal and address inventory in §8. Ordinary planning language is not rewritten. |
| Task `dod`; goal `dod`; plan `dod` | One list for task and chat goal (R33): bring over authored sentences, omit only known built-in floor content, retain prior readable history. Workflow list is R37, not decided by the rename. |
| Criterion `kind`, `judgment`, `check` exit expectation, `behavior` counts | Plain text and optional command. Under an approved conversion, preserve behavior of historical nonzero exit expectations or refuse that item; do not silently make a formerly successful command fail. Implementation form and handling of ambiguous entries: §14. |
| `scratchpad`, `origin_session_id`, `origin_call_id` on hidden to-do cards | Move the list to its owning chat or task. Validate its owner before dropping the synthetic card; do not delete ordinary provenance. |
| Task `surface`; legacy `run_isolated` | Server-derived `on_board` for new cards; mapping existing `surface` values must preserve supported discoverability. Preserve old no-parent isolation independently of the scheduled-chat setting; new normal forms do not show it. If R52 is declined, scheduled tasks default to a new chat; converted recurring worker tasks use the existing chat and other converted tasks default on. R14 and the legacy visibility mapping question in §14 remain open. |
| Task `description`, `action`, `stream`; `blocked_by`; `write_set`, `is_join` | R29/R30 govern retirement and standalone dependencies. Hide server-only workflow assembly fields from the form (R26); retain their named workflow-authoring path unless decided otherwise. |
| Legacy helper sessions and saved messages | Settled and resumable histories remain readable under the proposed conversion. Whether to give eligible legacy work task IDs or to retain it only as chat history is open (M12/H07/R10). Open legacy work blocks preflight. Unknown or invalid links are not silently dropped. |
| `delegate` actions, six plan tools, ordinary task and goal tools | §7 action and policy tables apply to **both** the global ceiling and every agent's explicit overrides. Preserve restrictions across collisions; local agent policies cannot weaken the global ceiling. List each Allow lost to a stricter setting in the conversion report. Do not install a second policy default layer or remap retired keys on ordinary config load. Package **Export plan** and its distinct addresses are unchanged. |
| `subagent_*`, `helper_event`, `plan_status`, task links/addresses, Board and notifications wording | §8 is the exact-name inventory; retain authorized readers for stored history and migrate or decode legacy entries rather than losing them (H06/R34/R64). Do not carry approval decisions into a new question. |

## 6. Cleanup by ownership and reservation (B4)

R47 includes task cleanup. R48 settles one age in Settings for card, runs, schedules and chats; keep ordinary personal chat retention as it is (R51). Silence about an artifact is not permission to remove it. E§7 replaces the independent task-related sweeps; today see `pkg/gateway/retention_goroutine.go::executeSweepTick`, `pkg/gateway/rest_tasks.go::handleTaskDelete` and `pkg/tools/task.go::TaskDeleteTool.Execute`.

| Item | Ownership and removal gate |
|---|---|
| Card, runs, schedule, task-run chats | Task identity and saved references, not filename age; never remove a chat with a surviving owner. An enabled recurring task remains enabled during run-only pruning. |
| Lifecycle state, question/wake and task-bound criteria/result evidence | Follow the task/run/chat that owns them; close outstanding obligations before settling a removal. Confirm any loose-artifact expansion of R48 before it is enabled. |
| Shared/reusable chat | If reuse is kept, never reserve the selected reusable chat while its schedule is on, even if its last run is old. Prune eligible old run rows, not their shared chat. No fallback to a new chat. R52 can change the scheduled product option, not the survival of a live reference. |
| Uploads, offloaded tool results, Git copy and child tasks | Identify by task ownership and surviving references; exact automatic deletion scope is open (R48/R67); a link alone does not make another task disposable. No automatic child cascade is authorized by this draft. |
| Workspace files, memory, notes, result in originating chat | Proposed to stay; expired link proposed under R50. Do not remove anything here on the strength of the draft. Ordinary chat retention stays independent. |
| Eligible age, live or blocked work, enabled schedule, young workflow, unmerged Git work | E§7 proposes aging from last activity and the listed exclusions. R49/R67 are open; do not turn those proposals into a default or assume permission to touch active or shared records. |

**Order.** One removal coordinator for permitted REST, tool and age deletion, not three competing mutation paths. Under the same lock as start and artifact attachment, recheck scope, eligibility and surviving references. For whole-task removal persist a reservation on the card first; fence start, answer, edit and scheduling. For selected old runs reserve just eligible runs and artifacts, not the live recurring card. A new run cannot bind a reserved artifact until cleanup completes or resumes. Settle/remove the reserved dependencies and owned records; remove the card last for whole-task deletion. A restart finds reservations and continues idempotently; partial work is not reported as success. Publish a single authorized invalidation on committed removal (including after restart) and reconcile on reconnect. Keep unavailability distinct from an empty list. Exact active manual-deletion behavior is an open contract question (§14).

**B4 test:** With chat reuse selected, race the next occurrence against old-run pruning in both orders and restart immediately after the reservation; expect no surviving run to lose its chat, the schedule to stay enabled, and the next occurrence to follow the approved chat-reuse rule. In the v5 reuse branch, assert that the chat ID is unchanged and only the eligible run rows were removed. Also force a start to win before whole-task reservation, an attachment attempt after reservation, and a crash at each cleanup boundary. Check ordinary chat retention separately, and repeat the two-window/reconnect invalidation case for REST, agent and age deletion. Plant a stale-reference check and a missing reservation; the corresponding race tests must fail.

## 7. Agent tools, policies and field parity

The fields and results below are specification shapes for review, not implemented wire names. Use verified task ID and calling context, enforce current permissions and field authority, and return a clear outcome for invalid, unavailable, stale or refused requests. A refusal must not partially apply the call or imply dispatch. Keep attachments and accepted input saved before delivery. Task identity does not grant access to chat history or artifacts. R06: the prompt and tool descriptions tell agents to use their own tools for work too small to hand over.

| Tool | Input and result | Refusals / boundary |
|---|---|---|
| `create_task` | `prompt`, optional `title`, assignee and scoped editable fields below; `start` now/later. Until R70 is decided, keep the current local Next behavior and existing Inbox exceptions for scheduled or cross-workspace delivery. Returns task ID, saved card and a true draft/queued/running outcome (and run/chat identity when available). | Missing order, out-of-scope references/assignment, missing start-ready assignee or failed checked activation; no orphan on refused immediate agent start. Omitted title uses the same suggestion/fallback as form; no impersonation. |
| `message_task` (new) | `task_id`, text and/or typed attachment references; optional `question_id` when answering and `interrupt` for a targeted redirect. Returns saved message identity, accepted/queued/delivered status or refusal; see §4 for answer receipt and later failure. | Unauthorized target/reference, stale generation/question, stop/delete fence, absent saved chat/copy/runtime or invalid input. No silent loss near settlement; no redirect of descendants. Writing to an eligible finished task continues in its existing chat; precise run-row and failed-work eligibility rules are open (§14). |
| `get_task` | `task_id`, optional `fields`; authorized saved card, run and state, reason, progress, checkpoint/Git-copy disposition, unanswered question, delivery/refusal state, final result/evidence. Read only. | Unknown/inaccessible ID and storage trouble are not an empty success; no wake. |
| `list_tasks` | Existing scoped filters where applicable. Put caller's own work first, including its earlier finished work from other chats; keep direct-child Activity separate. Return task IDs and state, including state read errors where applicable. | Unauthorized workspace, invalid filters, stale/missing record; do not broaden access to other tasks. Exact paging/defaults open (§14). |
| `run_task` | `task_id`; authorized start through common path, with real queued/running or explicit refusal and run/chat identity where available. | Missing assignment, disallowed member start, dependency gate, already-active/duplicate run or missing activation. Do not start a second run for the same occurrence. |
| `stop_task` (new) | `task_id`; stop the authorized task and its execution descendants, including queued work; report what stopped and any refusal. | Unauthorized or stale target; no false success on partial failure, no new reach for ordinary Stop or Stop All. |
| `update_task` | `task_id` and sparse editable changes below; matching criteria revision for list update where permitted; returns saved task. | Noncreator definition edit, unauthorized reassign, stale criteria, read-only or removed field, current lifecycle denial. No arbitrary status/identity writes. |
| `delete_task` | `task_id`; authorized reservation/cleanup (§6), committed result or explicit failure. | Unauthorized, reserved/conflicting state or failed cleanup; no success until committed. |
| `set_goal`, `set_todos` | Existing separate permissions. `set_goal`: own goal prompt/definition and one criterion list; approved goal controls only. `set_todos`: scoped task or ordinary chat checklist and outcome context; return saved checklist/progress. | Another task's order cannot be edited by assignee through goal tools; no synthetic card or raw counters. Ownership/precondition failure refuses. |
| `message_parent`, `goal_claim` | Existing upward message/claim surfaces: progress, question, done/evidence or blocked/waiting reason; report acceptance and delivery state. | No claim for another execution; no false delivery or verdict on a blank claim. Ordinary questions use §4; permission decisions do not. |
| `list_jobs` | Existing scoped background-command reads; no task/helper rows. | Do not treat absence from this list as absence of task history; use `list_tasks`. |

### All 12 previous `delegate` actions

Source: `pkg/tools/delegate.go::Parameters`; minimum behavior from M3. Retain the action's scope and refusals rather than only changing its name.

| Old action | New way and regression comparison |
|---|---|
| `run` | `create_task(start=now)`: authorized target, skill, own Git copy, initiating chat context and real accepted/queued/refused result. |
| `status` | `get_task`: state/reason and delivery; distinguish historical record from live turn. |
| `result` | `get_task`: terminal result even if automatic reporting did not arrive. |
| `inbox` | Automatic saved delivery; inspect questions and undelivered results via `get_task`, find the task via `list_tasks`. |
| `inbox_ack` | No manual acknowledgement. Advance receipt only after durable delivery; prove no drop or replay. |
| `steer` | `message_task`: one target, structured input including attachments, accepted/refused even at terminal boundary. |
| `respond` | `message_task(question_id=…)`: enforce exact question and sender, refuse old/duplicate answers and disclose failed wake. |
| `stop_all` | `stop_task`: authorized task subtree, including queued work. Person's ordinary controls remain unchanged. |
| `clear_goal` | `update_task(check=false)` for the specified task at the allowed lifecycle boundary; preserve history, use next safe point. Own chat goal uses `set_goal`. The active boundary is open. |
| `resume` | `message_task`: eligible completed, stopped or failed prior work gets new input in its saved authorized chat; missing copy/runtime is visible. Failed eligibility and legacy helper continuation remain open. |
| `redirect` | `message_task(interrupt=true)`: reject or interrupt only the targeted step, not the subtree. |
| `peek` | `get_task`: checkpoint, progress, work state and Git-copy disposition without waking it. |

### Saved and shipped tool policy map

| Old catalog/policy name | New catalog/policy name(s) |
|---|---|
| `delegate` | Retire. Spread old restriction to `create_task`, `message_task`, `stop_task`; reconcile overlaps with retained paths (`get_task`, `list_tasks`, `update_task`) without weakening an effective action restriction. Exact collision/operation scope needs approval (§14). |
| `create_plan`, `execute_plan`, `update_plan` | `create_workflow`, `execute_workflow`, `update_workflow` |
| `get_plan`, `stop_plan`, `plan_correct` | `get_workflow`, `stop_workflow`, `workflow_correct` |
| `create_task`, `run_task`, `update_task`, `delete_task`, `get_task`, `list_tasks`, `list_jobs`, `set_goal`, `set_todos`, `message_parent`, `goal_claim` | Same names; revised descriptions, supported fields and routing as above; do not relax an explicit policy. |

Apply one-for-one workflow renames in shipped defaults, role/seed maps and any approved offline conversion of every explicit global and per-agent entry. For converging entries retain the stricter Allow/Ask/Deny setting, and list each Allow that was lost to the stricter merge. Section 14 calls out the still-open compatibility scope for independent actions. Keep absent per-agent overrides absent where equivalent. Verify actual registration, catalog visibility and generated provider tool specs with `pkg/gateway/central_builtin_registry.go::buildCentralBuiltinRegistry`, `pkg/config/defaults.go`, `pkg/coreagent/seed.go`, `pkg/coreagent/role_policies_adr090.go` and `pkg/tools/compositor.go::resolveEffectivePolicyWith`. Preserve the existing two-layer decision (**Two-layer tool-policy model: the reconciled global ceiling IS the default; remove the fail-closed per-agent backfill**). Keep package Export plan. Update shipped prompts/skills and document the rename for operator integrations and installed skills; do not claim installed third-party prose is automatically rewritten.

### Field table — task

“Same” means the agent path has the same permitted values, lifecycle and clear/reset meaning; it does not skip creator, assignment, provenance or policy validation. Candidate wire names are not authority to build on an open row.

| Field | Person UI / API | Agent create | Agent update |
|---|---|---|---|
| Order (`prompt`) | Editable / create and sparse patch | Same | Same; definition authority |
| `title` | Suggested/editable / create and patch | Same including omitted fallback | Same |
| `agent_id` | Choose existing eligible agent / create and patch | Same including allowed unassigned draft | Same reassignment restrictions |
| `workflow_id` | Choose / create and allowed patch | Same | Same within workflow limits |
| `parent_task_id` | Choose, display link / create; post-create edit open | Same | Same if approved, else explicit immutable refusal |
| Criteria list | Editable / create and allowed replacement | Same | `update_task`, matching revision; R41 open |
| Criterion text | Editable / create and allowed replace | Same | Same |
| Optional command | Editable / create and allowed replace | Same policy as person | Same; Check off runs no command |
| Criterion ID and revision | Assigned by server; accepted version used as precondition | No identity override | Use valid target/revision; reject stale or fabricated ID |
| `check` | Default on, editable on form / create and permitted patch | Same | Same permitted stage; live switch/clear boundary open |
| `own_copy` / project | Choose on form / create | Same authorized launch option | Same before start if exposed; changing a bound copy open |
| `skill` | Choose on form / create | Same preload on actual launch | Same if editable; live edit timing open |
| `references` / files | Choose on form / scoped create | Same typed references | Same if editable; live edit timing open |
| `notes` | Edit on form / create | Same | Same if editable; live edit timing open |
| `todos` | Form and task checklist / create, patch or checklist action | Accept initial list in `create_task` | `set_todos` for task or chat; `update_task` only where edit contract permits |
| To-do text / ordering | Editable / checklist list order | Same | Same |
| To-do completion/state | Editable where form permits / saved list | Same | Same; progress derived from list |
| `priority` | Current API field; form proposal R24 | Preserve if retained | Same |
| `due` / clear | Current API field; form proposal R24 | Preserve if retained | Same including clear |
| `tags` | Current API field; form proposal R24 | Preserve if retained | Same |
| `max_attempts` / reset | Current API field; form proposal R24 | Preserve if retained | Same if retained; R65 retry semantics open |
| `trigger` (one time/repeat/time zone) | Calendar only / create, change or clear | Same scheduled field | Same including disable/clear |
| New chat for each run | Scheduled only (R25); choice/default pending R52 | Same if retained | Same for next occurrence if retained |
| `ask_before_approval_steps` | #2488 create/patch; person can turn it off | Preserve #2488 including inherited true | May tighten; only person may turn off. Tool false on an enabled setting is atomic refusal; preserve explicit false where allowed. |
| Manager / workflow `owner_agent_id` | Task manager R69 open; workflow owner already required | Existing workflow assignment; no task manager decision | Workflow validated reassignment; task manager R69 open |
| Website login approval/references | R59 open; existing person-authorized approval | No approval grant; honor valid references only as existing policy allows | Same; reject grant/revoke as agent |
| `blocked_by` | Dependencies existing; R30 open | Keep scoped authoring | Same with cycle validation; standalone disposition open |
| `write_set` | Not shown (R26); workflow authoring data | Keep scoped workflow authoring | Same; no general grant |
| `is_join` | Not shown (R26); workflow authoring data | Keep scoped workflow authoring | Same; no general grant |
| `workspace_id` | Bound context, not a control / validated scope | Use validated scope | Scope assertion, not a move |
| `status`, `cancel_reason` | Start/Stop/restart actions and existing Board stages; residual raw status open | No raw execution status; any editable stage must match | Same, use named execution actions |
| `result`, `artifacts` | Evidence/outcome display; legacy writable API needs disposition | No arbitrary final settlement in create | Use authorized evidence/claim path; if editable metadata is kept, match it |
| `on_board` | Computed / read only; after-start visibility R14 | Server derives from actor/start choice | Reject direct write |
| `id`, `agent_name`, `owner`, `created_by` | Server identity/derived fields | Reject overrides | Reject overrides |
| `created_at`, `updated_at`, `started_at`, `completed_at`, `last_activity_at` | Server storage/execution timestamps; existing raw API write disposition open | No raw writes | No raw execution writes; document any approved metadata exception |
| `source_channel`, `source_chat_id`, provenance, initiating session, `session_id` | Trusted route/binding; only safe origin label shown | Reject direct write | Reject direct write |
| `attempt_count`, `effective_max_attempts`, `judge_rounds`, `goal_max_rounds`, `assignee_warning`, `rollup` | Counters/projections; only named settings may set limits | Reject raw counters | Reject raw counters |
| `description`, `action`, `stream`, `surface`, scratchpad/origin tags, normal `run_isolated`, `dod` | R29 open for first three; retire/rehome others per §§5, 8, no change to legacy Stop scope | Clearly refuse approved retired fields | Same |

### Field table — workflow, chat goal, connection and login approval

| Field | Person UI / API | Agent create | Agent update |
|---|---|---|---|
| Workflow `title` | Existing create/edit | `create_workflow` | `update_workflow` |
| Workflow `objective` | Existing create/edit | Same | Same |
| Workflow `description` | Existing separate workflow description; REST edit parity needs confirmation (§14) | Preserve current accepted shape pending reconciliation | Preserve permitted description; match confirmed API path |
| Workflow `bounds` | Existing schema; edit fields and lifecycle gate to confirm | Same approved fields | Same approved fields and gate |
| Workflow `rationale` | Authored metadata on create contract; person update open | Preserve planning input | Required only if person update approved |
| Workflow `criteria` / `dod` | R37 open | Same if approved | Same if approved including revision/lifecycle |
| Workflow `state` | Named Execute/Stop/Play; raw state mutation disposition open | No arbitrary in-flight/terminal state | Named actions under current gates; no arbitrary state override |
| Workflow `workspace_id`, `id`, `owner`, `created_by`, timestamps | Validated scope and read-only identity | Bound scope; reject identity override | Protected |
| Workflow `owner_session_id`, starting chat, source route, phase/reason/progress/counters | Derived from engine/authorized action | No direct write | No direct write; a verified start is not a provenance edit |
| Chat goal `prompt` / `definition` | Person states intent in chat; direct edit path open | `set_goal` existing scope | Authorized goal operation only; direct amendment parity open |
| Chat goal criteria text, command, obsolete `dod` and discriminators | One list (R33/R34); direct edit mechanics open | Same list in `set_goal` | Same authorized revision path if user can amend |
| Chat goal identity, owner, source, route, state, time, counters, claim, verdict | Engine-owned; use named operations | No raw override | No raw override; preserve `goal_claim` gates |
| Connection source/target, allowed edge; legacy `modes`/`depth` | Validated workspace edge; R07 removes mode controls, R08 open | Do not acquire own permissions; confirm authorized management path (§14) | Same; no self-grant |
| Agent website login approval/revocation | Person only if R59 selects agent ownership | Explicit refusal | Explicit refusal |

**RED proof:** `TestTaskEditableFieldAgentToolParity` and `TestWorkObjectAgentToolParity` compare the approved form/API field list with live tool registration, schemas and descriptions, then exercise create/edit/clear for every editable field or assert the justified refusal. Plant a missing field or unfenced approval update to prove the test trips. Verify explicit allow, ask, deny, absent override, merged policy, missing permission and retired names in actual tool discovery and invocation. No new tool is done while reachable only from a unit test.

## 8. Contract change inventory

Paths below are relative to the versioned API; chat operations use the existing chat WebSocket address. Shape for review, not a change to the actual contracts. Unapproved fields, address changes and lifecycle restrictions stay conditional. Make shared schemas, OpenAPI/AsyncAPI declarations, inbound mirrors, generated Go/TypeScript types and readers agree in one step. Do not copy a generated type into a handwritten alternative. Requests reject removed/invalid fields clearly and do not apply half a patch. Responses distinguish accepted queueing, actual admission, and failed or unavailable reads.

| Current surface | After / contract delta |
|---|---|
| `GET/POST /workspaces/{id}/plans`; `GET/PUT/DELETE /plans/{id}`; `POST /plans/{id}/approve`, `/stop`, `/restart` | Replace path segment `plans` with `workflows`. Rename operation IDs `listWorkspacePlans`, `createWorkspacePlan`, `getPlan`, `updatePlan`, `deletePlan`, `approvePlan`, `stopPlan`, `restartPlan` to their corresponding `Workflow(s)` forms. Methods, scoped checks and gated transitions stay; no new flat create route. |
| `Plan`, `PlanCreateRequest`, `PlanUpdateRequest`, `PlanListResponse`, `PlanApproveError`, `PlanRestartResponse` | Same names with `Workflow` in place of `Plan`; `plans`/`plan` response keys become `workflows`/`workflow`; `plan_phase` → `workflow_phase`, `plan_judge_max_rounds` → `workflow_judge_max_rounds` where this denotes workflow bounds. Proposed nullable, server-owned `starting_session_id` for Activity (P01–P09); not `owner_session_id`. Rewrite `dod` only when R37 is decided. |
| `GET/POST /tasks`; `GET/PATCH/DELETE /tasks/{id}`; `Task`, `TaskCreateRequest`, `TaskUpdateRequest` | Existing addresses. `plan_id` filter/key → `workflow_id`; `surface` filter/key → server-derived `on_board` projection/filter. Same task definition settings as §7, including #2488's `ask_before_approval_steps`. Definition revision, question and state projection are task/run-scoped. Retire task `dod`; R29 governs `description`, `action`, `stream`. Remove trust of caller-provided origin and writable execution state, with exact legacy API disposition open (§14). |
| `GET /tasks/occurrences`, `TaskOccurrenceSet`, `TaskTrigger`; `GET/POST /tasks/{id}/runs`, `TaskRun`, `RunNowRequest` | Same addresses; retain occurrence → run association, skip and run-chat identity, expose authoritative queue/wait/terminal state and skipped reason; schedule-only chat option conditional on R52. Keep run/report recipient metadata separate from actual initiating chat. A retry is not a second occurrence. `POST …/runs` already exists; Board currently uses PATCH to start (`src/lib/api/tasks.ts::runTask`); retain Board PATCH for a fresh run and the user-stopped restart endpoint; save/start transport needs confirmation. Do not add a second runtime start path. |
| `POST /tasks/{id}/stop`, `/restart`; `GET /tasks/{id}/subtasks`, `/evidence`, `/verdicts`; `PUT /tasks/{id}/todos`, `/dependencies` | Keep addresses. Stop/current generation refusal; evidence and verdict matched to run/revision; subtask list scoped to relationship and authorization; `Todo` list contract remains usable. Dependency availability is R30; do not make a UI link grant Stop scope. |
| Question and answer (`MessageParentQuestion`, `SessionMessageQuestion`, `AskUserQuestionCard`/`Frame`, `AskUserAnswerFrame`) | Task question state carries task/run identity and hidden `question_id`; accepted answer and later refusal/settlement are visible to permitted surfaces. Use one answer action behind card, chat and notification. Exact ordinary-answer envelope/address (existing `sendAskUserAnswer` only addresses its own card kind) is open; do not send ordinary answers as tool approval. |
| `POST /tool-approvals/{approval_id}`, `ToolApprovalActionRequest`, `ToolApprovalResponse`, `ToolApprovalRequiredFrame`, `ToolApprovalResolvedFrame`, `SessionStatePendingApproval` | Existing actions and authority stay. Add authorized task association to live and replayed permission state, including the parent task indicator for a descendant approval. Keep the approval ID and action semantics intact; no second approval endpoint. |
| `AcceptanceCriterion`, `AcceptanceCriterionInput`, `Goal`, `GoalStatusFrame`, `SessionMessageGoalStatus`, `GoalOutcome`, `GoalOutcomeFrame`, `EvidenceRecord`, `CriterionVerdict`, `JudgeVerdict`, `JudgeVerdictFrame` | One criterion list for tasks/chat goals; settle `kind`, `judgment`, old `check` and `behavior` by mapping to text/optional command, with matching saved list revision for verification; preserve safe historical rendering. `plan_id` → `workflow_id` on workflow verdicts. Workflow criteria shape gated by R37. |
| `PlanStatusFrame` / `receivePlanStatus` / `plan_status`; relevant `RevisionEntry` | `WorkflowStatusFrame` / `receiveWorkflowStatus` / `workflow_status`; `plan_id` → `workflow_id` in status, verdict, revision and references. Workflow state loads on cold read; sequenced updates can't put an old starter back after reassociation. |
| `SubagentStartFrame`, `SubagentMessageFrame`, `SubagentStateFrame`, `SubagentEndFrame`; `receiveSubagentStart/Message/State/End`; `subagent_start/message/state/end` | Proposed `TaskStartFrame`, `TaskMessageFrame`, `TaskStateFrame`, `TaskEndFrame`; `receiveTaskStart/Message/State/End`; `task_start/message/state/end`. Carry task/run/chat and authorized direct parent linkage, with current generation and proper scope. Distinct from card and run invalidations. Keep external agent types; they are worker runtimes, not another work type. |
| `HelperEvent`, `HelperEventFrame`, `receiveHelperEvent`, `helper_event` | Proposed `TaskEvent`, `TaskEventFrame`, `receiveTaskEvent`, `task_event`; event row is saved history, not a live wake. Preserve authorized historical display of old helper messages; exact compatibility fields for rows without task ID need confirmation. |
| `TaskStatusChangedFrame` / `task_status_changed`; `TaskRunStatusFrame` / `task_run_status` | Keep the event roles: card and occurrence/run invalidation respectively. Add waiting and queue projection as required; name an authorized deletion invalidation (include task ID, not content), and reconcile when missed during disconnect. Exact deletion discriminator open; do not use Filed/Done/Failed as deletion. |
| `/sessions`, `/sessions/{id}`, `/sessions/{id}/messages`, attach/replay; `SessionLifecycleRecord`, `SessionStateFrame`, `ReplayMessageFrame` | Existing session addresses and history authorization. `owns_plan_id` → `owns_workflow_id`, and task/run/question bindings are server-generated. Validate live and replay event kinds consistently; recorded history does not start work. |
| `Notification`, `NotificationKind`, `NotificationTarget`, `NotificationPreferences`, notification list and live create/change/delete/clear carriers | Existing `/notifications` and preferences addresses. Needs-you includes task/question or approval target, not a permission shortcut. `NotificationTarget.plan_id` → `workflow_id`; Tasks & plans → Tasks & workflows. Suppress stale answer state in all windows on settlement or delete. |
| `GET/PUT /workspaces/{id}/delegation` as defined in OpenAPI; `WorkspaceDelegation`, `WorkspaceDelegationEdge`, `WorkspaceDelegationUpdateRequest` | Same scoped route/operation names; single allow relationship without mode controls (R07); depth change R08. Retain membership validation. |
| `/settings/retention` and retention config; task run capacity setting; `planning.plan_judge_max_rounds` | Same Settings page and retention address; proposed whole-task description and one existing retention age. Point the task capacity control to common admission. Rename the workflow-specific bound, not general `planning` as an English word. Exact affected capacity/config keys and approval of the safety scope are tracked in §14. |
| `MessageFrame.workflow_start` / inline `WorkflowStart.workflow` | Guided-setup input for agent/team setup: proposed `guided_setup_start` / `GuidedSetupStart` with discriminator for the same setup choices. Same chat transport; preserve access and selected setup. Exact nested field rename is open. |
| Package export/import review; `/packages/export/plan`, `/packages/export/plan/{plan_id}`, `/packages/export/plan/{plan_id}/file`; `PackageExportPlan`, `PackageExportPlanRequest`, `PackageExportRequest.plan_id`, `PackageImportPlanRequest` | **No rename.** These identify package review/export, not workflows. Keep package review, download and import flow and their identifiers unchanged. |

Protocol aliases for third-party integrations, explicit old-tool-name refusal, and historical decode are different matters. Historical decode does not make an old state-changing address live. Verify route/operation method, event type, shared schema, persisted representation and generated consumer together; compile-time renaming alone will not preserve a cold Activity read.

## 9. Screens, form and saved locations

Reuse the task form fields across Board create, task card and Calendar. The Calendar adds its scheduled-only fields, not another task kind. Do not add a new screen. The table names what is saved, not the unresolved visual order (R31). Final button wording is R32. Keep the existing form's controls until explicitly changed.

| Field or action | Surface and saved location |
|---|---|
| Order, title, acceptance criteria | Editable on form; order and title on card; one saved definition/criteria revision for checks. Suggest title and criteria via the existing goal compile path; a failure may still leave a readable draft, but never silently starts checked work without verification (R15–R17/R35; author/timing R36). |
| Agent, workflow, parent task | Validated IDs on card, with parent shown as a link. Workflow keeps its own page and action scope. No workspace picker or displayed workspace field inside the task form (R18–R20/R26). |
| To-dos | Editable list and current progress on task/card/chat; task-owned checklist, or ordinary chat-owned checklist when not on a task. No hidden task card (R21); show completed count from saved items. |
| Check the result, own Git copy, skill, files and notes | Card settings, check on initially. Command is optional on each criterion, without kinds/counts/exit-code controls (R05/R22–R23/R28). Selected skill loads at launch; references remain authorized. |
| “Ask me before steps that need approval” | Keep #2488 task setting, including who can switch it off; live permission decision stays on its own card (H05). |
| Date, repeat, new chat for each run | Scheduled only; date and recurrence on trigger, run chat association on each run. Option/defaults in §5 are conditional on R52. Do not display legacy isolation as a chat-reuse toggle (R25/H04). |
| Priority, due date, tags, tries | R24; no new form rule until decided. |
| Origin, parent, children | Parent and children as authorized links; if straightforward, origin app only in small print derived from trusted source. Never show the launching chat address, visibility switch, write-set or join control (R20/R26–R27). |
| Website logins, Reports to, dependencies/graph | R59, R69, R30 open. No new ownership, audience, edit rights or standalone graph removal by inference. |
| Save / start | Existing person save to Inbox does not require an assignee. Start requires an assignee and eligible definition, else a visible reason. Keep Next auto-start, and current agent create routing pending R70. Button labels and draft outcome of a combined start refusal follow approved R32 shape. |

| State | Board / Calendar / Sessions / Activity projection | Person controls |
|---|---|---|
| Not started | Inbox; no run or chat to fake. A scheduled occurrence shows its own due state. Not in Running. | Start on eligible standalone card. |
| Up next | Next; starts by itself when eligible on drain. No admission or running count yet. | Start now on eligible standalone card. |
| Queued | In progress when visible on Board; matching occurrence/chat queued; Activity Queued for admitted-to-queue work, never Running count. | Stop; no extra per-member execution button. |
| Running | In progress; calendar links to actual run/chat; Active only after admission. | Stop, Open chat. |
| Waiting on children | In progress with child status; actual live turn alone counts as Running; do not flatten the descendants into parent Activity. Waiting group's exact treatment is P10. | Existing Stop/Open chat scope. |
| Waiting for you — question / blocked | Waiting indicator on card in In progress; matching chat and actionable notification when the person is recipient. Agent-recipient wait must not imply a person response is due. Non-running; calendar may show a skip for later occurrence. | Answer exact question or Stop; submitted answer settles matching views, and later refusal is visible. |
| Waiting for you — permission | Same contextual indicator, with a different waiting reason and scoped approval card; not Running. | Allow/Deny under existing approval rules, or Stop. No text-answer action for a permission. |
| Done | Done, saved run and chat result; eligible history in Activity/Sessions. | Open chat; new eligible work via message, not Start again. |
| Failed | Failed on Board and Failed in history, including after cold reload. | Start again uses existing fresh-run `runTask`; Open chat. |
| Stopped | Failed column, marked Stopped; previous occurrence or chat remains Stopped. Queued Stop may become Recently finished without ever being Running. | Start again uses existing `restartTask` for person-stopped work; Open chat. |
| Interrupted / unreadable / deleting | Distinct recoverable or error indication, never synthetic Done. Deletion invalidates all authorized windows; misses reconcile on reconnect. | Do not render a control for a nonexistent run. Recovery and active deletion scopes as in §§4, 6. |

Board eligibility follows R12/R13: tasks not yet started are on the Board, agent-immediate work is in chat and Activity instead. Post-start retention of an existing card on Board is R14. Workflow members use workflow execution controls, not their own start or Stop (`src/components/workspaces/TaskActionButton.tsx::taskActionFor`). A change sends only changed top-level fields and adopts the committed response; delayed replies must not overwrite newer state. Criteria replacement needs a matching saved revision even when two users change different rows. R41 controls whether and how live editing is shown. On readiness errors show why the action did not run, not a transient success chip.

**Activity and Sessions (R64).** A → B → C: A shows only B, B only C; Sessions preserves the whole authorized tree (H01/H03/H06). Tasks counts only direct actually Running children (H02); the intended pill order is Tasks, Commands, Workflows. Keep ordinary Stop, Stop All and approvals unchanged (H04/H05). Workflow A created and B started appears in B, points to its original home, and survives chat switches and cold reload. Queued entries are not Running; actual admission moves them. Completed/stopped/failed entries remain in the bounded existing Recently finished list with no extra history screen; Open targets the original workflow. If a user-stopped workflow is restarted, keep one entry: accepted verified chat restart replaces association, accepted no-chat start clears it, refusal preserves it (P01–P09). H07/P10 proposals (not approved here): Open is history only, preserve supported continuation, show a non-available history link after cleanup, and keep Waiting separate, one combined recent list up to eight, newest first, with Judge/Calendar alone not triggering the idle icon.

**Entry and focus (A01–A04).** Keep the existing pill as the entry. Only when no pill and eligible recently finished work are present show one quiet Open Activity control, no count/badge/animation/timer. With neither, show nothing. Within the same chat keep the sheet across trigger changes; on close restore the surviving opener, otherwise the same chat's enabled message box if focus has not already moved. Never focus the old chat after switching. Regress #2495 at `src/components/chat/ActivityBar.tsx::ChatActivityBar` (`restoreOpener`) and `ActivityPanel.tsx::partitionRunning`.

**Goals and other surfaces.** Update `src/components/chat/GoalEchoCard.tsx::GoalEchoCard` and `SystemMessageRows.tsx::OutcomeMessageContent`: goal creation/ongoing/ending and historic messages show one criteria list, including old authored text, no separate floor or Definition of Done. Preserve existing screen for workflows (same home and Play), connection removal without per-edge mode buttons, Settings retention explanation, and Needs-you notifications. Guided setup stays the agent/team setup experience, not a product workflow. Test all paths by keyboard and at phone width, with focus and pending/error status reachable (§12).

## 10. One owner per file, steps 1–9

One landing (R55), and one functional owner per file (R62). Base on the release after incorporating the prerequisites, then compare the affected files with both source snapshots in §1. Step 1 is a reviewed name map and a mechanical pass, not a second functional owner: run it before functional edits, exclude package-export vocabulary, apply each tracked path rename to that file's eventual owner and preserve the rename manifest. If another landing changes a file, reconcile onto the tested release base; do not make five independent contract changes.

| Step | File ownership boundary (old paths identify renamed files) | Dependency |
|---|---|---|
| 1 — Semantic rename | Rename-only paths not otherwise changed in steps 2–9; semantic manifest covers Go/SPA symbols, product labels, persisted identifiers and callers, not ordinary planning words. No generated writes here. Record exact old/new path for rename-only rows. | Base ready |
| 2 — Wire | `contracts/`, `pkg/api/generated/`, `pkg/gateway/inboundschemas/`, `src/lib/api/generated/`, `scripts/gen-contracts.sh` if generation itself needs a change. Name and validate interface seams used by steps 3–7 before parallel work. | 1 |
| 3 — Runtime, workflow and intake | `pkg/agent/steer*.go`, `admission.go`, `dispatch_sema.go`, `external_run_delivery.go`, `goal_loop.go`, `goal_child_completion.go`, `boot_*.go`, runtime `task_*.go` excluding the scheduler family assigned to step 5; `pkg/agent/plan_engine*.go`, `plan_member_work.go`, `plan_judge_round_unreadable.go`; `pkg/plan/`; `pkg/gateway/gateway_boot.go`, `rest_plans.go`, `websocket.go`, `ws_task_chat_refusal.go`, `ws_ask_user.go`, `ws_tool_approval*.go`, `notifications_*.go`, `history_replay_entry.go`, `replay.go`; `pkg/session/message_inbox.go`; workflow-specific runtime settings in `pkg/config/planning.go`. Own accepted start, verified starter, generation/turn boundary and Stop fence. | 2 |
| 4 — Criteria and checklists | `pkg/goal/`, `pkg/task/criterion.go`, `pkg/agent/goal_compile*.go`, `goal_triggers.go`, `judge*.go`, `verifier*.go`, `behavior_scan.go`, `context_todos.go`, `instance_todos.go`; `pkg/tools/set_goal*.go`, `goal_claim.go`, `todos.go`; `pkg/taskwire/criteria.go`, `goal.go`. Define single-list and checklist ownership; callers edit their own files. | 2 |
| 5 — Storage, retention and calendar | Remaining `pkg/task/`; `pkg/agent/task_trigger*.go`; `pkg/heartbeat/task_drain.go`; `pkg/session/lifecycle.go`; `pkg/gateway/rest_task*.go`, `task_occurrences.go`, `task_main_resolver.go`, `retention_*.go`, `rest_retention.go`, `rest_settings_retention.go`; `pkg/taskwire/task.go`, `plan.go`. Own task/run storage and reservation, calendar identity and committed removal; use the runtime's common start and cancellation seam. | 2 |
| 6 — Tool and connection entry | `pkg/tools/delegate*.go`, `task*.go`, `run_task.go`, `message_task.go` and `stop_task.go` (proposed), `read_tools.go`, `list_jobs.go`, `message_parent.go`, `plan*.go`, `stop_plan.go`; `pkg/workspace/delegation*.go`; `pkg/gateway/rest_workspace_delegation.go`, `central_builtin_registry.go`; `pkg/config/defaults.go`; `pkg/coreagent/seed*.go`, `role_policies*.go`. Own folded tool policies and call into shared runtime/storage; changes to prompt text embedded in these files go through this owner. | 2; runtime verification after 3 |
| 7 — Screen | `src/` except the generated API subtree; shared form, card, task actions, Board, chat, Activity, Sessions, Calendar, Workflows, connections and clients. Keep existing design system and #2495 focus behavior. | 2; joined checks after 3–6 |
| 8 — Product text and docs | `pkg/skills/embedded/`, `pkg/coreagent/` non-policy prompt files, and nine user-facing pages in §13. Any prompt inside a file assigned above is changed by that file's owner, not a second writer. | 6 |
| 9 — Conversion and joined proof | New offline-conversion implementation and end-to-end/restore fixtures. Add new files only in this step as far as possible; an existing CLI or boot registration point has one owner before edits (registration path open, §14). Keep existing test file ownership with its production area and integrate new cross-area cases here; no duplicate test writers. | 3–8 and R54 for conversion |

**Shared files and checks.** Assign the gateway mux and main config carrier at the interface freeze if touched; proposed owner is step 3 for `pkg/gateway/rest.go` and `pkg/config/config.go`. Apply the file's one owner's changes for all affected requirements, including rename, removed DoD and scratchpad callers; no separate per-issue patch series. At freeze and cut, expand the path sets over the intended and actual changed paths, verify positive controls (one path from each owner, and an injected overlap that fails), and require precisely one non-rename owner per affected path or record a rename-only owner. Compare optional new paths as well as additions, deletions and both sides of renames. The table is a boundary, not a measured final change manifest. Verify the registration point and any uncovered path before building; do not guess an owner mid-edit.

**Decision records and regression review.** Retain workflow structure in **Planning & Goals — Plan entity, evidence-ladder judge, goal loops, System Agents** (D1) and **Autonomous agent plan authoring & execution (tool-permission gated)** (dispatch/Play/Stop); record the semantic rename and new common admission seam. Reconcile **Judgment-first acceptance criteria: prose-led adjudication, one authoring skill, technical checks optional** (D4) and **Goal compile gains a restated statement, judgment-typed criteria, a Definition of Done, shared workspace context, and the `define-goal` skill rename** (D-DOD/D-CONTEXT2) with one list. Reconcile audience/Activity references in **Built-in agent configuration, skills, and visual file reading** (session-core amendment) and **A sub-agent is a session steered by another session** (D1–D3, D5, D7–D8) without changing Stop scope or normal approvals. Use **Session core with an agent address book: reuse one standing session, one archive and the existing execution paths** (Stop/navigation) to keep display grouping separate from authority. Confirm the affected passages and same-file issue bundle before implementation; this draft does not amend an ADR.

**Delivery evidence (R56–R58).** Put confirmed requirements, exact scope and handoff order on the epic before work starts; record a critical path and compare elapsed delivery with three weeks without promising an unverified date. Archive an inventory of old tests before runtime edits: behavior kept, behavior superseded with the requirement ID, or obsolete implementation detail with a reason. No test removed or weakened merely to turn the build green. Use one issue/proof list (§11) and one verification cut; #2471, #2199 and #2427 do not become extra delivery inside this epic by implication.

## 11. Issue proof list (R58/R63)

These are acceptance cases, not closure claims. Each row joins a shared solution; do not make a separate code edit per issue. A baseline fix-looking path still needs its regression evidence. Cases conditional on an open decision remain open rather than being reported solved. Cases from the ten detailed design review checks retain their boundary conditions below.

| Issue | Proof on the shipped path: given / when / then |
|---|---|
| #1011 | **I1011** Start a task, leave its originating chat and find it from another permitted chat. Send more work to a running and then an eligible settled task. The authorized chat shows both requests and their actual dispositions; a refused request has a reason. |
| #871 | **I871** The assigned agent needs information. It asks once, the run parks without consuming admission, and the correct recipient gets an actionable question. An arbitrary “tell me only if…” condition language is not covered. |
| #2491 | **I2491** Complete a delegated task and restart the service. In another authorized chat of the creating agent, `list_tasks` includes it and `get_task` reads its result even if Activity evicts it. Unauthorized scope cannot read it. Legacy-only continuation is M12 open. |
| #2489 | **I2489** For idle and busy starters, save a blocked question, accept the authorized answer once and lift the pause. Unauthorized or automatic input is not an answer. Force failed delivery/wake and show the reason to the sender; question evidence remains inspectable. |
| #2430 | **I2430** Race an old Judge result against a newer instruction and against Stop. Only the current generation can settle; valid Done closes run, card and report once and the task ceases to count as Running. B1.4. |
| #1275 | **I1275** Mix Board, workflow, calendar and handed-over agent work with one place; maximum admitted is one. A → B → question → A answers → both finish. With ten waiting/two places, unrelated work still advances. |
| #1264 | **I1264** If R52 is approved, two recurring occurrences get different chats and the latter receives the last result; old-run cleanup spares the series. Otherwise verify the approved switch path and do not claim this issue fully solved. |
| #2421 | **I2421** An agent starts an eligible task it created, through the real catalog; only one execution starts. Disallowed reassign or wrong workflow state refuses without a partial start. |
| #2431 | **I2431** Stop the process just before and after the durable completed step and with an uncertain external result. After restart known work isn't repeated; uncertainty is visible and checked. B2 also covers answer-input delivery; conditional on R46/R68 as applicable. |
| #2436 | **I2436** One occurrence through retry and failed rebind, then open its calendar entry. It reaches the correct bound chat or an explicit unavailable result, never another occurrence; no duplicate row. |
| #2443 | **I2443** Close a failed run and cold-open Sessions/Calendar. Archived is not a synonym for Done; run, card and occurrence agree on Failed and retain the reason. |
| #1240 | **I1240** Force Stop before finish and a failed status projection write. Read live and cold card/run/Activity; no accepted Stop still displays Running or accepts a stale finish. |
| #1559 | **I1559** Start from Calendar, Stop, restart the service and revisit the same date; same stopped occurrence/chat, no host-boot replay of person-stopped work. A later permitted date is independently accounted for. |
| #2286 | **I2286** Save criteria but inject a failure at goal activation. A checked task is not admitted and the person sees why; do not accept success merely because criteria were saved. |
| #2025 | **I2025** On each eligible start screen, press Start with successful and refused dispatch. Only real start appears running/queued. Failed prior run uses existing fresh-run path and Stopped uses the distinct restart path. Check an existing bound chat explicitly (`pkg/gateway/rest_tasks.go::launchIfStarted`). |
| #2196 | **I2196** Exercise explicit Deny and automatic refusal on the ordinary approval path. Neither hangs nor gives false Done. An ordinary negative answer is passed as input, not a permission grant. |
| #2298 | **I2298** Remove the starter before the question is delivered. Authorized person receives the actionable question; no arbitrary manager or old chat gets it. Verify the final-report ancestry rule separately once clarified in §14. |
| #2433 | **I2433** At finish, send two equal-text messages with distinct IDs plus an attachment-only message. Each authorized identity is durable and consumed as intended once, independent of text equality; a late completion cannot erase accepted input. |
| #2400 | **I2400** At the same boundary, accepted attachment-only input keeps its authorized file reference through cold history and worker intake; a missing/unavailable reference is not reported delivered. |
| #2444 | **I2444** Force accepted-but-undeliverable steering and reopen the saved task. The sender and authorized history show the refusal with the particular message, not OK or an unrelated refusal. |
| #2435 | **I2435** Force consecutive stopped attempts in the real execution path. The approved task-level budget persists across turn boundaries and prevents further model starts at the bound. Count starts, not just status. Stop/attempt budget policy still needs §14. |
| #1431 | **I1431** Return repeated invalid or empty completion evidence. Rejection cannot consume unbounded turns; the approved budget ends with an inspectable reason and no fabricated Judge success. |
| #1261 | **I1261** Give person, Calendar, workflow and agent starts different authority, then force a real retry/rebind. Carry the originating authority only, preserve the current permitted decisions, and do not let an assistant message stand in for the starter. |
| #2335 | **I2335** Delete via REST, agent tool and age pass while two authorized windows show a waiting card; reconnect an offline third view. One committed delete invalidation plus cold reconciliation removes the card; no stale answer is actionable. A failed delete must not disappear as committed. |
| #1994 | **I1994** Finish an external-worker task with its chat open; waiting/Stop clears without reload and one live terminal event is observed. Preserve the baseline path in `pkg/agent/task_executor_run.go::processTaskDirectExternalCLI`, checked by `TestR2T2_ExternalTaskTurnEndsWithExactlyOneDone`. Repeat failure/Stop. |
| #1410 | **I1410** Open a workspace's Tasks panel, switch workspaces and follow a saved deep link. Only the selected workspace's tasks appear; preserve `src/components/workspaces/WorkspaceTabContainer.tsx`'s `resolveWorkspaceSwitch` behavior. This is a regression case, not a claim of new repair. |
| #2465 | **I2465** Only if R59 puts approval on the agent: two editors change website approval, the second is shown conflict or current saved state instead of silently losing the first, and the agent's page can read the durable result. Otherwise keep this issue open with the reason. |
| #2133 | **I2133** Steer across a turn boundary and cold-reload history. An internal steering line is not rendered as a chat message; each accepted user message appears once. Includes `pkg/agent/task_run_loop.go::appendRunSystemTranscript` / `pkg/gateway/history_replay_entry.go::replayEntry`; duplication cause was not established by static reading. |
| #2296 | **I2296** Two writers change distinct scalar fields; then two writers edit distinct criterion rows from one revision. Reverse response order. Preserve committed scalar edits, refuse stale list replacement clearly and load the saved list; no stale verdict or reply overwrites it. `src/components/workspaces/TaskDetailPanel.tsx::TaskDetailPanel`. |
| #2093 | **I2093** A creates, B starts; cold reload recovers B, Open still points to the original workflow. Refused restart preserves B; accepted restart to another verified chat replaces it; accepted no-chat restart clears it. Ownership is not attribution (`pkg/agent/plan_engine.go::ensureOwnerSessionLocked`). |
| #2483 | **I2483** Set to-dos from task form, agent and ordinary chat. Reload: real checklist, correct current step and completed count, no synthetic task in tasks/board/retention. |
| #1083 (inspection only) | **I1083** After Activity eviction, authorized Sessions still exposes the saved history while retained. Opening changes no execution/Stop state (H06); broader Resume behavior is H07/M12, not claimed solved. |
| #1094 (restore dependency) | **I1094** Conditional R54: restore old backup and run §5's B3 conversation/occurrence and publication tests; this is not a claim about unrelated backup features. |

## 12. Acceptance and test plan

Tests below are planned, not executed. Build the first layer before the joined layer. Save failing-first evidence with the exact command, revision, exit and named assertion; keep the positive control and run the same assertion against a planted defect. Count exact task/run/worker effects. Do not rely on sleeps, log absence, mocked success of the unit under test or visibility alone. Capture exact-cut evidence for the joined and hands-on layers. Stop a lane whose requirement is unresolved; never report it as passing or skip its unresolved proof silently. §11 supplies additional issue-specific Given/When/Then cases.

### Layer 1 — Single parts (unit)

| Test | Given / When / Then and representative inputs | Planted defect / oracle |
|---|---|---|
| U01 `TestTaskAdmissionEligibility` | With Inbox, Next, assigned and unassigned cards across two agents and mixed priority/ties, tick the drain. Only eligible Next can enter; pick priority then age and at most one per agent per tick. Feed started work to capacity 1 and 2, assert oldest eligible and no special answer queue. | Treat Inbox as eligible or sort the execution queue by card priority; emitted run IDs reveal the error. |
| U02 `TestTaskQuestionTransition` | Generate exact, old, duplicate and wrong-sender question identities, with Stop before/after answer. A valid answer saves pending wake for the matching generation; no duplicate, refused answer cannot advance, matched state remains readable. | Swap question identity or ignore Stop fence; assertions count transitions and writes. |
| U03 `TestTaskCriteriaRevisionGate` | With Check on/off, no criteria, explicit criteria and optional command, compare eligible launch and verdict with current/stale revisions. An unchecked command is not executed. An edited list cannot be settled by an old verdict. | Accept an old revision or admit after activation error; spy on actual admission/check count. |
| U04 `TestTaskEditableFieldAgentToolParity` / `TestWorkObjectAgentToolParity` | Drive registered create/edit controls with each approved field and explicit false, omitted, empty, null, maximum and out-of-range values where defined. Validate clear/reset, authorization and documented exceptions; match tools, form and generated contract. | Omit skill or references in update, or permit disabling inherited approval from a tool. Test checks saved value and exact no-write refusal. |
| U05 `TestTaskOccurrenceAndAttemptIdentity` | Same date twice, two dates, manual/no-date, skipped overlap, rebinding a retry, storage/read failure. One current occurrence owner; honest failure/unavailable; no new run for the same attempt. R65 behavior conditional. | Rebind the calendar link to newest card chat or reset attempts on boot. Assert exact IDs and attempt count. |
| U06 `TestTaskCleanupOwnership` | Fixtures: age below/equal/above approved cutoff; shared chat, enabled schedule, parent/child, ordinary chat, active/waiting/blocked work, absent/unreadable refs, reserved artifact. Only approved owned data is eligible; reserved cannot bind. | Invert cutoff or ignore surviving reference; address exact surviving and removed IDs. |
| U07 `TestWorkflowNameAndPermissions` | Semantic path/field rename including workflow restart, no-op for package-export plan and ordinary planning text. Explicit Allow/Ask/Deny in both policy layers, collisions, sparse overrides; #2488 approval survives. | Let one Deny become Allow or rename package plan; fail on actual effective decision or route shape. |
| U08 `TestTaskProjectionAndActivity` | Table of raw card/run/lifecycle/occurrence combinations, blank vs unreadable, stop/fail/queue/wait/done, A→B→C, multiple chats and no starter. Assert per-surface labels, actions, counts and opener eligibility. P10/H07 cases conditional. | Treat queued or archived as Running or Done; compare against §9, not implementation output. |
| U09 `TestCriteriaAndTodosRoundTrip` | Save suggestions and edit title/criterion; preserve user-authored old goal text. Keep task and ordinary-chat checklist distinct through reload. Test Unicode, empty/omitted values, attachment-only messages and order of list items. | Reintroduce a built-in content rule, discard old authored item or save to-dos on a synthetic card. |

### Layer 2 — Joined code paths (integration)

Use real store, admission, routing, verification integration and browser subscriptions where relevant; fake only the model/external process, wall clock or controlled crash point. Use a disposable home and protected fixtures. Exercise normal, negative and recovery branches, not only successful stubs.

| Test | Given / When / Then |
|---|---|
| J01 `TestTaskSourcesUseOneAdmission` | Given real task catalog, REST/Board, Calendar, Next drain and workflow sources, when simultaneous eligible requests arrive, then one execution capacity limit applies, each has the right run/chat/authority, and B1.1 and I1275 hold. Run the A→B exchange with one place and the ten-wait/two-place case. Remove one source's admission call as a planted fault. |
| J02 `TestTaskSingleJudgeAndCheckpoint` | Given checked work on native and each external runtime adapter, when claims, steering and Stop race, then B1.2–B1.4 pass; actual Judge calls are counted, Play reads the saved checkpoint and no stale closure applies. Plant a second Judge call, missing checkpoint and terminal-before-steer cases independently. |
| J03 `TestTaskAnswerFromSaveThroughWorkerDelivery` | Given a known question recipient and scheduled occurrence, when sending an authorized answer through each supported surface and resuming its worker, then B2 and I2489 pass. Include gateway restart after a/b/c if R46 approved, explicit duplicate, unavailable wake and date races. Plant both dropped handoff and duplicated consumption (not just duplicate transcript). |
| J04 `TestTaskApprovalDoesNotBecomeTextAnswer` | Given a held permission and ordinary question, when answered, denied, stopped or restarted, then H05 action and origin persist, capacity is returned, the wrong kind cannot answer, and a live old approval is never replayed into a new step. Preserve #2488's separate scheduling/Stop contract and distinguish deliberate restart behavior changes. |
| J05 `TestTaskRemovalKeepsLiveReferences` | Given shared artifacts and allowed cleanup, when start or reservation wins, reset the process after the reservation, then B4 holds: a surviving run can still open its chat, recurring card stays enabled and only approved records are removed. Check I2335 in two windows and a later reopen. Plant lost reservation and a missing deletion invalidation. |
| J06 `TestOfflineWorkflowConversionRecovery` | Given a stopped old home and matched fixture counts, when conversion stops at each boundary or restores an old backup, then B3 and B5 hold if R54 approved; fresh setup and old/incomplete formats are distinct. Verify explicit lost Allow entries in the global and per-agent report. Plant early done marker and blind owed-date replay. |
| J07 `TestWorkflowActivityStartsInVerifiedChat` | Given owner A, starter B and a cold browser, when queuing, admitting, stopping and restarting from verified/no-chat surfaces, then I2093 and H/P/A rows hold, including focus and rejected attribution. Plant a persistent stale starting chat and a false running count. |
| J08 `TestTaskDeliveryAndPatchOrdering` | Given two views, mixed attachment and text steering, checked activation failure and concurrent PATCH responses, when final turn or save order races, then I2286/I2433/I2400/I2444/I2296 hold. Count real worker input, preserve unrelated committed fields and refuse a stale list. |
| J09 `TestTaskToolReachabilityAndAuthority` | Given configured permitted and denied agents, when invoking each new/renamed tool and matching person action, then §7 parity/permissions and I2421/I1261 pass. Exercise inactive, missing, unauthorized and historical targets plus optional domain refusal. Plant a registry omission and one role policy omission. |
| J10 `TestTaskReadPathsAtScale` | Given 5,000 mixed tasks, measure cold and repeated real Board and Activity reads, separating timing and memory. E§9 target: 95 out of 100 under 100 ms for each path on the stated environment; report actual results and failures/unreadable rows. Add only a measured, scoped index if needed; no full in-memory copies by default. Check filtering correctness with known off-board, unrelated-workspace and unreadable rows before trusting timings. |
| J11 `TestTasksAndGoalsUseOneList` | Given task and `/goal` current/history views, when saving, judging, rejecting stale input and reading the terminal line, then users see one list and authentic evidence; no authored criterion or ordinary goal check disappears. Exercise approval boundaries for optional commands and no command call when off. |
| J12 `TestCalendarLinksToOwningRun` | Given two dates for a recurring task and manual runs on the same card, when an active run waits through a date, is stopped, or retries, then only its occurrence links to its chat; skipped date has its explanation. Never label an unreadable run Done. Covers I2436, I2443, I1240 and I1559. |

Preserve existing behavior in `pkg/task/run_store_test.go::TestOpenRun_IdempotentSameKey`, `TestOpenRun_DifferentOccurrenceMsAreDistinctRuns`, `pkg/agent/task_executor_adjudicate_claim_test.go::TestTaskExecutor_AdjudicateClaim_FR014_DropsStaleVerdictAfterConcurrentStop` and `pkg/agent/task_external_live_done_r2_test.go::TestR2T2_ExternalTaskTurnEndsWithExactlyOneDone`. Preserve the #2495 browser cases “Escape focuses the exact surviving opener in chat A” and “Escape focuses chat A’s enabled message box when the idle opener is replaced.” #2488's restart approval fixtures distinguish live wait from post-restart behavior; retain the assertions for H05 and document any specifically superseded expected outcome against the approved requirement before updating tests. Do not keep retired-engine implementation assertions masquerading as product coverage.

### Layer 3 — Hands-on on the exact landing candidate

Use a consented real model with an agreed spending stop; record model, commit, screenshots of relevant state, outcome and cost. Independently validate the rows. Setup and a model call alone are not evidence of reachability. If an external runtime or paid path cannot be tried, record it as not tried; do not mark it green. On phone width and by keyboard, also verify state/feedback and focus.

| Case | What a person verifies in the real product |
|---|---|
| HN1 — Make and hand over work | Save without an agent/title/criteria; observe Inbox and no execution. Assign and start, and compare agent immediate handoff and Next automatic start. Suggest/edit title and criteria, choose workflow/parent/skill, and tell checked from unchecked. An agent uses its own tools on a small substep rather than creating a task. |
| HN2 — Wait and answer | Person, calendar and agent start equivalent tasks. Answer distinct fixtures from card, chat and notification, observe same chat/result and all views closing; have one question go to a missing starter's fallback. Deny a permission and observe it as a different control. Start other work while one waits. |
| HN3 — Calendar and recovery | Wait past the next scheduled date, inspect skip and remaining work, then answer. Compare pre/post-restart cut on supported rows and confirm user Stop is never replayed. Try the approved scheduled-chat setting; read correct chat and history. |
| HN4 — Chat and Activity | A → B → C, queued/Running/stopped counts, workflow start from another chat and accepted/refused restart, cold reload, old history and same-chat focus. Check open with no pill, eligible recent work only, and no trigger with no eligible work. |
| HN5 — Steer and settle | Send an attachment and new instruction near completion; inspect one saved result, read it as starter and continue eligible work in its saved chat. Try supported external worker variants with live steering. Test real Stop, Stop All and isolation. |
| HN6 — Edit, remove and read help | Two windows edit separate fields, inspect stale criteria refusal where editing is allowed, delete while another view is open and reopen cold. Check one goal criteria list on active/finished/historical chat rows. Verify docs direct a person and agent to working controls. |

### Requirement-to-proof trace

Every decided main row and carried H/P/A row is named below. R48's settled subset gets a proof, without approving the open subset. Open table rows have conditional case targets, not build approval. B1–B5, U/J tests, HN cases and I issue proofs are acceptance identifiers, not test runs.

| Requirement IDs | Primary proof |
|---|---|
| R01, R02, R03 | J01, B1.1/B1.4, HN1 (task/card/assignment, separate workflow) |
| R04, R10, R11 | J03/J08/J09, I1011/I2491/I2489, HN2/HN5 |
| R05, R06 | U03/J02/J11, I2286, HN1 (checked default, no light-type or handoff for a small substep) |
| R07, R09 | U04/J09, HN1 (connection preserves authorization, same approved form) |
| R12, R13 | U01/U08, J01, HN1/HN4 (Board vs immediate chat work) |
| R15, R16, R17, R18, R19, R20, R21, R22, R23 | U03/U04/U09, J08/J11, HN1 and I2483 |
| R25, R26, R27, R28 | U04/U08/U09, J11/J12, HN1/HN3: scheduled fields only; forbidden fields absent; only trusted app label; plain criteria |
| R33, R34, R35, R38 | U03/U09, J11, HN1/HN6 |
| R39, R40 | U04/U07, J09/I1261 (real creator, person and denial branches) |
| R42, R43, R44, R45, R61 | U02/U05, J03/J04/J12, I2489/I2298, HN2/HN3 |
| R47, R48 (settled subset), R51 | U06, J05, HN6 (one age, preserve ordinary chat rule) |
| R53 | U07/J06 (offline portion conditional), J07; keep package Export plan |
| R55, R56, R57, R58, R60, R62, R63 | §10 process evidence and §11 issue proof; one cut/landing, verified decision before build, compare actual elapsed time with three weeks, confirm rider coverage, file-owner manifest and #2427 ordering |
| R64, H01, H02, H03, H04, H05, H06 | U08/J04/J07, B5, I1083, HN4/HN5 |
| P01, P02, P03, P04, P05, P06, P07, P08, P09 | J07/I2093, HN4, including accepted/refused/no-chat restart |
| A01, A02, A03, A04 | U08/J07, HN4; #2495 focus and idle cases |
| R08, R14, R24, R29, R30, R31, R32, R36, R37, R41 | Conditional: U01/U03/U04/U07/U08, J01/J08/J09/J11, HN1/HN6 |
| R46, R48 (open subset), R49, R50, R52, R54 | Conditional: B2–B5, U05/U06, J03/J05/J06/J12, HN3/HN6 |
| R59, R65, R66, R67, R68, R69, R70, H07, P10 | Conditional: I2465/I2435/I2431/I1083, U01/U02/U04/U05/U06/U08, J01/J03/J05/J07/J09/J12, HN1–HN5 |

Acceptance is separate on two lines: code correct and tested on the exact candidate; and reachable by a person or agent with the expected permission. Neither has been established by this text.

## 13. User documentation in the same landing

| Page | Update |
|---|---|
| `docs/tasks.md` | Show handoff, common form, check default, questions, Next versus Inbox, task lifecycle, and whole-task retention using the approved R70/R48 choices. |
| `docs/plans.md` → `docs/workflows.md` | Introduce the new name and existing home, Execute/Stop/Play, member behavior and criteria choice; map integration routes and renamed tools without renaming package export. |
| `docs/goals.md` | Explain one acceptance list, suggestions, optional commands and what Check off means; show current and historical goal cards without a separate Definition of Done. |
| `docs/calendar.md` | Explain missed dates while a run stays open, occurrence-to-chat navigation and the approved recurring-chat option. |
| `docs/using-omnipus-ui.md` | Show Tasks/Workflows in Activity, direct children versus the Sessions tree, idle entry, keyboard focus and the Stopped label. |
| `docs/agents.md` | Teach handing over, finding prior work, messaging it, policy/permission differences and the new names for shipped and user-installed integrations. |
| `docs/notifications.md` | Show ordinary questions versus approvals, their recipients and valid response paths, and how settlement/deletion updates a second view. |
| `docs/settings.md` | Explain shared capacity and task retention, the existing independent rule for ordinary chats and exactly what the approved cleanup can remove. |
| `docs/export-import.md` | If R54 is approved, explain offline old-backup conversion and recovery; leave package Export plan instructions and semantics intact. |

## 14. Questions before the affected section can be built

1. **Exact runtime and API boundaries (§§2–4, 7–9).** What is the durable continuation/dispatch identity for a late follow-up to a settled task, and which failed/stopped tasks may continue in their existing chat rather than opening a fresh run? Confirm the exact model-input acknowledgement boundary for B2, how callers inspect refusal after acceptance, and the wait badge for an agent-recipient question. Confirm one ordinary-answer transport and shared failure envelope; there is no evidence the existing AskUserQuestion payload alone supports it.
2. **Field mutability and retired writes (§§2, 7–9).** Confirm parent changes, check-off/clear timing, reassignment, Git-copy/skill/reference edits after start, stable criterion IDs and list revision boundaries, checklist edit paths, workflow description/rationale/bounds writes, chat-goal amendments, and approved residual Board stage/status, evidence and timestamp writes. Confirm connection management scope without self-grants. These are contract choices, not permission to change product rules under R39–R41. `PlanCreateRequest` and `PlanUpdateRequest` don't declare `description` even though `src/lib/api/plans.ts` describes it; confirm intended parity before adding a path.
3. **Policy consolidation and rename limits (§§5, 7–8).** Confirm the folded operation scope for `delegate` reads and `clear_goal` versus the retained independent task verbs; honor the strictly merged setting and list losses explicitly. Confirm guided-setup nested key, internal fixed supervisor ID/address treatment, old-wire compatibility versus historical read-only decode, saved visibility mapping, and safe legacy criterion exit-expectation conversion. Keep support for package Export plan unchanged. Decide M12 eligibility and what is merely old history before making it unfindable through tools.
4. **Waiting, retries and cleanup (§§2–6, 11).** Decide R46/R48–R52/R54/R65–R69 as applicable. What is the precise empty-claim/Stop budget across attempts? If a reporting chat is gone, should final results go up to the nearest eligible ancestor or to the person? Do not confuse that with the decided question fallback R45. What happens when manual deletion contests a live run or a workflow reference, and which lifecycle/evidence/loose artifacts are genuinely task-owned? Confirm how boot distinguishes a fresh home from an old unmarked home and the CLI registration/command used for the approved offline conversion.
5. **Current behavior and projections (§§3, 8–10).** Keep Next auto-start and person Save to Inbox; R70 asks only about the ordinary local agent save-for-later path. Confirm how #2025's fresh-start failure is reported through the retained PATCH-to-start binding, what precise task-removal frame the authorized views observe, and whether workflow-level judging through the retained coordinator changes alongside R37. Confirm R14 and P10 independently of running-count rule H02.
6. **Delivery and scope (§§10–12).** Confirm the full same-file issue bundle, the prior prerequisites at the actual build base, responsibility for any changed paths not covered by the ownership inventory and the agreed elapsed-time calculation. Do not start a build step that depends on an open row. No issue is closed by this document.

### Brief coverage

| Point | Draft status |
|---|---|
| 1 — Open rows | Complete; current R70 included. |
| 2 — Task state | Complete for the draft, with undecided behaviors explicitly gated. |
| 3 — Four runtime jobs | Complete. |
| 4 — Answer to turn | Complete; B2 test included and R46 kept open. |
| 5 — Conversion | Partly resolved: procedure and B3 proof complete; legacy mapping/address choices open. |
| 6 — Cleanup | Complete for the draft; undecided scope explicitly gated. |
| 7 — Tools and parity | Complete for the draft; undecided parity rows explicitly listed. |
| 8 — Contracts | Partly resolved: surface inventory included; exact unresolved bindings/compatibility choices above. |
| 9 — Screens | Complete for the draft, conditional on the named open decisions. |
| 10 — One owner per file | Partly resolved: disjoint scope map included; concrete rename/build-only manifest and final overlap check not yet available. |
| 11 — Issue proofs | Complete as a plan, no closure verdicts. |
| 12 — Three test layers | Complete as a plan, no runs claimed. |
| 13 — Nine documentation pages | Complete as a list of updates, no user-doc edits in this draft. |
