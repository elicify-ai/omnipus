package gateway

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	refusedConfirmationSentence = "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
	ordinaryTranscriptSentence  = "This turn finished, but I couldn't save its final state. Recent messages may be missing from your history; check the answer above before repeating anything."
)

// errorFrameLLMError pulls payload.llm_error out of one raw error frame.
func errorFrameLLMError(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var frame map[string]any
	require.NoError(t, json.Unmarshal(raw, &frame))
	require.Equal(t, "error", frame["type"], "the conversion produced an error frame")
	payload, ok := frame["payload"].(map[string]any)
	require.True(t, ok, "the error frame carries a payload")
	llm, ok := payload["llm_error"].(map[string]any)
	require.True(t, ok, "the error frame payload carries llm_error")
	return llm
}

// A refused confirmation reaches the screen through the gateway's real error
// conversion: the frame carries the agreed sentence, the transcript-save code
// and the assembled mark, so the screen shows that sentence.
func TestRefusedConfirmationErrorFrameCarriesSentenceAndMark(t *testing.T) {
	h, ch := pmHub(t)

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
		ID: "refused-confirmation-entry", Role: "user", AgentID: "mia",
		Content: "a message whose save is refused", Timestamp: time.Now().UTC(),
	})
	require.Error(t, writeErr, "SETUP: the strict write must be refused")
	require.True(t, session.IsChatSaveRefused(writeErr), "SETUP: a real refused confirmation error")

	llm := agent.TranslateTurnError(writeErr)
	payload := agent.ErrorPayload{
		Stage:     "session_save",
		Code:      string(llm.Code),
		Message:   llm.Message,
		SessionID: pmSessionID,
	}
	h.hubSyncTap(agent.Event{
		Kind:    agent.EventKindError,
		Meta:    agent.EventMeta{TurnID: "turn-refused-confirmation"},
		Payload: payload,
	})

	require.Len(t, ch, 1, "the error event produces exactly one frame")
	got := errorFrameLLMError(t, <-ch)
	assert.Equal(t, "transcript_save_failed", got["code"], "the code names the transcript save failure")
	assert.Equal(t, refusedConfirmationSentence, got["message"], "the frame carries the agreed refusal sentence")
	assert.Equal(t, true, got["message_assembled"], "the agreed sentence is marked as assembled so the screen shows it")
}

// Guard: an ordinary transcript save failure, not a refused confirmation,
// keeps today's sentence and stays unmarked.
func TestOrdinaryTranscriptSaveFailureFrameKeepsTodaysSentence(t *testing.T) {
	h, ch := pmHub(t)
	h.hubSyncTap(agent.Event{
		Kind: agent.EventKindError,
		Meta: agent.EventMeta{TurnID: "turn-ordinary-save-failure"},
		Payload: agent.ErrorPayload{
			Stage:     "settlement",
			Code:      string(agent.CodeTranscriptSaveFailed),
			Message:   ordinaryTranscriptSentence,
			SessionID: pmSessionID,
		},
	})

	require.Len(t, ch, 1, "the error event produces exactly one frame")
	got := errorFrameLLMError(t, <-ch)
	assert.Equal(t, "transcript_save_failed", got["code"])
	assert.Equal(t, ordinaryTranscriptSentence, got["message"], "an ordinary save failure keeps today's sentence")
	assert.NotEqual(t, true, got["message_assembled"], "an ordinary save failure is not the refused-confirmation sentence")
}
