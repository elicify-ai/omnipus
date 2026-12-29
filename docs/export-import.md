# Export & Import

Move your own agents, skills, MCP servers and workspaces to another Omnipus you run yourself. **Export** saves the items you pick as one **bundle**, one file ending in `.omnpkg`. **Import** adds the items of a bundle to one workspace you choose. Items whose name already exists here can be added as new, replaced or merged, and a finished import can be undone for 7 days (see [Replace and Merge](#replace-and-merge) and [Undo this import](#undo-this-import)).

The page is in the sidebar under **Assets → Export & Import**. It is available in the self-hosted edition only. In any other edition, and while the app has not yet learned which edition it runs, the sidebar entry is hidden and the page says "Export & Import is not available in this edition."

The command line does the same with the same bundle file: see [How to move an agent to another install](using-omnipus-cli.md#how-to-move-an-agent-to-another-install). What travels inside the file, and what changes on the way in, is on [Agents](agents.md#how-to-move-an-agent-to-another-install).

```mermaid
flowchart LR
  Page[Export & Import page] --> Pick[Pick items]
  Pick --> Download[Download: the bundle file]
  Download -.copy the file.-> File[Choose file on the other install]
  File --> Preview[Preview]
  Preview --> Confirm[Confirm: choose a workspace]
  Confirm --> Result[Result: the new agents]
```

## How to export

1. Open **Export & Import** and select **Start export**. The page can also open from another place, with items already ticked: see [Where an export starts](#where-an-export-starts).
2. **Pick items.** The **Export** screen says "Pick what goes into one file." and lists your own items as a tree:
   - each workspace, with its **Memory**, **Knowledge** and **Work files** and its agents; agents in no workspace are under **Not in a workspace**;
   - under each agent, its memory and the skills and MCP servers it uses, each tagged **Skill** or **MCP server**;
   - the groups **Skills** and **MCP servers**. "Skills and MCP servers are also listed under each agent that uses them. Ticking one ticks both."

   Each group shows how many of its items are ticked ("{n} of {m}"), and the top line shows "{n} of {m} selected" with **Select all**. **Expand all** and **Collapse all** open or close every group. When you tick an agent, its memory is ticked with it; you can untick it. A workspace's **Memory**, **Knowledge** and **Work files** start unticked. While the list loads the screen says "Loading your items…"; if it cannot be read: "The item list could not be loaded." with **Retry**. With nothing of your own: "You have nothing of your own to export yet."
3. **Search.** Type in **Search** (agents, skills, MCP servers, workspaces) to narrow the tree; **Select all** then reads **Select all matches**. With no match the screen says "Nothing matches "{query}"", "Check the spelling, or search for part of a name. Skills and MCP servers are listed by name." and offers **Clear search**.
4. Read the note under the list: "Stored keys and passwords never go into the file. Text you wrote is copied as written, so a key pasted into it goes too." Then select **Export {n} items** (**Export 1 item** for one). With nothing ticked the button is off and says "Pick at least one item." While Omnipus prepares the file the screen says "Preparing the file…".
5. The **Download** step opens. While it reads the prepared file the page says "Preparing your file…" ("A large file can take a few minutes before your browser shows the download."). Then **Your file is ready** shows the file name and its size estimate, for example "Writer.omnpkg · about 3.1 KB", and the box **Left out of the file** lists what does not travel, with the names concerned. One agent gets its own name, for example `Writer.omnpkg`; several agents get `omnipus-<number>-agents-<date>.omnpkg`, for example `omnipus-3-agents-2026-12-02.omnpkg`. The file is built when you press **Download file**, using the items' current contents rather than a saved copy of what was checked earlier. If you edited anything after pressing **Export**, select **Change choice** and press **Export** again before downloading. Otherwise the file can include those edits, or the download can be refused.
6. Select **Download file**. It opens in a new tab, Omnipus builds the file as it sends it, and your browser saves it. The page itself never holds a copy of the file. "If nothing appears in your browser's download list after a few minutes, press Download file again." A bundle over 8 GB, or with more than 250,000 files, is refused before anything is downloaded: export fewer items at a time. **Change choice** goes back to the **Export** screen with your ticks kept. If the app reads a review that is no longer available, or finds that it has expired, it returns to the Export screen and says "Your items changed since you pressed Export. Check your choice and press Export again." An edit or deletion is not automatically reported on this page. If the download is refused, its new tab shows the error; return to the app, select **Change choice**, check your choice and press **Export** again. **Export another** starts over; **Done** returns to the page.

### Where an export starts

Every way in opens the same **Export** screen. Only the place you start from decides what is already ticked; you can change every tick.

| Where | What is ticked |
|---|---|
| **Start export** on the Export & Import page | Nothing |
| **Export** in an agent's edit sheet (open the agent's card on the workspace **Team**, then **Edit**) | That agent with its memory, and the skills and MCP servers it uses. Built-in agents have no Export button |
| **Export** on a workspace's **Settings** tab (Manage card) | That workspace with its **Memory**, **Knowledge** and **Work files** |
| **Export** next to a skill on the **Skills** screen | That skill. Built-in skills have no Export button |
| **Back up everything** in Settings → Data & retention | Everything of your own, with **Memory**, **Knowledge** and **Work files** (see [Backup and restore](#backup-and-restore)) |

If the item you started from is no longer here, the screen says "That item is no longer on this install." and nothing is ticked. Memory, knowledge and work files have no Export button of their own: they travel with their agent or workspace. The command line exports only what you name: see [How to move an agent to another install](using-omnipus-cli.md#how-to-move-an-agent-to-another-install).

### What is never included

"Never included: passwords, API keys and tokens stored in Omnipus, provider keys, channel tokens, this install's settings file, and an external worker's program path, environment values and extra arguments."

**Text you wrote travels as it is.** The prompt and the instructions are copied exactly. If you pasted a password or key into them, it goes with the bundle. Check them before you share the file.

**Names travel, settings do not.** Skill names and connector names travel inside the agent's settings. Connector settings and secrets do not, and the agent's connector assignments are not restored on import: assign connectors again after import. On the other install, a skill with the same name is used if it is installed there.

## How to import agents

1. Open **Export & Import** and select **Start import**.
2. **Choose file.** Select **Choose a bundle file** and pick a file that ends in `.omnpkg`. A file over 8 GB is refused in the browser and never sent. Omnipus checks the bundle ("Checking the bundle…"). If it is refused, the reason is shown and you stay on this step.
3. **Preview** shows:
   - **Will be added**: every agent in the bundle and the name it will get. When an agent with that name already exists, or an earlier agent in the same bundle gets that name, the new one is renamed, for example "Writer → Writer (imported)", with the note "renamed: an agent with this name exists; it is not changed";
   - **Skipped**: parts of the bundle this version does not import;
   - **Warnings** in plain words, for example skills this install does not have; a warning about several items names them, for example "{warning}: a, b.";
   - for each item what will happen: "Will be added", "Will be added as {new name}" (the name is taken here), "Will replace {item}" or "Will be merged into {item}" ("the existing item" when it has no name); the headings **Left out**, **Skipped**, **Notes** and **Warnings** group what does not simply arrive;
   - **Enter again after import**: secret names to type again;
   - "Can be imported until" a time 30 minutes after the upload;
   - with more than one agent: "Items are added one after another. While the import runs you may briefly see some of them. If something fails, everything added is removed again automatically."
4. Select **Continue**. When items have the same name as items here, **Confirm** shows **How to import** with Add as new, Replace and Merge (see [Replace and Merge](#replace-and-merge)). With Add as new, **Confirm** says "Added as new. Existing agents are never changed." Choose the workspace. The default workspace is chosen for you when there is one. With no active workspace the step says "Create a workspace first." and offers no Import. With more than one agent, **Confirm** also shows the loss warning: "If this import fails partway, Omnipus removes every agent it already added, together with chats, task assignments and delegation lines made with them in the meantime. Files you put in an agent's folder are kept."
5. Select **Import**. All agents go into the one workspace you chose. Each item's row then says "Added", "Added as {new name}", "Replaced {item}" or "Merged into {item}". The **Result** says, for example, "Writer (imported) was added to Marketing." with any warnings and secrets to enter again. **Open Team** opens the workspace's Team. **Open chat** appears only when the import added one agent, that agent is active, and it is not a worker or an external worker. **Import another** starts over.

### If an import of several agents fails

Omnipus adds the agents one after another. If any step fails before the last agent is added, the whole import is undone automatically, last agent first:

- an agent that was not visible yet is simply removed;
- an agent that was already visible is deleted the same way as **Delete** on an agent, even if someone used or changed it in the meantime. Chats only that agent took part in are deleted, chats shared with another agent are kept, its task assignments are cleared, and it is taken off every workspace team and every delegation line. Files you put in an agent's folder are kept;
- an agent someone already deleted counts as removed.

The **Result** then says "The import failed and was undone. Nothing was added." When agents had already been added, it lists each one removed with its work and the counts: chats deleted, chats kept because shared, tasks unassigned, workspaces updated and delegation lines removed. If the undo cannot finish, the result says so; restart Omnipus to finish the clean-up.

If Omnipus stops in the middle of an import, the next start settles it before anything else runs: when every agent had been added, the import is simply finished; otherwise it is undone the same way.

**Activation pending.** If Omnipus saved the agent but could not yet confirm it is running, the result shows the activation message and no chat link. The agent is complete and stored. Wait, or restart Omnipus, before you chat with it. Do not import the file again.

**Open it from the Team.** If the app cannot look up the new agent's kind, the result stays and says "Open it from the Team."

## Replace and Merge

When items in the bundle have the same name as items already here, **Confirm** shows **How to import** with three choices:

| Choice | What it does |
|---|---|
| **Add as new** | "Keep what you have and add the bundle's items next to it, with new names." |
| **Replace** | "Update your items with the bundle's settings and instructions. Notes, files, team members and lists are added to. A skill's files and an MCP server's settings are replaced as a whole." |
| **Merge** | "Only add what is missing. Nothing you have is changed or removed." |

With Replace or Merge the step warns: "This overwrites the settings and instructions of {n} items. You can undo the whole import afterwards; items you change after the import are kept." **Restore from a backup** opens this step with Replace already chosen.

After you change the choice, Omnipus prepares the preview for it; meanwhile the **Import** button says "Checking…". If that fails, the page says "The preview for this choice could not be loaded." with **Retry**.

**Several items with the same name.** When more than one item here has the bundle item's name, its row says "{n} items are called {name}. Choose which one to update, or add this one as new." Pick one item from the list (each shown as "{name} · {id}") or **Add as new**. **Import** stays off until every such row has a choice. If the item you chose no longer matches after a new preview, the row says "The item you chose for {name} no longer matches. Choose again."

**Agents.** An agent here with the same name that is built in, of another type, or runs in another way is never updated: the bundle's agent is added as new and its row says why. A replaced or merged agent joins the same workspace an added agent would. Agents the bundle's workspace lists join it; the others join the workspace you chose. Known limit: the preview does not warn about single settings of a replaced or merged agent (for example a model or tool missing here); those warnings are shown only for agents added as new.

No choice asks for your password. Nothing is written before you select **Import**.

## Undo this import

After a finished import, the **Result** says "You can undo this import until {date}." with the button **Undo this import**. It takes back the whole import. It is offered for 7 days after the import, also after you reload the page. It asks once, with no password: "Undo this import?" and "This takes back the {n} items this import added or changed. Items you changed since are kept.", with **Cancel** and **Undo {n} items**.

**Earlier imports.** The Import page lists your imports from the last 7 days under **Earlier imports**, newest first, so you can undo one from a new tab or another browser. Each row says "Earlier import · {date}" and one of: "You can undo it until {date}.", "This import was undone.", "This import was partly undone. Some items were kept because they changed after the import." or "An undo of this import is running." A partly undone import is not offered for Undo again. When the 7 days end, Undo is no longer offered for that import; the page goes by what Omnipus answers, not by your device's clock. **Undo this import** asks the same question as on the Result. If the list cannot be read, the box says "Earlier imports could not be loaded." with **Retry**. With no import in the last 7 days the box is not shown.

- Every item the import added is removed, and every item it replaced or merged into is put back.
- If the import added an MCP server, the undo disconnects it, also in the middle of a connection test. It deletes the server's download folder, unless a server with the same name has been added again, and the keys the import stored for it, unless something else uses them. It also changes your own agents: an agent you assigned to that server since loses the assignment and its saved permissions for it.
- If the import replaced an MCP server, its earlier settings come back under the same name. The assignments, permissions and download folder stay.
- If the settings of an MCP server still differ from what the import wrote, the undo keeps the server, together with its assignments.
- An item you changed after the import is kept, together with anything that holds it, and the result lists it.
- There is no undo of single items.

When it is done, the heading **Import undone** says "{k} items were put back." If some items were kept: "{j} items were kept because they changed after the import or hold something that did: a, b." A file the import may have added but cannot prove it did is kept too and named with its item's name and its path inside the item, for example `notes/plan.md` in the workspace it belongs to; check it and delete it yourself if you do not want it. At most 50 such files are named, followed by "and {n} more". The same list can appear when a failed import was undone automatically.

A warning box under the heading says if something is left for you to do after a finished undo, for example "The undo finished, but Omnipus could not refresh its agent list. Restart Omnipus to see the final state." Follow what it says; the items themselves are already undone. If the undo cannot finish removing an MCP server, for example because its downloads cannot be deleted or the running settings cannot be refreshed, the page says that the undo is unfinished, and Omnipus tries again the next time it starts.

If the page has to read the state again (after a reload, or when the answer to Undo did not arrive), it shows one of:

- "This import was undone."
- "This import was partly undone. Some items were kept because they changed after the import." (Undo is not offered again.)
- "The import was not undone. Nothing was changed. You can press Undo this import again."
- "An undo of this import is running. Check again in a moment."
- "The answer to Undo did not arrive. Check again to see whether the import was undone." with **Check again**.

## What never travels

**Keys and passwords.** A key, token or password in an MCP server's settings is removed from the bundle. On the other computer the server is marked **Needs a key** with the name of each missing key, and it arrives switched off: "Added switched off." Enter its keys and replaced values in **Skills & Tools → External tools (MCP)**, then switch it on. Agents cannot use the server until you do. You can test it while it is off.

**Installed programs.** Programs Omnipus installed for a workspace (for example LibreOffice) are left out of every export. **Left out of the file** on the Download step lists each one as "installed runtime, reinstalled on the other computer".

## If Omnipus stops during an import

If Omnipus stops in the middle of an import, the next start settles it (see [If an import of several agents fails](#if-an-import-of-several-agents-fails)). When it undoes the import, it never removes or puts back an item it cannot prove the import made:

- such an item stays as it is and is listed by name: "Omnipus could not tell whether it or someone else made {items}, so it left them as they are. Check these items.";
- an item that was being replaced when Omnipus stopped is kept and listed; its line says it may now be the imported version. Check it, and change it back by hand if needed;
- a temporary file left by a memory note that was being written is kept and listed by name. It is never deleted.

If an import fails and Omnipus cannot even record that the undo has started, nothing is undone yet. The import is reported as failed, never as finished, with "The import did not finish. Omnipus will undo it the next time it starts." The audit log records it once. Restart Omnipus to undo it.

**A small window during undo.** Before it removes anything, the undo checks each item once more, right before the removal. A change made in the short moment between that check and the removal can still be removed with the item. This covers:

- a task created in those few milliseconds;
- the chats of an agent the undo removes: a chat that gets a new message just after the check, before the chat is deleted, is deleted with the agent.

Any other change made after the import is kept and listed.

## Backup and restore

In the self-hosted edition, **Settings → Data & retention** has two buttons (see [Settings](settings.md)):

- **Back up everything** opens Export with everything chosen.
- **Restore from a backup** opens Import with **Replace** already chosen. You can change it before you confirm, and the preview shows what Replace changes for each item. It does not put back older versions of notes or files you changed; it only adds the ones that are missing. **Undo this import** takes the whole restore back for 7 days.

## Cancel

What Cancel does depends on where the upload stands, not on whether you ever selected Import. An upload is cancellable when it has not been used yet, or when Omnipus refused the import before changing anything (for example a session refresh, or a workspace that no longer exists). Then **Cancel** on Preview or Confirm sends one cancel attempt for the upload, and leaving the wizard sends that one attempt silently. The answer to the cancel decides what you see:

- The cancel ran: you return to the page.
- The cancel ran but the temporary files could not be removed: you return to the page, which says "The upload was cancelled. Omnipus will try to remove its temporary files at a later upload."
- Any other answer, or no answer, proves nothing. The page says "Omnipus could not confirm what happened to this upload. It may have been imported, for example from another tab. Check the workspace Team before importing again." Check the Team of the workspace you chose before you import the file again.
- "Your session needed refreshing. Select Cancel again." means the cancel did not run. Select **Cancel** again.

While the answer to an import is still awaited, or never arrived, the wizard sends no cancel and does not send the import again. See [When the connection drops](#when-the-connection-drops).

## When the connection drops

The app never sends an import, an upload, a cancel or a download a second time by itself.

- **"The result is not known. Do not import the file again yet. Check {places} to see whether the items arrived."** The answer to **Import** did not arrive, so the import may or may not have happened. {places} names where the items would be: "the Team of {workspace}", "Skills", "Skills, MCP servers", "Workspaces" or "Agents". When the page has no record of the places, it says "Check Agents, Skills and Workspaces to see whether the items arrived." **Open Team** (when you chose a workspace) opens that Team; **Start over** begins again. Import the file again only if the items are not there.
- When the page reads the import's state again, it shows "Checking whether the import finished…" first, then: the normal **Result** if it finished; "The import is still running. Check again in a moment."; "This import was undone."; or the places text above with **Check again**.
- **"Your session needed refreshing. Nothing was imported. Select Import again."** The request was refused before anything happened. Selecting **Import** again is safe. The same applies to "…Nothing was downloaded. Select Download again." and "…Choose the file again."
- **"Omnipus did not confirm the upload. Choose the file again."** The upload may have arrived but cannot be used. Choose the file again.

## Reloading the page

The wizard keeps a small note in this browser tab (never the bundle, a password or secret names) so that a reload can tell what happened:

- Reload on Preview or Confirm while the upload is cancellable (not used yet, or the import was refused before anything changed): the wizard sends one cancel attempt for the upload, and its answer decides the screen. If the cancel ran, the page asks you to choose the file again ("The page was reloaded. Choose the file again."). Any other answer, or no answer, shows "Omnipus could not confirm what happened to this upload…": check the Team before importing again.
- Reload, Back or Forward while the answer to an import is still awaited or unknown: no cancel is sent and Import is not sent again; the page reads the import's state once (see [When the connection drops](#when-the-connection-drops)).
- Reload on the Result when this tab stored the completed import: the summary is shown again under "Import finished".
- A Result address without this tab's note (for example opened in another tab): the export and import page is shown, once with the note "This link shows an import result only in the tab where the import ran."
- Reload on the **Export** screen: the list is read again from Omnipus. Only the item the export was opened from stays ticked; other ticks are not kept.

## How long an upload is kept

An upload can be imported for 30 minutes. Its temporary files stay on disk until a later upload's clean-up, or a cancel, removes them. Removal is an attempt and can keep failing while a disk problem lasts. There is no timed and no start-up removal in this version.

## Limits

| Limit | Value |
|---|---|
| Agents per bundle | 1 to 500 |
| Import mode | Add as new, Replace or Merge |
| Bundle size | 8 GB per export and import (32 GB unpacked) |
| Files per export | 250,000 |
| One work or knowledge file | 2 GB |
| Undo this import | 7 days after the import |
| Review valid for | 30 minutes |
| Upload can be imported for | 30 minutes |
| Uploads waiting at once | Five |
| Bundles from a newer Omnipus | Refused: update this install first |
| Files on export | 1 MB each: prompt, instructions and the agent's settings record |
| Edition | Self-hosted only |

## Troubleshooting

| You see | What it means | What to do |
|---|---|---|
| This agent has no prompt, so it cannot be exported. | The agent's prompt is empty. | Write a prompt in the agent's edit sheet, then export. |
| A file of this agent could not be read safely (SOUL.md). It is over 1 MB. | The prompt or instructions file is too large or not a plain file. | Shorten or fix the file. |
| This agent no longer exists. | A chosen agent has been deleted. | Choose another agent on the Export screen and press **Export** again. |
| The download tab shows "agent not found", and no file is saved. | An agent was deleted after you pressed Export. | Return to the app's Download step and select **Change choice**. Change your choice and press **Export** again. |
| Choose between 1 and 500 agents. | None, or more than 500 agents, or the same agent twice, was chosen. | Change your choice. |
| This bundle would be more than the 64 MB an import accepts. Choose fewer agents, or remove large files from their instructions. | The chosen agents together are too large for one bundle. | Export them in smaller groups. |
| This bundle holds more than 500 agents. This version imports up to 500 agents per bundle. | The file holds more agents than an import allows. | Export fewer agents at a time on the first install. |
| The export was stopped because the audit log could not be written. Nothing was downloaded. | Omnipus could not record the export. | Check the disk and the audit log, then export again. |
| This file is not an Omnipus bundle. | The file is not a bundle. | Choose the `.omnpkg` file you exported. |
| This bundle was made by a newer Omnipus. Update this install to import it. | The bundle format is newer than this install. | Update Omnipus. |
| This bundle is damaged: a file does not match its record. Export it again. | The file changed after export. | Export it again on the first install. |
| This bundle is too large for this version (most is 64 MB, 256 MB unpacked). | The file is over the limit. | — |
| Too many imports are waiting. Each one expires 30 minutes after upload; finish or cancel one, then try again. | Five uploads are waiting. | Finish or cancel one, or wait. |
| This upload expired or was already used. Choose the file again. | More than 30 minutes passed, or the upload was imported or cancelled. | Choose the file again. |
| Another import is running. Try again in a moment. | One import runs at a time. | Select **Try again**. |
| That workspace no longer exists. Choose another. | The chosen workspace was removed. | Choose another workspace. |
| Every "(imported N)" name is taken. Rename one of the existing agents, then try again. | All rename suffixes are used. | Rename an existing agent. |
| The import failed and was undone. Nothing was added. | Omnipus undid the import. | Select **Start over**. |
| The import failed and could not be fully undone. Restart Omnipus to finish the clean-up. | The undo did not finish. | Restart Omnipus. |
