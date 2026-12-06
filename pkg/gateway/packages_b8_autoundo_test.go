package gateway

import "testing"

// B8T-08 / B8R-12a / B8-S-09: Store.ReadRaw and Store.RestoreExact do not
// exist at the pinned production base. The store-level future-method tests
// are separate; neither they nor these loud prerequisites establish that a
// real gateway rollback invokes the exact inverse. That integration is OPEN
// and must be reconciled by this feature's one test author when APIs exist.
func TestB8AutoUndo_ExactRawRestoreRequired(t *testing.T) {
	for _, tc := range []struct{ name, oracle, mutant string }{
		{"noncanonical_entity", "owned Replace then outside edit then later failure restores original entity/SOUL bytes exactly", "canonicalize-automatic-restore"},
		{"absent_agent_md", "AGENT.md absent before Replace is absent after automatic rollback, even over an outside edit", "leave-agent-md-present"},
		{"empty_agent_md", "present-empty AGENT.md remains present-empty, distinct from absence", "collapse-empty-and-absent"},
		{"incomplete", "a saved-copy restore failure is 500 import_rollback_incomplete with unresolved names, never a complete outcome", "report-complete-on-partial-restore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("Spec oracle: %s. Proposed mutant: %s.", tc.oracle, tc.mutant)
			t.Fatal("BLOCKED: agentstore.ReadRaw and agentstore.RestoreExact not implemented - required by B8T-08 / B8R-12a / B8-S-09; real gateway rollback fixture remains OPEN")
		})
	}
}
