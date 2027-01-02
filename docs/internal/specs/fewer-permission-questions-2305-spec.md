Status: Approved (the founder's table, 2 January 2027; Chief Architect)

ADR: none new. Other specs and records get dated notes, listed in the coordination repo, `epic-2305/OTHER-DOCS-20270102.md`. The main one is in [ADR-092, Shell permission modes](../architecture/ADR-092-shell-permission-modes.md); see "Documentation".

# Feature Specification: Fewer permission questions

**Created**: 2026-12-26
**Input**: the brief and its two additions in epic #2305, the agreed plan of #2300, the code at `92bf31f005`, and the founder's table of 2 January 2027 (47 lines).
**Changed**: 2027-01-02. What asks, God Mode, the task's Auto switch, website logins in tasks, and writing outside connected folders follow the founder's table. The table in `docs/security.md` is the same table in plain words.
**Epic**: #2305 (one landing, #2300 included)
**Riders**: #2300 (shell questions, God Mode, wrong texts). #1263 needs a new text when this lands.
**Agent tool field table**: see "The new field on a task".

---

## Overview

Today Auto-approve still asks for more than twenty tools, and a scheduled task that reaches such a tool fails, because nobody is there to answer. After this change one rule holds:

> **With Auto on, work runs without a question. Changing the setup and destroying something asks, in a chat and in a task; a task waits for a person. An email asks in a chat and runs in a task. Deny always stays Deny, except that God Mode lifts a Deny of the whole installation.**

Every task has its own **Auto** switch. It is on unless somebody switches it off.

Example: a task runs every night, collects invoices, sends them by email and deletes old tasks. Today it fails at the email. Afterwards it sends the email, stops before it deletes a task, sends a notification and waits until somebody answers, even if that takes three days.

A person who wants more control switches Auto off for that task. It then asks like a chat with Auto-approve off, before emails and website logins too. Nothing else decides this for a task: it doesn't follow the Auto-approve switch in Settings.

### Words used here

| Word | Meaning |
|---|---|
| Auto | The Auto-approve switch: under Settings, Protection for all chats; the **Auto** button for one chat; the **Auto** switch of a task for that task (section 3) |
| Changing the setup | Connecting a folder, and creating or changing agents, workspaces, settings, model providers, channels, mailboxes, connectors, stored keys and skills. The exact list is in section 1 |
| Destructive | An action that deletes something Omnipus can't bring back. Same meaning as the hint `destructiveHint` of the MCP standard |
| Card | The approval card in a chat |
| Run | One execution of a task. It has its own chat |
| Lock | The protection of the operating system for shell commands (Landlock on Linux, Seatbelt on macOS) |
| Scheduled run | A run that no person started and that no agent started from a chat with a person: a Calendar time, the queue, a task that starts when another one is finished |

### How sure each statement about the code is

**R** = read in the code at `92bf31f005`. **M** = measured by a test run. **A** = assumed, must be shown by a test. A statement that names a function or file and carries no letter is **R**.

---

## 1. The rule in one place

### What asks under Auto, after the change

A task whose own Auto is on counts as "Auto on" everywhere in this text, whatever the switch in Settings says.

| Kind | Asks with Auto on | Everything else |
|---|---|---|
| Own tools, in chats and in tasks | 21 tools: `request_mount`, `set_agent_permissions`, `create_agent`, `update_agent`, `delete_agent`, `update_workspace`, `delete_workspace`, `set_config`, `configure_provider`, `add_mcp_server`, `remove_mcp_server`, `connect_channel`, `configure_channel`, `enable_channel`, `set_channel_outbound`, `connect_mailbox`, `remove_secret`, `select_secret_version`, `install_skill`, `edit_skill`, `delete_task` | Runs. Among them `create_workspace`, `disable_channel`, `environment_setup`, `serve_web`, `run_doctor`, `test_provider`, `test_channel`, `delegate` and all browser tools |
| Own tools, in chats only | `send_email`, `reply`. In a task they run | — |
| An own tool without an entry in the table | Asks | A test makes sure that this never happens for a tool we ship |
| A skill version nobody has approved | Asks, in chats and in tasks | An approved version runs |
| Connected services (MCP) | An action labelled destructive, unless the same action is also labelled read-only | Runs, **also without any label** |
| Shell (`bash`) | A command that visibly destroys something; see section 2 | Runs. Writing outside the workspace and the connected folders is refused |
| A website login | Never by itself. In a task with Auto off: see point 8 | Runs, in chats and in tasks |

"In a task" means that the chat belongs to a task run, itself or through the helpers above it. If that can't be read, it counts as a chat.

Each tool asks only if it is set to Ask. The stricter of the setting for the whole installation and the agent's own setting counts. An Allow that a person has set runs without a question; only `set_channel_outbound` can't be set to Allow.

**Delivered settings.** On a new installation `create_agent`, `update_agent`, `update_workspace` and `set_config` are set to Ask, like the other tools of the first row. An existing installation keeps its saved settings.

What does not change: a Deny, the settings Allow and Ask themselves, the protected files of Omnipus, and the operator's own shell rules.

### Connecting a folder

`request_mount` asks with Auto on, in a chat and in a task; the task waits. After the yes the folder is connected, and its files can be changed and deleted without a further question. In God Mode it runs. In every mode it stays refused, with today's texts and without a card, to connect Omnipus's own folder, a system folder or a program folder of the document preview (`pkg/workspace/mount.go::CheckMountTarget`). Whoever doesn't want agents to ask for folders sets `request_mount` to Deny.

A connected folder counts for all agents of the workspace, and it stays connected until a person unmounts it. A very wide folder, such as the whole home folder, is allowed today with a warning, and that stays so. The card shows the warning, and the Library marks the folder "Broad grant".

Where this text refuses something outside, it names this way: connect the folder first. The agent may ask for it; a person decides once.

### Files of a skill

A skill has a folder with more files, such as scripts and templates. **One rule for loading a skill and for these files**: if the skill may be loaded without a question now, its files can be read and run; otherwise they are closed.

| | The skill is on Ask, its version is approved | A version nobody has approved | Files in its folder |
|---|---|---|---|
| Auto on | Loads without a card | One card; a task waits. A yes approves this version | Open once the skill may be loaded without a question, closed before |
| Auto off | Asks | Asks | Closed until there is an answer that counts, as today |
| Unapproved skills on Deny, or the skill on Deny | Refused if the skill is on Deny | Refused | Closed, also under Auto |
| God Mode in force | Loads without a card | Loads without a card; nothing is recorded as approved | Open |

Writing into a skill's folder follows `edit_skill`: one card with Auto on.

What does not change: a skill that wasn't given to the agent stays closed, and an agent that may edit skills can read their files, as today.

**In the code.** `pkg/tools/skill_consent.go::skillUsableWithoutCard` decides about the files. It has two callers: `filterLoadableByOutcome` for installed skills (reached through `skill_turn_authority.go::resolveTurnSkillAuthority`, which file tools, the shell's check and the lock all use) and `project_skill_gate.go::projectSkillGates` for skills in a connected folder. Neither knows Auto today. So the files are closed today although the skill loads; this is read, not measured (**A**), and test 4b shows it first. The build: `loop_run_turn.go` puts the answer to "are questions about skills settled here?" on the context of the turn, next to the ID of the chat. It is asked anew for each call. In God Mode every question about a skill is settled. With Auto on for this chat or run (`auto_approve_gate.go::autoApproveActive`) only the permission of the skill is settled, not the check of a version nobody has approved. `skillUsableWithoutCard` gets it from both callers and answers by it after the check for a refusal. If the answer is missing, it counts as no.

### What goes away

| Part | Where | Replaced by |
|---|---|---|
| Class "runs if arguments" (`AutoRunsIfArgs`) with the path rule and the pin (`AutoWorkspacePath`, `AutoPin`, `RecheckAutoPin`, `ErrAutoPinMoved`) | `pkg/tools/auto_approve.go`; users `edit.go`, `filesystem.go`, `send_file.go`, `send_file_answer.go`, `email_attachments.go`, `preview_document.go`, `browser/tools.go` | Folder access alone decides where a file tool may write (`pkg/tools/resolvepath.go::resolveValidatedPath`) |
| Questions for internet, outside writes, unreadable commands and a missing lock | `shell_no_sandbox_gate.go` (whole file), the card in `shell_blind_preflight.go`, the two cards in `shell_permission_mode.go` | Section 2 |
| The second list for the Settings screen | `src/lib/autoApproveAskGroups.ts` | Built from the label the server sends |
| Refusals in tasks because nobody can answer; the choice of chat is retained and applies to all task approval cards | `pkg/agent/turn_attendance.go` (`AskApprovalSessionFor` and the routes to a person's chat) | Section 3 |

**What stays as in the release.** `set_channel_outbound` always asks, in God Mode too; Allow can't be stored for it; no answer is remembered. `pkg/tools/always_ask.go`, all its readers, `src/lib/alwaysAskTools.ts` and the texts about it stay as they are.

**Texts that would be wrong afterwards**

| Text | Change |
|---|---|
| God Mode note (`pkg/agent/loop_env.go::omnipusGodModeNote`) | " — except set_channel_outbound, which always asks for approval —" becomes the names of the God Mode list below |
| Description of `request_mount` (`pkg/tools/request_mount.go`) | "Ask the operator for write access to a folder on their computer, mounted into this workspace. Requires their explicit approval." becomes "Connect a folder on the operator's computer to this workspace, so that you can write there. Depending on the settings the operator is asked first, or the folder is connected at once. It stays connected until the operator unmounts it, so choose the smallest folder that does the job." "because that reason is what they are judging" becomes "because the operator sees that reason when they are asked". "ask only when you need to WRITE" becomes "use it only when you need to WRITE". Field `reason`: "Shown to the operator with the request — it is the main thing they weigh." becomes "Shown to the operator when they are asked." |
| Description of `list_mounts` (`pkg/tools/list_mounts.go`) | "Use request_mount to ask the operator for a new one." becomes "Use request_mount to connect a new one." |
| Description of `browser_upload_file` (`pkg/tools/browser/tools_interact.go`) | "inside an approved mount" becomes "inside a connected folder" |
| Refusal of the shell's path check (`pkg/tools/shell_path_guard.go`) | "needs an approved workspace mount" becomes "needs a folder connected to the workspace"; "stay inside the working directory and approved mounts" becomes "stay inside the working directory and connected folders". "To work in that folder, request a mount for it (request_mount)." stays |
| Description of `bash` (`pkg/tools/shell.go`) | "and, under Auto, a check for writes outside the workspace and network access" becomes "and, under Auto, a check for commands that delete outside the workspace or throw away work in git". "requires a mount first (see list_mounts / request_mount)" stays |
| Description of `workspace_path_guard` in the settings of the sandbox (`contracts/components/schemas/SandboxConfig.yaml`, `SandboxConfigUpdate.yaml`) | "needs an approved workspace mount" becomes "needs a folder connected to the workspace" |

`needs_internet`, the extra field on the shell tool planned in #2300, is **not built**. Its only job was to raise a question that no longer exists.

### God Mode (from #2300)

God Mode runs everything without a question, with one list of exceptions. An agent's own Ask is lifted, an agent's own Deny holds, a Deny for the whole installation is lifted. Unapproved skills stay refused if they are set to Deny for the whole installation. One place decides this for tools: `pkg/tools/compositor.go::resolveEffectivePolicyWith`.

**The God Mode list:** `delete_workspace`, `connect_channel`, `configure_channel`, `enable_channel`, `set_channel_outbound`, `connect_mailbox`, `send_email`, `reply`, `add_mcp_server`, `remove_mcp_server`, `remove_secret`, `select_secret_version`.

- God Mode does not lift the settings of a tool on this list. They count as without God Mode: Ask asks, Deny refuses, a person's Allow runs (not for `set_channel_outbound`). The table above then decides, so `send_email` asks in a chat and runs in a task with Auto on.
- **God Mode wins over "Auto off"**, of a chat and of a task, for everything that isn't on the list. In a task with Auto off, the two email tools ask.
- The list stands beside the always-ask list in `pkg/tools/always_ask.go`. It doesn't refuse a stored Allow.
- **Writing and deleting outside the workspace and the connected folders stays refused in God Mode too**, except from within a script. God Mode adds no check there and takes none away.

**God Mode saved but not yet in force** (it needs a restart): everything stays as today. For tools it doesn't count. For skills the saved switch already lifts the setting for the whole installation, Ask and Deny (`skill_load_card.go::skillSettingsOf`, `pkg/tools/skill_policy.go::ResolveSkillDecision`). Using one check for both would refuse a skill that loads today, so it is not done here. Only the new part, lifting an agent's own Ask, needs God Mode in force, for skills as for tools.

---

## 2. Shell under Auto

A command asks only if one of its parts visibly destroys something. The command is split as today (`splitShellSegments`); every part is looked at alone. A part that can't be read doesn't ask.

**Git forms that throw work away**

| Form | Asks | Doesn't ask |
|---|---|---|
| `git reset` | with `--hard` | without it |
| `git clean` | with `-f`, `--force`, or a group of letters with `f` (`-fdx`) | with `-n` or `--dry-run` |
| `git restore` | with the target `.` or `:/`, wherever it stands (`git restore --source=HEAD .`) | single files; `--staged` without `--worktree` |
| `git checkout` | with the target `.` or `:/`, wherever it stands (`git checkout HEAD -- .`); with `-f` or `--force` | a branch, a single file |
| `git switch` | with `-f`, `--force`, `--discard-changes` | without |
| `git push` | with `--force`, `-f`, `--force-with-lease`, `--delete`, `-d`, a target that starts with `+`, or one that starts with `:` (`git push origin :name`) | without |
| `git branch` | with `-D`, or `--delete` together with `--force` | with `-d` |
| `git stash` | `drop`, `clear` | all others |

Options of git itself before the word (`git -C folder`, `git -c name=value`) are skipped when the form is looked for.

**Deleting outside**: `rm`, `rmdir`, `unlink`, `shred` and `find … -delete`, on Windows also `del`, `erase`, `rd` and `Remove-Item`, with a target outside the workspace and the connected folders. "Outside" is exactly what `preflight.go::EvaluateFSPreflight` calls not contained, so a folder that is open today stays open. While an allowance for exactly this path is running, `rm` on it stays as it is today, also with the lock: no second question, and the lock decides what can be deleted. Deleting inside runs. Neither a path nor internet access can get a new time allowance from a card. Time choices for an operator’s shell `ask` rule stay. Removing the code that reads path allowances is separate follow-up work.

What happens with a target outside, written out as a full path ("today" is **M** on Linux):

| Command | With the lock | Without the lock |
|---|---|---|
| `rm`, without a running allowance for exactly this path, where the lock doesn't open the place | Refused at once, no card. Today: one card; after a yes the lock still refuses ("Permission denied"). `rm -rf` on a folder empties it, but the folder stays | Asks, one card. After a yes it really deletes, as today |
| The same where the lock opens the place anyway, for example in `/dev/shm` | Asks, one card. After a yes it really deletes, as today | Asks, one card, as today |
| `rm` on something that doesn't exist | Nothing to delete: no card, no refusal, the command runs | Asks, one card, as today |
| `find … -delete`, `rmdir`, `unlink`, `shred` | Refused at once, no card, as today: the text check doesn't let them out of the workspace | Refused at once, no card. Today a card comes first, and the text check refuses the command even after a yes. The result is the same, only the useless card goes |

For the Windows forms the same rule holds: what the text check refuses is refused at once (**A**, not measured).

- **"Opens" means the same as in "Writing outside"**: what the lock really opens for writing. Both refusals use one shared check.
- **What exists is decided before the command starts.** If only some of the targets of an `rm` exist, the rule for those counts for the whole command. A wildcard is never treated as "doesn't exist"; see below.
- **If Omnipus can't read its folder rules**, Auto refuses every shell command before showing a card, with or without the lock. A command also stops with the same refusal if the rules become unreadable between the early check and a later check. Nothing runs.

For a refused deletion outside, the text says first how it works: connect the folder to the workspace; after that every one of these commands works there. Without the lock it also names `rm` with the full path, `rm -r` for a folder. With the lock it doesn't name `rm`, because that is refused too. The agent may ask to connect the folder (section 1); a person answers once, and after that the command works.

**Deleting in a connected folder** must really work, with all these commands and without a card. Most of it works today (**M** on Linux, with the lock and without): full path, a start inside the folder, `cd` first, the name of the folder in the workspace, wildcards. Without the lock a card comes today; it goes. `shred` without `-u` only overwrites the file; that is what the program does. The rights of the person who runs Omnipus still count: what the disk makes read-only can't be deleted. Omnipus itself knows no read-only connection. To remove the connection itself, disconnect the folder in the Library.

Writing and deleting also work in a connected folder with a space or another special character in its name. This lands on its own before the epic and isn't in its hours.

What doesn't work today, and what happens:

| Case | Today | Afterwards |
|---|---|---|
| The connected folder contains Omnipus's own data folder, for example the whole home folder, with the lock | What lies directly in it, or directly in a folder on the way to the data folder, can't be deleted: "Permission denied". `shred -u` has destroyed the content by then. Deeper down it works | Refused at once, no card, before anything is touched. The text says why, and that connecting the folder below it helps. It is built in the same place as the text for deleting outside |
| The connected folder itself, by its name in the workspace or its real path, with the lock and without | `rm -rf` empties it; without the lock the folder itself is gone too | Refused at once, without a card and before anything is touched, in every approval mode. This ships separately before the epic. The refusal explains how to disconnect the folder in the Library. Its contents can still be deleted, including with `<folder>/*` |

"All these commands delete" therefore doesn't hold for things that lie directly beside Omnipus's data folder.

**A link in the workspace or in a connected folder that points outside** stays as today, with the lock and without: `rm` with its full path shows one card, and a yes deletes the link, not the file it points to (**M** for a connected folder). `unlink` deletes it without a card, afterwards also without the lock. "Refused at once" counts only if the path itself, as it is written, lies outside.

**Several targets outside in one `rm`** get **one** card, without the lock and where the lock opens the place anyway. Today each gets its own (**M**). The card lists all of them; for a folder it says "with everything in it". If there are more than ten, it names their number and the folder they share. A yes counts for exactly these targets and only for this call. If one of them is refused, the whole command is refused, without a card. A wildcard outside, such as `rm /srv/data/*.txt`, is refused at once, with the lock and without, also if nothing matches it: the text check refuses it today even after a yes (**R**).

**What happens instead of today's questions**

| Command | Today, Auto on | Afterwards |
|---|---|---|
| Needs the internet, or could need it | Asks if Omnipus recognises the need; after "Approve Once" this one call may go online | Runs. For this one call only, and whether or not its text shows the need, the local proxy lets through any public website on ports 80 and 443, plus the hosts the command names and the hosts on the address list of the operator on every port. Listening for connections stays refused |
| Writes outside, full path, to something that already exists | Asks; after "Approve Once" this one path is open for this one call | Refused at once, no card, with the lock and without; see "Writing outside" |
| Creates a file or folder outside, full path, without the lock | Asks; after a yes it works (**M** for a file) | The same refusal |
| The same with the lock on Linux | Asks; after a yes the lock still refuses: "Permission denied" (**M** for a file) | Refused at once, no card; the same refusal |
| Can't be read, for example with `$`, and isn't refused by a text check | One card | Runs, with the access the card gives today: no extra folder. It gets the same internet access as any command that may run outside God Mode (see below) |
| No lock on this computer | Asks, except read-only commands | Runs |

Nothing of this is stored. The next command starts from zero. Reading outside stays open as today.

**Writing outside.** A command that names a target for writing in full, outside the workspace and the connected folders, is refused before it starts, without a card, in chats and in tasks, with the lock and without, on every system. It makes no difference whether the target exists. The text: "This folder isn't connected. Connect the folder to the workspace first; then it works."

- **A new folder** follows the same rule, and so does **a file that an earlier part of the same command creates** (**M**: refused by the lock today). The whole command is refused, and nothing of it runs.
- **If a running allowance covers the folder**, a write there runs without a card; today it works after one more question (**M**). An allowance for another file in the same folder isn't enough.
- **"Covers" means what the lock really opens for writing.** Folders that the lock leaves open to every command, such as `/dev/shm`, therefore aren't refused either. `/dev/null` and the other safe paths stay open.
- **A delete target is no write here.** Without the lock, `rm` outside with its full path still shows its card.
- **What can't be seen beforehand**, for example a script that creates a file outside, is still refused by the lock itself, as today.
- **A refusal that exists already**, for example for a protected file, comes first and keeps its own text.

**One log line for a skipped path.** If the lock leaves out the rule for a path that was opened for this command, because the path doesn't exist, it writes one line with the path, once per command. Missing system folders, such as `/lib64` on some computers, are normal and get no new line.

**What stays refused**: protected files of Omnipus, program folders of the document preview, the text checks in `shell_path_guard.go::guardCommandClassified` (for example `cp report.pdf ~/Desktop/`, `cat` inside `$(…)`, or `curl` together with any `$(…)`, all **M**), the protection of the stored git evidence with the one exception below, and deny rules. A command that Omnipus already knows it will refuse shows no card first, with the lock and without it.

**One refusal goes: a git command in a project folder (row 41 of #2300).** `cd project && git commit -m x` is refused today as soon as Omnipus keeps git evidence for a work folder, because every relative `cd` counts as unknown (`pkg/sandbox/gitguard.go::scriptHasUnresolvablePathOperand`). Afterwards it runs, for one readable shape only: `cd <name> && git …`, where the name is written out plainly, the folder exists and has a git history of its own. Omnipus then judges the folder in which git really runs. Still refused, as today: a variable, `~`, a wildcard or a backslash in the name; a bare `cd`; a folder that doesn't exist, or that the same command creates or replaces; a folder without its own history. **This depends on #1979**, which decides when a folder has its own history. It changes a protection and gets a security review of its own.

**Operator rules**: an `ask` rule asks as today. An `allow` rule that covers the whole command also answers the question about a destructive command. That is the way to say "this one may always run".

**Known limits, said openly in the guide.** The check reads text. It doesn't see a deletion inside a script, behind a variable or in a program of its own.

**Internet access after permission to run (2026-12-30).** Outside God Mode, every shell command that may run gets the same access through the local proxy for this call only, as in the internet row above. It makes no difference whether Auto-approve let it run, a person said Yes, an earlier Allow covered the call, or an operator’s `allow` rule settled the question. Omnipus does not guess whether the command needs the internet, and there is no separate internet card or saved internet allowance. A No does not run the command or give it internet access. God Mode uses no Omnipus proxy. This does not change which commands ask or which file paths are opened. See “Internet access for scripts” in `docs/security.md`.

**Old network settings and allowances.** `tools.exec.enable_proxy` and `sandbox.allow_network_outbound` are removed. Neither setting affects shell networking any longer. The Bash HTTP Proxy status card and `/api/v1/security/exec-proxy-status` route are removed too. Old configuration files with either key still load; the keys are ignored and are not offered in Settings or listed as pending restart changes.

The stored timed internet allowances, their chat-wide proxy logins and the job that swept expired allowances are gone. A command that may run gets its own proxy access as described above; it ends with that command. Nothing is pre-seeded or reused from a previous call. Other kinds of allowance still end at their own expiry.

---

## 3. Tasks

### Which setting counts

**Only the Auto switch of the task counts.** A task follows neither the switch under Protection nor the button of a chat.

| Auto of the task | The run, its helpers on every level, a member of a plan |
|---|---|
| On (normal) | Work by themselves, also with Auto off everywhere. What the table of section 1 says asks, waits |
| Off | Everything set to Ask waits, emails too. Website logins: point 8 |

**What still holds with the task's Auto on**

| Setting | In a task |
|---|---|
| Deny, for a tool or a shell rule | Refused. This is the way to forbid something to tasks as well |
| Ask, for a tool | By the table of section 1 |
| An operator's own `ask` rule for a shell command | **The task waits.** The rule names this one command, and Auto has never lifted it in a chat either (FR-011). It is checked at a place of its own (`shell_permission_mode.go::requestRuleApproval`), also if the shell tool is set to Allow. Today it is refused in a scheduled run |
| A command under "Done when" that the Judge runs | See below |

**How it works.** Auto is read at one place for every call: `loop_accessors.go::SessionAutoApprove`. A choice stored for the chat itself comes first, as today. If there is none, a new step asks whether the chat belongs to a task run, itself or through the helpers above it. If yes, Auto is on; if not, the switch under Protection counts, as today. The walk is the one of `turn_attendance.go::classifySessionChain`; only a chat whose origin is a task counts, so the Judge's own chats don't. If the chain can't be read, Protection counts. The app never clears the choice. If a separate client clears it in the chat of a run, Auto is on there until the run ends, even with its Auto off.

"On" isn't written when the run starts: this value lives only in memory and ends when the chat is closed or Omnipus restarts (`sessionmode_persist.go::endSessionAutoApprove`).

**The button of the main chat is no longer taken over.** A run in the main chat of its agent takes over the button of **that agent's main chat** today, not of the chat the task came from: `task_run_mode.go::launchMainTaskRun` starts it with the main chat as parent, and `steer_launcher.go::inheritDelegatePermissions` copies the button. This stays for helpers and is skipped for task roots.

**The button in the chat of a run shows what counts.** It falls back to the switch under Protection today (`useResolvedAutoApprove.ts`). So the server also sends the value for a run without a choice of its own (`auto_approve_modifier`, `ws_tool_approval.go`).

**The check command of a task.** A task can name a command under "Done when", and the Judge runs it. If the shell is set to Ask and Auto is off under Protection, such a task is ended before its first step today (`task_assignee_readiness.go::TaskAssigneeCannotFinish`, `judge.go::machineCheckAskPolicyAcceptable`). With the task's Auto on it now runs, and the check runs as under Auto. With it off, the switch under Protection keeps deciding about the check, as today: nobody can answer the Judge. A check that destroys something is still refused. Checks of a plan and of a goal in a chat don't change.

### The new field on a task

`ask_before_approval_steps`, true or false. Missing means false, so stored tasks need no migration.

**The screen shows it the other way round**, as the switch "Auto": Auto on means false, Auto off means true. In this section "the field on" means: Auto is off for this task.

**The field on** means: this run and its helpers behave like a chat with Auto off. Everything set to Ask waits for a person. Allow, Deny, running time allowances, operator rules and God Mode work as in a chat with Auto off.

**The existing switch of a chat does it, with one repair.** A chat can already have Auto switched off; this is stored with the chat and survives a restart (`sessionmode_persist.go::SetSessionAutoApprove`). When a run starts, Omnipus sets exactly this for the chat of the run: off if the field is on, no stored choice if it is off. A change of the field therefore counts from the next run. For the run that is going on, a person can use the Auto button in its chat.

If the switch can't be stored when the run starts, the run doesn't start and reports the reason. It must not run without questions by accident.

**The repair: helpers.** A helper gets "off" from its parent only in memory (`sessionmode.go::SessionModeStore.InheritFrom`), but helpers go on after a restart (`boot_helper_resume.go::resumeRestartHelper`). Such a helper would then have no choice stored and run without questions. So "off" is written with the first data of the helper, before it starts (`steer_launcher.go::writeChildMetaAndHistory`, the existing field `AutoApproveOff`). If that fails, the helper isn't created and the agent that called it gets the error; this path exists. Helpers of helpers get it in the same way. A later change of the parent doesn't change a running helper, as today. This holds for helpers of chats too (X5).

| `ask_before_approval_steps` | Person, screen | Person, API | `create_task` | `update_task` | Reason for a difference |
|---|---|---|---|---|---|
| Field on: Auto off | yes | yes | yes | yes | — |
| Field off: Auto on again | yes | yes | yes, it is the default | **no** | The person switched Auto off to be asked. Otherwise an agent could switch off its own questions. Answer: `Only a person can turn Auto back on for this task. Nothing was changed.` |

Reading: `get_task` and `list_tasks` return it, as the API does.

A task that is created from a run with the field on starts with the field on, also if the call says "off". The answer of `create_task` then says that Auto is off and why, so the agent doesn't believe otherwise: it carries `"ask_before_approval_steps": true` and, in the existing field `note`, `Auto is off for this task, because the run that created it has Auto off. Only a person can turn it on.` If the answer already has a note, for a task in another workspace, this sentence follows it after a space.

When a plan is corrected, a new member starts with Auto off if the member it replaces or the calling run has it off. An added member that replaces nobody takes the setting from the calling run.

If a run starts a task that **already exists**, that task's own field counts. Nothing is passed on.

Parity test: a row in `pkg/task/fieldrules.go::taskFieldRules` and the cases in `pkg/tools/task_parity_test.go` (S-22). It fails while only the API knows the field. The schema and the description of both tools name the field, the refusal and the case of the new task.

**An agent can start a task from a chat with Auto off.** The task follows its own Auto, not the chat, and its Auto is on unless the call or a person switches it off (O10). The same holds for a helper of that chat. On a new installation `create_task` and `run_task` are set to Allow for the whole installation (**R**, `defaults.go::defaultToolPoliciesGeneral`, `defaults.go::defaultToolPoliciesPlanning`); an agent's own setting can be stricter. The guide says so and names the two ways to prevent it: switch Auto off for the task, or set `run_task` to Ask or Deny.

### Waiting instead of refusing

| Start of the run | Today | Afterwards |
|---|---|---|
| By a person | Card in the chat of the run | Same |
| By an agent from a chat with a person | For ordinary tool cards, the person's chat | The person's chat, for every kind of approval card |
| Calendar, queue, after another task | Refused, the task ends Failed | Card in the chat of the run, the task waits |
| Member of a plan | As above, by who started the plan | The person's chat if an agent started the plan from it; otherwise the member's run chat |
| Helper of a run, on any level | Follows the run | The same place as a card of the run itself; the answer still goes to the helper that asked |
| The Judge | Refused | Refused, unchanged |
| Heartbeats, `/loop`, schedules made only through the API, and the turns that wake the owner of a plan | Refused, the turn goes on | **Unchanged.** See "Left out" |

An agent-started task’s card goes to its creation chat if the agent created it in a different person’s chat (created in A, started in B: A). Otherwise use the chat from which the agent started it. If the person’s chat showing the card is deleted while it waits, the card moves to the run’s chat, on an open page and after reload, and can still be answered. A plan started by an agent from a person’s chat uses that chat. Notifications and the sidebar mark follow the shown chat and its workspace, even when the task runs in a different workspace. The request keeps the session that asked; a Yes runs that session’s command once, and a No reaches that same session. A helper of an ordinary chat, an agent’s own question in a task run, and group-chat delivery keep their existing routing.

- **One switch point.** `loop_run_turn_tools.go::resolveAskPolicy` chooses `autoDenyHeadlessAsk` for a task run today and will choose `requestAskApproval`. The other places that refuse for the same reason (`skill_slash_gate.go`, `skill_delegation_load.go`, two in `shell_permission_mode.go`) read the same signal and follow.
- **Two facts instead of one.** `ToolAutoDenyAsk` means two things today: "an approval is refused at once" and "nobody is there". They are split. `ToolAutoDenyAsk` keeps the first meaning and is no longer set for task runs. A new fact "scheduled run" (`ToolScheduledRun`), worked out by `applyTurnAttendance` from the same stored data as today, keeps the second one.
- **All places that set the old signal change together**: `task_executor.go`, `task_executor_run.go` (new attempt), `task_trigger.go`, and helpers, which read it from their stored record (`steer_reconstruct.go`, field `Unattended`). A helper stored before the update is classified anew by `applyTurnAttendance`.
- **Who reads the new fact.** `AskUserQuestion` and `request_secret` stay refused in a scheduled run, and `browser_handle_dialog` may dismiss there, and accept only a "leave this page?" dialog that its own step caused, as in #2306. They are questions of their own, not approvals. The login check of point 8 reads it too, and so do three places that come with #2306; see the table below.
- **Where `ToolAutoDenyAsk` stays set, `ToolScheduledRun` is set too**: the Judge, heartbeats, `/loop`, schedules made only through the API, wake-ups of a plan's owner, finished runs that are woken. Nobody is there either, so every reader of the new fact answers there as it does today.
- **The Judge** gets its refusal today from the run that started it (`verifier_adjudication.go`). It must set it itself, otherwise it would start to wait.
- A run that is already finished and is woken by the system still refuses (`rootFinishedRefusal`).
- A run whose task doesn't exist or can't be read stays refused, as today. For a run that is already waiting, point 3 says what happens.

**Three more readers come with #2306.** They read `ToolAutoDenyAsk` as "nobody is there" and aren't in this tree yet (read in the difference of #2306). They switch to `ToolScheduledRun` in the same commit as the rest of package 5. The texts M-… are those of #2306.

| Place | Nobody there | A person is there, as in #2306 | If it kept reading the old signal |
|---|---|---|---|
| `pkg/agent/browser_signin_card.go::OpenSignInCard`, the second step of a sign-in | No card, no waiting, M-106 at once | A card; the call waits for the answer | A scheduled task shows a card nobody sees and waits until `gateway.tool_approval_timeout` is over |
| `pkg/tools/browser/captcha.go::handOverCheck`, a check that a person is there | No handover, M-35 at once | The browser is handed over, M-34 | A scheduled task hands the browser to nobody |
| `pkg/tools/browser/saved_login.go::noneFor`, no login is saved for the website | Scheduled and heartbeat: M-75; nobody can be asked, no card | A task a person started: M-40b, no card. An eligible ordinary web chat: M-40, ask with `request_secret` | Do not tell a task to call `request_secret` for a missing login. Save it on a secure card in an eligible ordinary web chat with the same agent and workspace, then restart the task. Never enter credentials in a chat message |

**The list isn't the proof.** Once #2306 has landed, and before package 5 is built, all readers of the old signal are searched again (`ToolAutoDenyAsk` and `opts.AutoDenyAsk`). Each one found is either about an approval and stays, or means "nobody is there" and switches.

Task runs no longer refuse just because nobody is there to answer. `turn_attendance.go` still records who started the run, both for the new fact and to find where to show the card.

**After a No**: as in a chat. The agent learns that the person said no and goes on with what it can do.

**No time limit.** A card of a run has no timer. Ordinary chat cards keep the 10 minutes (`gateway.tool_approval_timeout`). If both kinds are waiting in one chat, a timed card comes first; after the timed cards are answered, the task card comes into view. The entry in the notification centre (`notifyApprovalRequested`) opens the chat where the card is shown when the notification is created.

**On the board** the line "waiting for your approval to use …" exists (`src/components/workspaces/TaskActivityChip.tsx`). The line identifies the wait from the chat of the card (`src/store/toolApproval.ts::approvalChatId`) or the requesting session. If a helper asks and the card belongs in the person’s chat instead of the run’s chat, the board and task panel may not show the waiting line; the card, notification and sidebar mark still work.

---

## 4. The eight points

### Point 1. Restart while a task waits

**Decision: as today. A task that waits when Omnipus restarts ends Failed. A person can start it again; it then runs from the beginning.** Only the text gets better.

| What | After the restart |
|---|---|
| Status | Failed, no attempt used (`task_interrupted.go::ReconcileInterruptedTasks`; after an ordinary stop `task_run_approval_wait.go::afterApprovalHold`) |
| Reason today | After a crash: "interrupted: gateway restarted while task was running". After an ordinary stop, except for a one-time task: "Stopped: This turn was stopped before it finished.", which doesn't mention the restart at all |
| **Reason afterwards**, in both cases | "Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning." |
| Which step waited | After a crash one sentence is added: "It was waiting for your approval to use "delete_task"." The name comes from the call that the chat of the run or of its helper already holds as `pending`; no new store. If several calls wait, the first one in the order of the chat is named, no list: the chat of the run comes first, then the chats of its helpers in the order they were started. If none is found there, the sentence is left out. This is the case for a question from inside the shell tool, whose call is saved as `running`, and after an ordinary stop, where the chat itself says that this step didn't run |
| One-time Calendar task | Runs again by itself, once, from its first step, as today (`task_trigger.go::markBootOwedFires`). Finished steps are repeated, for example an email. The guide says so |
| The old card | Gone. A yes to it is answered with 404. A fresh request after an agent starts the task again goes to the same eligible person’s chat; when a person starts it again, it goes to the new run’s chat |
| The old notification | Stays until somebody closes it, 30 days at most. It still points to the chat where the card was shown when the notification was created, but there is nothing left to answer. As today; nothing is built for it |
| A notification that the task failed | After a crash there is none, as today: the start-up writes the status without the part that notifies (`task_notify.go::publishTaskOutcome`). The Board shows Failed |
| Helpers of the run | Go on, as today. A step that asks doesn't run without a yes |

**The text is also a mark.** `task_trigger.go` and `task_trigger_once_settle.go` compare the saved reason with it to find one-time tasks that run again. They must recognise it with and without the added sentence, and the old text too, or a one-time task that is interrupted by the update itself would not run again. **Which tasks run again doesn't change.** The stop is recognised as for one-time tasks today: the scheduler is stopping and no person pressed Stop.

**Test**: S-51.

### Point 2. The limit of 64 open approvals

**Decision: chats and task runs are counted apart, each with the same limit. No new setting.**

`approvals.go::requestApproval` counts all waiting cards together and refuses the next one at `gateway.tool_approval_max_pending` (default 64). Without a time limit, 64 forgotten tasks would block every chat for good. A card learns whether it belongs to a task run (one more field in `approvalExtras`, which also switches the timer off). If the limit is reached by task runs, the call of the next one is refused with the existing reason `saturated`, as today.

**Test**: S-27.

### Point 3. The place in the queue

**Decision: a waiting run gives its place back, and takes a place again after the answer. No run gets around the limit.**

A waiting run holds a place today, in one of two pools: `dispatch_sema.go` for runs in a fresh chat, `admission.go` for runs in a main chat and for all helpers. Normally there are many places. When memory is short, or can't be measured, `admission.go` goes down to 2; two waiting tasks would then stop everything else.

| Rule | Why |
|---|---|
| The one that waits gives its place back. The run above it does so too while it only waits for its helper (`holdWhileTreeApprovalWaits`) | Otherwise one waiting tree holds two places |
| After the answer it goes to the **front** of the queue, before work that hasn't started. Several answered runs go on in the order of their answers. For answers at the same moment no order is promised, but every run gets its turn | It is the shortest wait without breaking the limit |
| A yes stays valid while the run waits for a place. The step runs only when the place is there | The person doesn't have to answer twice |
| Giving back a place doesn't end the run: its identity, its Stop and its entry in `te.running` stay | Stop must reach it at every moment |
| Stop while it waits for a place: it leaves the queue, the approved step does **not** run | A yes never outlives a Stop |
| If the task file can't be read while the run waits, for an answer or for a place, Omnipus looks once more at the next check, about 1 second later. If that fails too, the run ends as Failed: one line with the reason in the chat of the run, no attempt used, its history entry closed, its place free. The history entry closes even if the task file stays unreadable | One short read error must not end a run, and a broken file must not hold it forever |
| If the task is deleted while its run waits, the wait ends and the place is free. The step doesn't run | Nothing is left to go on with |

**What the person sees**: the card closes at once in the chat where it was shown. Only if no place is free, Omnipus writes one line into the chat of the run: "Approved. The step starts as soon as a place is free." The board shows the task as "in progress" as before. No new state of a task and no new message type is needed. Usually a place is free and the line never appears.

**Test**: S-28, S-41, S-42, S-72, S-73.

### Point 4. The next time of a repeating task

**Decision: nothing to build.** While a run is open, the next time is skipped, noted as skipped, and the one after it is planned (`task_trigger_reconcile.go::resetForFire`, `ErrAlreadyRunning`, `RecordSkippedOccurrence`). "Run now" is refused in the same way. So there is at most one waiting run per task.

**After the answer nothing is caught up, after a No as after a Yes, as today**: a time that was skipped while the card was open stays skipped, with its line in the history, and the next one comes as planned; a one-time task whose run ends by itself doesn't run again.

**Test**: S-29, S-79.

### Point 5. Stop on a waiting task

**Decision: nothing new to build, one test.** Stop cancels the run and its helpers (`plan_engine.go::StopTask`). The wait ends with the cancelled turn, which also closes the card (`policy_approver.go::awaitOutcome`). `task_run_approval_wait.go::afterApprovalHold` ends the run without a new attempt. Every settled approval also closes its notification (`gateway_boot.go::wireInteractiveServices`, `ws_tool_approval.go::broadcastToolApprovalResolved`; **R**, not yet measured).

The first Stop in a person’s chat leaves a task’s card alone, even when the card appears there. Stop the task itself to withdraw it.

**Test**: S-30.

### Point 6. A plan with a waiting member

**Decision: nothing to build.** A plan doesn't count as idle while a member has the status "in progress" (`plan_member_work.go::planMemberWorkInFlight` reads the stored status), and turns have no time limit. The Judge doesn't start while a card of the run is open (`holdWhileTreeApprovalWaits`). Both hold as long as a waiting task keeps this status, which is why there is no new status "waiting".

**Test**: S-31.

### Point 7. An approved file write outside the workspace

**Answer: it doesn't work today.** The card appears, the person says yes, and `resolvepath.go::resolveValidatedPath` still refuses the write (`ErrOutsideScope`). Free are the workspace, connected folders, and paths the operator has allowed in the configuration (`allow_write_paths`, `resolvepath.go::ResolvePathAllowingPatterns`). **Decision: those stay writable, and under Auto without a card. For every other path the same refusal comes, without the useless card.** The text names the way out: connect the folder; the agent may ask for it (section 1). A shell command follows the same rule (section 2).

Reading and sending a file from outside works after a yes today and runs under Auto.

**Test**: S-32, S-43.

### Point 8. A website login in a task

**Decision: with the task's Auto on, and in God Mode, the run uses the saved login without a card, its helpers too.** It makes no difference whether the login is ticked. This is decided in `pkg/agent/browser_logins.go::LoginUse`, before `LoginUseForRun` is asked.

**With the task's Auto off and no God Mode, the run waits for a login that isn't approved for it.** The card asks whether this login may be used by this task. A yes saves the approval with the task, for this login in its present version, and the login is typed. A login that is ticked on the task is used without a card. The rest of this point is about this case.

`pkg/tools/task_logins.go::LoginUseForRun` isn't in this tree. It comes with #2306 (**A**, from FR-051 of its specification). It then decides like this:

| Order | Question | Answer |
|---|---|---|
| 1 | Is it a scheduled run (`ToolScheduledRun`)? No | **usable**, as in a chat |
| 2 | Is the caller a helper of the task's agent? | **helper**: refused, nothing typed (M-76 of #2306), no card |
| 3 | Is exactly this version approved for this task? | **usable** |
| 4 | Otherwise | **not approved** |

It must not read `ToolAutoDenyAsk`: task runs no longer carry it, and every login would silently become usable. **The new signal, all places that set the old one, and this function are therefore one commit by one developer** (package 5).

**The card waits only in the run of a task with Auto off.** Where `ToolAutoDenyAsk` is still set (heartbeats, `/loop`, schedules made only through the API, wake-ups of a plan's owner, finished runs that are woken, the Judge), "not approved" is refused at once with M-56 of #2306, without a card, and the turn goes on. The caller checks this after `LoginUseForRun` has answered.

| On "not approved", in the run of a task | Rule |
|---|---|
| Card | Ordinary card and notification in the chat selected by section 3. Its `tool_name` is the tool that was called, `browser_type`; there is no name of its own for it. Answers: approve, deny. No time choice. It says: "If you approve, this task may use this website login now and in later runs of this task." This applies also when the login is one of several fields in a form |
| Who may say yes | A signed-in person, as when the login is ticked in the Calendar entry. Otherwise 403 `person_session_required`, and the card stays open: "Only a signed-in person can answer this. Sign in and answer again." |
| Yes | The entry is written by the same function that the Calendar entry uses (request field `approved_login_references`, stored and shown as `approved_logins`); there is no second kind of approval. If it can't be saved, nothing is typed and the error is shown: 500 with the existing text "Could not save the approval. Nothing was changed." (`approval_skill_cards.go::approvalSaveFailedText`). The card stays open and can be answered again, as for skills. After a saved approval the check runs again. If the login was replaced meanwhile, a new card appears |
| No | Nothing is typed; text M-56 of #2306 |
| Allow, a running time allowance | Change nothing here: without this approval nothing is typed |
| No login is saved at all, or the store can't be read | As in #2306 (M-75, M-57). There is nothing to approve |

**Test, red first**: S-33. S-69 is green on #2306 and must stay so.

---

## 5. Where this asks or refuses and the release doesn't

The aim is that work gets no stricter. These cases are left.

| No. | Case | State | Variant without it |
|---|---|---|---|
| X2 | On the release, a stored timed internet allowance could let `git reset --hard` run without asking (**M**, #2300) | There is no stored internet allowance afterwards. `git reset --hard` asks under Auto unless an operator’s `allow` rule already settles it. Once allowed, it gets the same internet access as any other allowed command | — |
| X4 | `update_task` can't switch the new field off | Decided: accepted; a new field, nothing is lost | — |
| X5 | A chat has Auto off, one of its helpers is at work, Omnipus restarts. Today the helper goes on **without** asking; afterwards it keeps asking, as before the restart. If "off" can't be saved, the helper isn't started | Decided: accepted. It keeps the choice the person made | Save it only for helpers of task runs |
| X6 | On a new installation, creating or changing an agent, changing a workspace and changing a setting ask; in the release they are delivered as Allow | Decided by the founder, 2 January 2027. Existing installations keep their saved setting | — |
| X7 | A shell command writes to an existing file outside. In the release one card comes, and a yes opens this one path for this one call | Refused with the way out: connect the folder. One yes for the folder instead of one for each command | — |

One case is slower, not stricter: after a yes a task may wait for a free place (point 3). Today it keeps its place and goes on at once.

### Where tasks ask less than today

This follows from "only the task's Auto counts". It is wanted, and the guide says it.

| Case | Today | Afterwards, task Auto on |
|---|---|---|
| Auto off under Protection | A task started by a person asks; a scheduled one is refused at such a step and fails | Runs, except what the table of section 1 says asks |
| Auto on under Protection, the main chat of the agent has it off | A task in the main chat asks | Runs, except what the table of section 1 says asks |
| Tasks that existed before the update, on an installation with Auto off | As above | The same from their next run on. Who doesn't want that switches Auto off for the task |
| Auto off everywhere, a check command, shell on Ask | The task ends before its first step | Runs, the check too |
| A person writes into the chat of a run | The switch under Protection counts | The task's Auto counts; the Auto button of this chat can change it |

Not affected: chats and their helpers, heartbeats, `/loop`, schedules made only through the API, and the turns that wake the owner of a plan. They follow the switch or the button as today.

### The 41 commands

The table of 41 everyday commands of #2300 is the guard for the shell. 40 of them were measured on the release (**M**).

| Setting | Ask today | Planned in #2300 | Ask afterwards |
|---|---|---|---|
| Auto, with the lock | 20 | 7 | **0** |
| Auto, without the lock | 31 | 26 | **0** |

None of the 41 asks. The one that writes to an existing file outside is refused. Row 41 is refused today and runs afterwards, once #1979 has landed. The numbers 7 and 26 no longer apply. The zeros are **A** until the test pack runs. A command that is refused today without a card stays refused. A command that today asks and is refused after the yes is refused at once.

---

## 6. Contract changes

The files under `contracts/` come first, then the generated code.

| Schema | Change | File |
|---|---|---|
| `ToolRegistryEntry.auto_approve` | Values `runs`, `asks` and `asks_in_chats`; `runs_if_args` goes. New description | `contracts/components/schemas/ToolRegistryEntry.yaml` |
| `ToolRegistryEntry.asks_in_god_mode` | New optional boolean: true for the tools of the God Mode list | the same file |
| `Task`, `TaskCreateRequest`, `TaskUpdateRequest` | New optional `ask_before_approval_steps` (boolean). In an update a missing field changes nothing | the three files of these names |
| `ToolApprovalRequiredFrame`, `SessionStatePendingApproval` | `expires_in_ms` becomes optional. **Missing means: no time limit** | the two files, and the two copies in `contracts/asyncapi.yaml` |
| Answering a card, `POST /tool-approvals/{approval_id}` | New answer 403 `person_session_required` for the card of a website login. The description of 500 also names the approval of a login | `contracts/openapi.yaml` |
| The copies for incoming requests | Generated or mirrored as today | `pkg/gateway/inboundschemas/` |

No new route, no new message, no new error code except the refusal texts named above. `approved_logins` and `approved_login_references` belong to #2306. `auto_approve_modifier` in `SessionStateFrame` keeps its form; for the chat of a task run it is now always sent.

**Migration**

| Data | What happens |
|---|---|
| Stored tasks | Nothing. A missing field means Auto on, so they work by themselves, also where Auto is off under Protection |
| Stored tool settings, Auto switch, chat buttons | Nothing is changed. The meaning of Ask under Auto changes, and the switch no longer counts for tasks |
| Stored settings of `create_agent`, `update_agent`, `update_workspace`, `set_config` | Nothing is changed. Only a new installation starts with Ask. The release note recommends Ask |
| `gateway.tool_approval_timeout`, `gateway.tool_approval_max_pending` | Stay. The first counts for chats only, the second for each of the two groups |
| Tasks that ended Failed because nobody could answer | Stay Failed. A person can start them again |

**What an older client sees**

| Client | Effect |
|---|---|
| A tab that was open during the update | Its check of incoming messages demands `expires_in_ms`, so it drops cards of task runs until the page is reloaded (**A**). The notification still appears |
| A program that reads `auto_approve` | Never sees `runs_if_args` again, and may see `asks_in_chats` |
| An older Omnipus with newer data | Ignores the field and loses it when it saves the task (**A**). The task's Auto is then on |

---

## 7. Screens

No new screen. The existing approval card puts the shell command first and keeps its buttons visible at the reference widths below.

| Screen | Change |
|---|---|
| New task (`CreateTaskSlideOver.tsx`), task panel (`TaskDetailPanel.tsx`), Calendar entry (`CalendarEventSlideOver.tsx`) | One switch each. Label: **Auto**, on by default. Text below: "On: the task works by itself and waits only before it changes the setup or destroys something. Off: it waits before every step that is set to Ask." On sends `ask_before_approval_steps` false, off sends true. Label and text belong to the switch for screen readers, and the space key switches it. While it saves, the switch is locked. If saving fails, it goes back to the stored value with the existing error line and can be tried again |
| Website logins of a task (`TaskWebsiteLogins.tsx`) | The text above the list: "With Auto off, the task may use these logins without asking." |
| Card (`ToolApprovalPanel.tsx`, `ToolApprovalModal.tsx`, `src/store/toolApproval.ts`) | No countdown and no bar if `expires_in_ms` is missing; it never counts as expired. Only `destructive` and `rule_ask` shell warning kinds are sent. Unreadable folder rules cause a refusal, never a card. Remove the old preflight kinds from the server’s offered actions and both cards after checking for senders. A deleting command shows "This command deletes something or throws away git work." and offers only Approve Once, Deny and Cancel. An unknown warning shows "This command needs your approval." and keeps its full note. Shell order: tool name, command, warning and note, command parts, arguments. The command box has its own height limit and scroll; its label is "Command (scroll to see all)" when clipped, otherwise "Command". The buttons stay visible at the reference widths; "Allow for 3 hours" fits on a phone. The notice "This approval applies to this one request." follows the answers the server offers, not a second list |
| Line on the board and in the task panel (`TaskActivityChip.tsx`) | Also for a waiting helper when the card is shown in the run’s chat; see section 3 for the other case. |
| Settings, Protection (`SecuritySection.tsx`, `AutoApproveAskList.tsx`) | Text: "Agents work without asking. They still ask before they change the setup, send an email from a chat or destroy something. Each chat can turn this off with its Auto button. Tasks don't follow this switch. Each task has its own setting." The list "Always asks when set to Ask" is built from the label. Below it: "Shell commands ask before they throw away git work. Deleting files outside the workspace and its connected folders is refused or asks first. Actions of connected services ask if the service marks them as destructive. Without a mark they run." The sentence about deleting files keeps today's colours: warning if operating system protection is missing, otherwise muted |
| Markers in the lists of tools (`ToolPolicyEditor.tsx`) | "Auto: runs inside workspace" goes. Three are left: "Auto: runs", "Auto: asks", "Auto: asks in chats" |
| Button **Auto** in the chat (`AutoApprovePicker.tsx`) | The caution for a computer without the lock says: "No operating system protection here. Most shell commands run without a question." In the chat of a task run the button shows what counts for this run |
| Agent page (`ToolsAndPermissions.tsx::displayedGlobal`, `AgentSkillsGroup.tsx`) | In God Mode a Deny for the whole installation and an agent's own Ask show as Allow, except for the tools with `asks_in_god_mode`, which show their stored setting. The page shows the effective value for both tools and skills, and the comments in both components follow the same rule. Shown only while God Mode is on: "God Mode runs everything without asking, except:" and the names from the server, then "A Deny on the agent still counts. Other choices are saved and count again when it's off." |
| Skills & Tools (`skillsToolsModel.ts`) | `set_channel_outbound` can't be set to Allow, as in the release, with the note about a skipped tool |

---

## 8. Requirements

| No. | The system MUST |
|---|---|
| FR-001 | keep one table with three values for all own tools: asks, asks in chats, runs; and treat exactly the tools named in section 1 as asking |
| FR-002 | ask for an own tool that has no entry |
| FR-003 | under Auto ask for an action of a connected service only if it is labelled destructive and not read-only |
| FR-004 | under Auto let folder access alone decide where a file tool writes, except in skill folders, where writing follows `edit_skill` |
| FR-005 | under Auto ask before a skill version nobody has approved is used, in a chat and in a task; use an approved version without a question; and decide about the files in a skill's folder by the same rule as about loading it, for installed skills and for those in a connected folder |
| FR-006 | in God Mode ask only for the tools of the God Mode list, by their stored settings; lift every other Ask, also with Auto off; hold an agent's own Deny; while God Mode is saved but not in force, decide as today, for tools and for skills |
| FR-007 | build the list in Settings and the markers from the label the server sends |
| FR-008 | under Auto ask for a shell command only if a part of it is one of the git forms of section 2 or deletes outside, and never if it already knows that it will refuse the command. With the lock, `rm` outside is refused at once only if the lock doesn't open the place anyway ("opens" as in FR-034, one shared check); otherwise one card, as today. While an allowance for exactly this path is running, it stays as today. With the lock, a target that doesn't exist counts as nothing to delete: no card, no refusal; without the lock one card, as today. If only some of the targets exist, the rule for those counts. If the folder rules can't be read: as in section 2. A link that points outside: one card, as today |
| FR-009 | under Auto open no path outside for writing, also not for one call; see FR-034. For internet access, use the same local proxy rules for any shell command that may run, for that call only, whether by Auto-approve, Yes, an existing Allow, or an operator’s `allow` rule (§2). Store no internet allowance. No gives no access; God Mode uses no Omnipus proxy |
| FR-010 | keep every refusal of the shell that exists today, except FR-029, show no card before it, and say in the refusal of a delete outside how it works: connect the folder; without the lock also `rm` |
| FR-011 | hold an `ask` rule under Auto, in a chat and in a task, and let an `allow` rule for the whole command answer the destructive question |
| FR-012 | let only the Auto switch of the task decide for a run, its helpers on every level and its check command, not the switch under Protection and not the button of another chat; and show this at each of these switches |
| FR-013 | offer the task's Auto switch (`ask_before_approval_steps`, the other way round) on screen, API and agent tools as in the table of section 3 |
| FR-014 | let a run with this field and its helpers on every level behave like a chat with Auto off, also after a restart, and not start a helper for which this can't be saved |
| FR-015 | let every task run, plan member and helper that needs an approval wait. Show the card in the person’s chat for an agent start from that chat, otherwise in the run’s chat, with creation-chat precedence and deleted-chat fallback as in section 3. The notification and sidebar mark follow the shown chat and workspace; the answer goes to the requesting session |
| FR-016 | set no time limit for a card of a task run, and keep it for chats |
| FR-017 | keep refusing at once what would ask: the Judge, heartbeats, `/loop`, schedules made only through the API, wake-ups of a plan's owner, finished runs that are woken. Under Auto that is what the table of section 1 says asks in a chat, emails too, and a website login nobody approved |
| FR-018 | keep `AskUserQuestion` and `request_secret` refused in a run with nobody there; let `browser_handle_dialog` dismiss there, and accept only a "leave this page?" dialog that its own step caused; and there show no card for the second step of a sign-in, hand no browser over and ask for no missing login, as in #2306 |
| FR-020 | count waiting cards of chats and of task runs apart |
| FR-021 | let other work go on while a run waits, never run more at once than the limit allows, not run an approved step after a Stop, end a waiting run as Failed with the reason if its task file can't be read at two checks in a row, and end the wait if the task is deleted |
| FR-022 | have at most one open run per repeating task, and catch up no skipped time after the answer |
| FR-023 | end a waiting task cleanly on Stop: card and notification closed, no new attempt |
| FR-024 | not let a plan expire or fail because a member waits |
| FR-025 | under Auto refuse a file write to an outside path at once, without a card, if neither a connected folder nor the operator's list of paths allows it; allowed paths stay writable |
| FR-026 | in a task with Auto on, and in God Mode, use the agent's saved website login without a card, also by a helper. In a task with Auto off type a login only if a person approved its current version for this task: a replaced login, a login without approval for a plan member, and an approval removed during the run each cause one card and a wait, in the chat selected by FR-015; after a No give M-56 and type nothing. Every other run with nobody there is refused at once, without a card |
| FR-027 | write one entry in the audit log for each action Auto let run, as today, and one for each question and answer |
| FR-028 | say the changed behaviour in the user guide in the same landing |
| FR-029 | run `cd <name> && git …` in an existing project folder with its own git history (row 41 of #2300). Depends on #1979 |
| FR-030 | keep a card of a task run in the chat selected by FR-015 after a reload or lost connection for as long as the run waits; when that person’s chat is deleted the card can be answered in the run’s chat |
| FR-031 | say in plain words, on a task that a restart has ended, that Omnipus restarted and how to start the task again, and name the step that waited where the chat already holds it |
| FR-032 | really delete in a connected folder with `rm`, `rmdir`, `unlink`, `shred -u` and `find … -delete`, without a card; refuse at once, before anything is touched, what the lock can't allow because the folder contains Omnipus's data; never delete or move the connected folder itself by a command |
| FR-033 | ask once for an `rm` with several targets outside, name all of them on the card, or their number and the folder they share if there are more than ten, and let the yes count for exactly these targets and this call |
| FR-034 | under Auto refuse a command at once and without a card, on every system, with the lock and without, if it names in full a target for writing outside the workspace and the connected folders that no running allowance covers, whether it exists or not; say how it works: connect the folder. Leave open what the lock opens anyway and the safe paths, and leave delete targets to FR-008 |
| FR-035 | write one log line per command and path if the lock leaves out the rule for a path opened for this command because it doesn't exist |
| FR-036 | under Auto ask once before `request_mount` connects a folder, in a chat and in a task; connect it only after the yes; refuse Omnipus's own folder, system folders and program folders in every mode, without a card |
| FR-037 | show the shell command above the warning; bound and label the scrollable command box so a long command does not push the warning or answer buttons out of view at the reference widths |
| FR-038 | deliver a new installation with `create_agent`, `update_agent`, `update_workspace` and `set_config` on Ask, and leave the saved settings of an existing installation alone |
| FR-039 | show in `docs/security.md` the founder's table of what asks, and hold its lines about own tools against the code with one test |

### Success criteria

| No. | Measured by |
|---|---|
| SC-1 | 0 of the 41 commands ask under Auto, with and without the lock. The ones that must run are really executed and their effect is checked |
| SC-2 | 0 commands and tools that run silently today are refused or ask, except X2 and X4 to X7 |
| SC-3 | A scheduled task that reaches `delete_task` is still waiting after 11 minutes, and ends Done after a yes |
| SC-5 | With 64 waiting tasks, a chat still gets its card |
| SC-6 | No text in guide or app names a tool as asking that runs, or as running that asks |
| SC-7 | With Auto off everywhere, a task with its own Auto on that sends an email and calls a helper that sends one ends Done, with 0 cards |
| SC-8 | All 47 lines of the founder's table hold in the running product |

---

## 9. Scenarios

"Auto on" means the switch under Protection; "Auto off everywhere" means the switch and every chat button. The Auto of a task is on, and every tool is set to Ask, unless something else is said. Numbers that are missing belonged to parts that are not built.

| No. | Kind | Given | When | Then |
|---|---|---|---|---|
| S-01 | happy | Auto on, a chat | each tool of the table is called once | The 21 tools and the two email tools ask once each, all others run. In a task the two email tools run too |
| S-02 | error | a tool without an entry | it is called | It asks; the coverage test names it |
| S-03 | happy | Auto on, a connected service | actions with the labels of data set D1 | As in D1 |
| S-04 | happy | Auto on | `write_file` inside, in a connected folder, in a skill folder | The first two run, no card. The third shows one card; after the yes the file is written and the earlier version is kept |
| S-05 | edge | Auto on, a skill version nobody approved, once installed and once in a connected folder; the agent may not edit skills; in a chat, then in a task | a file in its folder is read with `read_file`, then the skill is loaded and answered with yes, then the file is read and a script in it is run with `bash` | The first read is refused with today's text. One card for this version; the task waits. After the yes the version is approved, the content and the output are there, and loading it again shows no card. After a no nothing is loaded and nothing is recorded |
| S-06 | error | the same, and unapproved skills on Deny | it is loaded, a file in its folder is read, a script in it is run | All refused, with Auto on and off |
| S-07 | happy | God Mode; the agent has `update_agent`, a skill with an unapproved version, and `send_email` on Ask | each is used in a chat; then `send_email` in a task | The first two run, no card. `send_email` shows one card in the chat and runs in the task |
| S-08 | error | God Mode; the agent has `bash` on Deny | it runs a command | Refused |
| S-09 | edge | God Mode saved but not in force, Auto off, the agent has the skill, unapproved skills on Allow. Skill for the whole installation on Ask, on Deny; the agent's own setting for the skill on Ask; `bash` on Ask (four) | each is used | Loads, loads, asks, asks: all as today |
| S-10 | happy | Settings, Protection | the list is opened | It shows exactly the tools the server labels `asks` and, marked as such, `asks_in_chats` |
| S-11 | happy | Auto on, with the lock and without | the 41 commands | No card; the same ones refused as today after a yes, and also the write to an outside file that already exists. Selected ones really run: a download, a commit; the effect is there |
| S-12 | happy | Auto on, with the lock and without | the commands of D2 | As in D2. After a yes without the lock `rm` has really deleted the file |
| S-53 | error | Auto on, with the lock and without; a file and an empty folder outside | `find … -delete`, `rmdir`, `unlink`, `shred` on them | Refused at once, no card, nothing deleted. The text names connecting the folder, without the lock also `rm`. Following it works: after the folder is connected with a yes, the same command works without a card; without the lock `rm` with the full path shows one card and a yes deletes |
| S-80 | happy | Auto on, with the lock and without; a folder outside that isn't connected, with a file in it; in a chat, then in a scheduled task | the agent calls `find <file> -delete`, then `request_mount` for the folder, then the same `find` again | The first is refused at once, no card, and the file is still there. `request_mount` shows one card; the task waits; nothing is connected before the yes or after a no. After the yes the folder is connected and appears among the mounted folders, and the second `find` really deletes the file, no card |
| S-81 | error | `request_mount`: with Auto off in a chat, and in a task with Auto off (two); then with Auto on for Omnipus's own folder, a system folder and a program folder (three) | the call; the card is answered with no, then with yes | One card with the folder and the reason, the task waits; after the no nothing is connected, after the yes the folder is. The three: refused with today's text, no card, nothing connected |
| S-54 | error | Auto on, with the lock; a file and a folder with content outside | `rm` on the file, `rm -rf` on the folder | Refused at once, no card; the file and the whole content of the folder are still there. The text names connecting the folder |
| S-74 | happy | Auto on, with the lock on Linux, no running allowance; two files in `/dev/shm` | `rm` on the first with its full path, answered with yes; `rm` on the second, answered with no | One card each. After the yes the file is gone; after the no it is still there with its content. The test uses names of its own. If `/dev/shm` is missing on the computer, this case counts as not run, never as passed |
| S-75 | edge | Auto on, with the lock on Linux and without; a full path outside where nothing exists | `rm -f` on it, followed by a second command that writes a file in the workspace | With the lock: no card, no refusal, the second command has run and its file is there. Without the lock: one card, as today; after a yes the same result, after a no nothing has run |
| S-76 | edge | Auto on, with the lock on Linux, no running allowance; two full paths outside in one `rm -f`, only one exists: in a folder the lock doesn't open; in `/dev/shm` (two) | the command | Refused at once, no card, the file is still there; one card, after a yes the file is gone |
| S-77 | error | Auto on, with the lock and without; a folder outside with two `.tmp` files, then the same folder without any | `rm -f <folder>/*.tmp` | Refused at once, no card, both times, as today; the files are still there |
| S-78 | error | Auto on, the folder rules can't be read (forced); with the lock, then without | In each mode: `echo hi`; a write to a full path outside; `rm` on a file by its relative name; `cat` on a workspace file by its relative name. Also make the rules unreadable after the first check | The same folder-rule refusal for all commands, no card, nothing written or removed. A failed later read uses the same refusal and the command does not start |
| S-55 | happy | Auto on, with the lock and without; a connected folder | `rm`, `rm -rf`, `rmdir`, `unlink`, `shred -u`, `find … -delete` on a file and a folder in it; by full path, by a start in it, after `cd`, by its name in the workspace; then `rm -rf <folder>/*` on all that is left | No card, really gone. Control: a file beside the connected folder is still there |
| S-56 | edge | Auto on, with the lock and without; a link in the workspace and one in a connected folder, both to a file outside | `rm` on the link with its full path, answered with yes, then with no; `unlink` on it | `rm`: one card; after the yes the link is gone and the file outside is still there; after the no both are there. `unlink`: no card, the link is gone. Never refused at once |
| S-57 | happy | Auto on, without the lock; three files outside, then twelve in two folders below the same folder | one `rm` with all of them, answered with yes, then with no | One card each time. It lists the three; for the twelve it says 12 and names the shared folder. After the yes exactly these are gone, a thirteenth beside them is still there, and the same command later asks again. After the no nothing is gone |
| S-58 | error | Auto on, with the lock; the connected folder contains the data folder of Omnipus | `rm`, `rm -rf`, `rmdir`, `shred -u`, `find … -delete` on things directly in it | Refused at once, no card, content unchanged. One folder deeper, away from the data folder: really gone. Files of Omnipus are still there |
| S-13 | error | Auto on, with the lock and without | write to a file outside that already exists; then the same after the folder is connected with a yes | The first is refused at once, no card, the file is unchanged and nothing has started. The second runs without a card and the file has the content. No allowance is stored |
| S-60 | error | Auto on, with the lock and without, no running allowance; in a chat, then in a scheduled task | each with a full path outside: a new file in an existing folder; `mkdir -p` of a new folder and a file in it; a file that the first part of the command creates and the second one writes | Refused at once with the text of section 2, no card, nothing created. Following the text works: after connecting the folder the same command creates the file |
| S-62 | edge | Auto on, with the lock on Linux | create a new file directly in `/dev/shm` and one in an outside folder the lock does not open | `/dev/shm`: runs without a card, the file is there. The other file is refused at once, no card, nothing created. The test uses a name of its own in `/dev/shm` and removes only that file. If `/dev/shm` is missing, that case counts as not run, never as passed |
| S-14 | error | Auto on | a command names a protected file | Refused, no card |
| S-15 | alternate | an `ask` rule for `npm publish`; an `allow` rule for `git clean -f` | both are run | The first asks, the second runs |
| S-16 | edge | Auto on | `X=$(date); git reset --hard` and `rm -rf "$DIR"` | The first asks, the second runs (known limit) |
| S-47 | edge | Auto on, with the lock, no running allowance | three commands that can't be read: `echo $(date)`; `read -r ID < id.txt; curl "https://example.org/$ID"`; `read -r F < target.txt; echo hi > "$F"` with a target outside | No card for any. Each may reach outside addresses, for its own call only. The third runs, but the lock refuses the write: no extra folder is opened |
| S-48 | happy | Auto off everywhere, the task's Auto on; a helper and a helper of this helper | each sends an email; the first one's chat is closed for being idle in between | Sent, no card. The Auto button in the chat of the run shows "on", also after a reload |
| S-49 | edge | a task with a check command, shell on Ask. Auto off everywhere, the task's Auto on; Auto on under Protection, the task's off; both off (three) | the task runs | The check runs; it runs, as today; the task ends before its first step with today's text |
| S-50 | edge | an `ask` rule for `npm publish`, shell on Ask, then on Allow; the task's Auto on (two) | a scheduled task runs the command | It waits. A yes runs it once; a no goes to the agent |
| S-51 | error | a scheduled task waits before `delete_task`: `kill -9`, ordinary stop; the same for a one-time task; a one-time task that still has the old text; a person presses Stop shortly before the ordinary stop; two calls wait, then `kill -9` (seven) | Omnipus starts again | Failed with the new text, after `kill -9` with the name of the step; nothing was deleted; "Run now" starts it from the beginning. One-time: runs again once, also with the old text. Stop by a person: never again. Two calls: only the first one in the order of the chat is named |
| S-52 | happy | a chat with Auto off by its button, Auto on under Protection; then Auto off everywhere; the task is created and started by the agent of the chat, then by a helper of the chat (four). `create_task` and `run_task` on Allow, the call doesn't name the field | the task sends an email; then the chat itself sends one; then a person switches Auto off for the task and it runs again | The new task is stored with Auto on. Its email is sent, no card appears. The chat asks. With its Auto off the task waits. Control: a task created from a run with Auto off, the call doesn't name the field, is stored with Auto off and waits before the email |
| S-17 | happy | Auto off everywhere; a run in the main chat, a run in a fresh chat, a scheduled one, a plan member (four) | each sends an email | It is sent, no card |
| S-18 | edge | Auto on under Protection, off in the main chat; then the other way round (two) | a task in the main chat sends an email; then the same with the task's Auto off | Task Auto on: sent, no card. Off: it waits. Both times the same |
| S-19 | happy | field on, Auto on; a person starts a task, then an agent starts it from a chat with a person | the run and its helper each send an email | Each waits. On a person’s start both cards are in the run’s chat; on an agent start both are in the person’s chat. Each answer goes to the session that asked |
| S-20 | edge | Auto on under Protection. A chat with Auto off and a run with the field on, each with a helper and a helper of this helper at work; the field is switched off meanwhile; ordinary stop, `kill -9` (two) | Omnipus restarts, each helper wants to send an email | No email is sent without a yes. The helpers of the chat ask. The run itself has ended Failed |
| S-21 | error | field on; the switch can't be stored (forced): for the run; for a helper that a running run calls (two) | the run starts; the run calls the helper | The run doesn't start and the reason is shown. The helper isn't started, no chat of it is left, the calling agent gets the error, and the run goes on |
| S-22 | error | field on | an agent calls `update_task` with "off"; then the run creates a task with "off"; then it starts an existing task whose field is off | Refused with the text, nothing changed; the new task has the field on and the answer says so; the existing task follows its own field |
| S-23 | happy | Auto on; a person starts a task, an agent starts one from a chat, a task is scheduled, or a plan has a member (by a person, by an agent from a chat, or without a person’s chat); include helpers on multiple levels | each calls `delete_task` | One card and one notification per call; status stays "in progress". For an agent start from a person’s chat use that chat according to section 3; in the other cases use the run’s chat. The sidebar, chat and workspace match the card. Yes runs the asking session’s step once; No reaches that session and the agent goes on |
| S-23a | edge | an agent creates a task in chat A and starts it from chat B; include a run whose workspace differs from the shown chat’s | a shell, ordinary tool, skill, destructive-command or website-login approval is requested in an applicable run or helper | For the A/B case the card goes to A. Each card kind uses the same placement rule; the notification and sidebar use the shown chat’s workspace. The request itself stays with the session that asked |
| S-23b | edge | a task card is in a person’s chat | that chat is deleted while the card waits, once with the run’s page already open and once before reload | The card is in the run’s chat and a Yes still works |
| S-23c | edge | a task is waiting for a card in a person’s chat | Omnipus restarts; an agent starts the task again, or a person starts it again | The old card is gone and the interrupted run is Failed. The agent start produces a new card in the same eligible person’s chat; the person start produces one in the run’s chat |
| S-23d | edge | an untimed task card and a timed ordinary card wait in the same person’s chat | the timed card is answered | The timed card is shown first. The task card then comes into view and needs its own answer. A first Stop in the person’s chat does not withdraw it. An ordinary chat helper’s card, a group-chat card and an agent’s own question in a task run keep their existing routing |
| S-24 | edge | a task card from S-23 is waiting; 11 minutes pass (clock moved) | the person says yes | It runs. An ordinary chat card has expired by then, even if it shared that chat with the task card |
| S-27 | edge | 64 task runs wait; then 64 chats as well | a chat asks; a 65th run asks; a 65th chat asks | The chat gets its card; the run is refused with `saturated`; so is the chat |
| S-28 | edge | only 2 places; two tasks wait | a third task and a helper in a chat start; then a yes | Both run. The chat of the answered run says once: "Approved. The step starts as soon as a place is free." It goes on as soon as one of them is done, before work that hasn't started. Never more than 2 at once |
| S-29 | edge | a repeating task waits | its next time comes; "Run now" | Skipped and noted; refused. One open run |
| S-79 | edge | a run waits: of a repeating task whose next time was skipped meanwhile; of a one-time task at its own time; of a one-time task by "Run now", and its own time was skipped meanwhile (three) | the person says no and the run goes on to its end; then Omnipus restarts | No further run starts because of the answer or the restart. Each skipped time has exactly one line in the history. The repeating task runs at its next planned time |
| S-30 | happy | a run waits; its helper waits (two) | Stop | Card and notification closed, "stopped", no new attempt. A late yes gets 410 while the settled card is kept, 404 later |
| S-31 | edge | a member waits longer than the idle time of a plan (clock moved) | the plan is checked; then a yes | Neither expired nor failed; the plan goes on |
| S-32 | error | `write_file` to an outside path nobody has allowed; Auto off with a yes; Auto on | both | The same refusal; with Auto no card |
| S-33 | error | scheduled run, the task's Auto off, login not approved | the agent uses the login by itself or as one of several form fields | The login is not typed and the task waits. The card says that approval also counts for later runs. Yes: the login is typed, approval is stored with the task, and the next run doesn't ask. No: M-56, the login is not typed |
| S-34 | error | as S-33 | the yes comes without a signed-in person; the login is replaced before the yes; a helper types it; the approval can't be saved after the yes (four) | 403 and the card stays; a new card; refused without a card; nothing typed, 500 with the text of point 8, nothing counts as approved, the same card stays open and the task keeps waiting; a second yes that is saved types the login |
| S-35 | error | Auto on; the Judge, a heartbeat, `/loop`, a schedule made only through the API, a turn that wakes the owner of a plan, a finished run that is woken (six) | each reaches an action that asks | Refused at once, no card, nothing waits |
| S-36 | error | a scheduled run | `AskUserQuestion`, `request_secret` | Refused as today. Browser dialogs: S-70, S-71 |
| S-37 | edge | a waiting task run; the time limit for chats passes (clock moved) | the page is reloaded; the connection breaks and comes back | The server still sends the card, without `expires_in_ms`; after either chat reloads, the card is drawn only in the chat selected by FR-015. It has no countdown and a yes works. An ordinary chat card is gone |
| S-38 | happy | a waiting helper of a task | the board is open | If the card is in the run’s chat, the line names the tool. A helper card shown in the person’s chat may be absent from the board; that chat’s sidebar mark and notification still point to the card |
| S-41 | edge | 2 places, both taken; two waiting runs | both get a yes at the same moment; one of them has two waiting helpers and later asks a second time | Never more than 2 at once, each step runs exactly once, no waiting run is left behind: both finish. No order is promised |
| S-42 | error | an approved run waits for a place | Stop | It ends, the approved step doesn't run, the queue goes on |
| S-43 | happy | the operator has allowed an outside path; Auto on | `write_file` to it; to a path beside it | Written without a card; refused without a card |
| S-44 | happy | after #1979: `project` has its own git history; start in the workspace, start in a connected folder (two) | `cd project && git commit -m x` | Really runs, the commit is there |
| S-45 | error | the same | the shapes of section 2 that stay refused, for example `cd .. && cd work && git reset --hard`, `cd "$D" && git commit -m x` | Refused as today |
| S-82 | happy | a card for a deleting command, at 1280 × 900 and at 375 px width | open it without scrolling | The beginning of the command, the warning headline and the buttons are visible together, with the command above the warning |
| S-83 | edge | the same card, with a 60-line command and several targets, so the note is longer than the visible space on the phone | open it, then scroll in the command box and in the card | The beginning of the command, warning headline and buttons are visible together at the reference widths. The label says "Command (scroll to see all)". The command end, the full note including every target, the command parts and arguments can all be reached. A one-line command is labelled "Command" |
| S-46 | error | the Auto switch in the task panel; saving fails | the person switches it off, then tries again | The stored value comes back with the error; the second try is saved |
| S-66 | error | after #2306: a page asks for the second step of a sign-in. A scheduled task; a heartbeat; a task a person started (three) | the agent asks for it with `ask_person` | The first two: no card, no waiting, M-106 at once. The third: the card appears and the call waits; after the answer the agent goes on, as in #2306 |
| S-67 | error | after #2306: a page with a known check that a person is there; live view and handover are allowed. The same three runs | the agent opens the page | The first two: M-35 at once, "Nobody is there in this run", the browser isn't handed over. The third: M-34, the browser is handed over, as in #2306 |
| S-68 | error | after #2306: a login page, no login saved for it; the agent may use `request_secret`. The same three runs | the agent types the saved login | Nothing typed and no card in any. The scheduled run and heartbeat receive exact M-75. The task a person started receives exact M-40b. In an eligible ordinary web chat the same agent can request and save the login on a secure card in the same workspace before the person restarts the task |
| S-69 | error | after #2306: a heartbeat, Auto on; a login is saved for the page and nobody approved it | the agent types the saved login, then does another step | Refused at once with M-56, nothing typed, no card, nothing waits. The turn goes on and the other step runs |
| S-70 | happy | after #2306: a run with nobody there; text was typed on a page that asks "leave this page?"; the agent's own step opens another page and causes the dialog. A scheduled task; a heartbeat (two) | `browser_handle_dialog` with `accept: true` | Accepted, M-100, the other page is there |
| S-71 | error | after #2306: the same two runs; an alert, a confirm, a prompt, a "leave this page?" that the page caused itself (four dialogs) | `accept: true`; then `accept: false` | Accepting is refused and the dialog is still open; dismissing works |
| S-72 | edge | 2 places, both taken; two waiting runs | one gets a yes; when it waits for a place, the other gets a yes; then the places come free one after the other | They go on in the order of the answers, each step once, never more than 2 at once |
| S-73 | error | a run waits for an answer or for a place | its task file can't be read once, but can at the next check; it can't be read at the next check either; the task is deleted (three) | It keeps waiting and goes on after the yes, only with a place; Failed, one line with the reason in the chat of the run, no attempt used, history entry closed, place free, the step didn't run; the wait ends, place free, the step didn't run |
| S-85 | happy | Auto on; a chat, then a scheduled task | each of the 21 tools of section 1 is called; answered with no, then with yes | One card each, the task waits. Nothing is changed before the yes or after the no; after the yes the change is there |
| S-86 | edge | `send_email` and `reply` on Ask: a chat with Auto on; the same in God Mode; a task with Auto on and its helper; a task with Auto off; the same with God Mode on; a heartbeat (six) | an email is sent | One card; one card; sent without a card, both; one card; one card; refused at once |
| S-87 | edge | God Mode; each tool of the God Mode list on Ask, on Deny, and, except `set_channel_outbound`, on Allow; then `update_agent` on Ask in a task with Auto off | each is called in a chat; the last one in the task | Ask: one card. Deny: refused. Allow: runs. The last one runs |
| S-88 | happy | a new installation; then an installation with `create_agent`, `update_agent`, `update_workspace` and `set_config` saved as Allow | the settings are read, and each tool is called in a chat with Auto on | New: all four on Ask, one card each. The other: still Allow, no card |
| S-89 | happy | a saved login that isn't ticked; a scheduled task with Auto on, its helper, and a task with Auto off while God Mode is on (three) | the agent types the login | Typed once, no card, nothing waits |

### Data sets

**D1, labels of connected services**

| read-only | destructive | Under Auto |
|---|---|---|
| missing | missing | runs (asks today) |
| no | missing | runs (asks today) |
| missing | yes | asks |
| no | yes | asks |
| yes | yes | runs |
| yes | missing | runs |
| no | no | runs |
| no label object at all | | runs (asks today) |

**D2, shell**

| Command | Asks |
|---|---|
| `git reset --hard`, `git -C sub reset --hard`, `git status && git reset --hard` | yes |
| `git reset`, `git reset --soft HEAD~1` | no |
| `git clean -fdx`, `git clean -f` | yes |
| `git clean -n`, `git clean -nf` | no |
| `git restore .`, `git checkout -- .`, `git checkout .` | yes |
| `git restore a.txt`, `git restore --staged .`, `git checkout main` | no |
| `git push --force`, `git push -f`, `git push origin +main` | yes |
| `git checkout HEAD -- .`, `git restore --source=HEAD .`, `git checkout -- :/`, `git restore --staged --worktree .` | yes |
| `git checkout -f main`, `git switch -f main`, `git switch --discard-changes main` | yes |
| `git checkout HEAD -- a.txt`, `git switch main` | no |
| `git push --delete origin x`, `git push origin :x` | yes |
| `git push`, `git push origin main:main` | no |
| `git branch -D x`, `git stash drop`, `git stash clear` | yes |
| `git branch -d x`, `git stash`, `git stash pop` | no |
| `echo "git reset --hard"`, `grep -- --hard notes.txt` | no |
| `rm -rf build`; `rm`, `rmdir`, `unlink`, `shred -u`, `find … -delete` in a connected folder | no |
| `rm -rf <folder>/*` on a connected folder, with the lock and without | no |
| `rm -rf <folder>`, `rm -r <folder>/`, `mv <folder> x`, `find <folder> -delete` on the connected folder itself, or a wildcard that covers it, with the lock and without | refused at once, no card, nothing changed |
| `rm /srv/data/x`, `rm -rf build /srv/data` without the lock | yes, one card |
| the same two with the lock, the targets exist | refused at once, no card; the folder keeps its content |
| `rm /dev/shm/x`, the file exists, with the lock on Linux | yes, one card, as today (S-74) |
| `rm -f /srv/data/missing`, with the lock; without the lock | no; yes, one card, as today (S-75) |
| `rm -f /srv/data/there.txt /srv/data/missing`, with the lock | refused at once, no card (S-76) |
| `rm -f /srv/data/*.tmp`, with the lock and without | refused at once, no card (S-77) |
| `rm /srv/data/x /srv/other/y` without the lock | yes, one card that names both |
| `rm` with the full path of a link in the workspace or a connected folder that points outside, with the lock and without | yes, one card, as today |
| `find /srv/data -delete`, `rmdir /srv/data/empty`, `unlink /srv/data/x`, `shred /srv/data/x`, with the lock and without | refused at once, no card |
| `rm -rf /srv/data`, with the lock where it does not open the folder | refused at once, no card; the content stays |
| `rm ../x`, `rm ~/x`, with the lock and without | refused at once, no card |
| `echo hi > /srv/data/there.txt`, the file exists, with the lock and without | refused at once, no card (S-13) |
| `echo hi > /srv/data/new.txt`, `mkdir -p /srv/data/new`, with the lock and without | refused at once, no card (S-60) |
| `echo $(date)`, `read -r ID < id.txt; curl "https://example.org/$ID"` (can't be read, destroys nothing visible) | no; access as in S-47 |
| empty command, open quotation mark | no card, result as today |

**D3, limits**

| Value | Cases |
|---|---|
| Open cards of task runs | 63, 64, 65; the same for chats; both full |
| `expires_in_ms` | missing, 0, 1, 600000 |
| `ask_before_approval_steps` | missing, true, false, `"true"` (400), null (400) |

---

## 10. Test plan

The failing tests come first. The names are proposals.

| Order | Test | Level | Scenarios |
|---|---|---|---|
| 1 | `auto_approve_classification_test.go`, extended: exactly the tools of section 1, each with its value, no entry missing | unit | S-01, S-02 |
| 2 | `TestMCPAutoApprove_Labels` | unit | S-03 |
| 3 | `TestAutoApprove_FileTools_FolderAccessDecides` | unit | S-04, S-32, S-43 |
| 4 | `TestSkillVersion_AutoAsksForAnUnapprovedVersion` | integration | S-05, S-06 |
| 4b | `TestSkillFiles_SameAnswerAsLoading`, through the real loop and the real tools, with the lock and without; installed skill and skill in a connected folder; `edit_skill` on Deny, because an agent that may edit skills can read the files anyway. First run with Auto on on the code before the change, to show whether the files are closed today; expected red. If they are open, the row stays as it is and the build for it goes | integration | S-05, S-06 |
| 5 | The God Mode tests of the #2300 pack. Its row "skills follow the check of the tools" is replaced by S-09 | integration | S-07 to S-09, S-87 |
| 6 | `TestShellAuto_VisiblyDestroys` | unit | S-12, S-15, S-16 |
| 6b | `TestShellAuto_KnownRefusalShowsNoCard`, through the real tool, with the lock and without; reads the refusal and checks the cards and disk. For S-78, the same refusal and no card for each command; also cover a failed later read after a successful first one | integration | S-12, S-53, S-54, S-74 to S-78 |
| 6e | `TestAuto_AgentConnectsTheFolderAfterOneYes`, through the real loop, `request_mount`, the real shell and the real lock; looks at the disk and at the list of mounted folders afterwards. S-80 is due with package 1, after 2; the task with Auto off in S-81 with package 5 | integration | S-80, S-81 |
| 6c | `TestShellAuto_DeletesInConnectedFolder`, through the real tool and the real lock; looks at the disk afterwards. Red today: S-55 without the lock, S-58. The rows of S-56 for `rm` are green today and must stay so | integration | S-55, S-56, S-58 |
| 6f | `TestConnectedFolderDeleteRows_RefusedNoLock` and `TestConnectedFolderDeleteRows_RefusedLock`: the connected folder and every file in it stay; no card. S-55 still proves that the contents can be removed | integration | FR-032, D2 |
| 6d | `TestShellAuto_SeveralTargetsOneCard`, through the real tool; reads the text of the card and looks at the disk afterwards | integration | S-57 |
| 7 | The 41-command table of the #2300 pack with the new numbers, **and** its tests with real execution (`TestShellDecisionTable_RepresentativeCommandsExecuteForReal`, `…_ApprovalOpensThePlaceInTheKernelRules`, `…_UnapprovedOutsideWriteFromScriptIsKernelDenied`), changed from "after a yes" to "under Auto". The write to an existing file outside is refused. The table alone starts no command. For internet access, compare a call allowed by Auto-approve, a Yes with Auto off, a tool already on Allow, and an operator’s `allow` rule. Check that the same destinations are reachable through the proxy during each call and that its access ends with the call. A No starts no command and grants no proxy access; God Mode uses no Omnipus proxy (FR-009; related test rows below) | integration | S-11, S-13, S-14, S-47 |
| 7c | `TestShellAuto_NewFileOutside`, through the real tool and the real lock; looks at the disk afterwards. Red today: S-60 shows a card first | integration | S-13, S-60, S-62 |
| 7d | `TestLock_MissingPathIsLoggedOnce`, with the real lock and a path opened for this command; reads the log | integration | FR-035 |
| 7b | `TestGitGuard_PlainRelativeFolderWithOwnHistory`, real execution, after #1979 | integration | S-44, S-45 |
| 8 | `TestTaskRun_OnlyItsOwnBoxCounts`, through the real start of a run; the check command through the real Judge path | integration | S-17, S-18, S-48, S-49 |
| 8b | `TestTaskFromChatWithAutoOff_FollowsItsOwnBox`, through the real tools `create_task` and `run_task` | integration | S-52 |
| 9 | `TestTaskField_AskBeforeApprovalSteps`, and the parity cases with the text of schema and description | unit, integration | S-19, S-21, S-22 |
| 9b | `TestHelperKeepsAskMeOverRestart` | whole program | S-20 |
| 10 | `TestTaskRun_WaitsForApproval` for each way to start, including `agent-chat`: the request belongs to the run, but the card is in the person’s chat | integration | S-23, S-24, S-50 |
| 10b | `TestApprovalCardPlace*`, through real sessions, task records and approvals, stubbing only the model. Check shown chat and workspace separately from the requesting session. Removing the placement decision must fail the agent-chat cases | integration, whole program | S-23, S-23a to S-23d, S-30, S-37 |
| 11 | `TestLoginInScheduledRun_NotApproved_WaitsAndTypesNothing`, through the real caller, the task's Auto off; `LoginUseForRun` is not replaced by a stand-in. If saving fails: 500, the same card is still open, nothing typed, no second card; then a yes that is saved: typed once, stored with the task. Start a second run: it types the same login without a new card | integration | S-33, S-34 |
| 11b | `TestLogin_NotApproved_OutsideATaskIsRefusedAtOnce`, through the real caller | integration | S-69 |
| 11c | The login with the task's Auto on, and with God Mode, through the real caller | integration | S-89 |
| 12 | `TestAskStaysRefused` | integration | S-35, S-36 |
| 12b | `TestNobodyThere_SecondStepShowsNoCard` | integration | S-66 |
| 12c | `TestNobodyThere_CheckIsNotHandedOver` | integration | S-67 |
| 12d | `TestNobodyThere_MissingLoginIsNotAskedFor`: `/person` checks exact M-40b, no card and nothing typed; `/scheduled` and `/heartbeat` check exact M-75, no card and nothing typed. Preserve the ordinary helper refusal and the saved-login reuse and helper controls | integration | S-68 |
| 12e | `TestNobodyThere_OnlyOwnLeavePageDialogIsAccepted` | integration | S-70, S-71 |
| 13 | `TestRestart_WaitingTaskFailsWithReason`, stop and start for real: the rows without a waiting question. Due with package 6 | whole program | S-51 |
| 13b | The rows of the same test with a waiting question: the card rows, and the person who presses Stop. Due with package 5, because no run of a task waits before it; red until then | whole program | S-51 |
| 14 | `TestApprovalLimit_ChatsAndRunsApart` | unit | S-27 |
| 15 | `TestWaitingRun_FreesPlaceAndQueuesAgain` | integration | S-28 (holds the exact text), S-41, S-42, S-72, S-73 |
| 16 | `TestWaitingRun_Overlap`, `…_Stop`, `…_Plan`, `…_NothingIsCaughtUpAfterANo` | integration | S-29 to S-31, S-79 |
| 17 | Screen tests, including the agent page with God Mode on, a Deny for the whole installation and no agent override: a tool and a skill each show what the run does. With God Mode off the global Deny still holds | component | S-10, S-38, S-46, FR-006 |
| 17b | `TestApprovalReconnect_NoTimeLimit`: server, message, store and card in one path | integration, end to end | S-37 |
| 18 | One path in the browser: scheduled task, notification, yes, Done | end to end | S-23 |
| 18b | In the browser, a task repeating every minute waits, its next time is skipped, a person says No and the run ends. Stop and start Omnipus for real, without shortening the time through a product switch. The page shows no additional run caused by the answer or restart, one history line for the skipped time, and the next planned time | end to end | S-79 |
| 19 | Component check for the card order and browser checks for what is visible at both reference widths. Check the full note for an unknown warning in both cards and that no button label overflows at 320 or 375 px | component, end to end | S-82, S-83 |
| 20 | One table test over the 21 tools, in a chat and in a task, through the real loop | integration | S-85 |
| 21 | `send_email` and `reply` in the six cases | integration | S-86 |
| 22 | The delivered settings, new and existing installation | integration | S-88 |
| 23 | The table in the guide against the code: one function with the title and the tool names of each line about own tools, comparing three columns. It fails when a tool that asks isn't in the table. Lines about commands, files, connectors and logins keep their own tests | unit | FR-039 |

11b and 12b to 12e start each run the way it really starts and never set the signal themselves; otherwise they couldn't notice that a run no longer carries it. They are green on #2306 alone and must stay green. 12b to 12e are each shown red once with their place still on the old signal, 11b with a card that waits in every run.

17b, 18 and 18b cross server and screens. They are in the test pack for packages 4, 5 and 7. Write 18b before building package 3; the two one-time cases of S-79 stay in row 16.

**Tests that fix the old behaviour and change with this decision.** Only these may be changed, each with the reason in the commit:

| Area | Tests |
|---|---|
| Label and pin | `auto_approve_test.go` (T1, T6, T10, other file tools, scope of the pin, class table), `auto_approve_mail_test.go`, `l1_wu2_auto_ask_list_test.go`, the golden list and the "runs if arguments" cases in `auto_approve_classification_test.go`, `TestGetTools_MCPAutoApproveMapsFromAnnotations`, `browser/screenshot_autoapprove_test.go`. The expected values are those of section 1 |
| Shell | `shell_no_sandbox_gate_test.go`, `p8_blind_preflight_test.go`, `p8_gate_blind_reach_test.go`, `p8_blind_note_test.go`, the questions in `preflight_r4_test.go` |
| Shell, `shell_permission_mode_test.go` | The tests that expect a question, or a refusal after a no, for an outside write, the internet or an unreadable command, with and without the lock, and the one for a chained command: the internet and the unreadable command run without a card now; a write outside is refused at once (FR-034). Keep the operator-rule, God Mode, Ask-mode approval and lock controls. With Auto off, a shell command on Ask still waits for Yes; once allowed, it gets the same per-call proxy access as under Auto. No gives no access; God Mode uses no Omnipus proxy |
| Shell, `shell_permission_mode_turnid_test.go` | The two for an outside write and for the internet: no card is left that could carry the turn. The one for an operator's `ask` rule stays |
| Shell, `shell_permission_mode_finding_5_test.go` | The number of cards in all three. `TestEnforceShellPermissionMode_AllowOnceDoesNotPersistNetworkGrant` goes with the stored internet allowance. `TestEnforceShellPermissionMode_AllowPersistsAcrossCalls` becomes `TestEnforceShellPermissionMode_AutoDoesNotPersistBetweenCalls`: both calls run without a card and store no allowance |
| Shell, `shell_network_hosts_escalation_test.go` | The number and the text of the cards in all three. That the named address is really reached through the proxy, for this call, stays |
| Shell, `shell_permission_mode_audit_test.go` | The ones for an outside write: refused, with the entry of an ordinary refusal. The ones for the internet: instead of a question, an answer and a stored allowance, the audit log gets one entry for the action that ran (FR-027). In the one without an audit log only the number of cards changes. The two for an operator's `ask` rule stay |
| God Mode | `TestResolveEffectivePolicy_GodMode_AgentCeilingSurvives` (the Ask case), `TestAutoApprove_T14_GodModeStillPrompts`, `TestSkillPolicyResolution_Table`, one case in `ToolsAndPermissions.riders.test.tsx` |
| Tasks | `TestAttendance_WhoStartedRoot_Table`, `TestTaskTrigger_RunScheduled_StampsAutoDenyAsk` in `task_unattended_autodeny_test.go`, `unattended_task_run_helper_test.go`, `plan_member_origin_2181_test.go`, `timed_allowance_unattended_red_test.go`, `skill_load_unattended_red_test.go`: the rows for task runs. The rows for the Judge, heartbeats and chats stay, and so do the other tests of `task_unattended_autodeny_test.go`: `TestProcessTaskDirect_UnattendedAskTool_…` has no task and sets the old signal by hand, so it is refused as today |
| Restart text | `pkg/gateway/bootsweep_task_session_test.go`: only the expected sentence. All others compare with the constant and stay |
| Check command | `TestTaskReadiness_CheckRunnerPolicyMatchesTheJudge`: only rows for a task with Auto off. Its rule, that both places agree, stays |
| Settings | `autoApproveAskGroups.test.ts`, `autoApproveAskGroups.q7.test.ts` go with the file they test. `src/lib/t8ToolNames.test.ts`: only the case that imports the same list and expects its 8 groups and 30 tools, because the list goes. Its cases for the names of tools stay |

**More old tests, line by line.** They follow from the same rules. The last column may not be weakened. Lines found later are added to this table first. In the blocks "Skills, God Mode and Auto by default", "Shell" and "Tasks, helpers and the stored mark", **Check goes** marks a line in which an old check disappears, also where another one replaces it.

| File and test | Old | New | Rule | What stays |
|---|---|---|---|---|
| **Label and pin** | | | | |
| `pkg/tools/mcp_tool_autoapprove_test.go`: `TestMCPTool_AutoApproveVerdict_T9`, the cases "no annotations at all" and "DestructiveHint nil, ReadOnlyHint false" | asks | runs | FR-003, D1 | Read-only runs, "not destructive" runs, destructive asks; every answer gives a reason |
| `pkg/tools/auto_approve_test.go`: `TestClassifyAutoApprove_Dispatch`, the part for `write_file` | `write_file` needs its own check of the arguments | runs | FR-001 | `set_config` asks; a tool without an entry asks; `bash` keeps its own way |
| Same file: `TestAutoApprove_T2_ReadFile`, `TestAutoApprove_T7_BashPathGrantDoesNotWiden` | Uses the pin; T7 expects a question for the outside path and `ErrAutoPinMoved` | No pin; the real write to the outside path is refused | §1, FR-004, FR-025 | Reading outside works, protected files stay refused; an allowance for `bash` opens nothing for `write_file` |
| `pkg/tools/readboundary_autopin_test.go`: `TestAutoPin_RunsClassSkipsRecheck`, `TestAutoPin_WritePinStillCatchesSwap` | Pin and second check of the path | The same reads and writes without a pin; the cases that check only the pin go | §1, FR-004 | Content and picture from outside are returned, `master.key` stays refused; a folder swapped for a link is refused as outside and nothing is written there |
| Same file: `TestAutoApproveClasses_ReadToolsRun`, the five tools that write or send | `runs_if_args` | runs | §1, FR-001 | The three reading tools run |
| `pkg/tools/resolvepath_test.go`: `TestGenericTools_PassDocumentedFSOp`, the rows for the file tools | The source calls `resolveAutoCheckedPath` | Only the name and form of the call may change, if this wrapper goes with the pin | §1 | The kind of access of each tool (read, write, list, send) |
| `pkg/agent/auto_approve_gate_test.go`: `TestAutoApprove_T3_AskListToolsStillPrompt` | 25 tools ask | The tools of section 1 ask; the others run without a card | FR-001 | Each asks exactly once and runs only after the yes |
| Same file: `TestAutoApprove_T1_WriteFileInsideRunsOutsidePrompts`, `TestAutoApprove_T1b_NoKernelSandbox_WriteFileInsideRunsOutsidePrompts` | One card for the outside path | No card, refused at once | FR-004, FR-025 | The file inside is written, the one outside isn't created, `permission_denied`; both with and without the lock |
| Same file: `…_T4_T11_T12_…`, `…_T5_…`, `…_T5b_…`, `…_T15_DelegateInheritsParentAuto`, `…_RuleC_MidTurnFlipChangesNextToolCall`, and the field `pinned` of the helper in `auto_approve_gate_helpers_test.go` | The call carries a pin, or none | Only the lines about `pinned` go | §1 | All numbers of cards and calls, the audit rows, no stored allowance; in T15 no question and one real call |
| `pkg/agent/readboundary_loop_test.go`: `TestReadBoundary_AutoPolicyMatrix`, the case "write and send tools keep asking outside the workspace" | One card each for `write_file`, `edit_file`, `append_file` and `send_file` | No card. The three that write are refused at once and change nothing; `send_file` sends the file, because reading outside is allowed | FR-004, FR-025, point 7 | Sending from inside runs without a card; all rows for reading, with protected files, Deny and Auto off |
| **`set_channel_outbound`** | | | | |
| All tests about `set_channel_outbound` and the always-ask list | — | As in the release, unchanged | §1 | Everything |
| **Skills, God Mode and Auto by default** | | | | |
| `pkg/gateway/skill_consent_table_red_test.go`: `TestSkillConsent_Table`, row 5 (Auto and God Mode on) | One card, because nobody has approved this skill version. The test only saves God Mode, it isn't in force | Unchanged. A second row with God Mode in force: no card, the skill is loaded | FR-005, FR-006 | Row 14 and the install rows 23, 24 and 26 with Auto on: unchanged, one card, or refused where nobody can answer |
| Same table: row 22 (God Mode, the agent's own Ask) | One card. The test only saves God Mode, it isn't in force | This row stays. A second one is added with God Mode in force: no card, the skill is loaded | FR-006, S-09 | God Mode saved but not in force: the card of today |
| `pkg/agent/skill_entry_points_one_outcome_red_test.go`: rows D1#9 (version nobody approved) and D1#10 (the agent's own Ask), God Mode in force, at every way to use a skill | One card, or not usable before an answer | **Check goes.** Both rows become "allowed": no card, the skill is loaded | §1, FR-006 | D1#3 and D1#6: the same two questions with God Mode off. D1#2 (own Deny), D1#5 (unapproved skills on Deny) and D1#14 (skill not given to the agent): refused |
| `pkg/agent/skill_delegation_ask_pending_red_test.go`: the same two rows, with a person there and without, and the check of the row list | One card, or refused where nobody can answer; four rows, two of each kind | **Check goes.** The two rows move to `skill_delegation_allowed_instructions_red_test.go`: the helper starts without a card and has the instructions. The list here has two rows, one of each kind, the list there seven | §1, FR-006 | D1#3 and D1#6 with everything they check; both lists stay exact |
| `pkg/tools/skill_entry_points_one_outcome_red_test.go`: `TestSkillPolicyResolution_EveryEntryPointUsesTheOneOutcome`, the same two rows, for the skill folder and for its helper files | Closed; an allowance opens only D1#10 | **Check goes** for God Mode in force: open without an allowance. That is tested in `pkg/agent`, `TestSkillFiles_FollowActiveGodMode`: both rows through the real loop, **with the lock and without**, because with the lock the shell gets these folders in a way of its own (`skill_turn_authority.go::turnSkillFolders`). The test here keeps both rows with God Mode only saved | FR-006, S-09 | God Mode saved but not in force: both rows as today, also with an allowance. All other rows, also with an allowance |
| `pkg/agent/godmode_boot_order_test.go`: `TestGodMode_BootOrder_AvailabilityPublishedBeforeConstruction`, the tool the agent has on Ask itself | ask | **Check goes.** allow. A tool the agent has on Deny itself is added: deny | FR-006 | Right after the start, without a reload; the tool that is on Ask only for the whole installation: allow, in both places that are read |
| `pkg/sysagent/tools/wu3_r3_effective_policies_test.go`: `TestWU3EffectivePoliciesMatchTheRuntimeResolver`, case "god mode on", `edit_file` | ask | **Check goes.** allow | FR-006 | The own Deny of `write_file`; the whole case "god mode off"; the stored values don't change; the answer is the same as in a real call. In `wu3_fix_clamp_god_mode_test.go` only a comment about the own Ask changes |
| `pkg/tools/email_mail_red_test.go`, the class of `send_email` | asks | asks in chats | FR-001 | The entry in the table; the stored setting Ask; all other checks |
| **Shell** | | | | |
| `pkg/tools/preflight_classify_test.go`: `TestEnforceShellPermissionMode_D7ClassifiesCommonWriteCommands`, the rows with a target outside | One card; after a yes the path is open for this call | **Check goes.** Refused at once, no card, whether the target exists or not | FR-009, FR-034 | Every command is recognised as one that writes; the rows inside the workspace, and `sed` without `-i`, open nothing. The test for commands that only read: unchanged |
| `pkg/tools/preview_program_refusal_office_test.go`: `TestOfficePreviewShellRefusesProgramWriteApproval`, the control "unrelated_write_asks_once" | One card for a write outside | **Check goes.** The control uses a command that still asks (section 2): one card | FR-008, FR-009 | The stand-in for the person really sees a question. Every write into the program folder is refused with the exact text, no card, no allowance; reading there works |
| `pkg/tools/wu23_grep_command_test.go`: `TestWU23_NoSandboxReadOnlyDoesNotAutoRunProtectedOperands` | Asks the function `commandIsNoSandboxReadOnly`, which goes: `cat`, `ls` and `head` on a protected file aren't on the list of reads that run without a card | **Check goes.** Replaced by the real decision under Auto without the lock: the same commands on the same files are refused, no card; `cat` on the file in the workspace runs, no card | §1, FR-009, FR-010 | Every protected path of the list and the entry that doesn't exist yet, each with all three commands. The other three tests of the file: unchanged |
| `pkg/tools/shell_skill_operands_uat1_f8_test.go`: one assertion each in `TestShellGuardSEC2_RgPreprocessorIsNotAReadOfASkill`, `…_GlobBesideAnUngrantedSiblingIsRefused` and `…_ChangeAfterCdIntoASkillIsRefused` | `commandIsNoSandboxReadOnlyFor` is false: without the lock the command asks | **Check goes.** The function goes. Replaced in all three by the real decision under Auto without the lock: refused, no card | §1, FR-010 | All other checks, unchanged: (1) running and reading a skill the agent may load is allowed, also after `cd`; (2) appending to, deleting and copying into such a skill is refused, and the text names the skill; (3) all six forms are refused for a skill that isn't granted, for `.staging`, `.swap` and the skill history; (4) without a known agent every form is refused; (5) `rg` with `--pre`, three forms, is refused; (6) a wildcard that also matches a skill that isn't granted, four forms, is refused, while the plain path is allowed; (7) a change after `cd` into the skill, five forms, is refused; (8) leaving the skill folder with `..` after `cd`, five forms, is refused, while three reads inside are allowed; (9) in 5, 7 and 8 the skill file is unchanged |
| `pkg/tools/s1_bash_proxy_port_test.go`: `TestS1BashProxyPort_GrantedAuto`, `TestS1BashProxyPort_NoProxyControl` | One card for the internet, its kind and the address on it; in one row the yes stores an allowance | **Check goes.** No internet card and no stored internet allowance in either test | FR-009 | Exactly the ports 53, 80, 443 and the one of the proxy, none to listen on, no ports from the start-up; a real token for the proxy, none without a proxy. `…_UngrantedAutoControl` turns round: `echo local-only` gets the same ports and a token too, still no card and no port to listen on. `…_Ask`: keep its Ask-mode kernel port and no-second-card checks; also check that the allowed command gets a per-call proxy token, just as under Auto |
| `pkg/sandbox/classifier_antidrift_test.go`: `TestLevel2_NetworkClassifier_MatchesSpecDataset`, cases N1 to N5 | The function that guesses from the text whether a command needs the internet | **Check goes** with the function, which has no caller left. N5 turns round: an unknown program gets the same ports as every other command, tested at the shell tool | FR-009 | The table for file operations in the same file: unchanged |
| `pkg/agent/programs_network_runtime_test.go`: `TestProgramNetwork_ActualAutoAsk`, case S22 | One card that names only `example.org`, with its text | **Check goes.** No card | FR-009 | Both programs really run; both addresses are open during the run and closed after it. S21 turns round in one point: during the run another outside address (`example.org`) is open too, under the same per-call proxy rule as other allowed commands; without the token, and after the run, GitHub's address is closed. S23 still checks that a deny rule wins. S24 (Auto off) keeps one card and nothing runs before Yes; after Yes the same sites are reachable as under Auto, with no second card, and the token stops working when the command ends |
| Same file: `TestProgramEnv_ActualUnmatchedAndScript`, cases S28 and S89 with Auto | At least one card for `aws`, the same with and without the connected program; one card for the script without the lock; no card names GitHub | **Check goes.** No card, with and without the connected program | FR-009 | GitHub's address is open for this one call in both, under the same proxy rule as other allowed commands; the program really runs, and `aws` sees the saved GitHub token only if GitHub is connected. S89 with God Mode: unchanged |
| `pkg/gateway/preview_security_office_test.go`: `TestOfficeWriterExclusion_GatewaySeesOtherSessionGrant` | The allowed write shows one card, because there is no lock | **Check goes.** No card at all. For the allowed write the folder is connected, or its path has a running allowance; the stand-in for the person refuses everything | FR-009 | Without an allowance the write into the program folder is refused with the exact text, no card, the file is unchanged; the allowance counts only for the chat and agent that have it; with it the write really happens, and the preview then refuses to start. The second test of the file: unchanged |
| `pkg/tools/p8_blind_preflight_test.go`: the helper `p8BlindFixture` and the type `p8Human` | Stand in this file | Move unchanged to a file for test data | §1 | `p8_runtime_contract_test.go`, `p8_runtime_kernel_test.go` and `p8_runtime_write_file_test.go` use the helper; every check in them is unchanged |
| Same file: T-BC-1, T-BC-2, T-BC-3 | One card for a command that can't be read, with its text about addresses and ports | **Check goes.** No card, the command runs | FR-009 | The command isn't rewritten; nothing is stored |
| Same file: T-BC-4, and the rows "complete grant inventory" | One card; with a time choice an allowance for the internet is stored | **Check goes.** No card; the rows with a time choice go, because nobody can choose one | FR-009 | The token for one run, closed after it; no allowance of any kind is left |
| Same file: T-BC-5, T-BC-6, T-BC-7 | An internet card creates a timed allowance; checks use it before, during and after its expiry and across chats and agents | These cases go with the stored internet allowance and chat-wide proxy login. Do not seed an allowance in their place | FR-009, §2 | Access is per command and ends with it. See `TestNet5C2BackgroundNaturalEnd`, `TestNet5D8AskApprovedBackgroundLoginEnds` and `TestEgressProxy_GrantRunHosts_TokenScopedAllow` |
| Same file: T-BC-8, all five rows | A no, a cancel, the end of the time, a Stop and a run with nobody there refuse a command that can't be read | The same five with a command that still asks (section 2) | FR-008, FR-017 | Nothing runs, no file is created, nothing is stored; with nobody there no card |
| Same file: T-BC-9b | One card, then the operating system refuses the write; with a time choice an allowance stays | **Check goes.** No card; the row with a time choice goes | FR-009 | The command really starts, "permission denied", no file, no allowance for a file, a command or the internet |
| Same file: T-BC-10 | Two entries for the question and two for the answer in the audit log | **Check goes.** One entry for the action that ran, none for a question | FR-027 | The entry carries the call |
| Same file: T-BC-9a (deny rule, `ask` rule, the tool on Deny), T-BC-9c (protected file) | — | Unchanged. T-BC-11 only calls two tests of `shell_permission_mode_test.go` and follows them | FR-010, FR-011 | Everything: a deny rule refuses without a card; the `ask` rule shows exactly one; the tool on Deny can't be reached; the protected file is unchanged, no card |
| `pkg/tools/shell_permission_mode_findings_11_7_test.go`: `TestEnforceShellPermissionMode_HeadlessAutoDeniesFSPreflightEscalation`, now `TestEnforceShellPermissionMode_HeadlessAutoRefusesNewFileInUnconnectedFolder` | A write to a new file outside is refused, because nobody can answer | Refused, with the lock and without, because its folder isn't connected. The expectation stays, only its reason in the comment changes | FR-034 | Refused, no card |
| `pkg/agent/shell_rule_allow_test.go`: `TestAllowRule_DoesNotSuppressFSPreflightUnderAuto`, now `TestAllowRule_SettlesPromptButAutoRefusesNewOutsideFileWithLinuxLock` | A write to a new file outside shows a card, although a rule allows the program | Refused, with the lock and without, no card, because its folder isn't connected | FR-034, FR-011 | The rule settles the first question; the exact text of the refusal; the file isn't written, although the test user could write in that folder |
| **Shell, through the gateway** | | | | |
| `pkg/gateway/adr092_preflight_turnid_test.go`: `TestADR092Preflight_BashD7Escalation_CarriesRealTurnID`; `stop_helper_shell_preflight_test.go`: `TestStopHelperShellPreflight_CancelsAndRetiresExecution` | A write outside shows a card | The test uses a command that still asks (section 2), and its kind of card | FR-008, FR-009 | The card carries the real turn; Stop ends the waiting helper, the command never runs, a late yes counts for nothing; after a yes the command really runs |
| `pkg/security/approvalgrants_network_hosts_test.go` (whole file); `pkg/security/approvalgrants_adr092_test.go`: `TestApprovalGrantStore_NetworkGrant`, `TestApprovalGrantStore_NetworkGrant_FailSafe`, `TestApprovalGrantStore_ClearSession_KeepsAllFourKinds`; `pkg/security/approvalgrants_audit_test.go`: `TestApprovalGrantStore_RecordNetworkGrantEmitsGrantRecordedOnceOnly` | Stored host, network grant, session login and audit checks | Remove the network cases with the store. Keep the path-grant and non-network audit checks | §2, FR-009 | Per-command scope and end in `TestEgressProxy_GrantRunHosts_TokenScopedAllow` and `net5_shell_token_end_test.go` |
| `pkg/agent/timed_allowance_sweep_red_test.go`: `TestTimedAllowance_SweepRevokesLiveEgressToken`; `pkg/gateway/allowance_sweep_start_test.go`: `TestAllowanceExpirySweep_RunsUntilTheAgentLoopContextEnds`, `TestStartBackgroundServices_StartsTheAllowanceExpirySweep`; `pkg/gateway/timed_allowance_sweep_launch_red_test.go`: `TestTimedAllowance_GatewayStartLaunchesTheSweep`; `pkg/gateway/timed_allowance_sweep_seam_red_test.go`: `TestTimedAllowance_LaunchedSweepEndsTheToken` | Start, run, stop and end a chat-wide login through the expiry sweep | These cases go with the sweep | §2, FR-009 | Command-lifetime controls in `net5_shell_token_end_test.go` |
| `pkg/agent/timed_allowance_end_writes_no_entry_red_test.go`: `TestTimedAllowance_SweepAtEndWritesNoAuditEntry`; `pkg/security/shell_timed_allowances_narrow_subjects_red_test.go`: `TestShellTimedAllowances_NarrowSubjects`; `pkg/gateway/timed_allowance_native_lifecycle_red_test.go`: `TestTimedAllowance_NativeLifecycle` | Sweep, stored network subjects and live chat logins at end, stop or restart | Only the sweep and network parts go. `TestTimedAllowance_PermissionChangeAfterEndWritesNoEntryForTheEndedAllowance` keeps the audit expiry case for the other kinds | §2, FR-009 | Keep non-network scope, lifecycle and expiry checks |
| `pkg/gateway/p8_blind_preflight_test.go`: `TestP8GatewayBlindPreflight`; `pkg/gateway/permission_change_native_fixture_red_test.go`: `TestPermissionChangeObservers_ChatCloseRevokesOnlyThatChatsEgressToken`; `pkg/tools/preflight_network_hosts_test.go`: `TestEvaluateNetworkPreflight_HostScoping` | Combined network card, chat-wide login and host-specific questions | Cases go; host extraction stays in `TestExtractNetworkHosts`. Shell refusals still use the applicable surviving cards | §2, FR-009 | No internet card; a chat stop ends a running command’s login (`TestNet5C2BackgroundChatStopped`) |
| `pkg/tools/shell_proxy_endings_2291_test.go`: `TestShellChatApprovalSurvivesStoppedBackground2291`; `pkg/tools/shell_proxy_withdrawal_2291_test.go`: `TestShellChatApprovalSurvivesBackground2291`; `pkg/tools/shell_proxy_output_2291_test.go`: `TestShellVerboseRequestHidesReusedChatLogin2291` | Reused chat-wide login, its survival and its concealment | Drop the survival of a chat-wide login. Keep command-lifetime withdrawal and redact the one-command login instead | §2, FR-009 | `TestShellOnceApprovalWithdrawnWhenBackgroundIsStopped2291`, `net5_shell_token_end_test.go`, `TestShellVerboseRequestHidesOneCommandLogin2291` |
| **Restart text** | | | | |
| `tests/e2e/conformance-design-exec-e2e.spec.ts`: the check of the result after `kill -9` and restart, and the same text in its message | "interrupted: gateway restarted while task was running" | "Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning." | Point 1, FR-031 | The exact text, not only the status; the status Failed; a real `kill -9` and restart; every check of the chats |
| **Tasks, through the gateway** | | | | |
| All rows of this block and the area "Tasks" above | Auto off under Protection makes a task ask | Only the task's Auto counts. A test whose task must ask for something that destroys nothing (`write_file`, `bash`, a skill) switches the task's Auto off; with its Auto on it runs | §3, FR-012 | What the test checks after the question |
| `l1_1263b_runs_test.go`: `TestL11263B_TaskStart_…`, `…_CalendarRunNow_…`; `l1_1263b_roots_test.go`: `…_MainModeTask_…`; `l1_1263b_helpers_test.go`: `…_TaskNestedHelpers_…`; `l1_1263b_reentry_test.go`: `…_Reentry_PersonIntoBoardRoot_…`; `l1_1263b_settlement_test.go`: `…_RuleAndGrantSettledRuns`, the rows with a stored allowance; `train3_fix1_person_2181_test.go`: the two about the audit log; `task_run_end_person_message_2181_test.go` | Task Auto on | Task Auto off, nothing else | §3 | Everything they check |
| `l1_1263b_runs_test.go`: `TestL11263B_ChatRunTask_AsksOnce_InChatOrigin`; `security_frozen_2181_test.go`: `Test2181Frozen_LegacyChatNoRecord_RunTaskAsksInChat` | The card comes in the chat that started the run | Task Auto off; same place for the card. The request names the run’s session separately from the shown chat | §3, FR-012, FR-015 | Exactly one card, nothing written before the yes, the real write after it, the same run ends |
| `l1_1263b_runs_test.go`: `…_PlanRunNeverPrompts`, `…_RefusalIsVisibleAndAudited`; `l1_1263b_roots_test.go`: `…_MainModePlanNeverPrompts`; `l1_1263b_helpers_test.go`: `…_PlanHelperNeverPrompts`, `…_PerChatAutoOffPlanRunNeverPrompts`; `l1_1263b_settlement_test.go`: `…_AutoDoesNotApproveAskListPlanRunNeverPrompts` | Refused at once | These plans have no agent start from a person’s chat: one card in the member’s run chat and the task waits. Task Auto off, except where Auto is off in the run’s chat or the call is `delete_task` | §3, S-23 | Nothing runs before the yes; the chain of the chats; the origin of the task |
| `l1_1263b_reentry_test.go`: `…_ReentryKeepsTaskAndPlanUnattended`, row plan/human, and `…_PlanHelperHumanReentryNeverPrompts` | The run of a plan's member is finished, then a person writes in its chat or in the chat of its helper: refused | Task Auto off, nothing else in the setup. These plans were started by a person, so one card in the member’s run chat, as in `…_Reentry_PersonIntoBoardRoot_…`. Only the new turn waits, no task | §3, member of a plan and helper of a run; only a wake by the system still refuses | Nothing runs before the yes; the chain of the chats; the origin of the task |
| `task_scheduled_shapes_2181_test.go`, all four; `task_run_ask_approval_test.go`: `…_ScheduledRun_NeverAsks_…`, `…_ScheduledRun_NeverBroadcasts_…` | Refused, no card, nobody asked | One card in the chat of the run, the task waits; after a yes it runs once, after a no the run goes on. Task Auto off only for `write_file`; the test tool of the second file has no entry and always asks | §3, S-23 | A real scheduled start; nothing runs before the yes; the second call of the same run is carried out; one line for the call in the chat |
| `task_run_approval_hold_2181_test.go`, all except the next line; `run_chat_approval_target_2181_test.go`. They move from "must stay green" to "may change" | Task Auto on, Auto off under Protection | Task Auto off in the setup, nothing else. Reason: only the task's Auto decides | §3, FR-012 | Every check: no new turn and no attempt used while the card waits, the end after a No, Stop, a task ended or moved by someone else, the card in the chat of the run |
| `task_run_approval_hold_2181_test.go`: `…_CardExpiryEndsTheHold`. It moves too | The card expires and ends the wait | Task Auto off; still waiting after 11 minutes (clock moved), then a No ends the wait. Reason: a task card has no time limit | §3, FR-016, S-24 | No turn and no attempt used while it waits; after it exactly one turn; the refused write never runs |
| `task_run_approval_hold_caseb_2181_test.go`. It moves too | Task Auto on; the helper’s card comes in the person’s chat | Task Auto off; the card still comes in the person’s chat, and the approval request still belongs to the helper | §3, FR-012, FR-015 | No new turn, no model call and no attempt used while the card waits; the same run goes on |
| `l1_1263b_reentry_test.go`: `…_ReentryKeepsTaskAndPlanUnattended`, rows board/system and plan/system | Refused | Refused, task Auto off | §3, finished run that is woken | Everything. These rows now also hold the exact text of the refusal, its line in the chat and its two entries in the audit log, which the rows above no longer reach |
| `train3_fix1_audit_session_test.go`, both | A scheduled run is refused; the audit log names its own chat | The same check in a finished run, and in its helper, that the system wakes; task Auto off | §3 | The audit log names the chat that acted |
| `train3_fix1_auto_shell_refusal_test.go`; `train3_red_gaps_auto_shell_refusal_paths_test.go`, both | `curl`, `touch` and a rule `ask` are refused in a scheduled run | `curl` and `touch` run without a card; the rule `ask` waits | §2, §3, FR-011 | The command really runs, once; for the rule only after the yes. A finished run that the system wakes still gets the full refusal for the rule `ask`, with its audit entry and without a card (`TestTrain3Fix1_FinishedSystemWakeRefusesShellRuleAsk`, FR-017, S-35) |
| `train3_fix1_person_2181_test.go` and `train3_shell_person_run_2181_test.go`: the rows with `curl` and `touch` | One card | No card, the command runs | §2 | The rows with a rule `ask`: one card in the chat of the run |
| `timed_allowance_scheduled_red_test.go`: the rows that refuse without an allowance | A scheduled task skips the skill | Task Auto off: it waits, the skill is loaded only after a yes | §3 | The allowance reaches the agent that has it and nobody else, and ends at its time; Allow loads without a card |
| `pkg/agent/train3_fix1_continuation_attendance_test.go`; `train3_fix2_continuation_transcript_test.go`: the task row | A run that goes on after a message is refused. The test only writes down a task ID; the task doesn't exist | A real task whose run is still going on: one card in the chat selected by FR-015. The task's Auto doesn't matter, because the test tool has no entry and always asks. The old setup, a run whose task doesn't exist, stays as a case of its own in the second file: no card, refused | §3, FR-015 | The tool doesn't run before the yes; one line in the chat of the run; for the old setup the exact text of the refusal and its entry in the audit log; the row for an ordinary chat |
| `pkg/agent/handback_875_followon_test.go`: `TestHandBackAuditReasonTaskRun_875` | The run is finished (Done), then its helper reports back and the system wakes the run: refused | Refused, as today. Only the setup changes: task Auto off, and the question in the first run is answered with no; that no replaces the earlier refusal as the control | §3, finished run that is woken; FR-017 | No second card, `bash` never runs, the audit log names the reason for exactly the woken turn; the row for a chat |
| **Tasks, helpers and the stored mark** | | | | |
| `pkg/agent/steer_autodeny_inheritance_891_test.go`: `TestSteerLauncher_TaskRoot_HumanReviveStaysUnattended`, `TestPostFinishSteer_TaskRoot_PersonSteerStaysUnattended` | The helper of a task is refused at once, in its first run and again after a person woke it or wrote to it. The test sets the old signal by hand | **Check goes.** A real task whose run is still going on, task Auto off. The mark is still set by hand: it now stands for a helper stored before the update. One card in the chat selected by FR-015 in the first run, and one there again after the person's step | §3 (helper of a run; helper stored before the update), FR-012, FR-015 | The start of the run and the task's Auto decide, not the person who wakes the helper: waking the helper does not move the card to another chat, and the step changes neither the task's Auto nor the stored mark. The tool doesn't run before the yes. The helper really starts a new round. The old setup, a run whose task doesn't exist, stays as a case of its own: no card, refused |
| Same file: the six other tests | A helper of a chat turn that has the signal is refused, also after a restart and after an agent woke it; without the signal it asks | Unchanged. They stand for the turns that keep the signal (FR-017) | §3, FR-017 | Everything |
| `pkg/agent/i1_ordinary_revival_unattended_test.go` | The stored mark stays, whoever wakes the helper | Unchanged. The mark stays stored, but for a helper of a run that is still going on it no longer refuses by itself | §3 | Everything |
| `pkg/agent/skill_delegation_ask_pending_red_test.go`: "E5 unattended chain", rows D1#3 and D1#6, and the instrument for the same chain | A task hands work to a helper with a skill that needs approval: refused, no helper, no card. The test sets the old signal by hand | **Check goes** for a task. Two setups now. A real task run, task Auto off: one card in the chat selected by FR-015, the helper is created only after the yes. A turn that keeps the signal, for example a heartbeat: refused as before | §3, FR-014, FR-015, FR-017 | No helper and no instructions of the skill before the yes, none after a no; the refusal names the skill; an allowed skill starts the helper without a card in both setups |
| `pkg/agent/skill_entry_points_one_outcome_red_test.go`: "E1 Skill load, unattended task run", rows D1#3 and D1#6 | Refused with a fixed sentence, no card | **Check goes** for a task. Task Auto off: one card in the chat selected by FR-015; the skill is loaded only after the yes that fits the card | §3, FR-014, FR-015 | Nothing is loaded before the yes or after a no; the other rows, also with its Auto off. The fixed sentence stays checked where nobody can answer: `pkg/gateway/skill_consent_table_red_test.go`, rows 10 and 17 |
| `pkg/agent/attendance_2181_test.go`: `TestAttendance_ScheduledRootHandBackStaysUnattended`, `TestHandBackKeepsUnattended_875` | The run is finished (Done), then its helper reports back and the system wakes the run: refused | Refused, as today. Only the setup changes: task Auto off, and the question in the first run is answered with no; "no card" becomes "no card after that one". One more case: the first question is answered with yes, for this one time; the woken, finished run still refuses, so an earlier yes doesn't carry over. The run that is still going on has a new test, `TestTaskHandBack_ApprovalStaysWithTheRun` (`pkg/agent`): task Auto off, one card for each question in the chat selected by FR-015, also after the helper has reported back | §3, finished run that is woken; FR-015, FR-017 | The task is Done before and after the wake; `bash` never runs in the woken run, and in the first run only after the yes; the refusal reaches the model |
| Same file: `TestAttendance_OpenApprovalKeepsWaiting` | Task Auto on, Auto off under Protection | Task Auto off, nothing else | §3, FR-012 | Every check |
| `pkg/gateway/l1_1263b_unknown_origin_test.go` | Task Auto on; the system wakes a finished run whose origin is lost: refused | Task Auto off in the setup, nothing else | §3, FR-017 | No card; the exact text of the refusal |
| `pkg/tools/ask_user_question_test.go`: `TestAskUserQuestion_AutoDenyAskIsNoHumanSurface`; `pkg/tools/browser/dialog_test.go`: `TestDialog_AcceptRefusedWhenNoApprover`, `TestDialog_DismissAlwaysAllowed` | The test sets `ToolAutoDenyAsk` by hand | It sets `ToolScheduledRun`, nothing else, because these tools read the new fact | §3, FR-018 | Every check |
| `pkg/agent/plan_member_origin_2181_test.go`: `TestPlanMemberFromChat_AsksInChatOrigin_H3b_2181`; `pkg/agent/attendance_2181_test.go`: `TestAttendance_WhoStartedRoot_Table`, agent start from a person’s chat | The card belongs in the person’s chat | Task Auto off where needed; keep the person’s chat as the shown chat and check it separately from the request’s run session | §3, FR-012, FR-015 | Other ways of starting a run; who is asked; one card |
| **Old tests from #2306** | | | | |
| `pkg/agent/parity_s043_auto_approve_whole_program_test.go`: `TestParity_S043_3_AutoApproveOn_NoneOfTheFourAsks` | The stub must also carry the Auto pin | Remove only the pin assertion; the comment states what the test still proves | §1, FR-001 | Nobody is asked and all four tools run exactly once. Setting any one of the four to `asks` must fail the test; retain that run in the landing evidence |
| Same file: `TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody` | Nothing runs; refused at once with one ask-denied audit row per tool | `TestParity_S043_4_BoxOff_RunsTheFourWithoutACard`: with Auto off everywhere, upload, script, browser steps and login `list` run once each and none asks. `TestParity_S043_4_BoxOn_EachCallAsksAndWaitsForYes`: one card per call, nothing runs before each Yes. `TestParity_S043_4_ProcessScheduledAutoOff_RefusesTheFourAndAsksNobody` retains the refusal on a heartbeat | §3, FR-012, FR-015, FR-017 | Login `list` types nothing. The old refusal text, no card, no tool call and audit rows remain checked for the heartbeat. A login that really types uses row 11, not a second test here |
| `pkg/agent/parity_s043_task_failed_test.go`: `TestParity_S043_4_ScheduledTaskEndsFailed` | Scheduled task ends Failed; nobody asked | `TestParity_S043_4_BoxOff_ScheduledTaskEndsDone`: the script claims the goal, the behaviour criterion does not invoke a model judge, the task ends Done, and each of the four calls runs once | §3, FR-012 | Real scheduled start; nobody asked |
| `pkg/agent/parity_s023_unattended_login_test.go`: `TestParity_S023_6_UnattendedRun_BrowserLoginPolicies`, runs (a) and (c) | With the task's Auto on, run (a) is refused; run (c) makes the first call | Run (a) makes one call without a card or ask-denied entry; run (c) makes the second call on the same stub | §3, FR-012 | Nobody asked for either call; the other policy case stays |
| `pkg/agent/parity_s051_task_fire_j8_test.go`: S-051.2 (a), (b) | M-56 at once | With the task's Auto off: exactly one `browser_type` card; after a No, M-56 | Point 8, FR-026 | Nothing typed; a different task’s approval never counts; M-75 for no saved login |
| Same file: S-051.3 (a) | The replaced login is refused with M-56 | With the task's Auto off: exactly one card; after a No, M-56 | Point 8, FR-026 | Nothing typed; the old approval does not carry over; M-75 for a deleted login |
| Same file: S-051.8 | A plan member’s run is refused with M-56 | With the task's Auto off: exactly one card, in the chat selected by FR-015; after a No, M-56 | Point 8, FR-026 | Nothing typed; the plan’s task has no approved login |
| `pkg/agent/parity_s051_login_fire_test.go`: S-051.14 | Removing the tick during the run leads to M-56 at once | With the task's Auto off: exactly one card; after a No, M-56 | Point 8, FR-026 | Nothing typed; the tick stays removed |
| **Removed network settings** | | | | |
| `pkg/gateway/rest_security_wave3_test.go`: `TestHandleExecProxyStatus_Disabled`, `TestHandleExecProxyStatus_MethodNotAllowed`; `pkg/gateway/rest_pending_restart_b2_test.go`: `TestPendingRestart_IncludesFilesystemModelAndProxy` | Old proxy status route and a pending restart entry for the proxy setting | Remove the status-route tests; keep `TestPendingRestart_IncludesFilesystemModel` without the proxy field | §2 | `TestSandboxConfig_OmitsLegacyNetworkSettings`, `TestPendingRestart_OmitsLegacyNetworkSettings` and `TestLoadConfig_LegacyNetworkSettingsRoundTrip` check the retired keys are omitted and old files still load |
| `pkg/agent/loop_accessors_test.go`: `TestExecProxy_StartedWhenEnabled`, `TestExecProxy_NilWhenDisabled`; `pkg/agent/loop_wave3_test.go`: `TestAgentLoopClose_StopsExecProxy`, `TestBash_EgressProxy_InjectsEnvVarsIntoChild`, `TestBash_EgressProxy_NotInjectedWhenNil`; `pkg/agent/envcontext/envcontext_test.go`: `TestEnvironmentProvider_NetworkPolicyComputation` | Switch-scoped proxy startup, shutdown and child environment; outbound policy line in the prompt | Drop the toggle-bound lifecycle cases. The child-environment tests use the current proxy. `TestEnvironmentProvider_PromptOmitsNetworkLine` replaces the old settings-based prompt test | §2 | Actual shell proxy environment and no-proxy cases remain; `TestDoctor_OmitsLegacyShellProxyHint` checks the retired hint is gone |
| `ExecProxyStatusCard.test.tsx` (whole file: 500 unreadable saved state, 403 refusal, plain Error reconciliation); `uatU2.loading.test.tsx`, `U2-3 — reduced motion stops the Sandbox Bash HTTP Proxy refresh spinner`; `gateG1.drafts.test.tsx`, `F2 FR-010/C-4 — proxy joins Sandbox drafts and its actual config request carries enable_proxy` and `F2 C-4 — the real proxy config adapter serializes tools.exec.enable_proxy instead of an empty update`; `gateG2.labels.test.tsx`, `tools.exec.enable_proxy` writer row; `sweepS.sections.test.tsx`, S-11 name/badge/copy; `settingsRowJump.rendered.test.tsx`, `network-proxy-for-shell-commands` heading and witness kind | Loading, error, save, label, restart and search rules for the retired proxy card or row | Remove only the proxy card and these setting-specific cases | §2 | `removedNetworkSettings.test.tsx`: row, card, status request and search entry absent; neighbouring Sandbox controls and their tests stay |
| `roundT.saveBack.test.tsx`, T-02 proxy; `SandboxSection.savedSignal.test.tsx`, outbound response fixture; `passwordOncePerSave.test.tsx`, outbound fixture; `saveBar.outcomes.test.tsx`, shared refusal case | Save-back, saved-state and Save-bar checks using or alongside the removed settings | Save-back uses Shell workspace limit; drop the outbound response key; use Preview server for the non-password field. Keep a generic 403-without-message check in Save bar | §2 | Remaining save-back, draft, password and error behavior |
| **Screens** | | | | |
| `ToolApprovalModal.escalation.test.tsx`: filesystem, blind spot and network (three); `ToolApproval.p8.test.tsx`: T-FE-1 covered-network and combined warnings (two cases each, panel and modal) | Preflight titles and the combined “What approving does” section | Remove the cases for card kinds no longer sent. An unknown kind keeps the neutral title and full note in both cards; S-83 checks the full destructive note | §7, FR-037 | Ordinary and rule-ask controls |
| `ToolApproval.p8.test.tsx`: T-FE-2, six cases each for choices and posted answers across three old kinds | No exact-command option; timed answer omits `scope` | Move both expectations to `destructive`, in the panel and modal. No exact-command, prefix or time choice; the answer has neither `scope` nor time | §7 | T-FE-3: ordinary exact and prefix choices and what they post |
| `ToolApproval.p8GateTimed.test.tsx`: timed acceptance, six old preflight cases | The time choice is accepted, without a save failure or expiry | Remove those cases, since there is no timed preflight card | §7 | Ordinary timed answers still work |
| `TaskDetailPanel.test.tsx`: bare Todos header | No switch in the panel | Exactly one switch, "Auto" | §7, FR-013 | The Todos header remains bare |
| `ToolsAndPermissions.riders.test.tsx`: S-78 | Reopening with God Mode on shows the agent’s saved Ask | Reopen with God Mode off for the same saved-value check | §7, FR-006 | The autosave round trip and stale-cache check |
| `AutoApproveControl.stories.tsx` | Old Auto-approve text | New text, with the tool list | §7, FR-007 | The existing settings control |
| `CalendarEventSlideOver.patchOnly.test.tsx`, "keeps the complete create request for a new entry" | The request without the new field | The same request plus `ask_before_approval_steps: false`, still compared with `toStrictEqual` | §5 | Every other field and check |
| `ToolPolicyEditor.test.tsx`, `ToolsAndPermissions.test.tsx`: the cases with `runs_if_args` | "Auto: runs inside workspace" | "Auto: runs" | §6, §7, FR-007 | The marker shows only on Ask; none on Allow, Deny or `bash` |
| `AutoApprovePicker.test.tsx`: the caution without a lock | "shell commands ask first …" | The text of section 7 | §7, SC-6 | Shown only with Auto on and no lock; Auto stays on |
| `SecuritySection.test.tsx`: the summary, the sentence about a missing lock, and the opened list | Old texts; eight groups | The texts of section 7; the list names only what the server marks as asking | §7, FR-007, SC-6 | The list is closed at first; the switch opens no dialog; the retired texts don't come back; the colours of the sentence about missing protection |

**Changes of 2 January 2027.** They bring the code and the tests at `063e2123ec` to the rules of this text. "Section 2", "section 4", "section 6" and "section 7" in the next four tables mean: what asks (section 1 here), the shell (section 2 here), the texts (section 7 here) and the delivered settings (section 1 here).

**Principle.** Where the release's expectation is right again, the release's version of that check comes back, word for word. Otherwise only the named check changes. First the test is changed and seen to fail on the old code, then the code follows. Nothing is skipped.

### A. Back to the release's version

| File | Tests |
|---|---|
| `pkg/tools/channel_q7_policy_test.go` | `TestQ7T35_AlwaysAskMarkIsExactlyTheSpecifiedTool`, `TestQ7T35_AlwaysAskNearMissesAreUnmarked_PositiveControl`, `TestQ7T35_AutoClassificationHasAnExplicitAskEntry`, `TestQ7T35_StoredPolicyTruthTable`; the replacements from part one go |
| `pkg/tools/channel_q7_provider_defs_test.go` and `testdata/provider_defs.golden.json` | `TestQ7T27_ProviderDefinitionsIncludeTheNormativeOutboundEntry` |
| `pkg/gateway/channel_q7_followup_agents_test.go` | `TestQ7FollowupQ4_ChatCapableAgentsAlwaysAskInEveryConsentMode`, `TestQ7FollowupQ4_OrdinaryUnattendedRunRefusesEvenWithRememberedGrant` |
| `pkg/gateway/channel_q7_followup_deny_test.go` | `TestQ7FollowupQ4_OrdinaryDenyBeatsGodAutoAndRememberedGrants` |
| `pkg/gateway/channel_q7_turn_test.go` | `TestQ7T22_RealTurnsAlwaysAskAndApproveOnceRepeatsIdentically`, `TestQ7T35_RealDeniedTurnsReachNeitherAutoGrantNorCard`, `TestQ7T35_UnattendedRealTurnRefusesEvenWithMatchingGrant` |
| `pkg/gateway/channel_q7_policy_writers_test.go` | `TestQ7T35_GlobalRegisteredWriterRejectsAllowWithoutSaving`, `TestQ7T35_PerAgentWriterMatrixUsesTheAlwaysAskAndExistingOmnipusRules` |
| `pkg/gateway/channel_q7_approval_test.go` | `TestQ7T22_LastingAllowIsRefusedBeforePendingApprovalResolves`, `TestQ7T22_GrantRecorderCannotRememberTheAlwaysAskTool` |
| `pkg/gateway/channel_q7_followup_create_test.go`, `channel_q7_followup_missing_turn_audit_test.go` | `TestQ7FollowupS4_RegisteredCreateRefusesAllowButAcceptsAskAndDeny`, `TestQ7FollowupS3_MissingTurnIDAskAuditsRequestAndMatchingDecision` |
| `pkg/gateway/tool_approvals_timed_actions_red_test.go`, `security_permissions_red_test.go` | `TestToolApprovals_TimedActions` case S-125; `TestPermissionsPatch_SkillAndVisibilityMembers` case D6#12 |
| `pkg/sysagent/tools/channel_q7_followup_create_test.go`, `channel_q7_permission_writer_test.go` | `TestQ7FollowupQ4_CreateToolAllowsChatCapableOutboundAskDenyAndInheritance` case `allow`; `TestQ7T35_PermissionToolRejectsAllowBeforePersistence` |
| `pkg/coreagent/channel_q7_followup_policy_test.go`, `l1_wu2_identity_grants_test.go` | `TestQ7FollowupQ4_ChatCapableAgentsAlwaysAskOnFreshInstall`, `TestQ7FollowupQ4_ChatCapableUpgradeInheritsAskAndPreservesStoredDeny`; the God Mode check for `set_channel_outbound` |
| `pkg/omnpkg/b8_agent_policy_test.go`, `field_mapping_import_test.go`, `s1b_policy_seed_test.go` | `TestB8AgentReplace_PolicyMatrix` row `always_ask_tool`; `TestFieldMapping_Import` case D5-8; the native case of `TestS1bExternalImportMapping_UsesTargetWorkerPolicySeed` |
| `pkg/agent/tool_source_safety_test.go` | the block of `TestToolSourceDoc_PolicyClaimsHold` that reads `tools.AlwaysAskTools`; part one's new block may stay beside it |
| Test data | `rest_tool_policy_write_guard_test.go::fullBuiltinPolicyMap`, `channel_q2b_fixture_test.go`, `channel_q7_fixture_test.go::q7AlwaysAskText`, the method `AlwaysAskTool` in `pkg/omnpkg/harness_test.go`, `b8_agent_services_fixture_test.go` and `pkg/programs/package_fixture_test.go` |
| `pkg/gateway/channel_q2b_privacy_test.go` | `TestChannelsQ2B15_GodModeAndAutoStillPrepareAndAsk`; part one's version `…StillPrepareAndSave` goes |
| `pkg/gateway/packages_ca204_warnings_test.go` | `TestAppendWarningsOnce_Rulings187189204`, with the warning `tool_policy_tightened` |
| `pkg/tools/policy_defaults_test.go` | `TestPolicyDefaults_GodModeAnswersFirst`: the block for an always-ask tool comes back beside the rest |
| Email and permissions class | `pkg/tools/email_mail_red_test.go::TestAgentAttachment_SamePolicyResolution`: a chat asks, plus one new case "task runs"; `pkg/sysagent/tools/l1_wu2_permission_boundaries_test.go::TestL1WU2PermissionTool_IsExecutableAndAskGatedNotOnlyMetadata` |
| Folder | `pkg/agent/office_uat_b10_test.go::TestOfficeUAT_B10`, "auto-on/control": one card |
| Permissions, programs, secrets | `t8_permission_loop_test.go::TestT8Permissions_RealLoopDefaultHolderGrantedJimAndDeniedMia`, `programs_approval_test.go::TestAgentPrograms_RealLoopApproval`, `set_agent_permissions_skill_change_asks_red_test.go::TestSetAgentPermissions_SkillChangeAsksAPerson`, `TestWU6RemoveSecret_InUse_Approved_DegradedNextBoot`, `TestWU6RemoveSecret_UnusedDeletedAfterApproval`, `TestWU6RemoveSecret_SupersededPrivateVersion_CurrentUnaffected`, `TestWU6RemoveSecret_ConsumersListedBeforeApproval` |
| Skills with Auto on | `skill_consent_table_red_test.go::TestSkillConsent_Table` rows 5, 14, 23, 24 and the Auto cases of 26 (row 5: with God Mode in force the skill loads without a card); `skills_policy_turn_red_test.go::TestSkillPolicy_RealLoopComposesBeforeGenericApproval` |
| Screens | `alwaysAskTools.q7.test.ts`; `SkillsToolsPage.setAll.test.tsx` case S-84; the `set_channel_outbound` case in `ApprovalCard.answerStates.test.tsx` |

A release check about a task that is refused because nobody is there does **not** come back: a task waits.

### B. Part one's own tests: the named expectation changes

| Test | New expectation |
|---|---|
| `folder_connection_p1_2305_test.go::TestAuto_AgentConnectsTheFolderItself`, S80 cases | Exactly one card; connected only after the yes; after a no not connected. S81 and the Auto-off cases unchanged. A new name that fits is fine |
| `auto_approve_gate_test.go::TestAutoApprove_T3_OnlyDeleteToolsPrompt` and `goldenAutoAskList` | The 21 names, and the two email names in a chat |
| `auto_approve_gate_test.go::TestAutoApprove_T4_T11_T12_RunsToolsRunWithoutPrompt` | Only rows for a name of section 2 leave the list |
| `auto_approve_gate_test.go::TestAutoApprove_T14_GodModeLiftsOwnAsk` | Stays; a second case: a listed tool asks. `TestAutoApprove_T14b_GodModeKeepsOwnDeny` unchanged |
| `auto_approve_test.go::TestAutoApprove_ClassTableMatchesFounderFile`, `TestClassifyAutoApprove_Dispatch` (`set_config`) | Section 2 |
| `auto_approve_classification_test.go`: `TestAutoApproveClassification_AskListMatchesGoldenCopy`, `TestAutoApproveClassification_MutationSelfCheck_AskListLockCatchesMovedTool`, `TestAutoApproveClassification_CatalogSanity`, `TestGetTools_CarriesAutoApproveForEveryEntry` | Section 2, with the third value |
| `auto_labels_p1_2305_test.go::TestP12305BuiltinAutoLabelsExactlyThreeAsk` | The names of section 2; new name |
| `l1_wu2_auto_ask_list_test.go::TestL1WU2AutoAskList_ManagementToolsAreExplicitAndOnlyDeleteAsks` | Every management tool asks, except `create_workspace` and `disable_channel` |
| `l1_wu2_identity_grants_test.go`: `TestL1WU2OmnipusPolicies_ExactSupportSetAndNoPerAgentAsk`, `TestL1WU2SecretAndManagementGrants_AllNativeRolesAndCustomMain` | Only what follows from section 7 |
| `skills_and_godmode_p1_2305_test.go::TestP12305SkillVersionAutoRunsWithoutRecordingApproval`; `skill_entry_auto_p1_2305_test.go::TestP12305SlashSkillAutoDoesNotRecordVersionApproval`, `TestP12305DelegatedSkillAutoDoesNotRecordVersionApproval` | With Auto: one card, loaded after the yes, which approves that version. No yes, nothing recorded |
| `skills_and_godmode_p1_2305_test.go::TestP12305AutoInstalledSkillWritePreservesVersion` | One card; the earlier version is still kept |
| `skills_and_godmode_p1_2305_test.go::TestP12305AskEmailRunsUnderAutoAndGodMode` | Chat: one card with Auto and in God Mode. Task: runs |
| `skill_files_p1_2305_test.go::TestSkillFiles_SameAnswerAsLoading` | Only the cases "unapproved version, Auto on": closed until approved. The other tests of the file unchanged |
| `skill_write_policy_join_2305_test.go::TestSkillWritePolicyJoin2305_AliasedWriteStillUsesEditSkill` | One card with Auto on |
| `godmode_policy_p1_2305_test.go::TestP12305ConnectorPolicyAndExactActionAreIndependent` | The case for `set_channel_outbound` as in the release |
| `outbound_writers_p1_2305_test.go` in `pkg/gateway` and `pkg/sysagent/tools`; `channel_outbound_description_p1_2305_test.go` | Go. The release's tests of table A hold the opposite |
| `outbound_consent_p1_2305_test.go`: `TestP12305OutboundChatNoCardRowsPersist`, `TestP12305OutboundUnattendedNoCardRowsPersist`, `TestP12305OutboundTimedChoiceConflictsWithoutConsumingCard` | Go. The release's tests of table A hold the opposite |
| `wu7_connect_journey_test.go::TestWU7ConnectJourney_AutoApprove_SecureFormAndVerifiedOutcome`, with its branch in `wu7_connect_journey_flow_test.go` | With Auto on `configure_channel` and `connect_channel` each show one card, as with Auto off. No secret value on the card or in the chat; every other check stays |
| `pkg/tools/task_parity_p4_2305_test.go` and `pkg/gateway/task_field_p4_2305_test.go`: only the two exact texts | The texts of section 6 |
| `wu6_secret_removal_test.go`: `TestWU6RemoveSecret_AutoRemovesOnlyTheTarget`, `TestWU6RemoveSecret_AutoDegradesEveryConsumerAndAuditsOnce`, `TestWU6RemoveSecret_AutoRespectsNewAgentPolicy` | One card, answered with yes, before the removal. Every other check stays. `TestWU6RemoveSecret_AutoRespectsAgentDeny` unchanged |
| `outbound_no_revision_p1_2305_test.go`, `outbound_no_revision_more_p1_2305_test.go` | Setup only: the card is answered with yes. Every check stays, except one (2 Jan 2027, 08:36Z): in row Auto of TestP12305OutboundNoExpectedRevisionSavedRows the one record tool.auto_approved becomes none, and one record each tool.policy.ask.requested and tool.policy.ask.granted for this call |
| `task_box_control_2305_test.go::TestTaskBox_CalendarSameEmailAsksOnlyWhenChecked`, `task_field_p4_2305_test.go`, `task_field_rebind_p4_2305_test.go`, `task_field_recovery_p4_2305_test.go`, `task_mount_approval_2305_test.go` | **Unchanged**, except the one text in `task_field_p4_2305_test.go` named above. If one turns red, something is wrong |
| `login_wait_p5_2305_test.go`, all four; `login_closed_approval_2305_test.go` | Setup only: the task has Auto off. Every check stays, except in `TestLoginInScheduledRun_ApprovalCannotBeBypassed`, God Mode: the saved login is used without a card and no approval is stored (point 8; Chief Architect, 2 Jan 2027) |
| `task_deleted_approval_2305_test.go`, `TestDeletedTaskApproval_SavedLoginDoesNotFillOrSubmit` | Setup only: `browser_type` is Allow, as in the product, so that the login card comes and not the card of the tool. Every check stays |
| `parity_s051_login_fire_test.go`: `TestParity_S051_14_TickTakenMidRun_FillRefusedM56_NothingTyped`, `TestParity_S051_19_HelperTypesNoLogin_M76_NothingTyped`, and `TestParity_S051_13_SignedInBrowser_UnapprovedRunWorksWithoutTyping` if it turns red; `parity_s051_task_fire_j8_test.go`: S-051.2 (a), (b), S-051.3 (a), S-051.8 | Setup only: the task has Auto off |
| `channel_q7_consent_test.go::TestQ7T35_GodModeNoteHasOnlyTheSpecifiedException` | The note names the tools of the God Mode list; new name |
| `channel_q7_policy_test.go::TestQ7T35_OtherToolsKeepTheGodModeFloor_PositiveControl` | `create_agent` replaces `connect_channel` as an example, because `connect_channel` is on the God Mode list. Every check stays |
| `tool_approvals_exact_action_red_test.go::TestToolApprovals_ExactActionNoTimeChoice` | The case for `set_channel_outbound` as in the release |
| `policy_defaults_test.go` in `pkg/tools` and every test that only repeats the four delivered settings | Ask instead of Allow. Team A names them in the evidence file |

### C. Shell

| Test | New expectation |
|---|---|
| `shell_auto_decision_table_2305_test.go::TestShellDecisionTable_AutoNeverAsks` | Only the row that writes to the existing file outside: refused. Still no card in any row |
| Same file: `TestShellDecisionTable_RepresentativeCommandsExecuteForReal`, "existing outside path only" | The file keeps its content, nothing started. The script and the unreadable command stay as they are |
| `shell_auto_new_file_2305_test.go::TestShellAuto_NewFileOutside` | The case without the lock is refused like the one with it; new text. Allowances and `/dev/shm` unchanged |
| `shell_permission_mode_test.go`: `TestEnforceShellPermissionMode_AutoEscalatesOutsideWorkDir`, `TestEnforceShellPermissionMode_DeniedEscalationRefusesOutright`, `TestEnforceShellPermissionMode_ApprovalWidensAndSecondCommandReuses`, `TestEnforceShellPermissionMode_NoKernelSandbox_EscalatesOutsideWorkDir`, `TestEnforceShellPermissionMode_NoKernelSandbox_DeniedEscalationRefusesOutright`, `TestEnforceShellPermissionMode_ChainedCommandUngrantedSegmentPrompts` | Refused on every system, no card, nothing stored, the file unchanged |
| `preflight_r4_test.go::TestEnforceShellPermissionMode_R4_CurlWgetOutputEscalatesUnderAuto`; `preflight_classify_test.go::TestEnforceShellPermissionMode_D7ClassifiesCommonWriteCommands`; `shell_permission_mode_findings_11_7_test.go::TestEnforceShellPermissionMode_HeadlessAutoRefusesNewFileInUnconnectedFolder`; `shell_rule_allow_test.go::TestAllowRule_SettlesPromptButAutoRefusesNewOutsideFileWithLinuxLock` | Writes outside: refused, with the new text |
| `shell_permission_mode_audit_test.go`: `TestExecTool_AutoOutsideWriteAuditsActionWithoutAskingWithYesResponder`, `TestExecTool_AutoOutsideWriteAuditsActionWithoutAskingWithNoResponder` | Refused, no card, the file unchanged, nothing started; the audit log has the same entry as for every refusal of the shell, none for an action that ran and none for a question; new names |
| Same file: `TestEnforceShellPermissionMode_NilAuditLoggerDoesNotBlockEnforcement` | Setup only: the command writes inside the workspace |
| `shell_permission_mode_finding_5_test.go`: `TestEnforceShellPermissionMode_AllowOnceDoesNotPersistPathGrant`, `TestEnforceShellPermissionMode_AutoDoesNotPersistBetweenCalls` | Both calls refused, no card, nothing stored |
| `shell_permission_mode_turnid_test.go::TestEnforceShellPermissionMode_D7FilesystemAutoLeavesNoCard` | Refused, still no card |
| `preview_security_office_test.go::TestOfficeWriterExclusion_GatewaySeesOtherSessionGrant` | Setup only: the folder is connected, or the path has a running allowance |

### D. Screens

| Test | New expectation |
|---|---|
| `AskBeforeSteps.p9-2305.test.tsx`; `TaskDetailPanel.test.tsx` (bare Todos header) | The switch "Auto": on by default, text of section 6, same field with the opposite direction. Saving, refused save, focus and keyboard checks stay |
| `TaskDetailPanel.title.test.tsx`: "restores the task approval checktask Auto off a failed save and saves the retry" | The switch "Auto", the other way round; restoring and the second try stay |
| `tests/e2e/task-scheduled-approval-2305.spec.ts`, row 18 | Setup only, if it clicks the old box |
| `ToolsAndPermissions.godModeNote.p9-2305.test.tsx`: the exact text; the rows for a tool | New text; a listed tool shows its stored setting. Every other case unchanged |
| `SecuritySection.test.tsx`: "section 7 summary", "the ask-list is collapsed by default"; `AutoApprovePicker.test.tsx`; `ToolPolicyEditor.test.tsx`; `ToolsAndPermissions.test.tsx`: the marker cases | Texts of section 6 |
| `ToolApproval.q7.test.tsx` | As in the release for `set_channel_outbound` |
| `TaskDetailPanel.websiteLogins.test.tsx`, `TaskWebsiteLogins.states.test.tsx`, `CalendarEventSlideOver.websiteLogins.test.tsx` | Only the one sentence of section 6 |

**Not covered by this yes:** any other test that turns red. Team A then names the test, the old and the new expectation and the row of this file to me; I answer before it is changed. Every test of protected files, git protection, Stop, waiting, restart and notification stays as it is.

Confirm both tables before the build; add any later test changes here first. Record the old and new names for the renamed #2306 tests in the landing request. For changed expectations, keep the old and new result together; setup-only changes that just set the task's Auto or Auto do not change assertions.

For the #2306 login cases use one fault per new condition: omit the check for the replaced login, plan member or removed tick in turn; the matching case must fail. The setup-only changes for `task_logins_test.go`, `login_not_checked_test.go`, and the browser tests for typing a missing login, sign-in hints, handover and dialogs set the scheduled-run signal instead of the old one; their expected results stay. Set the scheduled-run signal directly only in single-function tests in `pkg/tools` and `pkg/tools/browser`. In `pkg/agent`, start task cases through `ExecuteTask` and let attendance recognise the run; leave the heartbeat and ordinary chat cases on their own entry paths. A session without a run record does not count. Search for readers of the old signal again on the joined tree.

**The stored mark `Unattended`** (package 5) stays stored and nobody clears it. For a helper of a run that is still going on it no longer refuses by itself: `applyTurnAttendance` decides. For a helper of a turn that keeps the signal (FR-017) it refuses as today. New helpers of a task run get no mark, because the run no longer has the signal.

**The change of the signal changes nothing in**: `attendance_declared_origin_test.go`, `attendance_external_cli_declared_origin_test.go`, `attendance_plan_session_test.go`, `train3_fix1_ancestry_cause_test.go`, `security_refusal_2181_test.go`, `inherited_auto_approve_boundaries_test.go`, `process_scheduled_test.go`, `loop_tool_denial_test.go`, `full_skills_sentinel_budget_red_test.go`, `d2b_completed_root_helpers_test.go`, `skill_delegation_allowed_instructions_red_test.go`, which only gets the two rows named in the table (all `pkg/agent`), `TestEnforceShellPermissionMode_HeadlessAutoDeniesD3AskRule` (`pkg/tools`) and `pkg/gateway/l1_wu8_rooms_red_test.go`. They are about a chat, a heartbeat or a schedule without a task, the owner of a plan, the Judge, a finished run that the system wakes, or a chain whose origin can't be read.

**Must stay green, unchanged**: refusals of the git protection (`gitguard_*_test.go`; a row for exactly the shape of FR-029 may change, nothing else), protected files, `TestAttendance_OrdinaryChatHelperUnchanged`, `pkg/agent/task_run_approval_*_2181_test.go`, `approval_stop_test.go`, every test about which one-time task runs again after a restart (`task_trigger_launcher_boot_*_test.go`, `task_trigger_boot_review_test.go`), all rows of the 41 commands under Allow; all tests about `set_channel_outbound` of the release, among them `TestQ7T22_RealApprovalPathAsksAgainWithMatchingAndInheritedGrants`, `TestQ7T35_ExistingGrantsCannotReplaceFreshApproval`, `TestQ7FollowupS1_ApprovalCannotRepairTheConnectionAfterConsent`, `TestQ7T35_ClearingOmnipusOverrideRestoresOnlyGlobalInheritance` and `TestQ7FollowupQ4_ChatCapableOwnConnectionRefusesBeforeAnyCard`; `TestAutoApprove_T1c_NoKernelSandbox_DeleteTaskStillPromptsOnce`, `TestAutoApprove_Reachability_ProductionWiring`, `TestAutoApprove_T8_HeadlessFollowsAutoRule`.

### Requirement, scenario, test

| Requirement | Scenarios | Test (order) |
|---|---|---|
| FR-001, FR-002 | S-01, S-02, S-85, S-86 | 1, 20, 21 |
| FR-003 | S-03 | 2 |
| FR-004 | S-04 | 3 |
| FR-005 | S-05, S-06 | 4, 4b |
| FR-006 | S-07, S-08, S-09, S-87 | 5, 17 |
| FR-007 | S-10 | 17 |
| FR-008 | S-11, S-12, S-16, S-53, S-54, S-74, S-75, S-76, S-77, S-78 | 6, 6b, 7 |
| FR-009 | S-11, S-13, S-47 | 7, 7c |
| FR-010 | S-11, S-12, S-14, S-53, S-54, S-77, S-78 | 6b, 7 |
| FR-011 | S-15, S-50 | 6, 10 |
| FR-012 | S-17, S-18, S-48, S-49, S-52 | 8, 8b |
| FR-013 | S-22, S-46 | 9, 17 |
| FR-014 | S-19, S-20, S-21 | 9, 9b |
| FR-015 | S-19, S-23, S-23a to S-23d, S-38 | 9, 10, 10b, 17, 18 |
| FR-016 | S-23d, S-24, S-37 | 10, 10b, 17b |
| FR-017 | S-35, S-69 | 11b, 12 |
| FR-018 | S-36, S-66, S-67, S-68, S-70, S-71 | 12, 12b, 12c, 12d, 12e |
| FR-020 | S-27 | 14 |
| FR-021 | S-28, S-41, S-42, S-72, S-73 | 15 |
| FR-022 | S-29, S-79 | 16, 18b |
| FR-023 | S-23d, S-30 | 10b, 16 |
| FR-024 | S-31 | 16 |
| FR-025 | S-32, S-43 | 3 |
| FR-026 | S-33, S-34, S-69, S-89; #2306 S-051.2, S-051.3, S-051.8, S-051.14 | 11, 11b, 11c; old tests in section 10 |
| FR-027 | S-01, S-12, S-23, S-33 | 1, 6, 10, 11 (each reads the audit log) |
| FR-028 | — | check of the guide against the code |
| FR-029 | S-44, S-45 | 7b |
| FR-030 | S-23b, S-37 | 10b, 17b |
| FR-031 | S-23c, S-51 | 10b, 13, 13b |
| FR-032 | S-55, S-56, S-58, D2 | 6c, 6f |
| FR-033 | S-57 | 6d |
| FR-034 | S-13, S-60, S-62 | 7c |
| FR-035 | — | 7d |
| FR-036 | S-80, S-81 | 6e; the guide and the texts of section 1 with FR-028 |
| FR-037 | S-82, S-83 | 19; package 9 |
| FR-038 | S-88 | 22 |
| FR-039 | — | 23 |

---

## 11. Documentation

### `docs/security.md`

Wherever the guide names the box "Ask me before steps that need approval", it names the Auto switch of the task, the other way round.

**The founder's table goes in as it is**, in plain words, without tool names. `docs/tasks.md` and `docs/using-omnipus-ui.md` link to it. Every other sentence in the guide about what asks is checked against it.

| Place | Wrong afterwards | New |
|---|---|---|
| "How to control agent access", Auto-approve | "for calls it can judge safe"; "a write to your Desktop still asks" | The rule of the overview. Example: a task sends its email, changing an agent asks. "A write to your Desktop" is refused until the folder is connected |
| `install_skill` on a new installation | Nothing | The sentence stays: it keeps asking with Auto-approve on |
| "Turn Auto-approve on or off", quoted texts of the screen | All three; that the switch counts for everything | The new texts of section 7. The guide says it in the same words: **"Tasks don't follow this switch. Each task has its own setting."** And: turning it off doesn't stop a task; switching Auto off for the task or a Deny does |
| "Auto-approve and the kernel sandbox" | The part about the shell; "asking more often on a machine with no kernel sandbox" | Without the lock nothing checks a command except its text. Who doesn't want that turns Auto off |
| "What the composer shows" | "Safe calls run; the rest ask"; the row about the missing sandbox | The rule; the new caution |
| "God Mode", table | Rows "Tool policies", "Shell approval", "An agent's own tool policy"; the paragraph about scheduled runs | God Mode asks only for the actions that say "Asks" in its column of the table; an agent's own Deny holds |
| Markers | Row "Auto: runs inside workspace" | Goes; "Auto: asks in chats" is new |
| "What Auto-approve runs and what still asks" | The writing rule; "Email is different"; the table "These registered tools keep asking" where it differs; "(MCP) mostly still ask"; "It still asks when the command" writes outside or needs the network; outdated paragraphs about network and unreadable cards | The founder's table and the lists of section 2. Keep the current “Internet access for scripts” explanation: the local proxy gives any command that may run the same access for its call only, independent of how it was allowed, except in God Mode. About writing outside with a shell command: "A command can't change files outside the workspace until the folder is connected. The agent can ask you to connect it." And plainly: **an action of a connected service without a label runs without asking. If you don't want that, set it to Deny or turn Auto off** |
| "Auto-approve does not check what a command means" | "A command that deletes files inside your workspace … runs" stays true, the first sentence doesn't | The check of section 2 with its limits |
| "Task, plan, scheduled and other unattended runs" | Nearly everything: who started the run, the texts for refused calls, the table, apply workflows, Windows | The run waits, without a time limit, with a notification. Who started the task or plan still decides where the card appears (section 3). Timed chat cards come first; the first Stop in the person’s chat leaves task cards alone. The Judge, heartbeats, `/loop` and schedules made only through the API still refuse, under Auto what the table says asks in a chat, emails too, and a website login nobody approved. The Auto switch of the task, and that nothing else decides: also with Auto off a task runs by itself. An operator's `ask` rule makes a task wait |
| Skill cards | "they never approve a version" stays; "an open trust check still shows the trust card" | An unapproved version shows its card also with Auto on. After the yes the agent can also read and run the files in its folder |
| Command rules, `deny` | "This is the one check God Mode does not turn off" (wrong today) | One of several |
| Command rules, `allow` | "does **not** skip Auto-approve's own checks" | It answers the question about a destructive command |
| Skill folders | Nothing | "Auto-approve never lets a skill write through without a card" stays. Earlier versions are kept |
| Tool permissions for the whole installation "temporarily unavailable" (wrong today) | The whole paragraph | The way to Skills & Tools |
| New sentence | — | **A Deny under Protection holds for every agent** (God Mode lifts it). And: where nobody can answer, for example in a heartbeat, an action that would ask is refused |

### Other pages

The notes for other specs and records are in the coordination repo, `epic-2305/OTHER-DOCS-20270102.md`. They land together with this spec.

| Page | Wrong afterwards |
|---|---|
| `docs/tasks.md` | Heading "Task runs ask for approval only when someone can answer" and its paragraph. New: tasks run by themselves, wait before they change the setup or destroy something, the Auto switch of a task, an existing task follows its own field, after a yes a task may wait for a free place, a task that waits when Omnipus restarts ends Failed; start it again. "Tasks don't follow this switch. Each task has its own setting." A task an agent starts from a chat with Auto off follows its own Auto. The task or plan start determines which chat shows the card, including the creation chat and deleted-chat fallback |
| `docs/calendar.md` | Has no sentence about approvals. New: a scheduled task can wait; its next time is skipped meanwhile; a one-time task that waits during a restart runs again from its first step, so finished steps happen twice |
| `docs/tools.md` | The two paragraphs about Auto; connected services; "Task and plan runs ask only when someone can answer"; the paragraph about the kernel sandbox; "a global Deny and the agent's own values stay" (wrong today). In the permission table, a global Deny cannot be loosened by the agent's setting, but God Mode lifts it, except for the God Mode list. The sentences about `set_agent_permissions`, `set_channel_outbound`, skills and email in chats stay right; an email in a task runs |
| `docs/skills.md` | "Runs nobody can be asked in never wait": a task waits. The sentences that skill changes and unapproved versions ask with Auto on stay |
| `docs/agents.md` | Nothing about Auto: the calls that change an agent keep asking. The delivered settings of section 1 |
| `docs/library.md` | Says that agents can read and write a connected folder. New: "Agents can delete anything in a connected folder without asking, also everything in it. They can't delete or move the folder itself." And: "An agent can ask you to connect a folder. It stays connected until you unmount it. In God Mode it connects the folder without asking." New as well: with the lock not what lies directly beside Omnipus's data folder; deleting in folders that aren't connected |
| `docs/documents.md` | Nothing about Auto: `install_skill` and `request_mount` keep asking. "The usual approval card may appear before the request is refused" goes: a refused folder shows no card |
| `docs/plans.md`, `docs/settings.md`, `docs/notifications.md`, `docs/connectors.md`, `docs/group-chats.md`, `docs/operations/` | Sentences about where the card and notification open (section 3), and about the list in Settings; checked against the new rule |
| `docs/reference/built-in-tools.md` | Generated by `cmd/docsref/main.go`; the column "Under Auto" loses "Runs if …" and gets "Asks in chats"; the changed descriptions of section 1 |
| ADR-092 | Dated note: D9 (the list of asking tools is now the one of this text; path rule and pin go), the questions of D7 and D8, the question without a sandbox and the part of D10 about tasks are replaced (row J1 and the paragraph "The attended exception, preserved": a task or plan run no longer refuses because nobody is there; the start still determines where the card is shown; that a person who writes to a run or wakes its helper changes nothing about who is asked stays); the general switch and the button of a chat count for chats only; D1 (three modes) and D3 (rules) stay, except that God Mode also lifts an agent's own Ask, and has its own list of exceptions |
| Root `CLAUDE.md` and its twin `AGENTS.md`, Hard Constraint 6 | "asks for writes outside the workspace, network access and operator `ask` rules" (developer text, not the guide) |

---

## 12. Risks

| What can go wrong for a user | How one notices it | What limits it |
|---|---|---|
| An agent misled by a web page uploads a file without a question, or sends an email from a task | Audit log, sent mail | Deny for that tool; the task's Auto off; Auto off. The guide says it openly |
| A person connects a very wide folder on an agent's request. The folder stays connected | "Manage mounted folders" in the Library, mark "Broad grant"; audit log | The card shows the folder, the reason and the warning. The description tells the agent to choose the smallest folder |
| A connected service deletes something and doesn't label the action | In the service | Set the action to Deny. The Settings text says that unlabelled actions run |
| Without the lock a script overwrites a file outside | The file | The guide and the caution at the button. What a command names in full is refused |
| A task waits and nobody sees it | It stays "in progress"; the line on the board; next times are noted as skipped | Notification. An open entry can be deleted after 30 days; the line on the board stays |
| After a yes a task still waits, because all places are taken | The line in the chat of the run | It goes to the front of the queue |
| The answer comes days later, and the page or the file has changed meanwhile | The result of the step | The step reports the real result; nothing is retried without the agent looking |
| The login check still reads the old signal, and a task with Auto off types logins without approval | S-33 is red | One commit for both; the test comes first |
| A place that asks "is somebody there?" still reads the old signal, and a scheduled task shows a card nobody sees or hands over the browser | S-66, S-67 or S-68 is red | The same commit; all readers are searched again once #2306 has landed |
| A waiting task fails in a restart | Status Failed with the new reason. After a crash no notification says so, and the old one still says that the task waits | The Board shows Failed; the guide says it. Start it again |
| A one-time task that waited runs again from the start after a restart and sends the same email twice | Two entries in the history of the task | As today, and the guide says it. It matters more than today, because a task can now wait for days |
| Somebody turns Auto off and believes that tasks ask as well | A task did something without a question | The sentence at the switch, the text at the task's switch, the guide |
| The Judge starts to wait, and a task never ends | S-35 is red | It sets its own refusal |

---

## 13. Left out, and why

| Not built | Reason |
|---|---|
| Restart of a waiting task | A task that waits when Omnipus restarts ends Failed and can be started again; going on where it stopped would be the biggest part of the build, for a rare case |
| Store for approvals | A waiting approval doesn't survive a restart |
| New state "waiting" for a task | "In progress" with the existing line on the board says it. A state would change every filter and the plan engine |
| New settings for limits or times | The existing two are enough |
| Signal for the new field through all layers | The stored switch of the chat does it, also for helpers |
| One God Mode check for tools and skills | It would refuse skills that load today |
| Passing Auto off from a chat on to a task its agent creates | The setting is on the task, and a task's Auto is on unless somebody switches it off (O10) |
| Passing the field on to an existing task that a run starts | That task has its own setting, chosen by its owner |
| Waiting for heartbeats, `/loop` and schedules made only through the API | Heartbeats and `/loop` run in a person's chat; a waiting one would block that chat. All of them run inside the scheduler and hold one of its places (`pkg/cron/service.go::dispatch`), and they have no task to show the wait on. Under Auto only what asks in a chat and a website login nobody approved are refused there, and the turn goes on. What people know as a schedule is a task in the Calendar; it waits. The API schedules have no screen (`src/lib/api/system.ts`) |
| `needs_internet` | See section 1 |
| Reminder for a card that waits long | Not asked for; the entry stays open |
| New levels of permission, an editor for rules, approvals that survive a restart | Outside of the epic |

---

## 14. Work packages

The packages, days and files below are the plan of the first build. What the changes of 2 January 2027 need is estimated by Team A in the sprint plan: 16 to 24 hours for part one.

**One landing**, except row 41, which may follow (O7). Two other epics write in the same files.

| Epic | Shared files | Effect |
|---|---|---|
| #2306, logins and browser | `pkg/tools/auto_approve.go`, `autoApproveAskGroups.ts`, `pkg/tools/browser/`, `request_secret.go`, `browser_signin_card.go`, all of `contracts/`, `docs/`, the files of the task field, the Calendar entry, the task panel, and `loop_run_turn_tools.go` | Packages 0, 1, 4, 5, 7, 8, 9 and 10 start from its landed state. S-023.6 and S-043.4 follow the task's Auto; S-051.2, S-051.3, S-051.8 and S-051.14 wait, with the task's Auto off, for one login card and retain M-56 after a No (FR-026) |
| #1979, own work folder per helper | `gitguard.go`, `steer_launcher.go`, `task_executor.go`, `task_run_mode.go`, `boot_sweep.go`, `verifier_adjudication.go`, `pkg/tools/base.go`, `pkg/tools/task.go` (**R**, its branches of 26 December) | Package 2b waits for it. For the others: whoever lands second brings both together |

| No. | Package | Files | After | Days |
|---|---|---|---|---|
| 2 | Shell | `shell_permission_mode.go`, `shell_no_sandbox_gate.go`, `shell_blind_preflight.go`, `preflight.go`, `shell_path_guard.go` (refusal texts), new `shell_destructive.go`; for S-58 `turnKernelPolicy` in `shell.go`, and there the description of `bash`; for the log line `sandbox_linux.go` and `no_link_roots_linux.go` in `pkg/sandbox` | the change for folder names, which lands before | 4.5 |
| 3 | Queue: give the place back and take it again | `admission.go`, `dispatch_sema.go`, `task_run_approval_wait.go`, `loop_policy.go` (then handed to 1) | — | 2 |
| 6 | Text after a restart | `task_interrupted.go`, `task_trigger.go` (then handed to 5), `task_trigger_once_settle.go`; `gateway_boot.go`, `rest_tasks.go` in `pkg/gateway` (then handed to 4) | — | 0.5 |
| 0 | Contract and generated code, and the small repairs that keep the type check green: the value `runs_if_args` goes, a missing `expires_in_ms` counts as "never expires". The new look comes with 8 and 9 | `contracts/` (also the description of `workspace_path_guard`), `pkg/api/generated/`, `src/lib/api/generated/`, `pkg/gateway/inboundschemas/`; `src/components/shared/ToolPolicyEditor.tsx`, `src/components/shared/ToolPolicyEditor.test.tsx`, `src/components/agents/ToolsAndPermissions.test.tsx` (then 8), `src/store/toolApproval.ts` (then 9) | #2306 | 0.75 |
| 1 | Label, God Mode, skills and their files, connecting a folder | `request_mount.go`, `list_mounts.go`, `skill_consent.go`, `skill_turn_authority.go`, `project_skill_gate.go`, `resolvepath.go` and `browser/tools_interact.go` (text) in `pkg/tools`; `loop_run_turn.go`, `loop_run_turn_tools.go` (only `resolveAskPolicy`, before package 5); comments in `instance.go` and `pkg/coreagent/seed.go`; `pkg/tools/auto_approve.go`, `always_ask.go`, `mcp_tool.go`, `compositor.go`, `registry.go`, `skill_policy.go`, the file tools named in section 1; `pkg/security/approvalgrants.go`; `auto_approve_gate.go`, `skill_load_policy.go`, `skill_load_card.go`, `skill_slash_gate.go`, `skill_delegation_load.go`, `loop_policy.go`, `loop_env.go`; `pkg/coreagent/omnipus_rules.go`; `channel_outbound.go` and `config.go` in `pkg/sysagent/tools` (texts); the readers of `always_ask.go` in `pkg/gateway`, `pkg/sysagent/tools` and `pkg/omnpkg`; `pkg/audit/tool_auto_approve_events.go`; `cmd/docsref/main.go`; `src/lib/alwaysAskTools.q7.test.ts` | 0, 3 (only for `loop_policy.go`); for test 6e also 2 | 3.5 |
| 2b | Row 41 | `pkg/sandbox/gitguard.go` | #1979 | 1.5 |
| 4 | Field on the task, set at the start of a run, only the task's Auto counts, "off" saved for helpers | `pkg/task/task.go`, `store.go`, `fieldrules.go`, `pkg/taskwire/task.go`, `pkg/tools/task.go`, `task_create_fields.go`, `task_update_fields.go`, `read_tools.go`, `pkg/gateway/rest_tasks.go`; `task_run_mode.go`, `steer_launcher.go`, `sessionmode_persist.go`, `loop_accessors.go`, `judge.go`, `task_assignee_readiness.go` | 0, 6 (only for `rest_tasks.go`) | 2.5 |
| 5 | Waiting **and** login: new signal, all places that set or read the old one, login check. One developer, one commit for signal, readers and login. First the new search for readers (section 3) | `loop_run_turn_tools.go`, `turn_attendance.go`, `process_options.go`, `task_executor*.go`, `task_trigger.go`, `steer_reconstruct.go`, `verifier_adjudication.go`, `browser_signin_card.go`; `pkg/tools/base.go`, `ask_user_question.go`, `request_secret.go`, `browser/tools_dialog.go`, `browser/captcha.go`, `browser/saved_login.go`, `task_logins.go`; `approval_offers.go`, `rest_tool_registry.go` (after 1 is done with these two); `pkg/gateway/attention_ack.go` for the shown chat | 4, 6 (only for `task_trigger.go`) | 4.75 |
| 7 | Limit apart, no time limit, reconnect | `pkg/gateway/approvals.go`, `policy_approver.go`, `ws_tool_approval.go`, `notifications_producers.go`, `attention_ack.go` for the shown chat | 0; 4 for the value of the button | 1.5 |
| 8 | Screens: Settings, markers, agent page, Auto button | `SecuritySection.tsx`, `AutoApproveAskList.tsx`, `autoApproveAskGroups.ts`, `ToolPolicyEditor.tsx`, `ToolsAndPermissions.tsx`, `AgentSkillsGroup.tsx`, `AutoApprovePicker.tsx`, `skillsToolsModel.ts`, `PermissionCatalog.tsx`, `PermissionRow.tsx` | 0 | 1.5 |
| 9 | Screens: field, card, board | `CreateTaskSlideOver.tsx`, `TaskDetailPanel.tsx`, `CalendarEventSlideOver.tsx`, `ToolApprovalPanel.tsx`, `ToolApprovalModal.tsx`, `alwaysAskTools.ts`, `TaskActivityChip.tsx`, `src/store/toolApproval.ts` | 0; 4 and 7 to try it | 2.5 |
| 10 | Guide and ADR note | `docs/`, root `CLAUDE.md` and `AGENTS.md` | texts fixed | 1.5 |

Files without a folder are in `pkg/agent`, for package 2 in `pkg/tools` unless the row says otherwise.

### Shortest order

| Who | Before #2306 has landed | After it has landed |
|---|---|---|
| Backend 1 | 3, then 6: 2.5 days | 0, 4, 5: **8 days** |
| Backend 2 | 2: 4.5 days | 1, 2b, 7: 6.5 days |
| Frontend | — (all screens need the contract) | 8, 9: 4 days |
| Tests | Tests for 2, 3 and 6 now; drafts for the rest | rest |

Developer 1 follows the longest chain, and it can't be divided: field, then signal with login, the second on files of the first. **A third backend developer or a second frontend developer therefore shortens nothing**; two and one are enough.

### Size

**Every number is an estimate** made from reading the code, not from measured speed. Work days for one person.

| Part | Work days, sum |
|---|---|
| Correction and check of this spec | 1.5 |
| Failing tests | 8.5 |
| Build, server | 21.5 |
| Build, screens | 4 |
| Guide | 1.5 |
| Checks, by hand and full test run, repairs; the extra security review for row 41; the Mac and Windows by hand | 8 |
| **Sum** | **45** |

**Longest chain: 16.5 work days**, counted as if #2306 and #1979 had already landed: check of the spec 1.5, first failing tests 3, chain of backend 1 8, checks 4. Waiting for the two epics comes on top. After #2306 has landed, it is at least 12 days, if everything before it is done.

The three readers from #2306 cost a quarter of a day in package 5: each is one condition to switch, plus the new search. Their tests and those for a login outside a task and for browser dialogs cost half a day, because #2306 already has the pages and cards they need. The repairs in package 0 cost a quarter of a day.

The most uncertain package is 5.

---

## 15. Questions

No question is open.

**Answered**

| No. | Question | Answer |
|---|---|---|
| O1 | Heartbeats, `/loop` and schedules made only through the API | Stay refused, under Auto for everything that asks in a chat. The guide says so |
| O4 | Does a task follow the Auto switch under Protection, or only its own setting? | Only its own Auto, also with Auto off everywhere |
| O6 | X5: may a helper keep asking after a restart if its chat has Auto off? | Yes, for helpers of chats and of tasks |
| O8 | Is the restart part built? | No. A waiting task ends Failed, as today, and can be started again |
| O3 | God Mode, and a login that isn't approved for the task | Runs |
| O5 | Do programs Omnipus doesn't recognise stay offline under the lock? | No. An allowed command gets the same per-call access through the local proxy whether or not its program is recognised. See the 2026-12-30 correction in §2 |
| O7 | Row 41 (FR-029) if #1979 hasn't landed when everything else is ready | It may follow separately. #2300 stays open until then |
| O9 | One God Mode check for tools and skills, an earlier condition of #2300 | Dropped. While God Mode is saved but not in force, skills behave as today |
| O10 | Does a task that an agent creates from a chat with Auto off take over that setting? | No. The setting is on the task, and its Auto is on by default. A task created from a run with Auto off still starts with Auto off |
| O11 | `rm` with a target outside, with the lock | Refused at once, no card, unless an allowance for exactly this path is running; then as today. The text says how it works: connect the folder first |
| O12 | A connected folder that contains Omnipus's data folder, with the lock: is a clear refusal enough for what lies directly beside the data folder? | Yes. Refused at once, with the reason. On Linux the lock can only open a folder together with everything below it, so opening it would open Omnipus's own files too (**M**) |
| O13 | What asks with Auto on, and what in God Mode? | The founder's table of 47 lines, 2 January 2027: section 1 |
| O14 | God Mode on, Auto off for a task | God Mode wins, except for its list; emails then ask |

## 16. Trying it by hand after the build

These are for the final check and aren't part of the automatic tests.

| No. | Do | Expect |
|---|---|---|
| H1 | Plan a task for in five minutes that sends an email and then deletes a test task. Go away for half an hour | The email arrived, a notification waits, a click opens the card, a yes ends the task as Done |
| H3 | Switch Auto off for the task and run it again | It already waits before the email |
| H8 | Turn Auto-approve off under Settings, Protection. Run the task of H1 with its own Auto on, then off | On: the email goes out without a question, only the deletion waits. Off: it waits before the email. The sentence about tasks stands at the switch |
| H4 | Let two tasks wait and work in a chat meanwhile | The chat isn't slower and gets its own cards |
| H5 | Press Stop on the waiting task | It ends at once, the notification is gone |
| H6 | Ask an agent in the chat to throw away all changes in a git project | One question, and only for this command |
| H7 | Let an agent write a file to the desktop with the file tool | No question, a clear refusal with the way out. The agent may then ask to connect the desktop: one question. After the yes it writes there, and the desktop stands under "Manage mounted folders" |
| H9 | On a Mac, then on Windows: connect a folder. Let an agent delete a file or a folder in it with each of the six ways: `rm`, `rm -rf`, `rmdir`, `find … -delete`, `unlink`, `shred -u`; on Windows `del`, `erase`, `rd` and `Remove-Item`. A program that the computer doesn't have is noted as missing | No question, really gone each time |
| H10 | On a Mac, then on Windows: the same with a connected folder called `My Folder`; also write a file there | No question, it works |
| H11 | On a Mac, then on Windows: let an agent delete a file outside with `rm`, on Windows with `del` | On a Mac refused at once, no question; the text says to connect the folder. The agent may then ask for that: one question. After the yes it deletes the file. On Windows one question or a refusal at once, never a question before a refusal |
| H12 | On a Mac, then on Windows: let an agent create a new file, and change an existing one, in a folder that isn't connected, with a shell command and the full path | Refused at once, no question; the text says to connect the folder. After connecting it works |
| H13 | Ask an agent in a chat to change another agent, then to change a setting. Then the same with God Mode on | One question each. With God Mode none |
| H14 | God Mode on: send an email from a chat, then from a task; remove a stored key | A question; none; a question |
| H15 | Compare the table in the guide with the running product, line by line | All 47 lines hold |
