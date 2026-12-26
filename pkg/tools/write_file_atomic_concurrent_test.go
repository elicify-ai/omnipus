//go:build !windows

// Concurrent rooted writes must all succeed and publish complete supplied
// contents. Successful and refused writes must leave no temporary files;
// outward links must remain confined, and written files retain owner-only
// permissions. All writes use the real clock, filesystem and os.Root.
//
// The file is POSIX-only because of its symlink and Unix permission checks.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// atomicTempPrefix is the temporary-name prefix of the atomic write, in both
// the clock-derived shape (".tmp-<pid>-<nanoseconds>") and the random shape
// of the sibling package (".tmp-*"). A leftover entry carrying it — or any
// entry that is not a written target — is an unexpected leftover.
const atomicTempPrefix = ".tmp-"

// openAtomicWriteRoot opens an os.Root on a fresh empty folder, the way
// production callers use the function: a root anchored at the folder every
// relative write resolves against.
func openAtomicWriteRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open root on fresh folder: %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root, dir
}

// atomicWriteFailures collects write errors from concurrent writers.
type atomicWriteFailures struct {
	mu    sync.Mutex
	total int
	first error
}

func (af *atomicWriteFailures) record(err error) {
	if err == nil {
		return
	}
	af.mu.Lock()
	defer af.mu.Unlock()
	af.total++
	if af.first == nil {
		af.first = err
	}
}

// runAtomicWriteBarrier releases all ready writers through one channel.
// This creates concurrent pressure, without promising simultaneous CPU
// scheduling or changing the clock used by the real writer.
func runAtomicWriteBarrier(writers int, body func(id int)) {
	start := make(chan struct{})
	var parked, done sync.WaitGroup
	parked.Add(writers)
	done.Add(writers)
	for id := 0; id < writers; id++ {
		go func(id int) {
			defer done.Done()
			parked.Done()
			<-start
			body(id)
		}(id)
	}
	parked.Wait()
	close(start)
	done.Wait()
}

// atomicFirstDiffOffset returns the first offset where got and want differ.
func atomicFirstDiffOffset(got, want []byte) int {
	n := len(got)
	if len(want) < n {
		n = len(want)
	}
	for i := 0; i < n; i++ {
		if got[i] != want[i] {
			return i
		}
	}
	return n
}

// assertAtomicFolderHoldsOnlyTargets fails unless the folder contains
// exactly the expected entries: a temporary file left behind under any
// name is an unexpected entry.
func assertAtomicFolderHoldsOnlyTargets(t *testing.T, root *os.Root, after string, expected ...string) {
	t.Helper()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		t.Fatalf("atomic write check could not list the folder %s: %v", after, err)
	}
	want := make(map[string]bool, len(expected))
	for _, name := range expected {
		want[name] = true
	}
	extra := []string{}
	for _, e := range entries {
		if !want[e.Name()] {
			extra = append(extra, e.Name())
		}
	}
	if len(extra) != 0 {
		t.Fatalf("atomic write broken: no temporary file may be left behind %s: found %d unexpected entries: %v (temporary files carry the %q prefix)",
			after, len(extra), extra, atomicTempPrefix)
	}
	if len(entries) != len(expected) {
		t.Fatalf("atomic write broken: folder inventory %s has %d entries, want exactly %d (%v)",
			after, len(entries), len(expected), expected)
	}
}

func TestWriteFileAtomicRoot_ConcurrentDistinctFileWritesAllSucceedWithOwnContent(t *testing.T) {
	// Limit new rounds to five seconds so synced writes on slow disks do
	// not take minutes; the writer and round counts remain upper limits.
	const writers = 48
	const rounds = 800

	root, _ := openAtomicWriteRoot(t)

	targets := make([]string, writers)
	payloads := make([][]byte, writers)
	for i := range targets {
		targets[i] = fmt.Sprintf("file-%02d.txt", i)
		// Distinct per-writer payload, long enough that a mixed result
		// cannot pass the exact-content check.
		payloads[i] = []byte(fmt.Sprintf("payload %02d\n", i) + strings.Repeat(fmt.Sprintf("writer %02d line\n", i), 40))
	}

	var failures atomicWriteFailures
	attempts := make([]int, writers)
	started := time.Now()
	runAtomicWriteBarrier(writers, func(id int) {
		for r := 0; r < rounds && (r == 0 || time.Since(started) < 5*time.Second); r++ {
			attempts[id]++
			failures.record(writeFileAtomicRoot(root, targets[id], payloads[id]))
		}
	})
	tried := 0
	for _, n := range attempts {
		tried += n
	}

	if failures.total != 0 {
		t.Fatalf("atomic write broken: every concurrent write into one folder must succeed: %d of %d writes failed; first error: %v",
			failures.total, tried, failures.first)
	}
	for i := range targets {
		got, err := root.ReadFile(targets[i])
		if err != nil {
			t.Fatalf("atomic write broken: each written file must exist: %s: %v", targets[i], err)
		}
		if !bytes.Equal(got, payloads[i]) {
			t.Fatalf("atomic write broken: every file must hold exactly its own content: %s holds %d bytes, want %d bytes; first differing byte at offset %d",
				targets[i], len(got), len(payloads[i]), atomicFirstDiffOffset(got, payloads[i]))
		}
	}
}

func TestWriteFileAtomicRoot_ConcurrentWritesToOneFileAllSucceedHoldingOneWholeContent(t *testing.T) {
	// Limit new rounds to five seconds so synced writes on slow disks do
	// not take minutes; the writer and round counts remain upper limits.
	const writers = 32
	const rounds = 400

	root, _ := openAtomicWriteRoot(t)
	target := "same-target.txt"

	payloads := make([][]byte, writers)
	for i := range payloads {
		// Strictly distinct payloads (different prefix and length), so the
		// final content can only match the whole written content of one
		// writer, never a mix of two.
		payloads[i] = []byte(fmt.Sprintf("payload %02d len %04d\n", i, 1024+i) + strings.Repeat(fmt.Sprintf("%02d", i), 512+(i%7)))
	}

	var failures atomicWriteFailures
	attempts := make([]int, writers)
	started := time.Now()
	runAtomicWriteBarrier(writers, func(id int) {
		for r := 0; r < rounds && (r == 0 || time.Since(started) < 5*time.Second); r++ {
			attempts[id]++
			failures.record(writeFileAtomicRoot(root, target, payloads[id]))
		}
	})
	tried := 0
	for _, n := range attempts {
		tried += n
	}

	if failures.total != 0 {
		t.Fatalf("atomic write broken: every concurrent write to one file must succeed: %d of %d writes failed; first error: %v",
			failures.total, tried, failures.first)
	}
	got, err := root.ReadFile(target)
	if err != nil {
		t.Fatalf("atomic write broken: the written file must exist: %v", err)
	}
	matched := -1
	for i := range payloads {
		if bytes.Equal(got, payloads[i]) {
			matched = i
			break
		}
	}
	if matched < 0 {
		t.Fatalf("atomic write broken: the file must hold exactly one of the written contents, whole: %d bytes on disk match none of the %d written payloads; first differing offsets: %v",
			len(got), len(payloads), atomicFirstDiffEach(got, payloads))
	}
}

func TestWriteFileAtomicRoot_LeavesNoTempFileAfterSuccessAndAfterRefusedWrite(t *testing.T) {
	root, dir := openAtomicWriteRoot(t)

	// Concurrent successful writes first: once they have all returned,
	// nothing temporary may remain in the folder.
	const writers = 16
	const rounds = 5
	kept := make([]string, writers)
	for i := range kept {
		kept[i] = fmt.Sprintf("kept-%02d.txt", i)
	}
	var failures atomicWriteFailures
	runAtomicWriteBarrier(writers, func(id int) {
		for r := 0; r < rounds; r++ {
			failures.record(writeFileAtomicRoot(root, kept[id], []byte("kept content")))
		}
	})
	if failures.total != 0 {
		t.Fatalf("atomic write precondition broken: the concurrent writes must succeed for the leftover check to be meaningful: %d of %d writes failed; first error: %v",
			failures.total, writers*rounds, failures.first)
	}
	assertAtomicFolderHoldsOnlyTargets(t, root, "after successful concurrent writes", kept...)

	// A refused write next: a relative path cannot leave the opened folder.
	err := writeFileAtomicRoot(root, "../outside.txt", []byte("refused"))
	if err == nil {
		t.Fatalf("atomic write broken: a write that leaves the opened folder must be refused, but it succeeded")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || !strings.Contains(err.Error(), "escapes from parent") {
		t.Fatalf("atomic write broken: want the rooted path-escape refusal, got %T: %v", err, err)
	}
	assertAtomicFolderHoldsOnlyTargets(t, root, "after a refused write", kept...)
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "outside.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("atomic write broken: the refused write must leave the outside file absent; stat error: %v", statErr)
	}
}

func TestWriteFileAtomicRoot_RefusedRenameLeavesNoTempFile(t *testing.T) {
	root, _ := openAtomicWriteRoot(t)
	const target = "existing-directory"
	if err := root.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("atomic write setup: create the directory that refuses a file rename: %v", err)
	}

	// Unlike an escaping parent, this target permits temporary-file creation
	// and writing, then refuses the rename. Its cleanup must remove the temp.
	err := writeFileAtomicRoot(root, target, []byte("cannot replace a directory"))
	if !errors.Is(err, fs.ErrExist) || !strings.HasPrefix(err.Error(), "failed to rename temp file over target:") {
		t.Fatalf("atomic write broken: want the wrapped already-exists rename refusal; failed writes=1 of 1, first error: %v", err)
	}
	info, statErr := root.Stat(target)
	if statErr != nil {
		t.Fatalf("atomic write broken: rename refusal must preserve its directory target: %v", statErr)
	}
	if !info.IsDir() {
		t.Fatalf("atomic write broken: rename refusal replaced the directory target with mode %v", info.Mode())
	}
	assertAtomicFolderHoldsOnlyTargets(t, root, "after the rename refusal", target)
}

func TestWriteFileAtomicRoot_WriteThroughOutwardLinkStaysRefusedAndConfined(t *testing.T) {
	// An outward link stays refused, before and after the naming repair.
	root, dir := openAtomicWriteRoot(t)

	outside := filepath.Join(t.TempDir(), "outside-target")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatalf("create the target folder the link points at: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "outward")); err != nil {
		t.Fatalf("create the outward link: %v", err)
	}

	err := writeFileAtomicRoot(root, filepath.Join("outward", "leaked.txt"), []byte("must not land"))
	if err == nil {
		t.Fatalf("atomic write broken: a write through a link that points outside the opened folder must stay refused, but it succeeded")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || !strings.Contains(err.Error(), "escapes from parent") {
		t.Fatalf("atomic write broken: want the rooted path-escape refusal, got %T: %v", err, err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "leaked.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("atomic write broken: the outside leaf must be absent; stat error: %v", statErr)
	}
	entries, readErr := os.ReadDir(outside)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("atomic write broken: outside folder must stay empty, got %d entries; first error: %v", len(entries), readErr)
	}
	assertAtomicFolderHoldsOnlyTargets(t, root, "after the outward-link refusal", "outward")
}

func TestWriteFileAtomicRoot_WrittenFileKeepsOwnerOnlyPermission(t *testing.T) {
	// Characterization test: pins the documented secure default,
	// owner read/write only — green before and after the concurrency fix.
	root, _ := openAtomicWriteRoot(t)
	target := "perm-check.txt"

	if err := writeFileAtomicRoot(root, target, []byte("content for the permission check")); err != nil {
		t.Fatalf("atomic write precondition broken: the write must succeed: %v", err)
	}
	info, err := root.Stat(target)
	if err != nil {
		t.Fatalf("atomic write check could not stat the written file: %v", err)
	}
	if got, want := info.Mode().Perm(), os.FileMode(0o600); got != want {
		t.Fatalf("atomic write broken: a written file keeps owner-only rights: mode is %v, want %v", got, want)
	}

	file, err := root.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("atomic write setup: open existing target to vary its mode: %v", err)
	}
	chmodErr := file.Chmod(0o644)
	closeErr := file.Close()
	if chmodErr != nil || closeErr != nil {
		t.Fatalf("atomic write setup: chmod error=%v, close error=%v", chmodErr, closeErr)
	}
	const replacement = "replacement keeps the atomic writer's owner-only mode"
	if err := writeFileAtomicRoot(root, target, []byte(replacement)); err != nil {
		t.Fatalf("atomic write broken: replacement write failed; failed writes=1 of 1, first error: %v", err)
	}
	info, err = root.Stat(target)
	if err != nil {
		t.Fatalf("atomic write check could not stat the replacement: %v", err)
	}
	if got := info.Mode().Perm(); got != os.FileMode(0o600) {
		t.Fatalf("atomic write broken: replacement mode=%v, want owner-only 0o600", got)
	}
	got, err := root.ReadFile(target)
	if err != nil || string(got) != replacement {
		t.Fatalf("atomic write broken: replacement bytes=%q, want %q; first error: %v", got, replacement, err)
	}
}

// atomicFirstDiffEach returns the first differing offset for each payload
// (capped, for a readable failure message).
func atomicFirstDiffEach(got []byte, payloads [][]byte) []int {
	offsets := make([]int, 0, len(payloads))
	for _, p := range payloads {
		offsets = append(offsets, atomicFirstDiffOffset(got, p))
	}
	if len(offsets) > 4 {
		offsets = offsets[:4]
	}
	return offsets
}
