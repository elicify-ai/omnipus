package browser

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Chrome is gone in the middle of a recording and starts again under the same
// manager. The recording ends there, and the agent hears it once.
func TestRecordingCrash_EndsTheRecordingAndTellsTheAgentOnce(t *testing.T) {
	home, folder := t.TempDir(), t.TempDir()
	cfg := parityCfgProfile(t, filepath.Join(home, "browser", "profiles", "default"))
	coord := NewBrowserCoordinator(home, cfg)
	t.Cleanup(func() { coord.Shutdown() })
	mgr, err := NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1"}))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, testKey)
	t.Cleanup(mgr.Shutdown)
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, folder, true))
	url := a16PageServer(t).serveAt(t, "/page", halfClickPage)

	parityNavigate(t, registry, url)
	started := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.False(t, started.IsError, started.ForLLM)
	clicked := parityExec(t, registry, "browser_click", map[string]any{"selector": "#calm"})
	require.False(t, clicked.IsError, clicked.ForLLM)
	recorded := parityS026RecordingsDir(t, folder)

	before := coord.PID()
	coord.mu.Lock()
	chrome := coord.cmd
	coord.mu.Unlock()
	require.NotNil(t, chrome)
	require.NoError(t, chrome.Process.Kill())
	require.Eventually(t, func() bool { pid := coord.PID(); return pid != 0 && pid != before },
		30*time.Second, 100*time.Millisecond, "Chrome starts again")

	var said []string
	works := 0
	for end := time.Now().Add(30 * time.Second); works < 2 && time.Now().Before(end); {
		res := parityExec(t, registry, "browser_navigate", map[string]any{"url": url})
		said = append(said, res.ForLLM)
		if !res.IsError {
			works++
			continue
		}
		time.Sleep(200 * time.Millisecond)
	}
	require.Equal(t, 2, works, "the agent works again; got: %s", said)

	all := strings.Join(said, "\n")
	require.Equal(t, 1, strings.Count(all, "your last recording ended because the browser was restarted or switched off."), all)
	list := parityS026StepsMD(t, recorded)
	require.Equal(t, 1, strings.Count(list, endedByBrowser), list)
	require.Contains(t, list, "browser_click")
	require.NotContains(t, list, "browser_navigate", "what comes after is not a part of it")

	mgr.EndTurn(parityTurnID)
	require.Equal(t, list, parityS026StepsMD(t, recorded), "the end of the turn adds nothing")
	next := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.Contains(t, next.ForLLM, "no recording is running")
}
