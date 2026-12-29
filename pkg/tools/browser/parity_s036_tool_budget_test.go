package browser

// parity_s036_tool_budget_test.go — FR-036 / S-036.1 and .2, this author's
// rows (REST). Oracles: the spec's "Tools after the Change" table (the 20
// names), FR-036's budget ("at most 28,000 characters … No single tool is
// over 3,500"; the per-tool numbers are a plan, not a measurement) and
// S-036.2's six search phrases with their expected tools — never the tool
// texts themselves.
//
// The measure: description (the prose) plus parameters (the option list with
// their texts), in characters. The parameters are taken as the tool's schema
// marshalled to JSON — the text an agent actually reads.
//
// RED today for the budget: the current texts measure ~30,129 for the 20
// (spec: today 30,129 / after: at most 28,000), and the six phrases do not
// yet find their tools, because the descriptions have not been rewritten.
//
// Planted mistake per row is named above each test.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityS036ToolNames is the 20 browser tools of the spec's "Tools after the
// Change" table, in the table's order.
var parityS036ToolNames = []string{
	"browser_navigate",
	"browser_click",
	"browser_type",
	"browser_press_key",
	"browser_hover",
	"browser_wait",
	"browser_get_text",
	"browser_snapshot",
	"browser_screenshot",
	"browser_evaluate",
	"browser_upload_file",
	"browser_handle_dialog",
	"browser_open_tab",
	"browser_list_tabs",
	"browser_switch_tab",
	"browser_handover",
	"browser_steps",
	"browser_login",
	"browser_select_option",
	"browser_close_tab",
}

// TestParity_S036_1_ExactlyThe20NamesAndTheBudget — fresh installation;
// list the agent's browser tools → exactly the 20 names; descriptions plus
// parameters together at most 28,000 characters; none over 3,500.
//
// Planted mistake: a 19th or 21st browser tool, a missing name, one tool's
// texts over 3,500, or the total over 28,000.
func TestParity_S036_1_ExactlyThe20NamesAndTheBudget(t *testing.T) {
	registry, _, _ := parityS050Registry(t)

	got := map[string]bool{}
	for _, n := range registry.List() {
		if strings.HasPrefix(n, "browser_") {
			got[n] = true
		}
	}
	require.Len(t, got, len(parityS036ToolNames),
		"exactly the 20 browser tools of FR-036 (spec: 17 offered today, upload now offered, steps and login new); got: %v", got)
	for _, want := range parityS036ToolNames {
		require.True(t, got[want], "the browser tool %s must be offered (spec Tools table)", want)
	}

	total := 0
	for _, name := range parityS036ToolNames {
		tool, ok := registry.Get(name)
		require.True(t, ok, "the registry must hold %s", name)
		params, err := json.Marshal(tool.Parameters())
		require.NoError(t, err, "the parameter schema of %s must marshal; err: %v", name, err)
		size := utf8.RuneCountInString(tool.Description()) + utf8.RuneCount(params)
		require.LessOrEqual(t, size, 3500,
			"%s is over 3,500 characters (FR-036: no single tool is over 3,500) — description %d + parameters %d = %d",
			name, utf8.RuneCountInString(tool.Description()), utf8.RuneCount(params), size)
		total += size
	}
	require.LessOrEqual(t, total, 28000,
		"the 20 tools' texts together are over 28,000 characters (FR-036: at most 28,000; the spec measured 30,129 today) — total: %d", total)
}

// TestParity_S036_2_ToolSearchFindsTheAbility — fresh installation, Mia; the
// tool search for six everyday phrases → among the tools it loads: hover,
// click, screenshot, screenshot, click, navigate. The search reads only names
// and descriptions (FR-036), so an ability's words must stand there.
//
// Mia's own policy is not the subject here — the resolver wired below allows
// every name, exactly so the assertion isolates what the search finds from
// what a policy would allow.
//
// Planted mistake: a phrase finds some other tool first (or nothing at all),
// because the description never mentions that ability's words.
func TestParity_S036_2_ToolSearchFindsTheAbility(t *testing.T) {
	registry, _, _ := parityS050Registry(t)

	search := tools.NewToolsTool(registry, 3, 10)
	// ADR-071 §3.2.2: a resolver-less ToolsTool discloses nothing on the load
	// path — wire the most permissive resolver and a stub schema source so
	// the assertion sees the search's own ranking.
	search.SetResolver(
		func(_ context.Context, _ string) (bool, string) { return true, "" },
		func(_ context.Context, names []string) (map[string]any, []string) {
			out := map[string]any{}
			for _, n := range names {
				out[n] = map[string]any{"name": n}
			}
			return out, nil
		},
	)
	registry.RegisterReplacing(search)

	cases := []struct {
		phrase string
		want   string
	}{
		{"scroll a web page", "browser_hover"},
		{"drag on a web page", "browser_click"},
		{"save a web page as PDF", "browser_screenshot"},
		{"record the browser", "browser_screenshot"},
		{"download from a web page", "browser_click"},
		{"phone screen for a web page", "browser_navigate"},
	}
	for _, c := range cases {
		res := parityExec(t, registry, "ToolSearch", map[string]any{"query": c.phrase})
		require.NotNil(t, res, "the search for %q must answer", c.phrase)
		require.False(t, res.IsError,
			"the search for %q must not fail; got: %s", c.phrase, res.ForLLM)
		require.Contains(t, res.ForLLM, c.want,
			"searching %q must load %s among the tools (S-036.2; the search reads names and descriptions); got: %s",
			c.phrase, c.want, res.ForLLM)
	}
}
