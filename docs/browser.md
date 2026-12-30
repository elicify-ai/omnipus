# Live browser

The live browser panel shows a real Chrome browser running on your Omnipus server, driven by an agent. You can watch the work as it happens, take the wheel yourself, and hand it back with your next message.

## What it is

Each [workspace](workspaces.md) has one browser. When an agent browses, it drives that browser with its tools: open a page, click, type, select, read text, take screenshots, manage tabs, and answer pop-up dialogs. For a password or code, use the secure chat card when offered, or take over to sign in yourself. Firefox and Safari are not available, so an agent can't test a page in them.

The panel streams that browser to your screen as live video, with sound when the page has any. You can drive it too: your mouse, keyboard and scrolling reach the same pages the agent sees.

The browser belongs to the workspace whose chat opened it. Agents share active sign-ins, but each chat has its own tabs. Tabs opened by a person and temporary agent tabs have separate groups.

If the picture or your input cannot reconnect within 15 seconds, the panel says "The live view isn't connected." with a Retry button — never a blank frame, never a quieter stand-in picture.

On a fresh install, Mia, Jim and the shipped workers have browser tools. Omnipus does not. Operators can change supported capability settings — see [agents](agents.md) and [tools](tools.md).

An operator can also switch the built-in browser off in the server settings (`tools.browser.enabled: false`). When it is off, agents are not offered built-in browser tools and the managed browser used for browsing is closed. From its next turn on, each native agent is told to use a browser offered by a connected tool server. If it does not see one, it is told to search for one once. If there is none, it is told to say that the browser is switched off and that an operator can turn it on again, and to ask you to write when it is back on. An open live browser panel stays open with "The browser is switched off in the settings (tools.browser.enabled) — an operator can turn it back on." and a Retry button. After an operator sets the switch back to `true` and the change has been applied, select Retry to reconnect. Retry does not change the setting; while browsing is off, it shows the same notice again. Setting it back to `true` brings the browser back with the same tool rules as before. While the browser is off, **Skills & Tools** and an agent's **Tools** tab still list the browser tools with their saved permission; that is the permission kept for later, not a sign that agents can use them. Agents' Word, Excel and PowerPoint previews keep working — they use their own hidden Chrome (see [previewing documents](documents.md)).

**Saving settings while tabs are open:** tabs stay open while the browser setup stays the same and the workspace still has an agent allowed to browse. Changing the server port or browser setup can close them. Closing the browser keeps its profile, but a website can expire a sign-in. A changed profile folder takes effect after a restart and may already hold sign-ins.

**Updating an existing installation:** before this change, `tools.browser.enabled: false` prevented browser warm-up at startup, but did not remove the browser tools or prevent browsing on first use. This version honours the switch, so an installation that already has `false` saved loses the built-in browser for its agents when it updates, until an operator sets `tools.browser.enabled` back to `true`. The switch is not on the Settings screens: it is edited in the configuration file the gateway uses. By default, that file is named `config.json` in the Omnipus data folder; `OMNIPUS_HOME` selects another data folder, and `OMNIPUS_CONFIG` can select a different configuration file. Saving applies the switch without a gateway restart when hot reload was enabled at startup (`gateway.hot_reload: true`, the default) and the reload succeeds. Otherwise, restart the gateway to load the change. If `OMNIPUS_TOOLS_BROWSER_ENABLED` is set, its value overrides the value in the configuration file.

## When you would use it

- Watching work as it happens: see what a search returns before the agent finishes.
- Taking over mid-task: log in yourself, finish a payment, solve a check the agent cannot.
- Reviewing a site an agent built: previews it serves open in this panel — see [previews](previews.md).
- Pointing at a problem: draw a box and send a comment into the chat.

## How to open and watch

1. In a workspace chat, click **Open browser** in the top bar. The panel docks on the right with a blank tab if browsing has not started.
2. Alternatively, click **Watch live** on a browser action in the thread. When browser actions are shown there, each line says what the agent was asked to do, for example **Click "Continue"** or **Picture of the visible part**. What was typed or chosen is not in the line; click the line for the details.
3. Wait for the picture. The spinner and “Connecting to the live browser…” show while the panel opens. When the server confirms the same page and capture settings during startup, Omnipus keeps the capture already in progress. A later recovery request can still restart capture, even if the page and settings have not changed.
4. Read the status chip in the toolbar: “<Agent> is browsing…” while the agent drives, “Click to drive” when idle, “Also viewing” when someone else is driving.
5. Select **Expand Browser panel** in the panel heading. In a normal browser tab, it opens the full-screen Browser in a new tab or switches to a recognised existing tab for that Browser session and agent. In an installed app or standalone Chrome window, it opens full screen in that same window; **Back to chat** returns there with Browser re-docked. Use the heading's **Close** control to dismiss the docked panel; closing it does not stop the agent's run. The full-screen view has **Back to chat**; [panels beside chat](using-omnipus-ui.md#panels-beside-chat) explains how it returns.

While the live browser is open beside the chat, an agent's request to show a file leaves it open and puts a notice in the chat where you can choose [**Open**](library.md#when-an-agent-opens-the-library-for-you).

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

Any message you send to an agent in this workspace, except `/stop` and `/cancel`, hands the browser back. So does a message from a connected chat channel, such as Telegram, once it reaches the workspace's conversation. Results of helpers and timers don't, and neither does answering a question card.

To stop the agent at once, press **Stop** in the chat or send `/stop`. An action that is already running may still finish. Stopping does not hand the browser back.

If a browser action cannot run because you are driving or the tab is already in use, the action shows **Cancelled** in chat, even after you reload. That label applies to the action, not the whole reply. A group of browser actions stops at the first one it cannot run for either reason. If none ran, the group shows **Cancelled**. If some actions ran first, the group isn't marked **Cancelled**. Open it to see which actions were done and which weren't.

An agent can also offer you the browser for a check only a person can solve. Handover itself does not stop the run. For a password or a code, it is told to ask on a card first when it can. Send a message when you are done to return control.

## Logins

There are two ways to sign an agent in. Never type a password into the chat.

**With the card.**

1. The agent meets a sign-in page and has no login for that website yet. In a web chat where it may ask for one, it can open a secure card naming the website, the agent and the login.
2. Enter the user name and password in the card and select **Save secret**. The user name is visible while you type; the password is hidden. This card has no time limit, unlike the one for a code.
3. The agent goes on by itself. Omnipus types the login into the page; the agent learns only that the fields are filled.
4. If the website also asks for a code or an approval on your phone, the agent can ask for it with a [second card](#when-the-website-asks-for-a-second-step).
5. Next time there is no card for the login: Omnipus types the stored login again.

While one of these cards waits, you also get a [notification](notifications.md), for example "Mia asked you a question". Select it to go to the chat with the card.

**You sign in yourself.** [Take over the browser](#how-to-take-over-from-the-agent), sign in, and send a message.

A stored login is typed only on a page with exactly the same scheme, host and port. `https://shop.example` and `https://www.shop.example` are two websites. At another address, even one that looks the same, nothing is typed. If no login is stored for the open site, the agent is told whether it can ask you for one with a card, and what to do if nobody can answer. The refusal can also name logins for other websites that this agent can use in this run. If the agent asked for a login by name, only logins with that name are listed. If none can be used, the refusal does not reveal any. If the open site has stored logins but none with the name the agent asked for, the refusal lists the names stored for that site. If the page changes websites before typing, the refusal names the new site and the site of the login it was about to use. Nothing is typed either on a page that got content the agent [imitated](#test-a-website), because it is not fully the real website; the agent tells you. The same goes for tabs that are connected to such a page because one opened the other. Close the other tab or open the real page there, then open your page again. Requests that the agent only blocks don't matter. A login belongs to one agent in one workspace; how to replace it is under [website logins](security.md#website-logins). On profiles with [Private secrets](agents.md#private-secrets), open **Tools → Website logins** to see stored logins.

Omnipus does not pass the password on itself, but an agent working on that page could see it, for example with a script.

**The browser belongs to the whole workspace.** However you signed in to a website, it stays signed in for every agent that uses this workspace's browser, until someone signs out, the website expires the sign-in, or an agent [loads or clears](#keep-a-signed-in-website-for-later) a sign-in for that website.

An agent can also use a stored login when you write to it from a chat channel, such as Telegram. If a task you started has no saved login for the site, it reports the missing login without typing anything or opening a secure card. In a normal web chat with the same agent in the same workspace, ask it to open the secure card for that site (the agent must be allowed to request secrets). Enter the login on the card, never in the chat message, then restart the task. A [scheduled task](calendar.md#how-to-let-a-scheduled-task-sign-in-to-a-website) needs your approval for each login it may type. When the task runs by itself, only its own agent can use an approved login. A helper it starts can't; the agent has to sign in itself. In a chat where you can answer, a helper can use the logins stored for it. If none is stored, it can ask you with a card only in a chat with Omnipus, and only if it may request secrets. Otherwise, sign in yourself in the browser, or ask an agent that can browse and may request the login.

### When the website asks for a second step

Many websites ask for more after the password: a code from a text message, an email or an app, or an approval on your phone. The agent can ask you for it with a card, for example "Mia needs your help to sign in". A card for an approval on your phone reads "Mia needs your help". The card names the website and says what the agent needs. The agent waits, and the page stays open. If no card appears, ask the agent to look at the page.

The card is part of the chat, not a window on top of it. It appears under the last message, directly above the message box.

| The website wants | What you do | What happens then |
|---|---|---|
| A code | Enter it on the card, 4 to 200 characters on one line, and press **Continue** | The code is visible while you type. Omnipus sends it to the page; if the website rejects it, Omnipus tells the agent to ask again at once with a new card. If no new card appears, ask the agent to look at the page |
| An approval on your phone or another device | Approve it there | The agent notices when the page goes on, and the card closes by itself. If the page doesn't move, press **I've confirmed it** |

For a code, **Sent to the page.** confirms sending, not that the website signed you in. For an approval, the card says **Done.**, which is no proof either.

- **The card waits as long as a question for approval does:** 10 minutes, unless your installation says otherwise. After that nothing is entered. Write to the agent to try again.
- **Don't want to answer?** Cancel the card, or write a message to the agent that asks. If you close a card for a code without sending the code, nothing is entered or ticked. If you close a card for an approval on your phone, the website's "Remember this device" box may already be ticked; closing the card doesn't undo that. A helper's card stays open when you write to the main agent.
- **Stop** closes pending sign-in cards for the stopped turn and any helpers it reaches; a task's card that stands in that chat stays open after the first Stop, and closes with Stop all there or Stop on the task. A card for a code then says **Stopped. If you had already sent the code, part of it may be on the page.** A card for an approval on your phone says **Stopped — nothing was entered.** After a restart, an interrupted card cannot be reused; ask for a new one.
- **Taking over the browser** closes the card too, if it is for one of the tabs you see. Nothing is entered.
- **Omnipus does not save the code.** It passes the code on to the page and writes it into no vault, log or audit entry. The agent does not get the code back; it is told what happened, for example that the field is filled, or how much was entered before the page changed. While the code stands on the page, the agent can read it there, and page text, a screenshot or a recording made at that moment can contain it.
- **Shorter addresses after signing in.** After a password or code goes into a tab, automatic page results leave out the parts after `?` or `#` in the address, if present, and show three dots instead. This also applies to a new tab opened by that page. It does not change the address in the browser.
- **The code goes only to the page that asked.** If the page has changed before the code goes in, nothing is typed, and the agent is told to look at the page. If it changes while Omnipus fills several boxes, part of the code can already be there. A page with [imitated](#test-a-website) content gets no card.
- **The page has to keep the code as you entered it.** If it cuts or changes the code, the card says that the page did not take the answer. It may add or remove spaces and hyphens, or change capital letters. You can enter a code with spaces or hyphens, as your app shows it. If it only fits without them, Omnipus leaves them out. Otherwise it goes in as you entered it.
- **Fewer codes:** if the website offers a box such as "Remember this device" or "Stay signed in", Omnipus can tick it itself, without asking you.
  - For a code, it does so just before the code goes in, and only for a box in the same form as the code; if the code is in no form, the box must not be in one either.
  - For an approval, the box can be ticked only after a saved password or code went into that same tab. Links, forms and redirects keep that option, even if they take you to another site. If the agent opens an address, goes back or forward, reloads or runs a page script in that tab, tick the box yourself if you want to.
  - It knows common wordings in English, German, French, Spanish, Italian, Portuguese, Dutch and Polish. If it could tick a box for the device or one for staying signed in, it ticks the one for the device. A box that is already ticked stays as it is.
  - It ticks nothing if it isn't clear which box is meant, or if the page also shows a password field that isn't used for the code. It leaves all other boxes alone, such as "Remember me", terms or newsletters.
  - When audit logging is on, it records the website and the checkbox Omnipus ticks, not the code you entered. The entry says whether the box was still ticked when checked, or whether the result could not be read.
  - If you still need a code every time, ask the agent to tick the box. It can also [keep the signed-in state](#keep-a-signed-in-website-for-later).
- **Several boxes on the page?** There is one card for the whole code, not one for each box. Enter the whole code in its one field. If Omnipus recognises one box for each character, it fills them all. Otherwise it types the code into the box the agent chose, and the website has to spread it.
- **Omnipus makes no codes itself.** If the website wants a code from an authenticator app, read it in the app and enter it on the card.
- **Somebody has to be there.** In a scheduled run, or when you write from a chat channel such as Telegram, no card appears and the agent says why. Sign in once with the agent in the web app.

A card can't do everything:

| The website wants | What the agent does |
|---|---|
| A captcha | Hands you the browser when the tab is visible and live control is available |
| A passkey, a security key or a fingerprint | Passkeys don't work in the agent's browser. The page stays usable: sign in with your password or a code instead. If a sign-in window stops reacting, reload it. |
| A QR code to scan | Shows you a picture of it in the chat and waits. Scan it soon, because such a code can run out quickly |
| A click on a link in an e-mail | Asks you to paste the link into the chat and opens it in the same browser |
| A browser that no program controls, such as Google | Names the refusal. Use a browser the website accepts |

### Keep a signed-in website for later

With `browser_login`, an agent can keep the signed-in state of the open website under a name and put it back later. This is a copy of the website's cookies and local storage, not of the password. Ask the agent for it in your own words, for example "save this login as Shop".

| What the agent can do | What happens |
|---|---|
| Save | Keeps the state of the open website, encrypted, for this agent in this workspace. The same name again replaces the copy of the same website. For another website, choose another name. At most 5 MB |
| Load | Replaces that website's state in this workspace's browser. Cookies may also cover related sub-sites. Open the page to see whether the website still accepts it |
| List | Names, websites and the date each one was saved. The user names and passwords you stored are not in this list |
| Clear | Signs this workspace's browser out of the open website by removing its cookies and stored data. Load the page again to check. The kept copy stays |
| Delete | Deletes only the kept copy. Open the website to check whether the browser is still signed in |

- Some websites keep their login in the browser's built-in database (IndexedDB) or tie it to one device. That part is not copied; the tool may not know whether the website uses it.
- The agent saves from the page that is open. If that page is replaced or loads again before the copy is done, nothing is saved, and the agent is told why. Let it save again when the page has settled.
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
| Mute | Turn page sound on or off; it starts muted |
| Expand Browser panel | Show the full-screen Browser for the current session and agent: a new or recognised tab in a normal browser, or the same window in an installed app |
| Take over | Shown while the agent works; click to hold the browser |
| Retry | Shown with “The live view isn’t connected.” and errors that can be retried; restarts both the picture and the input connection. Use Tab to reach it, then Enter or Space to retry |

To annotate, click the button, mark a region, write your comment, and click **Send**. The crop and comment enter the chat. Annotation works only in the docked panel.

## What the agent can do

Ask in your own words; the agent picks the tool.

| You want | What happens |
|---|---|
| Upload a file | The agent attaches files it can read, up to 20 at once and 500 MB each. The website may receive them as soon as they are chosen, before anything is sent. If the page's file field then lacks one of the files, the agent is told which one. Check the page to confirm acceptance |
| Download a file | With a working folder, the agent's completed download lands in its `downloads` folder. An agent that may run commands can move it to another folder it has access to. Ask the agent to wait until it is complete: a download still running when the answer ends is cancelled. An existing file is never overwritten: the new one is called `report (1).csv`. At most 500 MB per file and 5 downloads at the same time. With less than 1 GB free on the browser's disk, a download is refused or cancelled |
| Fill in a form | The result lists each field as filled, failed or not tried. A dialog can leave it partly filled; check the field list before trying again |
| Fill in a payment or booking form inside another website | Works like the rest of the page, if the agent can read the embedded page. It looks into at most 50 of them, five levels deep |
| Drag, right-click, double-click, use a shortcut, scroll | Works, also for boards and sliders |
| Save a page as PDF, or take a picture of one part | The file lands in the working folder. A PDF is A4 or Letter, upright or sideways, and at most 100 MB |

If several things on the page fit the agent's description, such as three **Delete** buttons, it clicks none of them. Ask it to check the list before choosing. When the agent gives both the type, such as a button or a text field, and the name, extra spaces and line breaks in the name don't matter. If a name alone doesn't find the right thing, ask the agent to add the type or to use a more precise locator.

When a step changes the page in the agent's tab, the result can name the address and, if known, the title of the page that is open now (`new_page`). That includes a new page at the same address. A new tab is reported separately. If the next page is still loading or can't be read, the result may say that instead. The last field of a form can send the form; its fields can then count as filled before the next page is there.

A new page does not prove that the website accepted what was sent. If no page is named, that does not prove that nothing was sent: some websites send in the background and move on later. Ask the agent to check the page before it repeats something.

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
| "Why does this page not work?" | The page's error messages and warnings, and a list of its requests with the ones that failed. Ask for all of them if you also want ordinary messages, and pictures, fonts and styles that loaded |
| "How does it look on a phone?" | The page on a phone, tablet or desktop screen, or in a size you name; light or dark |
| "What happens when the shop server is down?" | The agent imitates server replies for matching requests; those requests are not sent to the server |
| "Record what you do" | A folder with a list of the steps and pictures, and a video if you ask for one. See [recordings](#recordings) |

A phone screen and imitated answers end when the agent's answer is finished. A page keeps its mark for imitated answers when you go back to it; reload without rules to check the real website. What a page writes and requests while you drive the browser is left out of the agent's lists, and the lists say so.

Taking over restores the normal view; the temporary size can return when you hand control back during the same turn.

### Recordings

Ask the agent to start a recording, with video if you want one, and to stop it when you have seen enough. It ends at the latest with the agent's answer.

Each recording has its own folder, named by date and time, in `recordings` in the working folder:

| File | What it holds |
|---|---|
| `steps.md` | What the agent did, step by step. Reading and waiting are not listed |
| `001.jpg`, `002.jpg` and so on | The page after each step. A picture can be missing, for example while a dialog is open; the list says why |
| `video.webm` | The video, if you asked for one |

- **While you drive**, no picture or video is made.
- **Limits:** a recording stops at 200 pictures or 300 MB. With video it also stops after 10 minutes, and pauses count. What is there is kept.
- **Browser restarted or switched off:** if that happens while an agent works, for example because the settings were changed, the recording ends there and is kept, and a running download is cancelled. The agent is told with a later browser result.
- **Missing parts:** if the browser or the disk hangs just as the answer ends, the last seconds of a video can be missing. If part of a recording could not be saved, the agent is told with a later browser result.
- **Other tabs:** a video shows the tabs in which the recording was started. If the agent goes on in other tabs, the video ends there, the list says so, and steps and pictures go on.
- **Video needs the live view**, so it does not work on Windows. If video is refused, start a new recording without it for steps and pictures.

## Limits and things to watch

The picture and your input each try to reconnect by themselves: after 1 second, then 2, 4 and so on up to 256 seconds, nine tries. Short gaps show no message. After 2 seconds without a picture, the last picture dims. If only your input connection is missing, the picture does not dim. A connection notice can appear while retries continue. Page errors still show their reason; connection failure details go to the logs. A late failure from a discarded video attempt does not interrupt its replacement.

| The panel says | What it means | What to do |
|---|---|---|
| Connecting to the live browser… | The panel is opening; no picture has arrived yet | Wait |
| The browser didn't respond. Your last clicks and keys were not carried out. | At least one waiting input was dropped before it started. Dropped inputs are never sent again, even if later inputs finish. The notice goes with your next click or key, or after 10 seconds | Click or type again |
| The live view isn't connected. | The picture or your input is not working 15 seconds after the panel opened, after Retry, or after the first sign of a drop. Time while the browser tab is hidden does not count. The panel keeps trying in the background, and the message goes once both work again | Select Retry; reload the page if it repeats |
| The browser can't continue because this machine is low on memory; close a browser tab you don't need, then retry. | The browser couldn't start or complete the tab action with the memory available | Close a tab you don't need. Then select Retry if the panel couldn't open, or try the tab action again if the panel is already open |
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
- If your input connection is working, you can keep clicking, typing and scrolling while the picture reconnects, resizes or changes to a new page. Inputs go to the page that is open when the browser carries them out, which may not be the page in the last picture. Waiting inputs can be dropped after 3 seconds, when too many arrive at once, or when a navigation command discards them. If something that had not started was dropped, the panel tells you; nothing is sent again. Your next click can go through normally without making a new connection. If the input connection itself is down, clicks are not kept for later.
- Watching or closing the panel never stops the agent’s run. To stop it, press **Stop** in the chat or send `/stop`. If Stop closes a waiting sign-in card or prevents the next action in a group from starting, the tool shows **Cancelled** even after you reload. An action that is already running may still finish.

## What browser tool results mean

The agent's browser tools (read an element's text, wait for an element, type into a field) answer a failed step with one clear reason and the step that helps next. Some of these notes can also stand in the result of a step that was done.

| The tool says | What it means | What to do next |
|---|---|---|
| `element ... not found after ... s` | No match was found in the parts of the page that could be searched | Check the page and any note about an embedded part that could not be read. This message alone does not indicate a blocked tab |
| `the next page is still loading` | A step led to a new page, and that page is not there yet | With `This call was done`: do not repeat that step, go on with the next one. With `Nothing was done`: try the step again |
| `was sent, but it is not known whether it arrived` | The page changed or stopped answering at the moment of the click or key press | Look at the page first; repeat the step only if it had no effect |
| `The page may have changed, but it could not be read` | The step may already have had its effect, but the browser could not confirm which page is shown now | Look at the page first; repeat the step only if it had no effect |
| `was filled, but what it shows now could not be read` | The text went into the field, but the page did not say what the field holds now | Look at the page before typing it again |
| `is switched off (disabled)` | The button or field was disabled, and nothing was done to it. With the full check, which is the default, one that is otherwise ready gets up to 5 seconds to become enabled, or less if the call runs out of time | Read the page to see what it still needs, such as an empty field or a tick. If it only needs time, try again |
| `Another page change came in between` | The page sent the tab to a different address than the one that was asked for | Read the address in the answer; it describes the page that is open now |
| `did not become visible ... the check measured it hidden` | The element exists but is hidden right now | Try the wait again when it should be visible. Reading its text while it stays hidden can come back empty |
| `was not seen, but ... could not be looked into` | The agent waited for something to go away, but a page embedded in this one did not answer. It may still be there | Look at the page first, then try the same wait again |
| `on the page and visible right now` | The wait ended without finishing, although the element is there and visible | Try the same wait again. If it keeps failing, the browser may be using out-of-date page information |
| a dialog is named, with `browser_handle_dialog` | A dialog can block actions on the tab | The agent can dismiss it, or accept it in a run where someone can answer. A scheduled run may accept only a leave-page question caused by its own action. Check the original result before repeating the step that opened it. If that result says `finished: false`, the dialog came before all of it was done (a form, typed text, a double click or a drag); the result names what is missing. For a click or typed text, the step in the chat reads **Not finished**; open it to see what is missing |
| `the tab stopped answering` | The tab did not answer even a small, freshly-started check | Handle the dialog if there is one; if there is none, open the page again |
| `the final check ... failed: (reason)` | The final check failed; the message gives the reason | Retry the step. The page may have changed |
| `the tab went away (closed or crashed)` | Nothing is left to check | Re-open the page and retry |

When reading or waiting for an element times out, the tool can make a short extra check of the page, so it can name the real cause instead of guessing. The call then takes a few seconds longer than the time that was set. Closing the tab ends that check. **Stop** asks the agent to stop; a check that is already running may finish first.

The agent puts a text into a field all at once. A line break is part of the text and does not press Enter. For a field that reacts while you type, such as a search box that suggests words, the agent can type letter by letter instead ("slowly"); a line break presses Enter then. A saved login always goes in at once. If the field can be read afterwards, the result shows a changed value, such as a reformatted phone number; never for a password or a saved login.

Typing with "clear first" turned on empties the field and then types. On a dropdown (a select), clearing means nothing is selected any more — every option is deselected, including on a list that allows several choices. A page that refuses the clear — form validation that puts the old value back — gets an error that says so, and nothing is typed behind the refused clear. A read-only or disabled field is refused with an error in both modes: nothing is cleared and nothing is typed into it. A button, a link or any element that is not a field is refused with "not an editable field": it is not something text can be typed into.

## Related pages

- [previews](previews.md) — sites an agent serves for you open in this panel
- [workspaces](workspaces.md) — the browser belongs to a workspace and is shared by its team
- [agents](agents.md) — the built-in chat colleagues and workers, and what each one does
- [tools](tools.md) — how Allow, ask and deny govern the browser tools
