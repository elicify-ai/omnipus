package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// #2487: a refusal of a canonical save is not a failure to read the confirmed
// transcript. Only a snapshot attach gets the existing unsequenced notice.
func TestSessionHistory_RefusedSaveNoticeDuringSnapshotOnly(t *testing.T) {
	const prefix = "confirmed"
	f := newAttachFixture(t, "refused-save-2487", "answer-2487")
	pagingSeed(t, f.store, f.sid, prefix, 42) // 40 recent rows and a two-row older page.
	historyNoteSettle(t, f.store, f.sid)
	api := pagingAPIForAttach(f)
	recentIDs, olderIDs := pagingWantIDs(prefix, 3, 42), pagingWantIDs(prefix, 1, 2)
	initial := pagingRead(t, api, f.sid, "")
	require.Equal(t, recentIDs, pagingIDs(initial), "fixture: all recent source rows are confirmed and readable")
	require.NotNil(t, initial.NextBefore, "fixture: the recent page has an older boundary")
	olderQuery := "before=" + url.QueryEscape(*initial.NextBefore)
	require.Equal(t, olderIDs, pagingIDs(pagingRead(t, api, f.sid, olderQuery)), "fixture: the older source rows are readable")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	watcher := f.newConn("already-open-2487")
	f.h.handleAttachSession(ctx, "already-open-2487", f.sid, nil, watcher)
	require.Equal(t, recentIDs, replayIDs(t, pagingDrain(t, watcher)), "fixture: the other tab is already attached and has history")

	refusal := errors.New("test disk refuses confirmation")
	archive := filepath.Join(f.store.BaseDir(), f.sid, "transcript.jsonl")
	f.store.SetSyncChatFileForTest(func(file *os.File, syncFn func() error) error {
		if file.Name() == archive {
			return refusal
		}
		return syncFn()
	})
	t.Cleanup(func() { f.store.SetSyncChatFileForTest(nil) })
	_, err := f.store.AppendTranscriptAddressed(f.sid, session.TranscriptEntry{
		ID: "refused-suffix-2487", Content: "not a saved line", Role: "user", AgentID: "mia",
		Timestamp: time.Date(2026, 10, 21, 12, 1, 0, 0, time.UTC), ViewMembership: session.ViewMembershipChat,
	})
	require.ErrorIs(t, err, refusal, "the real writer reached the canonical archive confirmation")
	require.True(t, session.IsChatSaveRefused(err), "the real saver latched the refused suffix")
	raw, err := os.ReadFile(archive)
	require.NoError(t, err)
	require.Contains(t, string(raw), "refused-suffix-2487", "fixture: the rejected bytes exist on disk, so the reader must exclude them")
	t.Log("confirmed recent and older pages independently; real canonical append left bytes but refused confirmation")

	readPage := func(t *testing.T, query string, expected []string) {
		t.Helper()
		response := pagingRequest(api, f.sid, query)
		require.Equal(t, http.StatusOK, response.Code, "confirmed history stays readable despite the refused suffix")
		var page generated.SessionHistoryResponse
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &page))
		require.Equal(t, f.sid, page.SessionId)
		require.Equal(t, expected, pagingIDs(page), "confirmed rows only, in their original order")
	}
	t.Run("recent_confirmed_history", func(t *testing.T) { readPage(t, "", recentIDs) })
	t.Run("older_confirmed_history", func(t *testing.T) { readPage(t, olderQuery, olderIDs) })

	// A journal tail is available even if the opening chat's history had a
	// refused save. A connection with a servable cursor must not get a fresh
	// snapshot notice. Publish a real token so this also proves the replay mode.
	cursor := f.cursorAt(f.head())
	require.NoError(t, f.streamer.Update(ctx, "unrelated to saving the earlier line"))
	pagingDrain(t, watcher)
	t.Run("opening_tab_gets_one_notice_in_order", func(t *testing.T) {
		fresh := f.newConn("opening-after-refusal-2487")
		f.h.handleAttachSession(ctx, "opening-after-refusal-2487", f.sid, nil, fresh)
		frames := pagingDrain(t, fresh)
		var notices []int
		for i, frame := range frames {
			if frame.Type == "error" {
				notices = append(notices, i)
			}
		}
		t.Logf("fresh attach frame types: %v", typesOf(frames))
		require.Len(t, notices, 1, "opening must deliver exactly one existing save refusal notice")
		snapshot, complete := indexOfType(frames, "session_snapshot"), indexOfType(frames, "catch_up_complete")
		require.GreaterOrEqual(t, snapshot, 0, "confirmed history opens a real snapshot")
		require.Greater(t, notices[0], snapshot, "notice is scoped to the snapshot")
		require.Greater(t, complete, notices[0], "notice precedes the catch-up boundary")
		require.Equal(t, "snapshot", frames[complete].Mode)
		require.Equal(t, recentIDs, replayIDs(t, frames[:notices[0]]), "confirmed history precedes the notice")
		want, err := json.Marshal(generated.ErrorFrame{Type: "error", SessionId: &f.sid, Message: session.ChatSaveRefusedReply})
		require.NoError(t, err)
		require.JSONEq(t, string(want), string(frames[notices[0]].raw), "existing wire frame with no sequence, payload or client message id")
	})
	t.Run("no_broadcast_or_incremental_repeat", func(t *testing.T) {
		require.NotContains(t, typesOf(pagingDrain(t, watcher)), "error", "opening does not broadcast to the already-connected tab")
		reconnected := f.newConn("incremental-after-refusal-2487")
		f.h.handleAttachSession(ctx, "incremental-after-refusal-2487", f.sid, cursor, reconnected)
		frames := pagingDrain(t, reconnected)
		complete := indexOfType(frames, "catch_up_complete")
		require.GreaterOrEqual(t, complete, 0, "fixture: reconnect catches up the real journal")
		require.Equal(t, "incremental", frames[complete].Mode)
		require.Contains(t, typesOf(frames), "token", "fixture: reconnect receives the actual journaled event")
		require.NotContains(t, typesOf(frames), "error", "snapshot notice does not enter the journal")
	})
}
