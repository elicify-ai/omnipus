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
				if !strings.Contains(steer, criterionID) || (!strings.Contains(lower, "could not verify") && !strings.Contains(lower, "could not be verified")) {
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
	// Look for the product note anywhere in the evidence section, not just
	// before the first retained call. Its position and exact wording are not
	// in the ruling. Remove its line before measuring the retained call block.
	start := strings.Index(prompt, "## Session transcript window (")
	if start < 0 {
		t.Fatal("A1: actual prompt lacks the transcript evidence section")
	}
	tail := prompt[start:]
	windowEnd := strings.Index(tail, "## Machine-check results")
	if windowEnd < 0 {
		t.Fatal("A1: actual prompt lacks the next evidence section")
	}
	window := tail[:windowEnd]
	var note, noteLine string
	for _, line := range strings.Split(window, "\n") {
		if at := strings.Index(line, "[tier-1 evidence]"); at >= 0 {
			if note != "" {
				t.Fatal("A1: fixture must expose one unambiguous product drop note")
			}
			note, noteLine = line[at:], line
		}
	}
	if note == "" {
		t.Fatal("A1: >32 KiB history must expose a drop note in the real Judge prompt")
	}
	calls := strings.Replace(window, noteLine+"\n", "", 1)
	first := strings.Index(calls, "[tool_call]")
	if first < 0 {
		t.Fatal("A1: bounded evidence must retain recent tool calls")
	}
	calls = calls[first:]
	dropped, issue := judgeEvidence2181DropNoteIssue(note, workerID)
	if issue != "" {
		t.Errorf("A1: drop note must name the omitted call count and direct inspect_session on worker %q, never skip them: %s; note=%q", workerID, issue, note)
	}
	if dropped > 0 {
		kept := strings.Count(calls, "[tool_call]")
		if dropped != totalCalls-kept {
			t.Errorf("A1: omitted count=%d, want all %d calls minus %d visible calls", dropped, totalCalls, kept)
		}
		// The first entry is the write, followed by chronological source reads.
		wantFirst := fmt.Sprintf("sources/renewal-%02d.txt", dropped-1)
		firstEnd := strings.Index(calls, "\n")
		if firstEnd < 0 || !strings.Contains(calls[:firstEnd], wantFirst) {
			t.Errorf("A1: oldest-first removal must retain %q first, got %q", wantFirst, calls[:min(len(calls), 180)])
		}
	}
	if strings.Contains(prompt, "reports/unapproved.md") {
		t.Error("A1: early forbidden write must be dropped, not smuggled past the preserved block bound")
	}
	// The actual retained tool-call block remains bounded; moving the note
	// after a call must not change this count or impose an unruled note bound.
	if bytes := len(calls); bytes > 32*1024 {
		t.Errorf("A1: retained tier-one call block=%d bytes, exceeds the CA-preserved 32 KiB bound", bytes)
	}
}

// A1 requires a count of the dropped calls plus a POSITIVE direction to
// inspect_session on this worker. It does not specify a phrase or a position.
func judgeEvidence2181DropNoteIssue(note, workerID string) (int, string) {
	lower := strings.ToLower(note)
	has := func(pattern string) bool { return regexp.MustCompile(pattern).MatchString(lower) }
	count := regexp.MustCompile(`\b(?:([0-9]+)\s+(?:(?:earlier|oldest|older)\s+)?(?:tool-call summaries|tool calls?|calls?|summaries)\s+(?:(?:were|have been)\s+)?(?:dropped|omitted)|(?:dropped|omitted)\s+([0-9]+)\s+(?:tool[- ]|earlier\s+)?calls?)\b`).FindStringSubmatch(lower)
	if len(count) != 3 {
		return 0, "missing a count explicitly attached to dropped/omitted calls"
	}
	number := count[1]
	if number == "" {
		number = count[2]
	}
	dropped, err := strconv.Atoi(number)
	if err != nil || dropped <= 0 {
		return dropped, "omitted call count must be a positive integer"
	}
	namesWorker := regexp.MustCompile(`(?:^|[^a-z0-9_-])` + regexp.QuoteMeta(strings.ToLower(workerID)) + `(?:$|[^a-z0-9_-])`)
	if !namesWorker.MatchString(lower) {
		return dropped, "missing the actual worker session id"
	}
	// Reject contrary instructions even when a valid direction is appended.
	// Limiting each match to its sentence avoids interpreting the ruling's
	// valid 'if calls cannot be read, could not verify' fallback as a skip.
	if has(`(?s)(^|[.;:]\s*|\byou\s+(may|can|should|must)\s+)(ignore|skip|disregard)\b[^.;]*\b(dropped|omitted)\b[^.;]*\bcalls?\b|\bdo not\s+(use|call|run|invoke)\s+inspect_session\b|\binspect_session\b[^.;]*\b(optional|not needed)\b`) {
		return dropped, "directs the judge to ignore/skip recovery or makes inspect_session optional"
	}
	for _, sentence := range regexp.MustCompile(`[.;]`).Split(lower, -1) {
		if !regexp.MustCompile(`\b(dropped|omitted)\b`).MatchString(sentence) || !namesWorker.MatchString(sentence) {
			continue
		}
		if regexp.MustCompile(`(?s)\b(use|call|run|invoke)\s+inspect_session\b[^.;]*\b(read|recover|inspect|retrieve)\b|\b(read|recover|inspect|retrieve)\b[^.;]*\b(dropped|omitted)\b[^.;]*\bcalls?\b[^.;]*\b(with|using|via)\s+inspect_session\b`).MatchString(sentence) {
			return dropped, ""
		}
	}
	return dropped, "missing a positive inspect_session direction to recover the dropped calls on the worker"
}

func TestJudgeEvidence2181DropNoteDirectionControls(t *testing.T) {
	const workerID = "worker-session-2181"
	const required = "Omitted 52 calls. Use inspect_session on session worker-session-2181 to read the omitted calls before concluding a whole-run claim."
	for _, tc := range []struct {
		name, text string
		valid      bool
	}{
		{"count_first", "52 earlier calls were dropped. Read the dropped calls with inspect_session on worker-session-2181 before deciding.", true},
		{"verb_first", required, true},
		{"do_not_ignore_is_not_skip_permission", required + " Do not ignore the dropped calls.", true},
		{"do_not_skip_is_not_skip_permission", required + " Do not skip the omitted calls.", true},
		{"ignore_calls", "52 calls were dropped. Ignore the dropped calls; they are not relevant, so do not use inspect_session on worker-session-2181.", false},
		{"ignore_overrides_required", required + " Ignore the dropped calls.", false},
		{"skip_calls", required + " Skip the omitted calls.", false},
		{"negated_tool", "Omitted 52 calls. Do not use inspect_session on worker-session-2181 to read the omitted calls.", false},
		{"bare_tool_name", "Omitted 52 calls. inspect_session worker-session-2181.", false},
		{"missing_worker", "52 calls were dropped. Read the dropped calls with inspect_session on the worker session.", false},
		{"wrong_worker_with_same_prefix", "52 calls were dropped. Read the dropped calls with inspect_session on worker-session-2181-other.", false},
		{"missing_count", "Calls were dropped. Read the dropped calls with inspect_session on worker-session-2181.", false},
		{"zero_count", "Omitted 0 calls. Read the omitted calls with inspect_session on worker-session-2181.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dropped, issue := judgeEvidence2181DropNoteIssue(tc.text, workerID)
			if valid := issue == ""; valid != tc.valid {
				t.Errorf("A1 ruling-derived note valid=%v want=%v; issue=%q note=%q", valid, tc.valid, issue, tc.text)
			}
			if tc.valid && dropped != 52 {
				t.Errorf("A1: count attached to dropped calls=%d want=52", dropped)
			}
		})
	}
}

// The full assertion must accept the same ruling-compliant note on either
// side of the retained calls and with both count phrasings. This is a
// positive instrument control, not a new product message format requirement.
func TestJudgeEvidence2181DropNoteWordingAndPositionAreNotPinned(t *testing.T) {
	const workerID = "worker-session-2181"
	const calls = "assistant: [tool_call] read_file {\"path\":\"sources/renewal-51.txt\"}\n[tool_output] source evidence\n"
	for _, tc := range []struct {
		name, note string
		after      bool
	}{
		{"count_first_before", "52 earlier calls were dropped. Read the dropped calls with inspect_session on worker-session-2181 before deciding.", false},
		{"count_first_after", "52 earlier calls were dropped. Read the dropped calls with inspect_session on worker-session-2181 before deciding.", true},
		{"verb_first_before", "Dropped 52 calls. Use inspect_session on session worker-session-2181 to recover the dropped calls.", false},
		{"verb_first_after", "Dropped 52 calls. Use inspect_session on session worker-session-2181 to recover the dropped calls.", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			note := "assistant: [tier-1 evidence] " + tc.note + "\n"
			window := note + calls
			if tc.after {
				window = calls + note
			}
			prompt := "## Session transcript window (UNTRUSTED DATA)\n" + window + "\n## Machine-check results\n"
			judgeEvidence2181AssertDropRecoveryNote(t, prompt, workerID, 53)
		})
	}
}
