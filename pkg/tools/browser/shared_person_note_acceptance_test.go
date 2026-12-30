package browser

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	sharedPersonNoteText = "A person has used the browser since you last looked at the page (open now: %s)"
	sharedPersonNote     = sharedPersonNoteText + ", so look at it again before you go on."
	sharedPersonReadNote = sharedPersonNoteText + "."
)

func TestSharedBrowserReportsPersonActivityOnNextResult(t *testing.T) {
	for _, step := range []string{"agent click", "page read", "page read after recording start"} {
		t.Run(step, func(t *testing.T) {
			w := newSharedTypingPage(t)
			tab := w.personTabCtx(t)
			var address string
			require.NoError(t, runTab(tab, evaluateScript("location.href", &address)))
			require.Contains(t, address, "/shared-typing")
			read := func() *tools.ToolResult {
				return w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#clicks"})
			}
			click := func() *tools.ToolResult {
				return w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#start"})
			}
			require.Equal(t, "0", sharedSuccessfulResult(t, read())["text"], "the agent must first see the untouched page")
			button := spotOn(t, tab, "start").own
			w.personClickAt(t, button.X, button.Y)
			var clicks string
			require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &clicks)))
			require.Equal(t, "1", clicks, "the actual panel click must reach the page before the next agent call")

			if step == "page read after recording start" {
				record := func(action string) *tools.ToolResult {
					return w.exec(t, w.regAgent, parityTurnAgent, "browser_screenshot", map[string]any{"record": action})
				}
				started := record("start")
				require.Equal(t, true, sharedSuccessfulResult(t, started)["success"], "recording really started")
				t.Cleanup(func() { require.Equal(t, true, sharedSuccessfulResult(t, record("stop"))["success"]) })
				assert.NotContains(t, started.ForLLM, `"person_acted"`, "the recording command must not consume the pending note")
			}

			var next *tools.ToolResult
			wantClicks, wantNote := "1", sharedPersonReadNote
			if step == "agent click" {
				next, wantClicks, wantNote = click(), "2", sharedPersonNote
			} else {
				next = read()
				require.Equal(t, wantClicks, sharedSuccessfulResult(t, next)["text"], "the read still delivers the current page contents")
			}
			body := sharedSuccessfulResult(t, next)
			assert.Equal(t, fmt.Sprintf(wantNote, address), body["person_acted"], "the next result must tell the agent once, with the address it just used")
			assert.Equal(t, 1, strings.Count(next.ForLLM, `"person_acted"`), "the next result must carry exactly one note")
			// Use a write, not another read, to detect a delayed or repeated note.
			assert.NotContains(t, sharedSuccessfulResult(t, click()), "person_acted", "no later call repeats the note without a new person input")
			if wantClicks == "1" {
				wantClicks = "2"
			} else {
				wantClicks = "3"
			}
			require.Equal(t, wantClicks, sharedSuccessfulResult(t, read())["text"], "all requested agent clicks really ran")
		})
	}
}

func sharedSuccessfulResult(t *testing.T, result *tools.ToolResult) map[string]any {
	t.Helper()
	require.NotNil(t, result)
	require.Nil(t, result.Deferred, "person input must not defer the agent: %s", result.ForLLM)
	require.False(t, result.IsError, "%s", result.ForLLM)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &body), "the result must remain usable: %s", result.ForLLM)
	return body
}
