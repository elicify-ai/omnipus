package gateway

// F1-04 "D live", CA ruling option A (2026-12-05 05:56Z, Discord #cross-team;
// record: coordination repo decisions/2026-12-05-ca-2084-deny-live.md):
//
//	When an ask-policy call is denied, the gateway forwards the denial as an
//	ordinary tool_call_result frame — status "error", the saved reason as the
//	result text, the same frame the replay sends.
//
// CA conditions under test:
//  1. the reason comes from the same source the transcript saves — asserted
//     as IDENTITY between the frame's result and the transcript's settled
//     denied call result (there must be no second copy of the sentence);
//  2. it applies to every denied ask (denied / expired / cancelled) and to
//     every tool, not only delete_task;
//  3. exactly one result frame per call.
//
// Oracle: the CA ruling above plus docs/tasks.md:133 — "When a reason came
// back, the alert names the action and then gives that reason as it was
// received ... This is the same live and when you reopen the chat later."
// The one pinned SENTENCE in this file (the "user" row's "Not run: the
// approval request was denied.") is the ADR-058 D2 illustrative wording:
// pkg/agent/tool_denial.go's own header states the table's wording for the
// ADR-given rows matches that ADR verbatim. Nothing here is read off this
// tree's forwarding code.
//
// RED today: events are translated once per event by the production hub tap
// (websocket_forward_hub.go::hubSyncTap), and the per-connection forwarder
// lists agent.EventKindToolExecSkipped among the kinds it never translates
// (websocket_forward.go:172) — so a live chat never hears that an asked call
// was denied. The denial reaches a reload only through replay, which maps
// the saved "denied" call to wire status "error" with the saved reason as
// the result (pkg/gateway/replay.go, the frame this ruling names).
//
// Harness: the chat-links RED harness style (chat_links_turn_forward_red_test.go)
// — a REAL agent turn on the real AgentLoop with a scripted provider, the
// production hub tap, and a real bound wsConn. The ask-policy stub tool never
// executes: a stub approver denies it, which drives the production
// denyAskedCall path (pkg/agent/loop_run_turn_tools.go:1078) end to end —
// settleAskToolCallTranscript (pkg/agent/approval_transcript.go:165) first
// settles the transcript call to "denied" with the saved reason, then the
// loop emits agent.EventKindToolExecSkipped (payload ToolExecSkippedPayload,
// pkg/agent/events.go:499 — fields Tool and Reason only, no call id).

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// denyLiveApprover denies every ask with its reason and records the call id it
// was asked about — the fixture input the forwarded frame must name.
type denyLiveApprover struct {
	mu     sync.Mutex
	reason string
	calls  int
	callID string
}

func (a *denyLiveApprover) RequestApproval(_ context.Context, req agent.PolicyApprovalReq) (bool, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.callID = req.ToolCallID
	return false, a.reason, false
}

func (a *denyLiveApprover) askedCallID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.callID
}

func (a *denyLiveApprover) callCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// denyLiveStubTool is an ask-policy fixture tool that must never execute —
// the approver denies it before execution, exactly like a person's Deny.
type denyLiveStubTool struct {
	tools.BaseTool
	name      string
	wasCalled atomic.Bool
}

func (d *denyLiveStubTool) Name() string { return d.name }

func (d *denyLiveStubTool) Description() string {
	return "F1-04 deny-live stub for " + d.name + " — must never execute"
}

func (d *denyLiveStubTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func (d *denyLiveStubTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

func (d *denyLiveStubTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	d.wasCalled.Store(true)
	return &tools.ToolResult{ForLLM: "executed — this should never happen", IsError: false}
}

// denyLiveRun drives one REAL web turn whose single ask-policy tool call is
// denied by the stub approver, and returns every frame the bound live
// connection received plus the transcript's settled denied call — the source
// the CA names for the frame's reason.
type denyLiveRun struct {
	sessionID string
	callID    string
	frames    []map[string]any
	saved     session.ToolCall
}

func runDeniedAskTurn(t *testing.T, toolName, denialReason string) denyLiveRun {
	t.Helper()

	// Step 1: one call to the ask-policy tool, denied with the given reason.
	// Step 2: recovery text — proves the turn continued past the denial.
	provider := testutil.NewScenario().
		WithToolCall(toolName, `{}`).
		WithText("understood — I will not retry that tool")
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         1024,
				MaxToolIterations: 4,
			},
			List: []config.AgentConfig{{
				ID:    "mia",
				Name:  "Mia",
				Model: &config.AgentModelConfig{Primary: "scripted-model"},
			}},
		},
	}
	// The release's offer gate (pkg/agent/tool_offer_gate.go, refused by the
	// loop's toolNotOfferedRefusal check) turns away a call whose tool the
	// request did not offer — the RED run's base predated that gate, so the
	// harness must offer the stub the way a real deployment's config does.
	// Visibility is orthogonal to the ask policy under test: the ask gate,
	// the approver and every assertion below are unchanged.
	offerToolLevels(cfg, toolName)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, provider)

	stub := &denyLiveStubTool{name: toolName}
	al.RegisterTool(stub)
	// Ask policy for the stub tool on every agent (Constraint #6: the
	// per-agent entry tightens the ceiling to ask; the denial then flows
	// through the production denyAskedCall path).
	for _, id := range al.GetRegistry().ListAgentIDs() {
		inst, ok := al.GetRegistry().GetAgent(id)
		if !ok {
			continue
		}
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{
			Policies: map[string]config.ToolPolicy{toolName: config.ToolPolicyAsk},
		})
	}
	approver := &denyLiveApprover{reason: denialReason}
	al.SetToolApprover(approver)

	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	owner := "deny-live-owner"
	ws := testHarnessWorkspaceMembershipID
	err = al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{Owner: &owner, WorkspaceID: &ws})
	if err != nil {
		t.Fatalf("SetMeta: %v", err)
	}

	handler := &WSHandler{hubs: newHubRegistry("deny-live-ta"), agentLoop: al}
	conn := &wsConn{sendCh: make(chan []byte, 64), doneCh: make(chan struct{})}
	if _, ok := handler.hubs.getOrCreate(meta.ID).bindLive(conn); !ok {
		t.Fatalf("bindLive %s", meta.ID)
	}
	turned := make(chan struct{}, 1)
	al.SetEventSyncTap(func(evt agent.Event) {
		// Forward first — the production tap the browser's frames come from.
		handler.hubSyncTap(evt)
		if evt.Kind == agent.EventKindTurnEnd {
			select {
			case turned <- struct{}{}:
			default:
			}
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	loopDone := make(chan error, 1)
	go func() { loopDone <- al.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case runErr := <-loopDone:
			if runErr != nil && !errors.Is(runErr, context.Canceled) {
				t.Errorf("loop shutdown: %v", runErr)
			}
		case <-time.After(10 * time.Second):
			t.Error("loop did not stop")
		}
	})

	content := "please " + toolName + " for me"
	err = al.GetSessionStore().AppendTranscriptStrict(meta.ID, session.TranscriptEntry{
		ID: "deny-live-user-" + toolName + "-" + denialReason, Role: "user", AgentID: "mia", Content: content, Timestamp: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("transcript: %v", err)
	}
	err = msgBus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "deny-live-" + toolName + "-" + denialReason,
		SessionID:     meta.ID,
		SessionKey:    "agent:mia:session:" + meta.ID,
		GatewayUserID: "deny-live-owner",
		UserInitiated: true,
		Sender:        bus.SenderInfo{CanonicalID: "human:deny-live-owner"},
		Content:       content,
	})
	if err != nil {
		t.Fatalf("PublishInbound: %v", err)
	}

	select {
	case <-turned:
	case <-time.After(15 * time.Second):
		t.Fatal("the denied ask turn never finished")
	}
	if approver.callCount() != 1 {
		t.Fatalf("approver consulted %d times, want 1", approver.callCount())
	}
	if stub.wasCalled.Load() {
		t.Fatalf("the stub tool executed — it was denied, not approved")
	}

	// The transcript's settled denied call: settleAskToolCallTranscript
	// (pkg/agent/approval_transcript.go:165) stores Status "denied" and the
	// saved reason under Result — the SAME source the CA names for the frame.
	entries, err := al.GetSessionStore().ReadTranscript(meta.ID)
	if err != nil {
		t.Fatalf("ReadTranscript: %v", err)
	}
	var saved *session.ToolCall
	for _, e := range entries {
		for _, tc := range e.ToolCalls {
			if string(tc.ID) == approver.askedCallID() && tc.Status == "denied" {
				copied := tc
				saved = &copied
			}
		}
	}
	if saved == nil {
		t.Fatalf("transcript holds no denied call %s — the fixture precondition (the production denial path settled the call) failed", approver.askedCallID())
	}

	// Let the tap's own frame writes land before draining the connection.
	return denyLiveRun{
		sessionID: meta.ID,
		callID:    approver.askedCallID(),
		frames:    chatLinksFrames(conn),
		saved:     *saved,
	}
}

// denyLiveResultFrames filters one call's tool_call_result frames.
func denyLiveResultFrames(frames []map[string]any, callID string) []map[string]any {
	var out []map[string]any
	for _, f := range frames {
		if f["type"] == "tool_call_result" && f["call_id"] == callID {
			out = append(out, f)
		}
	}
	return out
}

// assertOneDenialResultFrame is the CA ruling as assertions: exactly one
// tool_call_result frame for the denied call (condition 3), status "error"
// (option A), and — option 1 (addendum 07:30Z) — a result that is the saved
// reason STRING, exactly the transcript's saved Result["text"] (condition 1:
// one source, no second copy of the sentence; not the replay's persisted
// map).
func assertOneDenialResultFrame(t *testing.T, r denyLiveRun, toolName, reason string) {
	t.Helper()
	got := denyLiveResultFrames(r.frames, r.callID)
	if len(got) != 1 {
		t.Fatalf("live connection got %d tool_call_result frames for denied call %s (%s, reason %q), want exactly 1 — the gateway never tells the chat the ask was denied (CA 2026-12-05 deny-live option A, condition 3; docs/tasks.md:133 \"the same live and when you reopen the chat later\")",
			len(got), r.callID, toolName, reason)
	}
	frame := got[0]
	if frame["session_id"] != r.sessionID {
		t.Fatalf("denial frame session_id = %v, want %s", frame["session_id"], r.sessionID)
	}
	if frame["status"] != "error" {
		t.Fatalf("denial frame status = %v, want \"error\" (CA option A: an ordinary tool_call_result, the same frame the replay sends)", frame["status"])
	}
	resultText, ok := frame["result"].(string)
	if !ok {
		t.Fatalf("denial frame result = %#v (%T), want the saved reason as a STRING — CA 2026-12-05 option 1: the live frame's result is the transcript's saved Result[\"text\"], not the replay's persisted map (condition: same source)",
			frame["result"], frame["result"])
	}
	if resultText != r.saved.Result["text"] {
		t.Fatalf("denial frame result = %q, want exactly the transcript's saved Result[\"text\"] %q — one source, no second copy of the sentence (CA 2026-12-05 option 1, condition: same source)",
			resultText, r.saved.Result["text"])
	}
}

// A person's Deny on delete_task: exactly ONE tool_call_result frame for that
// call_id, status "error", carrying the reason the transcript saves. The
// saved sentence is pinned to the ADR-058 D2 illustrative wording for the
// "user" denial ("Not run: the approval request was denied.").
func TestDenyLive_UserDeniedDeleteTask_OneErrorResultFrameWithSavedReason(t *testing.T) {
	r := runDeniedAskTurn(t, "delete_task", "user")
	assertOneDenialResultFrame(t, r, "delete_task", "user")
	if r.saved.Result["text"] != "Not run: the approval request was denied." {
		t.Fatalf("transcript saved text = %#v, want the ADR-058 D2 \"user\" wording \"Not run: the approval request was denied.\"", r.saved.Result["text"])
	}
}

// CA condition 2 — an expired approval is the same denial on the wire.
func TestDenyLive_ExpiredApprovalDenial_ForwardsTheSameFrame(t *testing.T) {
	r := runDeniedAskTurn(t, "delete_task", "timeout")
	assertOneDenialResultFrame(t, r, "delete_task", "timeout")
}

// CA condition 2 — a cancelled approval is the same denial on the wire.
func TestDenyLive_CancelledDenial_ForwardsTheSameFrame(t *testing.T) {
	r := runDeniedAskTurn(t, "delete_task", "cancel")
	assertOneDenialResultFrame(t, r, "delete_task", "cancel")
}

// CA condition 2 — the frame is not delete_task-specific: any denied ask
// reaches the live chat the same way.
func TestDenyLive_NonTaskToolDenied_ForwardsTheSameFrame(t *testing.T) {
	r := runDeniedAskTurn(t, "web_fetch", "user")
	assertOneDenialResultFrame(t, r, "web_fetch", "user")
}
