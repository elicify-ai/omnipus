// locks_test.go — notifications spec T-29a / §8.4.1 one lock per file: every
// store change to a recipient's file — producer write, mark read, delete,
// clear all, retention sweep — takes the same lock, so two concurrent changes
// serialize and neither is lost. The lock exists in outline (store mutex) but
// the sweep and clear paths it must cover do not exist at red-l1 0de100d6f;
// without them the rule cannot be exercised, so this stays BLOCKED until WP-1
// lands them.

package notifications

import "testing"

func TestSweepClearAndWritesShareOneLock(t *testing.T) {
	t.Fatal("BLOCKED: retention sweep and ClearAll not implemented — required by §8.4.1 (one lock per file). " +
		"Will assert: concurrent sweep + clear + producer write + mark read over one recipient's file " +
		"serialize with no lost update — the final file is exactly one of the writers' outcomes with " +
		"the others' effects applied before or after, never a torn mix.")
}
