package agent

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Notifications spec §13.8.5 row B7: a message that cannot be saved has the
// typed code reply_not_saved (attribution: ambiguous) with a sentence for each
// stage. "Wasn't sent" is true only when the first message of a turn is refused
// before any work ran (wording W9, §13.8.3). When a steering message cannot be
// saved after earlier work ran, the line says the turn stopped without acting on
// it and that earlier steps may already have run (#1604).
//
// The chat sentences are read from the catalogue (no hand copies of a main
// sentence: pkg/api/generated's guard); the neutral forms are written out. The
// steering sentence and its neutral form differ only in who stopped.
var (
	b7NotSent  = generated.LLMErrorMessageVariants["reply_not_saved"]["not_sent"]
	b7Steering = generated.LLMErrorUserMessages["reply_not_saved"]
)

const (
	b7NotSentNeutral  = "The message could not be saved, so it was not sent. Try sending it again."
	b7SteeringShared  = "stopped without acting on it. Earlier steps may already have run. Try sending it again."
	b7SteeringNeutral = "The message could not be saved, so the agent " + b7SteeringShared
)

// b7ChatLine is what the web chat shows for a failure line (notifications spec
// §11.4 item 4): the message when it is marked as assembled, otherwise the
// code's catalogue sentence.
func b7ChatLine(code, message string, assembled bool) string {
	if assembled && message != "" {
		return message
	}
	return generated.LLMErrorUserMessages[code]
}

// b7OnlyError returns the one live error event and the one saved error record.
func b7OnlyError(t *testing.T, h *wu22Harness) (generated.LLMError, session.TranscriptEntry) {
	t.Helper()
	h.mu.Lock()
	var payloads []ErrorPayload
	for _, event := range h.events {
		if payload, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError {
			payloads = append(payloads, payload)
		}
	}
	h.mu.Unlock()
	require.Len(t, payloads, 1, "one error line")

	entries, err := h.store.ReadTranscript(h.sid)
	require.NoError(t, err)
	var saved []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Status == "error" {
			saved = append(saved, entry)
		}
	}
	require.Len(t, saved, 1, "one saved error record")
	return WireLLMError(payloads[0]), saved[0]
}

// requireModelWriteFailure proves the refusal came from the blocked model
// write, not from another part of the harness.
func requireModelWriteFailure(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var cause *os.PathError
	require.ErrorAs(t, err, &cause, "the blocked model write is the cause")
	require.Contains(t, cause.Path, "ordinal_rows.log")
}

// The steps b7AdmissionFaultStore records.
const (
	b7HistoryRead       = "history read"
	b7HistoryReadFailed = "history read failed"
	b7PersonSaveFailed  = "save of the person's message failed"
	b7PersonSaveWorked  = "save of the person's message succeeded"
)

// b7AdmissionFaultStore is the real session store with one fault: the first save
// of the person's message fails on the real write path (the model index is
// blocked for that one call only). Everything else, every read included, is the
// real store. It records in order the history reads of context assembly and that
// save, so the test can tell which of the two failed.
type b7AdmissionFaultStore struct {
	*session.UnifiedStore
	t      *testing.T
	person string // the content of the person's message

	mu    sync.Mutex
	fired bool
	steps []string
}

func (s *b7AdmissionFaultStore) record(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, step)
}

func (s *b7AdmissionFaultStore) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.steps)
}

// WindowView is the checked history read of context assembly.
func (s *b7AdmissionFaultStore) WindowView(ctx context.Context, key string) (session.WindowView, error) {
	view, err := s.UnifiedStore.WindowView(ctx, key)
	if err != nil {
		s.record(b7HistoryReadFailed)
	} else {
		s.record(b7HistoryRead)
	}
	return view, err
}

func (s *b7AdmissionFaultStore) AppendModelMessage(
	ctx context.Context, key string, in session.ModelAppend,
) (session.ModelSlot, session.WindowView, error) {
	s.mu.Lock()
	fire := !s.fired && in.Message.Role == "user" && in.Message.Content == s.person
	s.fired = s.fired || fire
	s.mu.Unlock()
	if !fire {
		return s.UnifiedStore.AppendModelMessage(ctx, key, in)
	}
	restore := wu22BlockModelWrite(s.t, s.UnifiedStore, key)
	slot, view, err := s.UnifiedStore.AppendModelMessage(ctx, key, in)
	restore()
	if err != nil {
		s.record(b7PersonSaveFailed)
	} else {
		s.record(b7PersonSaveWorked)
	}
	return slot, view, err
}

func TestMessageNotSavedAtAdmissionSaysItWasNotSent(t *testing.T) {
	provider := &wu22FinalWriteProvider{}
	h := wu22NewHarness(t, provider)
	realStore, ok := h.agent.Sessions.(*session.UnifiedStore)
	require.True(t, ok, "SETUP: the agent saves to the real session store")
	store := &b7AdmissionFaultStore{UnifiedStore: realStore, t: t, person: h.ts.userMessage}
	h.agent.Sessions = store
	_, err := h.al.runTurn(context.Background(), h.ts)
	requireModelWriteFailure(t, err)
	assert.Equal(t, 0, provider.calls, "no model call: nothing had run")

	// The history was read, then the save failed: the refusal is at the save
	// point, not in the read that builds the context.
	steps := store.recorded()
	require.NotContains(t, steps, b7HistoryReadFailed, "every history read works: %v", steps)
	read, save := slices.Index(steps, b7HistoryRead), slices.Index(steps, b7PersonSaveFailed)
	require.GreaterOrEqual(t, read, 0, "the history was read: %v", steps)
	require.GreaterOrEqual(t, save, 0, "the save of the person's message was tried and failed: %v", steps)
	assert.Less(t, read, save, "the history read comes before the failed save: %v", steps)

	live, saved := b7OnlyError(t, h)
	assert.Equal(t, "reply_not_saved", live.Code, "live code")
	assert.Equal(t, "ambiguous", string(generated.LLMErrorUserAttributions["reply_not_saved"]), "attribution")
	assembled := live.MessageAssembled != nil && *live.MessageAssembled
	assert.Equal(t, b7NotSent, b7ChatLine(live.Code, live.Message, assembled), "live chat line")
	assert.Equal(t, "reply_not_saved", saved.ErrorCode, "saved code")
	assert.Equal(t, b7NotSent, b7ChatLine(saved.ErrorCode, saved.Content, saved.ProviderMessage),
		"chat line after a reload")
	// Notifications spec §13.8.4: the published reply carries the same copy,
	// the task and notification body its neutral form.
	assert.Equal(t, b7NotSent, userVisibleTurnError(err), "published reply")
	assert.Equal(t, b7NotSentNeutral, turnErrorUserText(err), "task and notification body")
}

func TestSteeringMessageNotSavedSaysItStoppedAndEarlierStepsMayHaveRun(t *testing.T) {
	h := wu22NewHarness(t, wu22HealthyProvider())
	// An earlier tool round already ran and is saved.
	for _, earlier := range []providers.Message{
		{Role: "user", Content: "WU22 input"},
		{Role: "assistant", Content: "Reading the folder.", ToolCalls: []providers.ToolCall{{
			ID: "b7-earlier-call", Type: "function",
			Function: &providers.FunctionCall{Name: "read_file", Arguments: `{"path":"notes.md"}`},
		}}},
		{Role: "tool", ToolCallID: "b7-earlier-call", Content: "notes"},
	} {
		require.NoError(t, h.ts.agent.Sessions.AddFullMessage(h.sid, earlier))
	}
	h.ts.setIteration(1)
	_, _, err := h.al.enqueueSteeringMessage(h.ts.sessionKey, h.agent.ID,
		providers.Message{Role: "user", Content: "Also check the second folder."}, "")
	require.NoError(t, err)

	ri := h.responseStage().rq.ri
	restore := wu22BlockModelWrite(t, h.store, h.sid)
	flow := ri.beginIteration()
	restore()
	require.Equal(t, agentLoopRunTurnIterationReturn, flow, "the refused steering message ends the turn")
	requireModelWriteFailure(t, ri.ret1)
	assert.Equal(t, TurnEndStatusError, ri.turnStatus)

	live, saved := b7OnlyError(t, h)
	assert.Equal(t, "reply_not_saved", live.Code, "live code")
	assert.Equal(t, "ambiguous", string(generated.LLMErrorUserAttributions["reply_not_saved"]), "attribution")
	assembled := live.MessageAssembled != nil && *live.MessageAssembled
	assert.Equal(t, b7Steering, b7ChatLine(live.Code, live.Message, assembled), "live chat line")
	assert.Equal(t, "reply_not_saved", saved.ErrorCode, "saved code")
	assert.Equal(t, b7Steering, b7ChatLine(saved.ErrorCode, saved.Content, saved.ProviderMessage),
		"chat line after a reload")
	assert.Equal(t, b7Steering, userVisibleTurnError(ri.ret1), "published reply")
	assert.Equal(t, b7SteeringNeutral, turnErrorUserText(ri.ret1), "task and notification body")
	assert.True(t, strings.HasSuffix(b7Steering, "so I "+b7SteeringShared),
		"the chat sentence %q says the agent stopped, like its neutral form", b7Steering)
}
