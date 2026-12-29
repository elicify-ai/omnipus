package browser

// parity_s050_dialog_test.go — FR-050's dialog rows S-050.13 to S-050.16:
// an input that makes the page open a dialog ends at once — the input is
// done, and the result names the dialog (spec FR-050, the message list).
// Expected values come from the spec (browser-agent-parity-spec.md, FR-050,
// S-050.13 to S-050.16, messages M-93, M-94, M-95) — never from today's
// behaviour.
//
//	M-93: "The page opened a <kind> dialog saying \"<text>\". The tab is
//	      blocked until you answer it with browser_handle_dialog."
//	M-94: "Only the first of the two clicks went out."
//	M-95: "The drag stopped there and did not reach its target."
//
//   S-050.13  a dialog opens on the first of two clicks; on the start of a
//             drag; on a key (three) → M-93 with M-94; M-93 with M-95 and
//             the button is up; M-93 without focused_element
//   S-050.14  the third of five fields opens a dialog when it is filled;
//             type fields → not an error, M-93; 1 to 3 listed as filled,
//             4 and 5 "not tried"
//   S-050.15  a click opens a new tab and a dialog → the result names both;
//             the dialog that was named is answered
//   S-050.16  a dialog is open already → a further click is refused, naming
//             the dialog; nothing was clicked
//
// Every page serves its beacons to the same server the page comes from, so
// the server's counters decide what the page itself saw.

import (
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const s050DoubleClickHTML = `<!doctype html><html><body>
<button id="dbl" onclick="navigator.sendBeacon('/record?id=dbl'); alert('First?')">double</button>
</body></html>`

const s050DragHTML = `<!doctype html><html><head><style>
#grab, #drop { position: absolute; top: 120px; width: 160px; height: 60px; }
#grab { left: 40px; background: #ddd; }
#drop { left: 420px; background: #dfd; }
</style></head><body>
<div id="grab">grab</div>
<div id="drop">drop</div>
<script>
  window.addEventListener('mousedown', function (e) {
    if (e.target.id === 'grab') { navigator.sendBeacon('/record?id=grabdown'); alert('Hold?'); }
  }, true);
  window.addEventListener('mouseup', function (e) {
    navigator.sendBeacon('/record?id=' + (e.target.id === 'drop' ? 'drop' : 'grabup'));
  }, true);
</script>
</body></html>`

const s050KeyHTML = `<!doctype html><html><body>
<input id="kbd" onkeydown="alert('Locked?')">
</body></html>`

const s050FormHTML = `<!doctype html><html><body>
<input id="f1"><input id="f2"><input id="f3" oninput="if (this.value.length >= 3) alert('Checked?')"><input id="f4"><input id="f5">
</body></html>`

const s050PopHTML = `<!doctype html><html><body>
<button id="pop" onclick="window.open('/s5015-popped'); alert('Opened?')">pop</button>
</body></html>`

const s050PoppedHTML = `<!doctype html><html><body>popped</body></html>`

const s050TwoHTML = `<!doctype html><html><body>
<button id="first" onclick="navigator.sendBeacon('/record?id=first'); alert('Held?')">first</button>
<button id="innocent" onclick="navigator.sendBeacon('/record?id=innocent')">innocent</button>
</body></html>`

// TestS050_13_DialogEndsTheInput_AtOnce — three cases: a dialog on the first
// of two clicks, on the start of a drag, on a key. Each call ends at once,
// is not an error, and names the dialog; the parts the input did not get are
// named too (spec S-050.13). RED on a tree that waits through the blocked
// page: the call would fail on its timeout instead of naming the dialog, or
// stay silent about the parts that never went out.
func TestS050_13_DialogEndsTheInput_AtOnce(t *testing.T) {
	t.Run("a dialog on the first of two clicks", func(t *testing.T) {
		registry, _ := parityRegistry(t)
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/s5013-dbl", s050DoubleClickHTML))

		res := parityExec(t, registry, "browser_click",
			map[string]any{"selector": "#dbl", "count": 2})
		require.NotNil(t, res)
		require.False(t, res.IsError,
			"the first click went out: the call is done, not failed (spec S-050.13); got: %s", res.ForLLM)
		m := decodeJSON(t, res.ForLLM)
		dialog, _ := m["dialog"].(string)
		require.Contains(t, dialog, `The page opened a alert dialog saying "First?"`,
			"M-93 names kind and text; got: %s", res.ForLLM)
		require.Contains(t, dialog, "The tab is blocked until you answer it with browser_handle_dialog.",
			"M-93 names the verb that clears it; got: %s", res.ForLLM)
		require.Contains(t, dialog, "Only the first of the two clicks went out.",
			"M-94 names the part that did not go out; got: %s", res.ForLLM)
		require.Equal(t, 1, pages.clickCount("dbl"), "the page saw the one click that went out")
	})

	t.Run("a dialog on the start of a drag", func(t *testing.T) {
		registry, _ := parityRegistry(t)
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/s5013-drag", s050DragHTML))

		res := parityExec(t, registry, "browser_click",
			map[string]any{"selector": "#grab", "drag_to": map[string]any{"selector": "#drop"}})
		require.NotNil(t, res)
		require.False(t, res.IsError,
			"the press went out: the call is done, not failed (spec S-050.13); got: %s", res.ForLLM)
		m := decodeJSON(t, res.ForLLM)
		dialog, _ := m["dialog"].(string)
		require.Contains(t, dialog, `The page opened a alert dialog saying "Hold?"`,
			"M-93 names kind and text; got: %s", res.ForLLM)
		require.Contains(t, dialog, "The drag stopped there and did not reach its target.",
			"M-95 names the part that did not go out; got: %s", res.ForLLM)

		// The button is up: the release waits behind the dialog and arrives
		// once it is answered. The record travels from the page to the server
		// after the answer, so it is awaited, not read at once (the
		// read at once saw no record yet). Once it is there, the release sat
		// at the grab point and never on the target.
		hd := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
		require.False(t, hd.IsError, "answering the dialog must succeed; got: %s", hd.ForLLM)
		require.Eventually(t, func() bool {
			return pages.clickCount("grabup") >= 1
		}, 3*time.Second, 50*time.Millisecond,
			"the mouse button was let go: the page saw the release after the dialog was answered (spec S-050.13)")
		require.Equal(t, 1, pages.clickCount("grabup"),
			"the release is one record: the button went up once (spec S-050.13)")
		require.Equal(t, 0, pages.clickCount("drop"),
			"the drag never reached its target (spec S-050.13)")
	})

	t.Run("a dialog on a key", func(t *testing.T) {
		registry, _ := parityRegistry(t)
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/s5013-key", s050KeyHTML))

		res := parityExec(t, registry, "browser_press_key",
			map[string]any{"selector": "#kbd", "key": "a"})
		require.NotNil(t, res)
		require.False(t, res.IsError,
			"the key went out: the call is done, not failed (spec S-050.13); got: %s", res.ForLLM)
		m := decodeJSON(t, res.ForLLM)
		dialog, _ := m["dialog"].(string)
		require.Contains(t, dialog, `The page opened a alert dialog saying "Locked?"`,
			"M-93 names kind and text; got: %s", res.ForLLM)
		_, hasFocus := m["focused_element"]
		require.False(t, hasFocus,
			"the page cannot say what holds the focus while its dialog is open: no focused_element (spec S-050.13)")
	})
}

// TestS050_14_FormFields_DialogAtTheThird_ListsFilledAndNotTried — five
// fields; the third opens a dialog as it is filled. The call is not an
// error, names the dialog, and lists fields 1 to 3 as filled and fields 4
// and 5 as not tried (spec S-050.14). RED on a tree that fails the whole
// call on the dialog: the agent would repeat all five fields and type into
// filled fields a second time.
func TestS050_14_FormFields_DialogAtTheThird_ListsFilledAndNotTried(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s5014-form", s050FormHTML))

	res := parityExec(t, registry, "browser_type",
		map[string]any{"fields": []any{
			map[string]any{"selector": "#f1", "text": "one"},
			map[string]any{"selector": "#f2", "text": "two"},
			map[string]any{"selector": "#f3", "text": "abc"},
			map[string]any{"selector": "#f4", "text": "four"},
			map[string]any{"selector": "#f5", "text": "five"},
		}})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"fields 1 to 3 were filled: the call is done, not failed (spec S-050.14); got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	dialog, _ := m["dialog"].(string)
	require.Contains(t, dialog, `The page opened a alert dialog saying "Checked?"`,
		"M-93 names kind and text; got: %s", res.ForLLM)
	require.Contains(t, dialog, "3 of 5 fields were filled before that.",
		"the dialog note says how far the form got; got: %s", res.ForLLM)

	list, _ := m["fields"].([]any)
	require.Len(t, list, 5, "the result lists every field (spec S-050.14)")
	for i := 0; i < 3; i++ {
		f, _ := list[i].(map[string]any)
		require.Equal(t, "filled", f["state"],
			"field %d was filled before the dialog (spec S-050.14); got: %s", i+1, res.ForLLM)
	}
	for i := 3; i < 5; i++ {
		f, _ := list[i].(map[string]any)
		require.Equal(t, "not tried", f["state"],
			"field %d was not tried (spec S-050.14); got: %s", i+1, res.ForLLM)
	}
}

// TestS050_15_ClickOpensNewTabAndDialog_NamesBoth_DialogAnswered — one click
// opens a new tab and a dialog; the result names both, and the dialog that
// was named is the one the answer names back (spec S-050.15). RED on a tree
// that reports only one of the two effects: the agent would miss the new tab
// or keep working on a blocked tab.
func TestS050_15_ClickOpensNewTabAndDialog_NamesBoth_DialogAnswered(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	pages.serveAt(t, "/s5015-popped", s050PoppedHTML)
	parityNavigate(t, registry, pages.serveAt(t, "/s5015-pop", s050PopHTML))

	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#pop"})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"the click is done: it names the dialog (spec S-050.15); got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	dialog, _ := m["dialog"].(string)
	require.Contains(t, dialog, `The page opened a alert dialog saying "Opened?"`,
		"M-93 names kind and text; got: %s", res.ForLLM)
	require.Equal(t, true, m["opened_new_tab"],
		"the result names the new tab (spec S-050.15); got: %s", res.ForLLM)
	newURL, _ := m["new_tab_url"].(string)
	require.Contains(t, newURL, "/s5015-popped",
		"the result names the new tab's address (spec S-050.15); got: %s", res.ForLLM)

	hd := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, hd.IsError, "answering the dialog must succeed; got: %s", hd.ForLLM)
	hm := decodeJSON(t, hd.ForLLM)
	answer, _ := hm["dialog"].(map[string]any)
	require.Equal(t, "alert", answer["type"],
		"the answer names the kind that was named (spec S-050.15); got: %s", hd.ForLLM)
	require.Equal(t, "Opened?", answer["message"],
		"the dialog that was named is the one answered (spec S-050.15); got: %s", hd.ForLLM)
}

// TestS050_16_DialogAlreadyOpen_ClickRefused_NamesIt_NothingClicked — with a
// dialog open, a further click is refused, naming the dialog and the verb
// that clears it, and nothing was clicked (spec S-050.16). RED on a tree
// that clicks into a blocked page and reports a timeout as an ordinary
// failure without the dialog.
func TestS050_16_DialogAlreadyOpen_ClickRefused_NamesIt_NothingClicked(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s5016-two", s050TwoHTML))

	first := parityExec(t, registry, "browser_click", map[string]any{"selector": "#first"})
	require.False(t, first.IsError,
		"the first click is done and names its dialog; got: %s", first.ForLLM)

	// The refusal comes back at once, within one second (spec: the input ends
	// at once).
	res := s050WithinSeconds(t, func() *tools.ToolResult {
		return parityExec(t, registry, "browser_click", map[string]any{"selector": "#innocent"})
	}, time.Second, "the refused click")
	require.True(t, res.IsError,
		"a click on a tab whose dialog is open is refused (spec S-050.16); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "the tab is blocked by",
		"the refusal names the blocked tab; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `a alert dialog saying "Held?"`,
		"the refusal names the dialog; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_handle_dialog",
		"the refusal names the verb that clears it; got: %s", res.ForLLM)
	require.Equal(t, 0, pages.clickCount("innocent"),
		"nothing was clicked: the other button has no record (spec S-050.16)")

	// While the dialog is open, both always-working calls work: the tab list,
	// and the answer that clears the dialog (spec's blocked-tools table).
	tabs := parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.False(t, tabs.IsError, "the tab list works while the dialog is open; got: %s", tabs.ForLLM)
	hd := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, hd.IsError, "answering the dialog works; got: %s", hd.ForLLM)
	require.Nil(t, mgr.PendingDialogOn(testSessionID), "the dialog is answered")
}

// s050TypeDialogHTML: one field that opens an alert on its input event, and
// one that opens it when the third key goes down (spec S-050.26).
const s050TypeDialogHTML = `<!doctype html><html><body>
<input id="by-input" oninput="alert('Input?')">
<input id="by-key">
<script>
(function () {
  var n = 0;
  var el = document.getElementById('by-key');
  el.addEventListener('keydown', function () {
    n++;
    if (n === 3) alert('Third?');
  });
})();
</script>
</body></html>`

// TestS050_26_TypeIntoDialogFields_AtOnceAndSlowly_CountMatchesField — a
// field that opens an alert on its input event, typed at once; one that
// opens it when the third key goes down, typed with slowly: true. Not an
// error, M-93 both times; the first field holds the whole text; the second
// holds exactly as many characters as the result says (spec S-050.26). RED
// on a tree that still presses one key per character: the alert would fire
// on the first letter and the first field would not hold the whole text.
func TestS050_26_TypeIntoDialogFields_AtOnceAndSlowly_CountMatchesField(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s5026-type", s050TypeDialogHTML))

	// The input event fires once the whole text is in: the call is done,
	// not failed, and it names the dialog.
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#by-input", "text": "abcdef"})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"the text went in: the call is done, not failed (spec S-050.26); got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	dialog, _ := m["dialog"].(string)
	require.Contains(t, dialog, `The page opened a alert dialog saying "Input?"`,
		"M-93 names kind and text; got: %s", res.ForLLM)
	require.Contains(t, dialog, "The tab is blocked until you answer it with browser_handle_dialog.",
		"M-93 names the verb that clears it; got: %s", res.ForLLM)

	// The field is read after the answer: the page's own script is paused
	// while the dialog stands.
	hd := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, hd.IsError, "answering the dialog must succeed; got: %s", hd.ForLLM)
	require.Equal(t, "abcdef", formValue(t, registry, "#by-input"),
		"the field holds the whole text (spec S-050.26)")

	// The third keydown opens the alert mid-typing: the call is still done,
	// names the dialog, and says how many characters were typed.
	res = parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#by-key", "text": "abcdef", "slowly": true})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"the keys that went out are done: the call is not failed (spec S-050.26); got: %s", res.ForLLM)
	m = decodeJSON(t, res.ForLLM)
	dialog, _ = m["dialog"].(string)
	require.Contains(t, dialog, `The page opened a alert dialog saying "Third?"`,
		"M-93 names kind and text; got: %s", res.ForLLM)
	cm := regexp.MustCompile(`(\d+) of 6 characters`).FindStringSubmatch(res.ForLLM)
	require.NotNil(t, cm,
		"the result says how many characters were typed; got: %s", res.ForLLM)
	said, err := strconv.Atoi(cm[1])
	require.NoError(t, err, "the typed count; got: %q", cm[1])

	hd = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
	require.False(t, hd.IsError, "answering the dialog must succeed; got: %s", hd.ForLLM)
	require.Equal(t, said, len(formValue(t, registry, "#by-key")),
		"the field holds exactly as many characters as the result says (spec S-050.26): result says %d, field holds %q",
		said, formValue(t, registry, "#by-key"))
}
