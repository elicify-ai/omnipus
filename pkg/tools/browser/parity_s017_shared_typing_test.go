package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const parityTabWait = 20 * time.Second

var parityTabTexts = [2]string{"agent text", "helper text"}

func boundedParityTabCall(t *testing.T, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), parityTabWait)
	defer cancel()
	done := make(chan *tools.ToolResult, 1)
	wireArgs := parityArgs(t, args)
	go func() { done <- parityToolCall(ctx, reg, turn, name, wireArgs) }()
	return waitParityTabCall(t, ctx, done, turn, name)
}

func waitParityTabCall(t *testing.T, ctx context.Context, done <-chan *tools.ToolResult, turn, name string) *tools.ToolResult {
	t.Helper()
	select {
	case res := <-done:
		require.NotNil(t, res, "%s: %s must return a tool result", turn, name)
		return res
	case <-ctx.Done():
		t.Fatalf("%s: %s did not return within 20 seconds: %v", turn, name, ctx.Err())
		return nil
	}
}

func typeInTwoParityTabs(t *testing.T, left, right *tools.ToolRegistry) [2]*tools.ToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), parityTabWait)
	defer cancel()
	start := make(chan struct{})
	var results [2]*tools.ToolResult
	var channels [2]chan *tools.ToolResult
	turns := [2]string{parityTurnAgent, parityTurnHelper}
	for i, reg := range [2]*tools.ToolRegistry{left, right} {
		args := parityArgs(t, map[string]any{"selector": "#f-name", "clear": true, "text": parityTabTexts[i]})
		channels[i] = make(chan *tools.ToolResult, 1)
		go func() {
			select {
			case <-start:
				call := tools.WithAgentID(ctx, turns[i])
				channels[i] <- parityToolCall(call, reg, turns[i], "browser_type", args)
			case <-ctx.Done():
			}
		}()
	}
	close(start)
	for i, ch := range channels {
		results[i] = waitParityTabCall(t, ctx, ch, turns[i], "browser_type")
	}
	return results
}

func readParityTabField(caller, tab context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(tab, parityTabWait)
	defer cancel()
	stop := context.AfterFunc(caller, cancel)
	defer stop()
	return chromedp.Run(ctx, chromedp.Value("#f-name"))
}

// Test the no-own-tab path separately from S-017.17. Nothing here switches
// the active tab on either agent's behalf or supplies a tab_id to browser_type.
func TestParityAgentsInWorkspaceTypeIntoTheirOpenedTabs(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	const helperChat = "shared-form-helper-2306"
	helper := secondAgentRegistry(t, w, helperChat)
	helperOwner, err := TabOwnerSession(helperChat)
	require.NoError(t, err)
	workspace := w.mgr.OperatorSessionID()
	res := boundedParityTabCall(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "person opens the shared workspace first: %s", res.ForLLM)
	for _, sid := range []string{testSessionID, sessionKey(testKey, helperOwner)} {
		_, tabs, _, listErr := w.mgr.ListTabsState(sid)
		require.NoError(t, listErr)
		require.Empty(t, tabs, "neither chat may have a private tab before the probe")
	}

	open := func(i int, reg *tools.ToolRegistry, turn string) (string, context.Context) {
		opened := boundedParityTabCall(t, reg, turn, "browser_open_tab", map[string]any{"url": srv.MainURL("/form")})
		t.Logf("chat %d browser_open_tab: is_error=%t for_llm=%q for_user=%q", i, opened.IsError, opened.ForLLM, opened.ForUser)
		require.False(t, opened.IsError)
		body := decodeJSON(t, opened.ForLLM)
		require.Equal(t, "workspace_operator", body["tab_set"], "open belongs to shared workspace")
		id, ok := body["tab_id"].(string)
		require.True(t, ok, "open must return its tab_id")
		require.NotEmpty(t, id)
		return id, parityOpenedTabContext(t, w.mgr, workspace, id, srv.MainURL("/form"))
	}
	idA, tabA := open(0, w.regAgent, parityTurnAgent)
	idB, tabB := open(1, helper, parityTurnHelper)
	ids, tabs := [2]string{idA, idB}, [2]context.Context{tabA, tabB}
	require.NotEqual(t, ids[0], ids[1], "the two calls opened different tabs")

	results := typeInTwoParityTabs(t, w.regAgent, helper)
	for i, result := range results {
		t.Logf("chat %d browser_type: is_error=%t for_llm=%q for_user=%q", i, result.IsError, result.ForLLM, result.ForUser)
	}
	for i, tab := range tabs {
		value, readErr := readParityTabField(t.Context(), tab)
		t.Logf("tab opened by chat %d (id=%s): value=%q read_error=%v", i, ids[i], value, readErr)
		assert.NoError(t, readErr, "read chat %d's opened tab within 20 seconds", i)
		assert.Equal(t, parityTabTexts[i], value, "chat %d must write to the tab it opened", i)
		assert.False(t, results[i].IsError, "chat %d's type call must succeed", i)
	}
}

func parityOpenedTabContext(t *testing.T, mgr *BrowserManager, sid, id, address string) context.Context {
	t.Helper()
	listed, _, err := mgr.ListTabs(sid)
	require.NoError(t, err)
	for _, tab := range listed {
		if tab.ID == id {
			require.Equal(t, address, tab.URL, "the named tab must hold the form")
			entry, lookupErr := mgr.tabAt(sid, tab.Index)
			require.NoError(t, lookupErr)
			require.Equal(t, id, entry.publicID(), "the browser read must stay on the named target")
			return entry.ctx
		}
	}
	t.Fatalf("tab %q was not named in the shared workspace", id)
	return nil
}
