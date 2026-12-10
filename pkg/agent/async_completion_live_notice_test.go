package agent

// P6 visual-audit follow-up F-b (#2059): the gray "Background session …
// finished" line a background completion persists must also reach a LIVE
// webchat tab, as the same replay_message system row a page reload renders.
// On e305184d1 the line reached the transcript only (handleAsyncResult's
// webchat branch persisted it; the webchat outbound fallback dropped it on
// the originating turn's stale streamed flag), so it appeared exclusively
// after a reload.
//
// RED on e305184d1: no ErrorPayload.ChatNotice event exists on this path, so
// the notice wait below times out. GREEN adds emitAsyncFeedbackChatNotice:
// the persisted entry rides the existing ErrorPayload.ChatNotice event, whose
// gateway half (hubError publishing a well-formed notice exactly once through
// the session hub) is existing transport, not asserted here.
//
// Real chain, no simulation: real AgentLoop, real *tools.ExecTool, real
// webchat turn (programsBackgroundFixture), real background child, real
// transcript store. The notifier observer is the deterministic barrier
// (S73's technique): it fires inside AsyncNotifier.Notify, which
// handleAsyncResult reaches only AFTER its publish/persist branch completed.

import (
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackgroundCompletion_PersistsAndPublishesLiveChatNotice(t *testing.T) {
	f, sid, events := programsBackgroundFixture(t, programsBackgroundSentinel)

	notices := make(chan ErrorPayload, 8)
	f.al.SetEventSyncTap(func(event Event) {
		if event.Kind != EventKindError {
			return
		}
		payload, ok := event.Payload.(ErrorPayload)
		if !ok || payload.ChatNotice == nil {
			return
		}
		notices <- payload
	})
	t.Cleanup(func() { f.al.SetEventSyncTap(nil) })

	// The real dispatch turn starts a real background child with default
	// feedback (NOT suppressed — the ordinary handleAsyncResult branch).
	programsStartBackground(t, f, sid, "fb-live-start", "sleep 1; echo FB_LIVE_NOTICE_MARKER")

	// Deterministic barrier: when this returns, handleAsyncResult's
	// publish/persist branch has already completed.
	completion := programsCompletion(t, events, sid)
	require.Contains(t, completion.Content, "finished (exit code 0)",
		"instrument: the real child finished successfully")
	require.Contains(t, completion.Content, "FB_LIVE_NOTICE_MARKER",
		"instrument: the real child's output reached the callback")

	// F-b: the persisted system row must ALSO go out live. Wait for the
	// notice belonging to THIS session, draining any unrelated error event
	// so a stray ChatNotice elsewhere cannot stand in for this one.
	var notice ErrorPayload
	found := false
	deadline := time.After(3 * time.Second)
	for !found {
		select {
		case payload := <-notices:
			if payload.SessionID == sid && payload.Stage == "async_tool_feedback" {
				notice, found = payload, true
			}
		case <-deadline:
			t.Fatal("no live chat notice for the background completion — " +
				"the finish line cannot reach a live tab (F-b); it lands in the transcript only and shows after a reload")
		}
	}

	frame := notice.ChatNotice
	assert.Equal(t, sid, frame.SessionId, "the notice is routed by the originating transcript session")
	assert.Equal(t, string(generated.WsFrameTypeReplayMessage), frame.Type,
		"the existing system-row frame — no new wire type (Hard Constraint #8)")
	assert.Equal(t, "system", frame.Role)
	require.NotNil(t, frame.Id,
		"hubError requires a non-empty id; the SPA dedups the live row against the reloaded one by it")
	require.NotEmpty(t, *frame.Id)
	assert.Contains(t, frame.Content, "Background session")
	assert.Contains(t, frame.Content, "finished (exit code 0)")
	assert.Contains(t, frame.Content, "FB_LIVE_NOTICE_MARKER")

	// The live frame and the persisted row are ONE entry: same id, same content.
	entries, err := f.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	var persisted *session.TranscriptEntry
	for i := range entries {
		if entries[i].ID == *frame.Id {
			persisted = &entries[i]
			break
		}
	}
	require.NotNil(t, persisted, "the live frame's id must be the persisted entry's id")
	assert.Equal(t, session.EntryTypeSystem, persisted.Type)
	assert.Equal(t, "system", persisted.Role)
	assert.Equal(t, frame.Content, persisted.Content,
		"the live row and the reloaded row must carry identical text")

	// Exactly one notice for exactly one completion.
	select {
	case extra := <-notices:
		t.Fatalf("the completion must publish exactly one chat notice; got a second: %+v", extra.ChatNotice)
	case <-time.After(300 * time.Millisecond):
	}
}
