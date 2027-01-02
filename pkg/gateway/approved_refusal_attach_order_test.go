//go:build s1seams

package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func TestApprovedStopRefusalAttachBetweenSavedReceiptAndLiveEvent(t *testing.T) {
	const id = "approved-refusal-attach-order"
	const text = "Not run: the turn was stopped before this tool call could start."
	home, cfg := historyD16Config(t)
	everyToolFull(cfg, historyD16ToolName)
	cfg.Sandbox.AutoApprove = false
	cfg.Sandbox.ToolPolicies[historyD16ToolName] = "ask"
	provider := &historyD16Provider{replies: []historyD16Reply{{calls: []providers.ToolCall{historyD16RequestedCall(id, "completed")}}}}
	h := newHistoryD16Harness(t, home, cfg, provider, true)
	tool := newHistoryD16Tool(false)
	h.loop.RegisterTool(tool)
	inst, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "ask"}})
	reg := newApprovalRegistryV2(64, 120*time.Second)
	reg.setResolutionListener(h.handler.broadcastToolApprovalResolved)
	h.handler.approvalRegV2 = reg
	h.api.approvalReg = reg
	h.loop.SetToolApprover(newPolicyApproverAdapter(reg, h.handler))

	sid := h.session()
	tabA, tabB := h.connect(), h.connect()
	atStart, resumeStart := make(chan struct{}), make(chan struct{})
	atDenial, resumeDenial, forwarded := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var startReached, startReleased, denialReached, denialReleased sync.Once
	unblockStart := func() { startReleased.Do(func() { close(resumeStart) }) }
	unblockDenial := func() { denialReleased.Do(func() { close(resumeDenial) }) }
	defer unblockStart()
	defer unblockDenial()
	t.Cleanup(testseam.SetBeforeToolStart(func(callID string) {
		if callID == id {
			startReached.Do(func() { close(atStart); <-resumeStart })
		}
	}))
	h.loop.SetEventSyncTap(func(event agent.Event) {
		p, ok := event.Payload.(agent.ToolExecSkippedPayload)
		if ok && p.DeniedAsk != nil && string(p.DeniedAsk.ToolCallID) == id {
			first := false
			denialReached.Do(func() { first = true; close(atDenial); <-resumeDenial })
			h.handler.hubSyncTap(event)
			if first {
				close(forwarded)
			}
			return
		}
		h.handler.hubSyncTap(event)
	})
	var armBind atomic.Bool
	bindSawPublication := make(chan bool, 1)
	setAttachHook(t, func(boundSID string) {
		if boundSID != sid || !armBind.CompareAndSwap(true, false) {
			return
		}
		// B has bound, but its snapshot has not read yet. Queue the live
		// frame during that hold, after the saved receipt was verified.
		unblockDenial()
		select {
		case <-forwarded:
			bindSawPublication <- true
		case <-time.After(5 * time.Second):
			bindSawPublication <- false
		}
	})
	h.attach(tabA, sid)
	h.send(tabA, sid, "approve-then-attach", "Run the ordinary fixture call.")
	frames := h.readUntil(tabA, func(raw []byte) bool { return historyD16Type(t, raw) == "tool_approval_required" })
	var card generated.ToolApprovalRequiredFrame
	require.NoError(t, json.Unmarshal(frames[len(frames)-1], &card))
	require.Equal(t, id, card.ToolCallId)
	require.Equal(t, sid, card.SessionId)
	require.True(t, reg.isPending(card.ApprovalId))
	body, err := json.Marshal(generated.ToolApprovalActionRequest{Action: generated.ToolApprovalActionRequestActionAllowOnce})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+card.ApprovalId, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.api.withAuth(h.api.HandleToolApprovals)(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	historyD16Await(t, atStart, "approved call reached the real start gate")
	require.NoError(t, tabA.WriteJSON(generated.CancelFrame{Type: "cancel", SessionId: sid}))
	h.readUntil(tabA, func(raw []byte) bool {
		if historyD16Type(t, raw) != "cancel_stage" {
			return false
		}
		var stage generated.CancelStageFrame
		require.NoError(t, json.Unmarshal(raw, &stage))
		return stage.SessionId == sid && stage.Stage == "graceful"
	})
	unblockStart()
	historyD16Await(t, atDenial, "the refusal is about to be published")
	entries, err := h.store.ReadTranscript(sid)
	require.NoError(t, err)
	var statuses []string
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == id {
				statuses = append(statuses, call.Status)
				require.Equal(t, text, call.Result["text"])
			}
		}
	}
	require.Equal(t, []string{"denied"}, statuses, "the refusal is saved once before tab B binds")

	armBind.Store(true)
	replay := h.attach(tabB, sid)
	select {
	case publishedUnderHold := <-bindSawPublication:
		require.True(t, publishedUnderHold, "live publication reached the real gateway while tab B was binding")
	default:
		t.Fatal("tab B did not pass through the bind barrier")
	}
	replayed := attachOrderRefusals(t, sid, id, text, replay)
	require.Len(t, replayed, 1, "tab B must read the one saved refusal")
	require.NotNil(t, replayed[0].HistoryOrigin, "the first refusal was read from saved history")
	require.NoError(t, tabB.WriteJSON(generated.PingFrame{Type: "ping"}))
	live := h.readUntil(tabB, func(raw []byte) bool { return historyD16Type(t, raw) == "pong" })
	late := attachOrderRefusals(t, sid, id, text, live)
	for _, result := range late {
		require.Nil(t, result.HistoryOrigin)
	}
	t.Logf("attach wire observation: call=%s replay results=%d live results=%d; rendering is a separate assertion", id, len(replayed), len(late))
	require.Empty(t, tool.invocations(), "the refused ordinary tool never executed")
}

func attachOrderRefusals(t *testing.T, sid, id, text string, frames [][]byte) []generated.ToolCallResultFrame {
	t.Helper()
	var got []generated.ToolCallResultFrame
	for _, raw := range frames {
		if historyD16Type(t, raw) != "tool_call_result" {
			continue
		}
		var result generated.ToolCallResultFrame
		require.NoError(t, json.Unmarshal(raw, &result))
		if result.CallId != id {
			continue
		}
		require.Equal(t, sid, result.SessionId)
		require.Equal(t, historyD16ToolName, result.Tool)
		require.Equal(t, "error", result.Status)
		var body any
		switch value := result.Result.(type) {
		case string:
			body = value
		case map[string]any:
			body = value["text"]
		}
		if result.Error != nil {
			require.Equal(t, text, *result.Error)
			if body == nil {
				body = *result.Error
			}
		}
		require.Equal(t, text, body)
		got = append(got, result)
	}
	return got
}
