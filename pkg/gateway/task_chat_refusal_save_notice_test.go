package gateway

// #1993 — the save-failure notice of a task-chat refusal must name only the
// refusal. The person's message is never saved in this path
// (ws_task_chat_refusal.go::refuseTaskChat — "The person's message is not
// saved"), but the notice says "I couldn't save your message or the refusal
// above", wrongly suggesting the person's message might have been saved.
// Expected (issue): "the save-failure line names only the refusal."
//
// Oracle: the issue text; the never-saved fact is the function's own
// contract. The exact replacement wording is the fix's choice, so the test
// pins the negative (no claim about the person's message) and the positive
// floor (the refusal is named) — not a new exact sentence.
//
// Drive the REAL path with the landed r5 fault instrument: block the
// transcript archive, send a task-chat message, read the two visible
// notices. Reuses opencodeR4GatewayFixture / opencodeR5Send / opencodeR5Visible
// (opencode_gate_r5_task_fault_test.go precedent).
import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskChatRefusal1993_SaveFailureNoticeNamesOnlyTheRefusal(t *testing.T) {
	f := opencodeR4GatewayFixture(t, "opencode")
	store := f.handler.agentLoop.ResolveSessionStore(f.sid)
	restore, _ := opencodeGateBlockTranscript(t, store, f.sid)
	// Instrument control (existing fault test's pattern): the actual refusal
	// writer really sees the archive fault, so the notice below is not vacuous.
	_, cause := f.handler.agentLoop.AppendSessionRefusal(f.sid, opencodeR4GWWorker, "", "storage instrument")
	require.Error(t, cause, "instrument: the block must be real before the wording is asserted")
	opencodeR5Send(t, f, f.sid, f.task.WorkspaceID, false)
	visible, _ := opencodeR5Visible(t, f)
	restore()

	var unsavedNotices []string
	for _, notice := range visible {
		if notice.text == opencodeR4TaskChatSentence("opencode") {
			continue // the refusal itself, not the save-failure notice
		}
		unsavedNotices = append(unsavedNotices, notice.text)
	}
	require.Len(t, unsavedNotices, 1, "fixture: exactly one save-failure notice follows the blocked refusal save")
	t.Logf("save-failure notice on release: %q", unsavedNotices[0])

	assert.NotContains(t, unsavedNotices[0], "your message",
		"#1993: the person's message is never saved here — the save-failure line must not suggest it might be")
	assert.Contains(t, unsavedNotices[0], "refusal",
		"#1993: the save-failure line must still name the refusal it could not save")
}
