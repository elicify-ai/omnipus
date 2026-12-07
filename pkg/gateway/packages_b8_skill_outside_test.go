package gateway

import "testing"

// B8T-10b: do not replace the required outside-file interleaving with a
// version-field edit or a source grep. The current gateway has no faithful
// post-digest phase barrier. Same-author reconciliation and runtime proof are
// OPEN; the logs below record only the spec oracle and proposed mutants.
func TestB8SkillOutside_PostDigestWriteControlRequired(t *testing.T) {
	for _, tc := range []struct{ name, change, mutant string }{
		{"content", "a real direct skill-file write without the pipeline lock", "ignore-outside-skill-content"},
		{"generation", "reinstall with identical bytes but a new generation", "ignore-skill-generation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("Spec oracle B8-S-07: %s after digest and before Replace gives 409 target_changed; outside state stays; an untouched target replaces successfully. Proposed mutant: %s.", tc.change, tc.mutant)
			t.Fatal("BLOCKED: post-digest/pre-skill-write deterministic control not implemented - required by B8T-10b / B8-S-07 / DB8-4")
		})
	}
}
