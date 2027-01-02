package session

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// #2487: a live page crosses the 64-fact chunk boundary without waiting for
// ordinary writes, subject to the cumulative 8 MiB held-node limit. The wait
// beyond that limit must be cancelable and must not block other chats.
// The real store, saver and reader run; only canonical file sync is held.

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

func TestChatHistoryPage_OpenLinesBorder(t *testing.T) {
	s := newTestStore(t)

	t.Run("64_open_lines_read_from_memory", func(t *testing.T) {
		sid, _ := historyOpenLineChat(t, s, 64)
		page, err := historyReadWithin(t, s, sid, historyOptions(100), savingGuard)
		require.NoError(t, err, "64 open lines are inside catchup_limit and must not wait")
		require.Equal(t, historyOpenIDs(64), historyIDs(page))
	})

	for _, count := range []int{65, 200} {
		t.Run(fmt.Sprintf("%d_open_lines_read_from_memory", count), func(t *testing.T) {
			sid, _ := historyOpenLineChat(t, s, count)
			dir := historyIndexDir(s, sid)
			published := historyTree(t, dir)
			require.Contains(t, published, "checkpoint.json", "fixture: published seed checkpoint")
			// Run before the fixture releases the held sync, even on a failed read.
			t.Cleanup(func() {
				require.Equal(t, published, historyTree(t, dir), "live reads leave published files unchanged while the writer is held")
			})
			wantIDs := historyOpenIDs(count)
			wantBodies := []string{"saved seed line seed-1", "saved seed line seed-2"}
			for i := 0; i < count; i++ {
				wantBodies = append(wantBodies, fmt.Sprintf("open line %d", i))
			}

			const limit = 80 // Stay within the public page limit; 200 rows need three slices.
			opts := historyOptions(limit)
			var seenPositions []HistoryPosition
			for end := len(wantIDs); end > 0; {
				start := max(0, end-limit)
				page, err := historyReadWithin(t, s, sid, opts, savingGuard)
				require.NoError(t, err, "ordinary open rows %d:%d must read before canonical sync is released", start, end)
				require.Equal(t, sid, page.SessionID)
				require.Equal(t, wantIDs[start:end], historyIDs(page), "exact contiguous slice with no missing or duplicated IDs")
				var bodies []string
				for _, row := range page.Entries {
					bodies = append(bodies, row.Entry.Content)
					require.NotEmpty(t, row.Position, "every returned row has an occurrence")
					require.NotContains(t, seenPositions, row.Position, "no occurrence repeats across slices")
					seenPositions = append(seenPositions, row.Position)
				}
				require.Equal(t, wantBodies[start:end], bodies, "all selected bodies are whole and in order")
				require.Equal(t, start > 0, page.HasEarlier)
				if start > 0 {
					require.Equal(t, page.Entries[0].Position, page.NextBefore, "the continuation starts strictly before this slice")
					opts.Before = page.NextBefore
				}
				end = start
			}
		})
	}

	// The existing held-node fixture with 6,000 distinct calls crosses 8 MiB
	// in one record. Limit refusal is observed at the real preparation wait.
	const overLimitCalls = 6000
	type pageResult struct {
		page ChatHistoryPage
		err  error
	}
	startOversizedRead := func(t *testing.T, sid string) (func(), <-chan struct{}, *pageResult) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		done, waiting := make(chan struct{}), make(chan struct{})
		var signal sync.Once
		ctx = WithChatHistoryReadPreparation(ctx, func(wait func() error) error {
			signal.Do(func() { close(waiting) })
			return wait()
		}, func() {})
		result := new(pageResult)
		go func() {
			defer close(done)
			result.page, result.err = s.ReadChatHistoryPage(ctx, sid, historyOptions(40))
		}()
		t.Cleanup(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(savingGuard):
				t.Error("oversized history read did not drain after cancellation")
			}
		})
		select {
		case <-waiting:
		case <-done:
			t.Fatalf("an over-limit page must wait for confirmation, but returned (err: %v)", result.err)
		case <-time.After(savingGuard):
			t.Fatal("fixture: over-limit read never reached the actual preparation wait")
		}
		return cancel, done, result
	}

	t.Run("over_8_mib_wait_is_cancelable", func(t *testing.T) {
		sid, _ := historyHeldNodeChat(t, s, overLimitCalls)
		cancel, done, result := startOversizedRead(t, sid)
		cancel()
		select {
		case <-done:
			require.ErrorIs(t, result.err, context.Canceled, "the waiting read can be canceled")
		case <-time.After(savingGuard):
			t.Fatal("the canceled read never ended (endless wait)")
		}
	})

	t.Run("over_8_mib_wait_does_not_block_another_chat", func(t *testing.T) {
		// Settle the independent chat before parking the canonical saver.
		other, _ := historyLiveChat(t, s)
		settleChatPages(t, s, other)
		held, hold := historyHeldNodeChat(t, s, overLimitCalls)
		_, done, result := startOversizedRead(t, held)

		page, err := historyReadWithin(t, s, other, historyOptions(40), savingGuard)
		require.NoError(t, err, "another chat reads while this chat waits for its confirmation")
		require.Equal(t, []string{"seed-1", "seed-2"}, historyIDs(page))

		select {
		case <-done:
			t.Fatalf("first chat must still be waiting while the unrelated chat opens (err: %v)", result.err)
		default:
		}
		hold.shut()
		select {
		case <-done:
			require.NoError(t, result.err, "the held chat opens after confirmation and publication")
			require.NotEmpty(t, result.page.Entries)
			last := result.page.Entries[len(result.page.Entries)-1].Entry
			require.Equal(t, "held-nodes", last.ID)
			require.Len(t, last.ToolCalls, overLimitCalls)
		case <-time.After(oversizedHistoryPageCompletionTimeout):
			t.Fatal("the held chat's page never finished after the confirmation")
		}
	})
}
