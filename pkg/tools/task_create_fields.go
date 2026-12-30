// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// task_create_fields.go — create_task's description, tags, run_isolated and
// max_attempts (tool-parity spec r17 §7.2 TK-02, TK-05, TK-08, TK-10: added to
// create as well as update). Bounds are the store's (description ≤2000, tags
// ≤16 each ≤64, normalised; max_attempts ≥1), so REST and the tool refuse the
// same values with the same words; the agent ceiling on max_attempts is the
// live global planning.task_max_attempts, as on update_task.

// SetPlanningConfigFn installs the live planning-configuration reader used for
// the max_attempts ceiling. Read at every call, never captured.
func (t *TaskCreateTool) SetPlanningConfigFn(fn PlanningConfigFn) {
	t.planningFn = fn
}

// CallingTaskRunFn returns the id of the task whose run the calling turn
// belongs to, itself or as a helper on any level; "" when there is none.
type CallingTaskRunFn func(ctx context.Context) (taskID string, err error)

// SetCallingTaskRunFn installs the lookup that lets a helper of a run pass on
// the run's ask_before_approval_steps setting to a task it creates.
func (t *TaskCreateTool) SetCallingTaskRunFn(fn CallingTaskRunFn) {
	t.callingTaskRunFn = fn
}

// inheritedApprovalNote tells the calling agent why a task it creates asks
// before steps that need approval, whatever the call said.
const inheritedApprovalNote = `"` + task.AskBeforeApprovalStepsLabel + `" is on for this task, because the run ` +
	`that created it has it on. Only a person can turn it off.`

// resolveApprovalSetting sets the new task's ask_before_approval_steps value:
// what the call says, and always on when the task of the calling run has it on.
func (tc *taskCreateToolExecute) resolveApprovalSetting() (*ToolResult, bool) {
	if raw, sent := tc.args["ask_before_approval_steps"]; sent && raw != nil {
		asks, ok := raw.(bool)
		if !ok {
			return ErrorResult("ask_before_approval_steps must be true or false"), true
		}
		tc.asksBeforeApproval = asks
	}
	inherited, err := callingRunAsksBeforeApproval(tc.ctx, tc.t.store, tc.t.callingTaskRunFn, tc.t.Name(), tc.callerID)
	if err != nil {
		return ErrorResult("create_task failed: " + err.Error()), true
	}
	if inherited {
		tc.asksBeforeApproval, tc.asksInherited = true, true
	}
	return nil, false
}

// callingRunAsksBeforeApproval is the inheritance rule for tools that create tasks.
func callingRunAsksBeforeApproval(ctx context.Context, store *task.Store, lookup CallingTaskRunFn, toolName, callerID string) (bool, error) {
	runTaskID := ToolRunningTaskID(ctx)
	if runTaskID == "" && lookup != nil {
		found, err := lookup(ctx)
		if err != nil {
			slog.Warn(toolName+": could not tell whether the calling chat belongs to a task run; no task was created",
				"agent_id", callerID, "error", err)
			return false, errors.New("could not tell whether the calling run asks before steps that need approval, so no task was created")
		}
		runTaskID = found
	}
	if runTaskID == "" || store == nil {
		return false, nil
	}
	running, err := store.Get(runTaskID)
	if errors.Is(err, task.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("could not read whether the running task asks before "+
			"steps that need approval, so no task was created: %w", err)
	}
	return running.AskBeforeApprovalSteps, nil
}

// approvalAndNoteFields renders the trailing fields of create_task's answer:
// ask_before_approval_steps when the task took it over from the calling run,
// and the note, which then ends with the reason.
func (tc *taskCreateToolExecute) approvalAndNoteFields(note string) string {
	fields := ""
	if tc.asksInherited {
		fields = `,"ask_before_approval_steps":true`
		if note != "" {
			note += " "
		}
		note += inheritedApprovalNote
	}
	if note == "" {
		return fields
	}
	return fields + fmt.Sprintf(`,"note":%q`, note)
}

// stringListArg reads an optional JSON array of strings. present is false when
// the key is absent or null; refusal names the field when the shape is wrong.
func stringListArg(args map[string]any, key string) (list []string, present bool, refusal string) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, false, ""
	}
	items, isList := raw.([]any)
	if !isList {
		return nil, true, key + " must be a list of strings"
	}
	list = make([]string, 0, len(items))
	for _, item := range items {
		s, isString := item.(string)
		if !isString {
			return nil, true, key + " must be a list of strings"
		}
		list = append(list, s)
	}
	return list, true, ""
}

// applyCreateFields sets the optional TK-02/05/08/10 fields on the new task.
// The store validates the bounds at Create; a refused value writes nothing.
func (tc *taskCreateToolExecute) applyCreateFields() (*ToolResult, bool) {
	if raw, present := tc.args["description"]; present && raw != nil {
		description, ok := raw.(string)
		if !ok {
			return ErrorResult("description must be a string"), true
		}
		tc.entity.Description = description
	}
	tags, present, refusal := stringListArg(tc.args, "tags")
	if refusal != "" {
		return ErrorResult(refusal), true
	}
	if present {
		tc.entity.Tags = tags
	}
	if raw, sent := tc.args["run_isolated"]; sent && raw != nil {
		isolated, ok := raw.(bool)
		if !ok {
			return ErrorResult("run_isolated must be true or false"), true
		}
		tc.entity.RunIsolated = isolated
	}
	value, present, refusal := wholeNumberArg(tc.args, "max_attempts")
	if refusal != "" {
		return ErrorResult(refusal), true
	}
	if present {
		if global := livePlanning(tc.t.planningFn).EffectiveTaskMaxAttempts(nil); value > global {
			return ErrorResult(aboveGlobalLimitText("max_attempts", value, global)), true
		}
		tc.entity.MaxAttempts = &value
	}
	return nil, false
}
