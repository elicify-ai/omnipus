// Omnipus — "the operator browses, then asks the agent to take over" (ADR-075
// D1.9b/D1.9c, FR-070/FR-071/FR-080)
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// operator_takeover_test.go — the headline scenario, end to end.
//
// "The user starts browsing and then asks the agent to take over." Two halves,
// and both were broken by the same omission: the TabOwner a tool acted on was
// resolved once, from the turn's session id, and could never be the operator's
// workspace-owned set.
//
//  1. No production path handed an agent TabOwnerWorkspace(), so an agent
//     could not act on the operator's tabs at all — while browser_list_tabs
//     showed them, numbered, with prose saying every agent on the workspace
//     can drive them.
//  2. The live panel takes the human-control lock on
//     mgr.OperatorSessionID() == sessionKey(key, TabOwnerWorkspace()), and
//     every tool asked IsControlled(sessionKey(key, <the SESSION>)). The two
//     strings can never be equal, so the answer was "nobody is driving" every
//     single time.
//
// These tests are written against the REAL registered index space: the agent
// reads browser_list_tabs, picks the index it was shown, and the action must
// land on THAT tab.

// operatorTakeoverFixture builds a browser holding two tab sets: the chat
// session's own (2 tabs) and the operator's workspace-owned set (3 tabs).
//
// The counts are deliberately different so that an off-by-a-whole-set mistake
// cannot pass by coincidence.
func operatorTakeoverFixture(t *testing.T) *BrowserManager {
	t.Helper()
	m := newTestManagerWithFakeTabs(t)
	// Pin the FR-060 memory gate open. Not an oracle relaxation: this suite is
	// about WHOSE tab set an action lands on, and admission-by-live-memory is
	// a different requirement with its own tests (refuseTabsAtOrAbove /
	// unmeasurableHost). Left unpinned it reads the REAL host, so these tests
	// went red on a busy machine with "this machine is low on memory" — a
	// green that depends on machine load is not a green.
	m.memoryPressureFn = func(int) (bool, bool) { return false, true }

	// The operator browses first, through the live panel.
	operatorSet := m.OperatorSessionID()
	_, err := m.Session(operatorSet)
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		_, err = m.OpenTab(operatorSet)
		require.NoError(t, err)
	}

	// The chat has been browsing too, in its own set.
	_, err = m.Session(testSessionID)
	require.NoError(t, err)
	_, err = m.OpenTab(testSessionID)
	require.NoError(t, err)
	return m
}

// operatorTabIndexFromListing reads browser_list_tabs exactly as the model
// would and returns the index it was SHOWN for the operator's tab at
// operatorPos. Reading the index out of the listing rather than computing it
// here is the point: the constraint is that the listing must not name a tab
// the agent cannot then drive.
func operatorTabIDFromListing(t *testing.T, m *BrowserManager, operatorPos int) string {
	t.Helper()
	list := &ListTabsTool{res: newFixedResolver(m)}
	out := decodeToolJSON(t, list.Execute(context.Background(), map[string]any{}))
	return testListedTabIDAt(t, out, "operator_tabs", operatorPos)
}

// TestOperatorTakeover_AgentActsOnTheOperatorsTabByIndex is the user's
// scenario, verbatim: the operator's tab exists, the agent acts on it by the
// index it was shown, and the action lands on THAT tab.
func TestOperatorTakeover_AgentActsOnTheOperatorsTabByIndex(t *testing.T) {
	m := operatorTakeoverFixture(t)
	operatorSet := m.OperatorSessionID()

	// The agent's turn is an ORDINARY one: its resolver hands it its own
	// session's tab set, exactly as pkg/agent's resolver does in production.
	res := newFixedResolver(m)

	// It reads the listing and picks the operator's FIRST tab.
	id := operatorTabIDFromListing(t, m, 0)

	switchTab := &SwitchTabTool{res: res}
	result := switchTab.Execute(
		tools.WithAgentID(context.Background(), "jim"),
		map[string]any{"tab_id": id},
	)
	require.NotNil(t, result)
	require.False(t, result.IsError,
		"an agent must be able to act on the tab browser_list_tabs showed it: %s", result.ForLLM)

	// It landed on the OPERATOR's tab...
	_, opTabs, opActive, err := m.ListTabsState(operatorSet)
	require.NoError(t, err)
	require.Len(t, opTabs, 3)
	assert.Equal(t, 0, opActive,
		"browser_switch_tab on the operator's first tab must make THAT tab active")

	// ...and not on a tab of the agent's own, which is the silent-wrong-action
	// this fix exists to remove.
	_, ownTabs, ownActive, err := m.ListTabsState(testSessionID)
	require.NoError(t, err)
	require.Len(t, ownTabs, 2, "the agent must not have opened a tab of its own instead")
	assert.Equal(t, 1, ownActive,
		"the agent's own active tab must be untouched — the action was about the operator's tab")

	// The result must SAY which set it acted on. A call that silently lands
	// somewhere else and reports plain success is the failure class this
	// project treats as its worst.
	body := decodeToolJSON(t, result)
	assert.Equal(t, "workspace_operator", body["tab_set"],
		"the result must name the tab set the call acted on")

	// Nothing transferred: the operator's set is still the operator's
	// (FR-070 — acquisition is implicit and has no representation).
	assert.Equal(t, operatorSet, m.OperatorSessionID())
	assert.True(t, m.sessionExists(operatorSet))
	assert.True(t, m.sessionExists(testSessionID),
		"the agent's own tab set must still exist; taking over does not discard it")

	// And the take-over holds for the calls that follow, which is what "take
	// over" means: browser_open_tab now opens IN the operator's browsing, not
	// invisibly back in the chat's own set.
	openTab := &OpenTabTool{res: res}
	openResult := openTab.Execute(tools.WithAgentID(context.Background(), "jim"), map[string]any{})
	require.NotNil(t, openResult)
	require.False(t, openResult.IsError, "%s", openResult.ForLLM)

	_, opTabs, _, err = m.ListTabsState(operatorSet)
	require.NoError(t, err)
	assert.Len(t, opTabs, 4,
		"after taking over, the agent's next action must continue on the operator's tabs")
	_, ownTabs, _, err = m.ListTabsState(testSessionID)
	require.NoError(t, err)
	assert.Len(t, ownTabs, 2,
		"the follow-up action must NOT have landed back in the agent's own set")

	// Switching back to its own tabs is symmetric, and is how the agent hands
	// the browsing back.
	backResult := switchTab.Execute(
		tools.WithAgentID(context.Background(), "jim"),
		map[string]any{"tab_id": testTabIDAt(m, testSessionID, 0)},
	)
	require.NotNil(t, backResult)
	require.False(t, backResult.IsError, "%s", backResult.ForLLM)
	backBody := decodeToolJSON(t, backResult)
	assert.Equal(t, "this_chat_session", backBody["tab_set"])
	_, _, ownActive, err = m.ListTabsState(testSessionID)
	require.NoError(t, err)
	assert.Equal(t, 0, ownActive)
}

// TestOperatorTakeover_ListingOnlyNamesDrivableTabs is the constraint on the
// listing: every index it shows must be an index a tool accepts.
//
// The old payload numbered the operator's tabs 0..m-1 in their own private
// space, overlapping the agent's own 0..n-1. An agent that picked one landed
// on a different tab, or on nothing.
func TestOperatorTakeover_ListingOnlyNamesDrivableTabs(t *testing.T) {
	m := operatorTakeoverFixture(t)

	list := &ListTabsTool{res: newFixedResolver(m)}
	out := decodeToolJSON(t, list.Execute(context.Background(), map[string]any{}))

	seen := map[string]bool{}
	for _, group := range []struct{ field, sid string }{
		{"tabs", testSessionID}, {"operator_tabs", m.OperatorSessionID()},
	} {
		actual, active, err := m.ListTabs(group.sid)
		require.NoError(t, err)
		require.GreaterOrEqual(t, active, 0)
		require.Less(t, active, len(actual))
		arr, ok := out[group.field].([]any)
		require.True(t, ok, "%s must be an array: %v", group.field, out)
		require.Len(t, arr, len(actual), "the listed group names every actual tab")
		for i, raw := range arr {
			entry, ok := raw.(map[string]any)
			require.True(t, ok, "every listed tab must be an object: %v", raw)
			id, ok := entry["id"].(string)
			require.True(t, ok, "every listed tab must carry a stable ID: %v", entry)
			require.NotEmpty(t, id)
			require.False(t, seen[id], "a listed ID must not identify two tabs: %s", id)
			seen[id] = true
			require.Equal(t, actual[i].ID, id, "the listed ID names this actual open tab")
			require.Equal(t, i == active, entry["active"], "the list names exactly the active tab")
			require.NotContains(t, entry, "index")
		}
	}
	require.Len(t, seen, 5, "two of the agent's tabs and three of the operator's: %v", out)
}

// TestOperatorTakeover_FocusFallsBackWhenTheOperatorsSetIsGone is the failure
// mode a take-over that outlives its target would produce.
//
// A session that took over the operator's tabs keeps pointing at that set. If
// the set is later reaped, the pointer is dangling — and because every tab set
// is created LAZILY on first use, the next call would not fail: it would
// recreate a workspace-owned set with a fresh blank tab and browse there. An
// agent quietly browsing in the operator's name, in a window nobody is looking
// at, is worse than an error.
//
// So the pointer is checked against what actually exists, and a session whose
// target is gone is back on its own tabs.
func TestOperatorTakeover_FocusFallsBackWhenTheOperatorsSetIsGone(t *testing.T) {
	m := operatorTakeoverFixture(t)
	operatorSet := m.OperatorSessionID()
	res := newFixedResolver(m)

	// Take over.
	id := operatorTabIDFromListing(t, m, 0)
	switchTab := &SwitchTabTool{res: res}
	result := switchTab.Execute(
		tools.WithAgentID(context.Background(), "jim"),
		map[string]any{"tab_id": id},
	)
	require.NotNil(t, result)
	require.False(t, result.IsError, "%s", result.ForLLM)
	require.Equal(t, TabOwnerWorkspace(), m.focusedTabSet(testOwner),
		"the switch must have pointed this session at the operator's set")

	// The operator's set goes away — an idle reap, a panel close, a crash.
	m.CloseSession(operatorSet)
	require.False(t, m.sessionExists(operatorSet))

	require.Equal(t, testOwner, m.focusedTabSet(testOwner),
		"with its target gone the session must be back on its OWN tabs, not pointing at a "+
			"workspace-owned set that a lazy create would resurrect underneath it")

	// And the next real call proves it: it opens in this chat's set, and does
	// NOT bring the operator's set back from the dead.
	openTab := &OpenTabTool{res: res}
	openResult := openTab.Execute(tools.WithAgentID(context.Background(), "jim"), map[string]any{})
	require.NotNil(t, openResult)
	require.False(t, openResult.IsError, "%s", openResult.ForLLM)

	_, ownTabs, _, err := m.ListTabsState(testSessionID)
	require.NoError(t, err)
	assert.Len(t, ownTabs, 3, "the new tab belongs to this chat's own set")
	assert.False(t, m.sessionExists(operatorSet),
		"nothing may silently recreate the operator's tab set on their behalf")
}
