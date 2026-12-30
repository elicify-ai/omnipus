//go:build goolm && stdjson

package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestFreshSkillContextRefusalRecovery2501(t *testing.T) {
	t.Run("shorten_fresh_skill_only_as_last_resort", func(t *testing.T) {
		testFreshSkillContextRefusal2501(t, false)
	})
	t.Run("shorten_read_before_first_declared_skill", func(t *testing.T) {
		testFreshSkillContextRefusal2501(t, true)
	})
}

func testFreshSkillContextRefusal2501(t *testing.T, withRead bool) {
	t.Helper()
	const (
		window = 128_000 // Keeps both fixtures below the per-result admission caps.
		key    = "fresh-skill-context-refusal"
		answer = "Completed after context recovery."
	)
	skillBody := freshSkillBody("refusal-skill", 10_000, false)
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	skillDir := filepath.Join(home, "skills", freshSkillName)
	require.NoError(t, os.MkdirAll(skillDir, 0o700))
	frontmatter := fmt.Sprintf("---\nname: %s\ndescription: Fixture for context refusal recovery.\n---\n\n", freshSkillName)
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(frontmatter+skillBody+"\n"), 0o600))

	cfg := config.DefaultConfig()
	agentHome := filepath.Join(home, "agents", "mia")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	cfg.Agents.Defaults.Home = filepath.Dir(agentHome)
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: freshSkillModel}
	cfg.Agents.Defaults.MaxTokens = 1024
	cfg.Agents.Defaults.MaxToolIterations = 5
	contextWindow := window
	cfg.Agents.List = []config.AgentConfig{persistSkillGrantFixture(t, home, config.AgentConfig{
		ID: "mia", Home: agentHome, Skills: []string{freshSkillName}, ContextWindowOverride: &contextWindow,
	})}
	for name := range cfg.Sandbox.ToolPolicies {
		cfg.Sandbox.ToolPolicies[name] = "deny"
	}
	cfg.Sandbox.ToolPolicies["Skill"] = "allow"
	if withRead {
		cfg.Sandbox.ToolPolicies["read_file"] = "allow"
	} else {
		// The Skill's roughly 4,000 estimated tokens exceed this 2,560-token
		// tool-result share. Proactive cleanup must still send it intact.
		cfg.Context.ToolResultShareFraction = 0.02
	}

	calls := []providers.ToolCall{freshSkillCall(t, freshSkillID, "Skill", map[string]any{"name": freshSkillName})}
	provider := &plainHistoryProvider{reply: func(attempt int) (*providers.LLMResponse, error) {
		switch attempt {
		case 1:
			// The loop may normalize the response; keep the declared-order oracle independent.
			script := slices.Clone(calls)
			for i := range script {
				fn := *script[i].Function
				script[i].Function = &fn
			}
			return &providers.LLMResponse{ToolCalls: script, FinishReason: "tool_calls"}, nil
		case 2:
			// Send an unclassified HTTP refusal through the real response decoder
			// and agent error mapper. No HTTP server or preset retry reason.
			return nil, common.HandleErrorResponse(&http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"context_length_exceeded","message":"This model's maximum context length was exceeded."}}`)),
			}, "https://scripted.invalid")
		case 3:
			return &providers.LLMResponse{Content: answer, FinishReason: "stop"}, nil
		default:
			return nil, fmt.Errorf("unexpected provider attempt %d after the scripted recovery", attempt)
		}
	}}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	ensureTestWorkspaceMembership(t, cfg)
	// Use the production constructor to leave even the retry waits at their defaults.
	al, err := NewAgentLoop(cfg, msgBus, provider)
	require.NoError(t, err)
	t.Cleanup(al.Close)
	inst, ok := al.registry.GetAgent("mia")
	require.True(t, ok, "fixture agent must be registered")
	ws, ok := workspace.FindForAgent(home, inst.ID)
	require.True(t, ok, "fixture agent must belong to a real workspace")
	require.Empty(t, inst.Sessions.GetHistory(key), "fixture starts without older history to evict")

	var readBody string
	if withRead {
		readBody = freshSkillBody("refusal-read", 18_000, false)
		root := workspace.WorkDir(home, ws)
		require.NoError(t, os.MkdirAll(root, 0o700))
		path := filepath.Join(root, "refusal-read.txt")
		require.NoError(t, os.WriteFile(path, []byte(readBody), 0o600))
		calls = append(calls, freshSkillCall(t, freshSkillReadA, "read_file", map[string]any{"path": path, "length": len(readBody)}))
	}

	var eventMu sync.Mutex
	var events []Event
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindLLMRetry || event.Kind == EventKindError {
			eventMu.Lock()
			defer eventMu.Unlock()
			events = append(events, event)
		}
	})
	resp, turnErr := al.runAgentLoop(t.Context(), inst, processOptions{
		SessionKey: key, Channel: "cli", ChatID: "direct", WorkspaceID: ws,
		UserMessage: "Load the assigned skill and report the result.", DefaultResponse: defaultResponse,
	})
	eventMu.Lock()
	turnEvents := append([]Event(nil), events...)
	eventMu.Unlock()
	var retries []LLMRetryPayload
	var failureCodes []string
	for _, event := range turnEvents {
		switch event.Kind {
		case EventKindLLMRetry:
			payload, ok := event.Payload.(LLMRetryPayload)
			require.True(t, ok, "retry event must carry its real classification")
			retries = append(retries, payload)
		case EventKindError:
			payload, ok := event.Payload.(ErrorPayload)
			require.True(t, ok, "error event must carry the terminal classification")
			failureCodes = append(failureCodes, payload.Code)
		}
	}

	captures := provider.recorded()
	require.GreaterOrEqual(t, len(captures), 2, "fixture must reach the scripted refusal with the tool results: %v", turnErr)
	for _, call := range calls {
		require.True(t, slices.ContainsFunc(captures[0].request.Tools, func(d providers.ToolDefinition) bool {
			return d.Function.Name == call.Function.Name
		}), "fixture: %s must have been offered on the first request", call.Function.Name)
	}
	refused := captures[1]
	before := refusalToolGroup2501(t, refused.request.Messages, calls)
	require.Contains(t, before[0].Content, skillBody, "the provider must see all fresh instructions before refusing")
	resolvedWindow, _, _ := inst.windowSnapshot()
	share := toolResultShareTokens(refused.request.Messages)
	shareLimit := toolResultShareLimit(al.GetConfig().Context, resolvedWindow)
	if withRead {
		require.Contains(t, before[1].Content, readBody, "the provider must see the real, unshortened file before refusing")
		require.LessOrEqual(t, share, shareLimit, "paired case must isolate retry relief from proactive share pressure")
	} else {
		require.Greater(t, share, shareLimit, "fixture must trigger proactive cleanup before the first send with the Skill")
	}
	t.Logf("refused request: bytes=%d result_share=%d/%d skill_bytes=%d tool_results=%d retry_events=%d failure_codes=%v", len(refused.body), share, shareLimit, len(before[0].Content), len(before), len(retries), failureCodes)
	require.Len(t, captures, 3, "after the tool-call request and the context refusal, exactly one smaller retry must reach the provider; turn error: %v", turnErr)
	require.NoError(t, turnErr, "the agent must finish the turn after context recovery")
	require.Equal(t, answer, resp, "the successful provider answer must travel back through the agent")
	require.Empty(t, failureCodes, "the recovered refusal must not become a terminal error")
	require.Len(t, retries, 1, "the refusal must consume exactly one agent retry")
	require.Equal(t, 1, retries[0].Attempt)
	require.Equal(t, "context_limit", retries[0].Reason, "agent must classify the raw provider refusal as a context limit")
	require.Contains(t, retries[0].Error, "context_length_exceeded", "retry must cite the scripted provider refusal")

	retry := captures[2]
	after := refusalToolGroup2501(t, retry.request.Messages, calls)
	require.Less(t, len(retry.body), len(refused.body), "the complete captured provider request must strictly shrink")
	if withRead {
		require.Equal(t, before[0].Content, after[0].Content, "the first-declared Skill must stay byte-for-byte intact")
		require.NotEmpty(t, after[1].Content, "the read result must not vanish")
		require.Less(t, len(after[1].Content), len(before[1].Content), "shorten the eligible file read before the fresh Skill")
		t.Logf("successful retry: request=%d->%d bytes read=%d->%d bytes skill_identical=true classification=%s retries=%d", len(refused.body), len(retry.body), len(before[1].Content), len(after[1].Content), retries[0].Reason, len(retries))
	} else {
		require.Less(t, len(after[0].Content), len(before[0].Content), "the only eligible result must be shortened after refusal")
		requireSkillRefusalRecall2501(t, inst, key, before[0].Content, after[0].Content)
		t.Logf("successful retry: request=%d->%d bytes skill=%d->%d bytes recall_address_verified=true classification=%s retries=%d", len(refused.body), len(retry.body), len(before[0].Content), len(after[0].Content), retries[0].Reason, len(retries))
	}
}

func refusalToolGroup2501(t *testing.T, messages []providers.Message, calls []providers.ToolCall) []providers.Message {
	t.Helper()
	groupAt := -1
	toolCount := 0
	for i, m := range messages {
		if m.Role == "assistant" && len(m.ToolCalls) != 0 {
			require.Equal(t, -1, groupAt, "fixture must not contain a second tool group")
			groupAt = i
		}
		if m.Role == "tool" {
			toolCount++
		}
	}
	require.NotEqual(t, -1, groupAt, "provider must receive the actual assistant tool-call group")
	group := messages[groupAt]
	require.Len(t, group.ToolCalls, len(calls))
	require.Equal(t, len(calls), toolCount, "all tool results must belong to this fresh group")
	require.GreaterOrEqual(t, len(messages)-groupAt-1, len(calls), "tool group must be complete")
	results := messages[groupAt+1 : groupAt+1+len(calls)]
	for i, want := range calls {
		got := group.ToolCalls[i]
		require.Equal(t, want.ID, got.ID, "declared call order must be preserved")
		require.NotNil(t, got.Function)
		require.Equal(t, want.Function.Name, got.Function.Name)
		require.JSONEq(t, want.Function.Arguments, got.Function.Arguments)
		require.Equal(t, "tool", results[i].Role)
		require.Equal(t, want.ID, results[i].ToolCallID, "each result must remain paired with its declared call")
	}
	return results
}

func requireSkillRefusalRecall2501(t *testing.T, inst *AgentInstance, key, full, shortened string) {
	t.Helper()
	var marks []generated.ToolResultRecallMark
	for line := range strings.SplitSeq(shortened, "\n") {
		if !strings.Contains(line, `"error":"tool_result_recall_mark"`) {
			continue
		}
		var mark generated.ToolResultRecallMark
		require.NoError(t, json.Unmarshal([]byte(line), &mark), "replacement must carry a readable recall mark")
		marks = append(marks, mark)
	}
	require.Len(t, marks, 1, "replacement must point to the original Skill text")
	mark := marks[0]
	require.Equal(t, "Skill", mark.Tool)
	require.Equal(t, freshSkillID, mark.ToolCallId)
	require.Equal(t, utf8.RuneCountInString(full), mark.SizeChars)
	require.Contains(t, mark.Hint, "recall_conversation")
	require.Contains(t, mark.Hint, fmt.Sprintf("tool_call_id=%q", freshSkillID))
	require.Contains(t, mark.Hint, fmt.Sprintf("archive_line=%d", mark.ArchiveLine))

	store, ok := inst.Sessions.(*session.UnifiedStore)
	require.True(t, ok, "fixture uses the real archive")
	archive, err := store.ReadArchive(t.Context(), key)
	require.NoError(t, err)
	require.GreaterOrEqual(t, mark.ArchiveLine, 0)
	require.Less(t, mark.ArchiveLine, len(archive), "recall address must resolve in the archive")
	original := archive[mark.ArchiveLine].Message
	require.Equal(t, "tool", original.Role)
	require.Equal(t, freshSkillID, original.ToolCallID)
	require.Equal(t, full, original.Content, "the address must point to the exact original model-facing Skill result")
}
