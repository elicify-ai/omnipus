package session

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md): the memory page is built on a read-only tree —
// "No flush, no checkpoint, no file change", and (Addition, 30 Dec 11:05Z, on
// #2487) "in read-only mode, flushNodes itself returns an error instead of
// writing". A page read while a chat has unconfirmed lines therefore must not
// write one byte under the chat folder: no index node flush, no checkpoint, no
// new generation.
//
// Oracle: the same file list (content, size, mode and modification time) of the
// chat folder before and after 50 reads while the confirmation is held. The
// page must also be the right page, so a read that silently returns nothing
// cannot pass. Real store, saver and reader; only the disk confirmation is held.
func TestChatHistoryPage_ReaderWritesNothing(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)

	hold := historyHoldChatSync(t, s, sid)
	addr, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
		ID: "read-only-line", Role: "user", Content: "held line", AgentID: "mia",
		Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
	})
	require.NoError(t, err)
	historyWaitHeld(t, hold)

	folder := savingSessionDir(s, sid)
	before := historyTree(t, folder)
	require.NotEmpty(t, before, "the chat folder must hold files before the reads")

	for i := 0; i < 50; i++ {
		page := historyRead(t, s, sid, historyOptions(40))
		require.Equal(t, 3, len(page.Entries), "read %d must show the chat with its unconfirmed line", i)
		last := page.Entries[len(page.Entries)-1]
		require.Equal(t, "read-only-line", last.Entry.ID, "read %d must show the unconfirmed line", i)
		require.Equal(t, historyExpectedPosition(sid, addr), last.Position, "read %d position", i)
	}

	after := historyTree(t, folder)
	require.Equal(t, before, after, "50 page reads must not change one file under the chat folder (content, size, mode, mtime)")
}
