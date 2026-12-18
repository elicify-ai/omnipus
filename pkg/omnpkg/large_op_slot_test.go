package omnpkg

import (
	"context"
	"errors"
	"testing"
	"time"
)

// stillWaiting is how long a test watches a waiting Acquire to see that it
// has not returned. It proves nothing about time; a wrong slot returns at
// once.
const stillWaiting = 100 * time.Millisecond

type acquireResult struct {
	release func()
	err     error
}

func acquireAsync(ctx context.Context, s *OpSlot) <-chan acquireResult {
	out := make(chan acquireResult, 1)
	go func() {
		r, err := s.Acquire(ctx)
		out <- acquireResult{r, err}
	}()
	return out
}

func requireWaiting(t *testing.T, ch <-chan acquireResult, what string) {
	t.Helper()
	select {
	case r := <-ch:
		t.Fatalf("%s: returned while the slot is taken (err %v)", what, r.err)
	case <-time.After(stillWaiting):
	}
}

func requireAcquired(t *testing.T, ch <-chan acquireResult, what string) func() {
	t.Helper()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("%s: %v", what, r.err)
		}
		return r.release
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: never got the free slot", what)
		return nil
	}
}

// TestLJOpSlot (LJ-12 / CA ruling 38): one package operation at a time; the
// second waits, is never refused, and completes when the first ends; a
// waiter whose context ends leaves the slot as it was; release is once only.
func TestLJOpSlot(t *testing.T) {
	ctx := context.Background()

	t.Run("second operation waits, then completes", func(t *testing.T) {
		s := NewOpSlot()
		first, err := s.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		second := acquireAsync(ctx, s)
		requireWaiting(t, second, "second")
		first()
		requireAcquired(t, second, "second")()
	})

	t.Run("a waiter whose context ends takes nothing", func(t *testing.T) {
		s := NewOpSlot()
		first, err := s.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		wctx, cancel := context.WithCancel(ctx)
		waiter := acquireAsync(wctx, s)
		requireWaiting(t, waiter, "waiter")
		cancel()
		select {
		case r := <-waiter:
			if !errors.Is(r.err, context.Canceled) || r.release != nil {
				t.Fatalf("cancelled waiter: release %v err %v, want nil and context.Canceled", r.release != nil, r.err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("cancelled waiter never returned")
		}
		// The slot is still the first holder's: a new waiter waits.
		third := acquireAsync(ctx, s)
		requireWaiting(t, third, "third after the cancelled waiter")
		first()
		requireAcquired(t, third, "third")()
	})

	t.Run("an ended context is refused before waiting", func(t *testing.T) {
		s := NewOpSlot()
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if r, err := s.Acquire(cctx); !errors.Is(err, context.Canceled) || r != nil {
			t.Fatalf("got release %v err %v", r != nil, err)
		}
		requireAcquired(t, acquireAsync(ctx, s), "after the refused call")()
	})

	t.Run("release twice frees once", func(t *testing.T) {
		s := NewOpSlot()
		first, err := s.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		first()
		first()
		second, err := s.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		third := acquireAsync(ctx, s)
		requireWaiting(t, third, "third while second holds the slot")
		second()
		requireAcquired(t, third, "third")()
	})

	t.Run("the process slot is one slot", func(t *testing.T) {
		first, err := AcquirePackageOp(ctx)
		if err != nil {
			t.Fatal(err)
		}
		second := make(chan acquireResult, 1)
		go func() {
			r, err := AcquirePackageOp(ctx)
			second <- acquireResult{r, err}
		}()
		requireWaiting(t, second, "second process-slot caller")
		first()
		requireAcquired(t, second, "second process-slot caller")()
	})
}
