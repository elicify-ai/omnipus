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
// Arrange (the real entry, both redirects): redirectOrdinarySession is the
// production redirect path — it registers the wait (before its own Stop,
// #2043 FR-036), its own Stop then stops the current turn, and only then the
// wait goroutine decides the hand-over. The first redirect starts turn 1,
// which holds inside its model call (r3StopAwareProvider). The second
// redirect is issued on a goroutine: its registration is visible while its
// own Stop is still blocked inside turn 1's call. The person's Stop lands in
// exactly that window — holdPendingRedirects is a non-redirect Stop's FIRST
// act (stop_session.go::StopSession), so it is counted on the waiting
// redirect before any fence wait — and closing die then ends turn 1, so both
// Stops resolve in a deterministic order: the person's Stop settles accepted,
// the second redirect's own Stop returns, and the wait's beginHandoff sees
// stopped and tells the chat L-6.
//
// Proof shape: GUARD leg — with the wait registered, the drop works before
// AND after the fix (the pre-fix code marked on arrival), so this passes at
// 477f0d47a^ and at 9fc9e8118. The fix's new promise is T3's row (mark only
// once accepted), which carries the parent red.
import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// r3StopAwareProvider holds each call on its gate. The test ends the call
// explicitly by closing die — what the head runs taught: a plain Stop's
// polite cancel never reaches the provider call (RequestCancel blocks until
// the turn actually ends), so the test ends the call itself at the moment
// the arrange wants every blocked Stop to resolve.
type r3StopAwareProvider struct {
	mu       sync.Mutex
	requests int
	gate     chan struct{}
	die      chan struct{}
}

func newR3StopAwareProvider(t *testing.T, al *AgentLoop) *r3StopAwareProvider {
	t.Helper()
	p := &r3StopAwareProvider{gate: make(chan struct{}), die: make(chan struct{})}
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
		return nil, ctx.Err()
	case <-p.gate:
		return &providers.LLMResponse{Content: r3t1FirstAnswer}, nil
	case <-p.die:
		return nil, errors.New("the test ended the call so the blocked Stops can return")
	}
}

func (p *r3StopAwareProvider) GetDefaultModel() string { return "stopaware-1931" }

func (p *r3StopAwareProvider) open() { close(p.gate) }

func (p *r3StopAwareProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

// r3PendingRedirectCount counts the redirect-wait entries registered on the
// session in the #2043 pendingRedirects registry — the registry the row's
// window is defined on (not the request-reminder registry the R2 rows sweep).
func r3PendingRedirectCount(al *AgentLoop, sessionID string) int {
	key := pendingRedirectKey{loop: al, sessionID: sessionID}
	pendingRedirectsMu.Lock()
	defer pendingRedirectsMu.Unlock()
	return len(pendingRedirects[key])
}

// r3StartFirstRedirect issues the first redirect through the production
// entry and waits until its turn holds inside the model call.
func r3StartFirstRedirect(t *testing.T, f *addrFixture, p *r3StopAwareProvider, sessionID, instruction string) {
	t.Helper()
	require.NoError(t, f.al.redirectOrdinarySession(context.Background(), sessionID, instruction, "telegram:42", connInst, chat1931),
		"R3 arrange: the first redirect starts turn 1")
	require.Eventually(t, func() bool { return p.count() > 0 },
		10*time.Second, 20*time.Millisecond,
		"R3 arrange: turn 1 is inside the model call")
}

// r3StartSecondRedirect issues the second redirect through the production
// entry on a goroutine and returns the outcome channel once its wait is
// REGISTERED. The redirect's own Stop cannot return while turn 1 holds, so
// at this point the redirect is exactly inside the row's window: registered,
// not yet handed over.
func r3StartSecondRedirect(t *testing.T, f *addrFixture, sessionID, instruction string) <-chan error {
	t.Helper()
	errCh := make(chan error, 1)
	go func() {
		errCh <- f.al.redirectOrdinarySession(context.Background(), sessionID, instruction, "telegram:42", connInst, chat1931)
	}()
	require.Eventually(t, func() bool {
		return r3PendingRedirectCount(f.al, sessionID) > 0
	}, 5*time.Second, 10*time.Millisecond,
		"R3 arrange: the second redirect's wait is registered")
	return errCh
}

// r3AwaitRedirectOutcome waits for the second redirect's own Stop to resolve
// (the lingering turn ended) and its wait to be decided.
func r3AwaitRedirectOutcome(t *testing.T, errCh <-chan error) {
	t.Helper()
	select {
	case err := <-errCh:
		require.NoError(t, err,
			"R3: the second redirect's own Stop completes once the lingering turn ends")
	case <-time.After(20 * time.Second):
		t.Fatal("R3: the second redirect's wait never resolved")
	}
}

// r3StopWithLingeringTurn fires the person's Stop while turn 1 still runs,
// gives it time to register itself on the waiting redirect (holdPending
// Redirects is the Stop's first act), then ends the provider call so every
// blocked cancel returns. Returns the Stop's error.
func r3StopWithLingeringTurn(t *testing.T, f *addrFixture, p *r3StopAwareProvider, m *session.UnifiedMeta, personID string, zero time.Time) error {
	resCh := make(chan error, 1)
	go func() {
		_, stopErr := f.al.StopSession(context.Background(), StopRequest{
			SessionID: m.ID,
			By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: personID},
		})
		t.Logf("r3 diag: StopSession returned at +%v err=%v", time.Since(zero), stopErr)
		resCh <- stopErr
	}()
	time.Sleep(500 * time.Millisecond) // the Stop has counted itself in-flight
	t.Logf("r3 diag: closing die at +%v", time.Since(zero))
	close(p.die)
	return <-resCh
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
	zero := time.Now()

	r3StartFirstRedirect(t, f, p, m.ID, r3t1FirstInstruction)
	t.Logf("r3 diag: turn 1 in call at +%v", time.Since(zero))

	errCh := r3StartSecondRedirect(t, f, m.ID, r3t1SecondInstruction)
	t.Logf("r3 diag: second redirect registered at +%v (count=%d)", time.Since(zero), p.count())

	require.NoError(t, r3StopWithLingeringTurn(t, f, p, m, "person-r3t1", zero),
		"R3-T1: the person's Stop is accepted")
	t.Logf("r3 diag: person's Stop returned at +%v", time.Since(zero))

	r3AwaitRedirectOutcome(t, errCh)
	t.Logf("r3 diag: second redirect resolved at +%v", time.Since(zero))

	// Exactly table-L's L-6 line reaches the chat, byte-exact.
	require.Eventually(t, func() bool {
		for {
			out, got := addrDrainOutbound(f.bus)
			if !got {
				return false
			}
			t.Logf("r3 diag: outbound at +%v ch=%q chat=%q content=%q", time.Since(zero), out.Channel, out.ChatID, out.Content)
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
