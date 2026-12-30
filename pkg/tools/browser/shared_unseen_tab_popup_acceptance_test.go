package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 5 §15.8: a real panel click opens a tab. A screenshot that still
// read the opener while the link's prerequisite was delayed cannot count
// as a look at the later popup.
func TestSharedClickRefusesTheTabOpenedByThePerson(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		name := "immediate link"
		if delayed {
			name = "screenshot while opening is delayed"
		}
		t.Run(name, func(t *testing.T) {
			w := newSharedTypingPage(t)
			request := make(chan struct{}, 1)
			allow := make(chan struct{})
			release := sync.OnceFunc(func() { close(allow) })
			mux := http.NewServeMux()
			mux.HandleFunc("/opener", func(rw http.ResponseWriter, _ *http.Request) {
				rw.Header().Set("Content-Type", "text/html")
				if delayed {
					_, _ = fmt.Fprint(rw, `<!doctype html><button id="open" onclick="fetch('/ready').then(() => { const child = window.open('/popup', '_blank'); this.dataset.popup = child ? 'opened' : 'blocked'; })">Open</button>`)
					return
				}
				_, _ = fmt.Fprint(rw, `<!doctype html><a id="open" href="/popup" target="_blank">Open</a>`)
			})
			mux.HandleFunc("/ready", func(rw http.ResponseWriter, r *http.Request) {
				select {
				case request <- struct{}{}:
				case <-r.Context().Done():
					return
				}
				select {
				case <-allow:
					rw.WriteHeader(http.StatusNoContent)
				case <-r.Context().Done():
				}
			})
			mux.HandleFunc("/popup", func(rw http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(rw, sharedTypingPage) })
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			defer release()
			opener, popup := srv.URL+"/opener", srv.URL+"/popup"
			look := func(tool string, args map[string]any) map[string]any {
				return sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, tool, args))
			}
			look("browser_navigate", map[string]any{"url": opener})
			require.Equal(t, "Open", look("browser_get_text", map[string]any{"selector": "#open"})["text"])
			button := spotOn(t, w.personTabCtx(t), "open").own
			w.personClickAt(t, button.X, button.Y)
			if delayed {
				select {
				case <-request:
				case <-time.After(6 * time.Second):
					t.Fatal("the person did not begin opening the popup")
				}
				shot := w.exec(t, w.regAgent, parityTurnAgent, "browser_screenshot", map[string]any{})
				require.False(t, shot.IsError, shot.ForLLM)
				require.Nil(t, shot.Deferred)
				require.NotEmpty(t, shot.ArtifactTags)
				require.Equal(t, opener, decodeFirstJSON(t, shot.ForLLM)["url"], "the intervening screenshot actually saw the opener")
				oldTab := w.personTabCtx(t)
				release()
				var popupState string
				require.Eventually(t, func() bool {
					err := runTab(oldTab, evaluateScript(`document.querySelector('#open').dataset.popup || ''`, &popupState))
					return err == nil && popupState != ""
				}, 5*time.Second, 20*time.Millisecond, "the clicked page must attempt to create a window after the screenshot")
				require.Equal(t, "opened", popupState, "Chrome must actually create a window in the delayed fixture")
			}
			newTab := sharedLookWaitForPopup(t, w, popup)
			out := w.exec(t, w.regAgent, parityTurnAgent, "browser_click", sharedLookClickArgs())
			assert.Equal(t, "0", sharedLookClicks(t, newTab), "a click in the unseen popup must not reach Chrome")
			requireSharedLookRefusal(t, "browser_click", popup, out)
		})
	}
}

// Round 5 §15.9: Chrome opens a real late popup without human input. This
// is not a new person-selected page and therefore needs no special refusal.
func TestSharedPageOpenedPopupDoesNotTriggerPersonSwitchRefusal(t *testing.T) {
	w := newSharedTypingPage(t)
	pages := a16PageServer(t)
	popup := pages.serveAt(t, "/popup", sharedTypingPage)
	opener := pages.serveAt(t, "/opener", sharedTypingPage)
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{"url": opener}))
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_click", sharedLookClickArgs()))
	original := w.personTabCtx(t)
	require.Equal(t, "1", sharedLookClicks(t, original), "the agent was the last actor")
	// A page script, not a panel input or another agent call, opens the popup.
	require.NoError(t, runTab(original, evaluateScript(`void window.open('/popup', '_blank')`, nil)))
	newTab := sharedLookWaitForPopup(t, w, popup)
	out := w.exec(t, w.regAgent, parityTurnAgent, "browser_click", sharedLookClickArgs())
	sharedSuccessfulResult(t, out)
	assert.Equal(t, "1", sharedLookClicks(t, newTab))
	assert.Equal(t, "1", sharedLookClicks(t, original), "the allowed click reached the popup, not its opener")
}
func sharedLookWaitForPopup(t *testing.T, w *parityWheel, address string) context.Context {
	t.Helper()
	require.Eventually(t, func() bool {
		tabs, active, err := w.mgr.ListTabs(w.mgr.OperatorSessionID())
		return err == nil && len(tabs) == 2 && active == 1 && tabs[active].URL == address
	}, 5*time.Second, 20*time.Millisecond, "the popup must be the live Chrome tab")
	tab := w.personTabCtx(t)
	require.Equal(t, address, sharedTargetAddress(t, tab))
	return tab
}
