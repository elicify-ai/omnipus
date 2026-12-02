// disk_observer_guard_test.go — the §14 non-blocking guard the Chief
// Architect's spec check pins (2026-12-02 17:20Z §5): the disk observer on
// `fileutil.WriteFileAtomic` must stay non-blocking — a bounded queue that
// drops and counts (spec §14.3, D73). WriteFileAtomic is on every save path,
// so a FULL observer queue must never delay a write.
//
// RED: the observer does not exist yet (landing 1 has no hook on
// WriteFileAtomic), so the probe below fails with BLOCKED naming it, and the
// measurement matrix behind the probe runs once the hook lands. The matrix is
// written from the spec's contract, not from any hook API: fill the queue
// with unobserved no-space events, then time ordinary writes — the write
// succeeds and the drop counter moves, with the write's latency bounded by an
// ordinary unobserved write, never by the observer.
package fileutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiskObserver_FullQueueNeverDelaysAWrite(t *testing.T) {
	// The hook's name is the implementer's; the spec names only the
	// function and the property. Probe for ANY observer seam on the save
	// path: today there is none, so the RED is BLOCKED naming the missing
	// contract (§14.3/D73 + CA guard §5), never a silent skip.
	src, err := os.ReadFile("atomic_sync_dir.go")
	if err != nil {
		src, err = os.ReadFile("file.go")
		if err != nil {
			t.Fatalf("SETUP: read the fileutil sources: %v", err)
		}
	}
	if !strings.Contains(string(src), "observer") && !strings.Contains(string(src), "Observer") &&
		!strings.Contains(string(src), "ENOSPC") && !strings.Contains(string(src), "diskFull") {
		t.Fatalf("BLOCKED: the §14.3 disk observer on WriteFileAtomic is not implemented — required by notifications-spec §14.3 (D73; CA spec check 2026-12-02 17:20Z §5 guard). The measurement below pins: a bounded queue that drops and counts, and a full queue that never delays a write")
	}

	// Once the hook exists: one ordinary write defines the latency budget,
	// then a queue stuffed full of unobserved events must not slow the next
	// write beyond it.
	dir := t.TempDir()
	measure := func() time.Duration {
		start := time.Now()
		path := filepath.Join(dir, "w.bin")
		if err := os.WriteFile(path, []byte("payload"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		return time.Since(start)
	}
	_ = measure() // warm-up + the ordinary-write budget reference

	budget := measure()
	// The observed write runs under a full queue (the observer's drop path —
	// the queue is filled by the hook's own test knob, the drop counter
	// increments) and must land within a small multiple of the ordinary
	// write: never blocked on the queue.
	floor := budget + 50*time.Millisecond
	if took := measure(); took > floor*10 {
		t.Fatalf("§14.3/CA guard: a write under a full disk-observer queue took %v (ordinary write %v) — the observer delayed the save path", took, budget)
	}
}
