package agent

// L4 CHECK gap B: these focused rows use the two real callers without onEnded.
// Oracle: spec 00a3b7086, session-kind-vs-channel-spec.md FR-034 case 4
// (line 785), Scenario 28 (lines 882-885); CA 2026-12-04 addenda at
// decisions/2026-12-04-ca-l4-test-seams.md lines 31-32 and 36: exactly one
// reminder at an unanswered turn end; zero while a person's Stop is landed,
// without settling or discarding a different agent's delivered peer request.
// No ordering against finishExecutionDisposition is specified or asserted.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/addressing"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// continueOrdinaryAfterStopPending (stop_redirect_root.go) calls
// runRevivedOrdinaryTurnNotifying with a nil onEnded hook.
func TestL4NilHookCaller_WebchatRedirectReminderAndStop(t *testing.T) {
	l4NilHookCallerReminderCases(t, "webchat redirect")
}

// reviveInactiveInbound (steering.go) calls runRevivedOrdinaryTurn, whose
// runRevivedOrdinaryTurnNotifying call has a nil onEnded hook too.
func TestL4NilHookCaller_SteeringReviveReminderAndStop(t *testing.T) {
	l4NilHookCallerReminderCases(t, "steering revive")
}

func l4NilHookCallerReminderCases(t *testing.T, caller string) {
	t.Helper()
	for _, ending := range []string{"unanswered", "person_stop"} {
		t.Run(ending, func(t *testing.T) {
			// Use a FRESH request for Stop: a previous reminder's once-only mark
			// must not make a broken stopped-session check falsely pass.
			h := newL4ReminderFixture(t, caller)
			h.start(t, 1, "Continue the delivered peer request without answering it.")
			if ending == "person_stop" {
				h.stop(t)
				await1931Requests(t, h.f.al)
				h.awaitStopped(t)
				reminders := l4DrainReminders(h.f.bus)
				assert.Len(t, reminders, 0, "L4 nil-hook %s: CA 20:10Z requires zero reminder envelopes after the person's Stop", caller)
				for _, reminder := range reminders {
					l4AssertReminder(t, reminder, h.sessionID, h.requestID)
				}
				t.Logf("L4 nil-hook Stop: caller=%s published_reminders=%d", caller, len(reminders))
			} else {
				h.finish(t, 1)
				reminders := l4DrainReminders(h.f.bus)
				require.Len(t, reminders, 1, "L4 nil-hook %s: FR-034 case 4 / Scenario 28 requires exactly one reminder for the delivered unanswered request", caller)
				l4AssertReminder(t, reminders[0], h.sessionID, h.requestID)
				record, err := h.f.al.GetSessionLifecycleStore().Load(h.sessionID)
				require.NoError(t, err)
				require.Equal(t, session.LifecycleCompleted, record.State, "instrument: the unanswered caller turn really ended normally")
				t.Logf("L4 nil-hook unanswered: caller=%s published_reminders=%d", caller, len(reminders))
			}

			owner, pending := h.f.al.pendingRequests.Load(h.requestID)
			require.True(t, pending, "CA 09:20Z / 20:10Z: neither a reminder nor the person's Stop settles the peer request")
			require.Equal(t, h.sessionID, owner)
			capture, err := h.f.al.RequestLedger().Resolve(h.sessionID, addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, h.requestID)
			require.NoError(t, err, "the same delivered peer request remains answerable")
			require.Equal(t, h.requestID, capture.RequestID)
			require.False(t, capture.Discarded, "the person's Stop must not discard this peer request")
			require.Len(t, h.p.Requests(), 2, "instrument: initial delivery and exactly one real nil-hook caller turn ran")
		})
	}
}
