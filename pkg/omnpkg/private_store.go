package omnpkg

// private_store.go — the run-bound private folder of base S4 (PrivateStore,
// I23 and I29) for export and review runs (spec-large-files-jobs.md DLJ-1,
// DLJ-2: `<run>/private/`). Captures that do not stay in memory live here
// (S6, DLJ-3). The import side's store over `<staging>/private/` is BE1's;
// both keep the same rules: a 0700 folder of 0600 files, names of one safe
// segment, Create never replaces, Close makes the file and the folder entry
// durable. Its files are never served, logged or put into a bundle.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DirStore is a PrivateStore over one folder. Every access goes through an
// os.Root, so no name leads out of the folder.
type DirStore struct {
	root *os.Root
}

// OpenDirStore opens the private folder dir, creating it (and its parents)
// with mode 0700 when absent. Open a second DirStore over the same folder to
// reopen what an earlier run wrote (recovery).
func OpenDirStore(dir string) (*DirStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("omnpkg: create private folder: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open private folder: %w", err)
	}
	return &DirStore{root: root}, nil
}

// checkStoreName refuses a name that is not one safe segment (base S4).
func checkStoreName(name string) error {
	if strings.ContainsRune(name, '/') {
		return fmt.Errorf("omnpkg: private store name %q: not one segment", name)
	}
	if ok, reason := safeFileName(name); !ok {
		return fmt.Errorf("omnpkg: private store name %q: %s", name, reason)
	}
	return nil
}

// Create makes the new file name with mode 0600. It fails (fs.ErrExist)
// when name exists. Close of the returned writer syncs the file, closes it
// and syncs the folder; a failure of any step is returned.
func (s *DirStore) Create(name string) (io.WriteCloser, error) {
	if err := checkStoreName(name); err != nil {
		return nil, err
	}
	f, err := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &storeFile{f: f, root: s.root}, nil
}

type storeFile struct {
	f    *os.File
	root *os.Root
}

func (w *storeFile) Write(p []byte) (int, error) { return w.f.Write(p) }

func (w *storeFile) Close() error {
	syncErr := w.f.Sync()
	closeErr := w.f.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return err
	}
	return syncFolder(w.root)
}

// Open opens the file name for reading.
func (s *DirStore) Open(name string) (io.ReadCloser, error) {
	if err := checkStoreName(name); err != nil {
		return nil, err
	}
	return s.root.Open(name)
}

// Remove removes the file name; a missing name is not an error.
func (s *DirStore) Remove(name string) error {
	if err := checkStoreName(name); err != nil {
		return err
	}
	if err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// List returns the names that start with prefix, sorted.
func (s *DirStore) List(prefix string) ([]string, error) {
	d, err := s.root.Open(".")
	if err != nil {
		return nil, err
	}
	names, err := d.Readdirnames(-1)
	closeErr := d.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return nil, err
	}
	out := names[:0]
	for _, n := range names {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// TempDir makes a new 0700 folder prefix<random> inside the store's folder
// and returns its absolute path (PrivateStore.TempDir).
func (s *DirStore) TempDir(prefix string) (string, error) {
	if err := checkStoreName(prefix); err != nil {
		return "", err
	}
	dir, err := filepath.Abs(s.root.Name())
	if err != nil {
		return "", fmt.Errorf("omnpkg: private folder path: %w", err)
	}
	return os.MkdirTemp(dir, prefix)
}

// Close releases the folder handle. The folder and its files stay; the
// export or review loop deletes the run folder.
func (s *DirStore) Close() error { return s.root.Close() }

// DirStore implements the base PrivateStore (I23).
var _ PrivateStore = (*DirStore)(nil)
