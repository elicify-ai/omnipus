# Tasks

The Tasks panel inside a workspace is where you turn work into cards you can assign, start, and follow to completion. This page covers the Board, List and Graph views and the task detail panel.

## What it is

Every workspace has a **Tasks** control in its top bar, alongside Calendar, Library, Mail, and Team. Click it to open the Tasks panel beside Chat; click it again to close it. Chat is the page underneath, not a separate top-bar entry. The panel holds the workspace's one shared task list — yours and your agents' together — behind three views:

- **Board** — a kanban of eligible top-level workspace tasks, grouped by status in six columns. Scheduled tasks are hidden, and subtasks are not separate Board cards.
- **List** — unscheduled user tasks as a table, with per-column sorting and filtering. Unlike the Board, it can include subtasks as rows.
- **Graph** — top-level plan members and tasks with dependency relationships, drawn as a dependency map. Scheduled tasks are hidden, the same as on Board and List. That view belongs to planning; see [plans](plans.md).

Above the views, the compact **Plans** header and **New Plan** stay visible. The band is open by default when plans exist, and collapsed when there are none. Click **Plans** to fold or unfold it. The tile area has compact space above and below it. **Unhide done plans** is an unchecked checkbox at the bottom-left of that area, below **All tasks**; it appears when completed plans exist. Checking it reveals completed tiles. Click a plan tile to see that plan's tasks (the view also jumps to its graph), or **All tasks** to clear the filter.

The **Agent** and **Tags** filters narrow all three views and combine with the selected plan. They remain applied when you switch views. List also offers per-column sorting and filtering, like a spreadsheet: Priority, Status and Agent sort and filter; Tags filters only; Title and Updated sort only. Tasks refresh about every 15 seconds, so an agent's changes appear without a reload.

The heading and **Board / List / Graph** switch share the first toolbar row. The **Agent** and **Tags** filters sit to the left of **New Task** on one row directly underneath. This two-row layout is the same in a docked panel and full screen; long filter labels shorten rather than adding toolbar rows. With your system's high-contrast colours, the selected view is underlined.

**Board** is the default view. Opening the panel on **Board**, or selecting **Board**, widens it to its maximum docked width. Chat stays visible and never shrinks below its minimum width. Selecting **List** or **Graph** restores the previous width. Full-screen Board uses the window's available space.

Board shows all six equal-width status columns without sideways scrolling. If the panel cannot fit six readable columns, Tasks shows List instead with the quiet note **Board needs more room — showing list**. Board remains your selected view. The view automatically returns to Board when the panel has enough room again; it does not turn into a vertical stack of status groups.

List columns are **Pri, Title, Status, Details, Actions, Tags, Agent, Updated**. The narrow Details column contains each task's info icon. The Run/Stop action sits between Status and Tags. All columns stay present. When they need more room, scroll sideways inside the table to reach them; the header and rows stay aligned. No columns are hidden, and the page itself does not scroll sideways.

Task titles use fixed-height slots: **two lines with ellipsis** on Board cards and Graph nodes, **one line with ellipsis** in List. Narrowing the panel does not make a title slot taller. Normal words stay together; a word or URL longer than a whole line breaks only as a last resort. If the font-loading check fails, titles still use the available fallback font without changing their text. Plan tiles still wrap long titles within their width. The Plans strip and Board status headers use a darker surface than the task area.

Hover over a task's **info icon** for its full title, status, agent, tags, plan and last updated time. Keyboard focus on the icon also opens the details panel. Hovering or focusing the rest of the card does not open it. The panel appears above the scroll areas, never clipped by a column, table or graph. You can move from the icon into the panel to read it or use **Open task**. Moving away, **Escape** or a click outside closes it. On touch, tap the info icon to open it and tap outside to close it. The info action never opens or drags the task. Clicking the card or row elsewhere still opens the task; **Open task** inside the details panel does the same.

All Board cards have the same height, set by the tallest card's content within the two-line title limit. That height updates when tasks change or the panel resizes. The first row holds plain coloured priority text, the info icon and eligible actions; it never holds the title. The title has the full card width in its own two-line slot. A coloured left border shows the task's status, using the same colours as Graph; the full status word is in the info panel, not on the Board card.

The execution row shows the assigned agent, a progress animation while running, and elapsed execution time from the existing `started_at` and `completed_at` timestamps. The running duration updates live; Done and Failed keep their final duration. If timestamps are missing or invalid, the duration and its separator are omitted—there is no guessed time or dash. A task without an agent has no leading separator before its duration. A separate checklist row appears only when the task has todos, for example **6/7**.

Task tags are shown in the info panel and List, not on Board cards or Graph nodes. Pending approval and assignee warning icons remain visible in the first row; the info panel names the pending tool or the warning's fix. Attempt/try/paused state, delegation and last-activity information are also available there, without adding card rows. Run/Stop and other eligible task actions are always visible in Board, List and Graph, without hovering. A task in a plan still has no individual Run/Stop action.

## When you would use it

- You want to hand a piece of work to an agent and follow it without watching the chat.
- You want a shared backlog the whole team can see and prioritize.
- An agent created tasks during a goal or plan, and you want to review them.

## How to create and start a task

1. Open the workspace, then its **Tasks** panel.
2. Click **New Task** at the top right. A form slides in from the right.
3. Fill in the required fields: **Title**, **Goal**, at least one **Acceptance criterion**, and at least one **Definition of Done** item.
4. Pick an **Agent** to own the work, or leave it **Unassigned**. A task with no agent cannot run — it stays on the board as a human to-do.
5. Click **Create** to save the task in the Inbox column, or **Create & Run** to save it and start it right away.

To start a saved task later, press **Run** on its card (a play symbol), drag it into **In Progress**, or press **Start Task** in the panel. The engine then drives it: the agent works toward the goal, each run is judged against your criteria, and the card's status follows.

### Tasks run by themselves

A task runs by itself. Tasks don't follow the Auto-approve switch. Each task has its own setting. The **Auto** button of the chat a task came from doesn't count either.

The setting is the switch **Auto** in the task detail panel — the same switch is on the New Task form and on a Calendar entry. It says how every run of the task starts.

| Auto | What the task does |
|---|---|
| On (the default) | The run works by itself, also when the switch in Settings is off. It waits only before it changes the setup or destroys something, such as changing an agent or deleting a task |
| Off | The run starts with Auto-approve off, as in a chat with Auto-approve off. It waits before every step that is set to **Ask** — emails and website logins too — unless an approval you gave earlier still covers that step |

An existing task follows its own switch; a task saved before this setting existed has Auto on. A task that a run creates has the run's setting: a run with Auto off creates the task with Auto off, and only a person can turn Auto back on. If the calling run cannot be identified because its conversation history could not be checked, no new task is created. In the run's own conversation, the **Auto** button shows what counts for that run, and you can change it there for that one run. A **Deny** refuses the step in a task too; the task does not wait for you there. A shell command that matches an `ask` command rule makes the task wait. A website login follows the task's Auto switch; see [the Calendar](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website).

**A waiting task has no time limit.** It shows an approval card and a notification, and nothing happens before your answer. While a task waits for your approval, other tasks can run. An approved step waits for a free place if all are in use. The conversation then says so. If you delete the task while it or a helper is waiting for tool approval or for a free place, the step does not run. If Omnipus cannot read the task twice in a row while it waits, the run ends as **Failed** without using an attempt, and its chat explains why.

**Where the card appears.** If an agent started the task from a chat with you: in the chat where the task was created; if it wasn't created in a chat, in the chat where the agent started it. If the chat where it was created was deleted: in your chat where the agent started the run, if there is one, and otherwise in the task's own conversation. If an agent started it with no chat with a person behind it, for example an agent working from a schedule: in the task's own conversation. If you, the Calendar, the queue or an automatic start after another task started it: in the task's own conversation. Helpers the agent starts follow the same rule. A task in a plan follows who started the plan. The first **Stop** in a chat leaves the task's card alone, also in the agent's main chat; Stop all in the agent's main chat, or Stop on the task, withdraws it. A task's sign-in card follows the same rule: the first Stop leaves the card and the task's turn alone, so you can still sign in; Stop all in the agent's main chat, or Stop on the task, ends both.

**After a restart.** When you stop Omnipus, a task waiting for approval stops without waiting for your answer. The chat shows that the step did not run. The task ends **Failed**: "Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning." After a crash, the result can also name the tool that was waiting. If a restart closes an unfinished run, its row in **Run history** says: “Omnipus restarted before this run was finished, so it was stopped.” You can ask an agent in chat to start the task again. The new run has its own conversation and asks again if it reaches a step that needs your approval. A one-time Calendar task that was interrupted can start again by itself.

See [security](security.md#tasks-plans-and-scheduled-runs) and [what asks in Auto mode and God Mode](security.md#what-asks-in-auto-mode-and-god-mode).

### If the task conversation cannot be created

A queued dispatch, or a new manual start that uses the assigned agent's conversation store, must create its task conversation before handing work to the agent. If that store is unavailable, or creating the conversation returns an error, the start is refused instead of running without a conversation. This applies to both native agents and external command-line agents on those start paths. The refused start consumes no execution attempt, creates no run-history entry, and starts no model request, tool call, or external command.

| Start path | What happens after conversation creation is refused |
|---|---|
| Queued dispatch | Omnipus tries to save **Failed** with the creation error, then reads the saved task to verify that status. If it cannot confirm **Failed**, the returned error also says so. |
| New manual start through the web app or `run_task`, using the assigned agent's conversation store | The start returns an error; its caller tries to restore the task's previous status. It does not return a new conversation ID. |

If the task store also cannot save the failure or restore the previous status, the card may still say **In Progress** even though no work began. Fix the reported storage or agent-store problem before retrying; see [troubleshooting](troubleshooting.md#a-task-is-refused-before-work-starts).

## The task form

The fields on the New Task form, in order.

| Field | What it does | Required |
|---|---|---|
| Title | The card's name, up to 200 characters | Yes |
| Goal | What the task should achieve; the agent works from this | Yes |
| Priority | P1 Critical through P5 Minimal. P3 Medium is the default | No |
| Plan | The plan this task belongs to, if any | No |
| Tags | Free-form labels, used by the board filters | No |
| Acceptance criteria | Checks a finished task must pass | Yes |
| Definition of Done | Standing quality gates, judged every attempt | Yes |
| Agent | Who does the work. Must be on the workspace team | No |
| Depends on | Tasks that must finish before this one starts | No |
| Due date | A deadline, separate from any schedule | No |
| Todos | A checklist that shows its progress on the card | No |

Picking a plan reveals two more fields — the files the task may touch, and whether it assembles parallel work. Those belong to [plans](plans.md).

### Agent checklists

With checklist guidance enabled, agents are instructed to use `set_todos` when a request needs several steps or tool actions, creating the checklist before they start that work. They mark the current item `in_progress`, future items `pending`, and finished items `completed`, updating the full list as items finish. A direct answer — a greeting, a question, a one-step reply — needs no checklist, and the agent answers it directly. These are prompt instructions, not a guarantee of model compliance; see [shared operating rules](agents.md#shared-operating-rules-for-native-agents) for the registration and permission check, how reload applies changes, and the remaining per-request tool-list limit.

Every item must include `active_form`, a present-participle phrase describing work in progress: for example, `text: "Draft the Q4 summary"` and `active_form: "Drafting the Q4 summary"`. This phrase is stored separately; it does not replace the normal checklist text on the Board. Use `create_task` with dependencies for a durable multi-wave plan while keeping your current working checklist here.

The server applies the same phrase cleanup to `set_todos` and task checklist writes through the API. It removes bidirectional formatting controls (U+202A–U+202E, U+2066–U+2069, U+200E and U+200F), then trims surrounding Unicode whitespace. A result containing only whitespace or invisible Unicode format characters (category `Cf`), such as a zero-width space, counts as absent. Ordinary right-to-left text is unchanged, and joiners needed inside visible emoji, Indic or Arabic text are preserved. The limit is 500 Unicode code points **after** this cleanup.

A supplied `active_form` must be a string: on `set_todos` and through the API (task creation, task updates and checklist replacement alike), JSON `null`, numbers, booleans, arrays and objects are rejected before anything is saved — through the API with an HTTP 400 naming the field (for example `todos[0].active_form`), on `set_todos` as a recoverable tool error the agent can retry. On API writes the phrase stays optional: to omit it, leave the field out or send an empty string; empty and whitespace-only values count as omitted there. On `set_todos` calls the phrase is also required on every item: a call whose item has no usable phrase left after the cleanup above — the field missing, empty, whitespace-only or invisible-only — fails before anything is written, with an error naming the item (for example `todos[0]`) and showing an example phrase; the agent can retry the same call with the phrase filled in. Checklist writes on tasks from the Board or the API keep the phrase optional. A rejected update leaves the previous task unchanged.

The normalized phrase survives saved-task reloads and is included when the checklist is read back. Each call still replaces the entire checklist, so every item of every `set_todos` call must carry `active_form` again; previously supplied phrases are not carried over automatically.

### Tasks an agent creates or changes

An agent creates a task with `create_task` and changes one it created or is assigned to with `update_task`. Besides the fields on the form, it can set:

- `description` — a longer note about the task.
- `tags` — at most 16, each at most 64 characters. They are lower-cased, and repeats are dropped.
- `run_isolated` — `true` runs the task in its own isolated session.
- `max_attempts` — how many fresh runs the task gets (its retry limit). It must be at least 1 and no higher than the global limit in Settings. Left out, the task uses the global limit, which is three by default. On `update_task`, `clear_max_attempts: true` returns a task to the global limit; the two cannot be sent together.

Only the agent that created a task may change what it asks for — its instruction (`prompt`), criteria, definition of done or retry limit. The assigned agent is refused with a message that says so; the other fields stay open to both.

**Scheduling by an agent.** An agent schedules a task with `trigger`, in the same shape the web app uses:

| `trigger` | What it means |
|---|---|
| `{"type": "manual", "config": {}}` | No schedule. In the agent's own workspace the task begins in **Next** and starts automatically once the tasks blocking it are done, its plan (if it has one) is running, and the assignee's `run_task` permission is not set to Ask. A task for another workspace begins in that workspace's **Inbox** and waits for its team to pick it up |
| `{"type": "once", "config": {"at_ms": …}}` | One run at that time (milliseconds since 1970, UTC) |
| `{"type": "recurring", "config": {"rrule": …, "dtstart_ms": …, "tz": …}}` | A repeating series, managed like any series on the [Calendar](calendar.md) |

- `dtstart_ms` is the first occurrence in **milliseconds** since 1970 (13 digits, for example `1794816000000`). A value before 2000-01-01 is almost certainly seconds and is refused with a message that names the field and the unit, so the task cannot silently run at the wrong time.
- A task created with a schedule begins in **Inbox** and waits there for its occurrence.
- Adding a future schedule to a task in **Next** moves it to **Inbox** in the same save, so it cannot start early. Blocked, running and finished tasks keep their status.
- An agent cannot schedule a task in another workspace: creating one with a schedule there, or adding a schedule to one, is refused and nothing is saved. Only the assignee there or a person can schedule it.
- To stop a schedule, send `{"type": "manual", "config": {}}`. The schedule is removed and the task keeps its current status.

**Website logins.** An agent cannot approve a website login for a task; `create_task` and `update_task` refuse the option. You tick the logins the task may use under **Website logins**, in the task detail panel or in its Calendar entry. With Auto off, the task may use these logins without asking. Giving the task to another agent ends all its approvals. See [how to let a scheduled task sign in to a website](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website).

**What you see in chat.** When an agent creates, changes, starts or deletes a task, the chat shows a short card instead of the raw tool result, both as it happens and when you reopen the chat later. The card's heading says what the agent did: "I scheduled the task" (a new task that has a schedule), "I created the task" (a new task without one), "I updated the task", "I started the task" or "I deleted the task". If the agent starts a task that is already running, the heading reads "The task is already running", because nothing new was started. The card shows the task's title when the agent's call includes one and, when the call carries a schedule, that schedule in plain words rather than as a raw rule. A one-time run is shown in your own local time, the same way the task detail panel shows it. A repeating schedule is shown in the schedule's own time zone: its clock time, the days it falls on and the date it ends. For example, a weekly report scheduled for Monday morning in Berlin reads:

```
I scheduled the task
Weekly report
Repeats every week on Monday at 09:00 (Berlin time).
```

A schedule with an end date names the run time first and the end date last, with no clock time on the end date: "Repeats every day at 09:00 (Los Angeles time), ends November 10, 2026."

Every card for a create, an update, a start or a delete offers **Open tasks**, which opens the Tasks panel of the workspace the task is in, as reported back by the task tool. A card that shows a schedule also offers **Open calendar**, which opens that workspace's Calendar; cards without a schedule, and start and delete cards, have no **Open calendar**. This holds when the agent left the workspace out (the task then goes to the agent's own workspace) and when it named another workspace. A card never sends you to your default workspace instead. Cards in chats saved by an earlier version have no workspace in their result, so they show no links: open the workspace and click **Tasks**. If the task was saved but its schedule could not be activated, the card says so: "I saved the task, but its schedule isn't active. The saved schedule is still the one to use. Open Calendar and save it again." A call that fails, or that the task tool refuses, shows a short alert instead of a card. The alert is followed by **Open tasks** only when the failed result names the task's workspace; most failures happen before a workspace is known, so they show no link. When a reason came back, the alert names the action and then gives that reason as it was received, for example `I couldn't update the task. task "task_99" not found`. When none did, it reads "I couldn't create the task, and no reason was given. Try again." The action word is "create", "update", "start" or "delete". This is the same live and when you reopen the chat later.

## Task statuses

The Board has one column per status; the List has a Status column.

| Status | What it means | How it changes |
|---|---|---|
| Inbox | Captured, not triaged | Tasks created through the web form begin in Inbox. Agent-created tasks in the agent's current workspace begin in Next — unless the create carries a schedule (a `trigger` other than manual), which begins in Inbox and waits there for its first occurrence. Tasks delivered by an agent to another workspace begin in Inbox, awaiting local pickup. |
| Next | Triaged and ready | You move it, or an agent does |
| In Progress | A run is working on it | You start it, or a plan reaches it |
| Blocked | A dependency is unmet | Set and cleared automatically |
| Done | The last run passed | Final — a passing run or you set it |
| Failed | The last run failed, was stopped, or a queued start was refused | Retry opens a fresh run |

A task you stop shows as orange **Cancelled** rather than red **Failed**, inside the same Failed column. This includes pressing **Stop** in the task run's own chat; the task's info panel then shows **Cancelled** as well.

An **In Progress** task shows a spinning-arrow indicator on its Board card, List row, and Graph node, including task nodes in a plan's graph. A running plan's tile in the Plans band uses the same indicator. These task and plan indicators show no token counts; Chat keeps its existing token counter. The arrow follows the item's reported status, not a separate measure of model activity. With reduced motion enabled, it stays visible but does not spin.

```mermaid
flowchart LR
  Inbox -->|triage| Next
  Next -->|start| Run[In Progress]
  Run -->|passes| Done
  Run -->|fails, retries spent| Failed
  Next -.->|dependency unmet| Blocked
  Blocked -.->|dependencies done| Next
  Failed -->|Retry| Run
```

A task flows from Inbox toward Done; Blocked hangs off to the side until its dependencies finish.

**An agent can start a task only for an agent it has a trust line to.** When an agent calls `run_task`, Omnipus checks the workspace's trust lines (see [workspaces](workspaces.md#how-to-set-who-may-delegate-to-whom)) from that agent to the task's assignee. Running its own task needs the agent's own self-line, like any other pair. A refused start leaves the task untouched. The line's depth limit also follows the run: work started this way cannot hand off further than the line allows. Creating a task assigned to oneself does not need the self-line, but running it later does. A task you start from the web app, or one the Calendar or the queue starts, is not an agent's handoff and needs no line.

**Agents cannot certify their own task runs with `update_task`.** While working on that task, an agent cannot set its status to Done or Failed; it uses `goal_claim` with `met` and evidence when finished, or `blocked` if it cannot proceed. The judge decides the outcome of the run. Outside a run, `update_task` also refuses Done for a regular task with acceptance criteria: start the task so its work can be judged rather than skipping those checks.

## The task detail panel

Click or tap a card or List row and the task detail panel slides in. The separate info icon opens a read-only details panel first; **Open task** inside it opens the task detail panel. Every field in the detail panel saves as you edit; there is no Save button. From here you can:

- Change the status, assign a different agent, or move the task to another plan.
- Edit the goal, priority, tags, dependencies, due date, and checklist.
- Choose under **Website logins**, directly below **Agent**, which of the agent's website logins the task may use. With Auto off, the task may use these logins without asking. A tick is saved at once. While it is being saved, the boxes are locked. A task can have at most 20 website logins. If saving is refused, the tick goes back and the panel shows the reason. When you assign another agent, all approvals end. See [website logins in the Calendar](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website).
- Press **Start Task** while it is idle, **Retry** after a failure, or **Stop/Clear goal loop** while it runs. Stop and Delete both ask for confirmation.
- Press **Open in Chat** to read the run's conversation, once it has run.
- Read the **Run history**: one row per run, its outcome, and a link into its chat. An automatic retry stays in the same row; the link then opens the latest attempt's chat. Above it sit the latest verdicts on each acceptance criterion, with the evidence behind them — the judge is explained in [goals](goals.md).

**A stop can name a blocker.** When the agent working a task reports it cannot proceed, the task ends Failed without using an attempt, and the Result carries its report: `Blocked: <the agent's own reason>`, or a standard sentence when no reason was given. That Result is where you read the blocker. The run's chat (**Open in Chat**) does not repeat it as a line of its own: today the chat shows the run's ending as a general goal-ending line, such as **Goal not met**, with the goal's text. When the task's title can be read, the stop line itself is kept in the run's saved record — `Task "<title>" stopped: Blocked: <reason>`. Repeating work is named a routine in that line, `Routine "<name>" stopped: ...`: a task counts as a routine when its trimmed title starts with `Routine: ` (the space included) or when it has a repeating trigger, and only the reason's first line is kept. When the title starts with that prefix, the prefix is removed and what remains is trimmed, so the line shows the plain name without it. A delegated helper that reports an ordinary blocker gives the parent's chat a blocker report ("A delegated session reported a …-severity blocker: …"), not a stopped-helper notice. A run that hits an execution error instead is recorded as an error, with a plain explanation (next paragraph).

**A failed run records its reason.** A model-provider error that fails a task attempt records a reason of the form `<code>: <plain explanation>` — `rate_limited:` when the provider asks Omnipus to slow down, `unknown:` when the cause could not be placed. The Result can put a summary of the spent attempts before that reason, and the explanation may run to more than one sentence. Codes stay distinct even when the explanation reads the same. A settings problem that stops the run for good — rejected credentials (`provider_auth_failed`), a wrong model (`bad_model`), or a connection that cannot be set up (`model_route_unavailable`) — instead ends the task Failed with the reason and the settings to fix, without a code prefix and without using an attempt; see **Limits and things to watch** below for the model and connection cases. For these provider failures the Result keeps plain explanations: it does not copy the provider's own response text. The raw error goes to the gateway log through Omnipus's credential filter; treat the log as sensitive.

## Notifications about tasks and plans

A failed task or plan notifies you and pops up by default. A task or plan that starts or finishes does not, unless you switch it on in **Profile → Notifications**. Your own changes on the Board never notify you. Opening a task notification opens this panel with that task. See [notifications](notifications.md).

## Limits and things to watch

A settings reload is not a gateway restart. A task that is already running keeps its run and conversation through the reload; crash recovery does not mark that live run interrupted. If the gateway process actually restarts during a task, the interrupted run ends Failed and does not resume automatically. Retry starts a fresh run. The one exception is a one-time scheduled run that a gateway shutdown or crash interrupted: the next gateway start runs it again, once (see [calendar](calendar.md)). A run you stopped yourself is never run again.

An agent's `set_todos` scratchpad is a separate checklist card, not another execution of the task it is working on. If the agent uses the task's title for its scratchpad, two cards can have the same title: the assigned task and its working checklist. Creating the checklist does not start another task run.

A named connection that cannot be set up (`model_route_unavailable`), and a confirmed wrong model (`bad_model`) that no backup could absorb — the agent has no backup model, or the last model called in its chain was rejected this way — end a task **Failed** without consuming an attempt or restarting unchanged. With a backup model configured, a `bad_model` primary does not fail the task: the run continues on the backup, and a fallback notice names both models. The result names the failing provider/model and the settings to fix. Correct the model/provider pair or the provider's credentials and endpoint settings, then run the task again. These configuration failures are not temporary provider outages.

- **A task with no agent cannot run.** The engine skips unassigned tasks; assign one before starting.
- **The assigned agent must be on the workspace team** — its core members plus anyone reachable through delegation. See [workspaces](workspaces.md).
- **You cannot drag into Blocked or out of Done.** Blocked belongs to the dependency engine; Done is final.
- **A task in a plan is driven by its plan.** It has no Run or Stop control of its own; start, stop, and restart happen at the plan level. See [plans](plans.md).
- **Dependency circles are rejected.** A chain may not loop back on itself, and dependencies stay inside one plan.
- **Runs stop after the attempt limit** — three by default. When attempts are spent, the task lands in Failed.
- **Board, List and Graph hide scheduled tasks.** Use the workspace [Calendar](calendar.md) to manage scheduled and repeating work.
- **An assignee warning means the agent cannot finish this task as configured.** The warning names the fix, usually a tool permission; starting anyway fails at once.
- **Deleting a task cannot be undone.** The confirmation is your last chance.

## Related pages

- [workspaces](workspaces.md) — what a workspace is, and how its team decides who can be assigned.
- [plans](plans.md) — the Graph view, plan membership, and how a plan starts its tasks.
- [calendar](calendar.md) — scheduled and repeating tasks, which the Board, List and Graph hide.
- [goals](goals.md) — the goal loop behind every run, and the judge that scores it.
- [agents](agents.md) — the agents you can assign to a task, and what each is for.
