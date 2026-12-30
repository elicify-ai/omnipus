// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

func requirePackedStorer[T any](t *testing.T, store any) T {
	t.Helper()
	typed, ok := store.(T)
	if !ok {
		t.Fatalf("repository storer %T does not implement %s", store, reflect.TypeFor[T]())
	}
	return typed
}

func packHistory(t *testing.T, dir string) {
	t.Helper()
	repo := restoreRepo(t, dir)
	var hashes []plumbing.Hash
	loose := requirePackedStorer[storer.LooseObjectStorer](t, repo.Storer)
	restoreOK(t, loose.ForEachObjectHash(func(hash plumbing.Hash) error {
		hashes = append(hashes, hash)
		return nil
	}))

	writer := requirePackedStorer[storer.PackfileWriter](t, repo.Storer)
	w, err := writer.PackfileWriter()
	restoreOK(t, err)
	_, err = packfile.NewEncoder(w, repo.Storer, false).Encode(hashes, 10)
	closeErr := w.Close()
	restoreOK(t, err)
	restoreOK(t, closeErr)
	for _, hash := range hashes {
		dropRecord(t, dir, hash)
	}

	repo = restoreRepo(t, dir)
	loose = requirePackedStorer[storer.LooseObjectStorer](t, repo.Storer)
	restoreOK(t, loose.ForEachObjectHash(func(hash plumbing.Hash) error {
		t.Fatalf("loose object remains after packing: %s", hash)
		return nil
	}))
	for _, hash := range hashes {
		_, err := repo.Storer.EncodedObject(plumbing.AnyObject, hash)
		restoreOK(t, err)
	}
}

func TestRestoreCommit_PackedHistory(t *testing.T) {
	dir, original, want := restoreFileFixture(t)
	commit, err := restoreRepo(t, dir).CommitObject(hashOf(t, original))
	restoreOK(t, err)
	tree, err := commit.Tree()
	restoreOK(t, err)

	// The two large files share a prefix so the pack can store one as a delta.
	short := strings.Repeat("recorded line\n", 4096)
	long := short + "last line\n"
	run := restoreFile(t, dir, "large-run", short)
	run.Mode = filemode.Executable
	data := restoreFile(t, dir, "large-data", long)
	want[run.Name] = restoredEntry{kind: "file", content: short, executable: true}
	want[data.Name] = restoredEntry{kind: "file", content: long}
	hash := restoreCommit(t, dir, append(tree.Entries, run, data)...)

	t.Setenv("PATH", t.TempDir())
	looseTarget, packedTarget := restoreTarget(t), restoreTarget(t)
	_, err = OpenIsolatedCheckoutAtCommit(dir, looseTarget, hash)
	restoreOK(t, err)
	packHistory(t, dir)

	store := requirePackedStorer[storer.DeltaObjectStorer](t, restoreRepo(t, dir).Storer)
	first, err := store.DeltaObject(plumbing.AnyObject, run.Hash)
	restoreOK(t, err)
	second, err := store.DeltaObject(plumbing.AnyObject, data.Hash)
	restoreOK(t, err)
	_, firstDelta := first.(plumbing.DeltaObject)
	_, secondDelta := second.(plumbing.DeltaObject)
	if !firstDelta && !secondDelta {
		t.Fatal("expected at least one large file to be stored as a delta")
	}

	_, err = OpenIsolatedCheckoutAtCommit(dir, packedTarget, hash)
	restoreOK(t, err)
	for _, target := range []string{looseTarget, packedTarget} {
		got := treeSnapshot(t, target)
		maps.DeleteFunc(got, func(name string, _ restoredEntry) bool {
			return name == ".git" || strings.HasPrefix(name, ".git/")
		})
		if !maps.Equal(got, want) {
			t.Errorf("tree at %s = %v, want %v", target, got, want)
		}
	}
}

func TestRestoreCommit_PackedFileLimit(t *testing.T) {
	setRestoreLimit(t, &restoreAtCommitLimits.fileBytes, 1000)
	t.Run("AtLimit", func(t *testing.T) {
		_, dir := newTestRepo(t)
		content := strings.Repeat("x", 1000)
		hash := restoreCommit(t, dir, restoreFile(t, dir, "file", content))
		packHistory(t, dir)
		assertSnapshot(t, restoreWithinLimit(t, dir, hash), map[string]restoredEntry{
			"file": {kind: "file", content: content},
		})
	})
	t.Run("Whole", func(t *testing.T) {
		_, dir := newTestRepo(t)
		file := restoreFile(t, dir, "file", strings.Repeat("\x00", 32<<20))
		hash := restoreCommit(t, dir, file)
		packHistory(t, dir)

		store := requirePackedStorer[storer.DeltaObjectStorer](t, restoreRepo(t, dir).Storer)
		packed, err := store.DeltaObject(plumbing.AnyObject, file.Hash)
		restoreOK(t, err)
		if _, delta := packed.(plumbing.DeltaObject); delta {
			t.Fatal("expected the packed file to be stored whole")
		}

		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		expectRestoreLimit(t, dir, hash, "file", 1000)
		runtime.ReadMemStats(&after)
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated >= 16<<20 {
			t.Errorf("restore allocated %d bytes, want less than 16 MiB", allocated)
		}
	})
	t.Run("Delta", func(t *testing.T) {
		_, dir := newTestRepo(t)
		// Seven digits and a newline per line give 32 MiB of distinct lines.
		lines := make([]byte, 0, 32<<20)
		for i := range 4 << 20 {
			lines = strconv.AppendInt(lines, int64(1000000+i), 10)
			lines = append(lines, '\n')
		}
		short := string(lines)
		// Only the shorter file belongs to the commit.
		putBlob(t, dir, short+"last line\n")
		file := restoreFile(t, dir, "file", short)
		hash := restoreCommit(t, dir, file)
		packHistory(t, dir)

		store := requirePackedStorer[storer.DeltaObjectStorer](t, restoreRepo(t, dir).Storer)
		packed, err := store.DeltaObject(plumbing.AnyObject, file.Hash)
		restoreOK(t, err)
		if _, delta := packed.(plumbing.DeltaObject); !delta {
			t.Fatal("expected the shorter file to be stored as a delta")
		}
		expectRestoreLimit(t, dir, hash, "file", 1000)
	})
}

func TestRestoreCommit_PackedTotalLimit(t *testing.T) {
	setRestoreLimit(t, &restoreAtCommitLimits.totalBytes, 3000)
	for _, name := range []string{"AtLimit", "Over"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			entries := make([]object.TreeEntry, 0, 3)
			want := make(map[string]restoredEntry)
			for i := range 3 {
				file := fmt.Sprintf("file%d", i)
				content := strings.Repeat(file, 200)
				if name == "Over" && i == 2 {
					content += "x"
				}
				entries = append(entries, restoreFile(t, dir, file, content))
				want[file] = restoredEntry{kind: "file", content: content}
			}
			hash := restoreCommit(t, dir, entries...)
			packHistory(t, dir)
			if name == "AtLimit" {
				assertSnapshot(t, restoreWithinLimit(t, dir, hash), want)
				return
			}
			expectRestoreLimit(t, dir, hash, "total", 3000)
		})
	}
}

func TestRestoreCommit_PackedMissingFolder(t *testing.T) {
	for _, folder := range []string{"sub", "outer/inner"} {
		t.Run(folder, func(t *testing.T) {
			_, dir := newTestRepo(t)
			missing := putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, "item", "item")})
			entry := object.TreeEntry{Name: path.Base(folder), Mode: filemode.Dir, Hash: missing}
			if parent := path.Dir(folder); parent != "." {
				entry = object.TreeEntry{Name: parent, Mode: filemode.Dir, Hash: putTree(t, dir, []object.TreeEntry{entry})}
			}
			neighbor := restoreFile(t, dir, "a.txt", "a")
			hash := restoreCommit(t, dir, neighbor, entry, restoreFile(t, dir, "z.txt", "z"))
			dropRecord(t, dir, missing)
			packHistory(t, dir)

			repo := restoreRepo(t, dir)
			_, err := repo.TreeObject(missing)
			if !errors.Is(err, plumbing.ErrObjectNotFound) {
				t.Fatalf("lookup of dropped folder %s: got %v, want %v", folder, err, plumbing.ErrObjectNotFound)
			}
			_, err = repo.BlobObject(neighbor.Hash)
			restoreOK(t, err)

			err = expectRestoreError(t, dir, restoreTarget(t), hash)
			if err != nil && !strings.Contains(filepath.ToSlash(err.Error()), folder) {
				t.Errorf("error %q does not name %s", err, folder)
			}
		})
	}
}
