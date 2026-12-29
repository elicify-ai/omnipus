package browser

// parity_s003_history_test.go — FR-003 "Back and forward" acceptance tests
// (spec §FR-003, scenarios S-003.1 to S-003.5).
//
// Oracles come from the spec's scenario table:
//   S-003.1  navigate action:back  → address /a, title "A", status 200
//   S-003.2  navigate action:forward → title "B"
//   S-003.3  navigate to the same url again → the visit count is one higher
//   S-003.4  action:forward with no forward page → M-12
//   S-003.5  navigate with url AND action → M-13, nothing was done
//
// M-12: "there is no page to go <back/forward> to in this tab."
// M-13: "<option> and <option> can't be used together. Nothing was done."
//
// `action` is a NEW browser_navigate argument (spec FR-003); until it exists
// the tests die loudly with BLOCKED naming FR-003 — never a skip.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S003_1_NavigateBack_AddressTitleStatus drives /a → /b and back:
// the result names address /a, title "A" and status 200 (spec S-003.1).
func TestParity_S003_1_NavigateBack_AddressTitleStatus(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	parityNavigate(t, registry, srv.MainURL("/a"))
	parityNavigate(t, registry, srv.MainURL("/b"))

	needParam(t, registry, "browser_navigate", "action", "FR-003/S-003.1")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"action": "back"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "navigating back must succeed; got: %s", res.ForLLM)

	m := decodeJSON(t, res.ForLLM)
	url, _ := m["url"].(string)
	require.True(t, strings.HasSuffix(url, "/a"), "the address is /a after back; got: %s", url)
	require.Equal(t, "A", m["title"], "the title is A after back")
	require.Equal(t, float64(200), m["status"], "the result carries the page's status 200 (spec S-003.1)")
}

// TestParity_S003_2_NavigateForward continues S-003.1 with forward: the title
// is "B" again (spec S-003.2).
func TestParity_S003_2_NavigateForward(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	parityNavigate(t, registry, srv.MainURL("/a"))
	parityNavigate(t, registry, srv.MainURL("/b"))

	needParam(t, registry, "browser_navigate", "action", "FR-003/S-003.2")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"action": "back"})
	require.False(t, res.IsError, "back must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_navigate",
		map[string]any{"action": "forward"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "navigating forward must succeed; got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, "B", m["title"], "the title is B after forward (spec S-003.2)")
}

// TestParity_S003_3_SameURLRevisitCountsOneMore navigates to /a twice: the
// page's own visit count is one higher after the second navigate (spec
// S-003.3). No `action` argument is involved, so this row exercises today's
// surface directly; it holds today and guards the regression.
func TestParity_S003_3_SameURLRevisitCountsOneMore(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	parityNavigate(t, registry, srv.MainURL("/a"))
	first := parityVisits(t, registry)

	parityNavigate(t, registry, srv.MainURL("/a"))
	second := parityVisits(t, registry)

	require.Equal(t, first+1, second,
		"navigating to the same url again counts one visit more (spec S-003.3): first=%v second=%v",
		first, second)
}

// parityVisits reads /a's own visit counter through browser_get_text.
func parityVisits(t *testing.T, registry *tools.ToolRegistry) int {
	t.Helper()
	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#visits"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading #visits must succeed; got: %s", res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	// The fixture renders "Visits: <n>".
	n := 0
	if _, err := fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "Visits:")), "%d", &n); err != nil {
		require.Fail(t, "#visits must render \"Visits: <n>\"; got: %q", text)
	}
	return n
}

// TestParity_S003_4_ForwardWithNoForwardPage_Refused: only /a is open, so
// action:forward has nothing to go to — refused with M-12 (spec S-003.4).
func TestParity_S003_4_ForwardWithNoForwardPage_Refused(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	parityNavigate(t, registry, srv.MainURL("/a"))

	needParam(t, registry, "browser_navigate", "action", "FR-003/S-003.4")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"action": "forward"})
	wantRefusal(t, res, "browser_navigate",
		"no page to go", "forward", "in this tab")
}

// TestParity_S003_5_URLAndAction_Refused: url and action together are a
// contradiction — refused with M-13 and nothing was done (spec S-003.5).
func TestParity_S003_5_URLAndAction_Refused(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	parityNavigate(t, registry, srv.MainURL("/a"))

	needParam(t, registry, "browser_navigate", "action", "FR-003/S-003.5")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/b"), "action": "back"})
	wantRefusal(t, res, "browser_navigate",
		"can't be used together", "Nothing was done")

	// "Nothing was done": the tab is still on /a — the contradictory call
	// must not have navigated anyway.
	res = parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "listing tabs must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "/a", "the tab is still on /a — nothing was done")
}
