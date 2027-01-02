// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func restoreDeepCommit(t *testing.T, depth int) (string, string) {
	t.Helper()
	_, dir := newTestRepo(t)
	entry := restoreFile(t, dir, "leaf.txt", "leaf")
	for range depth {
		entry = object.TreeEntry{Name: "d", Mode: filemode.Dir, Hash: putTree(t, dir, []object.TreeEntry{entry})}
	}
	return dir, restoreCommit(t, dir, entry)
}

func TestRestoreCommit_SixtyFourFolders(t *testing.T) {
	dir, hash := restoreDeepCommit(t, 64)
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	data, err := os.ReadFile(filepath.Join(target, strings.Repeat("d/", 64), "leaf.txt"))
	restoreOK(t, err)
	if string(data) != "leaf" {
		t.Errorf("leaf = %q", data)
	}
}

func TestRestoreCommit_SixtyFiveFolders(t *testing.T) {
	dir, hash := restoreDeepCommit(t, 65)
	if err := expectRestoreError(t, dir, restoreTarget(t), hash); err != nil {
		message := strings.ToLower(err.Error())
		if !strings.Contains(message, "64") ||
			!strings.Contains(message, "depth") && !strings.Contains(message, "level") && !strings.Contains(message, "deep") {
			t.Errorf("restore error = %v, want the depth limit of 64", err)
		}
	}
}

func TestRestoreCommit_LargeFile(t *testing.T) {
	const size = 32 << 20
	_, dir := newTestRepo(t)
	hash := restoreCommit(t, dir, restoreFile(t, dir, "large", strings.Repeat("\x00", size)))
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated >= 16<<20 {
		t.Errorf("restore allocated %d bytes, want less than 16 MiB", allocated)
	}
	restoreOK(t, err)
	file, err := os.Open(filepath.Join(target, "large"))
	restoreOK(t, err)
	defer file.Close()
	info, err := file.Stat()
	restoreOK(t, err)
	if info.Size() != size {
		t.Errorf("file size = %d, want %d", info.Size(), size)
	}
	var buf, zeros [32 << 10]byte
	var total int
	for {
		n, err := file.Read(buf[:])
		if !bytes.Equal(buf[:n], zeros[:n]) {
			t.Errorf("nonzero content at offset %d", total)
			break
		}
		total += n
		if err == io.EOF {
			break
		}
		restoreOK(t, err)
	}
	if total != size {
		t.Errorf("read %d bytes, want %d", total, size)
	}
}
