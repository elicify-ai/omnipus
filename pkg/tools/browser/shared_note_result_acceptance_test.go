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

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 4 §14: a person's switch to B does not follow the agent's own
// link to C. Both the click result and the first read describe C.
func TestSharedPersonSwitchDoesNotMarkTheAgentsPopup(t *testing.T) {
	w := newSharedTypingPage(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	pages := a16PageServer(t)
	popup := pages.serveAt(t, "/popup", `<p id="marker">C</p>`)
	opener := pages.serveAt(t, "/opener", `<a id="open" target="_blank" href="/popup">Open C</a>
		<button id="stay" onclick="this.dataset.used='yes'">Stay on B</button>`)
	firstID := testTabIDAt(m, sid, 0)
	result := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": opener}))
	secondID, ok := result["tab_id"].(string)
	require.True(t, ok)
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_switch_tab", map[string]any{"tab_id": firstID}))
	read := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#clicks"}))
	require.Equal(t, "0", read["text"], "the agent's last look was in A")
	_, err := m.SwitchTabContext(context.Background(), sid, secondID)
	require.NoError(t, err)
	m.PersonActedInTabs(sid)
	b := w.personTabCtx(t)
	require.Equal(t, opener, sharedTargetAddress(t, b))
	// Round 5 requires a look before the agent can click a newly selected tab.
	// Put fresh person activity on B after that look, so a leak into C is still observable.
	looked := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#open"}))
	require.Equal(t, "Open C", looked["text"])
	stay := spotOn(t, b, "stay").own
	w.personClickAt(t, stay.X, stay.Y)
	var used string
	require.NoError(t, runTab(b, evaluateScript("document.querySelector('#stay').dataset.used", &used)))
	require.Equal(t, "yes", used, "fresh person input reached B without switching tabs")
	clicked := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#open"}))
	require.Equal(t, popup, clicked["new_tab_url"], "the agent's click, not the person, opened C")
	assert.NotContains(t, clicked, "person_acted", "C must not inherit B's activity")
	out := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#marker"}))
	assert.Equal(t, "C", out["text"])
	assert.NotContains(t, out, "person_acted")
}

func TestSharedBackgroundTabCloseDoesNotAddANote(t *testing.T) {
	w := newSharedTypingPage(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	firstID := testTabIDAt(m, sid, 0)
	address := a16PageServer(t).serveAt(t, "/left-open", `<p id="marker">Still open</p>`)
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": address}))
	read := func() map[string]any {
		return sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#marker"}))
	}
	require.Equal(t, "Still open", read()["text"])
	tabs, active, err := m.CloseTabContext(context.Background(), sid, firstID)
	require.NoError(t, err)
	m.PersonActedInTabs(sid)
	require.Len(t, tabs, 1)
	require.Equal(t, address, tabs[active].URL)
	body := read()
	assert.Equal(t, "Still open", body["text"])
	assert.NotContains(t, body, "person_acted", "closing a background tab does not mark the unchanged front tab")
}

// Chrome does not complete navigation until the loopback page's image is
// released. The person types through the live panel before the agent's tool
// returns; the real page value proves that it was the newly opened tab.
func TestSharedNewTabReportsPersonTypingBeforeItsFirstResult(t *testing.T) {
	w := newSharedTypingPage(t)
	sent, finish := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(finish) })
	mux := http.NewServeMux()
	mux.HandleFunc("/new", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(rw, `<input id="marker" autofocus><script>document.querySelector('#marker').focus()</script><img src="/hold">`)
	})
	mux.HandleFunc("/hold", func(rw http.ResponseWriter, r *http.Request) {
		select {
		case sent <- struct{}{}:
		case <-finish:
		case <-r.Context().Done():
		}
		select {
		case <-finish:
			rw.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	defer unblock()
	address := server.URL + "/new"
	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": address})
	}()
	select {
	case <-sent:
	case early := <-done:
		t.Fatalf("the agent finished before the new target requested its held resource: %s", early.ForLLM)
	case <-time.After(6 * time.Second):
		t.Fatal("the new target did not load the fixture")
	}
	tab := w.personTabCtx(t)
	require.Equal(t, address, sharedTargetAddress(t, tab))
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#marker').focus()", nil)))
	w.personTypes(t, "typed by the person")
	var value string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#marker').value", &value)))
	require.Equal(t, "typed by the person", value, "real panel input landed in the new tab before the result")
	select {
	case early := <-done:
		t.Fatalf("the agent reported the result before the held resource was released: %s", early.ForLLM)
	default:
	}
	unblock()
	select {
	case result := <-done:
		body := sharedSuccessfulResult(t, result)
		require.Equal(t, address, body["url"])
		assert.Equal(t, fmt.Sprintf(sharedPersonNote, address), body["person_acted"])
	case <-time.After(6 * time.Second):
		t.Fatal("the open result did not arrive after the resource was released")
	}
	next := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#marker"}))
	assert.NotContains(t, next, "person_acted", "the next result must not repeat the report")
}
