package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const parityTabWait = 20 * time.Second

var parityTabTexts = [2]string{"agent text", "helper text"}

func parityToolCall(ctx context.Context, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
	role := "agent"
	switch turn {
	case parityTurnPerson:
		role = "person"
	case parityTurnHelper:
		role = "helper"
	}
	owner := ""
	if turn == parityTurnPerson {
		owner = "parity-person"
	}
	ctx = tools.WithSessionKey(ctx, "webchat:parity-2306-"+role)
	ctx = tools.WithSessionOwner(ctx, owner)
	return reg.ExecuteWithContext(tools.WithTurnID(ctx, turn), name, args, "", "", nil)
}

func boundedParityTabCall(t *testing.T, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), parityTabWait)
	defer cancel()
	done := make(chan *tools.ToolResult, 1)
	wireArgs := parityArgs(t, args)
	go func() { done <- parityToolCall(ctx, reg, turn, name, wireArgs) }()
	return waitParityTabCall(t, ctx, done, turn, name)
}

func waitParityTabCall(t *testing.T, ctx context.Context, done <-chan *tools.ToolResult, turn, name string) *tools.ToolResult {
	t.Helper()
	select {
	case res := <-done:
		require.NotNil(t, res, "%s: %s must return a tool result", turn, name)
		return res
	case <-ctx.Done():
		t.Fatalf("%s: %s did not return within 20 seconds: %v", turn, name, ctx.Err())
		return nil
	}
}

func typeInTwoParityTabs(t *testing.T, left, right *tools.ToolRegistry) [2]*tools.ToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), parityTabWait)
	defer cancel()
	start := make(chan struct{})
	var results [2]*tools.ToolResult
	var channels [2]chan *tools.ToolResult
	turns := [2]string{parityTurnAgent, parityTurnHelper}
	for i, reg := range [2]*tools.ToolRegistry{left, right} {
		args := parityArgs(t, map[string]any{"selector": "#f-name", "clear": true, "text": parityTabTexts[i]})
		channels[i] = make(chan *tools.ToolResult, 1)
		go func() {
			select {
			case <-start:
				call := tools.WithAgentID(ctx, turns[i])
				channels[i] <- parityToolCall(call, reg, turns[i], "browser_type", args)
			case <-ctx.Done():
			}
		}()
	}
	close(start)
	for i, ch := range channels {
		results[i] = waitParityTabCall(t, ctx, ch, turns[i], "browser_type")
	}
	return results
}

func readParityTabField(caller, tab context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(tab, parityTabWait)
	defer cancel()
	stop := context.AfterFunc(caller, cancel)
	defer stop()
	var value string
	err := chromedp.Run(ctx, chromedp.Value("#f-name", &value, chromedp.ByQuery))
	return value, err
}

// Probe for this version: every open tab with the form, in whichever tab set it lives.
func TestProbeTwoChatsTypeIntoTheirOpenedTabs(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	helper := secondAgentRegistry(t, w, "shared-form-helper-2306")
	res := boundedParityTabCall(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "person opens the shared workspace first: %s", res.ForLLM)
	seen := map[context.Context]bool{}
	var tabs [2]context.Context
	for i, reg := range [2]*tools.ToolRegistry{w.regAgent, helper} {
		turn := [2]string{parityTurnAgent, parityTurnHelper}[i]
		opened := boundedParityTabCall(t, reg, turn, "browser_open_tab", map[string]any{"url": srv.MainURL("/form")})
		t.Logf("chat %d browser_open_tab: is_error=%t for_llm=%q", i, opened.IsError, opened.ForLLM)
		require.False(t, opened.IsError)
		w.mgr.mu.Lock()
		for sid, se := range w.mgr.sessions {
			for n, tab := range se.tabs {
				if tab.url == srv.MainURL("/form") && !seen[tab.ctx] {
					seen[tab.ctx] = true
					tabs[i] = tab.ctx
					t.Logf("chat %d opened tab %d in set %q (active %d)", i, n, sid, se.activeIdx)
				}
			}
		}
		w.mgr.mu.Unlock()
		require.NotNil(t, tabs[i], "the opened tab must be found")
	}
	results := typeInTwoParityTabs(t, w.regAgent, helper)
	for i, tab := range tabs {
		t.Logf("chat %d browser_type: is_error=%t for_llm=%q", i, results[i].IsError, results[i].ForLLM)
		value, err := readParityTabField(t.Context(), tab)
		t.Logf("tab opened by chat %d: value=%q read_error=%v", i, value, err)
		assert.Equal(t, parityTabTexts[i], value, "chat %d must write to the tab it opened", i)
	}
}
