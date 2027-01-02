package browser

import (
	"context"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// pressShortcut holds the shortcut key of the system the browser runs on, Cmd
// on macOS and Ctrl elsewhere, and presses the letter.
func pressShortcut(t *testing.T, ctx context.Context, letter string, shift bool) {
	t.Helper()
	hold := LiveInput{Kind: "key_down", Key: "Control", Code: "ControlLeft", KeyCode: 17, Modifiers: 2}
	if runtime.GOOS == "darwin" {
		hold = LiveInput{Kind: "key_down", Key: "Meta", Code: "MetaLeft", KeyCode: 91, Modifiers: 4}
	}
	upper := letter[0] - 'a' + 'A'
	press := LiveInput{Kind: "key_down", Key: letter, Code: "Key" + string(upper), KeyCode: int(upper), Modifiers: hold.Modifiers}
	if shift {
		press.Key, press.Modifiers = string(upper), hold.Modifiers|8
	}
	release := press
	release.Kind = "key_up"
	let := hold
	let.Kind, let.Modifiers = "key_up", 0
	sendLiveInput(t, ctx, hold, press, release, let)
}

// TestLiveInput_RealPage_EditingShortcuts checks what each shortcut does to the
// text of a page. Every case prepares the page by script, so none depends on
// another shortcut, except that copying is only visible by pasting.
func TestLiveInput_RealPage_EditingShortcuts(t *testing.T) {
	_, ctx := openRealPage(t, "shortcut-page", `<textarea id="f" rows="4"></textarea>`)
	const value = `document.getElementById("f").value`
	prepare := func(t *testing.T, script string) {
		t.Helper()
		require.True(t, readPage[bool](t, ctx, `(() => {
			const old = document.getElementById("f"), f = old.cloneNode();
			old.replaceWith(f); f.value = "one two"; f.focus();
			`+script+`
			return document.activeElement === f;
		})()`))
	}

	t.Run("select all", func(t *testing.T) {
		prepare(t, `f.setSelectionRange(3, 3);`)
		pressShortcut(t, ctx, "a", false)
		require.Equal(t, "one two", readPage[string](t, ctx,
			`(() => {const f = document.getElementById("f"); return f.value.slice(f.selectionStart, f.selectionEnd)})()`))
	})
	t.Run("copy and paste", func(t *testing.T) {
		prepare(t, `f.setSelectionRange(0, 3);`)
		pressShortcut(t, ctx, "c", false)
		require.Equal(t, "one two", readPage[string](t, ctx, value), "copying changed the text")
		readPage[bool](t, ctx, `(() => {document.getElementById("f").setSelectionRange(7, 7); return true})()`)
		pressShortcut(t, ctx, "v", false)
		require.Equal(t, "one twoone", readPage[string](t, ctx, value))
	})
	t.Run("cut", func(t *testing.T) {
		prepare(t, `f.setSelectionRange(3, 7);`)
		pressShortcut(t, ctx, "x", false)
		require.Equal(t, "one", readPage[string](t, ctx, value))
		pressShortcut(t, ctx, "v", false)
		require.Equal(t, "one two", readPage[string](t, ctx, value), "the cut text was not kept for pasting")
	})
	t.Run("undo", func(t *testing.T) {
		prepare(t, `f.setSelectionRange(7, 7); document.execCommand("insertText", false, "!");`)
		require.Equal(t, "one two!", readPage[string](t, ctx, value))
		pressShortcut(t, ctx, "z", false)
		require.Equal(t, "one two", readPage[string](t, ctx, value))
	})
	t.Run("redo", func(t *testing.T) {
		prepare(t, `f.setSelectionRange(7, 7); document.execCommand("insertText", false, "!"); document.execCommand("undo");`)
		require.Equal(t, "one two", readPage[string](t, ctx, value))
		pressShortcut(t, ctx, "z", true)
		require.Equal(t, "one two!", readPage[string](t, ctx, value))
	})
	t.Run("a plain letter stays a letter", func(t *testing.T) {
		prepare(t, `f.setSelectionRange(7, 7);`)
		sendLiveInput(t, ctx, LiveInput{Kind: "key_down", Key: "a", Code: "KeyA", KeyCode: 65, Text: "a"},
			LiveInput{Kind: "key_up", Key: "a", Code: "KeyA", KeyCode: 65})
		require.Equal(t, "one twoa", readPage[string](t, ctx, value))
	})
}
