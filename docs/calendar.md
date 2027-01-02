# Calendar and recurring work

The Calendar panel of a workspace is where everything that runs on a schedule lives: one-time runs, repeating series, and the outcome of each run. If work has to happen every Monday at 9:00, you set it up here.

## What it is

Every workspace has a Calendar panel, between Tasks and Library in the top bar. It opens beside Chat on **Week** by default. Choose **Day**, **Week**, or **Month** in its toolbar; Month stays inside the same panel, including the phone full-screen view. There is no Agenda view. Week and Day show scheduled runs as labelled chips at their fire times. Month is a compact day grid with up to three status-coloured dots per date. Dots do not open run details; switch to Week or Day to inspect a recorded run or edit its series. Clicking a Month date creates a new event.

In a narrow panel or on a phone, the toolbar controls wrap onto extra rows so the view choices, agent filter and **New task** button remain visible and easy to tap, and the date range is always shown in full. When the shown week or day has nothing scheduled, Week and Day show the note **No scheduled items — click a day to add one** above the grid, so it never covers the hour labels. Each Week day header shows the weekday and date on one line when the panel is wide enough for every day, and weekday over date for all seven days when it is not.

The Board, List and Graph hide scheduled tasks; use Calendar to manage scheduled and repeating work. The split keeps a repeating series separate from the task's last-run status: a run can be **Done** while future occurrences remain scheduled. Old web addresses still resolve: `/tasks` redirects to the Tasks panel and `/automations` redirects to the Calendar.

The calendar also records outcomes. In Week and Day, individual recurring-occurrence chips use the recorded run's status icon when a run exists (done, failed, skipped, or missed), or the scheduled or no-record state when it does not — no record means the run's history is unavailable (retention expired or the schedule changed), which is different from a run missed while Omnipus was down. One-time scheduled-task chips use a clock icon, with colour taken from the task's status. Clicking a recorded occurrence lets you inspect its status and, when available, its result and a link to the chat it ran in. If that chat is already open when a run fires, it updates live: the run's prompt appears as it is saved and the answer streams in as it is written when the model provider streams, and otherwise appears whole once the answer is complete (for example with non-streaming or multi-candidate providers), without a reload.

```mermaid
flowchart LR
  You[You] -->|set a repeat rule| Task[Scheduled task]
  Task -->|fires on schedule| Run[Agent runs the instruction]
  Run -->|records| Chip[Week/Day chip with run status]
  Chip -->|click| Panel[Available result and chat link]
```

A repeat rule keeps firing on its own; use Week or Day to review recorded runs and how they went.

## When you would use it

- Standing work on a rhythm: a weekly report, a monthly invoice check, a daily scan.
- One run at a chosen future time, without putting a card on the board.
- Reviewing outcomes: did last night's run succeed, and what did it produce?
- Planning a week: filter the calendar to one agent and read only their commitments.

## How to schedule repeating work

1. Open the workspace and choose **Calendar** in the top bar or panels menu.
2. Click a day, or a time slot in Week or Day view. The New task button in the toolbar works too. A New event panel opens with the date filled in: a plain day click defaults to 9:00, a time slot takes that exact time.
3. Fill in the title and pick the agent who runs it. Write the instruction, which is what the agent does each time the task fires, and add at least one acceptance criterion and one Definition of Done item.
4. Open the Repeat dropdown. It offers presets computed from the date you picked: Does not repeat, Daily, Weekly on Monday, Monthly on the third Monday, Annually on July 20, Every weekday, and Custom.
5. Pick Custom for anything else. Choose the frequency, from minutes to years, and a multiplier from 1 to 99. Weekly rules take a weekday selection, monthly rules take a day of the month or an nth weekday. End the rule with Never, On date, or After N occurrences. A plain-English summary of the rule is shown at all times.
6. Save. Week and Day show individual scheduled occurrences as chips, subject to the server's expansion limits; **More not shown** warns when expansion was capped. Month represents the returned event data with status-coloured dots, including the server's per-day groupings of frequent repeats where they apply. The grid itself prints no rhythm or count labels; hovering a date lists its first three event titles and can show a "+N more" count.

Leaving Repeat on Does not repeat, with a time set, creates a one-time task that runs at that moment. The Board, List and Graph hide it; use Calendar to manage it.

## How to edit or stop a series

1. In Week or Day, click a chip of the series to open its editor. For a rule-based repeating series, **Upcoming** appears only when future occurrences have loaded. In Month, switch to Week or Day first; clicking a date creates a new event.
2. Change the title or the agent and save. Changing only the title or agent leaves the saved schedule intact. Date, time and repetition are saved together.
3. Change the repeat rule or date/time and save. This starts a fresh occurrence count. A rule-only change to an existing series anchors it at now; a date/time change uses the date/time you selected. The editor warns about restarting the count before you save.
4. To end a series, edit it and set the end to On date or After N occurrences.

You edit a series as a whole: you cannot change one occurrence alone or drag its chip to another day. If a save is refused, the reason appears directly above the buttons and the panel stays open with everything you entered.

## How to let a scheduled task sign in to a website

When a task runs by itself with its Auto switch off, it may fill a stored website login only if you approved it for this task. With the switch on, and in God Mode, it uses the agent's saved login without an approval. You can approve it beforehand, as below, or when the task asks. A website where the browser is already signed in can still work without one.

1. Store the login first: ask the agent in its chat to sign in to the website. It asks you with a [secure card](security.md#website-logins).
2. Open the task's Calendar entry: in Week or Day, click a chip of the task. For a new event, pick the agent first. **Website logins**, directly below **Agent**, lists the logins of the chosen agent in this workspace, each with its website, name and user name. None is ticked at first.
3. Tick the logins the task may use, at most 20, and save. While a change of the logins or the agent is being saved, the ticks are locked, also if you close the task and open it again.

To take an approval away, remove the tick and save. This blocks later attempts to use the login, but does not undo a fill already in progress. Only a signed-in person can approve a login. An agent cannot do it, and a request with a command-line token is refused.

| What happens | The approval |
|---|---|
| You or an agent change something else in the task, or the next occurrence runs | Stays |
| The task gets another agent | All approvals end. If ticks were cleared, the entry says **Approvals belong to the agent. Choose again.** Logins of the new agent that you tick in the same save are approved |
| The login is replaced or deleted | Ends. Its line says **No longer valid: this login was replaced or deleted.** Tick the new login, which stands below it |
| A login you ticked is replaced or deleted before you save | It is not approved yet. Its line says **Replaced or deleted since you ticked it. Tick the new login, or remove this one.** You can save after that |
| A save includes a login that was replaced while the entry was open | Nothing is saved. Choose the current login and save again |
| The list can't be refreshed, for example because the server does not answer | Stays. The list says **The logins can't be checked right now — this list may be out of date.** Select **Retry** before you change approvals |
| The encrypted vault cannot be read | Does not hold until the vault can be read again. The entry shows an error with **Retry** instead of the list |

With the task's Auto switch off, if the task reaches a stored login you have not approved for it, it waits and shows a card in its run's conversation: *"If you approve, this task may use this website login now and in later runs of this task."* The card says the same thing whether the task fills one login field or several fields in a form. Select **Approve** to let the task fill this login now and in later runs; to remove that approval, untick the login in the task’s Calendar entry and save. If you deny, the task can't fill the stored login. The agent then normally reports that it can't go on, and the task ends **Failed**. Its **Result** shows the reason. Unless you switched it off, you get a notification that quotes the start of the agent's reason, or a short cause if it gave none. If the agent can finish the work without this login, the task can still end as done. Select the notification to open the run's chat, or the task if the run or its chat no longer exists.

## What you see on the calendar

Week and Day use labelled chips with the meanings below. Month represents the event data with status dots rather than these chip labels; when a task repeats more than three times in a day, the server groups that day into a single entry for the broader Month range, and the grid shows only its dot. A date's hover text lists up to three event titles and may include that day's grouping label. The toolbar also has an agent filter, set to All agents by default, which narrows the grid to one agent or to unassigned work the moment you pick a name.

| Chip in Week or Day | What it means |
|---|---|
| Recurring occurrence chip | One scheduled occurrence of a repeating task, at its fire time; the icon reflects its recorded run — done, failed, skipped, or a muted missed chip ("Omnipus was not running at this time; the run was skipped and will not be replayed.") — or its scheduled or no-record state |
| One-time chip | A one-time task's scheduled fire, shown with a clock icon and the task's status colour |
| More not shown | The server capped how many runs it expanded for that task; the days beyond the marker are not empty. This marker does not open run details |
| Due chip | A workspace task's deadline, including a task that also has a schedule, shown on its due date |

In Week, drag a due chip along the all-day row to move the deadline to another day; its time of day stays the same. Drop a due chip on a time slot in Week or Day to set the deadline to that exact time. Month has no dragging.

A one-time chip can be dragged to a time slot in Week or Day to move the task's scheduled time.

An agent heartbeat is separate from scheduled task work and does not appear on the calendar. See [agents](agents.md) to configure one.

## Notifications about scheduled runs

A scheduled task that finishes or fails notifies you and pops up by default. A manual **Run now** of a Calendar task counts as an ordinary task result (task finished or task failed), not as a scheduled one. Change this in **Profile → Notifications**; see [notifications](notifications.md).

When a failed scheduled run sends a notice to an agent's chat, the notice says it comes from Omnipus, not from you, and includes the task name and its recorded reason. It asks the agent to report the failure without retrying unless you ask. It does not change the schedule or the stop message in the run's own chat.

## Limits and things to watch

- **A scheduled run has no time limit.** It runs until the agent finishes or someone stops it. Older versions stopped a run after five minutes (`schedules.run_timeout_seconds`, or a per-schedule timeout); those settings are now ignored. Runs recorded with the status **timeout** by an older version keep that status in the history.
- Restarting or reloading the gateway does not add extra triggers for a scheduled task. If earlier starts left duplicate internal triggers, startup keeps one per task and logs each removed duplicate before the scheduler can fire. This cleanup does not change your task definitions or recorded task runs.
- **Saving settings does not interrupt scheduled work.** A settings reload keeps the scheduler running: a heartbeat check-in, a scheduled run or a `/loop` run that is in progress carries on, and runs waiting for a free slot stay queued. The two scheduling settings, the maximum number of runs at once (`schedules.max_concurrent_runs`) and the retry backoff (`schedules.retry_backoff_ms`), apply to the gateway's scheduler at once; they do not change the separate limits used by `/loop` and task triggers. After you lower the maximum, runs that already started or were already waiting finish under the old limit, so for a short while more runs than the new maximum can be active. A negative backoff value is refused and the reload reports an error. Where the gateway's scheduler stores its work follows `agents.defaults.home` as it was when Omnipus started; changing that setting needs a restart to take effect.
- A missed run is skipped, never replayed. If the server was down at the fire time, that occurrence is gone, and After N occurrences counts planned runs, not completed ones. The exception is a one-time run the server actually started and that a gateway crash, shutdown or restart then interrupted in the middle: the next gateway start runs that one again, once. A run you stopped yourself (the Stop button, the `/stop` command, or stopping the task) is not run again.
- After a gateway start, task work begins only once your agents are ready to take it. A scheduled run that comes due after Omnipus has checked its schedule for missed runs, a one-time run that is being run again after an interruption, and tasks in the **Next** column that start on their own wait for that moment. They can start a few seconds late, but each still runs exactly once.
- The first seconds of a start are the exception. Omnipus checks its schedule for missed runs early in the start, before it is ready to serve. A run that comes due between the moment the gateway is launched and that check is marked **missed**, the same as a run that came due while the server was down, and it is not run.
- If you change a task's schedule, or delete the task, while its run is still waiting at start-up, your change wins: the waiting run never happens. Any other edit, such as a new description, is used when the run starts.
- If a waiting run cannot start when your agents are ready, it is not lost silently:
  - If the task cannot be read at that moment, or the run fails to start for another reason, the run is kept. It is not tried again until the next gateway start, so until then the task simply stays where it was. To run it sooner, restart the gateway, or start the task yourself with the Calendar's **Run now**.
  - If the task's agent no longer exists, the task is marked failed and shows a failed run that names the missing agent. Give the task an existing agent and start it again. If the failed result cannot be saved, the run is kept for the next gateway start instead.
  - If the task was deleted while its run was waiting, the run is dropped.
  - Each of these cases is recorded as a warning in the audit log, with the task and a short reason, such as `task_unreadable`, `dispatch_failed`, `agent_missing` or `task_deleted`. The full error is in the gateway log.
- A fire that came due while the server was down is marked **missed** on the Calendar (in the occurrence's chip status), so the gap is visible instead of silent. One record per missed instant, at most the 20 most recent per task per boot; the run itself is never replayed. A one-time task's missed fire shows on the task's run history (the Calendar grid renders recurring schedules).
- The notification centre also records the missed dates. If the task was created in a chat app such as Telegram, Omnipus also tries to send one line to that chat for each missed day, at the next start. A task created in the web chat gets no chat message.
- **A scheduled task can wait for your approval.** A step that still asks makes the run wait, without a time limit, and a notification tells you. While it waits, its next time is skipped, as below. A one-time task that a restart interrupts while it waits runs again from its first step, so finished steps can happen twice. See [tasks](tasks.md#tasks-run-by-themselves).
- If an interrupted one-time run starts again and makes pictures with `create_image`, it may make them again. Your image provider may charge for those pictures again.
- A failed run does not stop the series. The next occurrence fires anyway; the failure is shown on its Week/Day chip.
- If the previous occurrence is still running when the next one is due, also while it waits for your approval, the next one is skipped. Later occurrences stay planned.
- The fastest repeat is once a minute.
- Monthly on day 29, 30, or 31 lands on the last day of shorter months, so nothing is skipped in February.
- Times hold their wall-clock position across daylight-saving changes. New rules use your browser's time zone.
- Tasks created before this editor existed, or through agent tools, can carry an old internal schedule format. They keep firing and appear on the calendar; opening one shows an old-schedule note with its next run and a fresh repeat picker. Saving a new rule replaces the old schedule, and the fire times may shift.
- A task an agent schedules with `create_task` or `update_task` follows the same Calendar rules. An agent stops its schedule by setting the task's trigger to manual; see [tasks an agent creates or changes](tasks.md#tasks-an-agent-creates-or-changes).
- No schedule syntax is ever shown or typed anywhere in the product. You always work with the repeat picker and its plain-English summary.

## Related pages

- [workspaces](workspaces.md) — what a workspace is; the Calendar is one of its panels.
- [tasks](tasks.md) — unscheduled work on the board, and how it differs from scheduled work.
- [agents](agents.md) — the agents you can assign scheduled work and heartbeats to.
- [goals](goals.md) — ongoing outcomes that outlive any one recurring task.
