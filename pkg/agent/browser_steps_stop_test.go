package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// pressStop is a person's Stop for the running turn, and reports whether it was accepted.
func pressStop(al *AgentLoop) bool {
	ts := al.getAnyActiveTurnState()
	if ts == nil {
		return false
	}
	out, err := al.RequestCancel(context.Background(), CancelScope{SessionID: ts.sessionKey, TurnOnly: true},
		CancelCanceller{UserID: "mia", Channel: "web"}, CancelHooks{})
	return err == nil && out.Fired
}

// lateHardCut keeps the hard cut out of a test: what ends the run is the Stop.
func lateHardCut(t *testing.T) {
	old := cancelHardAbortDelay
	cancelHardAbortDelay = time.Minute
	t.Cleanup(func() { cancelHardAbortDelay = old })
}

// stepsRun is what a turn with one browser_steps call left behind.
type stepsRun struct {
	starts []ToolExecStartPayload
	call   []ToolExecEndPayload
	turns  []TurnEndPayload
}

func runTurnWithSteps(t *testing.T, al *AgentLoop, drive func()) stepsRun {
	t.Helper()
	sub, unsubscribe := parityS022SubscribeCalls(al)
	defer unsubscribe()
	drive()
	var run stepsRun
	for {
		select {
		case evt := <-sub.C:
			switch p := evt.Payload.(type) {
			case ToolExecStartPayload:
				run.starts = append(run.starts, p)
			case ToolExecEndPayload:
				if p.Tool == "browser_steps" {
					run.call = append(run.call, p)
				}
			case TurnEndPayload:
				run.turns = append(run.turns, p)
			}
		case <-time.After(time.Second):
			return run
		}
	}
}

// stopAtHook presses Stop while the hooks of one tool are asked.
type stopAtHook struct {
	parityS022DenySendHook
	tool    string
	press   func()
	pressed atomic.Bool
}

func (h *stopAtHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == h.tool && h.pressed.CompareAndSwap(false, true) {
		h.press()
	}
	return nil, HookDecision{Action: HookActionContinue}, nil
}

// Once a Stop is accepted no further step starts. The one that runs may finish.
func TestBrowserSteps_StopStartsNoFurtherStep(t *testing.T) {
	names := []string{"browser_navigate", "browser_click", "browser_hover"}
	for _, row := range []struct {
		name         string
		during, hook string // the step that runs, or is about to, at the Stop
		afterGroup   bool
		done         int
		wantStatus   string
	}{
		{name: "no stop", done: 3},
		{name: "during the first step", during: "browser_navigate", done: 1},
		{name: "before the second step starts", hook: "browser_click", done: 1, wantStatus: "cancelled"},
		{name: "during the last step", during: "browser_hover", done: 3},
		{name: "after the last step finishes", afterGroup: true, done: 3, wantStatus: "success"},
	} {
		t.Run(row.name, func(t *testing.T) {
			lateHardCut(t)
			provider := testutil.NewScenario().
				WithToolCalls([]providers.ToolCall{autoToolCall("steps", "browser_steps", parityS022StepsJSON(
					stepJSON(names[0], `{"url":"https://shop.example"}`),
					stepJSON(names[1], `{"text":"Add"}`),
					stepJSON(names[2], `{"text":"Order now"}`),
				))}).
				WithText("done")
			al, _ := parityS022Loop(t, provider, true, false, nil)
			allowed := map[string]string{"browser_steps": "allow"}
			for _, name := range names {
				allowed[name] = "allow"
			}
			stubs := parityS022StubSteps(t, al, names, allowed)
			var accepted atomic.Bool
			press := func() { accepted.Store(pressStop(al)) }
			if row.during != "" {
				stubs[row.during].fn = func(context.Context, map[string]any) *tools.ToolResult {
					press()
					return &tools.ToolResult{ForLLM: row.during + " done"}
				}
			}
			if row.hook != "" {
				require.NoError(t, al.MountHook(NamedHook("stop-at", &stopAtHook{tool: row.hook, press: press})))
			}
			if row.afterGroup {
				// The group's result reaches this hook only after all of its steps have returned.
				hook := &heldStopAfterToolHook{tool: "browser_steps", press: func() bool {
					press()
					return accepted.Load()
				}}
				require.NoError(t, al.MountHook(NamedHook("stop-after-group", hook)))
			}

			var sid string
			run := runTurnWithSteps(t, al, func() {
				if row.wantStatus == "" {
					parityS022Turn(t, al, "three things", "steps-stop")
					return
				}
				sid = runSavedBrowserStepsTurn(t, al)
			})

			stopped := row.during != "" || row.hook != "" || row.afterGroup
			require.Equal(t, stopped, accepted.Load(), "the Stop is accepted")
			for i, name := range names {
				want := int32(0)
				if i < row.done {
					want = 1
				}
				assert.Equal(t, want, stubs[name].callCount(), "step %d, %s", i+1, name)
			}
			require.Len(t, run.call, 1, "the whole call ends once")
			text := run.call[0].Result
			assert.Contains(t, text, fmt.Sprintf("browser_steps: %d of 3 steps are done.", row.done))
			if row.done < 3 {
				assert.Contains(t, text, "3 steps are done. The turn was stopped.\n1. browser_navigate: done")
				assert.Contains(t, text, "\n2. browser_click: not run\n3. browser_hover: not run")
			} else {
				assert.NotContains(t, text, "stopped")
				assert.NotContains(t, text, "not run")
			}
			assert.False(t, run.call[0].IsError, "the call has not failed")
			require.Len(t, run.turns, 1, "the turn ends once")
			assert.Equal(t, TurnEndStatusCompleted, run.turns[0].Status)
			if stopped {
				assert.Equal(t, 1, provider.CallCount(), "the model is not asked again")
			}
			if row.wantStatus != "" {
				require.Len(t, run.starts, 1, "only the whole browser_steps call starts in live chat")
				assert.Equal(t, "browser_steps", run.starts[0].Tool)
				assert.Equal(t, session.ToolCallID("steps"), run.starts[0].ToolCallID)
				assert.Equal(t, sid, run.starts[0].SessionID)
				assert.Equal(t, row.wantStatus == "cancelled", run.call[0].Cancelled, "the live group status is %s", row.wantStatus)
				saved := reloadBrowserStepsCall(t, al.GetSessionStore(), sid)
				assert.Equal(t, row.wantStatus, saved.Status, "the reloaded group has the same status")
				if row.hook != "" {
					assertSavedBrowserStepsStop(t, saved)
				}
			}
		})
	}
}

func runSavedBrowserStepsTurn(t *testing.T, al *AgentLoop) string {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	store := al.GetSessionStore()
	const channel = "webchat"
	meta, err := store.NewSession(session.SessionTypeChat, channel, inst.ID)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	_, err = al.runAgentLoop(context.Background(), inst, processOptions{
		SessionKey: meta.ID, Channel: channel, ChatID: meta.ID, WorkspaceID: ws,
		UserMessage: "three things", DefaultResponse: defaultResponse,
		TranscriptSessionID: meta.ID, TranscriptStore: store,
	})
	require.NoError(t, err)
	return meta.ID
}

func reloadBrowserStepsCall(t *testing.T, store *session.UnifiedStore, sid string) session.ToolCall {
	t.Helper()
	reopened, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	page, err := reopened.ReadChatHistoryPage(context.Background(), sid, session.ChatHistoryPageOptions{
		Limit: session.DefaultChatHistoryLimit,
		// Fixture sizing only; the assertion exercises history visibility.
		Weigh: func(_ context.Context, page session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
			n := int64(256 + len(page.Entries)*128)
			return session.ChatHistoryWeight{RESTBytes: n, WSBytes: n, ProjectedBytes: n}, nil
		},
	})
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, group := range page.Entries {
		calls = append(calls, group.Entry.ToolCalls...)
	}
	require.Len(t, calls, 1, "only the parent call has a saved display record, not the stopped step")
	assert.Equal(t, "browser_steps", calls[0].Tool)
	assert.Equal(t, session.ToolCallID("steps"), calls[0].ID)
	return calls[0]
}

func assertSavedBrowserStepsStop(t *testing.T, call session.ToolCall) {
	t.Helper()
	text, ok := call.Result["text"].(string)
	require.True(t, ok, "the parent has a saved result to display")
	// The page text of a finished step is marked as untrusted, so it stands between the two.
	assert.Contains(t, text, "1 of 3 steps are done. The turn was stopped.\n1. browser_navigate: done\n")
	assert.Contains(t, text, "\n2. browser_click: not run\n3. browser_hover: not run")
}

// On a real page: the button of the last step is not clicked after a Stop.
func TestBrowserSteps_StopLeavesTheButtonAlone(t *testing.T) {
	for name, stop := range map[string]bool{"stop": true, "no stop": false} {
		t.Run(name, func(t *testing.T) {
			lateHardCut(t)
			provider := testutil.NewScenario()
			al, _ := parityS022Loop(t, provider, true, true, nil)
			var accepted, ordered atomic.Bool
			pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprint(w, `<button onclick="this.textContent='Added'">Add</button>`+
						`<button onclick="var x = new XMLHttpRequest(); x.open('POST', '/order', false); x.send()">Order now</button>`)
					if stop {
						accepted.Store(pressStop(al))
					}
				case "/order":
					ordered.Store(true)
				}
			}))
			t.Cleanup(pages.Close)
			provider.WithToolCalls([]providers.ToolCall{autoToolCall("steps", "browser_steps", parityS022StepsJSON(
				stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.URL)),
				stepJSON("browser_click", `{"text":"Add"}`),
				stepJSON("browser_click", `{"text":"Order now"}`),
			))}).WithText("done")
			parityS022Allow(t, al, map[string]config.ToolPolicy{
				"browser_steps": config.ToolPolicyAllow, "browser_navigate": config.ToolPolicyAllow,
				"browser_click": config.ToolPolicyAllow,
			})

			run := runTurnWithSteps(t, al, func() { parityS022Turn(t, al, "three things", "steps-stop") })

			require.Equal(t, stop, accepted.Load(), "the Stop is accepted")
			require.Len(t, run.call, 1)
			assert.Contains(t, run.call[0].Result, "1. browser_navigate: done")
			assert.Equal(t, !stop, ordered.Load(), "Order now was clicked; got: %s", run.call[0].Result)
		})
	}
}
