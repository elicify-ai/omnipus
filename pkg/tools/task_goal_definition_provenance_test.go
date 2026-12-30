// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// The last instruction writer replaces the saved origin (one-origin rule 4).
func TestUpdateTask_CriteriaOrDoDEditRecordsTheWritingTurnsOrigin(t *testing.T) {
	telegram := joborigin.Connector("telegram")
	rows := []struct {
		name   string
		args   map[string]any
		writer joborigin.Value
		want   joborigin.Value
	}{
		{"criteria edit from a Telegram turn", map[string]any{"criteria": []any{map[string]any{"kind": "prose", "text": "the report is filed"}}}, telegram, joborigin.Connector("telegram")},
		{"dod edit from a Telegram turn", map[string]any{"dod": []any{map[string]any{"kind": "prose", "text": "the report is reviewed"}}}, telegram, joborigin.Connector("telegram")},
		{"criteria edit from a turn with a damaged saved origin", map[string]any{"criteria": []any{map[string]any{"kind": "prose", "text": "the report is filed"}}}, joborigin.Damaged, joborigin.Damaged},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			store := task.New(t.TempDir())
			ctx := WithWorkspaceID(WithAgentID(context.Background(), "mia"), "ws-1")
			// Given: a web turn creates the task, so the task records {web}.
			webTurn := NewTurnOrigin()
			webTurn.SetProgramOrigin(joborigin.Web)
			created := newProvenanceTool(t, store).Execute(WithTurnOrigin(ctx, webTurn), map[string]any{
				"title": "S-111 task", "prompt": "do the work", "agent_id": "jim",
				"criteria": validCriteriaArg(), "dod": validDoDArg(),
			})
			if created.IsError {
				t.Fatalf("create_task failed: %s", created.ForLLM)
			}
			rows, err := store.List(task.Filter{WorkspaceID: "ws-1"})
			if err != nil || len(rows) != 1 {
				t.Fatalf("instrument: want one created task, got %d (err %v)", len(rows), err)
			}
			taskID := rows[0].ID
			gs := GoalStoreForTasks(store)
			paired, err := gs.GetByOwner(generated.GoalOwnerKindTask, taskID)
			if err != nil {
				t.Fatalf("instrument: create_task paired no goal: %v", err)
			}
			if want := joborigin.Web; rows[0].Provenance != want {
				t.Fatalf("instrument: the created task records %v, want %v", rows[0].Provenance, want)
			}
			// And the paired goal records {web} too.
			if _, serr := gs.Update(paired.GoalID, goal.Write{Mutate: func(g *goal.Goal) error {
				g.Provenance = joborigin.Web
				return nil
			}}); serr != nil {
				t.Fatalf("seed goal provenance: %v", serr)
			}

			// When: the agent edits criteria/DoD from the row's turn.
			origin := NewTurnOrigin()
			origin.SetProgramOrigin(row.writer)
			args := map[string]any{"task_id": taskID}
			for k, v := range row.args {
				args[k] = v
			}
			res := NewTaskUpdateTool(store).Execute(WithTurnOrigin(ctx, origin), args)
			if res.IsError {
				t.Fatalf("update_task failed: %s", res.ForLLM)
			}

			// Then: the task record and its paired goal both carry the last writer.
			gotTask, err := store.Get(taskID)
			if err != nil {
				t.Fatalf("Get task: %v", err)
			}
			if gotTask.Provenance != row.want {
				t.Fatalf("task provenance after the edit = %v, want %v", gotTask.Provenance, row.want)
			}
			gotGoal, err := gs.Get(paired.GoalID)
			if err != nil {
				t.Fatalf("Get goal: %v", err)
			}
			if gotGoal.Provenance != row.want {
				t.Fatalf("paired goal provenance after the edit = %v, want %v", gotGoal.Provenance, row.want)
			}
		})
	}
}

// A nil writer preserves the existing goal origin; a first definition records its writer.
func TestSyncTaskGoalRecordWithOrigin_PreserveAndFirstWrite(t *testing.T) {
	dod := []task.AcceptanceCriterion{{
		Kind: task.KindProse, Judgment: task.JudgmentBoolean, Text: "the report is reviewed",
		Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "s111"}, Status: task.CritPending,
	}}
	edited := &task.Task{ID: "task-s111-sync", Title: "S-111 task", Prompt: "do the work", Criteria: dod}

	t.Run("legacy task: the agent's first criteria and DoD create the goal with the edit's provenance", func(t *testing.T) {
		gs := goal.NewStore(t.TempDir())
		telegram := joborigin.Connector("telegram")
		if err := SyncTaskGoalRecordWithOrigin(gs, edited, true, dod, true, nil, &telegram); err != nil {
			t.Fatalf("SyncTaskGoalRecordWithOrigin: %v", err)
		}
		g, err := gs.GetByOwner(generated.GoalOwnerKindTask, edited.ID)
		if err != nil {
			t.Fatalf("instrument: no goal was created: %v", err)
		}
		if g.Provenance != telegram {
			t.Fatalf("created goal provenance = %v, want %v", g.Provenance, telegram)
		}
	})

	t.Run("nil writer preserves the existing origin", func(t *testing.T) {
		gs := goal.NewStore(t.TempDir())
		if err := SyncTaskGoalRecordWithOrigin(gs, edited, true, dod, true, nil, nil); err != nil {
			t.Fatalf("create the paired goal: %v", err)
		}
		g, err := gs.GetByOwner(generated.GoalOwnerKindTask, edited.ID)
		if err != nil {
			t.Fatalf("GetByOwner: %v", err)
		}
		if _, serr := gs.Update(g.GoalID, goal.Write{Mutate: func(cur *goal.Goal) error {
			cur.Provenance = joborigin.Web
			return nil
		}}); serr != nil {
			t.Fatalf("seed goal provenance: %v", serr)
		}
		if perr := SyncTaskGoalRecordWithOrigin(gs, edited, false, dod, true, nil, nil); perr != nil {
			t.Fatalf("SyncTaskGoalRecord (person): %v", perr)
		}
		got, err := gs.Get(g.GoalID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if want := joborigin.Web; got.Provenance != want {
			t.Fatalf("goal provenance after a person's edit = %v, want unchanged %v", got.Provenance, want)
		}
	})
}
