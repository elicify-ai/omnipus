// Package ownfolderlock is leaf test support: it must never import pkg/preview
// or its parent officepreview package. pkg/preview's own internal tests
// (package preview) call it, so importing either would create a test import
// cycle. Nothing under this package is linked by the product.
//
// Why it exists (#2054 Stage 3, lane PC diagnosis, CA ruling 01:58Z coord
// a17e26f8): every test program of one `go test` call sits in the same Go
// build folder, so "Omnipus's own folder" of a test binary,
// <dir(binary)>/../share/omnipus, is ONE folder shared by every package that
// runs at the same time. Helpers in several packages create it and delete it
// when their test ends. LockOwnFolder makes those tests take turns.
package ownfolderlock

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// heldEnv carries the lock path to child processes. A test that holds the
// lock and re-runs the test binary as a child (with the inherited
// environment) must not have that child wait for the lock its parent holds:
// the child runs inside the parent's turn. The value is the lock path, so a
// child whose binary sits in another folder (another own folder) still locks
// its own.
const heldEnv = "OMNIPUS_TEST_OWN_FOLDER_LOCK_HELD"

// In-process state. The file lock is per process: tests of one program that
// overlap (subtests, a helper called twice in one test, t.Parallel) share
// the process's hold, counted, and the file lock is released when the last
// one ends. Across processes the file lock is exclusive.
var (
	mu        sync.Mutex
	holders   int
	held      *os.File
	inherited bool
)

// LockOwnFolder takes the cross-process lock that guards
// <dir(test binary)>/../share/omnipus for the rest of the test t, blocking
// until it has it. Call it FIRST in a helper that creates or removes that
// folder, before the helper registers its own t.Cleanup: t.Cleanup runs last
// in, first out, so the lock is released after the helper's folder removal.
//
// The lock file is <dir(test binary)>/../.omnipus-own.lock, next to share/
// rather than inside it: some tests remove share/ entirely or make it
// mode 000 while they hold the lock, which must not take the lock file away
// from the programs waiting for it.
func LockOwnFolder(t testing.TB) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("own-folder lock: locate the test binary: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatalf("own-folder lock: resolve the test binary %s: %v", self, err)
	}
	path := filepath.Clean(filepath.Join(filepath.Dir(resolved), "..", ".omnipus-own.lock"))

	mu.Lock()
	defer mu.Unlock()
	if holders == 0 {
		if os.Getenv(heldEnv) == path {
			inherited = true
		} else {
			f, lockErr := acquire(path)
			if lockErr != nil {
				t.Fatalf("own-folder lock: %v", lockErr)
			}
			held = f
			if setErr := os.Setenv(heldEnv, path); setErr != nil {
				_ = release(held)
				held = nil
				t.Fatalf("own-folder lock: mark the lock as held for child processes: %v", setErr)
			}
		}
	}
	holders++
	t.Cleanup(unlock)
}

func unlock() {
	mu.Lock()
	defer mu.Unlock()
	holders--
	if holders > 0 {
		return
	}
	if inherited {
		inherited = false
		return
	}
	_ = os.Unsetenv(heldEnv)
	f := held
	held = nil
	if err := release(f); err != nil {
		// A failed unlock leaves the other test programs waiting; the lock
		// still goes away when this process exits. Say so on stderr, which
		// `go test` prints with the package result.
		fmt.Fprintf(os.Stderr, "own-folder lock: release %s: %v\n", f.Name(), err)
	}
}

// acquire opens (creating if needed) the lock file and blocks until this
// process holds its exclusive lock. If the file was removed or replaced while
// this process waited, the lock it got guards nothing anyone else can open,
// so it starts again on the file now at path.
func acquire(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create the folder of %s: %w", path, err)
	}
	for {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", path, err)
		}
		if err := lockFile(f); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		got, statErr := f.Stat()
		now, pathErr := os.Stat(path)
		if statErr == nil && pathErr == nil && os.SameFile(got, now) {
			return f, nil
		}
		if statErr != nil {
			_ = release(f)
			return nil, fmt.Errorf("stat the locked %s: %w", path, statErr)
		}
		_ = release(f)
	}
}

func release(f *os.File) error {
	unlockErr := unlockFile(f)
	closeErr := f.Close()
	if unlockErr != nil {
		return unlockErr
	}
	return closeErr
}
