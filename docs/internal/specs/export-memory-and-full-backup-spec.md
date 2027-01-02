# Memory in the export, and "Back up everything"

Status: Approved

Part of #1094 "Export & Import".
Size: Feature (server and screens). ADR update: `ADR-export-import-packages.md`, A10, gets the exception of FR-16; the agents themselves still never travel. The text of `PackageManifest.yaml` names format 4; no new field expected.
It repairs what `export-import-b1-spec.md` and `docs/export-import.md` already promise. Where they differ from this text about the screen, this text applies.

## What is wrong

The Export screen builds its request only from the rows of the server's list. The server lists no memory (`pkg/omnpkg/kind_memory.go::memoryKind.Catalog`), so an agent's memory can't be taken along on the screen. "Back up everything" opens the screen with nothing chosen, because `ExportWizard.tsx` drops the scope.

## Screen design

- **Choose items.** An item and every part that comes with it has an X; what was left out stands below as "Left out: Work files of Research", with "Add back". No tick boxes on the chosen list.
- **Back up everything.** The full backup overview adds the line in FR-11 and the sentence in FR-12.

## Requirements

**Server**

- **FR-1** The list has one row "Agent memory" under each own agent that has memory, and one row "Shared memory" under each workspace that has shared memory. No memory, no row. The names come from the server. The size is added up from file names and sizes; no content is read for the list.
- **FR-2** An agent with a home folder of its own is read there, for the list and for the file.
- **FR-3** Memory that can't be read gives a row that can't be exported, with a reason. The other rows and the export of everything else keep working. Neither the reason nor a log line contains memory content. The same applies to a workspace whose knowledge bases can't be read: its row "Knowledge bases of ..." is left out by name, and the rest is exported. A request that still names something unreadable is refused with a clear error; nothing is ever left out silently.
- **FR-4** An own agent that can't be exported, for example because it has no prompt, is marked in the list with the reason, by the same check the export itself uses. There is no second check.
- **FR-5** Memory that is in the file doesn't stand under "Left out of the file". Memory that isn't in the file does, also for a workspace without own agents. If the person left out one of several memories, the line names whose it is. Something that couldn't be exported stands there with its name and the real reason, never as "you chose not to include it". These names are shown on the Download step only: the file itself says that memory is missing, never whose. The same holds for everything the person left out: the file says that something is missing, never what. The names are on the Download step only.
- **FR-6** `omnipus export` prints one line that memory isn't included.
- **FR-7** Built-in agents never go into a file, and neither do their own memories in a single export or an export of chosen items. A full backup can include their memories, as specified in FR-16 to FR-22.

**Screen**

- **FR-8** An agent the person chooses brings its memory as a row of its own; it is included, and the X leaves it out. A workspace the person adds brings memory, knowledge and work files, as today; each has its own X. "Add back" brings a part back.
- **FR-9** A row that can't be exported is shown with its reason, is never sent in the request, and never blocks the rest.
- **FR-10** "Back up everything" opens an overview of what goes into the file: one line with the number of workspaces, agents, skills and MCP servers, and three parts, all included at the start: "Agent and shared memory", "Knowledge", "Work files". Each has an X; a part that was left out stands below as "Left out: ..." with "Add back". The request asks for everything; a part the person left out isn't in the file. The line says "Everything of your own", not "Everything on this install". The memory row counts only the agents and workspaces that have memory.
- **FR-11** What can't go along is named in the overview before Export, with the reason ("Not in the backup: Writer. This agent has no prompt."), and is left out of the request.
- **FR-12** The overview says that built-in agents themselves aren't included, but what they have remembered is (when the memory part is included). "Pick items instead" leads to the normal choice and keeps an earlier choice. On the normal screen the button "Back up everything instead" is there and leads to the overview.
- **FR-13** The Download step shows the server's sentence about saved notes (`memory_copied`) when memory is in the file.

**Import**

- **FR-14** Memory from the file is there after the import, in the place the agent's and the workspace's memory tools read. A file without memory, made earlier, imports as before.

**Guide**

- **FR-15** `docs/export-import.md` describes today's screen (steps 2 to 4), the overview for a full backup, the memory rows and the file name rule: one agent that brings nothing else along gives the file its name; with skills or MCP servers it is `omnipus-<number>-items-<date>`. `docs/export-import.md` and `docs/settings.md` say that a full backup holds the built-in agents' memories but not the agents, where these memories go on import, and that "Replace" overwrites with a warning.

## Built-in agents' memories in the full backup

**Decision:** Carry built-in agents' memories in a full backup without carrying the agents themselves.

- **FR-16** Only "Back up everything" takes along the memories of built-in agents, and only with the memory part. Which agents is one rule in one place: built-in, and its memory is on (today Mia, Jim, Omnipus, Worker, Planner, Researcher). The file holds the same memory element as for an own agent, with the owner `agent:<id>` but without the agent. A missing owner is allowed only for these agents and only for memory; every other missing owner is refused as before. Their end-of-chat summaries in workspaces follow the same rule: leaving out one built-in agent's memory leaves out its summaries too. For reading a file the set of agents is fixed by format 4, so an older backup reads the same on a later Omnipus.
- **FR-17** A file with such a memory has format number 4; every other file stays at 3. An older Omnipus then says "This bundle was made by a newer Omnipus. Update this install to import it."
- **FR-18** The server's list names these memories with the owner `agent:<id>`; the agent itself isn't in the list. The overview counts them and can leave them out with the memory part. The normal choice doesn't show them. To keep the screen from guessing, a workspace whose only memory is end-of-chat summaries of built-in agents gets a row in the list with `everything_only: true`. The overview counts it under the memory part and leaves it out with that part; picking single items doesn't offer it. The row and the file follow one rule.
- **FR-19** On import they go into the built-in agent with the same ID, never by name, and only with Replace or Merge. They are only added: a note that exists stays, the same file twice adds nothing, and undo takes back only what this import added. If one of the imported notes was changed since, all of that agent's imported notes stay, and the result says so. What was edited before the undo starts keeps all notes; a note edited while the undo runs is kept itself. That also holds when Omnipus stops at any step of the undo: after the next start such a note is back under its name, or, if the name was taken again, it lies under `undo-kept/` in the same memory room and is named with that place in the result (after a restart: in the audit entry of the start-up recovery). An existing file is never overwritten. A memory file keeps its own time, in the archive entry's normal time stamp, with no new field and no new format number; everything else keeps the time of the export. A missing or impossible time (before 1980 or in the future) counts as the moment of the restore. The archive holds whole seconds, so notes of the same second come back in a fixed order: the later file name counts as newer, as for notes without a time. Notes added to an agent that already has notes stay older than its own; where their time has to move for that, they keep their order among each other, one second apart for each second in the file, and a note that is old enough keeps its time. If the agent doesn't exist there, its memory is left out by name.
- **FR-20** With "Add as new", built-in agents' memories are left out. The first preview says so by name and says why. A file that holds only such memories gives a clear sentence with "Add as new", not an empty success, and it repeats the reason of each agent as the preview gave it: another mode for the agents that are here, the name of each agent that isn't. If the built-in agent isn't on this install, that is the reason given in every mode, also with "Add as new", in the line and in the refusal ("Memory of Mia is left out because Mia isn't on this install."), because Replace or Merge wouldn't add the memory either. If Omnipus can't check whether the agent is here, "Add as new" still leaves the memory out and the line says that the check failed and that another mode may leave it out too.
- **FR-21** Before Import there is one line per built-in agent: how many notes are added to whose memory, and to import only files one trusts. The author of a note becomes "imported", as today, and a note without an author keeps none; a note whose header can't carry that mark safely gets a new header. If that would change or lose anything in the header, the note is written without the author and origin lines that the app reads and otherwise unchanged; a line the app does not read as an author stays, like any other unread line. If that isn't possible either, the file is refused and names the note, in the preview and in the import. If the mark would push a note over the limit for one note, the note is written in the same way, without those lines and otherwise unchanged, so the next backup takes it; a note is never cut. An end-of-chat summary of a built-in agent gets its own line, with the agent, the workspace and the same trust sentence, and a summary above 64 KiB, whatever its size, is left out by name with the reason, on export (Download step) and on import (Preview and Result), while everything else goes on. A note added to an owner that already has notes never takes the place of one of them among the notes the agent is shown. One note may have up to 1 MiB (1,048,576 bytes, header included). A note of exactly that size is taken; one byte more is refused with a plain reason that names the memory file and the limit for one note, on the upload and in the offline check of a file (`omnipus package verify`), which give the same answer. That limit is for notes and retrospectives: a summary is never refused for its size, only the limits of the whole archive hold for it.
- **FR-22** Preview and result say "Memory of Mia", not `mia`. Replace and Merge don't count memory as overwritten. Unreadable memory of a built-in agent doesn't stop the backup; it is left out by name. For each memory the request leaves out, the server checks once, when it prepares the backup, whether the memory's folders can be read: if not, the plan's reason is `not_carried` with the cause as its text, else `excluded_by_user` with the neutral text "Not included in this file.". It remembers nothing from the list the person saw.

## Tests

| # | Case | Requirement |
|---|---|---|
| 1 | List: own agent with memory, without memory, with its own home folder, built-in agent; workspace with and without shared memory | FR-1, FR-2, FR-7 |
| 2 | One unreadable memory: row with a reason, no content in reason or log, everything else exports, also in a full backup | FR-3, FR-9 |
| 3 | Agent chosen: memory row included. Left out with the X: not requested and not in the file; "Add back" brings it back. Workspace added by hand and from its own page: all three parts included | FR-8 |
| 4 | Memory included: no "Not included" line for memory. Left out: the line is there, also for a workspace without own agents | FR-5 |
| 5 | One of two memories left out: the line names the owner | FR-5 |
| 6 | The button in Settings through the real wizard: overview shown, request for everything | FR-10 |
| 7 | Memory left out in the overview: not in the request, not in the file, and back again with "Add back"; the same for knowledge and work files | FR-10 |
| 8 | "Back up everything instead" and "Pick items instead", both ways, an earlier choice is kept | FR-12 |
| 9 | Own agent without a prompt: named before Export in the overview and on the normal screen, everything else is exported | FR-4, FR-9, FR-11 |
| 10 | The real way, server: export from one installation, import into an empty one; the same notes are there, for one agent and for everything | FR-14 |
| 11 | The real way, browser: two real servers, real clicks, the memory is there after the import | FR-8, FR-10, FR-14 |
| 12 | An older file without memory imports as before | FR-14 |
| 13 | The list is made without reading memory contents | FR-1 |
| 14 | `omnipus export` prints the line | FR-6 |
| 15 | The Download step shows the sentence about saved notes only when memory is in the file | FR-13 |
| 16 | Knowledge bases of one workspace unreadable: named before Export, left out by name, everything else is in the file, also the other workspaces' knowledge; a request that still names it is refused | FR-3, FR-9, FR-11 |
| 17 | An own agent without a prompt and an unreadable memory in a full backup: the Download step gives name and real reason; an agent the person left out is named too | FR-5 |
| 18 | Real servers: Mia has notes, full backup, Restore into a new installation where Mia already has another note: both are there; undo takes back only the added ones | FR-16, FR-19 |
| 19 | The same file imported twice adds nothing the second time and says so | FR-19 |
| 20 | One imported note changed, then undo: all of that agent's imported notes stay, and the result says so | FR-19 |
| 21 | "Add as new": the first preview and the result name what is left out and why; a file with only Mia's memory gives a clear sentence | FR-20 |
| 22 | The built-in agent is missing on the target: left out by name, everything else is imported, also a workspace that holds its summary | FR-19, FR-16 |
| 23 | A made-up owner that is missing in the file is still refused; so is a missing own agent, and a missing built-in owner of anything but memory | FR-16 |
| 24 | Format 4 only with such a memory, 3 otherwise; 4 is accepted, 5 is refused as too new | FR-17 |
| 25 | A single export and an export of chosen items hold nothing of it, and the normal choice doesn't show it; the overview counts it, also when only built-in agents have memory | FR-16, FR-18 |
| 26 | Every built-in agent whose memory is on is covered, so a new one can't be forgotten; Judge and Plan Supervisor aren't | FR-16 |
| 27 | One line per built-in agent before Import; "Memory of Mia" in preview and result; the overwrite warning doesn't count memory; author "imported" | FR-21, FR-22 |
| 28 | Unreadable memory of Mia: named, left out, the rest is in the file | FR-22 |

## Existing tests that change

A full backup request must exclude an agent that can't be exported. The six cases below in `src/components/export-import/__tests__/b7-selection-rules.test.ts` expect `exclude` to also hold `{ type: 'agent', id: 'unavailable' }`; all other expected values remain exact. The built-in agent in that list never appears in `exclude`.

- "scope=everything (Back up everything): every exportable row and the default owned parts; types absent"
- "root-eligible: untick adds it to exclude, retick removes it, never a root"
- "a row another row requires is still excluded when unticked"
- "an owned row unticked is excluded, with the owned parts given explicitly"
- "every Knowledge row unticked: knowledge is not sent at all"
- "owner excluded: its owned rows are unticked and disabled, their choices dropped"

- `manifest_version_rules_test.go`, `inspect_manifest_only_test.go`, `packages_t5_import_red_test.go`, `b2_manifest_v2_test.go` and `be2_format3_internal_test.go` use 5 for the "too new" case because format 4 is now supported (FR-17). The manifest version tests also cover accepting format 4.
- `ExportChooseStep.test.tsx`, `b2-choose.test.tsx` and `b7-pick-screen.test.tsx` check that an agent that can't be exported stays visible, disabled and marked with the reason, but is left out of the request (FR-9, FR-11).

## Not part of this

A nicer file name, leaving out every single item in the full backup.
