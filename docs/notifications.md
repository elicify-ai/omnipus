# Notifications

## What it is

Notifications tell you about events in your workspaces: an agent waiting for your approval, a task that failed, a scheduled task that finished. Each event becomes one entry in the **notification centre**. Some events also show a short **pop-up** in the bottom-right corner of the page.

You decide per kind of event what notifies you and what also pops up, in **Settings → Notifications**, and per workspace in that workspace's **Settings** tab.

## Open the notification centre

1. Open the sidebar and select your username at the very bottom (the account menu).
2. Choose **Notifications**. The unread count shows next to it.

The centre opens on the right side of the page. **Escape** closes it and puts focus back on the account menu button. On a screen narrower than 480 pixels it takes the full width.

## What the centre shows

**Filter.** The row at the top is **All · Needs you · Tasks & plans · System-wide**. Each option shows how many unread entries it holds; if the list could not be loaded, no counts are shown. Choose one to see only that category; the left and right arrow keys move between the options. The centre opens on **All** each time.

**Entries.** Newest first. Each entry shows an icon and colour for how serious it is, the title, a short description and how long ago it happened. An unread entry has a tinted background, a bold title and a small dot next to its time; a read entry has a grey title. An entry that was dealt with elsewhere (for example an approval you answered in the chat, or a task that later ran successfully) shows **Handled**.

**Open an entry.** Select it. The entry is marked read, the centre closes, and you go to where the event happened:

| The entry is about | Selecting it opens |
|---|---|
| A chat (approvals, questions, paused goals, goal results) | That chat |
| A task or a scheduled task | The workspace's Tasks panel with that task open |
| A plan | The workspace's Tasks panel with that plan selected |
| An agent (a scheduled check that failed before any chat existed) | That agent's profile |
| A knowledge base | The workspace's Library at that folder |

If the task or plan was deleted since, the page says "This task no longer exists." or "This plan no longer exists." and you stay where you are.

**Delete an entry.** Each entry has its own delete button (the bin icon) next to it. Deleting removes the entry in every open tab.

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
| "Could not delete — Retry" or "Could not clear — Retry" | The delete or clear was not saved. The entries come back; **Retry** repeats the same action. |
| An entry stays unread after you opened it | Marking it read could not be saved, so it stays unread. |

## Several people on one install

Until per-person access exists, every account receives the notifications for tasks, plans, Calendar schedules, chats that no signed-in person started, and system-wide events. A chat that a signed-in person started notifies only that person.

## Related pages

- [Settings](settings.md#notifications) — the **Notifications** tab where you choose what notifies you.
- [Workspaces](workspaces.md#notifications-for-this-workspace) — different choices for one workspace.
- [Tasks](tasks.md), [Calendar](calendar.md), [Goals](goals.md) — the events behind most entries.
