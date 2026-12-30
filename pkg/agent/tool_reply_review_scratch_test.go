package agent

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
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
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	_, entered := waitTogetherPaths(gate, []string{"/first"}, togetherSettleWait)
	if !entered {
		gate.releaseAll()
		t.Fatal("first HTTP body did not enter")
	}
	_, restore := togetherBlockTranscript(t, turn.store, turn.sid)
	gate.releaseAll()
	require.True(t, turn.wait(togetherSettleWait), "turn finished after the write fault")
	restore()
	require.Equal(t, 1, provider.CallCount(), "a failed predecessor must return from tool admission without another model request")
	require.Error(t, turn.err)
	require.Equal(t, []string{"/first"}, gate.enteredPaths())
}
