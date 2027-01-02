package gateway

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// The iteration-limit notice cannot be saved, so the turn ends without a final
// reply. The chat line says exactly that, live and after a reload: the sentence
// is marked as assembled, so the web chat shows it and not the code's main
// sentence (notifications spec §11.4 item 4, §13.8.5 row B21).
func TestIterationLimitSaveFailureSentenceSurvivesReload(t *testing.T) {
	const sentence = noFinalReplySentence
	h := newCeilingLiveHarness(t, 2, true)
	fault := &iterationNoticeFault{
		path:   filepath.Join(h.store.BaseDir(), h.sid, "transcript.jsonl"),
		backup: filepath.Join(t.TempDir(), "saved-transcript.jsonl"),
		scope:  "agent:mia:session:" + h.sid,
		// The earlier admitted cut must be confirmed before the file is
		// replaced; the obstruction is meant to fail the notice append.
		confirm: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return h.store.WaitSaved(ctx, h.sid)
		},
	}
	h.al.SetEventSyncTap(func(event agent.Event) {
		h.handler.hubSyncTap(event)
		fault.observe(event)
	})
	t.Cleanup(func() { assert.NoError(t, fault.restore()) })
	h.send(t, "Read the two notes.", 0)
	h.awaitTool(t, 0)
	h.tool.open(0)
	h.awaitTool(t, 1)
	h.tool.open(1)
	select {
	case <-h.outbound:
	case <-time.After(busDeliveryTimeout):
		t.Fatal("the failed turn produced no outbound disposition")
	}
	h.openRelay()
	select {
	case delivery := <-h.delivered:
		require.NoError(t, delivery.err)
	case <-time.After(busDeliveryTimeout):
		t.Fatal("failure-path outbound Send did not finish")
	}
	state := fault.snapshot()
	require.True(t, state.armed, "the notice append was obstructed")
	require.NoError(t, state.setupErr, "fault setup and recovery")
	require.True(t, state.restored, "the error record can be saved afterwards")
	require.Equal(t, 1, state.saveErrors, "one save failure")

	var live []generated.ErrorFrame
	var seen []string
	for _, frame := range terminalAcceptanceCollect(t, h.conn) {
		if frame.Type != "error" {
			continue
		}
		var notice generated.ErrorFrame
		require.NoError(t, json.Unmarshal(frame.Raw, &notice))
		seen = append(seen, string(frame.Raw))
		if notice.Payload != nil && notice.Payload.LlmError.Code == "transcript_save_failed" {
			live = append(live, notice)
		}
	}
	require.Len(t, live, 1, "one live transcript_save_failed line; error frames seen: %v", seen)
	assert.Equal(t, sentence, live[0].Message, "live line")
	assert.Equal(t, sentence, live[0].Payload.LlmError.Message, "live payload text")
	flag := live[0].Payload.LlmError.MessageAssembled
	assert.True(t, flag != nil && *flag, "live payload: message_assembled")

	entries, err := h.store.ReadTranscript(h.sid)
	require.NoError(t, err)
	var saved []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Status == "error" && entry.ErrorCode == "transcript_save_failed" {
			saved = append(saved, entry)
		}
	}
	require.Len(t, saved, 1, "one saved transcript_save_failed record")

	replayed := buildReplayErrorFrame(h.sid, saved[0])
	require.NotNil(t, replayed.Payload)
	assert.Equal(t, sentence, replayed.Message, "reload line")
	assert.Equal(t, sentence, replayed.Payload.LlmError.Message, "reload payload text")
	reloadFlag := replayed.Payload.LlmError.MessageAssembled
	assert.True(t, reloadFlag != nil && *reloadFlag, "reload payload: message_assembled")
}
