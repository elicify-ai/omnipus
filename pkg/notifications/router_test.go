// router_test.go — notifications spec T-01/T-02/T-03/T-39: the §8.2 router.
// WP-1 has not landed these symbols yet (verified at red-l1 0de100d6f: the
// store still exposes only Create/ListForUser/UnreadCount/MarkRead/
// MarkAllRead, and producers call Store.Create directly). Each test is a
// BLOCKED-fatal, not a skip: the red is loud, names the missing symbol and
// the spec section it is required by, and states the assertions it will make
// once GREEN. All the router's 400/409/500 REST surface is covered by
// pkg/gateway/notifications_rest_test.go (T-22/T-42).

package notifications

import "testing"

// T-01 / §8.2 step 1 + §7.6: kind validation, category and target mapping.
func TestRouter_MapsKindsRejectsUnknownAndRoutesTarget(t *testing.T) {
	t.Fatal("BLOCKED: notifications router (router.Notify) not implemented — required by §8.2 step 1 and §7.6. " +
		"Will assert: a kind outside the enum is rejected with an error, nothing stored and nothing pushed; " +
		"each landing-1 kind maps to its §6 category (needs_you / tasks_plans / system_wide) and its §7.6 target " +
		"(screen + required ids; schedule_id exists nowhere — chief-architect ruling G1); " +
		"a target with screen none is rejected (R-NC-6).")
}

// T-02 / §8.2 step 2: store-write failure on the router path.
func TestRouter_PersistsOrFailsLoudly(t *testing.T) {
	t.Fatal("BLOCKED: notifications router (router.Notify) not implemented — required by §8.2 step 2. " +
		"Will assert: a store write failure logs exactly one ERROR, stores no entry and pushes nothing " +
		"(founder N2 = A: there is no volatile mode); the REST 500 notification_store_unwritable " +
		"surface is pinned by pkg/gateway/notifications_rest_test.go.")
}

// T-03 / §8.3: coalesce on an unresolved key refreshes in place.
func TestRouter_CoalesceRefreshesUnresolvedEntry(t *testing.T) {
	t.Fatal("BLOCKED: notifications router (router.Notify) not implemented — required by §8.3. " +
		"Will assert: a second notify for the same unresolved coalesce key updates the entry in place " +
		"(same id, new content and updated_at_ms, unread state untouched) and emits notification_changed " +
		"with change \"updated\" — never a second created entry; a read or resolved entry coalesces into a new entry.")
}

// T-39 / §9.1: the per-kind switches gate entry creation and pop-ups.
func TestRouter_PreferencesGateDelivery(t *testing.T) {
	t.Fatal("BLOCKED: notifications router (router.Notify) + preferences reader not implemented — required by §9.1. " +
		"Will assert: Notify on a kind with notify off stores no entry and pushes nothing (the chat's own " +
		"failure line still exists — it is not this path); pop-up verdict comes from the popup switch; " +
		"the three locked Needs-you kinds ignore an off request (they cannot be switched off).")
}
