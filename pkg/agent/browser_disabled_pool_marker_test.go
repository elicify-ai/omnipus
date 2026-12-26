package agent

// browser_disabled_pool_marker_test.go — #1302: a gateway booted with the
// browser family off still builds the pool, shuts its launch gate, and
// reconciles the ownership markers a previous run left behind.
//
// The pool is not a browsing feature: workspace-deletion disposal (FR-026 —
// the deleted workspace's profile holds its live logins) and the boot-time
// marker reconciliation (ADR-075 D1.8 — a Chrome left by a killed gateway)
// both need a pool no matter what the switch says. A boot that skipped the
// pool build while off used to leave both undone with only a log line.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

func TestBrowserDisabled_BootOffStillBuildsPoolShutsGateReconcilesMarkers(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)

	// A stale ownership marker with junk content: exactly what a killed
	// gateway can leave behind. The boot-time reconciliation must remove it —
	// readOwnershipMarkerAt fails on it, so the marker is deleted as
	// unattributable. Before the pool was built on an off boot, this file
	// survived every start with the switch off.
	marker := filepath.Join(home, "browser", "ws-1302-boot-marker.pid")
	require.NoError(t, os.MkdirAll(filepath.Dir(marker), 0o700))
	require.NoError(t, os.WriteFile(marker, []byte("not an ownership marker"), 0o600))

	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.Enabled = false
	provider := &mockProvider{} // Paid transport edge only; no model is called.
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})

	// The pool exists so deletion disposal and marker reconciliation have it.
	pool := al.BrowserPool()
	require.NotNil(t, pool,
		"a gateway booted with the family off must still build the browser pool — "+
			"workspace deletion must dispose of profiles (FR-026) and the boot must "+
			"reconcile markers a previous run left behind (ADR-075 D1.8)")

	// The launch gate is shut: no Chrome can be started through the pool, so
	// "the pool exists" cannot quietly mean "browsing is back on".
	key := browserTestKey(t, "1302-boot-off-gate")
	_, err := pool.Acquire(context.Background(), key)
	require.ErrorIs(t, err, browser.ErrBrowsingDisabled,
		"the pool's launch gate must be shut while the family is off — an Acquire through it "+
			"must refuse, not start a Chrome")

	// No manager, no Chrome: nothing was started by building the pool.
	require.Empty(t, al.BrowserManagers(),
		"building the pool on an off boot must not mint any manager or start any Chrome")

	// The marker clean-up ran during this off boot.
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist,
		"the boot must reconcile markers left by a previous run even with the family off — "+
			"this one names a gateway that no longer exists")
}
