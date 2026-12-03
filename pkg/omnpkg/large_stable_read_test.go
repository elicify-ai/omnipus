package omnpkg_test

// LJT-05 (ReadStable part), spec-large-files-jobs.md LJ-05, DLJ-3 and
// scenario LJ-S-07: a file is copied once; when it changes during the copy it
// is copied again once; a second change refuses agent_file_unreadable with
// check changed_while_reading, naming the file and the item. The "seam" that
// changes the file is the consumer itself, which runs during the copy.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func ljWriteFile(t *testing.T, path, body string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func ljOpts() omnpkg.StableReadOptions {
	return omnpkg.StableReadOptions{File: "SOUL.md", MaxBytes: 1 << 20, Detail: []string{"agent_id", "writer"}}
}

var ljT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestLJStableReadUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	ljWriteFile(t, path, "steady text", ljT0)
	calls := 0
	var got bytes.Buffer
	present, err := omnpkg.ReadStable(path, ljOpts(), func(r io.Reader) error {
		calls++
		got.Reset()
		_, err := io.Copy(&got, r)
		return err
	})
	if err != nil || !present {
		t.Fatalf("ReadStable: present=%v err=%v", present, err)
	}
	if calls != 1 || got.String() != "steady text" {
		t.Fatalf("calls=%d body=%q, want one copy of the file", calls, got.String())
	}
}

func TestLJStableReadChangedOnceThenCopiedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	ljWriteFile(t, path, "first", ljT0)
	calls := 0
	var got bytes.Buffer
	present, err := omnpkg.ReadStable(path, ljOpts(), func(r io.Reader) error {
		calls++
		got.Reset()
		if _, err := io.Copy(&got, r); err != nil {
			return err
		}
		if calls == 1 { // the edit lands during the first copy
			ljWriteFile(t, path, "second version", ljT0.Add(time.Minute))
		}
		return nil
	})
	if err != nil || !present {
		t.Fatalf("ReadStable: present=%v err=%v", present, err)
	}
	if calls != 2 || got.String() != "second version" {
		t.Fatalf("calls=%d body=%q, want a second copy holding the edited text", calls, got.String())
	}
}

func TestLJStableReadChangedTwiceRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	ljWriteFile(t, path, "v0", ljT0)
	calls := 0
	_, err := omnpkg.ReadStable(path, ljOpts(), func(r io.Reader) error {
		calls++
		_, _ = io.Copy(io.Discard, r)
		ljWriteFile(t, path, "v"+string(rune('0'+calls))+" longer", ljT0.Add(time.Duration(calls)*time.Minute))
		return nil
	})
	pe := ljPackageError(t, err, "agent_file_unreadable")
	want := map[string]string{"check": "changed_while_reading", "file": "SOUL.md", "agent_id": "writer"}
	for k, v := range want {
		if pe.Detail[k] != v {
			t.Fatalf("details[%s]=%q, want %q (all: %v)", k, pe.Detail[k], v, pe.Detail)
		}
	}
	if calls != 2 {
		t.Fatalf("copied %d times, want exactly 2 (one re-read)", calls)
	}
}

func TestLJStableReadSameSizeEditSeenByModTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	ljWriteFile(t, path, "aaaa", ljT0)
	calls := 0
	_, err := omnpkg.ReadStable(path, ljOpts(), func(r io.Reader) error {
		calls++
		_, _ = io.Copy(io.Discard, r)
		ljWriteFile(t, path, "bbbb", ljT0.Add(time.Duration(calls)*time.Minute)) // same size, new time
		return nil
	})
	ljPackageError(t, err, "agent_file_unreadable")
	if calls != 2 {
		t.Fatalf("copied %d times, want 2", calls)
	}
}

func TestLJStableReadOwnCodeAndRules(t *testing.T) {
	dir := t.TempDir()
	noCall := func(io.Reader) error { t.Fatal("consumer called for a refused file"); return nil }

	// Absent: not present, no error, consumer not called.
	present, err := omnpkg.ReadStable(filepath.Join(dir, "AGENT.md"), ljOpts(), noCall)
	if err != nil || present {
		t.Fatalf("absent file: present=%v err=%v", present, err)
	}

	// Too large before opening.
	big := filepath.Join(dir, "big.md")
	ljWriteFile(t, big, "12345", ljT0)
	opts := ljOpts()
	opts.MaxBytes = 4
	_, err = omnpkg.ReadStable(big, opts, noCall)
	if pe := ljPackageError(t, err, "agent_file_unreadable"); pe.Detail["check"] != "too_large" {
		t.Fatalf("check %q, want too_large", pe.Detail["check"])
	}

	// A folder is not a regular file.
	_, err = omnpkg.ReadStable(dir, ljOpts(), noCall)
	if pe := ljPackageError(t, err, "agent_file_unreadable"); pe.Detail["check"] != "not_regular" {
		t.Fatalf("check %q, want not_regular", pe.Detail["check"])
	}

	// The element's own code is used when given.
	opts = ljOpts()
	opts.Code = "skill_file_unreadable"
	opts.MaxBytes = 4
	_, err = omnpkg.ReadStable(big, opts, noCall)
	ljPackageError(t, err, "skill_file_unreadable")

	// A consumer error is returned as it is.
	ok := filepath.Join(dir, "ok.md")
	ljWriteFile(t, ok, "x", ljT0)
	boom := errors.New("sink full")
	_, err = omnpkg.ReadStable(ok, ljOpts(), func(io.Reader) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("consumer error lost: %v", err)
	}

	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link.md")
		if err = os.Symlink(ok, link); err != nil {
			t.Fatal(err)
		}
		_, err = omnpkg.ReadStable(link, ljOpts(), noCall)
		if pe := ljPackageError(t, err, "agent_file_unreadable"); pe.Detail["check"] != "link" {
			t.Fatalf("check %q, want link", pe.Detail["check"])
		}
	}
}

// TestLJStableReadGrowsPastCapDuringCopy: a file that grows past the cap
// while it is copied is refused too_large, and the consumer never receives
// more than MaxBytes bytes of it.
func TestLJStableReadGrowsPastCapDuringCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	ljWriteFile(t, path, "abc", ljT0)
	opts := ljOpts()
	opts.MaxBytes = 4
	most := 0
	_, err := omnpkg.ReadStable(path, opts, func(r io.Reader) error {
		// Grow the open file before reading it.
		ljWriteFile(t, path, "abcdefgh", ljT0.Add(time.Minute))
		var got bytes.Buffer
		_, cerr := io.Copy(&got, r)
		if got.Len() > most {
			most = got.Len()
		}
		return cerr
	})
	if pe := ljPackageError(t, err, "agent_file_unreadable"); pe.Detail["check"] != "too_large" {
		t.Fatalf("check %q, want too_large", pe.Detail["check"])
	}
	if most > 4 {
		t.Fatalf("the consumer received %d bytes, more than the 4-byte cap", most)
	}
}

// TestLJStableReadInRoot: the os.Root form (B5 request R-B5-7) reads a file
// inside the root, re-reads on a change like ReadStable, and never leaves the
// root: a name with ".." is refused unreadable and nothing is passed on.
func TestLJStableReadInRoot(t *testing.T) {
	outer := t.TempDir()
	roomDir := filepath.Join(outer, "room")
	if err := os.MkdirAll(filepath.Join(roomDir, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	ljWriteFile(t, filepath.Join(roomDir, "notes", "a.md"), "inside", ljT0)
	ljWriteFile(t, filepath.Join(outer, "secret.md"), "outside", ljT0)
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	var got bytes.Buffer
	calls := 0
	present, err := omnpkg.ReadStableIn(root, filepath.Join("notes", "a.md"), ljOpts(), func(r io.Reader) error {
		calls++
		got.Reset()
		if _, cerr := io.Copy(&got, r); cerr != nil {
			return cerr
		}
		if calls == 1 {
			ljWriteFile(t, filepath.Join(roomDir, "notes", "a.md"), "inside, edited", ljT0.Add(time.Minute))
		}
		return nil
	})
	if err != nil || !present || calls != 2 || got.String() != "inside, edited" {
		t.Fatalf("present=%v err=%v calls=%d body=%q, want the re-read edited text", present, err, calls, got.String())
	}

	_, err = omnpkg.ReadStableIn(root, filepath.Join("..", "secret.md"), ljOpts(), func(io.Reader) error {
		t.Fatal("a file outside the root was opened")
		return nil
	})
	if pe := ljPackageError(t, err, "agent_file_unreadable"); pe.Detail["check"] != "unreadable" {
		t.Fatalf("check %q, want unreadable", pe.Detail["check"])
	}
}
