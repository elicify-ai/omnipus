package browser

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Repair round 2 row 13: a tab reference saved by a panel cannot act on
// a replacement Chrome target, even one now occupying that same position.
func TestSharedTabIDCannotTargetAReplacementAfterChromeRestart(t *testing.T) {
	pages := a16PageServer(t)
	oldURL := pages.serveAt(t, "/before", "<!doctype html><title>Before restart</title>")
	newURL := pages.serveAt(t, "/replacement", "<!doctype html><title>Replacement</title>")
	selectedURL := pages.serveAt(t, "/selected", "<!doctype html><title>Selected</title>")
	cfg := parityCfgProfile(t, t.TempDir())
	cfg.StartPageURL = oldURL
	coord := NewBrowserCoordinator(t.TempDir(), cfg)
	t.Cleanup(coord.Shutdown)
	m, err := NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1"}))
	require.NoError(t, err)
	m.AttachSharedChrome(coord, testKey)
	t.Cleanup(m.Shutdown)
	reg := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(reg, newOperatorResolver(m), true, t.TempDir(), true))
	w := &parityWheel{mgr: m, regPerson: reg}
	sid := m.OperatorSessionID()
	open := func(tool, url string) {
		t.Helper()
		result := w.exec(t, reg, parityTurnPerson, tool, map[string]any{"url": url})
		require.False(t, result.IsError, "%s", result.ForLLM)
		require.Nil(t, result.Deferred, "%s", result.ForLLM)
	}
	open("browser_navigate", oldURL)
	before, _, err := m.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, before, 1)
	require.Equal(t, oldURL, before[0].URL)
	stale := before[0].ID
	require.NotEmpty(t, stale, "the old Chrome tab must be named")

	pid := coord.PID()
	require.Positive(t, pid, "the fixture owns a real Chrome")
	root, ok := coord.RootContext()
	require.True(t, ok)
	oldChrome := chromedp.FromContext(root).Browser
	require.NotNil(t, oldChrome)
	process, err := os.FindProcess(pid)
	require.NoError(t, err)
	require.NoError(t, process.Kill(), "restart only the coordinator's isolated Chrome")
	require.Eventually(t, func() bool {
		select {
		case <-oldChrome.LostConnection:
		default:
			return false
		}
		nextPID := coord.PID()
		nextRoot, ready := coord.RootContext()
		return nextPID > 0 && nextPID != pid && ready && nextRoot.Err() == nil
	}, 30*time.Second, 200*time.Millisecond, "a second real Chrome must be ready")
	t.Logf("isolated Chrome restarted: %d → %d", pid, coord.PID())

	open("browser_navigate", newURL)
	open("browser_open_tab", selectedURL)
	after, active, err := m.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, after, 2)
	require.Equal(t, newURL, after[0].URL, "the replacement occupies the old position")
	require.Equal(t, 1, active, "the other page is selected so stale switch cannot go unnoticed")
	require.Equal(t, selectedURL, after[active].URL)
	for _, tab := range after {
		assert.NotEmpty(t, tab.ID, "both new tabs are named")
		assert.NotEqual(t, stale, tab.ID, "no tab inherits the previous Chrome's ID")
	}

	_, err = m.SwitchTabContext(context.Background(), sid, stale)
	assert.ErrorIs(t, err, ErrTabNotOpen, "a stale switch must refuse the old reference")
	_, active, err = m.ListTabs(sid)
	require.NoError(t, err)
	assert.Equal(t, 1, active, "a stale switch must not select the replacement")
	_, _, err = m.CloseTabContext(context.Background(), sid, stale)
	assert.ErrorIs(t, err, ErrTabNotOpen, "a stale close must refuse the old reference")
	for _, tool := range []string{"browser_switch_tab", "browser_close_tab"} {
		result := w.exec(t, reg, parityTurnPerson, tool, map[string]any{"tab_id": stale})
		assert.True(t, result.IsError, "%s must refuse the previous Chrome's ID", tool)
		assert.Equal(t, tool+": That tab is no longer open. List the tabs again.", result.ForLLM)
	}
	left, active, err := m.ListTabs(sid)
	require.NoError(t, err)
	assert.Equal(t, after, left, "the two new tabs and their identities are unchanged")
	assert.Equal(t, 1, active, "the selected page remains selected")
	assert.Contains(t, w.targetURLs(t), newURL, "the replacement still exists in Chrome, not just the tab list")
}
