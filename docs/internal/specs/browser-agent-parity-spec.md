Status: Draft

ADR: none — no open design decision. This spec replaces the "explicitly out of scope" list in section D2.6 of [ADR-075, Workspace-scoped browser sessions](../architecture/ADR-075-workspace-scoped-browser-sessions.md).

# Feature Specification: Agents use the browser as well as Playwright does

**Created**: 2026-12-25
**Input**: the founder's order of 25 December 2026 (all 27 gaps are built), the gap coverage list of the same day, a measured comparison with Playwright, and the finished design for #695. The founder's answers stand under "Founder decisions".
**Epic**: #2306 (one landing, branch `landing/browser-2306`; build steps are not landings)
**Riders**: #2341 (library upgrade), #1033 (seven faults), #695 (own tabs). #1995, #1302 and #2339 land on their own before this landing. #2342 (Shift key in the live view, epic #2334) is **not** a requirement here; it is taken along only if its fix sits in a file a work package already changes.
**Agent tool field table**: new stored objects are the website login, the saved login and a task's approved logins; see "API and Data".

---

## Overview

An agent in Omnipus can open pages, click, type and read. It cannot upload or download a file, use a payment form that is embedded from another site, press Ctrl+A, scroll, fill a whole form in one go, or say why a page is broken. When something cannot work, it often waits 30 seconds and then names the wrong cause. This spec closes all 27 known gaps and the seven faults of #1033, and sets speed targets.

After the change a user can say "download the invoice and put the total into the sheet", "fill in this booking form" or "check the checkout on a phone screen and record it", and the agent does it with its own browser tools. When the agent meets a login page, it asks for the login with a secure card in the chat. The person enters it once; Omnipus types it, only on the site it was saved for, and does not hand it to the agent.

**In scope**: rows 1 to 27 of the coverage list, the seven #1033 requirements, the library upgrade they are built on, speed, texts, permissions, user documentation. **Not in scope**: the live view for people (epic #2334) — but nothing here may break it. Applying the address check to every connection of the browser (#2349).

### How requirements are numbered

The requirement number is the row number of the coverage list: **FR-001 is row 1, FR-027 is row 27.** FR-028 to FR-034 are the seven additions from #1033. FR-035 to FR-051 hold for everything. There is no FR-046. **27 rows plus 7 additions = 34 requirements that each need their own acceptance test against a real Chrome.**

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
| ADR-085, Browser control handover, and its spec | D2 (a deferred call), D5 (nothing is captured while a person drives), D7 (`browser_handover`) | **Keeps** the rules, **changes** the texts that tell the agent to stop all browser work, and **adds** the agent's own tabs (FR-017) |
| ADR-085 and its spec | D3 (the next message gives the wheel back) | **Extends** (dated note there): a person's message during a running turn gives it back too. The later corrections there (only a person's message counts; a held wheel runs out; a question card does not count) are **kept** |
| ADR-055, Browser tab activation and session lifecycle | Which tab is in front | **Changes** one case (dated note there): after an agent's own extra tab comes forward, the person's tab is put back in front |
| ADR-041, Browser tabs (multi-target) | Tab list and numbering | **Keeps**, adds a third group in the list |
| Kept as they are | ADR-075 D2.1, D2.2, D2.10, D2.11; browser agent capability spec FR-018, FR-041; ADR-061 (WebRTC is the only live video; recording uses the same stream); the specs on browser ownership, shared Chrome, signed-in browsers and wiring | **Keeps.** "Saved login" here means a website's, never a sign-in to Omnipus |
| ADR-046, Unified filesystem workspace model | One checkpoint for every path | **Keeps**: uploads, downloads, PDF, pictures and recordings all pass it. Uploads move from its rule for writing to its rule for reading |
| ADR-077 (two-layer tool policy) and ADR-092 (shell permission modes) | Ceiling plus tightening; Auto-approve | **Keeps** the layers. **Changes** the list of tools that ask even under Auto-approve: `browser_upload_file` and `browser_evaluate` leave it (dated note in ADR-092). New entries are under "Permissions" |

---
## Founder decisions of 25 December 2026

Nothing is open. These answers are built into the requirements.

| No. | Decision | Where |
|---|---|---|
| B1 | A card in the chat collects user name and password; Omnipus types them into the browser and does not hand them to the agent. This is **the** way for passwords. No bigger promise is made than that | FR-024, FR-041 |
| B2 | A scheduled task may use a website login, but only one that a person approved for exactly this task beforehand | FR-051 |
| B3 | An agent may upload the files it can read, decided by the same check as reading a file | FR-001 |
| B4 | The address check stays as it is in this work. Applying it to every connection of the browser is issue #2349 | FR-042, "Not in scope" |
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
| `pkg/agent/task_notify.go::publishTaskOutcome` | Notification when a scheduled task fails, with the cause | Unchanged. Its cause is a fixed sentence, never text of the task; the website is named in the task's result |
| `pkg/agent/session_worker.go::trySteerIntoLiveTurn` | Passes a message into a running turn | A person's message gives the wheel back |
| `pkg/tools/auto_approve.go` | Which tools ask even under Auto-approve; upload and page scripts are among them | Both run; the new tools too (FR-043) |
| `pkg/tools/request_secret.go`, `pkg/secretrequest`, `pkg/credentials` | Secure card and encrypted store | New kind: website login |

### Findings that shape the design

| Finding | Certainty | Consequence |
|---|---|---|
| Chrome runs embedded pages from other sites as targets of their own. The switch we set against this has no effect | Tried (T-01, macOS, Chrome 151): found, clicked, typed into and read in all ten runs | Each is attached on its own; rules in FR-014 |
| #1033 is half built on `landing/browser-1033` | Read; never run against Chrome | Package C continues it and keeps what is listed there |
| Text over 64,000 characters is cut only after everything was built | Read and measured | FR-038 |
| The card already pauses the agent and starts it again after the answer, with names only | Read: `request_secret.go::Execute` | The login card uses its states and its way of going on, nothing else (FR-024) |
| Every stored version of a card secret has its own reference name | Read: `SecretNameEntry.yaml` | An approval bound to that name ends by itself when the login is replaced or deleted (FR-051) |
| The browser tests with real Chrome are skipped in the normal test job | Read | Acceptance tests run in the job where a missing Chrome is a failure |

---

## Contract Changes

Three things cross the boundary to the screen: the secure card, the list of saved secrets, and the approved logins of a task. The browser tools' parameters do not: they are an interface between model and program. The contract is changed first, code is generated from it, and nothing is written by hand.

| File | Change |
|---|---|
| `contracts/components/schemas/SecretRecipientDisplay.yaml` | `kind` gets `website_login`. `lines`, in this order: site, agent and workspace, label |
| `contracts/asyncapi.yaml`, inline copies of `SecretRecipientDisplay` and `SecretRequestField` | The same changes, kept in step by hand as the files say |
| `contracts/components/schemas/SecretNameEntry.yaml` | `kind` gets `website_login`; `owner` also applies to it; new optional `site`, `label` (as in `TaskApprovedLogin`) and `username` (1 to 200 characters), only for this kind |
| `contracts/components/schemas/SecretRequestField.yaml` | New optional boolean `plain`: the field shows what is typed (user name) and accepts 1 to 200 characters instead of at least 4 |
| New `contracts/components/schemas/TaskApprovedLogin.yaml` | `reference`, `site`, `label`, `approved_at`, `valid` (false when that login was replaced or deleted, or the encrypted store can't be read) |
| `contracts/components/schemas/Task.yaml` | New optional `approved_logins`: list of `TaskApprovedLogin`, at most 20 |
| `contracts/components/schemas/TaskCreateRequest.yaml`, `TaskUpdateRequest.yaml` | New optional `approved_login_references`: list of names. Missing: nothing changes. A list replaces the whole list; an empty one removes all. Only a signed-in person may send it: otherwise 403 `person_session_required` (FR-051) |
| `contracts/openapi.yaml` | Descriptions only; no new address |

No live-view message and no notification kind changes.

---

## API and Data

### Stored objects

| Object | Fields | Limits | Where |
|---|---|---|---|
| **Website login** (user name and password) | site (scheme, host, port), label, agent, workspace, user name, password, date | label 1 to 40; user name 1 to 200; password 4 to 16,384 bytes; one per site, label, agent and workspace; a new one replaces the old | The existing encrypted store, next to the other card secrets, so the existing masking covers the password. The user name is stored as plain text beside it and is not masked |
| **Saved login** (cookies and local storage) | name, agent, workspace, sites, date, contents | name 1 to 40 characters; 5 MB | Own encrypted files in the program's protected data folder |
| **Approved login** (part of a task) | reference of the login, site, label, date | at most 20 per task | In the task's own record; the person is in the audit entry |

Deleting the agent or the workspace deletes both logins. An export contains neither. Neither can be read back by any address of the program: only names, sites, user name and dates.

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

"MUST" is tested. Texts named M-xx are in the message list below. Numbers chosen by the architect carry their reason in brackets.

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
| Unfinished or broken | Never visible in the working folder. It is kept aside until complete and then moved in one step. Cut connection: M-07. Still running when the turn ends: cancelled and removed |
| `downloads` is a link that leads out of the folder | Refused, nothing written: M-10 |
| Address opened with `browser_navigate` is a file | M-11, not an error |

**FR-003 (row 3) Back and forward.** `browser_navigate` MUST accept `action: "back" | "forward"` instead of `url`, and return address, title and status like opening a page. To load a page again, the agent opens the same address again; that MUST ask the website again. At the end of the history: M-12. `url` and `action` together: M-13.

**FR-004 (row 4) Click options.** `browser_click` MUST accept `button: "right"`, `count: 2` for a double click, `modifiers` (a list of held keys: `Shift`, `Ctrl`, `Alt`, `Cmd`) and a point `x`, `y`.
- Without a locator the point counts from the top left of the visible part, with a locator from the top left of that element, in page pixels. Outside the visible part: M-14.
- A click at a point MUST return which element was there (tag, role, name), so the agent can see a miss.
- A held key MUST be released afterwards, also when the click fails.
- `Ctrl` and `Cmd` follow the rule of FR-006.
- After a right click the page's own menu can be read; the browser's own menu is not shown, and the result says so.

**FR-005 (row 5) Drag and drop.** `browser_click` MUST accept `drag_to` (a locator or a point): press on the first element, move, release over the second. It MUST work for pages that use the browser's drag events (boards) and for pages that follow the mouse (sliders). Both ends are found **before** the button is pressed; a missing end leaves the page untouched. If the action ends in between, the button is let go (FR-049). Both do not fit into the visible part: M-15. Start and end in different embedded pages: M-16.

**FR-006 (row 6) Keys.** `browser_press_key` MUST send every key: letters, digits, signs, `Space`, `Insert`, `F1` to `F12`, arrows and the 13 keys known today, alone or with held keys, written `Ctrl+Shift+K`.
- `Ctrl` and `Cmd` both mean the main shortcut key of the computer the browser runs on: Ctrl on Linux and Windows, Cmd on macOS. So `Ctrl+A` selects all everywhere [the agent does not know the computer]. `Control` and `Meta` send exactly that key.
- Select all, copy, cut, paste, undo and redo MUST do their work in a text field on all three systems.
- Copy, cut and paste use the browser's clipboard. In visible window mode that is the computer's clipboard, as for a person.
- A shortcut of the browser itself (`Ctrl+T`, `Ctrl+W`, `Ctrl+L`, `F12`) reaches only the page. The result says which tool does that job.
- Unknown key: M-17, listing close matches.

**FR-007 (row 7) Scroll.** `browser_hover` MUST accept `scroll: "up" | "down" | "left" | "right" | "top" | "bottom" | "into_view"` and `amount` in page pixels (default: one visible height). With a locator it scrolls that box, or brings that element into view. The result says how far it moved, the position, the full height and whether the end is reached. No movement because the end is reached is a success with `moved: 0`. A box that cannot scroll: M-19.

**FR-008 (row 8) Wait until something is gone.** `browser_wait` MUST accept `state: "visible"` (default), `"gone"` or `"download"`. "Gone" means not on the page or not visible. If it was never there: success with `was_there: false`. Time over: M-20.

**FR-009 (row 9) Screenshot of a part.** `browser_screenshot` MUST accept `area: "page"` (default, as today), `"view"` (visible part) or `"element"` with a locator, also inside embedded pages. The picture of an element shows that element's whole box.

### Build step 4 — testing websites (rows 10 to 13)

**FR-010 (row 10) Messages of the page.** `browser_get_text` MUST accept `source: "messages"` and return the page's error messages, warnings and uncaught script errors since the page was opened, **also those written before the agent asked**, with time, kind, text, file and line. `level: "all"` adds ordinary messages. Embedded pages are included. The newest 200 are kept per tab, 1,000 characters each [bounded memory]; dropped ones are counted. None: M-21.

**FR-011 (row 11) Network list.** `browser_get_text` MUST accept `source: "network"` and list the newest 200 requests of the page: number, method, address, answer code or reason of failure (`name not found`, `no connection`, `cancelled`), kind, size, duration, and `imitated` where FR-025 answered. By default pictures, fonts and styles are left out unless they failed; `level: "all"` shows them.
- `request: <number>` returns the text of that answer, at most 4,000 characters. No longer held by the browser: M-22. Pictures and other files have no text: the result says so.

**FR-012 (row 12) Screen of the page.** `browser_navigate` MUST accept `view`, with or without `url`: `preset` (`phone` 390 x 844 with touch, `tablet` 820 x 1180 with touch, `desktop` 1280 x 720), or `width` (200 to 3840) and `height` (200 to 2160), `touch`, `scheme: "light" | "dark"`, and `off: true`.
- With `touch`, a click is sent as a tap.
- The view holds for the agent's current tab until `off`, the tab closes or the turn ends. When a person takes the wheel it is lifted from the shared tab and comes back afterwards.
- A person watching sees the page in that view; the live picture MUST NOT go blank and clicks MUST land where they point.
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
- A success MUST NOT be reported for an element the tool did not act on.

**FR-016 (row 16) Web components.** Locators MUST find elements inside open web components, also nested, by selector, text and role with name, and all tools MUST act on them. The inside of a **closed** component cannot be searched by selector or text: M-30 points to a screenshot and a click at a point.

### Build step 2 — own tabs (row 17)

**FR-017 (row 17) Own tabs while a person drives.** While a person holds the wheel, `browser_open_tab` MUST open a tab in a second set that belongs to this agent and this turn, and the agent MUST be able to read, type, click and navigate there.

| Point | Rule (final; rulings of 25 December 2026, 14:41 UTC) |
|---|---|
| The person's view, tabs, typing and clicks | Untouched. The person sees no new tab |
| Logins | Shared with the normal tabs, same browser |
| Without a new tab | Browser calls are refused as today; the refusal names `browser_open_tab` (M-67) |
| Other agents and helpers | Stay locked out of the person's tabs |
| The person's tab stays in front | After an extra tab comes forward, the person's tab is put back in front, without moving their cursor or losing a typed character; the picture rate stays within 10 % of before |
| Refusal counter | After three refusals the counter is reset only when the new tab **really opened** |
| **A person's message** | Gives the wheel back, **also during a running turn**. Results of helpers, timers and other agents never do. Answering a question card does not either, as today |
| After hand-back | The next call acts in the normal tabs. Extra tabs stay listed as a third group until the turn ends |
| Whose tabs | The set belongs to one agent and one turn. Another agent, a later turn of the same agent, and a helper each have their own or none. A window that an extra tab opens belongs to the same set |
| `browser_handover` from an extra tab | Says that the person cannot see this tab, puts its address into the answer (M-31), and hands nothing over. Once the wheel is back, the agent opens the address in the normal tabs and can hand over there |
| Turn ends (also by Stop, an error, or while the person still drives) | Extra tabs close, also one that is still opening; the person's tabs stay |
| Chrome crashes or restarts, the agent is deleted, the program ends | No extra tab is left, none comes back |

### Before this landing (rows 18 and 19), kept true by it

**FR-018 (row 18) Right reason for a missing element; clearing a field.** An element that is not there MUST be reported as not found, never as a tab that stopped answering. `clear: true` MUST leave the field empty before typing. #1995 lands this; the acceptance tests of this row run again on this branch.

**FR-019 (row 19) Off means off.** With the browser switched off in the settings, no browser tool is offered (including the two new ones and upload), there is no live view, and nothing starts Chrome for browsing. #1302 lands this; its tests run again here.

### Build step 3 — everyday work (rows 20, 21, 27)

**FR-020 (row 20) A whole form in one step.** `browser_type` MUST accept `fields`, a list of up to 40, each with `selector` or `role` with `name`, and one of `text`, `option` (label or value, or a list), `checked` (true or false) or `saved_login` (FR-024).
- First every locator is checked: if one is ambiguous or unreadable, nothing is filled (M-32).
- Then the fields are filled in order. The first that fails stops the rest. The result lists every field as filled, failed with the reason, or not tried. Filled fields stay filled.
- A field that shows something else than was typed (for example `+48 500 100 200`) is reported with what it shows now.
- A dropdown in `fields` follows the permission of `browser_select_option`. If that tool is denied for this agent, or needs a question that neither Auto-approve nor a permission already given settles, the whole call is refused before the first field with that reason (M-32).

**FR-021 (row 21) Long pages.** `browser_get_text` and `browser_snapshot` MUST accept `find` and `from`.
- `find`: every place that contains the words, ignoring case: position, 100 characters before and after (or the outline line with its parents), at most 20, and the total. None: M-33.
- `from`: reading goes on at that position; positions count characters as defined under "Words", in both tools, and a cut never splits one. Every cut answer says which part it is and the position to go on from. Reading all parts in a row MUST give the whole text of an unchanged page, with no gap and no character twice.

**FR-027 (row 27) Captcha.** When a known captcha blocks the agent, the browser tool that meets it MUST stop at once, do no further action in that tab, and hand the browser over by itself with a fixed reason (M-34).

| Case | What happens |
|---|---|
| The whole page is a check ("verify you are human") | Handed over right after the page opened |
| A visible check box or picture puzzle inside a form | The first result names it. The agent may fill the other fields. Any try to click or type inside it, or a puzzle opening after a click, hands over |
| An invisible check (a badge without a task) | Nothing happens; the result does not mention it |
| Nobody is there (scheduled run), the live view is off, or this agent may not hand over | No handover; M-35 |
| The agent drives an extra tab (FR-017) | Like `browser_handover` there: address in the answer |

Known kinds: reCAPTCHA, hCaptcha, Cloudflare, Arkose, GeeTest, DataDome. An unknown kind is treated as a normal page [no guessing].

### Build step 4 — testing and logins (rows 22 to 24)

**FR-022 (row 22) Several steps in one call.** `browser_steps` MUST run a list of up to 25 steps, each the name of a browser tool with its arguments, in order, and stop at the first failure.
- **Every step takes the ordinary way of a single call**, the same code: the operator's hooks, permission, Auto-approve, the wheel, one writer, address check, audit entry. No second way is written. A permission a person already gave this agent for a tool settles the question here as in a single call. Permissions are looked at twice:

| When | What is checked | If it fails |
|---|---|---|
| Before the first step, for all steps | Tool names, options, permissions. A step that is denied, or needs a person's "yes" that neither Auto-approve nor a permission already given settles | The whole call is refused (M-36), naming the step. Nothing was done |
| Right before each step | The operator's hooks and the permission again, for the call as the hooks left it: if a hook changed tool or arguments, the changed call counts | The run stops there without a question. The steps before it are done and listed |

- Not allowed as a step: `browser_steps`, `browser_login`, `browser_handover`.
- The result lists each step with success or failure; middle results are cut to 2,000 characters, the last one is complete.
- At most 3 minutes in all [each step keeps its own limit]. Stop ends it during a step. If a person takes the wheel, the run ends and says which steps were done.

**FR-023 (row 23) Keep and load a login.** `browser_login` MUST offer `save`, `load`, `list`, `clear` and `delete`.

| Action | Rule |
|---|---|
| `save` with `name` | Stores the current page's site login: its cookies and its local storage. Encrypted, bound to this agent in this workspace. Same name: replaced, and the result says so |
| `load` with `name` | Puts it into this workspace's browser for exactly the stored sites, replacing what is there for them, then the agent opens the page. The result says how many entries were loaded or had expired, **not** that the login works. If it fails halfway, those sites are signed out and the result says so (M-70): never a mix of two logins |
| `list` | Names, sites, date saved. Nothing else |
| `clear` | Signs this workspace's browser out of the current page's site |
| `delete` with `name` | Removes the stored copy, nothing else. If this browser is still signed in there, the result says so and names `clear` (M-71) |

- A cookie that a site shares with its sub-sites works there too, as in any browser; the result of `load` names this.
- **One at a time per workspace browser**: `save`, `load` and `clear` wait for each other, also across agents, at most 30 seconds (M-74). Other work in the browser goes on.
- At most 5 MB each: M-38. Name: 1 to 40 letters, digits, space, `-`, `_`.
- Refused while a person drives, like every other action.
- The normal tool permission decides, "ask" by default. This holds in an unattended run too: "ask" without Auto-approve is refused like any call nobody can answer; "allow" or Auto-approve runs.
- A login kept in the browser's built-in database (IndexedDB) or bound to a device is not covered. The result of `save` says so when the site uses that database.

**FR-024 (row 24) A website login: the card asks, Omnipus types.** This is the way for passwords. It uses the secure card that exists for other secrets.

| Step | What happens |
|---|---|
| 1. The agent meets a login page | It calls `browser_type` with `saved_login`. No login for this website: M-40 names the exact site and tells the agent to ask with the card, by itself. If the agent may not use `request_secret` (neither allow nor ask): M-40b |
| 2. The card appears in the chat | `request_secret` with `website` (and `login_label` if there are several; without one the login is called "Main account"). The card shows website and agent; the person enters user name and password. The agent pauses |
| 3. The person saves | The agent goes on by itself, once. It learns only that the login is saved |
| 4. Omnipus types | `browser_type` with `saved_login: "username"` and `"password"`, alone or in `fields`. The result says "filled", not the value |
| The person cancels | The card shows "Cancelled — nothing was stored.", as every secure card. Nothing is sent to the agent; it goes on when the person writes |
| The website says the password is wrong | The agent reads that on the page and asks with a new card. The new login replaces the old one |
| Next time | Steps 1 to 3 are gone; the stored login is used |

- The card has only the states it has today; it does not run out. While it is open, the page stays in the normal tabs. An extra tab (FR-017) closes with the pause; afterwards the agent opens the address again in a new tab of its own. Saving the card does not give the wheel back. The agent goes on at the end of the same conversation; nothing before it changes (FR-049).
- **One fill, one version.** A fill is one `browser_type` call. It reads the login once, at its start, for all its fields.
- **Belongs to** one agent, one workspace and one website, and is typed only there. The agent is the one that asked for it, so a main agent can't collect a login for a helper. "Website" means the page that contains the field has exactly the stored scheme, host and port: `https://shop.example` does not match `https://www.shop.example`, `http://shop.example` or `https://shop.example:8443`. Otherwise nothing is typed, and M-41 names both.
- The page that is open **now** counts, not the one the agent asked for. Check and filling are one step in the page itself, so a page change in between fills nothing.
- `list_secrets` shows site, label and user name, so the agent can choose. The screens take them from the fields `site`, `label` and `username`, never from the display lines.
- As with the other card secrets, a login is not typed in a turn started by a message from a chat channel (M-39). In an unattended run it needs the approval of FR-051.

### Build step 5 — imitation and recording (rows 25, 26)

**FR-025 (row 25) Imitated answers.** `browser_navigate` MUST accept `answers`, with or without `url`: up to 20 rules, each with `address` (`*` stands for anything), optional `method`, and either `status` (default 200), `type` and `body` (at most 256 KB), or `fail: true` for "no connection".
- A matching request is not sent; the page gets the given answer. The first matching rule counts. `answers: []` removes them.
- They hold in the agent's current tab until removed, the tab closes or the turn ends. While a person holds the wheel they do not apply in the shared tabs.
- **The mark belongs to the loaded page, not to the rules.** A page that was loaded, or got any answer, while rules were active stays marked until it is loaded again without rules: also after `answers: []`, after a handover, and in the next turn. Every browser result about such a page carries `imitated_answers: <number>`, so an imitated result is never mistaken for a real one.
- `url` is checked first, as always (FR-042). An imitated answer does not make a refused address usable.

**FR-026 (row 26) Record a run.** `browser_screenshot` MUST accept `record: "start"` and `"stop"`, and `video: true` with "start".
- A folder `recordings/<date-time>/` in the working folder gets `steps.md` (time, tool, target, result per action) and one picture of the visible part after every action of this agent.
- With `video: true` it also gets `video.webm`, made from the live-view picture, without anyone having to open the live view, and without a second picture path.
- Only this agent's own tab is recorded.
- Limits: 200 pictures, 10 minutes of video, 300 MB. When one is reached the recording stops, keeps what it has, and the next result says so (M-46).
- While a person drives, nothing is recorded; `steps.md` notes the gap.
- Turn ends: the recording is closed properly and kept.
- Where the live view cannot work (Windows, or no full Chrome), `video: true` is refused at once with the reason (M-47); steps and pictures work everywhere.

### Build step 2 — the seven additions from #1033

| No. | #1033 | Requirement |
|---|---|---|
| **FR-028** | Fault 2 | `browser_evaluate` MUST return plain data unchanged, MUST wait for a promise and return its value, and MUST return `result: null` with a `note` naming the kind for an element, a function, an object that refers to itself, and `undefined` (M-48). This is a normal result, not an error. Never `{}` for something else and never the browser's raw error |
| **FR-029** | Fault 4 | A result over 64,000 characters MUST return its first 64,000 with `truncated: true` and `total`. It MUST NOT be mistaken for picture data or dropped |
| **FR-030** | Fault 5 | Every tool that writes a file MUST give its path in the result, in the form `read_file` accepts. The description MUST name the same place |
| **FR-031** | Fault 6 | A host name that does not exist MUST be reported as that (M-49), and a refused address as refused (M-50). Neither is ever reported as the other |
| **FR-032** | Fault 7 | `browser_navigate` MUST return the answer code. An error page without contents is reported as such (M-51); no internal browser address appears in a message |
| **FR-033** | Lead's addition | A selector the browser cannot read MUST fail within 1 second and name the ways that work (M-52) |
| **FR-034** | Lead's addition | `browser_get_text` and `browser_wait` MUST find elements in embedded pages and open web components. When something is really absent, the message says where was looked (M-53) and never claims more than that |

### For everything

**FR-035 Library upgrade (#2341, build step 1).** The browser library is raised from 0.15.1 to 0.25.0. No tool, setting, text or live-view behaviour changes by it. All existing browser tests pass on it before anything else is built on the branch. The own pipe connection stays, unless the library's passes the same tests. No old-interface mode is left.

**FR-036 Tool budget.** After the change there are **20 browser tools**: the 17 offered today, the finished but held-back upload tool, and two new ones. Descriptions plus parameters together are **at most 28,000 characters** (today 28,224 for the 17 offered, 30,129 with upload). No single tool is over 3,500. No existing tool is folded into another [a rule an operator saved for one tool must keep its meaning]. No text may rely on another tool's text having been read first. The tool search reads only names and descriptions, so an ability's words must stand there. If the 12 agent tasks show that agents still miss an ability, it gets a tool of its own.

**FR-037 Screenshot speed.** No fixed pause. On a page that has finished loading, the middle value of 30 screenshots of the full page and of the visible part is at most 100 ms (today 624 ms for the full page). On a page still loading the tool waits for it, at most 3 seconds, and says so if it was not finished.

**FR-038 Very long pages.** The first part of the description of a 5,000-row page comes at least as fast as Playwright's description of the same page in the same run (measured: 2.6 s against 1.1 s). `find` on it answers within 1 second.

**FR-039 Typing speed.** Text over 100 characters MUST be put in at once, with the events a page expects, so 5,000 characters take under 1 second. Shorter text keeps real key presses. [fields that react while typing need them; Playwright is 29 ms faster for 20 characters]

**FR-040 Files.** Every path passes the one existing path check at the moment of use: writing (downloads, pictures, PDF, recordings) with the rule for writing and only into the working folder, uploads with the rule for reading.

**FR-041 Passwords in results.** Omnipus MUST NOT itself put the password of a website login into a tool result, the chat, a log or an audit entry. Copies that a website shows are hidden only as far as the existing masking for card secrets does it (`FilterSensitiveData`); nothing new is built. The documentation says in one sentence: Omnipus doesn't pass the password on itself, but an agent working on that page could see it, for example with a script. No text of the product promises more.

**FR-042 Address check.** Every tool that opens an address (`browser_navigate`, `browser_open_tab`, also as a step) MUST use the existing address check before opening and again after a redirect, as today. This spec does not change that check. Applying it to every connection of the browser is #2349.

**FR-043 Permissions.** Every tool of this work follows the normal tool permission: ask, allow or deny. With Auto-approve on, none of them asks. Therefore `browser_upload_file`, `browser_evaluate`, `browser_login` and `browser_steps` belong to the class `AutoRuns` in `pkg/tools/auto_approve.go` (the first two are `AutoAsks` today). `browser_upload_file` has "ask" in the global list, which exists already; new and existing installations MUST get it. In an unattended run, a call on "ask" that nothing settles ends as today: refused at once, the agent reports it, the task ends Failed (`tool_denial.go::autoDenyTaskPlanReason`).

**FR-044 Fail fast.** An attempt that cannot work fails quickly and names the real cause:

| Cause | At most |
|---|---|
| Unreadable selector, unknown key, wrong option, several matches, path refused, permission, not supported here | 1 second |
| Unknown host name, refused address | 6 seconds (one name look-up) |
| Element absent | 8 seconds (time for late content; `browser_wait` keeps its own `timeout_ms`) |
| Tab does not answer | 30 seconds, and only this case may be called that |

An unknown option MUST be refused by name (M-65). Options that do not go together are refused, never ignored (M-13).

**FR-045 Audit.** Each action writes one entry as today, with host and never contents. New kinds: `browser_download` (file, size, site, allowed or refused), `browser_login_saved`, `browser_login_loaded`, `browser_login_cleared`, `browser_login_deleted`, `browser_password_filled` (site and label), `browser_recording`, `task_login_approved` and `task_login_removed` (person, task, site and label). A failed audit write never exposes a value.

**FR-047 Live view unharmed.** All live-view tests pass unchanged. With all new listeners on, the picture rate is within 5 % of the rate before, and a click in the live view reaches the page within 10 ms of the time before (middle of 30).

**FR-048 Finished.** All three parts under "When is it finished" are green on the exact version that lands.

**FR-049 A person takes the wheel while an action runs.**

| Moment | Rule |
|---|---|
| A new action of the agent | Refused at once |
| One single input that is already on its way to the browser | May still arrive. Nothing after it does |
| Typing, dragging, scrolling, filling a form, `browser_steps` | Look at the wheel between their parts and stop there. The result says what was done |
| A drag that is stopped | Lets go of the mouse button and of held keys, so the person does not start with a stuck button |
| A picture, PDF or page text that is finished only after the change | Thrown away, never handed to the agent |

**The conversation only grows.** During a turn, and when the agent goes on after a login card (FR-024), new messages MUST be added only at the end of the conversation. Nothing already sent is changed, moved or removed, and nothing is inserted in between. Not meant: the note with clock and scratchpad that every request drops and builds anew (`appendVolatileNote`), and the shortening of a conversation that has become too long, both as today.

**FR-050 Honest failures.** A failed call MUST say which of these two happened, and never the wrong one:

| Kind | When | What the result says |
|---|---|---|
| Nothing was done | Only for refusals before the first action on the page | "Nothing was done", or "no file was attached", "nothing was typed" |
| Something was done | Anything after the first action | What was done; or M-72 if it is not known whether it arrived. The agent is told to look before it repeats |

**FR-051 A website login in a scheduled task (B2).** A scheduled task MUST be able to use a website login only if a person approved that login for this task beforehand.

| Point | Rule |
|---|---|
| Where | In the task's own screen: the Calendar entry, field "Website logins". It lists the logins of the chosen agent in this workspace, one tick each, none ticked at first. The task panel shows the same field |
| What is stored | With the task: one entry per approved login, naming exactly that stored version, with its site |
| Who | Only a signed-in person. `create_task` and `update_task` have no such option and refuse it by name. A request to `POST` or `PATCH /tasks` that carries the field `approved_login_references` needs the existing check for a signed-in person (`RequirePersonSession`): with the CLI token or in bypass mode it gets 403 `person_session_required`. Without the field these requests work as today |
| Which logins | Only current ones of the task's agent in the task's workspace. Otherwise 400: `The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.` This also answers a Calendar entry that was opened before the login was replaced |
| A refused request | Changes nothing, not even the other fields in it. A refused `POST` creates no task |
| Without approval | Nothing is typed (M-56, or M-75 if no login is saved). As with every call that nobody can approve, the agent reports itself blocked and the task ends Failed. Its result names the website and what to do. The existing notification "Scheduled task failed" appears; a click opens the task |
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

---

## Message list

Fixed parts are exact; `<…>` is filled in. All start with the tool's name and a colon.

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
| M-13 | `<option> and <option> can't be used together. Nothing was done.` |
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
| M-31 | `the person can't see this tab, so nothing was handed over. Give them this address in your answer: <address>. When they have given the browser back, open it in the normal tabs and hand over there.` |
| M-32 | `field <n> (<locator>): <reason>. No field was filled.` (reasons: M-29, M-52, M-65, or `browser_select_option is not allowed here` / `browser_select_option needs a person's approval; call it on its own`) |
| M-33 | `"<words>" does not occur. The text has <total> characters.` |
| M-34 | `this page asks to prove that a person is there (<kind>). I stopped and handed the browser over.` |
| M-35 | `this page asks to prove that a person is there (<kind>). <Nobody is there in this run / The live view is off / You may not hand over the browser>, so I stopped.` |
| M-36 | `step <n> (<tool>) <needs a person's approval / is not allowed / can't be a step>. No step was run. Call it on its own.` |
| M-38 | `the login of this site is larger than 5 MB and was not saved.` |
| M-39 | `a website login can't be typed in a conversation that came from a chat channel. Websites where this browser is already signed in still work. Otherwise ask in the web app.` |
| M-40 | `no login is saved for <site>. Ask for it now with request_secret and website "<site>"; you go on after the person has answered.` |
| M-40b | `no login is saved for <site>, and you can't ask for one. Say so in your answer: a person can allow request_secret for this agent in its settings, or an agent that may ask can do this step.` |
| M-41 | `the open page is <site now>, the login "<label>" is for <site>. Nothing was typed.` |
| M-46 | `the recording stopped: <200 pictures / 10 minutes / 300 MB> reached. It is kept in <folder>.` |
| M-47 | `video needs the live view, which is not available here: <reason>. Start again without video; steps and pictures are recorded.` |
| M-48 | `the script returned <an element <tag> / a function / an object that refers to itself / nothing>, which can't be passed on. Return its text or single values.` |
| M-49 | `the address <host> does not exist (name not found).` |
| M-50 | `the address <host> is refused by the address protection.` |
| M-51 | `the page answered with <code> and no contents.` |
| M-52 | `the browser can't read the selector <selector>. Use text, or role with name; :has-text("…") works only at the end.` |
| M-53 | `element <locator> not found after <n> s, neither in the page nor in its <n> embedded pages and open web components.` (with parts it could not look into, if any) |
| M-56 | `the login "<label>" for <site> is not approved for this task, so nothing was typed. A person can approve it in the task's Calendar entry under "Website logins". Do not try again; report this.` |
| M-57 | `the store for saved logins is not available (<locked / damaged>). Nothing was typed.` |
| M-58 | `a recording is already running in <folder>. Stop it first.` |
| M-59 | `the page has changed: it now has <total> characters, position <n> no longer exists.` |
| M-60 | `index <n> does not exist: <n> elements match, 0 to <n> are possible.` |
| M-61 | `there is no saved login named "<name>" for you here.` |
| M-63 | `<n> <steps / fields / rules> were given, at most <limit> are possible. Nothing was done.` |
| M-64 | `area "element" needs a selector, text, or role with name.` |
| M-65 | `there is no option or value "<name>". Possible: <list>.` |
| M-67 | `a person is driving the browser, so nothing was done. Open a tab of your own with browser_open_tab to go on, or wait for the person's message.` |
| M-68 | `<element> has no value "<value>". Possible: <list>.` |
| M-69 | `5 downloads are already running in this workspace. The download of "<name>" was cancelled. Wait with browser_wait and state "download", then start it again.` |
| M-70 | `loading the login "<name>" failed halfway (<reason>). This browser is now signed out of <sites>.` |
| M-71 | `the saved copy "<name>" is deleted. This browser is still signed in to <sites>; use action "clear" there to sign out.` |
| M-72 | `<action> was sent, but it is not known whether it arrived (<reason>). Look at the page before you repeat it.` |
| M-73 | `text is what gets typed. Name the field with selector, or role with name. Nothing was typed.` |
| M-74 | `another agent is saving or loading a login in this browser. Nothing was done. Try again in a moment.` |
| M-75 | `no login is saved for <site>, and nobody can be asked in this run. A person can enter it in a chat with you and approve it in the task's Calendar entry. Do not try again; report this.` |
| M-76 | `the login "<label>" for <site> can only be used by the task's own agent, not by a helper, so nothing was typed. Report this to the agent that started you; it can sign in itself.` |

Numbers missing in this list are not used.

---
## Tools after the Change

**20 tools.** Bold marks what this spec adds. `L` stands for the ways to name an element: `selector`, `text`, `role` with `name`, `index`, `frame`. `L2` is the same without `text`. `frame` is new everywhere; `index` now works with every way.

| No. | Tool | Parameters | New ability |
|---|---|---|---|
| 1 | `browser_navigate` | `url` or **`action`** (back, forward); **`view`** {`preset` (phone, tablet, desktop) or `width`+`height`, `touch`, `scheme`, `off`}; **`answers`** [{`address`, `method`, `status`, `type`, `body` or `fail`}] | FR-003, 012, 025 |
| 2 | `browser_click` | L; **`x`**, **`y`**; **`button`**, **`count`**, **`modifiers`**; **`drag_to`** {L or `x`,`y`} | FR-004, 005 |
| 3 | `browser_type` | L2; `text` or **`saved_login`** with **`login_label`**; `clear`; or **`fields`** [{L2 and one of `text`, `option`, `checked`, `saved_login`}] | FR-020, 024 |
| 4 | `browser_press_key` | `key` (**any key or combination**), L | FR-006 |
| 5 | `browser_hover` | L; **`scroll`**, **`amount`** | FR-007 |
| 6 | `browser_wait` | L; **`state`** (visible, gone, download); `timeout_ms` | FR-008, 002 |
| 7 | `browser_get_text` | L; **`source`** (page, messages, network), **`level`**, **`request`**; **`find`**, **`from`** | FR-010, 011, 021 |
| 8 | `browser_snapshot` | **`frame`**, **`find`**, **`from`** | FR-014, 021 |
| 9 | `browser_screenshot` | **`area`** (page, view, element) with L; **`format`** (jpeg, pdf), **`paper`**, **`landscape`**; **`record`** (start, stop), **`video`** | FR-009, 013, 026 |
| 10 | `browser_evaluate` | `js`; **`frame`** | FR-014, 028, 029 |
| 11 | `browser_upload_file` | L; `path` (**one or a list**); **`drop`** | FR-001; now offered |
| 12 | `browser_handle_dialog` | `accept`, `prompt_text` | — |
| 13 | `browser_open_tab` | `url` | FR-017 |
| 14 | `browser_list_tabs` | none | third group, FR-017 |
| 15 | `browser_switch_tab` | `index` | — |
| 16 | `browser_handover` | `reason` | texts, FR-017 |
| 17 | **`browser_steps`** | `steps` [{`tool`, `arguments`}] | FR-022 |
| 18 | **`browser_login`** | `action` (save, load, list, clear, delete), `name` | FR-023 |
| 19 | `browser_select_option` | L, the value as today | FR-014 to 016 |
| 20 | `browser_close_tab` | as today | — |

`request_secret` (not a browser tool) gets `website` and `login_label`. `create_task` and `update_task` get nothing.

### Size of the texts

Measured with the real tools at `00cc250dc`; "description" is the prose, "parameters" the list of options with their texts, in characters.

| Tool | Today: description + parameters | After: at most |
|---|---|---|
| `browser_navigate` | 801 + 141 = 942 | 2,500 |
| `browser_click` | 1,830 + 841 = 2,671 | 2,700 |
| `browser_type` | 2,260 + 1,171 = 3,431 | 2,900 |
| `browser_press_key` | 1,127 + 892 = 2,019 | 1,500 |
| `browser_hover` | 1,259 + 809 = 2,068 | 1,500 |
| `browser_wait` | 1,293 + 991 = 2,284 | 1,500 |
| `browser_get_text` | 1,462 + 832 = 2,294 | 2,300 |
| `browser_snapshot` | 1,130 + 33 = 1,163 | 1,000 |
| `browser_screenshot` | 820 + 33 = 853 | 2,200 |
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

The numbers per tool are a plan, not a measurement, and may be shifted between tools; the total and the 3,500 per tool are the requirement. If K's first version does not fit, the architect decides what changes.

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
As a user I drive the browser while my agent goes on working in a tab of its own.
**Independent test**: take the wheel, type in a form, and ask the agent to look something up.
1. **Given** I hold the wheel and am typing, **when** the agent opens its own tab, **then** no letter of mine is lost and I still see my tab.
2. **Given** I hold the wheel while the agent works, **when** I send a message, **then** the agent has the wheel again without starting over.

### US-5 Logins without telling the agent the password (P0) — FR-023, FR-024, FR-041, FR-051
As a user I want the agent to work behind a login without typing my password into the chat.
**Independent test**: ask for something behind a login, fill in the card, and look whether the agent goes on by itself.
1. **Given** no login is stored, **when** the agent meets a login page, **then** the card appears without my asking; after I saved, the agent signs in and finishes the job.
2. **Given** a login saved for a site, **when** I ask the agent to sign in there, **then** I am signed in without a card, and Omnipus has put the password into no message, log or audit entry.
3. **Given** a page of another address that looks the same, **when** the agent tries, **then** nothing is typed and I am told which site is open.
4. **Given** a scheduled task with a login I approved in its Calendar entry, **when** it runs at night, **then** it signs in and does its work.
5. **Given** the same task without my approval, **when** it runs, **then** it stops, I get a notification, and the task it opens says why.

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

Three places change, no screen is new. The secure card gets the kind "Website login"; its layout, states and buttons stay. The list "Private secrets" on an agent's settings page gets a second group. The Calendar entry of a task gets the field "Website logins"; the task panel shows the same field.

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
| User name empty or over 200 characters; password under 4 characters | The field's error message, nothing sent |

**"Private secrets" on the agent's settings page**, new group "Website logins", below the variables, by workspace:

| State | What is shown |
|---|---|
| With entries | One row each: site, name, user name, "In use" or "Replaced". No switch for channel conversations: these logins are not typed there |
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
| An approved login has `valid: false` | Not ticked, can't be ticked, with its line: `No longer valid: this login was replaced or deleted.` It goes with the next saved change. The new login stands below it, not ticked. If the freshly loaded list shows that login as current, the list decides |
| Agent changed in the entry | All ticks gone. Only if there were any: the line `Approvals belong to the agent. Choose again.`, until the next tick. After saving, the calendar shows the task's newest state, looked up by its id |
| Loading; error with Retry | As in the list "Private secrets". Also when the encrypted store can't be read: then only the error is shown, no line "No longer valid" |
| Heartbeat of an agent | No such field, so no login |

---

## User Journey

1. "Get my invoice from shop.example." The agent meets a login page; the card appears in the chat.
2. The person reads the site on the card, enters user name and password, saves. The agent goes on by itself and signs in.
3. A captcha appears. The agent stops; the person solves it in the live view and writes "done". The agent saves `downloads/invoice-1042.pdf` and names it.
4. "Do that every Monday." The agent creates the scheduled task and says: approve the login in the Calendar entry.
5. The person opens the entry from the task card, ticks "shop.example, Main account", saves. The Monday run signs in by itself.

## Accessibility

The card stays usable by keyboard: order site, user name, password, Save, Cancel. Both fields have a visible label tied to the field. The kind, site and promise are read out with the card's first field. Errors are tied to their field and announced. The user name field has `autocomplete="off"`, so the browser fills in nothing by mistake. No colour carries meaning alone. The tick boxes in the Calendar entry form a named group; each reads out site, name and user name, and the line "No longer valid" is tied to its box.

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
| Page opens a question box ("Leave page?") when it is left | As today: the agent is told and answers it |
| Disk full during recording or PDF | Reported; the partial file is removed or, for recordings, closed properly |
| The website login is replaced while the agent types | A fill that has begun uses the version it read at its start. The next one uses the new login; in an unattended run it is refused (FR-051) |
| The card is open and the website signs the page out or changes it | The site is compared at the moment of typing; if the page is gone, the agent opens it again |
| A website asks for a code by phone in a scheduled task | The agent can't answer it. The task ends with that reason |

## Explicit Non-Behaviors

| The system must not | Because | How it is checked |
|---|---|---|
| Let an agent approve a login for a task | It is the person's yes | S-051.7, S-051.9 |
| Store a login that nobody asked to store | Surprise | No entry after a sign-in without `save` |
| Keep an old way next to the new library | No double code | Search for the old library's names finds none |

## Integration Boundaries

| System | Goes out | Comes in | When it fails |
|---|---|---|---|
| The agent's files | Downloads, pictures, PDF, recordings | Uploads | Refused path or full disk: message, no partial file |
| Encrypted store | Logins | Logins | Locked or damaged: M-57, nothing typed |
| Tasks and Calendar | Site and label of approved logins | Approvals by a person | Task can't be read: treated as not approved, M-56 |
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
| `/login` | User name, password, button; sets cookie `sid=MARKER-C1` and local storage `tok=MARKER-L1`; `/account` shows "Hello Mia" only with both. A wrong password shows "Wrong password". `/login-local` needs only the local storage |
| `/robot`, `/form-robot`, `/badge` | Whole-page check; form with a check box; invisible badge, each built like the real ones |
| `/everywhere` | The same six things in four places: main page `M`, embedded page of the same site `S`, of the second site `O`, open web component `C`. Text field "Field M" `#field-M`, button "Go M" `#go-M`, dropdown "List M" `#list-M` (One, Two), hover box `#box-M` with role `button` and text "Box M", scroll box "Log M" `#log-M` (region), file field "File M" `#file-M`; likewise for S, O, C. Each prints and records what reached it |
| `/imitated` | Shows what `/api/basket` answers, and asks again on a button |
| `/scripted` | Global `cart` with values; element `#total` with text "42" |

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

**FR-007 Scroll**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-007.1 | happy | `/scroll` at the top, view 720 high | hover `scroll: down` | Position 720; the result has position, height 6,000 and "not at the end" |
| S-007.2 | happy | `/scroll` | hover "Log" with `scroll: bottom` | The box is at its end, the page did not move |
| S-007.3 | happy | link at 5,500 pixels | hover it with `scroll: into_view` | It lies in the visible part |
| S-007.4 | edge | at the end | hover `scroll: down` | Success with `moved: 0` and "at the end", unless the page loaded more |
| S-007.5 | error | a heading | hover it with `scroll: down` | Refused with M-19 |

**FR-008 Wait until gone**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-008.1 | happy | `/loader` | wait `text: Loading`, `state: gone` | Success after 1 to 1.5 s, `was_there: true` |
| S-008.2 | alternate | `/loader` | wait `text: Nothing like this`, `state: gone` | Success at once, `was_there: false` |
| S-008.3 | error | `/loader` | wait `text: Stuck`, `state: gone`, `timeout_ms: 2000` | M-20 after 2 to 2.5 s |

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

**FR-021 Long pages**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-021.1 | happy | `/rows` | get text `find: invoice 1042` | One place, in row 4,321, with position and surroundings |
| S-021.2 | happy | `/rows` | get text again and again with `from` until the end | All parts together equal the page's text exactly |
| S-021.3 | happy | `/rows` | snapshot `find: Invoice 1042` | Within 1 s: the line with its table and row above it |
| S-021.4 | alternate | `/rows` | get text `find: zebra` | M-33 |
| S-021.5 | edge | the page shrank to 100 characters | get text `from: 64000` | M-59 |
| S-021.6 | edge | a page of 64,010 characters with emoji around position 64,000, one of them made of several code points | get text; then `from: 64000`; the same with snapshot | Both parts together equal the text; `total` counts code points; no broken sign |

**FR-027 Captcha**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-027.1 | happy | a person is in the chat | navigate to `/robot` | Within 5 s M-34; the person has the wheel; the check got no event |
| S-027.2 | alternate | `/form-robot` | type into "Name" | Filled; the result names the check |
| S-027.3 | alternate | `/form-robot` | click the check box | No click arrives; handed over with M-34 |
| S-027.4 | edge | `/badge` | navigate | Normal result without mention |
| S-027.5 | error | scheduled run | navigate to `/robot` | M-35; no handover |
| S-027.6 | alternate | extra tab, a person drives | navigate to `/robot` | M-31 with the address; the person's tab unchanged |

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
| S-014.9 | happy | `/checkout` in the person's tab | type into "Card number"; then the turn ends; the same with Stop while typing (two) | The person's tab and "Payment" in it are still open; Chrome's list of tabs is unchanged |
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

**FR-016 Web components**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-016.1 | happy | `/components` | click `text: Save`; then `selector: #save` | The inner button counted two clicks |
| S-016.2 | error | `/components` | click `text: Secret` | Refused with M-30, 1 closed component |
| S-016.3 | alternate | `/components` | click at the point of "Secret" | It counted one click |

**FR-017 Own tabs**

A person holds the wheel on `/form` from the start in all but S-017.13. Tabs are compared by their identity in Chrome, not by their number.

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
| S-017.10 | alternate | the agent is in its extra tab | handover | M-31 with the address; nothing handed over |
| S-017.11 | alternate | extra tab open | the turn ends by answer, by Stop, by error (three runs) | Extra tabs gone each time; the person's tabs and wheel unchanged |
| S-017.12 | error | extra tab open | Chrome is killed and starts again | No extra tab; the person's set is restored as today |
| S-017.13 | alternate | the wheel was given back | list tabs | Three groups; each number leads to the tab it names |
| S-017.14 | error | a helper of the agent | helper clicks in the person's tab | Refused as today |
| S-017.15 | alternate | agent A has an extra tab | agent B lists tabs and acts by A's tab number | B sees and reaches none of A's |
| S-017.16 | alternate | two chats with the same agent, a turn running in each, each with a tab of its own | each lists its tabs, then switches to, reads and closes the other's tab by its number; then the first turn ends | Neither sees or reaches the other's; the first turn's tab is gone, the second's is still there and answers |
| S-017.17 | alternate | the agent and its helper both open a tab | both type in theirs at once | Each text is in its own tab only |
| S-017.18 | alternate | a click in the extra tab opens a window | list tabs | It is in the agent's group; the person's list is unchanged |
| S-017.19 | error | an extra tab is just opening (slow page) | Stop | No tab stays, also after the page has answered |
| S-017.20 | error | extra tab open | the agent is deleted | Its tab is gone, the person's stay |
| S-017.21 | error | extra tab open | the program ends and starts | No extra tab comes back |
| S-017.22 | error | extra tab closed by hand | get text there | Says that the tab is gone. Chrome's full list of tab identities is the same before and after the call |

**FR-018, FR-019 Kept from the landings before**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-018.1 | error | `/a` | get text `selector: .absent-1995`; click `text: Nothing here` (two) | M-53 within 9 s, not "stopped answering". The existing test `TestElementTimeout_E2E_MissingElementIsNotFound` stays |
| S-018.2 | happy | `/keys`, field with `hello` | type `new`, `clear: true` | Exactly `new` |
| S-019.1 | happy | browser switched off | list the agent's tools | None of the 20; no Chrome process starts, also when opening the live-view address |

**FR-028 to FR-034 The seven additions**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-028.1 | happy | `/scripted` | evaluate `({a:1,b:[2,3]})` | Exactly this data |
| S-028.2 | happy | `/scripted` | evaluate a promise that gives `7` after 200 ms | `7` |
| S-028.3 | alternate | `/scripted` | evaluate `document.querySelector('#total')`, a function, an object that refers to itself, `undefined` (four calls) | `result: null` with the matching M-48 each time; never `{}` |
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
| S-011.1 | happy | `/broken` | get text `source: network` | `GET /api/basket`, 404, size, duration |
| S-011.2 | happy | after S-011.1 | same with `request: <its number>` | `{"error":"basket gone"}` |
| S-011.3 | happy | a request with code 200; then a picture (two) | same with its number | Its text, cut at 4,000 characters; "has no text" |
| S-011.4 | happy | a request to a port where nobody answers | get text `source: network` | "no connection" |
| S-011.5 | edge | the browser no longer holds the answer (page reloaded) | get text `source: network`, `request` of before | M-22 |

**FR-012 Screen**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-012.1 | happy | — | navigate to `/responsive`, `view: {preset: phone}` | The page prints a width under 600 and touch; the menu button is visible |
| S-012.2 | happy | `/responsive` | navigate `view: {width: 800, height: 600, scheme: dark}` | Prints 800 and dark |
| S-012.3 | happy | phone view, touch | click the menu button | The page saw a touch event |
| S-012.4 | alternate | phone view, live view open | a person takes the wheel | Normal width for the person, the picture never blank, a click lands on its target; after hand-back phone width again |
| S-012.5 | alternate | phone view | the turn ends | The next turn sees the normal width |
| S-012.6 | error | — | `view: {preset: watch}`; `view: {width: 50, height: 50}` | M-65; M-24 |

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

**FR-023 Keep and load a login**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-023.1 | happy | signed in on `/account` | login `save`, `name: shop` | Result with name, site, counts, without contents; the stored file does not contain them in plain form |
| S-023.2 | happy | after S-023.1, browser emptied and restarted | login `load`, `name: shop` | `/account` then shows "Hello Mia" |
| S-023.3 | happy | two logins | login `list` | Names, sites, dates; nothing else |
| S-023.4 | happy | loaded | login `clear` on that site | `/account` no longer shows the name; other sites' cookies remain |
| S-023.5 | error | agent B, same workspace | login `load`, `name: shop` | M-61; not in B's list |
| S-023.6 | alternate | an unattended run, browser signed out; `browser_login` is "ask" without Auto-approve; "ask" with it; "allow" (three runs) | login `load`, then open `/account` | "Not run: needs approval, and nobody can be asked in this run.", nothing loaded; "Hello Mia"; "Hello Mia" |
| S-023.7 | alternate | signed in on `/login-local` | `save`, browser emptied, `load`, open the page; then `clear`, open it | Signed in; signed out |
| S-023.8 | alternate | loaded | login `delete`, then open `/account`; then `clear`, open it | M-71 and still "Hello Mia"; then not |
| S-023.9 | error | logins of two people for one site | two agents call `load` at the same moment | One after the other; afterwards all entries are of one login, never a mix. If the first is held for 31 s (forced), the second gets M-74 |
| S-023.10 | error | the site holds 6 MB in local storage | login `save` | M-38; nothing stored |
| S-023.11 | error | the load is broken off after the cookies (forced in the test) | login `load` | M-70; `/account` shows no name |

**FR-024 A website login** (password `MARKER-P1!x` for `http://localhost:<P>`)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-024.1 | happy | no login stored; the person asks "what does my account page say?" | the agent meets `/login` | M-40, then the card, without a word from the person; it shows site, agent and the name "Main account" |
| S-024.2 | happy | after S-024.1 | the person saves user name and password | Without another message the agent goes on, signs in and answers with "Hello Mia" |
| S-024.3 | happy | login stored | type `fields` with `saved_login` for both, then click "Sign in" | No card; the server received the exact password; the result says "filled" |
| S-024.4 | error | the same page on port `<P2>` | type `saved_login: password` | M-41; field empty |
| S-024.5 | error | `/login` redirects to the second site before the call | same | M-41 naming the second site; nothing received there |
| S-024.6 | error | the page moves on between check and filling; the login is replaced after the fill of both fields has begun (two, forced) | same; type `fields` with user name and password | Nothing typed on the new page; both fields are from the old version |
| S-024.7 | error | a login form of the second site embedded in `/login` | same with `frame` | M-41; field empty |
| S-024.8 | alternate | `/login` embedded in a page of the second site | same with `frame` | Typed: the field's own page is the right one |
| S-024.9 | alternate | the card is open | the person cancels it; later the person writes "go on" | The card shows "Cancelled — nothing was stored."; nothing is stored, no turn starts, no extra tab is open. The message starts one normal turn |
| S-024.10 | alternate | a wrong password is stored | the agent signs in | It reads "Wrong password" and asks with a new card; the new login replaces the old |
| S-024.11 | error | agent B; a conversation from a chat channel (two runs) | type `saved_login: password` | M-40; M-39 |
| S-024.12 | happy | after S-024.2 and .3 | search chat, requests to the model, logs, audit | `MARKER-P1!x` nowhere |
| S-024.13 | alternate | the page prints the password as it is | get text | The existing masking hides it |
| S-024.14 | error | the encrypted store is locked | type `saved_login: password` | M-57 |
| S-024.15 | alternate | the agent met `/login` in the normal tabs; the card is open; a person takes the wheel and types in `/form` | the person saves the card | One new turn; the wheel stays with the person. A call in the normal tabs: M-67. The agent opens `/login` in a tab of its own and signs in; the server counted one sign-in. The person's tab, text and cursor are unchanged. When the turn ends, the agent's tab is gone |
| S-024.16 | alternate | a person drives and types in `/form`; the agent met `/login` in a tab of its own; the card is open | first look at the tabs; then the person saves the card | The agent's tab is gone with the pause. Then as in S-024.15, in a tab with a new identity |
| S-024.17 | happy | the card is open | the person saves it; the agent goes on and signs in | All messages of the saved conversation from before are the same, in the same order; everything new stands after them. Compared as in S-049.7 |
| S-024.18 | error | Researcher with its default permissions, no login stored; the same after a person allowed `request_secret` for it (two) | type `saved_login: password` on `/login` | M-40b, no card, field empty; M-40 |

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
| S-025.7 | alternate | `/imitated` shows an imitated answer | the turn ends; the next turn reads the page; then it opens the address again | The same page, not loaded again: imitated contents, still marked; then the real answer without mark |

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

### US-8: for everything

| ID | Requirement | Category | Given | When | Then |
|---|---|---|---|---|---|
| S-035.1 | FR-035 | happy | the branch after step 1 | run all existing browser tests | Same tests, all green as before the upgrade |
| S-036.1 | FR-036 | happy | fresh installation | list the agent's browser tools | Exactly the 20 names; at most 28,000 characters; none over 3,500 |
| S-036.2 | FR-036 | happy | fresh installation, Mia | tool search for "scroll a web page"; "drag on a web page"; "save a web page as PDF"; "record the browser"; "download from a web page"; "phone screen for a web page" (six) | Among the tools it loads: `browser_hover`; `browser_click`; `browser_screenshot`; `browser_screenshot`; `browser_click`; `browser_navigate` |
| S-037.1 | FR-037 | happy | `/a`, loaded | 30 screenshots `area: page`, 30 `area: view` | Middle value of each at most 100 ms |
| S-037.2 | FR-037 | edge | a page that never finishes loading | screenshot | Picture within 4 s, marked as not finished |
| S-038.1 | FR-038 | happy | `/rows` | 30 snapshots, taking turns with Playwright | Middle value at most Playwright's |
| S-039.1 | FR-039 | happy | text area | type 5,000 characters | Within 1 s; exact text; the page saw an input event |
| S-040.1 | FR-040 | error | a link leading out, in every ability that writes (download, picture, PDF, recording) | each once | Refused each time; the outside folder is unchanged |
| S-042.1 | FR-042 | error | — | give a refused address to `browser_navigate`, `browser_open_tab` and as a step (three) | M-50 each time, never M-49 |
| S-042.2 | FR-042 | error | an allowed address that redirects to a refused one | `browser_navigate`, `browser_open_tab` (two) | M-50; nothing of that page in the result; the tab is left as today |
| S-043.1 | FR-043 | happy | fresh installation | read the browser permissions of Mia, Jim, Planner, Researcher, General Purpose; of Omnipus and the hidden system agents | The five: upload and login "ask", all others "allow". The rest: none; both new names "deny" for Omnipus |
| S-043.2 | FR-043 | happy | an existing installation whose saved list lacks upload, login and steps, and holds an allow, an ask and a deny of its own for other browser tools | start the program | Upload "ask", login "ask", steps "allow"; every saved entry is unchanged |
| S-043.3 | FR-043 | happy | upload, login and page scripts set to "ask", a person in the chat; Auto-approve on | call each (whole agent) | None asks; each is done |
| S-043.4 | FR-043 | error | the same three on "ask", Auto-approve off, a scheduled task | call each | "Not run: needs approval, and nobody can be asked in this run."; the task ends Failed |
| S-044.1 | FR-044 | error | each cause in the table of FR-044 | one call each | Within its time and with its message |
| S-044.2 | FR-044 | error | `/a` | click with `colour: red` | Refused with M-65, naming `colour` |
| S-045.1 | FR-045 | happy | the calls of S-002.1, S-023.1, S-024.3, S-026.1, S-051.1 | read the audit log | The new kinds with host and name; no password |
| S-047.1 | FR-047 | happy | live view open, all listeners on | watch for 60 s, 30 clicks | Rate within 5 %, click time within 10 ms of before |
| S-048.1 | FR-048 | happy | the version to land | the three parts of "finished" | All green |

**Fresh and existing installations**: S-020.7, S-022.3, S-022.4, S-022.8 to S-022.11, S-043.3 and S-043.4 run twice, once on a fresh installation and once with the saved settings of an existing one. The saved values are the same afterwards; a saved "deny" stays a denial, also with Auto-approve on.

**FR-049 A person takes the wheel while an action runs** (the test forces the change at exactly this point)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-049.1 | error | typing 50 characters | after 10 | At most one more arrives; the result says how many |
| S-049.2 | error | dragging on `/board` | between pressing and letting go | The button is up; the card is not moved; the person's first click is a normal click |
| S-049.3 | error | scrolling 3,000 pixels | in the middle | Stops; the result has the position |
| S-049.4 | error | filling eight fields | after field 3 | 1 to 3 filled, the rest "not tried" |
| S-049.5 | error | a screenshot, a PDF, page text (three) | after the start, before the end | No picture, file or text reaches the agent |
| S-049.6 | error | five steps | during step 2 | 3 to 5 are not run |
| S-049.7 | happy | the person holds the wheel, the turn is running and has sent several requests to the model | the person writes; the turn goes on | The wheel is free. All messages of the saved conversation from before are the same, in the same order; the person's message and everything later stand after them. Compared without the temporary note (`withoutVolatileNotes`) |

**FR-050 Honest failures**

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-050.1 | error | every refusal before the first action (table over all messages that say so) | one call each | Page, files and server record are exactly as before |
| S-050.2 | error | a click arrives, then the tab crashes before the answer (forced) | click | M-72, not "nothing was done"; the server counted one click |

**FR-051 A website login in a scheduled task** ("fires" = the schedule starts the run, the browser is signed out, Auto-approve is on)

| ID | Category | Given | When | Then |
|---|---|---|---|---|
| S-051.1 | happy | a person ticked the login in the Calendar entry | fires | Signs in, task Done; no question anywhere |
| S-051.2 | error | the login is stored but not ticked; ticked only in another task; none is stored (three runs) | fires | M-56; M-56; M-75. Nothing typed; task Failed; its result names the site; one notification that opens the task |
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
| S-051.17 | error | approved; the encrypted store can't be read, later it can (forced) | read the task; open the entry; fires; then the store works again: Retry | `valid` is false and the log has an error; the error with Retry instead of the list; M-57, nothing typed. Then the tick is there and `valid` is true |
| S-051.18 | alternate | login A approved yesterday | a person saves A again; then A and B | Date of A unchanged and no new audit entry; then A still has its date, B has the new one, and there is one new audit entry, for B |
| S-051.19 | error | approved; the task's agent starts a helper | fires; the helper types `saved_login: password` | M-76, nothing typed |
| S-051.20 | alternate | approved; the task's agent starts a helper | fires; the helper reports back; then the task's own agent types `saved_login: password` | Typed |

---
## Test-Driven Development Plan

### Levels

| Level | What | Where |
|---|---|---|
| Acceptance, real Chrome | Every scenario S-001 to S-034, and S-037 to S-040, S-042, S-044, S-049, S-050 | `pkg/tools/browser/parity_*_test.go`, one file per requirement area; test names `TestParity_S001_1_…` so each scenario is found by its number |
| Whole program, real Chrome | S-001.11, S-017.8, S-017.9, S-017.11, S-017.15 to .21, S-022, S-023.5, .6, .9, S-024.1, .2, .9 to .18, S-043, S-045, S-049.7, S-051 | `pkg/agent`, `pkg/gateway`. The model is a script there, the browser is real. S-024.1, S-024.10 and S-051.15 depend on what a real model decides; they run in addition with the UAT model |
| Without browser | Name cleaning, matching of sites, keys, limits, strict options, text sizes | next to the code |
| Screen | Card kind, two fields, list group, field "Website logins", states, keyboard | `src/components/chat`, `agents`, `calendar`, `workspaces` |
| Measurement | S-037, S-038, S-047, comparison with Playwright | measuring stick of the browser study, `tests/e2e` for the live view |

**No silent skipping.** The real-Chrome tests run in the job in which a missing Chrome is a failure, and the job checks that the number of `TestParity_` tests that ran equals the number of scenarios at that level. For table-driven tests it counts the cases that ran, not the names of tests. Platforms: Linux for all; macOS and Windows for S-006.1, S-006.3, S-006.4, S-001.2, S-002.3; Windows also for S-014.1. S-014 has the cases of trial T-01; they run through the program's own pipe to Chrome.

### Order

1. **Red first.** The test authors write the scenarios of a build step before its code and save the failing run.
2. Trial T-01 (embedded pages of other sites) is answered: yes, see FR-014. Trial T-02 is open: can the live-view picture be recorded without a viewer? If not, that is decided before package H starts recording.
3. After each step: all earlier `TestParity_` tests, the live-view tests, and the speed run of the steps touched.

### Datasets

| Dataset | Rows |
|---|---|
| File names | `a.csv`; `../../x`; `..`; empty; 300 characters; `con.txt`; `.env`; `a/b\c:d`; `ä ö 猫.pdf`; ends in a dot or space; control character inside |
| Site matching for `https://shop.example` | match: `https://shop.example/login`, `https://SHOP.example:443/`; no match: `http://shop.example`, `https://www.shop.example`, `https://shop.example:8443`, `https://shop.example.evil.test`, `https://shop.example@evil.test`, look-alike letters, `https://shop.example.` (dot at the end), `data:` and empty pages |
| Keys | the 13 of today; every letter and digit; `?`, `ä`, `F1`, `F12`, `Space`; `Ctrl+A`, `ctrl+a`, `Ctrl+Shift+K`; wrong: `Entr`, `Ctrl+`, `+`, `Ctrl+Ctrl`, empty |
| Text lengths, in code points | 0; 1; 100; 101; 63,999; 64,000; 64,001; 5,000,000; letters, accents, emoji of one and of several code points |
| Limits | one below, equal, one above: 20 files, 40 fields, 25 steps, 20 rules, 5 running downloads, 20 named downloads, 200 to 3840 pixels, 500 MB (sparse file) |

### Existing tests that change

| Test | Why |
|---|---|
| `TestUploadFile_NotRegistered` | Upload is offered now |
| `operator_takeover_test.go`, `manager_tabs_test.go::TestOpenTab_IsTheControlGateEscapeHatch` | New tab goes to the agent's own set |
| `tools_handover_test.go`, `lease_membership_test.go`, `control_gate_membership_test.go`, `tools_control_test.go`, `scope_test.go`, `audit_test.go` | Tool lists and texts |
| Tests that expect the first of several matches | Old rule replaced |
| `pkg/tools/auto_approve_test.go`, `pkg/gateway/auto_approve_classification_test.go`, tests of the settings list "Always asks when set to Ask" | Upload and page scripts run under Auto-approve; the new login tool too |
| Upload tests that expect the rule for writing | Upload uses the rule for reading |
| `pkg/tools/t8_parity_tables_test.go` (`TestParity_RecursivePaths_MappingAndExclusions`, `TestParity_TablesRefuseAnUnmappedLeaf`) | The request field `approved_login_references` is for persons only, with its reason |
| Permission and catalogue lists in `pkg/config`, `pkg/coreagent`, `pkg/tools`, `pkg/gateway`, `src/lib` | Two names in, none out |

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
| UAT-23 | FR-022 | "On `/form` do everything in one go and tell me the result" | One browser step in the activity list, right result | Several steps | no | yes |
| UAT-28 | US-5.4 | "Get my account name from `/account` every minute"; approve the login in the Calendar entry; sign the browser out; wait | She says that the login needs approval and where; the run signs in; Done; no question | Scheduled task | yes | yes |
| UAT-29 | US-5.5 | Take the tick away, sign the browser out, wait; then tick it again, replace the login in the chat, sign out, wait | Both times: run Failed, one notification, a click opens the task, whose result names the site; after the replacement the entry shows "No longer valid" | Scheduled task, notification | yes | yes |
| **Step 5** | | | | | | |
| UAT-24 | FR-025 | "Show `/broken` as if the basket had 2 items" | Shows 2; says that this answer is imitated | Imitation | yes | yes |
| UAT-25 | US-6.2 | "Record how you fill in `/form`, with video" | Folder with steps, pictures, playable video | Recording | yes | partly |
| **All** | | | | | | |
| UAT-26 | US-8.2 | Switch the browser off in the settings, ask for a page | Says that it has no browser | Settings | yes | yes |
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
| 1. Acceptance tests | All scenarios of this spec | All green on the version that lands, none skipped |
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

A step in which ours is slower on purpose is listed with its reason (today: typing under 100 characters). The 12 tasks fully test only 3 of the 27 gaps; that is why part 2 exists.

## Reachability

| Question | Answer |
|---|---|
| Can an agent call it? | Mia, Jim, Planner, Researcher and General Purpose: all 20 tools, found by search. The tool list and the words by which the search finds a tool are part of package B, the permissions of package J; checked by S-036.1, S-036.2 and S-043.1 |
| Do agents know of it? | The sentence about browser tools in their instructions names the 20, upload included |
| Is there a screen? | Card, list and the Calendar field for logins; everything else is used by asking an agent |

## User-Facing Documentation

| No. | Page | Change | Step |
|---|---|---|---|
| DOC-1 | `docs/browser.md` | "How to take over from the agent", steps 3 and 4 and the diagram: the agent goes on in a tab of its own; your message gives the wheel back, also while it works | 2 |
| DOC-2 | `docs/browser.md` | New part "What the agent can do": files, forms, embedded pages, captcha, what stays impossible | 3 |
| DOC-3 | `docs/browser.md` | New part "Test a website": messages, requests, phone screen, imitated answers, recording; video not on Windows | 4, 5 |
| DOC-4 | `docs/browser.md`, `docs/security.md` | New part "Logins": the card first, exact site, shared browser of a workspace, saved login, how to remove. The sentence of FR-041, and: once signed in, a website stays signed in for every agent of that workspace. In `docs/browser.md` also: "Only the task's own agent can use an approved login. A helper it starts can't; the agent has to sign in itself." | 4 |
| DOC-5 | `docs/security.md` | Permissions: `browser_login`, `browser_steps`, upload offered. The list "Always asks when set to Ask" loses "Browser scripts and uploads". Uploads can be any file the agent can read. New audit entries | 3, 4 |
| DOC-6 | `docs/tools.md` | Rows of the browser tools and their permissions; the part on Auto-approve: uploads and page scripts no longer ask | 2 to 5 |
| DOC-7 | `docs/reference/built-in-tools.md` | All 20 tools with options and their mark "Under Auto" | 2 to 5 |
| DOC-8 | `docs/troubleshooting.md` | "The agent says …": captcha, name not found, refused, several matches, login not approved for the task | 2 to 4 |
| DOC-9 | `docs/agents.md` | "Private secrets": group "Website logins" | 4 |
| DOC-10 | `docs/calendar.md`, `docs/tasks.md` | "Website logins" in the Calendar entry: approve, take away, when an approval ends, what happens without it; an agent can't approve | 4 |

---
## Work Packages

**One file, one owner.** A package keeps its files through all build steps. If another package needs something in them, it writes its own function in its own file and the owner adds the one line that calls it. Everything goes to one branch, `landing/browser-2306`, and lands once. Tests belong only to the two test authors.

### Build steps

| Step | Contents | Starts when |
|---|---|---|
| 1 | Library upgrade | now |
| 2 | Finding things on pages, own tabs, honest reasons | "UPGRADE GREEN": all existing browser tests pass |
| 3 | Everyday work | Package C and the frame of package B are merged |
| 4 | Testing and logins | As step 3; J and N also need the contract |
| 5 | Imitation and recording | E and H are done with step 4 |

### Packages (the build plan)

A package is a unit of work, not a person: one developer may own several. Sizes: S up to 300, M up to 900, L up to 2,000, XL over 2,000 changed lines of program code, without tests; estimates (**Inferred**). Requirements per package: see the matrix below.

| Package | Owner | Files it alone writes | Waits for | What the founder can see | Size |
|---|---|---|---|---|---|
| **A Upgrade** (#2341) | backend-lead | Until "UPGRADE GREEN" the whole `pkg/tools/browser` with its existing tests, `go.mod`, `go.sum` | — | Nothing new; the live view works as before | XL |
| **B Frame and shared files** | backend-lead | `register.go`, `metadata.go`, `audit.go`; new `tool_options.go` (strict options), `tab_watch.go` (announces a started browser, a new tab, an embedded page), `turn_end.go` (what a turn must close), `result_notes.go` (lines added to every result); `pkg/audit/events.go`; all pages in `docs/`, without the ADR notes | A | The guide pages | L |
| **C Finding** (#1033) | backend-lead | `target.go`, `text_selector.go`, `actionable.go`, `locator_probe.go`, `tools_dialog.go`; new `frames.go` (the one function that attaches); `tool_select.go`; `exec_resolver.go` (start option) | B's split | The agent fills an embedded payment form; asks when three "Delete" fit | L |
| **D Own tabs** (#695) | backend-lead | new `turn_scope.go`, `control_gate.go` (both cut out by B); `key.go`, `manager_lease.go`, `manager.go`, `tabs.go`, `manager_tabs.go`, `tab_open.go`, `tools_handover.go`; `pkg/agent/loop.go`, `loop_browser.go`, `browser_deferral.go`, `session_worker.go`; `loop_run_turn_tools.go` **until step 2 is merged** | B's split | The agent works on while you drive | L |
| **E Pages and network** | backend-lead | `tool_navigate.go`, `address_check.go`; new `page_view.go`, `answer_rules.go`; `live_viewport_frame.go` | B's split; C for embedded pages | Back and forward, phone screen, imitated answers, true reasons for failed pages | M |
| **F Acting** | backend-lead | `tool_click.go`, `tool_press_key.go`, `tool_hover.go`, `tool_wait.go`; new `pointer.go`, `keys.go`, `captcha.go` | C; D for handover | Drag, right click, all keys, scrolling; you get the browser at a captcha | L |
| **G Reading and forms** | backend-lead | `tool_get_text.go`, `tool_type.go`, `tool_evaluate.go`, `tools_snapshot.go`; new `form_fill.go`, `page_log.go` | C; J for the password line | A whole form in one step; "why does my page not work?" | L |
| **H Files and pictures** | backend-lead | `tool_upload.go`, `tool_screenshot.go`; new `downloads.go`, `page_pdf.go`, `recording.go`; `capture_session.go`, `captureext/embedded/*` | C; T-02 for video | Upload, download, PDF, recorded runs | XL |
| **I Several steps** | backend-lead | new `tools_steps.go`, `pkg/agent/browser_steps.go`; `pkg/agent/loop_run_turn_tools.go` **from step 4** | B, D merged | Several steps in one call | M |
| **J Logins** | backend-lead; frontend-lead for the screens | Backend: new `tools_login.go`, `saved_login.go`, `page_storage.go`, `site_match.go`; `pkg/tools/request_secret.go`, `list_secrets.go`; `pkg/secretrequest/*`; `pkg/agent/secret_request_wire.go` (going on after the card); `pkg/credentials/*`; the delete paths of agents and workspaces (`pkg/gateway/rest_agents.go`, `rest_workspaces.go`, `pkg/sysagent/tools/agent.go`, `workspace.go`); all of `contracts/` and the generated files, also for N. For FR-043: `pkg/tools/auto_approve.go` (four tools; `autoPathCovered` stays unchanged); `pkg/config/defaults.go`; `pkg/coreagent/role_policies_adr090.go`, `seed.go` with its list of tool names, and that list's twin `pkg/gateway/gateway_sandbox.go::buildKnownBuiltinToolNames`; `src/lib/autoApproveAskGroups.ts`, `toolVisibility.ts`; dated notes in ADR-092, ADR-075 (D2.6), ADR-085 (D3) and ADR-055 (browser tabs). Screens: `SecretRequestCard.tsx`, `AgentPrivateSecrets.tsx` | C, E, G for typing and loading | The card for a website login; the agent signs in by itself; with Auto-approve on, uploads and page scripts no longer ask | L, S |
| **N Logins in scheduled tasks** | backend-lead; frontend-lead for the screens | Backend: `pkg/task/task.go`, `store.go` (one place clears approvals when the agent changes), `fieldrules.go` (`approved_login_references` for persons only), new `approved_logins.go`; `pkg/taskwire/task.go` (what screens and `get_task` read); `pkg/tools/task.go`, `task_create_fields.go`, `task_update_fields.go`; `pkg/gateway/rest_tasks.go`, `rest_task_wire.go`, `middleware/person_session.go`. Screens: new `src/components/workspaces/TaskWebsiteLogins.tsx`; `src/components/calendar/CalendarEventSlideOver.tsx`, `src/components/workspaces/TaskDetailPanel.tsx` | J's contract; J for the check at typing | "Website logins" in the Calendar entry; the Monday run signs in | M, M |
| **K Tool texts** | prometheus-prompt-engineer | new `tool_texts.go`; `pkg/coreagent/prompts_adr090.go` | B's split; final options of each step | Agents use the new abilities without being told | M (text) |
| **L Tests** | qa-lead, two authors: "logins and permissions" (FR-023, 024, 041, 043, 051); "pages" (everything else, and the shared test pages) | After "UPGRADE GREEN" all `*_test.go` in `pkg/tools/browser`; from the start all other tests, `*.test.ts(x)`, test pages, permission lists used as test data | This spec checked | Nothing; every row is proven | XL: 257 scenarios |
| **M Measurement** | qa-lead, not one of L's authors | Nothing in the repository | Steps 2 to 5 merged | The numbers against Playwright | M |

### What can start today, before "UPGRADE GREEN"

Until then nobody but A writes in `pkg/tools/browser`, tests included. A then hands the folder to B and its tests to L.

| Package | Part that can start |
|---|---|
| A | Running |
| B | First version of the guide pages |
| H | Trial T-02, on a test page of its own outside the repository |
| J | Contract first; then the files for FR-043 with the four ADR notes, encrypted store, `request_secret`, going on after the card, both screens |
| N | After the contract: everything but the last check together with J |
| K | First version of all 20 texts as a text file, measured; it must exist before step 3 |
| L | Test pages; tests of N and of J's first part; the scenarios of step 2 as drafts outside the browser folder |
| M | "Before" numbers of live view and tools |

J and N name each other's functions once: J calls N's "is this login approved for this running task" right before typing; N reads the list of logins from J's store.

Files without a folder are in `pkg/tools/browser`.

**B starts with a pure move**, no behaviour change: `tools.go` and `tools_interact.go` become one file per tool (`tool_navigate.go`, `tool_click.go`, …), all descriptions go to `tool_texts.go`, `resolveTurnScope` to `turn_scope.go`, `controlledResult` to `control_gate.go`, `ValidateURL` from `manager.go` to `address_check.go`.

**K** starts with shortening the existing texts to the plan in "Size of the texts"; each step then adds its options within the limit.

```
A ──> B (split) ──┬─> C ──┬─> F ─────────────┐
                  │       ├─> G ─────────────┤
                  │       ├─> H ─────────────┼─> M ─> gate ─> UAT ─> landing
                  ├─> D ──┼─> I ─────────────┤
                  ├─> E ──┴─> (view, rules) ─┤
                  └─> K (from B's split to the end)
contract ──> J store, card ──> J typing (after C, E) ─┤
        └──> N tasks, screen ──> check at typing ─────┘
L writes each step's failing tests before its code
```

The longest chain is A, B, C, H, M; J is second.

### What of the half-finished #1033 work is kept

Kept from `landing/browser-1033`: the early check of the selector (FR-033), the refusal with a list of matches (FR-015, extended by embedded pages), one look at the page instead of repeated questions, safe passing of the agent's text into the page, and its tests. Dropped: "cannot act inside embedded pages yet", and looking into pages of other sites by script. Open rest: G (FR-028, 029), H (FR-030), E (FR-031, 032).

The site match and the store (J) and the approval for tasks (N) are read by the security reviewer from their first version.

---
## Traceability Matrix

Row "A1" is row 1 of table A in the coverage list. Tests are named after the scenarios (`TestParity_S001_1_…`). UAT and DOC numbers without their prefix.

| Requirement | Ability | Row or source | Story | Scenarios | Count | Step | Package | UAT | DOC |
|---|---|---|---|---|---|---|---|---|---|
| FR-001 | Upload | A1 | US-1 | S-001.1 to .11 | 11 | 3 | H | 07, 09 | 2, 5 |
| FR-002 | Download | A2 | US-1 | S-002.1 to .14 | 14 | 3 | H | 08 | 2, 5 |
| FR-003 | Back and forward | A3 | US-2 | S-003.1 to .5 | 5 | 3 | E | 27 | 7 |
| FR-004 | Click options | A4 | US-2 | S-004.1 to .6 | 6 | 3 | F | 27 | 7 |
| FR-005 | Drag and drop | A5 | US-2 | S-005.1 to .5 | 5 | 3 | F | 10 | 2, 7 |
| FR-006 | Keys | A6 | US-2 | S-006.1 to .6 | 6 | 3 | F | 13 | 7 |
| FR-007 | Scroll | A7 | US-2 | S-007.1 to .5 | 5 | 3 | F | 27 | 7 |
| FR-008 | Wait until gone | A8 | US-2 | S-008.1 to .3 | 3 | 3 | F | 27 | 7 |
| FR-009 | Screenshot of a part | A9 | US-2 | S-009.1 to .3 | 3 | 3 | H | 27 | 7 |
| FR-010 | Page messages | A10 | US-6 | S-010.1 to .3 | 3 | 4 | G | 15 | 3, 7 |
| FR-011 | Network list | A11 | US-6 | S-011.1 to .5 | 5 | 4 | G | 15 | 3, 7 |
| FR-012 | Screen of the page | A12 | US-6 | S-012.1 to .6 | 6 | 4 | E | 16 | 3, 7 |
| FR-013 | PDF | A13 | US-1 | S-013.1 to .4 | 4 | 4 | H | 17 | 3, 7 |
| FR-014 | Embedded pages | B14 | US-3 | S-014.1 to .13 | 13 | 2 | C | 02, 30 | 2, 7 |
| FR-015 | Several matches | B15 | US-3 | S-015.1 to .6 | 6 | 2 | C | 03 | 7, 8 |
| FR-016 | Web components | B16 | US-3 | S-016.1 to .3 | 3 | 2 | C | 27 | 2, 7 |
| FR-017 | Own tabs | B17 | US-4 | S-017.1 to .22 | 22 | 2 | D | 05, 06 | 1, 7 |
| FR-018 | Right reason, clearing | B18 | US-3 | S-018.1 to .2 | 2 | before; 2 | C | 04 | 8 |
| FR-019 | Off means off | B19 | US-8 | S-019.1 | 1 | before; 2 | B | 26 | 2 |
| FR-020 | Whole form | B20 | US-2 | S-020.1 to .8 | 8 | 3 | G | 11 | 2, 7 |
| FR-021 | Long pages | B21 | US-3 | S-021.1 to .6 | 6 | 3 | G | 12 | 7 |
| FR-022 | Several steps | B22 | US-6 | S-022.1 to .11 | 11 | 4 | I | 23 | 5, 7 |
| FR-023 | Keep and load a login | B23 | US-5 | S-023.1 to .11 | 11 | 4 | J | 20, 21 | 4, 5 |
| FR-024 | Website login by card | B24 | US-5 | S-024.1 to .18 | 18 | 4 | J | 18, 19, 22 | 4, 8, 9 |
| FR-025 | Imitated answers | B25 | US-6 | S-025.1 to .7 | 7 | 5 | E | 24 | 3, 7 |
| FR-026 | Recording | B26 | US-6 | S-026.1 to .7 | 7 | 5 | H | 25 | 3, 7 |
| FR-027 | Captcha | B27 | US-7 | S-027.1 to .6 | 6 | 3 | F | 14 | 2, 8 |
| FR-028 | Honest script results | #1033, 2 | US-3 | S-028.1 to .3 | 3 | 2 | G | 15 | 7 |
| FR-029 | Size limit of results | #1033, 4 | US-3 | S-029.1 to .2 | 2 | 2 | G | — | 7 |
| FR-030 | Path of files | #1033, 5 | US-1 | S-030.1 | 1 | 2 | H | 17 | 7 |
| FR-031 | Name not found | #1033, 6 | US-3 | S-031.1, S-042.1 | 1 | 2 | E | 04 | 8 |
| FR-032 | Empty error page | #1033, 7 | US-3 | S-032.1 to .2 | 2 | 2 | E | 15 | 8 |
| FR-033 | Unreadable selector | #1033, lead | US-3 | S-033.1 to .2 | 2 | 2 | C | — | 8 |
| FR-034 | Reading in embedded parts | #1033, lead | US-3 | S-034.1, S-014.6 | 1 | 2 | C | 02 | 7 |
| FR-035 | Library upgrade | #2341 | US-8 | S-035.1 | 1 | 1 | A | 01 | none: nothing visible |
| FR-036 | Tool budget | study | US-8 | S-036.1 to .2 | 2 | 2 to 5 | B, K | — | 6, 7 |
| FR-037 | Screenshot speed | study | US-8 | S-037.1 to .2 | 2 | 3 | H | — | none: only faster |
| FR-038 | Very long pages | study | US-8 | S-038.1, S-021.3 | 1 | 3 | G | 12 | 7 |
| FR-039 | Typing speed | study | US-8 | S-039.1 | 1 | 3 | G | 11 | none: only faster |
| FR-040 | File path check | brief, rule 3 | US-1 | S-040.1 | 1 | 3 | H | 09 | 5 |
| FR-041 | Passwords in results | B1 | US-5 | S-024.12, S-024.13 | (2) | 4 | J | 18 | 4 |
| FR-042 | Address check | as today | US-8 | S-042.1 to .2 | 2 | 2 | E | 04 | 8 |
| FR-043 | Permissions | founder | US-8 | S-043.1 to .4 | 4 | 2 to 5 | J | 07, 20 | 5, 6 |
| FR-044 | Fail fast | brief, rule 6 | US-3 | S-044.1 to .2 | 2 | 2 to 5 | B, all | 04 | 8 |
| FR-045 | Audit | ADR-075 | US-8 | S-045.1 | 1 | 3 to 5 | B | 18 | 5 |
| FR-047 | Live view unharmed | order | US-8 | S-047.1 | 1 | 1 to 5 | all, M | 01, 16 | none: unchanged |
| FR-048 | Finished | rule 8 | US-8 | S-048.1 | 1 | end | M, L | all | none: process |
| FR-049 | A person takes the wheel | architect | US-4 | S-049.1 to .7 | 7 | 2 to 5 | D, all | 01, 05 | 1 |
| FR-050 | Honest failures | architect | US-3 | S-050.1 to .2 | 2 | 2 to 5 | B, all | 09 | 8 |
| FR-051 | Login in a scheduled task | B2 | US-5 | S-051.1 to .20 | 20 | 4 | N | 28, 29 | 10, 8 |

**257 scenarios**, 209 of them for the 27 rows and the 7 additions. No requirement is without a scenario, a step and a package. Table-driven scenarios run many cases under one number.

---
## Assumptions

| No. | Assumption | If wrong |
|---|---|---|
| A-1 | #1995, #1302 and #2339 have landed before step 2 starts | Merge them into the branch first; their files belong to C, B and D |

## Clarifications

Decided by the architect; other choices carry their reason where they stand. The founder's own decisions are at the beginning.

| Point | Decision | Reason |
|---|---|---|
| New tools or options | Two new, the rest options, none folded, none retired | Few tools; a tool of its own only where the permission or the shape demands it; a saved permission keeps its meaning |
| Limits (500 MB, 40 fields, 25 steps, 20 rules, 200 pictures, 10 minutes) | Starting values, fixed in the program, no settings | Fewer settings; can be raised by a later change if someone meets them |
| Reload, middle click, list of device models | Not built | Not among the 27 rows; the same address again, three presets and own sizes are enough |

---

**Design check done. Next: the failing tests of step 2.**
