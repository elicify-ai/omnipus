package gateway

// rest_packages_host_workspace_footprint.go — the matchers of the workspace
// delete cascade (epic #1094 B6, B6W-19, base U2b/I39). Each predicate says
// whether one store entry belongs to a workspace; the delete stages and the
// person-undo footprint both call it, so the footprint covers exactly what
// the cascade removes. Moving a matcher here never changes a stage.

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// taskInWorkspace: the task scan of deleteTasksForWorkspace.
func taskInWorkspace(t task.Task, workspaceID string) bool {
	return t.WorkspaceID == workspaceID
}

// channelBoundToWorkspace: the channel unbind of
// unbindChannelInstancesForWorkspace.
func channelBoundToWorkspace(inst config.ChannelInstanceConfig, workspaceID string) bool {
	return inst.WorkspaceID == workspaceID
}

// mailboxBoundToWorkspace: one agent's mailbox entries (workspace ID to
// mailbox) in removeMailboxesForWorkspace.
func mailboxBoundToWorkspace(byWorkspace map[string]config.MailboxConfig, workspaceID string) bool {
	_, ok := byWorkspace[workspaceID]
	return ok
}

// mainSessionOfWorkspace: the standing main sessions that
// releaseMainSessionsForWorkspace deletes.
func mainSessionOfWorkspace(sessionID, workspaceID string) bool {
	wsID, _, isMain := session.SplitMainSessionID(sessionID)
	return isMain && wsID == workspaceID
}

// heartbeatJobOfWorkspace: the heartbeat cron jobs that
// releaseHeartbeatJobsForWorkspace removes.
func heartbeatJobOfWorkspace(jobName, workspaceID string) bool {
	return strings.HasPrefix(jobName, heartbeatJobNamePrefix+workspaceID+":")
}
