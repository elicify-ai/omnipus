// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// The last instruction writer replaces the saved origin (one-origin rule 4).
func TestUpdateTask_TriggerOrAssigneeOnlyEditRecordsTheWritingTurnsOrigin(t *testing.T) {
	telegram := joborigin.Connector("telegram")
	futureOnce := triggerArg("once", map[string]any{"at_ms": int64(4102444800000)})
	rows := []struct {
		name   string
		args   map[string]any
		writer joborigin.Value
		want   joborigin.Value
	}{
		{"trigger-only edit from a Telegram turn", map[string]any{"trigger": futureOnce}, telegram, joborigin.Connector("telegram")},
		{"assignee-only edit from a Telegram turn", map[string]any{"agent_id": "ray"}, telegram, joborigin.Connector("telegram")},
		{"trigger-only edit from a turn with a damaged saved origin", map[string]any{"trigger": futureOnce}, joborigin.Damaged, joborigin.Damaged},
		{"assignee-only edit from a turn with a damaged saved origin", map[string]any{"agent_id": "ray"}, joborigin.Damaged, joborigin.Damaged},
		// F9: the retry limit is in task.GroupDefinition; set and clear both join.
		{"max_attempts-only set from a Telegram turn", map[string]any{"max_attempts": float64(2)}, telegram, joborigin.Connector("telegram")},
		{"max_attempts-only clear from a Telegram turn", map[string]any{"clear_max_attempts": true}, telegram, joborigin.Connector("telegram")},
		{"max_attempts-only set from a turn with a damaged saved origin", map[string]any{"max_attempts": float64(2)}, joborigin.Damaged, joborigin.Damaged},
		{"control: priority-only edit from a Telegram turn joins nothing", map[string]any{"priority": float64(1)}, telegram, joborigin.Web},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			store := task.New(t.TempDir())
			ctx := WithWorkspaceID(WithAgentID(context.Background(), "mia"), "ws-1")
			// Given: a web turn creates the task, so the task records {web}.
			webTurn := NewTurnOrigin()
			webTurn.SetProgramOrigin(joborigin.Web)
			created := newProvenanceTool(t, store).Execute(WithTurnOrigin(ctx, webTurn), map[string]any{
				"title": "S-111 trigger/assignee task", "prompt": "do the work", "agent_id": "jim",
				"criteria": validCriteriaArg(), "dod": validDoDArg(), "max_attempts": float64(3),
			})
			if created.IsError {
				t.Fatalf("create_task failed: %s", created.ForLLM)
			}
			listed, err := store.List(task.Filter{WorkspaceID: "ws-1"})
			if err != nil || len(listed) != 1 {
				t.Fatalf("instrument: want one created task, got %d (err %v)", len(listed), err)
			}
			taskID := listed[0].ID
			if want := joborigin.Web; listed[0].Provenance != want {
				t.Fatalf("instrument: the created task records %v, want %v", listed[0].Provenance, want)
			}

			// When: the agent edits only the row's field from the row's turn.
			origin := NewTurnOrigin()
			origin.SetProgramOrigin(row.writer)
			args := map[string]any{"task_id": taskID}
			for k, v := range row.args {
				args[k] = v
			}
			update := NewTaskUpdateTool(store)
			update.SetDelegationDenyChecker(func(context.Context, string) *DelegationDenial { return nil })
			res := update.Execute(WithTurnOrigin(ctx, origin), args)
			if res.IsError {
				t.Fatalf("update_task failed: %s", res.ForLLM)
			}

			// Then: the field changed and the task carries the expected join.
			got, err := store.Get(taskID)
			if err != nil {
				t.Fatalf("Get task: %v", err)
			}
			if _, ok := row.args["agent_id"]; ok && got.AgentID != "ray" {
				t.Fatalf("instrument: assignee not changed, got %q", got.AgentID)
			}
			if _, ok := row.args["trigger"]; ok && (got.Trigger == nil || got.Trigger.Type != task.TriggerOnce) {
				t.Fatalf("instrument: trigger not changed, got %+v", got.Trigger)
			}
			if _, ok := row.args["max_attempts"]; ok && (got.MaxAttempts == nil || *got.MaxAttempts != 2) {
				t.Fatalf("instrument: max_attempts not set, got %v", got.MaxAttempts)
			}
			if _, ok := row.args["clear_max_attempts"]; ok && got.MaxAttempts != nil {
				t.Fatalf("instrument: max_attempts not cleared, got %d", *got.MaxAttempts)
			}
			if got.Provenance != row.want {
				t.Fatalf("task provenance after the edit = %v, want %v", got.Provenance, row.want)
			}
		})
	}
}
