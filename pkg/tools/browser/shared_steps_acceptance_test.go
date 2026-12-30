package browser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedStepsDoNotRunLaterActionsAfterInterruption(t *testing.T) {
	t.Run("person acts", func(t *testing.T) {
		w := newSharedTypingPage(t)
		tab := w.personTabCtx(t)
		button := spotOn(t, tab, "start").own
		clicks := func() string {
			var value string
			require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &value)))
			return value
		}
		runner := &sharedStepsProbe{registry: w.regAgent}
		runner.after = func() {
			require.Equal(t, "1", clicks(), "the first agent step must reach the page")
			w.personClickAt(t, button.X, button.Y)
			require.Equal(t, "2", clicks(), "the panel click must reach the same page before the step returns")
		}
		ctx := WithStepRunner(testsBaseAgentCtx("person-steps"), runner)
		step := map[string]any{"tool": "browser_click", "arguments": map[string]any{"selector": "#start"}}
		result := w.regAgent.ExecuteWithContext(ctx, "browser_steps", map[string]any{"steps": []any{step, step}}, "", "", nil)
		assert.Equal(t, []string{"browser_click"}, runner.calls, "a later step must not reach the tool registry")
		assert.Equal(t, "2", clicks(), "no third click may reach the page")
		assert.Contains(t, result.ForLLM, "1 of 2 steps are done.")
		assert.Contains(t, result.ForLLM, wantPersonStoppedSteps)
		assert.Contains(t, result.ForLLM, "\n2. browser_click: not run")
	})

	t.Run("browser asks for a person", func(t *testing.T) {
		notices := captureHandoverNotices(t)
		skipIfNoBrowser(t)
		registry, m := s027Registry(t)
		pages := newS027Pages(t)
		warm := pages.serveAt(t, "/steps-warm", "<!doctype html><title>Warm</title>")
		check := pages.serveAt(t, "/steps-check", pages.wholePageRobot())
		ctx := s027PermittedCtx("check-steps")
		parityExecCtx(t, registry, "browser_navigate", ctx, map[string]any{"url": warm})
		runner := &sharedStepsProbe{registry: registry}
		ctx = WithStepRunner(ctx, runner)
		step := func(url string) map[string]any {
			return map[string]any{"tool": "browser_navigate", "arguments": map[string]any{"url": url}}
		}
		result := registry.ExecuteWithContext(ctx, "browser_steps", map[string]any{"steps": []any{step(check), step(warm)}}, "", "", nil)
		assert.Equal(t, []string{"browser_navigate"}, runner.calls, "the later navigation must not reach the tool registry")
		assert.Contains(t, result.ForLLM, wantAskedToAnswerCheck)
		assert.Contains(t, result.ForLLM, "\n2. browser_navigate: not run")
		assert.Equal(t, testTranscriptSessionID, receiveHandoverNotice(t, notices).ChatSessionID)
		tab, err := m.Session(testSessionID)
		require.NoError(t, err)
		var current string
		require.NoError(t, runTab(tab, evaluateScript("location.href", &current)))
		assert.Equal(t, check, current, "the later step must not take the browser away from the check")
	})
}

// The real step tool controls scheduling. The runner supplies the usual
// engine-to-tool boundary and observes each dispatch to the real registry.
type sharedStepsProbe struct {
	registry *tools.ToolRegistry
	after    func()
	calls    []string
}

func (*sharedStepsProbe) CheckStep(string, map[string]any) (ToolPermission, string) {
	return ToolPermitted, ""
}

func (*sharedStepsProbe) PersonWrote() bool { return false }

func (r *sharedStepsProbe) RunStep(ctx context.Context, tool string, args map[string]any) StepResult {
	r.calls = append(r.calls, tool)
	out := r.registry.ExecuteWithContext(ctx, tool, args, "", "", nil)
	if len(r.calls) == 1 && r.after != nil && !out.IsError {
		r.after()
	}
	return StepResult{Result: out, Text: func(int) string { return out.ForLLM }, Held: out.Deferred != nil && !out.IsError}
}
