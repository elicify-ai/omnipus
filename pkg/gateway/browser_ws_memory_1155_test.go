package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

const issue1155MemorySentence = "The browser can't continue because this machine is low on memory; close a browser tab you don't need, then retry."

// #1155
func TestIssue1155BrowserAttachFailureUsesPlainCopy(t *testing.T) {
	mgr, pressure := newIssue1155Manager(t)
	pressure.Store(true)
	_, tabRefusal := mgr.SessionContext(context.Background(), mgr.PanelTabSetID("s1"))
	require.ErrorContains(t, tabRefusal, "no further browser tab can be opened", "fixture must reach the tab memory gate")

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"pool-plain", browser.ErrBrowserMemoryRefused},
		{"pool-wrapped", fmt.Errorf("browser startup: %w", browser.ErrBrowserMemoryRefused)},
		{"tab-plain", tabRefusal},
		{"tab-wrapped", fmt.Errorf("attempt timed out: %w", tabRefusal)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := browserAttachFailureMessage(tc.err)
			frame, err := json.Marshal(sessionErrorStatus("s1", message))
			require.NoError(t, err)
			t.Logf("ATTACH_STATUS_1155 %s %s", tc.name, frame)
			require.Equal(t, issue1155MemorySentence, message, "memory ruling must use the exact user-facing copy")
		})
	}

	const ordinary = "The browser could not be started or attached. Check disk space and permissions; details are in the server log."
	for _, err := range []error{
		errors.New(browser.ErrBrowserMemoryRefused.Error()),
		errors.New(tabRefusal.Error()),
		errors.New("could not read browser profile /private/profile.lock"),
	} {
		require.Equal(t, ordinary, browserAttachFailureMessage(err), "unrelated failures must not be classified by memory-error text")
	}
	require.Equal(t, "The browser did not respond in time. Try again; details are in the server log.",
		browserAttachFailureMessage(fmt.Errorf("session setup: %w", context.DeadlineExceeded)))
}

// #1155
func TestIssue1155PanelOpenTabReportsMemoryRefusal(t *testing.T) {
	mgr, pressure := newIssue1155Manager(t)
	sessionID := "s1"
	panelID := mgr.PanelTabSetID(sessionID)
	_, err := mgr.SessionContext(context.Background(), panelID)
	require.NoError(t, err, "the first tab must be open before raising memory pressure")
	before, activeBefore, err := mgr.ListTabs(panelID)
	require.NoError(t, err)
	require.Len(t, before, 1)

	wc := &browserWSConn{sendCh: make(chan browserOutboundFrame, 1), doneCh: make(chan struct{})}
	state := &browserConnState{mgr: mgr, sessionID: sessionID, panelSessionID: panelID}
	pressure.Store(true)
	(&BrowserWSHandler{}).handleTabAction(wc, state, "viewer", marshalTabActionFrame(t, "open", nil))

	var status generated.BrowserStatusFrame
	select {
	case queued := <-wc.sendCh:
		require.NoError(t, json.Unmarshal(queued.data, &status))
	default:
		t.Fatal("missing tab action failure frame")
	}
	want := issue1155MemorySentence
	operationOnly := true
	require.Equal(t, generated.BrowserStatusFrame{
		Type: string(generated.WsFrameTypeBrowserStatus), State: "error", SessionId: &sessionID,
		Message: &want, OperationOnly: &operationOnly,
	}, status, "memory ruling must be a scoped tab-action error, not an attachment failure")
	after, activeAfter, err := mgr.ListTabs(panelID)
	require.NoError(t, err)
	require.Equal(t, before, after, "a refused tab must not change the open tabs")
	require.Equal(t, activeBefore, activeAfter, "a refused tab must not change the active tab")
}

func newIssue1155Manager(t *testing.T) (*browser.BrowserManager, *atomic.Bool) {
	t.Helper()
	pressure := &atomic.Bool{}
	t.Cleanup(config.SetMemoryProviderForTest(func() (bool, bool) { return pressure.Load(), true }, nil))
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg.CDPURL = newViewportCDPEndpointURL(t)
	cfg.StartPageURL = "about:blank"
	mgr, err := browser.NewBrowserManager(cfg, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	return mgr, pressure
}
