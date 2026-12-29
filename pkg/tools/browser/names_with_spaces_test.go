package browser

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The browser reports a name with the spaces and line breaks of the page around
// it: "Search plants " for a field inside its own label. A person reads the name
// without them, and so does the agent.

// spacedCall runs a tool on a page and says how long the tool took.
func spacedCall(t *testing.T, reg *tools.ToolRegistry, tool string, args map[string]any) *tools.ToolResult {
	t.Helper()
	began := time.Now()
	res := parityExec(t, reg, tool, args)
	t.Logf("%s %v: %.1f s, error=%v: %s", tool, args, time.Since(began).Seconds(), res.IsError, res.ForLLM)
	return res
}

// spacedPage opens a page that has body and nothing else.
func spacedPage(t *testing.T, reg *tools.ToolRegistry, body string) {
	t.Helper()
	address, _ := newPageSite(t, map[string]http.HandlerFunc{"/": newPageHTML("Names", body)})
	parityNavigate(t, reg, address+"/")
}

// S-015.8: field and checkbox inside their labels, and a two-line label.
// S-015.9: outer spaces, a non-breaking space, and a spaced, multiline call.
// S-015.10: only the case-sensitive exact name among title, Title and Titles.
func TestName_SpacesOnThePageAndInTheCall(t *testing.T) {
	const values = `Array.from(document.querySelectorAll('input'), e => e.type === 'checkbox' ? String(e.checked) : e.value).join('|')`
	reg, _ := parityRegistry(t)

	for _, row := range []struct {
		what, body string
		args       map[string]any
		want       string
	}{
		{
			"field inside its label", `<label>Search plants <input></label>`,
			map[string]any{"role": "textbox", "name": "Search plants"}, "fern",
		},
		{
			"box inside its label", `<label><input type="checkbox"> Send me the newsletter</label>`,
			map[string]any{"role": "checkbox", "name": "Send me the newsletter"}, "true",
		},
		{
			"line break inside the label", "<label>Delivery\n      address <input></label>",
			map[string]any{"role": "textbox", "name": "Delivery address"}, "fern",
		},
		{
			"line break in the name itself", "<input aria-label=\"Delivery\n      address\">",
			map[string]any{"role": "textbox", "name": "Delivery address"}, "fern",
		},
		{
			"label on two lines", `<label>Delivery<br>address <input></label>`,
			map[string]any{"role": "textbox", "name": "Delivery address"}, "fern",
		},
		{
			"spaces at the ends of the name itself", `<input aria-label=" Search plants ">`,
			map[string]any{"role": "textbox", "name": "Search plants"}, "fern",
		},
		{
			"a space that doesn't break", `<input aria-label="Search&nbsp;plants">`,
			map[string]any{"role": "textbox", "name": "Search plants"}, "fern",
		},
		{
			"spaces in the call", `<input aria-label="Search plants">`,
			map[string]any{"role": "textbox", "name": "  Search \n plants "}, "fern",
		},
		{
			"spaces on both sides", `<label>Search plants <input></label>`,
			map[string]any{"role": "textbox", "name": "Search plants "}, "fern",
		},
		{
			"no role, field inside its label", `<label>Search plants <input></label>`,
			map[string]any{"name": "Search plants"}, "fern",
		},
		{
			"no role, line break in the name itself", "<input aria-label=\"Delivery\n      address\">",
			map[string]any{"name": "Delivery address"}, "fern",
		},
		{
			"no role, spaces in the call", `<label>Search plants <input></label>`,
			map[string]any{"name": " Search  plants "}, "fern",
		},
		{
			"another name with the same letters", `<label>title <input></label><label>Title <input></label><label>Titles <input></label>`,
			map[string]any{"role": "textbox", "name": "Title"}, "|fern|",
		},
		{
			"no role, another name with the same letters", `<label>title <input></label><label>Title <input></label><label>Titles <input></label>`,
			map[string]any{"name": "Title"}, "|fern|",
		},
	} {
		t.Run(row.what, func(t *testing.T) {
			spacedPage(t, reg, row.body)
			tool := "browser_type"
			if row.args["role"] == "checkbox" {
				tool = "browser_click"
			} else {
				row.args["text"] = "fern"
			}
			res := spacedCall(t, reg, tool, row.args)
			require.False(t, res.IsError, res.ForLLM)
			require.Equal(t, row.want, pageValue(t, reg, values))
		})
	}
}

// Names that differ in their letters stay different, however the page writes them.
func TestName_LettersStayAsTheyAre(t *testing.T) {
	reg, _ := parityRegistry(t)
	spacedPage(t, reg, `<label>Search plants <input></label>`)
	for _, name := range []string{"search plants", "Searchplants", "Search"} {
		res := spacedCall(t, reg, "browser_type", map[string]any{"role": "textbox", "name": name, "text": "fern"})
		require.True(t, res.IsError, res.ForLLM)
		require.Contains(t, res.ForLLM, "not found")
	}
	require.Equal(t, "", pageValue(t, reg, `document.querySelector('input').value`))
}

// S-015.11: two fields whose names differ only in spaces are listed and neither is filled.
func TestName_TwoFieldsWithTheSameWordsAreListed(t *testing.T) {
	reg, _ := parityRegistry(t)
	for what, row := range map[string]struct {
		second  string
		locator map[string]any
	}{
		"role and name": {"Amount \n paid ", map[string]any{"role": "textbox", "name": "Amount paid"}},
		// Without a role the browser compares, and it keeps the spaces at the ends.
		"name": {"Amount \n paid", map[string]any{"name": "Amount paid"}},
	} {
		t.Run(what, func(t *testing.T) {
			spacedPage(t, reg, `<input aria-label="Amount paid"><input aria-label="`+row.second+`">`)
			row.locator["text"] = "12"
			res := spacedCall(t, reg, "browser_type", row.locator)
			require.True(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, "2 elements match")
			require.Contains(t, res.ForLLM, "nothing was done: 0. ")
			require.Equal(t, "|", pageValue(t, reg, `Array.from(document.querySelectorAll('input'), e => e.value).join('|')`))
		})
	}
}

// The other tools find an element by its name in the same way.
func TestName_SpacesInEveryTool(t *testing.T) {
	reg, _ := parityRegistry(t)
	picture := filepath.Join(t.TempDir(), "cat.png")
	require.NoError(t, os.WriteFile(picture, []byte("png"), 0o600))

	for _, row := range []struct {
		tool, body string
		args       map[string]any
	}{
		{"browser_hover", `<label><input type="checkbox"> News</label>`, map[string]any{"role": "checkbox", "name": "News"}},
		{"browser_wait", `<label><input type="checkbox"> News</label>`, map[string]any{"role": "checkbox", "name": "News"}},
		{"browser_get_text", "<button aria-label=\"Pay \n now\">Pay now</button>", map[string]any{"role": "button", "name": "Pay now"}},
		{"browser_select_option", `<label>Size <select><option>S<option>M</select></label>`, map[string]any{"role": "combobox", "name": "Size", "label": "M"}},
		{"browser_press_key", `<label>Search plants <input></label>`, map[string]any{"role": "textbox", "name": "Search plants", "key": "a"}},
	} {
		t.Run(row.tool, func(t *testing.T) {
			spacedPage(t, reg, row.body)
			res := spacedCall(t, reg, row.tool, row.args)
			require.False(t, res.IsError, res.ForLLM)
		})
	}

	// An element that is there must not count as gone.
	t.Run("browser_wait gone", func(t *testing.T) {
		spacedPage(t, reg, `<label><input type="checkbox"> News</label>`)
		res := spacedCall(t, reg, "browser_wait",
			map[string]any{"role": "checkbox", "name": "News", "state": "gone", "timeout_ms": 1000})
		require.True(t, res.IsError, res.ForLLM)
		require.Contains(t, res.ForLLM, "still visible")
	})
}

// A name of nothing but spaces fits no element, not every element.
func TestName_OnlySpacesFitsNothing(t *testing.T) {
	reg, _ := parityRegistry(t)
	spacedPage(t, reg, `<button onclick="window.presses = 1"></button>`)
	for _, args := range []map[string]any{{"name": "  "}, {"role": "button", "name": "  "}} {
		res := spacedCall(t, reg, "browser_click", args)
		require.True(t, res.IsError, res.ForLLM)
		require.Contains(t, res.ForLLM, "not found")
	}
	require.EqualValues(t, 0, pageValue(t, reg, `window.presses || 0`))
}

// Two places read names: the search by name, and the script that ticks a box such as
// "Remember this device" before a code. The same spaces have to count in both.
func TestName_SpacesCountTheSameForTheRememberBox(t *testing.T) {
	for _, row := range []struct {
		what, name string
		fits       bool
	}{
		{"as it is", "Remember this device", true},
		{"spaces at the ends", "  Remember this device ", true},
		{"several spaces", "Remember   this  device", true},
		{"tab", "Remember\tthis device", true},
		{"line break", "Remember this\n      device", true},
		{"a space that doesn't break", "Remember\u00a0this\u00a0device", true},
		{"a narrow space that doesn't break", "Remember\u202fthis device", true},
		{"no space", "Rememberthis device", false},
		{"a mark without a width", "Remember\u200bthis device", false},
	} {
		t.Run(row.what, func(t *testing.T) {
			s := newSignInTest(t, `<form>`+rememberCodeField+`<input type="checkbox" id="r" aria-label="`+row.name+`"></form>`)
			require.Equal(t, row.name, s.eval(t, "document.querySelector('#r').getAttribute('aria-label')"), "the page holds the name as written here")

			found := spacedCall(t, s.registry, "browser_hover", map[string]any{"role": "checkbox", "name": rememberDeviceName})
			require.Equal(t, row.fits, !found.IsError, "search by name: %s", found.ForLLM)

			got := requireRememberFilled(t, rememberFill(t, s))
			if row.fits {
				requireRememberName(t, got, rememberDeviceName)
			} else {
				requireRememberName(t, got, "")
			}
			require.Equal(t, row.fits, s.eval(t, "String(document.querySelector('#r').checked)") == "true", "box before the code")
		})
	}
}
