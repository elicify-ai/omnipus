package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// cuttingStepRunner shortens the result of a step like the engine: it keeps the
// beginning.
type cuttingStepRunner struct{ a25StepRunner }

func (r *cuttingStepRunner) RunStep(limit context.Context, tool string, args map[string]any) StepResult {
	step := r.a25StepRunner.RunStep(limit, tool, args)
	whole := []rune(step.Result.ContentForLLM())
	step.Text = func(limit int) string {
		if limit <= 0 || len(whole) <= limit {
			return string(whole)
		}
		return string(whole[:limit])
	}
	return step
}

// The first step of a run reads a long page. Its result is cut, but what it says
// about a recording stays: it is said only once.
func TestResultNotes_StayWhenALongTextIsCut(t *testing.T) {
	registry, mgr, home := parityS050Registry(t)
	page := `<!doctype html><title>long</title>` + strings.Repeat(`<button>One more button</button>`, 300) + `<button id="last">Last</button>`
	parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/long", page))
	started := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.False(t, started.IsError, started.ForLLM)
	list := filepath.Join(parityS026RecordingsDir(t, home), recordingSteps)
	require.NoError(t, os.Remove(list))
	require.NoError(t, os.Mkdir(list, 0o755))
	mgr.EndTurn(parityTurnID)

	runner := &cuttingStepRunner{a25StepRunner{registry: registry}}
	ctx := WithStepRunner(context.Background(), runner)
	res := parityExecCtx(t, registry, "browser_steps", ctx, map[string]any{"steps": []any{
		map[string]any{"tool": "browser_snapshot", "arguments": map[string]any{}},
		map[string]any{"tool": "browser_click", "arguments": map[string]any{"selector": "#last"}},
	}})
	require.False(t, res.IsError, res.ForLLM)

	const says = "your last recording ended with the turn, and part of it is missing"
	require.Equal(t, 1, strings.Count(res.ForLLM, says), res.ForLLM)
	require.Contains(t, res.ForLLM, "One more button")
	snapshot := parityExec(t, registry, "browser_snapshot", map[string]any{})
	require.Greater(t, len([]rune(snapshot.ForLLM)), middleResultChars, "the test needs a text that is cut")
	require.NotContains(t, snapshot.ForLLM, says, "it is said once")
}
