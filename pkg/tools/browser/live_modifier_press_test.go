package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp/jsonv2"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	liveKeyAlt   = 1
	liveKeyCtrl  = 2
	liveKeyCmd   = 4
	liveKeyShift = 8
)

// These are the panel's DOM key, code, legacy keyCode and modifier mask,
// not native scan codes. Modifier keyup excludes the key being released.
var liveSinglePresses = []LiveInput{
	{Key: "Shift", Code: "ShiftLeft", KeyCode: 16, Modifiers: liveKeyShift},
	{Key: "Control", Code: "ControlLeft", KeyCode: 17, Modifiers: liveKeyCtrl},
	{Key: "Alt", Code: "AltLeft", KeyCode: 18, Modifiers: liveKeyAlt},
	{Key: "Meta", Code: "MetaLeft", KeyCode: 91, Modifiers: liveKeyCmd},
	{Key: "Escape", Code: "Escape", KeyCode: 27},
}

func TestLiveKeyCommandOmitsNativeVirtualKeyCode(t *testing.T) {
	cases := append(append([]LiveInput(nil), liveSinglePresses...),
		LiveInput{Key: "A", Code: "KeyA", KeyCode: 65, Text: "A", Modifiers: liveKeyShift},
		LiveInput{Key: "Enter", Code: "Enter", KeyCode: 13},
		LiveInput{Key: "ArrowLeft", Code: "ArrowLeft", KeyCode: 37},
	)
	for _, frame := range cases {
		for _, kind := range []string{"key_down", "key_up"} {
			t.Run(frame.Key+"/"+kind, func(t *testing.T) {
				frame := frame
				frame.Kind = kind
				typ, text := "rawKeyDown", frame.Text
				switch kind {
				case "key_down":
					// The Enter default-action contract adds CR even though the panel doesn't send text.
					if frame.Key == "Enter" {
						text = "\r"
					}
					if text != "" {
						typ = "keyDown"
					}
				case "key_up":
					typ, text = "keyUp", ""
					if frame.Code != "KeyA" {
						frame.Modifiers = 0
					}
				}
				action, err := buildInputAction(frame)
				require.NoError(t, err)
				wire := &recordingExecutor{}
				require.NoError(t, action.Do(context.Background(), wire))
				require.Equal(t, []string{"Input.dispatchKeyEvent"}, wire.methods)
				require.Len(t, wire.params, 1)
				raw, err := jsonv2.Marshal(wire.params[0], chromedp.DefaultMarshalOptions)
				require.NoError(t, err)
				var got map[string]any
				require.NoError(t, json.Unmarshal(raw, &got))
				assert.NotContains(t, got, "nativeVirtualKeyCode", "nativeVirtualKeyCode must be omitted: %s", raw)
				delete(got, "nativeVirtualKeyCode") // Report any other wire drift separately from the known bug.
				want := map[string]any{"type": typ, "key": frame.Key, "code": frame.Code, "windowsVirtualKeyCode": float64(frame.KeyCode)}
				if text != "" {
					want["text"] = text
				}
				if frame.Modifiers != 0 {
					want["modifiers"] = float64(frame.Modifiers)
				}
				require.Equal(t, want, got, "all other key fields must retain their meaning")
			})
		}
	}
}

func TestLiveSinglePressDoesNotRepeatInChrome(t *testing.T) {
	f := newLiveKeyPage(t, true)
	for _, key := range liveSinglePresses {
		t.Run(key.Key, func(t *testing.T) {
			f.eval(t, `document.querySelector('#field').focus()`)
			read := watchTabInputEvents(t, f.tab)
			f.down(t, key)
			time.Sleep(time.Second) // One physical press held for the regression's one-second window.
			f.up(t, key, 0)
			time.Sleep(300 * time.Millisecond) // Include any queued repeats or duplicate releases.
			assertLiveKeyEvents(t, read(), key.Code, 1)
		})
	}
}

// Independent DOM oracles: value, both selection endpoints, focus and submit
// count. No JavaScript listener implements any editing action for Chrome.
const liveKeyPageHTML = `<!doctype html>
<style>input, textarea { font: 16px monospace; width: 360px }</style>
<form id="form"><input id="field"><button type="submit" tabindex="-1">Send</button></form>
<input id="next"><textarea id="lines" rows="3"></textarea>
<script>
window.submissions = 0;
document.querySelector('#form').addEventListener('submit', e => { e.preventDefault(); window.submissions++; });
</script>`

type liveKeyPage struct {
	wheel *parityWheel
	tab   context.Context
	tabID string
}

func newLiveKeyPage(t *testing.T, live bool) liveKeyPage {
	t.Helper()
	w := newControlParityWheel(t)
	w.regAgent = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(w.regAgent, newOperatorResolver(w.mgr), true, t.TempDir(), true))
	url := a16PageServer(t).serveAt(t, "/live-key-page", liveKeyPageHTML)
	sharedSuccessfulResult(t, w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": url}))
	if live {
		w.personCaptureReady(t)
		w.personInput(t, LiveInput{Kind: "mouse_move", X: 1, Y: 1, HasXY: true})
	}
	id := testTabIDAt(w.mgr, w.mgr.OperatorSessionID(), 0)
	require.NotEmpty(t, id)
	return liveKeyPage{wheel: w, tab: w.personTabCtx(t), tabID: id}
}

func (p liveKeyPage) eval(t *testing.T, script string) {
	t.Helper()
	require.NoError(t, runTab(p.tab, evaluateScript(script, nil)))
}

func (p liveKeyPage) placeCaret(t *testing.T, id, value string, caret int) {
	t.Helper()
	b, err := json.Marshal(value)
	require.NoError(t, err)
	p.eval(t, fmt.Sprintf(`(() => {const el = document.getElementById(%q); el.value = %s; el.focus(); el.setSelectionRange(%d, %d);})()`, id, b, caret, caret))
}

type liveFieldState struct {
	Value string `json:"value"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

func (p liveKeyPage) field(t *testing.T, id string) liveFieldState {
	t.Helper()
	script := fmt.Sprintf(`(() => {const el = document.getElementById(%q); return {value: el.value, start: el.selectionStart, end: el.selectionEnd};})()`, id)
	return readPage[liveFieldState](t, p.tab, script)
}

func (p liveKeyPage) checkField(t *testing.T, id string, want liveFieldState) {
	t.Helper()
	require.Equal(t, want, p.field(t, id), "value and selection in %s", id)
}

// Acknowledgement means Chrome accepted the command, not that its editing
// action has settled in the page. Keep the exact oracle and the last state.
func (p liveKeyPage) waitForField(t *testing.T, id string, want liveFieldState) {
	t.Helper()
	ctx, cancel := context.WithTimeout(p.tab, 2*time.Second)
	defer cancel()
	script := fmt.Sprintf(`(() => {const el = document.getElementById(%q); return {value: el.value, start: el.selectionStart, end: el.selectionEnd};})()`, id)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var got liveFieldState
	for {
		var state liveFieldState
		err := runTab(ctx, evaluateScript(script, &state))
		if err == nil {
			got = state
			if got == want {
				return
			}
		} else if ctx.Err() == nil {
			require.NoError(t, err, "reading %s while waiting for the page", id)
		}
		select {
		case <-ctx.Done():
			require.Equal(t, want, got, "settled value and selection in %s", id)
			return
		case <-ticker.C:
		}
	}
}

func watchLiveEditingEvents(t *testing.T, p liveKeyPage) {
	t.Helper()
	p.eval(t, `(() => {
	  window.liveEditingEvents = [];
	  for (const type of ['keydown', 'keyup', 'beforeinput', 'input', 'mousedown', 'mouseup', 'click']) {
	    document.addEventListener(type, e => {
	      window.liveEditingEvents.push({type, key: e.key, code: e.code, keyCode: e.keyCode,
	        ctrl: e.ctrlKey, alt: e.altKey, shift: e.shiftKey, altGraph: e.getModifierState?.('AltGraph'),
	        data: e.data, inputType: e.inputType, x: e.clientX, y: e.clientY, target: e.target.id});
	    }, true);
	  }
	})()`)
	t.Cleanup(func() {
		t.Logf("page editing events: %s", readPage[string](t, p.tab, `JSON.stringify(window.liveEditingEvents)`))
	})
}

func (p liveKeyPage) send(t *testing.T, frame LiveInput) {
	t.Helper()
	frame.TabID = p.tabID
	require.NoError(t, p.wheel.mgr.Live().Input(p.wheel.mgr.OperatorSessionID(), "person", frame), "%s %s", frame.Kind, frame.Key)
}

func (p liveKeyPage) down(t *testing.T, frame LiveInput) {
	t.Helper()
	frame.Kind = "key_down"
	p.send(t, frame)
}

func (p liveKeyPage) up(t *testing.T, frame LiveInput, remaining int) {
	t.Helper()
	frame.Kind, frame.Text, frame.Modifiers = "key_up", "", remaining
	p.send(t, frame)
}

func (p liveKeyPage) tap(t *testing.T, frame LiveInput) {
	t.Helper()
	p.down(t, frame)
	p.up(t, frame, frame.Modifiers)
}

func assertLiveKeyEvents(t *testing.T, got []string, code string, presses int) {
	t.Helper()
	down, up := "keydown:"+code, "keyup:"+code
	counts := map[string]int{}
	for _, event := range got {
		counts[event]++
	}
	assert.Equal(t, map[string]int{down: presses, up: 1}, counts, "DOM transitions for %s", code)
	if len(got) > 0 {
		assert.Equal(t, down, got[0], "first event")
		assert.Equal(t, up, got[len(got)-1], "last event")
	}
	t.Logf("DOM %s: %d keydown, %d keyup", code, counts[down], counts[up])
}

var liveTextEditingCases = []struct {
	id, value, key string
	start, code    int
	want           liveFieldState
}{
	{"field", "abcde", "Backspace", 2, 8, liveFieldState{"acde", 1, 1}},
	{"field", "abcde", "Delete", 2, 46, liveFieldState{"abde", 2, 2}},
	{"field", "abcde", "ArrowLeft", 2, 37, liveFieldState{"abcde", 1, 1}},
	{"field", "abcde", "ArrowRight", 2, 39, liveFieldState{"abcde", 3, 3}},
	{"lines", "abcd\nefgh\nijkl", "ArrowUp", 7, 38, liveFieldState{"abcd\nefgh\nijkl", 2, 2}},
	{"lines", "abcd\nefgh\nijkl", "ArrowDown", 7, 40, liveFieldState{"abcd\nefgh\nijkl", 12, 12}},
}

func TestLiveKeyEditingAndPanelRepeatsInChrome(t *testing.T) {
	f := newLiveKeyPage(t, true)
	for _, tc := range liveTextEditingCases {
		t.Run(tc.key, func(t *testing.T) {
			f.placeCaret(t, tc.id, tc.value, tc.start)
			f.tap(t, LiveInput{Key: tc.key, Code: tc.key, KeyCode: tc.code})
			f.checkField(t, tc.id, tc.want)
		})
	}
	t.Run("intentional repeats", func(t *testing.T) {
		f.placeCaret(t, "field", "", 0)
		read := watchTabInputEvents(t, f.tab)
		key := LiveInput{Key: "b", Code: "KeyB", KeyCode: 66, Text: "b"}
		// The panel forwards the initial keydown and one identical frame for each
		// browser repeat event; there is no separate repeat flag on the wire.
		for range 4 {
			f.down(t, key)
			time.Sleep(40 * time.Millisecond)
		}
		f.up(t, key, 0)
		assertLiveKeyEvents(t, read(), "KeyB", 4)
		f.checkField(t, "field", liveFieldState{"bbbb", 4, 4})
	})
	t.Run("Enter submits and Tab moves focus", func(t *testing.T) {
		f.placeCaret(t, "field", "ready", 5)
		f.tap(t, LiveInput{Key: "Enter", Code: "Enter", KeyCode: 13})
		require.Equal(t, 1, readPage[int](t, f.tab, "window.submissions"), "Enter submits the form once")
		f.tap(t, LiveInput{Key: "Tab", Code: "Tab", KeyCode: 9})
		require.Equal(t, "next", readPage[string](t, f.tab, "document.activeElement.id"), "Tab focuses the next field")
	})
}

func TestLiveKeySelectionShortcutsAndComposedTextInChrome(t *testing.T) {
	f := newLiveKeyPage(t, true)
	t.Run("Shift letter arrow and click", func(t *testing.T) {
		f.placeCaret(t, "field", "abcd", 1)
		shift := liveSinglePresses[0]
		f.down(t, shift)
		f.tap(t, LiveInput{Key: "X", Code: "KeyX", KeyCode: 88, Text: "X", Modifiers: liveKeyShift})
		f.checkField(t, "field", liveFieldState{"aXbcd", 2, 2})
		f.tap(t, LiveInput{Key: "ArrowLeft", Code: "ArrowLeft", KeyCode: 37, Modifiers: liveKeyShift})
		f.checkField(t, "field", liveFieldState{"aXbcd", 1, 2})
		f.placeCaret(t, "field", "abcd", 1)
		watchLiveEditingEvents(t, f)
		// The wide field's center is to the right of the text. A click there
		// normally collapses selection; Shift+click must extend it to the end.
		at := readPage[position](t, f.tab, `(() => {const r = document.querySelector('#field').getBoundingClientRect(); return {x: r.x + r.width / 2, y: r.y + r.height / 2};})()`)
		for _, kind := range []string{"mouse_down", "mouse_up"} {
			f.send(t, LiveInput{Kind: kind, Button: "left", X: at.X, Y: at.Y, HasXY: true, Modifiers: liveKeyShift})
		}
		f.up(t, shift, 0)
		f.waitForField(t, "field", liveFieldState{"abcd", 1, 4})
	})
	t.Run("Option or AltGr text", func(t *testing.T) {
		f.placeCaret(t, "field", "", 0)
		watchLiveEditingEvents(t, f)
		// German layout examples: the panel sends the composed DOM character,
		// not a character that the remote browser has to reconstruct from a code.
		option := liveSinglePresses[2]
		atCode, atVK := "KeyL", 76
		if runtime.GOOS != "darwin" {
			option = LiveInput{Key: "AltGraph", Code: "AltRight", KeyCode: 225, Modifiers: liveKeyCtrl | liveKeyAlt}
			atCode, atVK = "KeyQ", 81
		}
		f.down(t, option)
		f.tap(t, LiveInput{Key: "@", Code: atCode, KeyCode: atVK, Text: "@", Modifiers: option.Modifiers})
		f.tap(t, LiveInput{Key: "€", Code: "KeyE", KeyCode: 69, Text: "€", Modifiers: option.Modifiers})
		f.up(t, option, 0)
		f.waitForField(t, "field", liveFieldState{"@€", 2, 2})
	})
	// Client payloads do not depend on the OS running the server. Exercise
	// both forms against the real Chrome on each host.
	for _, tc := range []struct {
		name string
		held LiveInput
		text LiveInput
	}{
		{"Mac Option text", liveSinglePresses[2], LiveInput{Key: "@", Code: "KeyL", KeyCode: 76, Text: "@", Modifiers: liveKeyAlt}},
		{"AltGraph text without modifier bits", LiveInput{Key: "AltGraph", Code: "AltRight", KeyCode: 225}, LiveInput{Key: "@", Code: "KeyQ", KeyCode: 81, Text: "@"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.placeCaret(t, "field", "", 0)
			f.down(t, tc.held)
			f.tap(t, tc.text)
			f.up(t, tc.held, 0)
			f.waitForField(t, "field", liveFieldState{"@", 1, 1})
		})
	}
	t.Run("Ctrl Alt K without text remains a shortcut", func(t *testing.T) {
		f.placeCaret(t, "field", "", 0)
		f.eval(t, `(() => {
		  const field = document.querySelector('#field');
		  const seen = window.shortcutEvents = [];
		  for (const type of ['keydown', 'keyup']) {
		    field.addEventListener(type, e => {
		      if (e.code === 'KeyK') seen.push([e.type, e.key, e.code, e.ctrlKey, e.altKey]);
		    });
		  }
		  for (const type of ['beforeinput', 'input']) field.addEventListener(type, e => seen.push([e.type]));
		})()`)
		ctrl, alt := liveSinglePresses[1], liveSinglePresses[2]
		const ctrlAlt = liveKeyCtrl | liveKeyAlt
		alt.Modifiers = ctrlAlt
		f.down(t, ctrl)
		f.down(t, alt)
		f.tap(t, LiveInput{Key: "k", Code: "KeyK", KeyCode: 75, Modifiers: ctrlAlt})
		f.up(t, alt, liveKeyCtrl)
		f.up(t, ctrl, 0)
		time.Sleep(300 * time.Millisecond) // Observe anything queued after the last release.
		want := [][]any{
			{"keydown", "k", "KeyK", true, true},
			{"keyup", "k", "KeyK", true, true},
		}
		require.Equal(t, want, readPage[[][]any](t, f.tab, "window.shortcutEvents"), "Ctrl+Alt+K must reach the field as a shortcut without text input")
		f.checkField(t, "field", liveFieldState{"", 0, 0})
	})
}

func TestAgentKeyStrokesAndEditingInChrome(t *testing.T) {
	f := newLiveKeyPage(t, false)
	press := func(t *testing.T, key string) {
		t.Helper()
		sharedSuccessfulResult(t, f.wheel.exec(t, f.wheel.regAgent, parityTurnAgent, "browser_press_key", map[string]any{"key": key}))
	}
	for _, tc := range liveTextEditingCases {
		t.Run(tc.key, func(t *testing.T) {
			f.placeCaret(t, tc.id, tc.value, tc.start)
			press(t, tc.key)
			f.checkField(t, tc.id, tc.want)
		})
	}
	t.Run("Shift plus letter and Escape each send one stroke", func(t *testing.T) {
		f.placeCaret(t, "field", "", 0)
		read := watchTabInputEvents(t, f.tab)
		press(t, "Shift+A")
		press(t, "Escape")
		time.Sleep(300 * time.Millisecond)
		got := read()
		t.Logf("agent DOM events: %v", got)
		require.Equal(t, []string{"keydown:ShiftLeft", "keydown:KeyA", "keyup:KeyA", "keyup:ShiftLeft", "keydown:Escape", "keyup:Escape"}, got)
		f.checkField(t, "field", liveFieldState{"A", 1, 1})
	})
	for _, mod := range []string{"Control", "Alt", "Meta"} {
		t.Run(mod+" chord releases once", func(t *testing.T) {
			read := watchTabInputEvents(t, f.tab)
			// Modifiers alone aren't tool strokes. Hold each through a non-editing key.
			press(t, mod+"+F2")
			time.Sleep(300 * time.Millisecond)
			code := mod + "Left"
			require.Equal(t, []string{"keydown:" + code, "keydown:F2", "keyup:F2", "keyup:" + code}, read())
		})
	}
	t.Run("literal text and named keys", func(t *testing.T) {
		f.placeCaret(t, "field", "", 0)
		// The tool takes complete strokes (not hold/repeat packets) and accepts
		// already-composed characters, rather than an AltGr layout transition.
		for _, key := range []string{"b", "b", "@", "€"} {
			press(t, key)
		}
		f.checkField(t, "field", liveFieldState{"bb@€", 4, 4})
		press(t, "Tab")
		require.Equal(t, "next", readPage[string](t, f.tab, "document.activeElement.id"), "Tab focuses the next field")
	})
}
