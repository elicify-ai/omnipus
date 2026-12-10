package omnpkg_test

// Base spec S4 (PrivateStore, I23 and I29) for export and review runs,
// spec-large-files-jobs.md DLJ-2: a 0700 folder of 0600 files; Create makes
// a new file and fails when the name exists; names are one safe segment;
// Remove of a missing name is not an error; List filters by prefix.

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func ljWriteStore(t *testing.T, s *omnpkg.DirStore, name, body string) {
	t.Helper()
	w, err := s.Create(name)
	if err != nil {
		t.Fatalf("Create %s: %v", name, err)
	}
	if _, err := io.WriteString(w, body); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close %s: %v", name, err)
	}
}

func TestLJPrivateStoreWriteReopenRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run", "private")
	s, err := omnpkg.OpenDirStore(dir)
	if err != nil {
		t.Fatalf("OpenDirStore: %v", err)
	}
	defer s.Close()
	ljWriteStore(t, s, "capture-1", "one")
	ljWriteStore(t, s, "capture-2", "two")
	ljWriteStore(t, s, "before-x", "b")

	if runtime.GOOS != "windows" {
		fi, serr := os.Stat(dir)
		if serr != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("folder mode = %v (err %v), want 0700", fi.Mode().Perm(), serr)
		}
		fi, serr = os.Stat(filepath.Join(dir, "capture-1"))
		if serr != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("file mode = %v (err %v), want 0600", fi.Mode().Perm(), serr)
		}
	}

	// Create never replaces.
	if _, cerr := s.Create("capture-1"); !errors.Is(cerr, fs.ErrExist) {
		t.Fatalf("second Create of the same name: err=%v, want fs.ErrExist", cerr)
	}
	rc, err := s.Open("capture-1")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "one" {
		t.Fatalf("reopen = %q, want the first write", got)
	}

	names, err := s.List("capture-")
	if err != nil || len(names) != 2 || names[0] != "capture-1" || names[1] != "capture-2" {
		t.Fatalf("List(capture-) = %v, %v", names, err)
	}
	all, err := s.List("")
	if err != nil || len(all) != 3 {
		t.Fatalf("List() = %v, %v", all, err)
	}

	if rerr := s.Remove("capture-1"); rerr != nil {
		t.Fatalf("Remove: %v", rerr)
	}
	if rerr := s.Remove("capture-1"); rerr != nil {
		t.Fatalf("Remove of a missing name: %v, want nil", rerr)
	}
	if _, oerr := s.Open("capture-1"); !errors.Is(oerr, fs.ErrNotExist) {
		t.Fatalf("Open after Remove: err=%v, want fs.ErrNotExist", oerr)
	}

	// A second store over the same folder (recovery) sees the files.
	s2, err := omnpkg.OpenDirStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if names, err := s2.List(""); err != nil || len(names) != 2 {
		t.Fatalf("reopened store lists %v, %v", names, err)
	}
}

func TestLJPrivateStoreNames(t *testing.T) {
	s, err := omnpkg.OpenDirStore(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{"", ".", "..", "a/b", "../x", "a\\b", "c:x", "CON", "x.", "nul.txt", "a\x01"} {
		if _, err := s.Create(name); err == nil {
			t.Errorf("Create(%q) accepted", name)
		}
		if _, err := s.Open(name); err == nil {
			t.Errorf("Open(%q) accepted", name)
		}
		if err := s.Remove(name); err == nil {
			t.Errorf("Remove(%q) accepted", name)
		}
	}
	// Positive control.
	ljWriteStore(t, s, "plain-name.1", "x")
}

func TestLJPrivateStoreFolderGone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	s, err := omnpkg.OpenDirStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("capture-1"); err == nil {
		t.Fatal("Create in a removed folder succeeded")
	}
}
