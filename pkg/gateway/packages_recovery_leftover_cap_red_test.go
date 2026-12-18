package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// TestPackagesRecoveryAuditLeftoverCap closes the CA109 cap/count gap with
// real boot recovery and the real audit log, just like
// TestBaseStubRecoveryKeptAuditNamesUnverifiedItem. Independent oracles:
// CA80 Q-G2a (cap50 plus full count), CA109 (one shape everywhere), and the
// commissioned packageRecoveryOps.Audit comment (rest_packages_recovery.go
// 226-229: nonempty leftovers have their full count; empty adds neither key).
// ListLeftovers' contract specifies the first50, in order; RecoveryLeftovers'
// contract specifies kept_reason:ref in journal order. Neither helper is
// called to manufacture expectations. Literal50/51 do not track engine caps.
// This is an existing-implementation coverage addition, not a newly observed
// RED cycle. M3/M4 mutation proof belongs to the independent checker.
func TestPackagesRecoveryAuditLeftoverCap(t *testing.T) {
	cases := []struct {
		name          string
		keptItems     int
		listedItems   int
		wantCountJSON string
		oracle        string
	}{
		{
			name: "fifty_one_leftovers_list_first_fifty_and_full_count", keptItems: 51, listedItems: 50, wantCountJSON: "51",
			oracle: "CA80 Q-G2a; CA109; packageRecoveryOps.Audit/ListLeftovers contracts: cap50 and full count51",
		},
		{
			name: "fifty_leftovers_keep_all_and_count_fifty", keptItems: 50, listedItems: 50, wantCountJSON: "50",
			oracle: "CA80 Q-G2a; CA109; packageRecoveryOps.Audit contract: nonempty leftovers include full count50",
		},
		{
			name:   "zero_leftovers_omit_both_keys",
			oracle: "CA109; packageRecoveryOps.Audit contract: no leftovers adds neither key",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("oracle=%s; kept_items=%d; expected_listed=%d; expected_count_json=%q", tc.oracle, tc.keptItems, tc.listedItems, tc.wantCountJSON)
			usePackageSeams(t) // Serial reset only: no audit/RecoveryOps replacement.
			home := t.TempDir()
			t.Setenv(config.EnvHome, home)
			cfg := &config.Config{}
			cfg.Sandbox.AuditLog = true
			const stagingID = "44444444-4444-4444-8444-444444444444"
			dir := filepath.Join(home, "backups", ".staging", stagingID)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatalf("set up the durable startup fixture: %v", err)
			}
			// As in the original reporting row, the kept decisions are already
			// durable. Recovering them must report names before retiring staging.
			items := make([]omnpkg.JournalItem, tc.keptItems)
			for i := range items {
				target := fmt.Sprintf("server-%02d", i+1)
				items[i] = omnpkg.JournalItem{
					Ref: "connector:" + target, Kind: "connector", Target: target,
					Action: omnpkg.ItemActionReplace, State: "kept", KeptReason: "unverified_item",
					Phase: omnpkg.PhaseBeforeAgents,
				}
			}
			if tc.keptItems == 0 {
				// A valid settled item journal, not a corrupt empty journal:
				// an already undone item leaves no kept reason or unverified path.
				items = []omnpkg.JournalItem{{
					Ref: "connector:server-00", Kind: "connector", Target: "server-00",
					Action: omnpkg.ItemActionReplace, State: omnpkg.ItemStateUndone,
					Phase: omnpkg.PhaseBeforeAgents,
				}}
			}
			journal := omnpkg.JournalFile{
				Version: omnpkg.JournalVersionItems, State: omnpkg.JournalRollingBack,
				StagingID: stagingID, UndoPolicy: omnpkg.UndoAutomatic, Items: items,
			}
			if err := omnpkg.WriteJournal(dir, journal); err != nil {
				t.Fatalf("write the real settled-item crash journal: %v", err)
			}
			bootRecoverImports(context.Background(), home, cfg, nil)
			entries := b2RecoveryAudit(t, home)
			if len(entries) != 1 {
				t.Fatalf("J3, CA109 instrument control: want one real recovery audit entry, got %d: %+v", len(entries), entries)
			}
			details := entries[0].Details
			if details["operation"] != "recovery" || details["outcome"] != "rolled_back" || details["staging_id"] != stagingID {
				t.Errorf("J3, CA109: want operation=recovery outcome=rolled_back staging_id=%s; got %+v", stagingID, details)
			}
			if tc.keptItems == 0 {
				if value, present := details["leftovers"]; present {
					t.Errorf("%s: leftovers key must be absent, got value=%#v", tc.oracle, value)
				}
				if value, present := details["leftover_count"]; present {
					t.Errorf("%s: leftover_count key must be absent, got value=%#v", tc.oracle, value)
				}
			} else {
				// Spec-derived fixture names, not ListLeftovers/RecoveryLeftovers
				// output. Exact list equality checks both membership and ordering.
				wantNames := make([]string, tc.listedItems)
				for i := range wantNames {
					wantNames[i] = fmt.Sprintf("unverified_item:connector:server-%02d", i+1)
				}
				wantRaw, err := json.Marshal(wantNames)
				if err != nil {
					t.Fatalf("encode the independent expected list: %v", err)
				}
				gotRaw, err := json.Marshal(details["leftovers"])
				if err != nil {
					t.Fatalf("encode the real audit leftovers: %v", err)
				}
				if string(gotRaw) != string(wantRaw) {
					t.Errorf("%s: want exact ordered leftovers=%s; got=%s", tc.oracle, wantRaw, gotRaw)
				}
				count, present := details["leftover_count"]
				if !present {
					t.Errorf("%s: nonempty leftovers require leftover_count", tc.oracle)
				}
				countRaw, err := json.Marshal(count)
				if err != nil {
					t.Fatalf("encode the real audit leftover_count: %v", err)
				}
				if string(countRaw) != tc.wantCountJSON {
					t.Errorf("%s: want numeric leftover_count=%s; got JSON=%s", tc.oracle, tc.wantCountJSON, countRaw)
				}
			}
			// The same real-sink control as the original J3 row: a second boot
			// cannot manufacture another entry for a retired staging folder.
			bootRecoverImports(context.Background(), home, cfg, nil)
			if again := b2RecoveryAudit(t, home); len(again) != 1 {
				t.Errorf("J3 idempotence: want one real recovery entry after second startup, got %d: %+v", len(again), again)
			}
		})
	}
}
