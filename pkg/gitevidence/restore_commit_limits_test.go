// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func setRestoreLimit[T any](t *testing.T, field *T, value T) {
	t.Helper()
	old := *field
	t.Cleanup(func() { *field = old })
	*field = value
}

func expectRestoreLimit(t *testing.T, dir, hash, word string, value int) {
	t.Helper()
	err := expectRestoreError(t, dir, restoreTarget(t), hash)
	if err == nil {
		return
	}
	message := strings.ToLower(err.Error())
	number := regexp.MustCompile(fmt.Sprintf(`\b%d([^0-9]|$)`, value))
	withoutSeparators := regexp.MustCompile(`([0-9])[,._ \x{00a0}\x{202f}]([0-9]{3})\b`).ReplaceAllString(message, "$1$2")
	if !regexp.MustCompile(word).MatchString(message) || !number.MatchString(withoutSeparators) {
		t.Errorf("restore error = %q, want %q and %d", message, word, value)
	}
}

func restoreWithinLimit(t *testing.T, dir, hash string) string {
	t.Helper()
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	return target
}

func TestRestoreCommit_EntryLimit(t *testing.T) {
	setRestoreLimit(t, &restoreAtCommitLimits.entries, 10)
	for _, name := range []string{"AtLimit", "Over"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			sub := putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, "item", "inside")})
			entries := []object.TreeEntry{
				{Name: "folder", Mode: filemode.Dir, Hash: sub},
				{Name: "project", Mode: filemode.Submodule, Hash: plumbing.Hash{1}},
			}
			want := map[string]restoredEntry{
				"folder":      {kind: "folder"},
				"folder/item": {kind: "file", content: "inside"},
			}
			for i := range 7 {
				file := fmt.Sprintf("file%d", i)
				entries = append(entries, restoreFile(t, dir, file, file))
				want[file] = restoredEntry{kind: "file", content: file}
			}
			if name == "Over" {
				entries = append(entries, restoreFile(t, dir, "extra", "extra"))
				expectRestoreLimit(t, dir, restoreCommit(t, dir, entries...), "entr", 10)
				return
			}
			target := restoreWithinLimit(t, dir, restoreCommit(t, dir, entries...))
			if treeSnapshot(t, target)["project"].kind == "folder" {
				want["project"] = restoredEntry{kind: "folder"}
			}
			assertSnapshot(t, target, want)
		})
	}
}

func TestRestoreCommit_FileLimit(t *testing.T) {
	setRestoreLimit(t, &restoreAtCommitLimits.fileBytes, 1000)
	t.Run("AtLimit", func(t *testing.T) {
		_, dir := newTestRepo(t)
		content := strings.Repeat("x", 1000)
		hash := restoreCommit(t, dir, restoreFile(t, dir, "file", content))
		assertSnapshot(t, restoreWithinLimit(t, dir, hash), map[string]restoredEntry{
			"file": {kind: "file", content: content},
		})
	})
	t.Run("Over", func(t *testing.T) {
		_, dir := newTestRepo(t)
		hash := restoreCommit(t, dir, restoreFile(t, dir, "file", strings.Repeat("x", 1001)))
		expectRestoreLimit(t, dir, hash, "file", 1000)
	})
}

func TestRestoreCommit_TotalLimit(t *testing.T) {
	setRestoreLimit(t, &restoreAtCommitLimits.totalBytes, 3000)
	for _, name := range []string{"AtLimit", "Over", "RepeatedBlob"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			count := 3
			if name == "RepeatedBlob" {
				count = 4
			}
			entries := make([]object.TreeEntry, 0, count)
			want := make(map[string]restoredEntry)
			for i := range count {
				file := fmt.Sprintf("file%d", i)
				content := strings.Repeat(file, 200)
				if name == "RepeatedBlob" {
					content = strings.Repeat("x", 1000)
				}
				if name == "Over" && i == 2 {
					content += "x"
				}
				entries = append(entries, restoreFile(t, dir, file, content))
				want[file] = restoredEntry{kind: "file", content: content}
			}
			hash := restoreCommit(t, dir, entries...)
			if name == "AtLimit" {
				assertSnapshot(t, restoreWithinLimit(t, dir, hash), want)
				return
			}
			expectRestoreLimit(t, dir, hash, "total", 3000)
		})
	}
}

func TestRestoreCommit_RecordLimit(t *testing.T) {
	setRestoreLimit(t, &restoreAtCommitLimits.recordBytes, 4096)
	for _, name := range []string{"AtLimit", "Over"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			blob := putBlob(t, dir, "x")
			entries := make([]object.TreeEntry, 0, 128)
			want := make(map[string]restoredEntry)
			var size int64 = 4096
			for i := range 128 {
				file := fmt.Sprintf("f%03d", i)
				if name == "Over" && i == 127 {
					file += "x"
					size++
				}
				entries = append(entries, object.TreeEntry{Name: file, Mode: filemode.Regular, Hash: blob})
				want[file] = restoredEntry{kind: "file", content: "x"}
			}
			tree := putTree(t, dir, entries)
			record, err := restoreRepo(t, dir).Storer.EncodedObject(plumbing.TreeObject, tree)
			restoreOK(t, err)
			if record.Size() != size {
				t.Fatalf("folder record = %d bytes, want %d", record.Size(), size)
			}
			hash := putCommit(t, dir, tree, "recorded files")
			if name == "AtLimit" {
				assertSnapshot(t, restoreWithinLimit(t, dir, hash), want)
				return
			}
			expectRestoreLimit(t, dir, hash, "record", 4096)
		})
	}
}

func TestRestoreCommit_LinkTargetLimit(t *testing.T) {
	for _, name := range []string{"WithinLimit", "Over"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			size := 1000
			if name == "Over" {
				size = 5000
			}
			link := strings.Repeat("x/", size/2-1) + "xx"
			hash := restoreCommit(t, dir, object.TreeEntry{Name: "link", Mode: filemode.Symlink, Hash: putBlob(t, dir, link)})
			if name == "Over" {
				expectRestoreLimit(t, dir, hash, "link", 4096)
				return
			}
			assertSnapshot(t, restoreWithinLimit(t, dir, hash), map[string]restoredEntry{
				"link": {kind: "link", link: link},
			})
		})
	}
}

const restoreTimeWords = "time|duration|second|deadline"

func TestRestoreCommit_NanosecondLimit(t *testing.T) {
	_, dir := newTestRepo(t)
	hash := restoreCommit(t, dir, restoreFile(t, dir, "file", "x"))
	setRestoreLimit(t, &restoreAtCommitLimits.duration, time.Nanosecond)
	expectRestoreLimit(t, dir, hash, restoreTimeWords, 1)
}

func useRestoreClock(t *testing.T) *int {
	t.Helper()
	setRestoreLimit(t, &restoreAtCommitLimits.duration, 20*time.Second)
	now := time.Now()
	readings := 0
	setRestoreLimit(t, &restoreNow, func() time.Time {
		readings++
		now = now.Add(time.Second)
		return now
	})
	return &readings
}

func restoreWithClock(t *testing.T, dir, hash string) string {
	t.Helper()
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	readings := useRestoreClock(t)
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	if err != nil {
		t.Fatalf("restore needed more clock readings than allowed (%d readings, 20 seconds): %v", *readings, err)
	}
	return target
}

func TestRestoreCommit_FileCopyDuration(t *testing.T) {
	t.Run("WithinLimit", func(t *testing.T) {
		_, dir := newTestRepo(t)
		hash := restoreCommit(t, dir, restoreFile(t, dir, "file", "0123456789"))
		assertSnapshot(t, restoreWithClock(t, dir, hash), map[string]restoredEntry{
			"file": {kind: "file", content: "0123456789"},
		})
	})
	t.Run("Over", func(t *testing.T) {
		_, dir := newTestRepo(t)
		hash := restoreCommit(t, dir, restoreFile(t, dir, "file", strings.Repeat("\x00", 32<<20)))
		useRestoreClock(t)
		expectRestoreLimit(t, dir, hash, restoreTimeWords, 20)
	})
}

func TestRestoreCommit_EmptyFolderDuration(t *testing.T) {
	for _, name := range []string{"WithinLimit", "Over"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			count := 3
			if name == "Over" {
				count = 40
			}
			empty := putTree(t, dir, nil)
			entries := make([]object.TreeEntry, 0, count)
			want := make(map[string]restoredEntry)
			for i := range count {
				folder := fmt.Sprintf("folder%d", i)
				entries = append(entries, object.TreeEntry{Name: folder, Mode: filemode.Dir, Hash: empty})
				want[folder] = restoredEntry{kind: "folder"}
			}
			hash := restoreCommit(t, dir, entries...)
			if name == "Over" {
				useRestoreClock(t)
				expectRestoreLimit(t, dir, hash, restoreTimeWords, 20)
				return
			}
			for name, entry := range treeSnapshot(t, restoreWithClock(t, dir, hash)) {
				if entry != want[name] {
					t.Errorf("tree entry %q = %v, want %v", name, entry, want[name])
				}
			}
		})
	}
}

func TestRestoreCommit_FailedCleanup(t *testing.T) {
	_, dir := newTestRepo(t)
	file := restoreFile(t, dir, "missing", "missing")
	hash := restoreCommit(t, dir, restoreFile(t, dir, "a.txt", "a"), file)
	dropRecord(t, dir, file.Hash)
	target := restoreTarget(t)
	setRestoreLimit(t, &restoreRemoveAll, func(string) error { return errors.New("cleanup failed") })
	t.Setenv("PATH", t.TempDir())
	if _, err := OpenIsolatedCheckoutAtCommit(dir, target, hash); err == nil {
		t.Error("expected a restore error")
	}
	assertRestoreAbsent(t, target)
}
