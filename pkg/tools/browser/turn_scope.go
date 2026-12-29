package browser

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// resolveTurn is the one line every browser tool's Execute starts with. It
// returns the manager, the turn's OWN tab set (`home`), the tab set this call
// actually addresses (`owner`) and that pair rendered as the manager-level
// session key (FR-002b/FR-080), plus a ready-made error result when the turn
// has no browser or no tabs of its own.
//
// **`home` and `owner` are two different questions and both have to be
// answered here.** `home` is a property of the TURN — the chat session's own
// tab set, which is all the ManagerResolver knows about. `owner` is a property
// of the CALL: a session that has taken over the operator's workspace-owned
// tabs (by acting on one, FR-070) addresses THOSE until it switches back.
// Resolving `owner` on this one path is what makes the take-over hold for
// every tool rather than for whichever tool remembered to ask.
//
// The gap this closes was total: before it, `owner` was always
// TabOwnerSession(...), so (a) no production path could reach the operator's
// tabs at all, while browser_list_tabs listed them as drivable, and (b) the
// human-control lock — which the live panel takes on
// sessionKey(key, TabOwnerWorkspace()) — was asked about a string that can
// never equal it, so it answered "nobody is driving" every single time.
//
// The error is RETURNED, never swallowed into a shared browser or the
// operator's tab set (FR-008, FR-080) — that swallowing is the whole defect
// ADR-075 exists to fix.
func resolveTurn(
	ctx context.Context, res ManagerResolver, ba *browserAudit, toolName string,
) (mgr *BrowserManager, key BrowsingKey, home, owner TabOwner, sid string, failure *tools.ToolResult) {
	scope, failure := resolveTurnScope(ctx, res, ba, toolName)
	return scope.mgr, scope.key, scope.home, scope.owner, scope.sid, failure
}

// turnScope is the whole answer to "what is this call addressing?", in one
// value: the browser, which browser it is, the turn's own tab set, the set this
// call acts on, and that pair rendered as the manager-level session key.
//
// Callers that need only some of it take the fields they use, instead of a row of
// blank identifiers.
type turnScope struct {
	mgr   *BrowserManager
	key   BrowsingKey
	home  TabOwner
	owner TabOwner
	sid   string
	files fileAccess
	res   ManagerResolver
}

// resolveTurnScope is the resolution itself; resolveTurn is a view on it.
func resolveTurnScope(
	ctx context.Context, res ManagerResolver, ba *browserAudit, toolName string,
) (turnScope, *tools.ToolResult) {
	if res == nil {
		return turnScope{},
			tools.ErrorResult(toolName + ": browser tools are not wired to a browser resolver")
	}
	mgr, key, home, err := res.ManagerFor(ctx)
	if err != nil {
		return turnScope{}, tools.ErrorResult(toolName + ": " + err.Error())
	}
	if mgr == nil {
		return turnScope{}, tools.ErrorResult(toolName + ": " + ErrNoBrowsingContext.Error())
	}
	owner, failure := callTabSet(ctx, mgr, key, home, toolName)
	if failure != nil {
		return turnScope{}, failure
	}
	// FR-027's instance-creation event. Emitted here, on the ONE path every
	// browser tool starts with, so that a browser first touched by a read-only
	// call is still recorded as having come into existence — the alternative
	// records nothing at all for a workspace whose first browser tool was
	// browser_screenshot. It latches once per manager (markInstanceAudited),
	// so this is a single atomic CAS on the hot path after the first call.
	//
	// It does NOT substitute for the per-call event: D2.11 rejects first-use
	// auditing as an account of what an agent DID, and the two events answer
	// different questions.
	if ba != nil {
		ba.noteBrowserInstance(ctx, mgr, key)
	}
	scope := turnScope{mgr: mgr, key: key, home: home, owner: owner, sid: sessionKey(key, owner), res: res}
	if ba != nil {
		scope.files = ba.files
	}
	mgr.Live().waitForWheelNews(ctx, scope.sid, toolName)
	rememberCallScope(ctx, scope)
	return scope, nil
}

// callTabSet picks the tab set one call acts on. A call that will open the first
// tab of its set marks that set, or waits for the shared tab when that one is
// being opened. A call that opens no tab, or that is refused because a person
// drives, does neither.
func callTabSet(
	ctx context.Context, mgr *BrowserManager, key BrowsingKey, home TabOwner, toolName string,
) (TabOwner, *tools.ToolResult) {
	owner, failure := pickTabSet(ctx, mgr, key, home, toolName)
	if failure != nil || owner.IsTurn() || !opensFirstTab(ctx, toolName) {
		return owner, failure
	}
	if _, held := heldTabSet(ctx, mgr, key, owner); held {
		return owner, nil
	}
	owner, release, err := mgr.claimFocusedTabSet(ctx, home)
	if err != nil {
		return TabOwner{}, tools.ErrorResult(toolName + ": " + err.Error())
	}
	// A person may have taken the wheel during the wait.
	if _, held := heldTabSet(ctx, mgr, key, owner); held {
		release()
		return pickTabSet(ctx, mgr, key, home, toolName)
	}
	atCallEnd(ctx, release)
	return owner, nil
}

// pickTabSet is the choice itself. It is worked out anew for every
// call, because a person can take the browser or give it back at any moment:
//
//   - nobody drives: the turn's normal set (focusedTabSet), unless the agent
//     switched to one of its own extra tabs after getting the browser back;
//   - a person drives: the turn's own extra tabs, if it has any. browser_open_tab
//     opens the first one. Every other call stays on the normal set, where
//     controlledResult refuses it.
func pickTabSet(
	ctx context.Context, mgr *BrowserManager, key BrowsingKey, home TabOwner, toolName string,
) (TabOwner, *tools.ToolResult) {
	normal := mgr.focusedTabSet(home)
	_, held := heldTabSet(ctx, mgr, key, normal)
	opensTab := toolName == openTabToolName
	own, err := TabOwnerTurn(tools.ToolTurnID(ctx))
	if err != nil {
		if held && opensTab {
			return TabOwner{}, tools.ErrorResult(toolName + ": " + err.Error())
		}
		return normal, nil
	}
	if held {
		// Once the browser is given back, the next call acts in the normal tabs.
		mgr.useOwnTabs(own, false)
	}
	inOwn := held || mgr.ownTabsInUse(own)
	address, dropped, left := mgr.dropClosedTabs(ctx, sessionKey(key, own))
	if dropped && (inOwn || tabIndexTools[toolName]) && !opensTab && toolName != listTabsToolName {
		return TabOwner{}, tools.ErrorResult(ownTabGoneMessage(toolName, address))
	}
	switch {
	case opensTab && held:
		return own, nil
	case opensTab, !inOwn, left == 0:
		return normal, nil
	}
	return own, nil
}

const (
	openTabToolName  = "browser_open_tab"
	listTabsToolName = "browser_list_tabs"
)

// tabIndexTools take a number from browser_list_tabs. When a listed tab is gone,
// the numbers after it have moved.
var tabIndexTools = map[string]bool{"browser_switch_tab": true, "browser_close_tab": true}

// ownTabGoneMessage says which of the agent's own tabs no longer exists.
func ownTabGoneMessage(toolName, address string) string {
	if address != "" {
		return toolName + ": " + errOwnTabGone.Error() + ". Its address was " + address
	}
	return toolName + ": " + errOwnTabGone.Error()
}
