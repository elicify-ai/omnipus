// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #2487 (chat-saving spec S2): one held disk confirmation must not block
// other chats — even chats that collide on an old lock shard — while a wait on
// the held chat's save (WaitSaved) is pending. The wait itself must not hold
// the session lock or the chat gate; another chat on the same shard finishes
// an append and a read, the held chat still reads, and the wait returns after
// the confirmation is released.
//
// Expected GREEN on the unchanged code. The planted fault (WaitSaved keeps the
// session lock and chat gate during the wait) must turn it red because the
// other chat's append does not finish; the fault is applied with go test
// -overlay, never by editing the product file.

package session

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// waitSignalContext2487 closes waiting the first time Done is asked for.
type waitSignalContext2487 struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *waitSignalContext2487) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestWaitSavedForHeldChat_DoesNotBlockSameShardChat_2487(t *testing.T) {
	const day = "2026-02-03"
	dir := t.TempDir()
	ctx := context.Background()
	s := savingRestart(t, dir, nil)

	parentMeta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	sameShard := savingSameShardIDs(t, "chat-wait-held-a", 2)
	heldSID := savingCreateChat(t, s, parentMeta.ID, sameShard[0], day)
	otherSID := savingCreateChat(t, s, parentMeta.ID, sameShard[1], day)
	require.Equal(t, u4ShardFor(heldSID), u4ShardFor(otherSID), "SETUP: both chats must use the same lock shard")

	seedHeld := savingAppendModel(t, s, heldSID, userMsg("seed on held chat"), ViewMembershipBoth)
	seedOther := savingAppendModel(t, s, otherSID, userMsg("seed on other chat"), ViewMembershipBoth)

	// Hold the held chat's disk confirmation.
	hold := newSavingSyncHold(savingUnderDir(filepath.Join(s.BaseDir(), heldSID)))
	t.Cleanup(hold.shut)
	s.SetSyncChatFileForTest(hold.hook)

	writeHeld := make(chan savingAppendResult, 1)
	go func() {
		slot, view, appendErr := s.AppendModelMessage(context.Background(), heldSID, ModelAppend{
			Message: userMsg("held message"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
		})
		writeHeld <- savingAppendResult{sid: heldSID, slot: slot, view: view, err: appendErr}
	}()
	select {
	case <-hold.held:
	case res := <-writeHeld:
		require.NoError(t, res.err)
		t.Fatalf("the held chat's write finished without its disk confirmation ever being held; the confirmation seam was not reached")
	case <-time.After(savingGuard):
		t.Fatal("the held chat's disk confirmation was never reached while its write was pending")
	}

	// Take chat A's held store and its waiter count before WaitSaved starts:
	// the held write is the only waiter so far.
	heldStore, err := s.openArchiveForUse(heldSID)
	require.NoError(t, err)
	unconfirmedWaiters := func() int {
		s.saver.mu.Lock()
		defer s.saver.mu.Unlock()
		state := s.saver.chats[heldStore]
		if state == nil {
			return 0
		}
		total := 0
		for cut, n := range state.waiters {
			if cut > state.confirmed {
				total += n
			}
		}
		return total
	}
	require.Equal(t, 1, unconfirmedWaiters(), "SETUP: only the held write waits before WaitSaved starts")

	// WaitSaved asks its context for Done only when it is about to block on the
	// unconfirmed cut, after it has registered as a waiter.
	waitCtx := &waitSignalContext2487{Context: ctx, waiting: make(chan struct{})}
	waitDone := make(chan error, 1)
	go func() { waitDone <- s.WaitSaved(waitCtx, heldSID) }()
	select {
	case <-waitCtx.waiting:
	case waitErr := <-waitDone:
		hold.shut()
		t.Fatalf("WaitSaved returned before the held confirmation was released (err=%v)", waitErr)
	case <-time.After(savingGuard):
		hold.shut()
		t.Fatal("WaitSaved never started waiting on the held chat's unconfirmed save")
	}
	require.Equal(t, 2, unconfirmedWaiters(), "WaitSaved for chat %s must be registered as a second waiter on the unconfirmed save", heldSID)

	// Chat B, on the same lock shard as chat A, must finish an append while
	// chat A's confirmation is held and chat A's WaitSaved is pending.
	otherWrite := make(chan savingAppendResult, 1)
	go func() {
		slot, view, appendErr := s.AppendModelMessage(TurnWaitsLater, otherSID, ModelAppend{
			Message: asstMsg("other chat write during held wait"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "agent"}, AgentID: "mia",
		})
		otherWrite <- savingAppendResult{sid: otherSID, slot: slot, view: view, err: appendErr}
	}()
	var otherRes savingAppendResult
	select {
	case otherRes = <-otherWrite:
	case <-time.After(savingGuard):
		hold.shut()
		// Let the blocked append and wait finish after release so cleanup is orderly.
		select {
		case <-otherWrite:
		case <-time.After(savingGuard):
		}
		select {
		case <-waitDone:
		case <-time.After(savingGuard):
		}
		t.Fatalf("chat %s did not finish an append while WaitSaved for chat %s waited on its held confirmation; "+
			"issue #2487 S2: one held confirmation must not block other chats, also old lock-shard collisions", otherSID, heldSID)
	}
	require.NoError(t, otherRes.err, "chat %s must write while another chat's confirmation is held and its wait is pending", otherSID)
	require.Equal(t, 1, otherRes.slot.Ordinal)
	require.Equal(t, "other chat write during held wait", otherRes.slot.Message.Content)

	// Chat B's read finishes during the hold.
	viewOther := savingWindowViewWithin(t, s, ctx, otherSID, hold.shut)
	require.Len(t, viewOther.Live, 2)
	require.Equal(t, 0, viewOther.Live[0].Ordinal)
	require.Equal(t, "seed on other chat", viewOther.Live[0].Message.Content)
	require.Equal(t, seedOther.Addr, viewOther.Live[0].Addr)
	require.Equal(t, 1, viewOther.Live[1].Ordinal)
	require.Equal(t, "other chat write during held wait", viewOther.Live[1].Message.Content)
	require.Equal(t, otherRes.slot.Addr, viewOther.Live[1].Addr)

	// Reading the held chat itself finishes during the hold.
	viewHeld := savingWindowViewWithin(t, s, ctx, heldSID, hold.shut)
	require.Len(t, viewHeld.Live, 2, "the held chat reads its unconfirmed entry during its save wait")
	require.Equal(t, 0, viewHeld.Live[0].Ordinal)
	require.Equal(t, "seed on held chat", viewHeld.Live[0].Message.Content)
	require.Equal(t, seedHeld.Addr, viewHeld.Live[0].Addr)
	require.Equal(t, 1, viewHeld.Live[1].Ordinal)
	require.Equal(t, "held message", viewHeld.Live[1].Message.Content)

	// WaitSaved is still waiting after the other chat's work.
	require.Equal(t, 2, unconfirmedWaiters(), "WaitSaved for chat %s must still be waiting", heldSID)
	select {
	case waitErr := <-waitDone:
		hold.shut()
		t.Fatalf("WaitSaved returned while its confirmation was still held (err=%v)", waitErr)
	default:
	}

	// Release the held confirmation: the held write and the wait both finish.
	close(hold.release)
	select {
	case res := <-writeHeld:
		require.NoError(t, res.err, "the held chat's write must finish once its confirmation is released")
		require.Equal(t, 1, res.slot.Ordinal)
		require.Equal(t, "held message", res.slot.Message.Content)
	case <-time.After(savingGuard):
		t.Fatal("the held chat's write did not finish after its confirmation was released")
	}
	select {
	case waitErr := <-waitDone:
		require.NoError(t, waitErr, "WaitSaved must return without error after the held confirmation is released")
	case <-time.After(savingGuard):
		t.Fatal("WaitSaved did not return after its confirmation was released")
	}

	// Both chats keep their exact entries after the release.
	finalHeld, err := s.WindowView(ctx, heldSID)
	require.NoError(t, err)
	require.Len(t, finalHeld.Live, 2)
	require.Equal(t, "seed on held chat", finalHeld.Live[0].Message.Content)
	require.Equal(t, "held message", finalHeld.Live[1].Message.Content)
	finalOther, err := s.WindowView(ctx, otherSID)
	require.NoError(t, err)
	require.Len(t, finalOther.Live, 2)
	require.Equal(t, "seed on other chat", finalOther.Live[0].Message.Content)
	require.Equal(t, "other chat write during held wait", finalOther.Live[1].Message.Content)

	require.NoError(t, s.Close())
}
