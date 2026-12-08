//go:build linux || darwin

package omnpkg_test

// Unix parts of the rooted no-follow tests: a FIFO at the leaf, or swapped in
// before the open, is refused without blocking (O_NONBLOCK, B3 request 3).

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// ljWithin fails the test when fn does not return within d.
func ljWithin(t *testing.T, d time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("blocked for more than %v", d)
	}
}

func TestLJRootedFIFORefused(t *testing.T) {
	dir, root := ljRootTree(t)
	leaf := filepath.Join(dir, "notes", "day", "file.md")
	if err := os.Remove(leaf); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(leaf, 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	ljWithin(t, 5*time.Second, func() { _, _, err = ljReadIn(root, "notes/day/file.md") })
	ljCheckRefused(t, err, omnpkg.CheckNotRegular)
}

// TestLJRootedFIFOSwappedBeforeOpen: the leaf passes the checks as a regular
// file and is replaced by a FIFO with no writer just before the open. A
// blocking open would hang; the helper must return.
func TestLJRootedFIFOSwappedBeforeOpen(t *testing.T) {
	dir, root := ljRootTree(t)
	leaf := filepath.Join(dir, "notes", "day", "file.md")
	swapped := false
	restore := omnpkg.SetBeforeLeafOpenForTest(func(string) {
		if swapped {
			return
		}
		swapped = true
		if err := os.Remove(leaf); err != nil {
			t.Error(err)
			return
		}
		if err := syscall.Mkfifo(leaf, 0o600); err != nil {
			t.Error(err)
		}
	})
	defer restore()
	var got string
	var err error
	ljWithin(t, 5*time.Second, func() { got, _, err = ljReadIn(root, "notes/day/file.md") })
	if !swapped {
		t.Fatal("the swap did not run")
	}
	if got != "" {
		t.Fatalf("consumer received %q", got)
	}
	// The second attempt sees the FIFO at its check.
	ljCheckRefused(t, err, omnpkg.CheckNotRegular)
}
