package agent

// browser_disabled_switch_race_test.go — #1302: clearing the factory and the
// registered marks at switch-off only
// stops lookups that had not taken their factory copy yet. A lookup that
// took the factory before the switch-off can finish after the off reload has
// completed and publish a manager into the emptied map (and use it to start
// Chrome); a manager handed out just before the switch-off can likewise be
// used afterwards. Both reach Chrome through the browser pool, so closing the
// race needs the pool's launch gate as well as a second look in
// BrowserManagerForKey.
//
// The interleaving is steered with channels — never with sleeps: the lookup
// is parked inside its factory call while the switch-off reload runs to
// completion, then released.

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

// offSwitchTestExecPath returns a configured exec_path that does not exist.
// The exec resolver refuses a configured override that is missing before it
// probes $PATH candidates or downloads anything, so any Chrome start attempt
// in these tests fails fast at resolution — the tests can never start a real
// browser, and an error naming this path is the proof that an attempt got
// past the off switch.
func offSwitchTestExecPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "no-such-chrome-1302")
}

// TestBrowserDisabled_LateFactoryUseStoresNoManager is the first race half:
// a lookup parked inside its factory call while the switch-off reload runs to
// completion must refuse — no manager returned, none stored, no Chrome
// started.
func TestBrowserDisabled_LateFactoryUseStoresNoManager(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})
	key := browserTestKey(t, "1302-race-late-lookup")

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	al.mu.Lock()
	orig := al.browserFactory
	require.NotNil(t, orig, "instrument: the enabled pass must have installed the browser factory")
	al.browserFactory = func(k browser.BrowsingKey) (*browser.BrowserManager, error) {
		close(entered)
		<-release
		return orig(k)
	}
	al.mu.Unlock()

	type result struct {
		mgr *browser.BrowserManager
		err error
	}
	resolved := make(chan result, 1)
	go func() {
		mgr, err := al.BrowserManagerForKey(context.Background(), key)
		resolved <- result{mgr, err}
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("instrument: the lookup never entered the factory")
	}

	// The switch-off reload runs to completion while the lookup sits parked
	// inside its factory call — the ordering the off pass must close.
	off, err := cfg.Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, off))
	require.Empty(t, al.BrowserManagers(),
		"instrument: the off pass finished pruning before the lookup resumed")

	unblock()
	var got result
	select {
	case got = <-resolved:
	case <-time.After(10 * time.Second):
		t.Fatal("instrument: the lookup never finished after release")
	}

	require.Error(t, got.err,
		"a lookup crossing a completed switch-off must refuse, not hand out a manager")
	require.ErrorContains(t, got.err, "switched off in the settings",
		"the refusal must name the settings switch, not read like a browser failure")
	require.Nil(t, got.mgr)
	require.Empty(t, al.BrowserManagers(),
		"no half state: the late manager must not be stored behind the switch-off")
	pool := al.BrowserPool()
	require.NotNil(t, pool, "instrument: the enabled pass created the browser pool")
	require.Empty(t, pool.LiveKeys(),
		"no Chrome may be running — the refused lookup must not have started one")
}

// TestBrowserDisabled_LateFactoryUseStaysOnControl is the stays-on control
// for the parked-factory harness: the same channel-parked lookup with the
// reload keeping browsing ON must complete normally — the harness itself must
// not be what makes the off case fail.
func TestBrowserDisabled_LateFactoryUseStaysOnControl(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})
	key := browserTestKey(t, "1302-race-stays-on")

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	al.mu.Lock()
	orig := al.browserFactory
	require.NotNil(t, orig, "instrument: the enabled pass must have installed the browser factory")
	al.browserFactory = func(k browser.BrowsingKey) (*browser.BrowserManager, error) {
		close(entered)
		<-release
		return orig(k)
	}
	al.mu.Unlock()

	type result struct {
		mgr *browser.BrowserManager
		err error
	}
	resolved := make(chan result, 1)
	go func() {
		mgr, err := al.BrowserManagerForKey(context.Background(), key)
		resolved <- result{mgr, err}
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("instrument: the lookup never entered the factory")
	}

	// The reload runs while the lookup sits parked — and keeps browsing on.
	stillOn, err := cfg.Clone()
	require.NoError(t, err)
	require.True(t, stillOn.Tools.Browser.Enabled)
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, stillOn))

	unblock()
	var got result
	select {
	case got = <-resolved:
	case <-time.After(10 * time.Second):
		t.Fatal("instrument: the lookup never finished after release")
	}
	require.NoError(t, got.err, "the stays-on control must complete normally")
	require.NotNil(t, got.mgr)
}

// TestBrowserDisabled_HandedOutManagerRefusedAfterOff is the second race
// half: a manager handed out while the family was on must not start a Chrome
// when it is used after the switch-off has completed.
func TestBrowserDisabled_HandedOutManagerRefusedAfterOff(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.ExecPath = offSwitchTestExecPath(t)
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})
	key := browserTestKey(t, "1302-race-handed-out")

	handedOut, err := al.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err, "instrument: while the family is on the lookup must succeed")
	require.NotNil(t, handedOut)

	off, err := cfg.Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, off))
	require.Empty(t, al.BrowserManagers(),
		"instrument: the off pass pruned the handed-out manager from the loop's map")

	// The caller still holds the manager. Using it now must be refused by the
	// settings sentence — not by a Chrome start attempt that got past the
	// switch (that failure would name the configured exec path instead).
	_, useErr := handedOut.Session("1302-handed-out-session")
	require.Error(t, useErr,
		"a manager handed out before the switch-off must not start a browser after it")
	require.ErrorContains(t, useErr, "switched off in the settings",
		"the refusal must name the settings switch")
	require.NotContains(t, useErr.Error(), "configured exec_path",
		"the refusal must come from the off switch, not from a Chrome start attempt that got past it")
	require.Empty(t, al.BrowserPool().LiveKeys(),
		"no Chrome may be running for the refused call")
}

// TestBrowserDisabled_SwitchOnRestoresWorkingLookups guards the way back:
// after off then on again, lookups work at once for a workspace that had a
// browser before the flip AND for one that never had one, and a session
// attempt gets past the switch (its failure is the bogus test exec path,
// never the settings sentence — the gate must be open again).
func TestBrowserDisabled_SwitchOnRestoresWorkingLookups(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.ExecPath = offSwitchTestExecPath(t)
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})
	oldKey := browserTestKey(t, "1302-race-old-workspace")
	newKey := browserTestKey(t, "1302-race-new-workspace")

	mgr1, err := al.BrowserManagerForKey(context.Background(), oldKey)
	require.NoError(t, err, "instrument: the enabled pass must leave the workspace resolvable")
	require.NotNil(t, mgr1)

	off, err := cfg.Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, off))

	_, err = al.BrowserManagerForKey(context.Background(), oldKey)
	require.Error(t, err, "instrument: the switch-off must be in force before flipping back on")

	on, err := off.Clone()
	require.NoError(t, err)
	on.Tools.Browser.Enabled = true
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, on))

	mgrOld, err := al.BrowserManagerForKey(context.Background(), oldKey)
	require.NoError(t, err, "switching on must restore the old workspace's lookup at once")
	require.NotNil(t, mgrOld)
	mgrNew, err := al.BrowserManagerForKey(context.Background(), newKey)
	require.NoError(t, err, "switching on must serve a workspace that never had a browser, at once")
	require.NotNil(t, mgrNew)

	// The restored browser must actually be usable: the session attempt gets
	// past the off switch and fails at the bogus test exec path instead.
	_, sessErr := mgrOld.Session("1302-switchon-session")
	require.Error(t, sessErr, "instrument: the test exec path does not exist, so the session cannot fully start")
	require.ErrorContains(t, sessErr, "configured exec_path",
		"the attempt must get past the off switch and fail at the (bogus) test exec path")
	require.NotContains(t, sessErr.Error(), "switched off in the settings",
		"switching on must reopen the launch gate, not keep refusing with the off message")
}
