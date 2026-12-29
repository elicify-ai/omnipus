package browser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The answer to a handover says who has the browser, that the turn ends here and
// what alone gives the browser back.
func TestHandover_ResultText(t *testing.T) {
	tool, _ := newHandoverTool(t, newHandoverTestManager(t, true))
	rest := "Conclude your turn: tell them in one short answer what to do, and call no more tools. " +
		"Only a new chat message from them gives it back; notes from Omnipus at the end of the conversation are not one. " +
		"For other browser work, open a tab of your own with browser_open_tab."

	result := tool.Execute(handoverTestCtx(t), map[string]any{"reason": "a code from your phone"})
	require.Equal(t, "browser_handover: the person has the browser now (a code from your phone). "+rest, result.ForLLM)

	result = tool.Execute(handoverTestCtx(t), map[string]any{})
	require.Equal(t, "browser_handover: the person has the browser now. "+rest, result.ForLLM)
}

// M-67 after a handover: the refused call says that the browser is still theirs.
func TestHandover_NextCallIsRefusedWithM67(t *testing.T) {
	mgr := newHandoverTestManager(t, true)
	tool, _ := newHandoverTool(t, mgr)
	ctx := handoverTestCtx(t)
	require.False(t, tool.Execute(ctx, map[string]any{}).IsError)

	refused := controlledResult(ctx, mgr, testKey, testOwner, "browser_snapshot", nil)
	require.NotNil(t, refused)
	require.NotNil(t, refused.Deferred)
	require.Equal(t, "a person is driving the browser, so nothing was done. They have not given it back. "+
		"Open a tab of your own with browser_open_tab to go on, or wait for the person's message.", refused.Deferred.Reason)
}

// A reason that is too long ends after a whole word, for the person and in the
// audit log alike.
func TestHandover_LongReasonEndsAtAWord(t *testing.T) {
	word := strings.Repeat("a", 9)
	twenty := strings.TrimSpace(strings.Repeat(word+" ", 20)) // 199 characters
	for name, tc := range map[string]struct{ reason, want string }{
		"cut inside a word":         {twenty + " message", twenty},
		"cut right after a word":    {twenty + "b message", twenty + "b"},
		"cut inside, two blanks":    {twenty[:195] + "   message", twenty[:195]},
		"one word longer than that": {strings.Repeat("é", 250), strings.Repeat("é", 200)},
		"exactly as long":           {twenty + "b", twenty + "b"},
	} {
		t.Run(name, func(t *testing.T) {
			tool, harness := newHandoverTool(t, newHandoverTestManager(t, true))
			result := tool.Execute(handoverTestCtx(t), map[string]any{"reason": tc.reason})
			require.Contains(t, result.ForLLM, "("+tc.want+").")
			events := harness.eventsNamed(t, "browser_handover")
			require.Len(t, events, 1)
			details, ok := events[0]["details"].(map[string]any)
			require.True(t, ok, "the entry has details; got: %v", events[0])
			require.Equal(t, tc.want, details["reason"])
		})
	}
}
