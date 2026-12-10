// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Epic #2181 (delegation control), test 8 of the spec's test plan
// (docs/internal/specs/delegation-control-2181-spec.md §11): B7 —
// execute_plan must not invent a queue.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: the `note` field of execute_plan's JSON result.
//   - Specification source (the only oracle — never the implementation):
//     spec §4 US-5 AS-1..3, §10 BDD outline "execute_plan note", §12
//     FR-013. Expected values per row:
//
//     | row | situation                  | note contains   | note does NOT contain |
//     |-----|----------------------------|-----------------|-----------------------|
//     | 1   | free slots (fresh approval)| "approved"      | "queued behind cap"   |
//     | 2   | engine reports position 2  | "position 2"    | —                     |
//     | 3   | already approved           | "already approved" | "queued behind cap" |
//
//   - Unit boundary: real plan.Store and task.Store (newPlanAndTaskStores),
//     the real PlanExecuteTool with an allowing delegation authorizer and
//     an identified initiator (allowPlanExecution) — the same wiring every
//     plan-tool test uses. No model provider involved: execute_plan
//     returns immediately (the engine promotes asynchronously out of
//     scope).
//   - Row 2 BLOCKED on release: the plan engine has no queue-position
//     reporting at all (no field, no accessor — the BDD row's Given,
//     "the plan engine reports a real queue position", cannot be
//     constructed with today's code), and the spec does not design the
//     mechanism. Per the RED rules the row still exists and fails loudly
//     with BLOCKED rather than being skipped; the mechanism question is
//     listed in the test author's report for the lead and the Chief
//     Architect.
//   - What would break this (mutations, deferred to CHECK per RED scope):
//     the note re-claims a queue without one (rows 1/3 catch it); the
//     already-approved branch starts claiming approval happened now.
//
// RED expectation on release f3b441f5: both "queued behind cap" notes of
// PlanExecuteTool.Execute fire today (the fresh-approval note and the
// already-approved note), so rows 1 and 3 fail on the forbidden substring;
// row 2 fails as BLOCKED.

package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// planNote2181Fixture is a draft plan (agent-authored, with DoD) carrying
// one member task with acceptance criteria — the minimal plan that passes
// execute_plan's DoD gate, member gate and plan-lint (a single member has
// no pairwise overlap or convergence to violate).
type planNote2181Fixture struct {
	planStore *plan.Store
	taskStore *task.Store
	planID    string
}

func newPlanNote2181Draft(t *testing.T) planNote2181Fixture {
	t.Helper()
	planStore, taskStore := newPlanAndTaskStores(t)
	p := &plan.Plan{
		WorkspaceID:  "ws-1",
		Title:        "Note 2181 fixture",
		OwnerAgentID: "jim",
		Owner:        "jim",
		CreatedBy:    "jim",
		DoD: []task.AcceptanceCriterion{
			{Kind: task.KindProse, Text: "the work is done",
				Author: task.CriterionAuthor{Kind: task.AuthorKindAgent, ID: "jim"}},
		},
	}
	if err := planStore.Create(p); err != nil {
		t.Fatalf("SETUP: create draft plan: %v", err)
	}
	member := &task.Task{
		ID: "member-2181", Title: "the only member", WorkspaceID: "ws-1", PlanID: p.ID,
		AgentID: "ava", Status: task.StatusNext,
		Criteria: []task.AcceptanceCriterion{{
			Kind: task.KindProse, Text: "the member is done",
			Author: task.CriterionAuthor{Kind: task.AuthorKindAgent, ID: "jim"},
		}},
	}
	if err := taskStore.Create(member); err != nil {
		t.Fatalf("SETUP: create member task: %v", err)
	}
	return planNote2181Fixture{planStore: planStore, taskStore: taskStore, planID: p.ID}
}

// execute2181 runs the real execute_plan tool once and returns the note.
func (f planNote2181Fixture) execute2181(t *testing.T) string {
	t.Helper()
	tool := NewPlanExecuteTool(f.planStore, f.taskStore)
	allowPlanExecution(tool)
	ctx := WithAgentID(context.Background(), "jim")
	ctx = WithWorkspaceID(ctx, "ws-1")
	res := tool.Execute(ctx, map[string]any{"plan_id": f.planID})
	if res == nil {
		t.Fatal("execute_plan returned nil result")
	}
	if res.IsError {
		t.Fatalf("execute_plan refused (fixture plans pass every gate): %s", res.ForLLM)
	}
	var out struct {
		PlanID string `json:"plan_id"`
		State  string `json:"state"`
		Note   string `json:"note"`
	}
	if err := json.Unmarshal([]byte(res.ForLLM), &out); err != nil {
		t.Fatalf("decode execute_plan result %q: %v", res.ForLLM, err)
	}
	return out.Note
}

// TestExecutePlanNote_NoInventedQueue — spec §11 test 8 (US-5, FR-013).
func TestExecutePlanNote_NoInventedQueue(t *testing.T) {
	t.Run("row 1 free slots: approval note claims no queue", func(t *testing.T) {
		f := newPlanNote2181Draft(t)
		note := f.execute2181(t)
		if !strings.Contains(note, "approved") {
			t.Errorf("note after approving a draft plan = %q, want it to say the plan was approved (US-5 AS-1)", note)
		}
		if strings.Contains(strings.ToLower(note), "queued behind cap") {
			t.Errorf("note after approving a draft plan = %q — it claims \"queued behind cap\" although "+
				"nothing reports a queue; FR-013 / US-5 AS-1 forbid inventing a queue claim the plan engine "+
				"never reported", note)
		}
	})

	t.Run("row 2 real queue position: note names the position", func(t *testing.T) {
		// FR-013: "when it does [report a queue], the note MUST include the
		// position" and US-5 AS-2 / the BDD row "real queue position 2 ->
		// position 2". The precondition does not exist on release: nothing in
		// the plan engine or the tool carries a queue position (no field, no
		// accessor, no wire shape). This row stays a loud BLOCKED until the
		// reporting exists; it must never become a skip.
		t.Fatalf("BLOCKED: the plan engine reports no queue position for execute_plan to name " +
			"(required by spec US-5 AS-2 / FR-013 second clause / BDD outline row \"real queue " +
			"position 2\"); the reporting mechanism must exist before this row can pin the note")
	})

	t.Run("row 3 already approved: note claims no queue", func(t *testing.T) {
		f := newPlanNote2181Draft(t)
		_ = f.execute2181(t) // first call approves the draft
		note := f.execute2181(t)
		if !strings.Contains(strings.ToLower(note), "already approved") {
			t.Errorf("note on re-executing an approved plan = %q, want it to say the plan is already "+
				"approved (US-5 AS-3)", note)
		}
		if strings.Contains(strings.ToLower(note), "queued behind cap") {
			t.Errorf("note on re-executing an approved plan = %q — it claims \"queued behind cap\"; "+
				"FR-013 / US-5 AS-3 forbid a queue claim on the already-approved path", note)
		}
	})
}
