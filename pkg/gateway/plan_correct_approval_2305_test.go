package gateway

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Order 53 rows 1–3 and #2305 §3: a newly created member preserves the
// replaced member's checked box or inherits it from the calling task run.
func TestPlanCorrect2305Approval_PersistsNewMemberPreference(t *testing.T) {
	for _, row := range []struct {
		name, verb            string
		oldOn, callerOn, want bool
	}{
		{"checked_member_replaced", "supersede", true, false, true},
		{"unchecked_member_replaced_outside_task", "supersede", false, false, false},
		{"checked_calling_task_replaces_unchecked_member", "supersede", false, true, true},
		{"checked_calling_task_adds_member", "append", false, true, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newPlanCorrectApproval2305Harness(t, l11263Script(l11263Claim()))
			member := correctPlanApproval2305(t, h, row.verb, row.oldOn, row.callerOn)
			require.Equal(t, row.want, member.AskBeforeApprovalSteps,
				"Order 53: the new member's approval box must have the expected value after reopening disk storage")
		})
	}
}

// Order 53 row 4: saving the box is not enough. The actual replacement must
// hold its Ask step until a person answers, even with system Auto on.
func TestPlanCorrect2305Approval_ReplacementWaitsForPerson(t *testing.T) {
	write := l11263Write()
	worker := l11263Script(write, l11263Claim())
	h := newPlanCorrectApproval2305Harness(t, worker)
	cfg := h.api.agentLoop.GetConfig()
	require.True(t, cfg.Sandbox.AutoApprove, "system Auto must be on")
	require.Equal(t, "ask", cfg.Sandbox.ToolPolicies[write.Name], "the probe is subject to Ask")
	probe := filepath.Join(h.workDir, l11263File)
	require.NoFileExists(t, probe, "fixture must not contain the probe before dispatch")

	member := correctPlanApproval2305(t, h, "supersede", true, false)
	run := h.awaitTaskRunSession(t, member.ID)
	entry := placementEntry(t, h, worker, write.ID, write.Name, run)
	h.requireApprovalFrameTargets(t, entry, run, "the replacement must ask in its own run chat")
	h.requireActiveTaskCard2305(t, member.ID)
	_, answered := worker.result(write.ID)
	require.False(t, answered, "the replacement has not received a tool result before the person's answer")
	require.NoFileExists(t, probe, "the replacement has not run the Ask step before the person's answer")
	require.True(t, member.AskBeforeApprovalSteps, "the replacement's box is also present in reopened storage")

	h.answerApproval(t, entry, ApprovalActionApprove)
	h.requireWrittenTaskProbe2305(t, worker, entry)
	finished := h.awaitTaskAnswered(t, member.ID)
	require.Equal(t, run, finished.SessionID, "approval resumes this same replacement run")
}

func newPlanCorrectApproval2305Harness(t *testing.T, worker *l11263Provider) *l11263Harness {
	t.Helper()
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
			ID: tools.PlanSupervisorAgentID, Name: "Plan Supervisor", Type: config.AgentTypeSystem,
		})
	})
	intents, err := plan.NewIntentLog(filepath.Join(h.api.homePath, "plan_intents"))
	require.NoError(t, err)
	h.pe.SetIntentLog(intents)
	return h
}

// correctPlanApproval2305 executes the production-wired tool as the legitimate
// Plan Supervisor. A checked caller supplies the same context input as the
// task-turn executor; its setting comes from the actual store, not the context.
func correctPlanApproval2305(t *testing.T, h *l11263Harness, verb string, oldOn, callerOn bool) task.Task {
	t.Helper()
	const criterion = "The approval probe is complete."
	criteria := []task.AcceptanceCriterion{{
		Kind: task.KindProse, Judgment: task.JudgmentBoolean, Text: criterion,
		Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "fixture-person"},
	}}
	p := &plan.Plan{
		Title: "Approval correction", WorkspaceID: testHarnessWorkspaceMembershipID,
		OwnerAgentID: l11263Agent, State: plan.StateRunning, PlanPhase: plan.PhaseAwaitingSupervision,
		DoD: criteria,
	}
	require.NoError(t, h.api.planStore.Create(p))
	old := &task.Task{
		Title: "Earlier work", PlanID: p.ID, WorkspaceID: p.WorkspaceID,
		AgentID: l11263Agent, Action: task.ActionLLM, Status: task.StatusDone,
		Criteria: criteria, AskBeforeApprovalSteps: oldOn,
	}
	require.NoError(t, h.api.taskStore.Create(old))
	args := map[string]any{
		"plan_id": p.ID, "verb": verb,
		"falsified_assumption": "The first member was sufficient.",
		"tail_members": []any{map[string]any{
			"title": "Corrected work", "criteria": []any{map[string]any{"kind": "prose", "text": criterion}},
		}},
	}
	if verb == "supersede" {
		args["superseded_member_id"] = old.ID
	}
	ctx := tools.WithAgentID(context.Background(), tools.PlanSupervisorAgentID)
	if callerOn {
		caller := &task.Task{
			Title: "Calling task", WorkspaceID: p.WorkspaceID, AgentID: l11263Agent,
			Action: task.ActionLLM, Status: task.StatusInProgress, Criteria: criteria, AskBeforeApprovalSteps: true,
		}
		require.NoError(t, h.api.taskStore.Create(caller))
		ctx = tools.WithRunningTaskID(ctx, caller.ID)
	}
	supervisor, ok := h.api.agentLoop.GetRegistry().GetAgent(tools.PlanSupervisorAgentID)
	require.True(t, ok, "fixture must contain the real correction role")
	_, ok = supervisor.Tools.Get("plan_correct")
	if !ok {
		t.Fatal("BLOCKED: plan_correct not implemented on the Plan Supervisor — required by Order 53 / #2305 §3")
	}
	result := supervisor.Tools.Execute(ctx, "plan_correct", args)
	require.NotNil(t, result)
	require.False(t, result.IsError, "the legitimate correction must succeed before checking inheritance: %s", result.ForLLM)

	reopened := task.New(h.api.taskStore.Dir())
	members, err := reopened.List(task.Filter{PlanID: p.ID})
	require.NoError(t, err)
	require.Len(t, members, 2, "the correction must create exactly one new plan member")
	savedOld, err := reopened.Get(old.ID)
	require.NoError(t, err)
	require.Equal(t, oldOn, savedOld.AskBeforeApprovalSteps, "the earlier member's box must not be rewritten")
	for _, member := range members {
		if member.ID != old.ID {
			require.Equal(t, "Corrected work", member.Title)
			require.Equal(t, l11263Agent, member.AgentID)
			return member
		}
	}
	t.Fatal("the reopened plan has no newly created member")
	return task.Task{}
}
