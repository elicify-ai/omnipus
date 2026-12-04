// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T1 (be-report.md Round 3, cr-1; the #2043 fix 477f0d47a): a person's
// Stop accepted while the second redirect's wait is REGISTERED drops the
// waiting instruction — the chat is told exactly table-L's L-6 line, the
// instruction is never recorded, and its turn never runs.
//
// Oracle: the be-report R3-T1 row + spec 00a3b7086 table L, never this code.
//
// Arrange (the deterministic shape the green run taught): the first redirect
// holds inside the model call; the second redirect's own Stop CANCELS turn 1
// (r3StopAwareProvider respects the context, so the own Stop completes and
// the wait really opens — r1CompletionProvider ignores it and the own Stop
// times out), the test confirms the registration, then the person's Stop
// lands inside the open window.
//
// Proof shape: GUARD leg — with the wait registered, the drop works before
// AND after the fix (the pre-fix code marked on arrival), so this passes at
// 477f0d47a^ and at 9fc9e8118. The fix's new promise is T3's row (mark only
// once accepted), which carries the parent red.
import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// r3StopAwareProvider holds each call on its gate, but ENDS the call when the
// context is cancelled — the polite-stop behaviour a real provider has and
// r1CompletionProvider deliberately lacks. The cancelled call LINGERS for
// stopAwareGrace first: the wait's poller loops while the session's current
// turn is still running, so a person's Stop must be able to land and mark the
// entry while turn 1 is visibly still dying — an instantly-returning call
// hands the window to the hand-off before the Stop can mark anything (the
// second head run proved that race).
type r3StopAwareProvider struct {
	mu       sync.Mutex
	requests int
	gate     chan struct{}
}

const stopAwareGrace = 1200 * time.Millisecond

func newR3StopAwareProvider(t *testing.T, al *AgentLoop) *r3StopAwareProvider {
	t.Helper()
	p := &r3StopAwareProvider{gate: make(chan struct{})}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	inst.Provider = p
	return p
}

func (p *r3StopAwareProvider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.requests++
	p.mu.Unlock()
	select {
	case <-ctx.Done():
		// Linger before honouring the cancel, so the wait's poller sees the
		// turn as still running while the test's Stop lands.
		select {
		case <-time.After(stopAwareGrace):
		case <-p.gate:
			return &providers.LLMResponse{Content: r3t1FirstAnswer}, nil
		}
		return nil, ctx.Err()
	case <-p.gate:
		return &providers.LLMResponse{Content: r3t1FirstAnswer}, nil
	}
}

func (p *r3StopAwareProvider) GetDefaultModel() string { return "stopaware-1931" }

func (p *r3StopAwareProvider) open() { close(p.gate) }

func (p *r3StopAwareProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

// r3RegisteredSecondRedirect issues the second redirect SYNCHRONOUSLY and
// returns once its own Stop has COMPLETED and the wait is registered. The
// synchronicity is the arrange's point: continueOrdinaryAfterStop returns
// right after spawning the wait goroutine, so on return the own Stop is done
// and a person's Stop that follows can never race it (the third head run
// showed a person Stop concurrent with the own Stop is reported unreachable
// and settles the redirect unmarked). The stop-aware provider keeps turn 1
// dying slowly (the cancelled call lingers), so the wait stays open after the
// own Stop returned.
func r3RegisteredSecondRedirect(t *testing.T, f *addrFixture, sessionID string, p *r3StopAwareProvider, firstRequests int) {
	t.Helper()
	msg2, err := f.al.ordinaryRedirectMessage(sessionID, r3t1SecondInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	// The wait window must outlast the person's Stop below: a plain Stop's
	// polite cancel does not end the current turn (the provider never sees
	// the cancellation), so the loop keeps polling until the person's Stop
	// lands and settles the entry.
	f.al.continueOrdinaryAfterStop(context.Background(), msg2, 10*time.Second)
	require.Eventually(t, func() bool {
		return pendingR2RegistryCount(f.al) > 0 && p.count() == firstRequests
	}, 5*time.Second, 10*time.Millisecond,
		"R3 arrange: the second redirect's wait is registered")
}

const (
	r3t1FirstInstruction  = "R3T1 first instruction: summarise the inbox"
	r3t1SecondInstruction = "R3T1 second instruction: this one is dropped by the Stop"
	r3t1FirstAnswer       = "the first instruction's answer"
)

func TestR3T1_StopDuringTheRedirectWaitDropsTheInstructionWithL6(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)

	msg1, err := f.al.ordinaryRedirectMessage(m.ID, r3t1FirstInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg1, 10*time.Second)
	require.Eventually(t, func() bool { return p.count() > 0 },
		10*time.Second, 20*time.Millisecond,
		"R3-T1 arrange: turn 1 is inside the model call")

	r3RegisteredSecondRedirect(t, f, m.ID, p, 1)

	_, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t1"},
	})
	require.NoError(t, stopErr, "R3-T1: the person's Stop is accepted")

	// Exactly table-L's L-6 line reaches the chat, byte-exact.
	require.Eventually(t, func() bool {
		for {
			out, got := addrDrainOutbound(f.bus)
			if !got {
				return false
			}
			if out.Channel == connInst && out.ChatID == chat1931 &&
				out.Content == "Stopped. Your instruction was not run." {
				return true
			}
		}
	}, 10*time.Second, 20*time.Millisecond,
		"R3-T1 / table L: the chat is told L-6, byte-exact")

	// The dropped instruction's turn never runs and is never recorded.
	require.Never(t, func() bool { return p.count() > 1 },
		500*time.Millisecond, 50*time.Millisecond,
		"R3-T1: the dropped instruction's turn must never reach the provider")
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	for _, e := range entries {
		require.False(t, strings.Contains(e.Content, r3t1SecondInstruction),
			"R3-T1: the dropped instruction is never recorded as a transcript entry")
	}
}
