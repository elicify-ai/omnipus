// notifications_resolve_test.go — notifications spec T-25 / §8.3 + §6 resolve
// triggers: the landing-1 kinds that resolve (approval_requested, question_asked,
// goal_paused, task_failed, schedule_failed/finished, goal kinds) flip to
// Handled through their §6 trigger and emit exactly one notification_changed
// frame with change "resolved", read=true and resolved_at_ms set. The resolve
// path is WP-1's router — it does not exist at red-l1 0de100d6f (today an
// approval decision emits only the tool_approval_resolved frame and the
// centre entry stays unread forever).

package gateway

import "testing"

func TestRouter_EmitsResolvedFrames(t *testing.T) {
	t.Fatal("BLOCKED: notifications router resolve path not implemented — required by §8.3 and the §6 resolve triggers. " +
		"Will assert: every §6 resolve trigger of the landing-1 kinds (approval decision from any tab, timeout, Stop, " +
		"agent deletion, shutdown; card terminal transition; goal resume/end; task_failed resolved by a later done run of " +
		"the same task; schedule_failed resolved by the next successful run) flips the entry to resolved with read=true " +
		"and resolved_at_ms set, emits one notification_changed change \"resolved\", and updates the unread badge; " +
		"an already-resolved entry never resolves twice.")
}
