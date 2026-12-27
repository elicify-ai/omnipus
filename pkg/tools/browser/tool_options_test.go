package browser

// tool_options_test.go — the strict-options contract (tool_options.go, wired
// through the registry) ("unknown options and wrong fixed
// values are refused with M-65 centrally, from what Parameters() returns ...
// M-13: onlyOneOf(...) / optionsExclude(...)") and by the spec:
//   - FR-044: "An unknown option MUST be refused by name (M-65). Options that
//     do not go together are refused, never ignored (M-13)."
//   - M-65: `there is no option or value "<name>". Possible: <list>.`
//   - M-13: `<option> and <option> can't be used together. Nothing was done.`
//   - The message-list preamble: every message starts with the tool's name
//     and a colon.
//
// Every refusal here happens before the tool's Execute runs, so "nothing was
// done on the page" is proven against a real page server whose request count
// must not move. The names, types and allowed values come from the spec's
// tool table and the accepted final parameter objects
// (texts/TEXTS-DRAFT-2-accepted.md), never from the code.
//
// All calls go through registry.ExecuteWithContext, as an agent's call does.

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The fixed parts of M-65 and M-13, straight from the spec's message list.
const testsBaseM65 = `there is no option or value %q. Possible: %s.`

func testsBaseNoSuchOptionMessage(tool, name, possible string) string {
	return tool + ": " + fmt.Sprintf(testsBaseM65, name, possible)
}

func testsBaseOptionsExcludeMessage(tool, first, second string) string {
	return fmt.Sprintf("%s: %s and %s can't be used together. Nothing was done.", tool, first, second)
}

// testsBaseOptionsExcludeValuesMessage is M-13's allowed second form, where
// an option stands with its value: format "pdf" and area "element"
// (spec M-13, "An option may stand with its value").
func testsBaseOptionsExcludeValuesMessage(tool, first, firstVal, second, secondVal string) string {
	return fmt.Sprintf("%s: %s %q and %s %q can't be used together. Nothing was done.",
		tool, first, firstVal, second, secondVal)
}

// testsBaseOptionsFixture holds one real Chrome, one page server and the
// agent's registry for the option rows.
type testsBaseOptionsFixture struct {
	registry *tools.ToolRegistry
	server   *httptest.Server
	requests func() int
}

func newTestsBaseOptionsFixture(t *testing.T) *testsBaseOptionsFixture {
	t.Helper()
	skipBrowserInCI(t)
	srv, requests := testsBasePageServer(t,
		`<!DOCTYPE html><html><head><title>Options</title></head><body><button id="b">Go</button></body></html>`)

	profileDir := t.TempDir()
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, BrowserConfig{
		Enabled:         true,
		Headless:        true,
		PageTimeout:     15 * time.Second,
		ProfileDir:      profileDir,
		TrustPathChrome: true,
	}, security.NewSSRFChecker([]string{"127.0.0.1"}), func(m *BrowserManager) ManagerResolver {
		return newFixedResolver(m)
	})
	t.Cleanup(mgr.Shutdown)
	return &testsBaseOptionsFixture{registry: registry, server: srv, requests: requests}
}

// TestToolOptions_UnknownOptionsAreRefusedWithM65AndDoNothing — an option
// that does not exist and a value that is not one of the tool's fixed
// choices, at the top level, inside a nested object and inside a list, are
// each refused with exactly M-65, naming the value and the possible ones —
// and nothing reaches the page.
//
// The exact possible-lists of the value rows are the accepted final enums
// (TEXTS-DRAFT-2-accepted.md): browser_wait state [visible gone download],
// browser_navigate view.preset [phone tablet desktop], browser_click
// modifiers [Shift Ctrl Alt Cmd] and button [right]. Rows whose schema the
// named option has not reached yet (state, view, modifiers, button, format,
// area, action) are red for the right reason until their packages land those
// parameters; the wording and the enum contents are already final.
func TestToolOptions_UnknownOptionsAreRefusedWithM65AndDoNothing(t *testing.T) {
	f := newTestsBaseOptionsFixture(t)

	cases := []struct {
		name        string
		tool        string
		args        map[string]any
		wantMessage string // the exact refusal the spec requires
	}{
		{
			// S-044.2: click with `colour: red` — refused with M-65, naming colour.
			name: "unknown option at the top",
			tool: "browser_click",
			args: map[string]any{"selector": "#b", "colour": "red"},
			// The possible-list is the tool's own option names, which grow as
			// the build steps land. Asserted structurally below: exact fixed
			// part, plus the locator options that are permanent.
			wantMessage: "", // structural assertion, see below
		},
		{
			name: "wrong fixed value at the top (browser_wait state)",
			tool: "browser_wait",
			args: map[string]any{"selector": "#b", "state": "invisible"},
			wantMessage: testsBaseNoSuchOptionMessage("browser_wait", "invisible",
				"visible, gone, download"),
		},
		{
			// S-012.6: view preset "watch" is not one of phone, tablet, desktop.
			name: "wrong fixed value in a nested object (browser_navigate view.preset)",
			tool: "browser_navigate",
			args: map[string]any{"url": f.server.URL + "/", "view": map[string]any{"preset": "watch"}},
			wantMessage: testsBaseNoSuchOptionMessage("browser_navigate", "watch",
				"phone, tablet, desktop"),
		},
		{
			name: "wrong fixed value in a list (browser_click modifiers)",
			tool: "browser_click",
			args: map[string]any{"selector": "#b", "modifiers": []any{"Meta"}},
			wantMessage: testsBaseNoSuchOptionMessage("browser_click", "Meta",
				"Shift, Ctrl, Alt, Cmd"),
		},
		{
			name:        "wrong fixed value of a one-choice enum (browser_click button)",
			tool:        "browser_click",
			args:        map[string]any{"selector": "#b", "button": "left"},
			wantMessage: testsBaseNoSuchOptionMessage("browser_click", "left", "right"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := f.requests()
			result := f.registry.ExecuteWithContext(testsBaseAgentCtx("tool-options-m65"),
				tc.tool, tc.args, "", "", nil)
			require.NotNil(t, result)
			require.True(t, result.IsError, "a refused call is an error, got: %s", result.ForLLM)

			if tc.wantMessage != "" {
				require.Equal(t, tc.wantMessage, result.ForLLM,
					"the refusal must be exactly M-65 with the accepted enum")
			} else {
				// The fixed part of M-65, and the possible-list with the
				// tool's permanent locator options (the accepted final
				// parameter objects keep selector, text, role, name on every
				// locator tool).
				require.True(t, strings.HasPrefix(result.ForLLM,
					`browser_click: there is no option or value "colour". Possible: `),
					"M-65 must name the option and open the possible list, got: %s", result.ForLLM)
				for _, permanent := range []string{"selector", "text", "role", "name"} {
					require.Contains(t, result.ForLLM, permanent,
						"the possible list must contain the permanent option %q", permanent)
				}
			}

			require.Equal(t, before, f.requests(),
				"nothing was done on the page: the refusal must happen before the tool runs")
		})
	}
}

// TestToolOptions_NavigatePositiveControlReachesThePage — the instrument
// check for every "nothing was done" claim above: the same registry, the same
// page server, a CLEAN navigate really reaches the page. Without this row a
// server count that never moves proves nothing.
func TestToolOptions_NavigatePositiveControlReachesThePage(t *testing.T) {
	f := newTestsBaseOptionsFixture(t)

	before := f.requests()
	result := f.registry.ExecuteWithContext(testsBaseAgentCtx("tool-options-control"),
		"browser_navigate", map[string]any{"url": f.server.URL + "/"}, "", "", nil)
	require.NotNil(t, result)
	require.False(t, result.IsError, "a clean navigate must work: %s", result.ForLLM)
	require.Greater(t, f.requests(), before,
		"the page server must have received the document request")
}

// TestToolOptions_MutuallyExclusiveOptionsGetM13 — options that do not go
// together are refused, never ignored, with exactly M-13 and nothing done:
// browser_navigate url+action (S-003.5) and browser_screenshot format+area
// (S-013.3).
//
// Needs both options and the refusal calls (action on browser_navigate,
// format/area on browser_screenshot): without them the registry refuses the
// unknown option with
// M-65 instead, which is not the spec's answer for two known options.
func TestToolOptions_MutuallyExclusiveOptionsGetM13(t *testing.T) {
	f := newTestsBaseOptionsFixture(t)

	t.Run("browser_navigate url and action", func(t *testing.T) {
		before := f.requests()
		result := f.registry.ExecuteWithContext(testsBaseAgentCtx("tool-options-m13-nav"),
			"browser_navigate",
			map[string]any{"url": f.server.URL + "/", "action": "back"}, "", "", nil)
		require.NotNil(t, result)
		require.True(t, result.IsError, "the call must be refused")
		require.Equal(t,
			testsBaseOptionsExcludeMessage("browser_navigate", "url", "action"),
			result.ForLLM, "the refusal must be exactly M-13, got: %s", result.ForLLM)
		require.Equal(t, before, f.requests(),
			"nothing was done on the page")
	})

	t.Run("browser_screenshot format and area", func(t *testing.T) {
		before := f.requests()
		result := f.registry.ExecuteWithContext(testsBaseAgentCtx("tool-options-m13-shot"),
			"browser_screenshot",
			map[string]any{"format": "pdf", "area": "element", "selector": "#b"}, "", "", nil)
		require.NotNil(t, result)
		require.True(t, result.IsError, "the call must be refused")
		// M-13's allowed form with the values named (spec M-13, A27).
		require.Equal(t,
			testsBaseOptionsExcludeValuesMessage("browser_screenshot", "format", "pdf", "area", "element"),
			result.ForLLM, "the refusal must be exactly M-13, got: %s", result.ForLLM)
		require.Equal(t, before, f.requests(),
			"nothing was done on the page")
	})
}

// testsBasePlainTool is a tool that is not a browser tool: it implements the
// Tool interface on its own and embeds nothing of the browser family, so the
// registry must treat it exactly as before — the general schema check refuses
// an unknown option with its own wording, and the tool's Execute really runs.
type testsBasePlainTool struct {
	tools.BaseTool
	ranWith map[string]any
}

func (p *testsBasePlainTool) Name() string { return "testsbase_plain_probe" }
func (p *testsBasePlainTool) Description() string {
	return "A plain non-browser probe tool for the registry's option rules."
}
func (p *testsBasePlainTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (p *testsBasePlainTool) Category() tools.ToolCategory { return tools.CategoryCore }
func (p *testsBasePlainTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"words": map[string]any{"type": "string"},
		},
	}
}
func (p *testsBasePlainTool) Execute(_ context.Context, args map[string]any) *tools.ToolResult {
	p.ranWith = args
	return tools.NewToolResult("plain tool ran")
}

// TestToolOptions_NonBrowserToolBehavesAsBefore — the strict-option rule is a
// browser-family rule carried by the tools themselves. A tool outside the
// family keeps the registry's general behaviour: its unknown option gets the
// general argument refusal (not M-65), and a well-formed call reaches its
// Execute.
func TestToolOptions_NonBrowserToolBehavesAsBefore(t *testing.T) {
	f := newTestsBaseOptionsFixture(t)
	probe := &testsBasePlainTool{}
	f.registry.Register(probe)

	t.Run("unknown option keeps the general refusal", func(t *testing.T) {
		result := f.registry.ExecuteWithContext(testsBaseAgentCtx("tool-options-plain-1"),
			probe.Name(), map[string]any{"words": "hi", "colour": "red"}, "", "", nil)
		require.NotNil(t, result)
		require.True(t, result.IsError, "an unknown option must still be refused")
		require.Contains(t, result.ForLLM, `invalid arguments for tool "testsbase_plain_probe"`,
			"a non-browser tool keeps the registry's general refusal, got: %s", result.ForLLM)
		require.NotContains(t, result.ForLLM, "Possible:",
			"the general refusal must not turn into M-65 for a tool outside the browser family")
		require.Nil(t, probe.ranWith, "the tool's Execute must not have run")
	})

	t.Run("a well-formed call still reaches Execute", func(t *testing.T) {
		result := f.registry.ExecuteWithContext(testsBaseAgentCtx("tool-options-plain-2"),
			probe.Name(), map[string]any{"words": "hi"}, "", "", nil)
		require.NotNil(t, result)
		require.False(t, result.IsError, "a valid call must run: %s", result.ForLLM)
		require.Equal(t, "plain tool ran", result.ForLLM)
		require.NotNil(t, probe.ranWith, "the tool's Execute must have run")
		require.Equal(t, "hi", probe.ranWith["words"])
	})
}
