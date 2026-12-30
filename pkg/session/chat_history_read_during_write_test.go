package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md): a page is selected at one immutable cut. A line
// written while the page is being read is therefore either not on that page at
// all or whole on it — never half there — and the next read has it, exactly
// once.
//
// The read is paused at the real cut_captured read event (the cut is fixed),
// the second unconfirmed line is written, then the read continues. Oracle: the
// acceptance order of the appends; the first unconfirmed line must already be
// on the paused page (the memory path), the line written after the cut must
// not be, and the next read must hold both.
func TestChatHistoryPage_LineWrittenDuringReadIsNeverHalfThere(t *testing.T) {
	s := newTestStore(t)
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)

	hold := historyHoldChatSync(t, s, sid)
	_, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
		ID: "held-before-read", Role: "user", Content: "held before the read", AgentID: "mia",
		Timestamp: day.Add(time.Minute), ViewMembership: ViewMembershipChat,
	})
	require.NoError(t, err)
	historyWaitHeld(t, hold)

	gate := make(chan struct{})
	captured := make(chan struct{})
	var gateOnce, captureOnce sync.Once
	release := func() { gateOnce.Do(func() { close(gate) }) }
	old := chatHistoryReadHook
	chatHistoryReadHook = func(_ context.Context, e chatHistoryReadEvent) error {
		if e.Scope == "page" && e.Phase == "cut_captured" {
			captureOnce.Do(func() {
				close(captured)
				<-gate
			})
		}
		return nil
	}
	t.Cleanup(func() {
		release()
		chatHistoryReadHook = old
	})

	type pageResult struct {
		page ChatHistoryPage
		err  error
	}
	result := make(chan pageResult, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
		defer cancel()
		page, readErr := s.ReadChatHistoryPage(ctx, sid, historyOptions(40))
		result <- pageResult{page: page, err: readErr}
	}()

	select {
	case <-captured:
	case <-time.After(savingGuard):
		t.Fatal("the read never reached its cut")
	}

	// The line written while the page is being read.
	_, err = s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
		ID: "written-during-read", Role: "user", Content: "written during the read", AgentID: "mia",
		Timestamp: day.Add(2 * time.Minute), ViewMembership: ViewMembershipChat,
	})
	require.NoError(t, err, "the read holds no lock a same-chat turn write needs")

	release()
	var paused pageResult
	select {
	case paused = <-result:
	case <-time.After(savingGuard):
		t.Fatal("the paused page read never finished")
	}
	require.NoError(t, paused.err)
	require.Equal(t, []string{"seed-1", "seed-2", "held-before-read"}, historyIDs(paused.page),
		"the cut is one moment: the line written after it is not on this page, and no entry is half there")
	for _, entry := range paused.page.Entries {
		require.NotEmpty(t, entry.Entry.ID, "every entry on the page is whole")
		require.NotEmpty(t, entry.Position, "every entry on the page has its position")
	}

	hold.shut()
	historyWaitSaved(t, s, sid)
	settleChatPages(t, s, sid)
	next := historyRead(t, s, sid, historyOptions(40))
	require.Equal(t, []string{"seed-1", "seed-2", "held-before-read", "written-during-read"}, historyIDs(next),
		"the next read has the line written during the earlier read, exactly once")
	require.Equal(t, 1, historyCountID(next, "written-during-read"))
	require.Equal(t, "written during the read", next.Entries[3].Entry.Content)
}
