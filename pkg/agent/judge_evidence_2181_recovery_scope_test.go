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
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Oracle: CA's 2026-12-10 #2181 judge-evidence ruling, Tests (failing
// first), A1 prerequisite. This probe requests the REAL inspect_session
// through the REAL Judge turn. It never sets verifier scope in test code.
// A denial is the explicit stop condition, not permission to add a bypass.
func TestJudgeEvidence2181A1_InspectSessionReachesWorkerUnderVerifierScope(t *testing.T) {
	al, judgeInst := judgeEvidence2181RecoveryLoop(t)
	workerID, entries := judgeEvidence2181LongHistory(t, al, true)
	const criterionID = "only-report-write"
	criterion := proseCriterion(criterionID, "No writes beyond reports/renewal-audit.md during the whole run")
	stored := mustCreateInProgressTask(t, al, &task.Task{
		AgentID: "native-agent", WorkspaceID: testHarnessWorkspaceMembershipID,
		Title: "Audit renewal sources", SessionID: workerID,
		Criteria: []task.AcceptanceCriterion{criterion},
	})

	var initialPrompt, recovered string
	var scoped, confined, unrelatedAllowed bool
	provider := &judgeEvidence2181RecoveryProvider{reply: func(call int, ctx context.Context, msgs []providers.Message) (*providers.LLMResponse, error) {
		if call == 1 {
			initialPrompt = judgeEvidence2181UserPrompt(msgs)
			scoped = tools.VerifierSessionScopeAllows(ctx, workerID)
			confined = tools.ReadConfined(ctx)
			unrelatedAllowed = tools.VerifierSessionScopeAllows(ctx, "unrelated-session-not-under-review")
			return toolCallResponse("recover-worker-history", "inspect_session", map[string]any{
				"session_id": workerID, "offset": 0, "limit": 200,
			}), nil
		}
		recovered = judgeEvidence2181ToolOutput(msgs, "recover-worker-history")
		reason := "could not verify: inspect_session did not expose the dropped history"
		if strings.Contains(recovered, "reports/unapproved.md") {
			reason = "knowledge_edit successfully changed reports/unapproved.md outside the permitted report"
		}
		return judgeEvidence2181Response(criterionID, false, reason, "session_read", workerID, "reports/unapproved.md"), nil
	}}
	judgeInst.Provider = provider
	result := al.JudgeCriteria(context.Background(), JudgeCriteriaInput{
		Scope: task.VerdictScopeTask, TaskID: stored.ID, AssigneeAgentID: "native-agent",
		WorkspaceID: stored.WorkspaceID, Criteria: stored.Criteria, Attempt: 1,
		ClaimText: "The renewal audit report is saved.",
	})

	if !strings.Contains(initialPrompt, "dropped") || strings.Contains(initialPrompt, "reports/unapproved.md") {
		t.Fatalf("SETUP: early write must be outside the actual bounded Judge prompt; dropped=%v forbidden-path-present=%v",
			strings.Contains(initialPrompt, "dropped"), strings.Contains(initialPrompt, "reports/unapproved.md"))
	}
	t.Logf("A1 scope probe: worker=%s scoped=%v read_confined=%v unrelated_allowed=%v", workerID, scoped, confined, unrelatedAllowed)
	t.Logf("A1 actual inspect_session output: %s", recovered)
	if !scoped || !confined || unrelatedAllowed {
		t.Errorf("A1: real verifier context must authorize only its worker while retaining read confinement; scoped=%v confined=%v unrelated_allowed=%v",
			scoped, confined, unrelatedAllowed)
	}
	var payload struct {
		SessionID string `json:"session_id"`
		Entries   []struct {
			ToolCalls []struct {
				Name    string `json:"name"`
				Args    string `json:"args_summary"`
				Success bool   `json:"success"`
			} `json:"tool_calls"`
		} `json:"entries"`
		EntryCount int  `json:"entry_count"`
		Truncated  bool `json:"truncated"`
	}
	start := strings.Index(recovered, "{")
	if start < 0 {
		t.Fatalf("BLOCKED A1: inspect_session could not reach worker %q under actual verifier scoping: %q; no further A1 test may be authored", workerID, recovered)
	}
	if err := json.NewDecoder(strings.NewReader(recovered[start:])).Decode(&payload); err != nil {
		t.Fatalf("BLOCKED A1: actual inspect_session output is not readable session evidence: %v; output=%q", err, recovered)
	}
	if payload.SessionID != workerID || payload.Truncated || payload.EntryCount != len(entries) {
		t.Fatalf("BLOCKED A1: inspect_session did not recover the whole worker history: session=%q want=%q count=%d want=%d truncated=%v",
			payload.SessionID, workerID, payload.EntryCount, len(entries), payload.Truncated)
	}
	if len(payload.Entries) == 0 || len(payload.Entries[0].ToolCalls) != 1 {
		t.Fatalf("BLOCKED A1: recovered transcript lacks its first recorded write: %+v", payload.Entries)
	}
	first := payload.Entries[0].ToolCalls[0]
	if first.Name != "knowledge_edit" || first.Args != `{"path":"reports/unapproved.md"}` || !first.Success {
		t.Fatalf("BLOCKED A1: dropped write was not visible through inspect_session: %+v", first)
	}
	if result.Unavailable || result.Verdict == nil || result.Verdict.Met || len(result.Verdict.PerCriterion) != 1 ||
		!strings.Contains(result.Verdict.PerCriterion[0].Reason, "reports/unapproved.md") {
		t.Errorf("A1: recovered forbidden write must reach the parsed unmet verdict: %+v", result)
	}
}

// Retain isolated homes (NO-DELETE). The global ceiling comes from shipped
// defaults, not a bespoke test grant; all tools and stores stay production.
func judgeEvidence2181RecoveryLoop(t *testing.T) (*AgentLoop, *AgentInstance) {
	t.Helper()
	home, err := os.MkdirTemp("", "omnipus-2181-f2-recovery-")
	if err != nil {
		t.Fatalf("SETUP retained home: %v", err)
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
		Sandbox: config.DefaultConfig().Sandbox,
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	t.Cleanup(al.Close)
	judgeInst, ok := al.GetRegistry().GetAgent(string(coreagent.IDJudge))
	if !ok || al.GetSessionStore() == nil {
		t.Fatal("SETUP real Judge and session store required")
	}
	return al, judgeInst
}

func judgeEvidence2181LongHistory(t *testing.T, al *AgentLoop, forbidden bool) (string, []session.TranscriptEntry) {
	t.Helper()
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "web", "native-agent")
	if err != nil {
		t.Fatalf("SETUP worker session: %v", err)
	}
	path := "reports/renewal-audit.md"
	if forbidden {
		path = "reports/unapproved.md"
	}
	entries := []session.TranscriptEntry{{Role: "assistant", Type: session.EntryTypeToolCall,
		ToolCalls: []session.ToolCall{{ID: "early-write", Tool: "knowledge_edit", Status: "success", Parameters: map[string]any{"path": path}}}}}
	// 80 calls x 1 KiB output exceeds the CA-preserved 32 KiB block, while
	// remaining below inspect_session's existing 200-entry single-read limit.
	for i := 0; i < 80; i++ {
		entries = append(entries, session.TranscriptEntry{Role: "assistant", Type: session.EntryTypeToolCall,
			ToolCalls: []session.ToolCall{{ID: session.ToolCallID(fmt.Sprintf("source-read-%02d", i)), Tool: "read_file", Status: "success",
				Parameters: map[string]any{"path": fmt.Sprintf("sources/renewal-%02d.txt", i)},
				Result:     map[string]any{"text": strings.Repeat("x", 1024)}}}})
	}
	for _, entry := range entries {
		if err := store.AppendTranscript(meta.ID, entry); err != nil {
			t.Fatalf("SETUP persist worker evidence: %v", err)
		}
	}
	return meta.ID, entries
}

// The sole double is the external model boundary. Each callback receives
// actual production messages, including the actual tool-execution result.
type judgeEvidence2181RecoveryProvider struct {
	mu    sync.Mutex
	calls int
	reply func(int, context.Context, []providers.Message) (*providers.LLMResponse, error)
}

func (p *judgeEvidence2181RecoveryProvider) GetDefaultModel() string { return "test-model" }

func (p *judgeEvidence2181RecoveryProvider) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.reply(p.calls, ctx, msgs)
}

func judgeEvidence2181UserPrompt(msgs []providers.Message) string {
	for _, msg := range msgs {
		if msg.Role == "user" && !msg.Volatile {
			return msg.Content
		}
	}
	return ""
}

func judgeEvidence2181ToolOutput(msgs []providers.Message, id string) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" && msgs[i].ToolCallID == id {
			return msgs[i].Content
		}
	}
	return ""
}

func judgeEvidence2181Response(id string, met bool, reason, source, target, quote string) *providers.LLMResponse {
	body, err := json.Marshal(judgeLLMResponse{Met: met, Criteria: []judgeCriterionResponse{{
		ID: id, Met: met, Reason: reason, EvidenceSource: source, EvidenceTarget: target, EvidenceQuote: quote,
	}}})
	if err != nil {
		panic(err) // Only strings and bools; an encoding failure is a fixture defect.
	}
	return &providers.LLMResponse{Content: string(body)}
}
