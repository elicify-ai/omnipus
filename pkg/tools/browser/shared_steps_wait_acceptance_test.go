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

func TestSharedStepsDoNotStartTheNextActionAfterInputDuringItsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestManagerWithFakeTabs(t)
		sid := m.OperatorSessionID()
		seedSharedIdentityTabs(t, m, sid, "A")
		res := newOperatorResolver(m)
		runner := &sharedPendingStepRunner{m: m, sid: sid, res: res, waiting: make(chan struct{})}
		ctx, cancel := context.WithCancel(testsBaseAgentCtx("stop-pending-step"))
		defer cancel()
		ctx = WithStepRunner(ctx, runner)
		step := func(tool string, args map[string]any) map[string]any {
			return map[string]any{"tool": tool, "arguments": args}
		}
		args := map[string]any{"steps": []any{
			step("browser_list_tabs", map[string]any{}),
			step("browser_click", map[string]any{"selector": "#first"}),
			step("browser_click", map[string]any{"selector": "#later"}),
		}}
		done := make(chan *tools.ToolResult, 1)
		go func() { done <- (&StepsTool{res: res}).Execute(ctx, args) }()
		synctest.Wait()
		select {
		case <-runner.waiting:
		case result := <-done:
			t.Fatalf("the second step was never dispatched: %s", result.ForLLM)
		default:
			t.Fatal("the second step did not reach admission")
		}
		select {
		case result := <-done:
			t.Fatalf("the second step did not wait after the wheel: %s", result.ForLLM)
		default:
		}
		require.True(t, m.writeLeases().actionBegan(sid).IsZero(), "the second step must not have begun yet")
		time.Sleep(100 * time.Millisecond)
		m.personActed(sid, nil, "key_down")
		result := <-done
		assert.True(t, m.writeLeases().actionBegan(sid).IsZero(), "the second action must never start after the person's key")
		assert.Equal(t, 2, runner.dispatched, "no later step may be dispatched")
		assert.Contains(t, result.ForLLM, wantPersonStoppedSteps)
		assert.Contains(t, result.ForLLM, "\n2. browser_click: not run")
		assert.Contains(t, result.ForLLM, "\n3. browser_click: not run")
	})
}

// Provides the agent-engine dispatch edge. The list, click, admission, and
// grouped result are all production code; the target needs no real page.
type sharedPendingStepRunner struct {
	m          *BrowserManager
	sid        string
	res        *fixedResolver
	waiting    chan struct{}
	dispatched int
}

func (*sharedPendingStepRunner) CheckStep(string, map[string]any) (ToolPermission, string) {
	return ToolPermitted, ""
}

func (*sharedPendingStepRunner) PersonWrote() bool { return false }

func (r *sharedPendingStepRunner) RunStep(ctx context.Context, name string, args map[string]any) StepResult {
	r.dispatched++
	var result *tools.ToolResult
	if name == "browser_list_tabs" {
		result = (&ListTabsTool{res: r.res}).Execute(ctx, args)
	} else {
		if r.dispatched == 2 {
			// The wheel affects the next lease but is not a click or key that
			// could itself interrupt the group.
			r.m.personActed(r.sid, nil, "wheel")
			close(r.waiting)
		}
		result = (&ClickTool{res: r.res}).Execute(ctx, args)
	}
	return StepResult{Result: result, Text: func(int) string { return result.ForLLM }, Held: result.Deferred != nil && !result.IsError}
}
