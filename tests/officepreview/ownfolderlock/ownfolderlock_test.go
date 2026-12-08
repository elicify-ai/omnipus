//go:build unix

package ownfolderlock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// hangGuard is only a guard against a hang: reaching it FAILS the test. No
// test here passes because a clock ran out; each passes on what it observes.
const hangGuard = 2 * time.Minute

func lockPathOfThisBinary(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(filepath.Dir(resolved), "..", ".omnipus-own.lock"))
}

// After the last holder ends, this process lets go of the lock. This is
// checked inside the process, from the lock code's own state, and NOT by
// taking the shared lock file: another test program waiting on that file
// would win it at release, and this test would fail by chance.
// It is the FIRST test in the file on purpose: a lock code that never lets go
// would block every later test, and this test names that fault before any hang.
func TestLockOwnFolder_ReleasedAfterTheLastHolderEnds(t *testing.T) {
	path := lockPathOfThisBinary(t)
	var handle *os.File
	t.Run("holder", func(t *testing.T) {
		LockOwnFolder(t)
		requireHeld(t, path, "while the holding subtest runs")
		mu.Lock()
		handle = held
		mu.Unlock()
	})
	if handle == nil {
		t.Fatal("while holding, the lock code kept no open lock file")
	}
	mu.Lock()
	n, h, env, inh := holders, held, os.Getenv(heldEnv), inherited
	mu.Unlock()
	if n != 0 {
		t.Errorf("holders = %d after the only holder ended, want 0", n)
	}
	if h != nil {
		t.Errorf("the lock code still keeps the lock file open after the last holder ended")
	}
	if env != "" {
		t.Errorf("%s = %q after the last holder ended, want it unset", heldEnv, env)
	}
	if inh {
		t.Errorf("the inherited flag is still set after the last holder ended")
	}
	if _, err := handle.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the lock file handle was not closed after the last holder ended (Stat error: %v)", err)
	}
}

// A helper that is called twice in one test (or by a test and its subtest)
// must not wait for the lock its own process already holds.
func TestLockOwnFolder_CalledTwiceInOneTestDoesNotHang(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		LockOwnFolder(t)
		LockOwnFolder(t)
	}()
	select {
	case <-done:
	case <-time.After(hangGuard):
		t.Fatal("the second LockOwnFolder in the same process hung")
	}
	mu.Lock()
	defer mu.Unlock()
	if holders != 2 {
		t.Fatalf("holders = %d after two calls in one test, want 2", holders)
	}
}

// The file lock must still be held when a cleanup registered AFTER the helper
// runs (this stands for the helper's RemoveAll of the own folder): cleanups run
// last in, first out, so the unlock comes after it. A second open file
// description conflicts with the holder's flock even inside one process.
func TestLockOwnFolder_StillHeldWhenLaterCleanupRuns(t *testing.T) {
	LockOwnFolder(t)
	path := lockPathOfThisBinary(t)
	t.Cleanup(func() {
		f, err := os.OpenFile(path, os.O_RDWR, 0o644)
		if err != nil {
			t.Errorf("open the lock file: %v", err)
			return
		}
		defer f.Close()
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
			t.Errorf("the lock was NOT held when the helper's cleanup ran: another program could enter the own folder now")
		} else if !errors.Is(err, unix.EWOULDBLOCK) {
			t.Errorf("non-blocking flock failed with %v, want EWOULDBLOCK (lock held)", err)
		}
	})
}

// Child body for the next test; it only runs inside it.
func TestLockOwnFolder_ChildBody(t *testing.T) {
	mark := os.Getenv("OWNFOLDERLOCK_TEST_CHILD_MARK")
	if mark == "" {
		t.Skip("child body: runs only as a child of TestLockOwnFolder_InheritingChildRunsInsideParentsTurn")
	}
	LockOwnFolder(t)
	if err := os.WriteFile(mark, []byte("got"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A re-run of the test binary that inherits the environment runs inside its
// parent's turn: it must finish while the parent still holds the lock. The
// pass condition is that the child exits 0 and wrote its mark; the context
// is only a hang guard.
func TestLockOwnFolder_InheritingChildRunsInsideParentsTurn(t *testing.T) {
	LockOwnFolder(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(t.TempDir(), "mark")
	ctx, cancel := context.WithTimeout(context.Background(), hangGuard)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestLockOwnFolder_ChildBody$")
	cmd.Env = append(os.Environ(), "OWNFOLDERLOCK_TEST_CHILD_MARK="+mark)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child did not finish inside the parent's turn: %v\n%s", err, out)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("child exited but did not run the locked body: %v", err)
	}
}

// tryLockFromSeparateOpen reports the result of a non-blocking exclusive flock
// taken from a new open file: nil means the lock was free (and is released
// again at once), EWOULDBLOCK means somebody holds it.
func tryLockFromSeparateOpen(t *testing.T, path string) error {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatalf("open the lock file: %v", err)
	}
	defer f.Close()
	err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	}
	return err
}

func holderCount() int {
	mu.Lock()
	defer mu.Unlock()
	return holders
}

func requireHeld(t *testing.T, path, when string) {
	t.Helper()
	if err := tryLockFromSeparateOpen(t, path); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Errorf("%s: want the lock still held (EWOULDBLOCK), got %v", when, err)
	}
}

// Three overlapping holders in one process (a test, its subtest and that
// subtest's subtest): the count is 3, and the file lock stays held after the
// innermost and after the middle holder end, until only the outer one is left.
func TestLockOwnFolder_ThreeOverlappingHoldersKeepTheLockUntilTheLastEnds(t *testing.T) {
	path := lockPathOfThisBinary(t)
	LockOwnFolder(t)
	t.Run("second", func(t *testing.T) {
		LockOwnFolder(t)
		t.Run("third", func(t *testing.T) {
			LockOwnFolder(t)
			if n := holderCount(); n != 3 {
				t.Errorf("holders = %d with three live holders, want 3", n)
			}
			requireHeld(t, path, "with three holders live")
		})
		if n := holderCount(); n != 2 {
			t.Errorf("holders = %d after the third ended, want 2", n)
		}
		requireHeld(t, path, "after the third (innermost) holder ended")
	})
	if n := holderCount(); n != 1 {
		t.Errorf("holders = %d after the second ended, want 1", n)
	}
	requireHeld(t, path, "after the second holder ended, the first still inside the folder")
}
