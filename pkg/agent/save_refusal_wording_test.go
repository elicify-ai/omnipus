package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	refusalChatSentence = "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
	refusalNeutralText  = "This chat couldn't be saved. Repair the storage and restart Omnipus, then try again."
	refusalMainSentence = "This turn finished, but I couldn't save its final state. Recent messages may be missing from your history; check the answer above before repeating anything."
)

// refusalScreenText is the sentence the screen shows for one error payload: a
// marked assembled sentence is shown as sent, otherwise the code's main
// sentence is shown.
func refusalScreenText(p ErrorPayload) string {
	wire := WireLLMError(p)
	if wire.MessageAssembled != nil && *wire.MessageAssembled {
		return wire.Message
	}
	if wire.Code == string(CodeTranscriptSaveFailed) {
		return refusalMainSentence
	}
	return wire.Message
}

// refusalToolProvider asks for one tool call, then answers if called again.
// It holds its reply until releaseNow, so the turn writes nothing further
// while the test reads what was saved before the tool call (#2487).
type refusalToolProvider struct {
	toolName    string
	calls       atomic.Int32
	entered     chan struct{}
	enterOnce   sync.Once
	release     chan struct{}
	releaseOnce sync.Once
}

func (p *refusalToolProvider) releaseNow() {
	p.releaseOnce.Do(func() { close(p.release) })
}

func (p *refusalToolProvider) Chat(
	ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.enterOnce.Do(func() { close(p.entered) })
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if p.calls.Add(1) == 1 {
		fc := providers.FunctionCall{Name: p.toolName, Arguments: "{}"}
		return &providers.LLMResponse{
			ToolCalls: []providers.ToolCall{{ID: "refused_tool_start_call_1", Type: "function", Name: p.toolName, Function: &fc}},
		}, nil
	}
	return &providers.LLMResponse{Content: "the tool turn finished"}, nil
}

func (p *refusalToolProvider) GetDefaultModel() string { return "refusal-tool-mock" }

// refusalRecordingTool records whether its body ran and finishes at once.
type refusalRecordingTool struct {
	name string
	ran  atomic.Bool
}

func (t *refusalRecordingTool) Name() string { return t.name }
func (t *refusalRecordingTool) Description() string {
	return "a tool whose start receipt cannot be confirmed"
}
func (t *refusalRecordingTool) Scope() tools.ToolScope {
	return tools.ScopeGeneral
}
func (t *refusalRecordingTool) Category() tools.ToolCategory { return tools.CategoryCore }
func (t *refusalRecordingTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *refusalRecordingTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	t.ran.Store(true)
	return tools.NewToolResult("tool body finished")
}

// refusalSaveAndPublishUserMessage saves the person's message row before it is
// handed to the agent loop, as the web chat intake does (#2487), and publishes
// the inbound message naming that saved row.
func refusalSaveAndPublishUserMessage(
	t *testing.T, store *session.UnifiedStore, busRef *bus.MessageBus,
	sessionID, entryID, content string,
) {
	t.Helper()
	require.NoError(t, store.AppendTranscriptWithProvenance(sessionID, session.TranscriptEntry{
		ID:        entryID,
		Role:      "user",
		AgentID:   "mia",
		Content:   content,
		Timestamp: time.Now().UTC(),
	}, "saving-test-user"))
	require.NoError(t, busRef.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:           "webchat",
		Sender:            bus.SenderInfo{CanonicalID: "saving-test-user"},
		ChatID:            "saving-chat",
		Content:           content,
		SessionID:         sessionID,
		TranscriptEntryID: entryID,
		UserInitiated:     true,
		Metadata:          map[string]string{"agent_id": "mia"},
	}))
}

// A real turn calls a tool whose start receipt confirmation is refused: the
// person sees one error with the agreed sentence, the turn fails, the
// unconfirmed tool start is not part of the chat when read again, everything
// confirmed earlier remains, and the chat stays refused for the next write.
func TestRefusedToolStartConfirmationFailsTurnWithAgreedSentence(t *testing.T) {
	const toolCallID = "refused_tool_start_call_1"
	tool := &refusalRecordingTool{name: "refusal_recording_tool"}
	provider := &refusalToolProvider{
		toolName: tool.Name(), entered: make(chan struct{}), release: make(chan struct{}),
	}
	al, busRef, sessionID := savANewToolAgentHarness(t, provider, tool)
	t.Cleanup(provider.releaseNow)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	tap := newSavATurnEndTap(sessionID)
	var payloadsMu sync.Mutex
	var errorPayloads []ErrorPayload
	al.SetEventSyncTap(func(evt Event) {
		if evt.Kind == EventKindError {
			if p, ok := evt.Payload.(ErrorPayload); ok && p.SessionID == sessionID {
				payloadsMu.Lock()
				errorPayloads = append(errorPayloads, p)
				payloadsMu.Unlock()
			}
		}
		tap.tap(evt)
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	ledger := newSavALedger()
	ledger.install(store)
	tap.setLedger(ledger)
	refusal := errors.New("simulated disk refusal")
	var refusedOnce atomic.Bool
	reached := make(chan struct{})
	var reachedOnce sync.Once
	ledger.handle = func(call savACall, _ *os.File, nth int) error {
		if call.SessionID == sessionID && strings.Contains(call.Text, toolCallID) {
			if refusedOnce.CompareAndSwap(false, true) {
				reachedOnce.Do(func() { close(reached) })
				return refusal
			}
		}
		return nil
	}

	const savedUserEntryID = "refused-tool-start-user-message-1"
	const userMessageText = "run the recording tool"
	refusalSaveAndPublishUserMessage(t, store, busRef, sessionID, savedUserEntryID, userMessageText)
	savAWaitChan(t, provider.entered, 10*time.Second, "the turn never reached the model")
	confirmedBefore, beforeErr := store.ReadTranscript(sessionID)
	require.NoError(t, beforeErr)
	require.Len(t, confirmedBefore, 1,
		"SETUP: exactly the person's saved message is confirmed before the tool start")
	require.Equal(t, savedUserEntryID, confirmedBefore[0].ID,
		"SETUP: the confirmed row is the person's saved message")
	require.Equal(t, "user", confirmedBefore[0].Role,
		"SETUP: the confirmed row is the person's saved message")
	require.Equal(t, userMessageText, confirmedBefore[0].Content,
		"SETUP: the confirmed row is the person's saved message")
	provider.releaseNow()

	savAWaitChan(t, reached, 10*time.Second,
		"the tool start's disk confirmation was never reached through the store's confirmation path")
	status, _ := savAWaitTurnEnd(t, tap, 10*time.Second, "the refused tool turn never emitted its end signal")

	t.Logf("tool body ran: %t", tool.ran.Load())

	// The turn ends as failed, never completed.
	assert.Equal(t, TurnEndStatusError, status, "a turn whose tool start save is refused must end as failed")

	// The person sees exactly one error, with the agreed sentence.
	payloadsMu.Lock()
	gotPayloads := append([]ErrorPayload(nil), errorPayloads...)
	payloadsMu.Unlock()
	require.Len(t, gotPayloads, 1, "the person must be shown exactly one error for the refused save: %+v", gotPayloads)
	assert.Equal(t, refusalChatSentence, refusalScreenText(gotPayloads[0]),
		"the visible error sentence must be the agreed refusal sentence, not the code's main sentence")

	// The unconfirmed tool start is not shown as saved when the chat is read again.
	after, afterErr := store.ReadTranscript(sessionID)
	require.NoError(t, afterErr, "the confirmed part of the chat must still be readable")
	for i, entry := range after {
		assert.NotContains(t, entry.Content, toolCallID,
			"entry %d: the unconfirmed tool start must not be shown as saved", i)
		assert.NotEqual(t, toolCallID, entry.ID,
			"entry %d: the unconfirmed tool start's own record must not be shown as saved", i)
		for _, tc := range entry.ToolCalls {
			assert.NotEqual(t, session.ToolCallID(toolCallID), tc.ID,
				"entry %d: the unconfirmed tool start must not be shown as saved", i)
		}
	}

	// Everything confirmed earlier is still there at its position.
	require.GreaterOrEqual(t, len(after), len(confirmedBefore),
		"every entry confirmed before the refusal must still be readable")
	for i, want := range confirmedBefore {
		got := after[i]
		assert.Equal(t, want.ID, got.ID, "entry %d confirmed before the refusal must stay at its position", i)
		assert.Equal(t, want.Role, got.Role, "entry %d confirmed before the refusal must keep its role", i)
		assert.Equal(t, want.Content, got.Content, "entry %d confirmed before the refusal must keep its content", i)
	}

	// The chat stays refused for the next write.
	nextErr := store.AppendTranscriptStrict(sessionID, session.TranscriptEntry{
		ID: "write-after-refusal", Role: "user", AgentID: "mia",
		Content: "another message after the refusal", Timestamp: time.Now().UTC(),
	})
	require.Error(t, nextErr, "the refused chat must refuse the next write")
	assert.True(t, session.IsChatSaveRefused(nextErr), "the next write's error is the chat-save refusal")
}

// Outside the chat, after a refused save, the task result and the report to
// the parent agent use the neutral text, never the chat sentence.
func TestRefusedSaveOutsideChatUsesNeutralText(t *testing.T) {
	t.Run("task result", func(t *testing.T) {
		const answerText = "I have claimed completion."
		worker := newClaimingWorker(turnClaimMet("wrote report.md"))
		al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
		judge := &b6ScriptedJudge{metFromCall: 1}
		judgeInst.Provider = judge
		tk := newRunLoopTask(t, al, nil)

		store := al.GetSessionStore()
		require.NotNil(t, store)
		ledger := newSavALedger()
		ledger.install(store)
		ledger.handle = func(call savACall, _ *os.File, _ int) error {
			if strings.Contains(call.Text, answerText) {
				return errors.New("simulated disk refusal")
			}
			return nil
		}

		final := runTaskUntilTerminal(t, al, tk.ID, 1)

		assert.Equal(t, task.StatusFailed, final.Status, "a task whose save is refused ends Failed")
		assert.Contains(t, final.Result, refusalNeutralText,
			"the task result must use the neutral text outside the chat")
		assert.NotContains(t, final.Result, refusalChatSentence,
			"the task result must not use the chat refusal sentence")
	})

	t.Run("parent agent report", func(t *testing.T) {
		store, err := session.NewUnifiedStore(t.TempDir())
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)

		refusal := errors.New("simulated disk refusal")
		store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
			if filepath.Base(f.Name()) == "transcript.jsonl" {
				return refusal
			}
			return syncFn()
		})
		t.Cleanup(func() { store.SetSyncChatFileForTest(nil) })
		writeErr := store.AppendTranscriptStrict(meta.ID, session.TranscriptEntry{
			ID: "parent-report-refused", Role: "user", AgentID: "mia",
			Content: "a message whose save is refused", Timestamp: time.Now().UTC(),
		})
		require.True(t, session.IsChatSaveRefused(writeErr), "SETUP: a real refused confirmation error")

		outcome, state, reason := completionDisposition(turnResult{status: TurnEndStatusError}, writeErr, "")
		assert.Equal(t, steer.OutcomeFailed, outcome, "a refused save is a failed child completion")
		assert.Equal(t, session.LifecycleFailed, state)
		assert.Equal(t, "failed: "+refusalNeutralText, reason,
			"the parent report's failure reason must use the neutral text")

		record := &session.LifecycleRecord{SessionID: meta.ID, AgentID: "mia", Generation: 1}
		message, msgErr := (&AgentLoop{}).completionMessage(record, outcome, "", reason)
		require.NoError(t, msgErr)
		parentError, asErr := message.AsSessionMessageError()
		require.NoError(t, asErr, "a failed child completion is a SessionMessageError")
		assert.Contains(t, parentError.Text, refusalNeutralText,
			"the completion message delivered to the parent must use the neutral text")
		assert.NotContains(t, parentError.Text, refusalChatSentence,
			"the parent report must not carry the chat refusal sentence")
	})
}
