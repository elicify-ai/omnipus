// disk_observer_guard_test.go — the §14.3 non-blocking guard (D73; T-58),
// rewritten per the landing-2 CHECK finding 1: the previous version timed
// os.WriteFile — a path with no observer hook — and never filled
// StartDiskObserver's queue, so a queue that BLOCKS the writer passed in
// 0.00s. This version drives the real observer and the real save path:
//
//	oracle (notifications spec, frozen at 5758df2a9):
//	  §14.3's disk paragraph: "fileutil.WriteFileAtomic reports each
//	  write's outcome to a non-blocking observer — it hands {path, no_space,
//	  ok} to a bounded in-memory queue (256 events; a full queue drops the
//	  event and counts the drop) and returns."
//	  T-58: "with the observer queue full, WriteFileAtomic returns without
//	  waiting; the dropped event is counted."
//
// The queue is filled by real WriteFileAtomic writes with no consumer, so
// after the capacity's worth of writes every further outcome takes the drop
// path; the guarded write must then RETURN without waiting on that full
// queue, with its outcome dropped and counted.
//
// Timing discipline (brief-15's T2 lesson): nothing here asserts real-IO
// speed. The fill's duration is machine-dependent (hundreds of real fsyncs);
// the spec's claim is only that a write never WAITS on the queue. Both
// watchdogs are hang-guards with a 60s budget — generous scheduling
// tolerance for a loaded machine (the T2 bar) — and exist solely so the
// "queue blocks the writer" mutant dies with a named message instead of
// hanging the suite: on the real code both phases complete in well under a
// second of observer work; on the mutant neither ever returns.
package fileutil

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestDiskObserverFullQueueNeverDelaysWrite(t *testing.T) {
	outcomes, stop := StartDiskObserver()
	t.Cleanup(stop)

	droppedBefore := DiskObserverDropped() // the counter is process-global; the guard reads deltas
	dir := t.TempDir()
	write := func(name string) error {
		return WriteFileAtomic(filepath.Join(dir, name), []byte("payload"), 0o600)
	}

	// Phase 1 — fill the real queue with real writes. No goroutine consumes
	// `outcomes`, so the first DiskObserverQueueSize writes buffer and every
	// write after that drops its outcome. The loop's own duration is real IO
	// and is never asserted; the 60s watchdog only names the blocking mutant.
	filled := make(chan error, 1)
	fill := DiskObserverQueueSize + 16
	go func() {
		for i := 0; i < fill; i++ {
			if err := write(fmt.Sprintf("fill-%d.bin", i)); err != nil {
				filled <- err
				return
			}
		}
		filled <- nil
	}()
	select {
	case err := <-filled:
		if err != nil {
			t.Fatalf("fill write failed: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("§14.3/D73: the disk observer blocked the writer during the fill — WriteFileAtomic stalled on the observer's queue instead of dropping (T-58's mutant)")
	}
	if got := len(outcomes); got != DiskObserverQueueSize {
		t.Fatalf("setup: the queue holds %d events, want the full capacity %d", got, DiskObserverQueueSize)
	}
	if dropped := DiskObserverDropped() - droppedBefore; dropped != uint64(fill-DiskObserverQueueSize) {
		t.Fatalf("setup: drop counter moved %d, want %d (every outcome past the capacity is dropped and counted)", dropped, fill-DiskObserverQueueSize)
	}

	// Phase 2 — the §14.3 property: an ordinary save under the FULL queue
	// returns without waiting on it. The 60s budget is again a hang-guard
	// (a blocking observer never returns); the spec's bound is "returns".
	const underFullQueue = "under-full-queue.bin"
	done := make(chan error, 1)
	go func() { done <- write(underFullQueue) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("§14.3: the observed write failed: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("§14.3/D73/T-58: WriteFileAtomic did not return within 60s under the FULL disk-observer queue (dropped so far: %d) — a full queue delayed the save path", DiskObserverDropped())
	}
	// The guarded write's own outcome took the drop path too: the queue was
	// full, the write went through the observer, and the drop was counted.
	if dropped := DiskObserverDropped() - droppedBefore; dropped != uint64(fill-DiskObserverQueueSize)+1 {
		t.Fatalf("§14.3/D73: the guarded write's outcome was not dropped and counted (dropped %d, want %d) — the write bypassed the observer", dropped, fill-DiskObserverQueueSize+1)
	}
}
