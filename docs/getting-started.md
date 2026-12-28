# Getting started

This page takes you from an empty machine to your first conversation with an agent. You install Omnipus, create the one admin account, and start chatting in the workspace that is created for you.

## What it is

Omnipus is a self-hosted app: you run it on your own machine or server, and everything it stores stays in one directory there. A single binary — or a single container — serves the web interface and the API on one port, `5000`. Nothing else is exposed.

The first run asks you to create the admin account that will own this install, enter your name and preferences for tone and detail, and connect one AI provider whose models power the agents. You bring the provider. A key from OpenAI or OpenRouter works, and a provider that runs models on your own machine, such as Ollama, needs no key at all. Omnipus creates everything else: a workspace named **My Workspace**, and a first agent, **Mia**, ready to talk.

## When you would use it

Use this page once, on a fresh install or a new machine. If Omnipus is already running, sign in at the same address and go straight to your [workspaces](workspaces.md). If it will not start, begin with [troubleshooting](troubleshooting.md).

## How to go from nothing to your first conversation

1. **Get a provider key.** Sign up with OpenAI or OpenRouter and copy the API key. The setup screen suggests both. Running models locally with Ollama also works and needs no key.
2. **Install Omnipus.** Pick one of the three methods in the table below and run its command.
3. **Start it.** With a native install, run `omnipus start` in a terminal. With Docker, the container from step 2 is already running.
4. **Open `http://localhost:5000`.** On a fresh install the app takes you straight to the setup wizard. On a Mac, the first start may ask you to approve the binary under System Settings, then Privacy & Security.
5. **Work through the wizard's four screens.** The wizard table below describes each one. **Finish** creates your account and saves the provider in one step, then logs you in.
6. **Select Start chatting** on the "Mia — Assistant" screen. The app opens **My Workspace** on **Chat**, its base page.
7. **Type a message and send it once a chat is available.** To choose Mia or another agent, open the sidebar and select that agent's name under the workspace: that opens the agent's main chat. The row's **⋯** menu opens **History** — earlier chats for this workspace and that agent — along with **Hide from sidebar**, **Edit**, and **Remove**. Main-chat navigation requires the matching server update; if a main chat is unavailable, use **Retry** rather than sending into an unidentified chat. There is no agent picker beside the message box. The app restores this browser's last conversation in the workspace, or opens the first conversation agent's main chat in team order, skipping workers and Omnipus. A team with no conversation agent shows its setup options with sending off; [workspaces](workspaces.md) covers that. The workspace bar at the top offers **Tasks**, **Calendar**, **Library**, **Mail**, and **Team** as panel toggles; on a narrow bar, use the panels menu.

8. **Add your next agent through Omnipus.** Connect a provider first (the wizard did that), because Omnipus needs a working model to plan with. Then select **Add agent** under your workspace in the sidebar, or **Team → Add agent → Create with Omnipus**. Omnipus's chat opens with creating an agent for that workspace already started; it asks what the agent is for, shows one summary, and creates it after you choose **Go**. See [Omnipus](using-omnipus-ui.md#omnipus).

Three ways to install, and what each is good for:

| Method | Good for | Command |
|---|---|---|
| One-line installer | Linux (x86-64 or ARM64) and Macs (Apple Silicon or Intel) | below |
| Docker, published image | Windows, and any machine with Docker | below |
| Build from source | Developers contributing to Omnipus | [project README](../README.md) |

Native install:

```bash
curl -sSL https://raw.githubusercontent.com/elicify-ai/omnipus/main/scripts/install.sh | sh
```

The installer also installs one optional document component: the PDF renderer. It is a separate download, checked against the release's `checksums.txt` before anything is installed. It goes next to the binary: on Linux under `share/omnipus/` beside the install folder's parent (for the default `/usr/local/bin`, that is `/usr/local/share/omnipus/pdfium`), on macOS beside the install folder (`/usr/local/pdfium`). On Linux the installer also installs the system libraries Chrome needs, and fonts, with `apt-get` or `dnf`.

To leave the PDF renderer out, pass an option after `sh -s --`:

```bash
curl -sSL https://raw.githubusercontent.com/elicify-ai/omnipus/main/scripts/install.sh | sh -s -- --without-pdf-renderer
```

Word, Excel and PowerPoint files open in the Library in your own browser, and an agent's page images of them are drawn by the built-in browser. Neither needs an extra component. Page images of PDF files need the PDF renderer; without it, agents still get the PDF or its text but no page images. Running the installer again follows your latest choice: a PDF renderer you leave out is removed if an earlier run installed it. Details are in [documents.md](documents.md).

Docker:

```bash
mkdir -p ./data
docker run -d \
  -p 127.0.0.1:5000:5000 \
  -e OMNIPUS_GATEWAY_HOST=0.0.0.0 \
  -e OMNIPUS_GATEWAY_PUBLIC_URL=http://localhost:5000 \
  -v "$PWD/data:/root/.omnipus" \
  ghcr.io/elicify-ai/omnipus:latest
```

`OMNIPUS_GATEWAY_HOST=0.0.0.0` is required in Docker. By default Omnipus listens on the loopback address of its own machine, and inside a container that is the container itself, not yours. Every Docker option, including a larger image with browser support, is in [docker.md](docker.md).

`OMNIPUS_GATEWAY_PUBLIC_URL` is the address you type into the browser, port included. Agents need it to show you a preview of what they build; if you publish another port, or open Omnipus from another machine, change it to match. See [Previews in Docker](docker.md#previews-in-docker).

On Docker Desktop (Mac, Windows), use a Docker volume for the data: skip `mkdir` and write `-v omnipus-data:/root/.omnipus` in place of the `-v` line. A folder shared from the computer works too, but then Omnipus may have to use its own checks only, without the kernel sandbox; Settings says so. On Linux both work. See [Data folder on Docker Desktop](docker.md#data-folder-on-docker-desktop).

The local setup wizard has four numbered screens plus a closing screen: admin username; password; your name, preferred tone and level of detail; then **Select your model provider and default model**.

| Screen | What you do | What Omnipus does |
|---|---|---|
| 1 — What should I call you? | Type the admin username | Continue accepts a nonblank name. Finish requires 2–63 characters using A–Z, a–z, 0–9, dots, dashes or underscores, starting with a letter or digit. `cli` is reserved, regardless of letter case |
| 2 — Set your password | Choose a password of at least 8 characters, twice | Shows how strong it is |
| 3 — What should I call you? (personal preferences) | Enter your name, choose Tone and How much detail | Includes these preferences when you finish setup |
| 4 — Select your model provider and default model | Pick a provider, connect it, choose **Default model**. If your provider is not listed, choose **Custom endpoint** and enter its ID, base URL, protocol and API key | Checks the connection for the model you picked |
| Last — Mia, Assistant | Select Start chatting | Opens Chat; Finish has already signed you in |

The check on screen 4 runs when you pick a model, or when you press its Check connection button. **Finish** stays locked until that check passes for the model you selected, so a working key with a broken model cannot get through setup.

## Limits and things to watch

- **One port, not two.** The web interface, the API, and agent-built previews all arrive through port `5000`. There is no second port `5001`; an older guide that opens one is out of date.
- **Port 5000 is a popular port.** The macOS AirPlay receiver and many dev tools use it. If it is taken, pick another port with `gateway.port` in the config, or the `OMNIPUS_GATEWAY_PORT` variable, and open that instead. [troubleshooting](troubleshooting.md) walks through it.
- **Keep the address private until setup is done.** Whoever completes the wizard owns the install. The default binding, and the Docker command above, keep it reachable only from your own machine.
- **The installer covers four platforms.** Linux x86-64, Linux ARM64, Apple-Silicon Macs and Intel Macs. Windows uses the Docker image instead.
- **Back up the master key.** Omnipus encrypts every secret it stores. The encryption key is `master.key`, inside the data directory: `~/.omnipus/` natively, the mounted `./data` folder with Docker. Lose it and every stored credential is unrecoverable.
- **The published ARM64 Docker image has no browser.** The x86-64 image carries Chrome; on ARM64, agents that browse the web need the larger image you build yourself — see [docker.md](docker.md).

## Related pages

- [workspaces](workspaces.md) — what the container you just landed in holds, and how to run more than one
- [agents](agents.md) — the built-in chat colleagues and workers, and how to add your own
- [concepts](concepts.md) — the mental model behind agents, workspaces, and connectors
- [settings](settings.md) — changing providers, models, and limits after the install
- [custom endpoint](custom-endpoint.md) — connect Azure OpenAI or another unlisted provider in the wizard
- [connectors](connectors.md) — reaching your agents from Telegram, Discord, and other apps
- [troubleshooting](troubleshooting.md) — the first stop when something does not start
