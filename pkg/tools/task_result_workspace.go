package tools

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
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

// taskCreateResultCardFields is the suffix a create_task success result adds
// after workspace_id so the chat's create card can say where the task went and
// open the calendar on the task's first run (#2084 hands-on TL-02a, TL-02b,
// TL-05). Both fields are omitted, never filled with a placeholder, when the
// value is unknown:
//
//   - workspace_name: the display name of the task's workspace, as the
//     workspace list shows it. Omitted when the task has no workspace, no home
//     is configured, or the workspace has no readable name.
//   - next_occurrence_ms: the task's next scheduled run strictly after now,
//     in Unix epoch milliseconds (the scheduler's own computation,
//     task.TriggerNextOccurrence). Omitted for a task with no schedule, a once
//     trigger already past, or an exhausted series.
func taskCreateResultCardFields(home string, entity *task.Task, now time.Time) string {
	if entity == nil {
		return ""
	}
	var b strings.Builder
	if name := taskWorkspaceDisplayName(home, entity.WorkspaceID); name != "" {
		fmt.Fprintf(&b, `,"workspace_name":%q`, name)
	}
	if next, ok := task.TriggerNextOccurrence(entity.Trigger, now.UnixMilli()); ok {
		fmt.Fprintf(&b, `,"next_occurrence_ms":%d`, next)
	}
	return b.String()
}

// taskWorkspaceDisplayName returns the workspace's display name, or "" when it
// cannot be read. A missing name is logged (the task itself was saved; only the
// card's label is lost), never reported as a failed create.
func taskWorkspaceDisplayName(home, workspaceID string) string {
	if home == "" || workspaceID == "" {
		return ""
	}
	name, _, ok := workspace.LoadTitle(home, workspaceID)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		slog.Warn("create_task: workspace name could not be read; the task card will show no workspace name",
			"workspace_id", workspaceID)
		return ""
	}
	return name
}
