package browser

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 5 §15.3. The group already needs to stop between steps after a
// person acts. A switch while the first action is still waiting is the
// distinct case that must exercise the new wrong-tab refusal.
func TestSharedStepsStopWhenAPersonSwitchesToAnotherTab(t *testing.T) {
	t.Run("between steps", func(t *testing.T) {
		f := newSharedLookFixture(t)
		runner := &sharedStepsProbe{registry: f.w.regAgent, after: func() {
			require.Equal(t, "1", sharedLookClicks(t, f.a), "the first step really clicked A")
			f.panelSwitch(t, f.bID, f.bURL)
		}}
		out := f.runTwoLookClicks(runner)
		assert.Equal(t, []string{"browser_click"}, runner.calls)
		assert.Equal(t, "0", sharedLookClicks(t, f.b), "B must not get the second click")
		assert.Contains(t, out.ForLLM, "1 of 2 steps are done.")
		assert.Contains(t, out.ForLLM, "\n2. browser_click: not run")
	})

	t.Run("while step one waits", func(t *testing.T) {
		f := newSharedLookFixture(t)
		f.w.mgr.PersonActedInTabs(f.sid) // A is still selected when the group starts.
		wait, resume := newSharedLookPause(t, sharedLookAgentContext())
		runner := &sharedLookWaitingStep{sharedStepsProbe: sharedStepsProbe{registry: f.w.regAgent}, pause: wait}
		finished := make(chan *tools.ToolResult, 1)
		go func() { finished <- f.runTwoLookClicks(runner) }()
		wait.await(t, finished)
		f.panelSwitch(t, f.bID, f.bURL)
		resume()
		out := sharedLookResult(t, finished)
		assert.Equal(t, "0", sharedLookClicks(t, f.a), "step one did not click A before the switch")
		assert.Equal(t, "0", sharedLookClicks(t, f.b), "neither step reached the unseen page")
		assert.Equal(t, []string{"browser_click"}, runner.calls, "no later tool may be dispatched")
		assert.Contains(t, out.ForLLM, "0 of 2 steps are done.")
		assert.Contains(t, out.ForLLM, fmt.Sprintf(wantUnseenTab, f.bURL))
		assert.Contains(t, out.ForLLM, "\n2. browser_click: not run")
	})
}

func (f sharedLookFixture) runTwoLookClicks(runner StepRunner) *tools.ToolResult {
	ctx := WithStepRunner(sharedLookAgentContext(), runner)
	step := map[string]any{"tool": "browser_click", "arguments": sharedLookClickArgs()}
	return f.w.regAgent.ExecuteWithContext(ctx, "browser_steps", map[string]any{"steps": []any{step, step}}, "", "", nil)
}

type sharedLookWaitingStep struct {
	sharedStepsProbe
	pause *sharedLookPause
}

func (r *sharedLookWaitingStep) RunStep(ctx context.Context, name string, args map[string]any) StepResult {
	if len(r.calls) == 0 {
		r.pause.Context = ctx
		ctx = r.pause
	}
	return r.sharedStepsProbe.RunStep(ctx, name, args)
}
