package gateway

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestHardCutSavesAndShowsCancelledCallBeforeTurnEnd(t *testing.T) {
	home, cfg := historyD16Config(t)
	everyToolFull(cfg, historyD16ToolName)
	cfg.Sandbox.ToolPolicies[historyD16ToolName] = "allow"
	provider := &historyD16Provider{replies: []historyD16Reply{{calls: []providers.ToolCall{
		historyD16RequestedCall(historyD16CancelledID, "blocked"),
	}}}}
	h := newHistoryD16Harness(t, home, cfg, provider, true)
	tool := newHistoryD16Tool(false)
	h.loop.RegisterTool(tool)
	inst, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{historyD16ToolName: "allow"}})
	sid, first, second := h.session(), h.connect(), h.connect()
	h.attach(first, sid)
	h.attach(second, sid)

	type turnEndSnapshot struct {
		event agent.Event
		saved []string
		err   error
	}
	ended := make(chan turnEndSnapshot, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	var holdOnce, releaseOnce, snapshotOnce sync.Once
	unhold := func() { releaseOnce.Do(func() { close(release) }) }
	h.loop.SetEventSyncTap(func(event agent.Event) {
		if p, ok := event.Payload.(agent.ToolExecEndPayload); ok && p.SessionID == sid &&
			string(p.ToolCallID) == historyD16CancelledID && p.Cancelled {
			holdOnce.Do(func() { close(entered); <-release })
		}
		if p, ok := event.Payload.(agent.TurnEndPayload); ok && p.SessionID == sid {
			// Capture at publication, not after joining the concurrent cut or
			// reading the socket. Either could let a late save hide the gap.
			snapshotOnce.Do(func() {
				entries, err := h.store.ReadTranscript(sid)
				ended <- turnEndSnapshot{event, hardCutSavedCallStates(entries), err}
			})
		}
		h.handler.hubSyncTap(event)
	})
	h.send(first, sid, "hard-cut-turn-end", "Start the ordinary fixture call.")
	historyD16Await(t, tool.started, "the ordinary call is executing before the cut")
	started := h.event(func(event agent.Event) bool {
		p, ok := event.Payload.(agent.ToolExecStartPayload)
		return ok && p.SessionID == sid && string(p.ToolCallID) == historyD16CancelledID
	})
	turn := started.Meta.TurnID
	require.NotEmpty(t, turn)
	type cutResult struct {
		turns []string
		err   error
	}
	cut := make(chan cutResult, 1)
	cutJoined := make(chan struct{})
	t.Cleanup(func() {
		unhold()
		historyD16Await(t, cutJoined, "hard cut returned after the delivery barrier opened")
	})
	go func() {
		defer close(cutJoined)
		turns, err := h.loop.InterruptSessionHard(sid, agent.ScopeSelfOnly, "hard cut")
		cut <- cutResult{turns, err}
	}()
	historyD16Await(t, entered, "the cancelled tool end reached the held delivery boundary")
	historyD16Await(t, tool.finished, "the cancelled tool returned while its end was still held")

	// Give a wrongly unjoined turn a chance to publish while its tool end
	// is held. The positive checks below still demand the exact wire order
	// and the saved record at the actual turn-end event.
	select {
	case early := <-ended:
		t.Errorf("turn ended before the cancelled call was shown; saved at turn end: %v", early.saved)
		ended <- early
	case <-time.After(time.Second):
	}
	unhold()
	historyD16Await(t, cutJoined, "hard cut joined after the cancelled end was shown")
	result := <-cut
	require.NoError(t, result.err)
	require.Equal(t, []string{turn}, result.turns)
	for _, tab := range []*websocket.Conn{first, second} {
		frames := h.readUntil(tab, func(raw []byte) bool {
			if historyD16Type(t, raw) != "done" {
				return false
			}
			var done generated.DoneFrame
			require.NoError(t, json.Unmarshal(raw, &done))
			return done.SessionId == sid && done.TurnId != nil && *done.TurnId == turn
		})
		assertHardCutSocketLifecycle(t, sid, frames, false)
	}
	select {
	case snapshot := <-ended:
		require.NoError(t, snapshot.err, "read the durable call at turn-end publication")
		require.Equal(t, turn, snapshot.event.Meta.TurnID)
		payload, ok := snapshot.event.Payload.(agent.TurnEndPayload)
		if !ok {
			t.Fatalf("turn-end event has payload type %T, want agent.TurnEndPayload", snapshot.event.Payload)
		}
		require.Equal(t, agent.TurnEndStatusAborted, payload.Status)
		require.Equal(t, []string{turn + ":cancelled"}, snapshot.saved, "one cancelled call must already be saved when the turn ends")
	case <-time.After(30 * time.Second):
		t.Fatal("finished tabs did not have a matching engine turn-end event")
	}
}

func hardCutSavedCallStates(entries []session.TranscriptEntry) []string {
	var saved []string
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == historyD16CancelledID {
				saved = append(saved, entry.TurnID+":"+call.Status)
			}
		}
	}
	return saved
}
