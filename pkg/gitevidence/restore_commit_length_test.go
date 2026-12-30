// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func writeLooseBlob(t *testing.T, dir string, hash plumbing.Hash, stated int, content string) {
	t.Helper()
	var record bytes.Buffer
	writer := zlib.NewWriter(&record)
	_, err := fmt.Fprintf(writer, "blob %d\x00%s", stated, content)
	restoreOK(t, err)
	restoreOK(t, writer.Close())
	name := looseRecord(t, dir, hash)
	restoreOK(t, os.Chmod(name, 0o600))
	restoreOK(t, os.WriteFile(name, record.Bytes(), 0o600))
}

func TestRestoreCommit_CopyStopsAtLimit(t *testing.T) {
	for _, name := range []string{"FileLimit", "TotalLimit"} {
		t.Run(name, func(t *testing.T) {
			_, dir := newTestRepo(t)
			file := restoreFile(t, dir, "c", "x")
			entries := make([]object.TreeEntry, 0, 1)
			if name == "FileLimit" {
				setRestoreLimit(t, &restoreAtCommitLimits.fileBytes, 1000)
			} else {
				setRestoreLimit(t, &restoreAtCommitLimits.totalBytes, 3000)
				entries = []object.TreeEntry{
					restoreFile(t, dir, "a", strings.Repeat("a", 1000)),
					restoreFile(t, dir, "b", strings.Repeat("b", 1000)),
				}
			}
			hash := restoreCommit(t, dir, append(entries, file)...)
			writeLooseBlob(t, dir, file.Hash, 1, strings.Repeat("x", 3<<20))

			sizes := make(map[string]int64)
			setRestoreLimit(t, &restoreRemoveAll, func(root string) error {
				err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
					if err == nil && info.Mode().IsRegular() {
						sizes[filepath.Base(path)] = info.Size()
					}
					return err
				})
				if err != nil {
					t.Errorf("reading file sizes: %v", err)
				}
				return os.RemoveAll(root)
			})
			expectRestoreError(t, dir, restoreTarget(t), hash)

			if _, ok := sizes[file.Name]; !ok {
				t.Fatal("expected to see the file before removal")
			}
			var total int64
			for path, size := range sizes {
				if name == "FileLimit" && size > 1001 {
					t.Errorf("%s reached %d bytes, want at most 1001", path, size)
				}
				total += size
			}
			if name == "TotalLimit" && (sizes["a"] != 1000 || sizes["b"] != 1000) {
				t.Errorf("initial file sizes were %d and %d bytes, want 1000 each", sizes["a"], sizes["b"])
			}
			if name == "TotalLimit" && (total <= 2000 || total > 3001) {
				t.Errorf("files reached %d bytes in total, want 2001 to 3001", total)
			}
		})
	}
}

func TestRestoreCommit_CopyDuration(t *testing.T) {
	useRestoreClock(t)
	restore := commitRestore{start: restoreNow()}
	const size = 2 << 20
	src := iotest.OneByteReader(bytes.NewReader(make([]byte, size)))
	var dst bytes.Buffer
	err := restore.copyRecord(&dst, src, size, size, func(int64) error { return nil })
	if err == nil || !regexp.MustCompile(restoreTimeWords).MatchString(strings.ToLower(err.Error())) {
		t.Errorf("copy error = %v, want a time limit error", err)
	}
	if dst.Len() >= 1<<20 {
		t.Errorf("copied %d bytes, want less than 1 MiB", dst.Len())
	}
}

func TestRestoreCommit_RecordLength(t *testing.T) {
	for _, stated := range []int{1, 0} {
		t.Run(fmt.Sprintf("Stated%d", stated), func(t *testing.T) {
			_, dir := newTestRepo(t)
			file := restoreFile(t, dir, "file", strings.Repeat("x", stated))
			hash := restoreCommit(t, dir, file)
			writeLooseBlob(t, dir, file.Hash, stated, strings.Repeat("x", 5000))
			expectRestoreError(t, dir, restoreTarget(t), hash)
		})
	}
}
