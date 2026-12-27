// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-051 "Who" row and S-051.7 / S-051.4 /
// S-051.5, agent-tool half (S-051 without typing).
//
// Oracle: docs/internal/specs/browser-agent-parity-spec.md —
//
//	"Who: ... create_task and update_task have no such option and refuse
//	 it by name."
//	S-051.7: "an agent calls create_task and update_task with
//	         approved_login_references and a new title (two) → Refused,
//	         naming the option; no new task; title and approval unchanged."
//	Lifecycle: "Ordinary edit by a person or an agent ... Stays"; "The
//	           task really gets another agent ... All gone".
//
// The tools are real, the task store they write is real. The option name is
// the contract's (`approved_login_references`); the refusal wording is the
// developer's to choose — the tests pin only that it names the option.
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// parityS051PermissiveDeny wires the delegation gate off, as every
// task-tool test in this package does — the delegation gate is not this
// scenario's subject (see TestTaskUpdateTool_NilDenyChecker_FailsClosed for
// the unwired fail-closed case).
func parityS051PermissiveDeny() func(context.Context, string) *DelegationDenial {
	return func(context.Context, string) *DelegationDenial { return nil }
}

// parityS051SeedApproval writes an approval into the stored task file the
// way the lifecycle rows assume it is stored (one entry per approved login,
// naming exactly that stored version, with its site). The stored JSON keys
// mirror the wire names the contract fixes (approved_logins, reference,
// site, label, approved_at) — "valid" is deliberately absent: the spec works
// it out on READ (store readable → true, unreadable → false) and never
// stores it, so a seed that wrote it would be seeding a field the store
// must not carry.
func parityS051SeedApproval(t *testing.T, store *task.Store, id, reference, site, label, approvedAt string) {
	t.Helper()
	path := filepath.Join(store.Dir(), id+".json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "seed: the task file must exist (seedTask ran first)")
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	doc["approved_logins"] = []map[string]any{{
		"reference":   reference,
		"site":        site,
		"label":       label,
		"approved_at": approvedAt,
	}}
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, out, 0o600))
}

// parityS051StoredApprovals reads the approvals back out of the stored task
// file — the store, not any wire shape, is the lifecycle oracle.
func parityS051StoredApprovals(t *testing.T, store *task.Store, id string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(store.Dir(), id+".json"))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	approvals, _ := doc["approved_logins"].([]any)
	out := make([]map[string]any, 0, len(approvals))
	for _, a := range approvals {
		m, ok := a.(map[string]any)
		require.True(t, ok, "approval entry must be an object")
		out = append(out, m)
	}
	return out
}

// TestParity_S051_7_AgentToolsRefuseApprovedLoginReferencesByName: the
// agent's two task tools have no such option and refuse it by name; a
// refused create creates no task; a refused update leaves the title as it
// was. The calls go through ToolRegistry.Execute like a real call — the
// registry's generic schema validation (pkg/tools/registry.go →
// validateToolArgs) refuses an option the tool does not declare, naming it.
//
// KEPT, NOT NEW: on the old code the registry already refuses the unknown
// option this way, so this test is green before the feature lands. Its
// purpose is to pin the refusal path (named option, nothing saved) against
// the implementation that adds the field to the tools' declared schemas —
// once approved_login_references is a declared argument, the generic check
// no longer fires and the tool's own named refusal must take over.
func TestParity_S051_7_AgentToolsRefuseApprovedLoginReferencesByName(t *testing.T) {
	t.Parallel()
	store := task.New(t.TempDir())

	reg := NewToolRegistry()
	create := NewTaskCreateTool(store)
	create.SetDelegationDenyChecker(parityS051PermissiveDeny())
	reg.Register(create)
	update := NewTaskUpdateTool(store)
	update.SetDelegationDenyChecker(parityS051PermissiveDeny())
	reg.Register(update)

	// create_task with the option: refused by name, no new task.
	ctx := WithWorkspaceID(WithAgentID(context.Background(), "agent-a"), "ws-s051-7")
	res := reg.Execute(ctx, "create_task", map[string]any{
		"title":                     "weekly invoice",
		"prompt":                    "fetch the invoice",
		"agent_id":                  "agent-a",
		"criteria":                  validCriteriaArg(),
		"dod":                       validDoDArg(),
		"approved_login_references": []any{"shop login v1"},
	})
	require.NotNil(t, res, "create_task must return a result")
	assert.True(t, res.IsError,
		"create_task must refuse approved_login_references (FR-051: agents have no such option); got success: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "approved_login_references",
		"the refusal must name the option (S-051.7), got: %s", res.ForLLM)
	tasks, err := store.List(task.Filter{WorkspaceID: "ws-s051-7"})
	require.NoError(t, err)
	assert.Empty(t, tasks,
		"a refused POST/tool call creates no task (FR-051); the store holds: %d", len(tasks))

	// update_task with the option: refused by name, title unchanged.
	tk := seedTask(t, store, "agent-a", "agent-a", "ws-s051-7")
	res2 := reg.Execute(WithAgentID(ctx, "agent-a"), "update_task", map[string]any{
		"task_id":                   tk.ID,
		"title":                     "renamed by the agent",
		"approved_login_references": []any{"shop login v1"},
	})
	require.NotNil(t, res2, "update_task must return a result")
	assert.True(t, res2.IsError,
		"update_task must refuse approved_login_references (FR-051); got success: %s", res2.ForLLM)
	assert.Contains(t, res2.ForLLM, "approved_login_references",
		"the refusal must name the option (S-051.7), got: %s", res2.ForLLM)
	got, err := store.Get(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, "test task", got.Title,
		"a refused request changes nothing, not even the other fields in it (FR-051)")
}

// TestParity_S051_4_AgentTitleEditKeepsTheApproval: an agent's ordinary
// title edit by update_task keeps the person's approval — same reference,
// same approved_at (lifecycle row "Ordinary edit by a person or an agent ...
// Stays"; S-051.4's update_task leg).
//
// Fails today because the store keeps no approvals at all: the seeded entry
// does not survive the tool's read-modify-write of the task file.
func TestParity_S051_4_AgentTitleEditKeepsTheApproval(t *testing.T) {
	t.Parallel()
	store := task.New(t.TempDir())
	tk := seedTask(t, store, "agent-a", "agent-a", "ws-s051-4")
	parityS051SeedApproval(t, store, tk.ID, "shop login v3", "https://shop.example", "Main account", "2026-12-25T09:00:00Z")

	update := NewTaskUpdateTool(store)
	update.SetDelegationDenyChecker(parityS051PermissiveDeny())
	res := update.Execute(WithAgentID(context.Background(), "agent-a"), map[string]any{
		"task_id": tk.ID,
		"title":   "renamed by the agent",
	})
	require.NotNil(t, res)
	require.False(t, res.IsError, "an ordinary title edit must succeed; got: %s", res.ForLLM)

	kept := parityS051StoredApprovals(t, store, tk.ID)
	require.Len(t, kept, 1,
		"BLOCKED: the stored task keeps no approved_login approvals across an edit — required by FR-051 (ordinary edit keeps the approval)")
	assert.Equal(t, "shop login v3", kept[0]["reference"],
		"the approval names exactly that stored version (FR-051)")
	assert.Equal(t, "2026-12-25T09:00:00Z", kept[0]["approved_at"],
		"the approval keeps its old date on an ordinary edit (lifecycle)")
	// "valid" is asserted nowhere here on purpose: the spec works it out on
	// READ, it is never stored, so the stored file must not carry it.
	// The read-path valid (true when the store is readable) is S051_17's
	// and the wire tests' subject.
}

// TestParity_S051_5_AgentChangeByToolClearsTheApprovals: update_task that
// really gives the task another agent clears all approvals; they do not
// come back when the first agent is set again (S-051.5's update_task leg).
//
// Fails today for the same storage reason as S-051.4 above.
func TestParity_S051_5_AgentChangeByToolClearsTheApprovals(t *testing.T) {
	t.Parallel()
	store := task.New(t.TempDir())
	tk := seedTask(t, store, "agent-a", "agent-a", "ws-s051-5")
	parityS051SeedApproval(t, store, tk.ID, "shop login v3", "https://shop.example", "Main account", "2026-12-25T09:00:00Z")

	// Precondition: the seeded approval must be IN the store before the
	// change — otherwise "clears" holds trivially (the seed never survived)
	// and the test would green for the wrong reason.
	before := parityS051StoredApprovals(t, store, tk.ID)
	require.Len(t, before, 1,
		"BLOCKED: the task store keeps no approved_login approvals — required by FR-051 (lifecycle table)")

	update := NewTaskUpdateTool(store)
	update.SetDelegationDenyChecker(parityS051PermissiveDeny())
	res := update.Execute(WithAgentID(context.Background(), "agent-a"), map[string]any{
		"task_id":  tk.ID,
		"agent_id": "agent-b",
	})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the agent change itself must succeed; got: %s", res.ForLLM)

	after := parityS051StoredApprovals(t, store, tk.ID)
	assert.Empty(t, after,
		"the task really gets another agent → all approvals gone (FR-051 lifecycle); kept: %v", after)
}
