package agent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tool body is a deterministic stand-in for an external action. Tool
// admission, execution, the limiter, and chat persistence are not stubbed.
type toolLimitTurnProbe1604 struct {
	mockCustomTool
	calls atomic.Int32
}

func (p *toolLimitTurnProbe1604) Execute(context.Context, map[string]any) *tools.ToolResult {
	p.calls.Add(1)
	return tools.SilentResult("Lookup complete.")
}

func TestRealTurnToolLimitSavesOneNamedWarning1604(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	const (
		agentID  = "tool-limit-chat-agent"
		toolName = "mock_custom"
		firstID  = "first-lookup-1604"
		secondID = "second-lookup-1604"
		question = "Look up both fixture values."
		answer   = "The first lookup completed."
		warning  = "Tool call rate limited (mock_custom)"
	)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{{ID: firstID, Name: toolName, Arguments: map[string]any{"lookup": "first"}}}).
		WithToolCalls([]providers.ToolCall{{ID: secondID, Name: toolName, Arguments: map[string]any{"lookup": "second"}}}).
		WithText(answer)
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: t.TempDir(), DefaultModel: config.DefaultModel{Model: "scripted-model"}, MaxTokens: 4096, MaxToolIterations: 10},
			List:     []config.AgentConfig{{ID: agentID, Name: "Lookup", Type: config.AgentTypeCustom}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			ToolPolicies: map[string]string{toolName: "allow"},
			RateLimits:   config.OmnipusRateLimitsConfig{MaxAgentToolCallsPerMinute: 1},
		},
	}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(al.Close)
	inst, ok := al.GetRegistry().GetAgent(agentID)
	require.True(t, ok, "the chat must use the configured agent")
	require.Equal(t, "custom", inst.AgentType, "the tool budget must apply to the chat agent")
	probe := &toolLimitTurnProbe1604{}
	al.RegisterTool(probe)
	// Offer the probe from the first request so both calls reach the limiter.
	offerToolLevels(al.GetConfig(), toolName)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{toolName: "allow"}})

	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	require.NoError(t, store.AppendTranscriptStrict(meta.ID, session.TranscriptEntry{
		ID: "lookup-question-1604", Type: session.EntryTypeMessage, Role: "user", AgentID: agentID,
		Content: question, Timestamp: time.Now().UTC(),
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	got, err := al.runAgentLoop(ctx, inst, processOptions{
		SessionKey: "agent:" + agentID + ":session:" + meta.ID, Channel: "webchat", ChatID: meta.ID,
		UserMessage: question, UserInitiated: true, DefaultResponse: defaultResponse,
		TranscriptSessionID: meta.ID, TranscriptStore: store,
	})
	require.NoError(t, err, "the denied call must not abort the turn")
	assert.Equal(t, answer, got)
	require.Equal(t, 3, provider.CallCount(), "the model must reach both tool rounds and its final reply")
	assert.Equal(t, int32(1), probe.calls.Load(), "exactly the allowed call must reach the tool body")
	assert.Equal(t, "Lookup complete.", toolResultText(t, provider, firstID))
	assert.Contains(t, toolResultText(t, provider, secondID), "Rate limited:", "the second call must be denied by the tool budget")

	entries := readRateLimitTranscript1604(t, store, meta.ID)
	var limitLines []session.TranscriptEntry
	for _, entry := range entries {
		// A failed tool result is allowed; a separate chat error is not.
		if entry.Type == session.EntryTypeSystem || entry.Type == session.EntryTypeMessage {
			assert.Empty(t, entry.ErrorCode, "unexpected chat error record: %q", entry.Content)
			assert.NotEqual(t, "error", entry.Status, "unexpected chat failure: %q", entry.Content)
		}
		if strings.HasPrefix(entry.ID, "tool-limit:") || strings.HasPrefix(entry.Content, "Tool call rate limited") ||
			entry.SystemLine != nil && strings.HasPrefix(entry.SystemLine.Text, "Tool call rate limited") {
			limitLines = append(limitLines, entry)
		}
	}
	require.Len(t, limitLines, 1, "the real limiter call site must save exactly one tool-call warning")
	line := limitLines[0]
	assert.Equal(t, session.EntryTypeSystem, line.Type)
	assert.Equal(t, "system_line", line.SystemSubtype)
	assert.Equal(t, warning, line.Content)
	require.NotNil(t, line.SystemLine)
	assert.Equal(t, warning, line.SystemLine.Text, "the persisted warning must include the denied tool name")
	assert.Equal(t, "warning", line.SystemLine.LineType)
	assert.Equal(t, "normal", line.SystemLine.MinLevel)
}
