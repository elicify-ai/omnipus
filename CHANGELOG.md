# Changelog

All notable changes to Omnipus will be documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html) once 1.0 ships.

Pre-1.0 versions are tracked by the active release branch rather than by tagged release, and are subject to change without notice.

## [Unreleased] — `feat/browser-streaming-performance`

### Removed

- **Backup and Restore has been removed from Settings → Data and the API.** Existing backup files on disk are not deleted. Use agent packages (export/import) to move agents between installations; packages are not a full backup of the data folder. (#1919)

### Changed

- **Programs agents installed for one workspace must be installed again.** Omnipus now keeps these programs in its data folder instead of among the workspace's files. Programs installed before this release are no longer used; when an agent needs one, it installs it again with `environment_setup`. The old folders (`.omnipus/env` and `.omnipus-document-cache`) stay in the workspace's files and are no longer used. Programs installed for all workspaces are not affected. (#2295)
- **In Docker, Omnipus now starts with the sandbox in Enforce.** Before, a container without a chosen mode ran in Permissive; the image built from `docker/Dockerfile.heavy` set that mode itself. Permissive does not enforce Omnipus's kernel file or TCP limits. Omnipus's application checks and the container's own restrictions still apply. Now, where the kernel protection is active (**Settings → Sandbox & network** shows it), the operating system limits which files agents' shell commands can change and which ports they can reach, as it does outside Docker. A mode you saved in Settings, `OMNIPUS_SANDBOX_MODE` and `--sandbox` decide as before; in the `Dockerfile.heavy` image a saved mode takes effect for the first time, because the image no longer sets one. (#2338)
  - **Who has to act:** people who run the container with a custom or copied seccomp profile (the list of system calls a container may make) that does not allow `openat2`. In the default profiles we looked at, Docker allows it since 20.10.0 and containerd since 1.5 at the latest. Those of Docker before 20.10.18 and containerd before 1.6 do not allow the calls the sandbox needs; with them, expect only Omnipus's own checks.
  - **How you notice:** Omnipus starts, but a shell command that needs this call does not run and answers "this command was not started: this system does not let Omnipus open the command's folders safely".
  - **What to do:** first choice, update the container software or allow `openat2` in your profile, then create the container again. Last resort, start it with `OMNIPUS_SANDBOX_MODE=permissive`. Omnipus does not switch by itself.
  - **What you lose with Permissive:** Omnipus's file and port limits in the operating system. A command can then read or change any file its account can reach in the container, including Omnipus's stored credentials and other workspaces' files. Omnipus's own checks and the container's limits stay.
  - **Everyone else may notice, when the protection is active:** writes outside the work folder need a grant. For example, connect the folder or add it under **Allowed folders** in **Settings → Sandbox & network** and restart. There is no blanket write grant for shared `/tmp`. With kernel TCP rules active (kernel 6.7 or newer) and Auto network access approved, shell commands can reach TCP ports 53, 80 and 443. They do not inherit the preview port range. With Auto on, some shell commands no longer ask for approval, because the operating system now checks them too. See [Sandbox under Docker](docs/docker.md#sandbox-under-docker).
  - **Connected (MCP) servers:** when Landlock TCP rules are active, locally started MCP servers can reach TCP ports 53, 80 and 443, the configured preview range and the configured service ports. A server for a database on another port, such as PostgreSQL or Redis, then cannot reach it. There is no port setting for a single server. See [Ports a server can reach](docs/operations/tools-configuration.md#ports-a-server-can-reach).
- **There is no longer a computed default for `performance.max_parallel_agents`.** The old default divided available memory by an assumed per-agent cost (~3.5 MB) to pick a number once at startup. Concurrency is now bounded by live available memory at the moment each agent turn is admitted. `0` means *not configured*, not *auto-detect*. An explicitly configured value is unaffected and is still honoured exactly as set. Settings → Performance shows "automatic — bounded by available memory" instead of an integer when nothing is configured.
- **`tools.browser.enabled: false` now switches the browser off completely.** Agents are not offered any browser tool, Omnipus starts no Chrome for browsing, and an open live view closes with a notice. Before, the setting only stopped Chrome from being started in advance. An installation that already has `false` saved loses the browser for its agents with this version, until an operator sets it to `true` in the configuration file. Office and PDF previews are not affected. (#1302)
- **`browser_evaluate` is enabled by default.** `sandbox.browser_evaluate_enabled` is seeded `true` on a fresh install; which agents may call it is decided by tool policy, and Jim holds the only agent-level grant. Note what the JavaScript runs against: a browser holding your live logins. The duplicate, dead `tools.browser.evaluate_enabled` key (and its `OMNIPUS_TOOLS_BROWSER_EVALUATE_ENABLED` environment variable) is **deleted** — it had no effect on anything. An explicitly set `sandbox.browser_evaluate_enabled: false` now survives a config save; previously it was silently dropped and reverted.

### Added

- **You can move one custom agent to another install you run yourself.** `omnipus export` writes one package file (`.omnpkg`). `omnipus import` shows a preview and, after you confirm, adds that agent as a new agent with a new id. `omnipus package inspect` and `omnipus package verify` read a package file without a running server. Built-in agents are never included. An import that does not finish leaves nothing other screens can use, and the next start finishes it or undoes it. Only New mode is available. See [Using the Omnipus command line](docs/using-omnipus-cli.md#how-to-move-an-agent-to-another-install) and [Agents](docs/agents.md#how-to-move-an-agent-to-another-install). (#1094)
- **Each workspace now has its own browser.** A separate Chrome process with its own profile directory, its own cookies and its own logins. A workspace cannot see or use another workspace's; agents on one workspace still share that workspace's browser. This replaces one Chrome shared by the whole installation, and it is what the `browser_list_tabs` and `browser_open_tab` descriptions now tell an agent.
- **Adding an agent to a workspace's team gives it that workspace's live logins.** The workspace browser stays signed in to every site anyone has signed into on it, so an agent you add can act as whoever the workspace is signed in as — including on scheduled and background turns nobody is watching. Only add agents you would trust with those accounts. The team picker says this at the moment you add someone, and removing the agent takes the access away again immediately.
- `tools.browser.idle_close_ttl` — **seconds**, default `900` (15 minutes) — how long a workspace's whole browser may sit with no tabs, no viewer and nothing running before the Chrome process is closed. Its profile stays on disk, so the workspace is still signed in when it comes back. There is no way to switch this off: `0` and any negative value both mean "use the default", never "never close".
- `tools.browser.cache_trim_interval` — **seconds**, default `3600` (1 hour) — how often *closed* workspace profiles are swept for disposable browser cache. Cookies, saved passwords, Local Storage, Session Storage, IndexedDB and a site's own Cache Storage are never touched. Both keys take effect on a settings save, without a restart.
- **Deleting a workspace now deletes its browser profile**, cookies and saved sessions included. Closing a browser for any other reason — it went idle, memory ran short, the team changed, you saved settings, it crashed — keeps the profile, which is what lets the workspace come back signed in.
- `tools.browser.lease_wait` (default 2s) — how long a browser tool call waits for the single-driver lease before declaring contention. Clamped to at most half of `tools.browser.page_timeout`, with a warning naming both keys and both values whenever your configured value is lowered.
- `tools.browser.actionability_gate` (`full` | `visible_only`, default `full`) — a temporary revert switch for the stricter element-actionability check, to be removed once it has soaked.
- A startup warning when running in a container with no memory limit set: available-memory readings then reflect the node rather than the container, and the kernel may OOM-kill the process. Naming the remedy (`resources.limits.memory`). Never a refusal.
- Real memory readers for macOS (`sysctl`), so the memory mechanism is measurable on the primary development platform for the first time.
- **A helper that works in a Git project can get its own copy of it.** When an agent starts a helper in its own copy, the helper works there on its own branch, so the helper, other helpers and you don't change each other's files. When the helper finishes, a copy with no changes is removed; a copy with changes is kept and its branch is added to the project for you to review and merge yourself. Nothing is merged for you. If something still runs in the copy, or the copy cannot be checked, the copy stays and the agent that started the helper is told where it is. This has not been tested on Windows yet. See [Agents](docs/agents.md). (#1979)

### Security

- **The audit log now redacts credentials.** The production audit logger never switched redaction on, so a key or token typed into a `bash`, `web_serve` or `environment_setup` command was written to the audit log verbatim and shown by the audit-log viewer. Recognised credential formats (including passwords in `scheme://user:password@host` addresses) in the command, parameters and details of each tool-call and shell audit entry, and in the fields of structured audit event records, are now replaced with `[REDACTED]` before the entry is written, as are values in those parameters, details and fields whose field name marks them as secret; it is always on, with no setting to disable it. Gateway log lines about a failed audit write that include the command now carry it redacted, and the web_serve preview token is no longer logged. Email addresses are kept, so mail recipients and Message-IDs are still recorded in full. **Audit logs written before this fix are not rewritten and may contain credentials typed into shell commands — rotate those credentials if that matters for your installation.** (#914)

### Fixed

- **Connected (MCP) servers started with `npx` or `uvx` can now store their downloads when the sandbox is in Enforce (Linux).** They could not write to the home folder, so they did not start. When Linux confines a local server program, Omnipus fills missing download settings with paths under `cache/mcp` in its data folder. Your settings take precedence. An empty cache may require another download. Omnipus tries to remove its cache when the server is removed and logs cleanup failures. If a first start fails, choose **Retry**. Permissive and Off are unchanged. See [Where `npx` and `uvx` keep their downloads](docs/operations/tools-configuration.md#where-npx-and-uvx-keep-their-downloads). (#2338)
- **Retry allows up to two minutes for the local probe of a connected (MCP) server**, before 10 seconds, so a first download has time to finish; cleanup and connecting can take longer. If either switch is off, the server's own or the one for all MCP servers, a successful test leaves the server disconnected. Removing a server requests cancellation of its running Retry; Omnipus logs if the test has not ended. If a remote address never answers, Test and Retry now normally report failure after about 12 seconds. (#2338)
- **Python packages can now be installed in the full image** (built from `docker/Dockerfile.heavy`), in a virtual environment: `python3 -m venv`. (#2338)
- **Preview servers can create temporary files when the sandbox is in Enforce.** Preview development servers use a temp folder for their work folder unless the gateway supplies `TMPDIR`. Shell commands use that same folder when their document environment supplies it. (#2338)
- **`omnipus stop` works again after a restart from Settings on Linux.** (#2338)
- **Saving an allowed folder no longer changes the sandbox mode.** In Docker, without a chosen mode, saving a folder in **Settings → Sandbox & network** switched the sandbox from Permissive to Enforce at the next start, without saying so. The mode is now Enforce with and without an allowed folder, in Docker and outside it. (#2343)
- **Long chats no longer end in an error page or show large empty areas while you scroll.** In conversations with many tall and short messages, the chat could keep re-measuring its own rows until the page failed ("Maximum update depth exceeded"), or leave part of the view empty. The chat now measures each row when it is drawn, and measuring a row no longer sets off the next measurement. (#1772)
- **The chat keeps your place.** The message you are reading stays where it is when a side panel covers the chat on a narrow screen and closes again, and when you go to another page and come back with the browser's **Back** button or by selecting the chat again in the sidebar. After opening a different agent chat, the first one opens at its recent end again; a group chat keeps your place when you switch to another group, or open an agent chat, and come back. Before, the chat could jump by several screens. When a message above the view gets longer, the line you're reading no longer disappears for a moment. A chat at its recent end stays there. After a reload, a chat still opens at its recent end. New with this change: in chats with long answers, the text can shift for about a tenth of a second while older messages load. The remaining cases where the text can move are listed in `docs/using-omnipus-ui.md` under *Reading earlier messages*. (#1772)
- **Code in chat messages is readable at once.** Code now appears as plain text until its colors are ready, instead of an empty box, which could make the chat jump. (#1772)
- **Agents can write and delete files in a connected folder or workspace whose path contains a space or another special character.** Shell commands that write or delete by full path now work there: `touch`, `truncate`, `tee`, `mkdir`, `cp` into the folder, `mv`, `rm`, `rmdir`, `unlink`, `shred`, and output with `>` or `>>`. Before, many such names were refused, for example those with a space or brackets. The rest of the command has to be plain: together with `$`, `<<` or a leading `X=1` it is still refused. Files inside a subfolder whose own name ends in a bracket, for example `Copy (2)`, are also still refused. While the sandbox is on, commands still can't change files in a connected folder whose name ends in a space. Rename the folder. On Windows nothing changes yet. (#2305)
- **Settings no longer says a restart is needed for "Shell workspace limit" right after a start.** The running value was read as off while the limit was on, so an unchanged fresh start showed a false restart notice. (#2360)
- **Agents can create files directly in a workspace's working folder again (Linux, sandbox on).** Before, shell commands could only create files inside existing subfolders, and `ls` in the working folder was refused, once programs were installed or document support was in use. (#2295)
- **A plain JSON reply to a streaming request is accepted, and still cut off if it goes silent.** Some providers ignore the request to stream and send one ordinary JSON answer. That answer is now shown. If the provider sends the JSON headers and then nothing — or only part of the body — the same silence limit (`stream_stall_timeout`) ends the call, instead of the turn waiting forever. (#1901)
- **The gateway no longer fails to start (exit code 78) under the strict sandbox on newer Linux kernels (#1909).** On Linux 6.7 and newer the gateway applied its allowed bind-port list before opening the egress proxy's local listener, so on some starts the listener was refused (`egress_proxy: listen tcp 127.0.0.1:0: bind: permission denied`). The listener is now opened first, in enforce mode only, and the operating system thread is pinned across the sandbox step. Sandboxed child processes still cannot bind port 0 or any port outside the allowed list. Troubleshooting: *Exit code 78* in `docs/troubleshooting.md`.
- **An agent removed from a workspace's team loses that workspace's browser immediately.** A chat remembers the workspace it was opened in, and that label outlived the team roster it was written from. The live browser panel re-checked membership and fell back to a workspace the agent really was on; the agent's own browser tools took the stale label at face value with no membership check at all. Two consequences, and the second is the serious one. You watched one browser while the agent drove another, with nothing on either side reporting a problem — and an agent that was **not on a workspace's team got that workspace's browser, and therefore its live logins and cookies**. Reachable by removing an agent from a team mid-conversation. Membership is now re-checked on every resolution, in the one place both the panel and the tools resolve through, so the two cannot disagree. A chat's workspace is a *preference* — it picks between the workspaces an agent is on, and can never reach one it is not on. An agent on no team is refused a browser outright, by both.
- **`tools.browser.cache_trim_interval` now really does take effect on a settings save.** It was documented as needing no restart and needed one. The value reached the browser pool on reload and stopped there: the sweep ran on a timer armed once, at startup, so an operator lowering the interval because their disk was filling saw the setting accepted, saw the new value reported back, and got the old hourly behaviour. The running sweep now re-reads the interval and follows a change within about fifteen seconds — including when the new, shorter interval has already elapsed, in which case it sweeps almost immediately instead of waiting out the old one.
- **The `tools.browser.lease_wait` clamp warns again when you change the value.** The warning that fires when a configured lease wait is lowered against `page_timeout` was throttled to once per process, and the function meant to re-arm it on a config reload was never called by anything. An operator who read the warning, chose a different still-too-large value and saved got silence — the same silence someone with a perfectly good value gets. It is now throttled per configured value pair, so any edit to either key warns again.
- **An unreadable `/proc/meminfo` no longer reports a fabricated 4 GB.** On a Linux host without a readable procfs (gVisor, distroless, a hardened seccomp profile) the process previously reported 2 GiB of available memory that nothing had measured, and every consumer treated it as a real reading. It now reports "cannot determine", and each consumer takes a documented conservative branch. A related defect is fixed with it: the fabricated figure could win a `min()` against a *real* cgroup reading and discard it, on exactly the containers where the cgroup reading was the only true one.

### Known limitations

- **Back up the Matrix and WhatsApp stores before you upgrade to a release with the WhatsApp fix (#1871).** WhatsApp now refuses the client version that older builds report, so pairing fails with "Client outdated (405)" until you upgrade. The fix also upgrades the Matrix library. On the first start after the upgrade, both channels update their stored data in place: the Matrix encryption store moves to a newer format that an older Omnipus cannot open again. To be able to go back, stop the gateway and back up the data directory first (see [Backup and restore](docs/docker.md#backup-and-restore)); going back then means restoring that backup.
- **Upgrading logs every workspace out of its browser, once.** No workspace inherits the old shared profile: each one starts with a fresh, empty profile directory and is signed out of everything the shared browser was signed in to. The old `profiles/default/` directory is left on disk untouched — nothing reads it any more, and you can delete it once you are satisfied nothing was in it that you wanted.
- **`tools.browser.cache_trim_interval` does not bound how large a browser profile gets.** Nothing is trimmed while a browser is running, because trimming a running browser's cache would mean closing a browser somebody is using. A workspace driven continuously, with no idle gap, keeps growing its cache for as long as it is driven, whatever the interval is set to. The gateway logs this once at startup rather than leaving you to discover it from a full disk.
- **There is no memory-derived browser limit on Windows.** This codebase has no way to read available memory there, and the browser will not start a second instance without one — so the floor is one browser whatever the machine's physical RAM. Browser support on Windows is degraded and unsupported for that reason.
- **On a host whose available memory cannot be measured, concurrency holds at a floor of two agent turns and one browser.** The system refuses to *grow*, never to *run*. Two different situations produce this and they are not the same class: a **Linux host with an unreadable `/proc/meminfo`** (gVisor, distroless, hardened seccomp) is a **supported deployment** that happens to be unmeasurable, while **Windows** is **degraded — unsupported**, because no memory reader exists for it in this codebase. On Windows no amount of physical RAM will raise the floor; browser support there is degraded-unsupported for the same reason. On either, set `performance.max_parallel_agents` explicitly.
- **Container detection has one blind spot.** A cgroup-v2 pod in its own cgroup namespace, with service links disabled and no `/.dockerenv`, is indistinguishable from bare metal from the inside, so the no-memory-limit warning above will not fire for it. Set `OMNIPUS_CONTAINERIZED=1` to declare it; that is the only coverage for that shape.

- Iframe preview (tier-13) — second gateway listener on `:5001` with isolated origin and bind-port allow-list
- Unified `web_serve` tool across preview and Tier-1/3 workspace tools
- Kernel-enforced bind-port allow-list via Landlock `NET_BIND_TCP`
- Sandbox-aware `exec` — `workspace.shell` passes through the active sandbox context
- Multi-active sessions with `session_id`-keyed routing
- Vision support — image media passed to LLM tool results with retry-without-image on rejection
- Two-stage cancel system (graceful → hard → detached) with `/cancel` on 12+ channels and CLI double-Escape shortcut
- Auto-Chromium install for browser tools on first use
- Contract-first wire formats — OpenAPI + AsyncAPI source of truth, generated Go + TS types, runtime Zod validation at SPA edge
- 3-binary release pipeline (Linux amd64 + arm64, macOS arm64), `install.sh`, Docker on GHCR
- CLI onboarding wizard — `omnipus onboard` is now interactive (was a print-only stub)
- HMAC-chained audit log with two-layer redaction
- Default-deny internal-CIDR egress on sandboxed children
- Per-agent + per-IP memory write rate limits
- Shell-guard hardening — fork-bomb regex + RLIMIT_NPROC ceiling
- Master.key path guard for secrets subtree
- New docs: `docs/memory.md`, `docs/skills.md`, `docs/routing.md`, `docs/observability.md`, `docs/operations/sandbox-config.md`, `docs/operations/sandbox-limitations.md`, `docs/operations/platform-support.md`, `docs/tools-reference.md`
- SVG architecture and roadmap diagrams under `docs/marketing/diagrams/`
- Governance scaffolding: `CLA.md`, `TRADEMARKS.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, `SUPPORT.md`, `.github/CODEOWNERS`, `.github/FUNDING.yml`, `.github/ISSUE_TEMPLATE/config.yml`

### Changed

- `NewProcessHook` applies an unconditional 5s handshake deadline (#163)
- `EventKind` serializes as a canonical string name over `hook.event` (#164)
- Hook observer subscription buffer raised from 64 to 1024 (#165)
- Default gateway port unified to 5000 across `datamodel.Init`, `config.DefaultConfig`, SSE/WebSocket CORS fallback (#160)
- README restructured — marketing-first, docs index, brand-colored SVG diagrams
- LICENSE expanded to full attribution chain (nanobot → PicoClaw → Omnipus) under elicify.ai Pte. Ltd. copyright
- Global heartbeat retired in favor of per-agent heartbeat. **Upgrade note:** Mia's heartbeat is enabled by default on first boot after upgrade — operators who relied on the old global `heartbeat.enabled=false` opt-out must disable it per-agent (Agents → `heartbeat_enabled=false`).

### Removed

- `pkg/channels/teams/` — half-wired channel deleted; new `TestNoHalfWiredChannels` regression guard catches the class of bug (#161)
- "Three shipping variants" framing from README and CLAUDE.md (variant references retained in BRD and ROADMAP only)

### Fixed

- Real CLI onboarding wizard replaces print-only stub; docker entrypoint no longer gates boot on it (#159)
- Webhook signature verification — project-wide invariant documented + AST contract test (#162)
- `TestCancel_AbandonedAfterHardTimeout` teardown race fixed
- `TestRunRecap_HappyPath_PersistsLastSessionAndRetro` race between retro and last-session writes fixed
- 5 verified-fixed issues closed on branch: #39 (Teams E2E moot), #57 (ChannelFactory signature uniform), #78 (SSRF `allow_internal` wired), #109 (flaky test 100/100 + race), #122 (`data-testid="approval-modal"`)

---

## How this file is maintained

For now, entries are added manually as part of the PR description checklist. Once we have semver-tagged releases, we'll likely move to [release-drafter](https://github.com/release-drafter/release-drafter) which builds changelog entries from PR titles using conventional-commit prefixes.

Section conventions (per Keep a Changelog):

- **Added** — new features
- **Changed** — changes in existing functionality
- **Deprecated** — soon-to-be removed
- **Removed** — removed in this release
- **Fixed** — bug fixes
- **Security** — vulnerability fixes (with link to the GitHub Security Advisory)

---

© 2026 elicify.ai Pte. Ltd. · Singapore · https://omnipus.ai
