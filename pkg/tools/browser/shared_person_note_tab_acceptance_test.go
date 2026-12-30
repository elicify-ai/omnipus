package browser

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The switch leaves a note on A without consuming the activity note on B.
func TestSharedActivityNoteStaysWithTheTabThePersonUsed(t *testing.T) {
	w := newSharedTypingPage(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	read := func() map[string]any {
		t.Helper()
		return sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "#clicks"}))
	}
	firstTab := w.personTabCtx(t)
	firstURL := sharedTargetAddress(t, firstTab)
	require.Equal(t, "0", read()["text"], "the agent has read A before the person acts")
	secondURL := a16PageServer(t).serveAt(t, "/second-tab", sharedTypingPage)
	sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": secondURL}))
	secondTab := w.personTabCtx(t)
	require.Equal(t, secondURL, sharedTargetAddress(t, secondTab))
	require.Equal(t, "0", read()["text"], "the agent has read B before the person acts")
	button := spotOn(t, secondTab, "start").own
	w.personClickAt(t, button.X, button.Y)
	var clicked string
	require.NoError(t, runTab(secondTab, evaluateScript("document.querySelector('#clicks').value", &clicked)))
	require.Equal(t, "1", clicked, "the panel click landed on B before the agent's next read")

	_, err := m.SwitchTabContext(context.Background(), sid, testTabIDAt(m, sid, 0))
	require.NoError(t, err)
	require.Equal(t, firstURL, sharedTargetAddress(t, w.personTabCtx(t)))
	first := read()
	assert.Equal(t, "0", first["text"], "the agent really read A")
	assert.Equal(t, fmt.Sprintf(sharedPersonReadNote, firstURL), first["person_acted"], "A reports the switch back to it")
	assert.NotContains(t, read(), "person_acted", "a second read of A must not repeat its note")

	_, err = m.SwitchTabContext(context.Background(), sid, testTabIDAt(m, sid, 1))
	require.NoError(t, err)
	require.Equal(t, secondURL, sharedTargetAddress(t, w.personTabCtx(t)))
	second := read()
	assert.Equal(t, "1", second["text"], "the agent really read B")
	assert.Equal(t, fmt.Sprintf(sharedPersonReadNote, secondURL), second["person_acted"], "reading A must not consume B's activity note")
	assert.NotContains(t, read(), "person_acted", "a second read of B must not repeat the note")
}
