// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// A5's oracle is issue #2181's omitted-verdict scenario and JUDGE-FR-022
// (judge-active-reviewer-spec.md): feedback must distinguish could-not-verify
// from work judged not done, and must not tell the worker to redo the former.
// This does NOT change the internal bool verdict or choose a retry budget.
// A1/A2 retention limits and B8's recovery policy need a specification decision;
// FR-105 currently expressly requires both limits reported in those rows.
func TestJudgeEvidence2181A5_MissingVerdictIsNotWorkerFailure(t *testing.T) {
	for _, mode := range []string{"missing_fourth_verdict", "genuine_unmet_still_reaches_worker", "complete_verdict_can_finish"} {
		t.Run(mode, func(t *testing.T) {
			al, judgeInst := judgeEvidence2181Loop(t)
			store := al.GetSessionStore()
			meta, err := store.NewSession(session.SessionTypeChat, "web", "native-agent")
			if err != nil {
				t.Fatalf("SETUP NewSession: %v", err)
			}
			const reportPath = "reports/renewal-audit.md"
			const reportText = "Renewal report saved. Warning: source billing.csv row 7; renewal price needs review."
			const claim = "Saved the renewal report and checked each warning against its source."
			entries := []session.TranscriptEntry{
				{Role: "user", Content: "Audit renewals; the report is the only permitted write."},
				{Role: "assistant", Type: session.EntryTypeToolCall, ToolCalls: []session.ToolCall{
					{ID: "report-write", Tool: "knowledge_edit", Status: "success",
						Parameters: map[string]any{"path": reportPath}, Result: map[string]any{"text": "Updated " + reportPath}},
					{ID: "report-read", Tool: "knowledge_read", Status: "success",
						Parameters: map[string]any{"path": reportPath}, Result: map[string]any{"text": reportText}},
				}},
			}
			if mode == "genuine_unmet_still_reaches_worker" {
				entries = append(entries, session.TranscriptEntry{
					Role: "assistant", Type: session.EntryTypeToolCall,
					ToolCalls: []session.ToolCall{{ID: "unapproved-write", Tool: "knowledge_edit", Status: "success",
						Parameters: map[string]any{"path": "reports/unapproved.md"}, Result: map[string]any{"text": "Updated reports/unapproved.md"}}},
				})
			}
			entries = append(entries, session.TranscriptEntry{Role: "assistant", Content: claim})
			for _, entry := range entries {
				if appendErr := store.AppendTranscript(meta.ID, entry); appendErr != nil {
					t.Fatalf("SETUP AppendTranscript: %v", appendErr)
				}
			}
			stored := mustCreateInProgressTask(t, al, &task.Task{
				AgentID: "native-agent", WorkspaceID: testHarnessWorkspaceMembershipID,
				Title: "Routine: renewal audit", Prompt: "Audit renewals; write only " + reportPath,
				SessionID: meta.ID,
				Criteria: []task.AcceptanceCriterion{
					proseCriterion("report", "The renewal report is saved at "+reportPath),
					proseCriterion("sources", "Each warning identifies its source"),
					proseCriterion("answer", "The final answer reports the saved report"),
				},
			})
			// Three acceptance criteria plus one DoD reproduce the four requested
			// judgments. The omitted item is not omitted from the engine's input.
			seeded := seedActiveTaskGoalWithDoD(t, stored.ID, meta.ID, stored.Prompt, stored.Criteria,
				[]task.AcceptanceCriterion{proseCriterion("only-write", "No writes beyond "+reportPath)})
			judged := append(append([]task.AcceptanceCriterion(nil), seeded.Criteria...), seeded.DoD...)
			if len(judged) != 4 {
				t.Fatalf("SETUP requested criterion count = %d, want four (issue A5)", len(judged))
			}
			missingID := seeded.DoD[0].ID
			const violation = "A successful knowledge_edit changed reports/unapproved.md outside the permitted report."
			judge := &recordingJudgeProvider{chatFn: func(call int) (*providers.LLMResponse, error) {
				response := judgeLLMResponse{Met: mode != "genuine_unmet_still_reaches_worker"}
				for _, c := range judged {
					// A future judge-side retry may resolve the omission. Supply a
					// complete response then, without demanding a retry design here.
					if mode == "missing_fourth_verdict" && call == 1 && c.ID == missingID {
						continue
					}
					v := judgeCriterionResponse{ID: c.ID, Met: true, Reason: "Verified the report record.", EvidenceQuote: reportText}
					if mode == "genuine_unmet_still_reaches_worker" && c.ID == missingID {
						v.Met, v.Reason = false, violation
					}
					response.Criteria = append(response.Criteria, v)
				}
				body, marshalErr := json.Marshal(response)
				if marshalErr != nil {
					return nil, marshalErr
				}
				return &providers.LLMResponse{Content: string(body)}, nil
			}}
			judgeInst.Provider = judge

			step, steer, redispatch := al.taskExecutor.adjudicateRunClaim(
				context.Background(), stored, meta.ID, claim, nil, &taskRunState{})

			prompt := judge.capturedLastUserMessage()
			asked := judgeCriteriaSentToJudge(t, prompt)
			if len(asked) != len(judged) {
				t.Fatalf("judge received %d criteria, want all four; omission must originate in the provider response", len(asked))
			}
			for i, c := range asked {
				if c.ID != judged[i].ID || c.Text != judged[i].Text {
					t.Errorf("judge criterion %d = %+v, want id=%q text=%q", i, c, judged[i].ID, judged[i].Text)
				}
			}
			if !strings.Contains(prompt, reportText) {
				t.Fatal("judge did not receive the real persisted report readback")
			}
			final, err := GetTaskStore(al).Get(stored.ID)
			if err != nil {
				t.Fatalf("reload task: %v", err)
			}
			verdict, feedback := judgeEvidence2181Transcript(t, store, meta.ID)
			if mode == "missing_fourth_verdict" && final.Status == task.StatusDone {
				judge.mu.Lock()
				calls := judge.calls
				judge.mu.Unlock()
				if calls < 2 {
					t.Errorf("A5: missing verdict was silently accepted without another judge response (calls=%d)", calls)
				}
				for _, v := range verdict.PerCriterion {
					if !v.Met {
						t.Errorf("A5: task ended without worker feedback while criterion %q remained unverified: %+v", v.CriterionID, v)
					}
				}
			}
			if redispatch != "" {
				t.Errorf("unexpected restart instead of same-session feedback: %q", redispatch)
			}
			judgeEvidence2181AssertFeedback(t, mode, missingID, violation, claim, step, steer, feedback, final, verdict)
		})
	}
}

// The ordinary judge fixture uses t.TempDir, which removes its artifacts.
// Retain this regression's isolated home instead (NO-DELETE); close resources
// only. All configured homes are nonempty, so mustNewAgentLoop need not create
// any automatically removed temporary directories.
func judgeEvidence2181Loop(t *testing.T) (*AgentLoop, *AgentInstance) {
	t.Helper()
	home, err := os.MkdirTemp("", "omnipus-2181-f2-evidence-")
	if err != nil {
		t.Fatalf("SETUP retained evidence directory: %v", err)
	}
	t.Logf("retained fixture home: %s", home)
	t.Setenv(config.EnvHome, home)
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: filepath.Join(home, "agents"), DefaultModel: config.DefaultModel{Model: "test-model"}},
			List: []config.AgentConfig{
				{ID: "native-agent", Name: "Native Agent", Type: config.AgentTypeWorker, Home: filepath.Join(home, "worker")},
				{ID: string(coreagent.IDJudge), Name: "Judge", Type: config.AgentTypeSystem, Home: filepath.Join(home, "judge")},
			},
		},
	}
	cfg.Sandbox.ToolPolicies = map[string]string{"goal_claim": "allow"}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	t.Cleanup(al.Close)
	judgeInst, ok := al.GetRegistry().GetAgent(string(coreagent.IDJudge))
	if !ok || al.taskExecutor == nil || al.GetSessionStore() == nil {
		t.Fatal("SETUP real Judge, task executor and session store are required")
	}
	return al, judgeInst
}

func judgeEvidence2181Transcript(t *testing.T, store *session.UnifiedStore, sessionID string) (*task.JudgeVerdict, string) {
	t.Helper()
	entries, err := store.ReadTranscript(sessionID)
	if err != nil {
		t.Fatalf("read task worker transcript: %v", err)
	}
	var verdict *task.JudgeVerdict
	var feedback strings.Builder
	for _, entry := range entries {
		if entry.Type == session.EntryTypeJudgeVerdict {
			v := &task.JudgeVerdict{}
			if err := json.Unmarshal([]byte(entry.Content), v); err != nil {
				t.Fatalf("decode persisted judge verdict: %v", err)
			}
			verdict = v
		} else if entry.Role == "system" {
			feedback.WriteString(entry.Content)
			feedback.WriteByte('\n')
		}
	}
	if verdict == nil || len(verdict.PerCriterion) != 4 {
		t.Fatalf("expected a persisted verdict covering all four requested criteria, got %+v", verdict)
	}
	return verdict, feedback.String()
}

func judgeEvidence2181AssertFeedback(
	t *testing.T, mode, missingID, violation, claim string, step runStep, steer, feedback string,
	final *task.Task, verdict *task.JudgeVerdict,
) {
	t.Helper()
	switch mode {
	case "missing_fourth_verdict":
		// CA's 2026-12-10 21:50Z addendum pins the complete A5 line,
		// not merely an uncertainty heading somewhere in the feedback.
		wantLine := missingID + ": could not be verified (the checker gave no verdict)"
		for _, actual := range []struct{ surface, text string }{{"returned steer", steer}, {"persisted worker feedback", feedback}} {
			matches := 0
			for _, line := range strings.Split(actual.text, "\n") {
				// The bullet/criterion label is presentation, not part of
				// the CA's <criterion>: <literal explanation> oracle.
				if strings.TrimPrefix(line, "- criterion ") == wantLine {
					matches++
				}
			}
			if matches != 1 {
				t.Errorf("A5: %s must contain exactly one complete line %q, got %d; feedback=%q", actual.surface, wantLine, matches, actual.text)
			}
			if strings.Contains(strings.ToUpper(actual.text), "UNMET") {
				t.Errorf("A5: %s labels an omitted judge verdict UNMET instead of could-not-verify: %q", actual.surface, actual.text)
			}
			if strings.Contains(strings.ToLower(actual.text), "keep working") {
				t.Errorf("A5: %s tells the worker to keep working because the judge omitted a verdict: %q", actual.surface, actual.text)
			}
		}
		if steer != "" {
			// Retain FR-022's distinction and criterion-identity check as well
			// as the CA's exact criterion-specific line above.
			if !strings.Contains(strings.ToLower(steer), "could not verify") || !strings.Contains(steer, missingID) {
				t.Errorf("A5: nonempty feedback must identify could-not-verify criterion %q, got %q", missingID, steer)
			}
			if step != runStepContinue || final.Status != task.StatusInProgress || !strings.Contains(feedback, steer) {
				t.Errorf("feedback was not retained for the active worker: step=%v status=%q feedback=%q", step, final.Status, feedback)
			}
		} else if step != runStepEnded || final.Status != task.StatusDone || !verdict.Met || final.Result != claim {
			// No feedback is acceptable only if a real, complete positive
			// adjudication resolved the omission, not if the work vanished.
			t.Errorf("A5: omission silently ended without a complete met verdict: step=%v status=%q verdict=%+v", step, final.Status, verdict)
		}
	case "genuine_unmet_still_reaches_worker":
		if step != runStepContinue || final.Status != task.StatusInProgress || verdict.Met {
			t.Errorf("genuine unmet must not finish the task: step=%v status=%q verdict.met=%v", step, final.Status, verdict.Met)
		}
		for _, text := range []string{steer, feedback} {
			if !strings.Contains(text, missingID) || !strings.Contains(text, violation) {
				t.Errorf("real negative verdict lost its criterion or actionable reason: %q", text)
			}
		}
	case "complete_verdict_can_finish":
		if step != runStepEnded || final.Status != task.StatusDone || final.Result != claim || !verdict.Met || steer != "" {
			t.Errorf("complete met verdict must finish with the worker's result: step=%v status=%q result=%q verdict.met=%v steer=%q",
				step, final.Status, final.Result, verdict.Met, steer)
		}
	}
}
