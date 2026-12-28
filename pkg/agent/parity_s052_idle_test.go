// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s052_idle_test.go — S-052.21. Oracle: browser-agent-parity-spec.md,
// row S-052.21 —
//
//	nobody watches; the 5-minute limit for unused tabs is 2 s in the test;
//	the page is in a normal tab; in a tab of the agent's own while a person
//	drives (two) | ask; after 6 s the person answers | The page is still
//	there and got the code.

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

func TestParity_S052_21_UnwatchedTabSurvivesIdleLimitUntilAnswer(t *testing.T) {
	t.Run("normal tab", func(t *testing.T) { step52IdleAnswer(t, false) })
	t.Run("own tab while a person drives", func(t *testing.T) { step52IdleAnswer(t, true) })
}

// step52StartIdle is step52Start with the unused-tab limit the row sets (2s).
func step52StartIdle(t *testing.T, idle time.Duration) *step52World {
	t.Helper()
	pages := browserpages.Start(t)
	e := &step52World{w: newParityFireLoopTuned(t, true, 0, idle), pages: pages}
	e.site = parityFireSite(pages)
	e.logBuf = parityFireLogCapture(t)
	e.readAudit = parityS022Audit(t, e.w.al)
	e.w.allow(t, "browser_navigate", "browser_type", "browser_click",
		"browser_get_text", "browser_wait", "browser_open_tab", "request_secret")
	return e
}

// step52IdleAnswer asks, lets the unused-tab sweep run across the 6s the row
// waits, then the person answers. Nobody is watching the browser.
func step52IdleAnswer(t *testing.T, ownTab bool) {
	t.Helper()
	const code = "481516"
	e := step52StartIdle(t, 2*time.Second)
	sid := e.w.chatSession(t)
	owner := step52Owner(t, e, sid)
	if ownTab {
		step52DriveThenOwnTab(t, e, sid)
	} else {
		e.w.provider.setScript(sid, step52IdleScript(e))
		parityFireDispatchChatTurn(t, e.w.al, sid, "finish the sign-in on "+e.site)
	}
	card := step52WaitCard(t, e, sid)
	require.Eventually(t, func() bool {
		return len(e.w.al.BrowserManagers()) > 0
	}, 30*time.Second, 25*time.Millisecond, "the browser manager is resolved")
	mgr := e.w.al.BrowserManagers()[0]
	// The sweep stamps a tab it has not judged, then judges it next time.
	// Two sweeps across 6s are the test's short form of the unused-tab limit.
	mgr.ReapIdleSessions()
	time.Sleep(6 * time.Second)
	mgr.ReapIdleSessions()
	_, err := step52AnswerCode(e, card, owner, code)
	require.NoError(t, err, "the page is still there: the answer is taken (S-052.21)")
	require.Eventually(t, func() bool {
		for _, post := range e.pages.Of("code") {
			got, _ := post.Det["code"].(string)
			if got == code {
				return true
			}
		}
		return false
	}, 30*time.Second, 25*time.Millisecond, "the page got the code (S-052.21)")
}

func step52IdleScript(e *step52World) []providers.LLMResponse {
	return []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-21-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-21-ask", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-21-verify", "browser_click", `{"selector":"#verify"}`)}},
		{Content: "The code is in.", FinishReason: "stop"},
	}
}

// step52DriveThenOwnTab opens the agent's own tab while a person drives.
func step52DriveThenOwnTab(t *testing.T, e *step52World, sid string) {
	t.Helper()
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-21-account", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/account")))}},
		{Content: "The account page is open.", FinishReason: "stop"},
	})
	parityFireDispatchChatTurn(t, e.w.al, sid, "open the account page")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	e.w.personTakesWheel(t, sid)
	e.w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-21-tab", "browser_open_tab",
			fmt.Sprintf(`{"url":%q}`, e.pages.MainURL("/code")))}},
		{ToolCalls: []providers.ToolCall{step52AskCode("s052-21-ask", "enter the code the website sent")}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s052-21-verify", "browser_click", `{"selector":"#verify"}`)}},
		{Content: "The code is in.", FinishReason: "stop"},
	})
	step52OperatorMessage(t, e, sid, "open the code page in your own tab")
}
