# Documents in chat

<!-- Draft sections: "Page previews in the chat" is drafted by the frontend
lead; the remaining sections of this page are drafted by the backend lead
("How agents preview documents" added with office-preview wave 2; the
component table under "What previews need" added with packaging).
docs-verifier audits the page against the code before landing. -->

## Page previews in the chat

When an agent previews a Word document (`.docx`), spreadsheet (`.xlsx`), slide deck (`.pptx`) or PDF with the `preview_document` tool, you see small images of the pages in the web chat, directly in the agent's reply. Each preview call gets its own group of page images, shown in page order. Every image has a caption such as "report.docx · page 3 of 12".

Page images appear only in the web chat. Replies sent through other channels (for example a messaging connector) do not include them.

| You do | What happens |
|---|---|
| The agent previews a file | While the tool runs you see the usual running tool card. When it finishes, the group of page images appears in the reply |
| The agent previews the same file again (for example after fixing it) | A new group appears. Earlier groups stay, so you can compare before and after |
| You reload the page or reopen the chat | Saved preview groups come back, once per preview call, with the latest saved result. Nothing is rendered again. If a Retry showed page images but could not save them to the chat, the previous saved result comes back instead |
| You delete the chat | The page images are deleted with it |

### Looking at a page up close

Select a page image (click it, or move to it with Tab and press Enter or Space) to open the enlarged page viewer.

| In the viewer | Key or control |
|---|---|
| Next page / previous page of the same group | Right arrow / Left arrow, or the **Next page** / **Previous page** buttons. On the first or last page of the group the key does nothing and the button is shown as unavailable |
| Download the page shown | **Download page** |
| Close the viewer | Escape, or the **Close** button |

The viewer only moves between the pages of the group you opened it from. When you close it, the keyboard focus goes back to the page image you opened, or to its group if that image is no longer on screen, or to the message box.

If one page cannot be loaded in the viewer, the viewer shows "Page n could not be loaded." with a **Retry** button. You can still move to the other pages.

### When some or all page images are missing

| What you see | What it means | What you can do |
|---|---|---|
| Some page images and the note "thumbnails stored: k of N" | Only k of the N requested page images could be saved | Ask the agent to preview the file again |
| A page image replaced by "Image unavailable" | That image could not be loaded into your browser (for example a dropped connection) | Use **Retry** on that image. A failure is reported once for the group, not once per image |
| The card "Page previews unavailable — the PDF renderer is not installed" | The program that turns pages into images is not installed. The agent still received the document or its text; you just get no page images | Follow the instructions on the card: re-run the Omnipus installer with the PDF renderer component, or register it with `omnipus pdf-renderer register <folder>`. This card has no Retry button |
| The card "Page previews unavailable — no browser is available to draw the pages" | A Word, Excel or PowerPoint file could not be drawn because no built-in browser is available. The agent still received the document's text | Make the built-in browser available (see [How agents preview documents](#how-agents-preview-documents)), then ask the agent to preview the file again. This card has no Retry button |
| The card "Page previews unavailable — the PDF renderer is damaged" or "… rendering the pages failed" | The page images could not be made this time. The agent may still have received the document itself, but no pages were rendered, so nothing was shown or checked visually | Select **Retry** on the card |
| The card "Page previews could not be saved" | The page images could not be saved. A first preview shows no page images; after a Retry, newly rendered page images may show beside this card until you reload. The agent may still have received the document itself | Select **Retry** on the card. The Retry outcomes below explain what happens next |

After you select **Retry**:

| Card shows | Meaning |
|---|---|
| "Retrying — rendering the pages again…" | The retry is being requested or is running. When rendering and saving succeed, its page images replace the card in the same group. If rendering fails, the card comes back with Retry. If saving fails, page images may appear beside "Page previews could not be saved" and Retry instead |
| "The file changed — ask the agent to preview again." | The file was changed after the preview, so the old preview cannot be retried. Ask the agent to preview the current file |
| "Retry failed: …" | The retry could not start, with the reason. For example "Retry failed: the PDF renderer is not available." You can try again unless you no longer have access to the chat or the file |
| "This file is outside the workspace Library, so its previews can't be retried here. Ask the agent to preview it again." | Retry works only for files in the chat's workspace Library (its work folder and mounted folders). The card then hides its Retry button |
| "This preview is no longer available." | The chat or this preview could not be found, for example because the chat was deleted. The card then hides its Retry button |
| The new page images, together with the card "Page previews could not be saved" | The retry rendered the pages and shows them now, but they could not be saved to the chat, so they will not be there after you reload the page. Select **Retry** again later to save them |

Retry works for files in the workspace Library: it renders the file you could open in the Library, checks that it is still the previewed version, and shows the page images to you only. The agent's model receives nothing from a retry.

### Screen readers

Page images are buttons named by their caption. When a new group arrives, a screen reader announces it once, for example "Preview of report.docx: 4 pages", "Page previews unavailable", or "Page previews could not be saved" when the page images could not be saved. Groups that were already there when you opened the chat are not announced again. In the viewer, each page change is announced as "Page n of N".

## How agents preview documents

An agent looks at a Word document (`.docx`), spreadsheet (`.xlsx`), slide deck
(`.pptx`) or PDF with the `preview_document` tool. It names the file in its
workspace and, optionally, the pages: `"3"` for one page or `"11-20"` for a
range of at most 20 pages. Without pages it gets the first 10.

What the agent's model receives depends on what the model reads, decided from
the model catalog:

| The model | It receives |
|---|---|
| Reads PDFs, and the PDF fits the media size limit | The whole PDF. No page images. This row is for PDF files only: an Office file is not converted to a PDF (see below) |
| Sees images, but does not read PDFs or the PDF is too large | Images of the requested pages, with a note when the PDF was too large |
| Reads text only, or the pages could not be made into images | For a PDF, the text of the requested pages; for an Office file, the whole document's text. At most 4 MiB either way, with the reason |

**An agent's pictures of Word, Excel and PowerPoint files are drawn by the
built-in browser.** (In the Library, your own browser draws them.) For a
`.docx`, `.xlsx` or `.pptx` file, `preview_document` does not convert the file
with LibreOffice. The built-in browser draws it instead. The built-in browser
is a Chrome that Omnipus finds the same way as for the agent's browser tools,
using only these `tools.browser` settings: `tools.browser.exec_path`,
`tools.browser.profile_dir`, `tools.browser.prefer_packaged` and
`tools.browser.trust_path_chrome`. When no Chrome is there, Omnipus downloads
one on first use if this machine can reach the internet. The browser opens the
same viewers you see in the Library and takes one picture per page (Word), slide
(PowerPoint) or sheet (Excel). The batch is counted in pages, slides or sheets
to match. The text comes from the same extractor `read_file` uses, so the
agent gets it with or without a browser. A model that sees images receives the
pictures together with that text; a model that reads text only receives the
text. For Excel, each sheet picture shows the top-left part of the sheet, and
the result adds one line per sheet:
`sheet <n> (<sheet name>): first <rows> rows and <columns> columns shown; read_file has all cells`
(or `top-left area shown` when the counts are not known). The
` (<sheet name>)` part is left out when the sheet has no name, and a long name
is cut at 80 characters. Hidden sheets are not pictured and not counted. When
formula calculation stops early (see
[Excel workbooks](library.md#excel-workbooks)), the picture of the sheet where
it stopped also says: "Calculation stopped early at row N to keep the preview
quick. Formulas from there on, including those on any later sheets, show their
formula text; Excel shows their results." The picture of every later sheet
says: "Calculation stopped early at row N of “Sheet” to keep the preview
quick, so formulas on this sheet that the file saved no result for show their
formula text too; Excel shows their results."
For a Word file without stored page breaks the pages are cut at page
proportions, and the result says the page breaks are approximate.

**When no built-in browser is available**, an Office preview is not refused:
the agent still gets the document's text, and the result says
`page images unavailable: no browser (<reason>)`, plus
`pages: not counted (no page pictures)` when the page count could not be taken
without pictures. In the chat you see the card
"Page previews unavailable — no browser is available to draw the pages", with
no Retry button, because a retry cannot succeed until a browser is there. To
get page pictures again, let Omnipus download a Chrome (the machine needs to
reach the internet) or set `tools.browser.exec_path` to an installed Chrome
(see [browser](browser.md)), then ask the agent to preview the file again.
`omnipus doctor` warns about this case with `WARN-PREVIEW-004`. A build of Omnipus
without the embedded web app has no page for the browser to open, so its
Office previews are always text only, with the same card. If the browser is
there but drawing fails, the card says "… rendering the pages failed" and
offers Retry.

**When an agent can change the built-in browser's files**, an Office preview
is refused, not answered with text only. Before Omnipus starts the browser for
a picture, and again right before it opens the pages, it checks the folder the
browser program is in (on macOS, the whole `.app`, in any letter case such as
`.APP`). If any agent can write to
that folder, the preview stops and nothing is started:
`preview_document: The built-in browser for Office previews is in a folder an agent can write (<access>); disabled until that access is removed.`
This means: an agent could swap the browser for a program of its own, which
would then run with Omnipus's own rights instead of the agent's limits. A
missing browser only costs the pictures, so it still gives the text; a browser
an agent can change is not used at all, and this call gives no text either.
The agent can still read the text with `read_file`. To recover, remove the
access named in the message (for example the mount, the
`tools.allow_write_paths` or `sandbox.allowed_paths` entry, or the write access
approved for a chat), or point `tools.browser.exec_path` at a Chrome in a
folder no agent can write, then ask the agent to preview the file again. When
`tools.browser.exec_path` is a bare name such as `chrome`, Omnipus checks and
starts the file of that name in its own working folder; it does not search
`PATH` for it. What "a folder an agent can write" covers, and what these checks
do not cover, is listed under [What previews need](#what-previews-need).

Within one turn, preview content shares a media budget: 64 MiB per turn,
256 MiB across all chats at once, and 32 MiB per request to the model. When a
newer preview needs the room, the oldest previews of the turn are dropped
first, and a single preview larger than 64 MiB is not kept at all; a request
that runs out of room sends the newest previews and leaves older ones out.
The agent sees a note in the tool result: a preview that was dropped or left
out says to call `preview_document` again, and one that was too large to keep
says so.

The model gets this content for the current turn only. In later turns the
conversation keeps the tool's result text, which says to call
`preview_document` again. The result text names the file and the first 12
characters of its fingerprint (so an edited file shows a new value), says
"pages a–b of N" ("slides a–b of N" for PowerPoint, "sheets a–b of N" for
Excel), names the next batch when there are more, and reports
whether the page images for you were stored.

Refusals, each starting with `preview_document:`:

| Message | Meaning |
|---|---|
| `unsupported file type; supported: .docx, .xlsx, .pptx, .pdf` | Other formats, including macro-enabled (`.docm`), template and older Office formats, are not previewed |
| `file content does not match its .<ext> extension` | The file is not what its name says |
| `file exceeds the 50 MiB preview limit` | Larger files are not previewed |
| `password-protected documents cannot be previewed` | Encrypted documents are refused |
| `the document has N pages` | The requested pages are all past the end. A range that runs past the end is shortened instead, for example "pages 25–30 of 30 (requested 25–40)" |
| `timed out after 120 s` or `stopped` | One preview may take at most 120 seconds, including waiting for its turn; Stop ends it at once |

The agent reads the file with exactly the access `read_file` has: a file the
agent may not read is refused with the same answer `read_file` gives.

When an agent opens a PDF with `read_file` (without asking for a line range),
its model receives the PDF in the same three forms as the table above: the
whole PDF, images of pages 1–10 with a note naming the next batch to request
with `preview_document`, or the text. `read_file` shows you no page images in
the chat; only `preview_document` does. If a file starts like a PDF (with
`%PDF-`) but its text cannot be extracted, for example because it is damaged
or is a scan with no text, `read_file` returns an error saying the text could
not be extracted. It tries this once and never returns the file's raw contents
as text; the model then gets no PDF and no page images from that call. A file
whose name ends in `.pdf` but that does not start like a PDF is not treated as
a PDF here: `read_file` handles it like any other file with that name (see
`read_file` in the [built-in tools reference](reference/built-in-tools.md)).

When you attach a PDF to a message and the agent's model reads images but not
PDFs, the model receives the PDF's text, images of its first pages, and the
path of a workspace copy it can pass to `preview_document` for later pages.
Rendering those page images may take at most 20 seconds per PDF, including
waiting for a free renderer; after that the model gets the text alone and the
note `page images unavailable: page rendering did not finish within 20 s`.
**Stop** ends the rendering at once.
One request carries at most 20 such page images, newest attachments first:
an older PDF past that limit reaches the model as its text with the note
`page images unavailable: newer uploads used this request's 20 page images or
32 MiB`.

The documents of the current message share 32 MiB per request: the PDFs (or
their page images) you attached to this message come first, then the
documents the agent opened with `preview_document` or `read_file` during its
answer, newest first. An attached PDF that does not fit reaches the model as
its text, with a note saying so. The newest document the agent opened always
reaches the model, at least as its text with a note naming the limit; older
ones that no longer fit say `pages not re-sent; call preview_document again`.
Screenshots and files from earlier messages do not count toward these
32 MiB. The model's limit on PDF documents per request counts every PDF in
the request, earlier messages included; past it, a document the agent opened
goes as page images or, when no page images go, as its text with a note naming
the count limit, and an attached PDF goes as its text.

If the provider rejects a request because it carries a PDF (for example
`PDF input for model 'm' is not available.`), Omnipus retries once with the
PDF's extracted text instead. This covers an attached PDF and a PDF the agent
read with `read_file` or `preview_document`. For the rest of that chat turn no
request carries a PDF again: the agent's model gets page images or the text.

### What previews need

Most installs already have both components. Word, PowerPoint and Excel
files open in the Library without either component, because your browser
draws them (see [Office documents](library.md#office-documents) and
[Excel workbooks](library.md#excel-workbooks)). LibreOffice is needed only for
a *switched-back format*: an Office format that a release switches back to the
older LibreOffice conversion, in the Library and for agents. In this version no
format is switched back. Agents' Office previews do not need either component: the built-in browser
draws them (see "How agents preview documents" above). The PDF renderer is
needed for page images of PDF files, and without it the agent still gets the
PDF or its text.

| How you installed Omnipus | LibreOffice and PDF renderer |
|---|---|
| One-line installer (Linux, macOS) | Installed by default, next to the binary: on Linux in `<install dir>/../share/omnipus/office` and `…/pdfium` (with the default `/usr/local/bin` that is `/usr/local/share/omnipus/`), on macOS in `<install dir>/../office` and `…/pdfium`. LibreOffice is always installed; skip the PDF renderer with `--without-pdf-renderer` (see [getting-started.md](getting-started.md)) |
| `.deb` / `.rpm` package | Included, in `/usr/share/omnipus/office` and `/usr/share/omnipus/pdfium` |
| Published Docker image | Included, in `/usr/local/share/omnipus/office` and `…/pdfium` |
| A Windows binary you built or downloaded as a test candidate | Not installed (the release has no Windows installer; Windows users normally run the Docker image). Install LibreOffice 26.8 yourself and register it; download `pdfium_windows_amd64.zip` from the release, unpack it, and register its `pdfium` folder (commands below) |

Components that came with the installer, a package or the image need no
registration: Omnipus finds them next to its own program and checks their
fingerprints before every use. Each one is a separate download in the
release, listed in its `checksums.txt`; the installer refuses a download
whose checksum does not match. The details below apply when you register
a copy yourself.

- **PDF files** need nothing extra to reach the model. Page images need the PDF
  renderer component. Without it the agent gets the PDF or its text, and the
  result says `page images unavailable: PDF renderer not installed`.
- **Office files** open in the Library in your own browser, and an agent's
  page images of them are drawn by the built-in browser. Neither needs
  LibreOffice.
  LibreOffice 26.8 is used only for a switched-back format. Register
  an installed copy with `omnipus office register <folder>` (on macOS the
  folder is `LibreOffice.app`); `omnipus office unregister` removes it. For a
  switched-back format without it, Office previews are refused with a message
  that says so; PDF previews still work.
- **On Linux, only a folder inside Omnipus's own folder can be registered**,
  for LibreOffice and for the PDF renderer. Omnipus's own folder is
  `/usr/share/omnipus` for the `.deb` and `.rpm` packages,
  `/usr/local/share/omnipus` for the one-line installer's default and the
  Docker image, `$HOME/.local/share/omnipus` when the installer put Omnipus in
  `$HOME/.local/bin`, and `<install dir>/../share/omnipus` for another
  installer folder. Put the program in a new folder inside it (for example
  `/usr/local/share/omnipus/libreoffice`) and register that folder. A folder
  elsewhere, such as `/opt/libreoffice26.8` where the official LibreOffice
  packages install, is refused, for example:
  `office not registered: LibreOffice folder /opt/libreoffice26.8 is outside Omnipus's own folder (/usr/local/share/omnipus); on Linux, Omnipus accepts only a LibreOffice inside that folder. Re-run the Omnipus installer, which puts LibreOffice in /usr/local/share/omnipus/office, or put LibreOffice in a new folder inside /usr/local/share/omnipus and register that folder`.
  A link that leads out of that folder, or into it from elsewhere, is refused
  too. Run the register command with the same `omnipus` program the service
  runs: Omnipus's own folder is worked out from the program that runs the
  command, so a second copy (for example a downloaded `omnipus` in `/tmp`)
  judges the folder against its own location and refuses it. On macOS and
  Windows registration is unchanged.
- A LibreOffice or PDF renderer registered on Linux outside Omnipus's own
  folder before this version is no longer used, even when the installer's copy
  is also installed. An Office preview of a switched-back format then says
  `Office preview is disabled: the registered LibreOffice folder <folder> is outside Omnipus's own folder (<own folder>); on Linux, Omnipus uses only preview programs inside it. Remove the registration with "omnipus office unregister", or put LibreOffice in a folder inside <own folder> and register that folder.`
  and `omnipus doctor` warns about it. Run `omnipus office unregister` (or
  `omnipus pdf-renderer unregister`) to use the installed copy again, or move
  the program into a folder inside Omnipus's own folder and register it there.
- Register an unpacked PDF renderer release with
  `omnipus pdf-renderer register <folder>`. Registration refuses a folder an
  agent can write, and Omnipus checks the fingerprints of both components
  before every use: a changed file disables the component until it is
  reinstalled or registered again.
- Registering LibreOffice never runs it: Omnipus reads the version from the
  installation's own files. A copy whose version files are missing is refused
  with `LibreOffice version unreadable`.
- On Linux with `sandbox.filesystem_model` set to `confined`, stop and start
  Omnipus (for example with your service manager) after installing,
  registering, moving or reinstalling a preview program; the in-app restart is
  not enough (see
  [Sandbox limitations](operations/sandbox-limitations.md#document-preview-programs)).
  Until then an Office preview of a switched-back format says
  `Office preview was installed or registered after Omnipus started. Stop and start Omnipus (for example with your service manager) to use it; the in-app restart is not enough in the confined sandbox.`
  and the registration commands print a reminder. If Omnipus was restarted
  from inside the app after the program was added, an Office preview of a
  switched-back format says
  `Office preview cannot read its program files (<reason>). If Omnipus was restarted from inside the app after this component was installed or registered, stop and start Omnipus (for example with your service manager); otherwise reinstall or re-register the Office preview component.`
- On macOS and Linux, a LibreOffice conversion (switched-back formats only)
  uses the fonts installed for all users and the
  fonts that come with LibreOffice. A font installed only for your user
  account is not used, and text in that font is shown in a similar font. To
  use that font in previews, install it for all users.
- "A folder an agent can write" covers these kinds of write access: agent and
  workspace folders, workspace mounts, the sandbox's allowed paths, the write
  allowances in `tools.allow_write_paths`, write access you approved for the
  rest of a chat, and the previewing agent's own access. A path that is a
  link into the component's folder counts as that folder.
- **Agents can never get write access to a program folder.** The program
  folders are every place a packaged component can sit, whether or not anything
  is installed there, plus each folder you registered. New write access that
  is, lies inside or contains one of them is refused where it would be created:
  - **A shell command that needs to write there**, under Auto-approve. No
    approval card appears, so neither **Allow** nor **Allow once** is possible.
    The command result is
    `Command blocked by safety guard (preview program folder): <path> — agents can never get write access to the <component> program folder <folder>.`
  - **A mount**, whether from the Library, the API or the `request_mount` tool,
    including a folder that merely contains a program folder, such as `/`. The
    reason is `that folder cannot be mounted: it is, contains or lies inside the <component> program folder (<folder>), and agents can never get write access there. Mount a folder that does not include it.`
    The folder picker greys the folder with
    `Contains or lies inside a document preview program folder — agents can never write there.`
    When `request_mount` finds this program-folder overlap before approval,
    no approval card appears, so neither **Add folder** nor **Always Allow**
    is offered: the agent gets this reason as the tool's result straight
    away. Only these program-folder refusals skip the card. A folder that the
    earlier Omnipus-data-folder or system-folder check refuses keeps that
    check's own reason, and the usual approval card may appear before the
    request is refused.
  - **A new or changed entry** in `tools.allow_write_paths` or
    `sandbox.allowed_paths`, on a settings save or a reload. Nothing is written
    and the current settings stay in force. The text is
    `config error: <field> entry "<entry>" would give agents write access to the <component> program folder <folder>; agents can never get write access there.`
    An entry Omnipus cannot reduce to a folder is refused too:
    `config error: <field> entry "<entry>": Omnipus cannot tell which folders it covers, so it may include a document preview program folder; write it as ^/<folder>(?:/\|$).`
    In Settings, **Sandbox & network**, a refused Save does not store the new
    path. When the refusal identifies one new entry from that Save, the entry
    leaves the list and returns to its own list's add box, with the reason
    under the box. For **Internal network addresses**, **Advanced (custom
    list)** opens to show that box. Text in an add box is not sent by the next
    **Save changes** unless you press **Add** again.

    Other changes sent with the refused sandbox request stay unsaved. The
    network proxy has a separate write on the same Save and can still save
    successfully.

    An entry returned to its add box is no longer part of the list. If the
    list is back to its saved value, it no longer counts as an unsaved or
    failed change. If no other draft remains, the Save bar closes; the reason
    under the input remains. A list that still has other unsaved edits counts
    as one changed setting.

    An already-saved refused path keeps its row. The reason appears under that
    row when the refusal identifies the row; otherwise it appears below the
    sandbox settings.

    For a new entry, if you typed something new in its add box or changed the
    submitted row while the Save was running, nothing is moved: your text and
    the lists stay as they are, and the reason appears below the sandbox
    settings. The same fallback applies when the refusal cannot be matched to
    one new entry. An earlier refusal does not replace newer text or remove a
    newer, different row.
- Access that was already there is not refused: settings in force when Omnipus
  started, entries a reload leaves unchanged, and a mount or a remembered chat
  approval made before the folder became a program folder. Omnipus checks for
  these before every preview. An otherwise usable component whose folder
  overlaps that access is turned off for everyone until the access is removed;
  the preview then says which access is in the way. A missing or damaged
  component keeps its usual message.
- **If you add one of these entries directly to `config.json`** (for example
  by editing the file by hand) while Omnipus is running, and it is not already
  in the settings in force, configuration saves through the flows below are
  refused with the same `config error: …` text while the entry remains in the
  configuration being saved. This can block an unrelated change too. Each
  refused configuration write leaves `config.json` unchanged. The affected
  actions are:
  - any settings change, adding or removing a channel, connected (MCP) server
    or mailbox, deleting a provider (the provider stays) or a workspace whose
    channels must be unbound (the workspace stays), rotating the gateway token
    and finishing onboarding;
  - **signing in**: the text appears only after the right password, so a wrong
    password still gets the usual answer; **changing your password**; and
    **signing out**: the screen still signs you out, but Omnipus could not end
    the session on the server;
  - **signing in to a provider**: the provider's sign-in is kept, and the text
    starts with `failed to configure signed-in provider: `;
  - **a channel's Configure** when its credential was already saved: the
    message says the credential was saved but the settings were not, followed
    by the same text;
  - **a channel's starting messages**, which instead show
    `config error: config.json holds a write entry that would give agents write access to a document preview program folder; nothing was saved. Saving any other setting shows the entry.`

  At the next gateway start, an entry still in the file becomes part of the
  settings in force. Keeping it unchanged no longer causes this save refusal.
  An otherwise usable preview component is not used when its folder overlaps
  that write access; the preview names the access. A missing or damaged
  component keeps its usual message.
- A write allowance that names the start of a path rather than a whole folder
  (for example `^/srv/data`, which also matches `/srv/data2`) counts as
  covering the folder it sits in (`/srv`). A pattern Omnipus cannot reduce to
  a folder (for example one without a leading `^/…` folder, one with
  alternatives at the top level, or one that ignores letter case) counts as
  covering every folder, so previews stay off while it is set, and a new entry
  like that is refused. The same applies to previews when Omnipus cannot read a source of write access: an unreadable
  settings file refuses registration, and an unreadable or partly invalid
  mount record keeps previews off.
- `omnipus doctor` warns when a component is `… damaged (<reason>)` or `… is in a folder an agent can write (<access>)`, each with what it means for previews and how to fix it: `WARN-PREVIEW-001` for the PDF renderer, `WARN-PREVIEW-002` for LibreOffice. On Linux it also warns `WARN-PREVIEW-003` `Document preview memory limit not enforced: <reason>` when the kernel does not apply the memory limit (see "Limits and isolation"). `WARN-PREVIEW-000` means doctor could not check the components at all (it could not find the Omnipus program's own path). A component that is not installed is a warning too. LibreOffice: Office preview is not installed. Re-run the Omnipus installer, or register LibreOffice with `omnipus office register <folder>`. PDF preview works without it. The LibreOffice warnings (`WARN-PREVIEW-002`, including the effect "Office previews are refused; PDF previews still work" in its damaged and outside-own-folder texts) matter only for a switched-back format; agents' Office previews and the Library's Office views otherwise work without LibreOffice. The PDF renderer uses the same shape: PDF renderer is not installed. Re-run the Omnipus installer (without --without-pdf-renderer), or register the PDF renderer with `omnipus pdf-renderer register <folder>`. Without it, agent previews have no page images; the document or its text is still available. Doctor also warns `WARN-PREVIEW-004` when it finds no Chrome on disk for document pictures: `No Chrome is available for document pictures: <where>. Office previews (.docx, .xlsx, .pptx) give the agent text only, without page pictures, until a Chrome is present. Omnipus downloads one on first use when this machine can reach the internet; otherwise set tools.browser.exec_path to an installed Chrome. PDF previews are not affected.` (or `Chrome for document pictures could not be checked (<reason>)` when it cannot look). Doctor never downloads or starts a Chrome for this check. Like every doctor warning, these make `omnipus doctor` finish with exit code 1. Doctor never starts either program.
- What these checks do not cover: a command that is still running and was
  given write access to a folder before that folder became a program folder
  (also a command still running after its mount was removed); a folder agents
  can already write that is redirected by a link into a program folder while a
  preview runs (the next preview sees it and refuses, the running preview is
  not stopped); and links inside the component's own folder that point to a
  folder an agent can write. Nothing stops a running preview when access
  appears: because new access is refused, there is nothing to stop it for.
  For the built-in browser that draws Office pictures, the checks also do not
  cover: access or a link that changes in the short moment between the last
  check and the browser's start; links inside the browser's own folder that
  point to another folder an agent can write; and changes an agent made to the
  browser's files earlier, while it still had access (removing the access does
  not undo them, so reinstall the browser if you are unsure).

### Limits and isolation

Agents' Word, Excel and PowerPoint previews start neither LibreOffice nor the
PDF renderer: the built-in browser draws them (see "How agents preview
documents"), one Office preview at a time, within the same 120-second budget.
An Office preview also takes one of the two renderer slots below while it
runs, so it can wait behind PDF previews. The LibreOffice limits below apply
only to a switched-back format.

LibreOffice and the PDF renderer run as separate programs, never inside
Omnipus. At most two renderer runs and one LibreOffice conversion run at a
time; other previews wait. Each renderer or text-extraction run is limited to
60 seconds (wall clock) and 60 seconds of CPU time. A LibreOffice conversion is
limited to 60 seconds of CPU time and to the preview call's whole 120-second
budget (including queueing); it has no separate wall-clock limit. For memory
the limits are 512 MiB (renderer and text extraction) and 1 GiB (LibreOffice).
On Linux the memory limit counts
the memory a program actually uses (the kernel's data limit), not address
space it only reserves; on kernels older than 4.7, or with the boot option
`ignore_rlimit_data`, the kernel does not enforce it, and the result says
`memory limit not enforced: <reason>`. On macOS the memory limit is best
effort: Omnipus checks memory use every 100 ms and stops a program above its
limit, so use may briefly exceed it.

LibreOffice runs with macros off, links never updated and formulas recalculated
when the file opens. On macOS and Linux, when the kernel sandbox is active, the
programs can write at most their own temporary folder, with one exception on
Linux: while it converts a document, LibreOffice may also create its control
connection point in the shared `/tmp` folder and delete files there. LibreOffice
can read only the folders and files listed in
[Sandbox limitations](operations/sandbox-limitations.md#document-preview-programs),
never your files or other previews; on macOS they have no network. A stricter setup is not switched on yet (issue #1856): a separate private folder for each preview, and a filter that stops LibreOffice from creating network connections of its own. Keep the Omnipus data folder outside `/tmp` on Linux:
LibreOffice could delete files in it there. When
that sandbox cannot be set up, they still run with the limits above and the
result says `converted without sandbox: <reason>`. On Windows there is no file
isolation: only the time and memory limits apply.

Every completed preview is written to the audit log as the event
`preview_document.run`, with the file's path, the result (`validity`) and,
when they apply, `converted_without_sandbox` and `memory_limit_not_enforced`
with their reasons, so you can find runs that were not fully confined later.

The Library panel draws `.docx` and `.pptx` files as pages and `.xlsx` files
as a sheet grid in your browser (see
[Office documents](library.md#office-documents) and
[Excel workbooks](library.md#excel-workbooks)), with none of these programs
and none of these limits except the 50 MB size limit, checked from the file's
size before it is loaded. Only for a switched-back format does the Library use the same LibreOffice conversion,
under exactly the limits above: 50 MiB input, the 120-second budget including
the wait for the single LibreOffice slot, and the same memory limits, which on
macOS are best effort. That view does not use the PDF renderer, because your
browser draws the converted pages.

## PDFs you attach to a message

What the agent's model receives depends on whether the model reads PDFs. Omnipus
decides this from the model catalog alone: a model whose catalog entry lists PDF
input gets the PDF itself; every other model gets the extracted text.

| The model | It receives |
|---|---|
| Reads PDFs (the catalog says so) | The PDF document itself, so it can see layout, tables and images on the pages |
| Reads PDFs, but the file is larger than the media size limit (`agents.defaults.max_media_size`, 20 MB unless set, or the provider's own PDF limit when the model catalog records a smaller one) | The extracted text of the PDF instead |
| Does not read PDFs, but sees images | Images of pages 1–10 and the extracted text. Where the chat has a workspace, the file is also saved there, and a note gives the agent that path and the next pages to request, for example `call preview_document with file "<path>" and pages "11-20"`. Without the PDF renderer, the note says `page images unavailable` with the reason and the agent gets the text |
| Reads text only | The extracted text of the PDF. Where the chat has a workspace, the file is also saved there so the agent can open it with its tools |

When the model catalog records how many PDF documents the provider accepts in
one request, and a message carries more, the newest attachments are sent as
documents and the older ones as text, with a note saying so.

How the PDF travels depends on the provider, and you do not need to set anything:
Anthropic and Amazon Bedrock receive it as a document, and OpenAI's Responses API
and providers that use the Chat Completions format (for example OpenRouter) as a
file attached to your message.

## The Office documents skill

Mia and General Purpose come with one skill for Word, Excel, PowerPoint and PDF
files, shown as **Office documents** (skill id `elicify-office`). It replaces the
four separate document skills earlier versions shipped (`elicify-docx`,
`elicify-xlsx`, `elicify-pptx`, `elicify-pdf`). The agent creates and edits files
with Python libraries, checks the package structure with the bundled inspector
scripts, and uses `preview_document` to look at the result. Excel formulas are
not recalculated by Omnipus: they calculate when the workbook is opened.

### What the skill needs, and how it gets installed

The skill runs on its own Python with five document libraries: python-docx
1.2.0 (Word), openpyxl 3.1.5 (Excel), python-pptx 1.0.2 (PowerPoint),
reportlab 5.0.1 (creating PDFs) and pypdf 6.19.0 (reading and editing PDFs),
plus one font family, DejaVu Sans, for text in any script. It needs no Node
and no LibreOffice. Omnipus ships all of this as one component, the
*document runtime*, installed together with Omnipus:

| How you installed Omnipus | Document runtime |
|---|---|
| One-line installer (Linux, macOS) | Installed by default, next to the binary: on Linux in `<install dir>/../share/omnipus/documents` (with the default `/usr/local/bin` that is `/usr/local/share/omnipus/documents`), on macOS in `<install dir>/../documents`. There is no option to skip it |
| `.deb` / `.rpm` package | Included, in `/usr/share/omnipus/documents` |
| Published Docker image | Included, in `/usr/local/share/omnipus/documents` |
| Installer with `OMNIPUS_INSTALL_URL` (binary archive only), a binary you built from source, or Windows | Not installed. An agent can install the libraries through `environment_setup`, which asks for approval by default, also with Auto-approve on. It follows the normal tool policy: set to Allow, no approval is needed; set to Deny, the run is refused. They come from PyPI, which is not on the network proxy's default address list: add `pypi.org` and `files.pythonhosted.org` to `sandbox.egress_allow_list` and restart Omnipus before that install, or it is refused |

The document runtime is a separate download in each release,
`documents_<os>_<arch>.tar.gz` for Linux and macOS on x86-64 and ARM64,
listed in the release's `checksums.txt`; the installer refuses the whole
install when its checksum does not match. Inside, `licenses/` holds the
licence of the Python, of the libraries compiled into it (such as OpenSSL
and SQLite), of every Python library and of the font. On Linux the
libraries need glibc 2.28 or newer (Debian 10, Ubuntu 20.04, RHEL 8 and
later).

Agents can read and run the document runtime but never change it: Omnipus
checks the folder's fingerprints before using it, and does not use it at all
while any agent has write access to that folder.

When Omnipus starts and finds the document runtime damaged, or in a folder an
agent can write, it does not use it, and says why in its log and in the
normal results of `bash` commands and of `environment_setup` starts and
completions, for example "Document Python is damaged (…); disabled". A call
refused before those results (for example by a command rule) returns only its
own refusal reason. A runtime that is simply not installed gives no such
message.

While the document runtime is in use, its folder comes first on the command
path of every agent's `bash` commands and `environment_setup` runs: `python3`
and `python` mean its Python 3.12 with the five libraries above, not a Python
installed on your computer. Its folder is read-only to agents; never install
into it. An agent that needs more Python packages runs one `environment_setup`
run in workspace scope with this script:

```sh
python3 -m venv --system-site-packages "$OMNIPUS_ENV_PREFIX/venv" && "$OMNIPUS_ENV_PREFIX/venv/bin/python" -m pip install <package> && echo "$OMNIPUS_ENV_PREFIX/venv/bin/python"
```

The environment lives inside the run's own install folder
(`$OMNIPUS_ENV_PREFIX`, the only place a setup run may write), and
`--system-site-packages` keeps the five document libraries visible in it. The
run prints that environment's interpreter; the agent then calls that printed
path in full for the steps that need the new package. Installing from PyPI
needs the two package hosts on the proxy list, as described above.

If Omnipus reports the document runtime as disabled, an environment built from
it is unusable too: do not run its interpreter by full path until the document
runtime is in use again.
