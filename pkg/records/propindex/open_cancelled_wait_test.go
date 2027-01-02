// Omnipus — cancelling a caller that waits for another opening of a new
// properties index.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package propindex

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// openWaitBound limits every step that would otherwise hang the test.
const openWaitBound = 10 * time.Second

// doneSignalContext closes asked the first time its Done channel is requested.
// A caller has to request that channel before it can wait on cancellation.
type doneSignalContext struct {
	context.Context
	once  sync.Once
	asked chan struct{}
}

func (c *doneSignalContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.asked) })
	return c.Context.Done()
}

// holdFirstConnection takes the place of another caller that is in the middle
// of opening the index at path. The returned release may be called repeatedly.
func holdFirstConnection(t *testing.T, path string) (slot chan struct{}, release func()) {
	t.Helper()
	key := filepath.Clean(path)
	firstConnections.Lock()
	_, exists := firstConnections.byPath[key]
	if !exists {
		slot = make(chan struct{}, 1)
		slot <- struct{}{}
		firstConnections.byPath[key] = slot
	}
	firstConnections.Unlock()
	if exists {
		t.Fatalf("index %q was already opened, so it is not new", path)
	}
	var once sync.Once
	return slot, func() { once.Do(func() { <-slot }) }
}

func TestOpen_CancelledWhileWaitingForAnotherOpeningReturnsCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "properties.db")
	slot, release := holdFirstConnection(t, path)

	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &doneSignalContext{Context: parent, asked: make(chan struct{})}

	var openErr error
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		store, err := Open(ctx, path, Options{})
		openErr = err
		if err == nil {
			if cerr := store.Close(); cerr != nil {
				t.Errorf("closing the store the waiting caller received: %v", cerr)
			}
		}
	}()
	// Registered after TempDir, so it runs before the folder is removed.
	t.Cleanup(func() {
		release()
		select {
		case <-returned:
		case <-time.After(openWaitBound):
			t.Errorf("the waiting caller was still running %s after the index was released", openWaitBound)
		}
	})

	// The other opening holds the index, so once the caller asks for the
	// cancellation channel it has reached its wait and cannot get past it.
	select {
	case <-ctx.asked:
	case <-returned:
		t.Fatalf("Open returned while another opening held the index (error: %v)", openErr)
	case <-time.After(openWaitBound):
		t.Fatalf("the caller did not watch for cancellation within %s while another opening held the index", openWaitBound)
	}

	cancel()
	select {
	case <-returned:
	case <-time.After(openWaitBound):
		t.Fatalf("the cancelled caller was still waiting %s after its cancellation", openWaitBound)
	}
	if !errors.Is(openErr, context.Canceled) {
		t.Fatalf("Open of the cancelled caller returned error %v, want %v", openErr, context.Canceled)
	}
	if got := len(slot); got != 1 {
		t.Fatalf("the other opening's hold on the index: got %d, want 1; the cancelled caller released it", got)
	}

	// The other opening finishes. The next search on the collection has to work.
	release()
	nextCtx, nextCancel := context.WithTimeout(context.Background(), openWaitBound)
	defer nextCancel()
	store, err := Open(nextCtx, path, Options{})
	if err != nil {
		t.Fatalf("Open after the cancelled wait: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("Close: %v", closeErr)
		}
	})
	if upsertErr := store.UpsertNote(nextCtx, plantNote(t, 1, "growing")); upsertErr != nil {
		t.Fatalf("UpsertNote after the cancelled wait: %v", upsertErr)
	}
	count, err := store.CountCandidates(nextCtx, Selector{RecordType: "plant"})
	if err != nil {
		t.Fatalf("search after the cancelled wait: %v", err)
	}
	if count != 1 {
		t.Fatalf("search after the cancelled wait found %d plant notes, want 1", count)
	}
}
