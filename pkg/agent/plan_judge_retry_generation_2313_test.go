// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// A Judge retry notice from before Stop must not repaint the readmitted
// execution of the same saved plan (#2313). Capture each round's real input
// at the Judge boundary, then replay the verifier's actual notice callbacks.
func TestPlanJudgeRetryNoticesIgnorePreRestartRound2313(t *testing.T) {
	h := newTestPlanEngine(t)
	al := &AgentLoop{}
	al.SetPlanEngine(h.pe)
	ctx, cancel := context.WithCancel(context.Background())
	const planID = "p-judge-retry-restart"
	mustCreatePlan(t, h.plans, &plan.Plan{
		ID: planID, Title: "Restart during Judge retry", WorkspaceID: "ws", OwnerAgentID: "owner",
		State: plan.StateApproved, SourceChannel: "telegram", SourceChatID: "chat-restart",
		DoD: []task.AcceptanceCriterion{planProseCriterion("done")},
	})
	mustCreateTask(t, h.tasks, &task.Task{
		Title: "member", WorkspaceID: "ws", PlanID: planID, Status: task.StatusDone,
	})

	launched := make(chan JudgeCriteriaInput)
	release := make(chan struct{})
	h.judge.resultFn = func(in JudgeCriteriaInput) JudgeCriteriaResult {
		select {
		case launched <- in:
		case <-ctx.Done():
			return JudgeCriteriaResult{Verdict: &task.JudgeVerdict{Met: true}}
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return JudgeCriteriaResult{Verdict: &task.JudgeVerdict{Met: true}}
	}
	t.Cleanup(func() {
		cancel()
		h.pe.judgeWG.Wait()
	})

	captureRound := func(stage string) JudgeCriteriaInput {
		t.Helper()
		// The channel orders the events; the deadline only bounds a broken fixture.
		select {
		case in := <-launched:
			if in.Scope != task.VerdictScopePlan || in.PlanID != planID {
				t.Fatalf("%s: Judge input scope=%q plan=%q; want scope=%q plan=%q", stage, in.Scope, in.PlanID, task.VerdictScopePlan, planID)
			}
			return in
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: plan Judge did not launch", stage)
			return JudgeCriteriaInput{}
		}
	}
	readPlan := func(stage string) *plan.Plan {
		t.Helper()
		got, err := h.plans.Get(planID)
		if err != nil {
			t.Fatalf("%s: read plan: %v", stage, err)
		}
		return got
	}
	assertPause := func(stage, want string) {
		t.Helper()
		if got := readPlan(stage).PausedReason; got != want {
			t.Errorf("%s: PausedReason = %q, want %q", stage, got, want)
		}
	}

	h.pe.Tick(ctx) // Admit the original execution.
	h.pe.Tick(ctx) // Launch its Judge round.
	old := captureRound("before Stop")
	stopped, err := h.pe.StopPlan(ctx, planID, "tester", "web")
	if err != nil {
		t.Fatalf("StopPlan: %v", err)
	}
	if stopped.State != plan.StateFailed || stopped.FailedReason != plan.FailedReasonStoppedByUser {
		t.Fatalf("after Stop: state=%q reason=%q; want failed/stopped_by_user", stopped.State, stopped.FailedReason)
	}
	if _, err := h.pe.PlayPlan(ctx, planID); err != nil {
		t.Fatalf("PlayPlan: %v", err)
	}
	if got := readPlan("after Play"); got.State != plan.StateApproved {
		t.Fatalf("after Play, before readmission: state=%q, want approved", got.State)
	}
	h.pe.Tick(ctx) // Readmit the same plan while the original Judge is still held.
	if got := readPlan("after readmission"); got.State != plan.StateRunning || got.PausedReason != "" {
		t.Fatalf("after readmission: state=%q PausedReason=%q; want running with no pause", got.State, got.PausedReason)
	}
	const firstWaitAttempt = 0
	al.noteGoalJudgeRetryWait(old, firstWaitAttempt, "old round timeout")
	assertPause("old wait after readmission must not set a pause", "")

	// Drain the old round before a second round can claim the plan's Judge lane.
	// Cleanup of the old round is not the event under test: the old notice is
	// delivered again by replaying its captured input after the new wait starts.
	close(release)
	h.pe.judgeWG.Wait()
	// Hold the second round independently so it cannot clear its own pause.
	release = make(chan struct{})
	h.pe.Tick(ctx)
	current := captureRound("after readmission")
	const currentCause = "current round timeout"
	const currentPause = "judge temporarily unavailable: current round timeout; retrying in 1m0s"
	al.noteGoalJudgeRetryWait(current, firstWaitAttempt, currentCause)
	if got := readPlan("current wait").PausedReason; got != currentPause {
		t.Fatalf("current wait must set its pause: PausedReason = %q, want %q", got, currentPause)
	}
	// The first retry starts after the first failed attempt (zero-based).
	const firstRetryAttempt = 1
	al.noteGoalJudgeRetrying(old, firstRetryAttempt)
	assertPause("old retry start must not clear the current pause", currentPause)

	// Repaint before testing the current clear so a stale clear on the broken
	// base cannot make this second positive control pass vacuously.
	al.noteGoalJudgeRetryWait(current, firstWaitAttempt, currentCause)
	if got := readPlan("current wait repainted").PausedReason; got != currentPause {
		t.Fatalf("repaint current pause: PausedReason = %q, want %q", got, currentPause)
	}
	al.noteGoalJudgeRetrying(current, firstRetryAttempt)
	assertPause("current retry start must clear its pause", "")
}
