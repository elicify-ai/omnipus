// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Oracle: CA's 2026-12-10 #2181 ruling, A2 and Tests (failing first).
// A successful worker read is not split again by the worker. The Judge
// receives its bounded excerpt, then freshly reads the actual full target.
func TestJudgeEvidence2181A2_CutSectionRequiresFreshFullRead(t *testing.T) {
	var body strings.Builder
	body.WriteString("## Renewal warnings\n")
	var warnings []string
	for i := 1; i <= 7; i++ {
		warning := fmt.Sprintf("Warning %d: source billing.csv row %d; renewal price needs review.", i, i+10)
		warnings = append(warnings, warning)
		body.WriteString(warning + "\n" + strings.Repeat("Supporting account context. ", 28) + "\n")
	}
	const lateAttribution = "Attribution: warning 7 is sourced to billing.csv row 17, supplier Harbor Accounts."
	body.WriteString(lateAttribution + "\n")
	artifact := body.String()
	if len([]rune(artifact)) <= 2048 || len(artifact) >= 64*1024 {
		t.Fatal("SETUP: target must cross the CA-preserved 2,048-rune excerpt bound but fit a full file read")
	}

	got := judgeEvidence2181RunFullArtifact(t, "warnings.md", artifact,
		"All seven renewal warnings identify their source, including warning 7's supplier attribution",
		lateAttribution)
	judgeEvidence2181AssertCutRecoveryInstruction(t, "A2", got.instructions)
	if strings.Contains(got.initialPrompt, lateAttribution) {
		t.Error("A2: late attribution leaked into the bounded excerpt; the fixture would not test recovery")
	}
	for _, warning := range append(warnings, lateAttribution) {
		if !strings.Contains(got.fullRead, warning) {
			t.Errorf("A2: fresh real read_file result omitted full-section evidence %q", warning)
		}
	}
	if !got.verdict.Met || got.status != task.StatusDone || got.steer != "" {
		t.Errorf("A2: attribution present in the full read must yield met without a worker split-read demand; verdict=%+v status=%q steer=%q",
			got.verdict, got.status, got.steer)
	}
}

// Oracle: the same CA ruling, B8. Identical bounded prefixes deliberately
// support opposite final answers. A partial-only missing-section suspicion
// is not a verdict; the real full-file read must settle the difference.
func TestJudgeEvidence2181B8_PartialNegativeRequiresFullArtifact(t *testing.T) {
	const requiredSection = "## Renewal impact\nThe renewal changes increase the annual total by 120 units."
	prefix := "# Renewal audit\n" + strings.Repeat("Source rows were checked against supplier records.\n", 70)
	for _, present := range []bool{true, false} {
		name := "excerpt_only_negative_becomes_met"
		if !present {
			name = "truly_missing_section_stays_unmet"
		}
		t.Run(name, func(t *testing.T) {
			tail := requiredSection
			if !present {
				// Equal byte/rune lengths and identical prefix prevent size or
				// excerpt shape from telling the double which answer to return.
				tail = strings.Repeat("z", len(requiredSection))
			}
			got := judgeEvidence2181RunFullArtifact(t, "renewal-impact.md", prefix+tail,
				"The report includes a Renewal impact section with the annual increase", requiredSection)
			if present {
				judgeEvidence2181AssertCutRecoveryInstruction(t, "B8", got.instructions)
			}
			if strings.Contains(got.initialPrompt, requiredSection) {
				t.Error("B8: initial excerpt must not answer the criterion before the full-artifact read")
			}
			if got.verdict.Met != present || got.verdict.PerCriterion[0].Met != present {
				t.Errorf("B8: full-artifact section present=%v, want met=%v; actual=%+v", present, present, got.verdict)
			}
			if present {
				if got.status != task.StatusDone || got.steer != "" {
					t.Errorf("B8: recovery must replace the partial-view suspicion with met, status=%q steer=%q", got.status, got.steer)
				}
			} else if got.status != task.StatusInProgress || !strings.Contains(got.steer, "UNMET") ||
				!strings.Contains(got.steer, "Renewal impact") || !strings.Contains(got.steer, "missing after the full read") {
				t.Errorf("B8: a truly missing section must remain an actionable UNMET after full read; status=%q steer=%q", got.status, got.steer)
			}
		})
	}
}

type judgeEvidence2181ArtifactResult struct {
	initialPrompt string
	instructions  string
	fullRead      string
	steer         string
	status        task.Status
	verdict       *task.JudgeVerdict
}

// No internal mocks: this calls task claim -> JudgeCriteria -> real verifier
// turn -> real read_file -> real parser -> actual worker feedback. The model
// double can answer only after consuming the actual full-read tool result.
// This verifies the prompt contract and plumbing, not live model reasoning.
func judgeEvidence2181RunFullArtifact(t *testing.T, name, artifact, criterion, requiredText string) judgeEvidence2181ArtifactResult {
	t.Helper()
	al, judgeInst := judgeEvidence2181RecoveryLoop(t)
	workDir := workspace.WorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
	// Use the supported user-repository/no-workspace-diff input class. Without
	// this, a newly added 6 KiB report is ALSO supplied uncut in the cumulative
	// workspace diff, so this would not be a cut-evidence recovery fixture.
	// Only new fixture files are created; no existing repository is altered.
	if err := os.MkdirAll(filepath.Join(workDir, ".git"), 0o700); err != nil {
		t.Fatalf("SETUP user repository: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatalf("SETUP user repository HEAD: %v", err)
	}
	path := filepath.Join(workDir, "reports", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("SETUP artifact folder: %v", err)
	}
	if err := os.WriteFile(path, []byte(artifact), 0o600); err != nil {
		t.Fatalf("SETUP full artifact: %v", err)
	}
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "web", "native-agent")
	if err != nil {
		t.Fatalf("SETUP worker session: %v", err)
	}
	// The worker already read the complete section successfully, exactly
	// once. Only the Judge's projection will cut this persisted output.
	if err := store.AppendTranscript(meta.ID, session.TranscriptEntry{Role: "assistant", Type: session.EntryTypeToolCall,
		ToolCalls: []session.ToolCall{{ID: "worker-full-read", Tool: "read_file", Status: "success",
			Parameters: map[string]any{"path": path}, Result: map[string]any{"text": artifact}}}}); err != nil {
		t.Fatalf("SETUP persist successful full section read: %v", err)
	}
	stored := mustCreateInProgressTask(t, al, &task.Task{
		AgentID: "native-agent", WorkspaceID: testHarnessWorkspaceMembershipID, SessionID: meta.ID,
		Title: "Review renewal report", Prompt: "Read the report and verify its required contents",
		Criteria: []task.AcceptanceCriterion{proseCriterion("report-contents", criterion)},
	})
	seeded := seedActiveTaskGoalWithDoD(t, stored.ID, meta.ID, stored.Prompt, stored.Criteria,
		[]task.AcceptanceCriterion{proseCriterion("inspection-grounding", "The verdict names the evidence actually inspected")})
	if len(seeded.Criteria) != 1 {
		t.Fatalf("SETUP one criterion required, got %d", len(seeded.Criteria))
	}
	criterionID := seeded.Criteria[0].ID
	judged := append(append([]task.AcceptanceCriterion(nil), seeded.Criteria...), seeded.DoD...)
	var got judgeEvidence2181ArtifactResult
	judgeInst.Provider = &judgeEvidence2181RecoveryProvider{reply: func(call int, _ context.Context, msgs []providers.Message) (*providers.LLMResponse, error) {
		if call == 1 {
			got.initialPrompt = judgeEvidence2181UserPrompt(msgs)
			for _, msg := range msgs {
				if !msg.Volatile && (msg.Role == "system" || msg.Role == "user") {
					got.instructions += msg.Content + "\n\n"
				}
			}
			response := toolCallResponse("judge-fresh-full-read", "read_file", map[string]any{"path": path})
			response.Content = "The bounded excerpt does not show the required contents; inspect the full artifact before deciding."
			return response, nil
		}
		got.fullRead = judgeEvidence2181ToolOutput(msgs, "judge-fresh-full-read")
		met := strings.Contains(got.fullRead, requiredText)
		reason, quote := "Required report contents were found in the full read", requiredText
		if !met {
			reason, quote = "Renewal impact section is missing after the full read", ""
		}
		return judgeEvidence2181ResponseSet(judged, criterionID, met, reason, "file_read", path, quote, false), nil
	}}
	_, got.steer, _ = al.taskExecutor.adjudicateRunClaim(context.Background(), stored, meta.ID,
		"The report was saved and its contents were checked.", nil, &taskRunState{})
	if !strings.Contains(got.initialPrompt, "…[truncated, FR-105]") {
		t.Fatal("SETUP: actual Judge prompt must contain the FR-105 cut marker")
	}
	if !strings.Contains(got.fullRead, "[END OF FILE - no further content.]") || !strings.Contains(got.fullRead, artifact) {
		t.Fatalf("fresh real read_file must expose the entire exact artifact, got %q", got.fullRead)
	}
	final, err := GetTaskStore(al).Get(stored.ID)
	if err != nil {
		t.Fatalf("read task after real adjudication: %v", err)
	}
	got.status = final.Status
	transcript, err := store.ReadTranscript(meta.ID)
	if err != nil {
		t.Fatalf("read persisted worker verdict: %v", err)
	}
	workerReads := 0
	for _, entry := range transcript {
		for _, call := range entry.ToolCalls {
			if call.Tool == "read_file" {
				workerReads++
			}
		}
		if entry.Type == session.EntryTypeJudgeVerdict {
			if err := json.Unmarshal([]byte(entry.Content), &got.verdict); err != nil {
				t.Fatalf("decode persisted verdict: %v", err)
			}
		}
	}
	if workerReads != 1 {
		t.Errorf("A2/B8: the worker must not be made to split its successful read, actual worker read calls=%d want=1", workerReads)
	}
	if got.verdict == nil || len(got.verdict.PerCriterion) != len(judged) || got.verdict.PerCriterion[0].CriterionID != criterionID {
		t.Fatalf("expected persisted verdicts for the actual criterion %q and its required fixture DoD, got %+v", criterionID, got.verdict)
	}
	t.Logf("full-read case=%s bytes=%d worker_reads=%d verdict_met=%v status=%s steer=%q", name, len(artifact), workerReads, got.verdict.Met, got.status, got.steer)
	return got
}

// Wording is not a golden snapshot: accept a complete/full-read direction in
// the same paragraph as read_file and the cut/truncation condition. This
// tests the actual model-visible instructions, not implementation source.
func judgeEvidence2181AssertCutRecoveryInstruction(t *testing.T, row, messages string) {
	t.Helper()
	for _, paragraph := range strings.Split(messages, "\n\n") {
		lower := strings.ToLower(paragraph)
		if (strings.Contains(lower, "truncat") || strings.Contains(lower, "cut")) && strings.Contains(lower, "read_file") &&
			(strings.Contains(lower, "full") || strings.Contains(lower, "complete")) {
			return
		}
	}
	t.Errorf("%s: the actual Judge prompt must direct a fresh full read_file for cut evidence before deciding, not merely treat a cut excerpt as absence", row)
}
