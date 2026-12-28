# Live browser

The live browser panel shows a real Chrome browser running on your Omnipus server, driven by an agent. You can watch the work as it happens, take the wheel yourself, and hand it back with your next message.

## What it is

Each [workspace](workspaces.md) has one browser. When an agent browses, it drives that browser with its tools: open a page, click, type, select, read text, take screenshots, manage tabs, and answer pop-up dialogs. For a password or code, use the secure chat card when offered, or take over to sign in yourself.

The panel streams that browser to your screen as live video, with sound when the page has any. You can drive it too: your mouse, keyboard and scrolling reach the same pages the agent sees.

The browser belongs to the workspace whose chat opened it. Agents share active sign-ins, but each chat has its own tabs. Tabs opened by a person and temporary agent tabs have separate groups.

If the picture or your input cannot reconnect within 15 seconds, the panel says "The live view isn't connected." with a Retry button — never a blank frame, never a quieter stand-in picture.

On a fresh install, Mia, Jim and the shipped workers have browser tools. Omnipus does not. Operators can change supported capability settings — see [agents](agents.md) and [tools](tools.md).

An operator can also switch the whole browser off in the server settings (`tools.browser.enabled: false`). When it is off, no agent is offered browser tools and the managed browser used for browsing is closed. An open live browser panel stays open with "The browser is switched off in the settings (tools.browser.enabled) — an operator can turn it back on." and a Retry button. After an operator sets the switch back to `true` and the change has been applied, select Retry to reconnect. Retry does not change the setting; while browsing is off, it shows the same notice again. Setting it back to `true` brings the browser back with the same tool rules as before. While the browser is off, **Skills & Tools** and an agent's **Tools** tab still list the browser tools with their saved permission; that is the permission kept for later, not a sign that agents can use them. Agents' Word, Excel and PowerPoint previews keep working — they use their own hidden Chrome (see [previewing documents](documents.md)).

**Saving settings while tabs are open:** tabs stay open while the browser setup stays the same and the workspace still has an agent allowed to browse. Changing the server port or browser setup can close them. Closing the browser keeps its profile, but a website can expire a sign-in. A changed profile folder takes effect after a restart and may already hold sign-ins.

**Updating an existing installation:** before this change, `tools.browser.enabled: false` prevented browser warm-up at startup, but did not remove the browser tools or prevent browsing on first use. This version honours the switch, so an installation that already has `false` saved loses the browser for its agents when it updates, until an operator sets `tools.browser.enabled` back to `true`. The switch is not on the Settings screens: it is edited in the configuration file the gateway uses. By default, that file is named `config.json` in the Omnipus data folder; `OMNIPUS_HOME` selects another data folder, and `OMNIPUS_CONFIG` can select a different configuration file. Saving applies the switch without a gateway restart when hot reload was enabled at startup (`gateway.hot_reload: true`, the default) and the reload succeeds. Otherwise, restart the gateway to load the change. If `OMNIPUS_TOOLS_BROWSER_ENABLED` is set, its value overrides the value in the configuration file.

## When you would use it

- Watching work as it happens: see what a search returns before the agent finishes.
- Taking over mid-task: log in yourself, finish a payment, solve a check the agent cannot.
- Reviewing a site an agent built: previews it serves open in this panel — see [previews](previews.md).
- Pointing at a problem: draw a box and send a comment into the chat.

## How to open and watch

1. In a workspace chat, click **Open browser** in the top bar. The panel docks on the right with a blank tab if browsing has not started.
2. Alternatively, click **Watch live** on a browser action in the thread.
3. Wait for the picture. "Connecting to the live browser…" shows until the first picture arrives. When the server confirms the same page and capture settings during startup, Omnipus keeps the capture already in progress rather than starting it again. A later recovery request can still restart capture, even if the page and settings have not changed.
4. Read the status chip in the toolbar: "<Agent> is browsing…" while the agent drives, "Click to drive" when idle, "Also viewing" when someone else has the panel open.
5. Select **Expand Browser panel** in the panel heading. In a normal browser tab, it opens the full-screen Browser in a new tab or switches to a recognised existing tab for that Browser session and agent. In an installed app or standalone Chrome window, it opens full screen in that same window; **Back to chat** returns there with Browser re-docked. Use the heading's **Close** control to dismiss the docked panel; closing it does not stop the agent's run. The full-screen view has **Back to chat**; [panels beside chat](using-omnipus-ui.md#panels-beside-chat) explains how it returns.

## How to take over from the agent

1. Click anywhere in the picture, or click the **Take over** button while the agent is working.
2. Click, type, and scroll as in any browser.
3. Taking over does not stop the run. The agent leaves your tabs alone. If it still has something to look up, it opens a tab of its own, which you don't see, and works there with the same signed-in sites. Its own tabs close when its answer is finished.
4. Send a chat message to hand the browser back. This works at any time, also while the agent is still working. Pressing **Esc** stops your driving but does not hand the browser back; the agent waits for your message.
5. If you walk away, your hold ends after 15 minutes of no activity — the default; an operator can change or disable the timer.

```mermaid
flowchart LR
  Agent[Agent drives the browser] -->|you click Take over| Held[You hold the browser]
  Held -->|agent still has work| Own[Agent works in a tab of its own]
  Held -->|you send a message| Agent
  Own -->|you send a message| Agent
```

Any message you send to an agent in this workspace hands the browser back. So does a message from a connected chat channel, such as Telegram, once it reaches the workspace's conversation. Results of helpers and timers don't, and neither does answering a question card.

An agent can also offer you the browser for a check only a person can solve. Handover itself does not stop the run. For a password or a code, it asks on a card first when available. Send a message when you are done to return control.

## Logins

There are two ways to sign an agent in. Never type a password into the chat.

**With the card.**

1. The agent meets a sign-in page and has no login for that website yet. In a web chat where it may ask for one, it can open a secure card naming the website, the agent and the login.
2. Enter the user name and password in the card and save it. The user name is visible while you type; the password is hidden.
3. The agent goes on by itself. Omnipus types the login into the page; the agent learns only that the fields are filled.
4. If the website also asks for a code or an approval on your phone, a [second card](#when-the-website-asks-for-a-second-step) appears.
5. Next time there is no card for the login: Omnipus types the stored login again.

**You sign in yourself.** [Take over the browser](#how-to-take-over-from-the-agent), sign in, and send a message.

A stored login is typed only on a page with exactly the same scheme, host and port. `https://shop.example` and `https://www.shop.example` are two websites. At another address, even one that looks the same, nothing is typed. The result names both addresses if it found a login for another website. Nothing is typed either on a page that got content the agent [imitated](#test-a-website), because it is not fully the real website; the agent tells you. The same goes for tabs that are connected to such a page because one opened the other. Close the other tab or open the real page there, then open your page again. Requests that the agent only blocks don't matter. A login belongs to one agent in one workspace; how to replace it is under [website logins](security.md#website-logins). On profiles with [Private secrets](agents.md#private-secrets), open **Tools → Website logins** to see stored logins.

Omnipus does not pass the password on itself, but an agent working on that page could see it, for example with a script.

**The browser belongs to the whole workspace.** However you signed in to a website, it stays signed in for every agent that uses this workspace's browser, until someone signs out or the website expires the sign-in.

An agent can also use a stored login when you write to it from a chat channel, such as Telegram. For a login that is not stored yet, ask in the web app: the card appears there. A [scheduled task](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website) needs your approval for each login it may type. When the task runs by itself, only its own agent can use an approved login. A helper it starts can't; the agent has to sign in itself. In a chat where you can answer, a helper can use the logins stored for it.

### When the website asks for a second step

Many websites ask for more after the password: a code from a text message, an email or an app, or an approval on your phone. A card appears, for example "Mia needs your help to sign in". It names the website and says what it needs. The agent waits, and the page stays open.

The card is part of the chat, not a window on top of it. It appears under the last message, directly above the message box.

| The website wants | What you do | What happens then |
|---|---|---|
| A code | Enter it on the card, 4 to 200 characters on one line, and press **Continue** | The code is visible while you type. Omnipus sends it to the page; if it is rejected, ask the agent to look again |
| An approval on your phone or another device | Approve it there | The agent notices when the page goes on, and the card closes by itself. If the page doesn't move, press **I've confirmed it** |

For a code, **Sent to the page.** confirms sending, not that the website signed you in. A completed confirmation says **Done.**

- **The card waits as long as a question for approval does:** 10 minutes, unless your installation says otherwise. After that nothing is entered. Write to the agent to try again.
- **Don't want to answer?** Cancel the card, or write a message to the agent that asks. Nothing is entered. A helper's card stays open when you write to the main agent.
- **Stop** closes pending sign-in cards for the stopped turn and any helpers it reaches. After a restart, an interrupted card cannot be reused; ask for a new one.
- **Taking over the browser** closes the card too, if it is for one of the tabs you see. Nothing is entered.
- **The code is not saved.** Omnipus types it into the page and forgets it. An agent that reads the page while the code stands there can see it.
- **The code goes only to the page that asked.** If the page has changed in the meantime, nothing is typed and the agent looks at the page again. A page with [imitated](#test-a-website) content gets no card.
- **The page has to keep the code as you entered it.** If it cuts or changes the code, the card says that the page did not take the answer. Spaces, hyphens and capital letters make no difference.
- **Fewer codes:** if the website offers to remember this device, the agent ticks that. It can also [keep the signed-in state](#keep-a-signed-in-website-for-later).
- **Several boxes on the page?** Enter the whole code in the card's one field. Omnipus puts one character into each box.
- **Somebody has to be there.** In a scheduled run, or when you write from a chat channel such as Telegram, no card appears and the agent says why. Sign in once with the agent in the web app.

A card can't do everything:

| The website wants | What the agent does |
|---|---|
| A captcha | Hands you the browser when the tab is visible and live control is available |
| A passkey, a security key or a fingerprint | Hands you the browser. It may fail there too, because these belong to your own device |
| A QR code to scan | Shows you a picture of it in the chat and waits. Many of these codes run out within a minute |
| A click on a link in an e-mail | Asks you to paste the link into the chat and opens it in the same browser |
| A browser that no program controls, such as Google | Names the refusal. Use a browser the website accepts |

### Keep a signed-in website for later

With `browser_login`, an agent can keep the signed-in state of the open website under a name and put it back later. This is a copy of the website's cookies and local storage, not of the password. Ask the agent for it in your own words, for example "save this login as Shop".

| What the agent can do | What happens |
|---|---|
| Save | Keeps the state of the open website, encrypted, for this agent in this workspace. The same name again replaces the copy. At most 5 MB |
| Load | Replaces that website's state in this workspace's browser. Cookies may also cover related sub-sites. Open the page to see whether the website still accepts it |
| List | Names, websites and the date each one was saved. The user names and passwords you stored are not in this list |
| Clear | Signs this workspace's browser out of the open website. The kept copy stays |
| Delete | Deletes only the kept copy. Open the website to check whether the browser is still signed in |

- Some websites keep their login in the browser's built-in database (IndexedDB) or tie it to one device. That part is not copied; the tool may not know whether the website uses it.
- A kept login belongs to one page. If another page opens while the agent saves it, nothing is saved and the agent says so. Let it save again when the page has settled.
- If loading fails halfway, Omnipus tries to sign the browser out of that website. If that also fails, open the website and ask the agent to clear its sign-in.
- Deleting the agent or the workspace deletes its kept logins, too.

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
| Retry | Shown with a message; starts the picture and the input connection again |

To annotate, click the button, mark a region, write your comment, and click **Send**. The crop and comment enter the chat. Annotation works only in the docked panel.

## What the agent can do

Ask in your own words; the agent picks the tool.

| You want | What happens |
|---|---|
| Upload a file | The agent attaches files it can read, up to 20 at once and 500 MB each. The website may receive them as soon as they are chosen, before anything is sent. Check the page to confirm acceptance |
| Download a file | With a working folder, the agent's completed download lands in its `downloads` folder. An existing file is never overwritten: the new one is called `report (1).csv`. At most 500 MB per file and 5 downloads at the same time; at least 1 GB of the disk stays free |
| Fill in a form | The result lists each field as filled, failed or not tried. A dialog can leave it partly filled; check the field list before trying again |
| Fill in a payment or booking form inside another website | Works like the rest of the page |
| Drag, right-click, double-click, use a shortcut, scroll | Works, also for boards and sliders |
| Save a page as PDF, or take a picture of one part | The file lands in the working folder |

If several things on the page fit the agent's description, such as three **Delete** buttons, it clicks none of them. Ask it to check the list before choosing.

Long text, page outlines and script results may be shortened. Ask for the next part when the result offers one.

### Pages that check for a person

For a captcha, take over if the tab is visible and live control is available; otherwise ask for the page's address. Solve it, then send a message. A scheduled run cannot hand over. An inline checkbox may leave the rest of the form usable.

Omnipus recognises reCAPTCHA, hCaptcha, Cloudflare, Arkose, GeeTest and DataDome. It treats an unknown check as a normal page.

### What stays impossible

- Solving a captcha for you.
- Searching inside parts of a page that its maker has closed off. The agent then looks at a picture and clicks at a point.
- Opening addresses that Omnipus refuses for safety, such as private network addresses an operator has not allowed.

## Test a website

The agent can check your own website and tell you what goes wrong.

| Ask for | What you get |
|---|---|
| "Why does this page not work?" | The page's error messages and warnings, and a list of its requests with the ones that failed |
| "How does it look on a phone?" | The page on a phone, tablet or desktop screen, or in a size you name; light or dark |
| "What happens when the shop server is down?" | The agent imitates server replies for matching requests; those requests are not sent to the server |
| "Record what you do" | A folder in `recordings` with a list of the steps and a picture after each one. With video too, if you ask for it |

A phone screen and imitated answers end when the agent's answer is finished. A page keeps its mark for imitated answers when you go back to it; reload without rules to check the real website. What a page writes and requests while you drive the browser is left out of the agent's lists, and the lists say so. A recording stops at 200 pictures, 10 minutes of video or 300 MB; what is there is kept. If the browser settings are changed or the browser is switched off while an agent works, its recording ends there and is kept, and a running download is cancelled. If the browser or the disk hangs just as the answer ends, the last seconds of a video can be missing. If part of a recording could not be saved, the agent hears it with its next browser action. A video shows the tabs in which the recording was started: if the agent goes on in other tabs, the video ends there, the list says so, and steps and pictures go on.

Taking over restores the normal view; the temporary size can return when you hand control back during the same turn.

Video needs the live view, so it does not work on Windows. If video is refused, start a new recording without video for steps and pictures.

## Limits and things to watch

The picture and your input each reconnect by themselves when they drop: after 1 second, then 2, 4 and so on up to 256 seconds, 9 tries. While that happens the panel stays quiet. Short gaps, such as the moment a new page loads, show nothing. After 2 seconds without a picture, the last picture stays on screen, dimmed. When only your input is missing, the picture is not dimmed. You can still click and type; your clicks go to the page that is open now.

| The panel says | What it means | What to do |
|---|---|---|
| Connecting to the live browser… | The panel is opening; no picture has arrived yet | Wait |
| The browser didn't respond. Your last clicks and keys were not carried out. | The browser was stuck for 3 seconds, and the clicks and keys that were still waiting were dropped. They are never repeated. The message goes with your next click or key, or after 10 seconds | Click or type again |
| The live view isn't connected. | The picture or your input is not working 15 seconds after the panel opened, after Retry, or after the first sign of a drop. Time while the browser tab is hidden does not count. The panel keeps trying in the background, and the message goes once both work again | Select Retry; reload the page if it repeats |
| The live browser was updated. Reload the page to use it again. | The server was updated while this page was open | Reload the page |

The reason for a drop is written to the browser's developer console and the gateway log, not shown in the panel. For example, live video turned off for the installation, a Chrome build that cannot capture the tab, or live video already in use by another agent all show "The live view isn't connected."; the log says which. For a Chrome build that cannot capture the tab, run the gateway installer to download a full Chrome build, or set `tools.browser.exec_path` to a local full Chrome binary.

Each click that is sent shows a short ring at the spot you clicked, at once, before the browser answers. While your input is reconnecting, clicks are not kept for later and show no ring.

Other things to watch:

- If the agent says that downloads don't work in this browser, Omnipus could not prepare them. The reason is in the same message, for example a folder it may not write to. Everything else in the browser goes on. Remove the cause, then ask the agent to open a new tab: that tries again.
- Live video can run on Linux and macOS when the installation has a usable full Chrome build and the required capture support. Windows does not pass the current live-video capability gate.
- On Windows, available memory cannot be measured, so Omnipus permits one browser for the whole host regardless of its physical RAM. Browser support on Windows is degraded and unsupported; there is no setting that raises this browser floor.
- The operator setting `tools.browser.cache_trim_interval` controls how often closed browser profiles are swept. It does not bound a profile's size. A workspace driven continuously, with no idle gap, keeps growing its cache because Omnipus never trims a live browser.
- Locked-down networks can block the live media stream. You get "The live view isn't connected.", not a lower-quality fallback.
- Agents' Word, Excel and PowerPoint previews (`preview_document`) also use a Chrome found by the same rules, with only these `tools.browser` settings: `tools.browser.exec_path`, `tools.browser.profile_dir`, `tools.browser.prefer_packaged` and `tools.browser.trust_path_chrome`. Other browser settings do not apply to them. They run it hidden, with a temporary profile that is removed afterwards. When no Chrome is there, Omnipus downloads one on first use if the machine can reach the internet. Without a usable browser those previews give the agent the text only (see [How agents preview documents](documents.md#how-agents-preview-documents)).
- A phone preview may differ from a real phone, especially if the page has no mobile layout.
- If something covers the place in an embedded page that the agent wants to click, the agent doesn't click and names what is in the way. If it gets in the way at the very moment of the click, the agent says that it doesn't know whether the click arrived.
- Sound starts muted. Click the mute button to hear the page.
- Before the address bar opens an address, Omnipus checks where it leads, which needs a name lookup. It waits up to about 5 seconds for that check. The page is not opened, and the panel shows the reason as an error, when the lookup takes longer than that, when the address leads to a private or internal network address that an operator has not allowed, or when it is not an `http://` or `https://` address. While that check is running, pressing Enter on a new address replaces the one being checked, and if the browser switches to another tab before the check finishes, the address is not opened on the new tab; enter it again if you still want it there.
- You can keep clicking, typing and scrolling while the picture reconnects, resizes or changes to a new page. If the browser doesn't respond for 3 seconds, clicks and keys that are still waiting are not carried out, and a short notice tells you. The same can happen when very many arrive at once. Your next click works normally. If the connection for clicks and keys breaks, it comes back by itself.
- Watching or closing the panel never stops the agent's run. Only the chat Stop button cancels a turn.

## What the agent's browser tools say when a step fails

The agent's browser tools (read an element's text, wait for an element, type into a field) answer a failed step with one clear reason and the step that helps next.

| The tool says | What it means | What to do next |
|---|---|---|
| `element ... not found after ... s` | No match was found in the parts of the page that could be searched | Check the page and any note about an embedded part that could not be read. This message alone does not indicate a blocked tab |
| `the next page is still loading` | A step led to a new page, and that page is not there yet | With `This call was done`: do not repeat that step, go on with the next one. With `Nothing was done`: try the step again |
| `was sent, but it is not known whether it arrived` | The page changed or stopped answering at the moment of the click or key press | Look at the page first; repeat the step only if it had no effect |
| `Another page change came in between` | The page sent the tab to a different address than the one that was asked for | Read the address in the answer; it describes the page that is open now |
| `did not become visible ... the check measured it hidden` | The element exists but is hidden right now | Try the wait again when it should be visible. Reading its text while it stays hidden can come back empty |
| `was not seen, but ... could not be looked into` | The agent waited for something to go away, but a page embedded in this one did not answer. It may still be there | Look at the page first, then try the same wait again |
| `on the page and visible right now` | The wait ended without finishing, although the element is there and visible | Try the same wait again. If it keeps failing, the browser may be using out-of-date page information |
| a dialog is named, with `browser_handle_dialog` | A dialog can block actions on the tab | The agent can dismiss it, or accept it in a run where someone can answer. A scheduled run may accept only a leave-page question caused by its own action. Check the original result before repeating the step that opened it |
| `the tab stopped answering` | The tab did not answer even a small, freshly-started check | Handle the dialog if there is one; if there is none, open the page again |
| `the final check ... failed: (reason)` | The final check failed; the message gives the reason | Retry the step. The page may have changed |
| `the tab went away (closed or crashed)` | Nothing is left to check | Re-open the page and retry |

When a step on one element times out, the tool makes one small extra check on the page — up to three seconds — so it can name the real cause instead of guessing. After a timed-out read or wait, a separate check of the page can take up to three seconds more. This is not a time limit for the whole call: finding the element and waiting for it each have their own time. Closing the tab ends that check. Stop ends it too, along with any wait or page load that is still running.

The agent puts a text into a field all at once. A line break is part of the text and does not press Enter. For a field that reacts while you type, such as a search box that suggests words, the agent can type letter by letter instead ("slowly"); a line break presses Enter then. A saved login always goes in at once. If the field can be read afterwards, the result shows a changed value, such as a reformatted phone number; never for a password or a saved login.

Typing with "clear first" turned on empties the field and then types. On a dropdown (a select), clearing means nothing is selected any more — every option is deselected, including on a list that allows several choices. A page that refuses the clear — form validation that puts the old value back — gets an error that says so, and nothing is typed behind the refused clear. A read-only or disabled field is refused with an error in both modes: nothing is cleared and nothing is typed into it. A button, a link or any element that is not a field is refused with "not an editable field": it is not something text can be typed into.

## Related pages

- [previews](previews.md) — sites an agent serves for you open in this panel
- [workspaces](workspaces.md) — the browser belongs to a workspace and is shared by its team
- [agents](agents.md) — the built-in chat colleagues and workers, and what each one does
- [tools](tools.md) — how Allow, ask and deny govern the browser tools
