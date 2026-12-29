//go:build s1seams

package session

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/testseam"
)

// Keep the caller out of its select while the underlying clock and context
// still expire. A write must not need the caller to run before it sees expiry.
type parkedImageCountCaller struct {
	context.Context
	arrived chan struct{}
	resume  chan struct{}
	parked  atomic.Bool
}

func (c *parkedImageCountCaller) Done() <-chan struct{} {
	if c.parked.CompareAndSwap(false, true) {
		close(c.arrived)
		<-c.resume
	}
	return c.Context.Done()
}

func TestExpiredImageAppendCannotStartWhileCallerIsStillWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newTestStore(t)
		meta, err := s.NewSession(SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		s.stopStatsFlusher()
		owner := s.historyOwner(meta.ID)
		owner.mu.Lock()
		defer owner.mu.Unlock()

		held := s.lockSession(meta.ID)
		acquire := sessionLockAcquireFn
		queued, free := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() {
			held.Unlock()
			close(free)
		})
		var once sync.Once
		sessionLockAcquireFn = func(shard uint32, mu *sync.Mutex) {
			if mu == held.mu {
				once.Do(func() { close(queued) })
				<-free
			}
			acquire(shard, mu)
		}
		defer func() { sessionLockAcquireFn = acquire }()
		const limit = 10 * time.Second
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		caller := &parkedImageCountCaller{Context: ctx, arrived: make(chan struct{}), resume: make(chan struct{})}
		resume := sync.OnceFunc(func() { close(caller.resume) })
		begun := make(chan string, 1)
		restore := testseam.SetImageCallWrite(func(id string) { begun <- id }, nil)
		defer restore()
		returned := make(chan error, 1)
		go func() {
			returned <- s.AppendImageCall(caller, meta.ID, ImageCall{
				CallID: "waiting-picture", AgentID: "mia", Provider: "openrouter", Model: "typed/picture",
			})
		}()
		defer func() { unblock(); resume(); synctest.Wait() }()
		<-caller.arrived
		<-queued
		time.Sleep(limit + time.Nanosecond) // advance the deadline with both sides parked
		require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
		unblock()
		synctest.Wait()
		require.Empty(t, returned, "the caller has not yet handled its deadline")
		assert.Empty(t, begun, "a waiter released after its deadline cannot start a write")
		for _, row := range imageCallDiskRows(t, s.BaseDir(), meta.ID) {
			assert.NotEqual(t, EntryTypeImageCall, row.Type, "no expired write reaches the archive")
		}
		resume()
		require.Error(t, <-returned, "the expired call must not report a recorded picture")
	})
}
