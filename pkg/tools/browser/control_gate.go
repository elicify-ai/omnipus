// Browser interaction control.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Actions check human control before acquiring a write lease or touching the page.
// Calls that send a key without a locator still take the lease, but have no
// element whose actionability needs checking.

package browser

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// controlledResult defers an action or capture while a person controls its tab
// set or the panel attached to its root chat. Calls on turn-owned tabs and
// calls without a matching held tab set continue.
//
// The result carries an explanation for the model and a structured deferral for
// the turn engine, so a held call is not reported as a tool error.
func controlledResult(
	ctx context.Context, mgr *BrowserManager, key BrowsingKey, owner TabOwner, toolName string, aud *browserAudit,
) *tools.ToolResult {
	triggerKey, held := heldTabSet(ctx, mgr, key, owner)
	if !held {
		// The call may act on another tab set than the one it started with
		// (switching to or closing a tab by its number).
		mgr.Live().waitForWheelNews(ctx, sessionKey(key, owner), toolName)
		return nil
	}

	reason := personDrivingReason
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
		aud.recordControlDeferral(ctx, mgr, key, tools.ToolRootChatSessionID(ctx), mgr.Live().StoodDownHolder(triggerKey), toolName)
	}
	return result
}

// personDrivingReason is what the agent reads when a call is refused because a
// person is driving the browser.
const personDrivingReason = "a person is driving the browser, so nothing was done. They have not given it back. " +
	"Open a tab of your own with browser_open_tab to go on, or wait for the person's message."

// heldTabSet reports whether a person holds the wheel over a call that acts on
// owner's tabs, and which tab set they hold: owner's, or the one the panel of the
// call's root chat shows. A turn's own extra tabs are never held: no person sees
// them.
func heldTabSet(ctx context.Context, mgr *BrowserManager, key BrowsingKey, owner TabOwner) (string, bool) {
	if owner.IsTurn() {
		return "", false
	}
	resolvedKey := sessionKey(key, owner)
	if mgr.Live().IsStoodDown(resolvedKey) {
		return resolvedKey, true
	}
	rootChatID := tools.ToolRootChatSessionID(ctx)
	if rootChatID == "" {
		return "", false
	}
	// The panel key uses this manager's browser identity, so the checks differ
	// only in tab ownership.
	panelKey := mgr.PanelTabSetID(rootChatID)
	if panelKey != resolvedKey && mgr.Live().IsStoodDown(panelKey) {
		return panelKey, true
	}
	return "", false
}

// personTookWheel reports whether a person took the wheel over the tabs a running
// action works in. An action with several parts (typing, dragging, scrolling,
// steps) asks before each part and stops; one that produces a picture, a file or
// text asks before handing it over.
func personTookWheel(ctx context.Context, mgr *BrowserManager, key BrowsingKey, owner TabOwner) bool {
	_, held := heldTabSet(ctx, mgr, key, owner)
	return held
}

// controlGateEscapeHatchTools stay open to the agent while a person drives:
// browser_open_tab then opens a tab of the agent's own (callTabSet), also after
// three refusals, which is exactly when the agent needs it. The turn engine must
// not refuse it before this package is asked. It still calls controlledResult,
// because on the normal tabs it is refused like every other action.
var controlGateEscapeHatchTools = map[string]bool{openTabToolName: true}

// ControlGatedToolNames lists the action and capture tools that defer while a
// person drives, using the same rosters as the audit code. The turn engine uses
// these names to refuse repeated held calls before dispatch. Tools that can open
// the turn's own tabs are excluded so the agent can continue separately.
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
