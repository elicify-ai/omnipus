# Security for users

Omnipus can run tools, shell commands, and programs on your machine. You control that access through permissions, the sandbox, encrypted credentials, and an audit log.

## What it is

Security in Omnipus uses several protections together. Tool policies decide whether an agent can call a tool. The sandbox limits what started programs can reach. The credential vault encrypts saved secrets. The audit log records security events, policy decisions, and tool executions.

Secret filtering adds another layer. It replaces registered credential values before selected content reaches a model. This filtering is best-effort and can be switched off. It does not make pasted or unregistered secrets safe.

## When you would use it

Review security settings before agents handle private files or content from outside. Set stricter tool policies for actions that could change data, spend money, or contact another service.

Use the credential vault when you add an application programming interface key, connector token, or another secret. Review the audit log when you need to understand an allowed, denied, or failed action.

## How to control agent access

Two separate things decide whether an agent's tool call runs:

1. **The tool's policy: Allow, Ask or Deny.** This is set per tool. Allow runs without asking, Ask stops and waits for you, and Deny means the agent cannot use the tool at all.
2. **Auto-approve.** This is an on/off switch on top of Ask. It never changes a tool set to Allow or Deny. For a tool set to Ask, it lets Omnipus skip the prompt for calls it can judge safe, and still ask for the rest.

For example: `write_file` is set to Ask. With Auto-approve off, every file write shows an approval card. With Auto-approve on, a write to a file inside the workspace runs without a card, and a write to your Desktop still asks.

### Set tool policies

The installation-wide tool-permission editor and the unverified-skill trust control are temporarily unavailable in the web app until the Skills & Tools update lands. Neither is in the new Settings, and Skills & Tools has no replacement controls yet. Existing configured values still apply.

To tighten one agent, open that agent's **Tools & Permissions** panel. This does not change the installation-wide ceiling: an agent's setting can only be stricter, never looser. See [tools](tools.md) for how the two combine.

For scripts, saving a global permission and applying it to running agents are separate steps. A saved-but-not-applied response from `PATCH /api/v1/security/permissions` means running agents may still use the previous permissions. See [Replacing tool policies through the API](tools.md#replacing-tool-policies-through-the-api) for the response and recovery steps. There is no global-policy auto-save indicator in the current web app.

On a new installation the shell tool, `bash`, is set to **Ask**.

On a new installation `install_skill` is also set to **Ask**: you approve each skill install, and the card keeps appearing even with Auto-approve on (see the always-ask list below). An installation that already saved `install_skill` as Allow keeps that setting. The temporary absence of the installation-wide editor does not reset it.

### Turn Auto-approve on or off

Auto-approve can be set in two places. On a new installation it is **on** globally.

| Where | What it does | Example |
|---|---|---|
| **Settings → Protection → Auto-approve** | The default for every agent and chat. It carries a **Password** badge: a change waits for **Save changes**, which asks you to re-type your password once (with the prompt-injection Defense level and the rate limits, if you changed them too; those two need no password of their own). When you sign in through omnipus.ai, it asks for a confirmation instead of the password. Turning God Mode on or off does not save it. | You turn it off. Every tool set to Ask now prompts every time, in every chat. |
| The **Auto** switch next to the message box in a chat | Turns Auto-approve on or off for that chat. You can flip it before typing anything — a brand-new chat has no conversation yet, so the switch records your choice and applies it from your very first message, before any tool call in that first turn runs. In a chat that is already running, a flip applies from the agent's very next tool call, not just your next typed message — even mid-turn, while the agent is still working. A prompt that is already open when you flip the switch is not resolved for you; it has already asked, and stays open until you answer it. Switching it **off** for a chat is kept: the chat is still off after Omnipus restarts. Switching it **on** for a chat lasts only until Omnipus restarts or the chat closes after 30 minutes without a message; the chat then follows the global default again. Deleting the chat removes its setting. If a chat's main settings file (`meta.json`) cannot be read when Omnipus starts, Omnipus refuses to start and names that chat. Other damaged files of a chat do not stop the start: that chat is logged as an error and left out, and its kept OFF may then not be restored. | Auto-approve is off globally, but you are watching this chat closely. You switch it on before typing your first message, and that first message already runs under it. In a chat that is already going, you switch it on mid-turn and the agent's next tool call already runs under it. |

In **Settings → Protection**, the Auto-approve switch carries this description:

> Tools set to “Ask” run without a prompt when it's safe: reading, listing and searching run anywhere except Omnipus's protected files, and writing runs without a prompt only inside your workspace and the folders mounted into it. Each chat can still turn it off with its Auto button.

Below the switch, **Always asks when set to Ask** is a collapsed list — click it to expand. It groups the fixed list of tools that keep asking whenever they're set to Ask, even with Auto-approve on:

> Sending email · Deleting tasks, agents or workspaces · Installing skills, setting up an environment or publishing a web preview · Changing or testing settings, providers, channels, agents or skills · Running diagnostics · Adding or removing connected (MCP) servers, and MCP tools not marked safe · Mounting a folder, or files outside your workspace

The note underneath says:

> Without a kernel sandbox (for example on Windows), shell commands ask first, except read-only ones and commands an operator rule allows.
<!-- verify-ui-string -->

That is a summary. The full list of tools that still ask, one row per tool, is under "What Auto-approve runs and what still asks" below.

The chat switch is the one place that can turn Auto-approve **on** when the global default has it off, because you are present in that conversation. When the chat's agent hands work to another agent (a delegate), the delegate follows the chat's switch exactly as the agent you are talking to does: if Auto-approve is on for the chat, the delegate's Ask tools run under it too.

**Exception: external command-line workers.** A worker that runs on Claude Code, Codex or OpenCode does not use Omnipus's tool approval dialog at all. Omnipus automatically approves the permission requests the external tool reports, so turning Auto-approve off is not a way to make an external worker ask you before each action. Omnipus Allow/Ask/Deny rules govern Omnipus tools only and do not reach inside the external tool. Treat delegating to an external command-line worker as its own trust decision.

**What a person keeps control of for external workers.**

- **The program and its standard parameters are person-only.** They are set in **Settings → Third-party agents** (see [settings](settings.md#third-party-agents)). An agent that sends a `cli_path` is refused, and a worker's kind and command-line tool cannot change after it is created.
- **Environment values are always masked.** A worker's stored environment values are shown as `••••••` when they are read back, in the web app or through `get_agent`.
- **In Settings, standard parameters are shown in clear, and the argument filter does not touch them, with one exception.** A model option (`--model`, or `-m` for Codex and opencode) is dropped when Omnipus passes the worker's own model, and the command preview and the audit name it. Everything else is passed to the tool exactly as typed, so keys and passwords belong in the worker's masked environment, never in the standard parameters.
- **Agents can read these settings, not change them.** An agent that may use `get_agent` can read a worker's saved program, flags and standard parameters, and whether a run would start. Put keys and passwords in the environment values: those are never shown. Only a person can change the program and the standard parameters. An agent that may use `update_agent` can change a worker's own flags and environment values, but the stored environment values are never shown to it.
- **Reading another agent.** Any agent that may call `get_agent` can read any agent's full definition, including its instructions. By default, that is every agent that runs on Omnipus itself. What an agent reads is normally kept in its saved chat and sent to the model provider it uses. Provider keys, connected-server credentials and program sign-ins are never part of it. Text that people write, such as the description and the instructions, comes back exactly as stored: Omnipus cannot recognise a password in ordinary text, so never write one there. In a chat, secrets that Omnipus itself stores are normally masked, but it cannot recognise any other password.

### Third-party agent programs and parameters

The program each external tool runs, and the standard parameters added to every run, are set only by a signed-in person under **Settings → Third-party agents** (see [settings](settings.md#third-party-agents)). Agents have no tool, setting or other route that changes them. A program inside a folder agents can write to is refused when you save it and again before every run. Those folders are the Omnipus data folder, every agent's working folder, every workspace folder, every host folder mounted into a workspace, and any extra folder the sandbox lets agents write. The list also includes the operating system's temporary folder when it is absolute and is not the shared `/tmp` or `/private/tmp`, together with its resolved spelling. On macOS this is normally the folder named by `TMPDIR`; Windows uses its own temporary-folder selection. Shared temporary folders are not added automatically by this rule, but locations there are still checked when another configured root covers them. This reflects the normal enforcing per-turn sandbox policy, which removes the blanket shared-temp write grant. It is not a promise of protection in God Mode or without an enforcing sandbox. If that list cannot be read in full, for example because a workspace's list of mounted folders is unreadable, Omnipus cannot check the location, so every program is refused until the list can be read again; the server log names the cause. Omnipus does not check who owns the program or who else may change it, so keep it somewhere only trusted users can write.

The standard parameters may hold **any** parameter the tool accepts; Omnipus does not filter them, apart from the model option above, and shows no warning. **Omnipus does not sandbox external command-line tools**: they start in their working folder with a reduced environment and their web traffic routed through Omnipus's egress proxy, but no Omnipus file confinement applies to them, and a working folder is not a boundary. Claude Code already runs with its own permission prompts turned off. A Codex parameter such as `--dangerously-bypass-approvals-and-sandbox` also turns off Codex's own sandbox where it is on, and Codex can then read and write anything the user account running Omnipus can. Add such a parameter only if you accept that.

**External workers that work in an isolated copy.** An agent can give a helper its own isolated copy of a project repository to work in. For Claude Code and OpenCode this changes nothing about confinement: Omnipus gives them no sandbox of their own for each helper, the same as today, so the copy is the folder they start in, not a boundary. Codex keeps its own sandbox on macOS and Windows, and on Linux unless the Omnipus sandbox is actually enforcing. For a run with a copy, Omnipus then opens exactly one more folder for writing, the copy's own git data (its `.git` folder), so the helper can commit in its copy. The project it was copied from is not opened, and the writable folders you set in your own Codex configuration stay as they are. **On Linux while the Omnipus sandbox is enforcing, Omnipus starts Codex without its own sandbox,** because the two don't work together. The helper can then read and change any file the account running Omnipus can, including the project it was copied from. The copy is then the folder it starts in, not a boundary, as with Claude Code and OpenCode.

Every external-worker run writes one audit entry with the program, the flags the safety filter dropped from the agent's own flags, and the standard parameters. While the setting `tools.filter_sensitive_data` is on, which is the default, the audit copy of the parameters passes through the sensitive-data filter: any value Omnipus holds as a secret is replaced by `[FILTERED]`. The same applies to the reason given for a parameter the filter would drop, and to the old and new value recorded when you change the parameters in Settings. Turning `tools.filter_sensitive_data` off means these audit entries hold the parameters as typed, apart from the credential formats the audit log always redacts (see [audit log redaction](operations/security-considerations.md#audit-log-redaction)). Either way, the tool receives what you typed. The filter only knows secrets Omnipus already holds, so a key that exists only in the parameters stays readable in the audit log. If Omnipus has no configuration to read when it writes the entry, the entry says the text was not recorded instead of holding clear text. A run that uses standard parameters also carries the note "person preset used; flag filter bypassed for preset parameters", even when no parameter is one the filter would drop. When a standard parameter is one the filter would drop from an agent, the entry also says so and gives the reason. **Send a test message** on a worker's **Runtime** tab is a real run too: its audit entry holds the standard parameters under the same filter rule, with the same note.

### Auto-approve and the kernel sandbox

**Auto-approve does not need a kernel sandbox to work.** A kernel sandbox is protection enforced by the operating system itself: Landlock on Linux, Seatbelt on macOS, with the Process Sandbox set to **Enforce**. Auto-approve also works on Windows, which has no Omnipus kernel sandbox, and when the sandbox is unavailable or set to Permissive or Off. Without an enforcing kernel sandbox, shell commands face the stricter approval checks below.

**What Auto-approve does, with and without a kernel sandbox:**

- **Every tool except the shell (`bash`)** is unaffected by whether a kernel sandbox is active. An application-level check inside Omnipus keeps `write_file`, `edit_file` and the other writing tools inside your workspace (see "What Auto-approve runs and what still asks" below), and that check runs the same way with or without a kernel sandbox.
- **The shell (`bash`) is different.** With a kernel sandbox active (Linux or macOS, Process Sandbox set to Enforce), a shell command that tries to reach outside the workspace or the network is caught two ways: Omnipus checks the command's text before running it, **and** the operating system itself blocks anything that check missed. Without a kernel sandbox — on Windows, or with the Process Sandbox set to Permissive or Off — only the first, text-based check exists, so Omnipus is stricter about what it will run without asking: a command runs without a prompt only if it is one of a short list of commands that can only read (listing files, printing a file's contents, `git status`/`log`/`diff`/`show`, and a few more — see the list under "What Auto-approve runs and what still asks" below), or an operator has explicitly written a rule allowing it. Every other shell command asks first, even one that only touches files already inside your workspace — the approval card explains why: *"No kernel sandbox is enforcing, so shell commands that could change files or reach the network ask first."*
<!-- verify-ui-string -->
  - **Concrete risk this still leaves open:** a command that has been deliberately disguised so its text does not look like what it actually does — for example, splitting a program name across quotes, or using shell substitution to build the real command at run time — can slip past a text-based check, INCLUDING the read-only allowlist above (which only recognizes a command by its literal, un-disguised name). With a kernel sandbox, the operating system still blocks it regardless of how the text was disguised. Without one, asking first for every non-read-only command is the remaining protection — there is no second, operating-system-level check behind it, and an unattended/scheduled run has nobody to answer, so it refuses rather than guessing.

This is a deliberate, founder-approved trade: Auto-approve being usable everywhere, in exchange for asking more often on a machine with no kernel sandbox. If that trade does not suit a given agent or workspace, keep the Process Sandbox set to **Enforce** where your platform supports it, or turn Auto-approve off for that agent.

### What the composer shows

There is no mode badge in the chat header. The composer has one labelled **Auto** button. The word stays visible. Off is plain text. On is the same word, pressed.

| What you see | Meaning |
|---|---|
| **Auto** pressed and greyed out, with the God Mode tooltip | God Mode is on. The button cannot be changed. Every tool runs without asking, except `set_channel_outbound`, which always asks, a tool that an agent itself sets to Ask, which still asks, and a tool that an agent has denied, which stays denied. |
| **Auto** not pressed | Auto-approve is off for this chat. Every tool set to Ask prompts. |
| **Auto** pressed | Auto-approve is on. Safe calls run; the rest ask. |
| **Auto** pressed, tooltip adds the no-sandbox caution | Auto-approve is on, but there is no active kernel sandbox. Every other tool's safe calls still run as usual; the shell only auto-runs a read-only command or one an operator's rule explicitly allows — everything else asks first (see above). The caution is in that same tooltip, not a second label. |
<!-- verify-ui-string: composer Auto button tooltip, including the no-sandbox caution -->

### How a shell command ends

This applies to every shell command the agent waits for, in normal mode and in God Mode alike. Commands the agent starts in the background are not covered here.

| What happens | Result |
|---|---|
| You press **Stop**, or the command's time limit runs out | The shell and the programs it started end within seconds. |
| The same, but a started program has detached itself from the command (for example with `setsid`, or a service that moves itself to the background) | That program can keep running. On Windows, any started program can keep running. |
| The command finishes while a program it started is still running and still connected to its output, for example `server & echo started` | The command returns after up to 5 seconds as finished. The started program is not stopped. Its output is no longer captured, and it may stop by itself when it next writes something. The agent is told so. |

### God Mode

God Mode is Omnipus's strongest override. It is one switch for the whole gateway, not a per-agent or per-chat setting — turning it on applies to every agent and every conversation at once. Change it under **Settings → Protection**, after Approvals, with the **Turn on God Mode…** / **Turn off God Mode…** control. It carries a **Password** badge and acts on its own: with a local account it asks for your password (when you sign in through omnipus.ai, a confirmation instead), it offers its own restart, and it is never part of a **Save changes**. Settings → Gateway no longer has a God Mode control; old links to it open Protection.

**In practice:** God Mode removes global tool-policy prompts, ordinary per-command resource hardening and Omnipus's shell network filtering. It does not remove stricter per-agent policies, operator deny rules, protected-path application checks or the configured shell workspace-path guard. Your account's operating-system permissions and external firewalls still apply. The programs those shell commands start — and the runs of `environment_setup` — receive your full gateway environment, including saved provider API keys and mailbox passwords. Use it only when you trust the agent with that wider access.

When an enforcing kernel sandbox is active, God Mode shell commands and `environment_setup` runs retain a **protected-file floor**: a minimal filesystem profile that denies internal files while widening the rest of their kernel filesystem and network access. No floor profile is installed when the Process Sandbox is **Off**, **Permissive** or degraded/unavailable. In those states the file tools and command-text checks still refuse protected paths, but a shell command that builds a path dynamically can evade the text check without a kernel boundary behind it.

#### Two switches, not one

| Switch | Question it answers | How it is set |
|---|---|---|
| **Available** | Can this installation use God Mode at all? | Starting the gateway with the `--allow-god-mode` flag, or your first-ever enable through this screen |
| **On** | Is it active right now? | The **Turn on God Mode…** / **Turn off God Mode…** button in **Settings → Protection** |

The first time you turn God Mode on through this screen, on an installation that was never started with `--allow-god-mode`, Omnipus saves that choice but needs a gateway restart before God Mode actually takes effect. The toggle shows "Authorized but not yet active — restart the gateway to activate god-mode," with a "Cancel authorization" link if you change your mind first, and Omnipus opens a dialog offering to restart right away or later. After that first restart — or on any installation already started with `--allow-god-mode` — switching God Mode on or off normally applies at once, with no restart, because the gateway reloads its running agents. If that reload fails, or does not confirm in time, the choice is saved but running agents can still work under the previous mode; the message on screen does not show this, and the gateway log records it ("reload after god_mode toggle failed" or "did not confirm within the poll window"). After turning God Mode off, check the log for those lines, and restart the gateway if one appears; do not assume God Mode has ended until then.

#### What changes

| Area | Under God Mode |
|---|---|
| Tool policies | Every tool's global (installation-wide) policy is treated as Allow — no prompt from that policy — for every tool except `set_channel_outbound`, which always asks for approval. A global Deny for that one tool stays in force. |
| Shell approval | God Mode removes the global shell approval requirement. A per-agent Ask can still require approval, and a per-agent Deny still blocks the tool. Operator deny rules and the surviving outside-workspace write guard also remain in force. |
| Kernel filesystem confinement | Widened for shell and environment-setup children. A protected-file floor remains on Linux and macOS only while an enforcing kernel sandbox is active; Off, Permissive and degraded/unavailable operation install no floor. Application path checks still apply. |
| Kernel network-port controls | Off for the shell's own commands: they can bind or connect to any port, not just an allowed list. |
| Outbound network filtering | The shell's commands are not filtered against the address block list that otherwise stops them reaching your internal network or cloud-metadata services. |
| Programs the shell starts | Commands run by `bash` (foreground or background) and the runs of the `environment_setup` tool receive your full gateway environment — including saved provider API keys and mailbox passwords — instead of the usual child allowlist. The three gateway boot values (master key, key file, web token) are still withheld. Accepted risk; see ["What child programs can see"](#what-child-programs-can-see). |
| Per-command process limits | The extra process-count and memory limits normally placed on a shell command (and the platform equivalents on macOS and Windows) are not applied. |
| After-run link check | Skipped. Normally, after each shell command, Omnipus looks for links the command left inside the workspace that point outside it, tells the agent, and writes the finding to the audit log. Under God Mode that check does not run. |
| Auto-approve | Switched off outright, everywhere — there is nothing left for it to add. |

#### What does not change

| Protection | Still applies under God Mode |
|---|---|
| Protected-path application checks | File tools and the shell command-text check still refuse protected internal paths. Kernel protection for foreground/background shell commands and environment-setup children requires an active enforcing sandbox, as described above. Approval cannot open a protected path; a general tool approval can appear before the path check runs. |
| An agent's own tool policy | A tool an agent has itself set to Ask still asks; one it has denied stays denied. An agent's own setting can only make a tool stricter than the global one, and God Mode does not remove that limit. |
| Operator deny rules | A `deny` command rule still refuses a matching command outright. |
| Stop and the time limit | They end a shell command and the programs it started, with the same exceptions as in normal mode. See ["How a shell command ends"](#how-a-shell-command-ends). |
| The shell's configured workspace-path guard | Still checks command text when enabled. A command naming an outside-workspace write can be refused even though God Mode widens kernel access. God Mode does not turn this guard off. |
| Other tools' own protected-path check | Generic file access through tools such as `read_file`, `write_file` and `grep` still refuses protected internal paths, independently of the kernel sandbox. A general tool approval may precede this check but cannot override its refusal. |
| The gateway boot values | The master-key and key-file variables and the web token are never passed to the programs your `bash` commands or `environment_setup` runs start — God Mode or not. |
| The syscall filter (Linux) | Installed once when the gateway starts and shared by every process it spawns afterward — there is no way to switch it off for one command, so it applies to a God-Mode shell command exactly as it does to any other. |
| Audit logging | God Mode does not turn audit logging off. A God-Mode call is recorded when audit logging is on (`sandbox.audit_log`) and its log is available; with audit logging off, no record is written. |
| The prompt-injection guard | Unaffected. |
| Rate limiting | Unaffected. |
| Connected-server (MCP) tool assignment | A tool from a server your agent is not assigned to is still hidden, God Mode or not. |
| The block on agents changing sandbox settings | An agent can never grant itself God Mode, or widen it, by editing its own configuration — see "Agents cannot change these rules," below. |

**A helper that works in its own isolated copy.** When an agent gives a helper its own isolated copy of a project repository, that helper's God Mode shell commands are meant to have free rein in that copy, not in the project. On Linux, while the kernel sandbox enforces, the protected-file floor opens the copy for reading and writing, so the helper can change files and commit there, and the project's own work folder, the copies of other helpers and Omnipus's internal files stay closed to it. This has not yet been confirmed on macOS. With the Process Sandbox **Off**, **Permissive** or unavailable, no floor is installed, so this limit does not apply.

God Mode is one flag for the whole gateway process, so a delegated or steered sub-agent inherits it automatically — there is no separate delegation setting. A scheduled or unattended run behaves the same way a live chat does: a tool call that would still ask, because that agent itself set it to Ask, has nobody present to answer it, so it is refused outright rather than left waiting on an approval card no one will see.

#### Turning it on or off

Changing God Mode is a separate action, never part of **Save changes**. With a local account it asks you to re-type your password; when you sign in through omnipus.ai, it asks for a confirmation instead. After that:

- Turning it on shows a warning-styled "God-mode enabled" message — or, on a boot not yet authorized, "God-mode authorized — restart the gateway to activate it."
- Turning it off shows "God-mode disabled."

While God Mode is on, the sidebar shows a small red "God Mode" pill next to the omnipus.ai wordmark — and when the sidebar is hidden, a small red dot sits at the left edge of the screen instead, just below the header bar (clear of the sidebar-open button, and above full-screen panels on phones). Clicking either indicator opens **Settings → Protection**, scrolled to and focused on the God Mode control, even if Settings is already open on another section. While God Mode is on, the button is **Turn off God Mode…**. The chat header does not repeat God Mode; the composer **Auto** button stays pressed and disabled while God Mode is on, and its tooltip says so. In every other state — off, still loading, unknown, fetch error, or development-mode bypass — neither indicator shows anything at all: there is no amber "God Mode ?" unknown variant.

The health summary in Settings → Protection also raises a high-severity "God-mode is armed" warning whenever it is switched on, or authorized and waiting for a restart. Turn it off with the **Turn off God Mode…** button in **Settings**, **Protection**, after Approvals.

In an agent's **Tools & Permissions** panel, each tool set to Ask carries a small marker showing what Auto-approve does with it:

| Marker | Meaning |
|---|---|
| **Auto: runs** | Runs without a prompt. |
| **Auto: runs inside workspace** | Runs without a prompt when its file is inside the workspace or a mounted folder; otherwise asks. |
| **Auto: asks** | Always asks. |

Tools set to Allow or Deny show no marker, because Auto-approve does not affect them. The shell tool, `bash`, shows no marker either, because it has its own checks (below). Tools from connected servers get a marker too, based on how their server labels them.

### What Auto-approve runs and what still asks

Auto-approve only matters for a tool set to **Ask**. Omnipus judges each call on its own, not the tool as a whole.

**Most tools run without a prompt.** That includes reading, listing and searching files (below), web search and opening web pages, the browser (clicking, typing, opening pages, screenshots, uploads, page scripts, website logins), memory and the knowledge base, tasks, plans and goals, handing work to another agent, and read-only listings of settings, agents and workspaces. For example, with Auto-approve on, Mia editing a knowledge-base note set to Ask does not show an approval card.

**Reading, listing and searching run anywhere outside Omnipus's protected files.** `read_file`, `list_directory` and `grep` run without a prompt inside the workspace, inside a mounted folder, and outside both. For example, `read_file` of `/etc/hosts` runs. What they can never reach is described under "What reading, searching and listing can reach" below.

**Writing and sending run only inside the workspace or a mounted folder.** `write_file`, `edit_file` and `append_file` run without a prompt when the path they touch is inside the agent's workspace or a folder you mounted into it. Anything outside asks. For example, `write_file` to `notes/plan.md` runs; `write_file` to your Desktop asks. The same rule applies to the file `send_file` sends. `create_image` is an exception: its starting pictures follow the reading rule above, so a picture outside the workspace goes to the image provider without a prompt (see [What is sent to the image provider](#what-is-sent-to-the-image-provider)). `browser_screenshot` saves its picture into the workspace under a name Omnipus picks, so it normally runs. Omnipus secret files, such as the master key, are never covered.

For reading, this matches the shell. Under Auto-approve, the shell command `cat /etc/hosts` runs, because the sandbox lets commands read outside the workspace, and `read_file` of `/etc/hosts` runs too. Only writing and sending keep the workspace rule above, apart from the starting pictures of `create_image`.

**Uploads follow their tool permission.** `browser_upload_file` can attach any file the agent may read, also one outside the workspace. On a new installation it is set to Ask; Auto-approve lets it run without a prompt. The website may receive the file as soon as it is chosen, before anything is sent. To stop an agent uploading, set its upload permission to Deny.

An agent's completed downloads go under `downloads` in its working folder, when it has one. A download never overwrites a file.

**Messages and files sent to chat channels go out with no prompt.** `send_message` runs under Auto-approve, and so does `send_file` for a file inside the workspace or a mounted folder. A message, or a file from the workspace, can leave the machine to Telegram, Slack or another connected channel without anyone approving it. If that is not acceptable for an agent, turn Auto-approve off, or set those two tools to Deny for that agent. Email is different: `send_email` and `reply` keep asking whenever they're set to Ask, even with Auto-approve on.

**These registered tools keep asking when their effective policy is Ask, even with Auto-approve on.** God Mode is a separate override: it removes global Ask, but a per-agent Ask or Deny still applies. The one exception is `set_channel_outbound`: it asks with a fresh card on every call, in God Mode too, and its approvals are never remembered (see [tools](tools.md#changing-who-a-connector-may-start-messages-to)).

| Group | Tools |
|---|---|
| Widening file access | `request_mount` |
| Installing and publishing | `install_skill`, `environment_setup`, `serve_web` |
| Email | `send_email`, `reply` |
| Deleting | `delete_task`, `delete_workspace`, `delete_agent` |
| Settings and diagnostics | `set_config`, `run_doctor` |
| Providers | `configure_provider`, `test_provider` |
| Channels | `enable_channel`, `disable_channel`, `configure_channel`, `connect_channel`, `set_channel_outbound`, `test_channel` |
| Connected servers | `add_mcp_server`, `remove_mcp_server` |
| Agents and workspaces | `create_agent`, `update_agent`, `set_agent_permissions`, `update_workspace` |
| Skills | `edit_skill`. A write into a skill folder with `write_file`, `edit_file` or `append_file` asks too, whenever `edit_skill` is Ask |

**Tools from connected servers (MCP) mostly still ask.** A connected server can label each of its tools. Under Auto-approve, a server tool runs only when its server labels it read-only or explicitly not destructive. Every other server tool asks, including one with no label at all. Most servers send no labels today, so in practice most server tools still ask. Omnipus trusts these labels because you chose to connect the server, and adding a server is on the always-ask list.

**The shell tool, `bash`, has its own checks.** Under Auto-approve, a command runs without a prompt when Omnipus's own checks (see "Auto-approve and the kernel sandbox" above) find nothing that needs asking about, and — where a kernel sandbox is active — the sandbox could also contain it. It still asks when the command:

- writes outside the workspace and its mounted folders. For example, `cp report.pdf /Users/you/Desktop/` asks; `cp report.pdf out/` runs;
- may need the network. For example, `curl https://example.com`, `git push` or `npm install` ask. Omnipus recognises this from the program (such as `git`, `curl`, `wget`, `ssh`, `npm`, `pip`, `docker`, `gh` and the main cloud command-line tools) or from a web address in the command. Because it goes by the program, even `git status` asks the first time in a chat;
- matches an `ask` command rule you wrote (see "Shell command rules" below).

Under Auto-approve, a shell pre-flight that identifies a protected internal path, such as the master key, refuses it rather than offering a path grant. Other call paths can ask for general tool approval before checking the path; that approval still cannot open it. For the ordinary workspace-access prompts described above, **Approve Once** lets that one command through. **Allow for 1 hour**, **3 hours** or **1 day** on a file prompt opens that one path, for the access the command needed, to that agent until the time ends (see "What a time choice covers" below). Denying either prompt refuses the command; it never runs with less access instead.

**A network prompt names the address(es) it needs, and approving adds those.** When Omnipus can read the address from the command (for example the `https://example.com` in a `curl` command, or the `example.com` in `scp file.txt user@example.com:`), the card says *"Allows network access to: example.com"* and lists it. **Approve Once** adds that address for this one command, until the command ends or is stopped (also a background command, by its time limit or a chat stop). From then on, this approval no longer lets new requests through; a connection that is already open stays until it ends. **Allow for** a time lets that agent's shell commands reach that address without asking again until the time ends — a *different* address still asks; it is not "network access in general." Approving adds permission for the address through Omnipus's proxy; it does not limit the command to exactly that address. The operator's permanent address list stays available through the proxy, and a program that connects without the proxy is limited only by the port rules below. When Omnipus cannot read an address from the command at all (for example `npm install`, which reaches whatever registry it is configured for), the card says so — *"no specific host could be identified from the command text"* — and approving only opens the usual web and name-lookup ports (80, 443, 53) to any address, because there is no specific address to restrict to.

Approving any network prompt also opens one more port: the port of Omnipus's own local proxy (see "How the proxy is used" below), so the command can actually reach that proxy. The kernel filters by port, not by address, so in principle the command could reach that one port number on another machine too; the operating system assigns that port when Omnipus starts, usually a random high number, so this adds practically nothing. In Ask mode, shell commands can reach the same local proxy port.
<!-- verify-ui-string -->

**A command Omnipus cannot read gets one card, not two.** Some commands hide what they touch behind a variable, for example `curl "$X" https://example.com` or `ls "$OMNIPUS_ENV_PREFIX"`. With Auto-approve on and a kernel sandbox enforcing, Omnipus used to ask twice for such a command, once for files and once for the network. Now one answer settles both:

- If the command may need the network and no running allowance already covers it, the card says that Omnipus could not read which files or network addresses the command uses. It lists any address it can see in the command text, and says plainly that variables, scripts or configuration can name others. It says what approving really allows, as the operating system actually enforces it:
  - **macOS:** the command can reach any address on ports 53, 80 and 443, plus Omnipus's local proxy port when one is running; the operating system limits ports, not addresses.
  - **Linux with kernel network rules (Landlock version 4 or newer):** the same, but only for TCP: the command can reach any address on TCP destination ports 53, 80 and 443 plus the proxy port, and UDP ports are not confined.
  - **Linux with older kernels (Landlock below version 4):** port limits are not enforced, so approving allows any port.

  On every system, the proxy's own address list still applies to traffic sent through it.
- **Approve Once** runs this command once and remembers nothing. **Allow for** a time remembers only the network access, for that agent in all its chats, until the time ends. It never remembers a file path, the command itself or a command start.
- If the network part needs no new approval, a file-only card asks about files. It shows its explanation in the banner, with no time choice and no **What approving does** box, and remembers nothing. If a running network allowance covers the command, the banner says until when the network is already allowed and that the click adds no network access; if no network need is found, it states the file rule instead. Omnipus treats unreadable command text conservatively, so a command whose program is not normally a network program can still get the combined card.
- Either way, file access applies to that one run only and is never added: approving an unreadable command creates no new file-path allowance, and the kernel sandbox and the protected-file rules still apply. If the pre-flight finds a protected internal path in the command text, it refuses the command without offering a card. A path built by a variable or a script may not be visible to that check; an enforcing kernel sandbox still applies when the program runs.

**How the proxy is used, briefly.** Outside God Mode, Omnipus points every shell command and every `environment_setup` run at its local proxy through the standard proxy environment settings, and their kernel sandbox lets them reach the proxy's port. A request sent through that proxy is checked against the operator's address list plus any allowance that applies to that run; approving a network prompt is what adds an address there. The proxy is not a compulsory route for every connection: a program that ignores the proxy settings is limited only by the port rules above. Setup downloads from PyPI through the proxy are refused while the package hosts are not on the operator's list. A time choice is kept in memory only, until its time ends or Omnipus restarts, and is never written to your `config.json` — that file's own `sandbox.egress_allow_list` field (a separate, permanent, operator-set list used by the proxy; it does not bypass tool permissions or shell approval) is untouched by an approval; the two lists are additive, not one replacing the other.

Auto-approve does not check what a command means. A command that deletes files inside your workspace, or stops a process, runs without a prompt, because it stays inside the sandbox. Use a `deny` or `ask` command rule for commands like that.

### What reading, searching and listing can reach

`read_file` (open one file), `list_directory` (list one folder) and `grep` (search many files by name and content) follow one rule. They reach any file your account can read, with these exceptions, which no tool policy or Auto-approve setting opens:

- **Omnipus's own files — everything in the Omnipus data directory** (by default `~/.omnipus`), except the short allow-list below. This is one rule, not a list of file names: a file the gateway creates there tomorrow is protected today. See "Omnipus's own files are protected from every agent," below.
- Other agents' own files and other workspaces.

Generic file tools retain the turn's authorized working area and these reading allowances inside the data directory:

| Part of the data directory | What agents may do |
|---|---|
| The agent's workspace work tree and folders you mounted into it | Read and write, as configured |
| The agent's own working files when the turn is rooted in its agent home | Read and write; definitions, memory, sessions and internal subfolders stay protected |
| The programs installed for the agent's own workspace, and its document cache (`toolchains/environment/local` and `cache/documents`; each workspace has its own folder there) | Read and run the programs; read and write the document cache. File tools can also change the programs; in the standard set-up `bash` cannot. An agent that works from its own folder cannot change them |
| Downloaded media and attachment staging | Read only |
| Uploaded files belonging to the acting chat or its root chat | Read only |
| The skill folders an agent may load (instructions, scripts, templates) | Read only. An agent whose `edit_skill` is not Deny can read every installed skill |

Omnipus's setup work can also reach other workspaces' work folders and their mounted folders, and it can read the programs installed for those workspaces with its file tools. In `bash` it can read and run them; in the standard set-up it cannot change them. While God Mode is on and the kernel sandbox is active, `bash` cannot open these programs at all; the file tools still can read them. That does not open workspace records, private memory, or other internal files. `read_file`, `list_directory` and `grep` can open the skill folders the agent may load, `SKILL.md` included. A skill the agent may not load stays hidden, and listing the skills folder itself is refused. Folders whose name starts with a dot, such as Omnipus's own working folders, are never reachable. See [Skill folders are protected by mode](#skill-folders-are-protected-by-mode).

These file-tool reading allowances do not grant listing the skills folder or writing to it. Writes into a skill follow the skill rules below. Shell children use a separate kernel allowance set: the uploaded-file and installed-skill-helper allowances above are not general shell grants. Managed runtime execution has its own read/execute-only allowances when a kernel policy is active.

Internal state — sessions and transcripts, tasks and plans, memory, agent definitions (`SOUL.md` and friends), skill instructions, audit logs, gateway state, credentials, the master key and `config.json` — stays protected from generic file tools and is hidden from their search results. Shell commands use the command-text check and, when enforcing, the kernel restrictions described below. Use Omnipus's dedicated tools to access managed state.

Prompt sources are separate from these file protections. In native turns, an agent's own folder contributes no instructions from `AGENT.md`, `AGENTS.md` or `IDENTITY.md`. Its `SOUL.md` and the global `USER.md` still load. Workspace **Project Instructions** (the workspace's `AGENT.md`) and mounted projects' root `CLAUDE.md` or `AGENTS.md` continue to apply to native turns; `CLAUDE.md` wins when both project files exist. Omnipus does not automatically add the global user profile to external command-line workers' input.

A refusal carrying `protected_internal_file` is displayed as **Protected Omnipus file — refused**, explaining that approval cannot open it. Filesystem-policy denials and the shell's protected-operand guard can produce this marker. Other checks can return a different refusal first: agent-definition files can direct the agent to the metadata tools, and some shell pre-flights return an ordinary secret-set error. Read that refusal's reason; approval does not make the protected path accessible.

**Two accepted risks and one boundary are worth knowing:**

- **An operator's direct sandbox grant or a mount created outside Omnipus's checks can reopen an internal folder.** A `sandbox.allowed_paths` entry, or a mount added outside the normal mount checks, aimed **directly at an internal folder** reopens that folder in the kernel sandbox. This is an accepted configuration risk, not a grant an agent can create: `request_mount` refuses internal folders outright, even if you approve the request. `tools.allow_read_paths` and `tools.allow_write_paths` do **not** override protection for named internal files; file tools still refuse them. Aim sandbox grants and manually added mounts at work folders, not internal folders. Omnipus's own runtime and document access permissions are not covered by this accepted risk: a runtime grant cannot reopen protected files merely by naming a parent folder.
- **Shell commands can disclose the NAMES of entries directly inside the data directory on macOS.** A shell command running inside Seatbelt, macOS's kernel sandbox, can list those names. Protected contents remain inaccessible. This is an accepted disclosure of names **under the kernel sandbox**, not a command running outside it. `list_directory` of the data-directory root is still refused, and Omnipus's command-text check may also refuse a shell command that names that root directly.
- **On macOS, a helper working in its own copy of a project can see a few more names.** A helper's shell can also list the names directly inside the project folder, its `.git` folder and the folder that holds the copies, and it can run a program that lies in the read-only history. It cannot read other files there, and it cannot rename or move the project folder or its `.git` folder.
- **Installed runtimes receive read/execute-only kernel grants.** With a kernel policy active, published shared toolchain generations and the document runtime are readable and executable, not writable, including under the God Mode floor. This is not a write guarantee for children running without a kernel policy.

**Where `grep` searches.** With no folder given, `grep` searches the agent's workspace and every folder mounted into it. Given a folder, it searches there instead: a path inside the workspace, a mounted folder's name, or an absolute path such as `/var/log` or `C:\Logs`. A path containing `..` works too, and reaches the same place it would for `read_file`. Matches inside the workspace are shown relative to it; everything else is shown as a full path that `read_file` can open. A search of a whole disk stops at the search limits and says it was cut short.

**What `grep` skips or hides while it searches:**

- Links (symlinks) it meets inside a folder are not followed. A link you name directly as the folder to search is followed, as `read_file` would.
- The Linux system folders `/proc`, `/sys` and `/dev` are skipped, and device files, pipes and sockets are never read. They hold no user content, and some of them can hang a search. You can use `read_file` to open a file you name in those folders.
- Agent notes files such as `SOUL.md`, `HEARTBEAT.md`, `AGENT.md` and `MEMORY.md`, and never show up in results, by name or by content. `read_file` refuses their contents. Instruction files of skills the agent may load do show up. An agent working from its own home can still list its ordinary working files and folders, but `list_directory` hides protected definitions, memory, sessions, installed-skill folders and internal state from that listing. Those hidden entries do not count toward listing pages. Ordinary nested folders with the same names remain visible when they are not protected paths. Listing the skills folder itself is still refused. A skill the agent may load can be read and found, instruction file and helper scripts alike.

**Denying `read_file` alone does not stop an agent reading.** The policies for `read_file` and `grep` are separate, and `grep` returns the matching lines of any file it can reach (up to the usual limits and surrounding lines). A custom agent with `grep` allowed and `read_file` denied can still read that way. To confine what an agent reads, deny `read_file`, `grep` and `bash` for it.

**The Judge reads only the work under review.** While the Judge reviews a goal or a plan step, `read_file`, `list_directory` and `grep` reach only the workspace under review and the folders mounted into it. Anything else is refused, and an extra reading path an operator adds in the configuration cannot widen it.

**The Plan Supervisor is not limited this way.** It is allowed to use `grep`, and its `grep` follows the same rule as every other agent's: it can search anywhere your account can read outside Omnipus's own files, which no agent's search reaches. This is an accepted choice: all agents follow one rule, rather than the Plan Supervisor having a special limit.

**Personal secret folders outside Omnipus are not protected yet.** Folders such as `~/.ssh`, `~/.aws`, `~/.gnupg` and your browser profiles are not among Omnipus's protected files. With Auto-approve on, an agent whose reading tools are set to Ask can read and search them without a prompt, just as the shell could already read them. Protecting them for every tool is tracked in issue [#921](https://github.com/elicify-ai/omnipus/issues/921). Until then, if that matters for an agent, deny its reading tools and `bash`, or turn Auto-approve off.

Each `grep` search that runs is recorded in the audit log — see "How to review security activity" below.

### Task, plan, scheduled and other unattended runs

A task or plan run asks a person for approval only when one can be reached. Who started the run decides where the approval goes:

- **You started it** (**Start Task**, **Create & Run now**, dragging to In Progress, the Calendar's **Run now**, or playing or approving a plan): the approval card appears in that run's own conversation.
- **An agent started it from a chat with you** (its `run_task` or `execute_plan`): the approval card appears in that chat.
- **Nobody can be reached** (the task's own Calendar trigger, the queue, an auto-advance, an agent start with no chat behind it, a recurring schedule, a heartbeat or the Judge): the call is refused straight away and no approval card appears.

In every case, anything Auto-approve would run in a chat also runs, and so does a call an operator `command_rules` rule or a running time allowance for that agent already covers. When a task or plan run refuses a call, the agent is told:

```
Nobody can be asked for approval in this run. This call needed approval and was refused. Do not retry; finish what you can and report what was blocked.
```

and the task's conversation shows the call as:

```
Not run: needs approval, and nobody can be asked in this run.
```

The agent then reports what was blocked and the task ends **Failed** with its explanation. A scheduled run or a heartbeat shows its own wording instead:

```
Not run: this is a headless scheduled run with no operator available to approve ask-policy tools.
```

A skill that still needs an answer follows the same rule. Where nobody can be asked, loading it or installing an unverified one is refused: the call shows `Not run: needs approval, and nobody can be asked in this run.` and an install drops its staged copy. A running time allowance for the agent counts here like any other approval.

A shell command that would need a prompt (for example one that needs the network) is refused the same way; its error ends with `auto-denied: no operator attached to this headless/scheduled run to approve it`.

For example, with Auto-approve on, an unattended agent can write its report into the workspace, but a `delete_task` call is refused. An unattended call must either clear Auto-approve, match an operator rule or a running time allowance, or have an effective Allow policy. An explicit Deny always stays a deny. Setting one agent to Allow cannot override a global Ask or Deny. If a required tool still resolves to Ask, review both policy layers. Changing the global ceiling affects every agent; use per-agent restrictions to retain tighter access elsewhere.

**What counts as unattended.** Who answers an approval is decided by where the work started — the first conversation of the chain, not the helper doing the work and not whoever wrote last:

| Where the chain started | Approvals |
|---|---|
| A chat with an agent, an agent's main chat, a channel conversation | Asked inline. A helper the agent starts asks in that same chat. |
| A task you started: **Start Task**, **Create & Run now**, dragging to In Progress, the Calendar's **Run now** | Asked in that task run's own conversation. |
| A task an agent started with `run_task` from a chat with you | Asked in that chat. |
| A task started by its own Calendar trigger, the queue or an auto-advance, or by an agent with no chat behind it | Never asked; refused as above. |
| A plan you played or approved | Each member task asks in its own run's conversation. |
| A plan an agent started with `execute_plan` from a chat with you | Every member task asks in that chat. |
| A plan an agent started with no chat behind it, and every plan's automatic wakes | Never asked; refused as above. |
| A recurring schedule, a per-agent heartbeat, the Judge | Never asked; refused with the scheduled wording. |

A helper started inside a task or plan run follows that run, however many levels down it is: it asks where the run asks and is refused where the run is refused. Writing into a task's conversation yourself does not change who is asked. Once a task or plan run has finished, something that wakes it again cannot ask: a call that needs approval is refused. A message from a task to another agent's main chat is different: the receiving agent works in its own main chat, so its approvals are asked there. If Omnipus cannot tell where a chain started (for example its saved records are damaged), it treats the run as unattended and refuses.

This means the Omnipus agent's apply workflows — creating an agent or setting up a team — need someone who can be asked: if a run nobody can be asked in, such as a scheduled task, sends Omnipus to apply a plan, the run ends at the first step that needs your approval.

On a host without an enforcing kernel sandbox (Windows, or the process sandbox not set to Enforce), Auto-approve runs only read-only shell commands and commands an operator `command_rules` allow rule covers, so more task runs end blocked there.

### Approve a request

When a tool needs your decision, an approval card appears in the chat the request belongs to, above the message box. A helper's request appears in the chat that started the helper, for example an Omnipus helper's in Omnipus's chat. Requests in one chat are shown one at a time; **+N more** indicates when more are queued. While a request waits, that main chat needs your attention: its agent's row in the sidebar shows the attention halo, and a collapsed workspace counts it among the main chats that need you (see [the sidebar](using-omnipus-ui.md#the-sidebar)). There is no separate notice; open that chat to answer. Read the named agent, tool and arguments before you answer. A card shows only the answers that fit the request, usually **Approve Once**, **Allow for 1 hour**, **3 hours** or **1 day**, **Deny** and **Cancel**. Some tool-specific requests use more specific button labels.

| Button | What it does |
|---|---|
| **Approve Once** | Runs this one call. Nothing is remembered; the next identical call asks again. |
| **Allow for 1 hour**, **3 hours** or **1 day** | Runs the call and lets this agent use the tool, with any arguments, without asking until the time ends. Under the choices the card says what it covers, for example "Covers Mia in all its chats, tasks and its own helpers until the time ends or Omnipus restarts. Other agents still ask." When your answer is saved the card says so, for example "Allowed for Mia until 14:05." |
| **Deny** | Refuses the call. |
| **Cancel** | Closes the request without running it. |

The card never takes focus. Typing in the message box or pressing Escape does not count as approving or denying a request. Selecting **Stop** in the owning chat cancels that chat's pending approvals, including requests from its helpers and their helpers. The cards resolve as cancelled, the waiting helper executions stop, and the unapproved actions do not run. Another chat's pending approvals stay pending. This does not turn an ordinary Stop into Stop all for helpers that are already working without a pending approval. Work already performed is not undone. Cleanup selects requests present when Stop is received; a fresh request raised by a later resumed execution is not withdrawn by that older Stop. If Approve wins before a selected request is cancelled, its action is not revoked, and Stop reports the already-approved request. If saved helper data cannot be read, Stop reports incomplete cleanup instead of claiming that every request was cancelled. These operational Stop outcomes appear in **Notifications**. In the sidebar, select your username at the bottom, then choose **Notifications**. These notices are not failed replies and do not end or replace a reply that is still running.

An unanswered request expires without running the action. By default the wait is ten minutes; an operator can change it with the `gateway.tool_approval_timeout` setting. Expiry is a timeout, not a denial by you. When the server confirms that a request has resolved, its card closes. If an expiry notice remains visible, select **Dismiss**. After a page reload or reconnect, a request that is still pending returns as a complete card with the same answers as before.

**Where a request came from.** When the work being approved was triggered by someone other than you in the web app, the card names it: *"while answering <person> on <connection>"* for a channel message, *"for group <name>"* for a group-chat request, *"asked by <Agent>"* for another agent's request. A conversation that has taken in several such inputs shows the most significant one — a channel person first, then a group, then another agent — and keeps the first of each kind; it never drops back to a lesser one. A request that is already waiting keeps the label it was raised with.

**Requests in a group chat.** When an agent's work for a [group chat](group-chats.md#approvals-and-questions) needs your decision, and that step of the agent is working on that one group's request alone, the card is shown in the group as well as in the agent's own chat. It is the same request: the same decision and the same scope wherever you answer it — a time choice covers the agent, not the group — and the first valid decision wins; the other place shows the result without a reload. A step that also handles other input (a message typed in the agent's own chat, a channel message, a task or another agent's message), or that answers requests of two different groups, keeps its cards in the agent's own chat only; so do a helper's cards and secret cards. The group then shows the agent's attention cue and a link to its chat. Agent text in a group can never approve or answer a card. There is no Stop in a group chat; stopping, and the cancelling of pending approvals that comes with it, happens in the agent's own chat.

**Which sidebar entry is marked.** It is the asking agent's main chat in that workspace. This also holds when the request comes from another of that agent's chats, from a per-person channel conversation, or from a helper working for one of them; a helper's request marks the main chat of the agent whose chat started the work. Known limit: when that agent has no main chat in the workspace, or the conversation belongs to no workspace, no sidebar entry is marked — the request still shows in its own chat.

Cards no longer offer **Always Allow**. A lasting Allow is a stored setting: set the tool or skill to Allow on **Skills & Tools**, or for one agent on its Tools tab.

**Adding a folder.** The folder card is about permission to change files. Its “this computer” wording refers to the computer running Omnipus, which may be different from the device where you opened the web app. Approving lets the named agent change files in that folder until you remove it. Declining keeps it read-only for that agent; it does not hide files the account running Omnipus can already read.

#### What a time choice covers

- **The whole tool, for one agent.** On an ordinary tool card, a time choice lets that agent use the tool with any arguments. Shell cards stay narrow: a command card remembers the exact command or the start you chose (see "Command rules compared with one-time approvals" below), a file prompt one path with its access, a network prompt the named addresses.
- **Everywhere that agent works.** It covers the agent in all its chats, its task, plan and scheduled runs, and the helpers it starts for itself. Other agents still ask, and so does work handed to another agent.
- **It ends** when the time is up, when Omnipus restarts, or when that tool's or skill's stored permission changes (on **Skills & Tools**, on an agent's Tools tab, through a chat with Omnipus, or by editing `config.json`). Saving the same value again ends nothing. Deleting the agent ends its allowances too.
- **Who ended it.** A permission change that ends a running allowance writes an audit entry. A screen change names the signed-in person. A change through a chat names its recorded owner, not always the person who wrote the message. For a new chat through a connected channel, this is the operator account; for a new scheduled run, the person who created the schedule. An existing conversation keeps its owner. Without a recorded owner, or for a background configuration reload, the entry names `system`. A time limit running out adds no new entry; the original approval already records its end time.
- **Nothing is saved.** A time choice lives in memory only and is never written to `config.json`. There is no list of running allowances to review.
- **Some cards have no time choice.** `set_channel_outbound` always asks. `environment_setup`, `request_mount`, `send_email`, `browser_evaluate` and `set_config` offer **Approve Once** and **Deny** only. Page scripts (`browser_evaluate`) run without a card when they are set to Allow, as on a fresh install, or when they are set to Ask and Auto-approve is on.

#### Skill cards

When an agent loads or installs a skill, one card can ask for two things at once: the skill's permission (it is set to Ask) and its trust (it is unverified and this version is not approved yet; see [skills](skills.md)).

| What the card asks | Answers |
|---|---|
| Permission only | **Approve Once**, **Allow for** a time, **Deny** |
| Trust only | **Approve this version**, **Deny** |
| Both | **Approve this version**, **Approve this version and allow for** a time, **Deny** |
| An agent installs an unverified skill under Ask | **Install and approve this version**, **Deny** |

When you pick a skill yourself with `/` in chat, that counts as your yes for its permission; an open trust check still shows the trust card first, and the skill's instructions stay out unless you approve this version. Auto-approve and a running time allowance answer the permission part only; they never approve a version. When a version is approved, the card closes with "Approved this version of <skill>." If the skill changed, or was set to Deny, after the card appeared, your answer stores nothing and the card says why: "The skill changed after this request." or "This skill is now set to Deny." If the version approval cannot be saved, the card stays open with "Could not save the approval. Nothing was changed." A choice the card no longer offers is refused with "This choice is no longer offered. Choose Approve Once or a time limit."

These controls answer different questions.

| Control | What it decides | Use it when |
|---|---|---|
| Tool policy | Whether an agent may call a tool: Allow, Ask or Deny | You want a standing decision for a specific capability |
| Auto-approve | Whether an Ask tool skips the prompt for calls Omnipus can judge safe | You want fewer prompts without giving up a check on anything that reaches further |
| Command rules | Allow, ask or deny for specific shell commands, written in the configuration file | You want a standing rule for one program, such as "always ask before `npm publish`" |
| Process sandbox | What started programs may reach | You want operating-system isolation where the platform supports it |
| Filesystem model | What agents may read and run | You want open access or a confined list of locations |
| Shell workspace limit | Whether a command may name paths outside the working folder | You want a command-text check that still applies even when the sandbox is off |

**What the shell workspace limit checks (changed 2026-11-21).** It reads the command text and refuses a write, or any reference it cannot prove is a read, outside the working folder and its mounted folders. Running a program by its full path, such as `/usr/local/bin/gh`, is not refused by this check just because the program lives elsewhere; the same program run by name was never refused. Whether it may then run is decided by the other layers: under the **Open** filesystem model the process sandbox lets agents run programs anywhere your account can reach, while the **Confined** model runs only programs in its listed locations. The limit finds the real program after leading settings (`NAME=value`) and common wrappers (`env`, `timeout`, `nohup`, `time`, `sudo` and similar). It steps over only wrapper options it knows exactly; at any other option (`env -S`, a shortened long option such as `env --split-s=…`, or combined short options such as `time -ao file`) it stops and checks the remaining words as ordinary arguments. Output-redirection targets, including `>|`, are checked as writes; an input redirection (`<`) is a read. A program counts only when the scanned path is the whole program word: in a command continued with a backslash at the end of a line, and on Windows for any program below a drive's top folder (the scan reads a drive path only up to its first backslash), the full path is still refused, as before this change. It keeps checking everything else in the command, including the setting values. Omnipus's protected files and other agents' and workspaces' folders stay refused even as a program. When it refuses a write or an unproven reference outside the working folder, the message tells the agent which rule applied and that it can ask for a mount; it no longer suggests copying programs or switching the limit off. For those refusals, the way to switch the limit off (`sandbox.workspace_path_guard`, or the `OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE` environment variable) is written to the gateway log for the person running Omnipus. Other refusals of this check (a `..` path, a path behind an unknown variable, a protected file) keep their own messages.

The process sandbox offers three modes. **Enforce** blocks violations. **Permissive** records violations without blocking them. **Off** removes operating-system protection, but it does not disable the shell workspace limit. Only Enforce counts as an active kernel sandbox. In Permissive or Off, the composer **Auto** button stays pressed and its tooltip adds the no-sandbox caution: Auto-approve still runs for every other tool, but the shell only auto-runs a read-only command or one an operator's rule explicitly allows — every other shell command asks first, with no operating-system check behind the text-based one.

**Restarting the gateway from Settings.** The sandbox protects the programs agents start; it is not a fence around every part of the gateway itself. When you restart the gateway from Settings, the gateway replaces itself with a fresh copy of the same program. On Linux that fresh copy starts outside the old process's Landlock rules on purpose, then runs sandbox setup again before the main gateway HTTP API starts serving. The restart runs only the program file the gateway is already running, never whatever was copied to that file's name since, so an agent that can write the folder Omnipus runs from cannot swap in another program. On macOS the sandbox applies to the programs agents start, not to the gateway, and the restart runs the program found at the gateway's file name at that moment. On Windows the gateway cannot restart itself: the request ends the gateway, and you start it again.

The **Confined** filesystem model limits reads and execution to listed locations. The **Open** model lets agents read and run anything your account can reach, apart from Omnipus secret files. Writes remain limited to the workspace and mounted folders. Changes to the filesystem model take effect after a gateway restart.

**Settings → Sandbox & network** reports the protection available on your current platform (**Show capabilities** lists the details). If kernel-level protection is unavailable, Omnipus falls back to checks in the application. A program that ignores those checks is not contained by the operating system.

## What is sent to the image provider

When an agent makes a picture with `create_image`, Omnipus sends one request to the provider of the image model chosen in **Settings**. The request holds the description, the starting pictures if the agent gave any, the model, and the shape and quality that were asked for. Nothing else from the chat is sent. A starting picture can be any picture the agent can read, also one outside the workspace, and with Auto-approve on it is sent without an approval card. The request goes only to the provider's original address, with the key or sign-in stored in Omnipus for that provider; a provider that you set up with an address of your own is not used for pictures. Right before sending, Omnipus checks again that the provider is still connected.

With OpenRouter, OpenRouter decides which host makes the picture, and the description and the starting pictures go to that host.

From the answer Omnipus takes only the picture and the token numbers. An address in the answer is never opened. The provider's own error text goes only into the gateway log, cleaned of secrets and cut to 300 characters; it is not shown to the agent or in the chat.

## Shell command rules

The `bash` tool policy and Auto-approve, above, decide for shell commands as a whole. Command rules go further: an allow, ask, or deny decision for one specific program, or one specific program plus how it is called. There is no screen for this — you write rules directly into the configuration file. This is a deliberate choice: a rule that can quietly deny or approve real commands is a security control, and Omnipus keeps security controls in a file you own and can review, not behind a settings toggle that could be changed by mistake.

### Where rules live

Rules live in the `sandbox.command_rules` array inside your `config.json`, in the Omnipus data directory. By default that is `~/.omnipus/config.json` in your home folder; if you set the `OMNIPUS_HOME` environment variable, it is `config.json` inside that folder instead. Edit the file with any text editor — Omnipus is meant to be running while you do; see "When a rule takes effect" below.

### The shape of a rule

Each rule is a small object with up to three fields:

| Field | Required | What it means |
|---|---|---|
| `action` | Yes | `allow`, `ask`, or `deny` — same three outcomes as any other tool policy. |
| `binary` | Yes | The program the rule applies to: a bare name such as `git`, `npm` or `rm`, or a full path such as `/usr/bin/git`. No spaces or shell symbols. Omnipus matches this against the actual program the shell would run, not just the word your agent typed. |
| `arg_prefix` | No | Restricts the rule to calls whose arguments start with these words, matched whole word by whole word. `"test"` matches `go test ./...` but not `go testify`. Leave it out to match every call to that program, with any arguments. |

A worked set of examples, as they would appear in `config.json`:

```json
{
  "sandbox": {
    "command_rules": [
      { "action": "allow", "binary": "git",  "arg_prefix": "status" },
      { "action": "ask",   "binary": "npm",  "arg_prefix": "publish" },
      { "action": "deny",  "binary": "rm",   "arg_prefix": "-rf" },
      { "action": "allow", "binary": "go",   "arg_prefix": "test" }
    ]
  }
}
```

Read as plain sentences: always let `git status` run; ask before any `npm publish`; never allow `rm -rf`, no matter what follows it; always let `go test ...` run.

### How Omnipus decides when more than one rule matches

The order is always the same, regardless of how narrow or broad a rule is: **deny beats ask beats allow.** If any matching rule says deny, the command is refused — a broader or narrower matching allow rule does not change that.

Worked example: suppose you have both

```json
{ "action": "allow", "binary": "rm", "arg_prefix": "-rf /tmp" }
```

and

```json
{ "action": "deny", "binary": "rm", "arg_prefix": "-rf" }
```

With `allow` for `binary: "rm", arg_prefix: "-rf /tmp"` and `deny` for `binary: "rm", arg_prefix: "-rf"`, `rm -rf /tmp` matches both rules and Deny wins. `rm -rf /tmp/build` does not match the narrower allow: `/tmp` and `/tmp/build` are different argument words. `arg_prefix` is not a directory-tree matcher. Writing a narrower allow rule is never a way to carve an exception past a broader deny rule; if you want that exception, the deny rule itself has to be narrowed instead.

### Chained commands

A command joined with `&&`, `||`, `;`, `|`, or a line break is checked one part at a time. Each part is matched against your rules on its own, and the command as a whole gets the strictest result among its parts. One denied part refuses the whole command. Failing that, one part with an `ask` rule makes the whole command ask. Parts with no rule at all fall back to the tool policy and Auto-approve as usual.

Worked example: with the `ask`-before-`npm publish` rule above and no rule at all for `git`, the chained command `git pull && npm publish` asks before running, because its second part needs to ask — even though `git pull` on its own would not have.

### How a rule interacts with Auto-approve and God Mode

The columns below match the composer **Auto** button. **Auto** includes the case with no kernel sandbox: a command rule's `allow`/`ask`/`deny` decision applies the same whether or not a kernel sandbox is active — it is a check on the command's text, not something the kernel sandbox does or does not add.
| Rule action | Ask | Auto | God Mode |
|---|---|---|---|
| `deny` | Refuses the command. Nobody is asked to approve something that cannot run. | Refuses the command. | Refuses the command. This is the one check God Mode does not turn off. |
| `ask` | Asks before the command runs. | Asks before the command runs, even when Auto-approve would otherwise have let it through. | No effect. God Mode shows no prompts, and an `ask` rule does not create one. |
| `allow` | Skips the approval card, but only when **every** part of the command is a plain command that matches an allow rule (see below). | No extra effect. It does **not** skip Auto-approve's own checks: a matching command that writes outside the workspace or needs the network still asks. | No effect. God Mode already runs everything without asking. |

An `ask` rule prompts in every state except God Mode. That includes an agent whose `bash` policy you set to Allow: the rule still asks before `npm publish`, even though every other command runs freely.

When an `ask` rule triggers the prompt, you see **one** approval card for the command, not two. When the agent's `bash` policy is Ask and Auto-approve is not active, that card also names the rule, for example:

```
matches an operator rule that requires approval (binary="npm" arg_prefix="publish")
```

Choosing **Allow for** a time on that card remembers the exact command for that agent until the time ends, so the same command does not prompt again. **Approve Once** remembers nothing, and the next `npm publish` asks again.

**An allow rule only covers a plain command.** It skips the card only for a part with nothing added around the program and its arguments:

- no redirection into a file (`git status > out.txt`);
- no command substitution or subshell (`git status $(cat list)`, `` `…` ``, `( … )`);
- no environment-variable prefix (`GIT_DIR=/tmp/x git status`);
- no full or relative path in front of the program (`./git status`, `/usr/bin/git status`), because that is how a look-alike program would sneak past the rule.

Any of these means the card appears as normal. A chained command skips the card only when every part passes this test. For example, with the rules above, `git status && go test ./...` runs without a card, but `git status && curl example.com` asks, because `curl` has no allow rule.

A part Omnipus cannot read reliably, such as a program name built from a variable (`$X -rf /`), a brace expansion (`{cat,/etc/passwd}`) or a program that does not exist on the agent's path, can never satisfy an allow rule.

Rules match the program by where it really is on disk, not by the word typed. A rule for `rm` also catches `/bin/rm -rf build` for `deny` and `ask`. An `allow` rule for `git` does not approve a different program that happens to be named `git` earlier on the agent's path.

**A deny or ask rule also catches the program run through a wrapper.** Omnipus looks through `env`, `sudo`, `doas`, `nice`, `ionice`, `nohup`, `setsid`, `timeout`, `stdbuf`, `time`, `command`, `builtin`, `exec` and `xargs` to the program they go on to run, including one wrapper inside another (`env sudo rm -rf x`). Wrapper names are recognised in any letter case, the same way as the interpreter names below (`SUDO rm -rf x` is treated like `sudo rm -rf x`). A rule for `rm` catches every one of the examples above the same as it catches plain `rm -rf x`. A `deny` or `ask` rule written for the wrapper itself still applies when Omnipus looks through it: with a `deny` rule for `sudo`, `sudo printf x` is refused, even though `printf` has no rule.

**A command that runs another program through an interpreter is treated with extra caution**, because Omnipus cannot see inside the text it hands that interpreter: `bash -c "…"`, `sh -c "…"`, `zsh -c "…"`, `eval …`, `source …`, `python -c "…"` (and `python3`, and other Python versions), `perl -e "…"`, `ruby -e "…"`, and `node -e "…"`. These interpreter names are recognised in any letter case, including spellings that use a special Unicode form of a letter, such as the long s (`ſ`) in place of `s`, because a case-insensitive filesystem such as the macOS default runs the same interpreter for them (`BASH -c "…"` is treated like `bash -c "…"`). Recognising a name this way only adds checks; it does not decide whether an `allow` rule applies. A name written with capital letters, such as `BASH`, never satisfies an `allow` rule. A spelling that differs by a special Unicode letter, such as `baſh`, is judged like any other name, by the program it leads to on disk, so it satisfies an `allow` rule only when it leads to the program that rule names. When any of your deny rules names a program whose name appears as a whole word inside that text — for example a `deny` rule for `rm` and a command `bash -c "rm -rf x"` — Omnipus refuses it, the same as it would refuse plain `rm -rf x`. If none of your deny rules' names appear that way, but you have written **any** `ask` or `deny` rule at all, Omnipus asks before running the interpreter command rather than silently letting it through — an interpreter is exactly the shape that could be hiding something a rule would otherwise have caught. With no rules written at all, the shell's own Ask/Auto/God Mode handling decides whether an interpreter command runs.

**What this still cannot catch.** A wrapper Omnipus does not recognize (something other than the list above) is not looked through — if your denied program's name later appears as one of that unrecognized command's own words, Omnipus asks rather than silently allowing it (so you still see it), but it cannot always tell you that word is really about to run as a command. And inside an interpreter's text, only a whole-word name match is checked — a program built at run time from pieces, or referred to indirectly, can still slip past. The kernel sandbox (Enforce mode), not this text-based check, is what actually stops a command from reaching outside your workspace or the network regardless of how its text was written.

On Windows, a command is always judged as one unit, and `arg_prefix` must match the whole argument list exactly, not just its start.

### Command rules compared with one-time approvals

When you pick **Allow for** a time on a shell approval card, you also choose how much to remember:

- **Allow this exact command.** Only the identical command, run from the same folder, skips the card again.
- **Allow commands starting with `<program and its leading words>`.** For example, approving `npm run test -- --watch` this way can remember `npm run test`, so `npm run test` with any later arguments skips the card. It does not match `npm run testfoo`.

Either way, it covers that agent only and ends as described in "What a time choice covers" above; other agents still ask. **Approve Once** never remembers anything. A command rule in `config.json` is the opposite: it applies to every agent and every chat, permanently, until you edit the file again.

A file prompt, a network prompt and the card for a command Omnipus could not read do not show this choice and never remember the command itself: there a time choice covers the path or the network access the card describes. Only the card that asks about both files and network for an unreadable command shows a **What approving does** box above the buttons. It says that file access applies to this run only and is never added, which addresses the command shows, which ports it can reach, and that a time choice remembers only network access, for that agent in all its chats, until it ends. The file-only card for an unreadable command has no time choice and no such box.

After a time choice on one of these shell cards, the card does not show an end time: the gateway accepts the duration but returns no end time, because the shell records the allowance itself after the approval is released, as the command passes the file or network check the card was for, before the program starts. A later step can still refuse the command (for example audit logging, limits or the sandbox policy), and the allowance can already be recorded then. The card's acknowledgement reads *"Time choice accepted for Mia. The shell records the allowance after approval."* (with the agent's name); it confirms the choice, not that the program started. It does not say that the time limit was not saved.
<!-- verify-ui-string: shell pre-flight time-choice result, ApprovalCard.tsx::shellPreflightTimedResult -->

The "starting with" choice is offered only for a single plain command, where approving the prefix cannot quietly cover more than you saw. It is not offered for:

- a chained command (`a && b`), because the words after a prefix could belong to the next part;
- a bare program with no arguments (`ls`), because that would approve any use of `ls`;
- a command run through a wrapper such as `sudo`, `env`, `timeout` or `xargs`, because the wrapper alone would approve whatever it goes on to run;
- a command run by `sh`, such as `sh -c "…"` or a script file such as `sh build.sh`, in any letter case of `sh`, because `sh` runs whatever script it is given, and a remembered prefix would also cover a different script with the same name in another folder;
- a command with redirection, substitution or an environment-variable prefix;
- any command on Windows.

In those cases a time choice remembers the exact command only. The card shows a chained command part by part so you can see what each part runs, and the confirmation tells you exactly what was recorded.

Use **Approve Once** or a time choice for something you only expect to approve for a while. Use a command rule for a standing decision, such as "this team always needs `npm publish` reviewed" or "never run `rm -rf` on this machine", that should not depend on clicking the same way every time.

### Agents cannot change these rules

The whole `sandbox` section of `config.json`, including `command_rules`, is off-limits to an agent's own configuration tool. An agent can read its own security settings so it can explain why it is refusing something, but it cannot loosen or add to them — that stays a change only you make, directly in the file.

### When a rule takes effect

No restart needed. Omnipus checks `config.json` for changes every 2 seconds; when it changes, Omnipus reloads it, validates it, and rebuilds every agent's shell tool with the new rules. A command already running when you save the file keeps running under the rules that were in force when it started — only the next command picks up the change.

### If a rule is written incorrectly

An invalid rule rejects the **entire** reload, not just that one rule. The previous, still-valid configuration stays in force, so a typo cannot leave you with fewer rules than you intended. The error names the rule by its position in the list, counting from 0, and says what is wrong with it. For example, a capitalised action in the second rule gives:

```
config error: sandbox.command_rules[1]: action "Deny" must be one of allow, ask, deny
```

Rule actions are lower-case: `allow`, `ask`, `deny`. Other mistakes it catches: a missing `binary`, a `binary` with spaces or shell symbols, a relative path such as `./git`, control characters in `arg_prefix`, and more than 1,000 rules.

You see the error in two places, until you fix the file and save it again:

- the Omnipus server log, at the moment you saved, followed by `Using previous valid config`;
- `GET /health`, which answers with status 503 and reports the gateway as degraded. The reason field carries the same error with two prefixes in front of it:

```json
{
  "status": "degraded",
  "reason": "config reload failed: config reload rejected: config error: sandbox.command_rules[1]: action \"Deny\" must be one of allow, ask, deny"
}
```

## Omnipus's own files are protected from every agent

Omnipus keeps its own state — sessions and transcripts, tasks and plans, memory, agent definitions, the skill registry, audit logs, gateway state, `config.json`, saved credentials and the master key — inside its data directory. Generic file tools **deny internal data by default**, except authorized work areas and the reading allowances described above. Named internal files remain protected even in an agent's own working area.

Approval cannot authorize generic access to protected internal files. A general tool approval may appear before the tool checks its path; approving it does not override the later refusal. God Mode does not bypass these application checks. Shell protection also depends on the active kernel sandbox, as the platform table explains.

The application's default-deny rule also covers new internal locations before they exist. Kernel restrictions have the platform limits below. Use Omnipus's dedicated controls instead — conversations through the app, skills through the Skill and `edit_skill` tools, agent definitions through the agent editor.

### What each platform enforces

| Platform | What enforces it |
|---|---|
| Linux | With Landlock available and the Process Sandbox enforcing, shell and environment-setup children receive kernel protection for internal files, including the God Mode floor. File tools and the shell command-text check also apply. Basic Landlock file rights are available from Linux 5.13; later rights depend on the detected kernel interface. |
| macOS | With Seatbelt available and the Process Sandbox enforcing, shell and environment-setup children receive a profile denying protected internal files, including in God Mode. File tools and the shell command-text check also apply. Programs that check website certificates through macOS itself, such as `gh` and other Go-built tools, can do so inside the profile, because it allows macOS's certificate-checking service. That access also lets a command read your certificate trust settings and clear that service's caches, which costs only performance. It does not reach the secrets stored in your keychain, and it cannot permanently change which certificates your Mac trusts, because that needs an authorization this sandbox does not grant. These limits come from Apple's published source code and were not checked against macOS 26 itself. |
| Windows | There is no kernel sandbox. File tools refuse protected paths, and the command-text check refuses a shell command whose protected path it identifies. A command that builds its path at runtime can evade that text check. |

On Linux and macOS with the sandbox Off, Permissive or degraded/unavailable, the same no-kernel limitation applies: file-tool checks remain, but the command-text check alone does not contain arbitrary shell programs. Check the actual enforcement and capabilities in **Settings → Sandbox & network**, not just the operating-system name or version.

An authorized `environment_setup` run can create and read new files directly inside its selected installation folder, as well as use its selected cache and temporary folders. This does not authorize writes to sibling workspaces or unrelated operator-granted folders. In God Mode a setup run is not limited to that folder: it can write wherever God Mode allows.

### Skill folders are protected by mode

Skills are instructions other agents will follow, so Omnipus protects the skills folder (`~/.omnipus/skills`) more than ordinary files.

| Situation | What protects skill folders from programs an agent starts |
|---|---|
| macOS or Linux, sandbox on | The kernel lets a program read and run the skill folders its agent may load. It lets no program write anywhere under the skills folder. This holds in God Mode too. |
| Sandbox switched off, Windows, Linux without Landlock, or a hosted setup without Landlock | No kernel rule. Omnipus's own file checks and its shell command-text check still apply, but a script that builds its path at runtime can get past the text check. Omnipus warns at start and records any change made this way as "changed outside Omnipus" at the next load or change. |
| External workers (Claude Code, Codex, OpenCode) | They run outside the sandbox by design. Their changes to a skill folder are recorded as "changed outside Omnipus". |

Things to know:

- **Linux kernels older than 6.2 cannot stop a program from emptying a skill file.** Landlock (the Linux feature that enforces the sandbox) can block truncation, which means cutting a file down to nothing, only from kernel 6.2 (Landlock ABI v3) on. On kernel 5.13 to 6.1, the sandbox still stops a program from creating, renaming or deleting anything under the skills folder, and still stops writes to skill files it did not already have open, but it cannot stop a program running as your user from truncating an existing skill file. A skill file can therefore be emptied even though `edit_skill` is set to Ask or Deny, and even when the sandbox status says it is enforcing. Omnipus records such a change as "changed outside Omnipus" at the next load. Use kernel 6.2 or newer if you rely on this protection, and see [Landlock rights are gated by kernel version](operations/sandbox-limitations.md#landlock-rights-are-gated-by-kernel-version).
- **Windows has no kernel protection for skill folders.** The text check and the file-tool checks are all there is.
- **Agents change skills only through Omnipus.** Every change by an agent goes through one checked path: permission, save check, version, audit entry. The permission is the stricter of the file tool's and `edit_skill`, and it is worked out before the approval step, so Auto-approve never lets a skill write through without a card when the permission is Ask.
- **History is out of reach.** Saved versions live under Omnipus's `system` folder, which no tool or program can read.
- **Accepted operator channels.** A mount that points inside the skills folder, a path you allow in the sandbox settings, or an approved path grant for a skill folder can let a program do more than read. These are things you do on purpose; Omnipus does not stop them. On macOS, a skill folder created after a program started can be read, not written, by that program until it ends.
- **Built-in skills are read-only for everyone.** They are put back to the shipped version at every start.
- **Outside changes are recorded, not blocked.** Your own editor is allowed to change a skill. Omnipus records the new state as a version.

### Why a skill save can be refused

Every change to a skill is checked before it is saved. If a check fails, nothing is saved and the message says why. The common reasons:

- **A stored secret is in the file.** Omnipus compares the new files with the secrets in your credential vault. If a file contains the value of a stored secret (longer than 3 characters), the save is refused and the message names the secret, never shows its value. Put secrets in the vault and refer to them by name instead.
- **The secret check could not run.** If the vault is locked or unreadable, Omnipus refuses the save rather than guess. Unlock the vault and try again.
- **The skill is a built-in.** Built-in skills cannot be changed. Make a copy.
- **The skill changed since the agent read it.** Another change came in between. The agent must read the skill again, then retry.
- **A size limit or path rule.** For example a file over 10 MB, a folder over 50 MB, more than 1,000 files, or a name that starts with a dot.
- **No valid `SKILL.md`.** The instruction file must exist, name the skill and carry a description.

The secret check has an honest limit: it finds a stored value written out in full. A value that was encoded or split into pieces is not caught.

### Document preview program folders

The folder of the packaged document Python, which agents run for document work, is protected more strictly: no agent can write into it at all. `write_file`, `edit_file` and the other file tools that write refuse a path inside it whatever grant, mount or write allowance exists, and where a kernel sandbox is enforcing, shell commands see the folder as read-only. If an agent can still write there, Omnipus does not use that Python, and what happens next depends on when the access shows up:

- **Already in the configuration when Omnipus starts.** Omnipus does not select that Python. It writes the reason to its log and carries it into the normal shell results and setup start and completion results; a call refused before those results (for example by a command rule) returns only its own refusal reason ("Document Python is in a folder an agent can write (…); disabled until that access is removed"). Document work then uses `environment_setup` instead, as on an installation without it.
- **Added later, for example by an approval.** Shell commands and setup runs stop using that Python for as long as the access lasts, and their result gives the same reason. Document checks still accept only that Python, so a Python installed through `environment_setup` does not take its place; document work that needs Python fails until the access is removed or ends.

Agents can never get write access to the folder that holds the PDF renderer. A shell approval, a mount or a new or changed write allowance that would give it is refused where it would be created, and access already in force keeps the renderer off for everyone. The rules, exact texts and limits are in [Documents in chat](documents.md#what-previews-need) and [Sandbox limitations](operations/sandbox-limitations.md#document-preview-programs).

### Limits of the protection

- **macOS:** a file the gateway creates in the data directory *after* a command started is not in that command's deny list, so a long-running command could reach it. The next command sees it denied. Omnipus names its lazily-created directories in the protected set, so this window is narrow in practice.
- **Linux:** the floor that denies the protected set grants everything else individually, so a God-Mode command cannot create a new file *directly inside an ancestor folder of the data directory* (for example a new file directly in your home folder). Files inside folders it can already reach are unaffected. On macOS the same operation works. Landlock blocks protected contents and directory enumeration, but does not hide a file's name when a program already names that file for a metadata lookup. The command-text check still refuses a shell command that directly names a protected file. On Linux with the kernel sandbox, shell commands for an agent that works from its own folder (for example Omnipus) cannot create new files directly at that folder's top level, only inside existing ordinary subfolders or in workspaces.
- **Runtime paths are trusted.** The sandbox trusts toolchain and runtime folders by the path supplied to it. If that path is a shortcut (symbolic link), it does not recheck where the shortcut leads against the protected-file inventory, so only use locations you trust.
- **External command-line workers are not covered.** A worker delegated to Claude Code, Codex or OpenCode runs outside Omnipus's sandbox and file policy entirely (see the God Mode section's external-worker note). Delegating to one is a decision to trust that tool with your account — Omnipus's internal-file protection does not follow it.

## Entering a secret from a chat

When an agent needs a provider key, an MCP server environment secret, a channel credential or a program's token (see [Settings → Programs](settings.md#programs)), it can open a **secure secret card** in the web app. A program card can only be submitted from a signed-in browser session, not with an API token, and uses the program token rules (8 to 16,384 characters). Type the value into that card, not into the chat. The card names the acting agent, explains why the secret is needed, and shows its destination. An Omnipus helper's card appears in Omnipus's main chat; other helpers must ask their parent. The card for the [second step of a website's sign-in](browser.md#when-the-website-asks-for-a-second-step) is different: what you enter goes into the open page and Omnipus does not save it, but a screenshot or a recording of that page can show it. Helpers may ask for it too; the card then appears in the main chat.

Each value must contain 4–16,384 bytes of UTF-8 text and no NUL character, and the complete submission is limited to 65,536 bytes. A card holds at most eight fields; the server chooses them, including Slack's required bot-token and app-token pair. Only one secret request may be pending in a chat session, and at most 64 may be pending across the installation; finish or cancel an existing request before asking for another when a limit is reached.

While a secure card is waiting, the sidebar marks a main chat as needing attention: the chat where the card was raised when that is a main chat, otherwise the main chat above the helper that raised it, otherwise the asking agent's main chat in that workspace. Known limit: when that agent has no main chat in the workspace, no sidebar entry is marked; the card still shows in its own chat. When the server cannot read the waiting cards, the entry shows attention as unknown, not "nothing pending". Once the card is no longer waiting, it no longer counts toward the cue.

| Action or state | What happens |
|---|---|
| Submit | All requested fields are saved together in the encrypted vault, under new versioned reference names. The agent continues with those names, never the values. |
| Replace an integration secret | The replacement is saved as a new version. Saving the card alone does not switch the integration to it. |
| Cancel the card, or Stop before submitting | Nothing is stored. |
| Stop after submitting | The saved version remains in the vault. The stopped continuation does not restart on a later reload, explicit chat revival or gateway restart. This also applies when you press Stop after a restart has already interrupted the session. Stop does not undo an integration change already completed. |
| Gateway restarts before submission | The request becomes unavailable. Ask the agent for a new card. |
| The destination changes while the card is open | Submission is refused. Ask for a new card showing the current destination. |
| Saving fails before anything is stored | The card says the request is still pending and what to check: that the credential store is unlocked, readable and writable, and that there is free disk space. Fix that, then submit again. The gateway log records the request, the failed step and a safe cause, never the value. |
| Saving succeeds but the follow-up is not confirmed | The card says the secret is saved. Do not enter it again; reopen the chat to retry the continuation. |

Cancel does not start a reply. When you write again from the account that owns the card, in the same chat with the agent that asked, Omnipus tells the agent whether the card is still open or how it closed without saving. The agent keeps that update while it uses tools and writes its answer. If the reply fails before the agent finishes answering, the card's ending can be included again the next time you write. The update adds no message to your chat and includes nothing you typed into the card. Saving still lets the agent continue without waiting for another message.

If saved card state cannot be recovered, you can still chat. The agent does not receive a card update from that saved state, and the gateway logs the problem at startup.

Each card transition is recorded in the audit log without the values. If the gateway stopped after saving a submission but before recording it, the restart finds the saved submission and records it as `secret.request.recovered_submitted`.

The card does **not** ask you to re-type your account password: submitting that exact destination-bound card is consent for that write only. It cannot choose an arbitrary vault entry or delete one. Raw Credential Vault changes in Settings still require password confirmation where applicable.

A turn that consumed a message from a channel person cannot open this card, even when that message arrived in an agent's main chat. The agent instead asks you to open the web app and ask it there. Unattended runs cannot open a card either.

Submitted values are not included in card frames, the conversation, or the continuation message. Stored versions also join the sensitive-value filtering set, including versions an integration has not selected. A damaged, unrelated vault entry does not prevent a continuation from using its readable submitted references: readable versions remain in the filtering set, and previously registered values are retained when the complete scan reports damage. If the submitted references themselves cannot be read, the continuation waits for repair; do not submit their values again. Filtering remains best-effort and can be switched off; do not treat it as protection against a command you deliberately allow to reveal a secret.

### The card for the second step of a sign-in

A website can ask for a code or for an approval on your phone after the password. The card marked "Sign-in step" is for that ([how it works](browser.md#when-the-website-asks-for-a-second-step)). It looks like the other secure cards, but **Omnipus saves nothing you enter there**: it passes the code on to the page and writes it into no conversation, result, log or audit entry. The audit log notes only what became of the card. The code is not added to the values that are masked elsewhere, because a short number would hide unrelated text.

The code is typed only into the field and on the website (same scheme, host and port) the card was opened for. While the code stands on the page, the agent can read it there, and page text, a screenshot or a recording made at that moment can contain it.

In a chat of the web app, every agent that may type in the browser, or wait for a page, can raise this card, helpers too. It doesn't need the permission for `request_secret`. A helper's card appears in the main chat with the helper's name.

### Saving is separate from selecting

The card saves a new version; it does not itself change a provider, connector or channel. The agent must use that integration's configuration tool, with the stored **reference name** and your approval. Those tools refuse secret values in their inputs. Plaintext entry remains available in Settings.

| Integration | What the agent selects | What is checked before saving the change |
|---|---|---|
| Model provider | `configure_provider` with `api_key_ref` | The provider, effective endpoint, protocol and API-key field match the card's destination. An endpoint-only card is restricted to that exact endpoint. Every affected provider row is checked. |
| MCP server | `add_mcp_server` with an `env_refs` map | The server name, transport, executable, ordered arguments, URL and specific environment-variable name match the card's destination. Only the named reference entries are attached. |
| Channel connection | `configure_channel` or `connect_channel` with fields such as `token_ref`, `bot_token_ref` or `app_secret_ref` | The exact connection instance, its platform account and settings, and the credential field match the card's destination, checked against the connection as it will be saved. Which workspace and agent the connection answers for, and whether it is enabled, are not part of the card's destination: they are routing, which you approve on the `connect_channel` step itself. A change of account or settings that would redirect a retained credential is refused too. |

A reference name alone is not permission to use a secret elsewhere. An unknown, unavailable, unbound or mismatched reference is refused without changing the integration or the stored value. If the destination changed, establish the new destination in Settings, then ask for a new card. Selecting a replacement leaves the earlier stored version intact.

These are shared installation settings. The agent first reads the current entry and confirms the proposed change with you. If Settings or another agent changes that entry before the write, the tool refuses the stale revision. Re-read, review and confirm the new plan before retrying; do not replay the earlier approval blindly. Saving the card is not approval for this later configuration change.

### Adding a new MCP server that needs a secret

For a new stdio MCP server that needs an environment-variable secret, the non-secret server description must exist before it can be shown on a card. This environment-secret flow does not support HTTP or SSE servers:

| Step | What you should expect |
|---|---|
| 1. Save the non-secret server description | Approve the stdio server's executable and arguments. The server entry is saved and a connection is attempted. A server that needs a secret may not connect yet: the entry remains saved, but credential setup is unfinished. |
| 2. Submit the secure card | The agent requests the environment-variable secret for that saved server. Submit saves a version and returns only its reference name to the continuation. |
| 3. Approve reference attachment | The agent re-reads the server's revision, confirms the attachment and calls `add_mcp_server` with the reference map. This attaches references to the unchanged server; it is not a general update command. |
| 4. Read the connection result | Omnipus attempts live reconciliation and reports the connection status. A saved reference is not proof that the server connected or that its tools work. If live reconciliation fails, the result is **saved but not working** with the failure reason, even when the server is still connected with its previous configuration. Tools still require their normal assignments and policies. |

Attaching references does not enable a disabled server, change the global MCP switch, replace omitted references, or alter its executable, arguments, URL or policies. Omitted description fields mean unchanged; supplied description fields must match the saved destination. A changed server revision requires a new confirmation, and a changed destination requires a new card.

Cancelling the card leaves the non-secret server entry in place and stores no secret. Stopping after submission leaves the new version stored but does not attach it automatically. You can continue the setup later with a fresh confirmation or remove the server deliberately; Omnipus does not silently roll it back or remove and recreate it.

### Private variables for one agent

An agent can also ask for a **private variable**: a named secret, such as `WEATHER_TOKEN`, that only that agent's own commands receive. It belongs to one agent in one workspace. Mia's `WEATHER_TOKEN` in Sales is not visible to Ray in Sales, and not to Mia in Marketing (Marketing can have its own value).

The card shows the owner as "Mia in Sales" and the variable name. Omnipus can request a private variable for another agent, but only for an agent that is a member of that workspace.

| What you should know | Details |
|---|---|
| Promise | Never typed into the chat, never in tool arguments, hidden in output where possible; **a command you let the agent run can still reveal it**. Output filtering hides the exact value only: a transformed copy (for example base64) is not guaranteed to be hidden. |
| Where it is available | Only as an environment variable in that agent's own commands in that workspace: `bash` (foreground and background) and `environment_setup`. It is added after Omnipus's own environment settings, so the document toolchain does not remove it. It is never placed in the gateway's own environment, and external-program workers do not receive it. |
| Names | Uppercase letters, digits and `_`, 1 to 64 characters, starting with a letter. Names Omnipus sets for commands are refused, with the reason: for example `PATH`, `HOME`, `TMPDIR`, `HTTP_PROXY`, `PIP_CACHE_DIR`, `PYTHONPATH`, `NODE_PATH`, and any name starting with `LC_`, `XDG_`, `OMNIPUS_`, `LD_` or `DYLD_`. |
| Replacing it | Submitting a new value on the owner's card takes effect at once for the next command, with no second approval. The previous version stays stored and listed as superseded. Only Omnipus can switch an agent's variable back to an older version (`select_secret_version`), and it asks for your approval first. |
| Turns started by a channel person | Private variables are **not** added to commands in a turn that read a message from someone on a connected channel, unless you marked that variable "available in channel conversations". This is off by default; only a signed-in web user can change it, and each change is recorded in the audit log. |
| If it cannot be read | The command still runs without it, and the result says which private variable could not be read. Replace it on a new card. |
| If the workspace is deleted while a card is open | The card saves nothing and says so. The same goes for a website login. |

### Website logins

When an agent needs to sign in to a website, it asks with a secure card for a **website login**: a user name and a password for one website. You do not type them into the chat.

| What you should know | Details |
|---|---|
| What the card shows | **Used only for · Website login**, the website, the agent with its workspace, and the name of the login. Without another name it is called "Main account" |
| Who it belongs to | The agent that asked, in this workspace, for this website. Another agent does not get it, also not when it works as a helper |
| What counts as the same website | Exactly the same scheme, host and port. `https://shop.example` is not `https://www.shop.example`, `http://shop.example` or `https://shop.example:8443` |
| What you enter | A user name of 1 to 200 characters, shown while you type, and a hidden password. The card checks their length before saving |
| Replacing it | Fill in a new card for the same website and name. The new login replaces the old one |
| A code or an approval as second step | A card **Sign-in step** asks for it. Omnipus puts the code straight into the open page and does not keep it: not in the vault, the chat, the logs or the audit log. While the code stands on the page, the agent could read it, and a screenshot or a recording could show it. See [the second step](browser.md#when-the-website-asks-for-a-second-step) |
| Scheduled tasks | A task that runs by itself may use a login only if you [approved it for that task](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website). A helper that such a task starts cannot use it |
| Deleting the agent or the workspace | Deletes the logins with it |

The passwords are kept in the encrypted vault. The user name is not treated as a secret: you and the agent can see it in the list of secrets. On profiles with [Private secrets](agents.md#private-secrets), find website logins in the **Tools** tab.

Omnipus does not pass the password on itself, but an agent working on that page could see it, for example with a script. Agents using this workspace's browser share an active sign-in until someone signs out, the website expires it, or an agent loads or clears a kept sign-in for that website. How signing in works, and how an agent keeps a signed-in website for later, is under [logins in the live browser](browser.md#logins).

The audit log records who did what with a login; the entries are under [how to review security activity](#how-to-review-security-activity).

### Listing and removing secrets in chat

Agents see stored secrets by **reference name**, never by value. `list_secrets` shows each entry's reference name, kind, version, destination, the integrations that use it, and whether it is in use; an ordinary agent sees only its own private variables and website logins in the current workspace, while Omnipus sees every stored reference. A website login is listed with its website, name and user name. Entries saved through Settings (or by boot configuration) are listed too, with the kind **unbound** and the destination **Stored in Settings; no recipient recorded**: no recipient was recorded for them, which says nothing about whether they are used. Their consumer list shows which integrations use them; one with no consumers is shown as stored, not in use. Omnipus sees their names, never their values, and can remove them by name.

Only Omnipus can remove a secret, with `remove_secret`, and you approve it first. The approval card lists every integration that uses the reference before anything is deleted. Removing a reference that is still in use is allowed: after removal the configuration is reloaded, the integrations that used it stop using it and show as degraded, and the next start keeps running with them degraded until you give them a new secret. The result reports three separate facts — whether the value was durably deleted, what changed for running connections, and whether the configuration still starts. Removing an older version that a replacement superseded leaves the current version working. Each removal is recorded in the audit log as `secret.removed`, without the value.

## How to manage saved secrets

1. Open **Settings**, then select **Keys & secrets**.
2. Find **Credential Vault** and select **Add key**.
3. Enter a key name and its value, then select **Save**.
4. Re-type your password if Omnipus asks you to confirm the change.
5. To remove a saved secret, select its remove button and confirm **Remove**.
6. To replace the vault's master protection, select **Rotate master key**, enter a new passphrase, and select **Rotate**.

Omnipus stores credential values in an encrypted file. Settings refer to credentials by name instead of storing their plain values. On a fresh installation, Omnipus creates a master key and warns you to back it up. If you lose that key, existing credentials cannot be recovered.

Rotation re-encrypts the whole vault with the new passphrase. Back up the new passphrase because Omnipus needs it to unlock the vault later.

If one saved entry is damaged but another entry can still be decrypted, the gateway keeps running. This also applies when the damaged entry is used by a provider, mailbox or channel, during startup, configuration reload or a Settings update. The affected integration cannot use that entry; the server log names its reference at error level so you can repair or re-enter it. Other readable entries remain usable, and detecting damage does not rewrite the vault. A locked vault, an unreadable vault file, or a nonempty vault with no decryptable entry still stops startup or rejects the update. If the master key may be wrong, restore the correct key before re-entering secrets.

Each stored value is encrypted together with the name it is stored under, so a value cannot be moved from one entry to another and still open.

Normal credential reads use the name-bound version-2 format. Unlock can convert a version-1 vault before use: it authenticates every entry, binds each value to its name and replaces the complete file atomically. Key-file mode keeps the master key; passphrase mode derives a key with fresh random salt. After replacing the credential file, Omnipus attempts to save `credentials.json.migrated`. If writing that marker fails, it logs a warning; the conversion still succeeds. It then emits `credentials.store_migrated`, with counts but no entry names or values. Without the marker, a restored version-1 file can be converted again. When the marker is present, a version-1 file is refused rather than converted again.

**Conversion cannot authenticate the names in an unbound version-1 file.** A swap inside that file is indistinguishable from its genuine layout and is carried into the name-bound format. Someone who can write to your Omnipus home folder and still holds a version-1 copy encrypted with the current master key or passphrase can:

1. swap values inside that copy,
2. delete `credentials.json.migrated` (it sits in the same folder, so the same person can delete it), and
3. restore the substituted copy.

The next unlock can then convert it and retain the swap. When present, the marker stops accidental or careless restores; it is not a defence against someone who can replace both the credential file and its marker. This risk lasts for the lifetime of the secret that opens the version-1 copy, not just one unlock.

| How your vault is opened | How to close the version-1 restore risk |
|---|---|
| Passphrase typed at start-up | Run `omnipus credentials rotate` and choose a new passphrase. Fresh salt prevents mixing entries from before and after conversion, but only changing the passphrase prevents a whole version-1 copy from opening. |
| Key file (`master.key`, `OMNIPUS_KEY_FILE`) or `OMNIPUS_MASTER_KEY` | Change the master key. No command performs that change while retaining key-file mode and all stored values. Stop the gateway, make a trusted backup, replace the key, remove `credentials.json`, start again, and re-enter each credential. Until then, protect version-1 copies of `credentials.json` in backups and sync folders as carefully as the key itself. `omnipus credentials rotate` also works, but it switches the installation to a passphrase that must be entered at every start, which does not suit an unattended server. |

If any entry cannot be authenticated during credential-file format conversion, the source file is left unchanged and the gateway does not start. The error names each entry at fault. See [troubleshooting](troubleshooting.md#credential-file-format-or-authentication-errors).

## How to review security activity

1. Open **Settings**, then select **Protection**.
2. Find **Audit Log** and select **View Log**.
3. Filter entries by event or decision to narrow the list.
4. Check the chain status. **Chain verified** means the displayed log passed its integrity check.

The viewer reads the log again each time it opens, so an entry written just before is listed, and refreshes every 30 seconds while open. The log includes security events, policy decisions, and tool executions. It can show security-setting changes with their previous and new values, whether the value is text, a number, on/off, a list or a group of settings; a value that was not set shows as **(not set)**, and an empty text value as **(empty)**. If the viewer cannot read an entry, it does not list it, but it says how many entries it could not read, for example **1 entry could not be read and is not listed.**, and counts them in the total under the list.

An entry that carries details has an arrow; open it to see them. An external-worker run (event `external_cli.run`) shows its values in a **Fields** block: the program, the flags dropped from the agent's own flags (`agent_flags_dropped`) and, when they were used, the standard parameters (`preset_args`) and the model option dropped from them (`preset_flags_dropped`). In the audit file they are stored under `fields`. A **Send a test message** entry (event `executor.smoke_test`) shows the program and, when used, the standard parameters and any model option dropped from them, in a **Details** block; in the audit file they are stored under `details`. The audit file (by default `~/.omnipus/system/audit.jsonl`) holds one entry per line, and the web app's audit endpoint `GET /api/v1/audit-log` returns up to the newest 100 entries. In the event filter, a long event name wraps onto a second line instead of being cut off.

Before an entry is written, Omnipus replaces recognised credentials with `[REDACTED]` in the command, tool parameters and event details. Recognised formats: `sk-…` and `key-…` keys, `Bearer …` tokens (in any letter case), GitHub `ghp_…`/`gho_…` tokens, Slack `xoxb-…`/`xoxp-…` tokens, AWS access-key IDs (`AKIA…`/`ASIA…`), Google `ya29.…` access tokens, JSON Web Tokens, and the password in a web address, such as `https://user:PASSWORD@host` or `redis://:PASSWORD@host` (only the password is replaced). A value is also replaced when its field is named exactly like a secret (`password`, `token`, `api_key`, `authorization` and a few similar names). This is always on and cannot be switched off. Email addresses are kept, so mail recipients and message IDs appear in full. Anything else is not caught: a plain password typed as a command argument, a raw `/` or `@` inside a web-address password, a scheme-less `user:pw@tcp(…)` connection string, an AWS secret access key, a GitHub fine-grained token (`github_pat_…`) or a Google API key (`AIza…`).

The audit log records browser action attempts, not proof that each action finished. Files, recordings and website logins also have these entries:

| Event | When | What it names |
|---|---|---|
| `browser_upload_file` | Files were attached, or refused | The files and the website |
| `browser_download` | A download in an agent's tabs ended, was refused or broke off | The file, its size, the website and, if it failed, the reason |
| `browser_recording` | A recording began or ended | Its folder, and the host of the page the tab showed at that moment (empty when there was none) |
| `browser_person_input` | A person used the browser through its panel, or tried to where people can only watch. Written once per connection, at the first thing that reached the browser, tab buttons and the address bar included, also when a later step then failed; and separately once per connection for the first refused try. Moving the mouse alone is not written | The person and the group of tabs of that first act; for a refused try the reason `watch_only`. Not what they did or typed, and not the page's address |
| `browser_password_filled` | A password fill was sent; check the result if completion is unconfirmed | The website and the login's name |
| `browser_login_saved`, `browser_login_loaded`, `browser_login_cleared`, `browser_login_deleted` | A saved sign-in was stored, loaded or deleted, or the browser was signed out | The website; the saved name except for Clear |
| `task_login_approved`, `task_login_removed` | A change to a task added or removed an approval | The person who saved it, or the agent whose change ended the approval; the task, the website and the login's name |

These browser entries describe the action, not password, sign-in code or cookie values.

Logs written before this redaction was switched on (issue #914) are not rewritten. They may contain credentials typed into shell commands. If that matters for your installation, rotate those credentials.

Every `grep` search that runs adds one `path.search_roots` entry, however many files it matched. Expanded, it lists the folders searched and the folder the agent asked for. It never contains the search term or any file content. A `grep` refused because of the folder it named adds a `path.access_denied` entry with the tool, the path and the reason, the same as a refused `read_file`.

## Signed-in browsers

You can be signed in on several browsers at once: a laptop, a phone and a tablet, for example. **Settings → Sign-in** lists them (see [settings](settings.md#sign-in)), with this browser first.

| Rule | What it means |
|---|---|
| Up to 10 browsers | Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. Omnipus remembers the last use only while the server runs, so after the server restarts, browsers not used since then are ended first, earliest sign-in first. |
| 24 hours | A sign-in lasts exactly 24 hours from the moment you signed in. Using it does not extend it. |
| Sign out ends this browser only | **Sign out** in the account menu ends the browser you are using. Your other browsers stay signed in. |
| App tokens are separate | Ending a browser session from the account menu leaves app tokens alone. Signing in makes no app token, in the browser or through the API (`POST /api/v1/auth/login`); a sign-in with a local account (username and password on this server) removes the ones that earlier versions made for that account at sign-in. The token `omnipus onboard` showed for your account and the one in the file `cli.token` keep working. |
| After an update | A browser that was signed in before this release signs in once more. Old sign-ins are not carried over. |

### End a browser you no longer use

Open **Settings → Sign-in** and press **End** on that browser's row, or **Sign out other browsers…** to end every browser except this one. Both act at once after a confirmation.

When a browser is ended:

- Its next request and its live connections lead it to the sign-in screen. Its live connections close within 15 seconds.
- Its temporary preview links (Library documents, mail, attachments) stop working. What it already downloaded stays on that device; ending it cannot take that back.
- Messages it had not sent are not kept, because the ended browser may be the one that was lost. The sign-in screen says "You were signed out of this browser." and how many messages were not kept, or may not have been sent; check the chat before sending one of those again. After signing in, the browser returns to the place it was on.

If that browser's page is reloaded by hand and the browser keeps no site storage (for example a private window with storage blocked), it forgets those counts and its place, and the sign-in screen opens on the home page with no notice.

### If you lost a device or someone else has a sign-in

| How you sign in | What to do |
|---|---|
| A local account (username and password on this server) | Sign in, choose **Sign out other browsers** in Settings → Sign-in, then change your password. Changing the password ends every sign-in and every app token, and stops the old password from signing in again. |
| Through omnipus.ai (desktop app, hosted) | Sign in, choose **Sign out other browsers**, and secure your omnipus.ai account with its own settings. Changing the omnipus.ai password is not known to end sign-ins on this server, so do not rely on it. |

### When an answer does not arrive or the server cannot save

The section, and the account menu's **Sign out**, wait at most 15 seconds for the server. When no answer arrives, the screen does not know whether the action happened and says so; the Sign-in list then reloads and shows the current state.

When the account menu's **Sign out** gets an error answer or no answer, the sign-in screen says that this browser's sign-in may still work. To end it for sure, sign in and choose **Sign out other browsers** in Settings → Sign-in.

If the server cannot save that a browser was ended, it answers with an error, but the ended browser is refused at once and is no longer listed. The next successful save of any sign-in change removes it for good. If saving keeps failing and the server restarts before any save succeeds, that browser can sign in again until its 24 hours have passed.

### Where sign-ins are kept

Sign-ins are kept in their own file, `browser_sessions.json` in the Omnipus home folder, not in `config.json`. Agents cannot read it, and no tool can read or change sign-ins. Deleting the file signs every browser out; they all have to sign in again. The supported ways to end sign-ins are **Sign out other browsers** and changing the password.

## Mail metadata and temporary previews

When you add an [email mailbox](connectors.md#how-to-add-an-email-mailbox), Omnipus keeps a small private cache so the mail panel opens quickly. What it holds is narrow: folder names, roles, and counters — encrypted at rest inside Omnipus's data directory, in a storage area named after a random identifier that never contains your address or folder names. Message lists, senders, subjects, and bodies are never written to disk; they live in memory only while you are viewing them. A **cache unavailable** warning means Omnipus could not prove that its own protections hold on your install (for example a disk or permission failure) — it is not a prompt to configure anything external, and mail keeps working live while the warning shows.

The application refuses to write the mail cache if it cannot protect that private storage from being captured by version control in the data directory. Deleting a mailbox (or disabling it) erases that cache and the watching state; if a delete step fails, the removal reports **cleanup pending** with a retry key rather than claiming success, and the cleanup operation can finish the job afterwards. Removing the cache never deletes mail on your mail server, and it never touches files you saved from mail into a workspace — those are ordinary workspace files. Cache loss does not delete server mail; losing the credential master key can still make credentials unrecoverable, per ["How to manage saved secrets"](#how-to-manage-saved-secrets).

Message previews are metadata-only: opening a preview issues a permission token that stores no message content. Every time a preview renders — the message view, each inline image — Omnipus fetches that piece fresh from your mail server within that one request, through the same shared connection pool and rate budget as the rest of the panel; nothing is kept after the request, the response is marked no-store, and remote images load only from the addresses that fetch recorded, only when you chose **Load images**. Attachments you open are fetched piece-by-piece rather than as whole messages, previews are capped at 25 MiB (use **Download** for larger files), and the preview controls — session limits, revocation whenever a browser's sign-in ends (Sign out, End, Sign out other browsers, a password change, the 11th sign-in or the 24 hours running out; see [Signed-in browsers](#signed-in-browsers)), identical "not found" answers — apply throughout. Files you explicitly **Save** from mail become ordinary workspace files under the normal workspace rules; the temporary-preview restrictions end at the save.

## What child programs can see

When Omnipus starts another program — the managed browser, a process hook, a git command, a connected (MCP) server, a media transcoder, or any command an agent runs — that program does **not** receive Omnipus's environment. It starts from a fixed allowlist instead: the basics a program needs to run (`PATH`, `HOME`, `USER`, terminal type, language and locale settings, temp folder, proxy settings), your `XDG_*` folder settings, and anything you explicitly forward by naming it with an `OMNIPUS_CHILD_` prefix (for example `OMNIPUS_CHILD_MYTOOL_TOKEN`). Everything else — saved provider keys, mailbox passwords, the master key, any unrecognised name — is left out. If a feature needs to give a child one specific extra value, that value is named explicitly in the code that starts the child, never passed wholesale. One override exists — **God Mode** (third exception below).

Three named exceptions:

- **Gateway restart.** When the command line (`omnipus start`) or the desktop launcher starts the gateway in the background, the new gateway receives its own data-directory location and, if you started the current process with them, the master-key or key-file value and the web token — those are its own unlock and login values, and without them a headless restart could not open your saved credentials. No other value is forwarded.
- **External CLI workers.** The external command-line workers (Claude Code, Codex, opencode runs inside an isolated workspace) also receive the provider login values their CLI needs — for example `ANTHROPIC_API_KEY` or `CODEX_HOME` — because their job is to authenticate to your model provider. This is the documented runner credential path; the general gateway secrets stay excluded there too.
- **God Mode.** While God Mode is on (Settings → Protection), the programs your agent's `bash` commands start — foreground or background — and the runs of the `environment_setup` tool receive your **full gateway environment** instead of the allowlist. That includes your saved provider API keys and mailbox passwords. This is an accepted risk: God Mode means full trust, and its documentation says that God Mode programs see your keys. One limit survives even here: the three gateway boot values — the master-key and key-file variables and the web token — are still withheld from these programs. When God Mode is off, and for every other starter (browser, hooks, git, MCP servers, transcoders, the launcher), the allowlist is all a child ever gets.

## How program tokens are hidden

A connected program's token (see [Settings → Programs](settings.md#programs) and [tools](tools.md#connected-programs)) reaches the agent's command, so the command's output could print it, for example `gh auth token` or `env`. Omnipus hides it where the output is produced, before anything else sees it:

- **At the source.** Each output stream (standard output and standard error) of every program that receives program tokens is filtered as it is written: `bash` in the foreground, in the background and in God Mode, `environment_setup`, the token check in Settings → Programs, and the `git --version` check. The filter runs before output is shortened, saved, read back by the agent, shown in the chat or written to logs, so no later step ever holds the token.
- **Parts count too.** Any run of 8 or more characters that equals part of a current program token, or of a token that was replaced or disconnected since Omnipus started, is replaced by one `[FILTERED]`. A whole token, a token cut short, the end of a token and repeated copies each become a single `[FILTERED]`. Output split across many small writes is handled the same way: the filter holds back at most the last 7 characters until it knows whether they start a token.
- **Background commands.** When a background `bash` command finishes, its result is shown in the chat and kept in the chat's history, with tokens already hidden. A result with a non-zero exit code is shown as an error. If an earlier read of the command's output already showed the `[FILTERED]` replacement, the finish message says "Output read earlier showed [FILTERED] where a login was hidden." instead of repeating that output.
- **Always on.** This filter works regardless of the general secret-filter switch and its minimum length setting, and in God Mode too. The general filter still runs later as a second layer.
- **Second pass on everything the agent and you see.** Every tool result (including a file `read_file` returns), the messages shown to you in the chat, background-command results and their notices, and the gateway log also pass through an always-on check that replaces any whole current or replaced program token, as written or in its escaped spellings inside text and JSON, with `[FILTERED]`. It runs before results are shortened, saved to the chat's history or sent to the model, and it does not depend on the general secret-filter switch. Tokens saved before a restart are known to it from the start.
- **Separate from the credentials page.** A program token is managed only under Settings → Programs or through a program card in the chat. The general credentials page, its API and the agents' secret tools cannot change or remove it. Names that start with `program.` are reserved for program tokens: the credentials page and its API refuse to create one, and a credential with such a name that was not saved through Settings → Programs is never used as a program's token.

Limits of the filter:

- **Changed forms are not recognised.** A token that the command changes before printing it (encoded in base64, reversed, split with spaces, hashed) is not hidden.
- **Files are not filtered.** A command that writes a token into a file puts the real token in that file. When a tool later reads the file, the second pass above hides a whole token in the result, but not a part of one.
- **Pieces shorter than 8 characters are not hidden.** For example, a program that prints only the first 4 characters of a token shows them.
- **Rare false matches.** An ordinary run of 8 or more characters that happens to equal part of a token is hidden too. For tokens made of random characters this practically never happens. A token with little variety (for example `aaaaaaaa1`) can hide matching ordinary output, such as a line of `a`s.
- **Replaced tokens are remembered until restart.** After a restart, a token you replaced or disconnected before the restart is no longer filtered by these layers. The current token of every connected program is.

## Chat links and opening the Library for you

Agents can point you at files in two ways. Both open a viewer only: they never give an agent, or you, access to a file you could not already open.

| Feature | What it does | Limits |
|---|---|---|
| Chat links | A file an agent mentions in web chat can be a link (`omnipus://file/<workspace>/<path>`) that opens the Library at that file. | Produced only in web chat. Telegram, email and other channels get the file name, never a link, so no workspace name leaves Omnipus. A file outside every workspace Library is shown as its full path with no link. Clicking a link opens the Library with your own Library permissions. |
| `show_to_user` | An agent asks the Library beside your chat to open a file. | Main agents (Mia, Jim and main agents you create) have it by default; worker agents and Omnipus do not. It works only in your own web chat, never from a helper the agent started, and only for a file in that chat's own workspace or its mounted folders that the agent is allowed to read and that can actually be opened. |

When `show_to_user` is called:

- **It opens by itself only while you are looking at that chat.** "Looking" means the browser tab is visible and that chat is on screen. Otherwise the chat shows an **Open in Library** notice and nothing opens until you click it.
- **Unsaved Library edits are never discarded.** If the Library has unsaved changes, you get the notice instead; clicking it asks before leaving your edits.
- **It happens live only.** The request is not saved in the chat history, so reloading the page or reconnecting never opens anything.
- **It is rate-limited.** At most 5 calls per minute in one chat. A call refused for another reason does not use up any of the five.
- **Refusals do not reveal what exists.** A file that does not exist, a file the agent may not read, a protected file such as Omnipus's master key, and the workspace root all get the same refusal text. One exception remains: a link (symlink) inside the workspace that points at a protected file can get a different refusal while that file is missing than once it exists. Neither answer reveals the file's contents.
- **Audit entries.** Each `show_to_user` call writes a `tool_call` audit entry with the agent, the outcome and a reason code. Success uses `ok`. Refusals use `outside`, `other workspace`, `denied-or-missing`, `no workspace`, `delegated session`, `wrong channel` or `rate limit`, and two internal failures use `policy_unavailable` (the turn's file permissions could not be worked out) and `request_id_unavailable` (no random request id could be created). A successful entry also records the workspace and the Library path; a refusal entry never records the reference the agent sent. If writing the audit entry fails, the gateway logs that failure.
- **It shows the Library's existing preview of that file.** It adds no new way of displaying files.

**What the agent learns about you.** On each web-chat turn the agent sees one line, `User watching: yes` or `User watching: no`, about that chat only. It does not learn which device or how many tabs you have. Each open tab tells Omnipus about the chat it shows. A tab's report lasts 45 seconds unless the tab refreshes it, and ends when the tab closes. Two current limits of this signal:

- The server accepts a report for any chat the connection is allowed to open, not only the chat it is attached to.
- Switching to another chat without the tab sending a "stopped watching" report leaves the old chat marked as watched until the report expires.

So `User watching: yes` can occasionally be stale. This affects only what the agent is told. Whether the Library opens is decided again by the tab itself when the request arrives.

## Checking an external command-line program

**Check** under **Settings → Third-party agents** (`POST /api/v1/system/cli-validate`) runs the program at the path entered in that tool's **Program path** field, exactly as entered, with `--version` to read its version. It saves nothing.

Only a signed-in person can use it: the request must come from one of the configured user accounts. Requests made with the command-line token, while development-bypass mode is on, or with the legacy `OMNIPUS_BEARER_TOKEN` when no user account exists are refused with HTTP 403 before the request is read or any program starts. Settings then shows an error notice. The check itself never saves a program path or an agent, and **Save** works without it.

Before starting anything, Omnipus checks the program file with the same check that **Settings → Third-party agents** and every run use. The path must be absolute. Omnipus follows every link on the way to the real file and refuses the path — reason **path-not-allowed**, with a message naming the program and the failed check but no path, nothing started — when:

- the file, any link on the way, or the folder holding such a link, is inside the Omnipus data folder, an agent's working folder, a workspace, a workspace mount, any extra folder the sandbox lets agents write or the per-user temporary folder (places agents can write) (the check asks the filesystem whether two names are the same folder, so a different spelling the volume treats as the same — letter case, or an accented name such as `Café` written in its composed or decomposed Unicode form on macOS — is refused too);
- the list of those places cannot be read completely — for example a workspace's mount record is unreadable — because then the check cannot tell what is safe (the message names the check `location_unverifiable`);
- the file is not a regular file, or — on Linux and macOS — the account running Omnipus cannot execute it. On Windows only the regular-file and extension rules are checked before launch; if Windows then refuses to start the program, the result is **handshake-failed**, not **path-not-allowed**.

These program-check refusals never include a file path or operating-system error. Run refusals, command-preview errors and **Check** notices name the program and failed check. A Settings save explains the reason in plain words; its response carries the program key and failed check separately in `details.cli` and `details.check`. The path and system details are recorded only in the server log. The runner connection check treats a program that passed these checks the same way: if it cannot start or reports no version, its result is fixed text, and the program's output stays in the server log.

The check only asks whether an agent could have planted the program. It does not check who owns the program or who else can change it: like any program you run yourself, keeping the CLI and its folders protected is your responsibility.

On Windows the path must be a full drive or network (UNC) path to an `.exe`, `.cmd` or `.bat` file, without short `8.3` names (such as `PROGRA~1`) or alternate data streams. **Windows junctions are not followed yet:** a program reached through a junction (a Windows folder link) that points into an agent-writable folder is not recognised as being there. Use the check on Windows only for programs installed outside agent folders and reached without junctions.

When the check passes, Omnipus runs exactly the file it checked, by the same path, with no further lookup — on Linux, macOS and Windows alike. An empty or whitespace-only path is reported as **missing-binary** and nothing starts; any other path is checked exactly as given, surrounding spaces included. Passing the check does not sandbox the program: external command-line workers run outside the Omnipus sandbox (see [sandbox limitations](operations/sandbox-limitations.md#external-command-line-workers-run-outside-the-omnipus-sandbox)).

## Settings stored by a release before Skills & Tools

Omnipus does not convert settings stored by an older release when it starts. A missing setting gets its fresh-install default.

- **Trust.** Skill trust is **Allow**, **Ask** or **Deny**. A missing or empty trust value means Ask.
- **A permission value Omnipus does not recognise reads as Deny.** This covers skill trust, the global permission of a tool, service or skill, and an agent's own tool and skill permissions. Any other text counts as unrecognised, for example the older trust words `block_unverified`, `warn_unverified` and `allow_all`, a different letter case such as `Deny`, a typo or an empty permission. For the `Skill` tool only `allow` is recognised, so a stored `ask` or `deny` there also reads as Deny and the agents it applies to load no skill through it. Omnipus still loads the file, shows Deny for that setting and acts on it exactly as a stored Deny: for trust, every unverified install and load is refused. God Mode lifts a global Deny as usual, but never trust or an agent's own value. Each load of the file logs one error line per such value, naming the file and the setting, for example: "Unrecognised permission value in /home/mia/.omnipus/config.json at sandbox.skill_trust; Omnipus treats it as Deny until it is saved again." The line never repeats the stored text. The file keeps the value until you save that setting again; the audit entry of that save records the old value as `unrecognised`.
- **A settings file that cannot be written.** If Omnipus cannot write `config.json` (for example its folder is not writable or the disk is full), it logs an error naming the file and keeps going with the stored values plus the defaults for missing settings, in memory only. A save made in that state is reported as not saved: "Not saved: the settings file could not be written."

**Edit settings files by hand only while Omnipus is stopped.** This covers `config.json` and the agent files under `entities/agents/`. Omnipus reads and writes them under its own locks, and a hand edit made while any Omnipus process runs can be overwritten or can overwrite a change Omnipus just saved.

## Notifications

Notification titles and bodies are masked before they are saved and before they are sent to your browser. Masking replaces each recognised secret with `[redacted]`. It recognises:

- every secret value saved in Omnipus that is longer than 3 bytes, also when it appears split across lines or by spaces (a saved value of 3 bytes or fewer is too short to mask without hiding ordinary words, so it is not masked as a saved value);
- authentication carriers: the rest of an `Authorization:` or `Proxy-Authorization:` header line; the whole word after `Bearer`, however short; the word after `Basic` when it looks like a credential (it decodes to a `user:password` pair, contains a digit, `+`, `/` or `=`, or mixes lower case with a capital after its first letter), so ordinary phrases such as "Basic settings" stay as written; and the value of a secret-named field such as `"api_key": "…"` or `token=…` — a text value (escaped quotes inside it included), a number, another plain value, or a whole list or object, also when the JSON is quoted inside other text;
- key-shaped tokens such as `sk-…` keys and JSON Web Tokens;
- partial key echoes that start with a known key prefix (`sk-`, `sk-ant-`, `sk-proj-`, `sk-or-`, `xai-`, `gsk_`, `AIza`, `ghp_`, `github_pat_`, `hf_`);
- long opaque values: 24 or more letters, digits, `-` or `_` that mix letters and digits;
- the name and password in a web address written in the usual way, as in `https://name:password@example.com:8443`; the host and the port stay visible, unless the host name itself holds one of the long values above.

Text that is shortened for a notification, such as a long command in an approval or a long goal, is masked whole before it is shortened, so a cut never leaves part of a secret behind. If masking fails, the text is left out rather than shown unmasked: the title falls back to the kind's plain label and the body is dropped.

**Limit.** Masking recognises known key shapes only. A short fragment with no known prefix — for example the last few characters of a key, such as `…a1b2c3` — cannot be told apart from ordinary text, so it is not masked and is shown as it was received.

**Deletion.** Notifications are deleted for real, not hidden: an entry is removed from disk when you delete it, when you clear all, and when it is 30 days old. Each account keeps at most 50 entries; when there are more, the oldest handled or informational entries are removed first, and an approval, question or paused goal that is still waiting for you is never removed this way. Deleting an entry does not answer the request behind it: a waiting approval keeps waiting in its chat.

Each account's notifications are stored in a file named from a one-way hash of the username, inside the `notifications` folder of your Omnipus data folder.

## Helpers that work in an isolated copy

A helper started by `delegate` with `isolation` works in its own copy of one project repository, not in the shared project folder. When to use one, and what the parent agent is told at the end, is in [Agents](agents.md). This section is about what keeps the copy apart from your project and from Omnipus's own files.

- **A copy with its own git data that reads the project's history.** The copy is a separate repository in a folder Omnipus keeps for the workspace's copies, outside the workspace's `work/` folder. It has its own `.git` folder. It does not duplicate the project's history: one line in the copy's git data names the project's store of saved commits (git calls it the object store), and the copy reads the history there. New commits the helper makes are stored in the copy. The helper may read the project's object store and nothing else of the project: not its settings, hooks, branches or files, and it can change none of it, in God Mode too. Your uncommitted changes are not copied. A copy uses the project's history. If the project is moved or deleted, or its old commits are removed by force, the copy's history can no longer be read. Its files stay.
- **The helper works in the copy.** Its file tools, shell commands and installs use the copy as their working folder, under the same tool policy, approvals and kernel sandbox as any other helper. It can commit there, on its own branch `worktree-<session id>`.
- **The copy is checked before every turn.** Before the helper starts, and before each new turn, Omnipus checks that the copy is still a plain copy of its own. The copy folder must be a real folder, not a link or a file. Its `.git` must be a real folder, not a link or a file that points somewhere else. That `.git` folder must not point to another repository's data, its link to the project's history must be exactly the one line Omnipus wrote, and its objects folder must hold no link or special file. If a rule fails, or the check cannot run, the helper does not work in the copy, nothing is brought into the project and the copy is not removed. The message names the reason, for example "its .git folder is a link".
- **Omnipus's own git work is kept apart from the project's settings.** Omnipus uses its own git folder for it and runs none of the project's or the copy's hooks or filters. From the project's settings it takes over only the `origin` address and the commit author's name and email. It passes the saved commits directly between the project and the copy, without a git fetch or push.
- **Only the branch comes back, and nothing is merged.** When a changed copy is successfully handed back, only its branch is brought into the project, and the message names it. Nothing is merged into your branches. Merge the branch in the project yourself; don't run git in the helper's folder. The exceptions and failure messages are listed in [Agents](agents.md).
- **Running git in a project from the work folder.** One plain git command with `-C <project folder>` works on a project repository, for example `git -C my-project merge <branch>`. Chained commands or scripts run from the work folder may be refused. The refusal then ends with: "To work in a project, run one plain git command with -C <project folder>, for example add, commit, merge or pull."
- **Some folders cannot be a source.** `delegate` refuses Omnipus's own record-keeping area, any folder inside the copies folder, and a repository that keeps its git data outside the workspace. The exact refusals are listed in [Agents](agents.md).
- **Omnipus's own record-keeping repository is guarded.** Omnipus checks agents' git commands and refuses those it recognises as changing it, whether or not a helper works in a copy.

## Limits and things to watch

- Security controls reduce risk but do not make every agent action safe. Read approval details before allowing a request.
- **Permissive** sandbox mode observes violations but does not stop them. **Off** removes operating-system protection.
- Kernel-level protection varies by operating system and kernel capability. Trust the status shown in **Settings → Sandbox & network** for this installation.
- On Linux, basic kernel-level file protection is available from Landlock's first interface, introduced in Linux 5.13. Later file and network rights depend on the detected interface. A kernel version alone does not prove enforcement: check the actual status and capabilities in **Settings → Sandbox & network**. See [sandbox limitations](operations/sandbox-limitations.md).
- The Open filesystem model allows agents to read anything your account can read, except Omnipus's own files and other agents' work (see "Omnipus's own files are protected from every agent," above).
- Personal secret folders outside Omnipus, such as `~/.ssh` and `~/.aws`, are not protected from reading and searching yet (issue [#921](https://github.com/elicify-ai/omnipus/issues/921)). See "What reading, searching and listing can reach" above.
- Secret filtering is best-effort and can be switched off. It only knows registered credential values. Rotate a secret if you think it was exposed.
- Removing a credential is permanent. Services that refer to it may stop working.
- Losing the master key makes the encrypted credential store permanently inaccessible.
- Omnipus overwrites the master key in memory at shutdown and when a command finishes, best-effort only — nothing in this programming environment can guarantee that every copy of a value in memory is erased, so a memory dump taken while the key was in use may still contain it.
- **God Mode**, under **Settings**, **Protection**, after Approvals, removes global permission prompts and widens shell access. It keeps the configured shell workspace-path guard, operator deny rules, stricter per-agent settings and protected-path application checks. Kernel protection for internal files requires an enforcing sandbox. Under God Mode the programs your shell commands and `environment_setup` runs start see your full gateway environment — provider API keys and mailbox passwords included — though the gateway boot values stay withheld from them. See "God Mode," above, for exactly what changes, the two-switch (allowed vs. on) model, and what happens when you turn it on or off.

## Related pages

- [tools](tools.md) — understand the capabilities controlled by tool policies
- [agents](agents.md) — set restrictions for one agent
- [connectors](connectors.md) — add services whose tokens are stored as credentials
- [settings](settings.md) — manage the rest of the application settings
- [sandbox limitations](operations/sandbox-limitations.md) — read platform-specific operator guidance
