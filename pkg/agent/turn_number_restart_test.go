package agent

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	restartTestAgent = "sample-agent"
	restartOldReply  = "The first answer is complete."
	restartNewReply  = "Only this answer belongs to the new turn."
)

func TestSavedTurnNumbersDoNotRepeatAcrossBoots(t *testing.T) {
	al, sid := restartSavedTurnChat(t, restartTurnProvider{reply: restartNewReply})
	ctx := t.Context()
	reply, err := runSavedRestartTurn(ctx, al, sid)
	require.NoError(t, err)
	require.Equal(t, restartNewReply, reply)
	_, err = runSavedRestartTurn(ctx, al, sid)
	require.NoError(t, err)

	entries := restartAssistantReplies(t, al.GetSessionStore(), sid)
	require.Len(t, entries, 3)
	assert.NotEqual(t, entries[0].TurnID, entries[1].TurnID, "successive starts reused the same saved turn number")
	assert.Equal(t, []string{"sample-agent-turn-1-1", "sample-agent-turn-2-1", "sample-agent-turn-2-2"},
		[]string{entries[0].TurnID, entries[1].TurnID, entries[2].TurnID}, "saved IDs carry the boot counter and the unchanged per-loop sequence")
}

func TestGoalAnswerAfterRestartExcludesPreviousBootText(t *testing.T) {
	al, sid := restartSavedTurnChat(t, restartTurnProvider{reply: restartNewReply})
	final, err := runSavedRestartTurn(t.Context(), al, sid)
	require.NoError(t, err)
	store := al.GetSessionStore()
	entries := restartAssistantReplies(t, store, sid)
	require.Len(t, entries, 2)
	require.Equal(t, restartOldReply, entries[0].Content)
	require.Equal(t, restartNewReply, entries[1].Content)
	assert.Equal(t, restartNewReply, goalTurnAnswer(store, sid, entries[1].TurnID, final), "the goal answer must only contain text from the claiming turn")
}

func TestEmptyStopAfterRestartLeavesPreviousAnswerUnmarked(t *testing.T) {
	entered := make(chan struct{})
	al, sid := restartSavedTurnChat(t, restartTurnProvider{entered: entered})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var turnErr error
	go func() {
		defer close(done)
		_, turnErr = runSavedRestartTurn(ctx, al, sid)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("real turn did not exit after test cancellation")
		}
	})
	select {
	case <-entered:
	case <-done:
		t.Fatalf("turn returned before reaching the scripted model: %v", turnErr)
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not reach the scripted model")
	}

	outcome, err := al.RequestCancel(t.Context(), CancelScope{SessionID: sid, TurnOnly: true},
		CancelCanceller{UserID: "test-user", Channel: "webchat"}, CancelHooks{})
	require.NoError(t, err)
	require.True(t, outcome.Fired, "Stop must reach the active turn")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not exit after Stop")
	}
	if turnErr != nil {
		require.ErrorIs(t, turnErr, context.Canceled)
	}

	store := al.GetSessionStore()
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	var stopped []string
	for _, entry := range entries {
		if entry.Type == session.EntryTypeTurnCancelled {
			stopped = append(stopped, entry.TurnID)
		}
	}
	require.NotEmpty(t, outcome.TurnID)
	require.Equal(t, []string{outcome.TurnID}, stopped, "Stop must have written the current turn's cancel record")
	replies := restartAssistantReplies(t, store, sid)
	require.Len(t, replies, 1, "the stopped turn had no assistant text")
	assert.Equal(t, restartOldReply, replies[0].Content)
	assert.False(t, replies[0].Truncated, "Stop on the empty new turn must not mark the old complete answer")
	assert.Empty(t, replies[0].TruncationReason)
}

func TestTurnNumberWithoutBootCounterRetainsLegacyForm(t *testing.T) {
	al := &AgentLoop{}
	require.Equal(t, "sample-agent-turn-1", al.newTurnEventScope(restartTestAgent, "test-chat").turnID)
}

// Keep only the model scripted. Both loops use the same files but the first
// loop closes before the second opens them, just as with a process restart.
func restartSavedTurnChat(t *testing.T, next providers.LLMProvider) (*AgentLoop, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	first, closeFirst := openSavedTurnBoot(t, home, restartTurnProvider{reply: restartOldReply})
	store := first.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", restartTestAgent)
	require.NoError(t, err)
	reply, err := runSavedRestartTurn(t.Context(), first, meta.ID)
	require.NoError(t, err)
	require.Equal(t, restartOldReply, reply)
	closeFirst()

	second, _ := openSavedTurnBoot(t, home, next)
	require.NotSame(t, store, second.GetSessionStore(), "the second boot must reopen the saved chat rather than reuse a store object")
	return second, meta.ID
}

func openSavedTurnBoot(t *testing.T, home string, provider providers.LLMProvider) (*AgentLoop, func()) {
	t.Helper()
	const model = "test-model"
	cfg := &config.Config{Agents: config.AgentsConfig{
		Defaults: config.AgentDefaults{Home: home, DefaultModel: config.DefaultModel{Model: model}, MaxTokens: 4096},
		List:     []config.AgentConfig{{ID: restartTestAgent, Home: home}},
	}}
	messages := bus.NewMessageBus()
	t.Cleanup(messages.Close)
	al := mustNewAgentLoop(t, cfg, messages, provider)
	closeLoop := sync.OnceFunc(al.Close)
	t.Cleanup(closeLoop)
	boot := session.NewBootEpochStore(home)
	_, err := boot.Mint()
	require.NoError(t, err)
	al.SetBootEpochStore(boot)
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")),
		session.NewLifecycleStore(filepath.Join(home, "session_lifecycle")))
	return al, closeLoop
}

func runSavedRestartTurn(ctx context.Context, al *AgentLoop, sid string) (string, error) {
	return al.ProcessScheduled(ctx, restartTestAgent, sid, "Write a short answer.", "webchat", "test-chat")
}

func restartAssistantReplies(t *testing.T, store *session.UnifiedStore, sid string) []session.TranscriptEntry {
	t.Helper()
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	var replies []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Role == "assistant" && (entry.Type == "" || entry.Type == session.EntryTypeMessage) {
			replies = append(replies, entry)
		}
	}
	return replies
}

type restartTurnProvider struct {
	reply   string
	entered chan struct{}
}

func (p restartTurnProvider) GetDefaultModel() string { return "test-model" }

func (p restartTurnProvider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	if p.entered != nil {
		close(p.entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &providers.LLMResponse{Content: p.reply, FinishReason: "stop"}, nil
}
