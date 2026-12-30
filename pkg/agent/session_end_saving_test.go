package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// newSessionEndSavingLoop builds a real loop with a real shared session store.
func newSessionEndSavingLoop(t *testing.T, autoRecap bool, provider providers.LLMProvider) (*AgentLoop, *session.UnifiedStore) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Agents.Defaults.AutoRecapEnabled = autoRecap
	cfg.Agents.Defaults.DefaultModel.Model = "test-model"
	cfg.Agents.List = []config.AgentConfig{{ID: "mia", Name: "Mia"}}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(func() { al.Close() })

	store, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	store.SetStatsFlushInterval(time.Hour)
	al.sharedSessionStore = store
	return al, store
}

func sessionEndNewChat(t *testing.T, store *session.UnifiedStore) string {
	t.Helper()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	return meta.ID
}

func sessionEndInChatFolder(store *session.UnifiedStore, sessionID, baseName string) func(string) bool {
	t.Helper()
	dir := filepath.Clean(filepath.Join(store.BaseDir(), sessionID))
	return func(name string) bool {
		clean := filepath.Clean(name)
		return filepath.Dir(clean) == dir && filepath.Base(clean) == baseName
	}
}

// Closing a session must wait for a pending chat save before returning.
func TestCloseSessionWaitsForPendingChatSave(t *testing.T) {
	al, store := newSessionEndSavingLoop(t, false, &mockProvider{})
	sid := sessionEndNewChat(t, store)

	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	entered := make(chan struct{})
	var enteredOnce sync.Once

	matchesTranscript := sessionEndInChatFolder(store, sid, "transcript.jsonl")
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if matchesTranscript(f.Name()) {
			enteredOnce.Do(func() { close(entered) })
			<-gate
		}
		return syncFn()
	})

	_, err := store.AppendTranscriptAddressedContext(session.TurnWaitsLater, sid, session.TranscriptEntry{
		ID: "close-held-line", Role: "user", AgentID: "mia", Content: "line held across close", Timestamp: time.Now().UTC(),
	})
	require.NoError(t, err, "SETUP: the opted-in write returns while its confirmation is held")
	select {
	case <-entered:
	case <-time.After(savAGuard):
		t.Fatal("SETUP: the held transcript confirmation was never reached through the real sync seam")
	}

	closed := make(chan struct{})
	go func() {
		al.CloseSession(sid, "idle")
		close(closed)
	}()

	select {
	case <-closed:
		t.Fatal("CloseSession returned while the chat's save was still unconfirmed")
	case <-time.After(savAWindow):
	}

	releaseGate()
	select {
	case <-closed:
	case <-time.After(savAGuard):
		t.Fatal("CloseSession did not return after the chat's save was confirmed")
	}

	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "line held across close", entries[0].Content)
}

// A refused chat save at close logs the warning and returns before the stats
// flush and the recap claim, so no summary runs on unconfirmed content.
func TestCloseSessionRefusedSaveLogsWarningAndSkipsRecap(t *testing.T) {
	provider := &scriptedProvider{responseBody: "recap text"}
	al, store := newSessionEndSavingLoop(t, true, provider)
	sid := sessionEndNewChat(t, store)

	refusal := errors.New("planted close save refusal")
	matchesTranscript := sessionEndInChatFolder(store, sid, "transcript.jsonl")
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if matchesTranscript(f.Name()) {
			return refusal
		}
		return syncFn()
	})

	_, err := store.AppendTranscriptAddressedContext(session.TurnWaitsLater, sid, session.TranscriptEntry{
		ID: "close-refused-line", Role: "user", AgentID: "mia", Content: "line refused at close", Timestamp: time.Now().UTC(),
	})
	require.NoError(t, err, "SETUP: the opted-in write returns before its confirmation is attempted")

	waitErr := store.WaitSavedIfPresent(context.Background(), sid)
	require.Error(t, waitErr, "SETUP: the refused write must latch as unconfirmed")
	require.True(t, session.IsChatSaveRefused(waitErr), "SETUP: the unconfirmed error must be the chat-save refusal: %v", waitErr)

	logs := captureDefaultSlog(t, slog.LevelWarn)
	al.CloseSession(sid, "idle")

	logText := logs.String()
	assert.Contains(t, logText, "session_end: chat could not be confirmed at close",
		"a refused save at close must log the warning; logs: %s", logText)
	assert.Contains(t, logText, sid, "the warning must name the chat")
	assert.Contains(t, logText, "idle", "the warning must name the close trigger")

	_, claimed := al.claimedCloseSessions.Load(sid)
	assert.False(t, claimed, "a refused save must skip the recap claim so no summary step runs")
	_, hasStats := u17bReadStatsMessageCount(t, store, sid)
	assert.False(t, hasStats, "a refused save at close must skip the forced stats flush/evict path")
	provider.mu.Lock()
	calls := provider.callCount
	provider.mu.Unlock()
	assert.Zero(t, calls, "a refused save at close must not run a recap model call")
}

// A refused discarded-input label save after Stop must be reported as a
// session_save error on the stop.discard trace path.
func TestStopRefusedDiscardLabelSaveIsReported(t *testing.T) {
	tool := &savAInterruptibleTool{name: "saving_discard_refusal_tool", started: make(chan struct{}), ctxDone: make(chan struct{})}
	provider := &savAToolCallProvider{toolName: tool.name}
	al, busRef, sessionID := savANewToolAgentHarness(t, provider, tool)
	store := al.GetSessionStore()
	require.NotNil(t, store)

	events := make(chan Event, 64)
	al.SetEventSyncTap(func(evt Event) {
		select {
		case events <- evt:
		default:
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	refusal := errors.New("planted disposition confirmation refusal")
	refused := make(chan struct{})
	var hitOnce sync.Once
	matchesDisposition := sessionEndInChatFolder(store, sessionID, "input_dispositions.jsonl")
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		if matchesDisposition(f.Name()) {
			hitOnce.Do(func() { close(refused) })
			return refusal
		}
		return syncFn()
	})

	savAPublishUserMessage(t, busRef, sessionID, "run the waiting tool")
	savAWaitChan(t, tool.started, 10*time.Second, "the running tool did not start")

	live := al.liveTurnForSession(sessionID)
	require.NotNil(t, live, "SETUP: the running tool's turn must be live")
	scope := live.sessionKey
	if scope == "" {
		scope = "agent:mia:session:" + sessionID
	}
	_, _, eerr := al.enqueueHumanSteeringMessage(scope, "mia",
		providers.Message{Role: "user", Content: "typed while the tool runs"}, "typed-refused-1")
	require.NoError(t, eerr, "SETUP: the typed message must wait in the session's queue")

	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "saving-discard-refusal-user"},
		Channel:   "web",
	})
	require.NoError(t, stopErr, "SETUP: Stop must be accepted")
	savAWaitChan(t, tool.ctxDone, savAGuard, "the running tool was not interrupted after Stop")

	// Wait for the error event that reports the refused label save.
	deadline := time.Now().Add(savAGuard)
	for {
		select {
		case evt := <-events:
			if evt.Kind != EventKindError {
				continue
			}
			payload, ok := evt.Payload.(ErrorPayload)
			if !ok || payload.SessionID != sessionID {
				continue
			}
			select {
			case <-refused:
			default:
				t.Fatal("an error event was emitted before the disposition confirmation seam was reached")
			}
			assert.Equal(t, "session_save", payload.Stage, "the refused label save must be reported as a session_save error")
			assert.Equal(t, "stop.discard", evt.Meta.TracePath, "the error must carry the stop.discard trace path")
			assert.Equal(t, sessionID, evt.Meta.SessionKey, "the error event must name the stopped session")
			assert.Equal(t, sessionID, payload.SessionID, "the payload must name the stopped session")
			assert.NotEmpty(t, payload.Message, "the error event must carry a person-facing message")
			assert.NotEmpty(t, payload.Code, "the error event must carry a typed error code")
			return
		case <-time.After(time.Until(deadline)):
			seamReached := false
			select {
			case <-refused:
				seamReached = true
			default:
			}
			t.Fatalf("no session_save / stop.discard error event was emitted after the refused discarded-input label save (seam reached: %v)", seamReached)
		}
	}
}
