// notifications-spec.md §6/D68 and landing spec FR-L2-3: a Stop line reaches
// only the chat where Stop was pressed. An empty session has no such chat, so
// there is no line, no centre entry and no pop-up.
// #1604: the server logs one ERROR naming the recipient and the Stop class, so
// the outcome is not lost without a trace.
package gateway

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

func TestStopLine_EmptySessionDoesNotInventAChatOrCentreEntry(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	owner := f.newChat(t)
	bindTestConnToSession(f.h, f.wc.userID, owner, f.wc)
	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})

	sink := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"},
		agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	logged := strings.TrimSpace(sink.String())
	slog.SetDefault(previous)

	require.NotEmpty(t, logged, "#1604: a Stop with no chat to tell leaves an ERROR")
	records := strings.Split(logged, "\n")
	require.Len(t, records, 1, "#1604: exactly one ERROR, not repeated")
	assert.Contains(t, records[0], `"level":"ERROR"`, "#1604: logged at ERROR")
	assert.Contains(t, records[0], "stop-helper-owner", "#1604: the ERROR names the recipient")
	assert.Contains(t, records[0], "latch", "#1604: the ERROR names the Stop class")
	assert.Empty(t, drainStopNoticeInputs(t, f), "FR-L2-3: no session means no chat to receive a Stop line")
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "§6/D68: the empty-session outcome creates no centre entry")

	// Positive control: this observer receives a real Stop line for a chat, so
	// the empty frame drain above was able to see one.
	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	control := drainStopNoticeInputs(t, f)
	require.Len(t, control, 1, "instrument: the observer receives the valid-session outcome")
	line := assertL2StopSystemLine(t, control[0], owner, l2StopApproved)
	stored, err = f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "§6/D68: the control outcome creates no centre entry either")
	assertL2StopTranscript(t, f, owner, []l2StopLineFrame{line})
}
