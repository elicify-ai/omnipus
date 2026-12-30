package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func TestReviewScratch_OversizeRefusalFollowsEarlierResult(t *testing.T) {
	const first, second = "review-order-a", "review-order-b"
	gate := newTogetherGate("/first")
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{"/first": "review-first-marker"}, nil)
	provider := testutil.NewScenario()
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	base := `{"url":"` + server.URL + `/not-run?extra="}`
	bound := al.UserMessageBound()
	require.Greater(t, bound, len(base))
	arguments := strings.Replace(base, `="}`, `=`+strings.Repeat("q", bound-len(base)+1)+`"}`, 1)
	require.Len(t, arguments, bound+1)
	provider.WithToolCalls([]providers.ToolCall{
		togetherFetchCall(first, server.URL+"/first"),
		autoToolCall(second, "fetch_url", arguments),
	}).WithText("review complete")
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	_, entered := waitTogetherPaths(gate, []string{"/first"}, togetherSettleWait)
	gate.releaseAll()
	require.True(t, entered, "first HTTP body entered")
	require.True(t, turn.wait(togetherSettleWait), "turn finished")
	require.NoError(t, turn.err)
	require.Equal(t, 2, provider.CallCount())
	msgs := togetherToolMessages(provider.LastMessages())
	require.Len(t, msgs, 2)
	require.Equal(t, []string{first, second}, []string{msgs[0].ToolCallID, msgs[1].ToolCallID}, "the oversized refusal followed the earlier result")
	require.Contains(t, msgs[0].Content, "review-first-marker")
	require.Contains(t, msgs[1].Content, tools.ToolArgumentsTooLargeCode)
	require.Equal(t, []string{"/first"}, gate.enteredPaths())
}

func TestReviewScratch_FailedPredecessorEndsQuotaWait(t *testing.T) {
	gate := newTogetherGate("/first", "/not-run")
	t.Cleanup(gate.releaseAll)
	server := togetherFetchGateServer(t, gate, map[string]string{"/first": "review-first-marker", "/not-run": "must-not-run"}, nil)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		togetherFetchCall("review-fault-a", server.URL+"/first"),
		togetherFetchCall("review-fault-b", server.URL+"/not-run"),
	}).WithText("must not be requested after the write fault")
	al := newRepeatStopLoop(t, provider)
	registerTogetherFetchTool(t, al)
	require.NotNil(t, al.rateLimiter)
	al.GetConfig().Sandbox.RateLimits.MaxAgentToolCallsPerMinute = 1
	ends := make(chan TurnEndPayload, 8)
	al.SetEventSyncTap(func(event Event) {
		if end, ok := event.Payload.(TurnEndPayload); event.Kind == EventKindTurnEnd && ok && end.IsRoot {
			ends <- end
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	var fault *reviewResultWriteFault
	turn := startTogetherTranscriptTurn(t, al, nil, func(run *togetherTurn) {
		// Use a quota-limited agent; the built-in agent is exempt.
		run.inst.AgentType = "custom"
		store, ok := run.inst.Sessions.(*session.UnifiedStore)
		require.True(t, ok, "the agent must use the real session store")
		fault = &reviewResultWriteFault{UnifiedStore: store}
		run.inst.Sessions = fault
	})
	_, entered := waitTogetherPaths(gate, []string{"/first"}, togetherSettleWait)
	gate.releaseAll()
	require.True(t, entered, "first HTTP body entered")
	require.True(t, turn.wait(togetherSettleWait), "turn finished after the write fault")
	require.True(t, fault.refused, "the first tool result reached the targeted storage fault")
	require.Equal(t, []string{"/first"}, gate.enteredPaths(), "the second argument was beyond the quota")
	require.Equal(t, 1, provider.CallCount(), "a failed predecessor must return from tool admission without another model request")
	require.ErrorIs(t, turn.err, errReviewResultWrite)
	select {
	case end := <-ends:
		require.Equal(t, turn.sid, end.SessionID)
		require.Equal(t, TurnEndStatusError, end.Status)
		require.Equal(t, 1, end.Iterations, "failed settlement must not enter another model iteration even if its archive reload fails before the provider call")
	default:
		t.Fatal("did not receive the completed turn's end event")
	}
}

var errReviewResultWrite = errors.New("one tool result write refused")

// Only the first result's append fails; the model can still read the real
// store afterwards. Faulting every write would mask an extra model request.
type reviewResultWriteFault struct {
	*session.UnifiedStore
	refused bool
}

func (s *reviewResultWriteFault) AppendModelMessage(ctx context.Context, key string, in session.ModelAppend) (session.ModelSlot, session.WindowView, error) {
	if in.Message.Role == "tool" && in.Message.ToolCallID == "review-fault-a" && !s.refused {
		s.refused = true
		return session.ModelSlot{}, session.WindowView{}, errReviewResultWrite
	}
	return s.UnifiedStore.AppendModelMessage(ctx, key, in)
}
