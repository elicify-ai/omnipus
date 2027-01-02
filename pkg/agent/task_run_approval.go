// task_run_approval.go: which chats belong to a task run, and how a task's own
// "Ask me before steps that need approval" setting reaches the chat of its run.
//
// A task run follows only its task: with the setting off its chat and its
// helpers' chats run as under Auto-approve, whatever the global switch says;
// with the setting on the chat of the run gets a stored per-chat Auto-approve
// OFF when the run starts, and each helper gets it with its first write.

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// callingTaskRunForTool is the shared session fallback for task-creating tools.
func (al *AgentLoop) callingTaskRunForTool(ctx context.Context) (string, error) {
	return al.taskRunOfSession(tools.ToolTranscriptSessionID(ctx))
}

// taskRunOfSession returns the id of the task whose run sessionID belongs to:
// its own run chat, or a helper's chat whose chain of parents leads to one.
// "" with no error means the chat belongs to no task run. Only a chat whose
// lifecycle origin is a task counts, so the Judge's own chats, which carry a
// task id too, do not. The walk is that of classifySessionChain and has the
// same bound on its length; an error names why the chain could not be read.
func (al *AgentLoop) taskRunOfSession(sessionID string) (string, error) {
	taskID, _, err := al.taskRunChatOfSession(sessionID)
	return taskID, err
}

// inTaskRun reports whether sessionID belongs to a task run, itself or through
// the helpers above it. If that can't be read, it counts as a chat.
func (al *AgentLoop) inTaskRun(sessionID string) bool {
	taskID, err := al.taskRunOfSession(sessionID)
	if err != nil {
		logger.WarnCF("agent", "could not tell whether the chat belongs to a task run; it counts as an ordinary chat",
			map[string]any{"session_id": sessionID, "error": err.Error()})
	}
	return err == nil && taskID != ""
}

// taskRunChatOfSession is taskRunOfSession that also returns the run's own
// chat: sessionID itself, or the chat at the end of a helper's chain of
// parents. Both are "" when the chat belongs to no task run.
func (al *AgentLoop) taskRunChatOfSession(sessionID string) (taskID, runChat string, err error) {
	sessions, lifecycle := al.GetSessionStore(), al.GetSessionLifecycleStore()
	if sessionID == "" || sessions == nil || lifecycle == nil {
		return "", "", nil
	}
	seen := make(map[string]struct{}, 4)
	sid := sessionID
	for hop := 0; hop < attendanceMaxHops; hop++ {
		if _, dup := seen[sid]; dup {
			return "", "", fmt.Errorf("chat %s: the chain of parents has a cycle", sid)
		}
		seen[sid] = struct{}{}
		meta, err := sessions.GetMeta(sid)
		if err != nil {
			if hop == 0 && errors.Is(err, os.ErrNotExist) {
				return "", "", nil // a chat that is not stored has no chain
			}
			return "", "", fmt.Errorf("chat %s: read its data: %w", sid, err)
		}
		rec, err := lifecycle.Load(sid)
		if err != nil {
			if errors.Is(err, session.ErrLifecycleNotFound) {
				return "", "", nil // no record: neither a task run nor a helper
			}
			return "", "", fmt.Errorf("chat %s: read its lifecycle record: %w", sid, err)
		}
		if rec.Origin == nil {
			return "", "", nil
		}
		switch rec.Origin.Kind {
		case session.OriginKindTask:
			if meta.TaskID != "" {
				return meta.TaskID, sid, nil
			}
			return rec.Origin.TaskID, sid, nil
		case session.OriginKindDelegate:
			if meta.ParentSessionID == "" {
				return "", "", fmt.Errorf("chat %s: a helper without a parent chat", sid)
			}
			sid = meta.ParentSessionID
		default:
			return "", "", nil
		}
	}
	return "", "", fmt.Errorf("chat %s: the chain of parents is longer than %d", sessionID, attendanceMaxHops)
}

// taskAsksBeforeApproval reads the stored "Ask me before steps that need
// approval" setting of taskID. A task that does not exist has none.
func (al *AgentLoop) taskAsksBeforeApproval(taskID string) (bool, error) {
	store := GetTaskStore(al)
	if store == nil || taskID == "" {
		return false, nil
	}
	t, err := store.Get(taskID)
	if err != nil {
		if errors.Is(err, task.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("read whether task %q asks before steps that need approval: %w", taskID, err)
	}
	return t.AskBeforeApprovalSteps, nil
}

// taskCheckRunsUnasked reports whether a check command judged for taskID runs
// as under Auto-approve: it does when the task's run does not ask. A setting
// switched on while a run is going counts from the next run, so a running
// task is judged by what the chat of its run has. No task (a plan, a goal in
// a chat) and a task that cannot be read report false, which leaves the
// decision to the global switch.
func (al *AgentLoop) taskCheckRunsUnasked(taskID string) bool {
	store := GetTaskStore(al)
	if store == nil || taskID == "" {
		return false
	}
	t, err := store.Get(taskID)
	if err != nil {
		logger.WarnCF("agent", "check command: the task could not be read; the global Auto-approve switch decides",
			map[string]any{"task_id": taskID, "error": err.Error()})
		return false
	}
	if !t.AskBeforeApprovalSteps {
		return true
	}
	if t.Status != task.StatusInProgress || t.SessionID == "" {
		return false
	}
	autoApprove, chosen := al.sessionModes.Get(t.SessionID)
	return !chosen || autoApprove
}

// storeRunApprovalChoice gives sessionID, the chat of a run of t that is about
// to start, the per-chat Auto-approve choice t orders: OFF, stored with the
// chat, when the task asks before steps that need approval, and no choice
// otherwise. On an error the run must not start: it would run without asking.
func (te *TaskExecutor) storeRunApprovalChoice(t *task.Task, sessionID string) error {
	al := te.agentLoop
	if t.AskBeforeApprovalSteps {
		off := false
		if err := al.SetSessionAutoApprove(sessionID, &off); err != nil {
			return fmt.Errorf("the run was not started: %q is on for this task and could not be saved for the run: %w",
				task.AskBeforeApprovalStepsLabel, err)
		}
		return nil
	}
	if _, chosen := al.sessionModes.Get(sessionID); !chosen {
		return nil
	}
	if err := al.SetSessionAutoApprove(sessionID, nil); err != nil {
		return fmt.Errorf("the run was not started: the earlier Auto-approve choice of its chat could not be removed: %w", err)
	}
	return nil
}

// storeReboundRunApprovalChoice is storeRunApprovalChoice for a start that
// uses the chat the task is already bound to. A run that is still open there
// goes on with the choice it has; anything else is a new run.
func (te *TaskExecutor) storeReboundRunApprovalChoice(t *task.Task) error {
	_, err := te.store.OpenRunForSession(t.ID, t.SessionID)
	if err == nil {
		return nil
	}
	if errors.Is(err, task.ErrRunNotFound) { // the answer when no run is open
		return te.storeRunApprovalChoice(t, t.SessionID)
	}
	return fmt.Errorf("the run was not started: the earlier runs of the task could not be read: %w", err)
}
