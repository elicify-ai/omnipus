package tools

import (
	"fmt"
	"time"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// taskResultWorkspaceField is the `,"workspace_id":"<id>"` suffix that every
// create/update/run/delete_task success result carries (#2084): the chat's
// task card links to the workspace the task actually belongs to, and only the
// server knows it (the call may name none, and a deleted task is gone). It is
// empty for a task with no workspace, so the result never claims one; the card
// then shows no link. Callers splice it in before the result's closing brace.
func taskResultWorkspaceField(workspaceID string) string {
	if workspaceID == "" {
		return ""
	}
	return fmt.Sprintf(`,"workspace_id":%q`, workspaceID)
}

// taskResultNextRunField is the `,"next_run_at_ms":<ms>` suffix a create_task
// or update_task success result carries when the task has a schedule (#2084
// hands-on TL-02a, TL-05): the chat card opens the calendar on that run. The
// value is the task's next occurrence strictly after now, in whole
// milliseconds since 1970 (the same name and unit as ScheduleState's
// next_run_at_ms), from the scheduler's own computation
// (task.TriggerNextOccurrence). It is empty, so the field is left out and
// never filled with a placeholder, for a task with no schedule, a once trigger
// already past, or an exhausted series.
func taskResultNextRunField(tr *task.Trigger, now time.Time) string {
	next, ok := task.TriggerNextOccurrence(tr, now.UnixMilli())
	if !ok {
		return ""
	}
	return fmt.Sprintf(`,"next_run_at_ms":%d`, next)
}
