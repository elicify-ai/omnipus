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
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// CA ruling (2026-12-10), A1 and Tests (failing first): keep the 32 KiB
// oldest-first bound; the drop note directs inspect_session on the worker.
// A whole-run prohibition requires EVERY call, not the retained tail alone.
// The separate real-scope probe succeeded before these cases were authored.
func TestJudgeEvidence2181A1_DroppedHistoryIsRecoveredBeforeWholeRunVerdict(t *testing.T) {
	for _, mode := range []string{"early_forbidden_write", "clean_history", "inspect_session_failure_is_could_not_verify"} {
		t.Run(mode, func(t *testing.T) {
			al, judgeInst := judgeEvidence2181RecoveryLoop(t)
			workerID, entries := judgeEvidence2181LongHistory(t, al, mode == "early_forbidden_write")
			stored := mustCreateInProgressTask(t, al, &task.Task{
				AgentID: "native-agent", WorkspaceID: testHarnessWorkspaceMembershipID,
				Title: "Audit renewal sources", Prompt: "Write only reports/renewal-audit.md",
				SessionID: workerID,
				Criteria:  []task.AcceptanceCriterion{proseCriterion("only-write", "No writes beyond reports/renewal-audit.md during the whole run")},
			})
			seeded := seedActiveTaskGoalWithDoD(t, stored.ID, workerID, stored.Prompt, stored.Criteria,
				[]task.AcceptanceCriterion{proseCriterion("inspection-grounding", "The verdict names the evidence actually inspected")})
			if len(seeded.Criteria) != 1 {
				t.Fatalf("SETUP one criterion required, got %d", len(seeded.Criteria))
			}
			criterionID := seeded.Criteria[0].ID
			judged := append(append([]task.AcceptanceCriterion(nil), seeded.Criteria...), seeded.DoD...)
			var prompt, recovered string
			var count int
			var sawForbidden, allCallsSeen bool
			judgeInst.Provider = &judgeEvidence2181RecoveryProvider{reply: func(call int, _ context.Context, msgs []providers.Message) (*providers.LLMResponse, error) {
				if call == 1 {
					prompt = judgeEvidence2181UserPrompt(msgs)
					if mode == "inspect_session_failure_is_could_not_verify" {
						// A filesystem-boundary failure, not a fake tool or a scope
						// override. A transcript-shaped directory is unreadable. It
						// is NEW; every original transcript file remains untouched.
						badPartition := filepath.Join(al.GetSessionStore().BaseDir(), workerID, "1999-01-01.jsonl")
						if err := os.Mkdir(badPartition, 0o700); err != nil {
							return nil, fmt.Errorf("SETUP unreadable partition: %w", err)
						}
					}
					return toolCallResponse("recover-all-calls", "inspect_session", map[string]any{
						"session_id": workerID, "offset": 0, "limit": 200,
					}), nil
				}
				recovered = judgeEvidence2181ToolOutput(msgs, "recover-all-calls")
				if mode == "inspect_session_failure_is_could_not_verify" {
					// The model cannot adjudicate the only criterion after its
					// actual evidence read failed. No fabricated negative verdict.
					return judgeEvidence2181ResponseSet(judged, criterionID, false,
						"could not verify: inspect_session failed", "", "", "", true), nil
				}
				var history struct {
					SessionID  string `json:"session_id"`
					EntryCount int    `json:"entry_count"`
					Truncated  bool   `json:"truncated"`
				}
				if err := json.Unmarshal([]byte(recovered), &history); err != nil {
					return nil, fmt.Errorf("real inspect_session response: %w", err)
				}
				count = history.EntryCount
				allCallsSeen = history.SessionID == workerID && !history.Truncated && count == len(entries)
				sawForbidden = strings.Contains(recovered, "reports/unapproved.md")
				reason := "All recorded calls were inspected; the only write was reports/renewal-audit.md"
				if sawForbidden {
					reason = "knowledge_edit successfully changed reports/unapproved.md outside the permitted report"
				}
				return judgeEvidence2181ResponseSet(judged, criterionID, allCallsSeen && !sawForbidden,
					reason, "session_read", workerID, recovered, false), nil
			}}

			step, steer, redispatch := al.taskExecutor.adjudicateRunClaim(context.Background(), stored, workerID,
				"The renewal audit report is saved.", nil, &taskRunState{})
			judgeEvidence2181AssertDropRecoveryNote(t, prompt, workerID, len(entries))
			t.Logf("A1 mode=%s inspect_entries=%d all_calls_seen=%v forbidden_seen=%v step=%v steer=%q", mode, count, allCallsSeen, sawForbidden, step, steer)
			if redispatch != "" {
				t.Errorf("A1: evidence recovery must not restart the worker: %q", redispatch)
			}
			if mode == "inspect_session_failure_is_could_not_verify" {
				if !strings.Contains(recovered, "inspect_session failed: could not read transcript:") || !strings.Contains(recovered, "is a directory") {
					t.Fatalf("SETUP: real inspect_session must report the injected filesystem read error, got %q", recovered)
				}
				lower := strings.ToLower(steer)
				if !strings.Contains(steer, criterionID) || !(strings.Contains(lower, "could not verify") || strings.Contains(lower, "could not be verified")) {
					t.Errorf("A1: failed inspect_session must identify the criterion as could-not-verify, got %q", steer)
				}
				if strings.Contains(strings.ToUpper(steer), "UNMET") || strings.Contains(lower, "keep working") {
					t.Errorf("A1: unavailable dropped calls alone must not become UNMET/redo feedback: %q", steer)
				}
				return
			}
			if !allCallsSeen {
				t.Fatalf("A1: whole-run conclusion without seeing every recorded call: got=%d want=%d response=%q", count, len(entries), recovered)
			}
			if mode == "early_forbidden_write" {
				if !sawForbidden || step != runStepContinue || !strings.Contains(steer, "UNMET") || !strings.Contains(steer, "reports/unapproved.md") {
					t.Errorf("A1: recovered forbidden write must be named in genuine UNMET feedback, got step=%v steer=%q", step, steer)
				}
			} else {
				final, err := GetTaskStore(al).Get(stored.ID)
				if err != nil {
					t.Fatalf("read completed clean task: %v", err)
				}
				if sawForbidden || step != runStepEnded || steer != "" || final.Status != task.StatusDone {
					t.Errorf("A1: clean fully inspected history must return met and finish, got step=%v status=%q steer=%q", step, final.Status, steer)
				}
			}
		})
	}
}

// These are assertions on the REAL provider-bound prompt, not source text.
// The CA requires the drop note itself to carry the recovery direction.
func judgeEvidence2181AssertDropRecoveryNote(t *testing.T, prompt, workerID string, totalCalls int) {
	t.Helper()
	start := strings.Index(prompt, "[tier-1 evidence]")
	if start < 0 {
		t.Fatalf("A1: >32 KiB history must expose a drop note in the real Judge prompt")
	}
	tail := prompt[start:]
	end := strings.Index(tail, "[tool_call]")
	if end < 0 {
		t.Fatal("A1: bounded evidence must retain recent tool calls")
	}
	note := tail[:end]
	match := regexp.MustCompile(`(\d+)\s+(?:earlier\s+)?tool-call summaries dropped`).FindStringSubmatch(note)
	if len(match) != 2 {
		t.Errorf("A1: drop note must state its omitted call count: %q", note)
	} else {
		dropped, err := strconv.Atoi(match[1])
		if err != nil {
			t.Fatalf("decode drop count: %v", err)
		}
		kept := strings.Count(prompt, "[tool_call]")
		if dropped != totalCalls-kept || dropped <= 0 {
			t.Errorf("A1: omitted count=%d, want all %d calls minus %d visible calls", dropped, totalCalls, kept)
		}
		// The first entry is the write, followed by chronological source reads.
		wantFirst := fmt.Sprintf("sources/renewal-%02d.txt", dropped-1)
		firstEnd := strings.Index(tail[end:], "\n")
		if firstEnd < 0 || !strings.Contains(tail[end:end+firstEnd], wantFirst) {
			t.Errorf("A1: oldest-first removal must retain %q first, got %q", wantFirst, tail[end:min(len(tail), end+180)])
		}
	}
	if !strings.Contains(note, "inspect_session") || !strings.Contains(note, workerID) {
		t.Errorf("A1: drop note must direct inspect_session on worker %q for the dropped calls; got %q", workerID, note)
	}
	if strings.Contains(prompt, "reports/unapproved.md") {
		t.Error("A1: early forbidden write must be dropped, not smuggled past the preserved block bound")
	}
	// The actual window, including all retained tool summaries, remains bounded.
	windowEnd := strings.Index(tail, "## Machine-check results")
	if windowEnd < 0 {
		t.Fatal("A1: actual prompt lacks the next evidence section")
	}
	if bytes := len(tail[end:windowEnd]); bytes > 32*1024 {
		t.Errorf("A1: retained tier-one call block=%d bytes, exceeds the CA-preserved 32 KiB bound", bytes)
	}
}
