package browser

// parity_s049_person_wait_test.go — S-049.8's missing half.
//
// Spec S-049.8: a wait of 20 s, in the agent's tab and in the person's tab;
// Stop after 1 s. The call ends within 1 s, and the browser counts no running
// call. The agent's tab is TestA20_StopEndsAWaitWithinASecond. This file is
// the person's tab: the workspace-owned tab set (TabOwnerWorkspace), not the
// agent's own set.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S049_8_StopDuringWaitInThePersonsTab — Stop during a 20 s wait
// in the person's tab. The call ends within 1 s and the browser counts no
// running call (spec S-049.8, FR-049 Stop).
func TestParity_S049_8_StopDuringWaitInThePersonsTab(t *testing.T) {
	skipBrowserInCI(t)
	profileDir, err := os.MkdirTemp("", "omnipus-s049-8-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(profileDir) })

	cfg := BrowserConfig{
		Enabled: true, Headless: true, PageTimeout: 15 * time.Second,
		ProfileDir: profileDir, TrustPathChrome: true,
	}
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, cfg,
		security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newOperatorResolver(m) })
	pages := a16PageServer(t)
	turn, stop := context.WithCancel(testsBaseAgentCtx("s049-8-person"))

	res := mustGetTool(t, registry, "browser_navigate").Execute(turn,
		map[string]any{"url": pages.url + "/keylog"})
	require.False(t, res.IsError, "test setup: the person's tab has a page; got: %s", res.ForLLM)

	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- mustGetTool(t, registry, "browser_wait").Execute(turn,
			map[string]any{"selector": "#not-there", "timeout_ms": float64(20000)})
	}()
	time.Sleep(time.Second) // the 20 s wait is running
	select {
	case <-done:
		t.Fatal("S-049.8: the 20 s wait ended before Stop, so this run does not show that Stop ends it")
	default:
	}
	started := time.Now()
	stop()

	select {
	case <-done:
		for i := 0; i < 30 && mgr.InFlight() != 0; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		require.Equal(t, 0, mgr.InFlight(),
			"S-049.8: after Stop in the person's tab the browser counts no running call")
	case <-time.After(time.Second):
		t.Fatalf("S-049.8: the wait in the person's tab did not end within 1 s of Stop (still running after %s)",
			time.Since(started).Round(time.Millisecond))
	}
}
