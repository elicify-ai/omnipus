package tools

import "fmt"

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
