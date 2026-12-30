package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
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
	checkIssue1155PanelTabRefusal(t, "open")
}

func TestIssue1155PanelCloseLastTabReportsMemoryRefusal(t *testing.T) {
	checkIssue1155PanelTabRefusal(t, "close")
}

func checkIssue1155PanelTabRefusal(t *testing.T, action string) {
	t.Helper()
	mgr, pressure := newIssue1155Manager(t)
	sessionID := "s1"
	panelID := mgr.PanelTabSetID(sessionID)
	_, err := mgr.SessionContext(context.Background(), panelID)
	require.NoError(t, err, "the first tab must be open before raising memory pressure")
	before, activeBefore, err := mgr.ListTabs(panelID)
	require.NoError(t, err)
	require.Len(t, before, 1)
	require.Zero(t, activeBefore, "the only tab must be active before the action")

	wc := &browserWSConn{sendCh: make(chan browserOutboundFrame, 1), doneCh: make(chan struct{})}
	state := &browserConnState{mgr: mgr, sessionID: sessionID, panelSessionID: panelID}
	var logs bytes.Buffer
	var logMu sync.Mutex
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&sf1LockedWriter{mu: &logMu, w: &logs}, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	pressure.Store(true)
	tabID := "" // open names no tab
	if action == "close" {
		tabID = before[0].ID
	}
	(&BrowserWSHandler{}).handleTabAction(wc, state, "viewer", marshalTabActionFrame(t, action, tabID))

	status := readIssue1155TabActionStatus(t, wc)
	want := issue1155MemorySentence
	operationOnly := true
	assert.Equal(t, generated.BrowserStatusFrame{
		Type: string(generated.WsFrameTypeBrowserStatus), State: "error", SessionId: &sessionID,
		Message: &want, OperationOnly: &operationOnly,
	}, status, "%s must send the exact memory sentence in a scoped tab-action error", action)
	after, activeAfter, err := mgr.ListTabs(panelID)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a refused tab must not change the open tabs")
	assert.Equal(t, activeBefore, activeAfter, "a refused tab must not change the active tab")
	logMu.Lock()
	captured := bytes.Clone(logs.Bytes())
	logMu.Unlock()
	assertIssue1155TabActionLog(t, captured, action)
}

func readIssue1155TabActionStatus(t *testing.T, wc *browserWSConn) generated.BrowserStatusFrame {
	t.Helper()
	var status generated.BrowserStatusFrame
	select {
	case queued := <-wc.sendCh:
		require.NoError(t, json.Unmarshal(queued.data, &status))
	default:
		t.Fatal("missing tab action failure frame")
	}
	return status
}

func assertIssue1155TabActionLog(t *testing.T, logs []byte, action string) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(logs))
	var causes []any
	for {
		var entry map[string]any
		err := decoder.Decode(&entry)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if entry["action"] == action {
			causes = append(causes, entry["error"])
		}
	}
	assert.Contains(t, causes, browser.ErrBrowserTabMemoryRefused.Error(), "server log must keep the memory cause with action %q", action)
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
	cfg.TakeControlEnabled = true
	mgr, err := browser.NewBrowserManager(cfg, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	return mgr, pressure
}
