// loop_wire_test.go: tests for attach tools and deps onto agents

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// --- moved from loop.go tests 2026-09-15 ---

// The hot-reload rows (S-017.20 "the person's tabs stay").
// A24: a reload of the configuration (saved setting, deleted agent) KEEPS a
// workspace's running browser, with its tabs and the person's wheel, as long
// as nothing has changed that the browser itself was started with (browser
// section, port, address rules, folder). If one of these has changed, exactly
// one new browser manager replaces the old one, which is shut down. Switching
// the browser off (#1302) still closes it; a deleted workspace's browser still
// goes.
//
// The old single row (TestRegisterSharedTools_HotReload_ShutsDownReplacedBrowserManager,
// ADR-038 finding #2) required EVERY reload to replace the manager — that
// throws away the person's tabs and wheel on every Settings save, which
// S-017.20 forbids. Its forgotten-manager protection lives on in the
// changed-setting row below: replacement still shuts the old manager down.
//
// The rows drive the REAL registerSharedTools code path via a minimal
// AgentLoop. tools.browser.cdp_url is a syntactically-valid-but-unreachable
// loopback address: ensureStarted() takes chromedp.NewRemoteAllocator's lazy
// remote-CDP path, which stores the URL and returns a context/cancel pair
// without dialing, so Session() flips the manager to "started" with zero
// dependency on a real Chromium binary.
func a24HotReloadRow(t *testing.T) (*AgentLoop, *config.Config, string, *browser.BrowserManager) {
	t.Helper()
	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.CDPURL = "ws://127.0.0.1:1/unreachable-by-design"

	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	t.Cleanup(func() {
		if err := releaseSharedSessionStore(al.GetSessionStore()); err != nil {
			t.Errorf("close shared session store: %v", err)
		}
	})
	defaultAgent := al.GetRegistry().primaryChatAgentForTest()
	require.NotNil(t, defaultAgent, "test fixture must seed at least one agent")

	mgr, outcome := al.BrowserManagerForAgent(context.Background(), defaultAgent.ID, "")
	require.Equal(t, BrowserResolveOK, outcome,
		"registerSharedTools must have built a browser for the default agent's workspace")
	require.NotNil(t, mgr)
	require.False(t, mgr.Started(),
		"test setup: the browser must stay unstarted until its first use")
	// ensureStarted() via the one exported path (Session). The tab-creation
	// dial against the unreachable URL fails and the error is deliberately
	// ignored — the allocator having been constructed is what is verified.
	_, _ = mgr.Session(mgr.OperatorSessionID())
	require.True(t, mgr.Started(),
		"test setup: the manager must be 'started' for Shutdown()'s effect to be observable")
	return al, cfg, defaultAgent.ID, mgr
}

// (a) A reload with nothing changed FOR THE BROWSER keeps the same manager —
// same instance is the same tabs and the same wheel (A24; S-017.20: a
// Settings save of an unrelated setting must not throw the person's browser
// away). A non-browser setting is flipped so the row proves the RULE (the
// browser survives a real reload), never that the reload is a no-op.
func TestRegisterSharedTools_HotReload_KeepsTheBrowserWhenNothingBrowserChanged(t *testing.T) {
	al, cfg, id, firstMgr := a24HotReloadRow(t)
	cfg.Sandbox.AutoApprove = !cfg.Sandbox.AutoApprove // a saved setting the browser is not started with

	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, cfg))

	secondMgr, outcome := al.BrowserManagerForAgent(context.Background(), id, "")
	require.Equal(t, BrowserResolveOK, outcome)
	require.Same(t, firstMgr, secondMgr,
		"A24: a reload with nothing changed for the browser keeps the SAME manager — "+
			"the person's tabs and wheel stay (S-017.20)")
	require.True(t, secondMgr.Started(),
		"the kept manager stays running: it was not shut down behind the agent's back")
	managers := al.BrowserManagers()
	require.Len(t, managers, 1, "exactly one manager lives for the workspace")
	require.Same(t, firstMgr, managers[0], "the living manager is the original")
}

// (b) A reload with a CHANGED browser input (here: cdp_url, one of A24's
// changed things: browser section, port, address rules, folder) replaces the
// manager exactly once and shuts the old one down — the old test's
// forgotten-manager protection (ADR-038 finding #2), kept: a replacement that
// leaves the old allocator running leaks its Chromium subprocess.
func TestRegisterSharedTools_HotReload_ChangedBrowserInput_ReplacesOnceAndShutsTheOldDown(t *testing.T) {
	al, cfg, id, firstMgr := a24HotReloadRow(t)
	cfg.Tools.Browser.CDPURL = "ws://127.0.0.1:2/unreachable-by-design-too" // a browser input changed

	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, cfg))

	secondMgr, outcome := al.BrowserManagerForAgent(context.Background(), id, "")
	require.Equal(t, BrowserResolveOK, outcome)
	require.NotSame(t, firstMgr, secondMgr,
		"A24: a changed browser input gives the workspace exactly one NEW manager")
	require.False(t, firstMgr.Started(),
		"the OLD manager must be Shutdown() (Started() false) — the forgotten-manager "+
			"protection (ADR-038 finding #2): otherwise its Chromium allocator leaks")
	managers := al.BrowserManagers()
	require.Len(t, managers, 1, "exactly one manager lives for the workspace")
	require.Same(t, secondMgr, managers[0], "the living manager is the replacement")
}

// (c) Switching the browser off (#1302) still closes it on reload (A24):
// FR-019's off means off also for a browser that is already running.
func TestRegisterSharedTools_HotReload_BrowserSwitchedOff_ClosesIt(t *testing.T) {
	al, cfg, _, firstMgr := a24HotReloadRow(t)
	cfg.Tools.Browser.Enabled = false

	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, cfg))

	require.False(t, firstMgr.Started(),
		"A24: switching the browser off (#1302) still closes a running browser on reload")
}

// (d) A deleted workspace's browser still goes on reload (A24): the workspace
// record under the isolated home is removed, and with it the browser that
// belonged to no one.
func TestRegisterSharedTools_HotReload_DeletedWorkspaceItsBrowserGoes(t *testing.T) {
	al, cfg, id, firstMgr := a24HotReloadRow(t)
	// The second return is "implicit member of all of them" (a System Agent),
	// not "found" — not this
	// row's subject, so it is not asserted; the ids are the setup check.
	ids, _ := workspace.FindAllForAgent(omnipusHome(), id)
	require.NotEmpty(t, ids, "test setup: the agent's workspace record exists")
	for _, wsID := range ids {
		require.NoError(t, os.Remove(filepath.Join(omnipusHome(), "workspaces", wsID+".json")),
			"test setup: removing the workspace record deletes the workspace")
	}

	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, cfg))

	require.False(t, firstMgr.Started(),
		"A24: a deleted workspace's browser still goes on reload — it must not outlive its workspace")
}
