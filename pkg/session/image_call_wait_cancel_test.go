package session

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/stretchr/testify/require"
)

// FR-39 / T-45: returning when the caller's context ends is independent of
// whether an admitted append later lands. Block the actual session shard,
// observe a real writer waiting for it, then cancel before releasing it.
func TestLaneB22310ImageCallWaitingForTheStoreReturnsCallerCancellation(t *testing.T) {
	s := newTestStore(t)
	const agent, model = "mia", "fixture/image-wait"
	record := imageCallRecorderForTest(t, s, agent, "openrouter", model, images.Usage{})
	meta, err := s.NewSession(SessionTypeChat, "webchat", agent)
	require.NoError(t, err)
	// Stop the periodic observer before changing the package-wide lock hooks.
	// Keep the derived-index owner busy: its opportunistic reconcile may
	// touch the same shard, but it does not gate the canonical append.
	s.stopStatsFlusher()
	owner := s.historyOwner(meta.ID)
	owner.mu.Lock()
	defer owner.mu.Unlock()
	held := s.lockSession(meta.ID)
	acquire, release := sessionLockAcquireFn, sessionLockReleaseFn
	entered, finished := make(chan struct{}), make(chan struct{})
	var enteredOnce, returnedOnce, unlockOnce sync.Once
	var writerReachedLock bool
	unlock := func() { unlockOnce.Do(func() { release(held.shard, held.mu) }) }
	t.Cleanup(func() {
		unlock()
		if writerReachedLock {
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Error("fixture: waiting writer did not leave the store after its lock was released")
			}
		}
		sessionLockAcquireFn, sessionLockReleaseFn = acquire, release
	})
	sessionLockAcquireFn = func(shard uint32, mu *sync.Mutex) {
		if mu == held.mu {
			enteredOnce.Do(func() { close(entered) })
		}
		acquire(shard, mu)
	}
	sessionLockReleaseFn = func(shard uint32, mu *sync.Mutex) {
		release(shard, mu)
		if mu == held.mu {
			returnedOnce.Do(func() { close(finished) })
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- record(ctx, meta.ID) }()
	select {
	case <-entered:
		writerReachedLock = true
	case err := <-result:
		t.Fatalf("fixture: writer returned before reaching the held store lock: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("fixture: no writer reached the held store lock")
	}
	select {
	case err := <-result:
		t.Fatalf("writer returned before cancellation while the store lock is held: %v", err)
	default: // established by the actual acquire above, not a timing delay
	}
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled call waited for the held store lock instead of returning context.Canceled")
	}
	unlock()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture: admitted store append did not leave the lock")
	}
	// The append was admitted before Stop. The spec permits either outcome;
	// it does not permit duplicate accounting for this one call.
	rows := imageCallDiskRows(t, s.BaseDir(), meta.ID)
	pictures := 0
	for _, row := range rows {
		if row.Type == EntryType("image_call") {
			pictures++
		}
	}
	require.LessOrEqual(t, pictures, 1)
}
