package browser

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The browser finds a field and its label by the same name. A tool that fills in
// fields means the field. In every other case the agent has to choose.
func TestType_FieldByItsName(t *testing.T) {
	fill := func(t *testing.T, tool, body string, args map[string]any) (failure, held string) {
		t.Helper()
		registry, _ := parityRegistry(t)
		parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/login", "<!doctype html>"+body))
		if tool == "browser_type" {
			args = map[string]any{"fields": []any{args}}
		}
		if res := parityExec(t, registry, tool, args); res.IsError {
			failure = res.ForLLM
		}
		got := parityExec(t, registry, "browser_evaluate", map[string]any{
			"js": "Array.from(document.querySelectorAll('input, textarea, select'), e => e.value).join('|')",
		})
		require.False(t, got.IsError, got.ForLLM)
		held, _ = decodeJSON(t, got.ForLLM)["result"].(string)
		return failure, held
	}
	typed := func(more map[string]any) map[string]any {
		args := map[string]any{"name": "User name", "text": "anna"}
		for k, v := range more {
			args[k] = v
		}
		return args
	}
	const label = `<label for="u">User name</label>`

	for name, body := range map[string]string{
		"label for the field":     label + `<input id="u">`,
		"password":                label + `<input id="u" type="password">`,
		"several lines":           label + `<textarea id="u"></textarea>`,
		"words inside the label":  `<label for="u"><span>User name</span></label><input id="u">`,
		"label around the field":  `<label>User name <input></label>`,
		"label around both parts": `<label><span>User name</span><input></label>`,
	} {
		t.Run(name, func(t *testing.T) {
			failure, held := fill(t, "browser_type", body, typed(nil))
			require.Empty(t, failure)
			require.Equal(t, "anna", held)
		})
	}
	t.Run("list", func(t *testing.T) {
		failure, held := fill(t, "browser_select_option", label+`<select id="u"><option>ben<option>anna</select>`,
			map[string]any{"name": "User name", "label": "anna"})
		require.Empty(t, failure)
		require.Equal(t, "anna", held)
	})
	t.Run("locked field", func(t *testing.T) {
		const body = label + `<input id="u" disabled>`
		byRole, _ := fill(t, "browser_type", body, typed(map[string]any{"role": "textbox"}))
		require.NotEmpty(t, byRole)
		failure, held := fill(t, "browser_type", body, typed(nil))
		require.NotContains(t, failure, "elements match")
		require.Contains(t, failure, "disabled")
		require.Contains(t, byRole, "disabled")
		require.Empty(t, held)
	})

	for name, row := range map[string]struct{ body, says, held string }{
		"two forms with the same label": {
			`<form>` + label + `<input id="u"></form><form><label for="v">User name</label><input id="v"></form>`,
			"4 elements match", "|",
		},
		"two fields without a label": {
			`<input aria-label="User name"><input aria-label="User name">`, "2 elements match", "|",
		},
		"label of a field that nobody sees": {
			label + `<input id="u" style="display:none"><input aria-label="User name">`, "2 elements match", "|",
		},
		"label without a field": {
			label + `<input aria-label="User name">`, "2 elements match", "",
		},
		"heading and field": {
			`<h2>User name</h2><input aria-label="User name">`, "2 elements match", "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			failure, held := fill(t, "browser_type", row.body, typed(nil))
			require.Contains(t, failure, row.says+` name="User name", nothing was done: 0. `)
			require.Equal(t, row.held, held)
		})
	}

	// Clicking and an index mean what they meant before.
	t.Run("click", func(t *testing.T) {
		failure, _ := fill(t, "browser_click", label+`<input id="u">`, map[string]any{"name": "User name"})
		require.Contains(t, failure, "2 elements match")
	})
	t.Run("index", func(t *testing.T) {
		failure, held := fill(t, "browser_type", label+`<input id="u">`, typed(map[string]any{"index": float64(1)}))
		require.Empty(t, failure)
		require.Equal(t, "anna", held)
	})
}

// A password field is the same field whether a selector or its label names it:
// the same website check for a stored login, and nothing says what the field holds.
func TestType_PasswordFieldByItsName(t *testing.T) {
	const page = `<label for="pw">Password</label>` +
		`<input id="pw" type="password" oninput="if (window.changes) value = 'changed by the page'">`
	const length = `document.getElementById("pw").value.length`
	for way, field := range map[string]map[string]any{
		"selector": {"selector": "#pw"}, "label": {"name": "Password"},
	} {
		t.Run(way, func(t *testing.T) {
			log := testsBaseCaptureLog(t)
			server, store := rulesLogin(t, page, "")
			registry, events := j5LoginRegistry(t, store, tools.LoginUsable, true)
			typed := func(what, value string) *tools.ToolResult {
				args := maps.Clone(field)
				args[what] = value
				ctx := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID)
				return registry.ExecuteWithContext(tools.WithAgentID(ctx, "agent-a"), "browser_type", args, "", "", nil)
			}

			elsewhere := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
			parityNavigate(t, registry, elsewhere+"/login")
			res := typed("saved_login", "password")
			require.True(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, `the login "Main account" is for `+server.URL+". Nothing was typed.")
			require.EqualValues(t, 0, pageValue(t, registry, length))
			require.Empty(t, events.eventsNamed(t, audit.EventBrowserPasswordFilled))

			parityNavigate(t, registry, server.URL+"/login")
			res = typed("saved_login", "password")
			require.JSONEq(t, `{"state":"filled","success":true}`, res.ForLLM)
			require.EqualValues(t, len(rulesPassword), pageValue(t, registry, length))
			require.Len(t, events.eventsNamed(t, audit.EventBrowserPasswordFilled), 1)

			require.Equal(t, true, pageValue(t, registry, "window.changes = true"))
			res = typed("text", "anna")
			require.JSONEq(t, `{"cleared":false,"success":true}`, res.ForLLM)
			require.EqualValues(t, len("changed by the page"), pageValue(t, registry, length))

			require.Contains(t, log(), "browser_type")
			for _, held := range []string{rulesPassword, "changed by the page"} {
				require.NotContains(t, log(), held)
				require.NotContains(t, fmt.Sprint(events.entries(t)), held)
			}
		})
	}
}
