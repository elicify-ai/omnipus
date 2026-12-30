package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	restartCutQuestion1604 = "What should I pack for a day hike?"
	restartCutPartial1604  = "Start with water and a map."
	restartCutCode1604     = "turn_canceled"
)

var restartCutText1604 = UserMessageForCode(CodeTurnCanceled)

type restartCutProvider1604 struct {
	partial string
	entered chan bool
	release <-chan struct{}
}

func (*restartCutProvider1604) GetDefaultModel() string { return "test-model" }

func (*restartCutProvider1604) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return nil, errors.New("test provider requires the streaming path")
}

func (p *restartCutProvider1604) ChatStream(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any, onChunk func(string), _ providers.OnToolCallProgress) (*providers.LLMResponse, error) {
	if p.partial != "" {
		onChunk(p.partial)
	}
	questionSeen := false
	for _, msg := range messages {
		if msg.Role == "user" && strings.Contains(msg.Content, restartCutQuestion1604) {
			questionSeen = true
			break
		}
	}
	select {
	case p.entered <- questionSeen:
	case <-ctx.Done():
	}
	<-ctx.Done()
	if p.release != nil {
		<-p.release
	}
	return nil, ctx.Err()
}

// The stream sink writes only on Finalize, using the bytes delivered by the loop.
// It never saves or publishes a Stop notice.
type restartCutStream1604 struct {
	store     *session.UnifiedStore
	sessionID string
	chatID    string
	bodyMu    sync.Mutex
	body      strings.Builder
	afterSave func()
}

func (s *restartCutStream1604) GetStreamer(_ context.Context, channel, chatID, sessionID string) (bus.Streamer, bool) {
	if channel != "webchat" || chatID != s.chatID || sessionID != s.sessionID {
		return nil, false
	}
	return s, true
}

func (s *restartCutStream1604) Update(_ context.Context, delta string) error {
	s.bodyMu.Lock()
	defer s.bodyMu.Unlock()
	s.body.WriteString(delta)
	return nil
}

func (s *restartCutStream1604) streamedText() string {
	s.bodyMu.Lock()
	defer s.bodyMu.Unlock()
	return s.body.String()
}

func (*restartCutStream1604) Cancel(context.Context) {}

func (s *restartCutStream1604) SetBeforeDone(fn func()) { s.afterSave = fn }

func (s *restartCutStream1604) Finalize(_ context.Context, finalContent string) error {
	body := s.streamedText()
	if body == "" {
		body = finalContent
	}
	if body != "" {
		if err := s.store.AppendTranscriptStrict(s.sessionID, session.TranscriptEntry{
			ID: "streamed-answer", Type: session.EntryTypeMessage, Role: "assistant",
			Content: body, AgentID: testDefaultAgentID, Timestamp: time.Now().UTC(),
		}); err != nil {
			return err
		}
	}
	if s.afterSave != nil {
		s.afterSave()
	}
	return nil
}

func TestRestartCutToldOnce1604(t *testing.T) {
	for _, row := range []struct {
		name     string
		partial  string
		userStop bool
		shutdown bool
	}{
		{name: "shutdown_before_text_leaves_question_without_stop_notice", shutdown: true},
		{name: "shutdown_after_text_keeps_partial_without_stop_notice", partial: restartCutPartial1604, shutdown: true},
		{name: "stop_without_shutdown_saves_and_sends_one_notice", userStop: true},
		{name: "stop_then_shutdown_keeps_one_saved_stop_notice", userStop: true, shutdown: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			checkRestartCut1604(t, row.partial, row.userStop, row.shutdown)
		})
	}
}

func checkRestartCut1604(t *testing.T, partial string, userStop, shutdown bool) {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	provider := &restartCutProvider1604{partial: partial, entered: make(chan bool, 1)}
	var releaseOnce sync.Once
	release := func() {}
	if userStop && shutdown {
		gate := make(chan struct{})
		provider.release = gate
		release = func() { releaseOnce.Do(func() { close(gate) }) }
	}
	al, msgBus := newChatTargetAskUserLoop(t, provider)
	installTestSessionLauncher(t, al)
	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err, "create chat")
	const questionID = "hike-question"
	// Web chat saves the input before publishing its inbound envelope.
	require.NoError(t, store.AppendTranscriptStrict(meta.ID, session.TranscriptEntry{
		ID: questionID, Type: session.EntryTypeMessage, Role: "user", Content: restartCutQuestion1604,
		AgentID: testDefaultAgentID, Timestamp: time.Now().UTC(),
	}), "save the inbound question")
	msg := bus.InboundMessage{
		Channel: "webchat", ChatID: "webchat:restart-cut-1604", SessionID: meta.ID,
		Content: restartCutQuestion1604, TranscriptEntryID: questionID,
		Provenance: joborigin.Web, Sender: bus.SenderInfo{CanonicalID: "webchat_user"},
		GatewayUserID: "fixture-account", UserInitiated: true, OperatorPrompt: true,
		Metadata: map[string]string{"agent_id": testDefaultAgentID},
	}
	stream := &restartCutStream1604{store: store, sessionID: meta.ID, chatID: msg.ChatID}
	msgBus.SetStreamDelegate(stream)

	var errorMu sync.Mutex
	var liveErrors []Event
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindError {
			errorMu.Lock()
			liveErrors = append(liveErrors, event)
			errorMu.Unlock()
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	var runErr error
	go func() {
		runErr = al.Run(runCtx)
		close(runDone)
	}()
	t.Cleanup(func() {
		cancelRun()
		release()
		select {
		case <-runDone:
			assert.NoError(t, runErr, "loop run")
		case <-time.After(busWaitBudget):
			t.Error("loop did not return during cleanup")
		}
	})
	ctx, cancelWait := context.WithTimeout(context.Background(), busWaitBudget)
	defer cancelWait()
	require.NoError(t, msgBus.PublishInbound(ctx, msg), "publish the full chat message")
	select {
	case questionSeen := <-provider.entered:
		require.True(t, questionSeen, "the streaming request must contain the sent question")
	case <-runDone:
		t.Fatalf("loop returned before provider entry: %v", runErr)
	case <-ctx.Done():
		t.Fatal("turn never reached the streaming provider")
	}
	assert.Equal(t, partial, stream.streamedText(), "streamed text before interruption")

	scope, _, routed := al.resolveSteeringTarget(msg)
	require.True(t, routed, "resolve the running chat's worker scope")
	value, found := al.sessionWorkers.Load(scope)
	require.True(t, found, "the provider must be running in a real session worker")
	worker, ok := value.(*sessionWorker)
	require.True(t, ok && worker.inTurn.Load(), "the worker must still be in the turn")

	if userStop {
		fired, _, stopErr := al.StopSessionTurn(ctx, meta.ID, msg.GatewayUserID, "web")
		require.NoError(t, stopErr, "Stop the live chat turn")
		require.True(t, fired, "Stop must claim the live turn, not arm a future turn")
	}
	if shutdown {
		al.Stop()
		if userStop {
			// Hold the provider return until both interruptions have reached the turn.
			select {
			case <-worker.ctx.Done():
				release()
			case <-ctx.Done():
				t.Fatal("loop Stop did not cancel the worker after the requested Stop")
			}
		}
		select {
		case <-worker.done:
		case <-ctx.Done():
			t.Fatal("loop Stop did not drain the live chat worker")
		}
	} else {
		require.Eventually(t, func() bool { return !worker.inTurn.Load() }, busWaitBudget, 10*time.Millisecond,
			"the requested Stop did not finish while the loop was still running")
	}

	reopened, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err, "reopen the transcript store")
	t.Cleanup(func() { assert.NoError(t, reopened.Close(), "close the reopened store") })
	entries, err := reopened.ReadTranscript(meta.ID)
	require.NoError(t, err, "read the saved transcript after the turn ends")
	checkRestartCutEntries1604(t, entries, partial, userStop)

	errorMu.Lock()
	events := append([]Event(nil), liveErrors...)
	errorMu.Unlock()
	checkRestartCutEvents1604(t, events, meta.ID, userStop)
}

func checkRestartCutEntries1604(t *testing.T, entries []session.TranscriptEntry, partial string, userStop bool) {
	t.Helper()
	require.NotEmpty(t, restartCutText1604, "instrument: the Stop catalogue sentence is not empty")
	var codeCount, textCount int
	type line struct{ role, text string }
	var visible []line
	for _, entry := range entries {
		if entry.ErrorCode == restartCutCode1604 {
			codeCount++
			assert.Equal(t, restartCutText1604, entry.Content, "the saved Stop code and copy must be on the same entry")
		}
		if strings.Contains(entry.Content, restartCutText1604) {
			textCount++
		}
		// These records are not visible chat lines.
		if entry.ViewMembership == session.ViewMembershipModel || entry.Type == session.EntryTypeModelRef ||
			entry.Type == session.EntryTypeToolCallEffect || entry.Type == session.EntryTypeTurnCancelled {
			continue
		}
		visible = append(visible, line{entry.Role, entry.Content})
	}
	if userStop {
		assert.Equal(t, 1, codeCount, "saved Stop entries by error_code")
		assert.Equal(t, 1, textCount, "saved Stop entries by displayed text")
		return
	}
	assert.Zero(t, codeCount, "shutdown must not save a turn_canceled error entry")
	assert.Zero(t, textCount, "shutdown must not save the Stop sentence, even without the code")
	want := []line{{"user", restartCutQuestion1604}}
	if partial != "" {
		want = append(want, line{"assistant", partial})
	}
	assert.Equal(t, want, visible, "saved visible chat after shutdown")
}

func checkRestartCutEvents1604(t *testing.T, events []Event, sessionID string, userStop bool) {
	t.Helper()
	var stopErrors, stopSentences int
	for _, event := range events {
		payload, ok := event.Payload.(ErrorPayload)
		require.True(t, ok, "error event payload type: %T", event.Payload)
		replay := payload.ErrorNotice
		message := payload.Message
		if replay != nil {
			message = replay.Message
		}
		if strings.Contains(message, restartCutText1604) {
			stopSentences++
		}
		if payload.Code == restartCutCode1604 || (replay != nil && replay.Payload != nil && replay.Payload.LlmError.Code == restartCutCode1604) {
			stopErrors++
			assert.Equal(t, sessionID, payload.SessionID, "live Stop notice route")
			assert.Equal(t, restartCutText1604, message, "the live Stop code and copy must be on the same event")
		}
	}
	if userStop {
		assert.Equal(t, 1, stopErrors, "live turn_canceled error events")
		assert.Equal(t, 1, stopSentences, "live Stop sentence occurrences")
	} else {
		assert.Zero(t, stopErrors, "shutdown must not emit a live turn_canceled error")
		assert.Zero(t, stopSentences, "shutdown must not emit the live Stop sentence even without the code")
	}
}
