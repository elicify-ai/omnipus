package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// TestBaseStubRecoveryKeptAuditNamesUnverifiedItem is the reporting row AFTER
// the separate applying + checkpoint + nil Q2 regression. Independent oracle:
// /workspace/logs/1094/spec-base.md:447 (kept and named), 568 (leftovers
// strings), 1007 (listed by name), 516 (J3's one recovery audit entry), and
// CA 105 (the crash-path surface is that entry's details.leftovers).
func TestBaseStubRecoveryKeptAuditNamesUnverifiedItem(t *testing.T) {
	t.Logf("execution: HEAVY_SLOT=%s; RED base=3bc5a1f53448b030948005235808872848622c1e; CA 105", os.Getenv("HEAVY_SLOT"))
	usePackageSeams(t) // Existing serial reset; leave every product path real.
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := &config.Config{}
	cfg.Sandbox.AuditLog = true
	const stagingID = "33333333-3333-4333-8333-333333333333"
	const ref = "connector:server"
	dir := filepath.Join(home, "backups", ".staging", stagingID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("set up the durable startup fixture: %v", err)
	}
	// P2/447,1007 and J3/516: the process stopped after the kind's kept
	// checkpoint but before recovery retired staging. Seed that durable state
	// to test reporting independently of Q2's separate kept-overwrite bug.
	j := omnpkg.JournalFile{
		Version: omnpkg.JournalVersionItems, State: omnpkg.JournalRollingBack,
		StagingID: stagingID, UndoPolicy: omnpkg.UndoAutomatic,
		Items: []omnpkg.JournalItem{{
			Ref: ref, Kind: "connector", Target: "server", Action: omnpkg.ItemActionReplace,
			State: "kept", KeptReason: "unverified_item", Phase: omnpkg.PhaseBeforeAgents,
		}},
	}
	if err := omnpkg.WriteJournal(dir, j); err != nil {
		t.Fatalf("write the real kept-item crash journal: %v", err)
	}
	// No fake audit, custom RecoveryOps or replacement recovery loop. The
	// production boot recovery must transfer the names before deleting staging.
	bootRecoverImports(context.Background(), home, cfg, nil)
	entries := b2RecoveryAudit(t, home)
	// J3/516 + CA 105: prove the logging instrument saw the actual one entry
	// before checking its missing detail; an empty log cannot pass this row.
	if len(entries) != 1 {
		t.Fatalf("J3/516, CA105: want exactly one real recovery audit entry, got %d: %+v", len(entries), entries)
	}
	details := entries[0].Details
	if details["operation"] != "recovery" || details["outcome"] != "rolled_back" || details["staging_id"] != stagingID {
		t.Errorf("J3/516, CA105: want operation=recovery outcome=rolled_back staging_id=%s; got %+v", stagingID, details)
	}
	// Spec 447,568,1007 + CA 105: exact list, not mere presence. No test-owned
	// formatter or fallback manufactures a name missing from the product entry.
	raw, err := json.Marshal(details["leftovers"])
	if err != nil {
		t.Fatalf("read the real audit entry's leftovers: %v", err)
	}
	const want = `["unverified_item:connector:server"]`
	if string(raw) != want {
		t.Errorf("P2/447,568,1007, CA105: want recovery audit details.leftovers=%s; got=%s", want, raw)
	}
	// J3/516 and the startup idempotence contract: completing this same
	// recovery twice must not emit a second entry for the removed staging.
	bootRecoverImports(context.Background(), home, cfg, nil)
	if again := b2RecoveryAudit(t, home); len(again) != 1 {
		t.Errorf("J3/516, CA105: want one recovery entry after a second startup, got %d: %+v", len(again), again)
	}
}
