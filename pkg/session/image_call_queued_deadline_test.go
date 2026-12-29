//go:build s1seams

package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/testseam"
)

func TestImageCallWaitingForSessionLockDoesNotWriteAfterItsDeadline(t *testing.T) {
	s := newTestStore(t)
	meta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	s.stopStatsFlusher()
	owner := s.historyOwner(meta.ID)
	owner.mu.Lock()
	defer owner.mu.Unlock()

	// Hold the real shard and observe when this append reaches it and leaves it.
	held := s.lockSession(meta.ID)
	acquire, release := sessionLockAcquireFn, sessionLockReleaseFn
	entered, left := make(chan struct{}), make(chan struct{})
	var enterOnce, leaveOnce, freeOnce sync.Once
	unlock := func() { freeOnce.Do(func() { release(held.shard, held.mu) }) }
	sessionLockAcquireFn = func(shard uint32, mu *sync.Mutex) {
		if mu == held.mu {
			enterOnce.Do(func() { close(entered) })
		}
		acquire(shard, mu)
	}
	sessionLockReleaseFn = func(shard uint32, mu *sync.Mutex) {
		release(shard, mu)
		if mu == held.mu {
			leaveOnce.Do(func() { close(left) })
		}
	}
	const watchdog = 5 * time.Second
	await := func(ch <-chan struct{}, what string) {
		select {
		case <-ch:
		case <-time.After(watchdog):
			t.Fatalf("fixture: waiting for %s", what)
		}
	}
	defer func() {
		unlock()
		select {
		case <-entered:
			await(left, "queued writer to leave the shard")
		default:
		}
		sessionLockAcquireFn, sessionLockReleaseFn = acquire, release
	}()

	begun := make(chan string, 1)
	t.Cleanup(testseam.SetImageCallWrite(func(id string) { begun <- id }, nil))
	// The short deadline belongs only to the API caller, not to the shard.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	call := ImageCall{CallID: "waiting-picture", AgentID: "mia", Provider: "openrouter", Model: "typed/picture"}
	returned := make(chan error, 1)
	go func() { returned <- s.AppendImageCall(ctx, meta.ID, call) }()
	await(entered, "writer to queue on the held shard")
	select {
	case err := <-returned:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, ErrImageCallOutcomeUnknown, "a queued write has not started")
	case <-time.After(watchdog):
		t.Fatal("append did not report its deadline while the store was locked")
	}
	unlock()
	await(left, "queued writer to leave the shard after unlock")
	require.Empty(t, begun, "an expired queued write is never admitted")
	for _, row := range imageCallDiskRows(t, s.BaseDir(), meta.ID) {
		require.NotEqual(t, EntryTypeImageCall, row.Type, "the expired call must not be counted later")
	}
}
