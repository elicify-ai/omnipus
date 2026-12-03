//go:build linux

package omnpkg_test

// Open watcher (base S6, B5-T01): inotify IN_OPEN on the sentinel proves the
// target of a swapped-in link is never opened, not only never delivered.
// Positive control: opening the sentinel through the link raises the event.

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// ljOpenWatch watches path for IN_OPEN; count returns the events so far.
func ljOpenWatch(t *testing.T, path string) (count func() int) {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	if _, err := unix.InotifyAddWatch(fd, path, unix.IN_OPEN); err != nil {
		t.Fatal(err)
	}
	total := 0
	return func() int {
		buf := make([]byte, 4096)
		for {
			n, err := unix.Read(fd, buf)
			if n <= 0 || err != nil {
				return total
			}
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
				if ev.Mask&unix.IN_OPEN != 0 {
					total++
				}
				off += unix.SizeofInotifyEvent + int(ev.Len)
			}
		}
	}
}

func TestLJRootedSwapNeverOpensTarget(t *testing.T) {
	dir, root := ljRootTree(t)
	leaf := filepath.Join(dir, "notes", "day", "file.md")
	sentinel := filepath.Join(dir, "control", "counters.jsonl")
	opens := ljOpenWatch(t, sentinel)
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
		if err := os.Symlink(sentinel, leaf); err != nil {
			t.Error(err)
		}
	})
	_, _, err := ljReadIn(root, "notes/day/file.md")
	restore()
	if !swapped || err == nil {
		t.Fatalf("swapped=%v err=%v, want the swap and a refusal", swapped, err)
	}
	if n := opens(); n != 0 {
		t.Fatalf("the sentinel was opened %d times", n)
	}
	// Positive control: a following open through the link is seen.
	b, err := os.ReadFile(leaf)
	if err != nil || string(b) != ljSentinel {
		t.Fatalf("control read = %q, %v", b, err)
	}
	if n := opens(); n == 0 {
		t.Fatal("the watcher did not see the control open")
	}
}
