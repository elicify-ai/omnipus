package browser

// parity_s006_keys_test.go — FR-006 "Keys" acceptance tests (spec §FR-006,
// scenarios S-006.1 to S-006.6).
//
// Oracles come from the spec's scenario table:
//   S-006.1  Ctrl+A then type x without clear → the field contains exactly "x"
//   S-006.2  F5, ?, ArrowUp, Ctrl+Shift+K one by one → the page prints exactly
//            these with their held keys; no key stays down
//   S-006.3  Ctrl+C then Ctrl+V in the text area → the text area contains
//            "hello"
//   S-006.4  Ctrl+X; Ctrl+Z; redo → empty; "hello"; empty
//   S-006.5  press "Entr" → M-17, naming "Enter"
//   S-006.6  press Ctrl+T with one tab → still one tab; the result names
//            browser_open_tab
//
// Plus one unnumbered case: selecting with
// the keyboard (Shift+End; Shift+ArrowLeft three times) and typing "x" over
// the selection at once → exactly "x" / "Hello wox" (FR-006 with FR-039).
//
// M-17: "the key \"<key>\" is unknown. Did you mean <names>?"
//
// Today's browser_press_key sends a CLOSED set of names (Enter, Tab, Escape,
// Backspace, Delete, arrows, Home, End, PageUp, PageDown): every letter key
// (Ctrl+A/C/C/V/X/Z/Y), F5 and "?" is refused, and the unknown-key refusal
// carries no "Did you mean" suggestion — so S-006.1 to S-006.4 fail today
// because the letter keys are refused, S-006.5 because the refusal text
// differs, S-006.6 because the result does not name browser_open_tab.

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityKeysPage navigates to /keys and returns the fixture server.
func parityKeysPage(t *testing.T, registry *tools.ToolRegistry) *browserpages.Server {
	t.Helper()
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/keys"))
	return srv
}

// parityKeyField reads an /keys field's value through browser_get_text.
func parityKeyField(t *testing.T, registry *tools.ToolRegistry, sel string) string {
	t.Helper()
	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": sel})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading %s must succeed; got: %s", sel, res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	return text
}

// TestParity_S006_1_SelectAllThenType_ReplacesSelection: focus in the field
// with "hello", press Ctrl+A, then type "x" WITHOUT clear — the field
// contains exactly "x" (spec S-006.1).
func TestParity_S006_1_SelectAllThenType_ReplacesSelection(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityKeysPage(t, registry)

	res := parityExec(t, registry, "browser_press_key",
		map[string]any{"key": "Ctrl+A", "selector": "#in"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "press_key must accept Ctrl+A (spec S-006.1); got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#in", "text": "x", "clear": false})
	require.False(t, res.IsError, "typing x must succeed; got: %s", res.ForLLM)

	require.Equal(t, "x", parityKeyField(t, registry, "#in"),
		"the select-all replaced the selection: the field holds exactly x (spec S-006.1)")
}

// TestParity_S006_2_NamedKeysAndCombos_PrintedWithHeldKeys presses F5, "?",
// ArrowUp and Ctrl+Shift+K one by one: the page records exactly these keys
// with their held keys, and every key comes back up (spec S-006.2).
func TestParity_S006_2_NamedKeysAndCombos_PrintedWithHeldKeys(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityKeysPage(t, registry)

	press := func(t *testing.T, key string) {
		t.Helper()
		res := parityExec(t, registry, "browser_press_key",
			map[string]any{"key": key})
		require.NotNil(t, res)
		require.False(t, res.IsError, "press_key must accept %q (spec S-006.2); got: %s", key, res.ForLLM)
	}
	press(t, "F5")
	press(t, "?")
	press(t, "ArrowUp")
	press(t, "Ctrl+Shift+K")

	recs := srv.Of("key")
	require.NotEmpty(t, recs, "the page recorded the key events")
	// The records are printed so a red run shows exactly which keys and held
	// modifiers the tool sent — the row's test-vs-product decision reads
	// them, not its failure text (S-006.2).
	t.Logf("S-006.2 key records: %+v", recs)

	// Exactly these keys, with their held keys (spec S-006.2). A REAL
	// keyboard gives the key's shifted character: "?" arrives with Shift
	// held, and Ctrl+Shift+K arrives as key "K" with Ctrl and Shift held —
	// the page prints what a person's press prints (S-006.2; the tool must send the person's keys, not
	// the unshifted name). "Ctrl" in a combo means the computer's MAIN
	// shortcut key (spec FR-006): Ctrl on Linux and Windows, Cmd on macOS —
	// so on macOS the record's meta flag is the held main key
	// (S-006.2).
	wantMeta := runtime.GOOS == "darwin"
	var sawF5, sawQMarkShift, sawArrowUp, sawCtrlShiftK bool
	for _, r := range recs {
		if r.Str("type") != "keydown" {
			continue
		}
		switch r.Str("key") {
		case "F5":
			sawF5 = true
		case "?":
			sawQMarkShift = r.Bool("shift")
		case "ArrowUp":
			sawArrowUp = true
		case "K":
			if wantMeta {
				sawCtrlShiftK = r.Bool("meta") && r.Bool("shift")
			} else {
				sawCtrlShiftK = r.Bool("ctrl") && r.Bool("shift")
			}
		}
	}
	require.True(t, sawF5, "F5 was pressed and recorded")
	require.True(t, sawQMarkShift, "? was pressed with Shift held")
	require.True(t, sawArrowUp, "ArrowUp was pressed and recorded")
	require.True(t, sawCtrlShiftK, "K was pressed with the main shortcut key and Shift held (the person's key, FR-006)")

	// No key stays down: every keydown has its keyup.
	keyups := map[string]bool{}
	for _, r := range recs {
		if r.Str("type") == "keyup" {
			keyups[r.Str("key")] = true
		}
	}
	for _, key := range []string{"F5", "ArrowUp", "K"} {
		require.True(t, keyups[key], "%s came back up — no key stays down (spec S-006.2)", key)
	}
}

// TestParity_S006_3_CopyPaste_InHeadless: "hello" selected, Ctrl+C, then
// Ctrl+V in the text area — the text area contains "hello" (spec S-006.3).
func TestParity_S006_3_CopyPaste_InHeadless(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityKeysPage(t, registry)

	exec := func(t *testing.T, key, sel string) {
		t.Helper()
		args := map[string]any{"key": key}
		if sel != "" {
			args["selector"] = sel
		}
		res := parityExec(t, registry, "browser_press_key", args)
		require.NotNil(t, res)
		require.False(t, res.IsError, "press_key %s must succeed (spec S-006.3); got: %s", key, res.ForLLM)
	}
	exec(t, "Ctrl+A", "#in")
	exec(t, "Ctrl+C", "#in")
	exec(t, "Ctrl+V", "#area")

	require.Equal(t, "hello", parityKeyField(t, registry, "#area"),
		"the clipboard round-trip works in headless Chrome (spec S-006.3)")
}

// TestParity_S006_4_CutUndoRedo: Ctrl+X empties the field, Ctrl+Z brings
// "hello" back, redo empties it again (spec S-006.4: "Empty; hello; empty").
// The spec names only "redo" — the tool's own redo chord (Ctrl+Shift+Z) is
// used; a different chord is a spec gap to name, not a test to weaken.
func TestParity_S006_4_CutUndoRedo(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityKeysPage(t, registry)

	exec := func(t *testing.T, key string) {
		t.Helper()
		res := parityExec(t, registry, "browser_press_key",
			map[string]any{"key": key, "selector": "#in"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "press_key %s must succeed (spec S-006.4); got: %s", key, res.ForLLM)
	}

	exec(t, "Ctrl+A")
	exec(t, "Ctrl+X")
	require.Equal(t, "", parityKeyField(t, registry, "#in"), "after cut the field is empty")

	exec(t, "Ctrl+Z")
	require.Equal(t, "hello", parityKeyField(t, registry, "#in"), "after undo the field holds hello")

	exec(t, "Ctrl+Shift+Z")
	require.Equal(t, "", parityKeyField(t, registry, "#in"), "after redo the field is empty again")
}

// TestParity_S006_5_UnknownKeyNamesEnter: "Entr" is not a key name — refused
// with M-17, and the suggestion names "Enter" (spec S-006.5).
func TestParity_S006_5_UnknownKeyNamesEnter(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityKeysPage(t, registry)

	res := parityExec(t, registry, "browser_press_key",
		map[string]any{"key": "Entr"})
	wantRefusal(t, res, "browser_press_key",
		`the key "Entr" is unknown`, "Did you mean", "Enter")
}

// TestParity_S006_6_CtrlTDoesNotOpenATab: Ctrl+T is not sent to Chrome as a
// new-tab chord — still one tab, and the result names browser_open_tab
// (spec S-006.6).
func TestParity_S006_6_CtrlTDoesNotOpenATab(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityKeysPage(t, registry)

	res := parityExec(t, registry, "browser_press_key",
		map[string]any{"key": "Ctrl+T"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "Ctrl+T is refused with guidance, not an error crash; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_open_tab",
		"the result names browser_open_tab as the way to open a tab (spec S-006.6)")

	res = parityExec(t, registry, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "listing tabs must succeed; got: %s", res.ForLLM)
	require.Equal(t, 1, strings.Count(res.ForLLM, "url"),
		"still exactly one tab after Ctrl+T; got: %s", res.ForLLM)
}

// TestParity_S006_SelectWithKeysThenType_ReplacesTheSelection — selecting
// with the keyboard and typing over it (one Shift case had no test). The
// expected values are FR-006's key rules and
// FR-039's at-once typing, read from the spec, not from the program. In the
// field with "Hello world":
//
//	Home, Shift+End, then "x" at once  -> the field holds exactly "x";
//	End, Shift+ArrowLeft three times, then "x" at once -> "Hello wox".
//
// Typing without clear over a selection replaces it, the rule S-006.1 pins
// for Ctrl+A; here the selection is made the way a person makes it, with
// held keys. The page's own records prove the selection keys went down with
// Shift held (FR-006: the page prints keys with their held keys) and came
// back up, and that the typing was one input event (FR-039: text put in at
// once is one input). Shift+End selects in Chrome on Linux and macOS alike;
// if a macOS Chrome ever changes that, the substitute is Shift+ArrowRight
// pressed to the end — none seen, and this comment is where it gets named.
func TestParity_S006_SelectWithKeysThenType_ReplacesTheSelection(t *testing.T) {
	registry, _ := parityRegistry(t)

	press := func(t *testing.T, key string) {
		t.Helper()
		res := parityExec(t, registry, "browser_press_key",
			map[string]any{"key": key, "selector": "#selword"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "press_key must accept %q; got: %s", key, res.ForLLM)
	}

	t.Run("Home then Shift+End selects all, x replaces it", func(t *testing.T) {
		srv := parityKeysPage(t, registry)
		base := len(srv.Of("key"))
		press(t, "Home")
		press(t, "Shift+End")

		res := parityExec(t, registry, "browser_type",
			map[string]any{"selector": "#selword", "text": "x", "clear": false})
		require.False(t, res.IsError, "typing x must succeed; got: %s", res.ForLLM)

		require.Equal(t, "x", parityKeyField(t, registry, "#selword"),
			"the keyboard selection was replaced by the typing: the field holds exactly x (FR-006, FR-039)")

		down, up := selectionKeys(t, srv, base, "End")
		require.Equal(t, 1, down, "End went down once with Shift held (the person's key, FR-006)")
		require.Equal(t, 1, up, "End came back up — no key stays down (FR-006)")
		oneInputEvent(t, srv, "selword", "the typing over the selection")
	})

	t.Run("End then Shift+ArrowLeft three times, x replaces the last three", func(t *testing.T) {
		srv := parityKeysPage(t, registry)
		base := len(srv.Of("key"))
		press(t, "End")
		press(t, "Shift+ArrowLeft")
		press(t, "Shift+ArrowLeft")
		press(t, "Shift+ArrowLeft")

		res := parityExec(t, registry, "browser_type",
			map[string]any{"selector": "#selword", "text": "x", "clear": false})
		require.False(t, res.IsError, "typing x must succeed; got: %s", res.ForLLM)

		require.Equal(t, "Hello wox", parityKeyField(t, registry, "#selword"),
			"only the selected last three characters were replaced: the field holds Hello wox (FR-006, FR-039)")

		down, up := selectionKeys(t, srv, base, "ArrowLeft")
		require.Equal(t, 3, down, "ArrowLeft went down three times with Shift held (FR-006)")
		require.Equal(t, 3, up, "every ArrowLeft came back up (FR-006)")
		oneInputEvent(t, srv, "selword", "the typing over the selection")
	})
}

// selectionKeys counts, since base, the keydowns of key that carried Shift
// and the keyups of it, on the /keys page's own record.
func selectionKeys(t *testing.T, srv *browserpages.Server, base int, key string) (down, up int) {
	t.Helper()
	for _, r := range srv.Of("key")[base:] {
		if r.Str("target") != "selword" || r.Str("key") != key {
			continue
		}
		switch r.Str("type") {
		case "keydown":
			if r.Bool("shift") {
				down++
			}
		case "keyup":
			up++
		}
	}
	return down, up
}

// oneInputEvent asserts the typing put its text in at once: exactly one
// input event on the field (FR-039).
func oneInputEvent(t *testing.T, srv *browserpages.Server, fieldID, what string) {
	t.Helper()
	inputs := 0
	for _, r := range srv.Of("edit") {
		if r.Str("type") == "input" && r.Str("target") == fieldID {
			inputs++
		}
	}
	require.Equal(t, 1, inputs, "%s must be one input event, text put in at once (FR-039)", what)
}
