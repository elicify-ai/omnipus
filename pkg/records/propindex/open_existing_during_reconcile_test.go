// Omnipus — opening an existing properties index while a reconcile of the same
// index is running.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package propindex

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// TestOpen_ExistingIndexDoesNotWaitForARunningReconcile — a reconcile holds the
// index's lock for a whole collection scan. Opening an index that already exists
// must not wait for it: Open returns without error while the lock is still held,
// and a search on the returned index gives the note stored before.
func TestOpen_ExistingIndexDoesNotWaitForARunningReconcile(t *testing.T) {
	store, path := openIndex(t, Options{})
	stored := plantNote(t, 1, "growing")
	mustUpsert(t, store, stored)

	// Reports an Open that found the lock held and is about to wait for it, so
	// that case fails at once. The time bound covers a wait by any other route.
	queued := make(chan struct{}, 1)
	setLockWaitProbe(t, func(p string) {
		if p == path {
			select {
			case queued <- struct{}{}:
			default:
			}
		}
	})

	opened := make(chan openOutcome, 1)
	received := false
	var got openOutcome

	recErr := store.Reconcile(func(Store) error {
		go func() {
			st, openErr := Open(context.Background(), path, Options{})
			opened <- openOutcome{st, openErr}
		}()

		select {
		case got = <-opened:
			received = true
		case <-queued:
			return errors.New("Open of the existing index waited for the reconcile lock while a reconcile held it")
		case <-time.After(openWaitBound):
			return fmt.Errorf("Open of the existing index had not returned after %s while a reconcile held the lock",
				openWaitBound)
		}
		if got.err != nil {
			return fmt.Errorf("Open of the existing index while a reconcile held the lock: %w", got.err)
		}

		// The lock has one slot. It must still be taken now that Open is back,
		// otherwise the return above says nothing about waiting.
		if held := len(reconcileLockFor(path).slot); held != 1 {
			return fmt.Errorf("reconcile lock holders after Open returned: got %d, want 1", held)
		}

		searchCtx, cancel := context.WithTimeout(context.Background(), openWaitBound)
		defer cancel()
		var found []string
		if err := got.store.Candidates(searchCtx, Selector{RecordType: "plant"},
			func(c Candidate) (Verdict, error) {
				found = append(found, c.Path)
				return Accepted, nil
			}); err != nil {
			return fmt.Errorf("search on the opened index while a reconcile held the lock: %w", err)
		}
		if want := []string{stored.Path}; !slices.Equal(found, want) {
			return fmt.Errorf("search on the opened index while a reconcile held the lock: got %q, want %q", found, want)
		}
		return nil
	})

	// The lock is released here. An Open that was still waiting can now finish;
	// collect it so its handle is closed before the folder is removed.
	if !received {
		select {
		case got = <-opened:
		case <-time.After(openWaitBound):
			t.Errorf("Open was still running %s after the reconcile released the lock", openWaitBound)
		}
	}
	if got.store != nil {
		if err := got.store.Close(); err != nil {
			t.Errorf("closing the second handle: %v", err)
		}
	}
	if recErr != nil {
		t.Fatal(recErr)
	}
}
