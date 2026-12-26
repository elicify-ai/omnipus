package agent

// browser_disabled_attach_fence_test.go — #1302: the panel's manager lookup
// and the one off fact. After a completed switch-off the lookup must answer
// with the typed family-off outcome (never "not registered" or "launch
// failed", which send the operator chasing the wrong problem), and the off
// pass must leave the loop's one off fact set — the factory going nil is
// what every lookup refusal and the gateway's attach-path override read.

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestBrowserManagerForAgent_OffIsNotALaunchOrRegistrationFailure(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.ExecPath = offSwitchTestExecPath(t)
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})

	off, err := cfg.Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, off))

	mgr, outcome := al.BrowserManagerForAgent(context.Background(), "mia-family-off", "")
	require.Nil(t, mgr)
	require.NotEqual(t, BrowserResolveLaunchFailed, outcome,
		"the family-off refusal must not read like a launch failure")
	require.NotEqual(t, BrowserResolveNotRegistered, outcome,
		"the family-off refusal must not read like a registration problem")
	require.Equal(t, BrowserResolveBrowsingDisabled, outcome,
		"the panel must be able to tell the family-off refusal apart from every other reason")
}

func TestBrowserDisabled_OffPassLeavesTheOneOffFactSet(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.ExecPath = offSwitchTestExecPath(t)
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})

	// Mint one real (never started) manager through the enabled factory so
	// the flip has something to retire and prune. No Chrome: minting a
	// manager starts no browser, and the configured exec_path cannot resolve
	// anyway.
	key := browserTestKey(t, "1302-off-fact")
	_, err := al.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err, "instrument: the enabled lookup must mint and store a manager")
	require.NotEmpty(t, al.BrowserManagers(), "instrument: the manager is in the loop's map")
	require.False(t, al.BrowsingDisabled(), "instrument: the family is on before the flip")

	off, err := cfg.Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, off))

	require.True(t, al.BrowsingDisabled(),
		"the off pass must clear the factory — the one off fact every lookup refusal and "+
			"the gateway's attach-path override read; if the flip can leave it unset, a panel "+
			"or a tool call can still get a browser built behind a switched-off family")
	require.Empty(t, al.BrowserManagers(),
		"no half state: the flip must retire and prune the managers that existed before it")
}
