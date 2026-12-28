//go:build s1seams

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// FR-36/S-47: a stopped, approved picture settles in both attached tabs;
// rebuilding the chat later must not be necessary to clear either tab.
func TestStoppedApprovedPictureSettlesTwoTabsAndReconnect(t *testing.T) {
	const id = "picture-approved-then-stopped"
	const tool = "create_image"
	const refusal = "Not run: the turn was stopped before this tool call could start."
	picture := imagefixture.Picture(t, color.NRGBA{B: 168, A: 255})
	var providerStarts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		providerStarts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write(imagefixture.Answer(picture, `{}`))
		assert.NoError(t, err, "write provider fixture response")
	}))
	t.Cleanup(server.Close)
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	prompt := "Draw a blue kite."
	step := imageSocketStep{id: id, tool: tool, name: "kite.png", prompt: prompt, description: prompt}
	f := newImageSocketFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies[tool] = "ask"
		cfg.Sandbox.AutoApprove = false
	}, step)
	reg := newApprovalRegistryV2(64, 120*time.Second)
	reg.setResolutionListener(f.handler.broadcastToolApprovalResolved)
	f.handler.approvalRegV2 = reg
	f.api.approvalReg = reg
	f.loop.SetToolApprover(newPolicyApproverAdapter(reg, f.handler))

	reached, release := make(chan struct{}), make(chan struct{})
	var entered, released sync.Once
	unblock := func() { released.Do(func() { close(release) }) }
	t.Cleanup(testseam.SetBeforeToolStart(func(callID string) {
		if callID == id {
			entered.Do(func() { close(reached) })
			<-release
		}
	}))
	defer unblock()

	tabA := f.peer
	agentID, client := "mia", "person-"+id
	require.NoError(t, tabA.WriteJSON(generated.MessageFrame{Type: "message", AgentId: &agentID,
		SessionId: &f.sid, Origin: soChatOrigin(f.sid), ClientMessageId: &client, Content: prompt}))
	initialA := f.readUntil(tabA, func(raw []byte) bool {
		return historyD16Type(t, raw) == string(generated.WsFrameTypeToolApprovalRequired)
	})
	var card generated.ToolApprovalRequiredFrame
	require.NoError(t, json.Unmarshal(initialA[len(initialA)-1], &card))
	require.Equal(t, f.sid, card.SessionId)
	require.Equal(t, id, card.ToolCallId)
	require.Equal(t, tool, card.ToolName)
	require.Equal(t, prompt, card.Args["prompt"])
	require.True(t, reg.isPending(card.ApprovalId), "tab A raised a real pending approval")

	tabB := f.connect()
	pending := pictureApprovalSnapshot(t, f.sid, f.attach(tabB, f.sid))
	require.NotNil(t, pending.ActiveTurn, "tab B attached while the same turn was waiting")
	require.Len(t, pending.PendingApprovals, 1)
	require.Equal(t, card.ApprovalId, pending.PendingApprovals[0].ApprovalId)
	require.Equal(t, id, pending.PendingApprovals[0].ToolCallId)
	require.Equal(t, card.TurnId, pending.PendingApprovals[0].TurnId)

	acceptPictureApproval(t, f.api, card.ApprovalId)
	historyD16Await(t, reached, "the approved picture reached start admission")
	require.Zero(t, providerStarts.Load(), "approval alone has not sent the picture request")
	require.NoError(t, tabA.WriteJSON(generated.CancelFrame{Type: "cancel", SessionId: f.sid}))
	stopA := f.readUntil(tabA, func(raw []byte) bool {
		if historyD16Type(t, raw) != string(generated.WsFrameTypeCancelStage) {
			return false
		}
		var stage generated.CancelStageFrame
		require.NoError(t, json.Unmarshal(raw, &stage))
		return stage.SessionId == f.sid && stage.Stage == "graceful"
	})
	unblock() // Start admission resumes only after the actual web Stop is accepted.
	event := f.event(func(e agent.Event) bool {
		return e.Kind == agent.EventKindTurnEnd && e.Meta.TurnID == card.TurnId
	})
	end, ok := event.Payload.(agent.TurnEndPayload)
	require.True(t, ok)
	require.Equal(t, f.sid, end.SessionID)
	require.Equal(t, agent.TurnEndStatusCompleted, end.Status, "graceful Stop before dispatch does not hard-abort the turn")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	require.True(t, f.loop.WaitForActiveRequestsContext(ctx), "the stopped turn has exited")

	// The pong closes each live observation after synchronous turn publication.
	// Tab B's initial history projection is not part of its live interval.
	afterStopA := pictureApprovalLiveThroughPong(t, tabA)
	liveA := make([][]byte, 0, len(initialA)+len(stopA)+len(afterStopA))
	liveA = append(liveA, initialA...)
	liveA = append(liveA, stopA...)
	liveA = append(liveA, afterStopA...)
	liveB := pictureApprovalLiveThroughPong(t, tabB)
	assertOneToolRefusal(t, f.sid, id, tool, refusal, "tab A live", liveA, true)
	assertOneToolRefusal(t, f.sid, id, tool, refusal, "tab B live", liveB, true)
	assert.False(t, reg.isPending(card.ApprovalId), "the real approval is not pending after Stop")

	server.Close()
	assert.Zero(t, providerStarts.Load(), "the stopped call never sent even headers to the provider")
	fresh := f.attach(f.connect(), f.sid)
	assertOneToolRefusal(t, f.sid, id, tool, refusal, "fresh attach", fresh, false)
	assertRefusalSnapshotIdle(t, f.sid, fresh)
	assertSavedToolRefused(t, f.historyD16Harness, f.sid, id, tool)
}

func pictureApprovalSnapshot(t *testing.T, sid string, frames [][]byte) generated.SessionStateFrame {
	t.Helper()
	var snapshot generated.CatchUpCompleteFrame
	require.NoError(t, json.Unmarshal(frames[len(frames)-1], &snapshot))
	require.Equal(t, sid, snapshot.SessionId)
	require.Equal(t, "snapshot", snapshot.Mode)
	for _, raw := range frames {
		if historyD16Type(t, raw) == string(generated.WsFrameTypeSessionState) {
			var state generated.SessionStateFrame
			require.NoError(t, json.Unmarshal(raw, &state))
			if state.SessionId != nil && *state.SessionId == sid {
				return state
			}
		}
	}
	t.Fatal("tab B did not receive a session-scoped snapshot")
	return generated.SessionStateFrame{}
}

func acceptPictureApproval(t *testing.T, api *restAPI, approvalID string) {
	t.Helper()
	body, err := json.Marshal(generated.ToolApprovalActionRequest{Action: generated.ToolApprovalActionRequestActionAllowOnce})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+approvalID, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.withAuth(api.HandleToolApprovals)(w, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got generated.ToolApprovalResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, approvalID, got.ApprovalId)
	require.Equal(t, generated.ToolApprovalResponseActionAllowOnce, got.Action)
	require.Equal(t, generated.ToolApprovalResponseStatusOk, got.Status)
}

func pictureApprovalLiveThroughPong(t *testing.T, tab *websocket.Conn) [][]byte {
	t.Helper()
	require.NoError(t, tab.WriteJSON(generated.PingFrame{Type: string(generated.WsFrameTypePing)}))
	require.NoError(t, tab.SetReadDeadline(time.Now().Add(30*time.Second)))
	var frames [][]byte
	for {
		_, raw, err := tab.ReadMessage()
		require.NoError(t, err, "attached tab must stay connected after Stop")
		if historyD16Type(t, raw) == string(generated.WsFrameTypePong) {
			return frames
		}
		frames = append(frames, raw)
	}
}
