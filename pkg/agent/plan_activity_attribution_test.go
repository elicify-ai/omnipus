// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// #2313/#2093: approval from a different person chat attributes the run to
// that chat without moving the plan's origin. Only the model is scripted;
// the loop admits both human turns and executes the registered plan tools.
func TestExecutePlanPersistsStartingChatWithoutChangingOrigin(t *testing.T) {
	const wsID = testHarnessWorkspaceMembershipID
	chatA := newGRHarness(t, grHarnessOptions{
		extraPolicies: map[string]string{"create_plan": "allow", "execute_plan": "allow"},
	})
	chatB := grOtherActor(t, chatA)
	require.NotEqual(t, chatA.id, chatB.id)

	al := chatA.al
	plansDir := filepath.Join(config.OmnipusHomeDir(), "plans")
	plans := plan.New(plansDir)
	al.SetPlanStore(plans)
	executor := GetTaskExecutor(al)
	executor.SetPlanStore(plans)
	// Wire the real engine for the person-chat ownership check, but do not
	// start its scheduler: this assertion is about approval, not admission.
	previousVerifierRegistry := currentVerifierSessionRegistry()
	t.Cleanup(func() { SetVerifierSessionRegistry(previousVerifierRegistry) })
	al.SetPlanEngine(NewPlanEngine(al, plans, al.taskStore, executor))

	grActionRound(t, chatA, chatA.humanInput(t, "Create a plan to check the workspace."), "create_plan", map[string]any{
		"title":          "Check the workspace",
		"owner_agent_id": testDefaultAgentID,
		"workspace_id":   wsID,
		"dod":            []any{map[string]any{"kind": "prose", "text": "The report identifies what was checked."}},
		"rationale":      "A single member can perform the check and write the report.",
	}, true)
	require.Equal(t, chatA.id, al.initiatorPersonChat(chatA.id), "chat A must resolve as a person chat")
	drafts, err := plans.List(plan.Filter{WorkspaceID: wsID})
	require.NoError(t, err)
	require.Len(t, drafts, 1)
	p := drafts[0]
	require.Equal(t, plan.StateDraft, p.State)
	require.Equal(t, chatA.id, p.OriginSessionID, "creation must record chat A as the plan origin")
	mustCreateTask(t, al.taskStore, &task.Task{
		Title: "Check the workspace", WorkspaceID: wsID, PlanID: p.ID,
		AgentID: testDefaultAgentID, Status: task.StatusNext,
		Criteria: recordedGoalCriteria("The member produces a workspace report."),
	})

	// An ordinary human turn writes B's lifecycle via normal admission.
	// Check the same fail-closed resolver the attribution path can use.
	chatB.completedRoot(t)
	require.Equal(t, chatB.id, al.initiatorPersonChat(chatB.id), "chat B must resolve as a person chat before approval")
	grActionRound(t, chatB, chatB.humanInput(t, "Execute the workspace check plan."), "execute_plan", map[string]any{"plan_id": p.ID}, true)

	data, err := os.ReadFile(filepath.Join(plansDir, p.ID+".json"))
	require.NoError(t, err)
	// Read the persisted key directly, without requiring a future Go field.
	var saved map[string]any
	require.NoError(t, json.Unmarshal(data, &saved))
	require.Equal(t, string(plan.StateApproved), saved["state"], "execute_plan must accept the draft for execution")
	require.Equal(t, chatA.id, saved["origin_session_id"], "approval must preserve the plan's origin in chat A")
	require.Equal(t, chatB.id, saved["starting_chat_session_id"], "approval must persist chat B as the starting chat")
}
