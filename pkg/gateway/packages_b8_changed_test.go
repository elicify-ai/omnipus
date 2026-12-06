package gateway

import "testing"

// B8T-07 / DB8-4 / B8-S-07. The public replan route is tested behaviorally
// elsewhere; this blocker is specifically the absent deterministic scheduling
// control AFTER digest verification and BEFORE the real phase's store call.
// A BeginApply hook, an edit before apply, or a mocked store cannot prove it.
// Reconcile these leaves with real-store assertions in this same author lane
// once that control exists. These are inventories, not behavioral RED proof.
func TestB8Changed_PostDigestPhaseControlsRequired(t *testing.T) {
	for _, tc := range []struct{ phase, edit string }{
		{"10", "outside skill-file edit and unchanged-target control"},
		{"20", "agent AGENT.md-only edit and unchanged-target control"},
		{"30", "workspace instructions-only edit and unchanged-target control"},
		{"40", "workspace instructions edit before join/self-edge and unchanged control"},
		{"60", "workspace combined-state edit before member/line additions and unchanged control"},
	} {
		t.Run("phase_"+tc.phase, func(t *testing.T) {
			t.Logf("Spec oracle: %s: 409 target_changed; refused step writes nothing; outside edit survives; earlier owned work rolls back. Proposed mutant: skip-phase-%s-compare or recapture-live-expectation.", tc.edit, tc.phase)
			t.Fatal("BLOCKED: post-digest/pre-phase deterministic control not implemented - required by B8T-07 / DB8-4 / B8-S-07")
		})
	}
}
