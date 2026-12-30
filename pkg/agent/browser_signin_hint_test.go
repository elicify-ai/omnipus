// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

const (
	hintLine     = "Note from Omnipus, not from the page: "
	hintLogin    = hintLine + "this page has a password field for %s. If your task needs this sign-in, do it now: "
	hintNoCard   = hintLine + "this page has a password field for %s. If your task needs this sign-in, fill the form with "
	hintCode     = hintLine + "this page asks for a one-time code. "
	hintApproval = hintLine + "if the page says that nobody is signed in and doesn't show what the person asked for, "
	endOfPage    = "[/UNTRUSTED_CONTENT]"
)

// hintChat sets up a chat in which the agent may use the browser.
func hintChat(t *testing.T) (*step52World, string) {
	t.Helper()
	e := step52Start(t)
	e.w.allow(t, "browser_snapshot", "browser_evaluate", "browser_screenshot", "browser_steps")
	offerToolLevels(e.w.al.GetConfig(), "browser_snapshot", "browser_evaluate", "browser_screenshot", "browser_steps")
	return e, e.w.chatSession(t)
}

// hintScript lets the agent make the calls, one after the other.
func hintScript(w *parityFireWorld, sid string, calls ...providers.ToolCall) {
	script := make([]providers.LLMResponse, 0, len(calls)+1)
	for _, call := range calls {
		script = append(script, providers.LLMResponse{ToolCalls: []providers.ToolCall{call}})
	}
	w.provider.setScript(sid, append(script, providers.LLMResponse{Content: "Done.", FinishReason: "stop"}))
}

func hintOpen(id, url string) providers.ToolCall {
	return autoToolCall(id, "browser_navigate", fmt.Sprintf(`{"url":%q}`, url))
}

// requireHint checks that the model read the line once, alone and last, behind
// what the page says.
func requireHint(t *testing.T, w *parityFireWorld, sid, call, line string) {
	t.Helper()
	got := w.provider.resultForCall(sid, call)
	require.NotEmpty(t, got, call)
	require.Equal(t, 1, strings.Count(got, "\n"+hintLine), "%s: %s", call, got)
	last := got[strings.LastIndex(got, "\n")+1:]
	require.True(t, strings.HasPrefix(last, line), "%s: %s", call, got)
	require.NotContains(t, last, endOfPage)
	if strings.Contains(got, "[UNTRUSTED_CONTENT]") {
		require.Contains(t, got, endOfPage+"\n"+line, call)
	}
}

// The agent learns at the page what to do next, in the chat itself.
func TestSignInHint_StandsBehindTheResult(t *testing.T) {
	e, sid := hintChat(t)
	calls := []providers.ToolCall{
		hintOpen("open-login", e.pages.MainURL("/login")),
		autoToolCall("text", "browser_get_text", `{"selector":"body"}`),
		autoToolCall("outline", "browser_snapshot", `{}`),
		autoToolCall("value", "browser_evaluate", `{"js":"document.title"}`),
		autoToolCall("picture", "browser_screenshot", `{}`),
		hintOpen("open-approve", e.pages.MainURL("/approve")),
		autoToolCall("approve", "browser_get_text", `{"selector":"body"}`),
		autoToolCall("steps", "browser_steps", parityS022StepsJSON(
			stepJSON("browser_get_text", `{"selector":"body"}`),
			stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code"))),
			stepJSON("browser_get_text", `{"selector":"body"}`))),
	}
	hintScript(e.w, sid, calls...)
	parityFireDispatchChatTurn(t, e.w.al, sid, "sign in")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	for _, call := range []string{"text", "outline", "value", "picture"} {
		requireHint(t, e.w, sid, call, fmt.Sprintf(hintLogin, e.site))
	}
	requireHint(t, e.w, sid, "approve", hintApproval)
	requireHint(t, e.w, sid, "steps", hintCode)
	for _, call := range []string{"open-login", "open-approve"} {
		require.NotContains(t, e.w.provider.resultForCall(sid, call), hintLine)
	}
}

// A person reads a card in the web app only, so a scheduled run is not sent to one.
func TestSignInHint_InAScheduledRun(t *testing.T) {
	e := step52Start(t)
	e.w.allow(t, "goal_claim")
	const taskID = "hint-task"
	criteria := []task.AcceptanceCriterion{behaviorCriterion("the login page was read", "browser_get_text")}
	e.w.taskWithGoal(t, taskID, criteria, criteria)
	sid := e.w.startTask(t, taskID)
	hintScript(e.w, sid,
		hintOpen("open-login", e.pages.MainURL("/login")), autoToolCall("login", "browser_get_text", `{"selector":"body"}`),
		hintOpen("open-code", e.pages.MainURL("/code")), autoToolCall("code", "browser_get_text", `{"selector":"body"}`),
		autoToolCall("hint-claim", "goal_claim", `{"status":"blocked","evidence":"the hint row reached its pages"}`))
	_ = waitForUnattendedRunEnd(t, e.w.al, taskID)

	requireHint(t, e.w, sid, "login", fmt.Sprintf(hintNoCard, e.site))
	got := e.w.provider.resultForCall(sid, "code")
	require.Contains(t, got, "code")
	require.NotContains(t, got, hintLine)
}

// The line is part of the saved chat, so the model reads the same after a restart.
func TestSignInHint_StaysAfterARestart(t *testing.T) {
	e, sid := hintChat(t)
	calls := map[string]string{"login": fmt.Sprintf(hintLogin, e.site), "code": hintCode}
	hintScript(e.w, sid,
		hintOpen("open-login", e.pages.MainURL("/login")), autoToolCall("login", "browser_get_text", `{"selector":"body"}`),
		hintOpen("open-code", e.pages.MainURL("/code")), autoToolCall("code", "browser_get_text", `{"selector":"body"}`),
		step52AskCode("fill", "The code from the text message"))
	parityFireDispatchChatTurn(t, e.w.al, sid, "sign in")
	_, err := step52AnswerCode(e, step52WaitCard(t, e, sid), step52Owner(t, e, sid), "481516")
	require.NoError(t, err)
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	before := map[string]string{}
	for call, line := range calls {
		requireHint(t, e.w, sid, call, line)
		before[call] = e.w.provider.resultForCall(sid, call)
	}
	before["fill"] = e.w.provider.resultForCall(sid, "fill")
	require.Contains(t, before["fill"], `"ticked":"Remember this device"`)
	require.NotContains(t, before["fill"], `"unticked"`)
	require.NotContains(t, before["fill"], hintLine)

	answers := parityFireAssistantCount(t, e.w.al, sid)
	e.w = e.w.restartOnSameHome(t)
	hintScript(e.w, sid)
	parityFireDispatchChatTurn(t, e.w.al, sid, "and now?")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, answers)
	for call := range calls {
		require.Equal(t, before[call], e.w.provider.resultForCall(sid, call), call)
	}
}

// S-052.52: an agent that hasn't loaded the tool for the card learns its name and how
// to load it. An agent that may not use the tool still can't.
func TestSignInHint_NamesAToolThatIsNotLoaded(t *testing.T) {
	const load = " Load a tool you don't have yet with ToolSearch."
	start := func(t *testing.T, waits config.ToolPolicy) (*step52World, string) {
		e := step52Start(t)
		e.w.allow(t, "browser_snapshot")
		inst, ok := e.w.al.GetRegistry().GetAgent("mia")
		require.True(t, ok)
		policy := *inst.LoadToolPolicy()
		policies := map[string]config.ToolPolicy{}
		for name, value := range policy.Policies {
			policies[name] = value
		}
		policies["browser_wait"] = waits
		policy.Policies = policies
		inst.StoreToolPolicy(&policy)
		e.w.al.GetConfig().Sandbox.ToolVisibility = freshInstallLevels(nil)

		sid := e.w.chatSession(t)
		hintScript(e.w, sid,
			autoToolCall("load", "ToolSearch", `{"names":["browser_navigate","browser_snapshot"]}`),
			hintOpen("open", e.pages.MainURL("/approve")),
			autoToolCall("look", "browser_snapshot", `{}`),
			step52AskWatch("too-early", "Approve the sign-in on your phone"),
			autoToolCall("load-wait", "ToolSearch", `{"names":["browser_wait"]}`),
			step52AskWatch("ask", "Approve the sign-in on your phone"))
		parityFireDispatchChatTurn(t, e.w.al, sid, "sign in")
		return e, sid
	}
	requireLine := func(t *testing.T, e *step52World, sid string) {
		t.Helper()
		requireHint(t, e.w, sid, "look", hintApproval)
		look := e.w.provider.resultForCall(sid, "look")
		require.Contains(t, look, "browser_wait with ask_person")
		require.True(t, strings.HasSuffix(look, load), look)
	}

	t.Run("allowed", func(t *testing.T) {
		e, sid := start(t, config.ToolPolicyAllow)
		card := step52WaitCard(t, e, sid)
		require.Empty(t, card.Fields)
		require.Contains(t, e.w.provider.resultForCall(sid, "too-early"), "is not available in this request")
		requireLine(t, e, sid)
		e.pages.ApproveSignIn(e.pages.MainURL("/approve"))
		parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
		require.Contains(t, e.w.provider.resultForCall(sid, "ask"), "The page has moved on")
	})
	t.Run("not allowed", func(t *testing.T) {
		e, sid := start(t, config.ToolPolicyDeny)
		parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
		requireLine(t, e, sid)
		require.Contains(t, e.w.provider.resultForCall(sid, "load-wait"), "denied by this agent's policy")
		require.Contains(t, e.w.provider.resultForCall(sid, "ask"), "permission_denied")
		require.Empty(t, step52Snapshot(t, e, sid))
	})
}
