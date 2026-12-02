// task_run_classification_test.go — notifications spec T-37 / §8.1 (task
// outcome source): TaskExecutor's dispatch-origin classification. At
// execution entry runTask captures one immutable origin (task id, workspace
// id, task session id, run kind, trigger type as dispatched, occurrence time,
// plan id, run id when openRun succeeded); the terminal outcome is published
// from completeTaskWithResult only when it reports applied. task_started /
// task_finished / task_failed are published from that origin; every terminal
// path is enumerated (user Stop → nothing; manual runs → finished/failed
// only, started is the user's own action; plan dispatch origin engine only).
// The origin capture and the publishing function do not exist at red-l1
// 0de100d6f.

package agent

import "testing"

func TestTaskRun_NotificationKindClassification(t *testing.T) {
	t.Fatal("BLOCKED: TaskExecutor dispatch-origin notification producer not implemented — required by §8.1 " +
		"(task outcome source; dispatch origin captured in runTask, outcome published from completeTaskWithResult " +
		"when applied). Will assert the full classification matrix: TaskRunKindScheduled with trigger once/recurring → " +
		"schedule_finished/schedule_failed (done/failed without CancelReason); TaskRunKindScheduled with trigger manual " +
		"(automatic non-Calendar run) → task_started + task_finished/task_failed; TaskRunKindManual → finished/failed " +
		"only, never started; a user-stopped run (CancelReason set) → nothing; plan status origin engine → " +
		"started/finished/failed, origin rest → nothing; a second close never notifies twice.")
}
