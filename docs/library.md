# Library and files

The Library is the file surface of every [workspace](workspaces.md): the images, videos, PDFs, audio, documents, and code that you and your agents put there. Use it to hand files to your team, to keep what your agents produce, and to share real folders from your Mac.

## What it is

A file explorer with a preview pane. The Library shows exactly one workspace at a time, the active one, and everything inside it: folders, files you upload, files your agents create, and any folder you mounted from your Mac. Click a file and the pane renders it: pictures display, video and audio play, PDFs open for filling and signing, HTML pages run live.

Ordinary files belong to the workspace. Mounted folders are your real files, shown where they live on your Mac; every edit writes to the actual disk. The text side of the Library is the [knowledge base](knowledge.md); this page is about files.

Files arrive three ways:

- You upload them with the **Upload files** action.
- You attach them in chat: each attachment also becomes a real file, filed in a hidden `.library` folder and kept for reuse. This holds for files you send in a [group chat](group-chats.md#images-and-files) and for files agents return in a group too. A file in a chat exists twice: the copy chats show, and this Library file. Deleting a group never deletes either.
- Agents create them as they work; everything an agent writes shows up here.

## When you would use it

- Upload a document the team should work on, then mention it in chat.
- Preview or download what an agent produced: a chart, a report, a built page.
- Fill in a form or sign a PDF without leaving Omnipus.
- Mount a folder your project already lives in, instead of copying it in.
- Review which folders a workspace can write to, and revoke one.

## How to open the Library

1. Click **Library** in the sidebar. The panel opens on the files of the active workspace, the one your current chat belongs to. If no workspace is active yet, it opens the default workspace (or the first one if none is marked default) without changing your chat; with no workspaces at all it says **No workspace yet**.
2. From a workspace, select its **Library** panel toggle in the workspace bar (or the panels menu on a narrow bar). The panel opens already inside that workspace's files, the same as the sidebar entry. There is no Library button in the chat header.

The Library shows only the active workspace. There is no list of all workspaces and no way to move above the workspace's top folder; to see another workspace's files, switch workspace in the sidebar. **Move** and **Copy** can still send a file to another workspace; you stay where you are.
3. Select **Expand Library panel** in the panel heading for a full-screen Library. In a normal browser tab, this opens a new tab or switches to a tab Omnipus recognises as already showing it. In an installed app or standalone Chrome window, it uses the same window instead; **Back to chat** returns there with Library re-docked. A newly opened tab carries the current workspace and the selected file, if any, in its address. With no file selected, the browsed subfolder is not carried over. The docked panel closes after the handoff. Use **Back to chat** to leave the full-screen view; [panels beside chat](using-omnipus-ui.md#panels-beside-chat) explains how the panel is restored and the same-tab fallback.

## Links from chat

When an agent mentions a file in its reply, the file name can be a link. Select it (or press **Enter** on it) and the Library opens beside the chat on that file. Knowledge notes and bases work the same way: a note opens with its side rail and a `.base` file opens as its preview. The link works the same while the reply is still being written and after it has finished.

- **Which workspace.** A link written as `omnipus://file/<workspace>/<path>` names its own workspace. If that is not the active workspace, selecting the link switches your workspace to it, the same way picking it in the sidebar does: the chat changes to that workspace's chat and the Library opens the file. A message you typed but did not send stays in the chat you left, and a short notice says so; files you attached from the Library to that unsent message are removed, because they belong to the old workspace. A link to a workspace that does not exist switches nothing: the Library names the missing workspace and offers a button to open the Library of your current workspace. The exception is a workspace that was deleted after your workspace list last loaded: Omnipus still switches to it, then the Library shows **Could not load this folder.** with **Retry**, because the list that Omnipus checked is out of date. Reload the page to get an up-to-date list. A plain file path such as `notes/plan.md` opens in the workspace the chat belongs to. In Omnipus's own chat, and in a chat that belongs to no workspace, a plain path stays plain text; full `omnipus://file/` links still work there.
- **When the workspace list cannot load.** If Omnipus cannot load your list of workspaces, a link to another workspace that is not already in your sidebar cannot be checked. The Library then opens showing **Could not load workspaces.** with **Retry**, not a message that the workspace does not exist, and it shows no workspace's files. Selecting the link again does not switch your workspace. Select **Retry**: once the list loads, Omnipus switches to the link's workspace if it exists, or names it as missing if it does not.
- **A file or folder that is not there.** When a link or a Library address names a file or folder that does not exist in the workspace, the Library says so above the listing: **"notes/old.md" was not found. Showing the folder that would contain it.** When even the folder that would hold it is gone, the Library shows the nearest folder that still exists, at the least the workspace's top level, and says **"gone/dir/old.md" was not found. Showing the nearest folder that exists.** One slash at the end of an address is ignored, so `notes/` opens the folder `notes`. A folder that cannot be loaded for another reason, such as a server error, shows **Could not load this folder.** with **Retry** instead.
- **What the link really opens.** If the words you see are not the file's name or path, the real location follows them in muted text, for example **W / secrets/payroll.xlsx**, so you can check it without hovering.
- **Open outside the panel.** Modified clicks, including Ctrl-click or Cmd-click, Shift-click and middle-click, follow the full-page Library address using your browser's normal link behavior. Omnipus leaves those clicks to the browser rather than forcing a new tab.
- **Unsaved edits.** If the Library or Mail has unsaved changes, you are asked before it moves; **Cancel** leaves everything as it was. While that question is open, further link clicks are ignored.
- **Missing or not yours.** A file that is gone shows the Library's usual "file not there" landing. A workspace you cannot open shows the Library's usual message and no file content. Opening a file that is already shown re-reads it. If that read fails, the text you see stays on screen (including unsaved edits) with the notice **Could not refresh this file — showing the earlier version.** If the file has been removed, the notice says **This file is no longer in the Library — showing the earlier version.** The notice stays until the file is opened successfully again.
- **Not every path is a link.** Ordinary relative links that do not name a file (such as `README`, `docs/` or `#section`), web links that are not `https`/`http`/`mailto`, and names containing invisible or direction-changing characters stay as plain, struck-through text. A file outside every Library, such as an agent's private folder, is given as its full path with no link. Web links still open in a new tab.
- **File rows in chat.** When an agent writes, edits or appends to a workspace file, the file name in that step's row is the same kind of link once the step has succeeded and the file is in a Library. A step that failed, or a file outside every Library, shows the name as plain text.
- **Chat-link handling is limited to chat.** The file links described here are enabled in agents' chat replies and question-card context. Received email and Library previews do not interpret `omnipus://` links as chat-file links. Existing links between knowledge notes keep their normal note-relative behavior.

## When an agent opens the Library for you

An agent can ask to show you a file in its own workspace while it is answering.

- **You are looking at the chat** (the browser tab is visible and this chat is on screen): the Library opens beside the chat on that file. Your typing position stays where it was, and screen readers hear **Opened &lt;name&gt; in Library**. It replaces another side panel such as Calendar or Mail, unless that panel has unsaved changes. On a phone it opens the same way and covers the chat.
- **The live browser is open beside the chat.** It stays open, and you can choose **Open** in the chat notice to show the file in the Library instead.
- **This tab is not watching the chat, or there are unsaved edits.** A tab is watching when the browser reports it visible and this chat is the active chat view on screen. If the tab is hidden, you are on another page or in another chat, the outgoing Library or Mail panel has unsaved edits, or a discard decision is already pending, the request does not open the Library. A notice at the top of that chat reads **The agent wants to show you &lt;name&gt;** with **Open** and **Dismiss**. **Open** uses the usual unsaved-edit check before opening the Library; cancelling that check keeps the current editor. **Escape** dismisses the notice while your focus is inside it. Each chat shows at most one notice; a newer one replaces the older. Switching keyboard focus to another application is not itself a check: a browser tab that still reports itself visible can still auto-open.
- **Never later, never on reload.** Notices are not saved: reloading the page clears them, and reloading or reconnecting never opens the Library by itself. A tab that was offline when the agent asked does nothing when it reconnects. A request for another chat leaves its notice in that chat, where you see it when you return.

The tool call behind this is hidden in the conversation when it succeeds; a refusal stays visible. At the **Normal** detail level every call also shows as a short line; **Verbose** and **Debug** add each call's result (see [Detail levels](using-omnipus-ui.md#detail-levels)).

## Open in Library on sent files

When an agent sends you a file from its workspace, the file card has **Open in Library** next to the download button. It opens the docked Library on that file, asking first if there are unsaved edits. A workspace image gets the same button below it; its own image toolbar is unchanged. A file or image that is not in any Library has no extra button. Files sent over other channels, such as Telegram or email, arrive on their own with no Omnipus link.

A sent file does not expire, so its card and download keep working after a reload. The card does not appear on messages you load further back in the chat, and if the file is no longer on record, the chat still opens with only that card left out.

## Pictures an agent creates

A picture an agent makes with `create_image` is saved in the folder `images` of the agent's working folder, as a new file each time. When that folder is in a workspace Library, the picture in the chat can be opened in the Library, like a sent file. When the working folder is not in any Library, the picture is still saved and the agent is told so, but it has no Library link.

When you attach a file from a Library to a message, the agent is told the real path of that file, so it can open and change that same file. If the agent cannot read the file, or the file is gone, the agent gets no path and is told to ask you to attach it again. For a file in another workspace the agent gets no path and is only told that the attachment is unavailable.

## How to add files

1. Open the Library and navigate into the workspace and folder you want the files in.
2. Click the **+** create menu and choose **Upload files**.
3. Pick one or more files. They land in the folder you were viewing and keep their names. A name collision gets a numbered suffix: `report (2).pdf`.

The chat composer's **Attach from library** button lists what this workspace already holds, so a new conversation can reuse an earlier upload. Turn on **Show hidden** in the panel header to see the `.library` folder where chat attachments are filed.

## How to fill in and sign a PDF

1. Click a PDF in the tree. It renders page by page, with zoom controls.
2. Switch to **Edit** with the pencil toggle at the top of the pane. Fillable form fields become active: type into text fields, tick checkboxes, pick from dropdowns.
3. Click the signature button to draw one and place it on the page you are viewing; it shows a remove control until you save.
4. Click **Save**. Entries and signatures are written into the PDF itself, so it re-opens everywhere showing them.

A PDF with no fillable form fields says so, and drawing a signature is still offered.

## How to mount a folder from your Mac

1. Open the Library inside the workspace that should get the access; mounts belong to one workspace.
2. Click the **+** create menu and choose **Add a folder from your Mac**.
3. Browse the folders Omnipus lists, or type the path; a web page cannot open the Mac's own folder picker.
4. Read the verdict shown before you commit:
   - **Scoped**, the normal case: this folder and what is inside it.
   - **Broad**: your home folder, the disk root, or `/tmp`; adding one takes a second, explicit **Add anyway** click.
   - **Refused**: Omnipus's own data folder, system folders such as `/etc` and `/usr`, and any folder that is, lies inside or contains a [document preview program folder](documents.md#what-previews-need). That last rule also refuses a folder that would otherwise be Broad, such as the disk root, because a mount of it would let agents write into the program folder. The picker says `Contains or lies inside a document preview program folder — agents can never write there.`
5. Click **Add folder**. The folder appears in the tree with the mount icon and its real path. The workspace's agents can now read and write it. Agents can change and delete files in a connected folder without asking, as far as your account may — they can delete anything in it, all of it included, but they can't delete or move the folder itself. A warning that appears after adding means the folder is already mounted: unmount it before you choose a smaller folder.

```mermaid
flowchart LR
  You[You] -->|mount once| Mac[Folder on your Mac]
  Mac -->|appears in| Tree[Library tree]
  Tree -->|agents read and write| Mac
  You -->|unmount anytime| Tree
```

Mounting wires a real folder into the workspace; unmounting removes access without deleting anything.

To review grants, open the **+** menu and choose **Manage mounted folders**: each mount is listed with its real path. A wide one, such as your home folder, carries a **Broad grant** mark. **Unmount** removes access; your files stay exactly where they are.

**An agent can ask to connect a folder too.** An agent can ask you to connect a folder; with Auto-approve on it asks once, and after your yes the folder is connected. It stays connected until you unmount it. In God Mode it connects the folder without asking. If you don't want that, set `request_mount` to Deny.

## How to search

The search bar above the file list searches the folder you are in and every folder below it, in the active workspace only. It matches file and folder names and the words inside text files; the contents of PDF and Office files are not searched. Text longer than 1,024 characters is not searched: the bar asks you to shorten it. Inside a [knowledge base](knowledge.md) the bar searches the whole knowledge base instead and shows no filters.

**How words match.** Type several words and only files containing every one of them are listed. The words can sit anywhere in the file, not side by side; in a file's name, each word can appear anywhere in the name. Words are matched exactly as typed, with no wildcards or patterns. Letter case is ignored unless you type a capital letter, which makes the whole search match case exactly.

**What is never searched.** The search never looks at hidden files or inside hidden folders (names starting with a dot, such as `.library`), or at anything a `.gitignore` or `.ignore` file leaves out, even when **Show hidden** is on. When that leaves files out, the line under the results counts them, for both reasons, as "skipped by .gitignore/.ignore".

In a folder with many thousands of files, a search can stop early; the result then says so. Search in a smaller folder to see everything.

### Filters

In an ordinary folder or a mounted folder, four filters sit under the search box:

| Filter | Choices |
|---|---|
| **Type** | Documents, Spreadsheets, Slides, PDFs, Images, Code, Other. Choose any combination: a file matches when it is any of the chosen types. |
| **Modified** | Any time, Today, Last 7 days, Last 30 days, Last 12 months, Custom range… |
| **Created** | The same choices as Modified, for the day the file was created. |
| **Size** | Any size, Under 100 KB, 100 KB – 1 MB, 1 – 10 MB, 10 – 100 MB, 100 MB and up |

**Type** goes by the file's extension, the part after the last dot, with letter case ignored, so `IMG_0001.JPG` is an image:

| Type | Extensions |
|---|---|
| Documents | doc, docx, odt, rtf, txt, md, markdown, pages |
| Spreadsheets | xls, xlsx, xlsm, ods, csv, tsv, numbers |
| Slides | ppt, pptx, odp, key |
| PDFs | pdf |
| Images | png, jpg, jpeg, gif, webp, svg, bmp, tif, tiff, heic, heif, avif |
| Code | go, py, js, jsx, ts, tsx, mjs, cjs, java, kt, swift, c, h, cpp, hpp, cs, rs, rb, php, sh, bash, zsh, ps1, sql, html, css, scss, json, yaml, yml, toml, xml |
| Other | any other extension, or none (`README`, `archive.tar.gz`) |

**Dates** count in calendar days on your computer's clock. Today starts at midnight today; Last 7 days starts at midnight six days ago, so it covers today and the six days before; Last 12 months starts on the same date a year ago, or on 28 February when today is 29 February. **Sizes** use 1 KB = 1,024 bytes, as the file list does. Each size choice includes its lower edge, so a file of exactly 100 KB counts as 100 KB – 1 MB.

**Custom range.** Choose **Custom range…** in Modified or Created, pick a start date, an end date or both, and select **Apply**. Both days you pick are included; leave one side empty for an open-ended range. A start date after the end date is refused with a message under the end date. **Cancel**, the close button or Esc leaves the filter as it was.

**Filters work together.** A file is listed only when it passes every filter and contains your words. While any filter is set, only files are listed: folders are still searched through, but never shown as results. To open a folder from the list, clear the filters first. If words are still in the search box, only folders with a matching name are listed. The path at the top still takes you up.

**Filters alone list files.** Leave the search box empty, choose PDFs, and every PDF under the folder is listed, sorted by path. If more files match than one search returns, the list is cut short and a note says the search stopped early.

### What the results tell you

- With filters, a line above the results names the folder, your words and every filter in use, and ends "Only files are shown." With no filter it reads, for example, "Searching file and folder names under “Finance” — not note contents. This folder is not inside a knowledge base."
- A file can appear twice: once because its name matches, and again, with the matching line shown, because its text matches. The name match comes first.
- Each file shows its size and when it was last changed. While a Created filter is on, it also shows the day it was created.
- The line under the results counts files that were searched but left out, for example "3 outside the type filter" and "5 outside the date or size filters".
- After you change a filter or the words, the earlier results stay on screen with **Showing previous results while searching…** until the new answer arrives; the line above them still describes the earlier search.
- When nothing matches, the bar says so: "No results for “budget” with these filters.", or with an empty search box, "No files under “Finance” match these filters."

**Creation dates.** Not every disk records when a file was created; some network drives and some Linux disks do not. Mac and Windows disks normally record it; on Linux it depends on the system and the disk's format. A file whose creation date is unknown never matches a Created filter, and the bar says how many were left out for that reason, for example "3 files have no creation date and were left out." The count covers every file that passed the other filters, whether or not it contains your words. Creation dates are read only while a Created filter is set.

**Clearing filters.** **Clear filters**, next to the filters, removes all four at once. To remove one, choose **Any time** or **Any size** in its menu, or **Clear filter** at the bottom of the Type menu.

**How long filters last.** Filters stay while you type, clear the words, move between folders, and open a file and come back. They are cleared when you close the Library. Nothing is saved, and filters never appear in the address. In a knowledge-base folder the filters are hidden and not applied; they come back when you return to an ordinary folder.

Agents can search with the same filters through their `grep` tool; see [tools](tools.md).

## What the preview shows

The preview pane picks its surface by file type.

**Where the preview appears.** In a full Library tab the preview sits to the right of the file list; in the side panel it sits below the list. On a phone, or any window narrower than 680 pixels, the Library shows one thing at a time: select a file and its preview fills the Library, with a **Back to files** arrow at the left of the preview header in place of the close button. Back returns you to the list exactly as you left it, including the folder you were in, any search you typed and any [filters](#filters) you chose. Making a wide window narrow while a file is open switches to this one-at-a-time view straight away.

| File type | What you see | What you can do |
|---|---|---|
| Images (PNG, JPEG, GIF, WebP, SVG, and more) | The picture | Download |
| Video (MP4, WebM, MOV, and more) | Plays inline | Download |
| Audio (MP3, M4A, WAV, FLAC, and more) | Plays inline | Download |
| PDF | The rendered document | Fill fields, sign, save into the file |
| Word, PowerPoint (`.docx`, `.pptx`) | The document's pages or slides, drawn in your browser | Scroll; download the original from the row menu |
| Excel (`.xlsx`) | The workbook as a sheet grid, with sheet tabs and a formula bar | Scroll, switch sheets, select cells; download the original from the row menu |
| HTML page | The page running live, in a sandbox | Edit shows the markup source |
| Text and code | Highlighted text | Edit and save in place |
| Notes, records, views | The knowledge surface | See the knowledge base page |
| Everything else | A details card | Download |

### Office documents

A `.docx` or `.pptx` file is drawn in your browser, inside a sealed-off frame, with no conversion. The view is read-only: there is no Edit, no form filling and no signing, and nothing is ever written back to your file. **Download** in the file's row menu gives you the original document.

- **Word** shows the document as it reads, page after page, breaking pages only where the file itself stores a break. Comments and tracked changes are not shown. On a narrow window the pages are scaled down to fit the width; they are never scaled up.
- **PowerPoint** shows the slides one below the other, each fitted to the preview. Slides are drawn as you scroll to them.

**What is not shown.** Anything the preview cannot draw gets a visible **Not shown in preview** mark in its place, never an empty gap:

- in Word, charts, SmartArt, shape groups and web content stored inside the file;
- in PowerPoint, pictures and media the file only links to (they are never fetched), formats the viewer does not support, parts that fail to draw, and pictures stored only as EMF or WMF drawings. A slide that cannot be drawn at all says so, for example **Slide 3: not shown in preview**.

**When the file cannot be shown.**

- **Too large.** Files over 50 MB are not previewed. The size is checked before anything is downloaded, and again on what arrives. The preview says so and offers the original as a download.
- Otherwise a card reads **This document could not be displayed.**, gives the reason, and offers **Try again** and **Download**. The reasons are: the file may be damaged or password-protected; the file could not be downloaded; or opening it, download and drawing together, took longer than 120 seconds.

[Mark & ask](#mark-an-area-and-ask-the-agent) works in these previews too.

### Excel workbooks

A `.xlsx` file opens as a grid, drawn in your browser, with no conversion. You see the sheet tabs, the cells with their formatting, and a formula bar that shows the selected cell's formula. The view is read-only: you can scroll, switch sheets and select cells, but there is no Edit, sort or filter, and nothing is ever written back to your file. **Download** in the file's row menu gives you the original workbook.

**Formulas.** A result saved in the file is shown exactly as saved. Files written by agents or other programs often store formulas without results; the preview calculates those when it opens, so you see numbers instead of empty cells. `NOW`, `TODAY`, `RAND` and `RANDBETWEEN` are calculated only when the file saved no result for that cell; the preview calculates them when it opens and never writes them back. A result the file already saved is shown as saved, for these functions too. A formula the preview cannot calculate shows its formula text instead, for example `=XLOOKUP(A2,…)`. That happens for:

- a function the preview does not know;
- functions that could reach the internet or other programs, such as `WEBSERVICE`: they never run;
- a reference to another workbook, a circular reference, or a formula whose result is an error;
- a formula that uses a date or time function in a workbook saved with the 1904 date system (some older Mac workbooks), for example `DATE`, `TODAY`, `NOW`, `TEXT`, `TIME`, `HOUR`, `MINUTE` or `SECOND`, because the result would be a wrong date or time;
- a formula over a range of more than 4 million cells (for example a whole-sheet range): reading it would hold up the preview. A note says so: "Formulas that read a range of more than 4,000,000 cells are not calculated in this preview, so they show their formula text; Excel shows their results.";
- a cell that depends on any of these.

**Array formulas and long chains.** An array formula that fills one cell is calculated like any other formula. An array formula that fills several cells (an older Ctrl+Shift+Enter formula over a range) is not calculated: when the file saved its result, that result is shown; when it did not, the formula's first cell shows its formula text, and the other cells of its range show only what the file saved for them. A long chain of formulas that each use the one before, for example a running balance down a thousand rows, is calculated in full however long it is; only the three-second limit below can stop it, and a chain that loops back on itself counts as a circular reference. No note lists the cells that show formula text: you see it in the cell itself, and the formula bar shows the whole formula. The only note about which cells were calculated is the one for the time limit.

Calculation stops after about three seconds so the preview stays quick. One note above the grid then names the row and sheet where it stopped: "Calculation stopped early at row N of “Sheet” to keep the preview quick. Formulas from there on, including those on any later sheets, show their formula text; Excel shows their results." Formulas from that row on show their formula text, and so do formulas on later sheets that the file saved no result for, because the three seconds cover the whole workbook. Excel shows all the results. (An agent's picture of the sheets words this note differently; see [How agents preview documents](documents.md#how-agents-preview-documents).)

**Colours.** Colour scales and "greater than" / "less than" rules (including "or equal to") are shown as cell colours. As in Excel, a text cell counts as greater than any number. A cell whose rule compares it with an error, or with a formula shown as text, is left uncoloured. When a colour scale covers a cell whose value the preview does not know (an error, a formula shown as text, or a value it cannot read, such as a date), that cell is left uncoloured and the other cells of the scale are still coloured; but the unknown value may be the scale's lowest or highest, so those other colours may differ from Excel's. The note names errors and formulas shown as text; it does not name dates. A greater-than or less-than rule that changes only bold, italics, borders or the like is not drawn, and the note says so. Greater-than and less-than rules are checked on the first 200,000 empty cells of a sheet only; the empty cells after that are not coloured, even where Excel colours them, and the note says so. Colouring shares the three-second limit with the formulas: when time runs out, the note says colour rules are not shown from that point on. Other conditional formatting (data bars, icon sets, top and bottom rules, formula rules and the like) is not shown.

**What the preview says it does not show.** A note above the grid lists what is left out: conditional formatting it does not draw, colour rules it could not work out, macros (never run), and parts of the file that could not be read. When parts could not be read, some cells may look empty and calculated results may be wrong; open the file in Excel to see all of it. The viewer's own note may still list conditional formatting even when the colour scales and greater/less-than rules are drawn.

**Charts.** Charts are not drawn. A note names each sheet with charts, how many, and the cell each one starts at, and names chart sheets; open the file in Excel to see them.

**When the workbook cannot be shown.** The preview says why and keeps **Download**:

- **Too large.** Workbooks over 50 MB are not previewed. This is checked before anything is downloaded.
- **Password-protected, or the old `.xls` format.** Not previewed.
- **Damaged, empty, or not really a workbook** (for example a CSV file renamed to `.xlsx`). Not previewed, with a sentence saying which.
- **Safety limits.** A workbook with too many cells or parts is not previewed.
- **The file could not be loaded** (for example a network problem). **Try again** loads it again.

### Mark an area and ask the agent

In the desktop app and on the hosted service, a Word, PowerPoint or Excel preview (`.docx`, `.pptx`, `.xlsx`) has a **Mark & ask** button (a crosshair) in the preview's header row. It lets you point at part of the file and ask the agent to change it, without describing in words where it is. When you run Omnipus yourself (the open-source version) the button is not shown.

1. Press **Mark & ask**. For Word and PowerPoint it stays grey while the file is still loading. It is not shown for a workbook that cannot be previewed. Press it again to stop marking.
2. Mark the place:
   - **Word**: select the text with the mouse or the keyboard. Text that is already selected when you press the button is marked at once.
   - **PowerPoint**: click a shape on a slide. If shapes overlap, the smallest one under the pointer is marked. A click where there is no shape says so, and hidden shapes cannot be marked. While you are marking, a click never follows a link in the slide.
   - **Excel**: select the cells.
3. A small form opens at the bottom of the preview. It shows the place, which you can edit, and, shortened and read-only, what will be sent with it. Type what you want changed and press **Send**. Send stays off until you have typed a request.

When the ask is sent, the form closes and a line says which chat it went to.

**What is sent.** The ask goes to the chat that is open, as one ordinary text message with no picture. It contains:

- the file's path in the workspace;
- the place, for example `Sheet "Sales", cells B2:F11`, `Slide 4, shape id 12` or `Selected text: "…"`;
- what is in the marked place: for Excel the text the preview shows in those cells (a cell covered by a merge is sent empty), for PowerPoint the shape's name and its text when it has them, for Word up to 200 characters of the text on each side of your selection, taken from the same paragraph, heading, list item or table cell, with the selected text marked inside it between `[[` and `]]`;
- your request;
- a closing note that names the place again and asks the agent to open the file at that path and find the place before it changes anything.

Marked cell values and shape text longer than 8,000 characters are cut, and the message says so. Marking and asking never change the file themselves; any change is made by the agent after it reads your message.

**One mark at a time.** A new mark replaces the previous one; what you typed in the request stays. **Cancel**, or Esc while you are in the form, discards the mark and stops marking. Closing the preview or opening another file also discards it, and stops a send that is still running.

**When the ask is not sent.** The form says why, and Send can be pressed again once the cause is gone:

- no chat is open;
- the agent is still answering in that chat (wait, then press Send again);
- you are not connected;
- the file changed, was renamed or was deleted since you opened it. **Refresh** reloads the file list, so a changed file shows its new version, and you mark again. If the file was deleted or renamed, the preview may keep showing the old copy until you close it; Send keeps saying the file is no longer here. Refresh discards the mark and your typed request;
- anything else goes wrong while sending (the form shows the reason);
- the mark is too large: at most 10,000 cells in Excel, at most 5,000 characters in Word. This is shown as soon as you mark, and Send stays off.

Except after **Refresh**, your typed request is kept when a send is refused or fails.

**When the chat belongs to another workspace.** The ask always tells the server which workspace the file is in. If the open chat belongs to a different workspace, the form still sends it, and the server refuses it: the chat then shows one plain sentence, "I couldn't take this request: this chat belongs to a different workspace than the file you marked. Open a chat in the file's workspace and send it again." The agent does not get the ask.

**An ask that comes back into the message box.** When an ask could not go out, its text is put back into the message box of the chat it was sent to. It still names the file's workspace when you send it again from there, as long as its first line, `File: <path>`, is still in the box. Editing your request, adding text, or switching to another chat and back keeps it. Deleting the `File:` line, or clearing the box, ends it: the text is then sent as an ordinary message of that chat. Omnipus matches that line by its exact text, so while another ask in the box has the same `File:` line, the workspace stays. If the box holds asks about files in different workspaces, Send does not send anything and says "I didn't send this: it points to files in different workspaces. Send them one at a time." The box stays unchanged: delete the asks you do not want to send, then send again. If two of the asks are word for word the same but come from files in different workspaces, Omnipus cannot tell which one you kept, so Send keeps refusing; clear the box and mark the file again.

## Mail attachments: temporary previews

Opening an attachment from [Mail](mail.md#attachments) previews it here **temporarily**: no file is created, it has no path, and it vanishes when you go back, close the panel, or reload. A bar reading **From mail: \<subject\>** stays above the preview with **Back to mail** and **Save to Library**; stored-file actions (edit, rename, move, download) are disabled with **Save to Library first.** until you actually save. Saving puts a real copy in the workspace (mail → mailbox → month) and enables **Open in Library**, which opens the Library on the saved file.

## Limits and things to watch

- **Office files are view-only.** Word and PowerPoint files (`.docx`, `.pptx`) open as pages (see [Office documents](#office-documents)) and Excel files (`.xlsx`) as a sheet grid (see [Excel workbooks](#excel-workbooks)); edit them in the applications you already use. Older `.doc`, `.xls` and `.ppt` files and other binaries such as ZIP archives show the download card.
- **Mark & ask sends text, not a picture.** The agent receives the path, the place, the marked content and your request, and reads the file itself. Desktop app and hosted service only. See [Mark an area and ask the agent](#mark-an-area-and-ask-the-agent).
- **Chat attachments are capped** at 100 MB per file.
- **Mail attachment previews are capped** at 25 MB per file; larger attachments download from Mail instead.
- **Saved mail HTML keeps its guard.** An HTML file saved from mail keeps its original bytes and renders with scripts off, with a notice saying so; **Allow scripts** turns scripts on for that one file only. An ordinary workspace HTML file is unaffected.
- **Mounts are real disk.** Edits inside a mounted folder change your actual files, the same ones your other apps open. Deleting one in the Library deletes the real file. On macOS and Linux, Omnipus refuses common shell commands that delete or move a mounted folder itself, but it does not recognize every spelling, and it does not check scripts, Python code or variables. On Windows there is no such check.
- **A mount's location is recorded once.** If you move or rename the folder on your Mac, its contents disappear from the workspace. Unmount and add the folder again at its new location.
- **Broad grants are wide.** Agents on the workspace can change files in a mounted folder, so mounting your home folder opens your personal files to them. The second click and the warning shown after adding it exist to catch this mistake when you connect a folder. The warning says: "Agents in this workspace can change files in this whole folder. Attach a smaller folder if you can." They don't appear when an agent connects the folder — it asks once with Auto-approve on, and connects without asking in God Mode; the list of mounted folders then shows the **Broad grant** mark on that folder.
- **Deleting outside connected folders is refused or asks.** A command that deletes files outside the workspace and its connected folders is refused. There are two exceptions, and both ask first: on a computer without folder protection, `rm` with the full path and no wildcard; and on one with it, `rm` with the full path in a place the protection leaves open for writing. While the protection is on, a command also can't create new files directly beside Omnipus's own data folder. See [security](security.md#what-auto-approve-runs-and-what-still-asks).
- **Ordinary deletes are permanent.** Removing a file from the workspace has no trash to recover from. A note inside a knowledge base moves to that knowledge base's trash instead.
- **Deleting a chat file deletes it everywhere.** A file that was sent or returned in a chat — a normal chat or a group — is marked **used in chats** in the list. Deleting it in the Library also deletes the copy chats show; the confirmation says so before anything is removed. If a chat still shows the file's card, trying to download it after deletion shows an error with **Retry**. A sent-file card that is absent after a normal-chat reload stays absent. This cannot be undone. Deleting a folder does the same for every chat file inside it. If the deletion fails part-way, the Library shows an error naming the file, the file stays listed, and choosing Delete again completes it.
- **What keeps the link.** Renaming the file or moving it inside the same workspace keeps the link to its chat copy. A copy of the file is a new file with no link. A file moved to another workspace loses the link and leaves its chat copy behind in the original workspace. Files uploaded before this version are linked only when Omnipus can match them to exactly one chat copy (same content and file name); otherwise deleting them removes only the Library file.
- **HTML previews run scripts in a sandbox** that cannot read your Omnipus session or call the API as you.

## Related pages

- [knowledge base](knowledge.md) — notes, records, and views: the text side of the Library.
- [workspaces](workspaces.md) — what a workspace is, and the panels around the Library panel.
- [previews](previews.md) — agent-built sites for review; unrelated to this preview pane.
- [agents](agents.md) — the agents who read and write these files.
