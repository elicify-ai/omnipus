# Live browser

The live browser panel shows a real Chrome browser running on your Omnipus server, driven by an agent. You can watch the work as it happens, take the wheel yourself, and hand it back with your next message.

## What it is

Each [workspace](workspaces.md) has one browser. When an agent browses, it drives that browser with its tools: open a page, click, type, select, read text, take screenshots, manage tabs, and answer pop-up dialogs. If it reaches a sign-in it should not do for you, it can hand the browser over and wait.

The panel streams that browser to your screen as live video, with sound when the page has any. You can drive it too: your mouse, keyboard and scrolling reach the same pages the agent sees.

The browser belongs to the workspace whose chat opened it. That workspace's team shares its tabs and signed-in sessions.

If the video cannot connect, you get an error with a reason and a Retry button — never a blank frame, never a quieter stand-in picture.

On a fresh install, Mia and Jim have browser tools. Omnipus and the shipped workers do not. Operators can change supported capability settings — see [agents](agents.md) and [tools](tools.md).

An operator can also switch the whole browser off in the server settings (`tools.browser.enabled: false`). When it is off, no agent is offered browser tools and the managed browser used for browsing is closed. An open live browser panel stays open with "The browser is switched off in the settings (tools.browser.enabled) — an operator can turn it back on." and a Retry button. After an operator sets the switch back to `true` and the change has been applied, select Retry to reconnect. Retry does not change the setting; while browsing is off, it shows the same notice again. Setting it back to `true` brings the browser back with the same tool rules as before. While the browser is off, **Skills & Tools** and an agent's **Tools** tab still list the browser tools with their saved permission; that is the permission kept for later, not a sign that agents can use them. Agents' Word, Excel and PowerPoint previews keep working — they use their own hidden Chrome (see [previewing documents](documents.md)).

**Updating an existing installation:** before this change, `tools.browser.enabled: false` prevented browser warm-up at startup, but did not remove the browser tools or prevent browsing on first use. This version honours the switch, so an installation that already has `false` saved loses the browser for its agents when it updates, until an operator sets `tools.browser.enabled` back to `true`. The switch is not on the Settings screens: it is edited in the configuration file the gateway uses. By default, that file is named `config.json` in the Omnipus data folder; `OMNIPUS_HOME` selects another data folder, and `OMNIPUS_CONFIG` can select a different configuration file. Saving applies the switch without a gateway restart when hot reload was enabled at startup (`gateway.hot_reload: true`, the default) and the reload succeeds. Otherwise, restart the gateway to load the change. If `OMNIPUS_TOOLS_BROWSER_ENABLED` is set, its value overrides the value in the configuration file.

## When you would use it

- Watching work as it happens: see what a search returns before the agent finishes.
- Taking over mid-task: log in yourself, finish a payment, solve a check the agent cannot.
- Reviewing a site an agent built: previews it serves open in this panel — see [previews](previews.md).
- Pointing at a problem: draw a box and send a comment into the chat.

## How to open and watch

1. In a workspace chat, click **Open browser** in the top bar. The panel docks on the right with a blank tab if browsing has not started.
2. Alternatively, click **Watch live** on a browser action in the thread.
3. Wait for the picture. A spinner shows until the first frame arrives. When the server confirms the same page and capture settings during startup, Omnipus keeps the capture already in progress rather than starting it again. A later recovery request can still restart capture, even if the page and settings have not changed.
4. Read the status chip in the toolbar: "<Agent> is browsing…" while the agent drives, "Click to drive" when idle, "Also viewing" when someone else has the panel open.
5. Select **Expand Browser panel** in the panel heading. In a normal browser tab, it opens the full-screen Browser in a new tab or switches to a recognised existing tab for that Browser session and agent. In an installed app or standalone Chrome window, it opens full screen in that same window; **Back to chat** returns there with Browser re-docked. Use the heading's **Close** control to dismiss the docked panel; closing it does not stop the agent's run. The full-screen view has **Back to chat**; [panels beside chat](using-omnipus-ui.md#panels-beside-chat) explains how it returns.

## How to take over from the agent

1. Click anywhere in the picture, or click the **Take over** button while the agent is working.
2. Click, type, and scroll as in any browser.
3. Taking over does not stop the run. At its next browser action, the agent stops browsing and continues other work. The chat tells you to send a message when you want to return control.
4. Send a chat message to hand the browser back. Pressing **Esc** stops your driving but does not restart the agent; it still waits for your message.
5. If you walk away, your hold ends after 15 minutes of no activity — the default; an operator can change or disable the timer.

```mermaid
flowchart LR
  Agent[Agent drives the browser] -->|you click Take over| Held[You hold the browser]
  Held -->|next browser action| Told[Agent is told you have it]
  Told -->|keeps other work| Wait[Agent waits]
  Wait -->|you send a message| Agent
```

Taking over stops the agent's browsing, not its run; your next message hands the browser back.

An agent can also hand you the browser, for example at a sign-in. Send a message when you are done to return control.

## What the panel shows

The panel has two rows of controls above the live picture.

| Control | What it does |
|---|---|
| Tab strip | Switch, close or open the browser's tabs |
| Back, Refresh, Stop loading | Move around without touching the page |
| Address bar | Type an address or search words, press Enter |
| Agent chip | Which agent's browser you are watching |
| Status chip | Who is driving, or the connection state |
| Annotate | Draw a region and send a comment to the chat |
| Mute | Turn page sound on or off; shown when the page has sound |
| Expand Browser panel | Show the full-screen Browser for the current session and agent: a new or recognised tab in a normal browser, or the same window in an installed app |
| Take over | Shown while the agent works; click to hold the browser |
| Retry | Shown with an error; starts a fresh video connection |

To annotate, click the button, mark a region, write your comment, and click **Send**. The crop and comment enter the chat. Annotation works only in the docked panel.

## Limits and things to watch

Every failure is shown as an error with its reason and a Retry button.

If video capture fails during reconnection, Omnipus restarts the failed video connection. A late failure from a discarded attempt does not interrupt its replacement.

| The panel says | What it means |
|---|---|
| Live video is turned off for this installation | An operator disabled it; they can enable it in Settings |
| Live video is not available because the managed Chrome build cannot capture the browser tab | Run the gateway installer to download a full Chrome build, or set `tools.browser.exec_path` to a local full Chrome binary. See gateway logs for the exact cause |
| Live video is already in use by another agent | Close that other live view, then Retry |
| The browser's video capture didn't start in time | Retry; restart the live view if it repeats |
| Live video connection failed | Retry; reload the page if it repeats |

Other things to watch:

- Live video can run on Linux and macOS when the installation has a usable full Chrome build and the required capture support. Windows does not pass the current live-video capability gate.
- On Windows, available memory cannot be measured, so Omnipus permits one browser for the whole host regardless of its physical RAM. Browser support on Windows is degraded and unsupported; there is no setting that raises this browser floor.
- The operator setting `tools.browser.cache_trim_interval` controls how often closed browser profiles are swept. It does not bound a profile's size. A workspace driven continuously, with no idle gap, keeps growing its cache because Omnipus never trims a live browser.
- Locked-down networks can block the live media stream. You get the error above, not a lower-quality fallback.
- Agents' Word, Excel and PowerPoint previews (`preview_document`) also use a Chrome found by the same rules, with only these `tools.browser` settings: `tools.browser.exec_path`, `tools.browser.profile_dir`, `tools.browser.prefer_packaged` and `tools.browser.trust_path_chrome`. Other browser settings do not apply to them. They run it hidden, with a temporary profile that is removed afterwards. When no Chrome is there, Omnipus downloads one on first use if the machine can reach the internet. Without a usable browser those previews give the agent the text only (see [How agents preview documents](documents.md#how-agents-preview-documents)).
- Sound starts muted. Click the mute button to hear the page.
- Before the address bar opens an address, Omnipus checks where it leads, which needs a name lookup. It waits up to about 5 seconds for that check. The page is not opened, and the panel shows the reason as an error, when the lookup takes longer than that, when the address leads to a private or internal network address that an operator has not allowed, or when it is not an `http://` or `https://` address. While that check is running, pressing Enter on a new address replaces the one being checked, and if the browser switches to another tab before the check finishes, the address is not opened on the new tab; enter it again if you still want it there.
- Your input pauses while the picture is not safe to click on — while the panel reconnects, resizes, or waits for the page to settle. A notice at the bottom says so, and input has its own Retry button when its connection drops.
- Watching or closing the panel never stops the agent's run. Only the chat Stop button cancels a turn.

## What the agent's browser tools say when a step fails

The agent's browser tools (read an element's text, wait for an element, type into a field) answer a failed step with one clear reason and the step that helps next.

| The tool says | What it means | What to do next |
|---|---|---|
| `element "..." not found — nothing matching it is on the page` | The page has no element matching how the element was identified | Check the page and how the element was identified first. This message alone does not indicate a blocked tab |
| `the element that ... matched first is gone — the page changed` | The element the tool had picked was removed or replaced | Try finding it again on the current page |
| `did not become visible ... the check measured it hidden` | The element exists but is hidden right now | Try the wait again when it should be visible. Reading its text while it stays hidden can come back empty |
| `on the page and visible right now` | The wait ended without finishing, although the element is there and visible | Try the same wait again. If it keeps failing, the browser may be using out-of-date page information |
| a dialog is named, with `browser_handle_dialog` | A dialog is blocking the tab | Dismiss the dialog the message names, then retry |
| `the tab stopped answering` | The tab did not answer even a small, freshly-started check | Handle the dialog if there is one; if there is none, open the page again |
| `the final check ... failed: (reason)` | The final check failed; the message gives the reason | Retry the step. The page may have changed |
| `the tab went away (closed or crashed)` | Nothing is left to check | Re-open the page and retry |

When a step on one element times out, the tool makes one small extra check on the page — up to three seconds — so it can name the real cause instead of guessing. After a timed-out read or wait, a separate check of the page can take up to three seconds more. This is not a time limit for the whole call: finding the element and waiting for it each have their own time. Closing the tab ends that check. Stop asks the agent to stop; a check that is already running may still finish first (up to three seconds).

Typing with "clear first" turned on empties the field and then types. On a dropdown (a select), clearing means nothing is selected any more — every option is deselected, including on a list that allows several choices. A page that refuses the clear — form validation that puts the old value back — gets an error that says so, and nothing is typed behind the refused clear. A read-only or disabled field is refused with an error in both modes: nothing is cleared and nothing is typed into it. A button, a link or any element that is not a field is refused with "not an editable field": it is not something text can be typed into.

## Related pages

- [previews](previews.md) — sites an agent serves for you open in this panel
- [workspaces](workspaces.md) — the browser belongs to a workspace and is shared by its team
- [agents](agents.md) — the built-in chat colleagues and workers, and what each one does
- [tools](tools.md) — how Allow, ask and deny govern the browser tools
