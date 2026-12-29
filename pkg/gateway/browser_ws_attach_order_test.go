package gateway

// browser_ws_attach_order_test.go — the off pass's ordering window, end to
// end on the real handler: the pass's retire has taken its snapshot of the
// attached viewers and detached them, and only THEN does another attachment
// complete its registration. No sleep decides the order; the construction
// uses only existing seams:
//
//   - The tested attachment is sent FIRST and parks twice by construction:
//     once inside its own cold tab set's creation (the fixture holds the
//     answer to the creation's first frame-tree query — the same hold the
//     mid-Chrome-window test uses), and after that at its tab-set's initial
//     tabs notification, which the test parks through
//     BrowserManager.SetTabsChangedFunc, filtered to the one set being
//     created. At that park the target is committed to the manager, but
//     AttachContext has not registered the viewer — exactly the instant the
//     off pass must overtake.
//
//   - The witness viewer attaches DIRECTLY through the live registry's
//     exported AttachContext on a DIFFERENT tab set id. The gateway's panel
//     resolution (PanelTabSetID) would divert a second WebSocket attach onto
//     the one pending creation and wait on it; the direct path lands in the
//     same registry the retire snapshots, and its status sink is the test's
//     own channel.
//
//   - The witness receives the off notice after the retirement snapshot.
//     A capture stopped during shutdown holds the tab set open until the
//     pending attach has tried to register after that snapshot.
//
//   - Only the attachment barrier is released. The attach registers — after
//     the snapshot — and the check after a successful AttachContext must
//     refuse it with the whole off notice and a real close. With that check
//     disabled the attachment answers "attached" instead, which is what
//     makes the check tested.
//
// Nobody may be left in the viewer list: the retire detached the witness and
// the refusal detaches the late attach. The registry exports no
// viewer-membership reader, so emptiness is pinned through both real closes
// and the manager map emptying once the capture-stop callback is released.
import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

func TestBrowserWS_AttachRegistersAfterOffPassSnapshot_NoticeAndClose(t *testing.T) {
	endpoint, hold := newViewportCDPEndpointURLWithHolds(t, []string{"Page.getFrameTree"})
	t.Cleanup(hold.Release)
	t.Cleanup(config.SetMemoryProviderForTest(func() (bool, bool) { return false, true }, func() (uint64, bool) { return 8 << 30, true }))
	handler, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
	})
	t.Cleanup(handler.Wait)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	tested := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = tested.Close() })
	sendWSAuthFrameDevMode(t, tested)
	agentID := primaryChatAgent(al.GetRegistry()).ID

	// The tested attachment goes first: it mints the manager and parks
	// inside the cold creation of the workspace tab set.
	testedAttach := generated.BrowserAttachFrame{
		Type:      string(generated.WsFrameTypeBrowserAttach),
		AgentId:   agentID,
		SessionId: "sess-snapshot-late",
	}
	data, err := json.Marshal(testedAttach)
	require.NoError(t, err)
	require.NoError(t, tested.WriteMessage(websocket.TextMessage, data))
	select {
	case <-hold.Arrived("Page.getFrameTree"):
	case <-time.After(30 * time.Second):
		t.Fatal("the fixture never received the frame-tree query — the attach never reached its creation's Chrome phase")
	}

	var mgr *browser.BrowserManager
	for _, m := range al.BrowserManagers() {
		mgr = m
	}
	require.NotNil(t, mgr, "instrument: the attach must have minted the manager before its creation parked")

	// Hold shutdown after retirement but before the tab-command gate is retired.
	witnessArrived := make(chan struct{})
	witnessRelease := make(chan struct{})
	var witnessReleaseOnce sync.Once
	releaseWitness := func() { witnessReleaseOnce.Do(func() { close(witnessRelease) }) }
	t.Cleanup(releaseWitness)
	cs, err := mgr.EnsureCaptureSessionForPanel("shutdown-barrier", func() (*browser.CaptureSession, error) {
		return browser.NewCaptureSession(mgr, agentID, "shutdown-barrier", webrtc.Config{}, nil, nil)
	})
	require.NoError(t, err)
	cs.SetOnStopped(func() { close(witnessArrived); <-witnessRelease })

	// Barrier 2: the tested tab set's initial tabs notification. The filter
	// parks only the one notification that names the set being created;
	// every other session's notification flows freely. The park sits between
	// the target commit and the viewer registration.
	workspaceSetID := mgr.OperatorSessionID()
	tabsArrived := make(chan struct{})
	tabsRelease := make(chan struct{})
	var tabsArrivedOnce, tabsReleaseOnce sync.Once
	releaseTabs := func() { tabsReleaseOnce.Do(func() { close(tabsRelease) }) }
	t.Cleanup(releaseTabs)
	var tabsReleased atomic.Bool
	mgr.SetTabsChangedFunc(func(sessionID string, tabs []browser.Tab, activeIdx int) {
		if sessionID != workspaceSetID || tabsReleased.Load() {
			return
		}
		tabsArrivedOnce.Do(func() { close(tabsArrived) })
		<-tabsRelease
	})

	// The witness attaches on a DIFFERENT tab set, directly through the
	// registry, so it neither waits on the parked creation nor competes with
	// the panel resolution. Its status sink is the snapshot proof's channel.
	witnessStatus := make(chan string, 4)
	witnessDone := make(chan error, 1)
	go func() {
		witnessErr := mgr.Live().AttachContext(
			context.Background(), "sess-snapshot-witness", "viewer-witness",
			func(message string) { witnessStatus <- message },
			nil,
		)
		witnessDone <- witnessErr
	}()

	// One release un-parks both creations: the witness completes and
	// attaches; the tested creation runs on to its tabs notification and
	// parks there.
	hold.Release()
	select {
	case witnessErr := <-witnessDone:
		require.NoError(t, witnessErr, "instrument: the witness must attach on its own tab set")
	case <-time.After(30 * time.Second):
		t.Fatal("the witness attach never completed after the creation hold was released")
	}
	select {
	case <-tabsArrived:
	case <-time.After(30 * time.Second):
		t.Fatal("the tested attachment never parked at its initial tabs notification")
	}

	// Run the actual switch-off and wait for both witnesses.
	off, err := al.GetConfig().Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	reloadErr := make(chan error, 1)
	go func() { reloadErr <- al.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, off) }()

	// The witness's off notice is the snapshot proof: the retire captured
	// the registry's viewers under its lock, detached them and scheduled
	// their notices. Everything the test does from here is provably after
	// that snapshot.
	select {
	case message := <-witnessStatus:
		require.Equal(t, browserOffRefusalSentence, message,
			"the witness must be retired by the off pass with the off notice — it is the snapshot marker")
	case <-time.After(30 * time.Second):
		t.Fatal("the witness never received the off notice — the retire never snapshotted its viewers")
	}

	select {
	case <-witnessArrived:
	case <-time.After(45 * time.Second):
		t.Fatal("shutdown did not reach the capture stop callback")
	}

	// Release only the attachment barrier while the capture-stop callback holds
	// shutdown. The gate and targets live: the attachment now
	// registers — after the snapshot — and must meet the same contract as
	// every other window: the whole off notice, word for word, then a real
	// close, from the check after a successful AttachContext.
	tabsReleased.Store(true)
	releaseTabs()
	requireBrowserOffAttachOutcome(t, tested,
		"an attachment registering after the off pass's snapshot must still end with the off notice")

	// Release the capture-stop callback: the Shutdown the pass's prune has been
	// waiting for completes, the reload finishes, and nothing may stay
	// registered behind the switched-off family — the retire detached the
	// witness and the refusal detached the late attach.
	releaseWitness()
	select {
	case err := <-reloadErr:
		require.NoError(t, err, "the off reload must complete once the sweeper park is released")
	case <-time.After(30 * time.Second):
		t.Fatal("the off reload never finished after the sweeper park was released")
	}
	require.Empty(t, al.BrowserManagers(),
		"the pass must leave nothing registered behind the switched-off family")
}
