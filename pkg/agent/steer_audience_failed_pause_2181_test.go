// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// steer_audience_failed_pause_2181_test.go — #2181, checker finding F-1 on
// 81beff6450 (CHECK BLOCK, Test Weakening Score 0): the D1 rule "only a
// FINAL handback may travel under OutcomeFailed" had no demonstrated
// regression guard — the saved validator mutant that skips the mode
// comparison for OutcomeFailed survived both the pairing guard and the D1
// delivery guard. Oracle: the CA ruling record, 21 Dec 2026 18:06Z #2181
// entry, D1: "allow only a final handback under OutcomeFailed".
// TestDeliver_WidenedOutcomesStillRejectOtherPairings stays byte-identical.
package agent

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/steer"
)

// Test2181FailedOutcomeRefusesPauseHandback: a failed task's upward
// delivery carrying a pause (non-final) handback is REFUSED — under
// OutcomeFailed only a final handback travels (the stop handback), and
// nothing reaches the recipient's inbox.
func Test2181FailedOutcomeRefusesPauseHandback(t *testing.T) {
	_, lifecycle, inbox, deliverer := newDeliverTestLoop(t)
	const parentID, childID = "parent-1", "child-1"
	seedParentAndChild(t, lifecycle, parentID, childID)

	_, err := deliverer.Deliver(context.Background(), steer.UpwardEvent{
		ChildSessionID: childID,
		Outcome:        steer.OutcomeFailed,
		Message:        pauseHandbackMessage(t, childID, "pause-under-failed"),
	})
	if err == nil {
		t.Fatalf("D1 (CA ruling record, 21 Dec 2026 18:06Z #2181 entry): Deliver accepted OutcomeFailed with a pause handback — only a FINAL handback may travel under OutcomeFailed")
	}
	requireEmptyInbox(t, inbox, parentID, childID)
}
