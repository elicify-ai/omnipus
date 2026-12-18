package agent

// Oracle: #2174, Chief Architect's 10 Dec 20:45Z ruling relayed by Team A.
// A real reload that removes a browsing key must shut down its manager even
// without a pool. Removing the map entry alone is not lifecycle cleanup.
// GREEN and mutation proof are deferred to a different-instance/model CHECK.

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

func Test2174ReloadPrunesAndShutsDownBrowserWithoutPool(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := config.DefaultConfig()
	cfg.Agents.List = nil       // The former workspace's last agent is no longer registered.
	provider := &mockProvider{} // Paid transport edge only; no model is called.
	loop := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		loop.Stop()
		loop.Close()
	})
	require.Empty(t, loop.GetRegistry().ListAgentIDs(), "instrument: no implicit agent may keep a browsing key live")
	require.Nil(t, loop.BrowserPool(), "instrument: exercise the actual no-pool branch")

	managerConfig, err := browser.DefaultConfig()
	require.NoError(t, err)
	// Same real allocator/Started observable as loop_wire_test.go's replacement
	// regression. Remote allocation is lazy; no Chromium binary is launched.
	managerConfig.CDPURL = "ws://127.0.0.1:1/unreachable-by-design"
	loop.mu.Lock()
	loop.browserFactory = func(browser.BrowsingKey) (*browser.BrowserManager, error) {
		return browser.NewBrowserManager(managerConfig, security.NewSSRFChecker(nil))
	}
	loop.mu.Unlock()
	key := browserTestKey(t, "2174-workspace-with-no-agents")
	manager, err := loop.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err)
	// Safety net for an early instrument failure or a RED assertion. This runs
	// only after the body; it cannot satisfy the production-state assertion.
	t.Cleanup(manager.Shutdown)
	require.Len(t, loop.BrowserManagers(), 1, "instrument: production lookup registered exactly one real manager")
	require.False(t, manager.Started(), "instrument: a fresh allocator is not started")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Tab creation against the unreachable endpoint may fail; no tab outcome
	// is claimed here. The exact allocator-state setup oracle is the next line.
	_, _ = manager.SessionContext(ctx, manager.OperatorSessionID())
	require.True(t, manager.Started(), "instrument: initialize a real allocator so Shutdown has an observable effect")

	next, err := cfg.Clone()
	require.NoError(t, err)
	require.NoError(t, loop.ReloadProviderAndConfig(context.Background(), provider, next), "real reload, not a copied prune or fake shutdown")
	require.Empty(t, loop.BrowserManagers(), "instrument: real reload actually pruned the removed browsing key")
	require.Nil(t, loop.BrowserPool(), "instrument: reload did not create a pool that could supply another shutdown path")
	productionStarted := manager.Started()
	if productionStarted {
		t.Errorf("#2174: reload pruned the no-pool browser but left Started()=true; want false BEFORE fixture cleanup")
	}

	// Positive observer control and prompt RED cleanup, strictly AFTER the
	// assertion above. This cannot erase an already-recorded test failure.
	manager.Shutdown()
	require.False(t, manager.Started(), "instrument: explicit Shutdown must flip the same real manager's Started observable")
	t.Logf("#2174 shutdown observer: before_reload=true after_production_reload=%v after_explicit_control=%v", productionStarted, manager.Started())
}
