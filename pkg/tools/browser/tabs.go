// Omnipus — Browser tab-management tools (ADR-041 D3)
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- browser_list_tabs (ADR-041 D3) ---

// ListTabsTool reports the current tab set of this workspace's browser.
// Read-only: it neither takes the write lease nor waits for a person.
type ListTabsTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *ListTabsTool) Name() string                 { return "browser_list_tabs" }
func (t *ListTabsTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *ListTabsTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *ListTabsTool) Parameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}

func (t *ListTabsTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	// TWO questions, and this tool used to answer neither honestly.
	//
	// (1) WHAT IS THERE? `ListTabs` returned the identical empty-list, no-error
	//     shape for "no browsing context here at all" and for "a live context
	//     showing no tabs", so a cold browser was indistinguishable from a
	//     running one with nothing open — and the model was told "no tabs" in a
	//     case where the truthful answer was "I cannot see a browser here".
	//     FR-013 replaces that with the closed three-value TabState.
	//
	// (2) WHOSE ARE THEY? A browser holds one tab set per chat session that has
	//     browsed, plus the operator's own workspace-owned set. Reporting them
	//     merged, or reporting one and calling it "the tabs", is the ownership
	//     confusion ADR-075 §1.1 exists to fix. FR-080 requires the payload to
	//     say which is which, so the answer names ownership rather than leaving
	//     the model to infer it.
	//
	// browser_switch_tab and browser_close_tab both tell the model to "call
	// browser_list_tabs first", making this the model's likely FIRST call, so
	// it is the one place both answers have to be unambiguous.
	mgr, key, home, owner, _, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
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
	// The LISTING is always of the turn's OWN set plus the operator's, never of
	// whichever set the turn happens to be driving right now. A turn that has
	// taken the operator's tabs over must still be able to see — and switch
	// back to — its own; reporting only the focused set would make its own
	// tabs unreachable and hide them entirely.
	sid := sessionKey(key, home)
	state, tabs, _, err := mgr.ListTabsState(sid)
	if err != nil {
		// FR-013: "every other browser tool" is not scoped to tools.go — a
		// wedged tab times these out too.
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_list_tabs", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_list_tabs: %s", err))
	}
	out := map[string]any{
		"state": string(state),
		"tabs":  tabsToWire(mgr.markChatTab(ctx, sid, tabs)),
		// Retained beside `state` rather than replaced by it: it is an
		// already-shipped key with consumers, and it stays exactly true —
		// `browser_started` is false precisely when `state` is "no_context".
		// `state` is the field to read; this one is the compatible shorthand.
		"browser_started": state != TabStateNoContext,
	}
	// `focused_tab_set` answers the question every OTHER browser tool's result
	// now depends on: which of the two sets does my next browser_click,
	// browser_type or browser_navigate act on? It is a description of where
	// this chat's cursor is, not a claim that anything was acquired — the
	// operator's tabs stay workspace-owned whoever is driving them (FR-070).
	out["focused_tab_set"] = tabSetLabel(owner)
	if home.IsWorkspace() {
		// This turn IS the operator's own, so `tabs` already is that set.
		// Reporting it twice under two names would invent a second tab set
		// that does not exist.
		out["tabs_owner"] = "workspace_operator"
		out["tab_ownership"] = "'tabs' are the tabs the operator opened on this workspace; " +
			"every agent on this workspace can see and drive them."
	} else {
		out["tabs_owner"] = "this_chat_session"
		wsState, wsTabs, _, wsErr := mgr.ListTabsState(sessionKey(key, TabOwnerWorkspace()))
		if wsErr != nil {
			return tools.ErrorResult(fmt.Sprintf("browser_list_tabs: %s", wsErr))
		}
		out["operator_tabs"] = tabsToWire(mgr.markChatTab(ctx, sessionKey(key, TabOwnerWorkspace()), wsTabs))
		out["operator_tabs_state"] = string(wsState)
		out["tab_ownership"] = "'tabs' are THIS chat's own tabs — whichever agent the chat is " +
			"currently on sees the same set, and no other chat sees them. 'operator_tabs' are the " +
			"tabs the operator opened on this workspace, which every agent on it can see AND drive. " +
			"Pass the id shown here straight to browser_switch_tab or browser_close_tab. After switching to one of the operator's " +
			"tabs, your following browser_* calls use that group until you switch back to one of your " +
			"own. It does not stop the operator using it."
	}
	return jsonResult(out)
}

// --- browser_switch_tab (ADR-041 D3) ---

// SwitchTabTool makes another tab active: it changes what the live view shows and
// what the following calls act on.
type SwitchTabTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *SwitchTabTool) Name() string                 { return "browser_switch_tab" }
func (t *SwitchTabTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *SwitchTabTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *SwitchTabTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tab_id": map[string]any{
				"type":        "string",
				"description": "Tab id from browser_list_tabs.",
			},
		},
		"required": []string{"tab_id"},
	}
}

func (t *SwitchTabTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	tabID, _ := args["tab_id"].(string)
	if tabID == "" {
		return tools.ErrorResult("browser_switch_tab: 'tab_id' parameter is required")
	}
	mgr, key, home, _, _, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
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
	// §14.2 rule 1 step 1 — OWNERSHIP FIRST, and for this tool ownership is
	// what the id says it is. `tab_id` names a tab of those that browser_list_tabs
	// shows, this chat's own AND the operator's workspace-owned ones; resolving it here
	// is how an agent acquires the operator's tab, by naming it (FR-070, implicit
	// acquisition). The resolved owner is then what the lease below is taken on.
	owner, wanted, sid, err := resolveTab(mgr, key, home, tabID)
	if err != nil {
		return tabCallError(t.Name(), err)
	}
	// Ownership resolves the scope first; the write lease is then taken on the
	// resolved (key, owner) pair (spec §14.2 rule 1).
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
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfTab(mgr, wanted))

	chosen := time.Now() // before the switch: what a person puts in front after it is news
	tab, err := mgr.switchTab(ctx, sid, wanted)
	if err != nil {
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_switch_tab", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tabCallError(t.Name(), err)
	}
	// The switch SUCCEEDED, so this turn is now driving that set — which is
	// what browser_switch_tab's description has always promised ("subsequent
	// browser_* tool calls follow the newly-active tab") and what makes
	// "take over the operator's browsing" hold past this one call. Recorded
	// after the action, never before: acquisition is by acting, so a call that
	// failed acquired nothing.
	mgr.focusTabSet(home, owner)
	mgr.personInputOf(sid).seen.Store(agentInChat(ctx), lastLook{wanted.ctx, chosen.UnixNano()})
	if call, ok := ctx.Value(currentCallKey{}).(*browserCall); ok {
		call.switchedSet = sid
	}
	return jsonResult(map[string]any{
		"success": true,
		"tab_id":  tab.ID,
		"tab_set": tabSetLabel(owner),
		"title":   tab.Title,
		"url":     tab.URL,
	})
}

// --- browser_close_tab (ADR-041 D3) ---

// CloseTabTool closes a tab.
type CloseTabTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *CloseTabTool) Name() string                 { return "browser_close_tab" }
func (t *CloseTabTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *CloseTabTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *CloseTabTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tab_id": map[string]any{
				"type":        "string",
				"description": "Tab id from browser_list_tabs.",
			},
		},
		"required": []string{"tab_id"},
	}
}

func (t *CloseTabTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	tabID, _ := args["tab_id"].(string)
	if tabID == "" {
		return tools.ErrorResult("browser_close_tab: 'tab_id' parameter is required")
	}
	mgr, key, home, _, _, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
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
	// §14.2 rule 1 step 1 — ownership first, resolved from the id, exactly
	// as browser_switch_tab does. Closing the operator's tab IS acting on it
	// (§12 A25 as resolved by D1.9c), so it acquires implicitly and takes the
	// lease of the same resolved owner.
	owner, wanted, sid, err := resolveTab(mgr, key, home, tabID)
	if err != nil {
		return tabCallError(t.Name(), err)
	}
	// Ownership resolves the scope first; the write lease is then taken on the
	// resolved (key, owner) pair (spec §14.2 rule 1).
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
	t.recordBrowserAction(ctx, key, owner, t.Name(), hostOfTab(mgr, wanted))

	tabs, err := mgr.closeForChat(ctx, sid, wanted)
	if err != nil {
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_close_tab", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tabCallError(t.Name(), err)
	}
	result := map[string]any{"tabs": tabsToWire(mgr.markChatTab(ctx, sid, tabs)), "tab_set": tabSetLabel(owner)}
	if next, noTab := mgr.chatTab(ctx, sid); noTab == nil {
		result["active_tab_id"] = next.publicID()
	}
	return jsonResult(result)
}

// --- browser_open_tab ---

// OpenTabTool opens a brand-new tab in this workspace's browser (via the
// existing BrowserManager.OpenTab — the same primitive the human "+" button
// drives over the WS, pkg/gateway/browser_ws.go), optionally navigates it to
// a URL, and makes it the active tab. Before this tool existed, the agent's
// ONLY way to end up with a second tab was clicking a target="_blank" link
// (ADR-041 D2 adoption) — there was no way to deliberately OPEN one, e.g. to
// check a second source without losing the current page.
type OpenTabTool struct {
	tools.BaseTool
	// browserAudit is FR-027's audit sink, populated by the tool registry
	// through the auditLoggerAware contract (pkg/tools/registry.go) — no
	// RegisterTools parameter, no caller change. See audit.go.
	browserAudit
	res ManagerResolver
}

func (t *OpenTabTool) Name() string                 { return "browser_open_tab" }
func (t *OpenTabTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *OpenTabTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *OpenTabTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"url": map[string]any{
				"type":        "string",
				"description": "Address to open in the new tab (checked like browser_navigate).",
			},
		},
	}
}

func (t *OpenTabTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	rawURL, _ := args["url"].(string)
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
	if rawURL != "" {
		if refusal := mgr.addressRefusal(ctx, t.Name(), rawURL); refusal != "" {
			return tools.ErrorResult(refusal)
		}
	}
	// Ownership resolves the scope first; the write lease is then taken on the
	// resolved (key, owner) pair (spec §14.2 rule 1).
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

	// ADR-075 D1.5a/FR-059: there is no tab budget to reserve any more. Every
	// counter is deleted; the only limit is live memory, and it is enforced one
	// level down inside OpenTab (FR-060) so a refusal names memory rather than
	// a cap an operator would go looking for and not find.
	before, stayed, began := mgr.tabsBeforeOpening(sid), mgr.lastLookIn(ctx, sid), time.Now()
	tab, err := mgr.openTab(ctx, sid)
	if err != nil {
		if routed, ok := dialogAwareTimeout(mgr, sid, "browser_open_tab", err); ok {
			return tools.ErrorResult(routed.Error())
		}
		return tools.ErrorResult(fmt.Sprintf("browser_open_tab: %s", err))
	}

	if rawURL == "" {
		return jsonResult(map[string]any{
			"success": true,
			"tab_id":  tab.ID,
			"tab_set": tabSetLabel(owner),
			"title":   tab.Title,
			"url":     tab.URL,
		})
	}

	// The address is loaded in the tab that was opened, also when a person has
	// chosen another one since. This mirrors NavigateTool.Execute's own
	// navigate-then-verify-redirect flow (tools.go) so a provided url gets
	// the SAME two-stage SSRF gate (initial + post-redirect), not a weaker
	// one-off check.
	sessionCtx := tab.entry.ctx
	tabCtx, timeoutCancel := context.WithTimeout(sessionCtx, mgr.PageTimeout())
	defer timeoutCancel()
	defer context.AfterFunc(ctx, timeoutCancel)() // a Stop doesn't wait for a slow page

	hops := watchRedirectHops(tabCtx)

	dialog, stopWatch := watchForDialog(tabCall{tab: sessionCtx, call: tabCtx})
	defer stopWatch()
	loadCtx := dialog.until(tabCtx)

	var title, finalURL string
	err = runTab(loadCtx, tabStep(chromedp.Navigate(rawURL)), tabRead(chromedp.Title(), &title))
	loaded := err == nil
	if loaded {
		finalURL, err = chromedp.Run(loadCtx, chromedp.Location())
	}
	if dialog.opened() != nil {
		// The page asked for is there. It answers and goes on loading only when
		// somebody has answered the dialog.
		var shown openedPage
		loaded = true
		shown, err = pageInHistory(tabCtx, hops)
		title, finalURL = shown.Title, shown.URL
	}
	if err != nil && loaded {
		logger.WarnCF("browser", "browser_open_tab: could not read the address of the opened page", map[string]any{
			"requested_url": rawURL,
			"error":         err.Error(),
		})
		if mgr.closeOpenedTab(sessionCtx, sid, before) {
			mgr.personInputOf(sid).seen.Store(agentInChat(ctx), stayed)
			return tools.ErrorResult(
				"browser_open_tab: the address of the opened page could not be read, so the new tab was closed. You can try again.",
			)
		}
	}
	if err != nil && sessionCtx.Err() != nil {
		return tools.ErrorResult("browser_open_tab: the new tab was closed before its page was loaded")
	}
	if err != nil {
		// SECURITY: same gap as NavigateTool -- a failed load must not leave
		// the NEW tab parked on the target (see abandonTabAfterFailedLoad).
		return tools.ErrorResult(abandonTabAfterFailedLoad(
			ctx, mgr, sessionCtx, "browser_open_tab", rawURL, hops, err,
		))
	}

	// Post-redirect SSRF check (mirrors NavigateTool.Execute): Chrome's
	// networking stack follows redirects internally, so a public URL could
	// redirect to a private IP (e.g. 169.254.169.254). Validate the final
	// URL and steer the new tab to about:blank if it lands somewhere blocked.
	if finalURL != rawURL {
		if refusal := mgr.addressRefusal(ctx, t.Name(), finalURL); refusal != "" {
			// On its own time: a Stop must not leave the tab there.
			leaveCtx, cancelLeave := context.WithTimeout(sessionCtx, tabAbandonTimeout)
			defer cancelLeave()
			_ = chromedp.Do(leaveCtx, chromedp.Navigate("about:blank"))
			return tools.ErrorResult(refusal)
		}
	}

	// Loading takes time, and a person can close or choose a tab meanwhile.
	open, active := mgr.openNow(ctx, sid, tab.entry)
	if !open {
		return tools.ErrorResult("browser_open_tab: the page was loaded, but the new tab was closed since. " +
			"browser_list_tabs shows the open tabs")
	}
	openedAddress(ctx, sessionCtx, began)
	result := map[string]any{
		"success": true,
		"tab_id":  tab.ID,
		"tab_set": tabSetLabel(owner),
		"title":   title,
		"url":     finalURL,
	}
	if active != tab.ID {
		result["active_tab_id"] = active
	}
	if finalURL != rawURL {
		result["redirected_from"] = rawURL
	}
	if opened := dialog.opened(); opened != nil {
		result["dialog"] = openedDialogNote(opened)
	}
	return jsonResult(result)
}

// tabsToWire is how an agent sees a list of tabs. The id is the one that the panel has
// too, and it stays with the tab for as long as that is open.
func tabsToWire(tabs []Tab) []map[string]any {
	out := make([]map[string]any, len(tabs))
	for i, tab := range tabs {
		out[i] = map[string]any{"id": tab.ID, "title": tab.Title, "url": tab.URL, "active": tab.Active}
	}
	return out
}

// tabGoneText answers a call that names a tab which is no longer open.
const tabGoneText = "That tab is no longer open. List the tabs again."

// tabCallError is the message for a call that names a tab.
func tabCallError(tool string, err error) *tools.ToolResult {
	if errors.Is(err, ErrTabNotOpen) {
		return tools.ErrorResult(tool + ": " + tabGoneText)
	}
	return tools.ErrorResult(fmt.Sprintf("%s: %s", tool, err))
}

// resolveTab finds the tab with this id in the tabs of the turn and in the person's,
// and says whose set it is in. This is where an agent acquires a tab of the person: by
// naming it. There is no verb, no parameter and no ownership change (FR-070).
func resolveTab(
	mgr *BrowserManager, key BrowsingKey, home TabOwner, tabID string,
) (owner TabOwner, tab *tabEntry, sid string, err error) {
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	for _, set := range []TabOwner{home, TabOwnerWorkspace()} {
		sid = sessionKey(key, set)
		if se, index, findErr := mgr.lookupTabIDLocked(sid, tabID); findErr == nil {
			return set, se.tabs[index], sid, nil
		}
	}
	return TabOwner{}, nil, "", ErrTabNotOpen
}

// tabSetLabel is the model-facing name of a tab set. It is descriptive of WHICH
// SET a call acted on, and is deliberately not a report that anything was
// acquired or transferred — there is no such state to report (FR-070). It
// exists because a call that quietly lands on a different tab than the agent
// meant and answers a bare {"success": true} is the silent-wrong-action class
// this project treats as its worst failure.
func tabSetLabel(owner TabOwner) string {
	if owner.IsWorkspace() {
		return "workspace_operator"
	}
	return "this_chat_session"
}

// Compile-time interface checks
var (
	_ tools.Tool = (*ListTabsTool)(nil)
	_ tools.Tool = (*SwitchTabTool)(nil)
	_ tools.Tool = (*CloseTabTool)(nil)
	_ tools.Tool = (*OpenTabTool)(nil)
)
