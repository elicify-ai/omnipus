package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Not knowing what holds the focus after a key must not look like nothing holding it.
func TestPressKey_FocusThatCannotBeRead(t *testing.T) {
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/focus", `<!doctype html><input id="field" autofocus><script>
field.onkeyup = () => Object.defineProperty(document, 'activeElement', {
	get() { const end = Date.now() + 6000; while (Date.now() < end) {} }
});
</script>`))
	res := parityExec(t, registry, "browser_press_key", map[string]any{"key": "a"})
	require.False(t, res.IsError, res.ForLLM)
	got := decodeJSON(t, res.ForLLM)
	require.Contains(t, got, "person_check", "the page was busy: %s", res.ForLLM)
	require.NotContains(t, got, "focused_element", res.ForLLM)
}
