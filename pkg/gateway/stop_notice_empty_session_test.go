// notifications-spec.md §6/D68 and §7.5: a Stop line needs an originating
// chat. An empty session produces no line, no centre entry and no pop-up.
package gateway

import (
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

	// Positive control: this observer receives a real Stop line for a chat.
	f.h.publishStopApprovedOutcome(f.wc, owner, stopApprovalResult{AlreadyApproved: 1})
	control := drainStopNoticeInputs(t, f)
	require.Len(t, control, 1, "instrument: the observer receives the valid-session outcome")
	assertL2StopSystemLine(t, control[0], owner, l2StopApproved)

	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{Channel: "webchat", ChatID: "old-chat"},
		agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})
	assert.Empty(t, drainStopNoticeInputs(t, f), "§7.5/FR-L2-3: no session means no chat to receive a Stop line")
	stored, err := f.h.notifStore.ListForUser("stop-helper-owner")
	require.NoError(t, err)
	assert.Empty(t, stored, "§6/D68: neither the control nor the empty-session outcome creates a centre entry")
	assertL2StopTranscript(t, f, owner, []l2StopLineFrame{assertL2StopSystemLine(t, control[0], owner, l2StopApproved)})
}
