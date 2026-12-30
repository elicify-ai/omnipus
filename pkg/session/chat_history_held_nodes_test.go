package session

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md) and the architect's Addition (30 Dec 11:05Z, on
// #2487): the memory page is built read-only with a fixed 8 MiB limit. More
// than 1 MiB of held nodes must still give the correct page and leave the
// index files unchanged byte for byte; once over 8 MiB it must wait for the
// confirmation, as the 65-open-lines border does, and then give the right page.
// The limit is a fixed number in the code, no setting.
//
// How the held-node size is forced without reading expectations off the code:
// one unconfirmed tool_call record with many tool calls. historyReduceArchive
// (chat_history_reduce.go) adds one duplicate node per tool call id through
// historyReduceDuplicate -> historyIDKey("dup/tool/", id), whose key alone is
// 73 bytes, and every insertion also rewrites the nodes on its tree path, so
// the held frame bytes grow roughly linearly with the call count. The API has
// no held-byte counter; the only observable border is the fixed 8 MiB wait, so
// the counts below were fixed by a one-off probe of that border (kept in the
// evidence folder): the page served from memory up to 2,000 calls and waited
// from 3,000 on. 1,500 calls is well below that border (hence several MiB of
// held nodes, far above 1 MiB), and 6,000 calls is well above it (hence over
// 8 MiB). The record itself stays under archiveRecordBound (8 MiB): each
// pending call encodes to about 45 bytes.

func historyHeldNodeCalls(n int) []ToolCall {
	calls := make([]ToolCall, n)
	for i := range calls {
		calls[i] = ToolCall{ID: ToolCallID(fmt.Sprintf("c%06d", i)), Tool: "t", Status: "pending"}
	}
	return calls
}

// historyHeldNodeChat seeds one chat and appends the one unconfirmed record
// while the confirmation is held.
func historyHeldNodeChat(t *testing.T, s *UnifiedStore, calls int) (string, *savingSyncHold) {
	t.Helper()
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)
	hold := historyHoldChatSync(t, s, sid)
	_, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
		ID: "held-nodes", Type: EntryTypeToolCall, Role: "assistant", AgentID: "mia",
		Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
		ToolCalls: historyHeldNodeCalls(calls),
	})
	require.NoError(t, err, "the large unconfirmed record is accepted before its confirmation")
	historyWaitHeld(t, hold)
	return sid, hold
}

// TestChatHistoryPage_HeldNodesOverOneMiB (brief item 9): more than 1 MiB of
// held nodes; the page is correct and the chat folder is unchanged byte for
// byte.
func TestChatHistoryPage_HeldNodesOverOneMiB(t *testing.T) {
	const calls = 1500
	s := newTestStore(t)
	sid, _ := historyHeldNodeChat(t, s, calls)

	folder := savingSessionDir(s, sid)
	require.NotEmpty(t, historyTree(t, historyIndexDir(s, sid)), "the derived index must exist before the read")
	before := historyTree(t, folder)

	page, err := historyReadWithin(t, s, sid, historyOptions(40), savingGuard)
	require.NoError(t, err, "more than 1 MiB of held nodes is still a page from memory, not a wait")
	// The huge group alone fills the 40-row page, so the unconfirmed record is
	// the newest entry here and the seeds are the earlier page.
	last := page.Entries[len(page.Entries)-1]
	require.Equal(t, "held-nodes", last.Entry.ID, "the unconfirmed record is the newest entry")
	require.Len(t, last.Entry.ToolCalls, calls, "the whole unconfirmed record is on the page")
	require.Equal(t, "c000000", string(last.Entry.ToolCalls[0].ID))
	require.Equal(t, "pending", last.Entry.ToolCalls[calls-1].Status)
	require.True(t, page.HasEarlier, "the two seeds are the earlier page of the huge group")
	earlier := historyRead(t, s, sid, ChatHistoryPageOptions{Limit: 40, Before: page.NextBefore, Weigh: historyFixtureWeigher})
	require.Equal(t, []string{"seed-1", "seed-2"}, historyIDs(earlier), "the whole page is right, not only the newest group")

	after := historyTree(t, folder)
	require.Equal(t, before, after, "the read changed no file of the chat folder (index included): content, size, mode, mtime")
}

// TestChatHistoryPage_HeldNodesOverEightMiB (brief item 10): once over the
// fixed 8 MiB limit the page waits for the confirmation, as with 65 open
// lines, and then gives the right page.
//
// The bound on the page read is a hang guard, not the expectation: after the
// confirmation the reader selects a 6,000-call record, which under -race on a
// shared runner can take longer than savingGuard (job saving-all7-session,
// 2026-12-30T122704Z-61469b: the read's own 5 s deadline fired at line 118,
// test elapsed 5.18 s). A real hang still fails the test at this bound.
func TestChatHistoryPage_HeldNodesOverEightMiB(t *testing.T) {
	const (
		calls = 6000
		// Race build plus a shared runner: the post-confirmation selection of
		// the large record is CPU-heavy.
		readGuard = 60 * time.Second
	)
	s := newTestStore(t)
	sid, hold := historyHeldNodeChat(t, s, calls)

	type pageResult struct {
		page ChatHistoryPage
		err  error
	}
	result := make(chan pageResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), readGuard)
		defer cancel()
		page, readErr := s.ReadChatHistoryPage(ctx, sid, historyOptions(40))
		result <- pageResult{page: page, err: readErr}
	}()
	select {
	case res := <-result:
		t.Fatalf("over 8 MiB of held nodes must wait for the confirmation, but the page returned at once (err: %v, entries: %d)", res.err, len(res.page.Entries))
	case <-time.After(400 * time.Millisecond):
	}

	hold.shut()
	historyWaitSaved(t, s, sid)
	settleChatPages(t, s, sid)

	select {
	case res := <-result:
		require.NoError(t, res.err)
		last := res.page.Entries[len(res.page.Entries)-1]
		require.Equal(t, "held-nodes", last.Entry.ID, "after the confirmation the page is right")
		require.Len(t, last.Entry.ToolCalls, calls)
	case <-time.After(readGuard):
		t.Fatal("the waiting page never finished after the confirmation")
	}
}
