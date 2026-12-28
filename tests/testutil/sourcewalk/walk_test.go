package sourcewalk

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func walkers(t *testing.T, run func(*testing.T, func(string, func(string, bool) error) error)) {
	t.Helper()
	t.Run("Walk", func(t *testing.T) {
		run(t, func(root string, visit func(string, bool) error) error {
			return Walk(root, func(path string, info fs.FileInfo) error { return visit(path, info.IsDir()) })
		})
	})
	t.Run("WalkDir", func(t *testing.T) {
		run(t, func(root string, visit func(string, bool) error) error {
			return WalkDir(root, func(path string, entry fs.DirEntry) error { return visit(path, entry.IsDir()) })
		})
	})
}

func TestWalkSkipsVanishedDescendantsAndInspectsSurvivors(t *testing.T) {
	walkers(t, func(t *testing.T, walk func(string, func(string, bool) error) error) {
		parent := t.TempDir()
		root := filepath.Join(parent, "scan")
		if err := os.MkdirAll(filepath.Join(root, "b-gone"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"a-trigger.go", "b-gone/hidden.go", "c-gone.go", "z-survivor.go"} {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("package fixture\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		var inspected []string
		err := walk(root, func(path string, dir bool) error {
			name := filepath.Base(path)
			if name == "a-trigger.go" {
				// The root was already enumerated; move its listed directory and
				// Go file away before the walker reaches either of them.
				for _, name := range []string{"b-gone", "c-gone.go"} {
					if err := os.Rename(filepath.Join(root, name), filepath.Join(parent, name)); err != nil {
						t.Fatalf("move listed entry %s: %v", name, err)
					}
				}
			}
			if dir {
				return nil
			}
			if _, err := parser.ParseFile(token.NewFileSet(), path, nil, 0); err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			inspected = append(inspected, name)
			return nil
		})
		if err != nil {
			t.Fatalf("walk with vanished descendants: %v", err)
		}
		if want := []string{"a-trigger.go", "z-survivor.go"}; !slices.Equal(inspected, want) {
			t.Fatalf("inspected %v, want exactly %v", inspected, want)
		}
	})
}

func TestWalkRejectsMissingStart(t *testing.T) {
	walkers(t, func(t *testing.T, walk func(string, func(string, bool) error) error) {
		root := filepath.Join(t.TempDir(), "not-there")
		err := walk(root, func(string, bool) error {
			t.Fatal("visited an entry for an absent start")
			return nil
		})
		wantPathError(t, err, root, fs.ErrNotExist)
	})
}

func TestWalkReturnsUnrelatedVisitorErrors(t *testing.T) {
	walkers(t, func(t *testing.T, walk func(string, func(string, bool) error) error) {
		root := t.TempDir()
		file := filepath.Join(root, "source.go")
		if err := os.WriteFile(file, []byte("package fixture\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, want := range []error{
			&fs.PathError{Op: "open", Path: filepath.Join(root, "other"), Err: fs.ErrNotExist},
			&fs.PathError{Op: "open", Path: file, Err: fs.ErrPermission},
			errors.New("invalid source"),
		} {
			err := walk(root, func(_ string, dir bool) error {
				if dir {
					return nil
				}
				return want
			})
			if err != want { //nolint:errorlint // the requirement is the unchanged error itself
				t.Errorf("returned %v, want the unchanged visitor error %v", err, want)
			}
		}
	})
}

func TestEntryDisappearedAcceptsOnlyAnEnumeratedDescendant(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "scan")
	child := filepath.Join(root, "listed.go")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(child, []byte("package fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var listed []string
	if err := WalkDir(root, func(path string, entry fs.DirEntry) error {
		if !entry.IsDir() {
			listed = append(listed, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(listed, []string{child}) {
		t.Fatalf("listed %v, want exactly %s", listed, child)
	}
	if err := os.Rename(child, filepath.Join(parent, "moved.go")); err != nil {
		t.Fatal(err)
	}
	_, err := os.ReadFile(child)
	wantPathError(t, err, child, fs.ErrNotExist)
	if !EntryDisappeared(root, child, err) {
		t.Error("an enumerated descendant disappeared before its deferred read")
	}
	if EntryDisappeared(child, child, err) || EntryDisappeared(filepath.Join(parent, "other"), child, err) {
		t.Error("a missing start or outside path must not be suppressed")
	}
}

func wantPathError(t *testing.T, err error, path string, kind error) {
	t.Helper()
	var got *fs.PathError
	if !errors.Is(err, kind) || !errors.As(err, &got) || got.Path != path {
		t.Fatalf("got %v, want %v on %s", err, kind, path)
	}
}
