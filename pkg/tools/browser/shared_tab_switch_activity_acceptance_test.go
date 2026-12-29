package browser

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 4 row 3: a person's switch counts on the destination tab, not the
// tab they left. Check only the agent's visible result, not how acts are stored.
func TestSharedPersonTabSwitchNotesOnlyTheDestination(t *testing.T) {
	w := newSharedTypingPage(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	read := func() map[string]any {
		t.Helper()
		return sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#clicks"}))
	}
	assertCleanRead := func() {
		t.Helper()
		out := read()
		require.Equal(t, "0", out["text"])
		assert.NotContains(t, out, "person_acted")
	}
	firstURL := sharedTargetAddress(t, w.personTabCtx(t))
	firstID := testTabIDAt(m, sid, 0)
	assertCleanRead()
	secondURL := a16PageServer(t).serveAt(t, "/destination", sharedTypingPage)
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": secondURL}))
	secondID := testTabIDAt(m, sid, 1)
	require.Equal(t, secondURL, sharedTargetAddress(t, w.personTabCtx(t)))
	assertCleanRead()

	backToFirst := func() {
		t.Helper()
		sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_switch_tab", map[string]any{"tab_id": firstID}))
		require.Equal(t, firstURL, sharedTargetAddress(t, w.personTabCtx(t)))
	}
	backToFirst()
	assertCleanRead()
	// The browser-side calls the panel makes, with no click in either page.
	_, err := m.SwitchTabContext(context.Background(), sid, secondID)
	require.NoError(t, err)
	m.PersonActedInTabs(sid)
	require.Equal(t, secondURL, sharedTargetAddress(t, w.personTabCtx(t)))

	destination := read()
	require.Equal(t, "0", destination["text"], "only the selected tab changed")
	assert.Equal(t, fmt.Sprintf(sharedPersonReadNote, secondURL), destination["person_acted"], "the agent sees the person's switch on the destination tab")
	assertCleanRead()
	backToFirst()
	assertCleanRead()
}
