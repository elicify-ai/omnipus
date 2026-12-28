package browser

// parity_s042_refused_address_test.go — FR-042 / S-042.1 and .2, this
// author's rows (REST). Oracles: FR-042 ("Every tool that opens an address
// (`browser_navigate`, `browser_open_tab`, also as a step) MUST use the
// existing address check before opening and again after a redirect"), the
// message list M-50 (`the address <host> is refused by the address
// protection.`) with FR-031's rule ("Neither is ever reported as the other" —
// M-49 is for a host that does not exist) and the S-042 rows — never the
// checker's own texts beyond the spec's fixed parts.
//
// Existing coverage named, not duplicated: TestSSRFBlocksPrivateNavigation
// (browser_e2e_test.go) drives the navigate leg alone with a private-range
// address. These rows add open_tab, the as-a-step leg, the never-M-49 rule
// and both redirect legs.
//
// The refused address is http://127.0.0.2:9/out: the parity checker's
// allowlist is 127.0.0.1, localhost and c.localhost, so 127.0.0.2 is refused
// (M-50) while being a real, resolvable loopback name — it cannot be confused
// with a name-not-found (M-49).
//
// Planted mistake per row is named above each test.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParity_S042_1_RefusedAddress_NavigateOpenTabStep_M50NeverM49 — a
// refused address to browser_navigate, browser_open_tab and as a step → M-50
// each time, never M-49.
//
// Planted mistake: one of the three legs opens the address anyway, or reports
// the refusal as name-not-found (the two messages swapped, FR-031).
func TestParity_S042_1_RefusedAddress_NavigateOpenTabStep_M50NeverM49(t *testing.T) {
	registry, _, _ := parityS050Registry(t)
	refused := "http://127.0.0.2:9/out"

	// Leg 1: browser_navigate.
	nav := parityExec(t, registry, "browser_navigate", map[string]any{"url": refused})
	wantRefusal(t, nav, "browser_navigate", "refused by the address protection")
	require.NotContains(t, nav.ForLLM, "does not exist",
		"a refused address is never reported as name-not-found (FR-031); got: %s", nav.ForLLM)

	// Leg 2: browser_open_tab.
	tab := parityExec(t, registry, "browser_open_tab", map[string]any{"url": refused})
	wantRefusal(t, tab, "browser_open_tab", "refused by the address protection")
	require.NotContains(t, tab.ForLLM, "does not exist",
		"a refused address is never reported as name-not-found (FR-031); got: %s", tab.ForLLM)

	// Leg 3: the same address as a step (FR-042: "also as a step"). The
	// steps call carries the runner the engine puts on it (WithStepRunner);
	// without one the tool refuses the whole call before any step runs
	// ("steps can only run in an agent's turn").
	stepsCtx := WithStepRunner(
		parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID),
		&a25StepRunner{registry: registry})
	steps := registry.ExecuteWithContext(stepsCtx, "browser_steps",
		parityArgs(t, map[string]any{"steps": []any{
			map[string]any{"tool": "browser_navigate", "arguments": map[string]any{"url": refused}},
		}}), "", "", nil)
	require.NotNil(t, steps)
	require.Contains(t, steps.ForLLM, "browser_navigate: failed",
		"the refused step fails; got: %s", steps.ForLLM)
	require.Contains(t, steps.ForLLM, "refused by the address protection",
		"the step's reason is M-50 (FR-042: also as a step); got: %s", steps.ForLLM)
	require.NotContains(t, steps.ForLLM, "does not exist",
		"a refused address is never reported as name-not-found (FR-031); got: %s", steps.ForLLM)
}

// TestParity_S042_2_RedirectToRefused_M50_NothingOfThePage_TabAsToday — an
// allowed address that redirects to a refused one, on browser_navigate and
// browser_open_tab → M-50; nothing of that page in the result; the tab is
// left as today.
//
// /redirect-refused answers 302 to http://127.0.0.2:9/out — the first address
// passes the check, the redirect target must be refused by the check made
// AGAIN after the redirect (FR-042).
//
// Planted mistake: the redirect target is never re-checked (the tool follows
// it), the refusal reports name-not-found, or the tab is left on or shows
// something of the refused page.
func TestParity_S042_2_RedirectToRefused_M50_NothingOfThePage_TabAsToday(t *testing.T) {
	registry, _, _ := parityS050Registry(t)
	rp := restStart(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/a"))
	// The whole page is read with selector "body": a get_text without any
	// locator is refused with "say what to read" before anything is read.
	first := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "body"})
	require.NotNil(t, first)
	require.Contains(t, first.ForLLM, "Page A", "the tab starts on /a; got: %s", first.ForLLM)

	// Leg 1: browser_navigate to the allowed address that redirects out.
	res := parityExec(t, registry, "browser_navigate", map[string]any{"url": rp.URL("/redirect-refused")})
	wantRefusal(t, res, "browser_navigate", "refused by the address protection")
	require.NotContains(t, res.ForLLM, "does not exist",
		"a refused address is never reported as name-not-found (FR-031); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "127.0.0.2:9/out",
		"nothing of the refused page is in the result beyond M-50's own address naming; got: %s", res.ForLLM)
	// "The tab is left as today": the row pins today's behaviour, and today a
	// refused redirect leaves the tab on nothing — the read comes back with
	// no page text at all. This leg is a characterization of that pinned
	// behaviour; what the row forbids beyond it — anything of the refused
	// address in the result, a new tab, M-49 instead of M-50 — is asserted
	// above and in the legs that follow.
	still := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "body"})
	require.NotNil(t, still)
	require.False(t, still.IsError, "the read after the refusal must answer; got: %s", still.ForLLM)
	var page struct {
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal([]byte(still.ForLLM), &page),
		"the read answers in the usual form; got: %s", still.ForLLM)
	require.Empty(t, page.Text,
		"the tab is left as today — nothing readable is on it after the refused redirect (S-042.2); got: %q", page.Text)

	// Leg 2: browser_open_tab to the same redirecting address.
	before := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.NotNil(t, before)
	tab := parityExec(t, registry, "browser_open_tab", map[string]any{"url": rp.URL("/redirect-refused")})
	wantRefusal(t, tab, "browser_open_tab", "refused by the address protection")
	require.NotContains(t, tab.ForLLM, "does not exist",
		"a refused address is never reported as name-not-found (FR-031); got: %s", tab.ForLLM)
	after := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.NotNil(t, after)
	// "The tab is left as today" for an OPENED tab: the refused address
	// leaves the new tab open and blank — the old version does the same, so
	// the row pins that shape: one more tab than before, and the new
	// tab, counted by its number in the list, is blank — its own entry holds
	// nothing of the refused address.
	var beforeList, afterList struct {
		Tabs []map[string]any `json:"tabs"`
	}
	require.NoError(t, json.Unmarshal([]byte(before.ForLLM), &beforeList),
		"the tab list answers in the usual form; got: %s", before.ForLLM)
	require.NoError(t, json.Unmarshal([]byte(after.ForLLM), &afterList),
		"the tab list answers in the usual form; got: %s", after.ForLLM)
	require.Len(t, afterList.Tabs, len(beforeList.Tabs)+1,
		"the refused open_tab leaves the new tab open: one more than before; before: %s after: %s", before.ForLLM, after.ForLLM)
	newTab := afterList.Tabs[len(afterList.Tabs)-1]
	require.Equal(t, "about:blank", newTab["url"],
		"the new tab is blank — nothing of the refused page was loaded on it; got: %v", newTab)
	require.Equal(t, "about:blank", newTab["title"],
		"the new tab has no title of the refused page; got: %v", newTab)
	require.NotContains(t, after.ForLLM, "127.0.0.2",
		"nothing of the refused page is in the tab list; got: %s", after.ForLLM)
}
