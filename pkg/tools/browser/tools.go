package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// maxGetTextChars caps browser_get_text output to prevent enormous DOM
// dumps. Aligned to the ADR-066 D4 builtin-success cap (FR-014, B-15) so
// the result never reaches the tool-result choke point already over the
// cap it will be held to. No per-tool opt-out.
const maxGetTextChars = config.DefaultBuiltinSuccessCap // 64,000 chars

// getTextTruncationSuffix is appended when capGetText cuts the text.
const getTextTruncationSuffix = "\n[truncated at 64,000 chars]"

// capGetText holds a browser_get_text result to maxGetTextChars.
func capGetText(text string) string {
	if len(text) > maxGetTextChars {
		return text[:maxGetTextChars] + getTextTruncationSuffix
	}
	return text
}

// getTextWaitTimeout bounds the initial element-presence wait for
// browser_get_text and browser_wait with a SHORT, dedicated timeout instead
// of the full page-load budget (BrowserManager.PageTimeout(), commonly 30s).
// Without this, a selector that exists but is never visible (e.g. "title" —
// <title> lives in <head> and is never rendered/visible), or one that
// matches nothing on the page at all, blocked for the ENTIRE PageTimeout
// before failing — observed live as a ~30s hang on
// browser_get_text{selector:"title"}. 8s is generous for a DOM
// presence/visibility check to settle while still keeping a stuck agent turn
// responsive; PageTimeout remains the outer ceiling for the rest of each
// tool's work (e.g. the subsequent chromedp.Text call).
const getTextWaitTimeout = 8 * time.Second

// --- browser_navigate (US-5) ---

type NavigateTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *NavigateTool) Name() string                 { return "browser_navigate" }
func (t *NavigateTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *NavigateTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *NavigateTool) Description() string {
	return "Open a URL in the browser tab (visit a webpage/website) and return page metadata — final URL " +
		"after redirects and page title. It does NOT report an HTTP status code — a 404 or 500 error page " +
		"loads and returns success just like any other page, so check the returned title/text (e.g. via " +
		"browser_get_text) to tell an error page from a real one. Use this to load a page before " +
		"browser_get_text, browser_screenshot, browser_click, or browser_evaluate act on it. Subject to SSRF " +
		"protection: requests to private/internal network addresses are blocked unless explicitly " +
		"allow-listed. If a human is currently controlling the browser via the live view, this call defers " +
		"instead of navigating — the result is {\"deferred\": true, \"reason\": ...} instead of page " +
		"metadata; wait for them to release control and retry."
}

func (t *NavigateTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"url": map[string]any{"type": "string", "description": "The URL to navigate to (http:// or https:// only)"},
		},
		"required": []string{"url"},
	}
}

// tabAbandonTimeout bounds each recovery CDP call in
// abandonTabAfterFailedLoad. Short: the tab is already in a bad state and the
// caller is on an error path, so a recovery that itself hangs must not extend
// the tool call -- but long enough for a Location read and an about:blank
// navigation on a busy browser.
//
// EACH call gets its OWN budget of this size, never a shared one -- see
// abandonTabAfterFailedLoad's "independent budgets" note for the SSRF window
// a shared budget left open.
const tabAbandonTimeout = 5 * time.Second

func (t *NavigateTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	rawURL, _ := args["url"].(string)
	if rawURL == "" {
		return tools.ErrorResult("browser_navigate: 'url' parameter is required")
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()
	// Composition order is FIXED (spec §14.2 rule 1): ownership resolves the
	// scope, controlledResult decides whether a human outranks this call, and
	// only then is the write lease taken on the resolved (key, owner) pair.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	// FR-027, per action. Recorded AFTER both gates (a deferred call never
	// acted, so it is not an action) and BEFORE the CDP work (the trail must
	// keep the attempt even when the action panics, times out or is
	// cancelled). See recordBrowserAction's doc comment for the ordering
	// contract and targetHostForTool for how "target host" is derived.
	t.recordBrowserAction(ctx, key, owner, t.Name(), targetHostForTool(rawURL))

	if err := mgr.ValidateURL(ctx, rawURL); err != nil {
		return tools.ErrorResult(err.Error())
	}

	sessionCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_navigate: %s", err))
	}

	tabCtx, timeoutCancel := context.WithTimeout(sessionCtx, mgr.PageTimeout())
	defer timeoutCancel()

	hops := watchRedirectHops(tabCtx)

	var title string
	err = chromedp.Run(
		tabCtx,
		chromedp.Navigate(rawURL),
		chromedp.Title(&title),
	)
	if err != nil {
		// FR-013: an onbeforeunload confirm raised DURING the load wedges
		// before navigate has a tab handle to hand anyone, so this is where
		// that case surfaces.
		//
		// The gate is PendingDialogOn, not dialogAwareTimeout's own wider
		// predicate, and the difference is a security one.
		//
		// dialogAwareTimeout fires on ANY CDP timeout with no recorded dialog
		// -- deliberately wide, and correct for the tools it was written for
		// (click, type, get_text ... act on a page that is already loaded).
		// A page-load timeout on browser_navigate is that shape too, so
		// calling it here swallowed EVERY failed load: it returned the hedged
		// "may have an open dialog" message and never reached the abandon
		// below, leaving the tab parked on the target. That is precisely the
		// SSRF-by-timing window abandonTabAfterFailedLoad was written to
		// close, reopened by a message-quality change. Red and unreported on
		// the wave-4 baseline 569685265; regression coverage is
		// TestNavigate_FailedLoad_DoesNotStrandTheTabOnTheTarget and
		// TestExecute_Navigate_PostRedirectSSRF. browser_open_tab's own
		// page-load path never had this -- it calls dialogAwareTimeout only
		// on tab CREATION failure (tabs.go) -- which is why its twin test
		// passed throughout.
		//
		// A RECORDED dialog is the one case that still returns early, because
		// it is the one case the abandon cannot help with: the dialog blocks
		// the renderer, so about:blank would sit there until its own budget
		// expired, and naming the dialog is a better answer than a warning
		// that the tab could not be steered away.
		//
		// The suspected (unrecorded) case now falls through, and loses
		// nothing: if the about:blank lands there was no blocking dialog and
		// the suspicion was a false positive; if it does NOT land, the
		// message says the tab could not be steered away, which is both the
		// stronger warning and the same conclusion.
		if mgr.PendingDialogOn(sid) != nil {
			if routed, ok := dialogAwareTimeout(mgr, sid, "browser_navigate", err); ok {
				return tools.ErrorResult(routed.Error())
			}
		}
		// SECURITY (2026-08-13): a failed load must not leave the tab
		// PARKED on the target -- see abandonTabAfterFailedLoad.
		return tools.ErrorResult(abandonTabAfterFailedLoad(
			ctx, mgr, sessionCtx, "browser_navigate", rawURL, hops, err,
		))
	}

	var finalURL string
	if err := chromedp.Run(tabCtx, chromedp.Location(&finalURL)); err != nil {
		logger.WarnCF("browser", "Failed to detect final URL after redirect", map[string]any{
			"requested_url": rawURL,
			"error":         err.Error(),
		})
		finalURL = rawURL
	}

	// Post-redirect SSRF check: Chrome's networking stack follows redirects
	// internally, so a public URL could redirect to a private IP (e.g.
	// 169.254.169.254). Validate the final URL and kill the page if blocked.
	if finalURL != rawURL {
		if err := mgr.ValidateURL(ctx, finalURL); err != nil {
			// Navigate away from the blocked page to prevent data exfiltration
			_ = chromedp.Run(tabCtx, chromedp.Navigate("about:blank"))
			return tools.ErrorResult(fmt.Sprintf(
				"browser_navigate: redirect from %s landed on blocked URL: %s", rawURL, err,
			))
		}
	}

	result := map[string]any{
		"url":   finalURL,
		"title": title,
	}
	if finalURL != rawURL {
		result["redirected_from"] = rawURL
	}
	return jsonResult(result)
}

// --- browser_click (US-5) ---

type ClickTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *ClickTool) Name() string                 { return "browser_click" }
func (t *ClickTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *ClickTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *ClickTool) Description() string {
	return "Click an element. Provide `selector` as a standard CSS selector (e.g. \"button.confirm\"), " +
		"OR a trailing Playwright-style text pseudo — button:has-text(\"Confirm\") (case-insensitive " +
		"substring) or a:text-is(\"Book now\") (exact match) — to match by visible text instead of CSS. " +
		"Alternatively (or additionally), pass `text` to target an element by its visible label directly " +
		"(case-insensitive substring match); when both selector and text are given, text is matched only " +
		"among elements inside selector. Provide selector OR text (or both). Text matching only considers " +
		"VISIBLE elements (rendered, non-zero size); if two non-containing candidates tie on the same text, " +
		"this errors as an ambiguous match rather than silently picking the first one. A click on a " +
		"target=\"_blank\" link or one that calls window.open may open a NEW tab and switch to it — " +
		"subsequent browser_* calls then act on that new tab, not the page you clicked from; check this " +
		"result's opened_new_tab/new_tab_index/note fields, or call browser_list_tabs, to confirm what's " +
		"active. " + roleNameLocatorHelp +
		"If the click cannot be made the error names which of four conditions was unmet — visible, " +
		"stable, enabled or hit-testable — and, when something is covering the element, what that " +
		"something is. " +
		"If a human is currently controlling the browser via the live view, this call defers " +
		"instead of clicking — the result is {\"deferred\": true, \"reason\": ...} instead of a click " +
		"outcome; wait for them to release control and retry."
}

func (t *ClickTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector": map[string]any{
				"type":        "string",
				"description": "CSS selector of the element to click, optionally ending in :has-text(\"...\") / :text-is(\"...\") to match by visible text",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "Match an element by its visible text (case-insensitive substring) instead of — or scoped within — selector",
			},
		}),
	}
}

func (t *ClickTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	selector, _ := args["selector"].(string)
	text, _ := args["text"].(string)
	loc, lerr := parseLocatorArgs("browser_click", args, true)
	if lerr != nil {
		return tools.ErrorResult(lerr.Error())
	}
	if loc.empty() {
		return tools.ErrorResult("browser_click: 'selector' parameter is required")
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()
	// Composition order is FIXED (spec §14.2 rule 1): ownership resolves the
	// scope, controlledResult decides whether a human outranks this call, and
	// only then is the write lease taken on the resolved (key, owner) pair.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	// FR-027, per action. Recorded AFTER both gates (a deferred call never
	// acted, so it is not an action) and BEFORE the CDP work (the trail must
	// keep the attempt even when the action panics, times out or is
	// cancelled). See recordBrowserAction's doc comment for the ordering
	// contract and targetHostForTool for how "target host" is derived.
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfActiveTab(mgr, sid))

	tabCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_click: %s", err))
	}

	clickedTabCtx := tabCtx
	tabCtx, timeoutCancel := context.WithTimeout(tabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	// The ORIGINAL user-facing locator — never the internal marker selector
	// resolveTarget may produce — for error messages and the echoed
	// success payload (7-reviewer finding #6).
	displayTarget := displayLocator(loc)

	target, cleanup, rerr := resolveTarget(tabCtx, "browser_click", loc, mgr.PageTimeout())
	defer cleanup()
	if rerr != nil {
		return tools.ErrorResult(rerr.Error())
	}

	// The actionability gate REPLACES the bare chromedp.WaitVisible that used
	// to sit here. When a click cannot land, the agent now learns which of
	// four conditions was unmet — and, when something is covering the
	// element, what that something is — instead of "context deadline
	// exceeded", which is true of every possible cause at once.
	gate, gerr := waitActionableOutcome(tabCtx, "browser_click", target, displayTarget, mgr.PageTimeout())
	if gerr != nil {
		return tools.ErrorResult(scrubMarkerFromError(gerr, target, displayTarget).Error())
	}

	beforeClick, err := mgr.snapshotClickTabs(sid, clickedTabCtx)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_click: %s", err))
	}
	err = chromedp.Run(tabCtx, chromedp.Click(target, chromedp.ByQuery))
	if err != nil {
		// FR-037: chromedp re-checks visibility itself after the gate, and
		// when a single-page app re-renders in that window its own wait
		// polls to the deadline and returns a BARE timeout. Translate it —
		// the element passed the gate and then stopped being visible, which
		// is a different and far more useful thing to be told.
		if translated, ok := postGateErr(err, "browser_click", displayTarget); ok {
			return tools.ErrorResult(translated.Error())
		}
		// Explicitly NAME displayTarget in the outer message — never rely
		// solely on scrubMarkerFromError finding (and replacing) an
		// occurrence of the marker inside err's own text, since some
		// chromedp failure modes (a bare context-deadline timeout, in
		// particular) don't embed the selector in their error text at all,
		// which would otherwise leave the agent with no indication of what
		// was being acted on (7-reviewer finding #6). scrubMarkerFromError
		// remains defense in depth for the failure modes that DO embed the
		// marker (e.g. chromedp's "could not find node with given
		// selector" DOM errors).
		// FR-013: a wedged tab times out here. Say so, and name the verb
		// that clears it, instead of returning a deadline.
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_click", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_click: element %q not found or not clickable: %s",
			displayTarget, scrubMarkerFromError(err, target, displayTarget)))
	}

	// Echo back what the caller passed (existing contract); fall back to the
	// `text` argument only for the text-only case (selector == "") — NEVER
	// the resolved marker selector (7-reviewer finding #6: this used to echo
	// the internal data-omnipus-tsel marker straight into the agent-facing
	// success payload).
	echoSelector := selector
	if echoSelector == "" {
		echoSelector = text
	}
	if echoSelector == "" {
		echoSelector = displayTarget
	}
	result := map[string]any{"success": true, "selector": echoSelector}
	// Never silent: a hit test that could not be PERFORMED (a closed shadow
	// root, a cross-origin frame) passes the gate, and saying so is what
	// stops it looking like a check that succeeded.
	if gate.HitTest == hitTestIndeterminate {
		result["hit_test"] = hitTestIndeterminate
	}

	// Advisory only (FR-013): a later timeout on this tab can then say
	// "stopped answering after a click", which is strictly more useful than
	// "stopped answering". Nothing branches on it.
	mgr.NoteActivation(sid, "a click")

	// ADR-041 D2: a click on a target="_blank" link or an element that calls
	// window.open may have spawned a new browser tab. Reconcile
	// deterministically right here — the guaranteed detection point per the
	// ADR, complementing the best-effort passive Target.targetCreated
	// listener (manager.go's handleTargetEvent) — and report it so the
	// agent knows a redirect happened and it is now on the new tab, instead
	// of continuing to act on the (now-background) opener page. This is
	// what fixes the headline ADR-041 failure: a Cal.com-style booking
	// button that opens its flow in a new tab.
	if outcome, rerr := mgr.reconcileClickTabs(sid, beforeClick); rerr != nil {
		logger.WarnCF("browser", "browser_click: tab reconcile failed", map[string]any{"error": rerr.Error()})
	} else {
		applyReconcileOutcome(result, outcome)
	}

	return jsonResult(result)
}

// applyReconcileOutcome maps a BrowserManager.ReconcileOutcome onto
// browser_click's result map (ADR-041 fix F2 — the ADR headline bug
// re-created: a click that spawns a new tab the memory gate refuses, or whose CDP
// attach fails, used to surface as a plain success with no signal). Factored
// out of ClickTool.Execute so the mapping logic is unit-testable without a
// live Chromium/CDP connection (see tabs_test.go's
// TestApplyReconcileOutcome_* cases).
//
// The two "opened_new_tab" and "tab_opened_but_not_adopted" reportings below
// are deliberately INDEPENDENT ifs, not a switch/if-else-if (ADR-041
// second-fix-wave regression: a single click can spawn TWO new targets in
// one go — one adopts, the other is capped or fails to attach — and
// ReconcileOutcome already aggregates both signals independently; an
// if/else-if here silently dropped whichever signal lost the mutual
// exclusion, most commonly the stranded tab's Unadopted/Reason, since Adopted
// was checked first). Both keys, and both notes, can appear in the same
// result map.
func applyReconcileOutcome(result map[string]any, outcome ReconcileOutcome) {
	var notes []string

	if outcome.Adopted && outcome.NewActive != nil {
		result["opened_new_tab"] = true
		result["new_tab_index"] = outcome.NewActive.Index
		result["new_tab_url"] = outcome.NewActive.URL
		notes = append(
			notes,
			fmt.Sprintf("opened and switched to new tab %d: %s", outcome.NewActive.Index, outcome.NewActive.URL),
		)
	}

	if outcome.Unadopted {
		result["tab_opened_but_not_adopted"] = true
		result["reason"] = string(outcome.Reason)
		if outcome.UnadoptedCount > 1 {
			result["unadopted_count"] = outcome.UnadoptedCount
		}
		// "another" phrasing when an adoption note was already appended above
		// — the click both switched to a new tab AND stranded a second one.
		lead := "the click opened a new tab, but"
		if len(notes) > 0 {
			lead = "the click also opened another new tab, but"
		}
		switch outcome.Reason {
		case tabAdoptReasonMemoryPressure:
			// FR-063. The text names MEMORY and a remedy that exists, and
			// names NO limit and NO config key — there is no cap to raise any
			// more (ADR-075 D1.5a), so telling the model to raise one sends it
			// looking for a setting this build does not have. Without this arm
			// the refusal falls to the default "it could not be adopted" text
			// and the model retries the same open in a loop.
			notes = append(notes, lead+" this machine is low on memory, so it could not be adopted. "+
				"Close a tab with browser_close_tab and retry, or tell the user a tab could "+
				"not be opened.")
		case tabAdoptReasonAttachFailed:
			notes = append(notes, lead+" attaching to it failed — it may not be usable. Call "+
				"browser_list_tabs to check what's open.")
		default:
			notes = append(notes, lead+" it could not be adopted.")
		}
	}

	if len(notes) > 0 {
		result["note"] = strings.Join(notes, " ")
	}
}

// --- browser_type (US-5) ---

// clearTargetOutcome is what clearFieldValueJS returns to Go.
type clearTargetOutcome struct {
	// Found is false when the resolved element was no longer in the page —
	// possible if it was removed between the actionability gate and the clear.
	Found bool `json:"found"`
	// Editable is false when the resolved element is not an editable field at
	// all (a button, a link, a plain div) — the script refuses it rather than
	// inventing a `value` property on it.
	Editable bool `json:"editable"`
	// Locked is true when the field is read-only or disabled — refused,
	// never silently erased.
	Locked bool `json:"locked"`
	// Gone is true when the page removed or replaced the field while the
	// clear's own events ran.
	Gone bool `json:"gone"`
	// Cleared reports what the field holds AFTER both events ran: the page's
	// own listeners had their chance to accept or put the old value back.
	Cleared bool `json:"cleared"`
	// Value is the field's content after the events — what the page kept.
	Value string `json:"value"`
}

// clearFieldValueJS clears the resolved element and returns what the page
// KEPT.
//
// The selector arrives as an embedded, json.Marshal'd string literal
// (jsString) and NOTHING else is parameterised — deliberately, because of why
// this script exists (#2306): chromedp's SetValue passes the value as a
// runtime.CallFunctionOn ARGUMENT, and on chromedp v0.15.1 every argument is
// marshalled by the experimental go-json-experiment library, whose
// CallArgument `value` field is tagged `omitempty,omitzero` — so an
// empty-string argument is dropped on the wire (the CallArgument arrives as
// {}). The page function then receives undefined, the DOM setter coerces that
// to the literal string "undefined", and chromedp's own read-back check fails
// with "could not set value on node". Embedding the (always non-empty)
// selector in the source and passing NO arguments at all keeps the empty
// value away from that marshaller entirely. The selector is embedded twice:
// once to find the field, once to prove after the events that the same node
// is still the one the selector resolves to.
//
// Only editable fields are cleared: a contenteditable element, a select, a
// textarea, or an input whose type is not button-like (button, submit,
// reset, image, file, hidden). Anything else is REFUSED (Editable false) —
// a script-invented `value` property on a div or button reads back empty and
// would report a fictitious clear over unchanged content. A read-only or
// disabled field is refused too (Locked), never silently erased.
//
// The clearing itself: textContent for a contenteditable; for SELECT,
// deselecting everything (selectedIndex -1, because a select has no empty
// value to write — the empty string would select whichever option carries
// it); for INPUT/TEXTAREA, the empty write goes through the NATIVE value
// setter on the interface prototype, taken from the element's own window so
// it is right in any document. That indirection is not cosmetic (proved on
// this repository's React 19): a page framework puts its own value property
// ON the element, and its setter records every scripted write as the last
// value the framework has seen. A plain el.value assignment therefore makes
// the framework see "no change", the input event dispatched below is deduped
// away, the framework keeps its old state, and its next render writes the
// old text back over the cleared field. Calling the prototype's native
// setter bypasses the element-level wrapper, so the dispatched events report
// a real change. The two bubbled events are the SAME ones chromedp's
// setAttribute page function dispatches for a value write; the real
// keystrokes from SendKeys follow after.
//
// The read-back is taken AFTER both events, for exactly the reason the
// pre-round-2 shape was wrong: the page's own listeners run DURING those
// dispatches and can put the old value back (form validation, a controlled
// select with no empty option). Only what the field holds after them is the
// truth. For a select, "cleared" means NO option is selected (checked on
// selectedOptions, not on .value) — a selected empty-valued option also has
// an empty .value but is not "deselect everything".
const clearFieldValueJS = `(function(){
  var el = document.querySelector(%s);
  if (!el) { return {found: false, editable: false, locked: false, gone: false, cleared: false, value: ""}; }
  var tag = String(el.tagName).toUpperCase();
  var editable = !!el.isContentEditable;
  var inputType = tag === 'INPUT' && typeof el.type === 'string' ? String(el.type).toLowerCase() : '';
  var buttonish = inputType === 'button' || inputType === 'submit' || inputType === 'reset' ||
    inputType === 'image' || inputType === 'file' || inputType === 'hidden';
  if (!editable) {
    if (tag === 'TEXTAREA' || tag === 'SELECT') { editable = true; }
    else if (tag === 'INPUT' && inputType !== '' && !buttonish) { editable = true; }
  }
  if (!editable) {
    return {found: true, editable: false, locked: false, gone: false, cleared: false, value: ""};
  }
  var locked = !!(el.readOnly) || !!(el.disabled) || el.getAttribute('aria-disabled') === 'true';
  if (locked) {
    var kept = el.isContentEditable ? el.textContent : String(el.value);
    return {found: true, editable: true, locked: true, gone: false, cleared: false, value: kept};
  }
  if (tag === 'SELECT') {
    el.selectedIndex = -1;
  } else if (el.isContentEditable) {
    el.textContent = '';
  } else {
    var win = el.ownerDocument && el.ownerDocument.defaultView;
    var iface = null;
    if (win && tag === 'TEXTAREA') { iface = win.HTMLTextAreaElement; }
    else if (win) { iface = win.HTMLInputElement; }
    var desc = iface ? Object.getOwnPropertyDescriptor(iface.prototype, 'value') : null;
    if (desc && desc.set && iface.prototype.isPrototypeOf(el)) {
      desc.set.call(el, '');
    } else {
      el.value = '';
    }
  }
  el.dispatchEvent(new Event('input', {bubbles: true}));
  el.dispatchEvent(new Event('change', {bubbles: true}));
  var still = el.isConnected && document.querySelector(%s) === el;
  if (!still) {
    return {found: true, editable: true, locked: false, gone: true, cleared: false, value: ""};
  }
  var value;
  var cleared;
  if (tag === 'SELECT') {
    cleared = el.selectedOptions.length === 0;
    value = String(el.value);
  } else if (el.isContentEditable) {
    value = el.textContent;
    cleared = value === '';
  } else {
    value = String(el.value);
    cleared = value === '';
  }
  return {found: true, editable: true, locked: false, gone: false, cleared: cleared, value: value};
})()`

// clearTargetValue is browser_type's clear:true primitive (#2306).
//
// It keeps chromedp's own SetValue discipline at the Go layer: the script's
// read-back is compared against the value that was written, so a clear that
// did not land is an ERROR, never a silent success — exactly the check that
// turned the dropped empty string into a visible failure instead of a field
// quietly holding "undefined". Since the round-2 script re-reads the field
// AFTER its events, that check also catches a page that puts the old value
// back during its own listeners; and because the error fires here, the
// SendKeys that follows in the same Run never starts — the tool never types
// behind a restored old value.
func clearTargetValue(target string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var out clearTargetOutcome
		if err := chromedp.Evaluate(fmt.Sprintf(clearFieldValueJS, jsString(target), jsString(target)), &out).Do(ctx); err != nil {
			return err
		}
		if !out.Found {
			return fmt.Errorf("the resolved element is no longer in the page, so there is nothing to clear")
		}
		if !out.Editable {
			return fmt.Errorf("this element is not an editable field — browser_type with clear:true targets an input, a text area, a select or a contenteditable element")
		}
		if out.Locked {
			return fmt.Errorf("the field cannot be edited right now (it is read-only or disabled), so it was not cleared")
		}
		if out.Gone {
			return fmt.Errorf("the page removed or replaced the field while the clear ran — check the page and retry")
		}
		if !out.Cleared {
			return fmt.Errorf("the clear did not hold: the page put the old value back — the field now holds %q", out.Value)
		}
		return nil
	})
}

// refuseLockedTargetJS reads the field's lock state only — no writes, no
// events. The same three locks the clear's ladder checks (readOnly, disabled,
// aria-disabled). Disabled fields are already refused by the actionability
// gate, which knows nothing about readOnly.
const refuseLockedTargetJS = `(function(){
  var el = document.querySelector(%s);
  if (!el || !el.isConnected) { return {found: false, locked: false, value: ""}; }
  var locked = !!(el.readOnly) || !!(el.disabled) || el.getAttribute('aria-disabled') === 'true';
  return {found: true, locked: locked, value: el.isContentEditable ? el.textContent : String(el.value)};
})()`

// refuseLockedTarget refuses browser_type on a field the person cannot edit —
// read-only or disabled — in BOTH modes, before anything runs (recheck of
// 88b1beb8e, the G2 gap): with clear:true clearTargetValue's ladder refuses
// too, but with clear:false the keystrokes go nowhere and the call used to
// report success over a field nothing was typed into. Read-only and disabled
// are refused, never worked around — a person cannot edit them either.
func refuseLockedTarget(target string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var out struct {
			Found  bool   `json:"found"`
			Locked bool   `json:"locked"`
			Value  string `json:"value"`
		}
		if err := chromedp.Evaluate(fmt.Sprintf(refuseLockedTargetJS, jsString(target)), &out).Do(ctx); err != nil {
			return err
		}
		if !out.Found {
			return fmt.Errorf("the resolved element is no longer in the page, so there is nothing to type into")
		}
		if out.Locked {
			return fmt.Errorf("the field cannot be edited right now (it is read-only or disabled), so nothing was typed")
		}
		return nil
	})
}

// verifyClearHeldJS re-reads the field READ-ONLY after SendKeys' focus: no
// writes and no events — the clear's own input/change events already fired
// exactly once in clearFieldValueJS, and dispatching them again would notify
// the page twice for one clear. The node identity is re-proved the same way
// (the selector must still resolve to the connected node that was emptied);
// anything else is the page having replaced the field during the focus.
const verifyClearHeldJS = `(function(){
  var el = document.querySelector(%s);
  if (!el || !el.isConnected) { return {found: false, gone: true, cleared: false, value: ""}; }
  var still = document.querySelector(%s) === el;
  if (!still) { return {found: false, gone: true, cleared: false, value: ""}; }
  var value = el.isContentEditable ? el.textContent : String(el.value);
  var isSelect = String(el.tagName).toUpperCase() === 'SELECT';
  var cleared = isSelect ? el.selectedOptions.length === 0 : value === '';
  return {found: true, gone: false, cleared: cleared, value: value};
})()`

// verifyClearHeld is the second half of browser_type's clear:true sequence
// (recheck of 88b1beb8e, silent-failure F1). clearTargetValue already reads
// the field back after the clear's own input/change events — but the
// chromedp.SendKeys that follows FOCUSES the field, and focus runs the
// page's own code: an onfocus handler can put the old value back after that
// check has passed. This action therefore runs after that focus (the last
// thing in the sequence that focuses the field) and re-reads it read-only.
// A restored field is an ERROR naming it, and because the error fires here,
// the SendKeys of new text — when there is any — never starts: the tool
// never types behind focus-restored old text and never reports success over
// a field the page filled back in. For a select the same read applies the
// SELECT rule — nothing selected — and never the value rule: focus can
// re-select an option whose value is empty, and a select whose value is ""
// is not "cleared" (fix round 4, K1).
func verifyClearHeld(target string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var out clearTargetOutcome
		if err := chromedp.Evaluate(fmt.Sprintf(verifyClearHeldJS, jsString(target), jsString(target)), &out).Do(ctx); err != nil {
			return err
		}
		if !out.Found {
			return fmt.Errorf("the page removed or replaced the field while the clear ran — check the page and retry")
		}
		if !out.Cleared {
			return fmt.Errorf("the clear did not hold: the page put the old value back — the field now holds %q", out.Value)
		}
		return nil
	})
}

type TypeTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *TypeTool) Name() string                 { return "browser_type" }
func (t *TypeTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *TypeTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *TypeTool) Description() string {
	return "Type text into an input element matching a CSS selector. selector may also end in a " +
		"Playwright-style text pseudo — e.g. div:has-text(\"...\") or :text-is(\"...\") — to match by " +
		"visible text instead of CSS; note the `text` parameter here is the VALUE typed into the element, " +
		"not a way to locate it (unlike browser_click/browser_get_text/browser_wait, which accept a " +
		"separate `text` param to locate an element by its visible label). LIMITATION: a bare <input> or " +
		"<textarea> has no visible text of its own, so the text-pseudo route can never resolve TO one " +
		"directly — it can only match an element whose own rendered text contains the needle (e.g. a " +
		"label or button), which is not the input you want to type into. To target a form field, use a " +
		"CSS/attribute selector instead: input[name=...], input[placeholder*=...], input[type=...], or a " +
		"stable id/class. By default (clear=false) the typed text is APPENDED to whatever the field " +
		"already contains — this tool does NOT clear the field first, so re-typing into a field that " +
		"already holds a value doubles it up (e.g. typing \"alice@example.com\" into a field already " +
		"holding \"bob@example.com\" yields \"bob@example.comalice@example.com\"). Pass clear=true to " +
		"clear the field's existing value before typing — use this when correcting a mistake or " +
		"overwriting stale input. Keep the default clear=false when a human and this agent may share the " +
		"same browser session and you want to continue typing where they left off rather than erase it. " +
		"This tool does NOT press Enter or submit the form — click the submit button separately. The " +
		"result does not echo the field's resulting value; use browser_get_text to verify it when it " +
		"matters. " + roleNameLocatorHelp +
		"If a human is currently controlling the browser via the live view, this call defers " +
		"instead of typing — the result is {\"deferred\": true, \"reason\": ...} instead of a type " +
		"outcome; wait for them to release control and retry."
}

func (t *TypeTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector": map[string]any{
				"type":        "string",
				"description": "CSS selector of the input element, optionally ending in :has-text(\"...\") / :text-is(\"...\") to match by visible text",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "Text to type into the element (this is the value typed, not a locator)",
			},
			"clear": map[string]any{
				"type": "boolean",
				"description": "If true, clear the field's existing value before typing (replace mode). If " +
					"false (the default), the text is APPENDED to whatever the field already contains — this " +
					"preserves existing behavior and anything a human or another turn already typed into " +
					"the browser this workspace's agents share. Default: false.",
			},
		}),
		// `selector` is no longer the only way to name the field — role+name
		// works too — so only the value being typed is unconditionally
		// required. A call with neither locator is still rejected, by name,
		// in Execute.
		"required": []string{"text"},
	}
}

func (t *TypeTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	text, _ := args["text"].(string)
	clearField, _ := args["clear"].(bool)
	// textIsLocator is FALSE here: browser_type's `text` is the value typed
	// into the element, never a way to find it.
	loc, lerr := parseLocatorArgs("browser_type", args, false)
	if lerr != nil {
		return tools.ErrorResult(lerr.Error())
	}
	if loc.empty() {
		return tools.ErrorResult("browser_type: 'selector' parameter is required")
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()
	// Composition order is FIXED (spec §14.2 rule 1): ownership resolves the
	// scope, controlledResult decides whether a human outranks this call, and
	// only then is the write lease taken on the resolved (key, owner) pair.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	// FR-027, per action. Recorded AFTER both gates (a deferred call never
	// acted, so it is not an action) and BEFORE the CDP work (the trail must
	// keep the attempt even when the action panics, times out or is
	// cancelled). See recordBrowserAction's doc comment for the ordering
	// contract and targetHostForTool for how "target host" is derived.
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfActiveTab(mgr, sid))

	tabCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_type: %s", err))
	}

	tabCtx, timeoutCancel := context.WithTimeout(tabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	// browser_type has no separate "locate by visible text" PARAMETER (its
	// `text` arg is already the value to type) — the CSS/pseudo-selector
	// route and role+name are what it accepts. See the per-tool locator
	// matrix in target.go.
	displayTarget := displayLocator(loc)
	target, cleanup, rerr := resolveTarget(tabCtx, "browser_type", loc, mgr.PageTimeout())
	defer cleanup()
	if rerr != nil {
		return tools.ErrorResult(rerr.Error())
	}

	// The gate REPLACES the chromedp.WaitVisible that used to lead the
	// action list below. The clear-then-SendKeys sequence runs strictly
	// after it.
	if gerr := waitActionable(tabCtx, "browser_type", target, displayTarget, mgr.PageTimeout()); gerr != nil {
		return tools.ErrorResult(scrubMarkerFromError(gerr, target, displayTarget).Error())
	}

	// clearField (the "clear" arg) lets the caller choose between the
	// historical append-only behavior (default, preserves callers written
	// before this parameter existed — and lets a human and this agent
	// share a browser session without clobbering each other's typing) and
	// clearing the field's existing value first (opt-in). SetValue writes
	// the DOM `value` property directly to "" — it fires no input/change
	// event on its own, but the SendKeys call right after dispatches REAL
	// key events starting from that empty value, so frameworks that listen
	// for native input events (including React's synthetic-event system)
	// observe the same incremental typing they would from a human clearing
	// the field and retyping.
	var actions []chromedp.Action
	// A field the person cannot edit is refused in BOTH modes, before
	// anything runs (recheck of 88b1beb8e, the G2 gap): with clear:false the
	// keystrokes go nowhere and the call would report success over a field
	// nothing was typed into. With clear:true the clear's own ladder refuses
	// as well; this gate runs first so the refusal never depends on the flag.
	actions = append(actions, refuseLockedTarget(target))
	if clearField {
		// chromedp.SetValue(target, "") is the broken call being replaced —
		// see clearTargetValue for why it cannot be used on this chromedp.
		actions = append(actions, clearTargetValue(target))
		// The composition order is clear → focus → verify → (only then)
		// type. SendKeys("") dispatches zero key events but FOCUSES the
		// field, and focus is the last window the page gets: an onfocus
		// handler can put the old value back after the clear's own
		// post-event read-back has already passed (recheck of 88b1beb8e,
		// silent-failure F1). verifyClearHeld runs after that last focus —
		// before success on a clear-only call, and before any new text can
		// land behind restored old text. Focusing an already-focused field
		// fires no second focus event, so the real keys below run without
		// re-opening the window.
		actions = append(actions, chromedp.SendKeys(target, "", chromedp.ByQuery))
		actions = append(actions, verifyClearHeld(target))
		if text != "" {
			actions = append(actions, chromedp.SendKeys(target, text, chromedp.ByQuery))
		}
	} else {
		// SendKeys("") is a deliberate no-op-plus-focus on this chromedp (zero
		// key events dispatched); a clear:true call with an EMPTY text lands
		// in the branch above as clear-then-focus-then-verify, with the same
		// observable outcome TestTypeClear_E2E_ClearWithEmptyTextEmptiesOnly
		// pins — so a chromedp bump that changes SendKeys("") cannot sneak a
		// regression past it.
		actions = append(actions, chromedp.SendKeys(target, text, chromedp.ByQuery))
	}

	err = chromedp.Run(tabCtx, actions...)
	if err != nil {
		// FR-037, same window as browser_click's: an element that passed
		// the gate and then vanished must not come back as a bare timeout.
		if translated, ok := postGateErr(err, "browser_type", displayTarget); ok {
			return tools.ErrorResult(translated.Error())
		}
		// Explicitly NAME the locator in the outer message rather than
		// relying solely on scrubMarkerFromError finding an occurrence
		// inside err's own text — some chromedp failure modes (a bare
		// context-deadline timeout) don't embed the selector at all
		// (7-reviewer finding #6).
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_type", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(
			fmt.Sprintf("browser_type: element %q: %s", displayTarget, scrubMarkerFromError(err, target, displayTarget)),
		)
	}

	mgr.NoteActivation(sid, "typing")

	return jsonResult(map[string]any{"success": true, "cleared": clearField})
}

// --- browser_screenshot (US-5) ---

type ScreenshotTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit

	res ManagerResolver
	// agentHome is the agent's fixed home directory (ADR-046's
	// fspolicy.EffectiveFSPolicy agentHome argument). When the turn carries a
	// TurnWorkspaceDir (the agent is a member of that turn's Workspace),
	// EffectiveFSPolicy prefers that re-rooted directory instead — so a
	// screenshot taken during a Workspace turn lands in that turn's work/
	// dir, not the agent's own home.
	agentHome string
	// restrict maps to fspolicy.FSScopeConfined (true) / FSScopeUnrestricted
	// (false), mirroring every other path-taking tool's restrictToWorkspace
	// setting.
	restrict bool
}

func (t *ScreenshotTool) Name() string                 { return "browser_screenshot" }
func (t *ScreenshotTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *ScreenshotTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *ScreenshotTool) Description() string {
	return "Capture a screenshot of the CURRENT page as a JPEG image, and report its current URL and title. Use this to see what page is open — including a page the user navigated to themselves via the live browser panel (the tab is shared). Do not guess the URL from the visual content; read it from this tool's output. Captures the ENTIRE scrollable page (full page height), not just the visible viewport. The JPEG is also written to a file in your current working directory in addition to being returned inline." + deferredIsNotAnError
}

func (t *ScreenshotTool) Parameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}

var _ tools.AutoApproveClassifier = (*ScreenshotTool)(nil)

// screenshotFilename generates the JPEG's fixed, timestamp-based relative
// filename. browser_screenshot exposes no filename argument (see
// Parameters above — the schema takes no properties at all), so this is the
// ONLY value ever handed to ResolvePath for a write: nothing a caller
// supplies can steer the destination.
func screenshotFilename() string {
	return fmt.Sprintf("omnipus-screenshot-%d.jpg", time.Now().UnixMilli())
}

// AutoApproveVerdict implements ADR-092 D9 §3.5: browser_screenshot's
// founder verdict is RUNS-IF, gated on the §2 J2 workspace-path rule
// applied to the JPEG's write destination, through tools.AutoWorkspacePath
// — the shared classify-time preview (ResolveTurnFSPolicy, then resolution
// with no grant overlay) every RUNS-IF file tool uses, closing the handle
// without writing.
//
// args is unused: this tool takes no arguments a caller could steer the
// destination with (Parameters above has no properties), so the verdict
// depends only on the turn's own filesystem policy.
func (t *ScreenshotTool) AutoApproveVerdict(ctx context.Context, _ map[string]any) tools.AutoVerdict {
	pinned, ok, reason := tools.AutoWorkspacePath(
		ctx, t.agentHome, t.restrict, t.Name(), tools.FSOpWrite,
		screenshotFilename(), nil, fspolicy.PathGrantAccessWrite,
	)
	if !ok {
		return tools.AutoVerdict{Run: false, Class: tools.AutoVerdictClassAsks, Reason: reason}
	}
	return tools.AutoVerdict{
		Run:    true,
		Class:  tools.AutoVerdictClassRunsIfArgs,
		Reason: "screenshot destination resolves inside the workspace or a mount",
		Paths:  []tools.PinnedPath{pinned},
	}
}

// writeScreenshot resolves this call's destination through the same
// chokepoint every write in this tool uses (ADR-046 FR-003/FR-009/FR-034:
// ResolveTurnFSPolicy, then ResolvePath(FSOpWrite)) — an independent
// resolution from AutoApproveVerdict's, using whatever the workspace's
// mounts and the agent's home look like right NOW — then applies ADR-092
// D9 §5.3's write-time re-check (tools.RecheckAutoPin) before writing buf.
// The re-check is a no-op unless this call was pinned as Auto-approved; a
// call approved by a human or a policy allow is unaffected. Returns the
// saved file's real path, or a ToolResult explaining the refusal — nothing
// is written when it refuses.
func (t *ScreenshotTool) writeScreenshot(ctx context.Context, buf []byte) (string, *tools.ToolResult) {
	policy, err := tools.ResolveTurnFSPolicy(ctx, t.agentHome, t.restrict)
	if err != nil {
		return "", tools.PermissionDeniedResult(
			"browser_screenshot", err, fmt.Sprintf("failed to resolve filesystem policy: %s", err))
	}
	handle, err := tools.ResolvePath(ctx, policy, t.Name(), "", tools.FSOpWrite, screenshotFilename())
	if err != nil {
		return "", tools.PermissionDeniedResult("browser_screenshot", err, err.Error())
	}
	defer handle.Close()

	realPath, err := handle.RealPath()
	if err != nil {
		return "", tools.ErrorResult(fmt.Sprintf("browser_screenshot: failed to resolve destination path: %s", err))
	}
	if recheckErr := tools.RecheckAutoPin(ctx, t.Name(), policy, realPath, fspolicy.PathGrantAccessWrite); recheckErr != nil {
		return "", tools.PermissionDeniedResult("browser_screenshot", recheckErr, recheckErr.Error())
	}
	if err = handle.WriteFile(buf); err != nil {
		return "", tools.ErrorResult(fmt.Sprintf("browser_screenshot: failed to save: %s", err))
	}
	return realPath, nil
}

// waitForPageSettle polls document.readyState until it reports "complete"
// (up to 30 tries, 100ms apart), then sleeps 500ms more for client-side JS
// frameworks to finish painting. Best-effort readyState poll: any error
// during the poll is non-fatal — it stops the poll and lets the screenshot
// action that follows try anyway. Void on purpose: this poll has no failure
// mode worth reporting, so it returns nothing rather than an error whose
// only possible value is nil.
func waitForPageSettle(ctx context.Context) {
	for i := 0; i < 30; i++ {
		var state string
		if evalErr := chromedp.Evaluate(`document.readyState`, &state).Do(ctx); evalErr != nil {
			return
		}
		if state == "complete" {
			// Extra settle time for JS frameworks (React hydration, etc.)
			_ = chromedp.Sleep(500 * time.Millisecond).Do(ctx)
			return
		}
		_ = chromedp.Sleep(100 * time.Millisecond).Do(ctx)
	}
}

func (t *ScreenshotTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// ADR-085 D5/FR-033/FR-039: the capture gate MUST run BEFORE any of this
	// tool's three sinks (the JPEG write, the MediaStore entry, the
	// [file:...] tag) — never after. A deferred screenshot produces none of
	// them.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()

	tabCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_screenshot: %s", err))
	}

	tabCtx, timeoutCancel := context.WithTimeout(tabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	// Wait for the page to finish rendering before capturing.
	// chromedp.Navigate waits for DOMContentLoaded, but CSS/images may still
	// be loading. Poll until document.readyState is "complete", then wait an
	// additional 500ms for client-side JS frameworks to finish painting.
	var buf []byte
	var pageURL, pageTitle string
	err = chromedp.Run(
		tabCtx,
		chromedp.ActionFunc(func(ctx context.Context) error {
			waitForPageSettle(ctx)
			return nil
		}),
		chromedp.FullScreenshot(&buf, 90),
		// Capture the current URL + title so the model KNOWS where it is —
		// critical when the USER drove the shared tab somewhere via the live
		// panel (the agent otherwise has no way to read the location and was
		// observed guessing it from the visual content, e.g. reporting
		// "example.com" for the identical-looking example.org). Best-effort:
		// wrapped so a Location/Title failure never fails the screenshot.
		chromedp.ActionFunc(func(ctx context.Context) error {
			_ = chromedp.Location(&pageURL).Do(ctx)
			_ = chromedp.Title(&pageTitle).Do(ctx)
			return nil
		}),
	)
	if err != nil {
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_screenshot", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_screenshot: %s", err))
	}

	// Route the screenshot write through ResolvePath (ADR-046 mandatory
	// chokepoint, FR-003/FR-009/FR-034) instead of os.TempDir(), so it lands
	// in the turn's effective working directory (the per-turn Workspace
	// re-root when present, else the agent's own home's work/ dir) rather
	// than a process-wide shared temp directory no per-agent/per-turn
	// confinement ever covered. writeScreenshot's resolution is independent
	// of AutoApproveVerdict's own preview above (ADR-092 D9 §5.3): it
	// re-checks against the pin, if any, and the CURRENT state of the
	// world, and refuses — without writing — if the destination no longer
	// qualifies. path is the ONE documented exception to "never hand back a
	// bare string" (PathHandle.RealPath's doc comment) — used here solely
	// because ArtifactTags' [file:...] marker is an OS-boundary reference
	// consumed later by send_file/the media pipeline, not a
	// PathHandle-based read.
	path, failure := t.writeScreenshot(ctx, buf)
	if failure != nil {
		return failure
	}

	// FullScreenshot with quality>0 produces JPEG. Return as data URL so
	// normalizeToolResult can extract it, store via MediaStore, and deliver
	// inline as a media frame. The current-page header is PREPENDED as plain
	// text: normalizeToolResult strips the data: URL into the Media array but
	// KEEPS the surrounding text, so the model receives both the image and an
	// authoritative "you are on <url>" line (it must not infer the URL from
	// the pixels — see Description).
	dataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf)
	header := "Current page URL: " + strings.TrimSpace(pageURL)
	if title := strings.TrimSpace(pageTitle); title != "" {
		header += "\nPage title: " + title
	}
	return &tools.ToolResult{
		ForLLM:       header + "\n" + dataURL,
		ArtifactTags: []string{fmt.Sprintf("[file:%s]", path)},
	}
}

// --- browser_get_text (US-5) ---

type GetTextTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *GetTextTool) Name() string                 { return "browser_get_text" }
func (t *GetTextTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *GetTextTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *GetTextTool) Description() string {
	return "Read, extract, or scrape the visible inner text content of an element (or the whole page) — " +
		"this is how you read what's actually displayed on a page, not just its structure. Get the inner " +
		"text of an element. Provide `selector` as a standard CSS selector, OR a trailing Playwright-style " +
		"text pseudo — :has-text(\"...\") (substring) / :text-is(\"...\") (exact) — to " +
		"match by visible text. Alternatively (or additionally), pass `text` to target an element by its " +
		"visible label directly (case-insensitive substring match); when both are given, text is matched " +
		"only among elements inside selector. Provide selector OR text (or both). To read the entire " +
		"page's text, use a selector like \"body\" or \"html\". " + roleNameLocatorHelp +
		"Output is capped at 64,000 characters (truncated with a marker beyond that)." + deferredIsNotAnError
}

func (t *GetTextTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector": map[string]any{
				"type":        "string",
				"description": "CSS selector of the element, optionally ending in :has-text(\"...\") / :text-is(\"...\") to match by visible text",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "Match an element by its visible text (case-insensitive substring) instead of — or scoped within — selector",
			},
		}),
	}
}

func (t *GetTextTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	loc, lerr := parseLocatorArgs("browser_get_text", args, true)
	if lerr != nil {
		return tools.ErrorResult(lerr.Error())
	}
	if loc.empty() {
		return tools.ErrorResult("browser_get_text: 'selector' parameter is required")
	}

	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// ADR-085 D5/FR-033: gate before reading anything off a page a human may
	// be actively driving.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()

	// The tab's OWN long-living context, captured at the START of the call —
	// before the page deadline is layered on below. The diagnosis after a
	// failed wait derives its look, its dialog evidence and its answers from
	// THIS context: resolving the tab again after the wait would probe
	// whichever tab is active by then, and a mid-wait switch (a person or
	// another call changing tabs) would make the answer describe the wrong
	// tab (recheck of 88b1beb8e, code review N1). The turn context is passed
	// separately as the stop signal.
	startTabCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_get_text: %s", err))
	}

	tabCtx, timeoutCancel := context.WithTimeout(startTabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	// The ORIGINAL user-facing locator — never the internal marker selector
	// resolveTarget may produce — for error messages (7-reviewer finding #6).
	displayTarget := displayLocator(loc)

	// READ-ONLY tool: it resolves through the same seam as every other, but
	// it deliberately does NOT run the actionability gate. Reading the text
	// of an element that is disabled, or behind a cookie banner, is a
	// perfectly reasonable thing to want.
	target, cleanup, rerr := resolveTarget(tabCtx, "browser_get_text", loc, getTextWaitTimeout)
	defer cleanup()
	if rerr != nil {
		return tools.ErrorResult(rerr.Error())
	}

	// Wait for the node to exist with a SHORT, dedicated timeout — not the
	// full PageTimeout — and use WaitReady (DOM presence) rather than
	// WaitVisible (rendered/visible). A node like <title> is present but
	// never "visible"; WaitVisible would block for the full PageTimeout on
	// every such selector before failing. See getTextWaitTimeout's doc
	// comment for the observed 30s hang this fixes.
	waitCtx, waitCancel := context.WithTimeout(tabCtx, getTextWaitTimeout)
	err = chromedp.Run(waitCtx, chromedp.WaitReady(target, chromedp.ByQuery))
	waitCancel()
	if err != nil {
		// Explicitly NAME displayTarget — see ClickTool.Execute's identical
		// rationale (7-reviewer finding #6): some chromedp failure modes
		// (bare context-deadline timeouts) don't embed the selector in their
		// own error text, so scrubMarkerFromError alone can't guarantee the
		// locator appears in the message.
		// elementAwareTimeout (issue #1995): a deadline here usually means the
		// element never appeared — decide that from the page, not from the
		// stuck-tab guess. Awaits presence, not visibility.
		if routed, ok := elementAwareTimeout(mgr, sid, "browser_get_text", err, target, displayTarget, false, startTabCtx, ctx); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_get_text: element %q not found: %s",
			displayTarget, scrubMarkerFromError(err, target, displayTarget)))
	}

	var resultText string
	err = chromedp.Run(tabCtx, chromedp.Text(target, &resultText, chromedp.ByQuery))
	if err != nil {
		// elementAwareTimeout (issue #1995), same decision as the presence
		// wait above. Even if the page limit has expired by now, the
		// diagnosis derives its own look budget from the tab's context, so a
		// healthy tab still gets the honest answer instead of the stuck-tab
		// text.
		if routed, ok := elementAwareTimeout(mgr, sid, "browser_get_text", err, target, displayTarget, false, startTabCtx, ctx); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_get_text: element %q not found: %s",
			displayTarget, scrubMarkerFromError(err, target, displayTarget)))
	}

	resultText = capGetText(resultText)

	return jsonResult(map[string]any{"text": resultText})
}

// --- browser_wait (US-5) ---

type WaitTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *WaitTool) Name() string                 { return "browser_wait" }
func (t *WaitTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *WaitTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *WaitTool) Description() string {
	return "Wait for an element to become VISIBLE on the page (rendered, non-zero size, and not " +
		"display:none / visibility:hidden / opacity:0) — this is NOT a DOM-presence check. An element " +
		"that exists in the DOM but is never rendered visible (e.g. <title>, <meta>, <script>, or a " +
		"display:none field) can never satisfy this wait; use browser_get_text (which waits for DOM " +
		"presence, not visibility) for those instead. Provide `selector` as a standard CSS selector, OR a " +
		"trailing Playwright-style text pseudo — :has-text(\"...\") (substring) / :text-is(\"...\") " +
		"(exact) — to match by visible text. Alternatively (or additionally), pass `text` to wait for an " +
		"element with the given visible text directly (case-insensitive substring match); when both are " +
		"given, text is matched only among elements inside selector. Provide selector OR text (or both). " +
		roleNameLocatorHelp +
		"Waits up to 8 seconds by default; pass `timeout_ms` (100-60000) to use a different budget."
}

func (t *WaitTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector": map[string]any{
				"type":        "string",
				"description": "CSS selector to wait for, optionally ending in :has-text(\"...\") / :text-is(\"...\") to match by visible text",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "Wait for an element with this visible text (case-insensitive substring) instead of — or scoped within — selector",
			},
			"timeout_ms": map[string]any{
				"type":        "integer",
				"description": "How long to wait for the element to become visible, in milliseconds (100-60000). Default: 8000 (8 seconds).",
			},
		}),
	}
}

func (t *WaitTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	loc, lerr := parseLocatorArgs("browser_wait", args, true)
	if lerr != nil {
		return tools.ErrorResult(lerr.Error())
	}
	if loc.empty() {
		return tools.ErrorResult("browser_wait: 'selector' parameter is required")
	}

	// `timeout_ms` lets the caller extend the wait beyond the
	// previously-hardcoded 8s budget, which used to make "wait longer than
	// 8s" impossible — the whole reason this tool exists for slow-rendering
	// content. Defaults to getTextWaitTimeout (8s) when omitted, matching
	// prior behavior exactly for existing callers.
	waitTimeout := getTextWaitTimeout
	if raw, ok := args["timeout_ms"]; ok {
		ms, ok := raw.(float64)
		if !ok {
			return tools.ErrorResult("browser_wait: 'timeout_ms' must be a number")
		}
		if ms < 100 || ms > 60000 {
			return tools.ErrorResult("browser_wait: 'timeout_ms' must be between 100 and 60000")
		}
		waitTimeout = time.Duration(ms) * time.Millisecond
	}

	mgr, sid, failure := resolveTurnTabSet(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()

	// The tab's OWN long-living context, captured at the START of the call —
	// same contract as browser_get_text's: the diagnosis after a failed wait
	// answers THIS tab, never whichever tab is active by then (recheck of
	// 88b1beb8e, code review N1). The turn context is passed separately as
	// the stop signal.
	startTabCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_wait: %s", err))
	}

	tabCtx, timeoutCancel := context.WithTimeout(startTabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	// Used for the timeout error message below: prefer echoing the CSS
	// selector the caller gave; fall back to the text query when only `text`
	// was supplied, so the error always names what the agent was looking for
	// rather than an opaque internal marker selector (7-reviewer finding #6
	// — now the shared displayLocator helper, mirrored consistently across
	// click/type/get_text/wait, since this is where that pattern started).
	displayTarget := displayLocator(loc)

	// browser_wait's contract IS visibility, so its own WaitVisible below
	// stays: the actionability gate is for tools that ACT.
	target, cleanup, rerr := resolveTarget(tabCtx, "browser_wait", loc, waitTimeout)
	defer cleanup()
	if rerr != nil {
		return tools.ErrorResult(rerr.Error())
	}

	// Same fail-fast rationale as browser_get_text (see getTextWaitTimeout's
	// doc comment): a selector that never appears would otherwise block for
	// the full PageTimeout (commonly 30s) before failing. Bound the wait with
	// the same short, dedicated timeout (or the caller's timeout_ms override)
	// so a missing selector fails fast.
	//
	// NOTE: resolveActionSelector above already POLLS for up to waitTimeout
	// for a text-resolved target to appear — this
	// WaitVisible call is a second, short wait for the now-marked element to
	// additionally become visible, which is normally instantaneous since
	// resolveTextTarget only ever marks a visible element in the first place.
	waitCtx, waitCancel := context.WithTimeout(tabCtx, waitTimeout)
	err = chromedp.Run(waitCtx, chromedp.WaitVisible(target, chromedp.ByQuery))
	waitCancel()
	if err != nil {
		// elementAwareTimeout (issue #1995): this tool's deadline can mean
		// "never appeared" OR "exists but is hidden" — the page probe tells
		// those apart from the stuck-tab guess. browser_wait's contract IS
		// visibility, so the probe's answer is judged as a VISIBILITY await.
		if routed, ok := elementAwareTimeout(mgr, sid, "browser_wait", err, target, displayTarget, true, startTabCtx, ctx); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_wait: timeout waiting for %q: %s",
			displayTarget, scrubMarkerFromError(err, target, displayTarget)))
	}

	return jsonResult(map[string]any{"found": true})
}

// --- browser_evaluate (US-5) ---
// Which agents may call it is decided by TOOL POLICY (Jim holds the only
// agent-level grant; Mia and Ava resolve deny). Whether it runs AT ALL on this
// installation is decided by sandbox.browser_evaluate_enabled, which is now
// SEEDED TRUE (ADR D1.9b ruling 2).

// EvaluateTool executes arbitrary JavaScript in the browser page context.
// It is always registered in the tool catalog so the LLM always sees the tool —
// registration has never been conditional on any flag.
//
// The LIVE enforcement gate is executeEnabled (set at construction from
// cfg.Sandbox.BrowserEvaluateEnabled, which resolves nil -> false). It is the
// operator's runtime kill switch, distinct from the per-agent tool policy: a
// policy denial removes the tool from an agent's manifest entirely, while this
// gate refuses at execution with a message naming the setting.
//
// (#438, #70): a pkg/policy declarative mirror of this deny-by-default intent
// used to exist but was dead code (no live tool-dispatch caller) and was
// removed — the executeEnabled check below is what actually stops execution
// at runtime, and always was.
type EvaluateTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res            ManagerResolver
	executeEnabled bool
}

func (t *EvaluateTool) Name() string                 { return "browser_evaluate" }
func (t *EvaluateTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *EvaluateTool) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (t *EvaluateTool) Description() string {
	return "Execute JavaScript in the active tab's page context (run scripts, read/manipulate the DOM). " +
		"Enabled by default on a standard installation. An operator can still turn it off for the whole " +
		"installation by setting sandbox.browser_evaluate_enabled=false; if they have, this tool returns a " +
		"result whose error names that setting explicitly, which is how you tell an installation-wide " +
		"disable apart from your own tool policy denying you (a policy denial removes the tool from your " +
		"list entirely, so you would not be reading this). " +
		"The result's `result` field holds your expression's JSON-serialized value; a genuine JavaScript " +
		"null and a non-serializable value (a DOM node, function, or circular reference) BOTH come back as " +
		"result: null — the only way to tell them apart is a `note` field present ONLY on the " +
		"non-serializable case explaining why. If a human is currently controlling the browser via the " +
		"live view, this call defers instead of executing — the result is {\"deferred\": true, \"reason\": " +
		"...} instead of an evaluation outcome; wait for them to release control and retry."
}

func (t *EvaluateTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"js": map[string]any{"type": "string", "description": "JavaScript expression to evaluate"},
		},
		"required": []string{"js"},
	}
}

func (t *EvaluateTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	// Execution gate: operator must opt in via cfg.Sandbox.BrowserEvaluateEnabled.
	// This is the SOLE live gate (see the type doc above and #438).
	if !t.executeEnabled {
		return tools.ErrorResult(
			"browser_evaluate: disabled — set sandbox.browser_evaluate_enabled=true in config to enable",
		)
	}

	js, _ := args["js"].(string)
	if js == "" {
		return tools.ErrorResult("browser_evaluate: 'js' parameter is required")
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()
	// Composition order is FIXED (spec §14.2 rule 1): ownership resolves the
	// scope, controlledResult decides whether a human outranks this call, and
	// only then is the write lease taken on the resolved (key, owner) pair.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	// FR-027, per action. Recorded AFTER both gates (a deferred call never
	// acted, so it is not an action) and BEFORE the CDP work (the trail must
	// keep the attempt even when the action panics, times out or is
	// cancelled). See recordBrowserAction's doc comment for the ordering
	// contract and targetHostForTool for how "target host" is derived.
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfActiveTab(mgr, sid))

	tabCtx, err := mgr.Session(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_evaluate: %s", err))
	}

	tabCtx, timeoutCancel := context.WithTimeout(tabCtx, mgr.PageTimeout())
	defer timeoutCancel()

	var raw []byte
	err = chromedp.Run(tabCtx, chromedp.Evaluate(js, &raw))
	if err != nil {
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_evaluate", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_evaluate: %s", err))
	}

	return classifyEvalResult(raw)
}

// classifyEvalResult interprets the raw JSON bytes returned by the CDP Evaluate
// call (via chromedp.Evaluate with a *[]byte destination):
//
//   - nil raw: CDP returned no serializable value — the JS expression evaluated
//     to a non-serializable type (DOM node, function, circular object, etc.).
//     Returns a non-error result with result=null and an explanatory note so the
//     agent can distinguish this from an intentional JS null.
//   - raw == "null": genuine JavaScript null. Returns {"result": null} with no note.
//   - everything else: a valid JSON scalar, array, or object. Unmarshal and return
//     {"result": <value>} so the caller gets a typed Go value.
//
// This is factored out so unit tests can exercise the classification logic without
// a live Chromium binary.
func classifyEvalResult(raw []byte) *tools.ToolResult {
	if raw == nil {
		// CDP sent no serializable value — the expression produced a non-JSON type.
		return jsonResult(map[string]any{
			"result": nil,
			"note":   "value was not JSON-serializable (e.g. DOM node, function, or circular reference)",
		})
	}

	// Unmarshal the raw JSON so we pass a typed value through to the result map.
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		// Malformed JSON from CDP — treat as non-serializable.
		return jsonResult(map[string]any{
			"result": nil,
			"note":   "value was not JSON-serializable (e.g. DOM node, function, or circular reference)",
		})
	}

	return jsonResult(map[string]any{"result": v})
}

// controlledResult implements ADR-038 D6's cooperative turn-coordination,
// extended by ADR-085 (BROWSER-FR-010 through FR-024, FR-033, FR-061): when a
// human viewer currently holds interactive control of the browser's live
// view, or the tab set is otherwise stood down (an agent handover, or a
// stand-down latch left by a release that was not a fresh prompt — see
// pkg/tools/browser/live.go's LiveView.isStoodDownLocked), the agent's
// control-gated tools — every action verb (navigate/click/type/evaluate/…)
// AND, since ADR-085 D5, the three capture verbs (screenshot/get_text/
// snapshot) — defer instead of executing, returning a non-error, visible
// ToolResult so the LLM can see why nothing happened and tell the user to
// wait. `browser_wait`, `browser_list_tabs` and `browser_handle_dialog` stay
// permanently exempt (FR-034) and never call this function at all.
//
// Returns nil (no deferral) when neither of the two FR-020 checks below
// finds a stood-down tab set — the overwhelmingly common case, so this stays
// a cheap pair of map lookups on the hot path.
//
// FR-020's TWO-KEY coverage. A held wheel defers every call that resolves to
// the CONTROLLED tab set (the obvious case) AND every call reachable from the
// SAME ROOT CHAT the operator's panel is attached to, even when that call's
// own resolved tab set is a delegated child's own (FR-023) — closing the gap
// where a delegated agent, whose transcript session differs from its
// parent's, could keep driving while the operator holds the parent's wheel.
// The root-chat id comes from the tool-context key FR-021 threads through
// (tools.ToolRootChatSessionID), never through ManagerResolver. A turn with
// no root chat id (cron, heartbeat, a non-chat task) FAILS OPEN on this
// second check — it is skipped entirely, not treated as "no root chat, so
// nothing is controlled" would already say (FR-020's own documented
// intentional gap; a non-chat turn cannot be blocked by a chat it has no
// relationship to).
//
// LIMITATION (documented per ADR-038 D6, unchanged by ADR-085): this is
// cooperative, not preemptive. A tool call already in flight when a human
// takes control finishes normally — there is no mid-tool preemption in v1
// (BROWSER-FR-003).
//
// The deferral is a NON-ERROR result (IsError stays false — the deferral is
// not a tool failure, it's cooperative turn-coordination), carried on TWO
// channels for two different readers: the model-facing JSON body in ForLLM
// ({"deferred": true, "gate": "browser_control", "reason": "..."},
// BROWSER-FR-012) and the structural tools.ToolResult.Deferred field
// (BROWSER-FR-012a), which the turn engine's per-turn ledger
// (pkg/agent/browser_deferral.go, BROWSER-FR-013) reads with a nil check and
// never by parsing ForLLM's prose.
func controlledResult(
	ctx context.Context, mgr *BrowserManager, key BrowsingKey, owner TabOwner, toolName string, aud *browserAudit,
) *tools.ToolResult {
	// D-G (operator decision, 2026-09-11): while the wheel is held, an agent
	// with other browser work to do OPENS A NEW TAB rather than waiting.
	// browser_open_tab is therefore the one escape hatch out of this gate —
	// see controlGateEscapeHatchTools for the whole rationale, including what
	// the escape hatch does and does not buy while the lock stays per-tab-set.
	if controlGateEscapeHatchTools[toolName] {
		return nil
	}
	resolvedKey := sessionKey(key, owner)
	triggerKey := resolvedKey
	stood := mgr.Live().IsStoodDown(resolvedKey)
	rootChatID := tools.ToolRootChatSessionID(ctx)
	if !stood && rootChatID != "" {
		// FR-020's second check, scoped: PanelTabSetID composes with THIS
		// manager's own BrowsingKey, so the two checks are always on the
		// same browser and differ only in TabOwner (see this function's doc
		// comment).
		panelKey := mgr.PanelTabSetID(rootChatID)
		if panelKey != resolvedKey && mgr.Live().IsStoodDown(panelKey) {
			stood = true
			triggerKey = panelKey
		}
	}
	if !stood {
		return nil
	}

	reason := "a human is currently controlling this browser via the live view — " +
		"do not retry any browser action until control returns; the operator resumes " +
		"the agent's driving by sending a new message"
	body, err := json.Marshal(map[string]any{
		"deferred": true,
		"gate":     "browser_control",
		"reason":   reason,
	})
	if err != nil {
		// Should be unreachable for a static map of strings/bools, but never
		// silently drop the deferral signal if it somehow happens.
		body = []byte(fmt.Sprintf(`{"deferred":true,"gate":"browser_control","reason":%q}`, reason))
	}
	result := tools.NewToolResult(fmt.Sprintf("%s: %s", toolName, string(body)))
	result.Deferred = &tools.ToolDeferral{Gate: "browser_control", Reason: reason}

	if aud != nil {
		aud.recordControlDeferral(ctx, mgr, key, rootChatID, mgr.Live().StoodDownHolder(triggerKey), toolName)
	}
	return result
}

// controlGateEscapeHatchTools is D-G's carve-out: tool names that STILL call
// controlledResult (so the §14-rule-3 biconditional between the gated set and
// the write-class/audited set is untouched, and control_gate_membership_test.go
// keeps its oracle) but which the gate lets through unconditionally.
//
// WHY IT IS EXPRESSED HERE AND NOT BY DELETING THE CALL SITE. Three separate
// surfaces already tell the model, in prose, that a new tab is the way to keep
// working while the operator holds the wheel: browser_handover's tool
// description, its success message and its FR-052 refusal message (see
// tools_handover.go's D-G paragraph). Until this carve-out existed,
// browser_open_tab went through this gate like every other write verb and
// returned a DEFERRAL instead of a tab — the instruction the agent was given
// three times could not be followed. Keeping the call site and exempting by
// name puts the exemption in ONE readable place with its reason attached,
// rather than as the absence of a line in tabs.go that a future reader would
// have to notice was missing.
//
// WHAT THIS DOES AND DOES NOT BUY — read before extending it. D-G's own
// premise is that "the stand-down is therefore per-tab, not per-browser-
// session", and required the implementing wave to verify that and report if it
// is false. IT IS FALSE TODAY. The control lock and the FR-026a stand-down
// latch live on a LiveView, and a LiveView is keyed by sessionKey(BrowsingKey,
// TabOwner) — one per TAB SET, covering every tab in it (live.go's
// LiveViewRegistry doc comment; key.go's sessionKey). So:
//   - the agent CAN now obtain a new tab while the wheel is held, which is
//     what this carve-out delivers and what the three prompts promise;
//   - every subsequent action/capture verb on that new tab still resolves to
//     the SAME stood-down tab set and still defers, because the gate's first
//     check is on the tab set, not on the tab;
//   - and BrowserManager.OpenTab makes the new tab ACTIVE, so on a tab set the
//     operator is actually driving, the tab under them changes.
//
// Making the escape hatch complete requires moving the lock to per-tab
// granularity, which every action tool's "act on the active tab" resolution
// also depends on — an architectural change, not a gate edit. Do not paper
// over it by widening this map.
var controlGateEscapeHatchTools = map[string]bool{
	"browser_open_tab": true,
}

// ControlGatedToolNames returns every registered browser tool's name that
// this package's control gate covers — the ACTION ∪ CAPTURE union
// (BROWSER-FR-016a, FR-035) — derived from the SAME three rosters
// pkg/tools/browser/audit.go declares, never from a fourth hand-written
// list. pkg/agent/browser_deferral.go consumes this once, at construction,
// to build the short-circuit set FR-016 needs: after BROWSER-FR-014's N=3
// per-turn deferral bound is reached, every LATER control-gated call in the
// same turn must be refused by the ENGINE, before dispatch, without ever
// reaching this package again — and the engine can only decide that from the
// tool name alone, since short-circuiting here means this gate never runs.
//
// Returns the METADATA-scoped roster (BrowserBuiltinMetadata — 18 tools,
// 14 of them gated), not the registry-scoped one (17 tools, 13 gated): a
// name in it that the registry never actually registers (browser_upload_file
// held-but-unregistered) is harmless — the engine short-circuits on a name
// the model can never call — while a REGISTERED gated name missing from it
// is the drift control_gate_membership_test.go exists to catch.
//
// D-G: a name in controlGateEscapeHatchTools is EXCLUDED. The engine's FR-016
// short-circuit refuses a name in this set before dispatch once the per-turn
// deferral bound is reached — which would slam the escape hatch shut from the
// other side, on exactly the turn the agent most needs it (three deferrals is
// what a held wheel produces). The gate and the engine must agree about which
// names can defer, and neither can now defer browser_open_tab.
func ControlGatedToolNames() []string {
	names := make([]string, 0, len(writeClassBrowserTools)+len(captureBrowserTools))
	for name := range writeClassBrowserTools {
		if controlGateEscapeHatchTools[name] {
			continue
		}
		names = append(names, name)
	}
	for name := range captureBrowserTools {
		if controlGateEscapeHatchTools[name] {
			continue
		}
		names = append(names, name)
	}
	return names
}

// jsonResult marshals v to JSON and returns a SilentResult.
func jsonResult(v any) *tools.ToolResult {
	data, err := json.Marshal(v)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser: failed to marshal result: %s", err))
	}
	return tools.SilentResult(string(data))
}

// Compile-time interface checks
var (
	_ tools.Tool = (*NavigateTool)(nil)
	_ tools.Tool = (*ClickTool)(nil)
	_ tools.Tool = (*TypeTool)(nil)
	_ tools.Tool = (*ScreenshotTool)(nil)
	_ tools.Tool = (*GetTextTool)(nil)
	_ tools.Tool = (*WaitTool)(nil)
	_ tools.Tool = (*EvaluateTool)(nil)
)

// Ensure logger import is used
var _ = logger.WarnCF

// abandonTabAfterFailedLoad handles the security-critical error path shared by
// browser_navigate and browser_open_tab: a navigation that fails to COMPLETE
// must not leave the tab sitting on the target URL.
//
// The gap it closes (found 2026-08-13 by running the browser suite on macOS,
// where TestExecute_Navigate_PostRedirectSSRF reported "page load failed:
// context deadline exceeded" instead of a blocked-redirect error): both tools
// returned the load error immediately and navigated away ONLY on the
// post-redirect SSRF branch, which is reached only when the load SUCCEEDS. So
// a public URL that redirects to an internal address which merely responds
// SLOWLY produced: page-load timeout -> early error return -> tab still
// pointed at the internal page, with Chrome free to finish loading it after
// our deadline. The next browser_get_text/browser_screenshot on that tab then
// read the internal content -- an SSRF bypass triggered by timing alone, with
// the tool having reported an error. macOS surfaced it because link-local
// (169.254.0.0/16) connections hang there rather than failing fast, but the
// window is platform-independent: any slow-responding internal host does it.
//
// Recovery runs on a FRESH bounded context derived from sessionCtx, never the
// caller's tabCtx -- the usual cause of getting here is tabCtx's own deadline,
// and a dead context cannot navigate anything away.
//
// INDEPENDENT BUDGETS (review finding F8, 2026-08-13): the two recovery steps
// get one tabAbandonTimeout budget EACH, never a shared one. They shared a
// single recoveryCtx when this helper was first written, which meant the
// DIAGNOSTIC location read could consume the entire budget and leave nothing
// for the SECURITY-CRITICAL about:blank navigation -- so the tab stayed parked
// on the internal target in exactly the scenario this helper was written for
// (a wedged renderer that answers nothing inside the deadline). Neither
// original regression test caught it because the stalling fixture commits a
// partial document, so Location answers immediately there. The abandon
// navigation must run regardless of what the read before it did.
//
// The read still goes FIRST (it is what names a blocked redirect target, and
// about:blank would overwrite the answer), which costs the abandon up to
// tabAbandonTimeout of delay on a wedged tab -- bounded, and no tool call of
// this session's can read the tab in the meantime because this one is still
// in flight.
//
// Best-effort by design: the returned string is always an error message for
// the caller, and the tab is steered to about:blank whether or not the
// stranded-location read succeeds. When that read DOES succeed and the
// location is a URL the SSRF checker rejects, the message says so precisely
// instead of leaving the operator with a generic timeout. If the abandon
// navigation ITSELF fails the message says so too: at that point the tab may
// genuinely still hold the target's content, and the caller is the only one
// left who can decide not to read it.
func abandonTabAfterFailedLoad(
	ctx context.Context,
	mgr *BrowserManager,
	sessionCtx context.Context,
	toolName string,
	rawURL string,
	hops *redirectHopRecorder,
	loadErr error,
) string {
	// Budget 1 of 2 -- diagnostic only. Scoped and released here so that a
	// read which burns its whole budget cannot touch budget 2.
	readCtx, cancelRead := context.WithTimeout(sessionCtx, tabAbandonTimeout)
	var stranded string
	readErr := mgr.runAbandonCDP(readCtx, chromedp.Location(&stranded))
	cancelRead()
	if readErr != nil {
		logger.WarnCF("browser", "could not read the stranded location after a failed load", map[string]any{
			"tool":          toolName,
			"requested_url": rawURL,
			"error":         readErr.Error(),
		})
	}

	// Budget 2 of 2 -- the security-critical step, on its own fresh deadline.
	// Unconditional: even when the location is unreadable (or reads as the
	// pre-validated rawURL), a half-loaded page must not remain addressable
	// by the next tool call.
	navCtx, cancelNav := context.WithTimeout(sessionCtx, tabAbandonTimeout)
	defer cancelNav()
	abandonErr := mgr.runAbandonCDP(navCtx, chromedp.Navigate("about:blank"))
	if abandonErr != nil {
		// ERROR, not WARN: this is the one outcome in which the SSRF window
		// this whole helper closes is still open.
		logger.ErrorCF("browser", "could not steer the tab to about:blank after a failed load", map[string]any{
			"tool":          toolName,
			"requested_url": rawURL,
			"stranded_url":  stranded,
			"error":         abandonErr.Error(),
		})
	}

	// Appended to every message below when the abandon navigation did not
	// land, so the failure is visible to the agent reading the result and not
	// only in the operator's log.
	var stillParked string
	if abandonErr != nil {
		stillParked = fmt.Sprintf(
			" (WARNING: the tab could NOT be steered away from the page and may still hold its content: %s)",
			abandonErr,
		)
	}

	// Prefer the OBSERVED redirect chain over the stranded location. When a
	// redirect target merely HANGS, Chrome never commits the document, so
	// Location still reports the previous page and cannot name the target at
	// all -- exactly the macOS link-local case that exposed this path. The
	// hop recorder saw the URL when the request was issued.
	for _, hop := range hops.urls() {
		if hop == rawURL {
			continue
		}
		if verr := mgr.ValidateURL(ctx, hop); verr != nil {
			return fmt.Sprintf(
				"%s: redirect from %s landed on blocked URL: %s (the page also failed to load: %s)%s",
				toolName, rawURL, verr, loadErr, stillParked,
			)
		}
	}
	if stranded != "" && stranded != rawURL && stranded != "about:blank" {
		if verr := mgr.ValidateURL(ctx, stranded); verr != nil {
			return fmt.Sprintf(
				"%s: redirect from %s landed on blocked URL: %s (the page also failed to load: %s)%s",
				toolName, rawURL, verr, loadErr, stillParked,
			)
		}
	}
	return fmt.Sprintf("%s: page load failed: %s%s", toolName, loadErr, stillParked)
}

// runAbandonCDP executes one of abandonTabAfterFailedLoad's recovery round
// trips against ctx, which the caller has ALREADY bounded with that step's own
// budget (see abandonTabAfterFailedLoad's "independent budgets" note -- the
// bounding deliberately lives at the call site, one context per step, so no
// two steps can share a deadline).
//
// Routed through m.abandonCDPFn when set, purely so tests can drive the
// wedged-renderer case deterministically; see that field's doc comment.
func (m *BrowserManager) runAbandonCDP(ctx context.Context, actions ...chromedp.Action) error {
	if m == nil {
		return chromedp.Run(ctx, actions...)
	}
	m.mu.Lock()
	fn := m.abandonCDPFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, actions...)
	}
	return chromedp.Run(ctx, actions...)
}

// redirectHopRecorder collects the URLs a navigation actually requested,
// including every redirect hop, as reported by the Network domain.
//
// Why it exists (2026-08-13): the post-redirect SSRF check reads
// chromedp.Location() AFTER the load, which only names the target when Chrome
// COMMITS a document there. A target that hangs (macOS treats link-local
// 169.254.0.0/16 that way, and any slow internal host does it everywhere)
// never commits, so the operator got "page load failed: context deadline
// exceeded" with no hint that an SSRF-relevant redirect was involved. The
// request-time record survives that.
//
// Safe to use even when the Network domain was never enabled: the listener
// simply never fires and urls() returns nil, leaving the pre-existing
// Location-based check as the only signal (the behaviour before this type).
type redirectHopRecorder struct {
	mu   sync.Mutex
	seen []string
}

// watchRedirectHops registers a hop recorder for the lifetime of tabCtx.
// chromedp.ListenTarget's registration is scoped to the context it is given,
// so a per-navigation context (as both callers use) unregisters on its own.
func watchRedirectHops(tabCtx context.Context) *redirectHopRecorder {
	r := &redirectHopRecorder{}
	chromedp.ListenTarget(tabCtx, func(ev any) {
		e, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || e.Type != network.ResourceTypeDocument {
			return
		}
		r.mu.Lock()
		r.seen = append(r.seen, e.Request.URL)
		r.mu.Unlock()
	})
	return r
}

func (r *redirectHopRecorder) urls() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen...)
}
