# Tools

Tools let an agent read and write files, search the web, run commands, and send email. This page covers where tools come from and how you control access.

## What it is

A tool is one capability an agent can call while it works. When an agent uses a tool, the call appears in the chat as a collapsible entry, so you can see what it did.

Tools come from two places:

- **Built-in tools** ship with Omnipus — a large catalog; the **Omnipus tools** tab of **Skills & Tools** lists the current set.
- **Tools from connected servers.** Omnipus speaks MCP (Model Context Protocol), an open standard many services publish tools to. Connect a server and its tools appear next to the built-in ones. When an agent calls a tool that needs no input, the server receives an empty set of arguments; you never have to invent a value.

Every tool, built-in or from a server, has a policy with three values: **Allow**, **Ask** or **Deny**. Policies have two layers — one for the whole installation and one per agent. The installation-wide value is set on **Skills & Tools**; an agent's own panel can only tighten its access.

The built-in groups you will meet in practice are below. For every current name and description, use the generated [built-in tool catalog](reference/built-in-tools.md). The **Omnipus tools** tab of Skills & Tools is the live list for your installation.

| Group | Tools you will notice | What they do |
|---|---|---|
| Files | `read_file`, `write_file`, `edit_file` | Read and change workspace files |
| Shell | `bash` | Run shell commands |
| Web & Search | `search_web`, `fetch_url` | Search the web and open a page |
| Browser | `browser_navigate`, `browser_screenshot` | Drive a live browser, capture what it shows |
| Communication | `send_email`, `read_inbox`, `send_message` | Send email and chat messages |
| Delegation | `delegate` | Hand work to another agent |

**The `delegate` tool always names its target.** A call with `action="run"` must give an `agent_id` (the other actions address an existing worker by `session_id` and do not need one); one that omits it, passes null, or passes a blank value is refused before any work starts — there is no default target and no fallback to the asking agent. Naming the caller itself is allowed and forks a new session running that same agent; it needs a self-line in the workspace, exactly like any other handoff (see [workspaces](workspaces.md#how-to-set-who-may-delegate-to-whom)). The check cannot be switched off: a handoff that does not come from an identified agent is refused, and no configuration setting changes that.

When an agent calls `list_jobs`, completed and failed jobs are hidden by default, not erased. If any are hidden, `notes.terminal_suppressed` gives counts by job type and a `total`. The counts follow kind, label, and draft filtering but precede status filtering and the result limit: even a call for `status="running"` can count hidden completed jobs. If `notes.scan_truncated` or `notes.errors` appears, the count may be incomplete. Set `include_terminal=true` to make terminal rows eligible for results, or filter for `status="failed"` or `status="completed"`, which includes them automatically.

**Where reading tools can look.** `read_file`, `list_directory` and `grep` follow one rule: they reach any file your account can read, except Omnipus's protected files (such as the master key, saved credentials and `config.json`) and other agents' and other workspaces' files. `grep` given no folder searches the workspace and its mounted folders. Given a folder, it searches there instead — a workspace-relative path, a mounted folder's name, or an absolute path such as `/var/log`; a path containing `..` works too. It skips the Linux system folders `/proc`, `/sys` and `/dev`. `grep` can also narrow a search by file type (documents, spreadsheets, slides, PDFs, images, code or other), by modified or created date and by size, and with a filter but no search text it lists every file that passes the filters. Writing tools stay inside the workspace and mounted folders. See [security](security.md#what-reading-searching-and-listing-can-reach) for the details.

An agent sees common tools directly and searches the rest when a task calls for one. If it does not reach for a tool, name it in your request.

**Long skill instructions.** When `Skill` returns only part of the instructions, it gives the next character offset at the top and bottom of the result. The agent calls `Skill` again with the same `name` and the indicated `offset`, and reads through the end before starting the work. Offsets start at zero and count Unicode characters in the instruction text, not bytes or the skill’s metadata.

When older messages leave the model's live window, **Earlier in this conversation** can carry the beginning of a skill the agent already loaded. It uses the saved instructions, not a new copy of the skill file. A beginning that was cut says at which offset to read on. Skills no longer available to the agent, skills set to Full, and loads before the conversation was cleared are not restored. Recovery is limited to recent evictions and to the room available in the model's request.

The block names missing later parts and their offsets instead of replaying them. If the same part was loaded twice in the current turn and left the window again, the advice changes: work with what is available and say the instructions are incomplete. A new turn resets this advice. The agent can still choose whether to load a part; Omnipus neither loads nor blocks it automatically.

Chat cleanup leaves freshly loaded skill instructions intact for the next model request. To make room, it can trim older messages or shorten other tool results. When cleanup shortens a result in place, it keeps the original text if the replacement, including the recall notice, would be as long or longer.

## When you would use it

- An agent is using a tool you do not want it to use — deny the tool.
- A tool is risky enough that you want to confirm each use — set it to Ask.
- You connected a new server and need to decide who may use its tools.
- You scheduled recurring work and nobody will be present to answer approval prompts.

## When tool calls run together

In a native chat or helper, independent calls can overlap when the model sends them in the **same response**. For example, two different web searches or reads of two different notes can run together. Calls sent in separate responses do not form a group. Workers that use an external command-line tool follow that tool's own rules.

- **Related work stays in order.** Two edits to the same file run in the order the model sent them. If the model sends a file write followed by a folder listing, the listing waits for the write. Shell calls (`bash`) run one at a time within a response. An agent can start a permitted long command with `run_in_background` so the shell job can continue while the agent does other work.
- **The chat can show several calls running under one reply.** Results are saved and shown in the order the calls were sent, and go back to the model in that order. A later call can finish first and still wait for an earlier call before its result appears.
- **Permissions and limits are unchanged.** If a call needs your approval, the request appears after earlier calls have settled. No later call starts while the approval is waiting. For a tool from a connected server, the server must explicitly mark it read-only for the call to be eligible to overlap. That hint does not grant permission. The [tool-call limit](agents.md#how-to-lower-one-agents-tool-call-limit) still counts rounds, not the number of calls within a round.
- **A new message and Stop do different things.** A new instruction can redirect the current turn after calls that have begun are handled. Stop prevents new calls in the current turn and does not undo work already done. See [Stop and redirect commands](using-omnipus-ui.md#stop-and-redirect-commands) for what happens to helpers and background jobs.

## How to change an agent's tool access

1. Open the workspace's **Team** panel, find the agent's card and choose **Edit** from its **⋯** menu (for Judge, Plan Supervisor and Omnipus: **Settings → System agents → Edit**). The agent's editor opens.
2. Open its **Tools** tab, with the **Tools & Permissions** panel.
3. Expand a group and click **Allow**, **Ask** or **Deny** on the tool you care about. Changes save on their own. There are no presets.

Each row shows what a run does: the stricter of the global value and the agent's own value. With God Mode on, a global Ask counts as Allow; a global Deny and the agent's own values stay. A choice looser than the global value is greyed out, and its description says why, for example "The global setting is Ask. Set it to Allow on Skills & Tools first." Every row has a **Change the global setting** link that opens Skills & Tools. Below the tools, the **Skills** group lists the skills granted to the agent with the same three choices; with none granted it reads "No skills granted. Grant skills on this agent's Skills tab."

You can also ask Omnipus in its chat to change an agent's permissions. Outside God Mode, it is instructed to show one plan summary and ask **Go / Change / Cancel** before its first change. Go does not replace any tool approval required by the effective policy; `set_agent_permissions` is on the Auto-approve ask-list. In God Mode, Omnipus shows its summary as a message and skips approval questions and global tool-policy prompts. Stricter per-agent policies remain in force.

**Omnipus itself.** Omnipus takes no per-agent **Ask**: setting one of its tools to Ask is refused with "Omnipus takes no per-agent Ask; set Ask globally or use Deny. To return to the inherited behaviour, clear the entry: Omnipus then inherits the global policy, and an always-ask tool asks again only while the global policy is not Deny". **Deny** works for it like for any agent. To bring back the shipped behaviour of an always-asking tool such as `set_channel_outbound` after a per-agent Deny, clear Omnipus's entry for it: Omnipus then follows the global policy again, which asks every time while the global policy is not Deny (see [Changing who a connector may start messages to](#changing-who-a-connector-may-start-messages-to)). Which of its tools always ask, and how God Mode changes that, are described in [security](security.md).

## How to change the installation-wide setting

1. Open **Skills & Tools** and choose the **Omnipus tools** tab, or **External tools (MCP)** for tools from connected servers.
2. Groups start collapsed. Type in the search field, or use the **Permission** and **What the model sees** filters, to open the groups with matches. Escape empties the search.
3. Click **Allow**, **Ask** or **Deny** on a row. The change saves on its own: the row shows "Saving…", then "Saved". If the save is refused, the row shows the reason and the stored value, with **Retry**. If the value was saved but could not be applied yet, the row says so, with **Retry**.
4. To change a whole group, open it and use **Set all** (it shows how many rows it covers, for example "Set all 12"). With a filter on, it reads "Set k of n matching" and changes only the rows shown. Rows that cannot take the value are skipped: the menu then says so, for example "Set 11 of 12 to Allow", and after the save a note names them, for example "1 skipped: set_channel_outbound always asks." Setting `execute_plan` to Allow asks you to confirm autonomous plan execution first.

If you leave the page before a save finishes, it still completes; a problem is reported once, with an **Open Skills & Tools** button.

On a phone each row is a card with a **Permission** line and a **What the model sees** line.

Auto-approve and God Mode are not set here: the **Open Settings** link at the top of the Omnipus tools tab opens Settings → Protection. The **Shell** group's **Shell safety rules (Settings)** link opens Settings → Sandbox & network.

### What the model sees

Each tool and skill also has a level: **Hidden** (never sent up front; search can still find it), **Name only** (the name, no description), **Name and short description** (the name and one line) or **Full** (the whole definition, every turn). A few tools an agent needs to work are always loaded; their row says so instead of offering a level. On a new installation `request_secret`, the card for a login or another secret, starts at **Full**; an update leaves a level that is already saved as it is. The levels replace the old **Load tools on demand** switch, which is gone from Settings → Limits.

## Default tool sets for main agents and workers

A **Main** agent talks with you in chats and rooms. A **Worker** runs delegated work: a native **Subagent** or an external **subagent_3p**. New agents start with the following tool settings whether you create them in the app or through `create_agent`. These are editable starting points, not locked permissions; an agent's own setting can only tighten the global ceiling.

**Allow** means no tool-policy approval is needed. **Ask** uses the normal approval rules, including Auto-approve. **Off** means Deny. Having permission does not remove a tool's other requirements: a mailbox, a workspace delegation link or the right kind of session may still be needed.

Both `list_secrets` and `request_secret` are implemented built-in tools. Main agents (Mia, Jim, Omnipus and custom mains) allow both by default; workers allow `list_secrets` and deny `request_secret`. Listing returns names and metadata, never secret values: ordinary agents see only their own private variables in the current workspace, while Omnipus sees all stored references. `read_conversation` in the table below is still reserved for a later implementation and cannot be called yet.

`request_secret` opens a secure card in an interactive web conversation. Enter the value on the card, never in chat or a tool argument. Channel-triggered turns and unattended runs cannot open a card, even in God Mode. Ordinary helpers must ask their parent; a helper with permission under an Omnipus-rooted conversation can show its card in the Omnipus main chat. Submitting stores a version for the destination shown on the card and lets the agent continue with reference names only. Storing an integration secret does not select it for use: that still needs the integration's approved configuration tool. See [Entering a secret from a chat](security.md#entering-a-secret-from-a-chat).

`create_image` makes a picture from a description, or changes up to four existing pictures into a new one. It uses the image model chosen in **Settings**. On a new installation every agent you chat with has it, except Omnipus. On an existing installation Omnipus can make pictures too. Set the tool to Deny for Omnipus if you don't want that. The picture is saved as a new file in the folder `images` of the agent's working folder; no file is replaced. The tool is allowed by default and runs without an approval card. So an agent that works alone, for example in a scheduled task, can make pictures without a question, and each picture can cost money with your image provider.

You can change the setting of `create_image` for one agent or for everyone. What each setting does:

- **Deny:** the agent can't make pictures.
- **Ask, with Auto-approve on:** the agent still makes pictures without an approval card. Auto-approve runs `create_image` whatever the description is.
- **Ask, with Auto-approve off:** the normal approval rules apply. A picture needs your approval on a card, unless a time choice you made on an earlier `create_image` card is still running. After **Allow for 1 hour**, **3 hours** or **1 day**, that agent makes pictures without a card until the time choice ends, and each of them can cost money. A scheduled task or another run that nobody watches has no one to approve a card, so a call that needs one is refused there.

To stop pictures you did not ask for, use Deny, or use Ask and turn Auto-approve off. Turning Auto-approve off does not end a time choice that is still running. It ends when its time is up or when Omnipus restarts. To end it at once, set `create_image` to Deny for that agent or for everyone: a change of the tool's stored permission ends it. Then set the tool back to Ask if you want cards again. See [What a time choice covers](security.md#what-a-time-choice-covers).

| Tool or group | Main | Worker |
|---|---|---|
| Ask the user and communicate upward: `AskUserQuestion`, `send_message`, `message_parent` | Allow | Allow |
| Answer requests and read conversations: `answer_request`, `read_conversation` | Allow | Off |
| Track current work and report completion: `set_todos`, `goal_claim` | Allow | Allow |
| Define a goal: `set_goal` | Allow | Off |
| Save and recall memory: `remember`, `recall_memory`, `recall_conversation` | Allow | Allow |
| Write a retrospective: `run_retrospective` | Allow | Off |
| Delegate and inspect work: `delegate`, `list_agents`, `get_agent`, `inspect_session`, `list_jobs` | Allow | Allow |
| Create, run, stop or correct plans: `create_plan`, `execute_plan`, `stop_plan`, `plan_correct` | Allow | Off |
| List and update tasks: `list_tasks`, `update_task` | Allow | Allow |
| Create tasks: `create_task` | Allow | Off |
| Delete tasks: `delete_task` | Ask | Ask |
| Find, read and load skills and tools: `Skill`, `ToolSearch`, `find_skills`, `list_skills`, `get_skill` | Allow | Allow |
| Change a skill: `edit_skill` (copy, delete a file, delete, restore). A new or edited skill file is written with `write_file`, `edit_file` or `append_file`, which inside a skill folder follows the stricter of its own setting and `edit_skill`; Auto-approve always asks there | Ask | Ask |
| Search and open the web: `search_web`, `fetch_url` | Allow | Allow |
| Browser tools, except the two below | Allow | Allow |
| Upload a file to a website: `browser_upload_file` | Ask | Ask |
| Save, load, sign out or delete a website sign-in: `browser_login` | Ask | Ask |
| Read and find files: `read_file`, `list_directory`, `grep`, `list_mounts`, `library_list`, `library_read` | Allow | Allow |
| Write and send files: `write_file`, `edit_file`, `append_file`, `send_file` | Allow | Allow |
| Open the Library beside this chat: `show_to_user` (Main Allow, Worker Off) | Allow | Off |
| Create and change pictures: `create_image` | Allow | Allow |
| Request access to a folder: `request_mount` | Ask | Ask |
| Serve a web preview: `serve_web` | Allow | Allow |
| Read mail, draft messages and read or download received attachments: `read_inbox`, `search_email`, `read_message`, `create_email_draft`, `list_email_attachments`, `read_email_attachment`, `download_email_attachment` | Allow | Allow |
| Send mail or reply: `send_email`, `reply` | Ask | Ask |
| List secrets: `list_secrets` | Allow | Allow |
| Ask you for a secret: `request_secret` | Allow | Off — the main agent requests it on the worker's behalf |
| List and read workspace details: `list_workspaces`, `get_workspace` | Allow | Allow |
| Set up an execution environment: `environment_setup` | Ask | Ask |

`browser_steps` runs up to 25 browser steps in one call. Each step needs its own tool permission. The call is refused before it starts if a step is denied, or if it still needs your approval because neither Auto-approve nor an earlier approval covers it. Permissions are checked again before each step; sending a message can interrupt the batch. A step that fails or is only half done, such as a form that a dialog interrupts, stops the rest. A batch has 3 minutes in total. If it stops early, look at its result before you let the agent repeat anything: it says which steps are done, not finished or not run.

On a new installation, uploads and saved browser sessions are set to Ask; page scripts (`browser_evaluate`) are set to Allow for agents allowed to browse. Auto-approve lets those Ask calls run without a card. Turning it off does not change Allow or Deny.

**Skill installs ask by default.** On a new installation the global policy for `install_skill` is Ask, so a person approves each install (it still asks under Auto-approve). An installation that already saved Allow keeps it.

**`environment_setup` is pointed at Omnipus's network proxy.** A setup run (outside God Mode) gets the same local proxy settings as `bash`, and a request sent through the proxy may reach the hosts on its list (`sandbox.egress_allow_list`; see [Sandbox configuration](operations/sandbox-config.md)). The proxy is not a compulsory route for every connection; see [Security](security.md) for what the kernel still limits. Python package hosts such as `pypi.org` are not on the default list, so a `pip install` through the proxy is refused unless you add `pypi.org` and `files.pythonhosted.org`. Where the installer's document Python is present, the common document libraries come with it, so most document work needs no setup run.

**`python3` is the installer's document Python.** Where the installer's document Python is in use, its folder comes first on the command path of every agent's `bash` commands and `environment_setup` runs, so `python3` and `python` mean that Python 3.12 with the five document libraries, not a Python installed on your computer or one an agent installed with `environment_setup`. Its folder is read-only to agents; never install into it. An agent that needs more Python packages runs one `environment_setup` run in workspace scope with this script:

```sh
python3 -m venv --system-site-packages "$OMNIPUS_ENV_PREFIX/venv" && "$OMNIPUS_ENV_PREFIX/venv/bin/python" -m pip install <package> && echo "$OMNIPUS_ENV_PREFIX/venv/bin/python"
```

The environment lives inside the run's own install folder (`$OMNIPUS_ENV_PREFIX`, outside God Mode the only place a setup run may write), and `--system-site-packages` keeps the five document libraries visible in it. The run prints that environment's interpreter; the agent then calls that printed path in full for the steps that need the new package.

**Shell access is unchanged.** A new custom Main or Worker starts with `bash` Off; the shipped global ceiling is Ask. Built-in agents retain their deliberate shell settings, including Jim's Deny. External command-line workers still use their own tool and safety settings internally; this table controls Omnipus tools, not the external program.

The five ordinary built-in agents receive at least their kind's positive defaults: Mia and Jim use the Main core; Planner, Researcher and General Purpose use the Worker core. They retain their role-specific extras, including the specialists' existing task or memory tools. Omnipus, Judge and Plan Supervisor are excluded from these role changes and keep their existing per-agent tool sets. Global policies still apply to them.

Other administration tools stay Off for new agents: creating, changing or deleting agents and workspaces; reading configuration (`get_config`); changing permissions or configuration; managing providers, channels and connected servers; running diagnostics or checking usage; removing or installing skills; removing or selecting secret versions; and connecting or listing mailboxes. Skill creation and editing are the explicit Ask exceptions above. Their global ceiling remains Allow: ordinary Main and Worker defaults store a per-agent Ask, while Omnipus has no per-agent entry and may create or edit skills without asking. Judge and Plan Supervisor keep Deny.

**Email sending now asks by default.** The shipped global settings for both `send_email` and `reply` are Ask, as are the Main and Worker seeds. They keep asking in a chat even with Auto-approve on. Reading mail, creating a draft and downloading a received attachment are Allow; downloading does not send a message and still follows the normal destination-path checks. Email tools require an enabled mailbox assigned to the agent and workspace. An active attachment save finishes or fails before its destination closes, even if its caller is canceled; its result reflects the actual save outcome. Cancellation while waiting for a mail-operation slot prevents the save from starting. The attachment-save audit record identifies the destination workspace and the mailbox-owning agent. In a task or plan run, a call that still needs human approval is refused rather than opening an approval card — see [unattended runs](security.md#task-plan-scheduled-and-other-unattended-runs).

Use `get_agent` with `fields: ["tool_permissions"]` to inspect any existing agent's tools by id or exact name, or add `new_agent_type` set to `Main`, `Subagent` or `subagent_3p` to preview a new agent. Both worker kinds use the Worker column. Every agent may call `get_agent`: Judge and Plan Supervisor too, and any agent can read any agent. `get_agent_tools` and `read_agent_metadata` were removed; a call to either name is refused with a message pointing at `get_agent`, so an older saved instruction fails clearly instead of silently. Each `tool_permissions` entry names the tool, its effective policy (`allow`, `ask` or `deny`), the agent's own stored value for that exact tool (`override`, or none — a connector wildcard is not an exact override) and, unless denied, a description of at most 40 characters. Denied tools are included. Registered discovery (`ToolSearch`) reports `allow`, matching its intentional runtime availability; that does not grant access to any discovered target tool. It lists the real built-in catalog and the existing agent's assigned live connector tools. `fields: ["stored_overrides"]` adds the agent's raw stored permission entries, which is what `set_agent_permissions` removes from. A preview creates nothing and has no id or revision. Read tools — `get_agent`, `get_task`, `get_plan`, `get_goal` — always require `fields`. For every property `get_agent` returns, how to read the model chain, and what is never returned, see [agents](agents.md#the-omnipus-system-agent).

`list_agents` is the short list: the id, name and type (`core`, `Main`, `Subagent` or `subagent_3p`) of each agent, without system agents. When there are no agents, the list is empty (`[]`).

These defaults apply when agents are created. They do not replace saved operator permissions on an existing agent or overwrite an existing global policy. Use the Tools tab to inspect the effective settings for your installation.

## Replacing tool policies through the API

When creating an agent or replacing its built-in tool policy map through the API,
include every implemented built-in tool returned by `GET /api/v1/tools`, using
its exact name and an `allow`, `ask` or `deny` value. A missing implemented tool,
an unknown name or a wildcard is refused; connected-server tools keep their
separate `mcp_` policy rules. The request is refused with HTTP 400 and nothing
is saved.

A tool name reserved for a later implementation does not have to appear in that
map before the tool is available. If an existing agent already has a saved policy
for such a name, omitting it from a replacement leaves that saved value unchanged.
The replacement does not invent a policy for a reserved name that was never saved.
Supplying the reserved name explicitly follows the normal replacement rules;
on the dedicated tool-settings endpoint, `override_names` controls which supplied
values are saved as per-agent overrides.

Global permissions are saved through `PATCH /api/v1/security/permissions`, which
changes only the keys it names. Check the save result before assuming the new
permissions are active:

| Response | Meaning and recovery |
|---|---|
| HTTP 200 | The permissions were saved and the running-agent reload completed successfully. |
| HTTP 503 with an `error` saying the settings were saved but could not be applied | The save remains in place, but the reload failed or could not be confirmed. Retry the same update, or restart Omnipus. Do not assume running agents are using the saved permissions yet. |
| HTTP 500 "Not saved: the settings file could not be written." | Nothing was saved. |

The older routes `/api/v1/security/tool-policies` and `/api/v1/security/skill-trust` are gone.

## Allow, ask and deny

What each setting does, and what you see when it fires:

| Setting | What the agent can do | What you see |
|---|---|---|
| Allow | Runs the tool without checking | The call runs and shows in the chat |
| Ask | Stops and waits for your approval, unless Auto-approve lets the call through | An approval card with Approve Once, Allow for 1 hour / 3 hours / 1 day, and Deny |
| Deny | Cannot run the tool | Not offered for execution; still listed by `get_agent` in `tool_permissions` |

On the approval card, **Approve Once** runs the call and remembers nothing. **Allow for 1 hour**, **3 hours** or **1 day** lets that agent use the whole tool, with any arguments, without asking until the time ends. It covers the agent in all its chats, tasks and its own helpers; other agents still ask. It ends early when Omnipus restarts or when that tool's stored permission changes, and it is never saved. Shell cards stay narrow: a time choice there remembers the exact command (or a family of similar commands you choose), one path or the named addresses. There is no **Always Allow** any more: for a lasting Allow, set the tool to Allow on **Skills & Tools** (an agent's own setting can only be stricter). See [security](security.md#what-a-time-choice-covers) for the exact wording and the cards that offer no time choice.

**Auto-approve** sits on top of Ask. It never changes a tool set to Allow or Deny. When it is on, a tool set to Ask skips the card for calls Omnipus can judge safe and still shows it for the rest — this now works with or without a kernel sandbox (changed 2026-09-24). Without a kernel sandbox, shell commands ask first, except read-only ones and commands an operator rule allows; see [security](security.md#auto-approve-and-the-kernel-sandbox) for what that means in practice. It is on by default, and you can turn it off globally, for one agent, or for one chat.

Under Auto-approve, most tools run without a card. Reading, listing and searching files (`read_file`, `list_directory`, `grep`) run anywhere outside Omnipus's protected files, so `read_file` of `/etc/hosts` runs. Writing keeps the workspace rule: `write_file`, `edit_file` and `append_file` run only when every path is inside the workspace or a mounted folder, so `write_file` to `notes/plan.md` runs while `write_file` to your Desktop asks. The registered tools on the always-ask list keep asking when their effective policy is Ask, even with Auto-approve on, including `set_agent_permissions`, `delete_task`, `send_email`, `set_config` and `install_skill`. God Mode removes global Ask; a per-agent Ask or Deny still applies. `send_message` and `send_file` are **not** on that list: messages, and files from inside the workspace, go out to chat channels with no card. show_to_user is allowed by default and Omnipus does not have it. The shell has its own checks: it asks for writes outside the workspace and for network access. See [security](security.md) for the full list and the shell details.

The **Under Auto** column in the [built-in tool catalog](reference/built-in-tools.md) shows, for every built-in tool, **Runs**, **Runs if inside workspace** or **Asks**. The same answer appears as a small marker — **Auto: runs**, **Auto: runs inside workspace** or **Auto: asks** — next to each tool set to Ask in an agent's **Tools & Permissions** panel. `bash` has no marker, because it has its own checks.

The two layers — global and per agent — combine by one rule: **the stricter of the two wins** (Deny beats Ask, Ask beats Allow). A setting on one agent can only tighten the global setting, never loosen it.

```mermaid
flowchart LR
  G[Global setting] -->|bounds| W[Stricter of the two wins]
  A[Agent setting] -->|tightens or matches| W
  W -->|decides| T[What the agent may do with the tool]
```

An agent's setting can make a tool stricter than the global one, never looser.

Concrete combinations:

| Global setting | Agent setting | What happens |
|---|---|---|
| Allow | Ask | The agent asks first |
| Allow | Deny | The tool is blocked for that agent |
| Ask | Allow | Still asks — an agent setting cannot loosen this |
| Deny | Allow | Blocked — a global Deny cannot be overridden |

A tool blocked globally is greyed out in each agent's tool list, so you can see where the ceiling sits while you work.

**God Mode** (Settings → Protection, after Approvals) overrides every tool's global policy to Allow at once, for every agent, except `set_channel_outbound`, which always asks — see [security](security.md#god-mode) for what that does and does not change.

## Starting a message on a connector

`send_message` can also start a message on a Discord or Telegram connector: a new message that does not answer someone who wrote first. A start names both `channel` (the connector, for example `discord.team`) and `chat_id`. Heartbeats and scheduled runs have no conversation of their own on a connector, so their connector messages are always starts. Omnipus checks these rules in order, and the first one that fails refuses the start:

1. the connector exists;
2. it is enabled and bound to this agent in the current workspace;
3. it is a Discord or Telegram connector;
4. it is set to **Answer and also start messages**;
5. the `chat_id` is on its list of people and groups;
6. it is running right now.

A refusal says why and ends with `Nothing was sent.`, for example: `cannot start a message on "discord.team": this connection is set to "Only answer". The operator can change it in Connectors > Discord > Configure ("Answer and also start messages"). Nothing was sent.` A start that passes returns `accepted for sending to <connector>:<id> (delivery not confirmed)`. That means the message was handed over for sending, not that it arrived; a later failure appears only in the gateway log.

These rules are separate from Allow, Ask and Deny: `send_message` still needs no approval card, but no card does not make every chat reachable. The list of people and groups is set in [Connectors → Configure → Starting messages](connectors.md#starting-messages). The only agent tool that changes it is `set_channel_outbound`, below; no other tool, and no general settings change, can.

## Changing who a connector may start messages to

`set_channel_outbound` lets a chat agent — Omnipus, Mia, Jim or one of your own Main agents — change one connector's **Starting messages** setting for you, always after you approve it: switch it between **Only answer** and **Answer and also start messages**, and replace the whole list of people and groups the bound agent may message. It saves through the same step as the **Save** button in **Connectors → Configure → Starting messages**, so the same checks and messages apply. For example, you ask Mia to let Jim's Discord connector post to channel `222`; Mia calls `set_channel_outbound` with the connector's `id`, `policy` `agent_may_start` and `targets` `["222"]`. The agent does not need to read the connector first, and needs no permission to read connectors: the tool reads the current setting itself. `expected_revision` is optional; an agent that did read the connector with `list_channels` (such as Omnipus) may pass the revision it read, and the call is then refused with `CONFLICT` before any card if the connector changed since.

- **Every chat agent may use it; background agents may not.** Omnipus, Mia, Jim and every Main agent you create can call it, and every call asks you first. A new install and an upgrade give these agents Ask; a Deny you stored stays Deny. Worker agents (Planner, Researcher, General Purpose and your own Subagents) start with Deny when they are created, on a new install or as a new Subagent: they have nobody to ask. A worker that already existed before an upgrade keeps its saved settings and gets no Deny added; with no setting of its own for this tool it follows the global policy, so it asks every time like the chat agents. To keep such a worker off, set the tool to Deny on that agent's tools screen. The hidden background agents Judge and Plan Supervisor are always Deny, on new and upgraded installs alike.
- **Never for its own connector.** An agent cannot change a connector bound to itself. The call is refused before any approval card appears, with `a connection's own agent cannot change its posting list; ask the operator`, nothing saved. An id that does not name a configured connector is refused the same way, before any card, with `CHANNEL_NOT_FOUND`.
- **Every check runs before the card.** Before you are asked, the tool checks the call exactly as the save will: the connector exists and is not the agent's own, every entry is a valid id, at most 20 people and groups, the platform can start messages, a Discord connector is running and Discord confirms each added id, and the connector's saved and running settings agree. A call that fails any check is refused with no card and nothing saved; the refusal names the reason but never shows the agent the connector's current list.
- **The card shows current and new.** Besides the agent's request, the card shows the connector and its platform, the current setting (`current_outbound`), the new setting exactly as it will be stored (`new_outbound`), who is `added` and who is `removed` — the list is replaced whole, so check `removed` — and the `revision` the card was built from. These facts are for you only: they are not sent to the agent and not added to its request.
- **What you approve is what runs.** The card shows the exact connector, setting and list. If the arguments would have to be rewritten after you approved them, the call is refused and nothing is saved; the agent has to ask again with a new card.
- **It always asks, even in God Mode.** Every call shows a fresh approval card, also under Auto-approve and also when an earlier call was approved. The card offers **Approve Once**, **Deny** and **Cancel**, and says "This approval applies to this one request." There is no time choice: approvals of this tool are never remembered.
- **Unattended runs refuse it.** A scheduled or other unattended run has nobody to approve the card, so the call is refused and nothing changes.
- **It can be set to Ask or Deny, not Allow.** Setting it to Allow — globally, on an agent's tools screen, when creating an agent (through the API or `create_agent`) or through `set_agent_permissions` — is refused with `set_channel_outbound always asks for approval; it can be set to ask or deny, not allow`, nothing saved. On Omnipus's own tools screen, Ask is also not storable (see "Omnipus itself", above): clear the entry instead.
- **A stored Deny keeps it off in every mode.** A global Deny, or a Deny for one agent, refuses that agent's call with no card, also in God Mode and also with Auto-approve on. To restore it after a Deny, set the global policy back to Ask (or clear it) **and** remove the agent's own Deny (for Omnipus: clear its entry); clearing the agent's entry alone leaves a global Deny in force.
- **If the setting changes while the card is open.** When you approve, the save runs against the setting the card showed. If the same connector's setting was changed in the meantime (for example saved in **Connectors**), the call is refused with `CONFLICT` and "This connection's settings changed after the card was shown; nothing was saved. Make the call again to see a new card with the current settings." This is the only way a check of the setting can refuse a call you approved. If the setting is unchanged, Discord ids that were checked before the card are not looked up again, so a Discord outage or a stopped connector after the card does not undo your approval.
- **Each decision is in the audit log.** The request, your decision (approved once, denied, cancelled or expired, with who decided) and the save or refusal that followed are recorded with the same approval and call identity and a fingerprint of the approved arguments. A call refused before any card is recorded too, with the outcome `refused_before_approval` and the reason. The request record shows the connector and its platform, the current and the new setting (`current_policy`, `new_policy`), how many entries are added and removed (`added_count`, `removed_count`) and the `revision` the card was built from. A save records, for each saved entry in order, whether it was `verified_before_approval` (a Discord id checked before the card), `verified_at_save` (a Discord id checked while saving, for a change made without a card) or `not_required` (no check needed). The list of people and groups itself is never written to the audit log. If the current settings cannot be read to build the card, the call is refused before any card with "could not save; nothing was changed" (recorded as `preview_failed`).

A refused save changes nothing and names the reason with a code, for example `CONFLICT` (the connector changed since the agent read it or since the card was shown, or its saved and running settings differ), `INVALID_TARGETS` (an entry is not a valid id, or more than 20 people and groups were listed), `PLATFORM_CANNOT_START` (the connector cannot start messages), `CONNECT_FIRST` (adding a Discord id needs the connector running) or `LOOKUP_UNAVAILABLE` (Discord could not be reached to check an id). If the list was saved and is in force but other settings of the connector could not be refreshed, the result says `saved` and carries a warning that starts `Saved and in force for starting messages.`

## Tools from connected servers

A connected server adds tools Omnipus was not born with — a company wiki, a design app, a database. One server can add several tools.

To connect one:

1. Open **Skills & Tools** in the sidebar.
2. Go to the **External tools (MCP)** tab and click **Add service**.
3. Choose **A network address** (an https address, for hosted services) or **A local program** (a command that runs on your server). A local program first asks "This runs a program on your server", with **Use a network address instead** as the main button.
4. Save. The service appears as its own group on the tab, and every tool it has, now or later, starts at Ask unless a broader global rule already covers it.

Each service's group header has an on/off switch that acts at once, **Test** (checks whether the service answers and counts its tools; a service that is switched off stays off), **Edit** and **Remove**. Remove asks "Remove this service? Agents that use it lose its tools." first. Removing a service also removes its assignment and its saved permissions from every agent. Omnipus deletes its downloads too, unless a service with the same name has been added again, and its stored secrets, except those that your settings still use. If the message says that the server could not be disconnected or that something could not be deleted, select **Retry** in the message to finish. If you have added a service with the same name again, Retry changes nothing and that service stays. If the message offers no **Retry**, check the list, which is loaded again. If the list could not be loaded, select **Retry** above it first; until then, the services in it cannot be changed. Then select **Remove** again if the service is still there. After a restart, Omnipus no longer remembers what was left, and it can stay in the data folder. If you add it again, assign it to your agents and set its permissions again. If the message says that the server was removed but the running agents could not be refreshed, restart Omnipus before you add the service again. A service that cannot connect shows the reason inside its group, with **Retry** and **Edit**.

When you use **Test** or **Retry** on a local program, its group says it is starting and that the first download can take up to 2 minutes. The message stays visible if you close the group and disappears when the test ends.

While `gateway.dev_mode_bypass` is on, the **External tools (MCP)** tab disables **Add service**, the on/off switch, **Test**, **Edit**, **Remove**, and **Retry**. The tab explains why and still lists services and their tools. The REST API also refuses direct requests to add, edit, delete, or test an MCP server, including turning one on or off. See [troubleshooting](troubleshooting.md#every-request-returns-401-unauthorized).

Server tools carry the server's name, so you can tell where a tool came from. In an agent's **Tools & Permissions** panel, they sit in their own group under that name. One Allow, Ask or Deny control covers every tool from that server. Existing global policies still apply: the stricter-wins rule is the same as for any other tool.

From a script, `GET /api/v1/mcp-servers` answers to the gateway's command-line token (sent as `Authorization: Bearer <token>`) as well as to a signed-in session; without either it answers 401. `PUT /api/v1/config` refuses a `tools.mcp` section that leaves out a service you have added, also one that is switched off, and then saves nothing: send all services along, or leave `mcp` out. To remove a service, use `DELETE /api/v1/mcp-servers/{id}`.

### Loaded tools stay with the conversation

When an agent loads a tool on demand, its definition stays advertised for that
session even after the discovery lifetime expires. Another session of the same
agent does not inherit that load. This keeps the request's tool list stable; it
does not send every allowed tool from the first turn.

Retention is not permission. A current Deny, removed server/tool assignment,
unregistered tool or disconnected server still removes access, including to a
tool loaded earlier. An unrelated configuration reload does not expire a valid
session load. A request that must offer only goal-setting tools can deliberately
narrow the list; the next ordinary request uses the session's loaded list again.

Under Auto-approve, a server tool set to Ask runs without a card only when its server labels it read-only or explicitly not destructive. A tool with no label asks. Most servers send no labels today, so most server tools still ask. Each server tool set to Ask shows its own **Auto: runs** or **Auto: asks** marker.

## Connected programs

A connected program (for example GitHub's `gh` or Fly's `fly`, set up under [Settings → Programs](settings.md#programs) and switched on per agent on the agent's page) gives the agent's own shell commands a saved login. Nothing changes in how the agent writes the command: it runs `gh pr list` or `git push` as usual, and the login is already there.

**What the command receives.** For a turn that may use programs (see below), every program switched on for that agent that has a saved token adds its token variables (for GitHub `GH_TOKEN` and `GITHUB_TOKEN`, for Fly `FLY_API_TOKEN`) to:

- every `bash` command, in the foreground and in the background, and in God Mode too;
- every `environment_setup` run.

A goal's machine check (`[check: …]`, see [goals](goals.md)) and the agent's next turn after the Judge's verdict follow the goal's saved origin, the same as the goal's other work. The token goes to that one command's program only. It is never written into a file, a command line or the gateway's own environment. Other tools (file tools, web tools, connected servers) do not receive it.

**Git logins.** For a program with a git site (GitHub: `github.com`), the command also gets git settings through environment variables only (`GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_n`, `GIT_CONFIG_VALUE_n`). They first clear any other credential helper for that site, then add one that only answers git's request for a login. It reads the token from the program's variable and ignores git's requests to save or erase a login, so your own git logins and credential stores are never changed. The `GIT_CONFIG_*` names are reserved for this: when the connected git login is added, any `GIT_CONFIG_*` value the command would otherwise have inherited is removed, and the result says so.

- Git 2.31 or later is required, because older versions do not read git settings from environment variables. Omnipus checks the git the command will actually run: the one named by its full path in the command, otherwise the first `git` on the command's search path. It runs `git --version` once as part of the same command and sandbox, and remembers the answer until that file changes. With an older git, the command still runs and gets the token variables but no git login, and the result says: "Connected git logins were not used: git &lt;version&gt; is too old. Update git to 2.31 or later." If no git is found, the git settings are added anyway; they do nothing until git exists.
- **Limit:** a script that calls a different git by its full path (for example a build script running `/opt/tools/bin/git push`) is not checked; only the program words visible in the command itself are. That git still sees the same environment settings, so it works if it is 2.31 or later, and an older one does not use the connected login.

**Network sites per mode.** Each program lists the sites it needs (GitHub: `github.com`, `api.github.com`, `uploads.github.com`, `codeload.github.com`, `objects.githubusercontent.com`, `raw.githubusercontent.com`). A part of the command (one step of a chain such as `gh pr list && curl …`) whose program is a switched-on program of that agent counts as a known need for those sites:

| Shell mode | What happens |
|---|---|
| Auto | The program's sites are allowed for this one run without asking. The rest of the command is checked for network access as before, so `curl` to another site still asks. Command rules that deny run first and still apply. |
| Ask | When you approve the command, the program's sites are allowed for that run without a second question. |
| God Mode | No site permission is added (there is no network check to pass). The token variables and git logins are still added. |

The site permission lasts for that one run; it never widens what the conversation's earlier approvals allow. The match uses the exact program name (the last part of the word, case-sensitive), after leading settings and common wrappers such as `env` or `timeout`; `/usr/local/bin/gh` matches `gh`, `GH` does not. A command the shell check cannot read word by word (for example one using `$(…)` or backticks, one with unbalanced quotes, or one continued onto the next line with a backslash at the end of a line) gets no automatic site permission, and its network access is checked as before.

**Scripts.** A script the command runs (`./deploy.sh`, `python3 sync.py`) inherits the same variables and git settings, so programs it starts can sign in. Only the command's own visible words decide the automatic site permission, though: a `gh` started from inside `deploy.sh` does not make the command a known need for GitHub's sites.

**When a program is not used.** The command still runs; only the program's login is left out, and the result carries one plain line saying why:

- The work came from a connection whose programs are off, from the web chat while programs are off for it, or from somewhere Omnipus could not confirm (see [connectors](connectors.md) and [Settings → Programs](settings.md#programs)).
- The credential store could not be opened: "Connected programs were not loaded for this command: the credential store is unavailable."
- Two sources set the same variable (two programs, or a program and one of the agent's private variables): neither value is set, and the result says "&lt;VAR&gt; was not set for this command: two sources set it. A person can fix this in Settings → Programs."
- Two programs supply a login for the same git site: no git login is added for that site, and the result names it.

**Commands the git check refuses.** Omnipus keeps its own protected git history of each workspace's files. To stop a command from pushing into that history or changing how it accepts a push, the shell check refuses some command lines that are harmless. It reads the whole command line as text, not word by word like the shell does, so it cannot tell which part belongs to which command:

- When the command line contains `push` or `send-pack`, any word starting with `--ex` is refused, even in another command. Example: `git push origin main; grep --exclude=x .` is refused because of `--exclude`.
- When the command line mentions git, any receive-side override is refused: `receive-pack`, a `--rece…` option, a `receive.*` setting given with `-c` or `--config-env`, or the names `GIT_CONFIG_PARAMETERS`, `GIT_CONFIG_COUNT` or `GIT_CONFIG_KEY_…`. Example: `git log --grep=receive-pack` is refused.

The refusal names the word that caused it. Workaround: run the two commands as separate commands, for example `git push origin main` first and `grep --exclude=x .` next.

**Output.** The program's own messages and exit code reach the agent unchanged, except that program tokens are hidden in its output (see [security](security.md#how-program-tokens-are-hidden)). If a token is wrong or expired, the agent sees the program's own error, such as `HTTP 401: Bad credentials`.

## Background results

When background work finishes, its notification asks the agent in the originating conversation to continue. Omnipus retries that handoff, **not the tool or command itself**: up to three actual attempts while the caller's existing time window remains open. Each attempt has at most five seconds, with cancellable waits of one and then two seconds between attempts. A shorter caller deadline can end this earlier.

If the handoff still fails, or that caller deadline expires after an unsuccessful attempt, Omnipus tries to save an ordinary system line in that conversation and show it live to viewers allowed to see that session. A saved line remains in history after reopening or reloading the chat. For an actual finished tool, it says **Tool &lt;name&gt; [&lt;short reference&gt;] finished, but the agent was not woken by this notification.** An unsafe tool name becomes **background tool**; the reference is a short digest of the actual tool-call ID, not a new job ID. Other producers use fixed wording such as **This plan update notification did not wake the agent.** That wording does not rule out a separate direct-dispatch fallback.

The notification failure is not proof that work or output was lost, that a tool succeeded, or that it is safe to rerun the command. A direct tool message may already have arrived. Intentional cancellation stops remaining retries and suppresses this new delivery warning; a background tool's natural completion is not itself an intentional cancellation.

Where the original chat platform and its canonical session are safely identified as a user conversation, Omnipus also makes one nonblocking, best-effort warning enqueue to **that original conversation only**, not another chat or account belonging to the same agent. Web chat uses its live/history path instead. Internal tasks, verifier work, steered helpers and unknown origins receive no external copy through this path. There is no network-delivery guarantee or separate outbound retry queue. A full or closed outbound queue can reject the warning even when its history row was saved; a storage error can prevent the history row too. These failures do not turn the original handoff into a successful wake. See [troubleshooting](troubleshooting.md#a-background-result-says-the-agent-was-not-woken).

## What a change tool reports

When Omnipus (or any agent allowed to) changes something through a tool — an agent, a workspace, a skill, a provider, a connected server or a channel — the result says plainly how far the change got. It is one of four outcomes:

| Outcome | What it means |
|---|---|
| `working` | Saved, and the tool's own check passed |
| `saved but not working` | Saved, but the check failed or could not run; `reason` says why |
| `partly saved` | Some parts are saved and others are not; `missing_parts` lists what is missing and `reason` says why |
| `failed: nothing saved` | Nothing changed — used only when the tool knows no part was written |

Next to the outcome, `check_scope` says what the check actually proved and `not_tested` lists what it did not prove. For example, after a provider is configured, `working` means the saved endpoint answered a request for its model list with the saved key; `not_tested` then names model execution, quota and tool support. A channel change is saved at once but connects or disconnects only on the next configuration reload, so it reports `saved but not working` with that reason. `environment_setup` gives its outcome when the installation finishes: an exit code of 0 is `working` — the command succeeded, but whether the installed program works inside the agent's sandbox is listed under `not_tested` — and any other ending is `partly saved`, because the installer may already have changed files. Omnipus only reports a part as done when the tool's outcome for that part says so.

When `update_agent` changes the model, provider, fallbacks or reasoning effort, it reads the saved agent back and returns its `model_chain`. If that check fails, or the agent or the provider settings changed in between ("verification incomplete"), the outcome is `partly saved` and `missing_parts` names the read-back: the change itself is saved at the reported `revision`.

### When a shared setting changed in the meantime

Providers, connected servers and channels are shared by the whole installation, and both you (in Settings) and an agent can change them. The tools that list them return a `revision` for each entry (for channels, each connection — such as `telegram.eu` — has its own) — a short code that changes whenever the entry's settings change (it never contains a key or password). A missing entry has the revision `absent`. The tools that change these entries — `configure_provider`, `add_mcp_server`, `remove_mcp_server`, `enable_channel`, `configure_channel`, `connect_channel` and `disable_channel` — must send the revision they planned against (`expected_revision`); for `set_channel_outbound` it is optional, because that tool reads the current setting itself before its approval card. If the entry changed since, for example because you saved it in Settings while Omnipus was preparing its summary, the change is refused with `CONFLICT`, nothing is saved, and Omnipus re-reads the entry and asks you again. A tool change and a Settings save of these entries never run at the same time: they take turns.

## Settings that set_config cannot change

`set_config` changes ordinary settings in `config.json`. It cannot change the installation-wide values in **Settings → Limits**, or how long data is kept, which is in **Settings → Data & retention**. A request to change them from a chat is refused by `set_config`. You may still see the tool's normal approval card first, but approving it does not let one of these changes through:

| What you want to change | Where to change it | What `set_config` answers |
|---|---|---|
| **Max tool calls per turn** (`agents.defaults.max_tool_iterations`) | **Settings → Limits → Agents and goals** | Refuses and names Settings as the place, with the per-agent route below. The refusal text still says "Settings → Performance", the old name of that section |
| **Tool loading** (`tools.manifest.compressed`) | **Settings → Limits → Agents and goals** | Refuses and names Settings → Limits |
| Other Limits values: context and tool-result sizes, **Model overrides** (`context.*`), agents at once (`performance.*`), goal timers (`planning.*`) | **Settings → Limits** | Refuses with "only known sections may be set via this tool"; it does not name a place |
| Chat history and memory retention (`storage.retention.*`) | **Settings → Data & retention** | Refuses with the same "only known sections" message |

In **Settings → Limits**, values in the **Agents and goals** group ask for your password with a local account, or for a confirmation when you sign in through omnipus.ai. The **Context and tool results** and **Model overrides** groups, and **Data & retention**, save with **Save changes** and no password.

Limits for one agent are different: an agent can still lower one agent's own tool-call limit, or set its own context window, with `update_agent` (`max_tool_iterations`, `context_window_override`). See [agents](agents.md#how-to-lower-one-agents-tool-call-limit).

## Limits and things to watch

- **Built-in agents keep their identity, but their tool access is editable.** The ordinary built-in agents keep their identity and base instructions, but their supported tool policies, connector assignments and skills are editable. Judge and Plan Supervisor retain fixed capability surfaces. Open a built-in agent's Tools tab to tighten its access; creating a custom agent is not required for that change — see [agents](agents.md).
- **Policies do not reach external runners.** An agent on an external command-line tool manages its own tool access; Omnipus settings have no effect.
- **Task and plan runs ask only when someone can answer.** Auto-approve, an operator `command_rules` rule or a running time allowance for that agent run a call there exactly as in a chat. A call that would need a person, such as `delete_task` or a file write outside the workspace, goes to whoever started the run, and every helper the run starts follows the same rule. A run you started (**Start Task**, **Create & Run now**, the Calendar's **Run now**, playing or approving a plan) asks in its own conversation. A run an agent started with `run_task` or `execute_plan` from a chat with you asks in that chat. Where nobody can be asked — a Calendar trigger, the queue, an auto-advance, an agent start with no chat behind it, recurring schedules and heartbeats — the call is refused straight away and the task's conversation shows "Not run: needs approval, and nobody can be asked in this run." — never an approval card, even if you are watching or write into the task's conversation. An unattended call must either clear Auto-approve, match a rule or a running time allowance, or have an effective Allow policy. Setting one agent to Allow cannot override a global Ask or Deny. If a required tool still resolves to Ask, review both policy layers. Changing the global ceiling affects every agent; use per-agent restrictions to retain tighter access elsewhere. See [security](security.md#task-plan-scheduled-and-other-unattended-runs).
- **The shell can touch files directly.** Denying `write_file` does not stop an agent with `bash` from changing files with a command. To block file access, deny `bash`.
- **Denying `read_file` alone does not stop reading.** `grep` returns the matching lines of any file it can reach, whatever `read_file` is set to. To keep a custom agent from reading files, deny `read_file`, `grep` and `bash` for it.
- **Auto-approve no longer needs a kernel sandbox (changed 2026-09-24).** On Windows, or with the process sandbox not set to Enforce, Auto-approve still runs — the composer **Auto** button stays pressed, and its tooltip adds the no-sandbox caution. There is no separate badge. Every tool except the shell behaves exactly the same either way. For the shell, without a kernel sandbox Omnipus has no operating-system check behind its own text-based one, so *(changed again 2026-09-24)* shell commands ask first, except a read-only command (listing files, printing a file's contents, `git status`/`log`/`diff`/`show`, and similar) or one an operator's `command_rules` allow rule explicitly covers — even one that only touches files inside the workspace. A deliberately disguised command can still slip past the read-only check either way. See [security](security.md#auto-approve-and-the-kernel-sandbox) for the concrete risk and how to avoid it.
- **Programs can be run by their full path (changed 2026-11-21).** The shell's path guard no longer refuses a command such as `/usr/local/bin/gh auth status` just because the program lives outside the workspace. The guard finds the real program after leading settings such as `GH_CONFIG_DIR=… gh …` and after common wrappers such as `env`, `timeout`, `nohup`, `time` and `sudo`. It steps over only wrapper options it knows exactly (for example `env -i`, `env -u NAME`, `timeout -s TERM 5`, `nice -n 10`, `sudo -u root`). Any other option — `env -S` (whose value is itself a command), a shortened long option such as `env --split-s=…`, or several short options written together such as `time -ao file` — makes the guard stop guessing: the words after it are checked as ordinary arguments, so `env -S touch /tmp/x` stays refused just as `touch /tmp/x` is, and `nice -n10 /full/path/prog` is refused although `nice -n 10 /full/path/prog` runs. A redirection target is never taken for a program: output-redirection targets (`>`, `>>`, `>|`, `&>` and similar) are checked as writes, while an input redirection (`<`) is a read. Two limits keep the guard conservative. In a command continued onto the next line with a backslash at the end of a line, a program named by its full path is checked as an ordinary argument, as before this change — write it on one line to run it. On Windows the guard reads a drive path only up to its first backslash, so only a program directly in a drive's top folder (such as `D:\gh.exe`) counts as the program; a deeper path such as `C:\Program Files\GitHub CLI\gh.exe` is still refused — run it by name instead. Quoted braces, as in `gh api user --jq '{login:.login}'`, do not stop the program from running; unquoted shell braces in or glued to the program word (`{/a,/b}`, `/usr/bin/tee{,}`) keep the existing refusal. Everything else in the command is still checked: a setting's value (`GH_CONFIG_DIR=/tmp/x`), the program's arguments, a wrapper's own options and output redirections that point outside the workspace and mounted folders are still refused unless the guard can prove they are only read — the same rules that apply when the program is run by name. Omnipus's protected files and other agents' and workspaces' folders stay refused even as a program. One difference to know: by name, the shell picks the first match on the agent's search path, which can be a copy installed in the workspace or the shared runtimes; by full path, exactly the named file runs. Passing the guard only means this command-text check did not refuse the command; it does not mean the program started. Whether the program exists, whether the operating system and the process sandbox let it run (the **Confined** filesystem model only runs programs from listed locations), approvals, sign-in and network access are separate checks. When the program does run, its own error messages (for example "not logged in") and exit code reach the agent unchanged.
- **Quoted routes in script text are no longer refused (changed 2026-10-29).** The shell's path guard reads the command text. It used to refuse ordinary script text such as `python3 -c "print('/api/v1/users')"`, because the quoted route looks like a path outside the working folder. A quoted value like that is now accepted when it stands on its own inside one pair of quotes (for example after `(`, `,`, `=` or `:` and before `)`, `,` or `}`), no unquoted `{` or `}` appears in the command or in a nested shell script the guard can read (shell brace expansion such as `{'/tm',}p` could join it into a real path; braces inside quoted non-shell script text, such as a Python dictionary, are fine; when the guard cannot tell where a nested shell's script is — for example a shell option it does not recognise before `-c` such as `bash -o pipefail -c …` or `bash --rcfile f -c …`, a script piped or redirected into a shell (also when the redirection touches the name, as in `bash<in.txt`), or a shell told to read its script from standard input such as `bash -s arg` — the exception is not given; nor is it given when a backslash at the end of a line, outside quotes, continues the command onto the next line, because the shell joins the two lines before it reads the words, so `ba\` followed by a line break and `sh` is the word `bash`), contains no `* ? [ ] { } % $` `` ` `` `~ \`, and its top folder (`/api`) does not exist and cannot be created by the account running Omnipus. A here-document keeps this exception in exactly one form: the whole command is one plain program name (letters, digits and underscores only, so `python3.12` does not qualify) that is not a recognised shell name or `eval`, optionally one space and a single `-` (the usual way to tell a program to read its script from standard input), one space, `<<'MARKER'` with a marker of letters, digits and underscores, the text, and then the marker alone on the last line, as in `python3 <<'PY'` or `python3 - <<'PY'`. The first line equal to the marker must be the last line, so nothing can follow it. Inside that form the text is data, so braces, `<<` or a backslash at the end of a line there do not matter. Any other `<<` loses the exception, even inside quotes or a comment: an unquoted or double-quoted marker, `<<-`, a `<<<` here-string, a program with any other argument, or more than one `-`, such as `python3 -I <<'PY'`, `python3 - - <<'PY'` or `env bash <<'PY'`, a recognised shell such as `bash <<'PY'` or `BASH <<'PY'`, a Windows-style line ending on the first line, or anything after the closing line. Those commands get the guard's normal decision, so they are refused only if they hold something the guard would refuse anyway. The guard knows shells by name only: `sh`, `bash`, `zsh`, `dash`, `ksh`, `mksh`, `ash` and `fish`, plus `eval`, in any letter case, because a case-insensitive filesystem such as the macOS default runs bash for `BASH` too. These limits remain: a renamed or versioned shell, such as `bash5`, is not recognised — its `-c` script is not read, and it counts as a plain program, so `bash5 <<'PY'` keeps the exception — and the form only means the shell that starts the program treats the text as data; a program that passes its input on to a shell is not followed. Everything else keeps the guard's existing decisions: `../` anywhere in the command, joined or formatted pieces (`'/tm' 'p/x'`, `'/tm' + 'p/x'`, `f'{base}/api'`, `'/%s' % x`, `'/{}'.format(x)`), and globs. The exception is off on Windows, and whenever the account running Omnipus can write the filesystem root — normally the case when it runs as root, although a read-only root still allows it. Workaround for script text the guard cannot judge: write the script inside the workspace with `write_file`, then run the saved file with `python3 script.py`. This avoids only the false refusal; it does not grant access to files outside the workspace.
- **Email tools need a mailbox.** They are registered for every agent, so you can set permissions before any mailbox exists. A call is refused unless that agent has an enabled mailbox for the current workspace, configured on the [Connectors](connectors.md) screen — one mailbox per agent and workspace.
- **Web search works without setup**, on a default provider that needs no key. To use another provider, open **Skills & Tools → Omnipus tools → Web & Search → Settings** and add its key there. Searching Settings for "web search" points you there.

## Related pages

- [agents](agents.md) — the built-in roster and how to create your own agents.
- [skills](skills.md) — the other half of the Skills & Tools screen: reusable playbooks agents pick up.
- [connectors](connectors.md) — where email mailboxes and chat connectors are configured.
- [settings](settings.md) — the Settings screen. Tool permissions, skill trust and web search are set on Skills & Tools, not in Settings.
- [security](security.md) — the sandbox that contains what tools are allowed to do.
- [browser](browser.md) — the browser tools and the live browser panel.
- [built-in tool catalog](reference/built-in-tools.md) — the generated list of every built-in tool in this release.
