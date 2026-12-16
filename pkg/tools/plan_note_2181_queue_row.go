// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// MOVED-TO-FOLLOW-ON (Chief Architect ruling 16 Dec 2026 09:45Z, relayed by
// the lead; FR-013): test 8 row 2 moves OFF the landing branch
// (teamb/2181-tests) onto this follow-on branch (teamb/2181-b7-queue-row).
// FR-013's second half — "when the plan engine does report a queue, the
// execute_plan note MUST include the position" — has nothing to apply to
// yet: nothing in the plan engine or the tool carries a queue position (no
// field, no accessor, no wire shape), so the row cannot leave its loud
// BLOCKED state. It is parked here UNCHANGED, byte-identical to the row it
// replaced (including its comment), waiting for a queue that exists; the
// founder's Friday debt list names it. test 8 on teamb/2181-tests keeps
// rows 1 and 3 unchanged. This is NOT a skip: the row stays a loud,
// failing t.Fatal on this branch until the reporting mechanism exists.

package tools

import "testing"

// TestExecutePlanNote_QueuePositionRow_ParkedForQueueRuling holds the moved
// test 8 row 2 (spec §11 test 8, US-5 AS-2 / FR-013 second clause).
func TestExecutePlanNote_QueuePositionRow_ParkedForQueueRuling(t *testing.T) {
	t.Run("row 2 real queue position: note names the position", func(t *testing.T) {
		// FR-013: "when it does [report a queue], the note MUST include the
		// position" and US-5 AS-2 / the BDD row "real queue position 2 ->
		// position 2". The precondition does not exist on release: nothing in
		// the plan engine or the tool carries a queue position (no field, no
		// accessor, no wire shape). This row stays a loud BLOCKED until the
		// reporting exists; it must never become a skip.
		t.Fatalf("BLOCKED: the plan engine reports no queue position for execute_plan to name " +
			"(required by spec US-5 AS-2 / FR-013 second clause / BDD outline row \"real queue " +
			"position 2\"); the reporting mechanism must exist before this row can pin the note")
	})
}
