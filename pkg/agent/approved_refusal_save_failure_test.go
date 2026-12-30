package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// A valid input which fails one encoding at the real archive boundary. The
// next encoding can succeed, so an incorrect fallback append is observable.
type approvedRefusalSaveFault struct {
	failNext bool
	failures int
}

func (f *approvedRefusalSaveFault) MarshalJSON() ([]byte, error) {
	if f.failNext {
		f.failNext = false
		f.failures++
		return nil, errors.New("fixture: replacement encoding failed")
	}
	return json.Marshal(uat6cCmd)
}

func TestApprovedRefusalReceiptFailureKeepsOneSavedCallAndWarns(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		settle     func(*agentLoopRunTurnToolsExecute, providers.ToolCall) *DeniedAskResult
	}{
		{"policy changed", "Not run: tool execution was denied by policy.", func(ex *agentLoopRunTurnToolsExecute, call providers.ToolCall) *DeniedAskResult {
			return ex.settleWaitingCall(call, "policy_denied")
		}},
		{"Stop before dispatch", "Not run: the turn was stopped before this tool call could start.", (*agentLoopRunTurnToolsExecute).settleApprovedCall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUAT6cTranscriptFixture(t)
			f.ts.routingSessionID = session.RoutingSessionID(f.sid)
			ex := f.execution()
			al := ex.rx.rr.rq.ri.rf.rt.al
			al.eventBus = NewEventBus()
			t.Cleanup(al.eventBus.Close)
			live := al.eventBus.Subscribe(16)
			recordAskPendingToolCall(f.ts, uat6cCall, "bash", map[string]any{"command": uat6cCmd})
			before := toolCallsFor(t, f.store, f.sid, uat6cCall)
			require.Len(t, before, 1, "instrument: the waiting receipt was saved before approval")
			require.Equal(t, "pending", before[0].Status)
			fault := &approvedRefusalSaveFault{failNext: true}
			ex.recordArgs = map[string]any{"command": fault}
			denial := tc.settle(ex, providers.ToolCall{ID: string(uat6cCall), Name: "bash"})

			require.Equal(t, 1, fault.failures, "instrument: replacement reached the one-shot encoding failure")
			require.Equal(t, 1, f.rawCallCount(t), "a failed replacement cannot append a second receipt with the same call ID")
			require.Equal(t, before, toolCallsFor(t, f.store, f.sid, uat6cCall), "the failed settle has not been saved or reported as a successful write")
			require.NotNil(t, denial, "failed persistence must not suppress the live refusal payload")
			require.Equal(t, uat6cCall, denial.ToolCallID)
			require.Equal(t, f.sid, denial.SessionID)
			require.Equal(t, tc.text, denial.Text)
			select {
			case event := <-live.C:
				require.Equal(t, EventKindError, event.Kind)
				warning, ok := event.Payload.(ErrorPayload)
				require.True(t, ok)
				require.Equal(t, "session_save", warning.Stage)
				require.Equal(t, f.sid, warning.SessionID)
				require.Equal(t, string(CodeUnknown), warning.Code)
				require.Equal(t, MessageNotSavedReply, warning.Message)
			default:
				t.Fatal("the failed receipt save must warn the live chat as well as return its refusal")
			}
			require.True(t, f.ts.turnFailed, "the turn cannot report success after a failed save")
		})
	}
}

type approvedRefusalController func(context.Context, PolicyApprovalReq) (bool, string, bool)

func (a approvedRefusalController) RequestApproval(ctx context.Context, req PolicyApprovalReq) (bool, string, bool) {
	return a(ctx, req)
}

func TestApprovedRefusalWithReplacementReadFailurePublishesRefusalAndWarning(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		stop       bool
	}{
		{"policy changed", "Not run: tool execution was denied by policy.", false},
		{"Stop before dispatch", "Not run: the turn was stopped before this tool call could start.", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "approved-refusal-on-save-error"
			call := providers.ToolCall{ID: id, Function: &providers.FunctionCall{Name: uat6cAskTool, Arguments: `{"command":"approved fixture"}`}}
			provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{call}).WithText("The requested operation did not run.")
			al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
				cfg.Sandbox.ToolPolicies = map[string]string{uat6cAskTool: "ask"}
				offerToolLevels(cfg, uat6cAskTool)
			})
			inst, ok := al.GetRegistry().GetAgent("mia")
			require.True(t, ok)
			const tool = uat6cAskTool
			allow := make(chan struct{})
			close(allow)
			external := &uat6cParkedTool{entered: make(chan map[string]any, 1), release: allow}
			inst.Tools.Register(external)
			inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{tool: "ask"}})
			store := al.GetSessionStore()
			saved, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			sid := saved.ID
			instrumented := make(chan *turnState, 1)
			al.SetToolApprover(approvedRefusalController(func(ctx context.Context, req PolicyApprovalReq) (bool, string, bool) {
				ts := turnStateFromContext(ctx)
				if ts == nil {
					ts, _ = al.GetActiveTurnHookForSession(sid).(*turnState)
				}
				if ts == nil || req.ToolCallID != id || req.SessionID != sid {
					return false, "fixture did not reach the addressed approval", false
				}
				prior, known := ts.callRecordFor(id)
				if !known || prior.tc.Status != "pending" {
					return false, "fixture did not save its waiting receipt", false
				}
				// Simulate failure reading the addressed prior receipt during
				// replacement. The real disk row and append path remain intact.
				prior.addr.EntryID += "-stale"
				ts.rememberCallRecord(prior.tc, prior.addr)
				if tc.stop {
					if !ts.ClaimCancel() {
						return false, "fixture Stop did not win the first claim", false
					}
				} else {
					inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{tool: "deny"}})
				}
				instrumented <- ts
				return true, "", false // the human's Allow once response to the pending approval
			}))
			live := al.SubscribeEvents(128)
			t.Cleanup(func() { al.UnsubscribeEvents(live.ID) })
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			_, runErr := al.runAgentLoop(ctx, inst, processOptions{
				SessionKey: "agent:mia:session:" + sid, Channel: "webchat", ChatID: sid,
				UserMessage: "Run the ordinary fixture call.", UserInitiated: true, DefaultResponse: defaultResponse,
				TranscriptSessionID: sid, TranscriptStore: store,
			})
			require.NoError(t, ctx.Err(), "the turn must settle without the fixture's safety timeout")
			var ts *turnState
			select {
			case ts = <-instrumented:
			default:
				t.Fatalf("fixture did not inject a replacement read failure during the real approval: %v", runErr)
			}
			require.Zero(t, external.calls.Load(), "there is no successful or actual tool execution behind the refusal")
			assertApprovedRefusalWarningEvents(t, live, sid, id, tc.text)
			require.True(t, ts.turnFailed, "the failed write must be reflected in the turn's delivery verdict")
		})
	}
}

func assertApprovedRefusalWarningEvents(t *testing.T, live EventSubscription, sid, id, text string) {
	t.Helper()
	var denials []string
	var warnings []string
	for {
		select {
		case event := <-live.C:
			switch p := event.Payload.(type) {
			case ToolExecSkippedPayload:
				if p.DeniedAsk != nil && string(p.DeniedAsk.ToolCallID) == id {
					require.Equal(t, sid, p.DeniedAsk.SessionID)
					denials = append(denials, p.DeniedAsk.Text)
				}
			case ErrorPayload:
				if p.Stage == "session_save" {
					require.Equal(t, sid, p.SessionID)
					warnings = append(warnings, p.Message)
				}
			case ToolExecStartPayload:
				require.NotEqual(t, id, string(p.ToolCallID), "the refused call may not have a live start")
			case ToolExecEndPayload:
				require.NotEqual(t, id, string(p.ToolCallID), "the refusal is not an execution outcome")
			}
		default:
			require.Equal(t, []string{text}, denials, "the actual live publisher sees one exact refusal")
			require.Equal(t, []string{MessageNotSavedReply}, warnings, "the same turn warns the person once about the failed save")
			return
		}
	}
}
