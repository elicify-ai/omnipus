// lifecycle_test.go — notifications spec T-07 / §8.3 entry lifecycle frames:
// every state change reaches connected clients as exactly one strict frame —
// created (new entry), updated (coalesce refresh), read (mark read / all
// read), resolved (§6 resolve trigger) — each carrying the full Notification
// and the store's new revision (§8.4.3); notification_changed has no popup
// field (§7.2, DS-FRAME row 2); resolved sets read and resolved_at_ms. The
// frames are emitted by WP-1's router, which does not exist at red-l1
// 0de100d6f.

package notifications

import "testing"

func TestRouter_LifecycleFrames(t *testing.T) {
	t.Fatal("BLOCKED: notifications router (router.Notify) not implemented — required by §8.3 and §7.2. " +
		"Will assert: created → one notification_created carrying the entry and the new revision; " +
		"read/all-read → one notification_changed change \"read\"; §6 resolve trigger → one notification_changed " +
		"change \"resolved\" with read=true and resolved_at_ms set; notification_changed never carries a popup field.")
}
