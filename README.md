<div align="left">
<p>Research. Code. Write. Automate. Browse. Analyze. — named agents that ask each other for help and remember what you discussed.</p>

<p>Ask <b>Omnipus, the system agent,</b> to help create custom agents for new jobs.</p>

<p>It all runs on your own machine — no cloud account, no subscription, no data leaving your box except the calls to the AI model you choose.</p>

<p><b>New here?</b> → <a href="docs/getting-started.md">Get started in 10 minutes</a> · <a href="docs/concepts.md">How it works</a> · <a href="docs/using-omnipus-ui.md">Use the web app</a> · <a href="docs/using-omnipus-cli.md">Use the terminal</a></p>

<p>
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/React-19-61DAFB?style=flat&logo=react&logoColor=white" alt="React">
  <img src="https://img.shields.io/badge/license-MIT-green" alt="License">
  <a href="https://omnipus.ai"><img src="https://img.shields.io/badge/Website-omnipus.ai-D4AF37?style=flat&logo=google-chrome&logoColor=white" alt="Website"></a>
</p>

</div>

---

## What can Omnipus do?

People install Omnipus to get things done, not to study the architecture. Out of the box, your team can:

✓ **Build applications** with a team of coding agents

✓ **Research a topic** and get back a cited report

✓ **Create a custom expert agent** in minutes — no prompt engineering

✓ **Automate browser workflows** with approval gates

✓ **Remember decisions** across sessions and projects

✓ **Run entirely on your own machine** — your keys, no telemetry

---

## What you actually get

### A team, not a chatbot

Named colleagues you can ask for help with `@` — each keeps its own chat, and requests between them are delivered, not handed over.

No copy-paste, no re-explaining.

→ [Meet the agents](docs/concepts.md#the-agents)

### They delegate and parallelize

Agents can plan work and assign tasks to each other — follow it all on the workspace Tasks board — and break a big job into parallel subagents that report back.

→ [The Tasks board](docs/tasks.md)

### Memory that learns

When a conversation winds down, Omnipus writes a recap *and* records the lessons learned — what went well, what to improve.

The recap carries into your next session automatically, and the lessons are kept for recall, so your team builds on past work instead of starting cold.

→ [Auto-recap at session close](docs/memory.md#what-happens-when-a-session-ends)

### Agents that know your preferences

Tell them once in Settings → Profile ("be concise", "I use Python", your timezone) and every agent keeps it in mind.

→ [Tell your agents your preferences](docs/settings.md)

### Reach them anywhere

Use the web app, the terminal, or wire your agents into Telegram, Discord, Slack, WhatsApp, and 9 other chat platforms — voice notes and images included.

→ [Connectors](docs/connectors.md)

### You stay in control

Control tool access with Allow, Ask or Deny policies and review the approval requests that remain. God Mode removes global prompts; stricter per-agent policies remain in force. Use the audit log to review security activity.

→ [When an agent asks permission](docs/security.md#approve-a-request)

### Extend it

Install reusable **skills**, connect **MCP** servers, and ask Omnipus to help create custom agents for new jobs.

→ [Skills quick start](docs/skills.md#how-to-add-a-skill-and-grant-it)

### Your keys, your machine

API keys are encrypted on disk, nothing phones home, and there's no telemetry.

Pick from 35+ AI providers — including fully-local options like Ollama.

→ [LLM providers](docs/providers-and-models.md)

<details>
<summary><b>For the technically curious</b> — what's under the hood</summary>

**Single Go binary** — ~30 MB, with the web app embedded. No database, no Redis; file-based storage at `~/.omnipus/`.

**Kernel-level sandbox** — Landlock + seccomp on Linux 5.13+, a three-tier per-tool policy (allow/ask/deny), and an SSRF guard on every outbound HTTP tool. → [Sandbox modes](docs/operations/sandbox-config.md#modes)

**Encrypted credential vault** — AES-256-GCM; when the key comes from a typed passphrase it is derived with Argon2id. → [Master key and encryption](docs/operations/security-considerations.md#master-key-provisioning)

**Full audit trail** — every tool call, LLM request, and agent event lands in a replayable on-disk transcript that feeds the UI, subprocess hooks, and a tamper-evident audit log. → [Session transcript](docs/operations/observability.md#session-transcript)

**13 in-process chat channels and 35+ LLM providers** — with fallback chains, multi-key rotation, streaming, and vision. → [Connectors](docs/connectors.md) · [Providers](docs/providers-and-models.md)

**Channel-to-agent routing** — every channel instance binds to one workspace and an explicitly named chat-capable member agent. An unbound or invalid binding drops incoming messages; there is no fallback agent. → [Inbound bindings](docs/connectors.md#choosing-which-agent-answers)

</details>

---

## Meet the team

Three chat colleagues ship with Omnipus — Mia, Jim and Omnipus — alongside the native workers Planner, Researcher and General Purpose.

Their identity is locked — no silent knock-offs — but you control each one's model and tool policy.

| Agent | Role | Best at |
|---|---|---|
| **Mia** | Assistant | Your everyday starting point; answers and connects you with the right specialist. |
| **Jim** | Planner and Orchestrator | Turns a complex goal into tasks, delegates, tracks to completion. |
| **Omnipus** | System agent | Sets up and changes agents, teams, skills, connectors, providers and channels from its one ongoing conversation. |

Need more? Ask Omnipus to help create custom agents for new jobs.

---

## Install

Find your platform below. Most people want the one-line install; Windows and Intel-Mac users run Omnipus in Docker for now.

| Your system | Do this |
|---|---|
| **Linux** (x86-64 or ARM64) | [One-line install](#linux-and-macos-apple-silicon) |
| **macOS** (Apple Silicon — M1/M2/M3/M4) | [One-line install](#linux-and-macos-apple-silicon) |
| **macOS** (Intel) | [Run in Docker](#windows-and-intel-macos) — no native binary yet |
| **Windows** | [Run in Docker](#windows-and-intel-macos) — native app in progress |

Once it's running, continue to [First boot](#first-boot).

### Linux and macOS (Apple Silicon)

```bash
curl -sSL https://raw.githubusercontent.com/elicify-ai/omnipus/main/scripts/install.sh | sh
omnipus start
# open http://localhost:5000
```

The same command works on Linux (x86-64 or ARM64) and Apple-Silicon Macs — it auto-detects your system and downloads the right build. (On macOS you may need to approve the binary the first time under System Settings → Privacy & Security.)

Under the hood, the script detects your OS and architecture (`uname -s` / `uname -m`), downloads the matching `omnipus_<OS>_<arch>.tar.gz` from the latest GitHub Release, and verifies its SHA256 against the published `checksums.txt`.

It then extracts a single ~30 MB self-contained Go binary (SPA embedded via `go:embed`, no shared-lib runtime) to `/usr/local/bin/omnipus`.

It's plain POSIX `sh` — no bash-isms — so it runs on Alpine, BusyBox, macOS, and Ubuntu.

Customise via environment:

| Variable | Default | Purpose |
|---|---|---|
| `OMNIPUS_VERSION` | `latest` Release | Pin a tag, e.g. `OMNIPUS_VERSION=v0.1.0` |
| `OMNIPUS_INSTALL_DIR` | `/usr/local/bin` | Use `$HOME/.local/bin` if you don't have sudo |
| `OMNIPUS_REPO` | `elicify-ai/omnipus` | Override only for forks |

**Browser tools.** On the first `browser_navigate` / `browser_screenshot` / `serve_web` call, the gateway looks for `google-chrome` / `chromium` / `chromium-browser` on `$PATH`. If one is found it's used as-is; if not, a managed Chromium is downloaded to `$OMNIPUS_HOME/browser/chromium/` (Chrome for Testing, ~150 MB, one-time).

That download needs glibc, so on Alpine hosts install `chromium` via `apk` first — the PATH lookup then resolves and the managed download is skipped.

**Supported platforms in v0.1:** Linux amd64, Linux arm64, macOS arm64 (Apple Silicon). Other targets are tracked in [platform support](docs/operations/platform-support.md).

### Windows and Intel macOS

We don't ship a native binary for these platforms yet, so the smooth path is Docker.

**Windows** — a native Windows app is on the roadmap and actively being worked on. Until it ships, run Omnipus in Docker.

**Intel Macs** — there's no prebuilt Intel binary in v0.1 (it's deferred to v0.1.1). Use Docker, or [build from source](#from-source-contributors).

For both, we recommend the **full (heavy) Docker image**: it bundles browser automation and Python MCP support, so you get complete feature parity — nothing is missing. The build-and-run commands are in [Docker, heavy image](#docker-heavy-image) just below. If you only need chat and channels and don't care about in-app browsing, the smaller [published image](#docker-minimal-image) starts with a single `docker run`.

### Docker, minimal image

```bash
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v "$PWD/data:/root/.omnipus" \
  ghcr.io/elicify-ai/omnipus:latest
```

Then open `http://localhost:5000`. The `OMNIPUS_GATEWAY_HOST=0.0.0.0` line is required: without it the gateway listens only on the container's own loopback and the published port reaches nothing.

`OMNIPUS_GATEWAY_PUBLIC_URL` is the address you type into the browser, port included. Agents need it to show you a preview of what they build; if you publish another port, or open Omnipus from another machine, change it to match. See [Previews in Docker](docs/docker.md#previews-in-docker).

On Docker Desktop (Mac, Windows), use a Docker volume for the data: `-v omnipus-data:/root/.omnipus` in place of the `-v` line above. A folder shared from the computer works too, but then Omnipus may have to use its own checks only, without the kernel sandbox; Settings says so. On Linux both work. See [Data folder on Docker Desktop](docs/docker.md#data-folder-on-docker-desktop).

Or with compose, from a clone of this repository: see the [Docker guide](docs/docker.md#quick-start--docker-compose). Both services in the compose file are profile-gated, so a plain `docker compose up` starts nothing; start the gateway with `--profile gateway` (`docker compose -f docker/docker-compose.yml --profile gateway up -d`).

The published image (`ghcr.io/elicify-ai/omnipus:latest`) is built from [`docker/Dockerfile.goreleaser`](docker/Dockerfile.goreleaser): an Alpine image with only `ca-certificates` and `tzdata` on top of the Go binary.

Same SPA, same channels, same memory + sessions + audit log as the native install.

#### Minimal image limitations

The minimal image **deliberately excludes Chromium** to keep the artefact small. As a result:

All `browser_*` tools (for example `browser_navigate`, `browser_screenshot`, `browser_click`, `browser_get_text`) and the entire `serve_web` preview flow **will not work** out of the box.

The auto-download fallback in `pkg/tools/browser/manager.go` does fetch a managed Chromium from Chrome for Testing — but that binary is **glibc-linked** while the runtime is **Alpine (musl)**, so `exec` fails with a misleading `no such file or directory`. (The missing piece is the ELF interpreter `/lib64/ld-linux-x86-64.so.2`, not the binary itself.)

Agents gracefully fall back to `fetch_url` for read-only tasks and explain the missing capability to the user.

If you need browser tools inside Docker, use the heavy image below.

### Docker, heavy image

```bash
docker build -t omnipus:heavy -f docker/Dockerfile.heavy .
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v "$PWD/data:/home/omnipus/.omnipus" \
  omnipus:heavy
```

On Docker Desktop (Mac, Windows), use a Docker volume for the data: `-v omnipus-data:/home/omnipus/.omnipus`. A folder shared from the computer works too, but then Omnipus may have to use its own checks only, without the kernel sandbox; Settings says so. On Linux both work. See [Data folder on Docker Desktop](docs/docker.md#data-folder-on-docker-desktop).

Built from [`docker/Dockerfile.heavy`](docker/Dockerfile.heavy): it builds the web app and the Go binary itself (three stages in all), and its runtime stage is a Debian base, not Alpine. That stage adds Chrome (the full Chrome for Testing build, downloaded while the image is built), `python3` with `pip`, `uv` / `uvx`, `git`, `jq`, and `curl`.

The image is much larger than the minimal one, in exchange for first-class browser tools and Python MCP server support out of the box.

Heavy image is not currently published to GHCR — build it yourself per the snippet above. (Tracked: ship it from the same release pipeline.)

### From source (contributors)

```bash
git clone https://github.com/elicify-ai/omnipus.git
cd omnipus
make build        # builds SPA + Go binary in one step
./build/omnipus start
```

Requires Go 1.26+ and Node 24+. `make build` runs `spa-embed` first so `go:embed` picks up the latest Vite output.

### First boot

One port opens: **5000** serves the SPA, the API and agent previews (under `/preview/`). Docker users publish only this port.

The onboarding wizard runs on first visit: Welcome → Provider → API Key → Model → Account → Done.

A 256-bit AES key auto-generates at `~/.omnipus/master.key` (mode `0600`).

**Back it up** — losing it means losing every encrypted credential.

For headless deployments, pre-provision the key via `OMNIPUS_KEY_FILE` or `OMNIPUS_MASTER_KEY`. → [Master key provisioning](docs/operations/security-considerations.md#master-key-provisioning)

### Headless onboarding (no browser)

If you can't open `localhost:5000` — Docker host, remote VPS, CI runner — finish onboarding from the shell instead. Secrets are read from stdin so they never appear in `ps`:

```bash
printf '%s\n%s\n' "$OPENROUTER_API_KEY" "$ADMIN_PASSWORD" | \
  omnipus onboard --non-interactive \
    --provider openrouter \
    --api-key-stdin \
    --model 'z-ai/glm-5v-turbo' \
    --admin-username admin \
    --admin-password-stdin

omnipus start
```

`omnipus onboard --help` lists every flag (`--provider`, `--api-key`, `--api-key-stdin`, `--model`, `--admin-username`, `--admin-password`, `--admin-password-stdin`, `--non-interactive`).

It applies the same end-state mutations as the SPA wizard — config, credentials, your account, state — so you can log in immediately with the credentials you just passed.

---

## Documentation

**[→ Full documentation index](docs/README.md)** — every guide, grouped by what you're trying to do.

New here? Start with:

- [Your first 10 minutes](docs/getting-started.md) — install → first chat → build an agent
- [How Omnipus works](docs/concepts.md) — agents, sessions, memory, channels, skills (plain English)
- [Using the web app](docs/using-omnipus-ui.md) · [Using the terminal](docs/using-omnipus-cli.md)
- [Connectors](docs/connectors.md) — connect Telegram / Discord / Slack / … and choose which agent answers each

---

## Architecture

Single Go binary. File-based JSON/JSONL storage at `~/.omnipus/`. No Postgres, no Redis.

WhatsApp uses pure-Go SQLite (`modernc.org/sqlite`) in its own session namespace.

---

## Tech stack

**Backend:** Go 1.26+ · `chromedp` · `whatsmeow` · `discordgo` · `telego` · `slack-go` · `golang.org/x/sys/unix` (Landlock, seccomp).

**Frontend:** TypeScript · React 19 · Vite 8 · shadcn/ui (Radix + Tailwind v4) · AssistantUI · Phosphor Icons · Zustand · TanStack Query/Router.

---

## Status

Pre-1.0 and moving fast:

| Release | Status | Scope |
|---|---|---|
| **v0.1** | ✅ Shipped | Stabilized gateway, iframe preview, sandbox hardening |
| **#155 security hardening** | ✅ Shipped on the v0.1 line ([#157](https://github.com/elicify-ai/omnipus/issues/157)) | Pentest quick wins (closed 2026-05-04) |
| **v0.1.1** | 🚧 Current — the single release line | Founder decision 2026-09-25: no separate v0.2/v0.3 releases; v0.1.1 carries the landed workspaces redesign work and everything else on tracked issues |

A single Go binary with the web app embedded *is* the product — MIT-licensed, community-focused, no telemetry. See the [roadmap](ROADMAP.md).

---

## Contributing

Issues, PRs, and discussions are all welcome.

| If you want to… | Go to |
|---|---|
| Find live work | [open issues](https://github.com/elicify-ai/omnipus/issues) |
| Ask a question | [SUPPORT.md](SUPPORT.md) |
| Set up to build | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Understand community expectations | [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) |
| Report a vulnerability | [SECURITY.md](SECURITY.md) |
| Sign the CLA (before your first PR) | [Contributor License Agreement](CLA.md) |
| Dig into internal context — BRDs, ADRs, specs, designs | [internal documentation](docs/internal/README.md) |

The Omnipus name and logo are reserved per the [trademark policy](TRADEMARKS.md).

## License

MIT · [omnipus.ai](https://omnipus.ai)
