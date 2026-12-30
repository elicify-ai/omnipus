package gateway

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md), proof line: "A note sent BEFORE opening: there
// exactly once, also in the browser." The gap REPORT-build-12 lists for the
// other read paths ("fresh second tab, hard reload without a cursor, snapshot
// fallback — same gap"; "HTTP history at the newest end — same stale page") is
// closed by the same in-memory page, so each of those paths must show the note
// exactly once, whatever its live copy.
//
// Oracle: the note's own entry id (the live frame and the history copy carry
// the same entry_id, which the SPA dedupes), the acceptance order of the
// appends, and the ruling that the page read from memory equals the saved page.
// Real store, hub, attach and REST handlers; only the disk confirmation is
// held, through the approved SetSyncChatFileForTest hook.

const historyNoteGuard = 5 * time.Second

func historyNoteEntry(sid string, at time.Time) session.TranscriptEntry {
	return session.TranscriptEntry{
		ID: "note-live-open", Type: session.EntryTypeContextWindowNotice, Role: "system",
		Content: "The context budget was reduced before opening.", AgentID: "mia", TurnID: "turn-note-open",
		Timestamp: at, ViewMembership: session.ViewMembershipChat,
		ContextWindowNotice: &generated.ContextWindowNotice{Kind: "mid_turn", Message: "before opening"},
	}
}

// historyNoteHold holds the next real disk confirmation of one chat.
func historyNoteHold(t *testing.T, store *session.UnifiedStore, sid string) (held <-chan struct{}, release func()) {
	t.Helper()
	dir := store.BaseDir() + string(os.PathSeparator) + sid
	heldCh := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	var once sync.Once
	store.SetSyncChatFileForTest(func(f *os.File, syncFn func() error) error {
		name := f.Name()
		if len(name) >= len(dir) && name[:len(dir)] == dir {
			first := false
			once.Do(func() { first = true })
			if first {
				heldCh <- struct{}{}
				<-releaseCh
			}
		}
		return syncFn()
	})
	releaseFn := func() {
		select {
		case <-releaseCh:
		default:
			close(releaseCh)
		}
	}
	t.Cleanup(func() {
		releaseFn()
		store.SetSyncChatFileForTest(nil)
	})
	return heldCh, releaseFn
}

func historyNoteWaitHeld(t *testing.T, held <-chan struct{}) {
	t.Helper()
	select {
	case <-held:
	case <-time.After(historyNoteGuard):
		t.Fatal("the held disk confirmation never reached the sync hook")
	}
}

func historyNoteSettle(t *testing.T, store *session.UnifiedStore, sid string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), historyNoteGuard)
	defer cancel()
	require.NoError(t, store.WaitChatPagesForTest(ctx, sid))
}

// historyNoteAppend writes the note as a turn write: accepted, not confirmed.
func historyNoteAppend(t *testing.T, store *session.UnifiedStore, sid string, at time.Time) session.TranscriptEntry {
	t.Helper()
	entry := historyNoteEntry(sid, at)
	_, err := store.AppendTranscriptAddressedContext(session.TurnWaitsLater, sid, entry)
	require.NoError(t, err, "the note is accepted before its confirmation")
	return entry
}

// historyNotePublishLive sends the note's live frame, as the loop does.
func historyNotePublishLive(t *testing.T, h *WSHandler, sid string, entry session.TranscriptEntry) {
	t.Helper()
	frame, err := entry.ContextWindowNoticeFrame(sid)
	require.NoError(t, err, "the live frame is built from the same entry")
	h.hubPublishFrame(sid, frame.Type, frame, nil)
}

// historyNoteCopies counts the note's live and history copies in frames.
func historyNoteCopies(t *testing.T, frames []wireFrame, entryID string) (history, live int) {
	t.Helper()
	for _, fr := range frames {
		if fr.Type != "context_window_notice" {
			continue
		}
		var f generated.ContextWindowNoticeFrame
		require.NoError(t, json.Unmarshal(fr.raw, &f))
		if f.EntryId != entryID {
			continue
		}
		if f.HistoryOrigin != nil {
			require.NotNil(t, f.HistoryOrigin.EntryId, "every history copy names its source entry")
			require.Equal(t, entryID, *f.HistoryOrigin.EntryId)
			history++
			continue
		}
		live++
	}
	return history, live
}

func historyNoteReadPage(t *testing.T, api *restAPI, sid, entryID string) {
	t.Helper()
	page := pagingRead(t, api, sid, "")
	require.Equal(t, []string{"ns-001", "ns-002", entryID}, pagingIDs(page),
		"HTTP history at the newest end shows the unconfirmed note exactly once")
	require.NotNil(t, page.Entries[2].ContextWindowNotice, "the classified notice payload stays whole")
	require.Equal(t, generated.MessageContextWindowNoticeKind("mid_turn"), page.Entries[2].ContextWindowNotice.Kind)
}

// TestSessionHistory_LiveNoteExactlyOnceAfterOpening is brief item 7.
func TestSessionHistory_LiveNoteExactlyOnceAfterOpening(t *testing.T) {
	day := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)

	t.Run("note_before_a_new_tab", func(t *testing.T) {
		f := newAttachFixture(t, "note-a", "msg-a")
		pagingSeed(t, f.store, f.sid, "ns", 2)
		historyNoteSettle(t, f.store, f.sid)

		// A tab is already open and sees the live message go out.
		old := f.newConn("note-a-old")
		f.h.handleAttachSession(context.Background(), "note-a-old", f.sid, nil, old)
		require.Equal(t, []string{"ns-001", "ns-002"}, replayIDs(t, pagingDrain(t, old)))

		held, _ := historyNoteHold(t, f.store, f.sid)
		entry := historyNoteAppend(t, f.store, f.sid, day.Add(time.Minute))
		historyNoteWaitHeld(t, held)
		historyNotePublishLive(t, f.h, f.sid, entry)
		history, live := historyNoteCopies(t, pagingDrain(t, old), entry.ID)
		require.Equal(t, 0, history)
		require.Equal(t, 1, live, "the live message went out to the open tab")

		// A new tab opens while the note is still unconfirmed.
		fresh := f.newConn("note-a-new")
		f.h.handleAttachSession(context.Background(), "note-a-new", f.sid, nil, fresh)
		history, live = historyNoteCopies(t, pagingDrain(t, fresh), entry.ID)
		require.Equal(t, 1, history, "the new tab's history holds the note exactly once")
		require.Equal(t, 0, live)
	})

	t.Run("note_sent_while_opening", func(t *testing.T) {
		f := newAttachFixture(t, "note-b", "msg-b")
		pagingSeed(t, f.store, f.sid, "ns", 2)
		historyNoteSettle(t, f.store, f.sid)

		held, _ := historyNoteHold(t, f.store, f.sid)
		setAttachHook(t, func(sid string) {
			require.Equal(t, f.sid, sid)
			entry := historyNoteAppend(t, f.store, sid, day.Add(time.Minute))
			historyNotePublishLive(t, f.h, sid, entry)
		})
		wc := f.newConn("note-b-view")
		f.h.handleAttachSession(context.Background(), "note-b-view", f.sid, nil, wc)
		historyNoteWaitHeld(t, held)
		history, live := historyNoteCopies(t, pagingDrain(t, wc), "note-live-open")
		require.LessOrEqual(t, history, 1, "at most one history copy")
		require.LessOrEqual(t, live, 1, "at most one live copy")
		require.GreaterOrEqual(t, history+live, 1,
			"the note sent while opening is there when the opening finishes")
	})

	t.Run("hard_reload_without_a_cursor", func(t *testing.T) {
		f := newAttachFixture(t, "note-c", "msg-c")
		pagingSeed(t, f.store, f.sid, "ns", 2)
		historyNoteSettle(t, f.store, f.sid)

		held, _ := historyNoteHold(t, f.store, f.sid)
		entry := historyNoteAppend(t, f.store, f.sid, day.Add(time.Minute))
		historyNoteWaitHeld(t, held)
		historyNotePublishLive(t, f.h, f.sid, entry)

		// No tab was bound: the live frame reached nobody, and the reload must
		// still show the note.
		fresh := f.newConn("note-c-reload")
		f.h.handleAttachSession(context.Background(), "note-c-reload", f.sid, nil, fresh)
		history, live := historyNoteCopies(t, pagingDrain(t, fresh), entry.ID)
		require.Equal(t, 1, history, "the hard reload without a cursor shows the note exactly once")
		require.Equal(t, 0, live)
	})

	t.Run("http_history", func(t *testing.T) {
		f := newAttachFixture(t, "note-d", "msg-d")
		pagingSeed(t, f.store, f.sid, "ns", 2)
		historyNoteSettle(t, f.store, f.sid)

		held, _ := historyNoteHold(t, f.store, f.sid)
		entry := historyNoteAppend(t, f.store, f.sid, day.Add(time.Minute))
		historyNoteWaitHeld(t, held)
		historyNoteReadPage(t, pagingAPIForAttach(f), f.sid, entry.ID)
	})
}

// replayIDs returns the ids of the replay_message frames in order.
func replayIDs(t *testing.T, frames []wireFrame) []string {
	t.Helper()
	ids := make([]string, 0)
	for _, fr := range frames {
		if fr.Type != "replay_message" {
			continue
		}
		var r generated.ReplayMessageFrame
		require.NoError(t, json.Unmarshal(fr.raw, &r))
		require.NotNil(t, r.Id)
		ids = append(ids, *r.Id)
	}
	return ids
}
