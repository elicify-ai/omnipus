package browser

// live_view_disabled_retire_test.go — #1302: when the browser family is
// switched off, every attached
// live viewer is retired through its own status sink with the off refusal
// sentence, and the attachment is gone — so the generic "session ended
// unexpectedly" broadcast that the following manager shutdown would normally
// produce has no one left to reach. The gateway's sink closure turns that
// sentence into the terminal status frame and closes the socket (pinned in
// pkg/gateway); the screen side shows the notice and its Retry makes a fresh
// connection.

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/stretchr/testify/require"
)

func TestLiveViewRetireAllForDisabledBrowsing(t *testing.T) {
	m := newTestManagerWithFakeTabs(t)
	// These tabs have no browser that the live view could ask for the page. It
	// would tell the viewers that, sometimes before the browsing is switched off.
	newTab := m.createTabFn
	m.createTabFn = func(allocCtx context.Context, id target.ID) (*tabEntry, error) {
		tab, err := newTab(allocCtx, id)
		if err == nil {
			tab.ctx, tab.cancel = context.WithCancel(context.Background())
		}
		return tab, err
	}
	reg := m.Live()

	// Two viewers on two tab sets — the retire must reach every one of them.
	statuses := make(chan string, 4)
	_, err := reg.Attach(testSessionID, "viewer-off-1", func(msg string) { statuses <- msg }, nil, nil)
	require.NoError(t, err, "instrument: the fake-tab manager must attach without Chrome")
	second := testSessionID + "-second"
	_, err = reg.Attach(second, "viewer-off-2", func(msg string) { statuses <- msg }, nil, nil)
	require.NoError(t, err, "instrument: the second tab set must attach too")

	sentence := ErrBrowsingDisabled.Error()
	reg.RetireAllForDisabledBrowsing(sentence)

	for range 2 {
		select {
		case got := <-statuses:
			require.Equal(t, sentence, got,
				"every retired viewer must receive exactly the off refusal sentence")
		case <-time.After(5 * time.Second):
			t.Fatal("the off notice never reached an attached viewer")
		}
	}

	// The retirement is a detach, not a broadcast: no viewer and no status
	// sink survives it, so the manager shutdown that follows in the same off
	// pass has nothing to send the generic death message to. Read the
	// registry state directly (barrier, not a wait).
	for _, sid := range []string{testSessionID, second} {
		lv, ok := reg.lookup(reg.resolveSessionID(sid))
		require.True(t, ok, "instrument: the live view entry stays after its viewers leave")
		lv.mu.Lock()
		viewers, sinks := len(lv.viewers), len(lv.statusSinks)
		lv.mu.Unlock()
		require.Zero(t, viewers, "the off retirement must detach the viewer")
		require.Zero(t, sinks, "the off retirement must drop the viewer's status sink")
	}

	// Retiring again with nobody attached is a no-op, and nothing new is sent.
	reg.RetireAllForDisabledBrowsing(sentence)
	select {
	case msg := <-statuses:
		t.Fatalf("a second retire with no viewers attached must send nothing, got %q", msg)
	case <-time.After(200 * time.Millisecond):
	}
}
