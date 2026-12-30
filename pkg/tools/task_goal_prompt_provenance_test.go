// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// The last instruction writer replaces the saved origin (one-origin rule 4).
func TestSyncTaskGoalPrompt_RecordsTheTaskWritesOrigin(t *testing.T) {
	telegram := joborigin.Connector("telegram")
	damaged := joborigin.Damaged
	rows := []struct {
		name   string
		origin *joborigin.Value
		want   joborigin.Value
	}{
		{"agent edit from a Telegram turn joins", &telegram, joborigin.Connector("telegram")},
		{"agent edit from a turn with a damaged saved origin records the damaged origin", &damaged, joborigin.Damaged},
		{"nil writer preserves the existing origin", nil, joborigin.Web},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			gs := goal.NewStore(t.TempDir())
			criterion := task.AcceptanceCriterion{
				Kind: task.KindProse, Judgment: task.JudgmentBoolean, Text: "the report exists",
				Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "s111"}, Status: task.CritPending,
			}
			g, err := goal.New(generated.GoalOwnerKindTask, "task-s111", generated.GoalSourceTaskExplicit,
				"old prompt", "", []task.AcceptanceCriterion{criterion}, []task.AcceptanceCriterion{criterion}, 20, time.Now().UTC())
			if err != nil {
				t.Fatalf("goal.New: %v", err)
			}
			g.Provenance = joborigin.Web
			if cerr := gs.Create(g); cerr != nil {
				t.Fatalf("Create: %v", cerr)
			}
			edited := &task.Task{ID: "task-s111", Title: "S-111 task", Prompt: "new prompt from the edit"}
			if serr := SyncTaskGoalPrompt(gs, edited, row.origin); serr != nil {
				t.Fatalf("SyncTaskGoalPrompt: %v", serr)
			}
			got, err := gs.Get(g.GoalID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.Prompt != "new prompt from the edit" {
				t.Fatalf("instrument: the goal prompt was not synchronised (%q)", got.Prompt)
			}
			if got.Provenance != row.want {
				t.Fatalf("goal provenance after the prompt sync = %v, want %v", got.Provenance, row.want)
			}
		})
	}
}
