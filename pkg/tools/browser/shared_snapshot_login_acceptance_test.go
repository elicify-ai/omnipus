package browser

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedSnapshotReturnsPageAndOnePersonNote(t *testing.T) {
	w := newSharedTypingPage(t)
	tab := w.personTabCtx(t)
	var addr string
	require.NoError(t, runTab(tab, evaluateScript("location.href", &addr)))
	p := spotOn(t, tab, "start").own
	w.personClickAt(t, p.X, p.Y)
	var count string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &count)))
	require.Equal(t, "1", count, "the person's activity must reach the page before the snapshot")
	snapshot := func() string {
		t.Helper()
		res := w.exec(t, w.regAgent, parityTurnAgent, "browser_snapshot", map[string]any{})
		require.Nil(t, res.Deferred)
		require.False(t, res.IsError, "%s", res.ForLLM)
		assert.Contains(t, res.ForLLM, `button "Start" index=0`, "the real accessibility tree still includes this page's button")
		return res.ForLLM
	}
	first := snapshot()
	assert.Contains(t, first, fmt.Sprintf(sharedPersonReadNote, addr), "the snapshot must name the activity and current page")
	assert.Equal(t, 1, strings.Count(first, "person_acted"), "the first snapshot has one activity note")
	assert.NotContains(t, snapshot(), "person_acted", "the next snapshot must not repeat the already acknowledged activity")
}

func TestSharedLoginContinuesAfterPersonActsWhileWaiting(t *testing.T) {
	w := newSharedTypingPage(t)
	tab := w.personTabCtx(t)
	p := spotOn(t, tab, "start").own
	var addr string
	require.NoError(t, runTab(tab, evaluateScript("location.href", &addr)))
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, store.UnlockWithKey(make([]byte, 32)))
	t.Cleanup(store.Close)
	resolver := &askedStoreResolver{j5LoginResolver: &j5LoginResolver{
		fixedResolver: newOperatorResolver(w.mgr), store: store, use: tools.LoginUsable, mayAsk: true,
	}, asked: make(chan struct{}, 2)}
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, resolver, true, t.TempDir(), true))
	held, err := oneLoginAtATime(context.Background(), testKey)
	require.NoError(t, err)
	release := sync.OnceFunc(held)
	defer release()
	started := make(chan *tools.ToolResult, 1)
	const name = "Shared page"
	go func() {
		started <- registry.ExecuteWithContext(testsBaseAgentCtx("shared-login"), "browser_login", map[string]any{"action": "save", "name": name}, "", "", nil)
	}()
	select {
	case <-resolver.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the login did not reach the real store boundary")
	}
	w.personClickAt(t, p.X, p.Y)
	var count string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &count)))
	require.Equal(t, "1", count, "the person's activity happened before the login resumed")
	release()
	var res *tools.ToolResult
	select {
	case res = <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the login did not finish after the other agent released the login gate")
	}
	body := sharedSuccessfulResult(t, res)
	require.Equal(t, name, body["saved"], "the request must actually save the login it named")
	assert.Equal(t, fmt.Sprintf(sharedPersonNote, addr), body["person_acted"], "the next result reports the activity without deferring the login")
	assert.Equal(t, 1, strings.Count(res.ForLLM, `"person_acted"`))
	read := registry.ExecuteWithContext(testsBaseAgentCtx("read-shared-login"), "browser_get_text", map[string]any{"selector": "#clicks"}, "", "", nil)
	assert.NotContains(t, sharedSuccessfulResult(t, read), "person_acted", "the next call must not repeat the note")
}
