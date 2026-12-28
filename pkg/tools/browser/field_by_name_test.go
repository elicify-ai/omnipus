package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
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
