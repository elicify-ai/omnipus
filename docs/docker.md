# Docker — Operator Guide

> Back to [README](../README.md)

## What runs in the container

Omnipus is a **single binary** (`omnipus`) with the React SPA compiled in via `go:embed`. It opens **one** TCP listener:

| Listener | Default port | Purpose |
|---|---|---|
| Main | `5000` | SPA, REST API, WebSocket/SSE chat, and agent-generated previews under `/preview/` |

There is no second preview port. ADR-044 moved agent previews onto the main listener, and the `gateway.preview_port` / `preview_host` / `preview_origin` config keys were deleted outright. If you are following an older guide that publishes `5001`, drop it — nothing listens there.

The port comes from `config.json` (`gateway.port`) or the environment variable `OMNIPUS_GATEWAY_PORT`.

**The bind address is the one setting a container operator must not skip.** Omnipus defaults to binding loopback only — `gateway.host` is `localhost` in the seeded `config.json` (`pkg/datamodel/init.go`) and `127.0.0.1` in the compiled defaults (`pkg/config/defaults.go`). Loopback inside a container means loopback *of the container*, so a published port mapping reaches a closed door. Set `OMNIPUS_GATEWAY_HOST=0.0.0.0` (or `gateway.host` in `config.json`) whenever you publish a port. The examples below do this explicitly.

### Previews in Docker

Set `OMNIPUS_GATEWAY_PUBLIC_URL` as well (or `gateway.public_url` in `config.json`). A gateway listening on all interfaces does not know the address you use, so without this setting an agent's preview of a web page or a development server is refused.

- **It must be exactly the address in your browser, port of your computer included.** For `-p 127.0.0.1:5000:5000` that is `http://localhost:5000`; for `-p 127.0.0.1:8080:5000` it is `http://localhost:8080`. If you open Omnipus from another machine, use that address.
- **`127.0.0.1` and `localhost` are not the same here.** With `http://localhost:5000` set and `http://127.0.0.1:5000` in the browser, the preview card in the chat keeps showing "Starting dev server...".
- **After the container restarts, old preview links are gone.** Ask the agent to start the preview again.

No second port is needed. The setting is read at start.

All Omnipus data — `config.json`, `master.key`, sessions, tasks, audit log — lives under `~/.omnipus/` (i.e. `/root/.omnipus/` in the published image, which runs as root, or the path set by `OMNIPUS_HOME`).

---

## Images

Two `Dockerfile`s ship in `docker/`. They are not two flavours of the same build — they are built by different things, for different reasons.

| Image | Dockerfile | How it is built | Browser tools | Python / Node MCP |
|---|---|---|---|---|
| **Published release** — `ghcr.io/elicify-ai/omnipus:latest` | [`docker/Dockerfile.goreleaser`](../docker/Dockerfile.goreleaser) | goreleaser hands it a prebuilt per-architecture binary; the Dockerfile copies it onto `debian:trixie-slim` together with the release's own Chrome-for-Testing (x86-64 only) and the PDF renderer for document previews, the system libraries Chrome needs, a basic font set, and `git`, so a helper started with `isolation` can work in its own copy of a project's repository (see [agents.md](agents.md#workers-and-delegation)) | x86-64: yes — the release's bundled Chrome-for-Testing. ARM64: no | No |
| **Heavy** — build it yourself | [`docker/Dockerfile.heavy`](../docker/Dockerfile.heavy) | Builds the SPA and the Go binary from source, then layers a full browser and scripting runtime | Yes — bundled Chrome-for-Testing | Yes — Node 24, Python 3, `uv`/`uvx`, `git`, `jq` |

### One image is the intent, not yet the reality

ADR-067 decided the project should ship **one** container image, the heavy one. That decision is recorded, and part of it has landed — but the consolidation is not finished, and this guide describes what exists today rather than what is planned:

- The image you **pull** is still the release image, not the heavy one. It moved from Alpine to Debian slim so it can carry the PDF renderer for document previews (see "Document previews in the published image" below). The x86-64 image also carries a browser (see "The published image and browser tools"); it still has no Python or Node. It does include `git`, so an agent can give a helper its own isolated copy of a project repository to work in.
- `Dockerfile.heavy` is still **build-it-yourself**. Nothing publishes it.
- Merging the two is genuine redesign work, not a path swap: goreleaser's container model copies an already-built binary, while the heavy image compiles its own. A single Dockerfile would have to accept goreleaser's prebuilt binary *and* carry the heavy runtime. That is tracked as follow-up work. See ADR-067 §10.1.

### What did change: `make docker-build`

`make docker-build` used to build a small Alpine image from source. **It now builds `docker/Dockerfile.heavy`**, tagged `omnipus:latest` by default (override with `DOCKER_IMAGE`):

```bash
make docker-build
```

If you script against this target, budget for the difference. The image it used to produce was on the order of 70 MB; the heavy image is on the order of a gigabyte, because it carries a full Chrome, Node 24, Python 3, `uv`, `git` and `jq`. That is a deliberate trade — a container is where a missing dependency hurts most — but it is a real jump in download size, disk footprint and installed attack surface.

The other Docker make targets:

| Target | What it does |
|---|---|
| `make docker-build` | Build the heavy image from `docker/Dockerfile.heavy` |
| `make docker-test` | Build the heavy image and smoke-test its runtime tooling (`scripts/test-docker-mcp.sh`) |
| `make docker-run` | `docker compose --profile gateway up` against the **published** image |
| `make docker-run-agent` | `docker compose run --rm omnipus-agent` (interactive) |
| `make docker-clean` | `docker compose down -v` and remove the local image tags |

The former `-full` variants of these targets were deleted along with the Dockerfiles they referenced.

### The published image and browser tools

The x86-64 published image (`ghcr.io/elicify-ai/omnipus:latest`) carries the same Chrome-for-Testing that the release's `.tar.gz` archives and `.deb` / `.rpm` packages ship, in `/usr/local/chromium` with its `chrome.sha256`, plus the system libraries Chrome needs. Omnipus finds it there on its own, checks it against `chrome.sha256` and does not download a second one. The `browser.*` tools, `web_serve` dev-server previews and Office page pictures use it.

The ARM64 published image has **no browser**: Chrome-for-Testing has no Linux ARM64 build. There, the `browser.*` tool family (`browser.navigate`, `browser.screenshot`, `browser.read_content`, `browser.console_logs`, `browser.action`) will not work, nor will `web_serve` dev-server previews, nor any skill or MCP server that shells out to a system Chrome, unless you point `tools.browser.exec_path` at a Chrome you add yourself. When a browser cannot start, the agent degrades to `web_fetch` and surfaces the failure inline in chat.

**On ARM64, if you need browser tools, build the heavy image or add a Chrome yourself.**

### Document previews in the published image

The published image carries the PDF renderer, packaged. PDF page images need the PDF renderer. Word, Excel and PowerPoint page images are drawn by a Chrome: the x86-64 image has one (see "The published image and browser tools" above), the ARM64 image does not. Without a browser those Office previews give the agent the document's text only, and the chat shows "Page previews unavailable — no browser is available to draw the pages".

| Component | Where it is in the image |
|---|---|
| PDF renderer (pages to images) | `/usr/local/share/omnipus/pdfium` |

It sits next to the binary in the place Omnipus looks for packaged components, so you do not run `omnipus pdf-renderer register` in the container. The image also ships `fontconfig` and the Liberation fonts, so documents that use common fonts render with metric-compatible ones.

There is no image without the PDF renderer. If you want a container without it, build your own from the release binary. What previews need and how they behave are in [documents.md](documents.md).

### Building the heavy image

```bash
docker build -t omnipus:heavy -f docker/Dockerfile.heavy .
```

Run it from the repository root, not from `docker/` — the build context must include the whole tree.

Three stages: `node:24-alpine` builds the SPA into `dist/spa/`; `golang:1.27.5-alpine` copies that output into `pkg/gateway/spa/` (satisfying the `//go:embed all:spa` directive) and builds the binary; `node:24-bookworm-slim` is the runtime, which adds Chrome-for-Testing, Python 3 (with `pip` and `venv`), `uv`/`uvx`, `git`, `jq` and the shared libraries Chrome links against.

Both builder stages are pinned to the **build** platform and cross-compile, so a multi-architecture build does not run `npm ci` and `go build` under emulation:

```bash
docker buildx build --platform linux/amd64,linux/arm64 -f docker/Dockerfile.heavy .
```

The runtime stage deliberately has no platform pin — it installs native packages and fetches the Chrome build for the real target architecture.

The heavy image runs as a non-root user `omnipus` (UID 1000), so bind-mounts target `/home/omnipus/.omnipus`:

```bash
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v "$PWD/data:/home/omnipus/.omnipus" \
  omnipus:heavy
```

On Docker Desktop (Mac, Windows), use a Docker volume instead: `-v omnipus-data:/home/omnipus/.omnipus`. See [Data folder on Docker Desktop](#data-folder-on-docker-desktop).

It already sets `OMNIPUS_GATEWAY_HOST=0.0.0.0` in the image, so the `-e` flag above is belt-and-braces rather than strictly required. It sets no sandbox mode, so Enforce is chosen, as in the published image. See [Sandbox under Docker](#sandbox-under-docker).

Onboarding, sandbox behaviour and the rest of this guide apply identically once the container is up.

---

## Entrypoints

| Image | Entrypoint | Effective command |
|---|---|---|
| Published release | `docker/entrypoint.sh` | `exec omnipus start "$@"` |
| Heavy (local build) | `omnipus` | `omnipus start --allow-empty` |

`entrypoint.sh` is a one-line wrapper around `omnipus start` with no first-run gate. `gateway` still works as an alias for `start`, so an older `docker run ... omnipus gateway` command line keeps working.

`--allow-empty` (`-E`) is now a **hidden, deprecated no-op**. The gateway always boots into limited mode when no provider is configured, which is exactly what the flag used to request, so scripts that still pass it keep working and scripts that drop it behave identically.

---

## Before you start

> The container boots straight into the gateway on every start. Onboarding is driven from the web UI at `/onboarding` (visit it once the gateway is up) or from `docker exec -it <ctr> omnipus onboard`. The gateway comes up before any provider is configured, so the SPA wizard can add the first one. See [First-run behavior](#first-run-behavior).

---

## Quick start — docker run

```bash
# Create a local data directory first.
mkdir -p ./data

docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v "$PWD/data:/root/.omnipus" \
  ghcr.io/elicify-ai/omnipus:latest

# Open the onboarding wizard
open http://localhost:5000
```

`OMNIPUS_GATEWAY_HOST=0.0.0.0` is required on the published image. Without it the gateway binds the container's own loopback interface and `http://localhost:5000` on your machine connects to nothing.

On Docker Desktop (Mac, Windows), use a Docker volume for the data instead of the `./data` folder: replace the `-v` line with `-v omnipus-data:/root/.omnipus`. See [Data folder on Docker Desktop](#data-folder-on-docker-desktop).

The onboarding wizard (at `/onboarding`) walks through provider selection, API key entry, model selection and account creation. Complete it before using the chat UI.

> Port `5000` is widely used by other local dev servers (the macOS AirPlay receiver, Flask defaults, and so on). If the host port collides, pick a free port (e.g. `5050`) and use it consistently in the `-p` flag, the in-container port, and the URL you open.

To move the port without editing `config.json`:

```bash
docker run -d \
  -p 127.0.0.1:5050:5050 \
  -v "$PWD/data:/root/.omnipus" \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PORT=5050 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5050 \
  ghcr.io/elicify-ai/omnipus:latest
```

---

## Quick start — docker compose

The compose file is at `docker/docker-compose.yml`. It is **pull-only**: both services reference the published `ghcr.io/elicify-ai/omnipus:latest` tag and neither has a `build:` section, so `docker compose build` against it builds nothing. Use `make docker-build` (or the `docker build` command above) to build an image.

Run from the repo root:

```bash
docker compose -f docker/docker-compose.yml --profile gateway up -d
```

The compose file maps `127.0.0.1:5000:5000` and sets `OMNIPUS_GATEWAY_PORT=5000` and `OMNIPUS_GATEWAY_HOST=0.0.0.0` on the gateway service, so the in-container listener matches the host port and is reachable through the mapping. A plain `docker compose up` starts nothing, because both services are profile-gated; the `--profile gateway` flag is required.

Check logs:

```bash
docker compose -f docker/docker-compose.yml logs -f omnipus-gateway
```

Stop:

```bash
docker compose -f docker/docker-compose.yml --profile gateway down
```

### Agent profile (one-shot query)

The `agent` profile runs a single query and exits. The one-shot form is `omnipus <agent-name> "<prompt>"` — the agent's name comes first, then the prompt:

```bash
docker compose -f docker/docker-compose.yml run --rm omnipus-agent mia "What is 2+2?"
```

Name the agent: `mia`, `jim` or `omnipus` on a fresh install.

Two prerequisites, because the one-shot command is a **client** rather than a self-contained run:

1. **Onboarding must already be complete in the shared `./data` directory.** The command reads `cli.token` from the data directory and fails with `no CLI key found — run 'omnipus start'` if the gateway has never started.
2. **It talks to `localhost` inside its own container**, not to the separate `omnipus-gateway` container. If no gateway is listening there and a non-interactive master key is on disk, it starts one itself and retries.

> **Removed CLI verbs.** `agent`, `auth`, `status`, `cron`, `migrate`, `model` and `skills` were removed in the CLI redesign (`cmd/omnipus/main.go`'s `removedVerbs`). Typing one prints a pointer to `omnipus --help` and exits non-zero. In particular there is no `omnipus agent` subcommand any more — that is why the compose entrypoint is a bare `["omnipus"]`. `gateway` is the one survivor, kept as an alias for `start`.

---

## First-run behavior

There is **no first-run gate**. The container boots straight into the gateway on every start, on both images. The gateway comes up even before any provider is configured; the SPA onboarding wizard at `/onboarding` adds the first one. If you prefer to drive onboarding from a terminal, run `docker exec -it <ctr> omnipus onboard` against the running container.

The previous gate called `omnipus onboard` and exited before the gateway could start; the command was a print-only stub at the time. See issue #159 for the history.

On the first start the gateway calls `datamodel.Init()`, which creates the `~/.omnipus/` subdirectories and writes a minimal `config.json` — seeded host `localhost`, port `5000`, no providers, no agents. Visit `http://localhost:5000/onboarding` to complete setup.

---

## Volume layout

The data path inside the container depends on which image you use:

| Image | Runs as | Data path inside container |
|---|---|---|
| `ghcr.io/elicify-ai/omnipus:latest` (published) | `root` | `/root/.omnipus` |
| Heavy (`docker build -f docker/Dockerfile.heavy .`) | `omnipus` (UID 1000) | `/home/omnipus/.omnipus` |

The `docker run` and compose examples above use `/root/.omnipus` because they target the published image. Against a locally-built heavy image, change the right-hand side:

```bash
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v "$PWD/data:/home/omnipus/.omnipus" \
  omnipus:heavy
```

Either way, the directory layout is the same:

| Sub-path | Contents |
|---|---|
| `config.json` | Main config: providers, agents, gateway, channels |
| `master.key` | AES-256 encryption key (0600). **Back this up.** |
| `credentials.json` | Encrypted credential store (AES-256-GCM + Argon2id) |
| `cli.token` | Plaintext CLI key (0600), used by one-shot `omnipus <agent> "…"` runs |
| `sessions/` | Day-partitioned JSONL transcripts |
| `tasks/` | Per-task JSON files |
| `agents/` | Agent home folders, including `SOUL.md` for custom native agents |
| `logs/` | `gateway.log`, `gateway_panic.log` |

Mount the entire data directory as a single named volume or bind-mount. Splitting sub-paths into separate mounts is not supported.

**Back up `master.key`.** Losing it makes every credential in `credentials.json` permanently unrecoverable. For headless deployments, inject the key via `OMNIPUS_MASTER_KEY` (64-character hex) or `OMNIPUS_KEY_FILE` (path to a 0600 file) instead of relying on the auto-generated key file. A platform that must not leave the key at rest can instead pass `OMNIPUS_MASTER_KEY_SOURCE` (path to a 0600 file holding the hex key, consumed on use: read, unlock, then deleted; highest priority, fails closed, requires re-delivery on every boot).

---

## Pulling from GHCR

```bash
docker pull ghcr.io/elicify-ai/omnipus:latest

# Pin to a specific release:
docker pull ghcr.io/elicify-ai/omnipus:v0.1.0
```

Releases publish `linux/amd64` and `linux/arm64`. Nightly builds publish a `:nightly` tag instead of `:latest`.

---

## Port exposure and security

By default, both the compose file and the recommended `docker run` command bind the **host** side to `127.0.0.1`, making the gateway reachable only from the machine running Docker. This is intentional: the port serves the authenticated API and the onboarding wizard, and anyone who reaches it before onboarding completes can claim the account.

Note the two different bind addresses at work. `-p 127.0.0.1:5000:5000` restricts who on your network can reach Docker's published port. `OMNIPUS_GATEWAY_HOST=0.0.0.0` controls the interface the gateway binds *inside* the container, where `0.0.0.0` is what makes the published port work at all. Setting the second does not expose you to the network; the first is what decides that.

To expose the gateway to a LAN or public IP, change the host side:

```bash
docker run -d \
  -p 0.0.0.0:5000:5000 \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://192.168.1.20:5000 \
  -v "$PWD/data:/root/.omnipus" \
  ghcr.io/elicify-ai/omnipus:latest
```

Put the address your browser uses in place of `192.168.1.20`. Do this only after onboarding is complete and a strong admin password is set.

### Three flags every Docker operator should set deliberately

**`sandbox.mode`** (top level of `config.json`, not under `gateway`), or the environment variable `OMNIPUS_SANDBOX_MODE`, or the CLI flag `--sandbox=enforce|permissive|off`. Defaults to `enforce`, in both images. Saving an allowed folder does not change it. Where the kernel or the container does not offer Landlock, Omnipus still starts, uses its own checks only, and says so. See [Sandbox under Docker](#sandbox-under-docker) and [docs/operations/security-considerations.md](operations/security-considerations.md).

**`gateway.trust_xff`** — leave `false` unless you front the container with a reverse proxy. When `true`, the gateway honours `X-Forwarded-For` for audit logs and rate-limit keys. Setting it `true` without a trusted proxy lets any client spoof their IP. See [reverse-proxy.md](operations/reverse-proxy.md).

**`gateway.dev_mode_bypass`** — **never set this `true` in any Docker deployment.** It disables auth on routes that have not completed onboarding and exists for unit-test scaffolding only.

---

## Sandbox under Docker

Omnipus uses Landlock and seccomp on Linux 5.13+. Landlock file rules, and from kernel 6.7 TCP port rules, apply to programs started through the sandbox: agent shell commands, environment setup, preview servers, connected (MCP) servers and the helper programs of the document preview (PDF pages and text). The seccomp system-call filter applies to Omnipus and to every program it starts (see CLAUDE.md hard-constraint #4 and [security-considerations.md](operations/security-considerations.md)). Docker's defaults interact with this in non-obvious ways:

| Concern | What to do |
|---|---|
| **Enforce by default** | Both images choose Enforce. A mode you saved in Settings, `OMNIPUS_SANDBOX_MODE` or `--sandbox` decides instead. **Settings → Sandbox & network** shows whether the kernel protection is active. If it is not, only Omnipus's own checks apply. The next two rows describe the active protection. |
| **Files elsewhere in the container** | Writes outside the work folder need a grant. For example, connect the folder or add it under **Allowed folders** in **Settings → Sandbox & network** and restart. There is no blanket write grant for shared `/tmp`. |
| **Connected (MCP) servers** | Servers started with `npx` or `uvx` keep their downloads in the data folder, under `cache/mcp`, unless you set other folders. On kernel 6.7 or newer they are limited to TCP ports 53, 80 and 443, the preview range and Omnipus's own ports, so a server for a database on another port cannot connect. Details: [MCP servers](operations/tools-configuration.md#where-npx-and-uvx-keep-their-downloads). |
| **Kernel version** | The kernel inside the container is the host's kernel. The file rules need Linux 5.13 or newer, the port limits 6.7 or newer. Docker Desktop on macOS and Windows runs its own Linux; look in the settings whether the protection is active. A new enough kernel is not enough there: with the data folder shared from the computer, Omnipus may have to use its own checks only (see [Data folder on Docker Desktop](#data-folder-on-docker-desktop)). On a stock Ubuntu 20.04 host (kernel 5.4) the sandbox falls back to application-level checks. |
| **Default seccomp profile** | A seccomp profile is the list of system calls a container may make. In the default profiles we looked at, Docker allows the `landlock_*` calls since 20.10.18 and containerd since 1.6. With an older version, expect only Omnipus's own checks; update the container software to get the sandbox, then check the status in the settings. |
| **Custom or copied seccomp profile** | It must allow `openat2` as well as the `landlock_*` calls. If Landlock is active but the profile blocks `openat2`, Omnipus refuses commands that need that call before they start: see [Commands are not started in the container](#commands-are-not-started-in-the-container). |
| **`no-new-privileges`** | Not required but recommended; nested seccomp installation works either way. |
| **`--privileged`** | **Defeats the sandbox.** Don't run the container privileged. |
| **`--security-opt seccomp=unconfined`** | Switches off Docker's own seccomp filter. It does not switch Omnipus's own sandbox on or off. Acceptable for debugging, not for production. Leave the sandbox mode on Enforce: do not switch it off as well, or you lose both protections. |
| **Read-only rootfs** | Omnipus reads `/proc/self/status` to detect capabilities; this works with `--read-only` as long as `/proc` remains mounted (the default). |

**Verifying after start.** The authoritative check is the API:

```bash
curl -fsS -H "Authorization: Bearer <token>" \
  http://localhost:5000/api/v1/security/sandbox-status
```

It reports the active backend and mode. The gateway also logs the outcome at boot as `sandbox.applied` with `backend` and `mode` fields — but that is an informational-level line and the default log level is `warn`, so raise `gateway.log_level` to `info` if you want to see it in `gateway.log`. Two other outcomes are logged at warning level and appear at the default level: `sandbox.degraded` when only Omnipus's own checks apply, and `sandbox.permissive` when the mode is Permissive. `sandbox.degraded` carries a `reason`: the kernel or the container does not offer the sandbox, or, with `data_folder_not_supported`, programs could not open the data folder under it (see [Data folder on Docker Desktop](#data-folder-on-docker-desktop)). The sandbox status shows the same as a note.

**Internal preview / `serve_web` ports.** Agent-generated dev servers bind temporary ports in the range `18000–18999` inside the container. You do not need to publish them — previews are served back through `/preview/` on the main port.

### Data folder on Docker Desktop

On Docker Desktop (Mac, Windows), keep the data in a Docker volume, not in a folder shared from the computer:

```bash
# Full image (built from docker/Dockerfile.heavy)
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v omnipus-data:/home/omnipus/.omnipus \
  omnipus:heavy

# Published image
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v omnipus-data:/root/.omnipus \
  ghcr.io/elicify-ai/omnipus:latest
```

With Compose, name the volume in place of `./data` and declare it under a top-level `volumes:` key.

**Why.** On Docker Desktop for Mac, a folder shared from the computer (`-v "$PWD/data:..."`) is refused to every program under the kernel protection, although the protection accepted the rule for it. Agents could then not even list their own work folder. Docker Desktop on Windows was not tried; the same may happen there. On Linux both a volume and a folder work.

**What Omnipus does.** In Enforce, before it switches the kernel protection on, Omnipus tries the data folder under it: list the folder, create a small file, read it back, remove it. If that works without the protection and is refused with it, Omnipus starts with its own checks only. The mode stays Enforce and no command is refused for this reason. **Settings → Sandbox & network** and the sandbox status say that the kernel protection is not active and why, and the log has a `sandbox.degraded` warning with the reason `data_folder_not_supported`. If the try could not be made for another reason, Omnipus logs the warning `sandbox.data_folder_check_failed` and starts as it would without the try.

So a shared data folder works, but without the kernel limits on files and ports. The kernel limits also keep programs away from Omnipus's own secret files. Without them, expect that a program an agent starts can read these files. With a volume you get the kernel limits, where the kernel offers them.

**The limit: an additional folder.** The try covers the data folder only. If the data folder is on a volume and you share only an additional folder from the computer (for example one you connect to a workspace or add under **Allowed folders**), the kernel protection is active, and commands cannot open files in that folder while the mode is Enforce. A command that writes a new file there can leave an empty file behind; files that already exist are not changed. Two ways out:

1. Connect a folder that is on a Docker volume instead.
2. Or start in Permissive (`-e OMNIPUS_SANDBOX_MODE=permissive`). Permissive blocks nothing: see "What you lose with Permissive" below.

### Commands are not started in the container

**Who is affected.** Containers that offer the sandbox (Landlock) but block the system call `openat2`. In practice that is a custom seccomp profile, or one copied from an older version and extended by hand. In the default profiles we looked at, Docker allows `openat2` since 20.10.0 and containerd since 1.5 at the latest. Older ones block Landlock too; there, expect only Omnipus's own checks instead of this message (see the table above).

**How you notice.** Omnipus starts normally, and the sandbox status shows `enforce`. When an agent runs a shell command that needs this call, it does not start, and the agent gets this message: "this command was not started: this system does not let Omnipus open the command's folders safely. Update the container software or allow the openat2 system call, then run it again". Omnipus does not switch to Permissive by itself.

**What to do, in this order:**

1. **Allow the call.** Update Docker or containerd and use its current default profile, or add `openat2` to your own profile. The steps are in [Troubleshooting](troubleshooting.md#a-shell-command-stops-with-this-command-was-not-started). Then create the container again with the same data folder; a restart keeps the old profile.
2. **Only if you cannot do that: start in Permissive.** Add `-e OMNIPUS_SANDBOX_MODE=permissive` to `docker run`, or `- OMNIPUS_SANDBOX_MODE=permissive` under `environment` in the Compose file, and create the container again.

**What you lose with Permissive.** Commands run again, but without Omnipus's file and port limits in the operating system. A command can read and change every file its account can reach in the container, including Omnipus's own files such as the credential store and the files of other workspaces, and Omnipus no longer limits its ports. Omnipus's own checks stay, but a script can get around them. In a chat with Auto on, more shell commands ask for your approval first. What a command can reach on your host then depends on how you started the container and which folders you mounted.

---

## Reverse proxy

For TLS termination, set `gateway.public_url` in `config.json` (or `OMNIPUS_GATEWAY_PUBLIC_URL`) to the fully-qualified HTTPS URL your browser reaches. The gateway uses it to build correct `Content-Security-Policy`, CORS and WebSocket origin checks, and to construct `web_serve` preview links. The value is read once at boot, so changing it needs a restart.

There is no separate `preview_origin` setting any more — ADR-044 deleted it along with the second listener.

See [docs/operations/reverse-proxy.md](operations/reverse-proxy.md) for complete nginx and Caddy examples.

---

## Health check

```bash
curl -fsS http://localhost:5000/health
```

Returns `200 OK` with a JSON body when the gateway is healthy, and `503` when it is running but degraded.

`docker/Dockerfile.heavy` wires this into a container `HEALTHCHECK` (30 s interval, 3 s timeout, 5 s start period, 3 retries). **The published image has no `HEALTHCHECK`** and does not ship `curl`, so `docker ps` will report no health status for it — poll `/health` from the host or your orchestrator instead.

---

## Updating

```bash
docker compose -f docker/docker-compose.yml pull
docker compose -f docker/docker-compose.yml --profile gateway down
docker compose -f docker/docker-compose.yml --profile gateway up -d
```

Or for `docker run` deployments:

```bash
docker pull ghcr.io/elicify-ai/omnipus:latest
docker stop omnipus-gateway
docker rm omnipus-gateway
# Re-run the original docker run command with the same volume mount.
```

The data directory is never modified by the image pull. **Patch and minor releases require no migration step** — with one exception, below. Major-version upgrades may require manual `~/.omnipus/` handling — the v0.1.1 workspaces redesign is a fresh-build line with **no migration path** (greenfield; founder ruling 2026-09-15). **Snapshot the data directory before pulling a new major tag.**

**Programs agents installed for one workspace must be installed again after the release that moves them out of the workspace's files** (issue #2295; the [changelog](../CHANGELOG.md) names the release). You do not have to do anything during the update: when an agent needs such a program, it installs it again with `environment_setup`. The old folders stay in the workspace's files and are no longer used.

**The sandbox is on by default in Docker after the release that makes Enforce the default there** (issue #2338; the [changelog](../CHANGELOG.md) names the release). Before, a container without a chosen mode ran in Permissive. Permissive does not enforce Omnipus's kernel file or TCP limits. Omnipus's application checks and the container's own restrictions still apply. When the kernel protection is active (**Settings → Sandbox & network** shows it), this changes:

- **Files.** Writes outside the work folder need a grant. For example, connect the folder or add it under **Allowed folders** in **Settings → Sandbox & network** and restart. There is no blanket write grant for shared `/tmp`.
- **Ports of commands, on kernel 6.7 or newer.** With kernel TCP rules active and Auto network access approved, shell commands can reach TCP ports 53, 80 and 443. They do not inherit the preview port range `18000–18999`. So `git` over SSH on its usual port 22 does not work from a command: use the `https://` address; a private project then needs a sign-in or an access token.
- **Ports of connected (MCP) servers, on kernel 6.7 or newer.** Servers that Omnipus starts itself are limited to TCP ports 53, 80 and 443, the preview pages and Omnipus's own ports: a server for a database on another port, such as PostgreSQL or Redis, cannot connect to it. There is no port setting for a single server.
- **God Mode** lifts the port limit for commands. Connected servers keep it, also in God Mode. If a server needs another port, for example for a database, run Omnipus with the sandbox off. This turns off the sandbox for all agents and connected servers, not only for this one. God Mode is one switch for the whole of Omnipus, under **Settings → Protection**; turning it on for the first time can need a restart (see [God Mode](security.md#god-mode)).
- **Approvals.** With Auto on, some shell commands no longer ask for approval, because the operating system now checks them too.

With a custom seccomp profile, see [Commands are not started in the container](#commands-are-not-started-in-the-container).

**The one exception: the release that upgrades the libraries Omnipus uses to connect to WhatsApp and Matrix** (the WhatsApp pairing fix, issue #1871; the [changelog](../CHANGELOG.md) names the release). Before updating to that release, snapshot the whole data directory. On the first start after the upgrade, both channels update their stored data in place — the WhatsApp session store and the Matrix encryption store. An older release can still open the updated WhatsApp store, but not the updated Matrix store. Going back to the older release means restoring the snapshot taken before the upgrade; see [Backup and restore](#backup-and-restore) for what to copy and where the stores live.

---

## Backup and restore

The entire state of an Omnipus deployment lives under `~/.omnipus/`. Backup is a single directory snapshot:

```bash
# Stop the container so writes settle (sessions and the audit log are
# append-only JSONL — a hot snapshot is usually safe, but stopping is the
# only way to get a transactional point-in-time view).
docker compose -f docker/docker-compose.yml --profile gateway down

# Snapshot.
tar czf omnipus-backup-$(date +%F).tgz -C ./ data/

# Restart.
docker compose -f docker/docker-compose.yml --profile gateway up -d
```

Restore is the same in reverse: stop, extract the tarball into place, restart. **`master.key` must be restored alongside the data** — without it, `credentials.json` is unrecoverable. If you back up encrypted volumes with separate key management, store the master key in your secrets vault and inject it via `OMNIPUS_KEY_FILE` instead of restoring it onto disk.

**The in-app backup is not this snapshot.** Settings → Data & retention → **Back up everything** (self-hosted edition) saves your agents, workspaces, skills, MCP servers, memory and files to one bundle file, and **Restore from a backup** imports it. That bundle never holds stored keys, passwords or sign-ins, so they must be entered again after a restore; text you wrote is copied as it is, including any key pasted into it. Use the directory snapshot above when you need a complete copy, keys included, or when you are about to change versions.

**Without Docker**, the same snapshot is three steps: stop Omnipus with `omnipus stop`, copy the data directory (`~/.omnipus/`, or the path set by `OMNIPUS_HOME`), and start it again with `omnipus start`.

### The WhatsApp and Matrix stores

Two files inside the data directory matter for the library-upgrade release described in [Updating](#updating):

- **WhatsApp session store** — `workspace/whatsapp/<channel-name>/store.db`. With the default settings and a channel named `whatsapp`, that is `~/.omnipus/workspace/whatsapp/whatsapp/store.db`.
- **Matrix encryption store** — `workspace/matrix/<channel-name>/store.db`, built the same way from the channel's name under `channels` in `config.json`.

Both files are named `store.db`, and both sit inside the whole-directory snapshot above. On the first start after the upgrade, both stores are updated in place, and an older release cannot open the updated Matrix store again — so going back to an older release means restoring the snapshot taken before the upgrade. If you moved a store with `session_store_path` (WhatsApp) or `crypto_database_path` (Matrix) in `config.json`, it lives in the directory you set; snapshot that directory too.

---

## Logs

The gateway writes to two files inside the data volume's `logs/` directory:

| File | Contents |
|---|---|
| `gateway.log` | Runtime log (requests, errors, sandbox events) |
| `gateway_panic.log` | Stderr capture, populated only on a startup panic |

The default log level is `warn`. Raise `gateway.log_level` to `info` or `debug` in `config.json` when you need boot-time detail such as the `sandbox.applied` line.

**The gateway does not rotate these files itself.** On a long-running deployment they will grow unbounded.

### Host-side rotation

Mount `logs/` as a separate bind-mount and rotate with `logrotate` on the host (`/etc/logrotate.d/omnipus`):

```
/var/lib/omnipus/logs/*.log {
    daily
    rotate 14
    compress
    missingok
    copytruncate
}
```

### Docker logging driver

Run the gateway with the JSON file driver's built-in rotation (in `docker-compose.yml`):

```yaml
logging:
  driver: json-file
  options:
    max-size: "100m"
    max-file: "5"
```

This only captures stdout and stderr; the file-based `gateway.log` still grows. The container logs duplicate `gateway.log` for the most recent boot only.

For a production deployment, prefer host-side `logrotate` against the bind-mount.

---

## What happened to the other Dockerfiles

`docker/` used to hold five Dockerfiles and two compose files. ADR-067 consolidated them. `Dockerfile` (the old minimal image), `Dockerfile.full`, `Dockerfile.goreleaser.launcher` and `docker-compose.full.yml` were **deleted** — five ways to package one binary were four too many, and three of them were already documented here as unmaintained.

What remains is `Dockerfile.goreleaser` (the published release image), `Dockerfile.heavy` (build it yourself), `docker-compose.yml` and `entrypoint.sh`. If a merge or an old branch reintroduces any of the deleted files, resolve by keeping the deletion.
