package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

const refusedChatSentence = "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."

// refusalDrainFrames reads the frames a test connection has queued, waiting a
// short grace for the final enqueue of a synchronous handler.
func refusalDrainFrames(t *testing.T, wc *wsConn) []map[string]any {
	t.Helper()
	frames := make([]map[string]any, 0)
	for {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame), "gateway frame must be valid JSON")
			frames = append(frames, frame)
		case <-time.After(50 * time.Millisecond):
			return frames
		}
	}
}

func refusalErrorFrames(frames []map[string]any) []map[string]any {
	out := make([]map[string]any, 0)
	for _, frame := range frames {
		if frame["type"] == "error" {
			out = append(out, frame)
		}
	}
	return out
}

func refusalFrameTypes(frames []map[string]any) []string {
	out := make([]string, 0, len(frames))
	for _, frame := range frames {
		typ, _ := frame["type"].(string)
		out = append(out, typ)
	}
	return out
}

func refusalAssertNoActiveTurn(t *testing.T, frames []map[string]any, where string) {
	t.Helper()
	states := 0
	for _, frame := range frames {
		if frame["type"] != "session_state" {
			continue
		}
		states++
		_, namesTurn := frame["active_turn"]
		assert.False(t, namesTurn, "%s: session_state must not name an active turn for a refused chat", where)
	}
	assert.GreaterOrEqual(t, states, 1, "%s: the read must send session_state", where)
}

// A refused chat read again in full, by missed messages, or over REST names no
// active turn, and the next refused message never starts a turn and leaves the
// chat free (the error frame and the failed message status, nothing running).
func TestRefusedChatReadAgainNamesNoActiveTurnAndNextSendDoesNotWait(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	f := newAttachFixture(t, "refused-read-turn", "refused-read-message")
	ctx := context.Background()

	err := f.store.AppendTranscriptStrict(f.sid, session.TranscriptEntry{
		ID: "confirmed-entry", Role: "user", AgentID: "mia",
		Content: "a confirmed earlier line", Timestamp: time.Now().UTC(),
	})
	require.NoError(t, err, "SETUP: the earlier line is confirmed")

	refusal := errors.New("simulated disk refusal")
	f.store.SetSyncChatFileForTest(func(file *os.File, syncFn func() error) error {
		if filepath.Base(file.Name()) == "transcript.jsonl" {
			return refusal
		}
		return syncFn()
	})
	t.Cleanup(func() { f.store.SetSyncChatFileForTest(nil) })
	refuseErr := f.store.AppendTranscriptStrict(f.sid, session.TranscriptEntry{
		ID: "refused-entry", Role: "user", AgentID: "mia",
		Content: "a line whose confirmation is refused", Timestamp: time.Now().UTC(),
	})
	require.Error(t, refuseErr, "SETUP: the strict write must be refused")
	require.True(t, session.IsChatSaveRefused(refuseErr), "SETUP: a refused confirmation latched the chat")

	// A journaled event exists so an incremental attach with a cursor is servable.
	require.NoError(t, f.streamer.Update(ctx, "earlier journaled line"))
	require.NotZero(t, f.head(), "SETUP: the chat has a journal head")

	assertNoTurn := func(where string) {
		t.Helper()
		_, _, _, active := f.loop.ActiveForegroundTurnInfo(f.sid)
		assert.False(t, active, "%s: no active turn may be reported for a refused chat", where)
	}

	t.Run("in full", func(t *testing.T) {
		conn := f.newConn("refused-full-read")
		f.h.handleAttachSession(ctx, "refused-full-read", f.sid, nil, conn)
		frames := refusalDrainFrames(t, conn)
		refusalAssertNoActiveTurn(t, frames, "full read")
		errorsSeen := refusalErrorFrames(frames)
		require.Len(t, errorsSeen, 1, "the full read states the refusal once; frames=%v", refusalFrameTypes(frames))
		assert.Equal(t, refusedChatSentence, errorsSeen[0]["message"], "the full read carries the agreed refusal sentence")
		assert.Contains(t, refusalFrameTypes(frames), "session_snapshot", "the full read is a snapshot attach")
		assertNoTurn("full read")
	})

	t.Run("missed messages", func(t *testing.T) {
		conn := f.newConn("refused-incremental-read")
		f.h.handleAttachSession(ctx, "refused-incremental-read", f.sid, f.cursorAt(f.head()), conn)
		frames := refusalDrainFrames(t, conn)
		refusalAssertNoActiveTurn(t, frames, "incremental read")
		assert.Empty(t, refusalErrorFrames(frames),
			"an incremental read repeats no snapshot notice; frames=%v", refusalFrameTypes(frames))
		assert.NotContains(t, refusalFrameTypes(frames), "session_snapshot", "the missed-messages read is incremental")
		assertNoTurn("incremental read")
	})

	t.Run("page over REST", func(t *testing.T) {
		api := pagingAPIForAttach(f)
		page := pagingRead(t, api, f.sid, "")
		ids := pagingIDs(page)
		assert.Contains(t, ids, "confirmed-entry", "the REST page carries the confirmed history")
		assert.NotContains(t, ids, "refused-entry", "the REST page excludes the refused suffix")
		assertNoTurn("REST page")
	})

	t.Run("next message is refused and waits for nothing", func(t *testing.T) {
		conn := f.newConn("refused-next-send")
		f.h.handleChatMessageWithClientID(ctx, "refused-next-send", f.sid, "another message", "mia",
			nil, "", "", "cid-after-refused-read", nil, conn)
		frames := refusalDrainFrames(t, conn)
		types := refusalFrameTypes(frames)
		assert.NotContains(t, types, "user_message", "a refused message is not echoed as saved")
		assert.NotContains(t, types, "token", "no answer starts for a refused message")
		assert.NotContains(t, types, "session_started", "the existing chat is not acknowledged as a new one")

		errorsSeen := refusalErrorFrames(frames)
		require.Len(t, errorsSeen, 1, "one refusal error frame for the refused message; frames=%v", types)
		assert.Equal(t, refusedChatSentence, errorsSeen[0]["message"])
		cid, _ := errorsSeen[0]["client_message_id"].(string)
		assert.Equal(t, "cid-after-refused-read", cid, "the refusal correlates the sender's message")

		failed := false
		for _, frame := range frames {
			if frame["type"] == "message_status" && frame["client_message_id"] == "cid-after-refused-read" && frame["state"] == "failed" {
				failed = true
			}
		}
		assert.True(t, failed, "the refused message receives its failed status so the screen stops waiting; frames=%v", frames)

		stateBytes := f.h.sessionStateBytes(conn, f.sid)
		require.NotNil(t, stateBytes)
		var state map[string]any
		require.NoError(t, json.Unmarshal(stateBytes, &state))
		_, namesTurn := state["active_turn"]
		assert.False(t, namesTurn, "after the refused message, session_state names no active turn")
		assertNoTurn("after the refused next message")
	})
}
