package browser

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §17.14: confirming a shared tab is an individual agent's choice, not a
// confirmation made for everyone who last looked at the previous tab.
func TestSharedAgentTabChoiceDoesNotConfirmItForAnotherAgent(t *testing.T) {
	f := newSharedLookFixture(t)
	first := sharedChoiceContext("first")
	chooser := sharedChoiceContext("chooser")
	prepareSharedChoice(t, f, first)
	prepareSharedChoice(t, f, chooser)
	f.panelSwitch(t, f.bID, f.bURL)

	chosen := runSharedChoiceTool(t, f, chooser, "browser_switch_tab", map[string]any{"tab_id": f.bID})
	out := sharedSuccessfulResult(t, chosen)
	require.Equal(t, f.bID, out["tab_id"])
	note, _ := out["person_acted"].(string)
	assert.Contains(t, note, "open now: "+f.bURL, "choosing the person's tab still reports their previous activity")

	rejected := runSharedChoiceTool(t, f, first, "browser_click", sharedLookClickArgs())
	requireSharedLookRefusal(t, "browser_click", f.bURL, rejected)
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "the agent who did not choose B cannot click it")
	sharedSuccessfulResult(t, runSharedChoiceTool(t, f, chooser, "browser_click", sharedLookClickArgs()))
	assert.Equal(t, "1", sharedLookClicks(t, f.b), "the choosing agent can click B")
	assert.Equal(t, "0", sharedLookClicks(t, f.a), "neither call clicked A")
}

// §17.15: B was selected, but C is in front by the time the result is sent.
// A late response must not make the agent's next action count as informed.
func TestSharedSwitchResultCannotConfirmALaterPersonTab(t *testing.T) {
	f := newSharedLookFixture(t)
	cURL := a16PageServer(t).serveAt(t, "/choice-c", sharedTypingPage)
	third := sharedSuccessfulResult(t, f.agent(t, "browser_open_tab", map[string]any{"url": cURL}))
	cID, _ := third["tab_id"].(string)
	require.NotEmpty(t, cID)
	c := f.w.personTabCtx(t)
	f.panelSwitch(t, f.aID, f.aURL)
	chooser := sharedChoiceContext("chooser")
	prepareSharedChoice(t, f, chooser)

	selected, finish := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(finish) })
	defer resume()
	tool := &sharedDelayedChoice{SwitchTabTool: &SwitchTabTool{res: newOperatorResolver(f.w.mgr)}, selected: selected, finish: finish}
	result := make(chan *tools.ToolResult, 1)
	go func() {
		result <- tool.ExecuteTool(chooser, tool, map[string]any{"tab_id": f.bID})
	}()
	select {
	case <-selected:
	case <-time.After(6 * time.Second):
		t.Fatal("the agent switch did not reach the result delivery barrier")
	}
	require.Equal(t, f.bURL, sharedTargetAddress(t, f.w.personTabCtx(t)), "the real switch to B finished before the person acts")
	f.panelSwitch(t, cID, cURL)
	resume()
	out := sharedSuccessfulResult(t, sharedLookResult(t, result))
	require.Equal(t, f.bID, out["tab_id"], "the late result still describes the actual switch")

	rejected := runSharedChoiceTool(t, f, chooser, "browser_click", sharedLookClickArgs())
	requireSharedLookRefusal(t, "browser_click", cURL, rejected)
	assert.Equal(t, "0", sharedLookClicks(t, c), "the first click did not reach C")
	sharedSuccessfulResult(t, runSharedChoiceTool(t, f, chooser, "browser_click", sharedLookClickArgs()))
	assert.Equal(t, "1", sharedLookClicks(t, c), "the refusal did not block the retry")
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "neither click was sent to B")
}

type sharedDelayedChoice struct {
	*SwitchTabTool
	selected chan<- struct{}
	finish   <-chan struct{}
}

func (s *sharedDelayedChoice) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	result := s.SwitchTabTool.Execute(ctx, args)
	close(s.selected)
	<-s.finish
	return result
}

func sharedChoiceContext(id string) context.Context {
	ctx := tools.WithAgentID(sharedLookAgentContext(), "choice-agent-"+id)
	ctx = tools.WithTranscriptSessionID(ctx, "choice-chat-"+id)
	return tools.WithTurnID(ctx, "choice-turn-"+id)
}

func runSharedChoiceTool(t *testing.T, f sharedLookFixture, ctx context.Context, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	return f.w.regAgent.ExecuteWithContext(ctx, name, args, "", "", nil)
}

func prepareSharedChoice(t *testing.T, f sharedLookFixture, ctx context.Context) {
	t.Helper()
	out := sharedSuccessfulResult(t, runSharedChoiceTool(t, f, ctx, "browser_get_text", map[string]any{"selector": "#clicks"}))
	require.Equal(t, "0", out["text"], "the agent has looked at the untouched current tab")
	require.Equal(t, f.aURL, sharedTargetAddress(t, f.w.personTabCtx(t)), "the current tab is A")
}
