# Troubleshooting

Fixes for problems, grouped by symptom. For a running-but-odd gateway (the Omnipus server process), [debugging](operations/debug.md) covers reading its logs in depth.

## What it is

A symptom-first fix list for startup failures, unreachable gateways, login and API errors, model-provider rejections, credential lockouts, and stale builds. It assumes Omnipus is installed — if not, start with [getting-started.md](getting-started.md).

## How to start diagnosing

1. Open `$OMNIPUS_HOME/logs/gateway_panic.log` (default: `~/.omnipus/logs/`). Most startup failures write their full `Error: ...` line there, even when nothing appears on screen. On the terminal you see only a short line: for a port that is already in use or an address that cannot be bound, the address and the system's reason; for any other failure, a pointer to this file. The full text stays in the file because an error message can contain a password or token. Two cases do not use the file: a failure before logging is set up (for example `$OMNIPUS_HOME/logs` is a file, not a folder) prints the full error on the terminal and writes no panic log, and a launch whose terminal output is discarded (a service or a background start) shows neither line, so for a failure before logging is set up, retry in a foreground terminal or capture the service's own stderr; failures after logging starts are still written to the file. The file also holds the structured `BOOT_ABORT_REASON` line for some boot aborts, never for every failure. The panic log can contain secrets: do not share it.
2. Open `$OMNIPUS_HOME/logs/gateway.log` — the running gateway's log stream, and the reason behind most failed requests. If you set `OMNIPUS_LOG_FILE`, read that file instead; see [choosing the diagnostic log file](operations/debug.md#choosing-the-diagnostic-log-file).
3. Run `omnipus doctor`, which checks your configuration for known unsafe settings.
4. Still unexplained? Restart with `omnipus start --debug` — see [debugging](operations/debug.md).

## The gateway exits during startup

If it exits with no output at all (an unexpected crash, or a launch with no terminal), read `gateway_panic.log`, as above.

### It exits with an error after you set `gateway.host` to an IPv6 address

`gateway.host` accepts an IPv6 address with or without square brackets: `::` (all IPv6 addresses), `::1` (this machine) or `[::1]`. Older builds exited at startup for `::` because they built the listen address as `:::5000`; the error was only in `gateway_panic.log`.

### Exit code 78: the sandbox failed on a capable kernel

Exit 78 now happens only when Omnipus refuses to start rather than run half-protected: usually a kernel that claims to support Landlock fails for a reason other than a right the kernel does not know — a malformed rule, a port rule the kernel rejects, or the step that activates the policy. One other cause, the egress proxy failing to start while an egress allow-list is configured, is described below. Look for `sandbox.apply_failed` in `gateway.log`, then start with `omnipus start --sandbox=permissive` (violations logged, not blocked) or, for development only, `--sandbox=off`. Valid values are `enforce`, `permissive`, and `off`; a typo exits with code 2.

One cause of this exit was a startup-order bug on Linux 6.7 and newer (Landlock network rules): the gateway applied its list of allowed bind ports first and only then opened the egress proxy on a free local port. A free port is not on that list, so the gateway sometimes exited with `egress_proxy: listen tcp 127.0.0.1:0: bind: permission denied` (the file `gateway_panic.log` shows `BOOT_ABORT_REASON=gateway.egress_proxy.construction_failed`). It happened on some starts and not on others, for example on Fly machines. Current builds open the proxy's listener before the port list is applied, in enforce mode only; sandboxed child processes still cannot bind port 0 or any other port outside the allowed list. If you see this exact message on an older build, update rather than weakening the sandbox. If you still see it on a current build, keep `gateway.log` and `gateway_panic.log` and report it.

A kernel that is too old for a right Omnipus asks for is different: Omnipus starts anyway, at application-level enforcement, and logs `sandbox.degraded` instead of exiting — see [operations/sandbox-limitations.md](operations/sandbox-limitations.md). `OMNIPUS_ENV=production` with the sandbox weakened prints a repeating warning banner — deliberate, not a fault. Full detail: [operations/sandbox-config.md](operations/sandbox-config.md).

### It exits with "bind: address already in use"

The gateway serves everything — web app, API, and agent-built previews — on a single listener, `gateway.port`, default **5000**. There is no second preview port. If another process holds the port, the gateway retries the bind twice, then exits with a clear boot error; it never falls back to a different port.

Before returning the final bind error, the gateway runs cleanup for services created during that startup attempt. It requests shutdown of scheduled jobs, the task and mail pollers, task triggers and the plan engine, where present. Cleanup can delay the final error while active work is stopping; the delay is not guaranteed to be short. Some stop requests do not wait for every in-flight operation to finish. The same cleanup runs for errors returned by other steps in this service-startup sequence, skipping services that were not created. Check what holds the port:

```bash
lsof -i :5000 | grep LISTEN
```

Stop that process, or set another port in `~/.omnipus/config.json` and start again:

```json
{
  "gateway": { "host": "127.0.0.1", "port": 5500 }
}
```

The port is read at startup; a running gateway does not move its listener.

### Stopping the gateway takes a moment

When you stop the gateway normally — Ctrl-C, or SIGTERM from a service manager — Omnipus stops its chat channels and cancels the agent loop. It tries to let tracked work finish writing before tearing down the stores it uses, including background task runs and helper-agent turns. This cleanup also covers a helper turn already being resumed by a redirect as shutdown begins.

Shutdown has several wait budgets, not one 30-second limit. The gateway waits up to 65 seconds for active requests, limited by the time remaining on its 70-second shutdown context. Agent cleanup has separate waits of up to 30 seconds for recaps, task dispatches and helper-agent turns, and up to five seconds for each session worker. These are individual wait budgets, not a guaranteed total stop time. If the gateway's shutdown context expires, it can continue shutdown without waiting for agent cleanup to finish.

When a wait runs out, cleanup continues and the log shows a warning such as `Close: steered-turn drain budget exceeded; proceeding with teardown`. Some work or its final writes may be left unfinished.

## An agent cannot sign in to a website

| The agent says | What to do |
|---|---|
| The open page is one address, the login is for another | The page is not the website the login was saved for. If it is a website you trust, let the agent ask for a login for that address; otherwise do not go on there |
| No login is saved, and it cannot ask for one | Store it in a web-app chat with this agent, if it may request a login. Or ask an agent that may, or sign in yourself in the browser |
| No login is saved, and nobody can be asked in this run | Store the login first in a web-app chat with that agent, then [approve it for the task](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website) |
| The login is not approved for this task | Tick the login under **Website logins** in the task's Calendar entry |
| It could not be checked whether the login is approved | Omnipus could not read the task or its chat at that moment. This says nothing about your approval. Let the agent try again; if that doesn't help, check the gateway log |
| The page, or a part of it, comes from its own network rule, not from the real website | The agent imitated an answer of the website, for example for a test. Let it remove the rule and open the page again |
| Another tab connected to this page shows, or showed, a page from its own network rule | Let the agent close that tab, or remove the rule and open the real page there. Then it opens this page again |
| The website asks for a second step, and nobody can be asked | A scheduled run or a message from a chat channel can't show the card for a code or an approval. Sign in once with the agent in a chat of the web app, and let it [keep the signed-in state](browser.md#keep-a-signed-in-website-for-later) |
| Nobody answered the card in time, or the card was closed | Nothing was entered. Ask the agent for a new card |
| The page changed the code that was entered | The field cut or changed it, for example because it is too short. The agent looks at the page before it asks again |
| The page has changed since the card was shown | The code was not typed. The agent looks at the page and asks again if the website still needs a code |
| The login can only be used by the task's own agent | A helper tried to sign in during a scheduled run. The task's own agent has to do it |
| The card says that its workspace no longer exists | The workspace was deleted while the card was open. Cancel the card and ask again in a chat of a workspace that exists |
| The store for saved logins is unavailable | Check the reason in the gateway log before trying again; see the next section on credential errors |

## A connection shows a credential error (degraded)

A connector, provider, mailbox, MCP server, or assistant-connector whose stored secret is missing, was deleted, or can no longer be read is shown as degraded — the row's or card's error names the exact credential reference to fix, for example `secret reference MY_BOT_TOKEN is missing from the credential store`. Missing credential references are handled as integration-specific errors. An individual authentication failure is handled the same way when another stored entry decrypts. Every integration using that reference can be affected. Other credential failures—including malformed entry encodings—can stop startup or reject reloads and settings refreshes even if another entry decrypts. More than one integration can depend on the same credential reference. A whole-vault failure is different, as described below. The reason shows where the integration lives: a chat-channel or mailbox row on the **Connectors** screen shows it under its status badge, a provider's row under **Settings → Providers** shows it as the row's error line, and an MCP server's card under **Skills & Tools → External tools (MCP)** shows it under the status badge. **Doctor** (Settings → Protection, Security health) flags degraded chat channels only; for providers, mailboxes and MCP servers, read the reason on their own row or card.

To fix it, re-enter the credential where the row points you — **Connectors** for a chat channel or mailbox, **Settings → Providers** for a model key, the Credential Vault for a raw entry — and save. The connection recovers on the next settings save or restart.

A failure of the whole Credential Vault is different: a locked store, an unreadable or damaged file, or a master key that cannot decrypt any entry stops startup and rejects reloads and settings refreshes. Omnipus checks the store itself even when only MCP servers use its secrets, or no integration currently references them. A rejected update keeps the previous live configuration; a settings write may already have saved the proposed configuration to disk. Fix the store or supply its original master key before retrying. See [Saving a secret fails with "credential store locked"](#saving-a-secret-fails-with-credential-store-locked) below.

A fresh install with no credential-store file and no secret references can still start normally. A missing secret, or an entry that fails authentication while another stored entry can be decrypted, remains scoped to the integrations that depend on it rather than becoming a whole-vault failure.

## What a connection's save message means

When you press **Save** or **Save & Enable** in a connection's settings on the **Connectors** screen, the message you see says what happened to the running connection, not only to the saved settings. Only the first two messages below are success messages; after any other message, **Save & Enable** does not turn the connection on.

| Message | What it means | What to do |
|---|---|---|
| `Saved. The connection restarted with the new settings.` | The settings were saved and the connection restarted and is running with them. A second note says a restart was attempted and that other connections and scheduled services may have paused briefly while it ran. | Nothing. |
| `Saved.` | The settings were saved and, according to Omnipus's records, nothing needed applying: the connection is turned off, or these settings were already applied to it with no failed start, unfinished shutdown or stored token still waiting. It does not confirm that the connection is running or reachable right now. With **Save & Enable**, the enable step shows its own result instead. | Nothing for the settings. If the connection does not answer, check its status on the Connectors screen. |
| `Saved, but the connection is not running: <reason>.` | The settings were saved and applied, but the connection is not running. The reason comes from the connection, for example a rejected token. On WhatsApp, the reason "the connection to WhatsApp was lost and is being re-established automatically" means a working connection dropped and Omnipus is reconnecting in the background. | Fix the reason and save again. For the WhatsApp reconnecting reason there is nothing to fix; see [While WhatsApp reconnects](connectors/whatsapp_native.md#while-whatsapp-reconnects). |
| `Saved. The restart was not confirmed yet; check the connection status in a moment.` | The settings were saved, but the restart did not confirm in time. | Check the connection's status on the Connectors screen shortly. |
| `Saved, but applying the change did not complete: <reason>. Check the connection status before retrying.` | The settings were saved, but applying them to the running connection failed. This message does not mean the old settings are still running. When Omnipus can read the connection's state, a second message follows: `The connection is currently: running.`, `not running.` or `not loaded.` | Check the status, fix the reason, then save again. |
| `settings saved, but the running configuration could not be refreshed; the connection was not restarted` | The settings are on disk, but the running configuration was not updated and the connection was not restarted. | Save again. The next successful save, or the next configuration reload, loads the saved settings. |
| `The credential was saved, but the configuration change was not: …` | A token or other secret from this save was stored, then saving the rest failed. Nothing else was applied, and the connection keeps its previous token until it next restarts. A restart picks up the new value only when the saved settings refer to the credential this form writes (the usual case); if they refer to a different stored credential, the new value stays stored but unused. | Save again: a successful save of the same form applies everything. |
| `could not save config` or another error | Nothing was saved. | Fix the cause shown and save again. |

When **Save & Enable** does go on to turn the connection on, that enable step reports its own result. If the connection does not start, the message is `Saved, but the connection is not running: <reason>.` — the same not-running wording as a save that applied but did not start — and not **Channel configured and enabled**. The turned-on setting stays saved, so the card shows **Disable**, not Enable. Open **Configure**, correct the credential, and select **Save**. Saving again applies the settings to a connector that is still turned on. Or select **Disable** on the card, then **Enable**. On WhatsApp, that message also appears when you select **Save & Enable** on a connection that is already turned on but is reconnecting. There is no credential to correct in that case; see [While WhatsApp reconnects](connectors/whatsapp_native.md#while-whatsapp-reconnects). If the turned-on setting is saved but Omnipus cannot confirm that the connection started in time, the message is `The connector is enabled, but its start could not be confirmed yet.` The turned-on setting stays saved. Check the connector's card rather than treating that as a successful start.

### Saving again with the same values

For an enabled connection, pressing **Save** again without changing anything retries an application of the settings that did not finish. Omnipus decides from its own records of applying and starting the connection, not by testing whether the connection is connected right now. When those records show one of the cases below, it restarts the connection and reports the new result:

- a restart that failed earlier;
- a start that failed when the gateway started;
- a shutdown of the previous connection that did not finish;
- a token you stored through **Configure** that was never applied. Leave the token field blank and save; the stored token is used, and you do not need to type it again. This works when the saved settings select the reference the token was stored under.
- a connection that could not be built at all, for example because its credential reference could not be resolved. While the cause lasts, each save reports the real failure. Once you fix the cause, the same save builds and starts the connection, again without re-entering a stored token.

When none of these cases is recorded, the save answers `Saved.` without restarting anything, even if the connection has since dropped on its own. `Saved.` therefore does not prove that the connection is running; check its status on the Connectors screen. A WhatsApp connection that is reconnecting in the background also answers `Saved.`, and its card still shows **Enabled**; see [While WhatsApp reconnects](connectors/whatsapp_native.md#while-whatsapp-reconnects).

## The bot ignores someone

A connector whose **Allow From** list is not empty ignores messages from everyone not on the list and sends them no reply. Open the connector's **Configure** panel on the **Connectors** screen. A line `Ignored <count> messages from senders not on the allowed list. Latest: <ids>` means it has ignored such messages since the connector last started; the ids are the latest ignored senders, most recent first. To let that person in, select and copy their id from the line, add it to **Allow From** (separate ids with commas or spaces; on WhatsApp, with commas only), and save. The gateway log also records a newly ignored sender, once, with the message `channel ignored a sender not on the allowed list` and the sender's id — never the message text. A sender is logged again only after 20 other senders have been ignored since. With an empty **Allow From** list, nobody is ignored.

## The agent says a connection is set to "Only answer"

An agent that tries to start a message on a connector set to **Only answer** is refused with a message that ends `The operator can change it in Connectors > <platform> > Configure ("Answer and also start messages"). Nothing was sent.` To allow it, open **Connectors**, open the connector's **Configure** panel, and in **Starting messages** choose **Answer and also start messages**. List the people and groups the agent may message, then press that section's own **Save**. Starting messages works on Discord and Telegram only; see [Starting messages](connectors.md#starting-messages).

## Saving Starting messages is refused or shows a warning

| Message | What it means | What to do |
|---|---|---|
| `An earlier change to this connection did not finish applying, so nothing was saved. …` | The connection's saved and running settings differ, because an earlier change was not applied. While they differ, a list save is accepted only if every permission it leaves in place is already granted in both the saved and the running settings. Switching to **Only answer** without adding ids is always accepted. Removing only some ids can still be refused, for example after the connector was bound to a different agent or workspace. | Finish applying the earlier change: any successful save of this connection, or disable and enable it. Then save the list again. |
| `Discord could not be reached to check <ids>; nothing was saved; try again` | Omnipus could not ask Discord about the new ids in time. It does not mean the ids are wrong. | Check that the connector is connected, wait a moment, and save again. |
| `Connect the channel first to add Discord ids.` | New Discord ids are checked with Discord, which needs the connector running. | Start the connector, then save again. |
| `Saved and in force for starting messages. Other settings could not be refreshed: the running configuration could not be reloaded. Check the server log.` | The new list was saved and is already in force. Only other settings of the running configuration could not be refreshed. | Nothing for the list. Check the server log for why the reload failed before relying on other recent changes. |

## An agent-started message never arrived

An agent's started message is reported as `accepted for sending … (delivery not confirmed)`. That only means it was handed over for sending. If sending fails later, or the message is dropped because the connector's queue is full, no notice is posted in the chat; the failure appears only in the gateway log, as `Send failed` or `Outbound queue full, message dropped`. Ordinary replies keep their usual in-chat notices. On Discord, a direct message to a person is refused, and logged the same way, when Discord does not let the bot open the direct message, or does not answer within 5 seconds (for example while rate limiting it). A message that was refused is never sent later.

## The app could not confirm who is signed in

If the connection drops while the app checks who is signed in, it shows **Could not confirm who is signed in, so nothing for this account has loaded.** No account activity starts until the server answers that check.

The app tries again automatically when the browser reports that the connection is back. Between failed checks it also retries after 1, 2, 4, 8 and 16 seconds, then every 30 seconds. **Retry** stays available if you want to ask again yourself. These retries do not reload the page or sign you out just because a request failed.

## Every request returns 401 Unauthorized

The web app signs you in once, then uses a session cookie; signing in does not give you a token. Scripts must send a Bearer token: the one in the file `cli.token` in the Omnipus home folder, or the one `omnipus onboard` showed for your account. `OMNIPUS_BEARER_TOKEN` works only while there is no account and no command-line token.

| Message you see | Why it happens | What to do |
|---|---|---|
| `unauthorized: no users configured, complete onboarding first` | Fresh install: no account, no `OMNIPUS_BEARER_TOKEN` | Complete onboarding — next section |
| `unauthorized: missing Bearer token` | A script sent no token, or your browser session expired | Sign in again, or send a Bearer token |
| `unauthorized: invalid Bearer token` | The token matches no account and no command-line token. Tokens that earlier versions created at browser sign-in usually stop working the next time that person signs in. To end all tokens of an account for certain, change its password. | Use the token in `cli.token`. |

For local development only, `"dev_mode_bypass": true` under `gateway` lets requests through with no token. The gateway warns at boot. While bypass is on, the REST API returns HTTP 503 on protected `/api/v1/` admin routes, including requests to add, edit, delete, or test an MCP server. The **Skills & Tools** screen disables those controls while bypass is on. Configuration saves through the REST API also return 503 if they include MCP server settings (`tools.mcp`), even if the values are unchanged, or set the whole `tools` section to `null`. Never enable it on a machine others can reach.

In development mode the **Settings > Sign-in** list of signed-in browsers is refused on purpose (403) and shows "Signed-in browsers could not be loaded". It works again once `dev_mode_bypass` is off and you sign in.

## Chat replies with a limited-mode message

On a fresh install the gateway boots into **limited mode**: it serves the web app but has no model, and every chat message returns the reason, such as `no default model configured; gateway started in limited mode`. The same happens when the API key behind your default model stops resolving; each reply then names the credential at fault.

Finish onboarding to fix it. Open `http://localhost:5000` — on a fresh install every screen leads to the wizard (your name, a password, then a provider and its API key). Without a browser, `omnipus onboard` prompts for provider, key, model, and account.

## A chat turn stops before a finished answer

If a turn fails after text starts streaming, chat shows a failure message in place of the unfinished reply, at every detail level; after you reopen or reload the chat, the saved text of that reply can appear again next to the failure message. Set the detail level to **Verbose** or **Debug** (**Profile → Chat display → Detail level**) before retrying to see each tool call's result and any available technical details. A turn you stop yourself still keeps its partial reply.

After you stop a turn, look for **This turn was stopped before it finished.** It appears on a separate line or under the partial reply if the line has not loaded. Scrolling the line out of view does not add a second copy. If you press Stop before any text appears, you still see the notice. In older conversations saved before the message order was fixed (#1775), the notice can sit above the partial reply, and the reply can be split in two. The reply is still there.

A provider can also report an error after it has already started streaming a reply (OpenRouter does this when an upstream model fails). Omnipus runs none of the tool calls in that reply, does not add its text to the agent's conversation history, and names the failure by the provider's own error code instead of calling everything a network fault. Text that was already shown can stay in the chat:

| What the provider reported | What you see | Retried? |
|---|---|---|
| A temporary fault (server error, overloaded, timeout) | The connection-failure message | Yes, when nothing of the reply was shown yet — see the next section |
| The model's reply did not match a required format (Anthropic's `schema_enforcement_failed`) | The generic unknown-failure message; **Verbose chat** adds Anthropic's stop reason and that none of the reply's tool calls ran and that the reply is not added to the agent's conversation history | Yes, when nothing of the reply was shown yet |
| Rate limit (429) | The rate-limit message | Yes — see the next section |
| Billing or credit (402) | The billing message | No |
| Bad or missing key (401, 403) | The provider-rejected-your-key message | No |
| The request itself was rejected (400, 422) | The provider-rejected message, when no Fallback model could answer instead | No — the next Fallback model is tried instead |
| The conversation is too long for the model (`context_length_exceeded`, "maximum context length") | The context-window notice below, while Omnipus shortens the conversation | No — the conversation is shortened instead of asking another model |
| Moderation or content policy: a documented refusal code or type, or a message stating that the request was blocked, flagged or refused under a policy — on any code except 402, 429 and server errors, which keep the rows above (a 403 guardrail block is a refusal) | The content-policy message | No |
| A code Omnipus does not recognise | The generic unknown-failure message | No |

When several models were tried, the message names the failure of the last model that was called; the **Verbose** and **Debug** detail levels also show why the earlier ones failed.

A billing or key error is never retried, because every attempt would be billed and fail the same way. When the provider gave a reason, the failure line quotes the provider's own words (secrets masked); the full technical details appear only at the **Verbose** or **Debug** detail level (**Profile → Chat display → Detail level**).

If the agent reaches its tool-call limit before a final answer, chat keeps the narration and adds a separate limit notice that remains when you reopen the conversation. Closing the originating browser connection does not cancel the turn or redirect that notice to another conversation: terminal delivery retains the conversation's session ID. Conflicting tool names stop the turn with a notice that two tools have the same name, rather than silence; when one of them comes from a connected MCP server, the notice asks you to check the agent's tools and MCP servers.

## A chat could not be saved

If chat says to repair the storage and restart Omnipus, the drive did not confirm that chat's save. The agent's conversation context keeps the last confirmed window; an unconfirmed change does not replace it. Repeated sends in the same chat will not retry the failed save. Each refused message shows this notice, and it stays there when you scroll to older messages and back. The chat does not wait for an answer to a refused message. Check the drive holding Omnipus's data: make sure it is available, writable and has free space. After fixing the problem, restart Omnipus, reopen the chat, and check what is there before you send again. A tool can have acted even if its result was not saved.

If opening a chat repairs its saved history, the application log records the chat ID and the number of bytes and lines removed. A failed repair also records where it stopped. These entries do not include messages.

A reply that is still visible while it finishes is not by itself a save error. If Omnipus shuts down before the drive confirms the latest entries, the server log reports the save as **not confirmed**, rather than reporting a refusal. The latest unconfirmed entries might not be there when you reopen the chat.

A sudden power cut or crash is different: there is no such log entry for the interrupted save. The last entries can be missing when you reopen the chat: the newest part of a reply, recent tool steps, or the record that a tool started. That tool may already have acted.

## A helper finished but the open parent chat is blank

Check the parent's current state first. Progress, checkpoints and shared artifacts do not start a parent reply. An intentionally stopped parent retains a helper's result until a legitimate continuation; a parent with an unanswered question card handles the report with your answer rather than starting a separate reply.

A helper's finished result, question, blocker or failure is saved as an event line in the parent chat, independently of whether the parent repeats it. The parent's new reply appears in the open chat as it is written, without a reload. A Judge ending also appears in the parent chat. Saved event lines and the parent's replies remain after reload; the internal continuation input is not displayed as a message from you.

If an expected event or reply is missing, inspect the helper's current state and the gateway's delivery or storage errors before assuming the report was lost. A storage failure can leave an event pending repair, and a failed wake publication remains retryable. Report the parent and helper session IDs and whether reloading reveals the missing event or reply. Do not restart the gateway as a workaround.

## A background result says the agent was not woken

This warning concerns delivery of one notification, not rerunning or undoing the background work. Omnipus tries the handoff up to three times within the caller's existing window: up to five seconds per attempt, with one- and two-second cancellable waits. A caller deadline after an unsuccessful attempt still triggers the warning; intentional cancellation suppresses it and stops later attempts. A notification accepted by the bus is queued, not a guarantee that the receiving agent has executed it.

Check the original conversation and any saved tool result before asking to rerun work. A real tool warning names the tool (or **background tool** if its name is unsafe) and a short tool-call reference. Generic warnings identify only a fixed source, such as a plan update; another path may still have dispatched the agent directly. Send a normal message if you want the agent to continue from the result.

If saving succeeded, the same system line is used live and in reopened history for that session. Only the permitted original platform conversation gets a single best-effort external warning, with no redirect to another chat/account. A full or closed outbound queue can reject it; enqueue acceptance is not network delivery. If history cannot be written, the durable line may be absent, although an allowed live error or origin warning may still be possible. Check disk space, file permissions and session paths before relying on saved history; repairing them does not by itself replay the failed notification.

The gateway's new **Async notification publish failed** records identify actual failed attempt numbers, their retry/final decision, a fixed source and a notice ID; optional tool/session references are shortened digests. They do not contain notification output, command arguments, raw routes or raw error causes. **Async notification origin warning enqueue rejected** separately means the one external enqueue was not accepted; it does not distinguish a full queue from a closed one.

**Async notification secondary warning failed** is an error-level record about the warning itself, not another attempt to wake the agent:

| Stage | Meaning |
|---|---|
| `notice_save` | Omnipus could not save the system warning: the save failed, the conversation storage was unavailable, or the notification had no conversation to save it in. |
| `origin_read` | Omnipus could not read the saved conversation origin to decide whether an external warning was allowed. |

Both stages use `error_class=secondary_warning_failure`, a fixed source and the same `notice_id` as the failed notification's other diagnostics. Only the existing validated tool name and shortened tool/session references may be added. These records contain no raw error cause or type, conversation route, notification content, command arguments, tool output, question or approval text. A refused audience without a read error does not produce this secondary-error record.

Logging does not repair or replay the handoff, prove that the warning was saved or delivered, or guarantee that a configured log sink was enabled and wrote successfully. These are safe notification diagnostics, not a claim that every unrelated log record is content-free. See [Background results](tools.md#background-results).

## A task is refused before work starts

Errors saying the assigned agent's store was not found, or that a task session could not be created, mean Omnipus could not create the task's conversation. A queued dispatch or manual start refuses to hand work to either a native agent or an external command-line agent in that case. It does not consume an execution attempt or add a run-history entry.

Read the returned error and the gateway log. A conversation-creation error keeps the underlying storage cause, such as a path that is not a directory or cannot be written. Resolve that cause, or restore the assigned agent's conversation store, before retrying. Do not create a replacement conversation by hand.

A queued dispatch tries to save **Failed** and verifies the saved status. A new manual start through the web app or `run_task` instead tries to restore the task's previous status. If task storage itself cannot save that change, **In Progress** is not proof that work started; check the error and run history. See [tasks](tasks.md#if-the-task-conversation-cannot-be-created).

This is a pre-start refusal, not a failure after tools or an external command have already acted. It does not imply that a later execution failure undoes those actions.

## A heartbeat or scheduled check-in is skipped

Read the gateway diagnostic log. These cron warnings remain visible at the default **warn** log level and carry the affected `job_id`.

| Warning | Meaning | What to check |
|---|---|---|
| `previous run still in progress` (`reason: overlap`) | Omnipus still considers an earlier run in progress and skips this tick rather than starting overlapping work. | Inspect that job's current work and cleanup before retrying it. |
| `no owning agent` (`reason: owner-missing`) | The job has no owning agent ID, so it cannot run through the agent runner. | Check its agent assignment and workspace heartbeat configuration. |
| `one-time job was running when the previous process stopped; running it again` | At gateway startup, a one-time schedule of the gateway's own scheduler was found mid-run from the previous process, which stopped before saving the outcome. It runs again once, so it may repeat work the stopped run already did. A one-time time that passed while the gateway was not running is still skipped, not replayed. | Check whether the stopped run already did the work. |
| `one-time trigger was running when the previous process stopped; running it again at this boot` | The same recovery for a scheduled task's one-time trigger (a task set to run once): the previous process started that run and stopped before saving the outcome, so the next gateway start runs it again once. A one-time time that passed while the gateway was not running is still skipped, not replayed, and a trigger you edited while the gateway was down keeps the edited rule instead. | Check whether the stopped run already did the work. |
| `scheduled fire was missed while Omnipus was down; recorded, not replayed` | A task's scheduled fire (its next pending occurrence, or a one-time time) came due while the gateway was not running. It is recorded once as a `missed` entry on the task's run history and the Calendar, so the gap is visible; it is never replayed. | Nothing to do — the entry is informational. Re-run the task manually with Run-now if it should catch up. |

Cron's `failed to save store`, `failed to persist skip-reschedule` and `failed to persist Running reset` diagnostics are logged at **ERROR**, with `job_id` (or `job_ids` for a batch) and the underlying storage error. Work may already have happened even though its latest state was not saved. Resolve the disk, permissions or path problem before relying on the saved state after a restart. The error does not undo completed work, and retrying may repeat earlier actions.

## An agent could not make a picture

When `create_image` makes no picture, the chat shows one fixed line. What to do depends on the line:

| The line says | What to do |
|---|---|
| No image model is chosen, the provider is no longer connected, or it uses its own address | Open **Settings**, **Providers**, and choose an image model on the card **Image model**. Pictures work only with a provider's original address |
| The model can only create pictures, not change them | Choose another image model, or ask for a new picture without a starting picture |
| The ChatGPT sign-in has ended, the provider is signed out in Omnipus, or the saved key was not accepted | Open the provider's settings and sign in again or enter a new key |
| The account is out of credit, or the plan has no pictures left for now | Top up or wait, or choose another image model |
| The provider declined the picture because of its content rules | Describe the picture differently and ask again |
| The provider can't be reached | Nothing was sent. Check your network or proxy, then use **Try again** |
| The connection dropped, or the complete picture did not arrive within 11 minutes | The picture may have been charged, so Omnipus did not try again by itself. Use **Try again** if you still want it |
| Too many requests | Wait a moment, then ask again |
| The provider answered with an error, or did not send a usable picture | The picture may have been charged. The provider's own text is in the gateway log |
| The folder can't be written to, or the picture was made but could not be saved | Check that the agent's working folder can be written to and has room |
| A starting picture can't be used | The line gives the reason: the file can't be opened, it is not a PNG, JPEG or WebP picture, it is too large, or there are more than 4 |

The provider's own error text is never shown in the chat. It is in the gateway log, cleaned of secrets and cut to 300 characters, together with the kind of failure and the status number.

A line that says the picture is saved but was not shown is not a failure: the file is in the folder `images` of the agent's working folder. This happens after **Stop**, or when the chat app could not take the picture.

## The model provider can't be reached or is busy

When a request to the model provider fails for a reason that usually passes — the connection drops, the name cannot be looked up, the provider is overloaded (429, 503, 529) or it stops in the middle of an answer — Omnipus tries again automatically. It makes up to **5 more attempts**, waiting about **2, 5, 10, 20 and 40 seconds** in between (about a minute and a half in total). When the provider says how long to wait (a `Retry-After` of up to 120 seconds), that wait is used instead.

While it waits, the chat shows a live line from the first failed attempt on, saying what went wrong in plain words — a rate limit ("is rate-limiting requests right now"), a connection problem ("could not be reached"), an overloaded or erroring provider ("is overloaded or returning server errors"), a reply that stopped midway ("stopped responding mid-answer") or a general "ran into a problem" — together with the attempt number ("attempt 2 of 6") and a countdown to the next try. The countdown is rounded to the nearest second and shows at least 0:01 while any wait remains, so the cause stays visible even for a short wait; the line changes to "Retrying now…" when the next try is due, not before. **Stop** ends the wait at once. On a channel such as Telegram you get one "Retrying — please wait..." message. A helper's own chat shows the same line for the helper's requests, also before the helper has written anything.

While a helper waits on its model, the main chat — the chat you started — also shows a line that starts with the helper's name, for example "Researcher: openrouter is rate-limiting requests right now. Retrying automatically in 0:10 (attempt 2 of 6)." It appears whether or not the main agent is still writing its own reply, and it comes back after you reload the chat while the helper still waits, with the countdown measured from the server's current time. This also applies to a helper's own helper: its line appears in the main chat, not in the chat of the helper in between. When the helper's name is unknown (for example the agent was deleted), the line starts with "Helper". The line changes to the helper's recovered line when its retry works, disappears when the helper's model answers, and disappears when the helper finishes, fails or is stopped. At most three helper lines are shown at once; further helpers are counted in one summary line. Your main agent's own notices are unchanged and stay above the helper lines.

When a retry succeeds and the Detail level is Verbose or Debug, the chat notes that the connection came back and after how many retries.

The retry and waiting notices, and a helper's recovered line in the main chat, are live only: they are not saved in either chat, so reopening a finished conversation does not show them. The note that the connection came back is saved: it stays after a reload and shows when the Detail level is Verbose or Debug. The note that a fallback model answered is still saved, in the helper's own chat only. On a channel such as Telegram, the single "Retrying — please wait..." message covers only the agent you talk to there, never its helpers. The reason: a helper works in the background and never posts to a chat channel itself, so a helper that is waiting on its model sends nothing there itself; its finished result reaches the channel through the main agent's reply. To see a helper's wait, open the conversation in the web app, where the main chat shows the helper's named line.

After a gateway upgrade, reload every browser tab that stayed open across it; the "New version available — refresh to update" message asks for this. Until it is reloaded, such a tab does not yet show the new helper retry lines, because it still runs the previous copy of the web app. It also refuses server messages that contain parts it does not recognise, so if the connection reconnects before the reload, the tab can miss approvals, questions and secret requests that are still waiting, or keep showing one that is no longer waiting. A reload shows the current state.

If the last attempt also fails, the turn ends with the cause in plain words — for example "We couldn't reach the model provider" — and your message stays in the chat, so you can retry or switch models.

Failures outside this connection-retry plan:

| Failure | What happens |
|---|---|
| A wrong or missing key, or no credit (401, 402, 403), without recognised content-policy evidence | The same model is not retried by this connection-retry plan. The next eligible configured fallback is tried; if none can answer, the failure is shown |
| The provider says the model was not found or is not offered | The next eligible configured fallback is tried. If no model can answer, the chat shows the applicable final error. When that error is that the model was not found, the notice asks you to choose a model offered by the provider in the agent's settings |
| The conversation is too long for the model | Omnipus tries shortening the conversation rather than switching models. If it cannot shorten it further, or the context-retry limit is reached, the request fails |
| The provider is slow or silent rather than unreachable | Handled by the per-request time limit and the 5-minute silence limit instead, because each such attempt can already take minutes |
| Part of the reply was already shown when the failure happened | Not retried, so you never see half an answer followed by a second copy |

When the agent has a fallback model, the first model hands over to the fallback at once on a dropped connection or an overload (a rate limit is retried up to 3 times first). The automatic retries above apply to the last model Omnipus can still try.

## The model has gone quiet

A provider can stop sending anything in the middle of a reply. Omnipus waits up to the silence limit before it ends the call — 5 minutes by default, or the `stream_stall_timeout` set for that model; that limit is unchanged. A provider that answers a streaming request with one plain JSON reply, instead of a stream of events, is accepted and shown. That reply is still subject to the silence limit: if the provider sends only the headers, or part of the body, and then nothing, the call ends when the limit elapses, while a reply that keeps arriving is not cut off. So you can tell a slow answer from a stalled one, the chat shows a calm notice once the model has said nothing for **30 seconds** ("the model hasn't responded for … seconds, still waiting"). When the model is streaming, the notice also says when the silence limit would end the call. The notice disappears as soon as anything arrives again, and **Stop** stays available the whole time. For a helper, the notice appears in the helper's own chat and, starting with the helper's name, in the main chat, and it clears in both when the helper's model answers. If a retry is scheduled while the notice is showing, the notice clears and the retry countdown stays, also after a reload.

Anything the provider sends counts as a sign of life, including the model's hidden reasoning and the provider's keep-alive messages, so a model that is thinking without showing text does not trigger the notice. A reply that is not streamed counts as silent until it arrives. A fallback reply can stream when its provider and chat channel support streaming. A wait between automatic retries is shown by the retry line, not as silence.

Before the reply starts, the waiting notice shows an end time for **this attempt** only when the provider reports its request limit (`request_timeout`, 120 seconds by default). It uses that limit from the attempt's start. If the provider does not report the limit, the pre-reply notice has no end time. For an agent with one configured model, a call that sends nothing before its limit can be tried up to **3 times in total**, unless you press **Stop**. When an end time is available, the notice also shows the attempt number, for example "attempt 1 of 3". When fallbacks are configured, Omnipus tries the next available model after a timeout instead; three provider calls are not guaranteed across a fallback chain. Before a same-model retry, the chat names the model, for example "model-a did not start answering in time. Retrying automatically in 0:02 (attempt 2 of 3)." The countdown is an example, not a fixed wait. If all three single-model attempts time out, the final error starts with "The model provider didn’t answer this request in time."

## The model ended its answer without sending anything

On a connection that uses the OpenAI-compatible streaming format, the provider can close a streamed answer without sending any text, any tool call or any signal that the answer is finished. Omnipus does not treat that as a valid empty reply. It follows the same rule as a call that never answered: when the agent has a fallback model, the fallback is tried; otherwise the call is tried again, 3 attempts in total, with a retry line in between that names the model, for example "model-a sent an empty reply. Retrying automatically in 0:02 (attempt 2 of 3)." If every attempt ends empty, the turn ends with the error `provider_empty_reply`: "The model provider ended its answer without sending anything." Retry. If it keeps happening, set the detail level to **Verbose** or **Debug** (**Profile → Chat display → Detail level**) before retrying again, then inspect any **Technical details** shown with the new failure. Raising the level after a failure or reopening the chat does not recover details that were not kept.

## An agent on OpenRouter says it can't find its tools

With OpenRouter, an agent may suddenly say that it can't find its tools, or that it sees only a few of them. First check the agent's tool permissions and which connected servers are assigned to it. If those are right, the cause may be OpenRouter's own **Tool search**. If your OpenRouter workspace offers it, try turning it off and test in a new chat.

## The agent can't go on in the browser

Look for these phrases in the browser tool's result. Messages about website logins are under [an agent cannot sign in to a website](#an-agent-cannot-sign-in-to-a-website).

| The result contains | What it means | What you can do |
|---|---|---|
| "… does not exist (name not found)" | No website has this address, often a typing error | Check the address |
| "the name lookup for … failed" | The address could not be checked; it may still exist | Check the internet connection of the computer Omnipus runs on, then try again |
| "… is refused by the address protection" | Omnipus does not open this address, for example one in your private network | An operator can allow it; see [security](security.md) |
| "this page asks to prove that a person is there" | A captcha. The agent doesn't solve it | Solve it in the browser panel, then send a message. If you can't use the panel, ask for the page's address |
| "… elements match …, nothing was done" | Several things fit, for example three **Delete** buttons | Ask the agent to check the list and identify the right one |
| "a person clicked or typed in this tab while this was running, so it stopped" | You, or someone else in this workspace, used the tab while the agent was in the middle of an action with several parts | Finish what you are doing. Check which parts ran, then ask the agent to look at the page and go on |
| "video needs the live view" | A recording with video needs the live view, which is off or not available, for example on Windows | Start a new recording without video for steps and pictures |

## The provider rejects your model requests

A `model_route_unavailable` notice means Omnipus could not set up the named provider/model connection from its saved settings. No request was sent to that pair, and a global-default connection was not substituted. Check the provider's API key or sign-in and endpoint settings before trying again. The notice names the pair; scrubbed setup details are available only live, at the **Verbose** or **Debug** detail level (**Profile → Chat display → Detail level**).

For an HTTP 400 rejection, the failure notice distinguishes a wrong model from an otherwise unclassified bad request:

| Notice | Meaning and next step |
|---|---|
| `bad_model`, naming the provider and model | The provider specifically reported that the model was not found or is not offered. When the agent has a backup model configured, Omnipus answers from it and a fallback notice names both models; if no backup exists, or the last model called is rejected this way, the failure stops the chat turn or task. Choose a model offered by that provider in the agent's settings. |
| `HTTP 400: Bad Request; format`, naming the provider and model | The provider rejected the request, but did not identify a more specific cause. This does **not** prove the model is unavailable. When the agent has a Fallback model, Omnipus asks it instead and a fallback notice names both models; you see this notice only when no Fallback model is configured or the last one called rejected the request too. Set the detail level to **Verbose** or **Debug** before reproducing it to inspect the available technical detail. |

A confirmed wrong-model error stops all attachment recovery too: removing an image or converting a PDF cannot make a missing model exist. For availability prose, Omnipus reads the clause's **subject** — what is unavailable — rather than searching for the word “model”.

The supported model wording is a simple **model is not available/offered** statement. It can start with **the**, **this** or **a**, include **requested** before **model**, and name a model identifier. It can end with **on/by this provider**. A neutral error prefix can introduce the clause with punctuation, including a colon with no following space. Input-type subjects are different, even when they mention a model:

| Provider wording | How Omnipus treats it |
|---|---|
| `The model 'm' is not available.` or `Model 'm' is not offered by this provider.` | Positive model-unavailability evidence: `bad_model`, with no attachment retry. |
| `This model is not available.`, `The requested model m is not available.` or `A model 'm' is not available.` | The subject is still the model: `bad_model`, with no attachment retry. |
| `Request rejected:model m is not available.` | The colon introduces a model-subject clause; a missing space after it does not change the classification. |
| `Model 'm': image input is not available.` or `Model 'm' is not available for image input.` | An image-input restriction, not proof that the model is missing. Existing attachment recovery can still apply. |
| `Image input for model 'm' is not available.` or `Image input for this model is not available.` | The unavailable subject is image input, even though the sentence mentions a model. Existing image recovery can still apply. |
| `PDF input for model 'm' is not available.` or `PDF input for this model is not available.` | A PDF-input restriction, not proof that the model is missing. Existing PDF-to-text recovery can still apply. |

This is a limited diagnostic grammar, not a general English interpretation. Unsupported subjects, qualifiers or compound availability messages are not treated as proof of a missing model; existing bad-request classification and eligible attachment recovery remain available. A generic bad-request notice does not prove that the configured model is valid, either. Other specific error classifications keep their existing rules.

A structured `model_not_found` code is authoritative even if its text also mentions attachments, authentication or rate limits.

The same safe explanation is saved in the conversation and remains after reopening it, including when an empty-response retry fails. Helper failure handbacks use translated explanations even for unfamiliar streaming error codes. Raw provider response text is not saved as that explanation. Technical detail is live-only and scrubbed for credentials; raising the detail level after delivery or reopening history does not recover discarded detail. Existing attachment recovery, context-length handling, and authentication, billing and rate-limit classifications still take their own paths.

**"Context window exceeded. Compressing history and retrying..."** means the model provider rejected a request as too long. Omnipus first removes injected recall, then removes the oldest eligible whole piece — a complete old step (assistant calls plus all their matching results), or an older assistant reply that made no tool calls, whichever comes first in the conversation; if nothing can leave, it removes skill text it had brought back, then shortens retained tool-result text, a freshly loaded skill last. It does this even when its own estimate says the request fits. Each retry must contain less retained content: the context retry counter is not reset, and there are at most two such retries after the initial request.

This is an internal retry notice, not a data-loss event: relief changes the model's view, not the admitted archive text. It keeps the original user message and media, instructions, call/result structure and unconsumed steering. If those required parts still do not fit, Omnipus returns the last real provider rejection when no further reduction is possible or the retry limit is reached. It does not stop merely because a local size estimate says the immutable remainder is too large.

A storage or projection error is different. If Omnipus cannot save the window change, it stops with that genuine error instead of sending a request that disagrees with the saved state. See [memory](memory.md#how-long-conversations-stay-in-view) for what can leave the live window and what an aborted turn rolls back.

If the final streamed reply cannot be saved, the chat shows a save-error notice and reports a failed turn rather than a successful answer. When the drive refuses to confirm the save, the notice says **"Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."**; a plain write failure shows **"Sorry, I couldn't save your message — please try again later."** This failure is visible at every detail level; **Verbose** and **Debug** add technical details. After a refusal, follow [A chat could not be saved](#a-chat-could-not-be-saved): repeated sends in that chat do not retry the save until Omnipus restarts. Other conversation-storage failures also stop the affected operation, but their wording depends on the failing path.

A failed write does not prove that the reply or its error notice was saved. The current connection's retained event history can carry the notice, and active-turn handling attempts to record it, but failing storage can prevent that record too. After a reload or restart, inspect the saved history and gateway log rather than assuming the notice must return. Fix disk space, permissions or the path problem before retrying. If the save was refused, restart Omnipus before sending again (see [A chat could not be saved](#a-chat-could-not-be-saved)). Work already done outside the conversation is not undone.

The **context-window compression/retry notice** described above — not a failed-save notice — shows at every detail level while the reply it belongs to is still running. Once that reply has ended, and after a reload, it shows only at the **Verbose** or **Debug** detail level (**Profile → Chat display → Detail level**) and is hidden at **Normal**. Live chat, reopened history and conversation replay use that same display setting.

### "This endpoint did not report a context length for this model"

A local or self-hosted model's endpoint did not report how much it can read at once, and no operator override exists. Omnipus refuses to run on a guessed window rather than risk silent overflow. Omnipus asks the endpoint for this length when it first needs it: at startup for an agent set to the model, or when a chat first uses it. A message waits up to 10 seconds while that question is on its way. After the endpoint answers without a context length, Omnipus does not ask it again about that model at that address for 15 minutes (a restart asks again), and messages are refused at once during that time. If the endpoint doesn't answer at all, for example because the local program isn't running yet, the message says that the provider can't be reached instead; start the program and send the message again, and Omnipus asks again right away. Set the context length explicitly at **Settings → Limits → Model overrides**, then retry.

### 404 "No endpoints found that support tool use"

The model cannot call tools, and Omnipus sends its tool list with every request, so the request is rejected outright. Small open models often lack tool support. In the model picker, the **Recommended for chat** mark appears only on models that can call tools. Change the default in **Settings → Providers**, or edit `agents.defaults.default_model` in `config.json`.

### "model … is offered by several providers; choose the provider"

The server log shows this when a name without a provider, for example one you typed by hand, would switch models and more than one configured provider offers it. Omnipus then tries the agent's configured models. To use a specific account, pick the model from the list in the chat, in that provider's row. Pin agents' models to a provider in general: a model saved without one can start on the default provider when its name is ambiguous.

### "The model returned an empty response"

The model sent back no text and no tool call, even after one automatic retry. Omnipus does not switch to a fallback model for this, because an empty answer usually points to a defect rather than an outage. The gateway log has one warning line starting `LLM returned empty response after retry`. It names the provider and model, the finish reason, token counts, and the shape of what came back: stream event types with counts, output item types, status and incomplete reason. It never includes message content. Include that line when you report the problem.

### 400 "invalid model ID" or a rejected provider

The `model` value reaches the provider exactly as written; on OpenRouter, IDs carry a vendor prefix (`z-ai/glm-5.2`, not `glm-5.2`). The `provider` value must be an ID the catalog knows, such as `openrouter` or `anthropic`. A working entry:

```json
{
  "providers": [
    {
      "name": "fast",
      "provider": "openrouter",
      "model": "z-ai/glm-5.2",
      "api_key_ref": "openrouter_api_key"
    }
  ],
  "agents": {
    "defaults": {
      "default_model": { "provider": "openrouter", "model": "z-ai/glm-5.2" }
    }
  }
}
```

`api_key_ref` names an entry in the encrypted credential store. Set it without touching files with `omnipus credentials set openrouter_api_key sk-or-v1-...`, or use **Settings → Keys & secrets** in the web app.

## Saving a search integration fails with "could not read the current configuration"

Saving a default search provider can require another read of the current configuration to check the automatic DuckDuckGo fallback. If that read fails, the request returns HTTP 500 with this message before saving any key or configuration changes. Restore readable, valid configuration, then retry the save.

## A secret card says "Submission unknown" or "Request unavailable"

If the connection drops after you submit, do not paste the value into chat or submit it automatically again. The card checks the server's saved request state. **Saved** means the vault has the new version; it does not mean the integration has switched to that version or passed a connection check.

| Server state | What to do |
|---|---|
| Pending | The value has not been committed. Retry from the card when the connection is working. |
| Submitted / Saved | Do not enter the value again. The agent's continuation uses the saved reference names. |
| Cancelled or stopped | Ask for a new card if you still want to provide the secret. |
| Interrupted / Request unavailable | The gateway restarted before submission, or the request is no longer accessible. Ask for a new card. |
| Destination changed | Ask for a new card and review its destination before submitting. |
| Secret saved; continuation not confirmed | Keep the saved reference. Reload the chat; unless you explicitly stopped it, the gateway retries a continuation that has not reached the conversation yet. Do not replace the secret just to restart the conversation. |

A failed vault write leaves the request pending and stores none of the submitted fields. A repeated submit after a successful save returns the existing submitted state instead of overwriting its version.

## Saving a secret fails with "credential store locked"

The encrypted credential store needs a master key. The gateway looks for one in this order:

| Priority | Source of the key | Notes |
|---|---|---|
| 1 | `OMNIPUS_MASTER_KEY` | 64-character hex key in the environment |
| 2 | `OMNIPUS_KEY_FILE` | Path to a 0600-permission file holding the hex key |
| 3 | `$OMNIPUS_HOME/master.key` | Loaded automatically when present with 0600 permissions |
| 4 | Auto-generate | Only on a fresh install with no key and no `credentials.json` |
| 5 | Interactive prompt | Terminal only |

A fresh install warns you to back up `master.key`. Heed it: losing that file makes every stored credential permanently unreadable, with no recovery. See [Security for users](security.md).

## Credential-file format or authentication errors

Every stored value is encrypted together with the name it is stored under, so a value cannot be moved from one entry to another and still open. Normal credential reads require the name-bound, version-2 file format. Unlock can convert a version-1 file before use, but refuses it when `credentials.json.migrated` already records a completed conversion. The conversion authenticates every entry and replaces the whole file atomically. A crash leaves either the original file or a complete converted file, not a mixture. Saving `credentials.json.migrated` is a separate, best-effort step after that replacement. If its write fails, a warning is logged, but conversion and unlocking can still succeed; the success event `credentials.store_migrated` is emitted even when the marker could not be saved. Without the marker, a restored version-1 file can be converted again.

During that format conversion, the gateway refuses to start and leaves the credential file unchanged in these cases:

| Message says | What it means | What to do |
|---|---|---|
| "every entry failed" | The master key is not the one the vault was written with | Supply the original master key (`master.key`, `OMNIPUS_MASTER_KEY` or `OMNIPUS_KEY_FILE`) |
| "N of M entries failed authentication" and names them | The named entries could not be authenticated | Back up `credentials.json`, remove the named entries, restart, then enter their values again |
| "already migrated it once" | A version-1 file is present alongside the completed-conversion marker | Remove `credentials.json.migrated` only if you deliberately restored a trusted version-1 backup. Otherwise treat the file as potentially tampered with and investigate it |

To remove an entry by hand: stop the gateway, back up `credentials.json`, open it in a text editor, and delete the named entry (its name and its `nonce` and `ciphertext` lines) from the `credentials` section. Restart the gateway, then enter the value again in **Settings**, **Keys & secrets**, or with `omnipus credentials set <name> <value>`.

### Restoring a credential backup

Restore only a backup whose source you trust, with the master key or passphrase that opens it. A version-1 backup with a completed-conversion marker is refused. If that restore was deliberate, stop the gateway, remove `credentials.json.migrated` next to the vault, and start again to permit conversion. Do not remove the marker to bypass an unexplained file change.

### Windows: concurrent credential-file conversion

On Windows, separate processes do not share a file lock. If two Omnipus processes (for example the gateway and an `omnipus credentials` command) open the same version-1 file concurrently, both may convert it. Each writes a complete, valid vault, and the last write wins. In passphrase mode, the process whose write was replaced holds a key for the overwritten file and cannot read credentials until it is restarted. Run only one Omnipus process while converting a version-1 credential file.

Normal entry reads never fall back to a different encryption format after an authentication failure. The gateway names a failing entry in its log. Inspect the named entry and its key, and re-enter the value through the same credential controls when needed.

## The page shows "Something went wrong loading this page"

A page, panel, or the onboarding wizard could not load or render — for example when a tab still references JavaScript files from an earlier deployment. This is not a sign-in failure and not a reason to restart setup. Press **Reload page** to fetch the current files and try again. If the message keeps returning, open your browser's developer console and copy the error when reporting the problem. Look for `[router] route load/render failed:` or `[app] Uncaught render error:`. If your browser reports that you are offline, a failed start-up state request shows as a warning (`[app] Failed to fetch app state:`) instead of an error; while you are online it stays an error.

## An agent is missing and a notice says its data is invalid

If one agent's saved data does not match what the web app expects (for example a name longer than 100 characters), that one agent is left out of the agent lists and a notice names it: *One agent's data is invalid and is hidden from the list: <agent id>, field <field> (<reason>).* Every other agent stays usable. Repair the named field through the agent API using its current revision, then refresh the list. Agent records are stored separately from the gateway's global configuration; editing a legacy embedded agent list does not repair them. If the API cannot read or repair the record, report the named agent and field rather than changing unrelated configuration. A response the web app cannot read at all says *The server sent data this page could not read* with the address and field; it does not mean the browser and server versions differ.

## The web app looks outdated after a source build

The Go binary embeds the web app from `pkg/gateway/spa/` — a copy of the frontend build output, not the output itself, so building without refreshing that copy serves an old interface. `make build` refreshes it and builds in one step. Confirm a change reached the binary by searching the bundled assets for a string only it contains:

```bash
grep -c "<your new string>" pkg/gateway/spa/assets/index-*.js
```

A count of 0 means the copy is stale.

## Mail is busy or cannot refresh

The mail panel can answer with a **busy** notice instead of message data. Omnipus allows two connections per mailbox and eight across the whole application, shared fairly between the panel, your agents' mail tools, and the background new-mail watcher; a request that cannot get a slot inside a few seconds is refused rather than piling on. The notice says which of three things happened: the mailbox is in a **backoff** window after a failed check (the panel's **Retry** click bypasses only this), the **mailbox is busy** (its two slots were taken — wait a moment and retry), or the **server limit** was hit. Backoff clears on its own when the watcher's next attempt succeeds.

Folder lists load 25 messages at a time, up to 200 per view; **Search** runs on your mail server within that same window, so older messages are reachable without loading everything. If a list or message was changed or deleted on the server in the meantime, the panel says so and lets you refresh once rather than showing you stale content.

## Mail cache unavailable

A **cache unavailable** warning on the mail panel means Omnipus could not prove that its private mail metadata storage is protected on this install — for example a disk failure or a permission problem, or a version-control repository in the data directory whose state Omnipus cannot verify. It is deliberately careful: until the proof succeeds, no cached mail metadata is written, and the mailbox keeps working live. The warning never means your mail is unavailable, and it is not asking you to install extra tooling — check disk space and the data directory's permissions first. See [Security for users](security.md#mail-metadata-and-temporary-previews) for what the cache holds.

## Mailbox removal left cleanup pending

Removing a mailbox always removes its configuration and stored password first — the account stops working immediately. Omnipus then erases its cached mail metadata and new-mail watching state. When that erase could not fully finish (a file held open or a disk error), the removal result says **cleanup pending** with a safe reason code and a retry key, instead of claiming success. Nothing of the mailbox remains usable in the meantime. Retry the cleanup with the key — `POST /api/v1/mailboxes/cleanup` with `{"cleanup_intent": "<the retry key>"}` — which also works after the mailbox row is already gone from the settings; the response is truthful again: **removed** when every step has now succeeded, **cleanup pending** with the same key if something still failed. Removing an agent or a workspace runs the same erase for each mailbox it held; files you saved from mail into a workspace are ordinary workspace files and are never touched by this cleanup.

## An agent's main chat says it "could not be prepared"

Opening an agent's main chat (see [Each agent's own chat, per workspace](workspaces.md#each-agents-own-chat-per-workspace)) can answer with this fixed message:

> This agent's main chat could not be prepared because session storage failed. Check disk space and permissions, then retry. Details are in the server log.

It means the agent is entitled to a main chat in that workspace, but Omnipus could not create it, or could not trust the one it found. The message deliberately names no file, folder or id; the full cause is in the gateway log as an error-level line starting `rest: main session could not be prepared on open`, with the `workspace_id`, `agent_id` and the underlying error. (A missing chat for an agent that is *not* on the team, a worker, or Omnipus outside the default workspace is different: that stays a plain "session not found".)

**A workspace can be saved while its main chat is unavailable.** Saving team membership and preparing the chat are separate steps. The workspace-details response includes a safe preparation reason for each failed member instead of a main-chat address. It does not expose filesystem paths or the contents of a damaged saved identity. If a file occupies a location that must be a folder, the reason is:

> The main chat could not be prepared because session storage has a file where a folder is required. Ask the server operator to fix it, then retry.

When this failure prevents the workspace's first conversation agent from opening, Chat shows the server's reason with **Retry**, keeps the message box disabled, and does not say **Your agent is ready**. If no reason is provided, Chat keeps the generic **This chat is unavailable right now** notice instead. It never switches to the next teammate to hide the failure.

The operator must correct the storage layout; **Retry** does not remove or replace the blocking file. Retry reads the same workspace's details and makes one preparation attempt per eligible member. Once storage is repaired, the next read returns the matching main-chat address and no preparation error; Chat opens that main and clears the notice. Sending resumes after the conversation finishes loading. Corrupt, mismatched or unclassified failures keep the fixed generic message above; full diagnostics stay in the server log. A healthy teammate's main chat remains available.

**Why it can happen at startup too.** On every start Omnipus creates the main chats of the default workspace's team (the system agent Omnipus included) and of every saved workspace team. A failure there does not stop the gateway. It is logged at error level — `rest: boot mains: ...`, naming the workspace (and the agent) — and the chat is tried again the next time someone opens it.

**What to do.**

1. Read the error line in the gateway log (see [debugging](operations/debug.md)); it names the workspace and agent and the cause.
2. If the cause is disk space or permissions on the data directory's `sessions` folder, fix that, then open the chat again. Opening it re-attempts the creation, so no restart is needed: the chat is created, or — if it already existed — the same chat is reused with its history.
3. If the log says a saved main chat is unreadable or "does not match the pair" (for example its `meta.json` is damaged, or it records a different owner or workspace), Omnipus will not repair, adopt or replace it. An administrator must fix or remove that chat's folder under `sessions/` (its name is `main-session-<workspace>+<agent>`), after which opening the chat creates a fresh one.

Other session reads and writes that hit an ordinary storage failure answer in the same way — "This session could not be read / renamed / deleted / created because session storage failed. Check disk space and permissions, then retry. Details are in the server log." — with the cause only in the log. If the drive refused to confirm a chat's save, deleting that chat requires a restart: check disk space and permissions, restart Omnipus, then delete it again.

**When the history itself cannot be loaded.** Chat answers **"This conversation's history could not be loaded."** when the session's history state is unavailable because the history index is missing, inconsistent, or too far behind, or because the page could not be prepared (`projection_error`). The sentence alone does not mean a disk-space failure — but it does not rule one out either: a failed read of a saved file's record, other than the file being gone, is also `projection_error`, so disk space and permissions can still be the cause; the registry warning below names that case. A failure classified as storage still uses the session-storage sentence above. Index cases, including a damaged index and a chat too large to rebuild, are in [Opening a saved chat](using-omnipus-ui.md#opening-a-saved-chat).

Chat receives the sentence through the session's history state. WebSocket attach does not write `rest: history projection failure`. A snapshot history-page attempt writes an info-level `history_page` summary with `carrier=ws_attach` and no underlying cause: `outcome=projection_error` for a projection failure, or `outcome=index_unavailable` for a missing, inconsistent or too-far-behind index. A journal-only attach performs no page preparation and writes no such summary; it can still report unavailable history.

The error-level line `rest: history projection failure` is written when a REST history read (`GET /api/v1/sessions/{id}/messages`, or one history entry) fails with `projection_error`. Its `class` value is a fixed classification, not dependency error text, paths or record contents. A prepared historical frame that fails its format check names the frame type, for example `class="subagent_start frame failed its format check"`. An unrecognized projection failure uses `class="unclassified projection failure"`. Check the history-state reason and the matching summary outcome before choosing the recovery steps.

A chat whose saved delegation label is longer than the 100-character cap opens again. Omnipus shortens that label when it reads the frame; it does not rewrite the saved record.

A sent file that is no longer on record is not a storage failure. The chat opens normally, and the gateway log gets a warning, `replay: skipped file card, media ref unknown to the store`, with the session and the file's reference. When preparing a saved-history page or snapshot, another error while reading a file's record still fails that history read with **"This conversation's history could not be loaded."**

One such error has its own log line. When a sent file's record cannot be checked at startup for a reason other than the file being gone, such as a permission or disk error on its folder, the gateway log gets a warning, `registry: registered file could not be inspected; its ref fails until a restart after the cause is fixed`, with the reference, the path and the cause, followed by `media: failed to load persisted registry`. A saved-history page containing that file then fails with **"This conversation's history could not be loaded."**; the other file records still load. Fix the permission or disk problem, then restart the gateway so the file can be fetched again by anything that still holds its address. This does not bring the file card back.

## Two more errors with short fixes

**"priority must be between 1 and 5"** — task priority runs from 1 (highest) to 5 (lowest); 3 is the default, and anything outside the range is rejected.

**"failed to move downloaded file ... invalid cross-device link"** — the skills installer downloads to the system temp directory, then moves the file into the workspace; the move fails when the two sit on different filesystems, as in containers with mounted volumes. Point `TMPDIR` at a directory on the workspace's filesystem before starting the gateway:

```bash
export TMPDIR=/path/to/workspace/tmp
mkdir -p "$TMPDIR"
```

## A shell command is "blocked by safety guard (path outside working dir)"

The shell guard reads the command's text and refuses anything that looks like a path outside the agent's working folder, unless it can tell the reference is harmless. Since 2026-10-29 a stand-alone quoted value whose top folder cannot exist, such as `'/api/v1/users'` in a Python one-liner, is accepted. Text the guard still cannot judge keeps its existing decision: `../` anywhere in the command, quoted pieces that are joined or formatted into a path, globs, any command containing an unquoted `{` or `}` (shell brace expansion), and commands with a nested shell whose script the guard cannot locate with certainty (shell options it does not recognise before `-c`, such as `bash -o pipefail -c` or `bash --rcfile f -c`, a script piped or redirected into a shell, a shell reading its script from standard input such as `bash -s arg`), and any command with a backslash at the end of a line outside quotes (a line continuation, which the shell removes before it reads the words), and any `<<` except the one plain here-document form: one plain program name (letters, digits and underscores only, so `python3.12` does not qualify) that is not a recognised shell name or `eval`, optionally one space and a single `-` (read the script from standard input), one space, `<<'MARKER'` with a marker of letters, digits and underscores, the text, and the marker alone on the last line, as in `python3 <<'PY'` or `python3 - <<'PY'`, with nothing after it; a wrapper such as `env bash <<'PY'`, any other argument such as `python3 -I <<'PY'`, or a second `-` does not qualify. Inside that form the text is data, so braces or a backslash at the end of a line in the text do not matter. The guard knows shells by name only: `sh`, `bash`, `zsh`, `dash`, `ksh`, `mksh`, `ash` and `fish`, plus `eval`, in any letter case. A renamed or versioned shell such as `bash5` is not recognised (its `-c` script is not read, and `bash5 <<'PY'` keeps the exception), and a program that passes its input on to a shell is not followed. This is not a complete shell parser, so do not treat the exception as a filesystem boundary. The exception is off on Windows and whenever the account running Omnipus can write the filesystem root (normally when it runs as root).

**Fix:** have the agent write the script to a file in its workspace with `write_file`, then run the file (`python3 script.py`). The guard does not read the file's contents; this avoids only the false refusal and does not grant access to files outside the workspace. For a real folder outside the workspace, request a mount. Details: [tools](tools.md#limits-and-things-to-watch).

## A shell command stops with "this command was not started"

**"this system does not let Omnipus open the command's folders safely. Update the container software or allow the openat2 system call, then run it again"**: the command did not run, and nothing was changed. On Linux, Omnipus limits which folders a command can use before it starts. For that it needs `openat2`, a call to the operating system, and something on this machine blocks it.

The likely cause is a custom seccomp profile: a list of the system calls a container may make. Docker's own profile has allowed `openat2` since version 20.10.0, but a custom profile, or one copied from an older version, can miss it.

**Fix:**

1. Look for a custom profile: `--security-opt seccomp=...` in your `docker run` command, `security_opt` in your Compose file, or `seccomp-profile` in the Docker daemon's settings.
2. Open that profile file and add `"openat2"` to the `names` list of an entry whose `action` is `SCMP_ACT_ALLOW` and that has no `args`, `includes` or `excludes`.
3. If you changed the daemon's settings, restart Docker. Then create the container again, with the same data folder mounted. Restarting the old container keeps the old profile.
4. Ask the agent to run the command again.

If something other than Docker limits the system calls, allow `openat2` there.

If you cannot change the profile, you can set **Sandbox mode** to **Permissive** in **Settings → Sandbox & network** and restart the gateway. If the mode comes from `OMNIPUS_SANDBOX_MODE` or `--sandbox`, change it there instead. Commands then run. Permissive does not enforce Omnipus's kernel file or TCP limits. Omnipus's application checks and the container's own restrictions still apply. More shell commands ask for your approval first. Use this only as a last resort. [What you lose with Permissive](docker.md#commands-are-not-started-in-the-container) is in the Docker guide.

**Two similar messages** say that a folder was being moved, or that a folder could not be checked. The command did not run in either case. Run it again. If the second one keeps coming back, check that the account running Omnipus can open the working folder, the connected projects and every folder above them.

## Attachment and image size limits

Omnipus shrinks images automatically before it sends them to a model, so they fit that model's limits: longest edge, file size, and — for providers that count them — vision-patch budgets such as ChatGPT's limit of 30,000 patches (32×32-pixel tiles) per image. This covers files you attach, images an agent captures itself (for example a full-page `browser_screenshot` of a very long page), and images already stored in the conversation: an oversized image in history is resized again on every send, so one large screenshot can no longer make every following reply on that model fail. When a turn falls back to another model, the image is fitted to that model's limits too.

If the provider still rejects an image for its size, the reply says so — never the generic "unsupported format" message:

| Notice | Meaning and next step |
|---|---|
| "An image in this conversation is too large for this model's size limit…" | The provider rejected the image for its size, even after automatic resizing. Send a smaller image — for example capture a viewport screenshot instead of a full-page capture of a very long page — or switch to a model with a larger image limit. Technical detail is available live, at the **Verbose** or **Debug** detail level (**Profile → Chat display → Detail level**). |

Things to watch:

- A resized image may be visibly smaller than the capture; the model sees the resized version.
- Very tall full-page captures are the usual cause of size limits: a 2560-pixel-wide capture of a very long page can need more patches than a model allows even though its file size is modest.
- When a tool's image cannot be made to fit even after resizing, the tool result carries the exact marker `[attachment unavailable: <filename> (image too large to fit the model's size limits, even after resizing)]` — for example `[attachment unavailable: browser-screenshot.png (image too large to fit the model's size limits, even after resizing)]` — instead of the image. The surrounding tool text is preserved. An older image in the conversation that cannot be made to fit is replaced, for that request only, by `[attachment unavailable: image (too large to fit the model's size limits, even after resizing)]`. An older image whose data is corrupt or truncated (so it cannot even be decoded) and that is also over the size limit is replaced by `[attachment unavailable: image (data unreadable: corrupt or truncated, and over the model's size limits)]` — sending it would only earn a media-too-large rejection on every later iteration, and the marker says the real cause.

## A document's text is incomplete or marked truncated

Omnipus turns Word, PowerPoint and Excel files, and gzip-compressed files, into plain text when you attach them in chat or an agent opens them with `read_file`. Text files attached in chat are converted the same way. (An agent reading an ordinary text file with `read_file` gets the file itself, in pages of bytes, and continues with the `offset` the result names; the limits below do not apply to that.) The text the model sees can be shorter than the file. When text was left out because of a reading limit or a damaged part of the file, a notice at the end of the extracted text says so. `read_file` returns long extracted text in pages, so the notice is on the last page: read on with the offset the result's header names to reach it.

| Notice at the end of the text | Meaning and next step |
|---|---|
| `…[truncated]` | The extracted text reached the reading limit of 100,000 characters, and the rest of the file was left out. The notices Omnipus adds are not counted in that limit. Text that exactly fills the limit is complete and is not marked. For a text file, only its first 400,001 bytes are converted (a few bytes fewer when that point falls inside a character, so no character is split); when those bytes hold fewer than 100,000 characters, for example because most of them are control characters, which are removed, the rest of the file is still left out, and the text is marked. Split the file, or give the agent the part it needs. |
| `[truncated: archive exceeds 25 MiB decompression budget]` | While a Word, PowerPoint or Excel file was being read, the data unpacked from it reached 25 MiB, and the rest of the file was not read. For Word, the text read up to that point is kept. For PowerPoint and Excel, the slides or sheets read completely before that point are kept; the slide or sheet being read when the limit was reached is left out. A file whose own index already declares more than 25 MiB of unpacked data is not read at all: it fails with `OOXML archive exceeds 26214400 byte decompression limit`. |
| `[truncated: gzip stream exceeds 25 MiB cap]` | A gzip-compressed file unpacks to more than 25 MiB, and only the first 25 MiB were read. For compressed text, the 100,000-character limit above also applies to that part. For a compressed tar archive, the listing shows the entries found in that part. If that part cannot be read, for example because it is not valid UTF-8 text, the file fails instead, with a reason that ends in `gzip stream exceeds 25 MiB cap`. |
| `[incomplete: 2 sheet(s) could not be read and are missing; first: xl/worksheets/sheet2.xml: …]` (or `slide(s)` for a presentation) | Some sheets or slides are damaged and could not be opened or read; their text is missing. The other sheets or slides are returned, within the limits above. The count, the name and the error in the example are placeholders: the notice gives how many failed and names the first one with its error (each shortened, when needed, to at most 200 bytes followed by `…`), not a list of all of them. It counts only the sheets or slides reached: when a limit above stops the reading first, later ones are not checked. Do not treat the text as the whole workbook or presentation: repair the file or save it again from Excel or PowerPoint, then read it again. |

When no text was kept from any sheet or slide, at least one could not be read and the 25 MiB limit was not reached, nothing is returned as text. `read_file` fails with `binary file detected: could not extract document text (<reason>)`, and a chat attachment shows `content could not be extracted: <reason>`, where the reason is for example `xlsx: no sheet could be read (3 sheet(s) could not be read; first: …)` or `pptx: no slide could be read (…)`. That differs from `xlsx: no text content found` (or `pptx:`, `docx:`), which means everything was read and none of it holds text. When the 25 MiB decompression limit is reached before any text was kept, the reason is `xlsx: archive exceeds 25 MiB decompression budget before any sheet text could be read` (`pptx:` and `slide` for a presentation, `docx: archive exceeds 25 MiB decompression budget before any text could be read` for Word), followed by any damaged sheets or slides found before that. Sheets or slides left unread because of that limit are not counted among the damaged ones. An Excel file whose table of shared text cannot be read fails with a reason starting `xlsx: shared strings:`.

These limits protect Omnipus from hostile files. Reading the same file again extracts it again from the start under the same limits; no read reaches text beyond a `…[truncated]` or 25 MiB cut. Within the text that was extracted, `read_file` pages by characters: continue with the offset its header names. PDFs follow their own rules: see [PDFs sent to the model as documents](operations/security-considerations.md#pdfs-sent-to-the-model-as-documents). A PDF reported as `could not be read locally (parser busy, try again later)` or `could not be read locally (timed out)` was not judged damaged. Busy means Omnipus reads only a few PDFs at a time and others were still being read; timed out means reading this file took longer than allowed, either because the computer was busy or because the file is unusually costly to read. This holds for every form of the message, including a file over the media size setting, where the error names the reason and says to read the file again later. Read the file again later; if it keeps timing out, the file itself is the likely cause.

## Limits and things to watch

- Sandbox strength depends on the operating system and launch path. Linux installs kernel restrictions when available and enabled. On macOS, Seatbelt confines commands launched through Omnipus's sandboxed execution path, not the gateway itself. Windows uses application-level checks alone. External command-line workers (Claude Code, Codex, OpenCode) and the CLI version check bypass the sandboxed execution path and receive no per-run workspace filesystem policy; on Linux they still inherit the gateway's installed system-call filter. Do not treat their working folder as a filesystem boundary. Details: [operations/sandbox-limitations.md](operations/sandbox-limitations.md).
- Behind a reverse proxy, set `gateway.public_url` to the address browsers actually reach; preview links and WebSocket origin checks derive from it. See [operations/reverse-proxy.md](operations/reverse-proxy.md).

## Related pages

- [debugging](operations/debug.md) — reading gateway logs and running with `--debug`.
- [getting-started.md](getting-started.md) — install and first-run setup, including onboarding.
- [operator configuration](operations/configuration.md) — the `config.json` areas named here.
- [Security for users](security.md) — how the master key and encrypted credentials affect you.
