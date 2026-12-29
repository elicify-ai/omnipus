package browser

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §17.4: what the final child showed is still the last look when the group
// returns with another tab in front. The group itself must not consume a note.
func TestSharedStepGroupCannotPretendItLookedAtTheNewTab(t *testing.T) {
	f := newSharedLookFixture(t)
	runner := &sharedLastLookStep{sharedStepsProbe: sharedStepsProbe{registry: f.w.regAgent}, afterRead: func(out *tools.ToolResult) {
		require.False(t, out.IsError, out.ForLLM)
		require.Equal(t, f.aURL, decodeFirstJSON(t, out.ForLLM)["url"], "the actual screenshot step showed A")
		require.NotEmpty(t, out.ArtifactTags)
		f.panelSwitch(t, f.bID, f.bURL)
	}}
	ctx := WithStepRunner(sharedLookAgentContext(), runner)
	out := f.w.regAgent.ExecuteWithContext(ctx, "browser_steps", map[string]any{
		"steps": []any{map[string]any{"tool": "browser_screenshot", "arguments": map[string]any{}}},
	}, "", "", nil)
	require.Equal(t, []string{"browser_screenshot"}, runner.calls, "the group really ran its final read")
	assert.Contains(t, out.ForLLM, "1 of 1 steps are done.")
	assert.NotContains(t, out.ForLLM, "person_acted", "the group envelope must not stamp B or consume its note")
	assertRefusedAfterLastLook(t, f)
}

type sharedLastLookStep struct {
	sharedStepsProbe
	afterRead func(*tools.ToolResult)
}

func (r *sharedLastLookStep) RunStep(ctx context.Context, name string, args map[string]any) StepResult {
	step := r.sharedStepsProbe.RunStep(ctx, name, args)
	r.afterRead(step.Result)
	return step
}

// Review-code-6: the camera must not certify the tab that happened to be
// active before SessionContext chose which tab this read would actually use.
func TestSharedQueuedScreenshotOnlyCertifiesTheTabItShows(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	wait, resume := newSharedLookPause(t, sharedLookAgentContext())
	call := &sharedReadAdmission{sharedLookPause: wait}
	finished := make(chan *tools.ToolResult, 1)
	go func() { finished <- f.w.regAgent.ExecuteWithContext(call, "browser_screenshot", nil, "", "", nil) }()
	wait.await(t, finished)
	f.panelSwitch(t, f.aID, f.aURL)
	resume()
	out := sharedLookResult(t, finished)
	require.False(t, out.IsError, out.ForLLM)
	require.NotEmpty(t, out.ArtifactTags)
	require.Equal(t, f.aURL, decodeFirstJSON(t, out.ForLLM)["url"], "after the real wait the screenshot showed A, not the tab at call entry")
	f.panelSwitch(t, f.bID, f.bURL)
	assertRefusedAfterLastLook(t, f)
}

// The read has remembered its call scope, but has not yet selected a target.
// Pausing the cancellation subscription preserves the real tab admission.
type sharedReadAdmission struct{ *sharedLookPause }

func (p *sharedReadAdmission) Done() <-chan struct{} {
	var pcs [20]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, ".(*BrowserManager).acquireTabCommand") {
			p.once.Do(func() { close(p.waiting); <-p.resume })
			break
		}
		if !more {
			break
		}
	}
	return p.Context.Done()
}

// Review-silent-6: a bound snapshot that loses its target never looked at its
// replacement. The product must not infer a successful read from a result.
func TestSharedFailedSnapshotCannotCertifyTheReplacementTab(t *testing.T) {
	f := newSharedLookFixture(t)
	wait, resume := newSharedLookPause(t, sharedLookAgentContext())
	call := &sharedScreenshotBound{sharedLookPause: wait} // startTabCallAtOnce also binds snapshots.
	finished := make(chan *tools.ToolResult, 1)
	go func() { finished <- f.w.regAgent.ExecuteWithContext(call, "browser_snapshot", nil, "", "", nil) }()
	wait.await(t, finished)
	m := f.w.mgr
	tabs, active, err := m.CloseTabContext(context.Background(), f.sid, f.aID)
	require.NoError(t, err)
	require.Len(t, tabs, 1)
	require.Equal(t, f.bID, tabs[active].ID, "B really replaced the snapshot's now-closed target")
	m.PersonActedInTabs(f.sid)
	resume()
	out := sharedLookResult(t, finished)
	require.True(t, out.IsError, "a snapshot whose original tab closed cannot pretend to have shown B: %s", out.ForLLM)
	require.Empty(t, out.ArtifactTags)
	clicked := f.agent(t, "browser_click", sharedLookClickArgs())
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "the replacement received no click after the failed snapshot")
	requireSharedLookRefusal(t, "browser_click", f.bURL, clicked)
}

func assertRefusedAfterLastLook(t *testing.T, f sharedLookFixture) {
	t.Helper()
	clicked := f.agent(t, "browser_click", sharedLookClickArgs())
	assert.Equal(t, "0", sharedLookClicks(t, f.a), "A received no click")
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "unread B received no click")
	requireSharedLookRefusal(t, "browser_click", f.bURL, clicked)
}
