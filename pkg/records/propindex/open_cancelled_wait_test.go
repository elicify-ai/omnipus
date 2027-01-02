// Omnipus — cancelling a caller that waits for another opening of a new
// properties index.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package propindex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// blockedInConnect reports whether a goroutine started by the named test is
// blocked in the select of (*Index).connect. A select is reported as blocked
// only when none of its cases could proceed.
func blockedInConnect(testName string) bool {
	buf := make([]byte, 1<<20)
	dump := string(buf[:runtime.Stack(buf, true)])
	for _, goroutine := range strings.Split(dump, "\n\n") {
		lines := strings.SplitN(goroutine, "\n", 3)
		if len(lines) > 1 && strings.Contains(lines[0], "[select") &&
			strings.Contains(lines[1], ".(*Index).connect(") && strings.Contains(goroutine, testName) {
			return true
		}
	}
	return false
}

// awaitBlockedCaller returns once the caller is blocked in its wait. It fails
// the test if Open returns first. The bound only stops a hang.
func awaitBlockedCaller(t *testing.T, returned <-chan struct{}, openErr *error) {
	t.Helper()
	deadline := time.Now().Add(openWaitBound)
	for !blockedInConnect(t.Name()) {
		select {
		case <-returned:
			t.Fatalf("Open returned while another opening held the index (error: %v)", *openErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the caller was not blocked in its wait within %s while another opening held the index",
				openWaitBound)
		}
		runtime.Gosched()
	}
}

// requireNeverConnected fails if anything was written to the index file. Open
// creates the file empty before it waits, and the first connection writes it.
func requireNeverConnected(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("reading the index file after the cancelled wait: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("the index file holds %d bytes after the cancelled wait, want 0; the cancelled caller connected",
			info.Size())
	}
}

// requireSameFreeSlot fails unless path still has the slot the waiting caller
// used and nothing holds it. A replaced slot would let a later caller pass
// while an earlier one still waits on the old one.
func requireSameFreeSlot(t *testing.T, path string, want chan struct{}) {
	t.Helper()
	firstConnections.Lock()
	got, ok := firstConnections.byPath[filepath.Clean(path)]
	firstConnections.Unlock()
	if !ok {
		t.Fatalf("the index has no slot any more after the next opening, want the same slot kept")
	}
	if got != want {
		t.Fatalf("the index has a different slot after the next opening, want the same slot kept")
	}
	if held := len(got); held != 0 {
		t.Fatalf("holds on the index after the next opening: got %d, want 0", held)
	}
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

	// Asking for the cancellation channel shows that the caller watches for
	// cancellation, not that it has to wait: that is checked after this select.
	select {
	case <-ctx.asked:
	case <-returned:
		t.Fatalf("Open returned while another opening held the index (error: %v)", openErr)
	case <-time.After(openWaitBound):
		t.Fatalf("the caller did not watch for cancellation within %s while another opening held the index", openWaitBound)
	}
	awaitBlockedCaller(t, returned, &openErr)

	cancel()
	select {
	case <-returned:
	case <-time.After(openWaitBound):
		t.Fatalf("the cancelled caller was still waiting %s after its cancellation", openWaitBound)
	}
	if !errors.Is(openErr, context.Canceled) {
		t.Fatalf("Open of the cancelled caller returned error %v, want %v", openErr, context.Canceled)
	}
	const waitMessage = "gave up waiting for another opening"
	if !strings.Contains(openErr.Error(), waitMessage) {
		t.Fatalf("Open of the cancelled caller returned error %q, want one saying it %q", openErr, waitMessage)
	}
	if got := len(slot); got != 1 {
		t.Fatalf("the other opening's hold on the index: got %d, want 1; the cancelled caller released it", got)
	}
	requireNeverConnected(t, path)

	// The other opening finishes. The next search on the collection has to work.
	release()
	nextCtx, nextCancel := context.WithTimeout(context.Background(), openWaitBound)
	defer nextCancel()
	store, err := Open(nextCtx, path, Options{})
	if err != nil {
		t.Fatalf("Open after the cancelled wait: %v", err)
	}
	requireSameFreeSlot(t, path, slot)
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
