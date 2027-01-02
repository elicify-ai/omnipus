# ADR-20261226-containers-start-with-the-sandbox-enforced-by-default: Containers start with the sandbox enforced by default

- **Status:** Accepted (28 December 2026)
- **Date:** 2026-12-26
- **Issues:** [#2338](https://github.com/elicify-ai/omnipus/issues/2338), [#2343](https://github.com/elicify-ai/omnipus/issues/2343)
- **Supersedes in part:** [ADR-067 — CI design and build targets](ADR-067-ci-design-and-build-targets.md), section 9
- **Related:** [ADR-062 — Reads and execute default open](ADR-062-filesystem-read-exec-model-inversion.md), [ADR-092 — Shell permission modes](ADR-092-shell-permission-modes.md)
- **Source read:** `release/v0.1.1` at `d6ccf4122d`, plus the change for #2338

## Summary

Both container images start with the sandbox in Enforce, like Omnipus outside a container. A mode somebody chose still wins. Omnipus never changes to a weaker mode by itself. Where the kernel or the container cannot sandbox, it starts with its own checks only and says so. Where it can sandbox but cannot open a command's folders safely, that command is not started and says why.

## Context

**What happened until now**

| Image | Default | Where it came from |
|---|---|---|
| Published | Permissive | `pkg/gateway/sandbox_apply.go::resolveMode` recognised a container and chose Permissive, but only while no sandbox setting was saved |
| Heavy | Permissive | `docker/Dockerfile.heavy` set `OMNIPUS_SANDBOX_MODE=permissive`, which outranks the saved mode |

Two problems follow:

1. Permissive does not enforce Omnipus's kernel file or TCP limits. Omnipus's application checks and the container's own restrictions still apply. A command can read and change every file its account can reach, Omnipus's own files included.
2. The published image changed its mode by accident. Saving an allowed folder counted as "a setting is saved", the container rule was skipped, and the empty mode was read as Enforce at the next start (#2343, reproduced in [run 51972951680](https://github.com/elicify-ai/omnipus/actions/runs/51972951680)).

**The reason for Permissive no longer holds.** It was that Docker's default list of allowed system calls breaks commands under Enforce. The current lists we read allow what the sandbox needs. On 26 December 2026, in [run 51994961201](https://github.com/elicify-ai/omnipus/actions/runs/51994961201) both images ran with the sandbox enforced under Docker's own list: shell, background shell, file changes in the work folder and in a mounted folder, a helper agent, PDF pages, an Office preview (published image), and git, npm and Python (heavy image). These also passed after a container restart, except that PDF pages and part of the file changes were not repeated there.

Limits of that evidence: the model was scripted, the mode was set by the environment variable, and the run as a whole is red. Later runs without these limits: see "Evidence".

**Which container software allows what.** Omnipus needs the `landlock_*` calls for the sandbox and `openat2` to open a command's folders without following links. Read from the published default lists of each version:

| Software | `openat2` | `landlock_*` | Effect under Enforce |
|---|---|---|---|
| Docker 19.03 | no | no | own checks only |
| Docker 20.10.0 to 20.10.17 | yes | no | own checks only |
| Docker 20.10.18 and newer (checked up to 28.0.0) | yes | yes | sandbox |
| containerd 1.4.0 | no | no | own checks only |
| containerd 1.4.1 to 1.5.x | yes | no | own checks only |
| containerd 1.6.0 and newer (checked up to 2.0.0) | yes | yes | sandbox |
| Podman's list (`containers/common`) 0.40 to 0.46 | yes | no | own checks only |
| Podman's list 0.49 and newer (checked up to 0.57) | yes | yes | sandbox |

The two middle columns were checked for selected versions in each range. The last column is inferred from `pkg/sandbox/sandbox_linux.go::probeLandlockABIPlatform`; old versions were not run.

**No published list we checked allows `landlock_*` but blocks `openat2`.** A custom list, or an old one extended by hand, can. Those are the people whose commands stop under this decision.

## Decision

| # | Decision | Confidence |
|---|---|---|
| D1 | An empty mode means Enforce, in a container and outside one. `resolveMode` no longer looks for a container, and saving an allowed folder has no effect on the mode. This ends #2343 | High: one rule, read in code |
| D2 | The heavy image sets no mode. A saved mode therefore takes effect there for the first time | High |
| D3 | The order stays: `--sandbox`, then `OMNIPUS_SANDBOX_MODE`, then the saved mode, then the default | High: unchanged |
| D4 | No Landlock in the kernel or the container: Omnipus starts, commands run, only its own checks apply, and it logs and reports that (`sandbox.degraded`) | High for the design, medium for old Docker versions (not run) |
| D5 | Landlock but no `openat2`: a command that needs it is not started and the message names the call to allow (`pkg/sandbox/no_link_roots_linux.go::errNoLinkOpenUnavailable`). No automatic change to Permissive | High: seen with a list without `openat2` in run 51994961201 |
| D6 | The shared folder `/tmp` itself stays closed for writing. Each work folder has a temp folder of its own, closed to other workspaces. Commands get it through `TMPDIR` when their document tools are set up (`pkg/tools/shell_env.go::composeExecutionEnv`), preview servers when Omnipus itself has no `TMPDIR` (`pkg/tools/own_places.go::previewTempFolder`) | High on plain Linux, medium in a container (not measured) |
| D7 | When Linux confines a local server program, Omnipus fills missing download settings with paths under `cache/mcp` in its data folder. The server's own settings take precedence. An empty cache may require another download. Omnipus tries to remove its cache when the server is removed and logs cleanup failures. Without this, servers started with `npx` or `uvx` do not start under Enforce, because their caches lie in the home folder, which is not writable. Built with this change (`pkg/mcp/manager.go::addServerCache`) | High for the cause and the remedy on plain Linux, medium in a container |
| D8 | The port limits stay as they are outside a container, and the user docs name them. A port setting for a single server is a separate question | Medium: depends on how many people need git over SSH or a database from a command |
| D9 | In Enforce, Omnipus tries the data folder under the kernel sandbox before it switches the sandbox on. If the folder works without it and is refused with it, as with a folder that Docker Desktop shares from a Mac, Omnipus starts with its own checks only, as in D4, and says so in the settings and in the log (`pkg/gateway/sandbox_apply.go::dataFolderRefusedUnderLandlock`). The mode stays Enforce. On Linux's own disk file systems a refusal never switches the sandbox off (`pkg/sandbox/sandbox_linux_folder_check.go::keepOnLocalFilesystem`). The guide recommends a Docker volume | High: seen on Docker Desktop with both kinds of folder |

## Alternatives

| Alternative | For | Against | Result |
|---|---|---|---|
| Keep Permissive and only repair #2343 | Nobody notices a change | Nothing is blocked in the most exposed kind of installation, and the mode differs between Docker and Linux | Rejected |
| Enforce only when a start-up test of all needed calls passes, otherwise Permissive | Commands always run | The protection goes away without anybody choosing it, and depends on the machine | Rejected: a visible refusal with a remedy is better |
| Set `OMNIPUS_SANDBOX_MODE=enforce` in the images | Small change | The variable outranks the saved mode, so the choice in Settings would have no effect | Rejected |
| Refuse to start when the sandbox is not available | No doubt about the protection | Omnipus would stop working on older kernels and container software | Rejected |
| Ship our own list of allowed system calls | Independent of the Docker version | People must pass it at every start, and we would have to maintain it | Rejected |
| Open `/tmp` for commands | Programs that write to `/tmp` by name work | All workspaces share that folder | Rejected: `TMPDIR` serves most programs |

## Consequences

**Better**
- The same default everywhere. No setting changes the mode as a side effect.
- Where the operating system enforces the file rules, a shell command stays within its workspace and the folders granted to it, unless the open file model is chosen. Local connected servers run under wider rules of their own.
- With Auto on, some shell commands no longer ask for approval, because the kernel checks them too (`pkg/tools/shell_no_sandbox_gate.go`).

**Stricter than before**

| What people notice | Why | What they can do |
|---|---|---|
| When file protection is active, writes outside the work folder need a grant, also for a folder that is only mounted into the container. There is no blanket write grant for shared `/tmp` | File rules | Connect the folder, or add it under **Allowed folders** and restart |
| On kernel 6.7 and newer, a command in Auto reaches only TCP ports 53, 80 and 443 and Omnipus's local proxy after the network was approved, not the preview range. Local connected servers reach the same three, the preview range and Omnipus's own service ports. Git over SSH on port 22 and databases on their usual ports are refused (`pkg/sandbox/derive_from_fspolicy.go::turnNetworkPortRules`) | Port rules | An `https://` address for git. For other ports: God Mode lifts the limit for commands; connected servers keep it and need the sandbox off |
| Local MCP servers have similar port limits, for example no direct connection to PostgreSQL | Port rules | The sandbox off, or a remote MCP server |
| A preview server cannot write directly into `/tmp`. It gets the temp folder of its work folder through `TMPDIR`, unless Omnipus itself runs with a `TMPDIR` | File rules | Let the program use `TMPDIR` |
| Debuggers such as `strace` and `gdb` are restricted | System call filter blocks `ptrace` | The sandbox off |
| With a custom list that blocks `openat2`, commands that need it stop with a message | D5 | Allow `openat2`, or choose Permissive |

**Neutral**
- Omnipus's own connections (model providers, channels, mail) are not limited by the port rules.
- `OMNIPUS_SANDBOX_MODE=permissive` keeps the old behaviour for anybody who wants it.
- The temp folder is removed with its workspace or agent, not after each command.

## Evidence (28 December 2026)

| What | Result |
|---|---|
| Both images start without any mode setting, also after a restart | Enforced: [run 52170209533](https://github.com/elicify-ai/omnipus/actions/runs/52170209533), job "Both images". The run as a whole is red because of faults that were older than this change (servers started with `npx`, development servers); they were repaired with it |
| Heavy image of the final change: ordinary start, ARM, a container without Landlock, data on a volume | Green: [run 52265737415](https://github.com/elicify-ai/omnipus/actions/runs/52265737415). It includes a server started with `npx` with the sandbox enforced |
| Docker Desktop on a Mac with an Intel chip | Works by hand with a volume, the browser included, also after a restart. With a folder shared from the computer it starts with its own checks (D9) |

**Not proven:** Omnipus on Docker older than 20.10.18, Docker Desktop on Windows, Docker Desktop on a Mac with an Apple chip.

## Affected components

`pkg/gateway/sandbox_apply.go`, `pkg/gateway/sandbox_mode_effective.go`, `docker/Dockerfile.heavy`, `pkg/mcp/manager.go` (D7), and the user docs `docs/docker.md`, `docs/troubleshooting.md`, `docs/operations/sandbox-config.md`.
