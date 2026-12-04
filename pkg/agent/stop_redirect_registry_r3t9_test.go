// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T9 (be-report.md Round 3, "registry"): no entry is left in the pending
// registry (al.pendingRequests — request_reminder.go's request-id → session
// map) after any of the five endings:
//
//	a dropped redirect        (the turn could not start / failed → withdrawn)
//	a started turn            (the redirected instruction ran and settled)
//	a command instruction     (a /command form: no admission ever happened)
//	a spawn refused at shutdown
//	a panic in the turn       (F-SF1's panic path)
//
// Oracle: the be-report R3-T9 row — the registry must not leak a request
// through any ending; a leaked entry is a reminder that can fire for a
// request nobody can answer. The fixture per ending is the landed bound1931
// connector-redirect arrange (the same seams the #1931/#2043 pins use).
//
// Red proof: FAILS at 477f0d47a^ (the pre-fix settlement leaks entries
// through at least the dropped/panic endings), PASSES at 9fc9e8118.
import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// pendingR2RegistryCount counts the entries the registry still holds.
func pendingR2RegistryCount(al *AgentLoop) int {
	count := 0
	al.pendingRequests.Range(func(_ any, _ any) bool { count++; return true })
	return count
}

// drainUntilQuiet waits for the loop to finish the ending's asynchronous
// settlement before the registry is read.
func drainUntilQuiet(t *testing.T, al *AgentLoop, f *addrFixture) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for {
			if _, more := addrDrainOutbound(f.bus); !more {
				break
			}
		}
		if pendingR2RegistryCount(al) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestR3T9_PendingRegistryLeftEmptyByEveryEnding(t *testing.T) {
	t.Run("a dropped redirect", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		// No staged answer: the provider's first call fails → the turn
		// errors → the capture is withdrawn (the dropped ending).
		provider1931(t, f.al)
		f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a dropped redirect leaves no pending-registry entry")
	})

	t.Run("a started turn", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "the started turn's answer")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		r1AwaitProvider(t, p, 0)
		p.open(0)
		_, err = f.al.StopSession(context.Background(), StopRequest{
			SessionID: m.ID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t9"},
		})
		require.NoError(t, err)
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a started turn (stopped by its person) leaves no pending-registry entry")
	})

	t.Run("a panic in the turn", func(t *testing.T) {
		f, deps := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
		require.True(t, ok)
		inst.Provider = panicProvider2{}
		f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		var out bus.OutboundMessage
		require.Eventually(t, func() bool {
			var got bool
			out, got = addrDrainOutbound(f.bus)
			return got
		}, 10*time.Second, 20*time.Millisecond, "the panicked turn still tells the chat")
		_ = out
		time.Sleep(300 * time.Millisecond)
		require.Empty(t, deps.errorFrames())
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a panic in the turn leaves no pending-registry entry")
	})

	t.Run("a command instruction with no admission", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		// A /command form routed from the connector chat is answered by the
		// command layer and is never admitted as a captured request.
		msg, err := f.al.ordinaryRedirectMessage(m.ID, "/help", "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "command answer")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		r1AwaitProvider(t, p, 0)
		p.open(0)
		drainUntilQuiet(t, f.al, f)
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a command instruction (never admitted) leaves no pending-registry entry")
	})

	t.Run("a spawn refused at shutdown", func(t *testing.T) {
		f, _ := bound1931Fixture(t)
		m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
		require.NoError(t, err)
		msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
		require.NoError(t, err)
		p := provider1931(t, f.al, "never delivered")
		go f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
		r1AwaitProvider(t, p, 0)
		// The loop shuts down while the run is inside the model call: the
		// spawn is refused and the capture must be settled, not leaked.
		timer := time.AfterFunc(2*time.Second, func() { p.open(0) })
		defer timer.Stop()
		f.al.Close()
		require.Equal(t, 0, pendingR2RegistryCount(f.al),
			"R3-T9: a spawn refused at shutdown leaves no pending-registry entry")
	})
}
