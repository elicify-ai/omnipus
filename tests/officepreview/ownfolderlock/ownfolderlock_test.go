//go:build unix

package ownfolderlock

import (
	"context"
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
		} else if err != unix.EWOULDBLOCK {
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
