// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/plan"
)

// The last instruction writer replaces the saved origin (one-origin rule 4).
func TestUpdatePlan_RecordsTheWritingTurnsOrigin(t *testing.T) {
	rows := []struct {
		name   string
		args   map[string]any
		writer *joborigin.Value
		want   joborigin.Value
	}{
		{"objective from a Telegram turn", map[string]any{"objective": "new objective"}, ptrProvenance(joborigin.Connector("telegram")), joborigin.Connector("telegram")},
		{"title from a Telegram turn", map[string]any{"title": "new title"}, ptrProvenance(joborigin.Connector("telegram")), joborigin.Connector("telegram")},
		{"description from a web turn keeps web", map[string]any{"description": "new description"}, ptrProvenance(joborigin.Web), joborigin.Web},
		{"objective from a turn with a damaged saved origin", map[string]any{"objective": "new objective"}, ptrProvenance(joborigin.Damaged), joborigin.Damaged},
		{"objective from a context with no turn origin", map[string]any{"objective": "new objective"}, nil, ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			store := plan.New(filepath.Join(t.TempDir(), "plans"))
			p := &plan.Plan{Title: "S-111 plan", WorkspaceID: "ws-1", OwnerAgentID: "dev", Provenance: joborigin.Web}
			if err := store.Create(p); err != nil {
				t.Fatalf("Create: %v", err)
			}
			ctx := WithAgentID(context.Background(), "dev")
			if row.writer != nil {
				origin := NewTurnOrigin()
				origin.SetProgramOrigin(*row.writer)
				ctx = WithTurnOrigin(ctx, origin)
			}
			args := map[string]any{"plan_id": p.ID}
			for k, v := range row.args {
				args[k] = v
			}
			res := NewPlanUpdateTool(store).Execute(ctx, args)
			if res.IsError {
				t.Fatalf("update_plan failed: %s", res.ForLLM)
			}
			got, err := store.Get(p.ID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.Provenance != row.want {
				t.Fatalf("plan provenance after update_plan = %v, want %v", got.Provenance, row.want)
			}
		})
	}
}

func ptrProvenance(p joborigin.Value) *joborigin.Value { return &p }
