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
// wait goroutine decides the hand-over. Turn 1 holds inside an UNCANCELLABLE
// model call (r3StopAwareProvider ignores the call context — the head run
// showed the redirect's own Stop hard-cancels a context-respecting call, and
// the handover then admits the new turn before the person's Stop lands), so
// the second redirect's own Stop stays blocked inside it and the registered
// window stays open. The person's Stop lands in exactly that window —
// holdPendingRedirects is a non-redirect Stop's FIRST act
// (stop_session.go::StopSession), so it is counted on the waiting redirect
// before any fence wait — and ending turn 1's one call then lets both Stops
// resolve in a deterministic order: the person's Stop settles accepted, the
// second redirect's own Stop returns, and the wait's beginHandoff sees
// stopped and tells the chat L-6.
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
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// r3StopAwareProvider holds each call on its gate and ignores the call
// context — what the head run taught (count=2 while the person's Stop was
// still asleep): a redirect's own Stop HARD-cancels the current turn's
// provider call, so a context-respecting call dies instantly and the
// handover admits the new turn long before the person's Stop lands. An
// uncancellable call keeps turn 1 (and with it the registered window) alive
// until the test itself ends that ONE call — each call gets its own end
// channel (r3EndFirstCall), so ending turn 1's call cannot poison the
// handed-over turn's own call.
type r3StopAwareProvider struct {
	mu       sync.Mutex
	requests int
	gate     chan struct{}   // closed = the CURRENT holders answer; open() swaps a fresh one in
	ends     []chan struct{} // ends[i] ends call i (nil once used)
	cancels  []chan struct{} // cancels[i] closes when call i's context was cancelled
}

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
	p.requests++ // the request order indexes ends[] and cancels[]
	end := make(chan struct{})
	cancelled := make(chan struct{})
	p.ends = append(p.ends, end)
	p.cancels = append(p.cancels, cancelled)
	gate := p.gate
	p.mu.Unlock()
	if done := ctx.Done(); done != nil {
		go func() { <-done; close(cancelled) }()
	}
	select {
	case <-gate:
		return &providers.LLMResponse{Content: r3t1FirstAnswer}, nil
	case <-end:
		// context.Canceled, not a plain error: a canceled call classifies as
		// stopped and is not retried, so ending one call cannot spawn retry
		// calls that would pollute the request count.
		return nil, context.Canceled
	}
}

// r3EndCall ends the numbered call (0 = the first turn's), leaving every
// other call untouched. Idempotent.
func (p *r3StopAwareProvider) r3EndCall(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i < len(p.ends) && p.ends[i] != nil {
		close(p.ends[i])
		p.ends[i] = nil
	}
}

// r3CallCancelled reports whether the numbered call's context was cancelled
// (a Stop's cancel reached that call, whether or not the call honours it).
func (p *r3StopAwareProvider) r3CallCancelled(i int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i >= len(p.cancels) {
		return false
	}
	select {
	case <-p.cancels[i]:
		return true
	default:
		return false
	}
}

func (p *r3StopAwareProvider) GetDefaultModel() string { return "stopaware-1931" }

// open answers every call holding on the current gate and installs a fresh
// gate, so turns admitted AFTER the answer hold again.
func (p *r3StopAwareProvider) open() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.gate)
	p.gate = make(chan struct{})
}

func (p *r3StopAwareProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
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
// entry on a goroutine and returns the outcome channel. The arrange settles
// 1s so the goroutine is past its registration (the first effect of the
// entry path, local store reads only) — the row's window. The window cannot
// close early: the redirect's own Stop is blocked inside turn 1's model call
// (the gate is closed), so nothing can decide the wait before the test acts.
// The test reads no fix-internal registry, so the file builds on the parent
// of 477f0d47a too, where the plain red proof runs.
func r3StartSecondRedirect(t *testing.T, f *addrFixture, sessionID, instruction string) <-chan error {
	t.Helper()
	errCh := make(chan error, 1)
	go func() {
		errCh <- f.al.redirectOrdinarySession(context.Background(), sessionID, instruction, "telegram:42", connInst, chat1931)
	}()
	time.Sleep(1 * time.Second) // the second redirect's wait is registered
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

// r3PressStopWhileTheTurnLives fires the person's Stop while the current
// turn still holds and returns a channel carrying its error; the test
// decides when (and whether) the call is ended. The 500ms settle is the
// holdPendingRedirects window: it is a non-redirect Stop's FIRST act
// (stop_session.go::StopSession), so the Stop has counted itself in-flight
// on the waiting redirect before anything else moves.
func r3PressStopWhileTheTurnLives(t *testing.T, f *addrFixture, m *session.UnifiedMeta, personID string, zero time.Time) <-chan error {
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
	return resCh
}

// r3AwaitStopResult reads the press's outcome with a bounded wait.
func r3AwaitStopResult(t *testing.T, resCh <-chan error, what string) {
	t.Helper()
	select {
	case err := <-resCh:
		require.NoError(t, err, what)
	case <-time.After(15 * time.Second):
		t.Fatal("r3: the person's Stop never returned: " + what)
	}
}

// r3StopWithLingeringTurn presses the person's Stop and then ends turn 1's
// one call, so every blocked cancel returns in a deterministic order. It
// returns the Stop's error and does not judge it: T1 and T5 require success,
// T3 requires the acceptance failure.
func r3StopWithLingeringTurn(t *testing.T, f *addrFixture, p *r3StopAwareProvider, m *session.UnifiedMeta, personID string, zero time.Time) error {
	resCh := r3PressStopWhileTheTurnLives(t, f, m, personID, zero)
	t.Logf("r3 diag: ending turn 1's call at +%v", time.Since(zero))
	p.r3EndCall(0)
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
