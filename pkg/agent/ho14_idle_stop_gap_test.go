// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// CHECK finding 1 (check-a94d5bd6b, WARN): the HO-14/T4 pack had no test
// where the Stop is idle EXCEPT for the dropped waiting redirect, so nothing
// guarded the RedirectsDropped counting. This is that case's deterministic
// half: an accepted Stop on an existing, completely idle chat that has one
// waiting redirect. Oracle: the HO-14 row and FR-036 ("the signal is the
// accepted Stop itself") via the brief's T4, never the fix's code: the Stop
// touched the waiting instruction, so it dropped exactly one and the count
// must reach StopResult.RedirectsDropped — the number the gateway's idle
// predicate consumes to refuse cancel_idle. What this test cannot see is the
// gateway's own coupling line (websocket_stop_scope.go adds the count into
// discarded): that line is reachable only with a pending redirect registered
// from inside this package, and the production registration
// (stop_redirect_root.go) always races a running turn — the gap is stated in
// pkg/gateway/ho14_idle_predicate_gap_test.go, not silently closed.
//
// Mutant kill (the CHECK run proves it): M5b (settle returns 0) turns the
// RedirectsDropped assertion red — expected 1, actual 0.

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func TestHO14Gap_AnIdleStopDropsOneWaitingRedirectAndCountsIt(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmpDir,
				DefaultModel:      config.DefaultModel{Model: "idle-stop-gap"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}},
		},
	}
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	al := mustNewAgentLoop(t, cfg, msgBus, &mockProvider{})
	t.Cleanup(al.Close)

	// A real, existing, idle chat: no turn is running and nothing is staged.
	store := al.GetSessionStore()
	require.NotNil(t, store, "shared session store must be non-nil")
	meta, err := store.NewSession(session.SessionTypeChat, "web", "main")
	require.NoError(t, err)
	sid := meta.ID
	require.NotEmpty(t, sid)

	// One waiting redirect, registered exactly as the redirect's own request
	// registers it (stop_redirect_root.go) — before any Stop of this chat.
	// No redirect goroutine exists in this arrange, so nothing but the Stop
	// under test can touch the entry: the case is deterministic, not a won
	// race.
	p := al.registerPendingRedirect(sid)
	t.Cleanup(func() { p.finish() })

	res, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sid,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "tester"},
		Channel:   "web",
	})
	require.NoError(t, err, "a Stop on an existing idle session is accepted")
	require.False(t, res.Root.Fired, "arrange: nothing was running, so this Stop fires no turn")
	require.Equal(t, 1, res.RedirectsDropped,
		"HO-14/FR-036: the accepted idle Stop drops exactly the one waiting redirect, and StopSession must count it — the gateway refuses cancel_idle on this count alone")
	require.True(t, p.wasStopped(),
		"the dropped instruction must never start its new turn")
}
