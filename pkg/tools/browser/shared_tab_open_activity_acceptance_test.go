package browser

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 3 §13: the same link can be clicked by either caller, but only a
// person's click can make the agent see a person_acted note on the new tab.
func TestSharedNewTabActivityNamesTheCallerThatActuallyClicked(t *testing.T) {
	for _, person := range []bool{false, true} {
		name := "agent click"
		if person {
			name = "person click"
		}
		t.Run(name, func(t *testing.T) {
			w := newSharedTypingPage(t)
			pages := a16PageServer(t)
			target := pages.serveAt(t, "/opened", `<!doctype html><p id="ready">New tab</p>`)
			address := pages.serveAt(t, "/opener", `<!doctype html><a id="open" href="/opened" target="_blank">Open</a>
				<button id="touch" onclick="this.dataset.used='yes'">Stay here</button>`)
			sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{"url": address}))
			read := func(selector string) map[string]any {
				t.Helper()
				return sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": selector}))
			}
			opening := read("#open")
			require.Equal(t, "Open", opening["text"])
			require.NotContains(t, opening, "person_acted", "no person acted during setup")
			if person {
				button := spotOn(t, w.personTabCtx(t), "open").own
				w.personClickAt(t, button.X, button.Y)
			} else {
				// Real person activity in the opener must not leak into the
				// new tab. The person's click deliberately does not open it.
				opener := w.personTabCtx(t)
				button := spotOn(t, opener, "touch").own
				w.personClickAt(t, button.X, button.Y)
				var used string
				require.NoError(t, runTab(opener, evaluateScript(`document.querySelector('#touch').dataset.used`, &used)))
				require.Equal(t, "yes", used, "the person's click landed in the opener only")
				clicked := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#open"}))
				assert.NotContains(t, clicked, "person_acted", "the agent's own click must not report a person")
			}
			require.Eventually(t, func() bool {
				tabs, active, err := w.mgr.ListTabs(w.mgr.OperatorSessionID())
				return err == nil && len(tabs) == 2 && active == 1 && tabs[active].URL == target
			}, 5*time.Second, 20*time.Millisecond, "the real new tab must be active before the agent reads it")
			body := read("#ready")
			assert.Equal(t, "New tab", body["text"])
			if person {
				assert.Equal(t, fmt.Sprintf(sharedPersonReadNote, target), body["person_acted"], "a person's own link click must be reported on the new tab")
			} else {
				assert.NotContains(t, body, "person_acted", "reading a tab the agent opened must not report a person")
			}
			assert.NotContains(t, read("#ready"), "person_acted", "the note must not repeat")
		})
	}
}
