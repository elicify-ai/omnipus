package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// typePage has one field of each kind. seen lists the events that each got, and
// sent is what the form held when the page sent it.
const typePage = `<!doctype html><html><body>
<form onsubmit="event.preventDefault(); sent.push(line.value)"><input id="line"></form>
<input id="other"><input id="number" type="number"><textarea id="area"></textarea>
<div id="rich" contenteditable="true" style="min-height: 20px"></div>
<script>
var seen = {}, sent = [];
document.querySelectorAll('input, textarea, div').forEach(function (el) {
  seen[el.id] = [];
  ['keydown', 'keypress', 'input', 'keyup'].forEach(function (kind) {
    el.addEventListener(kind, function () { seen[el.id].push(kind); });
  });
});
</script></body></html>`

func openTypePage(t *testing.T) (registry *tools.ToolRegistry, value func(js string) string) {
	t.Helper()
	registry, _ = parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/type", typePage))
	return registry, func(js string) string {
		t.Helper()
		res := parityExec(t, registry, "browser_evaluate", map[string]any{"js": js})
		require.False(t, res.IsError, res.ForLLM)
		text, _ := decodeJSON(t, res.ForLLM)["result"].(string)
		return text
	}
}

func typeInto(t *testing.T, registry *tools.ToolRegistry, args map[string]any) map[string]any {
	t.Helper()
	res := parityExec(t, registry, "browser_type", args)
	require.False(t, res.IsError, res.ForLLM)
	return decodeJSON(t, res.ForLLM)
}

// A text goes in at once: the page gets one input event and no key.
func TestType_AtOnce_OneInputEventNoKeys(t *testing.T) {
	for _, tc := range []struct{ name, field, text string }{
		{"short", "line", "Anna Zażółć 😀"},
		{"over 100 characters", "line", strings.Repeat("0123456789", 12)},
		{"a number", "number", "12.5"},
		{"a text area", "area", "one line"},
		{"an editable part of the page", "rich", "one line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry, value := openTypePage(t)
			require.NotContains(t, typeInto(t, registry, map[string]any{"selector": "#" + tc.field, "text": tc.text}), "shows")
			require.Equal(t, tc.text, value(tc.field+".value || "+tc.field+".innerText"))
			require.Equal(t, "input", value("seen."+tc.field+".join()"))
		})
	}
}

// Line breaks arrive as they are, without the Enter key.
func TestType_AtOnce_LineBreaks(t *testing.T) {
	const text = "first\nsecond\n\nfourth"
	for field, lines := range map[string]string{
		"area": "area.value", "rich": "[...rich.childNodes].map(n => n.textContent).join('\\n')",
	} {
		t.Run(field, func(t *testing.T) {
			registry, value := openTypePage(t)
			require.NotContains(t, typeInto(t, registry, map[string]any{"selector": "#" + field, "text": text}), "shows")
			require.Equal(t, text, value(lines))
			require.NotContains(t, value("seen."+field+".join()"), "key")
		})
	}
}

func TestType_AtOnce_EveryFieldOfAForm(t *testing.T) {
	registry, value := openTypePage(t)
	typeInto(t, registry, map[string]any{"fields": []any{
		map[string]any{"selector": "#line", "text": "Anna"},
		map[string]any{"selector": "#other", "text": "Nowak"},
		map[string]any{"selector": "#area", "text": "a\nb"},
	}})
	require.Equal(t, "Anna|Nowak|a\nb", value("[line.value, other.value, area.value].join('|')"))
	require.Equal(t, "input|input", value("[seen.line, seen.other].join('|')"))
}

// slowly presses one key for each character, alone and in a form.
func TestType_Slowly_OneKeyForEachCharacter(t *testing.T) {
	const three = "keydown,keypress,input,keyup,keydown,keypress,input,keyup,keydown,keypress,input,keyup"
	registry, value := openTypePage(t)
	typeInto(t, registry, map[string]any{"selector": "#line", "text": "abc", "slowly": true})
	typeInto(t, registry, map[string]any{"slowly": true, "fields": []any{
		map[string]any{"selector": "#other", "text": "xyz"},
	}})
	require.Equal(t, "abc|xyz", value("line.value + '|' + other.value"))
	require.Equal(t, three, value("seen.line.join()"))
	require.Equal(t, three, value("seen.other.join()"))
}

// A line break is text: a field with one line shows a space for it, and nothing is
// sent. Only slowly presses Enter.
func TestType_LineBreakInOneLineField(t *testing.T) {
	registry, value := openTypePage(t)
	res := typeInto(t, registry, map[string]any{"selector": "#line", "text": "a\nb"})
	require.Equal(t, "a b", res["shows"])
	require.Equal(t, "a b, sent 0 times", value("line.value + ', sent ' + sent.length + ' times'"))
	typeInto(t, registry, map[string]any{"selector": "#line", "text": "Anna\r\n", "clear": true, "slowly": true})
	require.Equal(t, "Anna, sent 1 times", value("sent.join() + ', sent ' + sent.length + ' times'"))
}

// One field says what it holds when the page changed the text, but never a password.
func TestType_OneField_SaysWhatItShows(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/upper", `<!doctype html>
<input id="code" oninput="value = value.toUpperCase()">
<input id="secret" type="password" oninput="value = value.toUpperCase()">
<input id="refuses" oninput="value = ''"><input id="search">`))
	require.Equal(t, "AB", typeInto(t, registry, map[string]any{"selector": "#code", "text": "ab"})["shows"])
	require.NotContains(t, typeInto(t, registry, map[string]any{"selector": "#code", "text": "CD"}), "shows")
	require.NotContains(t, typeInto(t, registry, map[string]any{"selector": "#secret", "text": "ab"}), "shows")

	shows, given := typeInto(t, registry, map[string]any{"selector": "#refuses", "text": "Anna"})["shows"]
	require.True(t, given, "the field ignored the text, and the result has to say so")
	require.Empty(t, shows)
	require.Equal(t, "query", typeInto(t, registry, map[string]any{"selector": "#search", "text": "query\n"})["shows"])
}

// A stored login goes in as a whole, so slowly is refused before anything is typed.
func TestType_Slowly_WithSavedLogin_IsRefused(t *testing.T) {
	const refusal = "browser_type: slowly and saved_login can't be used together. Nothing was done."
	registry, value := openTypePage(t)
	for _, args := range []map[string]any{
		{"selector": "#line", "saved_login": "password", "slowly": true},
		{"slowly": true, "fields": []any{
			map[string]any{"selector": "#other", "text": "Anna"},
			map[string]any{"selector": "#line", "saved_login": "password"},
		}},
	} {
		res := parityExec(t, registry, "browser_type", args)
		require.True(t, res.IsError, res.ForLLM)
		require.Equal(t, refusal, res.ForLLM)
	}
	require.Equal(t, "|", value("line.value + '|' + other.value"))
}

func TestFormFill_TimeIsUpWhileTypingSlowly(t *testing.T) {
	ff := &formFill{tool: "browser_type", dialog: dialogWatch{ctx: t.Context()}}
	field := func(typed int) *formField {
		return &formField{what: "text", text: "Zażółć", typed: typed, sent: true}
	}
	require.Equal(t, "browser_type: the time was up after 4 of 6 characters. "+
		"They are in the field; type the rest in another call, without clear",
		ff.reason(field(4), context.DeadlineExceeded))
	// A text that goes in at once may have arrived or not.
	require.Equal(t, "browser_type: the page stopped answering while the field was filled. "+
		"Look at the page before you repeat it", ff.reason(field(0), context.DeadlineExceeded))
}
