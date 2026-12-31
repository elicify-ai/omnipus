//go:build !windows && s1seams

package tools

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestFileToolOrder_B4_SameTargetAppendsContendOnHeldLock exercises #2486 B4
// (Files and notes): two real appends to one file serialize and both survive.
// A failed acquisition is observed from the second call itself, not inferred
// from whether the worker is quiet or whether the file still looks unchanged.
func TestFileToolOrder_B4_SameTargetAppendsContendOnHeldLock(t *testing.T) {
	const phase = "B4 same-file appends"
	const base, firstText, secondText = "base-2486\n", "first-2486\n", "second-2486\n"
	const first, second = "first append", "second append"

	w := newFileOrderWorld(t)
	target := filepath.Join(w.work, "same-file-wait-2486.txt")
	require.NoError(t, os.WriteFile(target, []byte(base), 0o600), "seed the synthetic file")
	realTarget := fileOrderRealPath(t, target)
	stripe := fileOrderStripe(realTarget)

	type callerKey struct{}
	type event struct {
		FileChangeLockObservation
		caller   string
		released bool
	}

	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	released := func() bool {
		select {
		case <-release:
			return true
		default:
			return false
		}
	}
	// The expected sequence is first acquired, second contended, second acquired.
	events := make(chan event, 3)
	var overflow atomic.Bool
	restore := SetFileChangeLockAcquiredForTest(func(observation FileChangeLockObservation) {
		if observation.Context == nil {
			return
		}
		caller, _ := observation.Context.Value(callerKey{}).(string)
		if caller != first && caller != second {
			return
		}
		select {
		case events <- event{FileChangeLockObservation: observation, caller: caller, released: released()}:
		default:
			overflow.Store(true)
		}
		if caller == first && !observation.Contended {
			<-release
		}
	})

	runCtx, cancel := context.WithCancel(w.ctx)
	type update struct {
		done                  chan struct{}
		result                *ToolResult
		returnedBeforeRelease bool
	}
	var started []*update
	t.Cleanup(func() {
		cancel()
		unblock()
		// Always restore only after the actual calls have exited, including
		// assertion failures. The lead's named Go run bounds a wedged process.
		for _, call := range started {
			<-call.done
		}
		restore()
	})
	start := func(caller, text string) *update {
		call := &update{done: make(chan struct{})}
		started = append(started, call)
		ctx := context.WithValue(runCtx, callerKey{}, caller)
		go func() {
			defer close(call.done)
			call.result = w.append.Execute(ctx, map[string]any{"path": target, "content": text})
			call.returnedBeforeRelease = !released()
		}()
		return call
	}
	waitEvent := func(call *update, want string) event {
		t.Helper()
		select {
		case got := <-events:
			return got
		case <-call.done:
			t.Fatalf("%s: tool returned before observing %s: %+v", phase, want, call.result)
		case <-time.After(fileOrderHookWait):
			t.Fatalf("%s: did not observe %s within the harness bound %s", phase, want, fileOrderHookWait)
		}
		return event{} // unreachable after Fatalf
	}

	a := start(first, firstText)
	held := waitEvent(a, "the first append acquire the file lock")
	require.Equal(t, first, held.caller, "the holder must be the first call")
	require.False(t, held.Contended, "the first call must have acquired the file lock")
	require.False(t, held.released, "the holder must report its acquisition before release")
	require.Equal(t, realTarget, held.RealPath, "the holder must have selected the exact real target")
	require.Truef(t, held.Lock == stripe, "the holder must own the real target's mutex: got %p, want %p", held.Lock, stripe)
	if stripe.TryLock() {
		stripe.Unlock()
		t.Fatal("B4 same-file appends: the first call reported acquisition without holding the target mutex")
	}

	b := start(second, secondText)
	contender := waitEvent(b, "the second append fail acquisition of the held file lock")
	require.Equal(t, second, contender.caller, "only the second call's own observation proves contention")
	require.True(t, contender.Contended, "the second call must fail acquisition, not acquire the lock before release")
	require.False(t, contender.released, "the second call must encounter the held mutex before the first is released")
	require.Equal(t, realTarget, contender.RealPath, "the contender must resolve the exact same real target")
	require.Truef(t, contender.Lock == held.Lock, "the contender must attempt the exact held mutex: got %p, want %p", contender.Lock, held.Lock)

	whileHeld, err := os.ReadFile(target)
	require.NoError(t, err, "read the file before releasing the first append")
	require.Equal(t, base, string(whileHeld), "neither body may have changed the file while the first call is held before I/O")

	unblock()
	fileOrderWaitStep(t, phase, "the first append after release", a.done)
	fileOrderWaitStep(t, phase, "the second append after release", b.done)
	require.False(t, overflow.Load(), "unexpected extra lock observations from the two calls")
	require.Equal(t, 1, len(events), "only the second call's eventual acquisition should follow its failed attempt")
	acquired := <-events
	require.Equal(t, second, acquired.caller, "the eventual acquisition must belong to the second call")
	require.False(t, acquired.Contended, "the second call must eventually acquire the lock")
	require.True(t, acquired.released, "the second call cannot acquire the lock before release")
	require.Equal(t, realTarget, acquired.RealPath, "the second call must acquire for the exact target")
	require.Truef(t, acquired.Lock == held.Lock, "the second call must acquire the same mutex: got %p, want %p", acquired.Lock, held.Lock)

	require.False(t, a.returnedBeforeRelease, "the held append must not finish before release")
	require.False(t, b.returnedBeforeRelease, "the contending append must not finish before release")
	require.NotNil(t, a.result, "the first append must return a tool result")
	require.NotNil(t, b.result, "the second append must return a tool result")
	require.Falsef(t, a.result.IsError, "the first append must succeed: %s", a.result.ForLLM)
	require.Falsef(t, b.result.IsError, "the second append must succeed: %s", b.result.ForLLM)
	saved, err := os.ReadFile(target)
	require.NoError(t, err, "reopen the file after both calls finish")
	require.Equal(t, base+firstText+secondText, string(saved), "the second read-modify-write must keep the original and the first change in order")
}
