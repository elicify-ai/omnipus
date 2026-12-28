package fileutil

import (
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBE2DiskObserver_ReportsOutcomes(t *testing.T) {
	out, stop := StartDiskObserver()
	defer stop()
	p := filepath.Join(t.TempDir(), "a.json")
	require.NoError(t, WriteFileAtomic(p, []byte("x"), 0o600))
	select {
	case w := <-out:
		assert.Equal(t, WriteOutcome{Path: p, OK: true}, w)
	case <-time.After(5 * time.Second):
		t.Fatal("no outcome reported for a successful write")
	}
	require.NoError(t, WriteFileAtomicSyncDir(p, []byte("y"), 0o600))
	select {
	case w := <-out:
		assert.True(t, w.OK)
	case <-time.After(5 * time.Second):
		t.Fatal("no outcome reported for WriteFileAtomicSyncDir")
	}
}

func TestBE2DiskObserver_ErrorReturnedUnchangedAndNoSpaceFlagged(t *testing.T) {
	out, stop := StartDiskObserver()
	defer stop()
	sentinel := fmt.Errorf("fault: %w", syscall.ENOSPC)
	restore := SetWriteFaultForTest(func(string, []byte) error { return sentinel })
	defer restore()
	err := WriteFileAtomic(filepath.Join(t.TempDir(), "b.json"), []byte("x"), 0o600)
	require.Error(t, err)
	assert.True(t, errors.Is(err, sentinel), "the writer's error reaches the caller unchanged")
	w := <-out
	assert.True(t, w.NoSpace)
	assert.False(t, w.OK)
}

func TestBE2DiskObserver_FullQueueDropsAndCounts(t *testing.T) {
	_, stop := StartDiskObserver() // nobody drains
	defer stop()
	dir := t.TempDir()
	before := DiskObserverDropped()
	for i := 0; i < DiskObserverQueueSize+5; i++ {
		done := make(chan error, 1)
		go func(i int) { done <- WriteFileAtomic(filepath.Join(dir, fmt.Sprintf("f%d", i)), []byte("x"), 0o600) }(i)
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(30 * time.Second):
			t.Fatal("a write waited on the full observer queue (FR-L2-5)")
		}
	}
	assert.Equal(t, uint64(5), DiskObserverDropped()-before, "a full queue drops the event and counts it")
}

func TestBE2DiskObserver_StopRemovesOnlyItsOwnQueue(t *testing.T) {
	_, stopOld := StartDiskObserver()
	newer, stopNew := StartDiskObserver()
	defer stopNew()
	stopOld()
	p := filepath.Join(t.TempDir(), "c.json")
	require.NoError(t, WriteFileAtomic(p, []byte("x"), 0o600))
	select {
	case w := <-newer:
		assert.Equal(t, p, w.Path)
	case <-time.After(5 * time.Second):
		t.Fatal("an older stop removed the newer observer")
	}
}
