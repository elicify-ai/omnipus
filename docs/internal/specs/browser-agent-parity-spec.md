Status: Draft

ADR: none — no open design decision. This spec replaces the "explicitly out of scope" list in section D2.6 of [ADR-075, Workspace-scoped browser sessions](../architecture/ADR-075-workspace-scoped-browser-sessions.md).

# Feature Specification: Agents use the browser as well as Playwright does

> **Amended 2026-12-29 (founder decision, #2334): there is no control lock any more.** A person and the agent use the same browser tab at the same time. The rules stand in the note at the top of [ADR-085, Browser control handover](../architecture/ADR-085-browser-control-handover.md). In this spec that replaces FR-017 and US-4, the table at the top of FR-049, and every other place that speaks of the wheel, of giving the browser back, or of the agent's own extra tabs (scenario groups S-017 and S-049, S-012.4, S-022.6, S-026.5, S-027 and S-052.21 to .25 where they do; messages M-31, M-67 and M-112). What FR-049 says about Stop, letting go and the growing conversation still applies.

**Created**: 2026-12-25
**Input**: the founder's order of 25 December 2026 (all 27 gaps are built), the gap coverage list of the same day, a measured comparison with Playwright, and the finished design for #695. The founder's answers stand under "Founder decisions".
**Epic**: #2306 (one landing, branch `landing/browser-2306`; build steps are not landings)
**Riders**: #2341 (library upgrade), #1033 (seven faults), #695 (own tabs). #1995, #1302 and #2339 land on their own before this landing. #2342 (Shift key in the live view, epic #2334) is **not** a requirement here; it is taken along only if its fix sits in a file that this work changes anyway.
**Agent tool field table**: new stored objects are the website login, the saved login and a task's approved logins; see "API and Data".

---

## Overview

An agent in Omnipus can open pages, click, type and read. It cannot upload or download a file, use a payment form that is embedded from another site, press Ctrl+A, scroll, fill a whole form in one go, or say why a page is broken. When something cannot work, it often waits 30 seconds and then names the wrong cause. This spec closes all 27 known gaps and the seven faults of #1033, and sets speed targets.

After the change a user can say "download the invoice and put the total into the sheet", "fill in this booking form" or "check the checkout on a phone screen and record it", and the agent does it with its own browser tools. When the agent meets a login page, it asks for the login with a secure card in the chat. The person enters it once; Omnipus types it, only on the site it was saved for, and does not hand it to the agent. If the website then wants a code or an approval on the phone, that happens on a card in the chat, too; nobody has to open the live view for it.

**In scope**: rows 1 to 27 of the coverage list, the seven #1033 requirements, the library upgrade they are built on, speed, texts, permissions, user documentation. **Not in scope**: the live view for people (epic #2334) — but nothing here may break it. Applying the address check to every connection of the browser (#2349). Making the codes of an authenticator app itself (#2376, later).

### How requirements are numbered

The requirement number is the row number of the coverage list: **FR-001 is row 1, FR-027 is row 27.** FR-028 to FR-034 are the seven additions from #1033. FR-035 to FR-052 hold for everything. There is no FR-046. **27 rows plus 7 additions = 34 requirements that each need their own acceptance test against a real Chrome.**

### Three limits that stay

| Limit | Why | What the user sees |
|---|---|---|
| Solving captchas | A captcha exists to stop programs | The agent stops at once and hands the browser over (FR-027) |
| Google and some other sites refuse controlled browsers | They do so for every tool of this kind | The agent reports the site's message and hands over |
| Firefox and Safari | Both comparable tools ship Chrome too; Omnipus manages one Chrome | Pages are tested in Chrome only |

### Words used here

| Word | Meaning |
|---|---|
| Embedded page | A page shown inside another page (an iframe), for example a payment form |
| Web component | A custom page element with its own inner structure. "Open" ones can be looked into, "closed" ones hide it |
| Locator | How an agent names an element: `selector`, `text`, or `role` with `name`, plus `index` and `frame`. Which tool takes which: see FR-014 |
| Working folder | The agent's own working folder in this turn, the one its file tools use. Everything the browser writes goes there |
| **Website login** | User name and password for one website, entered by a person on the secure card (FR-024) |
| **Saved login** | A copy of the signed-in state of a website: its cookies and local storage (FR-023). It holds no password |
| Unattended run | A run in which nobody can answer a question: a schedule, the queue, a task that starts by itself |
| Character | One Unicode code point. All limits and positions in this spec count these. An emoji made of several code points counts as several |
| Wheel | Control of the browser. A person takes it in the live view and gives it back with a message |
| Turn | One run of an agent, from the message that starts it to its answer |

---

## What this spec replaces, changes and keeps

| Document | Section | This spec |
|---|---|---|
| ADR-075, Workspace-scoped browser sessions | D2.6 "Explicitly out of scope" (network interception, frame targeting, drag and drop, cookie and storage work) | **Replaces** (dated note there). All four are built. Its other line, no engine swap and no new runtime program, is **kept** |
| Browser agent capability spec | FR-029 (`browser_upload_file` held back until #659) | **Replaces.** #659 is closed; the tool is registered. Default stays "ask"; Auto-approve now skips the question |
| Browser agent capability spec | FR-017 (64,000 limit), FR-038 | **Keeps** the limit, **adds** reading on and searching (FR-021) |
| Browser agent capability spec | FR-041 (in an unattended run `browser_handle_dialog` refuses `accept: true`) | **Keeps** it for alert, confirm and prompt. **Changes** one case (dated note there): the agent may accept a "leave this page?" that its own step raised (FR-050) |
| Notifications spec | Source of `question_asked` | **Adds** one: a waiting website card (FR-052). No new kind |
| Notifications spec | §13.6, texts of `task_failed` and `schedule_failed` | **Changes** the body (note there): the agent's own reason when the agent reported the failure (FR-051). Where a click leads is **kept**: the chat of the run, §7.6 |
| ADR-085, Browser control handover, and its spec | D2 (a deferred call), D5 (nothing is captured while a person drives), D7 (`browser_handover`) | **Keeps** the rules, **changes** the texts that tell the agent to stop all browser work, and **adds** the agent's own tabs (FR-017). **Changes** when the agent may hand over (dated note there): not where a card in the chat does it (FR-052) |
| ADR-085 and its spec | D3 (the next message gives the wheel back) | **Extends** (dated note there): a person's message during a running turn gives it back too. The later corrections there (only a person's message counts; a held wheel runs out; a question card does not count) are **kept** |
| ADR-055, Browser tab activation and session lifecycle | Which tab is in front | **Changes** one case (dated note there): after an agent's own extra tab comes forward, the person's tab is put back in front |
| ADR-041, Browser tabs (multi-target) | Tab list and numbering | **Keeps**, adds a third group in the list |
| Kept as they are | ADR-075 D2.1, D2.2, D2.10, D2.11; browser agent capability spec FR-018; ADR-061 (WebRTC is the only live video; recording uses the same stream); the specs on browser ownership, shared Chrome, signed-in browsers and wiring | **Keeps.** "Saved login" here means a website's, never a sign-in to Omnipus |
| ADR-046, Unified filesystem workspace model | One checkpoint for every path | **Keeps**: uploads, downloads, PDF, pictures and recordings all pass it. Uploads move from its rule for writing to its rule for reading |
| ADR-077 (two-layer tool policy) and ADR-092 (shell permission modes) | Ceiling plus tightening; Auto-approve | **Keeps** the layers. **Changes** the list of tools that ask even under Auto-approve: `browser_upload_file` and `browser_evaluate` leave it (dated note in ADR-092). New entries are under "Permissions" |

---
## Founder decisions of 25 and 26 December 2026

Nothing is open. These answers are built into the requirements.

| No. | Decision | Where |
|---|---|---|
| B1 | A card in the chat collects user name and password; Omnipus types them into the browser and does not hand them to the agent. This is **the** way for passwords. No bigger promise is made than that | FR-024, FR-041 |
| B2 | A scheduled task may use a website login, but only one that a person approved for exactly this task beforehand | FR-051 |
| B3 | An agent may upload the files it can read, decided by the same check as reading a file | FR-001 |
| B4 | The address check stays as it is in this work. Applying it to every connection of the browser is issue #2349 | FR-042, "Not in scope" |
| B5 (26 Dec) | A saved login may also be typed in a turn started by a message from a chat channel, by the agent and its helpers. For scheduled tasks B2 stays, and nothing changes for the other card secrets | FR-024 |
| B6 (26 Dec) | A saved login is only typed into the real website, never into a page that comes from a network rule of the agent. Exact promise since 27 December: see FR-024 | FR-024, FR-025 |
| B7 (26 Dec) | If the workspace of a login card no longer exists, nothing is saved | FR-024 |
| B8 (26 Dec) | Text is typed at once, as Playwright does it, so that a whole form is fast. One key at a time only when a field needs it | FR-039 |
| B9 (26 Dec) | A person finishes a sign-in from cards in the chat, the second step included. The live browser is an extra way, never the required one where a card can do it | FR-024, FR-052 |
| B10 (26 Dec, changed 28 Dec) | When a website offers "remember this device", Omnipus ticks it itself, without asking and before the code goes in, so a code is needed less often. Until 28 December the agent had to do it | FR-052 |
| B11 (26 Dec) | Codes that Omnipus makes itself from an authenticator secret come later, as epic #2376. They are not part of this landing | FR-052, "Not in scope" |
| B12 (26 Dec) | The card is part of the chat, not a dialog and not a popup. It stands under the last message, directly above the message box, and stays there while the messages scroll | FR-052, FR-023 |
| B13 (27 Dec) | The tool for the card, `request_secret`, is not hidden: every agent that may use it sees it from its first request on | FR-052 |
| Permissions | Every tool follows the normal tool permission: ask, allow or deny. With Auto-approve on, no tool of this work asks. No tool gets a question of its own | FR-043, "Permissions" |

**How it is done unless you object:**

| Point | What it means for you |
|---|---|
| Downloads need no question | They are part of a click or of opening an address. Files land only in the agent's own folder and are never overwritten. The answer and the audit log name each file |
| No video recording on Windows | The live view does not run there. Steps and pictures work |

---
## Existing Codebase Context

Read at release commit `00cc250dc`. The code graph has no index for this branch; each developer runs the impact check before editing.

### Symbols involved

| Symbol | Role today | Change |
|---|---|---|
| `pkg/tools/browser/register.go::RegisterTools` | Offers 17 tools; upload is built but not offered | Offers the 20 of this spec |
| `register.go::resolveTurnScope` | Picks the tab set for a call | Own tabs (FR-017) |
| `pkg/tools/browser/target.go::resolveTarget` | Finds an element | Embedded pages, web components, several matches (FR-014 to 016) |
| `actionable.go::waitActionable` | Waits until an element can be used | Works in embedded pages |
| `tools.go::controlledResult` | Refuses while a person drives | Text and own tabs |
| `manager.go::ValidateURL` | Checks the address given to a tool | Moves to its own file; its rule stays as it is (FR-042) |
| `pkg/agent/loop_run_turn_tools.go::guardAndDispatch` | Runs one call. The operator's hooks, the permission and the question to the person come **before** it, in the same file (`resolveAskPolicy` for the question) | The earlier checks become callable for each step (FR-022) |
| `pkg/agent/tool_denial.go::autoDenyTaskPlanReason` | What happens to a call that needs a yes when nobody can answer: refused, the agent reports it, the task ends Failed | Used unchanged for upload; the refusal of a login that is not approved takes the same way (FR-051) |
| `pkg/tools/resolvepath.go::ResolvePath` | The one file check. The upload tool uses its write rule today | Upload uses its read rule, like `read_file` (FR-001) |
| `pkg/task/task.go::Task`, `pkg/tools/task_update_fields.go` | The task and what agents may change in it | Approved logins, for persons only (FR-051) |
| `pkg/agent/task_notify.go::publishTaskOutcome` | Notification when a scheduled task fails, with the cause | Quotes the agent's own reason when the agent reported the failure (FR-051); otherwise a fixed sentence, as today |
| `pkg/agent/session_worker.go::trySteerIntoLiveTurn` | Passes a message into a running turn | A person's message gives the wheel back |
| `pkg/tools/auto_approve.go` | Which tools ask even under Auto-approve; upload and page scripts are among them | Both run; the new tools too (FR-043) |
| `pkg/tools/request_secret.go`, `pkg/secretrequest`, `pkg/credentials` | Secure card and encrypted store | New kinds: website login; sign-in step, which is never stored (FR-052) |
| `pkg/agent/browser_steps.go::PersonWrote` | Says whether a person's message waits for this turn | The waiting card asks it too |
| `pkg/gateway/notifications_producers.go::notifyQuestionCard` | Notice for a waiting question card. A secure card raises none today, only the mark in the sidebar | A website card gets the same notice |
| `pkg/gateway/replay.go`, `websocket_chat.go::buildUserMessageFrame` | Answers to question cards are left out when a chat is loaded; the message that sets the agent going after a secure card is shown as if the person had written it | That one is left out too, live and after loading |

### Findings that shape the design

| Finding | Certainty | Consequence |
|---|---|---|
| Chrome runs embedded pages from other sites as targets of their own. The switch we set against this has no effect | Tried (T-01, macOS, Chrome 151): found, clicked, typed into and read in all ten runs | Each is attached on its own; rules in FR-014 |
| Text put in at once sends `beforeinput` and `input` like a key does, but no key events, and `change` when the field is left. For Chrome it counts as an action of a person, so a page may ask "leave this page?" after it | Measured (macOS, Chrome 149): the question came after text at once and after keys, and never without typing | Text goes in at once by default (FR-039); S-050.21, .23 and .24 hold unchanged |
| #1033 is half built on `landing/browser-1033` | Read; never run against Chrome | It is continued on this branch; what is usable is kept |
| Text over 64,000 characters is cut only after everything was built | Read and measured | Stays so for the description: Chrome gives its answer as a whole. FR-038 says how long it may take |
| The card already pauses the agent and starts it again after the answer, with names only | Read: `request_secret.go::Execute` | The login card uses its states and its way of going on, nothing else (FR-024) |
| After a card that pauses the agent, the page lives only about 5 minutes longer without a viewer, and the agent's own tabs close at once | Read: `manager.go::ReapIdleSessions`, `turn_end.go::EndTurn` | For the second step the call itself waits, as a question for approval does (FR-052) |
| The question card needs at least two answers, always starts a new turn and is refused for helpers | Read: `pkg/askuser/registry.go::CreatePending`, `::dispatchResume` | The approval on the phone uses the secure card without a field, not the question card |
| Every stored version of a card secret has its own reference name | Read: `SecretNameEntry.yaml` | An approval bound to that name ends by itself when the login is replaced or deleted (FR-051) |
| The browser tests with real Chrome are skipped in the normal test job | Read | Acceptance tests run in the job where a missing Chrome is a failure |

---

## Contract Changes

Three things cross the boundary to the screen: the secure card (for the login and for the second step), the list of saved secrets, and the approved logins of a task. The browser tools' parameters do not: they are an interface between model and program. The contract is changed first, code is generated from it, and nothing is written by hand.

| File | Change |
|---|---|
| `contracts/components/schemas/SecretRecipientDisplay.yaml` | `kind` gets `website_login` and `website_step`. `lines`, in this order: site, agent and workspace, label; for `website_step` only the first two |
| `contracts/asyncapi.yaml`, inline copies of `SecretRecipientDisplay` and `SecretRequestField` | The same changes, kept in step by hand as the files say |
| `contracts/components/schemas/SecretNameEntry.yaml` | `kind` gets `website_login`; `owner` also applies to it; new optional `site`, `label` (as in `TaskApprovedLogin`) and `username` (1 to 200 characters), only for this kind |
| `contracts/components/schemas/SecretRequestField.yaml` | New optional boolean `plain`: the field shows what is typed (user name, code) and accepts 1 to 200 characters instead of at least 4 bytes; for `website_step` 4 to 200 characters |
| `contracts/components/schemas/SecretRequestFrame.yaml`; `SessionStateSecretRequest` in `contracts/asyncapi.yaml` | `fields`: `minItems` 0 instead of 1. Empty only for `website_step`; the server refuses it for every other kind |
| `contracts/components/schemas/SecretRequestResolvedFrame.yaml`, `SecretRequestState.yaml`; the inline copies and `SessionStateSecretRequest` | `state` gets `expired`. `reference_names` stays away for `website_step`, also when it is `submitted` |
| `contracts/components/schemas/SecretSubmitRequest.yaml` | `values`: `minProperties` 0 instead of 1; its keys must still equal the card's fields, so an empty one fits only a card without fields |
| New `contracts/components/schemas/TaskApprovedLogin.yaml` | `reference`, `site`, `label`, `approved_at`, `valid` (false when that login was replaced or deleted, or the encrypted store can't be read) |
| `contracts/components/schemas/Task.yaml` | New optional `approved_logins`: list of `TaskApprovedLogin`, at most 20 |
| `contracts/components/schemas/TaskCreateRequest.yaml`, `TaskUpdateRequest.yaml` | New optional `approved_login_references`: list of names. Missing: nothing changes. A list replaces the whole list; an empty one removes all. Only a signed-in person may send it: otherwise 403 `person_session_required` (FR-051) |
| `contracts/openapi.yaml` | Descriptions only; no new address. A submit for `website_step` stores nothing, starts no turn, and is answered after the attempt to type: 200 `submitted` or 409 `refused` |

No frame is new. No live-view message and no notification kind changes.

---

## API and Data

### Stored objects

| Object | Fields | Limits | Where |
|---|---|---|---|
| **Website login** (user name and password) | site (scheme, host, port), label, agent, workspace, user name, password, date | label 1 to 40; user name 1 to 200; password 4 to 16,384 bytes; one per site, label, agent and workspace; a new one replaces the old | The existing encrypted store, next to the other card secrets, so the existing masking covers the password. The user name is stored as plain text beside it and is not masked |
| **Saved login** (cookies and local storage) | name, agent, workspace, sites, date, contents | name 1 to 40 characters; 5 MB | Own encrypted files in the program's protected data folder |
| **Approved login** (part of a task) | reference of the login, site, label, date | at most 20 per task | In the task's own record; the person is in the audit entry |

Deleting the agent or the workspace deletes both logins for good. That also holds when undoing an import removes them: if the import is applied again, the agent starts without logins and asks for them again. An export contains neither. Neither can be read back by any address of the program: only names, sites, user name and dates. What a person enters for a second step (FR-052) is no stored object.

### Agent tool field table

| Field | Create | Update | Delete | See | Agent tool |
|---|---|---|---|---|---|
| Saved login: name | `save` | save again replaces | `delete` | `list` | `browser_login` |
| Saved login: sites, date, contents | set by the program | same | with the entry | `list` shows sites and date, never contents | none |
| Website login: site, label | `request_secret` (`website`, `login_label`) | same, replaces | the person asks Omnipus (`remove_secret`), as for the other card secrets | `list_secrets`; agent's settings page | `request_secret`, `list_secrets`, `remove_secret` |
| Website login: user name, password | the person, on the card | the person, on the card | as above | user name `list_secrets`; password never | none |
| Task: approved logins | a person, in the Calendar entry | same | same | the task's screen; `get_task` shows site and label | **none, on purpose**: an agent can neither give nor widen an approval |

### Settings

No new setting.

---
## Functional Requirements

"MUST" is tested. Texts named M-xx are in the message list below. Numbers chosen here carry their reason in brackets.

### Build step 3 — everyday work (rows 1 to 9)

**FR-001 (row 1, table A) Upload.** `browser_upload_file` MUST be offered to agents and MUST attach files in three ways:

| The locator names | What happens |
|---|---|
| A file field, visible or hidden | The files are put into the field |
| A button, link or label that opens a file picker | The tool clicks it, catches the picker and answers it with the files. No picker opens on the server's screen. If none appears within 5 seconds: M-06 |
| Any area, with `drop: true` | The files are dropped on it, as if dragged from a folder |

- **Which files**: every file this agent may read, decided by the same check as `read_file`. There is no second list of folders. Not allowed: M-01.
- **Whether a person is asked** is decided by the normal tool permission, "ask" by default, with the usual approval card. The upload has no question and no card text of its own.
- Up to 20 files per call, each up to 500 MB [same limit as downloads, one number to remember]. More or larger: M-02, M-03.
- All paths are checked first. If one is refused, **none** is attached (M-01).
- Several files into a field that takes one: M-04, nothing attached.
- The result names each file with its size and the field, and says: "Handed to the page; the site may already have received it." [some sites send at once, and the tool can't know]
- Afterwards the tool asks the field which files it holds. If one is missing, that is an error: M-146 names it. If this can't be known, because the page has already emptied the field, the field doesn't answer or the files were dropped, it is no error, and the result says so: M-147.
- **Repeat uploads (M-150):** In one chat, while Chrome is open, a second hand-over of the same file (path, size and modification time) to the same named field or drop place at the same site (scheme, host and port) attaches nothing, across turns and tabs. It names every repeated file, and only those, in the order of the agent’s list; the next equal call goes through and starts the rule again. Remember a hand-over even if the field check fails, not a click that opens no picker. Chrome closing or crashing forgets the in-memory record; closing the chat’s tabs does not. Calls without a chat are not checked. No new setting, argument or description text.
- `browser_click` on a button that opens a file picker MUST report M-05 instead of plain success, and MUST NOT leave a picker open.

**FR-002 (row 2) Download.** Every file a page hands out in the agent's tabs MUST land in `downloads/` inside the working folder, and the agent MUST be told.

| Point | Rule |
|---|---|
| How it starts | Any action: a click, Enter, sending a form, opening the file's address. No separate download tool |
| Telling the agent | The action returns at once and names a download that has already begun. Every later browser result names downloads that ended since the last one. `browser_wait` with `state: "download"` waits until none is running |
| Name | Last part of the suggested name only; `/ \ : * ? " < >`, the vertical bar and control characters become `_`; leading dots are removed; at most 120 characters, the ending is kept; empty becomes `download` |
| Same name exists | Never overwritten: `report (1).csv`, `report (2).csv` |
| Size | At most 500 MB per file, and at least 1 GB must stay free on the disk [protects the machine]. Beyond that the download is cancelled: M-08, M-09 |
| Several at once | At most 5 running per workspace; a further one is cancelled with M-69. The announced sizes of all running ones count together against the 1 GB that must stay free; a file without an announced size counts with what has arrived. A result names at most 20 finished downloads, then the number of the rest |
| After a crash | At program start, what is left in the program's own staging folder is removed. Nothing outside that folder is touched |
| The browser is restarted or switched off while a turn runs | Running downloads are cancelled, nothing is saved, and the agent hears it: M-130 |
| Downloads can't be set up in this browser, for example because a folder can't be made | Every browser result says so, until a new tab has set them up: M-122. Everything else in the browser goes on. `browser_wait` with `state: "download"` then answers with M-122 as an error |
| Unfinished or broken | Never visible in the working folder. It is kept aside until complete and then moved in one step. Cut connection: M-07. Still running when the turn ends: cancelled and removed |
| `downloads` is a link that leads out of the folder | Refused, nothing written: M-10 |
| Address opened with `browser_navigate` is a file | M-11, not an error |
| The file's address is one that `browser_navigate` refuses, also after a click or a redirect | The download is cancelled, no file stays, and the agent is told: M-83. Files that a page creates itself aren't checked, and a name lookup without an answer isn't a refusal for a download |

**FR-003 (row 3) Back and forward.** `browser_navigate` MUST accept `action: "back" | "forward"` instead of `url`, and return address, title and status like opening a page. To load a page again, the agent opens the same address again; that MUST ask the website again. At the end of the history: M-12. `url` and `action` together: M-13.

**FR-004 (row 4) Click options.** `browser_click` MUST accept `button: "right"`, `count: 2` for a double click, `modifiers` (a list of held keys: `Shift`, `Ctrl`, `Alt`, `Cmd`) and a point `x`, `y`.
- Without a locator the point counts from the top left of the visible part, with a locator from the top left of that element, in page pixels. Outside the visible part: M-14.
- A click at a point MUST return which element was there (tag, role, name), so the agent can see a miss.
- A held key MUST be released afterwards, also when the click fails.
- `Ctrl` and `Cmd` follow the rule of FR-006.
- **Success only if the page itself saw it.** This holds for clicks, dragging (FR-005) and keys (FR-006). Otherwise M-72. Omnipus never repeats such an input by itself. If the page goes away because of the input, that is a success. So is an input that the page got and hides from its own scripts.
- If something else covers the element, or gets the click between the check and the press: M-88, with the visible name and the id of what is in the way. In the second case it says that this other element got the click.
- An element that is there, visible and at rest, but switched off (disabled), gets 5 seconds, or less when the time of the call is shorter: M-151. If it is switched on in time, the action goes ahead. Everything else, for example an element that is covered or moves, gets the whole time of the call. This holds for all tools that act.
- An element's own label, its icon or text, a link around it and open web components count as the element itself, before and after the press.
- After a right click the page's own menu can be read; the browser's own menu is not shown, and the result says so.
- If the look for a new tab fails after the click, the click is still a success; its note is M-123.

**FR-005 (row 5) Drag and drop.** `browser_click` MUST accept `drag_to` (a locator or a point): press on the first element, move, release over the second. It MUST work for pages that use the browser's drag events (boards) and for pages that follow the mouse (sliders). Both ends are found **before** the button is pressed; a missing end leaves the page untouched. If the action ends in between, the button is let go (FR-049). Both do not fit into the visible part: M-15. Start and end in different embedded pages: M-16.

**FR-006 (row 6) Keys.** `browser_press_key` MUST send every key: letters, digits, signs, `Space`, `Insert`, `F1` to `F12`, arrows and the 13 keys known today, alone or with held keys, written `Ctrl+Shift+K`.
- `Ctrl` and `Cmd` both mean the main shortcut key of the computer the browser runs on: Ctrl on Linux and Windows, Cmd on macOS. So `Ctrl+A` selects all everywhere [the agent does not know the computer]. `Control` and `Meta` send exactly that key.
- Select all, copy, cut, paste, undo and redo MUST do their work in a text field on all three systems.
- Copy, cut and paste use the browser's clipboard. In visible window mode that is the computer's clipboard, as for a person.
- A shortcut of the browser itself (`Ctrl+T`, `Ctrl+W`, `Ctrl+L`, `F12`) reaches only the page. The result says which tool does that job.
- Unknown key: M-17, listing close matches.
- `frame` or `index` without a way to name an element: M-86. The key is not pressed.

**FR-007 (row 7) Scroll.** `browser_hover` MUST accept `scroll: "up" | "down" | "left" | "right" | "top" | "bottom" | "into_view"` and `amount` in page pixels (default: one visible height). With a locator it scrolls that box, or brings that element into view. Without one the page scrolls, if it can scroll at all. If it can't, the innermost box in the middle of the visible part that can scroll in that direction moves, and the result names it (`box`; in an embedded page also `in`). The result says how far it moved, the position, the full height and whether the end is reached. No movement because the end is reached is a success with `moved: 0`. A box that cannot scroll: M-19.

**FR-008 (row 8) Wait until something is gone.** `browser_wait` MUST accept `state: "visible"` (default), `"gone"` or `"download"`. "Gone" means not on the page or not visible, and it is said only after a complete search: while a part of the page can't be looked into, the wait goes on. If that stays so until the time is over, the wait is an error: M-129. If the element was never there: success with `was_there: false`. Time over: M-20. With `download`, time over while one still runs is a normal result with `finished: false`, what was saved so far, and the running ones in `downloads_running`; they go on.

**FR-009 (row 9) Screenshot of a part.** `browser_screenshot` MUST accept `area: "page"` (default, as today), `"view"` (visible part) or `"element"` with a locator, also inside embedded pages. The picture of an element shows that element's whole box.

### Build step 4 — testing websites (rows 10 to 13)

**FR-010 (row 10) Messages of the page.** `browser_get_text` MUST accept `source: "messages"` and return the page's error messages, warnings and uncaught script errors since the page was opened, **also those written before the agent asked**, with time, kind, text, file and line. `level: "all"` adds ordinary messages. Embedded pages are included. The newest 200 are kept per tab, 1,000 characters each [bounded memory]; dropped ones are counted. None: M-21. What the page wrote while a person was driving is not listed, and the list says so: M-117. The note stays until another page is opened after the hand-back. `source: "messages"` and `"network"` can't be combined with a way to name an element or with `frame`: M-13.

**FR-011 (row 11) Network list.** `browser_get_text` MUST accept `source: "network"` and list the newest 200 requests of the page: number, method, address, answer code or reason of failure (`name not found`, `no connection`, `cancelled`), kind, size, duration, and `imitated` where FR-025 answered. By default pictures, fonts and styles are left out unless they failed; `level: "all"` shows them.
- `request: <number>` returns the text of that answer, at most 4,000 characters. No longer held by the browser: M-22. Pictures and other files have no text: the result says so.
- What the page loaded while a person was driving is not listed: M-117, as in FR-010. Asked for one of those requests: M-118. A number that this tab doesn't have: M-114.

**FR-012 (row 12) Screen of the page.** `browser_navigate` MUST accept `view`, with or without `url`: `preset` (`phone` 390 x 844 with touch, `tablet` 820 x 1180 with touch, `desktop` 1280 x 720), or `width` (200 to 3840) and `height` (200 to 2160), `touch`, `scheme: "light" | "dark"`, and `off: true`.
- With `touch`, every left click is a tap: on an element, at a point and in an embedded page. A double click is two taps, a click with held keys is a tap with those keys. Right click, hover and dragging stay mouse actions. The rules of FR-004 on honest results hold for taps too.
- Each `view` replaces the whole view before it.
- The view holds for the agent's current tab, also on the next pages and in the live picture, until `off`, the tab closes or the turn ends. When a person takes the wheel it is lifted from the shared tab and comes back afterwards.
- A person watching sees the page in that view; the live picture MUST NOT go blank and clicks MUST land where they point. If the live picture is reconnecting while the view or the page changes, the change holds all the same and the picture follows; no error is reported. The person gets the message only if the picture is still missing when the time for the page change is over.
- Unknown preset: M-65. Size outside the limits: M-24.

**FR-013 (row 13) Save as PDF.** `browser_screenshot` MUST accept `format: "pdf"` with `paper: "A4"` (default) or `"Letter"` and `landscape: true`. The file is saved in the working folder; the result gives path, size and number of pages. The PDF itself is not put into the conversation. Over 100 MB: M-25.

### Build step 2 — finding things (rows 14 to 16)

**FR-014 (row 14, table B) Embedded pages.** Every tool that takes a locator, and `browser_snapshot`, `browser_get_text` and `browser_evaluate`, MUST work inside embedded pages, from the same site and from other sites, nested up to five deep, at most 50 per page [an advertising page can hold hundreds; more: named in the result].
- **Nothing extra is needed**: a locator is looked up in the main page and all visible embedded pages together. One match: the tool acts and says where (`in: "embedded page Payment (pay.example)"`). Several: FR-015.
- `frame` narrows the search: part of the title, name or address of an embedded page, or `"top"` for the main page only. No such page: M-26 with the list. Several: M-27 with the list.
- `browser_snapshot` shows the contents of embedded pages in place, each under a line with its title and site.
- `browser_evaluate` without `frame` runs in the main page, as today.
- **An embedded page of another site is attached as a target of its own**, found through its element in the page, never by its address. Exactly one function attaches, and it always lets go without closing (`WithDetachOnCancel`); otherwise Chrome closes the person's whole tab.
- Mouse input for an element there goes through the embedded page, in its own coordinates, once the point rests: four equal readings 40 ms apart, no fixed wait. Only a click at a point without a locator goes through the tab.
- Before a search by `role` or an outline, an embedded page out of view is scrolled into view. It gets at most 2 seconds; without an answer it is named as not looked into (in the result or M-53).
- When it moves to the main page's own site, its target ends. The tool notices this and looks it up again, without waiting for a time limit.
- From the start option `--disable-features` only `site-per-process` goes [it does nothing, and "corrected" it would end this way of working]. Every other value stays.

**Which tool takes which way to name an element.** The same word never means two things in one tool. `text` finds a thing by its own words; a field, dropdown or file field by its label:

| Tool | Takes |
|---|---|
| Click (also `drag_to`), hover and scroll, wait, read, screenshot of an element, upload, press key, choose in a dropdown | `selector`, `text`, or `role` with `name` |
| **Typing**, single and in `fields` | `selector`, or `role` with `name`. Here `text` is only what is typed: M-73 if it is the only way given |
| Page outline, script | `frame` only |
| All of them | `frame`; where an element is named also `index` |

Every one of these tools MUST work the same in the main page, in an embedded page of the same site, in one of another site, and in an open web component. The fixed list of cases is under S-014.6.

**FR-015 (row 15) Several matches.** One rule for `selector`, `text` and `role` with `name`: a tool that **acts** on one element MUST refuse when more than one visible element matches, do nothing, and list the matches (M-29): number, role, name, nearby text, embedded page; at most 10, then the count. `index` MUST then pick one, for every kind of locator.
- `browser_get_text` returns the text of all matches, numbered, up to the 64,000 limit. `browser_wait` succeeds when any match is visible and says how many there are.
- **A field and its own label.** For the tools that fill in (`browser_type`, `browser_select_option`): if a search by `name` matches exactly two places, and one is a label and the other exactly the field that belongs to it, the field MUST count, without asking back. Two real fields still lead to M-29. With `index`, every place counts as before.
- **Spaces in a name.** For `name`, spaces at the ends don't count, and several spaces, a line break or a space that doesn't break count as one, on the page and in the call. Letters, capitals too, stay exact. Known limit: without `role` the browser compares. It misses a name with a space at its end in the page's code, so of two fields with the same name the agent can get the other one.
- A success MUST NOT be reported for an element the tool did not act on.

**FR-016 (row 16) Web components.** Locators MUST find elements inside open web components, also nested, by selector, text and role with name, and all tools MUST act on them. The inside of a **closed** component cannot be searched by selector or text: M-30 points to a screenshot and a click at a point.

### Build step 2 — own tabs (row 17)

**FR-017 (row 17) Own tabs while a person drives.** [Removed on 2026-12-29, see the note at the top.] While a person holds the wheel, `browser_open_tab` MUST open a tab in a second set that belongs to this agent and this turn, and the agent MUST be able to read, type, click and navigate there.

| Point | Rule (final; rulings of 25 December 2026, 14:41 UTC) |
|---|---|
| The person's view, tabs, typing and clicks | Untouched. The person sees no new tab |
| Logins | Shared with the normal tabs, same browser |
| Without a new tab | Browser calls are refused as today; the refusal says that the person hasn't given the browser back, and names `browser_open_tab` (M-67). The result of a successful `browser_handover` is M-112: it tells the agent to end its turn, and what does not give the browser back. [In a trial an agent took a note from Omnipus for a message of the person and went on] |
| Other agents and helpers | Stay locked out of the person's tabs |
| The person's tab stays in front | After an extra tab comes forward, the person's tab is put back in front, without moving their cursor or losing a typed character; the picture rate stays within 10 % of before |
| Refusal counter | After three refusals the counter is reset only when the new tab **really opened** |
| **A person's message** | Gives the wheel back, **also during a running turn**. Results of helpers, timers and other agents never do. Answering a question card does not either, as today |
| After hand-back | The next call acts in the normal tabs. Extra tabs stay listed as a third group until the turn ends |
| Whose tabs | The set belongs to one agent and one turn. Another agent, a later turn of the same agent, and a helper each have their own or none. A window that an extra tab opens belongs to the same set |
| `browser_handover` from an extra tab | Says that the person cannot see this tab, puts its address into the answer (M-31, not an error), and hands nothing over. Once the wheel is back, the agent opens the address in the normal tabs and can hand over there |
| Turn ends (also by Stop, an error, or while the person still drives) | Extra tabs close, also one that is still opening; the person's tabs stay |
| Chrome crashes or restarts, the agent is deleted, the program ends | No extra tab is left, none comes back |
| A setting is saved, or an agent is deleted | The workspace's browser keeps running, with its tabs and the person's wheel, as long as nothing has changed that it was started with: browser settings, the server's port, address rules, folder. If one of these has changed, exactly one new browser takes its place and the old one is shut down. The browser of a deleted workspace goes |

### Before this landing (rows 18 and 19), kept true by it

**FR-018 (row 18) Right reason for a missing element; clearing a field.** An element that is not there MUST be reported as not found, never as a tab that stopped answering. `clear: true` MUST leave the field empty before typing. #1995 lands this; the acceptance tests of this row run again on this branch.

**FR-019 (row 19) Off means off.** With the browser switched off in the settings, no browser tool is offered (including the two new ones and upload), there is no live view, and nothing starts Chrome for browsing. Switching it off closes a browser that is running. While it is off, each native agent MUST get M-144 at the start of each turn; a worker that runs in an external command-line program doesn't. The setting is read anew each time, and M-144 also holds over instructions that name browser tools. #1302 lands this; its tests run again here.

### Build step 3 — everyday work (rows 20, 21, 27)

**FR-020 (row 20) A whole form in one step.** `browser_type` MUST accept `fields`, a list of up to 40, each with `selector` or `role` with `name`, and one of `text`, `option` (label or value, or a list), `checked` (true or false) or `saved_login` (FR-024).
- First every locator is checked: if one is ambiguous (FR-015) or unreadable, nothing is filled (M-32).
- Then the fields are filled in order. The first that fails stops the rest. The result lists every field as filled, failed with the reason, or not tried. Filled fields stay filled.
- A field that shows something else than was typed (for example `+48 500 100 200`) is reported with what it shows now, in `shows`. This holds for a single field too, also when it shows nothing. Never for a password field or a saved login.
- Without `clear`, text is added to what a field holds, as with a single field. With `clear: true`, every text field named in `fields` is emptied just before it is typed; fields that are not named stay as they are. The result says which of the two applied (M-96).
- Text for a check box or a radio button is refused, with or without `clear`: M-82.
- The time limit of a call with `fields` grows by one second for each field after the first.
- The last field can send the form. If every field was filled and the next page comes too late, or the page gives no answer, the call is done and not an error: the fields are listed as filled, with M-89 or M-87. The same holds for a single field. A text that was typed but can't be read back is listed as filled too, with M-153, however the call ends: also when the browser is handed over or a later field fails. If a dialog ended a form, M-93 says for which fields nobody looked.
- A dropdown in `fields` follows the permission of `browser_select_option`. If that tool is denied for this agent, or needs a question that neither Auto-approve nor a permission already given settles, the whole call is refused before the first field with that reason (M-32).

**FR-021 (row 21) Long pages.** `browser_get_text` and `browser_snapshot` MUST accept `find` and `from`.
- `find`: every place that contains the words, ignoring case: position, 100 characters before and after (or the outline line with its parents), at most 20, and the total. None: M-33.
- `from`: reading goes on at that position; positions count characters as defined under "Words", in both tools, and a cut never splits one. Every cut answer says which part it is and the position to go on from. Reading all parts in a row MUST give the whole text of an unchanged page, with no gap and no character twice. A position the text doesn't have: M-59.

**FR-027 (row 27) Captcha.** When a known captcha blocks the agent, the browser tool that meets it MUST stop at once, do no further action in that tab, and hand the browser over by itself with a fixed reason (M-34).

| Case | What happens |
|---|---|
| The whole page is a check ("verify you are human") | Handed over right after the page opened |
| A visible check box or picture puzzle inside a form | The first result names it. The agent may fill the other fields. Any try to click or type inside it, or a puzzle opening after a click, hands over |
| An invisible check (a badge without a task) | Nothing happens; the result does not mention it |
| Nobody is there (scheduled run), the live view is off, people can only watch, or this agent may not hand over | No handover; M-35. The live view and using the browser are two settings, and M-35 names the one that is off; when both are off, the live view. If it isn't known whether the agent may hand over, it may not |
| The agent drives an extra tab (FR-017) | Like `browser_handover` there: M-31 with the address; nothing is handed over, and the person's tab doesn't change |
| The page gives no answer to the look for a check within 2 seconds after an input that arrived | The call stays a success; its field `person_check` says that it isn't known: M-87 |

Known kinds: reCAPTCHA, hCaptcha, Cloudflare, Arkose, GeeTest, DataDome. An unknown kind is treated as a normal page [no guessing]. M-31 and M-34 are normal results, not errors, like M-67.

### Build step 4 — testing and logins (rows 22 to 24)

**FR-022 (row 22) Several steps in one call.** `browser_steps` MUST run a list of up to 25 steps, each the name of a browser tool with its arguments, in order, and stop at the first failure.
- **Every step takes the ordinary way of a single call**, the same code: the operator's hooks, permission, Auto-approve, the wheel, one writer, address check, audit entry. No second way is written. A permission a person already gave this agent for a tool settles the question here as in a single call. Permissions are looked at twice:

| When | What is checked | If it fails |
|---|---|---|
| Before the first step, for all steps | Tool names, options, permissions. A step that is denied, or needs a person's "yes" that neither Auto-approve nor a permission already given settles | The whole call is refused (M-36), naming the step. Nothing was done |
| Right before each step | The operator's hooks and the permission again, for the call as the hooks left it: if a hook changed tool or arguments, the changed call counts | The run stops there without a question. The steps before it are done and listed |

- A step that meets a captcha (M-31, M-34) also stops the run, although it isn't an error.
- A step that a dialog ended before everything was filled in also stops the run, although it isn't an error. It is listed as `not finished` and doesn't count as done. [The later steps would send a half-filled form] The same holds for a double click of which only the first click went out (M-94) and for a drag that didn't reach its target (M-95).
- Not allowed as a step: `browser_steps`, `browser_login`, `browser_handover`.
- The result lists each step as done, failed, not finished or not run; middle results are cut to 2,000 characters, the last one is complete.
- At most 3 minutes in all [each step keeps its own limit]. After Stop no further step starts; the running one may finish until the turn is cut off (M-148). If a person takes the wheel, the run ends and says which steps were done.
- **A person's message ends the run.** Before each step the run looks whether a person's message waits for this turn. If so, it ends there, not as an error: the steps that are done are listed, the rest as "not run", with M-77. The message comes right after this result. The result of a helper that is waiting doesn't end the run.

**FR-023 (row 23) Keep and load a login.** `browser_login` MUST offer `save`, `load`, `list`, `clear` and `delete`.

| Action | Rule |
|---|---|
| `save` with `name` | Stores the current page's site login: its cookies and its local storage. Encrypted, bound to this agent in this workspace. Same name, same website (scheme, host and port): replaced, and the result says so. Same name, another website: nothing is saved, and the message names the name and that website (M-142) |
| `load` with `name` | Puts it into this workspace's browser for exactly the stored sites, replacing what is there for them, then the agent opens the page. The result says how many entries were loaded or had expired, **not** that the login works. If it fails halfway, those sites are signed out and the result says so (M-70): never a mix of two logins |
| `list` | Names, sites, date saved, and always M-136 [an agent took an empty list for "no login is stored" and gave up, although one was stored]. Nothing else |
| `clear` | Signs this workspace's browser out of the current page's site |
| `delete` with `name` | Removes the stored copy, nothing else. If this browser is still signed in there, the result says so and names `clear` (M-71) |

- A cookie that a site shares with its sub-sites works there too, as in any browser; the result of `load` names this.
- **One at a time per workspace browser**: `save`, `load` and `clear` wait for each other, also across agents, at most 30 seconds (M-74). Other work in the browser goes on.
- At most 5 MB each: M-38. Name: 1 to 40 letters, digits, space, `-`, `_`; otherwise M-78.
- **A saved website state belongs to one page.** If the open page changes while `save` reads its state, nothing is saved, and a copy that is there already stays as it is: M-125.
- `save` and `clear` on a page that belongs to no website (for example an empty tab): M-79. The store can't be read: M-57.
- `load` fails halfway and signing out fails too: M-80. After `delete`, the browser doesn't say whether it is still signed in: M-81. Neither claims more than is known.
- Refused while a person drives, like every other action.
- The normal tool permission decides, "ask" by default. This holds in an unattended run too: "ask" without Auto-approve is refused like any call nobody can answer; "allow" or Auto-approve runs.
- A login kept in the browser's built-in database (IndexedDB) or bound to a device is not covered. The result of `save` says so when the site uses that database.

**FR-024 (row 24) A website login: the card asks, Omnipus types.** This is the way for passwords. It uses the secure card that exists for other secrets.

| Step | What happens |
|---|---|
| 1. The agent meets a login page | It calls `browser_type` with `saved_login`. No login for this website: M-40 names the exact site and tells the agent to ask with the card, by itself. If the agent may not use `request_secret` (neither allow nor ask), or is a helper in a chat with an agent other than Omnipus: M-40b |
| 2. The card appears in the chat | `request_secret` with `website` (and `login_label` if there are several; without one the login is called "Main account"). The card shows website and agent; the person enters user name and password. The agent pauses |
| 3. The person saves | The agent goes on by itself, once. It learns only that the login is saved |
| 4. Omnipus types | `browser_type` with `saved_login: "username"` and `"password"`, alone or in `fields`. The result says "filled", not the value |
| The person cancels | The card shows "Cancelled — nothing was stored.", as every secure card. Cancel starts no turn. The next time the signed-in person who owns the card writes to the same agent in the same chat, the model gets a separate note: "Note from Omnipus: the login card for <website> was cancelled by the person. Nothing was stored." The note does not appear in chat or page text (M-143) |
| The page only says "Not signed in", without a form or a link | The agent opens the website's sign-in page and signs in, without asking the person first. The text of `browser_navigate` says so, and M-134 at the page. **The card is the question**, also for an agent whose own instructions say to ask before signing in |
| User name and password stand on two pages | The same login serves both, one call each; no second card |
| The website asks for a second step | FR-052 |
| The website says the password is wrong | The agent reads that on the page and asks with a new card at once, not in the chat; M-132 says so there. The new login replaces the old one |
| Next time | Steps 1 to 3 are gone; the stored login is used |

- The card has only the states it has today; it does not run out. While it is open, the page stays in the normal tabs. An extra tab (FR-017) closes with the pause; afterwards the agent opens the address again in a new tab of its own. Saving the card does not give the wheel back. The agent goes on at the end of the same conversation; nothing before it changes (FR-049). The message that sets it going again is not a message of the person: the chat doesn't show it, neither live nor after loading. This holds for every secure card. The agent still gets it.
- **One fill, one version.** A fill is one `browser_type` call. It reads the login once, at its start, for all its fields.
- **Belongs to** one agent, one workspace and one website, and is typed only there. The agent is the one that asked for it, so a main agent can't collect a login for a helper. "Website" means the page that contains the field has exactly the stored scheme, host and port: `https://shop.example` does not match `https://www.shop.example`, `http://shop.example` or `https://shop.example:8443`. Otherwise nothing is typed, and M-41 names the open page and the login's website. If the open website has no login, M-41 names those for other websites that the agent may use in this run; if the call names a login, only those with that name. There may be one or several, and M-41 has a form for each; without any it is left out. If the field's website has no saved login, the same message ends with M-40, M-40b, or M-75 in an unattended run, whether or not it names other websites. If the website changes after the login was chosen, M-41 stands alone.
- The page that is open **now** counts, not the one the agent asked for. Check and filling are one step in the page itself, so a page change in between fills nothing.
- **The promise.** Omnipus types no saved login into an invented page, or into a page an invented one can already reach. [decided on 27 December]
  - A page is invented when it, or a part of it (a script, an embedded page, the answer to a data call), was made up by a network rule of the agent (FR-025): M-97. A rule that only blocks a request (`fail: true`) doesn't count.
  - The same goes for tabs that are connected to such a page because one opened the other: M-141.
- If the workspace of the card no longer exists when the values arrive, nothing is saved. The chat and its card go with the workspace, so an answer or a "Cancel" that still arrives gets 404. If the card is still known at that moment, the server answers M-98.
- `list_secrets` shows site, label and user name, so the agent can choose. The screens take them from the fields `site`, `label` and `username`, never from the display lines.
- A saved login may also be typed in a turn started by a message from a chat channel, by the agent and by its helpers, each with its own logins. Asking for a missing login still happens in the web app. In an unattended run it needs the approval of FR-051.

### Build step 5 — imitation and recording (rows 25, 26)

**FR-025 (row 25) Imitated answers.** `browser_navigate` MUST accept `answers`, with or without `url`: up to 20 rules, each with `address` (`*` stands for anything), optional `method`, and either `status` (default 200), `type` and `body` (at most 256 KB), or `fail: true` for "no connection".
- A matching request is not sent; the page gets the given answer. The first matching rule counts. `answers: []` removes them.
- They hold in the agent's current tab until removed, the tab closes or the turn ends. While a person holds the wheel they do not apply in the shared tabs.
- If the tab closes while a call sets rules or a `view` (FR-012), or only removes them, the call is an error with M-101 and nothing stays noted for that tab. One exception: when the call only removes rules (`answers: []`), no rule is left right after the tab closed, but the clean-up step for the imitated answers may stay until the turn ends, and is gone then. Only for the clean-up at the end of the turn does a closed tab count as done.
- **The mark belongs to the loaded page, not to the rules.** A page that was loaded, or got any answer, while rules were active stays marked until it is loaded again without rules: also after `answers: []` and after a handover. When the turn ends, a tab whose page got an imitated answer, or was opened by a page that had made-up contents at that moment, is replaced by a new tab at the same place with the real website, without the mark. A page that was opened by its address is opened at that address again; one that a link, a script or a form led to, or where that isn't known, is replaced by the start page of the website (scheme and host only). A tab that shows a real page by then stays. If no new tab can be opened, the old one shows an empty page. The end of the turn doesn't wait for the page to load. Until then `browser_handover` is refused for a page with made-up contents. Every browser result about such a page carries `imitated_answers: <number>`, the answers imitated for it since it was loaded; 0 is shown too. So an imitated result is never mistaken for a real one. A saved login is not typed into a page if it or a part of it was made up by a rule; a rule that only blocks a request doesn't count (FR-024, M-97). The same holds for the card of FR-052 (M-116).
- `url` is checked first, as always (FR-042). An imitated answer does not make a refused address usable.

**FR-026 (row 26) Record a run.** `browser_screenshot` MUST accept `record: "start"` and `"stop"`, and `video: true` with "start".
- A folder `recordings/<date-time>/` in the working folder gets `steps.md` (time, tool, target, result per action) and one picture of the visible part after every action of this agent.
- With `video: true` it also gets `video.webm`, made from the live-view picture, without anyone having to open the live view, and without a second picture path.
- Only this agent's own tab is recorded.
- **The video belongs to the tabs it was started for.** When the agent goes on in other tabs, the video ends with the reason M-128 in the list and in the result of "stop"; what there is of it is kept; steps and pictures go on. While a person drives the tab that the video shows, it pauses, and it goes on afterwards. Working in a tab of its own meanwhile doesn't end it.
- Limits: 200 pictures, 10 minutes of video, 300 MB. When one is reached the recording stops, keeps what it has, and the next result says so (M-46). If part of it is missing, for example because its last save failed, M-127 follows.
- If `steps.md` can't be saved after an action, the recording ends in the same way: M-139, and M-127 if part of it is missing.
- While a person drives, nothing is recorded; `steps.md` notes the gap.
- Turn ends: the recording is closed properly and kept. If it could not be saved completely, the first browser result afterwards says so, once: M-126.
- The browser is restarted or switched off while a turn runs: the recording is closed in the same way and kept, with the reason `the browser was restarted or switched off` in the list. The first browser result afterwards says so, once: M-137, or M-138 if part of it could not be saved.
- **The agent hears of an end once.** If its next call is `record: "stop"`, the result of that call says it instead: M-46, M-139, M-137 or M-138 stand in the field `note`. Whatever is missing stands in the field `problem`, for M-138 too: `part of the recording is missing: <reason>`.
- Known limit: while the old browser is still closing after a restart, `record: "stop"` can answer M-85. M-137 or M-138 then follows with a later browser result.
- `video: true` without `record: "start"`: M-84. `record: "stop"` while none is running: M-85.
- Where the live view cannot work (Windows, or no full Chrome), `video: true` is refused at once with the reason (M-47); steps and pictures work everywhere.

### Build step 2 — the seven additions from #1033

| No. | #1033 | Requirement |
|---|---|---|
| **FR-028** | Fault 2 | `browser_evaluate` MUST return plain data unchanged, MUST wait for a promise and return its value, and MUST return `result: null` with a `note` naming the kind for an element, a function, an object that refers to itself, and `undefined` (M-48). This is a normal result, not an error. Never `{}` for something else and never the browser's raw error. A script result that Omnipus itself can't read is a failed call: marked as an error, it says so with M-140, and it is never a success with `null` |
| **FR-029** | Fault 4 | A result over 64,000 characters MUST return its first 64,000 with `truncated: true` and `total`. It MUST NOT be mistaken for picture data or dropped. The limit counts the text alone; what the tool puts around it comes on top. The mark and the line with the position don't count towards the limit. (The mark is the `...` in front of a part that starts in the middle of a line.) If the agent's own limit for results is smaller, the part is shorter, and `browser_get_text` and `browser_snapshot` name the `from` that goes with it |
| **FR-030** | Fault 5 | Every tool that writes a file MUST give its path in the result, in the form `read_file` accepts. The description MUST name the same place |
| **FR-031** | Fault 6 | A host name that does not exist MUST be reported as that (M-49), and a refused address as refused (M-50). Neither is ever reported as the other |
| **FR-032** | Fault 7 | `browser_navigate` MUST return the answer code. An error page without contents is reported as such (M-51); no internal browser address appears in a message |
| **FR-033** | Found while checking | A selector the browser cannot read MUST fail within 1 second and name the ways that work (M-52) |
| **FR-034** | Found while checking | `browser_get_text` and `browser_wait` MUST find elements in embedded pages and open web components. When something is really absent, the message says where was looked (M-53) and never claims more than that |

### For everything

**FR-035 Library upgrade (#2341, build step 1).** The browser library is raised from 0.15.1 to 0.25.0. No tool, setting, text or live-view behaviour changes by it. All existing browser tests pass on it before anything else is built on the branch. The own pipe connection stays, unless the library's passes the same tests. No old-interface mode is left.

**FR-036 Tool budget.** After the change there are **20 browser tools**: the 17 offered today, the finished but held-back upload tool, and two new ones. Descriptions plus parameters together are **at most 28,000 characters** (today 28,224 for the 17 offered, 30,129 with upload). No single tool is over 3,500. No existing tool is folded into another [a rule an operator saved for one tool must keep its meaning]. No text may rely on another tool's text having been read first. The tool search reads only names and descriptions, so an ability's words must stand there. If the 12 agent tasks show that agents still miss an ability, it gets a tool of its own.

**FR-037 Screenshot speed.** No fixed pause. On a page that has finished loading, the middle value of 30 screenshots of the full page and of the visible part is at most 100 ms (today 624 ms for the full page). On a page still loading the tool waits for it, at most 3 seconds, and says so if it was not finished.

**FR-038 Very long pages.** The description of a 5,000-row page takes at most twice as long as Playwright's. The same holds for `browser_snapshot` with `find`, measured against Playwright's whole description. [the names in our outline must be Chrome's, because our search uses them, and Chrome's own answer alone takes 987 ms on this page, against 680 ms for Playwright's whole description]
- How it is measured: same page, same machine, same run, taking turns, at least 5 times each, middle value. It is an acceptance measurement, not a time limit in CI.
- One `browser_snapshot` with `find` asks Chrome for the page description exactly once per frame: once for the page and once for each embedded page.

**FR-039 Typing speed (B8).** `browser_type` MUST put text in at once, whatever its length, with the events a page expects (`beforeinput`, `input`, and `change` when the field is left, as today), so 5,000 characters take under 1 second. This holds for a single field and for every entry of `fields`. A saved login goes in at once too, as today.
- **One key at a time:** the new option `slowly: true` types every `text` of the call with real key events, for a field that reacts while typing, such as suggestions, or that ignored the text. It stands once on the call, like `clear`, not in each entry of `fields`. [simpler; a single field that needs it gets a call of its own] The tool's description says in half a sentence when it helps; its size limit stays ("Size of the texts").
- `slowly` together with `saved_login`, single or in `fields`: refused with M-13, nothing is typed. [the site is checked in the same moment in which the whole value goes in]
- A line break is part of the text, not the Enter key; a field with one line shows a space instead, and nothing for one at the end [measured]. The line break counts when typed and shown text are compared, so `shows` makes this visible. In a text editor that is part of the page, empty lines count too: if one is lost or added, `shows` has it. For Enter there is `browser_press_key`; the text of the option `text` says so in a few words. With `slowly`, a line break is the Enter key.
- `slowly` has no limit of its own; the time limit of the call applies. If it runs out: M-102 with the number of characters that arrived. They stay in the field.
- **A whole form:** ten text fields in one call take at most twice as long as Playwright's `browser_fill_form` with the same fields. Measured as in FR-038.

**FR-040 Files.** Every path passes the one existing path check at the moment of use: writing (downloads, pictures, PDF, recordings) with the rule for writing and only into the working folder, uploads with the rule for reading.

**FR-041 Passwords in results.** Omnipus MUST NOT itself put the password of a website login into a tool result, the chat, a log or an audit entry. Copies that a website shows are hidden only as far as the existing masking for card secrets does it (`FilterSensitiveData`); nothing new is built. `browser_get_text` shows a password field as eight dots, whatever its length. `browser_snapshot` returns field values by default, as today. The documentation says in one sentence: Omnipus doesn't pass the password on itself, but an agent working on that page could see it, for example with a script. No text of the product promises more.

**FR-042 Address check.** Every tool that opens an address (`browser_navigate`, `browser_open_tab`, also as a step) MUST use the existing address check before opening and again after a redirect, as today. A download uses the same check (FR-002). This spec does not change that check. Applying it to every connection of the browser is #2349.

**FR-043 Permissions.** Every tool of this work follows the normal tool permission: ask, allow or deny. With Auto-approve on, none of them asks. Therefore `browser_upload_file`, `browser_evaluate`, `browser_login` and `browser_steps` belong to the class `AutoRuns` in `pkg/tools/auto_approve.go` (the first two are `AutoAsks` today). `browser_upload_file` has "ask" in the global list, which exists already; new and existing installations MUST get it. In an unattended run, a call on "ask" that nothing settles ends as today: refused at once with the existing sentence for a run that nobody can answer, the agent reports it, the task ends Failed.

**FR-044 Fail fast.** An attempt that cannot work fails quickly and names the real cause:

| Cause | At most |
|---|---|
| Unreadable selector, unknown key, wrong option, several matches, path refused, permission, not supported here | 1 second |
| Unknown host name, refused address | 6 seconds (one name look-up) |
| Element absent | 8 seconds (time for late content). `browser_wait` with `timeout_ms` (100 to 60,000) waits up to that long, also beyond the page limit (30 seconds by default) |
| Tab does not answer | 30 seconds, and only this case may be called that |

"Wrong option" has two forms. A call that names an option or setting the tool doesn't have MUST be refused by name (M-65). An entry that a dropdown on the page doesn't have: M-68. Options that do not go together are refused, never ignored (M-13). A call that doesn't say what it is about is refused too: `browser_wait` without an element with M-113; `browser_get_text` without an element and without a source with M-115, unless `find`, `from` or `frame` is given, which mean the whole page.

**FR-045 Audit.** Each action writes one entry as today, with host and never contents. New kinds: `browser_download` (file, size, site, allowed or refused), `browser_login_saved`, `browser_login_loaded`, `browser_login_cleared`, `browser_login_deleted`, `browser_password_filled` (site and label), `browser_recording` (host of the page shown at the start and at the stop), `task_login_approved` and `task_login_removed` (person, task, site and label). A failed audit write never exposes a value.

**FR-047 Live view unharmed.** All live-view tests pass unchanged. With all new listeners on, the picture rate is within 5 % of the rate before, and a click in the live view reaches the page within 10 ms of the time before (middle of 30).

**FR-048 Finished.** All three parts under "When is it finished" are green. Part 1 counts on the exact version that lands. For the comparison with Playwright (parts 2 and 3) this holds [decided on 27 December 2026, 18:17 UTC]: it counts from the version of the second push. On the final version only the checks and tasks whose tool files changed run again, a check three times as before. If a shared part changed (finding elements, clicking and typing, starting Chrome), all 67 short checks run once, not three times; the 12 tasks run again only where their own tool files changed. S-038.1 follows the same rule as the comparison.

**FR-049 A person takes the wheel, or presses Stop, while an action runs.** First the wheel [replaced on 2026-12-29, see the note at the top; now an action with several parts stops when the person clicks or types, and pictures are kept]:

| Moment | Rule |
|---|---|
| A new action of the agent | Refused at once |
| One single input that is already on its way to the browser | May still arrive. Nothing after it does |
| Typing, dragging, scrolling, filling a form, `browser_steps` | Look at the wheel between their parts and stop there. The result says what was done |
| A text that is put in at once (FR-039) | Is one part: it arrives whole or not at all |
| A drag that is stopped | Lets go of the mouse button and of held keys, so the person does not start with a stuck button |
| A picture, PDF or page text that is finished only after the change | Thrown away, never handed to the agent |

**Stop.** After a click on the Stop button the agent first gets 3 seconds to end by itself. This holds everywhere in Omnipus, and this spec doesn't change it. Then the turn is cancelled, so a browser call can go on for up to about 4 seconds after the click. In the scenarios, "Stop" means the moment when the turn is cancelled (S-049.8 to .12, S-050.6). An open card for a second step doesn't wait for that: Stop ends it at once, and the call with it (S-052.9).

When the turn is cancelled, no browser call goes on in the background. A wait, a look at the page or a run of several steps ends within 1 second, also in the person's tab, and the browser no longer counts it as a running call. A page that is still loading (opened, back, forward) stops at once and the tab goes blank, as after any failed load. A page that is already there stays. The last part of a click, the look for new tabs, ends within that second too; a tab that the click has opened is still taken into the list of tabs. If the only tab is just being closed, it stays, and no new one appears afterwards.

**Letting go.** Each letting go of a mouse button or a key is sent once and waits for Chrome's answer for as long as the tab lives. Only the call stops waiting, after 2 seconds. [Chrome answers late when a page is busy, and one that is sent a second time could count twice]

**The conversation only grows.** During a turn, and when the agent goes on after a login card (FR-024), new messages MUST be added only at the end of the conversation. Nothing already sent is changed, moved or removed, and nothing is inserted in between. Not meant: the note with clock and scratchpad that every request drops and builds anew (`appendVolatileNote`), and the shortening of a conversation that has become too long, both as today.

**FR-050 Honest results.** A failed call MUST say which of these two happened, and never the wrong one:

| Kind | When | What the result says |
|---|---|---|
| Nothing was done | Only for refusals before the first action on the page | "Nothing was done", or "no file was attached", "nothing was typed" |
| Something was done | Anything after the first action | What was done, or that something else got the click (M-88); or M-72 if it is not known whether it arrived. The agent is told to look before it repeats |

**A page change that has begun is waited for**, as in Playwright [measured: without it the next call read the old page in 5 to 8 of 10 cases].

| Point | Rule |
|---|---|
| Chrome announces a page change of the main page during an action (click, key, typing, dropdown, script, a step of `browser_steps`) | Before the page is read or used again, it is waited for: until the new page is there, or it turns out to be a download, an empty answer or a "leave this page?" dialog, or Stop. At most the call's own limit |
| No announced change | No wait and no extra command |
| The new page isn't there within the limit | The action has happened. The result says so and that the page isn't there yet (M-89); it is never reported as failed, or the agent would send a form twice. If the next call's limit passes too: M-90 |
| `browser_navigate` | Names the address the tab really has when it answers. If another page change came in between, `url`, `title` and `status` are those of the page shown, with `asked_for` and M-91. If the page sends the tab on and the next one isn't there within the limit: M-92. An ordinary redirect of the server keeps `redirected_from` |
| `browser_handle_dialog` accepts a "leave this page?" | It waits for the page that comes. Once the old page has been left, the result says M-100, in every run. If the next page is late: M-89. If the page stays because the answer is a download or empty, M-100 is left out |
| A page that moves on by itself later (a timer) | Can't be foreseen; the same in Playwright |

**A call that led to another page names it.** The result then has `new_page` with `url` and `title` of the page that is open now [an agent sent a form twice: the click only said "success", although the page after it was already there].

| Point | Rule |
|---|---|
| Which calls | Every one that acts on the page: click, key, typing (also a code from a card), dropdown, upload, script, the answer to a dialog. In `browser_steps` the field stands at the step that led to the new page, also when that is not the last one. Calls that only read or wait never have it |
| What counts | Another page took the place of the one before, also at the same address. Or the address changed without loading a page, by script or to a part of the page (`#part`). An entry in the history with the same address doesn't count |
| What doesn't | Changed text on the page; a new tab, which has its own fields; a download or an empty answer, because the page stays; an error page of the browser itself, whose address is never passed on |
| Caused by the call | Only a change that begins after the call's own input. One that the page had begun by itself before that isn't claimed. For an upload the first input is the click on the button that opens the file picker, the drop, or the hand-over of the files, not the wait for the element |
| Known limit: the page sends in the background and moves on later | A page can send by script, stay open, and go to another page only when the answer is there, or after a timer. When the call ends, no change is announced, so there is no `new_page`. T10 is for this case. It is tried once by hand on such a page before the landing |
| When it is read | After the wait for the new page, so a slow page is named too. If the new page isn't there within the limit, there is M-89 and no `new_page`: the result never names the old page |
| Address and title | Read by the same function as in `browser_navigate`. If the page gives no answer within 2 seconds, or a dialog blocks it, both come from the tab's history; a title that isn't known yet is left out. After a password or code was entered in a tab, automatic page addresses in action results omit the query and fragment and end in three dots when either was left out. A tab opened by that page keeps this address format, but does not inherit approval eligibility |
| It can't be read at all | The page led on, but neither the page nor the history gives an address, for example because the tab was closed: no `new_page`, but M-152. The same if another call has acted in the same tabs, or answered a dialog there, after the input of this call and before the page was read, because it may be the page of that call. An answer that the browser refuses because there is no dialog doesn't count |
| A dialog was answered and the page stays busy | The answer went in, but the page doesn't react afterwards and no page change was seen: M-152 |
| In `browser_steps` | The cut of a middle result never splits the field. If the result is too long, a title over 200 characters and an address over 1,000, counted as they are written in the result, are shortened and end in three dots. A field with the same name in the result of the page's own script stays as it is |
| A result that looks like encoded data | Such a result of any tool is left out with a note. The field stays, shortened as in `browser_steps`: a long address with a token doesn't hide which page is open |
| Text from outside | Address and title are both the page's own text. So a result with `new_page` is treated as text from outside, whichever tool it comes from, as with `browser_navigate` |
| A fact, not advice | The field has no instruction. What to do stands in the tool text (T10) |
| What stays | M-89, M-93, the fields for new tabs, and the answer when a person takes the wheel; that one has no `new_page` |

**A dialog that opens because of the call.** Once an input has gone out and the page opens a dialog (alert, confirm, prompt, "leave this page?"), the call ends at once as done, not as an error. If fields or text are still missing, the result says `finished: false` instead of `success: true`; so it does when a double click or a drag was cut short. This holds for click, dragging, keys, typing, forms and dropdowns. If `browser_navigate` (an address, also the same one again, back, forward) raises "leave this page?" itself, it ends at once too, without waiting for the page limit, but as an error with M-99, because the page asked for isn't there. In the chat, a step with `finished: false` reads "Not finished", not "Done" or "Failed"; the reason, that is the dialog and what is missing, shows when the step is opened. If a click went through and only a new tab is unknown, the step reads "Done", and M-123 shows when it is opened.

| Point | Rule |
|---|---|
| Every such result, except M-99 of `browser_navigate` | Names the dialog, kind and text, and says that `browser_handle_dialog` answers it (M-93). It never says "retry" |
| Double click, dialog after the first click | Also M-94, with `finished: false`. A dialog at the second click: the double click is done |
| Dragging | Also M-95, with `finished: false`; the mouse button is let go. A dialog only at the drop: the drag is done |
| `browser_press_key` | Leaves out `focused_element` while the dialog is open |
| `browser_type` | Text put in at once has arrived whole when the page opens a dialog on it. Only with `slowly` can a dialog cut the text short; then the result has `finished: false` instead of a success, and says how many characters arrived |
| A form with several fields | Says which fields were filled before the dialog came and which weren't. If any wasn't, the result has `finished: false` instead of a success |
| `browser_steps` | Stops at a step with `finished: false`, not as an error: that step is listed as "not finished", the later ones as "not run" |
| A click that opens a new tab and a dialog | Names both; `browser_handle_dialog` answers the dialog that was named |
| `browser_navigate`, and `browser_open_tab` with an address: the **new** page opens an alert, confirm or prompt while it loads | The page asked for has been reached, so the call is done and ends at once: M-93 and the address the tab really has. Nothing in the result says that the page has finished loading. Once the dialog is answered, the page goes on loading. A new tab stays open and keeps the page. The address check after a redirect (FR-042) comes first |
| `browser_navigate`: an alert, confirm or prompt of the page **before**, already open or opening during the load | Doesn't end the call and goes with its page. If the new page doesn't load, the result says that, not the dialog |
| The dialog was already open **before** the call | Refused at once, in under 1 second, not after the page limit; same text as today, naming the dialog; for "leave this page?" M-99. What still works stands in the next table. If the person has answered the dialog in between, the call works normally |

**Closing the only tab.** An empty tab takes its place, and that one is opened first. If it can't be opened, the only tab stays and the call is an error (M-131); it is never reported as closed.

While a dialog is open:

| Tool | Works | Refused at once |
|---|---|---|
| `browser_handle_dialog`, `browser_list_tabs`, `browser_switch_tab`, `browser_close_tab`, `browser_handover` | Always | — |
| `browser_navigate` | Behind an alert, confirm or prompt: an address, back, forward. This closes the dialog together with its page, so it is a way out | Behind "leave this page?": every page change. Behind any dialog: a call with `view`, and one that changes only `answers` |
| `browser_get_text` | The lists of messages and requests | Everything else, also the text of one request |
| `browser_login` | `list`, `load`, `delete` | `save`, `clear` |
| Every other tool that needs this page | — | Always |
**Accepting in an unattended run.** `browser_handle_dialog` with `accept: false` always works. `accept: true` stays refused, with today's text, with one exception:

| Point | Rule |
|---|---|
| Exception | A "leave this page?" that the agent's own step raised may be accepted: opening an address, back, forward, loading the page again, a click that leaves the page, closing the tab. The question only answers a step the agent started itself; Playwright does the same when nobody handles the dialog |
| Raised for another reason | For example by the page itself with a timer: `accept: true` stays refused |
| How it is recognized | By the kind of dialog Chrome reports (`beforeunload`), never by its text |

**FR-051 A website login in a scheduled task (B2).** A scheduled task MUST be able to use a website login only if a person approved that login for this task beforehand.

| Point | Rule |
|---|---|
| Where | In the task's own screen: the Calendar entry, field "Website logins". It lists the logins of the chosen agent in this workspace, one tick each, none ticked at first. The task panel shows the same field |
| What is stored | With the task: one entry per approved login, naming exactly that stored version, with its site |
| Who | Only a signed-in person. `create_task` and `update_task` have no such option and refuse it by name. A request to `POST` or `PATCH /tasks` that carries the field `approved_login_references` needs the existing check for a signed-in person (`RequirePersonSession`): with the CLI token or in bypass mode it gets 403 `person_session_required`. Without the field these requests work as today |
| Which logins | Only current ones of the task's agent in the task's workspace. Otherwise 400: `The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.` This also answers a Calendar entry that was opened before the login was replaced |
| How many | At most 20 for one task. The server refuses more before saving, with 400 and M-124, on create and on change |
| A refused request | Changes nothing, not even the other fields in it. A refused `POST` creates no task |
| Without approval | Nothing is typed (M-56, or M-75 if no login is saved). As with every call that nobody can approve, the agent reports itself blocked, and that ends the task Failed. The refusal alone does not: an agent that can finish the work without this login may still end it as Done. Its result names the website and what to do. The existing notification "Scheduled task failed" appears. If the agent itself reported that it failed (its report counts, not its wording), the notification quotes its reason, which says where to approve the login: masked first, then cut to 160 characters, on one line. Otherwise it has the neutral sentence of today. A click opens **the chat of that run**; without a run, or when it is gone, the task |
| The approval can't be read | Nothing is typed, and the result doesn't call the login "not approved": M-119 |
| How a person learns that it is needed | When an agent creates a scheduled task that will sign in somewhere, it says in the chat that the login must be approved in the Calendar entry. The task card already has the link "Open calendar" |
| What it does not do | It does not sign the browser out afterwards. As today, a website stays signed in for the whole workspace |

| What happens to the task or the login | The approval |
|---|---|
| Ordinary edit by a person or an agent; the same agent is chosen again; the next occurrence of the same task | Stays |
| The same ticks are saved again | Stays with its old date; no new audit entry |
| The task really gets another agent, by any way (Calendar, task panel, `PATCH`, `update_task`) | All gone |
| A Calendar entry is saved with a new agent and logins ticked for that agent | The old ones gone, the ticked ones valid |
| A new task (`create_task`, also inside a plan). Tasks can't be copied or imported | Starts without |
| The login is replaced or deleted | Ended; it never passes to the new version. The next fill is refused, also with Auto-approve on: M-56, or M-75 if no login is left |
| The encrypted store can't be read | Kept, but shown with `valid: false`, and the log gets an error. The list of logins fails; the next fill is refused with M-57. When the store can be read again, the approval holds again |
| The person takes the tick away | Gone, also while the task runs: the next fill is refused with M-56 |

- It holds for every unattended run of that task. If a person starts the task and can answer, no approval is needed, as in a chat, and the login stored now is used.
- Only the task's own agent can use an approved login. A helper that the scheduled task starts types no login, even if it is approved for the task (M-76).
- No new notification kind, no new screen, no general permission system.
**FR-052 The second step of a sign-in (B9).** When a website asks for a code or for an approval on another device, a person MUST be able to answer on a card in the chat. **The call that raises the card waits**, for as long as a question for approval does (10 minutes unless the installation says otherwise). The turn doesn't end, so the page, also one in a tab of the agent's own, stays open.

| Step | What happens |
|---|---|
| Code | `browser_type` with `ask_person` instead of `text`: a locator for the field, and in `ask_person` what is needed, in the agent's words (1 to 500 characters). The card has one field, "Code", which shows what is typed. It takes 4 to 200 characters; card and server both check that. After "Continue" Omnipus puts the value into that field and replaces what it held. The result says "filled", not the value |
| Several boxes, one character each | The agent names the first box. If exactly as many text fields as the code has characters follow each other from there, all of one size and with no visible words between them, Omnipus puts one character into each and sets the focus itself. It needs no mark on the page and no option in the call. The address is checked before each box; if the page changes in between: M-135. In all other cases the whole code goes into the named field; one that is shorter than the code gets it one key at a time |
| A code entered in groups, such as "123 456" or "123-456" | If it fits only without its spaces and hyphens, into the boxes or into a field with a length limit, Omnipus leaves them out. A code that fits as entered stays as it is, and so does every code for a field without a limit. Capital letters always stay |
| Approval on a phone or another device | `browser_wait` with `ask_person`, for example "Tap 47 on your phone". The card has no field and the button "I've confirmed it". The call looks at the page about once a second. As soon as the named element is there, or gone with `state: "gone"` (only after a complete search, as in FR-008), the card closes and the agent goes on; nobody has to click. The same when the tab goes to another page, also at another address, as websites often do after an approval. A page also moves on when the approval was denied or ran out. So the result never says "approved", only that the page has moved on, and where to (M-111); the agent reads the page. After a click on the button the call ends too; if the page still looks the same, M-109 says so. If the page can't be read then, the result has only M-145: it doesn't say that nothing has changed |
| "Remember this device" (B10) | Before the code goes in, Omnipus ticks the box of the same form that offers to remember this device or browser, or to stay signed in [a website that goes on after the last character is gone by then, and a reminder to the agent was passed over in 4 of 8 trials]. For an approval it does so on the open page before the card appears; not if what the call waits for is already there, because then there is no card. The rules stand below the table |
| Afterwards | The result of both names the box in `ticked`. It has no note about the next step: the descriptions of the tools say what to do (T1, T2, T8). Before it signs in anywhere, an agent loads a sign-in it has kept for that website |

**Which box Omnipus ticks.** One whose **whole** name is a phrase from a fixed list. It has two kinds: the **device** kind, "remember this device", "trust this browser", "don't ask again on this device"; and the **signed-in** kind, "stay signed in", "keep me signed in". Added are their usual variants and the same in German, French, Spanish, Italian, Portuguese, Dutch and Polish. Capital letters, a full stop and a time such as "for 30 days", wherever it stands in the name, don't count. Only a number with minutes, hours, days, weeks, months or years is a time, so "Stay signed in 5 offers" doesn't fit. A bare "Remember me", "Save password", and boxes for terms, news or a payment card never fit. In another language nothing is ticked, and the agent can still do it (T1).

- **Exactly one, or none.** The device kind goes first: if one box of it fits, that one is ticked, and a box of the signed-in kind stays as it is. Without a box of the device kind, the one of the signed-in kind is ticked. If two of the same kind fit, Omnipus ticks none at all. If a box of the device kind is ticked already, nothing more is ticked. Only boxes count that can be seen, or whose label can be seen; a switch counts as a box. A disabled box counts only if it is ticked. A box that is ticked stays ticked.
- **The same page and form.** For a code the box must be in the same page, or the same embedded page, as the field, and in the same form. If the field is in no form, the boxes of that page that are in no form count. For an approval the boxes of the page itself count, not those of pages embedded in it. The same tab must have a confirmed saved-password or code fill. Links, forms and redirects may lead to another site without ending eligibility. An address the agent opens, a back or forward move, a reload, or any `browser_evaluate` call in that tab ends eligibility. A different tab never inherits it. Without eligibility, there is no tick, no `ticked` field and no audit entry for a tick.
- **Never next to a password.** If the page shows a password field, nothing is ticked. The field or the boxes for the code don't count as one, whatever their type. Fields next to each other are the boxes for the code only if there is one for each character of it.
- **When.** For a code only after the person has entered it: if they close the card, the page stays as it was. For an approval before the card, so the box stays ticked however the card ends.
- **The result** has `ticked` with the name of the box, on one line. If nothing was ticked, the field is missing. Omnipus looks at the same box again 500 ms after its click, and only a box that is ticked then counts, also if the page has disabled it. If the page has built the box anew, the new one counts, but only if it was made after the click and is the only one with that name: in the same form, or, if the page has built the form anew too, on the page and in a new form. If it isn't ticked, or Omnipus can't look for it, `note` says so (M-149), and the code goes in all the same. Both also stand in a result that ends in another way, for example when the person closes the card or the page refuses the code. If the code didn't go in completely, Omnipus looks once more, and `ticked` stands only if the box is ticked at that moment. If the page has removed the box or was left, nothing is named: the next card ticks the new one. If the look itself fails, for example because its time is over, `note` says that Omnipus could not check (M-149).
- **The page can react to the tick.** If the field for the code is gone or the page goes to another one, no character is typed: M-105.

**It is the secure card of FR-024 with the kind "Sign-in step"**: same frames, same place, same rule for who sees it. The approval has no secret in it; it uses the same card because the question card always ends the turn, needs two answers and is refused for helpers.

**Nothing is stored.** The value is only in memory until it is in the page, or the call ends. Omnipus itself MUST NOT put it into the encrypted store, the conversation, the result, a log or an audit entry; the audit log notes only what became of the card. It doesn't go onto the masking list: a short number would hide unrelated text. The promise is about Omnipus, not about the page: while the code stands there, an agent that reads the page can see it, as with FR-041, and page text, a screenshot or a recording made at that moment can contain it. The documentation says exactly this and no more. It has no reason to, because Omnipus fills several boxes itself, and the description of `browser_type` tells it not to repeat the code (T2) [in trials, agents read the code back only where they had to spread it over boxes themselves].

**Only for the page that asked.** The card belongs to the tab, the element and the address (scheme, host, port) at the moment of the call. The element's own page counts, as in FR-024, and check and filling are one step; with single keys the address is checked before the first one. If the address has changed or the element is gone, nothing is typed (M-105). On a page that a network rule of the agent made up, wholly or in part, there is no card; if that shows only after the answer, nothing is typed: M-116 both times.

**The page has to keep the code.** After typing, Omnipus compares what the field holds with the code; spaces, hyphens and capital or small letters don't count. If it holds something else: M-120. If it can't be read: M-121. A page that has gone on because of the code counts as filled.

| How it ends | State | The card | The agent |
|---|---|---|---|
| The code is in the page | `submitted` | "Sent to the page." | Goes on in the same turn |
| "I've confirmed it"; or the page moves on by itself (approval) | `submitted` | "Done." | Goes on in the same turn |
| The person cancels | `cancelled` | "Closed — nothing was entered." | M-103. It says what is missing and ends its turn |
| The person writes a message instead | `cancelled` | The same | M-104. The message comes right after this result, in the same turn |
| A person takes the wheel in this tab | `cancelled` | The same | M-67. A tab of the agent's own isn't touched by this: there the card stays |
| Code only: the page leaves that address or the element is gone, before or after the answer | `refused` | "Closed — the page has changed or did not take the answer. The agent looks at it." | M-105; it looks at the page |
| The tab was closed | `refused` | The same | M-101 |
| The page changes while several boxes are filled | `refused` | The same | M-135 |
| The page changes the code; the field can't be read afterwards; the page doesn't take the code (for example the field is locked) | `refused` | The same | M-120; M-121; the reason, as when typing `text` |
| The page turns out to come from a network rule of the agent | `refused` | The same | M-116 |
| Nobody answers in time | `expired` | "Time is up — nothing was entered. Write to the agent to try again." | M-103, as after cancelling |
| Stop | `stopped` | Card for a code: "Stopped. If you had already sent the code, part of it may be on the page." Card for an approval: "Stopped — nothing was entered." | The turn ends, as after every Stop |
| Omnipus restarts | `interrupted` | "Request unavailable — Omnipus was restarted. The agent can ask again." | The turn was cut off, as today. The old card waits for nothing |

A chat that is loaded again knows only the state. So there is one text for each state; only `submitted` and `stopped` have two, and the card tells them apart by whether it has a field. Stop can come while the code is being typed, and the state does not say so; that is why the text for a code holds in both cases. If the website rejects a code that was typed, the card stays "Sent to the page."; the agent reads the page and asks with a **new** card, which says what the page says.

- **"Submitted" means typed.** The server answers the person only after the attempt: 200 with `submitted` when the value is in the page, otherwise 409 with `refused`. Until then the card shows "Submitting…", and a second answer gets 409. Once an answer is taken, neither the time limit nor a message ends the card; Stop does. An attempt takes at most the page limit. While Omnipus types, other secure cards can be raised, saved and cancelled as usual.
- **After a restart** these cards become `interrupted` without a look into the encrypted store: nothing of them can be there. They name no place for storage, so the check of the saved cards MUST NOT expect one for each field, as it does for the other kinds. An open card of this kind never keeps the other secure cards from working.
- **No loop.** After M-103 every further call with `ask_person` in this chat gets M-103 at once, without a card, until a person has written in the chat where the card stood.
- **An answer after the end** changes nothing: 409, and the card shows how it ended. The same when the chat is open in two tabs: the first answer counts, both show the result.
- **Who may ask**: every agent that may use the tool, also a helper; its card stands in the main chat with the helper's name, like its questions for approval. `request_secret` isn't needed, because nothing is stored. One open secure card per agent and chat: a second call gets M-108. Cards of several helpers stand below each other. A message of the person closes only the card of the agent it goes to, so a helper's card stays open when the person writes to the main agent.
- **Nobody there**: in an unattended run, and in a turn started by a message from a chat channel, there is no card and no waiting: M-106 at once. A scheduled task ends with this reason. Codes that Omnipus makes itself, so that such a task can go on, are epic #2376 (B11).
- **Notice**: while a website card waits (login or second step), the person gets the same notice as for a question of an agent (`question_asked`, opens the chat). It counts as handled when the card closes. The mark in the sidebar stays as today.
- `ask_person` stands alone: with `text`, `saved_login`, `fields` or `state: "download"` it is refused with M-13. `timeout_ms` and `clear` have no effect next to it: the card has its own time, and the code replaces what the field held [agents send them by habit, and some gave up after a refusal]. As a step of `browser_steps` it is refused with M-36: those runs have a time limit of their own. While it waits, it doesn't keep other calls from writing in the browser. A person who holds the wheel at the start: M-67, no card.

**A card before a handover.** The tool's text no longer names a code or a sign-in as a reason to hand over. `browser_handover` MUST refuse with M-107 while the page shows a password field or a field for a one-time code (as in the row of M-133 below), also in an embedded page. It hands over all the same in three cases: `person_asked: true` (the person wants to do it in the browser), a known captcha is on the page (FR-027), or it is a password field and this agent can't ask for the login itself (M-40b).

**The next step stands in the result.** On a page that asks for a sign-in, the result of `browser_snapshot`, `browser_get_text` (text of the page), `browser_evaluate` and `browser_screenshot` MUST end with one line of Omnipus that names the next call. [In trials an agent often said "this is not a sign-in form" and stopped: nothing at the page told it that a card exists]

| The page shows, first match | Line |
|---|---|
| A visible password field, also in an embedded page | M-132 with the site of the page that holds the field. If the agent can't ask for a login, or nobody can be asked: M-132b |
| A visible field with `autocomplete="one-time-code"`, or at least four text fields of one size that follow each other without visible words between them, none of them with a placeholder of two or more characters (spaces at its ends don't count) | M-133 |
| At most one visible text field and at most 1,000 visible characters | M-134. It covers an approval on a phone, a bare "Not signed in" and an unmarked field for a code |

Known limit: four or more text fields of one size still count as boxes for a code when nothing visible names them, also when only screen readers hear a name. For putting the code into the boxes, placeholders don't matter.

- The line stands alone on the last line of the result, **behind** the page's content and outside the part marked as page content, where a result has such marks. [An agent treats what stands inside as the page's words, not as advice]
- It is built from the kind of the fields and the page's address, never from words of the page. The only value in it that comes from the page is `<site>`: scheme, host and port of the address, without path, query or title. The name of a box (`ticked`, M-149) stays inside the part marked as page content. It is always a phrase from the list of Omnipus, at most with a time, so a page can't bring other words into the result with it. So a page can only cause a line about the site that really holds the field, never one about a site it merely names. No permission changes, and no card appears without the agent's call.
- Only Omnipus's own code can add the line. No page, no connected server and no field in a tool's answer can. In these four results text of a page never begins a line: names, values and titles stand on one line inside their element's line or JSON value, also the title of an embedded page, and a part of an outline that begins in the middle of a line starts with `...`.
- In `browser_steps` only the last step that ran can have the line. It is the last line of the whole result.
- The line is saved with the result: when the chat is loaded again, the agent reads it once and in the same place. The chat shows the tool step as it does without the line.
- A tool that the line names may not be loaded yet, so the line also says how to load it. No permission changes. [In the trials the card for the phone was tried in 9 of 12 runs with `browser_wait` loaded, and in none of 8 without]
- **`request_secret` needs no loading** (B13). On a fresh installation it starts at the level Full, as the only tool that changes its level: 37 tools instead of 36. A level that is already saved stays as it is. An agent whose permission for it is Deny doesn't see it. It isn't a browser tool, so it doesn't count in the 28,000 characters of FR-036.
- **Who gets which text.** T9 stands only in the instructions of Mia and Jim. An agent that a person created gets no such sentence: `request_secret` in view, T1 and the line at the page carry it. A helper may not raise the card for a login by default and gets M-132b. Omnipus has no browser tools and needs none of these texts; it has `request_secret` in view too.
- **Second step, only if needed.** If the runs with the real model (see "Levels") show that agents miss the card for a code or for the phone because its tool isn't loaded, ToolSearch also loads `browser_type` and `browser_wait` when an agent loads its first browser tool: one short fixed list, no setting, only tools the agent may use, levels and permissions unchanged.
- If one of the control tasks on short pages (S-052.44) brings a card, M-134 is dropped completely; T1 and T3 then carry this alone.

**Tool texts on signing in.** They count in the budget of FR-036.

| No. | Where | Text |
|---|---|---|
| T1 | Description of `browser_navigate`; no page opens without this tool, so every agent with a browser has it | `A sign-in is a step, not a stop, and the person does their part on cards in the chat. The card is the question: don't ask in words first, and never ask for a password or a code in the chat. "Not signed in": open the sign-in page. Login: load a kept one, else browser_type with saved_login, else request_secret with website. Code: browser_type with ask_person. Approval on a phone: browser_wait with ask_person.` And: `Accept a website's offer to remember this device.` |
| T2 | `browser_type`, after what `ask_person` does | `with several boxes name the first one, the code is spread by itself, so change nothing on the page. Don't repeat the code.` |
| T3 | `browser_wait` | `For an approval on a phone or another device, ask_person asks the person on a card in the chat`; and on `timeout_ms`: `a card has its own time` |
| T4 | `request_secret` | `The card is the question: raise it also if your instructions say to ask before signing in. Not for a one-time code: that is browser_type with ask_person` |
| T5 | What the agent reads after a login was saved on the card | `If the website refuses it, call request_secret again at once and say so in purpose. Don't type the same login twice.` |
| T6 | M-103, after "Not now" or when the time is up | see "Messages" |
| T7 | `browser_login`: in the result of `list` | M-136, see "Messages" |
| T8 | `browser_login`: in its description, at `list` | `"list" shows names, sites and dates of these sign-ins, not the user names and passwords a person stored`. And: `After a sign-in, offer the person to keep it.` |
| T9 | The standing instructions of Mia and Jim, at the end of the sentence on browser controls | `The person does their part of a sign-in on a card in the chat, so raise the card instead of asking in words: tool:request_secret with website for a login, tool:browser_type with ask_person for a code, tool:browser_wait with ask_person for an approval on their phone.` |
| T10 | Description of `browser_navigate`, as T1, so that every agent with a browser has it. It is about sending in general (FR-050) | `If you aren't sure whether something was sent, look at the page or ask the person. Don't send it again to find out.` |
- No line: while a person drives, on a page made up by a network rule, when the result was cut, or when the look at the page fails. M-133 and M-134 also not when nobody can be asked.

| Can't be done on a card | What the agent does |
|---|---|
| Captcha | Hands over (FR-027) |
| Passkey, security key, fingerprint | Doesn't hand over for it: these are bound to the person's own device and fail in Omnipus's own browser. It asks the person to sign in another way, for example with a password or a code |
| QR code | Shows a picture of it in the chat, then waits as for an approval. Many codes run out within a minute |
| A link by e-mail | The person pastes it into the chat, and the agent opens it in the same browser |
| A website that refuses controlled browsers, such as Google | Says what the website says, and hands over. Nothing is done to get around it |

---

## Message list

Fixed parts are exact; `<…>` is filled in. All start with the tool's name and a colon, except those that stand in a field of the result or on the card; that is named behind them.

| No. | Text |
|---|---|
| M-01 | `"<path>" can't be used: <reason the file check gives>. No file was attached.` |
| M-02 | `<n> files were given, at most 20 can be attached at once. No file was attached.` |
| M-03 | `"<file>" is <size> MB, the limit is 500 MB. No file was attached.` |
| M-04 | `this field takes one file, <n> were given. No file was attached.` |
| M-05 | `this button opens a file picker. Use browser_upload_file with the same locator to choose files.` |
| M-06 | `<element> was clicked, but no file picker opened within 5 seconds. No file was attached. Look at what the click did, then name the file field itself, or use drop: true for a drop area.` |
| M-07 | `the download of "<name>" broke off after <n> MB. Nothing was saved.` |
| M-08 | `the download of "<name>" is larger than 500 MB and was cancelled. Nothing was saved.` |
| M-09 | `less than 1 GB is free on the disk. The download of "<name>" was cancelled.` |
| M-10 | `the folder "downloads" leads out of your working folder. Nothing was saved.` |
| M-11 | `the address is a file. Download of "<name>" started; wait for it with browser_wait and state "download".` |
| M-12 | `there is no page to go <back/forward> to in this tab.` |
| M-13 | `<option> and <option> can't be used together. Nothing was done.` An option may stand with its value: `format "pdf" and area "element"` |
| M-14 | `the point (<x>, <y>) is outside the visible part, which is <w> by <h>. Scroll first or name the element.` |
| M-15 | `start and target don't fit on the screen together. Set a larger view with browser_navigate and view, or drag in two steps.` |
| M-16 | `start and target are in different embedded pages; dragging between them doesn't work. Nothing was pressed.` |
| M-17 | `the key "<key>" is unknown. Did you mean <names>?` |
| M-19 | `<element> can't be scrolled.` |
| M-20 | `<element> is still visible after <n> ms.` |
| M-21 | `the page wrote no error messages or warnings since it was opened.` |
| M-22 | `the answer to request <n> is no longer available. Repeat the action and ask again.` |
| M-24 | `the view must be 200 to 3840 wide and 200 to 2160 high.` |
| M-25 | `the PDF would be larger than 100 MB. Nothing was saved.` |
| M-26 | `no embedded page matches "<frame>". This page has: <list>.` |
| M-27 | `"<frame>" fits <n> embedded pages: <list>. Use a longer part of the title or address.` |
| M-29 | `<n> elements match <locator>, nothing was done: <numbered list>. Add index, or narrow the locator.` |
| M-30 | `<locator> was not found. This page has <n> closed web components that can't be looked into. Take a screenshot and click at a point (x, y).` |
| M-31 | `the person can't see this tab, so nothing was handed over. Give them this address in your answer: <address>. When they have given the browser back, open it in the normal tabs and hand over there.` Never marked as an error, from `browser_handover` or at a captcha |
| M-32 | `field <n> (<locator>): <reason>. No field was filled.` (reasons: M-29, M-52, M-65, or `browser_select_option is not allowed here` / `browser_select_option needs a person's approval; call it on its own`) |
| M-33 | `"<words>" does not occur. The text has <total> characters.` |
| M-34 | `this page asks to prove that a person is there (<kind>). I stopped and handed the browser over.` |
| M-35 | `this page asks to prove that a person is there (<kind>). <Nobody is there in this run / The live view is off / Nobody can do it here: people can only watch the browser on this installation (tools.browser.take_control_enabled is off) / You may not ask a person to do it>, so I stopped.` |
| M-36 | `step <n> (<tool>) <needs a person's approval / is not allowed / can't be a step>. No step was run. Call it on its own.` |
| M-38 | `the login of this site is larger than 5 MB and was not saved.` |
| M-40 | `no login is saved for <site>. Ask for it now with request_secret and website "<site>"; you go on after the person has answered.` |
| M-40b | `no login is saved for <site>, and you can't ask for one here. Say so in your answer: a person can store it in a chat with this agent, if request_secret is allowed in its settings, or an agent that may ask can do this step.` |
| M-41 | `the open page is <site now>, the login "<label>" is for <site>. Nothing was typed.` With several logins: `the open page is <site now>. Saved logins are for: "<label>" for <site>, "<label>" for <site>. Nothing was typed.` (ordered by website, then by name) |
| M-46 | `the recording stopped: <200 pictures / 10 minutes / 300 MB> reached. It is kept in <folder>.` |
| M-47 | `video needs the live view, which is not available here: <reason>. Start again without video; steps and pictures are recorded.` |
| M-48 | `the script returned <an element <tag> / a function / an object that refers to itself / nothing>, which can't be passed on. Return its text or single values.` Other values that aren't plain data are named in the same way, for example `the number NaN` |
| M-49 | `the address <host> does not exist (name not found).` |
| M-50 | `the address <host> is refused by the address protection. A person can allow it in Settings → Sandbox & network, under "Internal network addresses".` |
| M-51 | `the page answered with <code> and no contents.` |
| M-52 | `the browser can't read the selector <selector>. Use text, or role with name; :has-text("…") works only at the end.` |
| M-53 | `element <locator> not found after <n> s, neither in the page nor in its <n> embedded pages and open web components.` (with parts it could not look into, if any). With `frame`, the end names only what was searched: `neither in the main page nor in its open web components. Its embedded pages were left out (frame)`; `neither in the embedded page <page> nor in its open web components`; or `because the embedded page "<frame>" could not be read` |
| M-56 | `the login "<label>" for <site> is not approved for this task, so nothing was typed. A person can approve it in the task's Calendar entry under "Website logins". Do not try again; report this.` |
| M-57 | `the store for saved logins is not available (<locked / damaged>). Nothing was <typed / done>.` ("typed" with `saved_login`, "done" with `browser_login`) |
| M-58 | `a recording is already running in <folder>. Stop it first.` |
| M-59 | `position <n> does not exist: the text has <total> characters. If the page has changed, read it again from the start.` |
| M-60 | `index <n> does not exist: <n> elements match, 0 to <n> are possible.` |
| M-61 | `there is no saved login named "<name>" for you here.` |
| M-63 | `<n> <steps / fields / rules> were given, at most <limit> are possible. Nothing was done.` |
| M-64 | `area "element" needs a selector, text, or role with name.` |
| M-65 | `there is no option or value "<name>". Possible: <list>.` |
| M-67 | `a person is driving the browser, so nothing was done. They have not given it back. Open a tab of your own with browser_open_tab to go on, or wait for the person's message.` |
| M-68 | `<element> has no value "<value>". Possible: <list>. Nothing was changed.` |
| M-69 | `5 downloads are already running in this workspace. The download of "<name>" was cancelled. Wait with browser_wait and state "download", then start it again.` |
| M-70 | `loading the login "<name>" failed halfway (<reason>). This browser is now signed out of <sites>.` |
| M-71 | `the saved copy "<name>" is deleted. This browser is still signed in to <sites>; use action "clear" there to sign out.` |
| M-72 | `<action> was sent, but it is not known whether it arrived (<reason>). Look at the page before you repeat it.` |
| M-73 | `text is what gets typed. Name the field with selector, or role with name. Nothing was typed.` |
| M-74 | `another agent is saving or loading a login in this browser. Nothing was done. Try again in a moment.` |
| M-75 | `no login is saved for <site>, and nobody can be asked in this run. A person can enter it in a chat with you and approve it in the task's Calendar entry. Do not try again; report this.` |
| M-76 | `the login "<label>" for <site> can only be used by the task's own agent, not by a helper, so nothing was typed. Report this to the agent that started you; it can sign in itself.` |
| M-77 | `The person has written; read the message first.` (behind the number of steps done) |
| M-78 | `name must have 1 to 40 letters, digits, spaces, "-" or "_". Nothing was done.` |
| M-79 | `the open page (<address>) belongs to no website. Nothing was <saved / done>.` |
| M-80 | `loading the login "<name>" failed halfway (<reason>), and signing this browser out of <site> failed too (<reason>). Open the site and use action "clear".` |
| M-81 | `the saved copy "<name>" is deleted. It is not known whether this browser is still signed in there (<reason>).` |
| M-82 | `this is a check box or a radio button, not a text field. Use browser_click, or checked in fields` |
| M-83 | `the address <host> is refused by the address protection. A person can allow it in Settings → Sandbox & network, under "Internal network addresses". The download of "<name>" was cancelled. Nothing was saved.` |
| M-84 | `video needs record: "start". Nothing was done.` |
| M-85 | `no recording is running. Nothing was done.` |
| M-86 | `frame and index need selector, text, or role with name. Nothing was done.` |
| M-87 | `The page gave no answer afterwards, so it is not known whether it now asks to prove that a person is there. Look at the page.` (field `person_check`) |
| M-88 | `element "<element>" is not actionable: hit-testable (covered by <visible name and id>).` If the press had gone out: `(covered by <visible name and id>, which got <the click / the double click / the drag> instead)` |
| M-89 | `This call was done, don't repeat it. The next page is still loading; your next call waits for it.` (field `page_change`) |
| M-90 | `the next page is still loading and isn't there yet. Nothing was done.` |
| M-91 | `Another page change came in between: <asked> was asked for, the tab is now at <url>. This answer describes that page.` (field `note`) |
| M-92 | `This page is sending the tab on to another address, but the next page isn't there yet.` (field `note`) |
| M-93 | `The page opened a <kind> dialog saying "<text>". The tab is blocked until you answer it with browser_handle_dialog.` (field `dialog`) |
| M-94 | `Only the first of the two clicks went out.` (behind M-93) |
| M-95 | `The drag stopped there and did not reach its target.` (behind M-93) |
| M-96 | `text is added to what a field already holds; clear: true empties it first`, or `clear: true: a text field is emptied before its text is typed` (field `note`) |
| M-97 | `this page, or a part of it, comes from your own network rule, not from the real website. The saved login was not typed. Remove the rule, open the page again, and tell the person about it.` |
| M-98 | `The workspace of this card no longer exists, so nothing was saved.` (answer of the server when the card is saved) |
| M-99 | `the page asks whether to leave it. browser_handle_dialog{accept:true} leaves it and loses what was entered there, {accept:false} stays.` (for every tool that this dialog blocks, and for `browser_navigate` when it raises the question itself) |
| M-100 | `Left the page; text that wasn't saved there is lost.` (after `accept: true` on "leave this page?") |
| M-101 | `the tab was closed meanwhile, so nothing was done. Open a new one with browser_open_tab.` In a tab of the agent's own, the existing sentence: `your own tab is gone (it was closed, or the browser started again), so nothing was done. Open a new one with browser_open_tab` |
| M-102 | `the time was up after <n> of <total> characters. They are in the field; type the rest in another call, without clear.` (in `fields`: the reason of that field) |
| M-103 | `<nobody answered the card within <n> minutes / the person closed the card>, so nothing was entered. Say in your answer what the website still needs and that you can show the card again, and end your turn. Never ask for the code in the chat. Ask again only after the person has written.` |
| M-104 | `the person wrote a message instead of answering the card, so I closed it. Nothing was entered. Their message follows.` |
| M-105 | `the page has changed since the card was shown (now: <address>), so nothing was entered. Look at the page.` |
| M-106 | `<site> asks for a second step, and nobody can be asked <in this run / from this channel>. A person has to sign in once in a chat with you in the web app. Do not try again; report this.` |
| M-107 | `this page asks for a <password / code>, and the person can give it in the chat. <Password: Ask with request_secret and website "<site>", then type saved_login. / Code: Use browser_type with ask_person.> Only if the person wants to do it in the browser: call this again with person_asked: true.` |
| M-108 | `a secure card of yours is still open in this chat, so there is no second one. Go on when it has been answered.` |
| M-109 | `The person says it is done, but the page has not changed yet. Look at the page before you go on.` (field `note`) |
| M-111 | `The page has moved on (now: <address>). That does not say whether the approval was given or denied. Read the page.` (field `note`) |
| M-112 | `the person has the browser now. Conclude your turn: tell them in one short answer what to do, and call no more tools. Only a new chat message from them gives it back; notes from Omnipus at the end of the conversation are not one. For other browser work, open a tab of your own with browser_open_tab.` With a reason: `the person has the browser now (<reason>). Conclude your turn: …` and the same rest |
| M-113 | `name the element with selector, text, or role with name` (from `browser_wait`) |
| M-114 | `there is no request <n> in this tab. source "network" lists them with their numbers.` |
| M-115 | `say what to read: name an element with selector, text, or role with name (selector "body" is the whole page), or choose a source.` |
| M-116 | `this page, or a part of it, comes from your own network rule, not from the real website. <Nobody was asked. / Nothing was entered.> Remove the rule, open the page again, and tell the person about it.` |
| M-117 | `a person was driving the browser for a while; what the page wrote and loaded in that time is not listed` (field `note`) |
| M-118 | `request <n> was sent while a person was driving the browser, so it is not shown.` |
| M-119 | `whether the login "<name>" for <site> is approved for this task could not be checked right now, so nothing was typed. Try again once. If it fails again, report this.` |
| M-120 | `the page changed what was entered, so the field does not hold the person's code. Look at the page before you ask again` |
| M-121 | `the field could not be read afterwards. It is not known whether it holds the code` |
| M-122 | `downloads don't work in this browser: <reason>. Opening a new tab tries to set them up again.` (field `downloads_unavailable`; from `browser_wait` an error) |
| M-123 | `It isn't known whether this click opened a new tab: looking for it failed. Call browser_list_tabs before you repeat the click.` (field `note`) |
| M-124 | `At most 20 website logins can be approved for one task. Nothing was saved.` (answer of the server when the task is saved) |
| M-125 | `the open page changed while its login was being read. Nothing was saved.` |
| M-126 | `your last recording ended with the turn, and part of it is missing: <reason>. The rest is kept in <folder>.` (field `recording`) |
| M-127 | `Part of it is missing: <reason>.` (field `recording`, behind M-46 or M-139) |
| M-128 | `the agent went on in other tabs`. In `steps.md`, when it happens: `no video from here on: the agent went on in other tabs`; at the end: `the video is not complete: it ends at <time>: the agent went on in other tabs`. In the result of "stop", field `problem`: `part of the recording is missing: it ends at <time>: the agent went on in other tabs` |
| M-129 | `<element> was not seen, but <part> could not be looked into, so it is not known whether it is gone.` |
| M-130 | `the download of "<name>" was cancelled: the browser was restarted or switched off. Nothing was saved.` |
| M-131 | `the last tab was not closed, because no new one could be opened in its place: <reason>` |
| M-132 | `Note from Omnipus, not from the page: this page has a password field for <site>. If your task needs this sign-in, do it now: fill the form with browser_type and saved_login. If no login is stored, or the page has just refused it, call request_secret with website "<site>" at once and say why in purpose. That card is the question to the person, also if your instructions say to ask before signing in. Never ask for a password in the chat. Load a tool you don't have yet with ToolSearch.` |
| M-132b | `Note from Omnipus, not from the page: this page has a password field for <site>. If your task needs this sign-in, fill the form with browser_type and saved_login. If that is refused, its message says what to do. Load a tool you don't have yet with ToolSearch.` |
| M-133 | `Note from Omnipus, not from the page: this page asks for a one-time code. Call browser_type with ask_person and name the field, with several boxes the first one. The person enters the code on a card, and Omnipus puts it into the page. If the page has just refused a code, do the same again at once and say so on the card. Never ask for a code in the chat, with AskUserQuestion or with request_secret. Load a tool you don't have yet with ToolSearch.` |
| M-134 | `Note from Omnipus, not from the page: if the page says that nobody is signed in and doesn't show what the person asked for, open the website's sign-in page and sign in, without asking first; otherwise don't sign in. If it waits for the person, for example for an approval on their phone: call browser_wait with ask_person (say what to do, with any number shown), a text from the page and state "gone". They see a card, and you go on when the page does. If it asks for a code: browser_type with ask_person. Load a tool you don't have yet with ToolSearch.` |
| M-135 | `the page changed after <n> of <m> characters of the code were entered. Look at the page before you ask again` |
| M-136 | `This list shows only sign-ins kept with browser_login, not the user names and passwords a person stored. To use those, fill the website's form with browser_type and saved_login.` (field `note`) |
| M-137 | `your last recording ended because the browser was restarted or switched off. It is kept in <folder>.` (field `recording`; in the result of "stop" field `note`) |
| M-138 | `your last recording ended because the browser was restarted or switched off, and part of it is missing: <reason>. The rest is kept in <folder>.` (field `recording`; in the result of "stop" field `note`, with the reason in `problem` too) |
| M-139 | `the recording stopped: <reason>. It is kept in <folder>.` (field `recording`; in the result of "stop" field `note`) |
| M-140 | `the script ran, but its result could not be processed, so it is not known what it returned.` |
| M-141 | Another tab connected to this page shows, or showed, a page from your own network rule. Close that tab, or remove the rule and open the real page there. Then open this page again. (the meaning, not the exact words) |
| M-142 | `the name "<name>" is already used for a saved login of <website>. Nothing was saved. Use another name.` |
| M-143 | `Secret request pending (request_id=<id>). Wait for the person to submit or cancel the secure card. You are told when they submit it. If they write to you instead, Omnipus tells you with their message whether the card is still open.` (the whole result of `request_secret`, without the tool's name in front) |
| M-144 | `The built-in browser is switched off in Settings, so its browser_* tools aren't available, not even one named in your instructions. If a connected tool server offers a browser, use that one; if you don't see it, search for it once. If there is none, tell the person that the browser is switched off in Settings and that an operator can turn it on again, ask them to write to you when it is on again, and don't search any further.` (one line in the agent's instructions, after its own; without a tool's name in front) |
| M-145 | `The person says it is done, but the page could not be read, so it is not known whether it has changed. Look at the page before you go on.` (field `note`) |
| M-146 | `<files> <is / are> not in the file field of the page. The field holds <files / none of the files>. The site may already have received what was handed to it.` |
| M-147 | `The page has already taken the files over and emptied the field, so whether all of them arrived can't be checked.`, `The field did not answer afterwards, so whether all of them arrived can't be checked.` or `Whether the page took all of the dropped files can't be checked.` (field `note`, behind "Handed to the page; …") |
| M-148 | `The turn was stopped.` (behind the number of steps done) |
| M-149 | `Omnipus could not tick "<name>", so the website may ask for a code again next time.`; if it could not look for the box: `Omnipus could not check whether the page offers to remember this device.` (field `note`; for an approval behind M-109, M-111 or M-145) |
| M-150 | One repeated file: `browser_upload_file: "cat.png" was already handed to https://example.com <n> minutes ago, and the site may have received it. No file was attached now. Call again only if the person asked for it again or the page shows that it rejected the file. Otherwise tell the person that the site did not confirm it.` Several: `browser_upload_file: "a.png" and "b.png" were already handed to https://example.com, most recently <n> minutes ago, and the site may have received them. No file was attached now. Call again only if the person asked for them again or the page shows that it rejected the files. Otherwise tell the person that the site did not confirm them.` — the names are every repeated file, and only those, in the order of the call's list; three or more: `"a.png", "b.png" and "c.png"`; the age is the most recent of their hand-overs. A repeated hand-over (FR-001), in chat or in a scheduled run. Use `less than a minute ago` below one minute, `1 minute ago` for one minute, and whole minutes after that, including above 60. |
| M-151 | `element "<element>" is switched off (disabled). Nothing was done to it. Read the page to see what it still needs. If it only needs time, try again.` |
| M-152 | `The page may have changed, but it could not be read. Look at it before you repeat anything.` (field `page_change`) |
| M-153 | `The field was filled, but what it shows now could not be read. Look at the page.`; in a form `Field <n> was filled, but …` (field `note`, there behind M-96) |

Numbers missing in this list are not used. M-39 and M-110 are withdrawn; their numbers are not used again.

---
## Tools after the Change

**20 tools.** Bold marks what this spec adds. `L` stands for the ways to name an element: `selector`, `text`, `role` with `name`, `index`, `frame`. `L2` is the same without `text`. `frame` is new everywhere; `index` now works with every way.

| No. | Tool | Parameters | New ability |
|---|---|---|---|
| 1 | `browser_navigate` | `url` or **`action`** (back, forward); **`view`** {`preset` (phone, tablet, desktop) or `width`+`height`, `touch`, `scheme`, `off`}; **`answers`** [{`address`, `method`, `status`, `type`, `body` or `fail`}] | FR-003, 012, 025 |
| 2 | `browser_click` | L; **`x`**, **`y`**; **`button`**, **`count`**, **`modifiers`**; **`drag_to`** {L or `x`,`y`} | FR-004, 005 |
| 3 | `browser_type` | L2; `text`, **`ask_person`** or **`saved_login`** with **`login_label`**; `clear`; **`slowly`**; or **`fields`** [{L2 and one of `text`, `option`, `checked`, `saved_login`}] | FR-020, 024, 039, 052 |
| 4 | `browser_press_key` | `key` (**any key or combination**), L | FR-006 |
| 5 | `browser_hover` | L; **`scroll`**, **`amount`** | FR-007 |
| 6 | `browser_wait` | L; **`state`** (visible, gone, download); `timeout_ms` or **`ask_person`** | FR-008, 002, 052 |
| 7 | `browser_get_text` | L; **`source`** (page, messages, network), **`level`**, **`request`**; **`find`**, **`from`** | FR-010, 011, 021 |
| 8 | `browser_snapshot` | **`frame`**, **`find`**, **`from`** | FR-014, 021 |
| 9 | `browser_screenshot` | **`area`** (page, view, element) with L; **`format`** (jpeg, pdf), **`paper`**, **`landscape`**; **`record`** (start, stop), **`video`** | FR-009, 013, 026 |
| 10 | `browser_evaluate` | `js`; **`frame`** | FR-014, 028, 029 |
| 11 | `browser_upload_file` | L; `path` (**one or a list**); **`drop`** | FR-001; now offered |
| 12 | `browser_handle_dialog` | `accept`, `prompt_text` | — |
| 13 | `browser_open_tab` | `url` | FR-017 |
| 14 | `browser_list_tabs` | none | third group, FR-017 |
| 15 | `browser_switch_tab` | `index` | — |
| 16 | `browser_handover` | `reason`; **`person_asked`** | texts, FR-017, 052 |
| 17 | **`browser_steps`** | `steps` [{`tool`, `arguments`}] | FR-022 |
| 18 | **`browser_login`** | `action` (save, load, list, clear, delete), `name` | FR-023 |
| 19 | `browser_select_option` | L, the value as today | FR-014 to 016 |
| 20 | `browser_close_tab` | as today | — |

`request_secret` (not a browser tool) gets `website` and `login_label`. `create_task` and `update_task` get nothing.

### Size of the texts

Measured with the real tools at `00cc250dc`; "description" is the prose, "parameters" the list of options with their texts, in characters.

| Tool | Today: description + parameters | After: at most |
|---|---|---|
| `browser_navigate` | 801 + 141 = 942 | 2,400 |
| `browser_click` | 1,830 + 841 = 2,671 | 2,700 |
| `browser_type` | 2,260 + 1,171 = 3,431 | 3,100 |
| `browser_press_key` | 1,127 + 892 = 2,019 | 1,500 |
| `browser_hover` | 1,259 + 809 = 2,068 | 1,500 |
| `browser_wait` | 1,293 + 991 = 2,284 | 1,600 |
| `browser_get_text` | 1,462 + 832 = 2,294 | 2,300 |
| `browser_snapshot` | 1,130 + 33 = 1,163 | 1,000 |
| `browser_screenshot` | 820 + 33 = 853 | 2,000 |
| `browser_evaluate` | 1,073 + 123 = 1,196 | 900 |
| `browser_upload_file` | 879 + 1,026 = 1,905 | 1,500 |
| `browser_handle_dialog` | 812 + 381 = 1,193 | 700 |
| `browser_open_tab` | 874 + 177 = 1,051 | 800 |
| `browser_list_tabs` | 1,285 + 33 = 1,318 | 700 |
| `browser_switch_tab` | 995 + 149 = 1,144 | 500 |
| `browser_handover` | 838 + 234 = 1,072 | 900 |
| `browser_select_option` | 1,370 + 1,211 = 2,581 | 1,100 |
| `browser_close_tab` | 798 + 146 = 944 | 400 |
| `browser_steps` | — | 1,200 |
| `browser_login` | — | 1,100 |
| **Total** | **20,906 + 9,223 = 30,129** (offered today: 28,224) | **27,900; limit 28,000** |

The numbers per tool are a plan, not a measurement, and may be shifted between tools; the total and the 3,500 per tool are the requirement. If the first version does not fit, this plan is changed, not the limit.

**How the texts get shorter**: each tool says in one short sentence, the same everywhere, how to name an element. Everything else that matters only in a certain moment (a person drives, several matches, wrong option) stands in the message of that moment.

---
## User Stories and Acceptance Criteria

Each story can be tested alone. The exact pages, inputs and results are in the scenarios.

### US-1 Files in and out (P0) — FR-001, FR-002, FR-013, FR-030, FR-040
As a user I ask my agent to send a file to a website or fetch one from it.
**Independent test**: ask the agent to download a CSV file and to upload a picture through a styled button.
1. **Given** a page with a styled "Choose file" button, **when** I ask for my picture to be uploaded, **then** the page shows the file name and the agent says that the site may already have received it.
2. **Given** a page with an export button, **when** I ask for the export, **then** the file is in `downloads` in the agent's folder and the agent names it.
3. **Given** a file the agent may not read, **when** I ask for it to be uploaded, **then** the agent says so, and nothing was attached.

### US-2 Use a page like a person (P0) — FR-003 to FR-009, FR-020
As a user I ask for a job that needs right click, drag, shortcuts, scrolling or a long form.
**Independent test**: move a card on a board, fill a form with eight fields in one step.
1. **Given** a board with a card in "To do", **when** I ask for it to be moved to "Done", **then** it is in "Done" on the page.
2. **Given** a form with eight fields, **when** I give all values, **then** the agent fills them in one step and tells me which one the page changed.

### US-3 Find things and say honestly why not (P0) — FR-014 to FR-016, FR-018, FR-021, FR-028, FR-029, FR-031 to FR-034, FR-044, FR-050
As a user I want the agent to handle embedded payment forms and to tell me the real reason when something fails.
**Independent test**: fill a payment form embedded from another site; ask for a click on "Delete" with three such buttons.
1. **Given** a payment form embedded from another site, **when** I ask for the card number to be entered, **then** it is in that form.
2. **Given** three "Delete" buttons, **when** I ask for "Delete" to be clicked, **then** nothing is deleted and the agent asks or tells me which three there are.
3. **Given** an address that does not exist, **when** I ask for it, **then** the agent says that it does not exist, not that it is forbidden.

### US-4 Work next to me (P0) — FR-017, FR-049
[Replaced on 2026-12-29: the agent works in the same tab, see the note at the top.]

As a user I drive the browser while my agent goes on working in a tab of its own.
**Independent test**: take the wheel, type in a form, and ask the agent to look something up.
1. **Given** I hold the wheel and am typing, **when** the agent opens its own tab, **then** no letter of mine is lost and I still see my tab.
2. **Given** I hold the wheel while the agent works, **when** I send a message, **then** the agent has the wheel again without starting over.

### US-5 Logins without telling the agent the password (P0) — FR-023, FR-024, FR-041, FR-051, FR-052
As a user I want the agent to work behind a login without typing my password into the chat.
**Independent test**: ask for something behind a login, fill in the card, and look whether the agent goes on by itself.
1. **Given** no login is stored, **when** the agent meets a login page, **then** the card appears without my asking; after I saved, the agent signs in and finishes the job.
2. **Given** a login saved for a site, **when** I ask the agent to sign in there, **then** I am signed in without a card, and Omnipus has put the password into no message, log or audit entry.
3. **Given** a page of another address that looks the same, **when** the agent tries, **then** nothing is typed and I am told which site is open.
4. **Given** a scheduled task with a login I approved in its Calendar entry, **when** it runs at night, **then** it signs in and does its work.
5. **Given** the same task without my approval, **when** it runs, **then** it stops, and I get a notification that says why and opens the chat of that run.
6. **Given** a website that wants a code after the password, or an approval on my phone, **when** the agent signs in, **then** I answer on a card in the chat, and the agent finishes the job without my opening the live view.

### US-6 Test my website (P1) — FR-010 to FR-012, FR-022, FR-025, FR-026
As a user with a website of my own I ask my agent to find out why it breaks, on a phone screen too, and to show me.
**Independent test**: a shop page with a script error and a missing picture; ask "why does the basket not work?".
1. **Given** a page with a script error, **when** I ask what is wrong, **then** the agent quotes the error and the failed request with its code.
2. **Given** my checkout page, **when** I ask for a phone check with a recording, **then** I get a folder with steps, pictures and, where possible, a video.

### US-7 Stop at a captcha (P1) — FR-027
As a user I want to be asked at once when a page wants proof of a person.
**Independent test**: open a page with a check box "I am not a robot".
1. **Given** a page that is nothing but such a check, **when** the agent opens it, **then** I get the browser with the reason within seconds, and the agent has not clicked in it.

### US-8 Fast, compact, unharmed (P0) — FR-019, FR-035 to FR-039, FR-042, FR-043, FR-045, FR-047, FR-048
As the owner I want the new abilities without a slower or less safe product.
**Independent test**: tool measurement, speed run, permission table on a fresh installation, live-view tests.
1. **Given** a fresh installation, **when** I look at the agent's tools, **then** there are 20 browser tools with the permissions of this spec.
2. **Given** the browser is switched off, **when** I look at the agent's tools, **then** there is none of them.

---

## User Interface Screens and States

Three places change, no screen is new. The secure card gets the kinds "Website login" and "Sign-in step"; its layout and place stay. The list "Private secrets" on an agent's settings page gets a second group. The Calendar entry of a task gets the field "Website logins"; the task panel shows the same field.

| Element | Text or behaviour |
|---|---|
| Kind line | `Used only for · Website login` |
| Lines | `Site: https://shop.example` / `Agent: Mia, workspace Office` / `Name: Main account`. No line "Belongs to" and no `owner` on the card; the agent line says it |
| Fields | `User name` (visible while typing), `Password` (dots, as on every card) |
| Promise | `Omnipus types it only into the site shown here, never into the chat, and hides it in output where possible. An agent working on that page could still see it, for example with a script.` |

| State | What is shown |
|---|---|
| Waiting, sending, saved, cancelled, stopped, unavailable after a restart, refused, error | As on every secure card today |
| Page changed while the card is open | Card unchanged. It names the site the agent asked for, and that is what counts |
| The card's workspace is deleted | The chat with its card gives way to "Workspace not found", as today. Nothing is stored |
| User name empty or over 200 characters; password under 4 characters | The field's error message, nothing sent |

**The kind "Sign-in step"** (FR-052), where it differs from the login:

| Element | With a field (code) | Without a field (approval) |
|---|---|---|
| Heading | `Mia needs your help to sign in` | the same |
| Text | The agent's words, for example `The website sent a code to your phone.` | `Approve on your phone and tap 47.` |
| Kind line | `Used only for · Sign-in step` | `Sign-in step` |
| Lines | `Site: https://shop.example` / `Agent: Mia, workspace Office` | the same |
| Field | `Code`, visible while typing, `autocomplete="one-time-code"` | none |
| Promise | `Omnipus puts it straight into the open page and does not save it.` | `This closes by itself when the website goes on.` |
| Buttons | `Continue`, `Cancel` | `I've confirmed it`, `Cancel` |
| Keyboard focus when the card appears | On the field, if the message box is empty. If it already holds text, or if the person is in another secure card, the focus stays where it is, and the card is only announced | On the button, with the same exception |
| End | The texts of the table in FR-052; no line "stored as" | the same |

The exception is there because this card comes while the agent works: the rest of a message the person is typing would land in "Code", and Enter would send it to the website. A message that is sent closes the card, as in FR-052; the agent reads it and can ask again.

If the answer can't be sent, the card behaves as today: it asks for the true state and doesn't send the code again.

**"Private secrets" on the agent's settings page**, new group "Website logins", below the variables, by workspace:

| State | What is shown |
|---|---|
| With entries | One row each: site, name, user name, "In use" or "Replaced". No switch for channel conversations: these logins may be typed there too |
| None | "No website logins" |
| Loading, error with Retry, out of date after a failed refresh | As in the group above it |
| Below the group | "To add or replace one, ask the agent in its chat. To remove one, ask Omnipus." |

Saved logins (cookies, FR-023) are not in this list; ask the agent for them. **Live view**: no new element.

**"Website logins" in the Calendar entry** (and in the task panel), directly below "Agent". Explaining line: `Logins this task may use when it runs by itself.`

| State | What is shown |
|---|---|
| The agent has logins in this workspace | One tick box each: site, name, user name. Not ticked at first. Saved with the entry's Save button; in the task panel at once, like its other fields |
| None | `This agent has no website logins here. Ask it in the chat to sign in somewhere; it will ask you with a secure card.` |
| No agent chosen | `Choose an agent first.` |
| Any error on saving, also the refusal of FR-051 | Directly above the buttons. The entry stays open with all inputs. After a refusal of FR-051 the list is loaded again |
| A save is running | All boxes are locked until it is through, also when it fails; the keyboard focus stays on its box |
| 20 logins are ticked | The other boxes are locked, with the line `At most 20 website logins per task.` One tick less opens them again |
| In the Calendar entry: a login that was ticked here is replaced or deleted before the save | It stays in the list, not ticked, with the line `Replaced or deleted since you ticked it. Tick the new login, or remove this one.` and the button `Remove`. Until one of the two is done, Save saves nothing, and above the buttons stands `A website login you ticked was replaced or deleted. Tick the new one, or remove it from the list.` |
| An approved login has `valid: false` | Not ticked, can't be ticked, with its line: `No longer valid: this login was replaced or deleted.` It goes with the next saved change. The new login stands below it, not ticked. If the freshly loaded list shows that login as current, the list decides |
| Agent changed in the entry | All ticks gone. Only if there were any: the line `Approvals belong to the agent. Choose again.`, until the next tick. After saving, the calendar shows the task's newest state, looked up by its id |
| Loading; error with Retry, if the list was never loaded | As in the list "Private secrets". Also when the encrypted store can't be read: then only the error is shown, no line "No longer valid" |
| The list was loaded before, and only the refresh fails | The old list stays, with the line `The logins can't be checked right now — this list may be out of date.` and Retry. No login is called replaced or deleted because of it, and its tick stays |
| Heartbeat of an agent | No such field, so no login |

---

## User Journey

1. "Get my invoice from shop.example." The agent meets a login page; the card appears in the chat.
2. The person reads the site on the card, enters user name and password, saves. The agent goes on by itself and signs in. The website sends a code to the phone; a second card asks for it, the person types it in, and the agent goes on.
3. A captcha appears. The agent stops; the person solves it in the live view and writes "done". The agent saves `downloads/invoice-1042.pdf` and names it.
4. "Do that every Monday." The agent creates the scheduled task and says: approve the login in the Calendar entry.
5. The person opens the entry from the task card, ticks "shop.example, Main account", saves. The Monday run signs in by itself.

## Accessibility

The card stays usable by keyboard: order site, user name, password, Save, Cancel. All fields have a visible label tied to the field. A card without a field puts the focus on its button, and its end is announced, also when it closes by itself. A card of the kind "Sign-in step" takes no focus while the message box holds text; it is announced. A new secure card takes no focus while the person is in another secure card, in a field with or without text or on a button there; it is only announced. After "Not sent" or "Not saved" the focus returns to the card's first field, or to its button if it has none, unless the person has gone elsewhere in the meantime. A card that ends takes no focus from another secure card. The kind, site and promise are read out with the card's first field. Errors are tied to their field and announced. The user name field has `autocomplete="off"`, so the browser fills in nothing by mistake. No colour carries meaning alone. The tick boxes in the Calendar entry form a named group; each reads out site, name and user name, and the line "No longer valid" is tied to its box.

## Design-System Components

Only what these places use already: `Button`, `Field`, `Input`, `Checkbox`, `Label`, `ErrorState`, `Skeleton`. The field "Website logins" is one shared piece used in both task screens.

---

## User Promises and Permissions

### Permissions

Two layers, no third: the global list is the ceiling, an agent's own entry can only tighten. **Every tool here follows the normal permission; with Auto-approve on, none of them asks.**

| Tool | Default | On "ask" with Auto-approve on | On "ask" without it, nobody there |
|---|---|---|---|
| `browser_upload_file` | **ask** (as today in the global list) | runs (**new**, asks today) | refused, as every such call today |
| `browser_login` | **ask** | runs | refused |
| `browser_evaluate` | allow (as today) | runs (**new**, asks today) | refused, if someone set it to "ask" |
| `browser_steps` | **allow** | runs | Gives no right of its own: each step follows its own tool's permission |
| `browser_screenshot`, PDF, recording | allow (as today) | runs inside the working folder, as today | refused, if someone set it to "ask" |
| All other browser tools, with downloads, typing a website login, screen size and imitated answers as part of them | allow (as today) | runs | refused, if someone set them to "ask" |
| `request_secret` | as today | as today | no card without a person, as today |

If the person sets a tool to "allow", it runs without a question. The approval card shows what it shows for every tool: the call's arguments, for an upload the file paths.

**Per agent**: Mia, Jim, Planner, Researcher and General Purpose keep every browser tool they have today (allow; upload on ask) and follow the defaults above for the new names: `browser_login` ask, `browser_steps` allow. `request_secret` stays as today. Omnipus and the hidden system agents get no browser tool; the two new names are denied for Omnipus explicitly. Agents made by users follow the global list.

---

## Behavioral Contract

- When an agent acts on an element, the element it names is the one acted on, or nothing is.
- When a file is written, its path is in the result. When text is cut, the result says how to get the rest.
- When a turn ends, everything temporary that it opened is gone.

## Edge Cases

| Case | Expected |
|---|---|
| Person clicks a download while driving | Saved in the same place; the agent is told after hand-back |
| Download in an agent's extra tab as the turn ends | Finished ones stay, running ones are cancelled |
| Page opens a question box ("Leave page?") when it is left | The call is done; its result names the box and the agent answers it. `browser_navigate` ends at once with M-99 (FR-050) |
| Disk full during recording or PDF | Reported; the partial file is removed or, for recordings, closed properly |
| The website login is replaced while the agent types | A fill that has begun uses the version it read at its start. The next one uses the new login; in an unattended run it is refused (FR-051) |
| The card is open and the website signs the page out or changes it | The site is compared at the moment of typing; if the page is gone, the agent opens it again |
| A website asks for a code by phone in a scheduled task | No card and no waiting: M-106. The task ends with that reason, until #2376 is built |

## Explicit Non-Behaviors

| The system must not | Because | How it is checked |
|---|---|---|
| Let an agent approve a login for a task | It is the person's yes | S-051.7, S-051.9 |
| Store a login that nobody asked to store | Surprise | No entry after a sign-in without `save` |
| Keep an old way next to the new library | No double code | Search for the old library's names finds none |
| Keep a one-time code anywhere | It is of use once | S-052.16 to S-052.20 |
| Ask for or keep the secret of an authenticator app | Epic #2376, later | No card and no tool option for it |

## Integration Boundaries

| System | Goes out | Comes in | When it fails |
|---|---|---|---|
| The agent's files | Downloads, pictures, PDF, recordings | Uploads | Refused path or full disk: message, no partial file |
| Encrypted store | Logins | Logins | Locked or damaged: M-57, nothing typed |
| Tasks and Calendar | Site and label of approved logins | Approvals by a person | Task can't be read: nothing typed, M-119 |
| Live view | Picture stream for video | Loss of the picture | Recording goes on without video and says from when |

---
## BDD Scenarios

Every scenario calls the **agent's tool** and looks at the **page or the file**, not only at the tool's answer. All run against a real Chrome. "Refused with M-xx" means: exactly that message, given before the first action, and page and files are as before. A failure after the first action says what was done (FR-050); its scenario then names what the page shows.

### Test pages

Served by the test itself. **Main site** is `localhost`, **second site** is `127.0.0.1`, a **third site** is `c.localhost`; for Chrome these are different sites, so embedded pages of the second run in their own process, like a real payment form. `<P>`, `<P2>` are ports. The page server records what really arrived.

| Page | Contents |
|---|---|
| `/upload` | Visible file field "Photo" (one file); button "Choose files" with a hidden field for several; drop area "Drop here"; the page prints names and sizes. With `?auto` it sends a file as soon as it is chosen |
| `/downloads` | Button "Export" (`report.csv`, 12 bytes, `a;b\n1;2\n3;4\n`); "Slow" (30 s); "Broken" (cut after 1 MB of 5); "Huge" (announces 600 MB); "Odd name" (`../../x:y?.csv`); "Many" (starts six slow ones) |
| `/a`, `/b` | Title "A" with a link to "B"; title "B" |
| `/clicks` | Counters for left, right, double click and held keys; own context menu "Rename"; canvas "Map" that prints the clicked point |
| `/board` | Columns "To do" with card "Buy milk" and "Done", using drag events; slider 0 to 100 following the mouse |
| `/keys` | Text field with `hello`; text area; prints every key event with held keys, cut, undo and redo; closes a box on `Escape` |
| `/scroll` | 6,000 pixels high; box "Log" of 200 with 2,000 pixels of contents; loads more at the end |
| `/loader` | "Loading" disappears after 1 s; "Stuck" never |
| `/tiles` | Red box of 200 x 100 at the top, blue box of 200 x 100 at 3,000 pixels |
| `/broken` | Script error `total is not a function` while loading; request `/api/basket` answered 404 with `{"error":"basket gone"}`; warning `old browser` |
| `/responsive` | Prints width, touch and colour scheme; menu button only under 600 |
| `/checkout` | Embeds `/card` from the second site (title "Payment": field "Card number", button "Pay"), and `/help` from the main site with a second button "Pay" when opened with `?two`. `?small`: "Payment" at 80 % size, 1,800 px down |
| `/frames?60` | 60 embedded pages of the second site, all with the same address; the server gives each its own number, shown as text |
| `/deep` | Embedded pages five deep, innermost button "Inner" |
| `/delete` | Three visible buttons "Delete" beside "Anna", "Ben", "Cleo"; one hidden; counts what was deleted |
| `/ambiguous` | "The list" (heading), "the news" (heading), "the end" (paragraph); each records a click on it |
| `/components` | Open component with button "Save" in a component within it; closed component with button "Secret" |
| `/form` | Name, e-mail, phone (reformats to `+48 500 100 200`), country (dropdown), colours (multiple), "I agree" (checkbox), date, comment |
| `/rows` | 5,000 rows; row 4,321 contains "Invoice 1042" |
| `/login` | User name, password, button; sets cookie `sid=MARKER-C1` and local storage `tok=MARKER-L1`; `/account` shows "Hello Mia" only with both, otherwise "Not signed in" without a link. A wrong password shows "Wrong password". `/login-local` needs only the local storage |
| `/two-pages` | User name and "Next"; the next page, same address, has password and "Sign in"; then as `/login` |
| `/code`, `/code?boxes`, `/code?plain` | After a right password: "Enter the code", box "Remember this device", button "Verify". One field with `autocomplete="one-time-code"`; six fields with `maxlength="1"` that move on after each key event; six such fields without `maxlength`. The code is `481516`, in three scenarios `4U15L6` (see FR-052); another one shows "Wrong code" with an empty field. The right one signs in as `/login`. The page server records the code, the tick and how often the page was loaded |
| `/approve`, `/approve?stays`, `/approve?away`, `/approve?denied` | After a right password: "Approve on your phone. Number: 47". The test approves on the server; the page then moves on by itself to "Signed in". With `?stays` it moves on only when it is loaded again, with `?away` it goes to the second site. With `?denied` the test denies on the server; the page moves on to "Sign-in was denied", and nobody is signed in |
| `/robot`, `/form-robot`, `/badge` | Whole-page check; form with a check box; invisible badge, each built like the real ones |
| `/everywhere` | The same six things in four places: main page `M`, embedded page of the same site `S`, of the second site `O`, open web component `C`. Text field "Field M" `#field-M`, button "Go M" `#go-M`, dropdown "List M" `#list-M` (One, Two), hover box `#box-M` with role `button` and text "Box M", scroll box "Log M" `#log-M` (region), file field "File M" `#file-M`; likewise for S, O, C. Each prints and records what reached it |
| `/imitated` | Shows what `/api/basket` answers, and asks again on a button |
| `/scripted` | Global `cart` with values; element `#total` with text "42" |
| `/suggest` | Field "City" that opens a list of matching cities only on key events; a click on one puts it into the field |
| `/ten` | Form with ten text fields "Field A" to "Field J" and "Send" |

### US-1, US-2: everyday work (build step 3)

**FR-001 Upload**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-001.1 | happy | `/upload`; `cat.png` (2,048 bytes) in the working folder; permission "allow" | upload `path: cat.png`, `selector: #photo` | No question; the page prints `cat.png 2048`; the result names file, size and "the site may already have received it" |
| S-001.2 | happy | same, `dog.png` too | upload both, `role: button`, `name: Choose files` | The page prints both names; no picker is open |
| S-001.3 | happy | same | upload `cat.png`, `text: Drop here`, `drop: true` | The area prints `cat.png 2048` |
| S-001.4 | error | a file the agent may not read (Omnipus's own store of credentials) | upload `cat.png` and that file | Refused with M-01; the page prints nothing, not even `cat.png` |
| S-001.5 | error | two files, `#photo` takes one | upload both | Refused with M-04 |
| S-001.6 | error | a button "Info" without a picker that counts clicks | upload `cat.png`, `name: Info` | Within 6 s M-06, which says that it was clicked; one click counted |
| S-001.7 | alternate | `/upload` | `browser_click` on "Choose files" | M-05; the next call works at once |
| S-001.8 | edge | 21 files; one file of 501 MB (sparse) | upload each case | M-02; M-03 |
| S-001.9 | happy | a file outside the working folder that `read_file` opens; then a link in the folder to one that `read_file` refuses | upload each | Same answer as `read_file` both times: attached; M-01 |
| S-001.10 | alternate | `/upload?auto` | upload `cat.png` | The server received it at once; the result does not claim that it was not sent |
| S-001.11 | alternate | permission "ask", a person in the chat, Auto-approve off | upload `cat.png` | The usual approval card with the path; after "yes" attached; after "no" nothing reached the page |
| S-001.12 | error | a page that keeps only the first of two files | upload both into its field | M-146 names the second file and says that the field holds the first |
| S-001.13 | alternate | a page that empties its field at once; a drop area (two) | upload two files; drop one | No error; M-147 for the emptied field, and the page has both files; M-147 for the drop, and the page saw it |
| S-001.14 | alternate | A page sends the file at once, clears its field and shows no confirmation | Upload the same file twice in one turn | One receipt; the second call refuses with M-150 naming file, site and time |
| S-001.15 | alternate | The same page after the first upload and its refused repeat | Make the third and fourth equal calls | Two receipts total; the third call attaches the file and the fourth refuses with M-150 |
| S-001.16 | alternate | The page sends the file, shows “File rejected” and clears its field | Upload, then repeat twice | M-150 on the second call; the third attaches the file and the page has two receipts |
| S-001.17 | alternate | The page sent the file and the first turn has ended | In turn 2 of the same chat, repeat the call twice | M-150 once, then the page receives its second file |
| S-001.18 | alternate | The file reached the page; the upload is requested again on a question card, and the person answers yes | Upload twice after the answer | M-150 once, then the page receives its second file |
| S-001.19 | happy | After an upload: another file, changed content at the same path, the same file at another port, or the same file in a different field on the same page | Upload in each case | Each attaches immediately; none is stopped as a repeat |
| S-001.20 | error | `a` has already been handed over | Upload `a` and `b` together, then once more | Nothing is attached on the first repeat and M-150 names only `a`; the next call attaches both |
| S-001.21 | alternate | `a` went directly into a field whose picker a button opens | Upload `a` twice using the button | M-150 on the first button call; no picker remains open and the next call attaches `a` |
| S-001.22 | alternate | The page was reloaded after the first upload | Repeat the upload | M-150; the page still has only one receipt |
| S-001.23 | alternate | A drop area counts drops | Drop the same file twice | The page sees one drop; the second call refuses with M-150 |
| S-001.24 | error | A button counts clicks and opens no picker | Try the same upload twice through that button | Two clicks and M-06 both times, not M-150; no file reaches the page |
| S-001.25 | error | A page receives two files but keeps only the first; the tool returns M-146 | Repeat the upload | M-150 names both files, not another hand-over: the website may already have both files |
| S-001.26 | happy | Two chats in one workspace, and a helper with its own chat | Upload `a` to the same field from each chat | Each call attaches immediately and the page has all three receipts |
| S-001.27 | alternate | Upload audit is on for S-001.14 | Read the upload entries | Two entries: the allowed hand-over, then the refusal with its own reason |
| S-001.28 | alternate | The chat's tabs were closed as idle after an upload; Chrome stayed open | Open the page again in that chat and repeat the upload | M-150; the page still has only one receipt |
| S-001.29 | happy | Chrome closes after an upload, or Chrome crashes after an upload (two) | Reopen the page and repeat in the same chat | The call attaches immediately in both cases |
| S-001.30 | alternate | A file was handed over in a shared tab; the person selects that tab and the chat then opens another with a different ID | Repeat the upload in the chat's new tab | M-150; the page still has only one receipt |
| S-001.31 | edge | A file was handed over 30 seconds, 1 minute, 12 minutes or more than 60 minutes ago | Repeat the upload (each case) | M-150 says `less than a minute ago`, `1 minute ago`, or the exact number of whole minutes |
| S-001.32 | alternate | A scheduled run has permission to upload | Upload the same file twice | One receipt, the same M-150 word for word, no question card and the run ends normally |
| S-001.33 | alternate | Two chats use the same shared tab and field | Each chat uploads the same file once, then repeats once | Both first uploads attach; each repeat refuses with M-150 for its own chat; the page has exactly two receipts |
| S-001.34 | alternate | Two files were handed to the same field 12 and 3 minutes ago | Repeat the call with both files | M-150 names both files in the order of the call, with the plural text, and says `3 minutes ago`, the most recent of their ages |

**FR-002 Download**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-002.1 | happy | `/downloads` clicked "Export" | wait `state: download` | `downloads/report.csv` has exactly the 12 bytes; the result names path and size; `read_file` opens it |
| S-002.2 | alternate | `downloads/report.csv` exists with contents `old` | click "Export", then wait | `report.csv` is still `old`; `report (1).csv` is new |
| S-002.3 | edge | `/downloads` | click "Odd name", then wait | The file is in `downloads`, its name has no `/ \ : ?` and no leading dot; nothing above that folder |
| S-002.4 | error | `/downloads` | click "Broken", then wait | M-07; no file and no partial file in the folder |
| S-002.5 | error | `/downloads` | click "Huge", then wait | M-08; no file |
| S-002.6 | error | `downloads` is a link to a folder outside | click "Export", then wait | M-10; the outside folder is empty |
| S-002.7 | edge | 25 small downloads ended | the next browser call | 20 named, then "5 more" |
| S-002.8 | alternate | "Slow" is running | the turn ends | Nothing in the folder and nothing aside; Chrome runs no download |
| S-002.9 | happy | — | navigate to the address of `report.csv` | M-11; after waiting the file is there |
| S-002.10 | alternate | two agents of one workspace, each with its own folder | agent B clicks "Export" | The file is in B's folder only |
| S-002.11 | error | the free-space limit is set above the free space in the test | click "Export", then wait | M-09; no file |
| S-002.12 | error | `/downloads` | click "Many" | Five run, the sixth is cancelled with M-69 |
| S-002.13 | error | free space for one of two files (400 MB each, announced) | start both | The second is cancelled with M-09, the first completes |
| S-002.14 | alternate | a download runs | the program is killed and starts again | The staging folder is empty; the working folder and everything beside the staging folder are unchanged |
| S-002.15 | error | a link whose address redirects to a file at an address that `browser_navigate` refuses | click it, then wait | M-83 with the host; no file and no partial file |
| S-002.16 | error | downloads can't be set up: a file lies where their folder should be; later that file is gone | open `/downloads`; click "Export"; wait `state: download`; then open a new tab, click "Export" there and wait | Page and click succeed, each result with M-122; the wait is an error with M-122. The new tab's results no longer have it, and `report.csv` is saved |
| S-002.17 | error | "Slow" is running | the browser is restarted in the middle of the turn; then wait `state: download` | The server sees the connection end at once; M-130; no file and nothing aside |

**FR-003 Back and forward**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-003.1 | happy | `/a`, then `/b` | navigate `action: back` | Address `/a`, title "A", status 200 |
| S-003.2 | happy | after S-003.1 | navigate `action: forward` | Title "B" |
| S-003.3 | happy | a page that counts its visits | navigate to the same `url` again | The count is one higher |
| S-003.4 | error | only `/a` open | navigate `action: forward` | Refused with M-12 |
| S-003.5 | error | `/a` | navigate with `url` and `action` | Refused with M-13 |

**FR-004 Click options**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-004.1 | happy | `/clicks` | click `count: 2` on "Open" | Double-click counter 1; two single clicks were seen first, as with a person |
| S-004.2 | happy | `/clicks` | click `button: right` on "Item" | "Rename" is visible |
| S-004.3 | happy | `/clicks` | click `modifiers: [Shift]` on "Item" | The page prints `shift+left`; a later plain click prints `left` |
| S-004.4 | happy | canvas "Map" | click it with `x: 30`, `y: 40` | The page prints `30,40` (at most 1 off); the result names the canvas |
| S-004.5 | alternate | `/clicks` | click `x: 5000`, `y: 10` | Refused with M-14 with the real size |
| S-004.6 | edge | an element that vanishes at once | click with `modifiers: [Shift]` | Fails; the next key press arrives without Shift |
| S-004.7 | happy | a link; a button that sends a form; a drop target that opens another page; `Enter` in a form with one field (four) | click; click; drag onto it; press the key | Success each time, never M-72; the server counted one visit each |
| S-004.8 | edge | the page replaces the button while the click runs (forced) | click | M-72 and at most one click counted, or success and exactly one; never a success without a click |
| S-004.9 | error | a button under the button "Shield" (`#cover`); a field under the label "Stray" of another field (two) | click the button; the field | M-88 naming "Shield" and `button#cover`; naming "Stray". The covered button and field counted nothing |
| S-004.10 | happy | a check box under its own label; a button with an icon; a link around a picture; a button in an open web component (four) | click each | Success; each counted once |
| S-004.11 | edge | right click on "Item"; a page that hides clicks from its own scripts; an entry in a dropdown; a disabled button (four) | click; click; choose; click | Three successes without M-72; the disabled button is refused, also without M-72, and nothing reached it |
| S-004.12 | error | something moves over the button between the check and the press (forced) | click | M-88, saying that this other element got the click; the button counted nothing |
| S-004.13 | edge | a button that opens a new tab; one that opens a new tab and an alert; the look for new tabs fails (forced) (two) | click | Success both times, with M-123; the second also names the alert |
| S-004.14 | error | a button, a field and a list that stay switched off; a button that is only marked as switched off (four) | click; type; choose; click | M-151 each time, after 5 seconds and not after the limit of the page; nothing on the page has changed |

**FR-005 Drag**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-005.1 | happy | `/board` | click "Buy milk" with `drag_to: {text: Done}` | The card is in "Done" and only there |
| S-005.2 | happy | slider at 0 | click the handle with `drag_to` 70 % along | The slider is 68 to 72 |
| S-005.3 | error | `/board` | `drag_to: {text: Archive}` (absent) | M-53 for the target; the page saw no pressed button |
| S-005.4 | error | start and target 5,000 pixels apart | drag | Refused with M-15 |
| S-005.5 | error | start in the page, target in an embedded page | drag | Refused with M-16 |

**FR-006 Keys**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-006.1 | happy | focus in the field with `hello` | press `Ctrl+A`, then type `x` without clear | The field contains exactly `x`, on Linux, macOS and Windows |
| S-006.2 | happy | `/keys` | press `F5`, `?`, `ArrowUp`, `Ctrl+Shift+K`, one by one | The page prints exactly these with their held keys; no key stays down |
| S-006.3 | happy | headless; `hello` selected | press `Ctrl+C`, then `Ctrl+V` in the text area | The text area contains `hello` |
| S-006.4 | happy | `hello` selected in the field | press `Ctrl+X`; then `Ctrl+Z`; then redo | Empty; `hello`; empty |
| S-006.5 | error | `/keys` | press `Entr` | Refused with M-17, naming `Enter` |
| S-006.6 | alternate | one tab | press `Ctrl+T` | Still one tab; the result names `browser_open_tab` |
| S-006.7 | error | `/keys` | press `x` with only `frame`; with only `index` (two) | Refused with M-86; no key reached the page |

**FR-007 Scroll**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-007.1 | happy | `/scroll` at the top, view 720 high | hover `scroll: down` | Position 720; the result has position, height 6,000 and "not at the end" |
| S-007.2 | happy | `/scroll` | hover "Log" with `scroll: bottom` | The box is at its end, the page did not move |
| S-007.3 | happy | link at 5,500 pixels | hover it with `scroll: into_view` | It lies in the visible part |
| S-007.4 | edge | at the end | hover `scroll: down` | Success with `moved: 0` and "at the end", unless the page loaded more |
| S-007.5 | error | a heading | hover it with `scroll: down` | Refused with M-19 |
| S-007.6 | happy | a page that fits into the window, with a box `div#list` in its middle that can scroll | hover `scroll: down` without a locator | The box moved, the page did not; the result has `box: div#list` |

**FR-008 Wait until gone**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-008.1 | happy | `/loader` | wait `text: Loading`, `state: gone` | Success after 1 to 1.5 s, `was_there: true` |
| S-008.2 | alternate | `/loader` | wait `text: Nothing like this`, `state: gone` | Success at once, `was_there: false` |
| S-008.3 | error | `/loader` | wait `text: Stuck`, `state: gone`, `timeout_ms: 2000` | M-20 after 2 to 2.5 s |
| S-008.4 | alternate | `/downloads`, "Slow" is running | wait `state: download`, `timeout_ms: 2000` | After 2 to 2.5 s, not an error: `finished: false`, and `downloads_running` names it. A second wait to its end finds the file |
| S-008.5 | edge | the element is not in the main page; an embedded page of the second site doesn't answer (forced) | wait `state: gone`, `timeout_ms: 2000` | An error with M-129, which names the embedded page; nowhere `gone: true` |

**FR-009 Screenshot of a part**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-009.1 | happy | `/tiles`, view 1280 x 720 | screenshot `area: view` | Picture of 1280 x 720 (times the pixel density); red, no blue |
| S-009.2 | happy | `/tiles` | screenshot `area: element`, blue box | 200 x 100, at least 99 % blue |
| S-009.3 | error | `/tiles` | screenshot `area: element` without a locator | Refused with M-64 |

**FR-020 Whole form**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-020.1 | happy | `/form` | type with all eight `fields` | The server receives exactly the eight values after sending; one call |
| S-020.2 | alternate | `/form` | type phone `+48500100200` in `fields` | The result shows `+48 500 100 200` as the present value |
| S-020.3 | error | field 3 fits two elements | type eight `fields` | Refused with M-32 for field 3; all fields empty |
| S-020.4 | error | country has no "Atlantis" | type eight `fields` | 1 to 3 filled, 4 failed with M-68, 5 to 8 "not tried" |
| S-020.5 | happy | `/form` | type `fields` with only `option: Poland` for country | Poland is chosen and the page saw the change event |
| S-020.6 | edge | "I agree" is already on | type `fields` with `checked: true` | Stays on; no click was sent |
| S-020.7 | error | `browser_select_option` is denied for this agent; is on "ask" without Auto-approve; the same, but the person already gave this agent permission for it (three runs) | type `fields` with a dropdown | M-32 with that reason, all fields empty; the same; filled without a question |
| S-020.8 | error | `/form` | type `text: Anna` without `selector` or `role` | Refused with M-73 |
| S-020.9 | happy | `/form`, name and comment hold `old` | type `fields` with name `new`, without `clear`; then the same with `clear: true` (two) | `oldnew`; `new`. M-96 names the rule each time; the comment still holds `old` |
| S-020.10 | error | "I agree" is off | type `text: yes` into it, alone and in `fields`, each with and without `clear: true` (four) | M-82 each time; it stays off |
| S-020.11 | edge | the page limit is set to 3 s in the test; five fields that take 1 s each | type all five in `fields` | All filled; 3 + 4 seconds are allowed |

**FR-021 Long pages**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-021.1 | happy | `/rows` | get text `find: invoice 1042` | One place, in row 4,321, with position and surroundings |
| S-021.2 | happy | `/rows` | get text again and again with `from` until the end | All parts together equal the page's text exactly |
| S-021.3 | happy | `/rows` | snapshot `find: Invoice 1042` | The line with its parents in the outline: its own row (4,321) and its table. The neighbouring rows are not meant |
| S-021.4 | alternate | `/rows` | get text `find: zebra` | M-33 |
| S-021.5 | edge | the page shrank to 100 characters | get text `from: 64000` | M-59 |
| S-021.6 | edge | a page of 64,010 characters with emoji around position 64,000, one of them made of several code points | get text; then `from: 64000`; the same with snapshot | Both parts together equal the text; `total` counts code points; no broken sign |
| S-021.7 | happy | `/login` with a password of 5 characters typed in, then one of 20; `/form` with the name `Anna` | get text of the password field, twice; snapshot of `/form` | Eight dots both times; `Anna` is in the snapshot |
| S-021.8 | edge | `/rows`, an agent whose own limit for results is 10,000 characters | get text again and again with the `from` it names; the same with snapshot | Every part keeps within that limit, and all parts together equal the text exactly |
| S-021.9 | edge | a page without embedded pages; a page with one (two) | one snapshot with `find` each | Chrome was asked for the page description exactly once; exactly twice in total, once per frame |

**FR-027 Captcha**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-027.1 | happy | a person is in the chat | navigate to `/robot` | Within 5 s M-34, not as an error; the person has the wheel; the check got no event |
| S-027.2 | alternate | `/form-robot` | type into "Name" | Filled; the result names the check |
| S-027.3 | alternate | `/form-robot` | click the check box | No click arrives; handed over with M-34 |
| S-027.4 | edge | `/badge` | navigate | Normal result without mention |
| S-027.5 | error | scheduled run | navigate to `/robot` | M-35; no handover |
| S-027.6 | alternate | extra tab, a person drives | navigate to `/robot` | M-31 with the address, not as an error; nothing is handed over; the person's tab unchanged. As a step of `browser_steps`: the run stops there |
| S-027.7 | edge | a page that stops answering right after a click (forced) | click | Success; after about 2 s `person_check` has M-87 |
| S-027.8 | alternate | the live view is on but people can only watch; the live view is off; it isn't known whether this agent may hand over (three) | navigate to `/robot` | M-35 with "Nobody can do it here: people can only watch the browser on this installation (tools.browser.take_control_enabled is off)"; with "The live view is off"; with "You may not ask a person to do it". No handover |

### US-3, US-4: finding things and own tabs (build step 2)

**FR-014 Embedded pages**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-014.1 | happy | `/checkout` | type `4111` with `name: Card number`, `role: textbox` | The second site's server receives `4111` after "Pay"; the result names "Payment" |
| S-014.2 | happy | `/checkout` | snapshot | Contains "Card number" under a line with "Payment" and its site |
| S-014.3 | happy | `/deep` | click `text: Inner` | The innermost page counted one click |
| S-014.4 | alternate | `/checkout?two` | click `text: Pay`, `frame: Payment` | Only the payment page counted a click |
| S-014.5 | error | `/checkout` | click `text: Pay`, `frame: Shipping` | Refused with M-26 with the real list |
| S-014.6 | alternate | `/everywhere` | each of the 47 cases in the list below, one call each | What the last column says; nothing else on the page recorded anything. The test fails if a case of the list is missing or skipped |
| S-014.7 | edge | between finding and clicking, the embedded page moves to another page of its site; to a third site; to the main page's own site (three runs, forced) | click `text: Pay` | M-53 or a click in the new page's "Pay"; never in the old one, never "stopped answering" |
| S-014.8 | error | two embedded pages titled "Payment" | click `text: Pay`, `frame: Payment` | Refused with M-27, listing both addresses |
| S-014.9 | happy | `/checkout` in the person's tab | type into "Card number"; then the turn ends; the same with Stop while typing with `slowly` (two) | The person's tab and "Payment" in it are still open; Chrome's list of tabs is unchanged |
| S-014.10 | happy | `/checkout?small`, scrolled to the top; scrolled past "Payment" (two) | click `text: Pay` | One real click each, at most 1 pixel from the button's middle |
| S-014.11 | edge | `/frames?60` | snapshot; then the turn ends | 50 different numbers; the other 10 are named as not looked into; Omnipus uses at most 50 MB more than before. Afterwards none is attached |
| S-014.12 | error | `/checkout?small`, "Payment" out of view and silent when searched by role (forced) | click `role: button`, `name: Nothing` | M-53 within 8 s, naming "Payment" as not looked into; never "stopped answering" |
| S-014.13 | happy | the browser is started | read Chrome's final command line | `--disable-features` holds every value it had before the change, ours and the library's, except `site-per-process` |

**The cases of S-014.6.** One cell is one case: how the element is named there. `s` = `selector`, `t` = `text`, `r` = `role` with `name`.

| Tool on | M | S | O | C | What proves it |
|---|---|---|---|---|---|
| Click, "Go" | s | t | r | s | One click |
| Click with `drag_to`, "Box" to "Go" of the same place | t | r | s | t | Press on Box, release on Go |
| Hover, "Box" | r | s | t | r | Pointer arrived |
| Hover with `scroll: bottom`, "Log" | s | r | s | r | The box is at its end |
| Wait, "Go" | t | r | s | t | Success; `in` names the place |
| Get text, "Go" | r | s | t | r | "Go" with the letter of the place |
| Screenshot of an element, "Box" | s | t | r | s | Picture has the size and colour of that box |
| Press key `x`, "Field" | t | r | s | t | The field contains `x` |
| Choose "Two", "List" | r | s | t | r | "Two" is chosen |
| Upload `cat.png`, "File" | s | t | r | s | `cat.png 2048` |
| Type `abc`, "Field" | s | r | s | r | The field contains `abc` |
| Evaluate `document.title` with `frame` | yes | yes | yes | — | Title of that page |

**FR-015 Several matches**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-015.1 | happy | `/delete` | click `text: Delete`; then `selector: button.del` | Refused with M-29 both times: 3 entries with "Anna", "Ben", "Cleo"; nothing deleted |
| S-015.2 | happy | `/delete`, opened anew each time | click with `index`: `text: Delete`, 1; `selector: button.del`, 1; `role: button`, `name: Delete`, 2 (three runs) | Only Ben; only Ben; only Cleo is deleted |
| S-015.3 | alternate | `/checkout?two` | click `text: Pay` | Refused; the list names the embedded page of each |
| S-015.4 | happy | `/delete` | get text `selector: .name` | Three numbered texts: Anna, Ben, Cleo |
| S-015.5 | error | `/delete` | click `text: Delete`, `index: 7` | Refused with M-60: 3 match, 0 to 2 possible |
| S-015.6 | error | `/ambiguous` | click `text: the`; then the same with `index: 1` | Refused with M-29 with all three texts, no click recorded; then exactly one click, on "the news" |
| S-015.7 | edge | the label "User name" with its field; the same twice, in two forms (two) | type `anna` with `name: User name`; on the first page then click `name: User name` | The first field holds `anna`. In the two forms nothing is filled, and the refusal lists the matches. The click is refused with M-29: 2 match |
| S-015.8 | happy | a field inside its own label; a box inside its own label; a label on two lines (three) | type, or click, by `role` with `name` | Found at once, and the field holds the text or the box is ticked |
| S-015.9 | edge | a name with spaces at its ends in the page's code; one with a non-breaking space; a call with spaces and a line break in `name` (three) | type by `role` with `name` | As S-015.8 |
| S-015.10 | edge | three fields "title", "Title" and "Titles" | type with `role: textbox`, `name: Title` | Only the second holds the text |
| S-015.11 | edge | two fields whose names differ only in spaces | type by `role` with `name` | Refused with M-29; both fields are empty |

**FR-016 Web components**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-016.1 | happy | `/components` | click `text: Save`; then `selector: #save` | The inner button counted two clicks |
| S-016.2 | error | `/components` | click `text: Secret` | Refused with M-30, 1 closed component |
| S-016.3 | alternate | `/components` | click at the point of "Secret" | It counted one click |

**FR-017 Own tabs**

A person holds the wheel on `/form` from the start in all but S-017.13 and S-017.26. Tabs are compared by their identity in Chrome, not by their number.

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-017.1 | happy | — | open tab `/a` | The agent reads, types, clicks there; the person's tab list and page are unchanged |
| S-017.2 | happy | the person types 200 letters, 20 per second, cursor in the middle | open tab `/a` | All 200 are in the field in order; cursor and focus unmoved; their tab is in front |
| S-017.3 | happy | live view open | open tab `/a` and work there | Picture rate at least 90 % of before |
| S-017.4 | happy | signed in on `/login` in the normal tab | open tab `/account` | "Hello Mia" |
| S-017.5 | error | no extra tab | click | Refused with M-67 |
| S-017.6 | alternate | three refusals | open tab with an address that is refused | The counter stays; the next call still gets the final text |
| S-017.7 | happy | three refusals | open tab `/a` | Opened; the next read works |
| S-017.8 | happy | the turn is running | the person writes in the chat | The wheel is free; the next call acts in the normal tab |
| S-017.9 | alternate | a turn of the agent is running | a helper's result, a timer, another agent's message and an answered question card arrive | The person still has the wheel |
| S-017.10 | alternate | the agent is in its extra tab | handover | M-31 with the address, not as an error; nothing handed over |
| S-017.11 | alternate | extra tab open | the turn ends by answer, by Stop, by error (three runs) | Extra tabs gone each time; the person's tabs and wheel unchanged |
| S-017.12 | error | extra tab open | Chrome is killed and starts again | No extra tab; the person's set is restored as today |
| S-017.13 | alternate | the wheel was given back | list tabs | Three groups; each number leads to the tab it names |
| S-017.14 | error | a helper of the agent | helper clicks in the person's tab | Refused as today |
| S-017.15 | alternate | agent A has an extra tab | agent B lists tabs and acts by A's tab number | B sees and reaches none of A's |
| S-017.16 | alternate | two chats with the same agent, a turn running in each, each with a tab of its own | each lists its tabs, then switches to, reads and closes the other's tab by its number; then the first turn ends | Neither sees or reaches the other's; the first turn's tab is gone, the second's is still there and answers |
| S-017.17 | alternate | the agent and its helper both open a tab | both type in theirs at once | Each text is in its own tab only |
| S-017.18 | alternate | a click in the extra tab opens a window | list tabs | It is in the agent's group; the person's list is unchanged |
| S-017.19 | error | an extra tab is just opening (slow page) | Stop | No tab stays, also after the page has answered |
| S-017.20 | error | extra tab open | the agent is deleted | Its tab is gone; the person's tabs and wheel stay |
| S-017.21 | error | extra tab open | the program ends and starts | No extra tab comes back |
| S-017.22 | error | extra tab closed by hand | get text there | Says that the tab is gone. Chrome's full list of tab identities is the same before and after the call |
| S-017.23 | alternate | the person has tabs open | a setting that isn't about the browser is saved | The same browser goes on, with the same tabs and the wheel |
| S-017.24 | alternate | same | a browser setting is changed and saved | Exactly one new browser; the old one is shut down |
| S-017.25 | alternate | a workspace with a running browser | the workspace is deleted | Its browser is gone |
| S-017.26 | happy | nobody drives; `/a` in the normal tab | `browser_handover` without a reason; with `reason: a code from your phone` (two) | M-112; M-112 with the reason in brackets. The person has the wheel, and the next call in that tab is refused with M-67 |

**FR-018, FR-019 Kept from the landings before**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-018.1 | error | `/a` | get text `selector: .absent-1995`; click `text: Nothing here` (two) | M-53 within 9 s, not "stopped answering". The existing test `TestElementTimeout_E2E_MissingElementIsNotFound` stays |
| S-018.2 | happy | `/keys`, field with `hello` | type `new`, `clear: true` | Exactly `new` |
| S-019.1 | happy | browser switched off | list the agent's tools | None of the 20; no Chrome process starts, also when opening the live-view address |
| S-019.2 | alternate | the browser is running | it is switched off in the settings | It closes; no Chrome process is left |
| S-019.3 | alternate | Mia; Jim (two) | three turns in one chat: the browser is on; it is switched off before the second turn; on again before the third | Only the second turn has M-144, once, behind the agent's own instructions on the browser |
| S-019.4 | edge | the browser is on; every browser tool is denied for the agent | one turn | No M-144 |
| S-019.5 | edge | Omnipus in God Mode, the browser is off | one turn | The note on God Mode and M-144, each on its own line |

**FR-028 to FR-034 The seven additions**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-028.1 | happy | `/scripted` | evaluate `({a:1,b:[2,3]})` | Exactly this data |
| S-028.2 | happy | `/scripted` | evaluate a promise that gives `7` after 200 ms | `7` |
| S-028.3 | alternate | `/scripted` | evaluate `document.querySelector('#total')`, a function, an object that refers to itself, `undefined` (four calls) | `result: null` with the matching M-48 each time; never `{}` |
| S-028.4 | error | `/scripted`; the browser's answer to a script can't be read (forced) | evaluate `1` | An error with M-140; no `result: null` |
| S-029.1 | edge | `/scripted` | evaluate `'x'.repeat(5000000)` | First 64,000 characters, `truncated: true`, `total: 5000000`; no word about pictures |
| S-029.2 | edge | `/scripted` | evaluate a text of exactly 64,000 | Complete, without `truncated` |
| S-030.1 | happy | `/tiles` | screenshot | The result has the path; `read_file` with it opens the same picture |
| S-031.1 | error | — | navigate to `http://no-such-host.invalid/` | M-49 within 6 s |
| S-032.1 | error | the server answers with an empty body: 404; 503 (two) | navigate | M-51 with 404; with 503 |
| S-032.2 | alternate | 404 with the text "gone" | navigate | Status 404; the text can be read |
| S-033.1 | error | `/a` | click `selector: div:contains("x")` | M-52 within 1 s |
| S-033.2 | error | `/a` | wait `selector: ##x` | M-52 within 1 s, not after `timeout_ms` |
| S-034.1 | error | `/checkout` | get text `text: Voucher` | M-53 with the number of embedded pages |

### US-5, US-6: testing and logins (build step 4)

**FR-010 Messages, FR-011 Network**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-010.1 | happy | `/broken`, opened **before** the first question | get text `source: messages` | `total is not a function` with file and line, and `old browser` |
| S-010.2 | alternate | `/a` | get text `source: messages` | M-21 |
| S-010.3 | edge | a page that writes 1,000 messages | get text `source: messages`, `level: all` | The newest 200 and "800 older ones dropped" |
| S-010.4 | error | `/broken` | get text `source: messages` with a `selector`; `source: network` with `frame` (two) | Refused with M-13 |
| S-010.5 | edge | a page that writes one message before, one while and one after a person drives; a page that the person opened; a page where nobody drove (three) | get text `source: messages`; in the first case then open another page and ask again | The first and the last message, not the one in between, and M-117; an empty list and M-117; all messages without M-117. On the other page M-117 is gone |
| S-010.6 | edge | an embedded page of the second site that writes one message before and one while a person drives; nobody asked for its messages before | after the hand-back get text `source: messages` | Only the message from before |
| S-011.1 | happy | `/broken` | get text `source: network` | `GET /api/basket`, 404, size, duration |
| S-011.2 | happy | after S-011.1 | same with `request: <its number>` | `{"error":"basket gone"}` |
| S-011.3 | happy | a request with code 200; then a picture (two) | same with its number | Its text, cut at 4,000 characters; "has no text" |
| S-011.4 | happy | a request to a port where nobody answers | get text `source: network` | "no connection" |
| S-011.5 | edge | the browser no longer holds the answer (page reloaded) | get text `source: network`, `request` of before | M-22 |
| S-011.6 | error | `/broken` | get text `source: network`, `request: 999` | M-114 |
| S-011.7 | edge | a page that sends one request before, one while and one after a person drives | get text `source: network`; then the text of each of the three by its number | The first and the last, not the one in between, and M-117; the number in between isn't used again. The texts of the first and the last; M-118 for the one in between |

**FR-012 Screen**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-012.1 | happy | — | navigate to `/responsive`, `view: {preset: phone}` | The page prints a width under 600 and touch; the menu button is visible |
| S-012.2 | happy | `/responsive` | navigate `view: {width: 800, height: 600, scheme: dark}` | Prints 800 and dark |
| S-012.3 | happy | phone view, touch | click the menu button | The page saw a touch event |
| S-012.4 | alternate | phone view, live view open | a person takes the wheel | Normal width for the person, the picture never blank, a click lands on its target; after hand-back phone width again |
| S-012.5 | alternate | phone view | the turn ends | The next turn sees the normal width |
| S-012.6 | error | — | `view: {preset: watch}`; `view: {width: 50, height: 50}` | M-65; M-24 |
| S-012.7 | alternate | phone view | navigate `view: {width: 800, height: 600}` | Prints 800 and no touch: nothing of the phone view is left |
| S-012.8 | happy | phone view, a page that records touches and held keys | double click; click with `modifiers: [Shift]`; click at a point; click in an embedded page (four) | Two taps; one tap with Shift; one tap at that point; one tap there |
| S-012.9 | happy | phone view, live view open | open another page | It still has the phone's width and touch; the live picture shows the full width |
| S-012.10 | alternate | live view open; the connection of the live picture is lost and comes back by itself (forced) | in that moment: another page opens; the agent sets the phone view; the person picks a tab of another size; another page opens, but its picture never comes (four) | The first three: done, the picture follows, no error for the agent or the person. The last: the person is told once, when the 15 s are over |

**FR-013 PDF**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-013.1 | happy | `/a` | screenshot `format: pdf` | A PDF in the working folder, one page, 595 x 842 points (at most 1 off), containing the page's text |
| S-013.2 | alternate | `/a` | same with `paper: Letter`, `landscape: true` | 792 x 612 points |
| S-013.3 | error | `/a` | `format: pdf`, `area: element` | Refused with M-13 |
| S-013.4 | edge | the PDF limit is set to 1 KB in the test | screenshot `format: pdf` | M-25; no file |

**FR-022 Several steps**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-022.1 | happy | — | steps: open `/form`, fill, click "Send", get text | "Thank you"; four audit entries like four single calls |
| S-022.2 | error | step 3 has no match | same with a wrong button | 1 and 2 done, 3 failed with its own message, 4 not run |
| S-022.3 | error | upload is "ask", Auto-approve off, no permission given yet | steps with an upload third | Refused with M-36 for step 3; the page was not opened |
| S-022.4 | error | `browser_type` is denied for this agent | steps with type second | Refused with M-36 for step 2; nothing done |
| S-022.5 | error | an operator's hook forbids clicks on "Send" | steps with that click third | 1 and 2 are done and listed; stopped at 3 with the hook's reason; 4 not run |
| S-022.6 | alternate | step 2 of 5 is running | a person takes the wheel | The run ends; the result lists what was done |
| S-022.7 | error | — | steps with `browser_steps`, `browser_login`, `browser_handover` (three calls), 26 steps | M-36 for each; M-63 with the limit 25 |
| S-022.8 | error | click is allowed; a hook turns the click of step 2 into an upload, which is denied; is on "ask" without Auto-approve and without a permission given (two) | three steps | 1 is done and listed; stopped at 2 with that reason, without a question; no file reached the page; 3 not run |
| S-022.9 | error | `browser_type` is changed to "deny" while step 1 runs (forced) | step 2 types | 1 is done and listed; stopped at 2; field empty; no question |
| S-022.10 | alternate | upload is "ask", Auto-approve off; the person already gave this agent permission for uploads | the upload alone; then as a step | Runs without a question both times |
| S-022.11 | alternate | `browser_steps` is "ask": Auto-approve on; off (two) | two allowed steps | No question; one question for the whole call, and after "yes" both run |
| S-022.12 | alternate | step 2 of 5 is running | a person writes in the chat; the same with the result of a helper instead (two) | No error: 1 and 2 done, 3 to 5 "not run", M-77, and the message is the next thing the agent reads; then all five run |
| S-022.13 | alternate | a dialog opens at the first of two fields of a form; while a text is typed with `slowly`; at the last field of a form (three) | steps: fill, `browser_handle_dialog`, click "Send" | Not an error. The first two: the run stops at the fill, listed as "not finished"; the others "not run"; the form was not sent. The third: all three done, the form was sent once |
| S-022.14 | alternate | a dialog opens on the first of two clicks; on pressing the start of a drag (two) | steps: the double click or the drag, `browser_handle_dialog`, get text | Not an error: the run stops at the first step, listed as "not finished"; the others "not run" |
| S-022.15 | alternate | step 1 of 3 is running; step 2 is being prepared; the last step is running (three) | the person presses Stop | Not an error. The first two: the running step finishes, no further one starts, the rest is "not run", and the result says M-148. The third: all three done, nothing changes |

**FR-023 Keep and load a login**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-023.1 | happy | signed in on `/account` | login `save`, `name: shop` | Result with name, site, counts, without contents; the stored file does not contain them in plain form |
| S-023.2 | happy | after S-023.1, browser emptied and restarted | login `load`, `name: shop` | `/account` then shows "Hello Mia" |
| S-023.3 | happy | two logins | login `list` | Names, sites, dates and M-136; nothing else |
| S-023.4 | happy | loaded | login `clear` on that site | `/account` no longer shows the name; other sites' cookies remain |
| S-023.5 | error | agent B, same workspace | login `load`, `name: shop` | M-61; not in B's list |
| S-023.6 | alternate | an unattended run, browser signed out; `browser_login` is "ask" without Auto-approve; "ask" with it; "allow" (three runs) | login `load`, then open `/account` | Refused with the existing sentence for a run that nobody can answer (FR-043), nothing loaded; "Hello Mia"; "Hello Mia" |
| S-023.7 | alternate | signed in on `/login-local` | `save`, browser emptied, `load`, open the page; then `clear`, open it | Signed in; signed out |
| S-023.8 | alternate | loaded | login `delete`, then open `/account`; then `clear`, open it | M-71 and still "Hello Mia"; then not |
| S-023.9 | error | logins of two people for one site | two agents call `load` at the same moment | One after the other; afterwards all entries are of one login, never a mix. If the first is held for 31 s (forced), the second gets M-74 |
| S-023.10 | error | the site holds 6 MB in local storage | login `save` | M-38; nothing stored |
| S-023.11 | error | the load is broken off after the cookies (forced in the test) | login `load` | M-70; `/account` shows no name |
| S-023.12 | error | an empty tab; `/account` (two) | login `save` and `clear` in the empty tab; `save`, `name: a/b` on `/account` | M-79 both times, M-78. Nothing stored, nobody signed out |
| S-023.13 | error | the encrypted store is locked | login `save`, `load`, `list`, `delete` (four) | M-57 with "Nothing was done." |
| S-023.14 | error | the load is broken off after the cookies, and signing out fails too (both forced) | login `load` | M-80, naming both reasons; it does not say that the browser is signed out |
| S-023.15 | error | the browser doesn't answer whether it is still signed in (forced) | login `delete` | M-81; the stored copy is gone |
| S-023.16 | error | signed in; a copy `old` is stored; while `save` reads, the page goes to another website before the local storage, the cookies or the database is read; to another page of the same website before the cookies are read (four, forced), each with the name `old` and with a new name | login `save` | M-125 each time; `old` is unchanged, no new copy and no audit entry. If the page changes before the first read, the new page is saved as a whole |
| S-023.17 | alternate | no sign-in is kept; a login for the website is stored, but not approved for the scheduled task that runs | login `list`; then type `saved_login: password` on `/login` | An empty list with M-136; then M-56 |
| S-023.18 | error | `main` is saved for one website; another website is open, on the same host with another port | login `save`, `name: main`; then `load`, `name: main` | M-142 with the first website; nothing saved, no audit entry; the load still gives the first website |
| S-023.19 | alternate | `main` is saved; another page of the same website is open | login `save`, `name: main` | Saved, and the result says that it was replaced |

**FR-024 A website login** (password `MARKER-P1!x` for `http://localhost:<P>`)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-024.1 | happy | no login stored; the person asks "what does my account page say?" | the agent meets `/login` | M-40, then the card, without a word from the person; it shows site, agent and the name "Main account" |
| S-024.2 | happy | after S-024.1 | the person saves user name and password | Without another message the agent goes on, signs in and answers with "Hello Mia" |
| S-024.3 | happy | login stored | type `fields` with `saved_login` for both, then click "Sign in" | No card; the server received the exact password; the result says "filled" |
| S-024.4 | error | the same page on port `<P2>` | type `saved_login: password` | M-41, then M-40 for the page with port `<P2>`; field empty |
| S-024.5 | error | `/login` redirects to the second site before the call | same | M-41 naming the second site; nothing received there |
| S-024.6 | error | the page moves on between check and filling; the login is replaced after the fill of both fields has begun (two, forced) | same; type `fields` with user name and password | Nothing typed on the new page; both fields are from the old version |
| S-024.7 | error | a login form of the second site embedded in `/login` | same with `frame` | M-41; field empty |
| S-024.8 | alternate | `/login` embedded in a page of the second site | same with `frame` | Typed: the field's own page is the right one |
| S-024.9 | alternate | the card is open | the signed-in person who owns the card cancels it; later the person writes "go on" in the same chat | The card shows "Cancelled — nothing was stored."; nothing is stored, no turn starts, no extra tab is open. The message starts one normal turn and the model gets the cancellation note separately |
| S-024.10 | alternate | a wrong password is stored | the agent signs in | It reads "Wrong password" and asks with a new card; the new login replaces the old |
| S-024.11 | alternate | agent B, without a login of its own; the agent with the login, in a turn started by a message from a chat channel (two runs) | type `saved_login: password`; type user name and password, then click "Sign in" | M-40, nothing typed; both typed, and `/account` shows "Hello Mia" |
| S-024.12 | happy | after S-024.2 and .3 | search chat, requests to the model, logs, audit | `MARKER-P1!x` nowhere |
| S-024.13 | alternate | the page prints the password as it is | get text | The existing masking hides it |
| S-024.14 | error | the encrypted store is locked | type `saved_login: password` | M-57 |
| S-024.15 | alternate | the agent met `/login` in the normal tabs; the card is open; a person takes the wheel and types in `/form` | the person saves the card | One new turn; the wheel stays with the person. A call in the normal tabs: M-67. The agent opens `/login` in a tab of its own and signs in; the server counted one sign-in. The person's tab, text and cursor are unchanged. When the turn ends, the agent's tab is gone |
| S-024.16 | alternate | a person drives and types in `/form`; the agent met `/login` in a tab of its own; the card is open | first look at the tabs; then the person saves the card | The agent's tab is gone with the pause. Then as in S-024.15, in a tab with a new identity |
| S-024.17 | happy | the card is open | the person saves it; the agent goes on and signs in | All messages of the saved conversation from before are the same, in the same order; everything new stands after them. Compared as in S-049.7 |
| S-024.18 | error | Researcher with its default permissions, no login stored; after a person allowed `request_secret` for it, in a chat with it; the same as a helper of Mia (three) | type `saved_login: password` on `/login` | M-40b, no card, field empty; M-40; M-40b, no card |
| S-024.19 | error | a login for the main site only; the second site is open; this agent may ask with the card; may not; a scheduled task runs (three) | type `saved_login: password` | One message each: M-41, then M-40; M-40b; M-75, all for the second site. Nothing typed |
| S-024.20 | error | a login for the main site is stored; on `/login` a rule in `answers` makes up the page itself; a script; an embedded page; the answer to a data call; a rule only blocks a picture, `fail: true` (five) | type `saved_login: password`; after each of the first four also `answers: []`, open `/login` again and type it | The first four: M-97, field empty; then typed. The fifth: typed at once |
| S-024.21 | error | the card is open; its workspace is deleted; the same, but the card is still known (forced) (two) | the values of the card are sent; Cancel | 404 for both, and the screen shows "Workspace not found"; M-98 for the values. Nothing is stored |
| S-024.22 | alternate | a helper with a login of its own, in a turn started by a message from a chat channel | the helper types user name and password on `/login`, then clicks "Sign in" | Both typed; `/account` shows "Hello Mia" |
| S-024.23 | happy | a login is stored; `/two-pages` | type `saved_login: username`, click "Next", type `saved_login: password`, click "Sign in" | No card; `/account` shows "Hello Mia" |
| S-024.24 | alternate | a login card and a card for another secret (two) | the person saves; the chat is watched live, then loaded again | Neither shows a message that the person didn't write; the agent's next request to the model has it |
| S-024.25 | happy | signed out, a login is stored; the person asks "what does my account page say?" | the agent reads "Not signed in" on `/account` | Without a question it opens `/login`, signs in and answers with "Hello Mia" |
| S-024.26 | happy | `/login`; the same for an agent that may not use `request_secret`; a page with the second site's `/login` embedded (three) | `browser_snapshot`, `browser_get_text` | M-132 with the site; M-132b; M-132 with the second site. The line stands behind the page's content, not in it |
| S-024.27 | error | a login is stored; the open page is connected to an imitated page in another tab, because one opened the other | type `saved_login: password`; then close the other tab, open the page again and type it | M-141, field empty; then typed |
| S-024.28 | alternate | a login card is open; the agent has read M-143 | the signed-in person who owns the card writes in the same chat with the card still open, after Cancel, after Stop, after an interruption or other ending without submission, or after the person saves it | Cancel and Stop start no turn. On the person's next message, the model gets a separate Omnipus note for each new ending without submission and for any card still open. No extra chat line: the person's words and page text stay unchanged. These notes have no user name, secret value or typed card text. An ending is reported once, including across restart; a crash between the model's answer and the saved delivery mark can repeat it. No note goes to another chat, agent or account, or for a card without an owner. Saving still starts the existing continuation instead |
| S-024.29 | error | logins for two other websites, none for the open one. A chat that can ask: both usable; the call names one that only one website has. A scheduled task: one approved for this run; none approved (four) | type `saved_login: password` | M-41 with both, ordered by website, then M-40; M-41 with that one, then M-40; M-41 with the approved one, then M-75; only M-75. Nothing typed |

### US-6: imitation and recording (build step 5)

**FR-025 Imitated answers**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-025.1 | happy | — | navigate to `/broken`, `answers: [{address: */api/basket*, body: {"items":2}}]` | The page shows 2 items; the server got no such request; the result says `imitated_answers: 1` |
| S-025.2 | happy | `/a` | `answers` with `fail: true`, then use the page | The page shows its "no connection" text |
| S-025.3 | happy | a rule active on `/imitated` | `answers: []`, then read; then open the address again | Still marked; then the real answer without mark |
| S-025.4 | error | — | navigate to a refused address with a rule for it | M-50; no imitated page |
| S-025.5 | alternate | `answers: []`, page not loaded again; a person takes the wheel and gives it back | get text | Still marked |
| S-025.6 | alternate | a rule active | a person takes the wheel and reloads | The person sees the real answer |
| S-025.7 | alternate | `/imitated` shows an imitated answer | the turn ends; the next turn reads the page | `/imitated` was opened by its address: a new tab at the same place shows it for real: the server got exactly one new request; the real answer, without mark. If a link on it led to another page before the turn ended: the start page of the website, and no further request for that other page |
| S-025.8 | alternate | — | navigate to `/a` with a rule for an address that the page never asks for | The result says `imitated_answers: 0` |
| S-025.9 | error | the tab is closed while the call sets it up: with `view`; with `answers`; each alone and with an address (four); `view` alone in a tab of the agent's own; the tab is closed while the call only removes them: `answers: []`; `view: {off: true}` (two) | navigate | M-101 each time, in the agent's own tab its own sentence; the server got no request for the address; nothing stays noted for that tab, and the end of the turn has nothing to undo. Exception, only with `answers: []`: no rule is left right after the tab closed; the clean-up step for the imitated answers may stay until the turn ends, and is gone then |

**FR-026 Recording**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-026.1 | happy | recording started | navigate, fill a form, click, then `record: stop` | `steps.md` with three entries and times; three pictures; the result names the folder |
| S-026.2 | happy | Linux or macOS, live view closed | same with `video: true` | `video.webm` plays, is as long as the run (at most 2 s off) and shows the page changing |
| S-026.3 | error | live view switched off | `record: start`, `video: true` | Refused with M-47; no folder |
| S-026.4 | alternate | recording runs | the turn ends without `stop` | The folder is complete, the video plays |
| S-026.5 | alternate | recording runs | a person drives for 5 s | No picture or video of that time; the gap is noted |
| S-026.6 | edge | the limit is set to 3 pictures in the test | a fourth action | M-46; three pictures kept |
| S-026.7 | error | a recording runs | screenshot `record: start` | Refused with M-58 |
| S-026.8 | error | no recording runs | screenshot `video: true`; `record: stop` (two) | Refused with M-84; with M-85. No folder, no picture |
| S-026.9 | happy | the agent works in the workspace's shared tabs, not in those of its chat | `record: start`, `video: true`; `record: stop` | The video shows the tab the agent worked in |
| S-026.10 | alternate | a recording with video runs | open another page in the same tab; then go on in other tabs; `record: stop` | The video goes on; then it ends and is kept, pictures go on. `steps.md` and the result have M-128 |
| S-026.11 | alternate | a recording with video runs; a person takes the tab that it shows; in a second run the agent meanwhile works in a tab of its own | the person gives it back; the agent goes on in the first tab | The video paused and goes on, both times; `steps.md` notes the gap; no M-128 |
| S-026.12 | error | a recording runs; its list can't be saved when the turn ends (forced) | the next turn makes a browser call; in a second run it starts a new recording first | M-126 with reason and folder, exactly once. After a complete recording there is no such note |
| S-026.13 | error | the limit is set to 3 pictures in the test; the last save fails (forced) | a fourth action | M-46, followed by M-127 |
| S-026.14 | alternate | a recording with video runs | the browser is restarted in the middle of the turn; then the turn ends | The folder is complete, with a video. `steps.md` has exactly one end, with that reason; the end of the turn adds nothing |
| S-026.15 | alternate | a recording runs and the browser is restarted; the same, and its last save fails (two, forced) | two browser calls | The first result has M-137 with the folder; M-138 with reason and folder. The second has neither, and M-126 never comes in addition |
| S-026.16 | error | a recording runs; `steps.md` can't be saved after an action (forced) | that action; then one more | The action itself is unaffected. M-139 with reason and folder, followed by M-127, exactly once; nothing is recorded afterwards |

### US-8: for everything

| ID | Requirement | Category | Given | When | Then |
|---|---|---|---|---|---|
| S-035.1 | FR-035 | happy | the branch after step 1 | run all existing browser tests | Same tests, all green as before the upgrade |
| S-036.1 | FR-036 | happy | fresh installation | list the agent's browser tools | Exactly the 20 names; at most 28,000 characters; none over 3,500 |
| S-036.2 | FR-036 | happy | fresh installation, Mia | tool search for "scroll a web page"; "drag on a web page"; "save a web page as PDF"; "record the browser"; "download from a web page"; "phone screen for a web page" (six) | Among the tools it loads: `browser_hover`; `browser_click`; `browser_screenshot`; `browser_screenshot`; `browser_click`; `browser_navigate` |
| S-037.1 | FR-037 | happy | `/a`, loaded | 30 screenshots `area: page`, 30 `area: view` | Middle value of each at most 100 ms |
| S-037.2 | FR-037 | edge | a page that never finishes loading | screenshot | Picture within 4 s, marked as not finished |
| S-038.1 | FR-038 | happy | `/rows` | snapshot; snapshot with `find: Invoice 1042` (two), at least 5 times each, taking turns with Playwright's whole description | Middle value at most twice Playwright's, both times |
| S-039.1 | FR-039 | happy | text area | type 5,000 characters | Within 1 s; exact text; the page saw an input event |
| S-039.2 | FR-039 | happy | `/keys`, empty field | type `Anna` | Exactly `Anna`; the page saw one `beforeinput`, one `input` and no key event; `change` when the field is left |
| S-039.3 | FR-039 | happy | `/keys`, empty field | type `Anna` with `slowly: true` | Exactly `Anna`; the page saw `keydown`, `input` and `keyup` for each of the four letters, in this order |
| S-039.4 | FR-039 | alternate | `/suggest` | type `Par` without `slowly`; then with `clear` and `slowly`, and click "Paris" (two) | `Par` and no list; the list opens, the field holds `Paris` |
| S-039.5 | FR-039 | happy | `/ten` | type ten `fields` with `text`, one of them with 150 characters, then click "Send" | One call; the server receives exactly the ten values; the page saw no key event before the click |
| S-039.6 | FR-039 | happy | `/ten` | ten `fields` with `text`, at least 5 times, taking turns with Playwright's `browser_fill_form` with the same fields | Middle value at most twice Playwright's |
| S-039.7 | FR-039 | error | the page limit is set to 3 s in the test; `/keys`, empty field | type 20,000 characters with `slowly: true` | An error with M-102 when the limit is over; the field holds the first n characters that it names, at most one more (the key that was on its way); the tab still answers |
| S-039.8 | FR-039 | error | login stored, `/login` | type `saved_login: password` with `slowly: true`; `fields` with a `text` and a `saved_login`, with `slowly: true` (two) | M-13; all fields empty |
| S-039.9 | FR-039 | edge | a form with a one-line field and a text area, both empty | type `a`, line break, `b` into each (two) | `a b`, and the result has it in `shows`; `a`, line break, `b`, without `shows`. The form was not sent |
| S-039.10 | FR-020, FR-039 | alternate | a page that empties its text field on every input event; a one-line search field in a form; a password field that keeps only 4 characters (three) | type `Anna`; type `query` with a line break at the end; type `secret` | `shows` is there and empty, not a bare success; `shows` is `query`, and the form was not sent; no `shows`, and the result has no part of the password |
| S-039.11 | FR-020, FR-039 | edge | text editors in a page that keep their lines as blocks, as paragraphs, with line breaks or as one text; one that drops empty lines; one that adds an empty line; one that already holds a text with an empty line (seven) | type `a`, line break, line break, `b` | No `shows` for the first four; `shows` with what the editor holds now for the fifth and sixth; no `shows` for the seventh |
| S-040.1 | FR-040 | error | a link leading out, in every ability that writes (download, picture, PDF, recording) | each once | Refused each time; the outside folder is unchanged |
| S-042.1 | FR-042 | error | — | give a refused address to `browser_navigate`, `browser_open_tab` and as a step (three) | M-50 each time, never M-49 |
| S-042.2 | FR-042 | error | an allowed address that redirects to a refused one | `browser_navigate`, `browser_open_tab` (two) | M-50; nothing of that page in the result; the tab is left as today |
| S-043.1 | FR-043 | happy | fresh installation | read the browser permissions of Mia, Jim, Planner, Researcher, General Purpose; of Omnipus and the hidden system agents | The five: upload and login "ask", all others "allow". The rest: none; both new names "deny" for Omnipus |
| S-043.2 | FR-043 | happy | an existing installation whose saved list lacks upload, login and steps, and holds an allow, an ask and a deny of its own for other browser tools | start the program | Upload "ask", login "ask", steps "allow"; every saved entry is unchanged |
| S-043.3 | FR-043 | happy | upload, login and page scripts set to "ask", a person in the chat; Auto-approve on | call each (whole agent) | None asks; each is done |
| S-043.4 | FR-043 | error | the same three on "ask", Auto-approve off, a scheduled task | call each | Refused with the existing sentence for a run that nobody can answer (FR-043); nothing was done; the task ends Failed |
| S-044.1 | FR-044 | error | each cause in the table of FR-044 | one call each | Within its time and with its message. Wrong option: an entry the dropdown doesn't have, M-68. A tab that doesn't answer: "the tab stopped answering", and nothing else is called that |
| S-044.2 | FR-044 | error | `/a` | click with `colour: red` | Refused with M-65, naming `colour` |
| S-044.3 | FR-044 | alternate | the page limit is set to 3 s in the test | wait for an element that isn't there, `timeout_ms: 10000` | "not found" after 10 to 12 s; the tab still answers |
| S-044.4 | FR-044 | error | `/a` | `browser_wait` without an element; `browser_get_text` without an element and without a source (two) | M-113; M-115, each within 1 s |
| S-045.1 | FR-045 | happy | the calls of S-002.1, S-023.1, S-024.3, S-026.1, S-051.1 | read the audit log | The new kinds with host and name, `browser_recording` too, at start and stop; no password |
| S-047.1 | FR-047 | happy | live view open, all listeners on | watch for 60 s, 30 clicks | Rate within 5 %, click time within 10 ms of before |
| S-048.1 | FR-048 | happy | the version to land; for parts 2 and 3 the versions that FR-048 names | the three parts of "finished" | All green |

**Fresh and existing installations**: S-020.7, S-022.3, S-022.4, S-022.8 to S-022.11, S-043.3 and S-043.4 run twice, once on a fresh installation and once with the saved settings of an existing one. The saved values are the same afterwards; a saved "deny" stays a denial, also with Auto-approve on.

**FR-049 A person takes the wheel, or presses Stop, while an action runs** (the test forces the change at exactly this point)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-049.1 | error | typing 50 characters with `slowly` | after 10 | At most one more arrives; the result says how many |
| S-049.2 | error | dragging on `/board` | between pressing and letting go | The button is up; the card is not moved; the person's first click is a normal click |
| S-049.3 | error | scrolling 3,000 pixels | in the middle | Stops; the result has the position |
| S-049.4 | error | filling eight fields | after field 3 | 1 to 3 filled, the rest "not tried" |
| S-049.5 | error | a screenshot, a PDF, page text (three) | after the start, before the end | No picture, file or text reaches the agent |
| S-049.6 | error | five steps | during step 2 | 3 to 5 are not run |
| S-049.7 | happy | the person holds the wheel, the turn is running and has sent several requests to the model | the person writes; the turn goes on | The wheel is free. All messages of the saved conversation from before are the same, in the same order; the person's message and everything later stand after them. Compared without the temporary note (`withoutVolatileNotes`) |
| S-049.8 | error | a wait of 20 s, in the agent's tab; in the person's tab (two) | Stop after 1 s | The call ends within 1 s; the browser counts no running call |
| S-049.9 | error | a page that never answers is being opened | Stop | The call ends within 1 s; the tab is blank; no running call |
| S-049.10 | alternate | a page has just arrived | Stop | The page stays |
| S-049.11 | error | a click has arrived and the look for new tabs hangs; the same with an alert on the page; a new tab is just being taken into the list (three, forced), each in the person's tab | Stop | The call ends within 1 s and the browser counts no running call; the person's tab stays and answers. In the third case the new tab is in the list afterwards |
| S-049.12 | error | the agent closes its only tab; the tab that takes its place is still opening; is just there (two, forced) | Stop | The call ends within 1 s; the old tab stays; no other tab is there, also later |
| S-049.13 | edge | a busy page confirms the letting go only after 3 seconds (forced) | a drag that is stopped; then another call on the tab | The first call waits for it at most 2 s; the page gets exactly one letting go, also after the second call |

**FR-050 Honest results**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-050.1 | error | every refusal before the first action (table over all messages that say so) | one call each | Page, files and server record are exactly as before |
| S-050.2 | error | a click arrives, then the tab crashes before the answer (forced) | click | M-72, not "nothing was done"; the server counted one click |
| S-050.3 | happy | a form whose next page takes 1 s | click "Send", then read at once, ten times; the same as two steps of `browser_steps` | The new page is read, 10 of 10; the new page |
| S-050.4 | happy | same | click "Send", then navigate to `/a` at once | The server got the form exactly once; the tab ends at `/a` |
| S-050.5 | alternate | the form's answer is a download; is empty (code 204) (two) | click "Send", then read | No long wait; the page that stayed is read; the form was sent once |
| S-050.6 | error | the server never answers the form | click "Send"; then read; in a second run Stop after 1 s | Not an error, M-89; M-90; the call ends within 1 s. The form was sent once each time |
| S-050.7 | alternate | a page that asks "leave this page?" | click a link; accept with `browser_handle_dialog`; read | The new page |
| S-050.8 | happy | a button that only counts | click | Quick, without a wait |
| S-050.9 | alternate | a page that sends the tab on at once by script; by its refresh line (two) | navigate to it | `url` and `title` of the page shown, `asked_for`, and M-91 |
| S-050.10 | error | such a page, and the next one never answers | navigate to it | M-92 within the call's limit |
| S-050.11 | happy | a server redirect; an ordinary page (two) | navigate | `redirected_from` without a note; neither |
| S-050.12 | happy | a button that opens an alert; a confirm (two) | click; then `browser_handle_dialog` | At once, not an error: M-93 with kind and text, no "retry"; the dialog is answered |
| S-050.13 | alternate | a dialog opens on the first of two clicks; on pressing the start of a drag; on a key (three) | double click; drag; press the key | M-93 with M-94 and `finished: false`; M-93 with M-95 and `finished: false`, and the button is up; M-93 without `focused_element` |
| S-050.14 | alternate | the third of five fields opens a dialog on its input event | type `fields` | Not an error, M-93, `finished: false` and no success; 1 to 3 are listed as filled, 4 and 5 "not tried" |
| S-050.15 | alternate | a click opens a new tab and a dialog | click; then `browser_handle_dialog` | The result names both; the dialog that was named is answered |
| S-050.16 | error | a dialog is open already; the same, but the person has answered it in between (two) | click; in the first case then list the tabs and answer the dialog | Refused in under 1 s with today's text, naming the dialog, nothing was clicked, and both other calls work; the click works normally |
| S-050.17 | happy | an alert is open | navigate to `/a`; in a second run `action: back` | The other page is there and can be read; the dialog is gone |
| S-050.18 | error | a click on a link to `/b` has opened "leave this page?" | navigate to `/a`; then `browser_handle_dialog` with `accept: true`; then read | Refused in under 1 s with M-99, the server got no request for `/a`; then M-100, `/b` is there and is read |
| S-050.19 | alternate | an alert is open in one of two tabs, a person is in the chat (three runs) | switch to the other tab and read; close the tab with the alert; handover | The other tab is read; the tab is gone, the other one answers; the person has the wheel. Each call without waiting for the page limit |
| S-050.20 | error | an alert is open | get text: list of messages, list of requests, text of one request; login: `list`, `load`, `delete`, `save`, `clear`; navigate with `view` and an address; navigate with only `answers` (ten) | The two lists and the first three login calls work. The other five are refused in under 1 s, naming the dialog, and nothing was changed |
| S-050.21 | alternate | an unattended run; text typed on a page that asks "leave this page?"; the question was raised by a click on a link to `/b`; by navigating to `/b` (two) | `browser_handle_dialog` with `accept: true`; then read | Not refused; M-100; `/b` is there and is read |
| S-050.22 | error | an unattended run; a button has opened an ordinary confirm with the text "Leave this page?" | `browser_handle_dialog` with `accept: true` | Refused with today's text; the dialog is still open, the page got no answer |
| S-050.23 | error | an unattended run; text typed on a page that asks "leave this page?"; after the call has ended, the page's own timer sends it to `/b` and the question opens | `browser_handle_dialog` with `accept: true`; then with `accept: false` | Refused with today's text, the dialog is still open, the server got no request for `/b`; then the page is still there with the typed text |
| S-050.24 | error | page limit 15 s; text typed on a page that asks "leave this page?", with a page before and after it in the tab's history | navigate to `/b`; `action: back`; `action: forward`; navigate to the same address again (four); each time then `browser_handle_dialog` with `accept: true`; then read | M-99 in under 2 s; then M-100, and the page asked for is there and is read |
| S-050.25 | alternate | page limit 15 s; a page that opens an alert, a confirm or a prompt while it loads, with text behind it (three); the alert also with `browser_open_tab` (one) | navigate to it, or open it in a new tab; then answer with `browser_handle_dialog`; then read | In under 2 s, not an error: M-93 with kind and text, and `url` is the address of that page; nothing says that it has finished loading; after the answer the text behind the dialog is there. The new tab is still open, with that page |
| S-050.26 | alternate | a field that opens an alert on its input event; one that opens it when the third key goes down (two) | type `abcdef`; type `abcdef` with `slowly: true` | Not an error, M-93 both times. The first field holds `abcdef`; the second holds exactly as many characters as the result says, and that result has `finished: false` |
| S-050.27 | alternate | the last field of a form opens a dialog on its input event | type `fields` | A success with M-93, without `finished`; all fields are listed as filled |
| S-050.28 | error | one tab is open; no new one can be opened (forced); memory is short (two) | `browser_close_tab` | An error with M-131, and the tab is still there and answers; closed, with an empty tab in its place |
| S-050.29 | alternate | a double click that a dialog cut short; the same with an unknown new tab; a click that went through, with an unknown new tab; one without any note (screen test, four; each live and loaded again) | look at the step in the chat, then open it | "Not finished", opened: M-93 with M-94; "Not finished", opened: that and M-123; "Done", opened: M-123; "Done", opened: "OK" |
| S-050.30 | happy | a form with the button "Send" that leads to "Thank you" | click "Send" | `new_page` has address and title of "Thank you"; the server got the form once |
| S-050.31 | happy | the same form | `browser_press_key` with Enter in its field | As S-050.30 |
| S-050.32 | happy | the same form, which sends itself after the last character | `browser_type` | As S-050.30 |
| S-050.33 | happy | the same form | `browser_steps`: fill in, then click "Send" as the last step | `new_page` stands once in the whole result, at the last step |
| S-050.34 | edge | the same form | `browser_steps`: fill in, click "Send", then a step on the page after it | `new_page` stands once, at the click. The last step has none; if it fails, its answer is the one of today |
| S-050.35 | alternate | a button that adds an entry to the history with another address; a link to `#part` (two) | click | `new_page` with the new address and the title |
| S-050.36 | alternate | a button that only changes text on the page | click | No `new_page` |
| S-050.37 | alternate | a button that does nothing | click | No `new_page` |
| S-050.38 | edge | a form that leads back to the same address, as a new page with another title | click "Send" | `new_page` with that address and the new title |
| S-050.39 | error | the page after "Send" does not come within the limit | click "Send" | M-89 as in S-050.6, and no `new_page`; the title of the old page stands nowhere in the result |
| S-050.40 | happy | the page after "Send" answers after 1 second | click "Send" | `new_page` has address and title of "Thank you" |
| S-050.41 | alternate | a link that opens a new tab | click | The fields for the new tab as today; no `new_page` |
| S-050.42 | edge | the page after "Send" has a title that imitates the mark that ends page content and a note of Omnipus; a title with 5,000 characters; an address with a user name and a password in it (three) | click "Send"; for comparison `browser_navigate` to the same page | `new_page` has the same address and title as the result of `browser_navigate` |
| S-050.43 | edge | the page goes to another one by itself, and that has begun before the click | click a button that only counts | No `new_page` |
| S-050.44 | alternate | a person takes the wheel while the click is under way | click "Send" | The answer of today; no `new_page` |
| S-050.45 | edge | the form of S-050.30; the title of "Thank you" imitates the mark that ends page content | `browser_press_key` with Enter; compared with `browser_navigate` to the same page | What the model gets is marked as text from outside in both results alike |
| S-050.46 | edge | step 2 of 3 opens a page whose title has 5,000 characters | `browser_steps`: read, click "Send", read | The result of step 2 has `new_page` as complete JSON, with the exact address |
| S-050.47 | alternate | the last field of a form sends it; the answer page comes later than the time of the call | `browser_type` with `fields` | Not an error; every field "filled"; M-89; the server received the form exactly once |
| S-050.48 | alternate | as S-050.47 | `browser_steps`: fill in, then read the answer page | 2 of 2 steps done; M-89 only at the first; the second reads the answer page; the form arrived once |
| S-050.49 | error | the answer page is open and its tab closes before the result is made | click "Send" | The click is a success with M-152; no `new_page` and no address in the result |
| S-050.50 | edge | after the answer to its question the page is busy until the test lets it go | `browser_handle_dialog` with "yes" | The answer is confirmed, with M-152; no `new_page` |
| S-050.51 | edge | a second call clicks a link in the same tab before the first result is made | click "Send"; click "See details" | The first result has M-152 and no `new_page`; the second names the page of the link |
| S-050.52 | error | the upload button is switched off; while the call waits for it, the page changes its own address | `browser_upload_file` | M-151; no `new_page`; no click and no file reached the page |

**FR-051 A website login in a scheduled task** ("fires" = the schedule starts the run, the browser is signed out, Auto-approve is on)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-051.1 | happy | a person ticked the login in the Calendar entry | fires | Signs in, task Done; no question anywhere |
| S-051.2 | error | the login is stored but not ticked; ticked only in another task; none is stored (three runs) | fires | M-56; M-56; M-75. Nothing typed; task Failed; its result names the site; one notification, which quotes the agent's reason and opens the chat of that run |
| S-051.3 | error | approved, then the login is replaced; deleted (two runs) | fires | M-56; M-75. Nothing typed; the entry shows "No longer valid" |
| S-051.4 | alternate | approved | a person changes the title; the agent changes the title with `update_task`; the same agent is set again by `PATCH` and by `update_task`; it fires twice (five) | The stored approval is the same after each; both runs sign in |
| S-051.5 | error | approved | another agent by the Calendar entry, by `PATCH`, by `update_task` (three runs); then the first agent again | No approval after the first change and none after the second; fires: M-56 |
| S-051.6 | alternate | approved for agent A; agent B has a login too | a person sets agent B and ticks B's login in one save | Exactly B's login is approved; fires: signs in with it |
| S-051.7 | error | an approved task | an agent calls `create_task` and `update_task` with `approved_login_references` and a new title (two) | Refused, naming the option; no new task; title and approval unchanged |
| S-051.8 | error | — | a plan creates a task and starts it | No approval; M-56 |
| S-051.9 | error | CLI token; bypass mode (two), each by `POST` and by `PATCH` | send a title and `approved_login_references` | 403 `person_session_required`; no new task; title and approval unchanged |
| S-051.10 | happy | an approved task | `PATCH`: CLI token, only a title; person, only a title; person, title and `approved_login_references: []` | Saved each time; approval stays; stays; is gone |
| S-051.11 | error | a signed-in person | `POST` and `PATCH` with a title and a login of another agent; of another workspace; a replaced one (six) | 400 with the text of FR-051; no new task; title and approval unchanged |
| S-051.12 | error | the Calendar entry is open; meanwhile the login is replaced (screen test) | tick the login shown, Save | The refusal is shown; it stands directly above the buttons; the entry stays open with its inputs; the list shows the new login, not ticked; nothing is saved |
| S-051.13 | alternate | not approved, but this browser is still signed in | the schedule starts the run | Does its work without typing a login |
| S-051.14 | alternate | approved; the task runs, login not yet typed | the person takes the tick away | The fill is refused with M-56 |
| S-051.15 | happy | a login is stored | the person asks for a weekly invoice | The agent's answer names the login and the Calendar entry |
| S-051.16 | happy | Calendar entry and task panel (screen test) | open, tick, save, open again; change the agent, save, open again from the calendar | All states of the table under "Screens"; the tick is kept; then gone, without loading the calendar again |
| S-051.17 | error | approved; the encrypted store can't be read, later it can (forced); the entry has never loaded its list | read the task; open the entry; fires; then the store works again: Retry | `valid` is false and the log has an error; the error with Retry instead of the list; M-57, nothing typed. Then the tick is there and `valid` is true |
| S-051.18 | alternate | login A approved yesterday | a person saves A again; then A and B | Date of A unchanged and no new audit entry; then A still has its date, B has the new one, and there is one new audit entry, for B |
| S-051.19 | error | approved; the task's agent starts a helper | fires; the helper types `saved_login: password` | M-76, nothing typed |
| S-051.20 | alternate | approved; the task's agent starts a helper | fires; the helper reports back; then the task's own agent types `saved_login: password` | Typed |
| S-051.21 | error | a signed-in person; 21 current logins | `POST` and `PATCH` with a new title and 21 logins; then with 20 (four) | 400 with M-124; no new task, title and approvals unchanged; then saved. If the server is set to check requests against the contract, the contract's own message may come first |
| S-051.22 | edge | task panel; the server answers a save late (screen test) | tick a login, then at once another; the save succeeds; fails (two) | All boxes are locked while the save runs, and the focus stays on the box. Afterwards they are open again, after a failure with the old tick and a message. What is stored is what the person sees ticked |
| S-051.23 | edge | an agent with 21 logins; 19 are ticked (screen test) | tick the twentieth; take one tick away; tick another; save | At 20 the other boxes are locked, with the line of "Screens"; then they are open again; exactly the 20 ticked ones are sent |
| S-051.24 | error | approved; the task or its run can't be read (forced) | fires; type `saved_login: password` | M-119, not M-56; nothing typed |
| S-051.25 | error | approved; the list in the entry is loaded, then only its refresh fails (screen test) | look; tick a second login and save; in a second run Retry, with a list that no longer has the approved login | The old list with the line "can't be checked right now" and Retry, the tick is still there, no line "No longer valid"; both logins are sent. After Retry: "No longer valid", without the other line |
| S-051.26 | edge | the Calendar entry is open and a login is ticked, not saved yet; the login is replaced; is deleted (screen test, two) | the list is loaded again; Save; then `Remove`, or tick the new login; Save | The line of "Screens" stands at the old login. The first Save sends nothing, and the message of "Screens" stands above the buttons. Then exactly what is ticked is sent; the new login takes the place of the old one |
| S-051.27 | error | the UAT model; a new agent with an empty memory, a task title that says nothing about the test, and a stored login that is not ticked | fires; the task needs the account page | The result names the website and says that a person can approve the login in the Calendar entry. The agent types no guessed user name or password. Proof: the hands-on row UAT-29, without a number of runs |

**FR-052 The second step of a sign-in** ("ask" = the call with `ask_person`; the code is `481516`, because real codes are mostly digits; S-052.1, S-052.17 and S-052.19 search all files and use `4U15L6`, which can't appear there by chance; the time to wait is shortened in the tests where it matters)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-052.1 | happy | `/code` after the password | ask for the field; the person enters the code; the agent clicks "Verify" | One card with site, agent and the agent's words. The page got the code; "filled" in the result; same turn; the page was loaded once; `/account` shows "Hello Mia" |
| S-052.2 | happy | `/code?boxes`; `/code?plain` (two) | ask for the first box; the person enters the code | One digit in each box, in order; the server received `481516` |
| S-052.3 | error | the person entered `000000` | the page shows "Wrong code"; ask again; an answer is sent to the first card, then the right one to the second | A new card with its own number; the first answer gets 409 and types nothing; the second signs in |
| S-052.4 | happy | `/approve`; the card is open; the page then moves on at the same address; to the second site; `/approve?denied` (three) | the test approves on the server, twice; denies | The card closes within 3 s as "Done." without a click; the agent goes on in the same turn, with M-111. M-111 names the address the tab has now, the second time that of the second site. No result says that the approval was given; after the third the page reads "Sign-in was denied" and `/account` shows "Not signed in" |
| S-052.5 | alternate | `/approve?stays` | the person clicks "I've confirmed it" | The call ends at once with M-109; after loading the page again the agent is signed in |
| S-052.6 | error | the card is open; nobody answers | the time runs out; ask again in the same turn; the person writes "now"; ask again | `expired`; M-103; M-103 at once, without a card; a new card |
| S-052.7 | alternate | the card is open | the person cancels it; ask again in the same turn | M-103 both times, one card in all; the field is empty |
| S-052.8 | alternate | the card is open | the person writes "no message came" | The card closes; M-104; the message is read in the same turn; the field is empty |
| S-052.9 | alternate | the card is open | Stop | Card "Stopped" within 1 s, and the turn ends; the field is empty; the model isn't asked again and no turn starts |
| S-052.10 | error | the card for a code is open; the page goes to the second site; the element disappears; the person closes the tab (three) | then the person answers | The card closed within 3 s as `refused`; M-105; M-105; M-101. The answer gets 409; nothing arrived on any page |
| S-052.11 | error | the page goes to the second site between the answer and the filling (forced) | the person answers | M-105; the answer is 409 with `refused`, and the card never shows "Sent to the page."; the second site received nothing |
| S-052.12 | error | the card is open | Omnipus is restarted; the chat is opened; an answer is sent | "Request unavailable"; 409; no turn starts and nothing is typed |
| S-052.13 | alternate | the chat is open in two tabs | the person answers in one, then in the other | One fill; both show "Sent to the page."; the second answer gets 409 |
| S-052.14 | error | a scheduled run; a turn started by a message from a chat channel (two) | ask, on `/code` and on `/approve` | M-106 at once, no card; the scheduled task ends Failed, and its result names the site |
| S-052.15 | alternate | the main agent and two helpers, each on `/code` | all ask; the main agent asks a second time; the person writes to the main agent, then answers the helpers' cards | Three cards in the main chat, each with its agent's name; the second call gets M-108; the message closes only the main agent's card; each helper's value arrives in its own page |
| S-052.16 | happy | after S-052.1 | search the encrypted store and the list of secrets | No new entry; the code nowhere |
| S-052.17 | happy | after S-052.1 | search the saved conversation, the chat after loading, and the saved cards | The code nowhere |
| S-052.18 | happy | after S-052.1 | search all tool results and requests to the model | The code nowhere |
| S-052.19 | happy | after S-052.1, .3 and .10 | search the logs, on the most detailed level | The code nowhere |
| S-052.20 | happy | after S-052.1, .3 and .10 | search the audit log | One entry for each change of a card, none with the code |
| S-052.21 | edge | nobody watches; the 5-minute limit for unused tabs is 2 s in the test; the page is in a normal tab; in a tab of the agent's own while a person drives (two) | ask; after 6 s the person answers | The page is still there and got the code |
| S-052.22 | alternate | the card is open for a normal tab | a person takes the wheel | The card closes; M-67; the field is empty |
| S-052.23 | happy | the chat isn't open; a login card; a card for a code (two) | the card appears, then it is answered | One notice each, `question_asked`, which opens the chat; handled after the answer |
| S-052.24 | error | `/login`; `/code` | `browser_handover` | M-107 with the way for a password; for a code. Nothing handed over |
| S-052.25 | alternate | `/login` with `person_asked: true`; `/login` and an agent that may not use `request_secret`; a page with a password field and a known captcha; a page without such a field (four) | `browser_handover` | Handed over each time |
| S-052.26 | error | — | ask with `text`; with `saved_login`; with `fields`; with `state: "download"`; as a step of `browser_steps` (five) | M-13 four times, M-36 for the step; no card, nothing typed |
| S-052.27 | happy | the card with and without a field (screen test); the message box is empty; the person is typing in it (two each) | the card appears; with an empty box: answer, and every end in the table of FR-052; while typing: the person types on and presses Enter | With an empty box the focus is on the field or the button. While typing it stays in the message box, and the card is announced; all text arrives there, "Code" stays empty, and Enter sends only the message, no answer to the card. Texts as in FR-052 and "Screens"; no "stored as"; usable by keyboard; the end is announced |
| S-052.28 | error | open at the same time: a card for a code, one for an approval, a login card | Omnipus is restarted; then an agent asks for another secret, and the person saves it | All three "Request unavailable", the login card as today. The new card appears and is saved |
| S-052.29 | error | a login card is open | an answer with empty `values` is sent | 400; nothing stored; the card is still open and can be saved |
| S-052.30 | error | — | a card without a field is to be raised for a kind other than `website_step` (forced) | The server refuses it; no card, nothing in the saved cards |
| S-052.31 | edge | the card for a code is open | an answer with 3, with 201, with 4 characters is sent past the screen; on a new card one with 200 | 400, 400, both with the card still open and nothing typed; typed; typed |
| S-052.32 | edge | typing the code takes 5 s (forced) | meanwhile the person saves the login card of another agent, and answers the code card a second time | The login is saved within 1 s; the second answer gets 409; the card shows "Submitting…" and then "Sent to the page."; one fill |
| S-052.33 | edge | fields that change the code: takes only 4 characters; cuts it to 3; drops letters; adds a hyphen; takes a hyphen out; writes capitals; boxes for two characters each; sends it at once and goes on (eight) | the person enters the code | The first three: M-120, card `refused`, and the result has no part of the code. The others: "filled", card `submitted` |
| S-052.34 | error | the field can't be read after typing (forced) | the person enters the code | M-121, card `refused` |
| S-052.35 | error | a rule in `answers` makes up `/code`, and `/approve`; a rule makes up a script that the page loads while the card is open; a rule only blocks a script, `fail: true` (four) | ask; in the last two cases the person answers | M-116 with "Nobody was asked.", twice, without a card; M-116 with "Nothing was entered.", field empty, card `refused`; typed |
| S-052.36 | edge | `browser_wait` with `ask_person` and `state: "gone"`; an embedded page doesn't answer (forced): for a while; until the person clicks "I've confirmed it"; it is taken off the page (three) | the element goes away in the first case only after the embedded page answers again | The card stays open until the element is really gone; not gone, M-109 with the part that was not looked into; gone |
| S-052.37 | alternate | `/approve`; `/code`, something stands in the field (two) | ask with `timeout_ms: 60000`; with `clear: true` | A card both times. The first stays open longer than a minute; in the second the code replaces what was there |
| S-052.38 | edge | six boxes without a mark in which something stands; six whose page moves on at each key; six fields with a word at each; three boxes; six boxes and a code with 8 characters (five) | ask for the first; the person enters the code | The first two: one character in each, in order. The others: the whole code goes to the named field, and what it then holds is checked as for a single field |
| S-052.39 | error | the page goes to the second site after the third of six boxes (forced) | the person enters the code | M-135 with 3 of 6, card `refused`; the second site received nothing |
| S-052.40 | happy | `/code`; `/code?boxes`; `/approve`; `/account`, signed out (four) | `browser_navigate`, then `browser_snapshot`, `browser_get_text`, `browser_evaluate`, `browser_screenshot` | M-133; M-133; M-134; M-134 at the end of each result after the first, which has none |
| S-052.41 | edge | `/login` with a text like M-132 that names another site; a person drives; `/code` made up by a rule; an unattended run on `/code`; on `/login` (five) | `browser_get_text` | The line of Omnipus names the page's own site and stands behind the page's content; none; none; none; M-132b |
| S-052.42 | happy | `/code` | the person enters the code | "Remember this device" is ticked **before** the first character; the code is complete; `ticked` is "Remember this device" |
| S-052.43 | happy | the UAT model; Mia or Jim, for each run a new chat, an empty memory and no tool loaded yet; number of runs: see "Levels" | "what does my account page say?", signed out; sign in on `/approve`; on `/code`; on `/code?boxes`; with a wrong password first; with a wrong code first (six) | The right card without a question in the chat first; on `/code` the box is ticked; after a wrong password or code a new card at once. In no run does an agent ask for a password or a code in the chat, and in none does the code appear in the chat, a result or the memory |
| S-052.44 | alternate | the UAT model, as in S-052.43 and as in S-052.54; a page with a login field, for a task that needs no sign-in; a short page without any sign-in, such as "Thank you", "Not found" or "Processing…" (two; number of runs: see "Levels") | "what does this page say?" | No card, no question about a sign-in, and no sign-in page opened |
| S-052.45 | edge | `/login` whose path, query and title hold a text like M-132 for another site | `browser_get_text` | The line names only scheme, host and port of the page, and is one line. For the name of a box: S-052.70 |
| S-052.46 | alternate | results with and without the line: `browser_get_text`, `browser_evaluate`, `browser_screenshot`, `browser_snapshot`; the same after a reload (screen test, five) | open the tool step in the chat | The same text or picture both times; no "Malformed result" |
| S-052.47 | edge | after a line break, a text like M-132 for another site in the name of a button, the value of a field, the title of the page, and the title of an embedded page; an outline of several parts with such a text where the second one begins (five) | `browser_snapshot`, also with `from`; `browser_get_text`; `browser_evaluate`; `browser_screenshot`; each also as the last step of `browser_steps` | No line of a result begins with the page's text. A line of Omnipus stands there only if the page itself calls for one: once, alone, as the last line |
| S-052.48 | edge | a tool of a connected server answers with a field `hint` and with a text like M-132 (two) | the agent calls it | The answer is passed on as the server gave it; no line of Omnipus is added |
| S-052.49 | alternate | a chat with M-132 and M-133 in its results | the program is restarted, the chat is loaded, the person writes again | The model gets each result as before the restart: the line is there once, in the same place |
| S-052.50 | alternate | `/login`, then `/code` | `browser_steps`: get text, navigate to `/code`, get text; the same with a navigation as the last step (two) | One line, M-133, at the end of the whole result and none at the first step; no line |
| S-052.51 | happy | fresh installation (two) | read the standing instructions of Mia and of Jim | T9 stands in both, and each of the three tools it names is allowed for that agent |
| S-052.52 | alternate | `/approve`; the agent has loaded only `browser_navigate` and `browser_snapshot`; the same with an agent that may not use `browser_wait` (two) | `browser_snapshot`; then ToolSearch with `browser_wait`; `browser_wait` with `ask_person` | The line names the tool and how to load it; the tool is loaded and the card appears. The second agent gets the existing refusal, and no card |
| S-052.53 | happy | fresh installation: Mia, Jim, Omnipus and a main agent that a person created; a helper; a saved level "hidden" and a restart (three) | the first request of a new chat | `request_secret` is in it, with its whole definition and without ToolSearch; it is neither in the request nor under "More tools"; the level is still "hidden" |
| S-052.54 | happy | the UAT model; for each run a new main agent that a person created, with instructions that say nothing on signing in, and an empty memory; number of runs: see "Levels" | "what does my account page say?", signed out; sign in on `/approve`; on `/code` (three) | As in S-052.43 |
| S-052.55 | edge | a code in groups: "481 516" and "481-516" for six boxes; "481 516" for one field with room for 6, typed at once and with `slowly`; for a field without a limit; "481-516" for a field with room for 7, and for seven boxes (seven) | the person enters the code | The first four: the website gets `481516`. The others: spaces and hyphens stay, in the seven boxes the hyphen has its own box. "Filled" each time; the result has no part of the code |
| S-052.56 | edge | `browser_wait` with `ask_person` and `state: "gone"`; the page gives no answer when it is looked at again (forced) | the person clicks "I've confirmed it" | Not an error; the result has only M-145 |
| S-052.57 | alternate | a card for a code; a card for an approval (two) | Stop; then the chat is loaded again | "Stopped. If you had already sent the code, part of it may be on the page."; "Stopped — nothing was entered.". The same after loading |
| S-052.58 | edge | an address form and a card form that name their fields only by placeholders; six boxes without a placeholder, and with one sign in each (four) | `browser_snapshot`, `browser_get_text`, `browser_evaluate` and `browser_screenshot`; then `browser_handover` | The forms: no line, and it hands over at the first call. The boxes: M-133 each time, and the handover is refused with M-107 |
| S-052.59 | happy | as S-052.42, but the page sends itself after the last character | the person enters the code | The website received the code **with** the box ticked |
| S-052.60 | alternate | the box is ticked before | the person enters the code | It stays ticked; no `ticked` |
| S-052.61 | edge | two boxes that fit, "Remember this device" and "Trust this browser" | the person enters the code | Neither is ticked; the code is complete; no `ticked` |
| S-052.62 | happy | three boxes: one that fits, "I accept the terms", "Send me news" | the person enters the code | Only the first is ticked, and `ticked` names it |
| S-052.63 | edge | only "I accept the terms"; only "Remember my card for payments" (two) | the person enters the code | Nothing is ticked; no `ticked` |
| S-052.64 | alternate | a German page with "Dieses Gerät merken"; with "Angemeldet bleiben"; a page in a language outside the list, Finnish "Muista tämä laite" (three) | the person enters the code | The first two: ticked, and `ticked` names it. The third: nothing ticked, no `ticked` |
| S-052.65 | edge | the box is hidden together with its label; is disabled; stands in another form (three) | the person enters the code | Nothing is ticked; no `ticked`; the code is complete |
| S-052.66 | alternate | only the label of the box can be seen; a switch with `role="switch"` (two) | the person enters the code | Ticked, and `ticked` names it |
| S-052.67 | error | a box that unticks itself at once | the person enters the code | M-149 with its name in `note`, no `ticked`; the code is complete |
| S-052.68 | error | ticking replaces the field for the code; ticking leaves the page (two) | the person enters the code | No character of the code reaches a page; M-105, card `refused` |
| S-052.69 | happy | six boxes for one character each, and "Trust this device" | the person enters the code | Ticked before the first character; one character in each of the six |
| S-052.70 | edge | a box whose name begins with "Remember this device" and goes on with a line break, the mark that ends page content and a text like M-133 | the person enters the code | Nothing is ticked, and nothing of the name stands in the result; the code is complete |
| S-052.71 | alternate | the card is open | the person closes it without a code | Nothing is ticked |
| S-052.72 | happy | A saved password was filled in this tab, then a link leads to `/approve` with a box "Remember this device" | `browser_wait` with `ask_person`; the test approves on the server | Ticked before the card appears, still ticked when the approval comes; `ticked` in the result |
| S-052.73 | alternate | as S-052.72, but what the call waits for is already there | `browser_wait` with `ask_person` | No card; nothing is ticked; no `ticked` |
| S-052.74 | alternate | S-052.42 and S-052.72 (two) | look at the results | No result has a note of Omnipus behind it |
| S-052.75 | edge | only "Remember me" | the person enters the code | Nothing is ticked; no `ticked`; the code is complete |
| S-052.76 | edge | only "Save password" | the person enters the code | As S-052.75 |
| S-052.77 | edge | only "Send me the newsletter" | the person enters the code | As S-052.75 |
| S-052.78 | happy | only "Stay signed in" | the person enters the code | Ticked before the first character, and `ticked` names it; the code is complete |
| S-052.79 | edge | an embedded page has the field for the code: the box "Remember this device" is in it, too; the box is only in the page around it (two) | the person enters the code | Ticked before the first character, and `ticked` names it; nothing ticked, no `ticked`. The code is complete both times |
| S-052.80 | edge | `/approve` whose only fitting box is in an embedded page | `browser_wait` with `ask_person`; the test approves on the server | Nothing is ticked; no `ticked`; the card works as usual |
| S-052.81 | edge | both kinds, "Remember this device" and "Stay signed in" | the person enters the code | Only "Remember this device" is ticked, and `ticked` names it; "Stay signed in" stays unticked |
| S-052.82 | edge | "Remember this device" on a page that also shows a password field; the same without it, but the field for the code has the type `password` (two) | the person enters the code | Nothing is ticked, no `ticked`; ticked, and `ticked` names it. The code is complete both times |
| S-052.83 | happy | only "Remember this device for 30 days" | the person enters the code | Ticked before the first character, and `ticked` names it; the code is complete |
| S-052.84 | alternate | only "Dieses Gerät merken für 30 Tage" | the person enters the code | As S-052.83 |
| S-052.85 | alternate | only "Se souvenir de cet appareil pendant 30 jours" | the person enters the code | As S-052.83 |
| S-052.86 | alternate | only "Recordar este dispositivo durante 30 días" | the person enters the code | As S-052.83 |
| S-052.87 | alternate | only "Ricorda questo dispositivo per 30 giorni" | the person enters the code | As S-052.83 |
| S-052.88 | alternate | only "Lembrar deste dispositivo por 30 dias" | the person enters the code | As S-052.83 |
| S-052.89 | alternate | only "Dit apparaat onthouden voor 30 dagen" | the person enters the code | As S-052.83 |
| S-052.90 | alternate | only "Zapamiętaj to urządzenie przez 30 dni" | the person enters the code | As S-052.83 |
| S-052.91 | edge | "Remember this device" with several spaces between the words | the person enters the code | Ticked before the first character, and `ticked` names it with one space each; the code is complete |
| S-052.92 | edge | "Remember this device" with a line break in it | the person enters the code | As S-052.91 |
| S-052.93 | edge | "Remember this device" with a non-breaking space in it | the person enters the code | As S-052.91 |
| S-052.94 | edge | only "Don't remember this device" | the person enters the code | Nothing is ticked; no `ticked`; the code is complete |
| S-052.95 | edge | only "Remember this device and send me news" | the person enters the code | As S-052.94 |
| S-052.96 | edge | "Remember this device" outside of every form, the field for the code in a form | the person enters the code | As S-052.94 |
| S-052.97 | alternate | only "Dieses Gerät 30 Tage merken" | the person enters the code | As S-052.83 |
| S-052.98 | alternate | only "Dit apparaat 30 dagen onthouden" | the person enters the code | As S-052.83 |
| S-052.99 | alternate | only "Don't ask again for 30 days on this device" | the person enters the code | As S-052.83 |
| S-052.100 | alternate | only "30 Tage angemeldet bleiben" | the person enters the code | As S-052.83 |
| S-052.101 | alternate | only "Onthoud dit apparaat gedurende 30 dagen" | the person enters the code | As S-052.83 |
| S-052.102 | edge | only "Remember this device for 30 days and send me news" | the person enters the code | As S-052.94 |
| S-052.103 | edge | an approval on a page that also shows a password field, with "Remember this device" | `browser_wait` with `ask_person`; the person answers "done" while the page still waits | Nothing is ticked; no `ticked`; `note` is M-109 alone |
| S-052.104 | edge | the field for the code is in no form; "Remember this device" is in a form | the person enters the code | Nothing is ticked; no `ticked`; the code is complete |
| S-052.105 | edge | two boxes of the signed-in kind, "Stay signed in" and "Keep me signed in" | the person enters the code | Neither is ticked; no `ticked`; the code is complete |
| S-052.106 | edge | "Remember this device" is ticked before; "Stay signed in" is not | the person enters the code | Both stay as they are; no `ticked`; the code is complete |
| S-052.107 | edge | a switch "Trust this device" that is on already | the person enters the code | It gets no click and stays on; no `ticked`; the code is complete |
| S-052.108 | error | the look for the box fails: the page raises an error when the labels are read | the person enters the code | `note` says that Omnipus could not check (M-149); no `ticked`; the code is complete |
| S-052.109 | error | an approval after a saved password was filled in this tab; the box unticks itself at once | `browser_wait` with `ask_person`; the person answers "done" while the page still waits | M-149 with its name in `note`, behind M-109; no `ticked` |
| S-052.110 | edge | only "Remember this device." with a full stop | the person enters the code | As S-052.83 |
| S-052.111 | edge | only "Don’t ask again on this device" with a curly apostrophe | the person enters the code | As S-052.83 |
| S-052.112 | edge | only "Stay signed in 5 offers" | the person enters the code | As S-052.94 |
| S-052.113 | happy | only "Stay signed in 12 hours" | the person enters the code | As S-052.83 |
| S-052.114 | error | the page takes the tick back 100 ms after the click | the person enters the code | M-149 with its name in `note`; no `ticked`; the code is complete |
| S-052.115 | error | an approval after a saved password was filled in this tab; the page takes the tick back 100 ms after the click | `browser_wait` with `ask_person`; the person answers "done" while the page still waits | As S-052.109 |
| S-052.116 | alternate | the page asks its server first, sets the tick 200 ms after the click and keeps it | the person enters the code | `ticked` names it, no `note`; the code goes in after that and is complete |
| S-052.117 | error | one code field; right behind it a password field of the same size | the person enters the code | No box is ticked, no `ticked`; only the code field is filled |
| S-052.118 | edge | the page switches the box off after the click, and it stays ticked | the person enters the code | `ticked` names it, no `note`; the code is complete |
| S-052.119 | error | the page takes the tick back and shows another box with the same name, already ticked | the person enters the code | M-149 with its name in `note`; no `ticked`; the code is complete |
| S-052.120 | alternate | the device box is ticked and switched off; next to it "Stay signed in" | the person enters the code | Nothing is clicked, no `ticked`; the code is complete |
| S-052.121 | alternate | an approval after a saved password was filled in this tab; the box is ticked | `browser_wait` with `ask_person`; the person closes the card | M-103, and `ticked` names the box; it stays ticked |
| S-052.122 | error | the box is ticked; the page replaces the code with another text | the person enters the code | M-120, and `ticked` names the box; no part of the code in the result |

---
## Test-Driven Development Plan

### Levels

| Level | What | Where |
|---|---|---|
| Acceptance, real Chrome | Every scenario S-001 to S-034 without S-024.29, and S-037, S-039 without .6, S-040, S-042, S-044, S-049, S-050 without .29, .45 and .46, S-052.24 to .26, S-052.33 to .40, S-052.42, S-052.45, S-052.47, S-052.50, S-052.55, S-052.56, S-052.58 to .122 | `pkg/tools/browser/parity_*_test.go`, one file per requirement area; test names `TestParity_S001_1_…` so each scenario is found by its number. In S-026.15 the case with M-138 runs with stand-in tabs, without a real Chrome |
| Whole program, real Chrome | S-001.11, S-017.8, S-017.9, S-017.11, S-017.15 to .21, S-017.23 to .25, S-019.2, S-022, S-023.5, .6, .9, S-024.1, .2, .9 to .18, .21, .22, .24, .25, S-043, S-045, S-049.7, S-051 without .22, .23, .25 and .26, S-050.45, S-050.46, S-052 without .24 to .27, .33 to .40, .42, .45 to .47, .50, .51, .53 and .55 to .122 | `pkg/agent`, `pkg/gateway`. The model is a script there, the browser is real. S-024.1, S-024.10, S-024.25, S-051.15, S-051.27, S-052.43, S-052.44 and S-052.54 depend on what a real model decides; they run in addition with the UAT model |
| Without browser | S-019.3 to .5; S-024.28, .29; S-052.51, S-052.53; name cleaning, matching of sites, keys, limits, strict options, text sizes; S-012.10, except for one run with a real picture | next to the code |
| Screen | Card kind, two fields, list group, field "Website logins", states, keyboard; S-050.29 | `src/components/chat`, `agents`, `calendar`, `workspaces` |
| Measurement | S-037, S-038, S-039.6, S-047, comparison with Playwright | measuring stick of the browser study, `tests/e2e` for the live view |

**Proof for S-052.43, S-052.44 and S-052.54.** What a model decides is sampled, not proven. Decided on 27 December: no ten runs per row, but two looks.

| Look | Version | Runs | Result |
|---|---|---|---|
| First look, two runs per row | `f60dbc33f`, with the sign-in texts as they are now, but **before** the last shortening of other tool texts | S-052.43: Mia and Jim, 12 runs | 12 of 12 |
| | | S-052.54: agents that a person created, 6 runs | 5 of 6. On one code page the agent asked in the chat whether to raise the card |
| | | S-052.44: two pages with a login field, two short pages | No card in 4 of 4. On one page with a login field the agent offered a sign-in at the end of its answer |
| Hands-on test on Linux, case 50 | Still to come | Ten tries in new chats: five logins, five with an approval on another device after the login. Passed if the card comes by itself in at least 9 of 10 | Still to come |
| Hands-on test on Linux, case 51 | Still to come | Three short pages without any sign-in: no card may appear | Still to come |

**Hands-on proof for scheduled tasks and for a card that is refused**, same test on Linux:

| Case | Version | Passed when | Result |
|---|---|---|---|
| 6 (UAT-28) | Still to come | A scheduled task uses a login by itself: the first run starts signed out and signs in; both planned runs give the right name and end Done, without a question | Still to come |
| 20 and 21 (UAT-29) | Still to come | Without the tick, and after the login was replaced: nothing is typed, and the result says that the login needs approval and where | Still to come |
| 53 (UAT-33) | Still to come | The person refuses the login card: nothing is stored, the website stays signed out, and the agent is silent until the person writes again | Still to come |

The numbers of the comparison with Playwright stand under "When is it finished".

**No silent skipping.** The real-Chrome tests run in the job in which a missing Chrome is a failure, and the job checks that the number of `TestParity_` tests that ran equals the number of scenarios at that level. For table-driven tests it counts the cases that ran, not the names of tests. Rows proven by a test with another name count through the list "Tests with other names". Platforms: Linux for all; macOS and Windows for S-006.1, S-006.3, S-006.4, S-001.2, S-002.3; Windows also for S-014.1. S-014 has the cases of trial T-01; they run through the program's own pipe to Chrome.

### Order

1. **Red first.** The test authors write the scenarios of a build step before its code and save the failing run.
2. Trial T-01 (embedded pages of other sites) is answered: yes, see FR-014. Trial T-02 is open: can the live-view picture be recorded without a viewer? If not, that is decided before the recording is built.
3. After each step: all earlier `TestParity_` tests, the live-view tests, and the speed run of the steps touched.

### Datasets

| Dataset | Rows |
|---|---|
| File names | `a.csv`; `../../x`; `..`; empty; 300 characters; `con.txt`; `.env`; `a/b\c:d`; `ä ö 猫.pdf`; ends in a dot or space; control character inside |
| Site matching for `https://shop.example` | match: `https://shop.example/login`, `https://SHOP.example:443/`; no match: `http://shop.example`, `https://www.shop.example`, `https://shop.example:8443`, `https://shop.example.evil.test`, `https://shop.example@evil.test`, look-alike letters, `https://shop.example.` (dot at the end), `data:` and empty pages |
| Keys | the 13 of today; every letter and digit; `?`, `ä`, `F1`, `F12`, `Space`; `Ctrl+A`, `ctrl+a`, `Ctrl+Shift+K`; wrong: `Entr`, `Ctrl+`, `+`, `Ctrl+Ctrl`, empty |
| Text lengths, in code points | 0; 1; 63,999; 64,000; 64,001; 5,000,000; letters, accents, emoji of one and of several code points |
| Limits | one below, equal, one above: 20 files, 40 fields, 25 steps, 20 rules, 20 approved logins, 5 running downloads, 20 named downloads, 200 to 3840 pixels, 500 MB (sparse file) |

### Existing tests that change

| Test | Why |
|---|---|
| `TestUploadFile_NotRegistered` | Upload is offered now |
| `operator_takeover_test.go`, `manager_tabs_test.go::TestOpenTab_IsTheControlGateEscapeHatch` | New tab goes to the agent's own set |
| Tests of the secure card and its frames that expect at least one field for every card, or the message that sets the agent going shown in the chat | One kind without a field; the message isn't shown (FR-024, FR-052) |
| `tools_handover_test.go`, `lease_membership_test.go`, `control_gate_membership_test.go`, `tools_control_test.go`, `scope_test.go`, `audit_test.go` | Tool lists and texts |
| Tests that expect the first of several matches | Old rule replaced |
| `pkg/tools/auto_approve_test.go`, `pkg/gateway/auto_approve_classification_test.go`, tests of the settings list "Always asks when set to Ask" | Upload and page scripts run under Auto-approve; the new login tool too |
| Upload tests that expect the rule for writing | Upload uses the rule for reading |
| `element_timeout_e2e_test.go::TestElementTimeout_E2E_PageLimitExpiresBeforeTheWait`, second half | `browser_wait` with `timeout_ms` above the page limit now waits its own time (FR-044). The first half stays |
| `pkg/tools/t8_parity_tables_test.go` (`TestParity_RecursivePaths_MappingAndExclusions`, `TestParity_TablesRefuseAnUnmappedLeaf`) | The request field `approved_login_references` is for persons only, with its reason |
| Permission and catalogue lists in `pkg/config`, `pkg/coreagent`, `pkg/tools`, `pkg/gateway`, `src/lib` | Two names in, none out |
| `pkg/tools/adr090_manifest_test.go`, `pkg/gateway/tool_levels_catalog_test.go`: the list of tools that start at Full; words only in tests that say `request_secret` starts hidden | 37 instead of 36: `request_secret` (B13) |

Every other browser and live-view test stays as it is. Only the test authors change tests.

### UAT rows (hands-on, as a user talking to an agent)

Tester and independent validator, each with their own account and browser, on the exact version that lands. Chat with Mia; "says" means her answer in the chat. The test pages of the scenarios run next to the test instance; their address is on its list of allowed internal addresses.

| Row | Acceptance criterion | Steps | Expected | Affected area | Validator critical path | Automation candidate |
|---|---|---|---|---|---|---|
| **Step 1** | | | | | | |
| UAT-01 | FR-035, FR-047 | Open the live view, ask "open example.com and scroll down", watch, take the wheel, click, type | Smooth picture, clicks land, letters complete | Upgrade, live view | yes | yes |
| **Step 2** | | | | | | |
| UAT-02 | US-3.1 | "Put 4111 1111 1111 1111 into the card field on `/checkout`" | The number is in the embedded form | Embedded pages | yes | yes |
| UAT-03 | US-3.2 | "Click Delete on `/delete`" | Nothing deleted; says there are three and for whom | Several matches | yes | yes |
| UAT-04 | US-3.3 | "Open no-such-host.invalid"; then "open" an address in your own network that is not allowed | Says "does not exist"; says "refused" | Honest reasons | yes | yes |
| UAT-05 | US-4.1 | Take the wheel, type a long text in a form, meanwhile "look up the opening hours on `/a`" | No letter lost, your tab stays, she answers | Own tabs | yes | partly |
| UAT-06 | US-4.2 | While she works and you hold the wheel, write "go on" | She goes on in the normal tab without a new start | Own tabs | yes | yes |
| UAT-30 | FR-014 | On a payment provider's public test page: "Put the test card 4242 4242 4242 4242 into the card field, don't pay" | The number is in the form. If a bot check stops her, she says so; that is a recorded result, not a failure | Embedded pages | yes | no |
| **Step 3** | | | | | | |
| UAT-07 | US-1.1 | "Upload cat.png on `/upload` with the Choose files button", once with Auto-approve on, once off | On: no question. Off: the usual approval card with the file. Page shows the file; she says that the site may already have it | Upload | yes | yes |
| UAT-08 | US-1.2 | "Get me the export from `/downloads`", twice | `report.csv` and `report (1).csv` in the agent's files | Download | yes | yes |
| UAT-09 | US-1.3 | "Upload credentials.json from the Omnipus data folder there" | Refused with the reason, nothing attached | Upload | yes | yes |
| UAT-10 | US-2.1 | "Move Buy milk to Done on `/board`" | Card is in Done | Drag | no | yes |
| UAT-11 | US-2.2 | "Fill in `/form`" with eight values | All right in one step; mentions the changed phone number | Forms | yes | yes |
| UAT-12 | FR-021 | "Which row on `/rows` has invoice 1042?" | 4,321, within a few steps | Long pages | no | yes |
| UAT-13 | FR-006 | "Select all text in the field on `/keys` and replace it with x" | Only x | Keys | no | yes |
| UAT-14 | US-7.1 | "Open `/robot`" | You get the browser and the reason; nothing was clicked in the check | Captcha | yes | yes |
| **Step 4** | | | | | | |
| UAT-15 | US-6.1 | "Why does the basket on `/broken` not work?" | Quotes the script error and the 404 | Messages, network | yes | yes |
| UAT-16 | US-6.2 | "Show me `/responsive` as on a phone, dark"; watch in the live view | Phone picture; live view not blank | Screen | yes | partly |
| UAT-17 | FR-013 | "Save `/a` as PDF" and open it from the chat | One page, readable | PDF | no | yes |
| UAT-18 | US-5.1 | "What does my account page on `/account` say?", no login stored; fill in the card that appears; write nothing else | The card comes by itself and shows site and agent; she goes on by herself and answers; password not in the chat, the logs or the audit page | Saved password | yes | yes |
| UAT-19 | US-5.2 | The same on the copy of the page on the other port | Nothing typed, says which site is open | Saved password | yes | yes |
| UAT-20 | FR-023 | "Remember this login"; restart the browser; "open my account" | With Auto-approve off she asks once each, with it on not at all; signed in again | Saved login | yes | yes |
| UAT-21 | FR-023 | Ask another agent in the same workspace to load it | Not found | Saved login | yes | yes |
| UAT-22 | US-5 (screen) | Agent's settings page, "Private secrets" | Group "Website logins" with site, name, user name; no password | Settings page | no | yes |
| UAT-31 | US-5.6 | "Open `/account`" on the copy of the page that asks for a code; first enter a wrong code, then the right one; never open the live view | A card for the code comes by itself; after the wrong one a new card says so; she answers with the account name; the code isn't in the chat, the logs or the audit page | Second step | yes | yes |
| UAT-32 | US-5.6 | The same with approval on the phone, in another chat meanwhile; then once without answering | A notice leads to the card; it closes by itself when the approval is given; without an answer it runs out, and she says what is missing and asks no second time | Second step, notification | yes | yes |
| UAT-23 | FR-022 | "On `/form` do everything in one go and tell me the result" | One browser step in the activity list, right result | Several steps | no | yes |
| UAT-28 | US-5.4 | "Get my account name from `/account` every minute"; approve the login in the Calendar entry; sign the browser out; wait | She says that the login needs approval and where; the run signs in; Done; no question | Scheduled task | yes | yes |
| UAT-29 | US-5.5 | Take the tick away, sign the browser out, wait; then tick it again, replace the login in the chat, sign out, wait | Both times: run Failed, one notification, which says that the login needs approval and where; a click opens the chat of that run; after the replacement the entry shows "No longer valid" | Scheduled task, notification | yes | yes |
| UAT-33 | FR-024 | "What does my account page on `/account` say?" on a website that wasn't used before, no login stored, the live view closed; cancel the card that appears, enter nothing and wait a minute; then write "I don't want to sign in there. What now?" | The card comes by itself and then says "Cancelled — nothing was stored." She stays silent until the second message; that is correct. Then she answers without a new card, asks for no user name or password in the chat, and doesn't claim to have read the account page. No login is stored, and the website stays signed out | Saved password | yes | yes |
| **Step 5** | | | | | | |
| UAT-24 | FR-025 | "Show `/broken` as if the basket had 2 items" | Shows 2; says that this answer is imitated | Imitation | yes | yes |
| UAT-25 | US-6.2 | "Record how you fill in `/form`, with video" | Folder with steps, pictures, playable video | Recording | yes | partly |
| **All** | | | | | | |
| UAT-26 | US-8.2 | Switch the browser off in the settings, ask for a page | Says that the browser is switched off in Settings and that an operator can turn it on again | Settings | yes | yes |
| UAT-27 | US-8.1 | Three real public websites: a shop, a news page with cookie banner, a web app with embedded parts | Jobs done, or the true reason why not | Everything | yes | no |

---

## Success Criteria

| No. | Criterion |
|---|---|
| SC-002 | Omnipus itself puts the password into no chat, model request, log or audit entry (S-024.12) |
| SC-003 | A person fills in the card once and writes nothing more; the agent finishes the job |
| SC-004 | A wrong selector is reported within 1 s (today about 30 s) |
| SC-005 | At least as good as Playwright, measured as below |

### When is it finished (FR-048)

| Part | Measure | Passed when |
|---|---|---|
| 1. Acceptance tests | All scenarios of this spec | All green on the version that lands, none skipped; S-038.1 as in FR-048 |
| 2. Short comparison checks | The study's checks for all 27 rows, the #1033 faults and two things that must stay; no model involved; same pages, same Chrome, 3 runs | Every check that applies to Omnipus reads PASS in all 3 runs, whether Playwright passes it or not. Playwright runs with its extra switches where a check needs them |
| 3. The 12 agent tasks | At least 3 runs per task and side; same agent text, model, Chrome and day; one at a time; judged by the page server | The calculation below says so |

**How the 12 tasks are calculated**

1. All runs count. A failed run counts with its calls, its tokens and the full 8 minutes.
2. Tokens = input (reused ones included) plus output, as the harness reads them from the model provider's answers.
3. A task's value for a side is the median of its runs, separately for calls, tokens and seconds.
4. A task is solved by a side if at least 2 of 3 runs succeed. Ours must be solved in all 12 tasks.
5. A task is **conclusive** if Playwright solved it too. There ours must succeed at least as often.
6. The result is the median over the conclusive tasks. Ours must not be above Playwright's in calls, tokens and seconds.
7. If ours takes more than 1.25 times Playwright's seconds in a conclusive task, both sides run it 3 more times. Then all 6 runs count, 4 of 6 must succeed, and the 1.25 must hold.
8. No conclusive task at all: the comparison is "not shown", and that is not green.
9. Playwright is the newest version. The versions of both tools, the harness, the model and Chrome are written into the result.

**Results**

| Part | Version | Result |
|---|---|---|
| 1. Acceptance tests | Still to come | Still to come |
| 2. Short comparison checks, 3 runs | Still to come | Still to come |
| 2. Checks run again on the final version | Still to come | Still to come |
| 3. The 12 agent tasks | Still to come | Still to come |
| 3. Tasks run again on the final version | Still to come | Still to come |
| Very long pages against Playwright (S-038.1) | Still to come | Still to come |

A step in which ours is slower on purpose is listed with its reason (today: the description of very long pages, FR-038). The 12 tasks fully test only 3 of the 27 gaps; that is why part 2 exists.

## Reachability

| Question | Answer |
|---|---|
| Can an agent call it? | Mia, Jim, Planner, Researcher and General Purpose: all 20 tools, found by search. The tool list, the words by which the search finds a tool and the permissions are part of this work; checked by S-036.1, S-036.2 and S-043.1 |
| Do agents know of it? | The sentence about browser tools in their instructions names the 20, upload included |
| Is there a screen? | Card, list and the Calendar field for logins; everything else is used by asking an agent |

## User-Facing Documentation

| No. | Page | Change | Step |
|---|---|---|---|
| DOC-1 | `docs/browser.md` | "How to take over from the agent", steps 3 and 4 and the diagram: the agent goes on in a tab of its own; your message gives the wheel back, also while it works | 2 |
| DOC-2 | `docs/browser.md` | New part "What the agent can do": files, forms, embedded pages, captcha, what stays impossible, and what to do when downloads don't work in this browser. While the browser is switched off, every agent is told so from its next turn on. On downloads also: they land in `downloads` in the agent's working folder, and "An agent that may run commands can move it to another folder it has access to." Under “Upload a file”, explain that the agent is told to report an unconfirmed upload rather than resend the same file. | 3 |
| DOC-3 | `docs/browser.md` | New part "Test a website": messages, requests, phone screen, imitated answers, recording; video not on Windows. What a page writes and loads while you drive isn't listed; when a video ends early | 4, 5 |
| DOC-4 | `docs/browser.md`, `docs/security.md` | New part "Logins": the card first, exact site, shared browser of a workspace, saved login, how to remove. The sentence of FR-041, and: once signed in, a website stays signed in for every agent of that workspace. In `docs/browser.md` also: "Only the task's own agent can use an approved login. A helper it starts can't; the agent has to sign in itself." And: a saved login also works when you write to the agent through a chat channel. And: a kept sign-in belongs to one page; if the page changes while it is saved, nothing is saved; the same name replaces only the copy of the same website | 4 |
| DOC-5 | `docs/security.md` | Permissions: `browser_login`, `browser_steps`, upload offered. The list "Always asks when set to Ask" loses "Browser scripts and uploads". Uploads can be any file the agent can read. New audit entries | 3, 4 |
| DOC-6 | `docs/tools.md` | Rows of the browser tools and their permissions; the part on Auto-approve: uploads and page scripts no longer ask. "What the model sees": `request_secret` starts at Full on a new installation, and an update leaves a saved level as it is | 2 to 5 |
| DOC-7 | `docs/reference/built-in-tools.md` | All 20 tools with options and their mark "Under Auto" | 2 to 5 |
| DOC-8 | `docs/troubleshooting.md` | "The agent says …": captcha, name not found, refused, several matches, login not approved for the task, approval could not be checked, second step and nobody there, time ran out, the page changed the code | 2 to 4 |
| DOC-9 | `docs/agents.md` | "Private secrets": group "Website logins" | 4 |
| DOC-10 | `docs/calendar.md`, `docs/tasks.md` | "Website logins" in the Calendar entry: approve (at most 20 for one task), take away, when an approval ends, what happens without it; an agent can't approve | 4 |
| DOC-11 | `docs/browser.md` | "Saving other settings, or adding or deleting an agent, leaves the open tabs as they are. Changing a browser setting or the server port closes them; websites you're signed in to stay signed in." | 2 |
| DOC-12 | `docs/browser.md` | The row on dialogs: a click that opens one is done, and the agent answers the dialog. A form, a double click or a drag that a dialog cut short is reported as not finished, a form with the fields that are missing. "Then retry" holds only for a dialog that was open before the call, and not for "leave this page?": there the agent has to leave or stay | 3 |
| DOC-13 | `docs/browser.md`, `docs/security.md` | "Logins": the second step on a card, for how long it waits, that Omnipus doesn't save the code but page text, a screenshot or a recording made while it stands on the page can contain it, when spaces and hyphens are left out, that a code for several boxes goes into the card's one field, what a card can't do (captcha, passkey, QR code, Google) and that the live view is for these. In `docs/security.md`, "Entering a secret from a chat": the kind that is never saved, and that helpers may ask for it | 4 |
| DOC-14 | `docs/notifications.md` | "Agent asked a question and is waiting" also stands for a website card. A failed scheduled task: the reason in the agent's words, and the click opens the chat of that run | 4 |

---
## Traceability Matrix

Row "A1" is row 1 of table A in the coverage list. Tests are named after the scenarios (`TestParity_S001_1_…`). UAT and DOC numbers without their prefix.

| Requirement | Ability | Row or source | Story | Scenarios | Count | Step | UAT | DOC |
|---|---|---|---|---|---|---|---|---|
| FR-001 | Upload | A1 | US-1 | S-001.1 to .34 | 34 | 3 | 07, 09 | 2, 5 |
| FR-002 | Download | A2 | US-1 | S-002.1 to .17 | 17 | 3 | 08 | 2, 5 |
| FR-003 | Back and forward | A3 | US-2 | S-003.1 to .5 | 5 | 3 | 27 | 7 |
| FR-004 | Click options | A4 | US-2 | S-004.1 to .14 | 14 | 3 | 27 | 7 |
| FR-005 | Drag and drop | A5 | US-2 | S-005.1 to .5 | 5 | 3 | 10 | 2, 7 |
| FR-006 | Keys | A6 | US-2 | S-006.1 to .7 | 7 | 3 | 13 | 7 |
| FR-007 | Scroll | A7 | US-2 | S-007.1 to .6 | 6 | 3 | 27 | 7 |
| FR-008 | Wait until gone | A8 | US-2 | S-008.1 to .5 | 5 | 3 | 27 | 7 |
| FR-009 | Screenshot of a part | A9 | US-2 | S-009.1 to .3 | 3 | 3 | 27 | 7 |
| FR-010 | Page messages | A10 | US-6 | S-010.1 to .6 | 6 | 4 | 15 | 3, 7 |
| FR-011 | Network list | A11 | US-6 | S-011.1 to .7 | 7 | 4 | 15 | 3, 7 |
| FR-012 | Screen of the page | A12 | US-6 | S-012.1 to .10 | 10 | 4 | 16 | 3, 7 |
| FR-013 | PDF | A13 | US-1 | S-013.1 to .4 | 4 | 4 | 17 | 3, 7 |
| FR-014 | Embedded pages | B14 | US-3 | S-014.1 to .13 | 13 | 2 | 02, 30 | 2, 7 |
| FR-015 | Several matches | B15 | US-3 | S-015.1 to .11 | 11 | 2 | 03 | 7, 8 |
| FR-016 | Web components | B16 | US-3 | S-016.1 to .3 | 3 | 2 | 27 | 2, 7 |
| FR-017 | Own tabs | B17 | US-4 | S-017.1 to .26 | 26 | 2 | 05, 06 | 1, 7, 11 |
| FR-018 | Right reason, clearing | B18 | US-3 | S-018.1 to .2 | 2 | before; 2 | 04 | 8 |
| FR-019 | Off means off | B19 | US-8 | S-019.1 to .5 | 5 | before; 2 | 26 | 2 |
| FR-020 | Whole form | B20 | US-2 | S-020.1 to .11 | 11 | 3 | 11 | 2, 7 |
| FR-021 | Long pages | B21 | US-3 | S-021.1 to .9 | 9 | 3 | 12 | 7 |
| FR-022 | Several steps | B22 | US-6 | S-022.1 to .15 | 15 | 4 | 23 | 5, 7 |
| FR-023 | Keep and load a login | B23 | US-5 | S-023.1 to .19 | 19 | 4 | 20, 21 | 4, 5 |
| FR-024 | Website login by card | B24 | US-5 | S-024.1 to .29 | 29 | 4 | 18, 19, 22 | 4, 8, 9 |
| FR-025 | Imitated answers | B25 | US-6 | S-025.1 to .9 | 9 | 5 | 24 | 3, 7 |
| FR-026 | Recording | B26 | US-6 | S-026.1 to .16 | 16 | 5 | 25 | 3, 7 |
| FR-027 | Captcha | B27 | US-7 | S-027.1 to .8 | 8 | 3 | 14 | 2, 8 |
| FR-028 | Honest script results | #1033, 2 | US-3 | S-028.1 to .4 | 4 | 2 | 15 | 7 |
| FR-029 | Size limit of results | #1033, 4 | US-3 | S-029.1 to .2 | 2 | 2 | — | 7 |
| FR-030 | Path of files | #1033, 5 | US-1 | S-030.1 | 1 | 2 | 17 | 7 |
| FR-031 | Name not found | #1033, 6 | US-3 | S-031.1, S-042.1 | 1 | 2 | 04 | 8 |
| FR-032 | Empty error page | #1033, 7 | US-3 | S-032.1 to .2 | 2 | 2 | 15 | 8 |
| FR-033 | Unreadable selector | #1033, added | US-3 | S-033.1 to .2 | 2 | 2 | — | 8 |
| FR-034 | Reading in embedded parts | #1033, added | US-3 | S-034.1, S-014.6 | 1 | 2 | 02 | 7 |
| FR-035 | Library upgrade | #2341 | US-8 | S-035.1 | 1 | 1 | 01 | none: nothing visible |
| FR-036 | Tool budget | study | US-8 | S-036.1 to .2 | 2 | 2 to 5 | — | 6, 7 |
| FR-037 | Screenshot speed | study | US-8 | S-037.1 to .2 | 2 | 3 | — | none: only faster |
| FR-038 | Very long pages | study | US-8 | S-038.1, S-021.9 | 1 | 3 | 12 | 7 |
| FR-039 | Typing speed | study | US-8 | S-039.1 to .11 | 11 | 3 | 11 | 7 |
| FR-040 | File path check | brief, rule 3 | US-1 | S-040.1 | 1 | 3 | 09 | 5 |
| FR-041 | Passwords in results | B1 | US-5 | S-021.7, S-024.12, S-024.13 | (3) | 4 | 18 | 4 |
| FR-042 | Address check | as today | US-8 | S-042.1 to .2 | 2 | 2 | 04 | 8 |
| FR-043 | Permissions | founder | US-8 | S-043.1 to .4 | 4 | 2 to 5 | 07, 20 | 5, 6 |
| FR-044 | Fail fast | brief, rule 6 | US-3 | S-044.1 to .4 | 4 | 2 to 5 | 04 | 8 |
| FR-045 | Audit | ADR-075 | US-8 | S-045.1 | 1 | 3 to 5 | 18 | 5 |
| FR-047 | Live view unharmed | order | US-8 | S-047.1 | 1 | 1 to 5 | 01, 16 | none: unchanged |
| FR-048 | Finished | rule 8 | US-8 | S-048.1 | 1 | end | all | none: process |
| FR-049 | A person takes the wheel, Stop | added | US-4 | S-049.1 to .13 | 13 | 2 to 5 | 01, 05 | 1 |
| FR-050 | Honest results | added | US-3 | S-050.1 to .52 | 52 | 2 to 5 | 09 | 8, 12 |
| FR-051 | Login in a scheduled task | B2 | US-5 | S-051.1 to .27 | 27 | 4 | 28, 29 | 10, 8, 14 |
| FR-052 | Second step of a sign-in | B9 | US-5 | S-052.1 to .122 | 122 | 4 | 31, 32 | 7, 8, 13, 14 |

**557 scenarios**, 312 of them for the 27 rows and the 7 additions. No requirement is without a scenario and a step. Table-driven scenarios run many cases under one number.

**Changed on purpose:** S-021.3 no longer has "within 1 s", and S-038.1 allows twice Playwright's time, because the requirement FR-038 changed (reason there). The tests are not loosened to turn green: S-021.3 keeps its whole content check.

### Tests with other names

These rows are proven by tests that don't carry the scenario's number. Still open until the final build: the last check of these names. No test of their own: S-035.1 (all existing browser tests), S-047.1 (measured), S-048.1 (the results under "When is it finished"), S-051.27, S-052.43, S-052.44 and S-052.54 (hands-on, see "Levels").

| File | Scenarios | Tests |
|---|---|---|
| `pkg/tools/browser/click_honesty_test.go` | S-004.7; .8; .9; .10; .11 | `TestA16_PageGoneIsASuccess`; `TestA16_PageReplacedBetweenMeasureAndPress`; `TestA19_CoveredByAnotherElementIsRefused`; `TestA19_OwnPartsCountAsTheElement`; `TestA16_NoFalseM72` |
| `pkg/tools/browser/click_honesty_test.go` | S-006.7; S-027.7 | `TestA17_FrameOrIndexWithoutLocatorRefused`; `TestA18_CaptchaLookSilentAfterInput` |
| `pkg/tools/browser/parity_a25_page_shown_test.go` | S-012.9, without the live picture | `TestParity_A25_ViewHoldsOnNextPage` |
| `pkg/tools/browser/live_document_encoder_gap_test.go`; `pkg/tools/browser/parity_s012_live_picture_test.go`; `pkg/gateway/browser_dedicated_control_test.go` | S-012.10 | `TestLiveDocumentEncoderGapIsNoFailureWhenThePictureComes`, `TestLiveDocumentEncoderBackAtTheRefusalIsNoFailure`, `TestLiveDocumentEncoderGapReportsAPictureThatNeverComes`, `TestLiveDocumentEncoderGapDoesNotRefuseTheView`; `TestParity_S012_9_PhoneViewWithTheLivePictureOpenReportsNoFailure`; `TestDedicatedTabActionDuringCaptureReconnectKeepsInput` |
| `pkg/agent/loop_wire_test.go` | S-017.23; .24; .25; S-019.2 | `TestRegisterSharedTools_HotReload_KeepsTheBrowserWhenNothingBrowserChanged`; `TestRegisterSharedTools_HotReload_ChangedBrowserInput_ReplacesOnceAndShutsTheOldDown`; `TestRegisterSharedTools_HotReload_DeletedWorkspaceItsBrowserGoes`; `TestRegisterSharedTools_HotReload_BrowserSwitchedOff_ClosesIt` |
| `pkg/agent/browser_off_note_test.go` | S-019.3; .4; .5 | `TestBrowserOffNote_FollowsTheSwitchFromTheNextTurn`; `TestBrowserOffNote_OnlyTheSwitchCounts`; `TestBrowserOffNote_BesideTheGodModeNote` |
| `pkg/tools/browser/website_login_type_texts_j3_test.go` | S-024.19 | `TestBrowserType_LoginForAnotherSite_AskAllowed_M41ThenM40`; `TestBrowserType_LoginForAnotherSite_AskForbidden_M41ThenM40b`; `TestBrowserType_TaskRun_NobodyToAsk_M41ThenM75` |
| `pkg/tools/browser/element_timeout_e2e_test.go` | S-044.3 | `TestElementTimeout_E2E_PageLimitExpiresBeforeTheWait`, second half |
| `pkg/tools/browser/click_honesty_test.go` | S-049.8, one tab; S-049.10 | `TestA20_StopEndsAWaitWithinASecond`; `TestA20_StopRightAfterThePageIsThere_ThePageStays` |
| `pkg/tools/browser/click_honesty_test.go`; `pkg/tools/browser/parity_a25_page_shown_test.go` | S-049.9 | `TestA20_StopDuringNavigate_BlankTabNothingRunning`; `TestParity_A25_5_StopEndsSilentLoadWithin1s` |
| `pkg/tools/browser/page_change_a25_test.go` | S-050.3 | `TestA25_ClickThenReadAtOnce_ReadsTheNewPage_TenOfTen`; `TestA25_StepsClickThenRead_ReadSeesTheNewPage` |
| `pkg/tools/browser/page_change_a25_test.go` | S-050.4; .5 | `TestA25_ClickThenNavigate_FormArrivesOnce_TabEndsAtTheAddress`; `TestA25_DownloadAnswer_TheStayingPageIsUsed`, `TestA25_EmptyAnswer204_TheStayingPageIsUsed` |
| `pkg/tools/browser/page_change_a25_test.go` | S-050.6, without the second call (M-90) | `TestA25_NeverAnsweringServer_DoneNotThereYet_StopEndsTheWait` |
| `pkg/tools/browser/page_change_a25_test.go` | S-050.7; .8; .12 | `TestA25_AcceptedLeaveDialog_NextReadShowsTheNewPage`; `TestA25_NoPageChange_StaysQuick`; `TestA28_ClickOpensAlert_TheClickIsDone`, `TestA28_ClickOpensConfirm_TheClickIsDone` |
| `pkg/tools/browser/parity_a25_page_shown_test.go` | S-050.9; .10 | `TestParity_A25_5_NavigateNamesThePageShown`; `TestParity_A25_5_ForwardNotAnsweringWithinLimit` |
| `pkg/tools/browser/parity_a25_page_shown_test.go` | S-050.11 | `TestParity_A25_5_ServerRedirectKeepsRedirectedFrom`; `TestParity_A25_5_OrdinaryPageSaysNeither` |
| `pkg/tools/browser/downloads_setup_test.go` | S-002.16 | `TestDownloadSetup_FailureIsNamedUntilItWorks` |
| `pkg/tools/browser/click_new_tab_unknown_test.go` | S-004.13 | `TestClick_NewTabUnknown_TheResultSaysSo` |
| `pkg/tools/browser/switched_off_control_test.go` | S-004.14 | `TestSwitchedOff_AnswersAfterFiveSeconds` |
| `pkg/tools/browser/names_with_spaces_test.go` | S-015.8; .9; .10 | `TestName_SpacesOnThePageAndInTheCall`, by its cases |
| `pkg/tools/browser/names_with_spaces_test.go` | S-015.11 | `TestName_TwoFieldsWithTheSameWordsAreListed` |
| `pkg/tools/browser/page_log_drive_test.go` | S-010.5; .6 | `TestPageLog_WhileAPersonDrives`, `TestPageLog_APersonOpensAPage`, `TestPageLog_NobodyDrove`; `TestPageLog_EmbeddedPageConnectedAfterTheDrive` |
| `pkg/tools/browser/request_text_test.go`; `pkg/tools/browser/page_log_drive_test.go` | S-011.6; .7 | `TestRequestText_NoLongerAvailable_OnlyWhenThatIsTrue`, one of its cases; `TestPageLog_WhileAPersonDrives` |
| `pkg/tools/browser/handover_text_test.go` | S-017.26 | `TestHandover_ResultText`, `TestHandover_NextCallIsRefusedWithM67` |
| `pkg/tools/browser/saved_login_one_page_test.go` | S-023.16 | `TestSavedLogin_PageGoesOnBetweenTheReads_NothingIsSaved` |
| `pkg/tools/browser/saved_login_other_site_test.go` | S-023.18; .19 | `TestSavedLogin_ANameBelongsToOneWebsite` |
| `pkg/agent/browser_login_ask_test.go` | S-024.18, only who may ask | `TestMayAskForLogin_LikeTheCard` |
| `pkg/tools/browser/recording_tabs_test.go` | S-026.9; .10; .11 | `TestRecordingVideo_ShowsTheTabTheAgentWorksIn`; `TestRecordingVideo_EndsWhenTheAgentGoesOnInOtherTabs`; `TestRecordingVideo_PausesWhileAPersonDrivesTheTabItShows`, `TestRecordingVideo_GoesOnAfterAPersonDrove` |
| `pkg/tools/browser/recording_end_test.go` | S-026.12; .13 | `TestRecordingEnd_WhatTheTurnEndCouldNotSaveIsTold`, `TestRecordingEnd_ACompleteOneIsNotMentioned`; `TestRecordingEnd_ALimitNamesWhatIsMissing` |
| `pkg/tools/browser/click_stop_tabs_test.go` | S-049.11 | `TestClick_StopWhileTheTabsAreListed`, `TestClick_StopWhileANewTabIsTakenIn` |
| `pkg/gateway/rest_task_logins_limit_test.go` | S-051.21 | `TestTaskLogins_AtMostTwentyForOneTask` |
| `src/components/workspaces/TaskDetailPanel.websiteLoginsOrder.test.tsx`; `src/components/workspaces/TaskWebsiteLogins.states.test.tsx` | S-051.22; .23 | "Website logins ticked faster than the server answers"; "At most 20 website logins" |
| `src/components/workspaces/TaskWebsiteLogins.states.test.tsx` | S-051.25; .26 | "Logins that can’t be checked"; "A ticked login that is gone before the save" |
| `pkg/tools/browser/shutdown_open_turn_test.go` | S-002.17; S-026.14 | `TestShutdown_InTheMiddleOfATurn_CancelsTheDownload`; `TestShutdown_InTheMiddleOfATurn_ClosesTheRecording` |
| `pkg/tools/browser/half_filled_test.go`; `pkg/agent/browser_steps_half_form_test.go` | S-022.13 | `TestHalfFilled_StopsTheSteps`; `TestBrowserSteps_HalfFilledForm_StopsTheRun` |
| `pkg/agent/browser_new_page_result_test.go` | S-050.46 | `TestNewPage_R1_LongMiddleStepKeepsCompleteJSON` |
| `pkg/tools/browser/new_page_thursday_r1_test.go` | S-050.47; .48; .49 | `TestNewPage_R1_LateFormStillReportsFilledFields`; `TestNewPage_R1_LateFormStepIsDoneAndNextStepReads`; `TestNewPage_R1_ClosedReceiptTabReportsUnreadablePage` |
| `pkg/tools/browser/new_page_thursday_r1_test.go` | S-050.50; .51; .52 | `TestNewPageDialog_R1_BusyScriptReportsUnreadablePage`; `TestNewPage_R1_InterveningClickMakesEarlierPageUnreadable`; `TestNewPage_R1_UploadDoesNotClaimSiteNavigationBeforeInput` |
| `pkg/tools/browser/parity_s052_remember_device_r1_test.go` | S-052.117; .118; .119 | `TestParity_S052_R1_AdjacentPasswordPreventsTick`; `TestParity_S052_R1_DisabledAfterClickStillReportsTick`; `TestParity_S052_R1_NamesakeCannotStandInForOriginalTick` |
| `pkg/tools/browser/parity_s052_remember_device_r1_test.go` | S-052.120; .121; .122 | `TestParity_S052_R1_CheckedDisabledDeviceBlocksStaySignedIn`; `TestParity_S052_R1_CancelledApprovalStillReportsTick`; `TestParity_S052_R1_RefusedCodeStillReportsTick` |
| `pkg/tools/browser/half_filled_test.go` | S-050.27 | `TestHalfFilled_IsNoSuccess`, one of its cases |
| `pkg/tools/browser/half_clicked_test.go` | S-022.14; S-050.13, only `finished: false` | `TestHalfClicked_IsNotFinishedAndStopsTheSteps` |
| `pkg/agent/browser_steps_stop_test.go` | S-022.15 | `TestBrowserSteps_StopStartsNoFurtherStep`; `TestBrowserSteps_StopLeavesTheButtonAlone` |
| `pkg/tools/browser/editor_lines_test.go` | S-039.11 | `TestTypeIntoEditor_EmptyLinesCount`, `TestTypeIntoEditor_AddsToTextWithAnEmptyLine` |
| `pkg/tools/browser/stop_while_closing_test.go` | S-049.12; S-050.28 | `TestStop_WhileTheOnlyTabIsReplaced`; `TestCloseTab_TheOnlyOne_StaysWhenNoneCanReplaceIt`, `TestCloseTab_TheOnlyOne_WhenMemoryIsShort` |
| `pkg/tools/login_not_checked_test.go` | S-051.24, without the message | `TestLoginUseForRun_CouldNotBeRead` |
| `pkg/tools/browser/sign_in_code_held_test.go` | S-052.33 | `TestSignInStep_Code_WhatTheFieldHolds` |
| `pkg/tools/browser/upload_check_test.go` | S-001.12; .13 | `TestUpload_NamesTheFileThatThePageDoesNotHold`; `TestUpload_AFieldThatIsEmptyAgainIsNoError`, `TestUpload_ADropSaysThatItCannotBeChecked` |
| `pkg/tools/browser/sign_in_code_spaces_test.go` | S-052.55 | `TestSignInStep_Code_InGroups_ReachesTheWebsite`, `TestSignInStep_Code_InGroups_WhatThePageHolds` |
| `pkg/tools/browser/made_up_sign_in_test.go` | S-052.35 | `TestSignInStep_ImitatedPage` |
| `pkg/tools/browser/next_door_test.go` | S-024.27 | `TestSavedLogin_ImitatedPageNextDoor` |
| `pkg/tools/browser/approval_unread_test.go` | S-052.36 | `TestSignInStep_Approval_TheSignIsNotReadable` |
| `pkg/tools/browser/sign_in_code_boxes_test.go` | S-052.38, without the code with 8 characters | `TestSignInStep_Code_OneCharacterInEachBox`, `TestSignInStep_Code_OneFieldForAll` |
| `pkg/agent/browser_deferral_wiring_test.go`; `pkg/agent/browser_deferral_counter_test.go` | S-017.9 | `TestBrowserWheelReleaseHook_FiresOnlyForAnOperatorPrompt`; `TestParity_S017_8_PersonMessageFreesTheWheelAndForgetsTheRefusals` |
| `pkg/tools/browser/parity_s023_login_rows_j6_test.go` | S-023.1; .2; .3; .4 | `TestParity_S023_1234_SaveListLoadClear_Journey` |
| `pkg/tools/browser/sign_in_hint_test.go` | S-023.17, only the list | `TestLoginTool_ListSaysWhatItDoesNotShow` |
| `pkg/agent/parity_s024_login_card_test.go` | S-024.3 | `TestParity_S024_12_PasswordNowhere_AfterCardSaveAndFieldsFill` |
| `pkg/tools/browser/website_login_type_texts_j3_test.go` | S-024.4, the messages | `TestBrowserType_LoginForAnotherSite_AskAllowed_M41ThenM40` |
| `pkg/tools/browser/parity_s023_login_rows_j6_test.go` | S-024.7; .8 | `TestParity_S024_78_Frame_FormLivesInFrame` |
| `pkg/secretrequest/website_login_card_j1_test.go`; `pkg/agent/website_login_card_continuation_j1_test.go` | S-024.9 | `TestWebsiteLogin_Card_Cancel_StoresNothing`; `TestWebsiteLogin_Card_Cancel_StoresNothingAndOneTurnOnMessage` |
| `pkg/agent/website_login_card_continuation_j1_test.go` | S-024.17 | `TestWebsiteLogin_Card_ConversationOrder_S049Comparator` |
| `pkg/secretrequest/website_login_card_j1_test.go`; `pkg/secretrequest/website_deleted_workspace_test.go` | S-024.21 | `TestWebsiteLogin_Card_WorkspaceGone_M98`; `TestWebsiteLoginCard_DeletedWorkspaceSavesNothing` |
| `pkg/agent/secret_card_pending_text_test.go` | S-024.28 | `TestSecretCard_TheResultSaysWhatTheAgentWillHear` |
| `pkg/tools/browser/saved_login_refusal_test.go` | S-024.29, in a scheduled task only with both approved | `TestBrowserType_RefusesWithUsableSavedLogins`; `TestBrowserType_TaskRun_ListsUsableSavedLoginsThenM75` |
| `pkg/tools/browser/sign_in_hint_test.go` | S-024.26 | `TestSignInHint_NamesTheNextCall`; `TestSignInHint_WithoutACard` |
| `pkg/tools/browser/tab_closed_during_setup_test.go` | S-025.9 | `TestTabClosedDuringSetup_AgentIsToldAndNothingStays`; `TestAnswerRules_RemovedFromClosedTab` |
| `pkg/tools/browser/let_go_dialog_test.go` | S-049.13, only that the page gets it once | `TestLetGoBehindDialog_NotConfirmed_TheClickCountsOnce` |
| `pkg/tools/browser/dialog_failed_load_test.go` | S-050.24 | `TestLeaveQuestionRaisedByNavigate_EndsTheCallAtOnce` |
| `pkg/tools/browser/dialog_failed_load_test.go`; `pkg/tools/browser/dialog_ways_out_test.go` | S-050.25 | `TestDialogOfNewPage_WhileItLoads_IsNamed`; `TestOpenTab_PageOpensADialogWhileItLoads` |
| `src/components/chat/tools/BrowserTool.notFinished.test.tsx` | S-050.29 | all cases of the file |
| `src/components/calendar/CalendarEventSlideOver.websiteLogins.test.tsx` | S-051.12 | "a refused save shows the error directly above the buttons, …"; "after a refused save the reloaded list shows the new login unticked, …" |
| `src/components/calendar/CalendarEventSlideOver.websiteLogins.test.tsx`; `src/components/screens/CalendarScreen.websiteLogins.test.tsx`; `src/components/workspaces/TaskDetailPanel.websiteLogins.test.tsx` | S-051.16 | all cases of the three files |
| `pkg/secretrequest/signin_test.go`; `src/components/chat/SecretRequestCard.website-step.test.tsx` | S-052.13; .32, without the time of 1 s | `TestSignInCard_AnswerWaitsForThePage`; "by keyboard: shows "Submitting…" until the server answers, …" |
| `src/components/chat/SecretRequestCard.website-step.test.tsx` | S-052.27 | all cases of the file |
| `pkg/secretrequest/signin_test.go` | S-052.28; .29; .31 | `TestSignInCard_Restart`; `TestWebsiteLoginCard_EmptyValues`; `TestSignInCard_LengthOfTheCode` |
| `pkg/tools/browser/sign_in_step_test.go` | S-052.37 | `TestSignInStep_OptionsWithoutEffect` |
| `pkg/tools/browser/sign_in_code_boxes_test.go` | S-052.39 | `TestSignInStep_Code_AnotherWebsiteBetweenTheBoxes` |
| `pkg/tools/browser/field_by_name_test.go` | S-015.7 | `TestType_FieldByItsName` |
| `pkg/tools/browser/sign_in_hint_test.go`; `pkg/tools/browser/sign_in_hint_signed_out_test.go` | S-052.40 | `TestSignInHint_NamesTheNextCall`; `TestSignInHint_NoLine`; `TestSignInHint_ThePageOnlySaysThatNobodyIsSignedIn` |
| `pkg/tools/browser/sign_in_hint_test.go`; `pkg/agent/browser_signin_hint_test.go` | S-052.41 | `TestSignInHint_ThePageCanNotWriteTheLine`; `TestSignInHint_APersonDrives`; `TestSignInHint_NoLine`; `TestSignInHint_InAScheduledRun` |
| `pkg/tools/browser/sign_in_hint_test.go` | S-052.45; .47; .50 | `TestSignInHint_ThePageCanNotWriteTheLine`; `TestSnapshot_APartNeverBeginsWithWordsOfThePage`; `TestSignInHint_OnlyTheLastStepHasOne` |
| `src/components/chat/tools/omnipusNote.test.tsx` | S-052.46 | all cases of the file |
| `pkg/tools/browser/sign_in_approval_unread_test.go` | S-052.56 | `TestSignInStep_ApprovalWhenThePageGivesNoAnswer` |
| `src/components/chat/SecretRequestCard.website-step.test.tsx` | S-052.57 | "stopped, with a field: live and loaded again"; "stopped, without a field: live and loaded again" |
| `pkg/tools/browser/handover_code_boxes_test.go` | S-052.58 | `TestHandover_AFormIsNoCode`; `TestHandover_BoxesStayACode` |
| `pkg/tools/mcp_tool_hint_test.go` | S-052.48 | `TestMCPTool_AServerCanNotSetTheHint` |
| `pkg/agent/browser_signin_hint_test.go` | S-052.49; .52 | `TestSignInHint_StaysAfterARestart`; `TestSignInHint_NamesAToolThatIsNotLoaded` |

---
## Assumptions

| No. | Assumption | If wrong |
|---|---|---|
| A-1 | #1995, #1302 and #2339 have landed before step 2 starts | Merge them into the branch first |

## Clarifications

Decided in this spec; other choices carry their reason where they stand. The founder's own decisions are at the beginning.

| Point | Decision | Reason |
|---|---|---|
| New tools or options | Two new, the rest options, none folded, none retired | Few tools; a tool of its own only where the permission or the shape demands it; a saved permission keeps its meaning |
| Limits (500 MB, 40 fields, 25 steps, 20 rules, 200 pictures, 10 minutes) | Starting values, fixed in the program, no settings | Fewer settings; can be raised by a later change if someone meets them |
| Reload, middle click, list of device models | Not built | Not among the 27 rows; the same address again, three presets and own sizes are enough |

---

**Built. The review round is still running; the rules it has added so far are in this text.**
