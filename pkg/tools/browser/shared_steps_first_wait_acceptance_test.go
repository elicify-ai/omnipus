package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 4 row 4: if a key arrives while the first step is still waiting,
// both steps run after the quiet period. Only input after step 1 begins
// can interrupt the group.
func TestSharedStepsDoNotCountAKeyBeforeStepOneBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestManagerWithFakeTabs(t)
		t.Cleanup(m.Shutdown)
		sid := m.OperatorSessionID()
		seedSharedIdentityTabs(t, m, sid, "A")
		resolver := newOperatorResolver(m)
		runner := &sharedFirstWaitStepRunner{res: resolver}
		ctx, cancel := context.WithCancel(testsBaseAgentCtx("first-step-wait"))
		defer cancel()
		ctx = WithStepRunner(ctx, runner)
		m.personActed(sid, nil, "wheel") // Put the first step into a quiet-period wait.
		args := map[string]any{"steps": []any{
			map[string]any{"tool": "browser_open_tab", "arguments": map[string]any{}},
			map[string]any{"tool": "browser_list_tabs", "arguments": map[string]any{}},
		}}
		done := make(chan *tools.ToolResult, 1)
		go func() { done <- (&StepsTool{res: resolver}).Execute(ctx, args) }()
		synctest.Wait()
		require.Equal(t, []string{"browser_open_tab"}, runner.called, "step 1 reached the person wait")
		require.Equal(t, 1, m.TotalOpenTabs(), "the first action has not opened a tab yet")
		time.Sleep(100 * time.Millisecond)
		m.personActed(sid, nil, "key_down")

		out := <-done
		require.NotNil(t, out)
		assert.False(t, out.IsError, out.ForLLM)
		assert.Equal(t, 2, m.TotalOpenTabs(), "step 1 opened a tab after the wait")
		assert.Equal(t, []string{"browser_open_tab", "browser_list_tabs"}, runner.called)
		assert.Contains(t, out.ForLLM, "browser_steps: 2 of 2 steps are done.")
		assert.Contains(t, out.ForLLM, "\n1. browser_open_tab: done")
		assert.Contains(t, out.ForLLM, "\n2. browser_list_tabs: done")
	})
}

type sharedFirstWaitStepRunner struct {
	res    *fixedResolver
	called []string
}

func (*sharedFirstWaitStepRunner) CheckStep(string, map[string]any) (ToolPermission, string) {
	return ToolPermitted, ""
}

func (*sharedFirstWaitStepRunner) PersonWrote() bool { return false }

func (r *sharedFirstWaitStepRunner) RunStep(ctx context.Context, name string, args map[string]any) StepResult {
	r.called = append(r.called, name)
	var result *tools.ToolResult
	switch name {
	case "browser_open_tab":
		result = (&OpenTabTool{res: r.res}).Execute(ctx, args)
	case "browser_list_tabs":
		result = (&ListTabsTool{res: r.res}).Execute(ctx, args)
	default:
		result = tools.ErrorResult("unexpected step: " + name)
	}
	return StepResult{Result: result, Text: func(int) string { return result.ForLLM }, Held: result.Deferred != nil}
}
