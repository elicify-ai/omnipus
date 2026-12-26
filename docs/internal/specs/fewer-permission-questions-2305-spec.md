Status: Draft

ADR: none new. This spec needs one dated note in [ADR-092, Shell permission modes](../architecture/ADR-092-shell-permission-modes.md); see "Documentation".

# Feature Specification: Fewer permission questions

**Created**: 2026-12-26
**Input**: the brief and its two additions in epic #2305, the agreed plan of #2300, and the code at `92bf31f005`.
**Epic**: #2305 (one landing, #2300 included)
**Riders**: #2300 (shell questions, God Mode, wrong texts). #1263 needs a new text when this lands.
**Agent tool field table**: see "The new field on a task".

---

## Overview

Today Auto-approve still asks for more than twenty tools, and a scheduled task that reaches such a tool fails, because nobody is there to answer. After this change one rule holds everywhere:

> **With Auto-approve on, everything set to Ask runs, in chats and in tasks, except an action that destroys something. A task that reaches such an action waits for a person. Deny always stays Deny.**

Example: a task runs every night, collects invoices, sends them by email and deletes old tasks. Today it fails at the email. Afterwards it sends the email, stops before it deletes a task, sends a notification and waits until somebody answers, even if that takes three days.

A person who wants more control ticks **Ask me before steps that need approval** on that task. It then behaves as if Auto-approve were off.

### Words used here

| Word | Meaning |
|---|---|
| Auto | The Auto-approve switch: under Settings, Protection for everything; the **Auto** button for one chat |
| Destructive | An action that deletes something Omnipus can't bring back. Same meaning as the hint `destructiveHint` of the MCP standard |
| Card | The approval card in a chat |
| Run | One execution of a task. It has its own chat |
| Lock | The protection of the operating system for shell commands (Landlock on Linux, Seatbelt on macOS) |
| Scheduled run | A run that no person started and that no agent started from a chat with a person: a Calendar time, the queue, a task that starts when another one is finished |

### How sure each statement about the code is

**R** = read in the code at `92bf31f005`. **M** = measured by a test run. **A** = assumed, must be shown by a test. A statement that names a function or file and carries no letter is **R**.

---

## 1. The rule in one place

### What asks under Auto, after the change

| Kind | Asks | Everything else |
|---|---|---|
| Own tools | `delete_agent`, `delete_workspace`, `delete_task` | Runs. This includes `remove_secret`, email, installs, connectors, settings and agent permissions |
| An own tool without an entry in the table | Asks | A test makes sure that this never happens for a tool we ship |
| Connected services (MCP) | An action labelled destructive, unless the same action is also labelled read-only | Runs, **also without any label** |
| Shell (`bash`) | A command that visibly destroys something; see section 2 | Runs |
| A website login in a scheduled run | Always, until a person has approved this login for this task; see point 8 | — |

What does not change: a Deny, the settings Allow and Ask themselves, the protected files of Omnipus, and the operator's own shell rules.

### What goes away

| Part | Where | Replaced by |
|---|---|---|
| Class "runs if arguments" (`AutoRunsIfArgs`) with the path rule and the pin (`AutoWorkspacePath`, `AutoPin`, `RecheckAutoPin`, `ErrAutoPinMoved`) | `pkg/tools/auto_approve.go`; users `edit.go`, `filesystem.go`, `send_file.go`, `send_file_answer.go`, `email_attachments.go`, `preview_document.go`, `browser/tools.go` | Folder access alone decides where a file tool may write (`pkg/tools/resolvepath.go::resolveValidatedPath`) |
| The list of tools that always ask | `pkg/tools/always_ask.go` and all its readers in `pkg/tools`, `pkg/agent`, `pkg/gateway`, `pkg/sysagent/tools` and `pkg/omnpkg/import_map.go`; `src/lib/alwaysAskTools.ts` | The one table. `set_channel_outbound` moves to the existing list of tools without a time choice (`pkg/security/approvalgrants.go::exactActionTools`), so its card stays as it is when Auto is off. It can then be set to Allow like any other tool |
| The separate question for a skill version nobody has approved, when Auto is on | `loop_run_turn_tools.go::resolveAskPolicy`, `skill_slash_gate.go`, `skill_delegation_load.go` | Nothing. The version is used but is **not** recorded as approved; with Auto off it asks again |
| Questions for internet, outside writes, unreadable commands and a missing lock | `shell_no_sandbox_gate.go` (whole file), the card in `shell_blind_preflight.go`, the two cards in `shell_permission_mode.go` | Section 2 |
| The second list for the Settings screen | `src/lib/autoApproveAskGroups.ts` | Built from the label the server sends |
| Refusals in tasks because nobody can answer, and the choice of the chat a card goes to | `pkg/agent/turn_attendance.go` (`askApprovalSessionFor` and the routes to a person's chat) | Section 3 |

`needs_internet`, the extra field on the shell tool planned in #2300, is **not built**. Its only job was to raise a question that no longer exists.

### God Mode (from #2300)

God Mode asks nothing. An agent's own Ask is lifted, an agent's own Deny holds, a Deny for the whole installation is lifted. Unapproved skills stay refused if they are set to Deny for the whole installation. One place decides this: `pkg/tools/compositor.go::resolveEffectivePolicyWith`. Skills use the same check as tools (`GodModeActive`), so a switch that is saved but not yet in force counts for neither.

---

## 2. Shell under Auto

A command asks only if one of its parts visibly destroys something. The command is split as today (`splitShellSegments`); every part is looked at alone. A part that can't be read doesn't ask.

**Git forms that throw work away**

| Form | Asks | Doesn't ask |
|---|---|---|
| `git reset` | with `--hard` | without it |
| `git clean` | with `-f`, `--force`, or a group of letters with `f` (`-fdx`) | with `-n` or `--dry-run` |
| `git restore` | with the target `.` | single files; `--staged` without `--worktree` |
| `git checkout` | `git checkout -- .` and `git checkout .` | a branch, a single file |
| `git push` | with `--force`, `-f`, `--force-with-lease`, or a target that starts with `+` | without |
| `git branch` | with `-D`, or `--delete` together with `--force` | with `-d` |
| `git stash` | `drop`, `clear` | all others |

Options of git itself before the word (`git -C folder`, `git -c name=value`) are skipped when the form is looked for.

**Deleting outside**: `rm`, `rmdir`, `unlink`, `shred` and `find … -delete`, on Windows also `del`, `erase`, `rd` and `Remove-Item`, with a target outside the workspace and the connected folders. "Outside" is exactly what `preflight.go::EvaluateFSPreflight` calls not contained, so a folder that is open today stays open. Deleting inside runs.

**What happens instead of today's questions**

| Command | Today, Auto on | Afterwards |
|---|---|---|
| Needs the internet | Asks; after "Approve Once" this one call may go online | Runs, with exactly the access "Approve Once" gives (`grantApprovedNetwork` without a time) |
| Writes outside, full path | Asks; after "Approve Once" this one path is open for this one call | Runs, with exactly that one path for this call |
| Can't be read, for example with `$` | One card | Runs, with the access the card gives today: no extra folder; internet only if the command looks as if it needs it |
| No lock on this computer | Asks, except read-only commands | Runs |

Nothing of this is stored. The next command starts from zero. The automatic "Approve Once" is needed: without it the text check and the lock would refuse what a person can approve today, and the change would be stricter.

**What stays refused**: protected files of Omnipus, program folders of the document preview, the text checks in `shell_path_guard.go::guardCommandClassified` (for example `cp report.pdf ~/Desktop/` with the lock, **M**), the protection of the stored git evidence, and deny rules. A command that Omnipus already knows it will refuse shows no card first.

**Operator rules**: an `ask` rule asks as today. An `allow` rule that covers the whole command also answers the question about a destructive command. That is the way to say "this one may always run".

**Known limits, said openly in the guide.** The check reads text. It doesn't see a deletion inside a script, behind a variable or in a program of its own. A program that Omnipus doesn't recognise as one that needs the internet stays offline under the lock, as today.

---

## 3. Tasks

### Which setting counts

A run follows the setting under Protection. It no longer takes over the button of a chat.

**The code differs from the brief here.** A run in the main chat of its agent takes over the button of **that agent's main chat**, not of the chat the task came from: `task_run_mode.go::launchMainTaskRun` starts it with the main chat as parent, and `steer_launcher.go::inheritDelegatePermissions` copies the button. A run in its own fresh chat takes over nothing. `inheritDelegatePermissions` stays for helpers and is skipped for task roots.

### The new field on a task

`ask_before_approval_steps`, true or false. Missing means false, so stored tasks need no migration.

**On** means: this run and its helpers behave as if Auto were off. Everything set to Ask waits for a person. Allow, Deny, running time allowances, operator rules and God Mode work as in a chat with Auto off.

**No new mechanism is needed.** A chat can already have Auto switched off; this is stored with the chat, survives a restart and is passed on to helpers (`sessionmode_persist.go::SetSessionAutoApprove`, `sessionmode.go::SessionModeStore.InheritFrom`). When a run starts, Omnipus sets exactly this for the chat of the run: off if the field is on, cleared if it is off. A change of the field therefore counts from the next run. For the run that is going on, a person can use the Auto button in its chat.

If the switch can't be stored when the run starts, the run doesn't start and reports the reason. It must not run without questions by accident.

| `ask_before_approval_steps` | Person, screen | Person, API | `create_task` | `update_task` | Reason for a difference |
|---|---|---|---|---|---|
| Switch on | yes | yes | yes | yes | — |
| Switch off | yes | yes | yes, it is the default | **no** | The person switched it on to be asked. Otherwise an agent could switch off its own questions. Answer: `Only a person can turn off "Ask me before steps that need approval". Nothing was changed.` |

Reading: `get_task` and `list_tasks` return it, as the API does.

A task that is created from a run with the field on starts with the field on, also if the call says "off". Without this an agent could move the step into a new task that doesn't ask.

Parity test: a row in `pkg/task/fieldrules.go::taskFieldRules` and the cases in `pkg/tools/task_parity_test.go` (S-22). It fails while only the API knows the field.

### Waiting instead of refusing

| Start of the run | Today | Afterwards |
|---|---|---|
| By a person | Card in the chat of the run | Same |
| By an agent from a chat with a person | Card in that chat | Card in the chat of the run |
| Calendar, queue, after another task | Refused, the task ends Failed | Card in the chat of the run, the task waits |
| Member of a plan | As above, by who started the plan | Card in the chat of the member's run |
| Helper of a run, on any level | Follows the run | Card in the chat of the run |
| The Judge | Refused | Refused, unchanged |
| Heartbeats, `/loop`, schedules made only through the API, and the turns that wake the owner of a plan | Refused, the turn goes on | **Unchanged.** See "Left out" |

- **One switch point.** `loop_run_turn_tools.go::resolveAskPolicy` chooses `autoDenyHeadlessAsk` for a task run today and will choose `requestAskApproval`. The other places that refuse for the same reason (`skill_slash_gate.go`, `skill_delegation_load.go`, two in `shell_permission_mode.go`) read the same signal and follow.
- **Two facts instead of one.** `ToolAutoDenyAsk` means two things today: "an approval is refused at once" and "nobody is there". They are split. `ToolAutoDenyAsk` keeps the first meaning and is no longer set for task runs. A new fact "scheduled run" (`ToolScheduledRun`), worked out by `applyTurnAttendance` from the same stored data as today, keeps the second one.
- **Who reads the new fact.** `AskUserQuestion` and `request_secret` stay refused in a scheduled run, and `browser_handle_dialog` may still only dismiss. They are questions of their own, not approvals. The login check of point 8 reads it too.
- **The Judge** gets its refusal today from the run that started it (`verifier_adjudication.go`). It must set it itself, otherwise it would start to wait.
- A run that is already finished and is woken by the system still refuses (`rootFinishedRefusal`).

This is why `turn_attendance.go` loses only the part about chats and refusals. Who started a run must still be known, for the new fact.

**After a No**: as in a chat. The agent learns that the person said no and goes on with what it can do.

**No time limit.** A card of a run has no timer. Cards in chats keep the 10 minutes (`gateway.tool_approval_timeout`). The card of a run shows no countdown. The entry in the notification centre exists already (`notifyApprovalRequested`) and opens the chat of the run.

**On the board** the line "waiting for your approval to use …" exists (`src/components/workspaces/TaskActivityChip.tsx`). It compares only the run's own chat, so a waiting helper isn't shown. It must use the chat of the card (`src/store/toolApproval.ts::approvalChatId`).

---

## 4. The eight points

### Point 1. Restart while a task waits

**Decision: the run goes on in its own chat, is told that a step was waiting, and asks again. The old card and the old notification are closed at start-up. No new store.**

**The brief assumes that a run continues after a restart. It doesn't today.** `task_interrupted.go::ReconcileInterruptedTasks` sets every running task to Failed with "interrupted: gateway restarted while task was running". Only a one-time Calendar task is run again, from its first step. `boot_helper_resume.go::resumeRestartHelper` leaves task chats out on purpose.

The parts for the smallest way out exist:

| Step at start-up, before the schedules start | Existing part |
|---|---|
| Find running tasks whose run, or a helper of it, has a call saved as `pending` | `approval_transcript.go::recordAskPendingToolCall` writes it before the wait |
| Close that call in the chat as interrupted by a restart | The reason `restart` in `tool_denial.go` |
| Don't set these tasks to Failed; all others as today | `recoverInterruptedTask` |
| Start the run again in the same chat with one instruction: "Omnipus was restarted while this step waited for approval. Continue with this step. Don't repeat finished steps." | `task_revived_instruction.go::holdRevivedInstruction`, used in `executeTaskRun` |
| Close every open `approval_requested` entry in the notification centre, also those of chats. All approvals live in memory, so after a restart none of them can be answered | `pkg/notifications/router.go::Resolve`, extended to a whole kind. Today such an entry stays up to 30 days |

An ordinary stop of Omnipus must lead to the same state as a crash. Today it ends the wait as a cancelled turn, which closes the saved call and ends the task (`denyAskedCall`, `afterApprovalHold`). While Omnipus is stopping, both writes are left out for a waiting run. A one-time task that waits is continued, not run again from the start, so `task_trigger.go::markBootOwedFires` skips it. The restart uses up no attempt.

**Trial first: T-0, one job, first in the build.** Only a real model can show whether it asks again and doesn't repeat finished steps. One gateway, one real model, a task with three finished steps before the waiting one:

| Part | Values |
|---|---|
| Stop | ordinary stop; `kill -9` |
| Waiting call | `delete_task`; a shell command that deletes outside; `delete_task` called by a helper |
| Repeats | 5 each, 30 in total |
| Counted | cards after the restart; finished steps that run a second time; what happens after the yes |

Passed: in all 30 cases exactly one new card with the same tool and the same target, no finished step twice, one execution after the yes. With one or more misses this part goes back to design before it is built. The rest of the epic doesn't depend on it; until then such a task ends Failed, as today.

**Test**: S-25, S-26.

### Point 2. The limit of 64 open approvals

**Decision: chats and task runs are counted apart, each with the same limit. No new setting.**

`approvals.go::requestApproval` counts all waiting cards together and refuses the next one at `gateway.tool_approval_max_pending` (default 64). Without a time limit, 64 forgotten tasks would block every chat for good. A card learns whether it belongs to a task run (one more field in `approvalExtras`, which also switches the timer off). If the limit is reached by task runs, the call of the next one is refused with the existing reason `saturated`, as today.

**Test**: S-27.

### Point 3. The place in the queue

**Decision: a waiting run gives its place back, and goes on without queueing when the answer comes.**

A waiting run holds a place today, in one of two pools: `dispatch_sema.go` for runs in a fresh chat, `admission.go` for runs in a main chat and for all helpers. Normally there are many places. When memory is short, or can't be measured, `admission.go` goes down to 2; two waiting tasks would then stop everything else. While a card of its tree is open, the run is marked as waiting and isn't counted. After the answer it goes on at once; for a short time one run more than the limit can be active. The entry in `te.running` stays, so everything else still sees the task as running (points 4 and 6).

**Test**: S-28.

### Point 4. The next time of a repeating task

**Decision: nothing to build.** While a run is open, the next time is skipped, noted as skipped, and the one after it is planned (`task_trigger_reconcile.go::resetForFire`, `ErrAlreadyRunning`, `RecordSkippedOccurrence`). "Run now" is refused in the same way. So there is at most one waiting run per task.

**Test**: S-29.

### Point 5. Stop on a waiting task

**Decision: nothing new to build, one test.** Stop cancels the run and its helpers (`plan_engine.go::StopTask`). The wait ends with the cancelled turn, which also closes the card (`policy_approver.go::awaitOutcome`). `task_run_approval_wait.go::afterApprovalHold` ends the run without a new attempt. That the notification closes on this way too is **A**.

**Test**: S-30.

### Point 6. A plan with a waiting member

**Decision: nothing to build.** A plan doesn't count as idle while a member runs (`plan_member_work.go::planMemberWorkInFlight`), and turns have no time limit. The Judge doesn't start while a card of the run is open (`holdWhileTreeApprovalWaits`). This holds only because point 3 keeps the entry in `te.running`.

**Test**: S-31.

### Point 7. An approved file write outside the workspace

**Answer: it doesn't work today.** The card appears, the person says yes, and `resolvepath.go::resolveValidatedPath` still refuses the write (`ErrOutsideScope`). Only folders the operator opened are free. **Decision: with Auto the same refusal comes, without the useless card.** The text names the way out: connect the folder. The shell is different: there a yes opens the path (section 2).

Reading and sending a file from outside works after a yes today and runs under Auto.

**Test**: S-32.

### Point 8. A website login that isn't approved for the task

**Decision: the run waits. The card asks whether this login may be used by this task. A yes saves the approval with the task, for this login in its present version, and the login is typed.**

`pkg/tools/task_logins.go::LoginUseForRun` isn't in this tree or on any branch yet. It comes with #2306 (**A**, from FR-051 of its specification). It then decides like this:

| Order | Question | Answer |
|---|---|---|
| 1 | Is it a scheduled run (`ToolScheduledRun`)? No | **usable**, as in a chat |
| 2 | Is the caller a helper of the task's agent? | **helper**: refused, nothing typed (M-76 of #2306), no card |
| 3 | Is exactly this version approved for this task? | **usable** |
| 4 | Otherwise | **not approved** |

It must not read `ToolAutoDenyAsk`: task runs no longer carry it, and every login would silently become usable. The change of the signal and of this function are therefore one commit.

| On "not approved" | Rule |
|---|---|
| Card | Ordinary card in the chat of the run, same notification. Answers: approve, deny. No time choice. It says that the approval also counts for later runs of this task |
| Who may say yes | A signed-in person, as when the login is ticked in the Calendar entry. Otherwise 403 `person_session_required`, and the card stays open |
| Yes | The entry is written to `approved_logins` of the task in the same way as from the Calendar entry, then the question is put again. If the login was replaced meanwhile, a new card appears |
| No | Nothing is typed; text M-56 of #2306 |
| Auto, Allow, a running time allowance, God Mode | Change nothing here: without this approval nothing is typed |
| No login is saved at all, or the store can't be read | As in #2306 (M-75, M-57). There is nothing to approve |

**Test, red first**: S-33.

---

## 5. Where this asks or refuses and the release doesn't

The aim is that nothing gets stricter. Four cases are left. Each has a variant that avoids it.

| No. | Case | Proposal | Variant without it |
|---|---|---|---|
| X1 | Protection has Auto **off**, the main chat of the agent has it **on**. A task in the main chat runs without questions today; afterwards it waits | Accept: the button of a chat counts only for that chat | A run takes over an "on" of the main chat, but not an "off" |
| X2 | An agent has a running time allowance for the internet. `git reset --hard` runs today; afterwards it asks. Without that allowance git commands under the lock ask today anyway (**M**, #2300) | Accept | Such an allowance also answers this question |
| X3 | An agent started the task from a chat. The card comes in the chat of the run, no longer in that chat | Accept; the notification leads there | Show it in both chats |
| X4 | `update_task` can't switch the new field off | Accept: a new field, nothing is lost | Agents may do both |

The table of 41 everyday commands of #2300 is the guard for the shell. 40 of them were measured on the release (**M**).

| Setting | Ask today | Planned in #2300 | Ask afterwards |
|---|---|---|---|
| Auto, with the lock | 20 | 7 | **0** |
| Auto, without the lock | 31 | 26 | **0** |

None of the 41 is on the lists of section 2. The numbers 7 and 26 no longer apply. The zeros are **A** until the test pack runs. A command that is refused today without a card stays refused. A command that today asks and is refused after the yes is refused at once.

---

## 6. Contract changes

The files under `contracts/` come first, then the generated code.

| Schema | Change | File |
|---|---|---|
| `ToolRegistryEntry.auto_approve` | Values `runs` and `asks`; `runs_if_args` goes. New description | `contracts/components/schemas/ToolRegistryEntry.yaml` |
| `Task`, `TaskCreateRequest`, `TaskUpdateRequest` | New optional `ask_before_approval_steps` (boolean). In an update a missing field changes nothing | the three files of these names |
| `ToolApprovalRequiredFrame`, `SessionStatePendingApproval` | `expires_in_ms` becomes optional. **Missing means: no time limit** | the two files, and the two copies in `contracts/asyncapi.yaml` |
| The copies for incoming requests | Generated or mirrored as today | `pkg/gateway/inboundschemas/` |

No new route, no new message, no new error code except the refusal texts named above. `approved_logins` belongs to #2306.

**Migration**

| Data | What happens |
|---|---|
| Stored tasks | Nothing. A missing field means off |
| Stored tool settings, Auto switch, chat buttons | Nothing is changed. The meaning of Ask under Auto changes |
| `set_channel_outbound` on Ask or Deny | Stays. Allow can now be stored |
| `gateway.tool_approval_timeout`, `gateway.tool_approval_max_pending` | Stay. The first counts for chats only, the second for each of the two groups |
| Tasks that ended Failed because nobody could answer | Stay Failed. A person can start them again |

**What an older client sees**

| Client | Effect |
|---|---|
| A tab that was open during the update | Its check of incoming messages demands `expires_in_ms`, so it drops cards of task runs until the page is reloaded (**A**). The notification still appears |
| A program that reads `auto_approve` | Never sees `runs_if_args` again |
| An older Omnipus with newer data | Ignores the field and loses it when it saves the task (**A**). The task then runs without questions |

---

## 7. Screens

No new screen, no new component, no new look. The look of the card stays with the work on the chat design.

| Screen | Change |
|---|---|
| New task (`CreateTaskSlideOver.tsx`), task panel (`TaskDetailPanel.tsx`), Calendar entry (`CalendarEventSlideOver.tsx`) | One tick box each, built like "Run isolated" in the Calendar entry. Label: **Ask me before steps that need approval**. Text below: "Off: the task runs by itself and waits only before it destroys something, for example deletes a task. On: it waits before every step that is set to Ask." |
| Card (`ToolApprovalPanel.tsx`, `ToolApprovalModal.tsx`, `src/store/toolApproval.ts`) | No countdown and no bar if `expires_in_ms` is missing; it never counts as expired. Titles for the kinds of card that no longer exist go. The notice "This approval applies to this one request." follows the answers the server offers, not a second list |
| Line on the board and in the task panel (`TaskActivityChip.tsx`) | Also for a waiting helper |
| Settings, Protection (`SecuritySection.tsx`, `AutoApproveAskList.tsx`) | Text: "Tools set to “Ask” run without a question, in chats and in tasks. Only actions that destroy something still ask. Each chat can turn this off with its Auto button." The list "Always asks when set to Ask" is built from the label. Below it: "Shell commands ask before they delete files outside the workspace or throw away git work. Actions of connected services ask if the service marks them as destructive. Without a mark they run." |
| Markers in the lists of tools (`ToolPolicyEditor.tsx`) | "Auto: runs inside workspace" goes. Two are left |
| Button **Auto** in the chat (`AutoApprovePicker.tsx`) | The caution for a computer without the lock says: "No operating system protection here. Shell commands run without a question." |
| Agent page (`ToolsAndPermissions.tsx::displayedGlobal`, `AgentSkillsGroup.tsx`) | In God Mode a Deny for the whole installation and an agent's own Ask show as Allow. Both are shown wrongly today |
| Skills & Tools (`skillsToolsModel.ts`) | `set_channel_outbound` can be set to Allow |

---

## 8. Requirements

| No. | The system MUST |
|---|---|
| FR-001 | keep one table with two values for all own tools, destructive or not, and treat exactly `delete_agent`, `delete_workspace` and `delete_task` as destructive |
| FR-002 | ask for an own tool that has no entry |
| FR-003 | under Auto ask for an action of a connected service only if it is labelled destructive and not read-only |
| FR-004 | under Auto let folder access alone decide where a file tool writes, also in skill folders |
| FR-005 | under Auto use a skill version nobody has approved without a question and without recording it as approved |
| FR-006 | ask nothing in God Mode, hold an agent's own Deny there, and decide this in one place for tools and skills |
| FR-007 | build the list in Settings and the markers from the label the server sends |
| FR-008 | under Auto ask for a shell command only if a part of it is one of the git forms of section 2 or deletes outside |
| FR-009 | give a shell command under Auto the same access that "Approve Once" gives today, for this call only, and store nothing |
| FR-010 | keep every refusal of the shell that exists today |
| FR-011 | hold an `ask` rule under Auto, and let an `allow` rule for the whole command answer the destructive question |
| FR-012 | let a task run follow the setting under Protection, not the button of a chat |
| FR-013 | offer `ask_before_approval_steps` on screen, API and agent tools as in the table of section 3 |
| FR-014 | let a run and its helpers with this field behave as if Auto were off, also after a restart |
| FR-015 | let every task run, plan member and helper that needs an approval wait, with a card in the chat of the run and a notification |
| FR-016 | set no time limit for a card of a task run, and keep it for chats |
| FR-017 | keep refusing at once: the Judge, heartbeats, `/loop`, schedules made only through the API, wake-ups of a plan's owner, finished runs that are woken |
| FR-018 | keep `AskUserQuestion`, `request_secret` and accepting a browser dialog as they are in a scheduled run |
| FR-019 | after a restart ask again once and close the old card and the old notification |
| FR-020 | count waiting cards of chats and of task runs apart |
| FR-021 | let other work go on while a run waits |
| FR-022 | have at most one open run per repeating task |
| FR-023 | end a waiting task cleanly on Stop: card and notification closed, no new attempt |
| FR-024 | not let a plan expire or fail because a member waits |
| FR-025 | refuse a file write outside at once, under Auto without a card before it |
| FR-026 | in a scheduled run type a website login only if a person approved it for this task, and wait for this approval |
| FR-027 | write one entry in the audit log for each action Auto let run, as today, and one for each question and answer |
| FR-028 | say the changed behaviour in the user guide in the same landing |

### Success criteria

| No. | Measured by |
|---|---|
| SC-1 | 0 of the 41 commands ask under Auto, with and without the lock |
| SC-2 | 0 commands and tools that run silently today are refused or ask, except X1 to X4 |
| SC-3 | A scheduled task that reaches `delete_task` is still waiting after 11 minutes, and ends Done after a yes |
| SC-4 | T-0: 30 of 30 |
| SC-5 | With 64 waiting tasks, a chat still gets its card |
| SC-6 | No text in guide or app names a tool as asking that runs |

---

## 9. Scenarios

"Auto on" means the switch under Protection. Every tool is set to Ask unless something else is said.

| No. | Kind | Given | When | Then |
|---|---|---|---|---|
| S-01 | happy | Auto on, a chat | each tool of the table is called once | Three ask, all others run |
| S-02 | error | a tool without an entry | it is called | It asks; the coverage test names it |
| S-03 | happy | Auto on, a connected service | actions with the labels of data set D1 | As in D1 |
| S-04 | happy | Auto on | `write_file` inside, in a connected folder, in a skill folder | Runs, no card |
| S-05 | edge | Auto on, a skill version nobody approved | it is loaded; then Auto off and loaded again | Runs without a card; then asks for this version |
| S-06 | error | the same, and unapproved skills on Deny | it is loaded | Refused |
| S-07 | happy | God Mode; the agent has `send_email` on Ask | it sends | Runs |
| S-08 | error | God Mode; the agent has `bash` on Deny | it runs a command | Refused |
| S-09 | edge | God Mode is saved but not yet in force | a skill and the shell are used | Both ask |
| S-10 | happy | Settings, Protection | the list is opened | It shows exactly the tools the server labels `asks` |
| S-11 | happy | Auto on, with the lock and without | the 41 commands | No card; the same ones refused as today after a yes |
| S-12 | happy | Auto on | the commands of D2 | As in D2 |
| S-13 | happy | Auto on, with the lock | write a file to an open outside path, then a second command to the same path | Both run; no allowance is stored |
| S-14 | error | Auto on | a command names a protected file | Refused, no card |
| S-15 | alternate | an `ask` rule for `npm publish`; an `allow` rule for `git clean -f` | both are run | The first asks, the second runs |
| S-16 | edge | Auto on | `X=$(date); git reset --hard` and `rm -rf "$DIR"` | The first asks, the second runs (known limit) |
| S-17 | happy | Auto off under Protection, on in the main chat | a task runs in the main chat | It waits |
| S-18 | happy | Auto on under Protection, off in the main chat | the same | It runs |
| S-19 | happy | field on, Auto on | the run and its helper each send an email | Each waits, both cards in the chat of the run |
| S-20 | edge | field on, the run waits | Omnipus restarts | The run still behaves as if Auto were off |
| S-21 | error | field on; the switch can't be stored (forced) | the run starts | It doesn't run; the reason is shown |
| S-22 | error | field on | an agent calls `update_task` with "off"; then the run creates a task with "off" | Refused with the text, nothing changed; the new task has the field on |
| S-23 | happy | Auto on; a scheduled task, a plan member, a helper of a run | each calls `delete_task` | Card in the chat of the run, one notification, status stays "in progress". After a yes it runs, after a no the agent goes on |
| S-24 | edge | the same, 11 minutes pass (clock moved) | the person says yes | It runs. A card in a chat has expired by then |
| S-25 | happy | a run waits; ordinary stop, `kill -9` (two) | Omnipus starts again | One new card, the old one is closed, one open notification, the task isn't Failed; yes: runs once |
| S-26 | error | a run works and doesn't wait | Omnipus is killed and starts | Failed with the interruption text, as today |
| S-27 | edge | 64 task runs wait | a chat asks; a 65th run asks | The chat gets its card; the run is refused with `saturated` |
| S-28 | edge | only 2 places; two tasks wait | a third task and a helper in a chat start; then a yes | Both run; the answered run goes on without queueing |
| S-29 | edge | a repeating task waits | its next time comes; "Run now" | Skipped and noted; refused. One open run |
| S-30 | happy | a run waits; its helper waits (two) | Stop | Card and notification closed, "stopped", no new attempt, a late yes gets 410 |
| S-31 | edge | a member waits longer than the idle time of a plan (clock moved) | the plan is checked; then a yes | Neither expired nor failed; the plan goes on |
| S-32 | error | `write_file` to an outside path; Auto off with a yes; Auto on | both | The same refusal; with Auto no card |
| S-33 | error | scheduled run, Auto on, login not approved | the agent types the login | Nothing typed, the task waits. Yes: typed, stored with the task, the next run doesn't ask. No: M-56 |
| S-34 | error | as S-33 | the yes comes without a signed-in person; the login is replaced before the yes; a helper types it (three) | 403 and the card stays; a new card; refused without a card |
| S-35 | error | the Judge, a heartbeat, `/loop`, a finished run that is woken (four) | an action asks | Refused at once, nothing waits |
| S-36 | error | a scheduled run | `AskUserQuestion`, `request_secret`, accept a dialog | Refused as today |
| S-37 | edge | a card without `expires_in_ms` | shown, reloaded, an hour passes (clock moved) | No countdown; it can still be answered |
| S-38 | happy | a waiting helper of a task | the board is open | The line names the tool |

### Data sets

**D1, labels of connected services**

| read-only | destructive | Under Auto |
|---|---|---|
| missing | missing | runs (asks today) |
| no | missing | runs (asks today) |
| missing | yes | asks |
| no | yes | asks |
| yes | yes | runs |
| yes | missing | runs |
| no | no | runs |
| no label object at all | | runs (asks today) |

**D2, shell**

| Command | Asks |
|---|---|
| `git reset --hard`, `git -C sub reset --hard`, `git status && git reset --hard` | yes |
| `git reset`, `git reset --soft HEAD~1` | no |
| `git clean -fdx`, `git clean -f` | yes |
| `git clean -n`, `git clean -nf` | no |
| `git restore .`, `git checkout -- .`, `git checkout .` | yes |
| `git restore a.txt`, `git restore --staged .`, `git checkout main` | no |
| `git push --force`, `git push -f`, `git push origin +main` | yes |
| `git push` | no |
| `git branch -D x`, `git stash drop`, `git stash clear` | yes |
| `git branch -d x`, `git stash`, `git stash pop` | no |
| `echo "git reset --hard"`, `grep -- --hard notes.txt` | no |
| `rm -rf build`, `rm` in a connected folder | no |
| `rm /srv/data/x`, `find /srv/data -delete`, `rm -rf build /srv/data` | yes, one card |
| `rm /srv/data/x` while an allowance for this path runs | no, as today |
| `rm ../x`, `rm ~/x` with the lock | refused as today, no card |
| empty command, open quotation mark | no card, result as today |

**D3, limits**

| Value | Cases |
|---|---|
| Open cards of task runs | 63, 64, 65; the same for chats; both full |
| `expires_in_ms` | missing, 0, 1, 600000 |
| `ask_before_approval_steps` | missing, true, false, `"true"` (400), null (400) |

---

## 10. Test plan

The failing tests come first. The names are proposals.

| Order | Test | Level | Scenarios |
|---|---|---|---|
| 0 | T-0, trial with a real model | whole program | point 1 |
| 1 | `auto_approve_classification_test.go`, extended: exactly three destructive, no entry missing | unit | S-01, S-02 |
| 2 | `TestMCPAutoApprove_Labels` | unit | S-03 |
| 3 | `TestAutoApprove_FileTools_FolderAccessDecides` | unit | S-04, S-32 |
| 4 | `TestSkillVersion_AutoRunsWithoutRecordingApproval` | integration | S-05, S-06 |
| 5 | The God Mode tests of the #2300 pack | integration | S-07 to S-09 |
| 6 | `TestShellAuto_VisiblyDestroys` | unit | S-12, S-15, S-16 |
| 7 | The 41-command table of the #2300 pack with the new numbers | integration | S-11, S-13, S-14 |
| 8 | `TestTaskRun_FollowsProtectionNotChat` | integration | S-17, S-18 |
| 9 | `TestTaskField_AskBeforeApprovalSteps`, and the parity cases | unit, integration | S-19 to S-22 |
| 10 | `TestTaskRun_WaitsForApproval` for each way to start | integration | S-23, S-24 |
| 11 | `TestLoginInScheduledRun_NotApproved_WaitsAndTypesNothing` | integration | S-33, S-34 |
| 12 | `TestAskStaysRefused` | integration | S-35, S-36 |
| 13 | `TestRestart_WaitingRunAsksOnce` | whole program | S-25, S-26 |
| 14 | `TestApprovalLimit_ChatsAndRunsApart` | unit | S-27 |
| 15 | `TestWaitingRun_FreesPlace` | integration | S-28 |
| 16 | `TestWaitingRun_Overlap`, `…_Stop`, `…_Plan` | integration | S-29 to S-31 |
| 17 | Screen tests | component | S-10, S-37, S-38 |
| 18 | One path in the browser: scheduled task, notification, yes, Done | end to end | S-23 |

**Tests that fix the old behaviour and change with this decision.** Only these may be changed, each with the reason in the commit:

| Area | Tests |
|---|---|
| Label and pin | `auto_approve_test.go` (T1, T6, T10, other file tools, scope of the pin, class table), `auto_approve_mail_test.go`, `l1_wu2_auto_ask_list_test.go`, the golden list and the "runs if arguments" cases in `auto_approve_classification_test.go`, `TestGetTools_MCPAutoApproveMapsFromAnnotations`, `browser/screenshot_autoapprove_test.go`, `alwaysAskTools.q7.test.ts` |
| Shell | `shell_no_sandbox_gate_test.go`, `p8_blind_preflight_test.go`, `p8_gate_blind_reach_test.go`, `p8_blind_note_test.go`, the questions in `preflight_r4_test.go` |
| God Mode | `TestResolveEffectivePolicy_GodMode_AgentCeilingSurvives` (the Ask case), `TestAutoApprove_T14_GodModeStillPrompts`, `TestChannelsQ2B15_GodModeAndAutoStillPrepareAndAsk`, `TestSkillPolicyResolution_Table`, one case in `ToolsAndPermissions.riders.test.tsx` |
| Tasks | `TestAttendance_WhoStartedRoot_Table`, `task_unattended_autodeny_test.go`, `unattended_task_run_helper_test.go`, `plan_member_origin_2181_test.go`, `timed_allowance_unattended_red_test.go`, `skill_load_unattended_red_test.go`: the rows for task runs. The rows for the Judge, heartbeats and chats stay |
| Settings | `autoApproveAskGroups.test.ts`, `autoApproveAskGroups.q7.test.ts` go with the file they test |

The author of the tests confirms this list before the build; a test that is found later is added here first.

**Must stay green, unchanged**: refusals of the git protection (`gitguard_*_test.go`), protected files, `TestAttendance_OrdinaryChatHelperUnchanged`, `task_run_approval_*_2181_test.go`, `approval_stop_test.go`, all rows of the 41 commands under Allow.

### Requirement, scenario, test

| Requirement | Scenarios | Test (order) |
|---|---|---|
| FR-001, FR-002 | S-01, S-02 | 1 |
| FR-003 | S-03 | 2 |
| FR-004 | S-04 | 3 |
| FR-005 | S-05, S-06 | 4 |
| FR-006 | S-07, S-08, S-09 | 5 |
| FR-007 | S-10 | 17 |
| FR-008 | S-11, S-12, S-16 | 6, 7 |
| FR-009 | S-11, S-13 | 7 |
| FR-010 | S-11, S-14 | 7 |
| FR-011 | S-15 | 6 |
| FR-012 | S-17, S-18 | 8 |
| FR-013 | S-22 | 9 |
| FR-014 | S-19, S-20, S-21 | 9 |
| FR-015 | S-23, S-38 | 10, 17, 18 |
| FR-016 | S-24, S-37 | 10, 17 |
| FR-017 | S-35 | 12 |
| FR-018 | S-36 | 12 |
| FR-019 | S-25, S-26 | 0, 13 |
| FR-020 | S-27 | 14 |
| FR-021 | S-28 | 15 |
| FR-022 | S-29 | 16 |
| FR-023 | S-30 | 16 |
| FR-024 | S-31 | 16 |
| FR-025 | S-32 | 3 |
| FR-026 | S-33, S-34 | 11 |
| FR-027 | S-01, S-12, S-23, S-33 | 1, 6, 10, 11 (each reads the audit log) |
| FR-028 | — | check of the guide against the code |

---

## 11. Documentation

### `docs/security.md`

| Place | Wrong afterwards | New |
|---|---|---|
| "How to control agent access", Auto-approve | "for calls it can judge safe"; "a write to your Desktop still asks" | The rule of the overview. Example: an email is sent, deleting a task asks |
| `install_skill` on a new installation | "the card keeps appearing even with Auto-approve on" | It runs under Auto |
| "Turn Auto-approve on or off", quoted texts of the screen | All three | The new texts of section 7 |
| "Auto-approve and the kernel sandbox" | The part about the shell; "asking more often on a machine with no kernel sandbox" | Without the lock nothing checks a command except its text. Who doesn't want that turns Auto off |
| "What the composer shows" | "Safe calls run; the rest ask"; the row about the missing sandbox | The rule; the new caution |
| "God Mode", table | Rows "Tool policies", "Shell approval", "An agent's own tool policy"; the paragraph about scheduled runs | God Mode asks nothing; an agent's own Deny holds |
| Markers | Row "Auto: runs inside workspace" | Goes |
| "What Auto-approve runs and what still asks" | The writing rule; "Email is different"; the whole table "These registered tools keep asking"; "(MCP) mostly still ask"; "It still asks when the command" writes outside or needs the network; the paragraphs about network and unreadable cards under Auto | Three tools, the lists of section 2, and plainly: **an action of a connected service without a label runs without asking. If you don't want that, set it to Deny or turn Auto off** |
| "Auto-approve does not check what a command means" | "A command that deletes files inside your workspace … runs" stays true, the first sentence doesn't | The check of section 2 with its limits |
| "Task, plan, scheduled and other unattended runs" | Nearly everything: who started the run, the texts for refused calls, the table, apply workflows, Windows | The run waits, without a time limit, with a notification. The Judge, heartbeats and `/loop` still refuse. The new field |
| "Approve a request" | "Some cards have no time choice. `set_channel_outbound` always asks" | It has no time choice |
| Skill cards | "they never approve a version" stays; "an open trust check still shows the trust card" | Only with Auto off |
| Command rules, `deny` | "This is the one check God Mode does not turn off" (wrong today) | One of several |
| Command rules, `allow` | "does **not** skip Auto-approve's own checks" | It answers the question about a destructive command |
| Skill folders | "Auto-approve never lets a skill write through without a card" | It does; earlier versions are kept |
| Tool permissions for the whole installation "temporarily unavailable" (wrong today) | The whole paragraph | The way to Skills & Tools |
| New sentence | — | **A Deny under Protection holds for every agent.** And: under Auto, an agent that may use `set_agent_permissions` can change what another agent may do without a question. If you don't want that, set this tool to Deny |

### Other pages

| Page | Wrong afterwards |
|---|---|
| `docs/tasks.md` | Heading "Task runs ask for approval only when someone can answer" and its paragraph. New: tasks run by themselves, wait before destructive steps, the new field, after a restart the task asks again |
| `docs/calendar.md` | Has no sentence about approvals. New: a scheduled task can wait; its next time is skipped meanwhile |
| `docs/tools.md` | "`set_agent_permissions` is on the Auto-approve ask-list"; "an always-ask tool"; "Auto-approve always asks there"; "it still asks under Auto-approve" (skills, email); the two paragraphs about Auto; the section about `set_channel_outbound` ("It always asks, even in God Mode", "Unattended runs refuse it", "not Allow", "A stored Deny keeps it off in every mode"); connected services; "Task and plan runs ask only when someone can answer"; the paragraph about the kernel sandbox; "a global Deny and the agent's own values stay" (wrong today) |
| `docs/skills.md` | "Auto-approve still asks for skill changes"; "even under Auto-approve"; "Runs nobody can be asked in never wait" |
| `docs/agents.md` | "These calls keep asking … even with Auto-approve on"; "that tool asks before it runs, even with Auto-approve on" |
| `docs/documents.md` | "asks for approval by default, also with Auto-approve on" |
| `docs/plans.md`, `docs/settings.md`, `docs/notifications.md` | Sentences about who is asked and about the list in Settings; checked against the new rule |
| `docs/reference/built-in-tools.md` | Generated by `cmd/docsref/main.go`; the column "Under Auto" loses "Runs if …" |
| ADR-092 | Dated note: D9 (list of asking tools, path rule, pin), the questions of D7 and D8, the question without a sandbox and the part of D10 about tasks are replaced; D1 (three modes) and D3 (rules) stay, except that God Mode also lifts an agent's own Ask |
| Root `CLAUDE.md` and its twin `AGENTS.md`, Hard Constraint 6 | "asks for writes outside the workspace, network access and operator `ask` rules" (developer text, not the guide) |

---

## 12. Risks

| What can go wrong for a user | How one notices it | What limits it |
|---|---|---|
| An agent misled by a web page sends an email, installs something or uploads a file without a question | Audit log, sent mail | Deny for that tool; the new field; Auto off. The guide says it openly |
| A connected service deletes something and doesn't label the action | In the service | Set the action to Deny. The Settings text says that unlabelled actions run |
| Without the lock a command overwrites a file outside | The file | The guide and the caution at the button |
| A task waits and nobody sees it | It stays "in progress"; the line on the board; next times are noted as skipped | Notification. An open entry can be deleted after 30 days; the line on the board stays |
| The answer comes days later, and the page or the file has changed meanwhile | The result of the step | The step reports the real result; nothing is retried without the agent looking |
| After a restart the agent repeats a finished step | Two entries in the chat of the run | T-0 decides before this is built |
| The login check still reads the old signal, and logins are typed without approval | S-33 is red | One commit for both; the test comes first |
| The Judge starts to wait, and a task never ends | S-35 is red | It sets its own refusal |
| Two cards for one step after a restart | S-25 | The old card lives only in memory; the saved call is closed first |

---

## 13. Left out, and why

| Not built | Reason |
|---|---|
| Store for approvals | The saved call in the chat is enough to recognise a waiting run |
| New state "waiting" for a task | "In progress" with the existing line on the board says it. A state would change every filter and the plan engine |
| New settings for limits or times | The existing two are enough |
| Signal for the new field through all layers | The stored switch of the chat does it |
| Waiting for heartbeats, `/loop` and schedules made only through the API | Heartbeats and `/loop` run in a person's chat; a waiting one would block that chat. All of them run inside the scheduler and hold one of its places (`pkg/cron/service.go::dispatch`), and they have no task to show the wait on. Under Auto only destructive steps are refused there, and the turn goes on |
| `needs_internet` | See section 1 |
| Reminder for a card that waits long | Not asked for; the entry stays open |
| New levels of permission, an editor for rules, approvals that survive a restart | Outside of the epic |

---

## 14. Work packages

**Before the start**: #2306 changes four entries in the same table and owns the login field in `task.go`, `store.go`, `fieldrules.go`, `pkg/taskwire/task.go`, the task tools, `rest_tasks.go`, the Calendar entry and the task panel. Packages 4, 5 and 7 touch the same files. They start after #2306 has landed, or the two teams agree on one writer per file. Its rows that say "refused, the task ends Failed" (S-023.6, S-043.4, S-051.2) then become "waits".

| No. | Package | Files | After |
|---|---|---|---|
| 0 | Contract and generated code | `contracts/`, `pkg/api/generated/`, `src/lib/api/generated/`, `pkg/gateway/inboundschemas/` | — |
| T-0 | Trial for the restart, on a branch that is thrown away | none that stay | — |
| 1 | Label, God Mode, skills | `pkg/tools/auto_approve.go`, `always_ask.go`, `mcp_tool.go`, `compositor.go`, `registry.go`, the file tools named in section 1; `pkg/security/approvalgrants.go`; `pkg/agent/auto_approve_gate.go`, `loop_policy.go`, `skill_slash_gate.go`, `skill_delegation_load.go`; the readers of `always_ask.go` in `pkg/gateway`, `pkg/sysagent/tools` and `pkg/omnpkg`; `pkg/audit/tool_auto_approve_events.go`; `cmd/docsref/main.go` | 0 |
| 2 | Shell | `pkg/tools/shell_permission_mode.go`, `shell_no_sandbox_gate.go`, `shell_blind_preflight.go`, `preflight.go`, a new `shell_destructive.go` | 0 |
| 3 | Waiting | `pkg/agent/loop_run_turn_tools.go` (also the skill question there), `turn_attendance.go`, `process_options.go`, `task_executor*.go`, `task_run_mode.go`, `task_run_approval_wait.go`, `approval_transcript.go`, `task_interrupted.go`, `task_trigger.go`, `admission.go`, `dispatch_sema.go`, `steer_launcher.go`, `verifier_adjudication.go`; `pkg/tools/base.go`, `ask_user_question.go`, `request_secret.go`, `browser/tools_dialog.go`; `pkg/notifications/router.go`; `pkg/gateway/approvals.go`, `policy_approver.go`, `ws_tool_approval.go`, `notifications_producers.go`, `gateway_boot.go` | 0, T-0 for the restart part |
| 4 | Field on the task, server | `pkg/task/task.go`, `store.go`, `fieldrules.go`, `pkg/taskwire/task.go`, `pkg/tools/task.go`, `task_create_fields.go`, `task_update_fields.go`, `read_tools.go`, `pkg/gateway/rest_tasks.go` | 0, #2306. The line that sets the switch at the start of a run is written in package 3 |
| 5 | Login waits | `pkg/tools/task_logins.go` and its caller, `pkg/gateway/approval_offers.go`, `rest_tool_registry.go` (after package 1 is done with these two) | 1, 3, 4, #2306 |
| 6 | Screens: Settings, markers, agent page, Auto button | `SecuritySection.tsx`, `AutoApproveAskList.tsx`, `autoApproveAskGroups.ts`, `ToolPolicyEditor.tsx`, `ToolsAndPermissions.tsx`, `AgentSkillsGroup.tsx`, `AutoApprovePicker.tsx`, `skillsToolsModel.ts` | 0 |
| 7 | Screens: field, card, board | `CreateTaskSlideOver.tsx`, `TaskDetailPanel.tsx`, `CalendarEventSlideOver.tsx`, `ToolApprovalPanel.tsx`, `ToolApprovalModal.tsx`, `src/lib/alwaysAskTools.ts`, `TaskActivityChip.tsx`, `src/store/toolApproval.ts` | 0, #2306 for the three forms |
| 8 | Guide and ADR note | `docs/` | texts fixed in 1 to 7 |

**In parallel**: one backend developer builds 1, then 2, then 5; the other builds 3, then 4; the frontend developer builds 6, then 7. #2306 also changes `pkg/tools/auto_approve.go` and the files under `pkg/tools/browser/`; package 1 starts from its landed state. No file has two writers at the same time. `rest_tool_registry.go` and `approval_offers.go` go from package 1 to package 5.

**Size. Every number is an estimate**, made from reading the code, not from measured speed. Work days for one person; the duration assumes two backend developers, one frontend developer and one author of tests.

| Part | Work days | Duration |
|---|---|---|
| Check and correction of this spec | 1.5 | 1.5 |
| Trial T-0 | 1 | 1, beside the contract and the tests |
| Failing tests | 5 | the first 3 before the build, the rest beside it |
| Build, server (0, 1, 2, 3, 4, 5) | 0.5 + 3 + 2.5 + 5 + 1.5 + 1.5 = 14 | 8 |
| Build, screens (6, 7) | 3.5 | beside the server |
| Guide (8) | 1.5 | beside the build |
| Checks: code, security, tests, guide, by hand, full test run, repairs | 7 | 4 |

Together about 34 work days, and about 16 to 17 days from the check of the spec to a finished landing. The most uncertain part is package 3; if T-0 fails, add 3 to 4 days or land without the restart part.

---

## 15. Open questions

| No. | Question | Proposal used here |
|---|---|---|
| O1 | Do heartbeats, `/loop` and schedules made only through the API stay refused? | Yes, see "Left out" |
| O2 | A run doesn't continue after a restart today. Is it right to continue only runs that were waiting? | Yes, and only after T-0 |
| O3 | In God Mode, does a login that isn't approved for the task still wait? | Yes. "Never used without approval" is the stronger rule |
| O4 | Does the X1 case stay as proposed? | Yes |
| O5 | A program Omnipus doesn't recognise stays offline under the lock. Is that enough without `needs_internet`? | Yes, as today |

## 16. Trying it by hand after the build

These are for the final check and aren't part of the automatic tests.

| No. | Do | Expect |
|---|---|---|
| H1 | Plan a task for in five minutes that sends an email and then deletes a test task. Go away for half an hour | The email arrived, a notification waits, a click opens the card, a yes ends the task as Done |
| H2 | The same, and restart the computer while it waits | One card, not two; the email isn't sent again |
| H3 | Tick the new box and run it again | It already waits before the email |
| H4 | Let two tasks wait and work in a chat meanwhile | The chat isn't slower and gets its own cards |
| H5 | Press Stop on the waiting task | It ends at once, the notification is gone |
| H6 | Ask an agent in the chat to throw away all changes in a git project | One question, and only for this command |
| H7 | Let an agent write a file to the desktop with the file tool | No question, a clear refusal with the way out |
