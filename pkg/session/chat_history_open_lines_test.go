package session

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// RULING-B (P/RULING-B.md), first border: "More than 64 open lines
// (catchup_limit): wait for the confirmation as in A, no rebuild." So 64 open
// lines are still a page from memory; the 65th makes the page wait for the
// confirmation, that wait can be canceled, and another chat is never blocked
// by it.
//
// Oracle: the decision's 64-line border and the acceptance order of the
// appends. Real store, saver and reader; only the disk confirmation is held.

// historyOpenLineChat seeds one chat with two confirmed lines and appends n
// unconfirmed lines while the confirmation is held.
func historyOpenLineChat(t *testing.T, s *UnifiedStore, n int) (string, *savingSyncHold) {
	t.Helper()
	sid, day := historyLiveChat(t, s)
	settleChatPages(t, s, sid)
	hold := historyHoldChatSync(t, s, sid)
	for i := 0; i < n; i++ {
		_, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, sid, TranscriptEntry{
			ID: fmt.Sprintf("open-%03d", i), Role: "user", Content: fmt.Sprintf("open line %d", i),
			AgentID: "mia", Timestamp: day.Add(time.Duration(i+1) * time.Second), ViewMembership: ViewMembershipChat,
		})
		require.NoError(t, err, "open line %d is accepted before its confirmation", i)
	}
	historyWaitHeld(t, hold)
	return sid, hold
}

func historyOpenIDs(n int) []string {
	out := []string{"seed-1", "seed-2"}
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("open-%03d", i))
	}
	return out
}

// TestChatHistoryPage_OpenLinesBorder is brief item 6.
func TestChatHistoryPage_OpenLinesBorder(t *testing.T) {
	s := newTestStore(t)

	t.Run("64_open_lines_read_from_memory", func(t *testing.T) {
		sid, _ := historyOpenLineChat(t, s, 64)
		page, err := historyReadWithin(t, s, sid, historyOptions(100), savingGuard)
		require.NoError(t, err, "64 open lines are inside catchup_limit and must not wait")
		require.Equal(t, historyOpenIDs(64), historyIDs(page))
	})

	t.Run("65_open_lines_wait_for_the_confirmation", func(t *testing.T) {
		sid, hold := historyOpenLineChat(t, s, 65)
		type pageResult struct {
			page ChatHistoryPage
			err  error
		}
		result := make(chan pageResult, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
			defer cancel()
			page, readErr := s.ReadChatHistoryPage(ctx, sid, historyOptions(100))
			result <- pageResult{page: page, err: readErr}
		}()
		select {
		case res := <-result:
			t.Fatalf("65 open lines must wait for the confirmation, but the page returned at once (err: %v, entries: %d)", res.err, len(res.page.Entries))
		case <-time.After(300 * time.Millisecond):
		}

		hold.shut()
		select {
		case res := <-result:
			require.NoError(t, res.err)
			require.Equal(t, historyOpenIDs(65), historyIDs(res.page), "after the confirmation the page is right, exactly once each")
		case <-time.After(savingGuard):
			t.Fatal("the waiting page never finished after the confirmation")
		}
	})

	t.Run("65_open_lines_wait_is_cancelable", func(t *testing.T) {
		sid, _ := historyOpenLineChat(t, s, 65)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := s.ReadChatHistoryPage(ctx, sid, historyOptions(100))
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("the page must wait for the confirmation, but it returned at once (err: %v)", err)
		case <-time.After(200 * time.Millisecond):
		}
		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled, "the waiting read can be canceled")
		case <-time.After(savingGuard):
			t.Fatal("the canceled read never ended (endless wait)")
		}
	})

	t.Run("65_open_lines_do_not_block_another_chat", func(t *testing.T) {
		// The other chat is settled before the hold: the store has one save
		// worker, so only its page-read must be free while the first chat's
		// read waits for a confirmation (the brief's "another chat isn't
		// blocked" is about the reader, not about a second chat's appends).
		other, _ := historyLiveChat(t, s)
		settleChatPages(t, s, other)

		held, day := historyLiveChat(t, s)
		settleChatPages(t, s, held)
		hold := historyHoldChatSync(t, s, held)
		for i := 0; i < 65; i++ {
			_, err := s.AppendTranscriptAddressedContext(TurnWaitsLater, held, TranscriptEntry{
				ID: fmt.Sprintf("held-%03d", i), Role: "user", Content: "held open line",
				AgentID: "mia", Timestamp: day.Add(time.Duration(i+1) * time.Second), ViewMembership: ViewMembershipChat,
			})
			require.NoError(t, err)
		}
		historyWaitHeld(t, hold)
		waiting := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), savingGuard)
			defer cancel()
			_, err := s.ReadChatHistoryPage(ctx, held, historyOptions(100))
			waiting <- err
		}()
		select {
		case err := <-waiting:
			t.Fatalf("the held chat must be waiting for its confirmation, but its page returned (err: %v)", err)
		case <-time.After(200 * time.Millisecond):
		}

		page, err := historyReadWithin(t, s, other, historyOptions(40), savingGuard)
		require.NoError(t, err, "another chat reads while this chat waits for its confirmation")
		require.Equal(t, []string{"seed-1", "seed-2"}, historyIDs(page))

		hold.shut()
		select {
		case <-waiting:
		case <-time.After(savingGuard):
			t.Fatal("the held chat's page never finished after the confirmation")
		}
	})
}
