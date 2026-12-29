package agent

// held_step_status_test.go — how the turn engine records a browser step that
// was held or stopped: an accepted Stop that prevents the next browser_steps
// step is "cancelled"; a step that really succeeded or really failed keeps
// "success" / "error" even when Stop arrives right after it, so a Stop cannot
// turn an outcome into something it was not.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

type heldAgentRun struct {
	ends  []ToolExecEndPayload
	turns []TurnEndPayload
}

func heldRunAgentTurn(t *testing.T, al *AgentLoop, content, sessionKey string) heldAgentRun {
	t.Helper()
	sub, unsubscribe := parityS022SubscribeCalls(al)
	defer unsubscribe()
	parityS022Turn(t, al, content, sessionKey)
	var run heldAgentRun
	for {
		select {
		case evt := <-sub.C:
			switch p := evt.Payload.(type) {
			case ToolExecEndPayload:
				run.ends = append(run.ends, p)
			case TurnEndPayload:
				run.turns = append(run.turns, p)
			}
		case <-time.After(time.Second):
			return run
		}
	}
}

func heldEndFor(t *testing.T, run heldAgentRun, callID string) ToolExecEndPayload {
	t.Helper()
	var found []ToolExecEndPayload
	for _, end := range run.ends {
		if string(end.ToolCallID) == callID {
			found = append(found, end)
		}
	}
	require.Len(t, found, 1, "the call %s must end exactly once", callID)
	return found[0]
}

func heldTranscriptCall(t *testing.T, al *AgentLoop, sessionID, callID string) session.ToolCall {
	t.Helper()
	var got []session.ToolCall
	require.Eventuallyf(t, func() bool {
		entries, err := al.GetSessionStore().ReadTranscript(sessionID)
		if err != nil {
			return false
		}
		got = got[:0]
		for _, e := range entries {
			if e.Type != session.EntryTypeToolCall {
				continue
			}
			for _, tc := range e.ToolCalls {
				if string(tc.ID) == callID {
					got = append(got, tc)
				}
			}
		}
		return len(got) >= 1
	}, 5*time.Second, 20*time.Millisecond, "saved transcript of %s must hold call %s", sessionID, callID)
	require.Len(t, got, 1, "call %s must be saved exactly once", callID)
	return got[0]
}

func heldDecodeJSON(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &m), "result must be JSON; got: %s", text)
	return m
}

// heldStopAfterToolHook presses Stop once, right after one tool's result came
// back and before the engine records it.
type heldStopAfterToolHook struct {
	parityS022DenySendHook
	tool     string
	press    func() bool
	pressed  atomic.Bool
	accepted atomic.Bool
}

func (h *heldStopAfterToolHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	if result.Tool == h.tool && h.pressed.CompareAndSwap(false, true) {
		h.accepted.Store(h.press())
	}
	return result, HookDecision{Action: HookActionContinue}, nil
}

// A person's Stop that prevents the next browser_steps step ends the whole
// call as "cancelled" — live and saved — with the answer still listing what
// was done and what was not run.
func TestHeldStepStatus_BrowserStepsStopBeforeNextStepIsCancelled(t *testing.T) {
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
			accepted.Store(pressStop(al))
		case "/order":
			ordered.Store(true)
		}
	}))
	t.Cleanup(pages.Close)
	provider.WithToolCalls([]providers.ToolCall{autoToolCall("steps", "browser_steps", parityS022StepsJSON(
		stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.URL)),
		stepJSON("browser_click", `{"text":"Add"}`),
		stepJSON("browser_click", `{"text":"Order now"}`),
	))}).WithText("unreached")
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps": config.ToolPolicyAllow, "browser_navigate": config.ToolPolicyAllow,
		"browser_click": config.ToolPolicyAllow,
	})

	run := heldRunAgentTurn(t, al, "three things", "held-steps-stop")

	require.True(t, accepted.Load(), "the Stop is accepted")
	ev := heldEndFor(t, run, "steps")
	assert.True(t, ev.Cancelled, "a Stop that prevented the next step must read cancelled, not success or error")
	assert.False(t, ev.IsError, "a stopped step is not a failure")
	text := ev.Result
	assert.True(t, strings.HasPrefix(text,
		"browser_steps: 1 of 3 steps are done. The turn was stopped.\n1. browser_navigate: done\n"),
		"the stopped run must name what ran; got: %s", text)
	assert.True(t, strings.HasSuffix(text, "\n2. browser_click: not run\n3. browser_click: not run"),
		"the stopped run must name the steps that did not run; got: %s", text)
	assert.False(t, ordered.Load(), "the last step must not run after the Stop")
	assert.Equal(t, 1, provider.CallCount(), "the model is not asked again after Stop")

	saved := heldTranscriptCall(t, al, ev.SessionID, "steps")
	assert.Equal(t, "cancelled", saved.Status, "the saved step must also read cancelled")
	assert.Equal(t, "browser_steps", saved.Tool)
	assert.Empty(t, saved.Error, "a cancelled step keeps its answer as a result, not as an error")
	require.NotNil(t, saved.Result)
	assert.Equal(t, text, saved.Result["text"], "the saved answer stays word for word")
}

// A real success stays "success" even when Stop arrives right after it.
func TestHeldStepStatus_SuccessWithStopRightAfterStaysSuccess(t *testing.T) {
	lateHardCut(t)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<title>Held Success Page</title><p id="ok">ready</p>`)
	}))
	t.Cleanup(page.Close)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("held-success", "browser_navigate", fmt.Sprintf(`{"url":%q}`, page.URL+"/"))}).
		WithText("unreached")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{"browser_navigate": config.ToolPolicyAllow})
	hook := &heldStopAfterToolHook{tool: "browser_navigate", press: func() bool { return pressStop(al) }}
	require.NoError(t, al.MountHook(NamedHook("held-stop-after-success", hook)))

	run := heldRunAgentTurn(t, al, "open the page", "held-success-session")

	require.True(t, hook.accepted.Load(), "the Stop is accepted")
	ev := heldEndFor(t, run, "held-success")
	assert.False(t, ev.IsError, "the navigate really succeeded; got: %s", ev.Result)
	assert.False(t, ev.Cancelled, "a step that ended well stays success, also with Stop right after it")
	inner, opened := strings.CutPrefix(ev.Result, "[UNTRUSTED_CONTENT]\n")
	inner, closed := strings.CutSuffix(inner, "\n[/UNTRUSTED_CONTENT]")
	require.True(t, opened && closed, "page content keeps its mark; got: %s", ev.Result)
	body := heldDecodeJSON(t, inner)
	assert.Equal(t, "Held Success Page", body["title"])
	assert.Equal(t, page.URL+"/", body["url"])

	saved := heldTranscriptCall(t, al, ev.SessionID, "held-success")
	assert.Equal(t, "success", saved.Status)
	assert.Empty(t, saved.Error)
	require.NotNil(t, saved.Result)
	assert.Equal(t, ev.Result, saved.Result["text"])
	assert.Equal(t, 1, provider.CallCount(), "no model round is asked after the Stop")
}

// A real error stays "error" even when Stop arrives right after it.
func TestHeldStepStatus_ErrorWithStopRightAfterStaysError(t *testing.T) {
	lateHardCut(t)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<title>Held Error Page</title><button id="btn">Add</button>`)
	}))
	t.Cleanup(page.Close)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("held-nav", "browser_navigate", fmt.Sprintf(`{"url":%q}`, page.URL))}).
		WithToolCalls([]providers.ToolCall{autoToolCall("held-error", "browser_click", `{"selector":"##x"}`)}).
		WithText("unreached")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_navigate": config.ToolPolicyAllow, "browser_click": config.ToolPolicyAllow,
	})
	hook := &heldStopAfterToolHook{tool: "browser_click", press: func() bool { return pressStop(al) }}
	require.NoError(t, al.MountHook(NamedHook("held-stop-after-error", hook)))

	run := heldRunAgentTurn(t, al, "click the bad selector", "held-error-session")

	require.True(t, hook.accepted.Load(), "the Stop is accepted")
	ev := heldEndFor(t, run, "held-error")
	assert.True(t, ev.IsError, "the click really failed; got: %s", ev.Result)
	assert.False(t, ev.Cancelled, "a real error stays error, also with Stop right after it")
	assert.Contains(t, ev.Result, "the browser can't read the selector ##x")

	saved := heldTranscriptCall(t, al, ev.SessionID, "held-error")
	assert.Equal(t, "error", saved.Status)
	assert.Equal(t, ev.Result, saved.Error, "the failure reason stays word for word")
	assert.Nil(t, saved.Result, "a real error keeps the error shape, not a cancelled result map")
	assert.Equal(t, 2, provider.CallCount(), "no model round is asked after the Stop")
}
