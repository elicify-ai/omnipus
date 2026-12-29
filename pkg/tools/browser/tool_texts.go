// What the agent reads about each browser tool. The text of a single parameter stands next to that parameter.

package browser

func (t *NavigateTool) Description() string {
	return "Open a web page in the current tab and get back its final URL after redirects, its title, and the HTTP status code; an error page without contents is reported as such. " +
		"Opening the same url again reloads and asks the website again. action \"back\" or \"forward\" moves through this tab's history instead of url — one or the other, never both. " +
		"A url that is a file starts a download into downloads/ in your working folder; browser_wait with state \"download\" waits for it. " +
		"Your workspace browser is shared with the person and signed in wherever they are. A sign-in is a step, not a stop, and the person does their part on cards in the chat. The card is the question: don't ask in words first, and never ask for a password or a code in the chat. \"Not signed in\": open the sign-in page. Login: load a kept one, else browser_type with saved_login, else request_secret with website. Code: browser_type with ask_person. Approval on a phone: browser_wait with ask_person. Accept a website's offer to remember this device. If you aren't sure whether something was sent, look at the page or ask the person. Don't send it again to find out.\n" +
		"view sets the viewport (screen size) of the page for this tab: emulate a phone in mobile view or test a responsive layout — preset \"phone\" (390x844, touch), \"tablet\" (820x1180, touch) or \"desktop\" (1280x720), " +
		"or width (200-3840) and height (200-2160); touch makes clicks arrive as taps, scheme \"light\" or \"dark\", off:true back to normal. " +
		"The view holds until off, the tab closes, or the turn ends. Each view replaces the one before.\n" +
		"answers imitates network answers for testing: up to 20 rules, each an address pattern (* matches anything), optional method, and either status, type and body (up to 256 KB) or fail:true for \"no connection\"; " +
		"the first matching rule counts; the request is never sent. A page loaded while rules were active stays marked (imitated_answers) until loaded again without rules. " +
		"imitated_answers in a result counts the imitated answers the page got; 0 means no rule matched."
}

func (t *ClickTool) Description() string {
	return "Click an element or a point. Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page. " +
		"A click can download a file or save a file from a website in the browser: files land in downloads/ in your working folder, later results name the finished ones; browser_wait with state \"download\" waits for them. " +
		"A click on a button that opens a file picker is reported as such: use browser_upload_file with the same locator.\n" +
		"button \"right\" opens the page's own menu, readable afterwards; the browser's own menu is not shown. count 2 double-clicks. " +
		"modifiers holds keys during the click — \"Shift\", \"Ctrl\", \"Alt\", \"Cmd\"; Ctrl and Cmd both mean the computer's main shortcut key — released afterwards, also on failure. " +
		"x and y click a point: without a locator from the top left of the visible part, with a locator from the element's, in page pixels; outside the visible part is refused; the result names the element at the point so you can see a miss.\n" +
		"drag_to turns the click into a drag and drop: press here, move, release over the target — a locator or a point. " +
		"Both ends are found before the button goes down, so a missing end leaves the page untouched. Works for boards using drag events and sliders that follow the mouse. " +
		"After a click opens a tab, check the result or browser_list_tabs."
}

func (t *TypeTool) Description() string {
	return "Type into a field, fill a whole form, or type a stored website login. Name the field with selector or role+name; index picks among several matches, frame picks an embedded page. " +
		"text is the value typed — it never says which field. clear:true empties the field first; otherwise text is added. " +
		"Text goes in at once; slowly presses the keys one by one, for pages that react to each key — the default is right nearly always, and a whole form goes into one call with fields. " +
		"With slowly:true, line breaks press Enter; otherwise they are text. ask_person asks the person for a code on a card in the chat and puts their answer into the field; with several boxes name the first one, the code is spread by itself, so change nothing on the page. Don't repeat the code. " +
		"A field that ends up holding something else is reported in shows — never for passwords or saved logins.\n" +
		"saved_login types the person's stored website login (\"username\" and \"password\", alone or inside fields; login_label picks one when the site has several). " +
		"It is typed only on the stored site: scheme, host and port must match the page open right now, so a look-alike page gets nothing. " +
		"No login stored: the result says whether to ask with request_secret; if so, the person fills one secure card and the agent goes on by itself; the result says \"filled\", never the value.\n" +
		"fields fills up to 40 fields in one call, each {a locator and one of text, option (label or value, or a list), checked, saved_login}. " +
		"All locators are checked first: one bad one fills nothing. Fields fill in order; the first failure stops the rest, and the result lists every field as filled, failed, or not tried — filled fields stay filled. A dropdown field follows browser_select_option's permission; if that is not settled here, the whole call is refused before the first field."
}

func (t *PressKeyTool) Description() string {
	return "Press a key or combination: letters, digits, signs, \"Space\", \"Insert\", \"F1\" to \"F12\", arrows, \"Enter\", \"Tab\", \"Escape\", \"Backspace\", \"Delete\", \"Home\", \"End\", \"PageUp\", \"PageDown\" — alone or held together, \"Ctrl+Shift+K\". " +
		"Ctrl and Cmd both mean the computer's main shortcut key (Ctrl on Linux and Windows, Cmd on macOS), so \"Ctrl+A\" selects all everywhere; \"Control\" and \"Meta\" send exactly that key. " +
		"Select all, copy, cut, paste, undo and redo work in a text field on all three systems. A browser shortcut (\"Ctrl+T\", \"Ctrl+W\", \"Ctrl+L\", \"F12\") reaches only the page: browser_open_tab opens tabs. " +
		"Keys, not text: browser_type types characters. " +
		"Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page — without a locator the key goes to whatever holds focus, reported as focused_element (null when nothing does)."
}

func (t *HoverTool) Description() string {
	return "Move the mouse pointer over an element to open a hover menu, show a tooltip or reveal a control; it never clicks — use browser_click — and the pointer stays until moved again. " +
		"scroll scrolls a web page or a box instead of moving the pointer, by amount in page pixels (default: one visible height). With a locator it scrolls that box, or brings that element into view. " +
		"The result says how far it moved, the position, the full height, and whether the end is reached; at the end, the next scroll succeeds with moved: 0. " +
		"Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page."
}

func (t *WaitTool) Description() string {
	return "Wait for a state before going on. \"visible\" (default) waits until the element is rendered and visible — merely present never satisfies it; for those, read with browser_get_text. " +
		"\"gone\" waits until every match is absent or invisible; something never there succeeds at once with was_there: false. " +
		"\"download\" waits for this tab group's downloads; a timeout can leave some running. " +
		"With several matches, one visible is enough, and the result says how many. timeout_ms caps the wait (100-60000, default 8000); a card has its own time. " +
		"For an approval on a phone or another device, ask_person asks the person on a card in the chat while the call watches the page: the wait ends when the element is there, or gone with state \"gone\", confirmed on the card, or the page moved on — the result says what happened, not whether an approval was given; read the page. " +
		"Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page."
}

func (t *GetTextTool) Description() string {
	return "Read what a page shows and why it misbehaves: element text, its error messages, or its network requests. Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page. " +
		"Without source, the visible text of every match comes back, numbered when several; selector \"body\" reads the whole page. Cut at 64,000 characters, with truncated and the total.\n" +
		"source \"messages\": the page's errors, warnings and uncaught script errors since it was opened, including ones written before you asked; level \"all\" adds ordinary messages; embedded pages included; the newest 200 kept per tab, 1,000 characters each.\n" +
		"source \"network\": the newest 200 requests — number, method, address, status code or failure reason (name not found, no connection, cancelled), type, size, duration, and an imitated mark where an imitated answer replied. " +
		"Pictures, fonts and styles are left out unless they failed; level \"all\" shows them. request: <number> returns that response's text, up to 4,000 characters; pictures have no text.\n" +
		"find: <words> finds every place containing them, ignoring case: position plus 100 characters around it, at most 20, with the total. " +
		"from: <position> continues at that code point; every cut answer names its part and the next position, and reading all parts gives the whole text of an unchanged page."
}

func (t *SnapshotTool) Description() string {
	return "Snapshot of the page in the browser: an accessibility outline that lists what is on the page — every element's role, accessible name and value, one line each; text you can quote, and each line's role+name (plus index, when shown) goes straight into browser_click, browser_type, browser_select_option, browser_hover or browser_press_key. " +
		"Embedded pages appear in place, each under a line with its title and site. Cut at 64,000 characters. " +
		"find: <words> jumps to the matching lines with their parents; from: <position> continues a cut outline; frame narrows to one embedded page."
}

func (t *SelectOptionTool) Description() string {
	return "Choose in a dropdown and fire a real change event, so the page's frameworks see the choice — setting a value alone fires nothing. " +
		"Name the choice by label (its visible text) or by value: exactly one of the two; a list chooses several in a multi-select. " +
		"An entry that matches nothing fails, names it, and changes nothing. " +
		"Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page."
}

func (t *ScreenshotTool) Description() string {
	return "Take a screenshot of the page, save a web page as a PDF, or record your own work. Files are written into your working folder, and every result gives the path in the form read_file accepts. " +
		"area \"page\" (default) captures the whole scrollable page, \"view\" the visible part, \"element\" the matched element's whole box, embedded pages included — \"element\" needs a locator. " +
		"Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page. A page still loading: it waits up to 3 seconds and says so if unfinished.\n" +
		"format \"pdf\" saves the page as a PDF file instead: paper \"A4\" (default) or \"Letter\", landscape:true for wide. The result gives path, size and page count; the PDF itself is not put into the conversation.\n" +
		"record: \"start\" records this agent's own tab into recordings/<date-time>/ in your working folder: steps.md (time, tool, target, result per action) and a picture after every action; " +
		"video:true adds video.webm (10 pictures per second); if video is refused, no recording starts — retry without video for steps and pictures. " +
		"Limits 200 pictures, 10 minutes, 300 MB: reached, the recording stops and keeps what it has. record: \"stop\" closes it; the turn's end closes it too. Nothing is recorded while a person drives."
}

func (t *EvaluateTool) Description() string {
	return "Run JavaScript in the page and get its value back as JSON; a promise is waited for. " +
		"An element, a function, an object that refers to itself, or undefined comes back as result: null with a note naming which — a normal result, not an error; return text or single values instead. " +
		"Over 64,000 characters: the first 64,000 with truncated and the total. frame runs the script in an embedded page; without it, the main page."
}

func (t *UploadFileTool) Description() string {
	return "Upload files to a website in the browser: attach them to a page. Three ways: to a file field (visible or hidden); to a button, link or label that opens a file picker — the tool clicks it and answers the picker; nothing opens on the screen; or with drop:true, dropped on any area. " +
		"Name the element with selector, text, or role+name; index picks among several matches, frame picks an embedded page. " +
		"path takes one file or a list of up to 20, each up to 500 MB; every file must be one the agent may read — the same check as read_file. " +
		"All paths are checked first: one refused means no file is attached. " +
		"No picker within 5 seconds: reported — name the file field itself, or use drop:true. " +
		"The result names each file with its size and the field, and says the site may already have received it — attached is not accepted: submit and read the page to know."
}

func (t *HandleDialogTool) Description() string {
	return "Answer a JavaScript dialog (alert, confirm, prompt, beforeunload); cached reads may still work. " +
		"accept:false dismisses (default); accept:true agrees; prompt_text fills a prompt(). " +
		"In an unattended run, accept only a leave-page question your action raised. Check the original result before retrying. " +
		"No dialog open: the result says dialog null, so this is safe as a check."
}

func (t *HandoverTool) Description() string {
	return "Hand the browser over only for what the chat cannot do: a captcha, a payment, a check you must not solve, or a website that refuses a controlled browser (tell them what it says; do not try to get around it). Passkeys and security keys fail in Omnipus's own browser: ask the person to sign in another way. No handover for a QR code: show its picture in the chat, then browser_wait with ask_person. None for a sign-in link in an e-mail: ask for the link in the chat and open it here. " +
		"A page asking for a password or a code is refused here: the person answers those on a card in the chat; call again with person_asked:true only if the person wants the browser themselves. " +
		"reason is shown to them; say in your answer what they should do, then end the turn — do not call tools afterwards. " +
		"Only a chat message the person wrote themselves gives the wheel back, also mid-turn — notes from Omnipus are not the person — and you continue where you were. " +
		"From your own extra tab nothing is handed over — the person cannot see it; put its address in your answer and hand over from a normal tab once the wheel is back."
}

func (t *OpenTabTool) Description() string {
	return "Open a new tab, optionally with a url in it. While a person drives, the new tab is yours for this turn, hidden but sharing sign-ins; browser calls work there. " +
		"Extra tabs are listed as a third group in browser_list_tabs until the turn ends, then they close."
}

func (t *ListTabsTool) Description() string {
	return "List every open tab with its index, title, url and which is active — after a click that may have opened a tab, and whenever you need to see what is open. " +
		"Three groups: this chat's tabs, the person's tabs (operator_tabs), and this agent's own extra tabs (kept from while a person was driving). " +
		"Indices run across the groups; any index works in browser_switch_tab and browser_close_tab. Switching to one of the person's tabs takes over the browsing they started."
}

func (t *SwitchTabTool) Description() string {
	return "Make the tab with this index active; the calls after it and the live view follow it. Take the index from browser_list_tabs: 0-based, across all groups. " +
		"Taking over one of the person's tabs works the same way — not while they are driving."
}

func (t *CloseTabTool) Description() string {
	return "Close the tab with this index, from browser_list_tabs. Closing the active tab selects a neighbour; closing the last tries a blank replacement and reports any failure."
}

func (t *LoginTool) Description() string {
	return `Sign in with a saved login: keep and reuse a website's signed-in state — action "save" stores the current page's site login — cookies and local storage — encrypted, bound to you in this workspace, under name (1-40 letters, digits, space, "-", "_"; same name replaces the same site's copy, the result says so); a copy does not reach IndexedDB or device-bound state, and the result says so when a site uses it. "load" puts it into this workspace's browser for exactly the stored sites, and says how many entries loaded or had expired — not that it works; open the page after. If load and sign-out fail, open the site and use "clear". "list" shows names, sites and dates of these sign-ins, not the user names and passwords a person stored. After a sign-in, offer the person to keep it. "clear" signs this browser out of the current page's site. "delete" removes the stored copy only — if this browser is still signed in there, the result says so and names clear. To type the password the person stored, use browser_type with saved_login — this tool keeps the signed-in state, it does not fill fields. One save, load or clear at a time per workspace browser. Other agents cannot see or load your saved logins.`
}
