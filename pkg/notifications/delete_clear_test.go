// delete_clear_test.go — notifications spec T-06 / §8.5 delete-one / clear-all:
// real removal from the file, waiting Needs-you entries included (D80); no
// 409; a Clear all is one store change sent as ONE notification_cleared frame
// carrying all its ids (§7.2; chief-architect landing-1 check change 2 — no
// batch cap). Store has no Delete/ClearAll symbols yet at red-l1 0de100d6f.

package notifications

import "testing"

func TestStore_DeleteOneAndClearAll(t *testing.T) {
	t.Fatal("BLOCKED: Store.Delete and Store.ClearAll not implemented — required by §8.5 (delete one / clear all). " +
		"Will assert: delete removes exactly the one entry (waiting Needs-you included, D80) and returns not-found " +
		"for an unknown id (REST 404 pinned in pkg/gateway/notifications_rest_test.go); clear-all empties the file " +
		"in one store change; each operation bumps the revision once (§8.4.3).")
}
