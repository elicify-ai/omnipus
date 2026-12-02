// retention_test.go — notifications spec T-04 / §8.5 age rule: every entry
// with created_at_ms ≥ 30×24h old is deleted — waiting Needs-you entries
// included (D80). Sweep at start-up, every 6 h, and on every write to that
// recipient's file; one store change per recipient, all its ids in ONE
// notification_cleared frame (§7.2). Quarantined corrupt files
// (<file>.corrupt-<unixnano>) older than 30 days are deleted by the same
// sweep. No sweep symbol exists yet at red-l1 0de100d6f.

package notifications

import "testing"

func TestSweep_DeletesAgedEntriesInOneStoreChange(t *testing.T) {
	t.Fatal("BLOCKED: retention sweep not implemented — required by §8.5 (age rule and sweep schedule). " +
		"Will assert: entries at exactly 30d minus 1ms survive and at exactly 30d are deleted, " +
		"waiting Needs-you entries included (D80); the sweep removes everything due for a recipient " +
		"in one store change and one notification_cleared frame (§7.2, no batching cap — chief-architect " +
		"landing-1 check change 2); a corrupt-quarantine file older than 30 days is deleted and a newer one kept.")
}
