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
//   - With take-control disabled, the registry's ordinary idle sweeper (its
//     30-second tick; there is no test setter for the interval — accepted)
//     stands the handed-over witness down and fires OnDisabledRelease. The
//     test parks inside that hook, so the sweeper goroutine — and with it
//     the registry's Shutdown — sits parked there for the rest of the test.
//
//   - The switch-off runs on its own goroutine. RetireAllForDisabledBrowsing
//     snapshots every attached viewer in the registry under its lock,
//     detaches them and schedules their off notices; the witness's notice
//     arriving on the test's channel is the snapshot proof. The pass's prune
//     then blocks in BrowserManager.Shutdown at LiveViewRegistry.Shutdown —
//     BEFORE it would retire the tab-command gate or cancel the parked
//     creation — so the manager, its gate and the parked attach stay alive.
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
// and the manager map emptying once the parked Shutdown is released.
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
)

func TestBrowserWS_AttachRegistersAfterOffPassSnapshot_NoticeAndClose(t *testing.T) {
	endpoint, hold := newViewportCDPEndpointURLWithHolds(t, []string{"Page.getFrameTree"})
	t.Cleanup(hold.Release)
	t.Cleanup(config.SetMemoryProviderForTest(func() (bool, bool) { return false, true }, func() (uint64, bool) { return 8 << 30, true }))
	handler, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
		// The construction stands the witness down through the registry's
		// switch-off release path, which the sweeper only walks when
		// take-control is disabled — the operator's watch-only mode. The
		// harness forces the flag on for the interactive-path tests; this
		// test needs the watch-only half, so it turns it back off here.
		cfg.Tools.Browser.TakeControlEnabled = false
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

	// Barrier 1: the sweeper's stand-down release of the witness. Arrival
	// and release get SEPARATE once guards — one shared Once would let the
	// hook consume it and turn the release into a silent no-op, parking the
	// sweeper forever and deadlocking every cleanup below.
	witnessArrived := make(chan struct{})
	witnessRelease := make(chan struct{})
	var witnessArrivedOnce, witnessReleaseOnce sync.Once
	releaseWitness := func() { witnessReleaseOnce.Do(func() { close(witnessRelease) }) }
	t.Cleanup(releaseWitness)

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
		_, witnessErr := mgr.Live().AttachContext(
			context.Background(), "sess-snapshot-witness", "viewer-witness",
			func(message string) { witnessStatus <- message },
			func(controlledByOther bool) {},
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

	// Park the sweeper in the stand-down release, then hand the witness over
	// so the ordinary sweep tick stands it down into the park. From here on
	// the registry's Shutdown cannot finish until the test releases.
	mgr.Live().SetControlIdleReleaseHooks(browser.ControlIdleReleaseHooks{
		OnDisabledRelease: func(sessionID, formerHolder string) {
			witnessArrivedOnce.Do(func() { close(witnessArrived) })
			<-witnessRelease
		},
	})
	transitioned, _ := mgr.Live().SetHandoverPending("sess-snapshot-witness", "held for the off-ordering test")
	require.True(t, transitioned, "the witness tab set must actually stand down")
	select {
	case <-witnessArrived:
	case <-time.After(45 * time.Second):
		t.Fatal("the sweeper never released the stood-down witness — the 30 s sweep tick did not fire")
	}

	// The switch-off runs to completion on its own goroutine — the park in
	// the hook holds the manager's Shutdown in place behind it.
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

	// Release only the attachment barrier. Shutdown is still stuck at the
	// parked sweeper, so the gate and targets live: the attachment now
	// registers — after the snapshot — and must meet the same contract as
	// every other window: the whole off notice, word for word, then a real
	// close, from the check after a successful AttachContext.
	tabsReleased.Store(true)
	releaseTabs()
	requireBrowserOffAttachOutcome(t, tested,
		"an attachment registering after the off pass's snapshot must still end with the off notice")

	// Release the sweeper park: the Shutdown the pass's prune has been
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
