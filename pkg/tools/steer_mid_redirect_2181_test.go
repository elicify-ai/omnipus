package tools

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
// Epic #2181 fix round 2, RED test for hands-on row H-5 (#1214) — spec
// docs/internal/specs/delegation-control-2181-spec.md §16 row H-5, FR-014
// ("A steer to a helper mid-redirect MUST be delivered once to the
// redirected turn without a second revival"), §4 US-6 AS-1 ("a helper whose
// redirect is in progress ... the steer is queued into that helper's
// steering and delivered in the redirected turn, and no second revival
// starts"). CA rulings 06:27Z/07:15Z 17 Dec (#cross-team 1583007211574136894
// / 1583018982783451220): a steer sent immediately after a redirect is
// ACCEPTED (no "stop in flight" refusal), delivered once, no second revival.
//
// PLAN (elicify-test-writing step 1)
//   - Behaviour under test: the live steer entry — the delegate tool's
//     action="steer" (what the parent agent's tool call runs; the hands-on
//     refusals are exactly this entry's output) — when the helper's
//     redirect has been ACCEPTED and its stop is still in flight.
//   - Specification source: the spec lines above. Never the code's current
//     output.
//   - Unit boundary: the REAL DelegateTool over a REAL lifecycle store; the
//     steering sink is the only fake (it records delivery and revival; the
//     refusal under test reads only the record, the sink never runs on the
//     red path).
//   - Expected values: from FR-014/AS-1 — accepted (queued), delivered
//     exactly once, no second revival.
//   - What would break this (mutations, deferred to CHECK per RED scope):
//     dropping the enqueue; queueing twice; reviving alongside the redirect.
//   - Known gap: this entry does not drive the WS/gateway front; the
//     helper-side delivery receipt is the steering queue's own, as test 10
//     already pins.
//
// RED on c744c5451: delegate_followup.go's in-flight-fence guard refuses the
// steer with "delegate: steer: session ... is stopping (a stop is in flight
// for its current generation); retry the steer once it has stopped" — the
// hands-on H-5 observation (two steers at redirect+1.4 s and +2.6 s refused;
// only a steer after the revival was accepted). The landed-stop case right
// above the guard already queues ("joins the existing steering queue ...
// no second revival"); the in-flight fence does not.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// h5Sink records every delivery and every revival attempt the delegate tool
// makes against it. RedirectPending returns true for the sessions in its
// map — the redirect-accepted state the real sink (the AgentLoop) reports
// between the redirect's acceptance and its replacement turn's dispatch.
type h5Sink struct {
	mu               sync.Mutex
	enqueued         []providers.Message
	revives          int
	reviveAsRedirect int
	pending          map[string]bool
}

func (s *h5Sink) EnqueueSteeringMessage(scope, agentID string, msg providers.Message, correlationID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enqueued = append(s.enqueued, msg)
	return "corr-h5-1", nil
}

func (s *h5Sink) EnqueueSteeringMessageWithStatus(scope, agentID string, msg providers.Message, correlationID string) (string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enqueued = append(s.enqueued, msg)
	return "corr-h5-1", 0, nil
}

func (s *h5Sink) ReviveStoppedSession(_ context.Context, _ string, _ steer.Principal, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revives++
	return false, nil
}

func (s *h5Sink) ReviveStoppedSessionAsRedirect(_ context.Context, _ string, _ steer.Principal, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reviveAsRedirect++
	return false, nil
}

func (s *h5Sink) RedirectPending(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending[sessionID]
}

// TestDelegateSteer_MidRedirectQueuedOnceNoSecondRevival_2181 — FR-014/H-5.
// The helper's redirect has been accepted ("Redirect accepted ... replaced
// with the new instruction"): its current-generation stop is in flight and
// the redirect replacement is pending. A steer sent NOW must be accepted and
// queued exactly once for the redirected turn, with no second revival.
func TestDelegateSteer_MidRedirectQueuedOnceNoSecondRevival_2181(t *testing.T) {
	tool := NewDelegateTool("test-model", 0, 0)
	lc := session.NewLifecycleStore(t.TempDir())
	tool.SetLifecycleStore(lc)
	sink := &h5Sink{pending: map[string]bool{"helper-mid": true}}
	tool.SetSteeringSink(sink)
	tool.SetSessionMessagingEnabled(func() bool { return true })

	// The redirect-accepted record, exactly as the live redirect leaves it:
	// the state is still RUNNING (the dying turn is registered) and a Stop
	// fence is stamped for the CURRENT generation (in flight, not landed).
	require.NoError(t, lc.Persist(&session.LifecycleRecord{
		SessionID:      "helper-mid",
		Generation:     3,
		State:          session.LifecycleRunning,
		Stop:           &session.Stop{Generation: 3},
		OwnerScopeKind: session.OwnerScopeHuman,
		SteeredBy:      &session.SteeredBy{SteeringSessionID: "parent-1", RootSessionID: "parent-1"},
		WorkspaceID:    "ws-h5",
		AgentID:        "worker",
	}))

	ctx := WithTranscriptSessionID(context.Background(), "parent-1")
	res := tool.Execute(ctx, map[string]any{
		"action": "steer", "session_id": "helper-mid", "text": "also reply BRAVO",
	})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"FR-014 (spec L575): a steer to a helper mid-redirect must be ACCEPTED (queued for the "+
			"redirected turn), never refused; got refusal: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "stop is in flight",
		"FR-014: the in-flight refusal sentence must not be the steer's outcome")

	sink.mu.Lock()
	delivered := len(sink.enqueued)
	text := ""
	if delivered > 0 {
		text = sink.enqueued[0].Content
	}
	revives, asRedirect := sink.revives, sink.reviveAsRedirect
	sink.mu.Unlock()
	require.Equal(t, 1, delivered,
		"FR-014: the mid-redirect steer must be delivered ONCE to the redirected turn; got %d", delivered)
	require.True(t, strings.Contains(text, "also reply BRAVO"),
		"the queued steer must carry the person's instruction verbatim; got %q", text)
	require.Zero(t, revives,
		"US-6 AS-1: no second revival may start — the redirect's own revival is the only one")
	require.Zero(t, asRedirect,
		"US-6 AS-1: no redirect-revival may start from a mere steer")
}
