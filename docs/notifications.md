# Notifications

## What it is

Notifications tell you about events in your workspaces: an agent waiting for your approval, a task that failed, a scheduled task that finished. Each event becomes one entry in the **notification centre**. Some events also show a short **pop-up** in the bottom-right corner of the page.

You decide per kind of event what notifies you and what also pops up, in **Profile → Notifications** (see [Choose what notifies you](#choose-what-notifies-you)), and per workspace in that workspace's **Settings** tab.

## Open the notification centre

1. Open the sidebar and select your username at the very bottom (the account menu).
2. Choose **Notifications**. The unread count shows next to it.

The centre opens on the right side of the page. **Escape** closes it and puts focus back on the account menu button. On a screen narrower than 480 pixels it takes the full width.

## What the centre shows

**Filter.** The row at the top is **All · Needs you · Tasks & plans · System-wide**. Each option shows how many unread entries it holds; while the list is first loading, or if it could not be loaded, no counts are shown. Choose one to see only that category; the left and right arrow keys move between the options. The centre opens on **All** each time.

**Entries.** Newest first. Each entry shows an icon and colour for how serious it is, the title, a short description and how long ago it happened. If the agent gave a reason for a failed task, the description quotes it, shortened to one line; otherwise it names a short cause. For more, open the run's chat or look at the task's **Result**. An unread entry has a tinted background, a bold title and a small dot next to its time; a read entry has a grey title. An entry that was dealt with elsewhere (for example an approval you answered in the chat, or a task that later ran successfully) shows **Handled**.

**Open an entry.** Select it. The entry is marked read, the centre closes, and you go to where the event happened:

| The entry is about | Selecting it opens |
|---|---|
| A chat (approvals, questions, paused goals, goal results) | That chat. For an approval it is the chat where the card is shown: for a task's card that can be your chat with the agent that started the task, or the task's own conversation (see [tasks](tasks.md#tasks-run-by-themselves)) |
| A task or a scheduled task | The chat of the run the entry is about; when the entry has no run, or the run is gone, the workspace's Tasks panel with that task open |
| A plan | The workspace's Tasks panel with that plan selected |
| An agent (a scheduled check that failed before any chat existed) | That agent's profile |
| A knowledge base | The workspace's Library at that folder, if that folder is still the same knowledge base |

Before it opens a chat or an agent, Omnipus checks that it still exists. If it was deleted since, a message says "This chat no longer exists." or "This agent no longer exists." and you stay where you are. If a task or plan was deleted since, the workspace's Tasks panel opens and says "This task no longer exists." or "This plan no longer exists." For a knowledge base it checks that the folder is still the same knowledge base; if the folder is gone, is no longer a knowledge base, or now holds a different one, a message says "This knowledge base is no longer available here." and you stay where you are.

On a narrow screen, where the sidebar lies over the page, the sidebar closes when an entry takes you somewhere.

**Delete an entry.** Each entry has its own delete button (the bin icon) next to it. Deleting removes the entry in every open tab.

**Signing out.** Your notifications belong to you. When you sign out, the notification centre and any pop-ups in that browser tab are emptied, and a change or delete that was still on its way is not applied to the next person. Whoever signs in next in the same tab sees only their own notifications and their own notification settings.

**Mark all read** marks every entry read. **Clear all** asks first, then deletes every entry.

Deleting an entry, or clearing all, does **not** answer anything. An approval or a question that is still waiting keeps waiting in its chat; answer it there.

Entries are deleted automatically after 30 days.

## Kinds of notification and their defaults

There are three categories. The three **Needs you** kinds are always on: an agent is stopped until you act, so these cannot be switched off.

| Category | Kind | Notify me | Also pop up |
|---|---|---|---|
| Needs you | Agent needs your approval | Always on | Always on |
| Needs you | Agent asked a question and is waiting | Always on | Always on |
| Needs you | Goal paused — waiting for you or blocked | Always on | Always on |
| Tasks & plans | Task or plan started | Off | Off |
| Tasks & plans | Task or plan finished (not scheduled) | Off | Off |
| Tasks & plans | Task or plan failed | On | On |
| Tasks & plans | Scheduled task finished | On | On |
| Tasks & plans | Scheduled task failed | On | On |
| Tasks & plans | Goal reached | Off | Off |
| Tasks & plans | Goal given up | Off | Off |
| System-wide | Knowledge base search index rebuilt after drift | On | Off |

A secure card for a website, for a login or for the [second step of a sign-in](browser.md#when-the-website-asks-for-a-second-step), counts as a question of the agent: the entry says, for example, "Mia asked you a question" and opens the chat with the card. It is **Handled** when the card closes.

Your own actions never notify you: moving a task on the Board, stopping a plan, or stopping a run you started produce no entry.

**Stop notices.** When you press **Stop** and it could not fully take effect (for example a tool request was already approved, or the stop request timed out), a **System-wide** entry says so. It shows under **All** and **System-wide**, opens the chat where you pressed Stop, never pops up, and has no switch in Settings. In a later version these notices move into the chat itself.

## Pop-ups

A pop-up appears only for a new entry of a kind with **Also pop up** on. Changes to an existing entry never pop up.

- **How long it stays:** information and success pop-ups stay 5 seconds, warnings 10 seconds, errors and **Needs you** pop-ups until you close them or the event is handled. Pointing at a pop-up, or moving keyboard focus into it, pauses the countdown; it continues with the time that was left.
- **Three at a time:** at most three pop-ups show. Further ones collapse into one line, "+N more — open notifications", which opens the centre. Every pop-up is also a centre entry, so nothing is lost. When a pop-up closes, the oldest waiting one takes its place with its full time.
- **One action:** each pop-up has one button that takes you to the event (**Open**, or **Review** for a waiting approval or question) and a close button (**Dismiss**). The button only takes you there; it never approves or denies anything itself.
- **Handled elsewhere:** a pop-up disappears in every tab when its event is handled, its entry is deleted, or the centre is cleared.
- **The chat you are looking at:** a **Needs you** event for the chat that is open and visible in this tab does not pop up; the card in the chat is where you answer it. Another tab, or this tab while it is hidden, still pops up.

Keyboard: pop-ups are in the normal Tab order after the page content. **Escape** closes the pop-up that has focus.

## When something goes wrong

| What you see | What it means |
|---|---|
| "No notifications" | There are no entries. |
| "Nothing under {category}" with **Show all** | There are entries, but none in the category you chose. **Show all** returns to **All**. |
| Grey placeholder rows | The list is loading for the first time. |
| "Notifications could not be loaded." with **Retry** | The list could not be fetched. Nothing is shown rather than an empty list that may be wrong. |
| "Could not refresh — showing the last loaded list." with **Retry** | The last list you saw stays, but it may be out of date until **Retry** succeeds. |
| "Could not delete." or "Could not clear.", with a **Retry** button | The delete or clear was not saved. The entries come back; **Retry** repeats the same action. Each entry whose delete failed shows its own message and **Retry**. An entry that was deleted in another tab meanwhile does not come back. |
| An entry stays unread after you opened it | Marking it read could not be saved, so it stays unread. |

## Choose what notifies you

**Profile → Notifications** (below **Chat display** on the Profile screen; the sidebar user menu opens Profile) lists every kind of notification, grouped as **Needs you**, **Tasks & plans** and **System-wide**. Each kind has two switches:

- **Notify me** — the event creates an entry in the notification centre.
- **Also pop up** — the entry also shows a short pop-up. This switch only has an effect while **Notify me** is on, so it is greyed out while **Notify me** is off.

The three **Needs you** kinds show a lock and "Always on — an agent is waiting for you": both their switches stay on and cannot be changed. You can still reach them with the keyboard, and a screen reader reads them as unavailable together with that sentence. The defaults for every kind are listed under [Kinds of notification and their defaults](#kinds-of-notification-and-their-defaults).

A change saves on its own; the line above the switches shows "Saving…", then "Saved". If a save fails, the message appears right below the row you changed, so you see it where you are working. If the save could not reach the server it shows "Not saved." with a **Retry** button; **Retry** sends it again. A change the server refuses shows the reason below that row and the switch goes back to its saved position. The reasons you can meet:

- "This switch is always on." — a **Needs you** switch cannot be turned off.
- "This kind of notification is not available yet." — the kind is not produced in this version, so it cannot be set.
- "System-wide notifications can only be set for all workspaces." — a **System-wide** kind can only be set here, not per workspace.
- "This workspace no longer exists." — a workspace override named a workspace that was deleted.

Any of these refuses the whole change, not just one switch.

**"These settings changed in another tab."** Another tab saved first, so your change was not saved. Your change stays visible until you select **Reload settings**, which shows the saved settings; then make your change again.

**"Your saved notification settings could not be read. Defaults are in effect."** The settings file on the server could not be read. **Retry** reads it again. The first change you make asks "Replace the saved settings?" and only after you confirm replaces the file with the settings shown. The unreadable file is not recovered.

If the settings cannot be loaded at all, the section shows an error with **Retry** and no switches, so you never see switches that do not match what is saved.

**For scripts and the API.** The same settings are read with `GET /api/v1/notification-preferences` and changed with `PATCH /api/v1/notification-preferences`. A change sends only the switches it changes, the `base_revision` it started from, and, for a workspace, `inherit` to go back to **Use global**. A change that leaves out `base_revision` or sends a field this shape does not have answers `400` and nothing is saved. A refused change answers `400` with one of the codes `notification_switch_locked`, `unknown_notification_kind`, `system_wide_kind_global_only` or `unknown_workspace` (the four reasons above), and nothing is saved. Two answers are `409`: `preferences_changed` means another tab or script saved first, and the answer carries `current`, the settings now saved (this is what **Reload settings** shows); `preferences_unreadable` means the saved file could not be read, carries no `current`, and the change is saved only when it is sent again with `replace_unreadable: true` (what confirming "Replace the saved settings?" does).

## Several people on one install

Until per-person access exists, every account receives the notifications for tasks, plans, Calendar schedules, chats that no signed-in person started, and system-wide events. A chat that a signed-in person started notifies only that person.

## Related pages

- [Settings](settings.md) — Settings and the Profile screen, which holds **Notifications** below **Chat display**.
- [Workspaces](workspaces.md#notifications-for-this-workspace) — different choices for one workspace.
- [Tasks](tasks.md), [Calendar](calendar.md), [Goals](goals.md) — the events behind most entries.
