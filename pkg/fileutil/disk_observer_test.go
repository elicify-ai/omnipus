// disk_observer_test.go — the FOUR named disk-observer tests (parallel map
// change 4 for the #1604 second half; notifications spec §14.3 disk
// paragraph, FR-L2-5; T-58):
//
//	1. TestDiskObserverAddsNoExtraDiskAccessPerWrite  — the observer adds no
//	   disk access to a write: the write's filesystem effect is identical
//	   with and without the observer (only the target file appears; bytes and
//	   mode unchanged), because the report is an in-memory hand-off of
//	   {path, no_space, ok} and nothing else.
//	2. TestDiskObserverNeverHoldsACallerLockWhileReporting — no callback
//	   runs on the writer's goroutine: a caller holding its own lock through
//	   WriteFileAtomic is never re-entered, a parked consumer never delays
//	   the write, and nothing routes recursively (the consumer's own write
//	   completes).
//	3. TestDiskObserverReturnsTheOriginalErrorUnchanged — the observer is
//	   observation only: the error WriteFileAtomic returns is exactly the
//	   error it returned before the observer existed (same sentinel via
//	   errors.Is, same message), and the outcome's flags match the failure.
//	4. TestDiskObserverFullQueueNeverDelaysWrite (T-58) — with the queue
//	   full, WriteFileAtomic returns without waiting; the dropped event is
//	   counted (FR-L2-5: "A full queue drops the event and counts the
//	   drop").
//
// The observer seam (notifications spec §14.3, D73): StartDiskObserver
// installs the bounded in-memory queue and returns its receive side;
// DiskObserverQueueSize is its capacity (256 events); DiskObserverDropped
// counts drops. On the pre-step-1 tree this file does not compile — the
// missing symbols are the red, loudly.
//
// s1seams gate: StartDiskObserver, WriteOutcome, DiskObserverQueueSize and
// DiskObserverDropped are the second half's seams — the s1seams build's
// compile error naming them is the red; the default build of the package
// stays clean for its own tests.
//go:build s1seams

package fileutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"testing"
	"time"
)

// errObserverProbe is a test-only injected failure with a distinctive
// sentinel, used to prove the returned error is the original one (test 3).
var errObserverProbe = errors.New("observer probe failure")

// errENOSPCProbe is the ENOSPC-shaped probe failure (D73: a no-space
// failure is what the observer's NoSpace flag names).
var errENOSPCProbe = os.NewSyscallError("write", syscall.ENOSPC)

// listDirNames returns the sorted relative names of everything under dir
// (files and subdirectories), for the listing-delta comparison.
func listDirNames(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		if rel == "." {
			return nil
		}
		names = append(names, rel)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	sort.Strings(names)
	return names
}

func TestDiskObserverAddsNoExtraDiskAccessPerWrite(t *testing.T) {
	// §14.3/D73: the observer "hands {path, no_space, ok} to a bounded
	// in-memory queue ... and returns". The write's own disk effect is
	// therefore IDENTICAL with and without the observer: exactly the target
	// file appears, with the same bytes and mode, and no observer-owned
	// file, journal or spill appears anywhere under the write directory.
	// (The in-memory-queue claim has no more portable observable than the
	// filesystem delta; the queue's bounded shape is pinned by test 4.)
	dir := t.TempDir()
	target := filepath.Join(dir, "observed.json")
	payload := []byte(`{"observer":"probe"}`)

	outcomes, stop := StartDiskObserver()
	consumed := make(chan WriteOutcome, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Forward exactly the one outcome this test needs and exit — whether
		// stop() closes the channel is the implementation's choice, so the
		// consumer never waits on a close.
		select {
		case o := <-outcomes:
			consumed <- o
		case <-time.After(10 * time.Second):
		}
	}()

	if err := WriteFileAtomic(target, payload, 0o600); err != nil {
		t.Fatalf("§14.3/D73: the observed write failed: %v", err)
	}
	select {
	case o := <-consumed:
		if !o.OK {
			t.Fatalf("§14.3: a successful write reports OK=true; got OK=false (path %q)", o.Path)
		}
		if o.NoSpace {
			t.Fatalf("§14.3: a successful write reports NoSpace=false; got NoSpace=true")
		}
		if o.Path != target {
			t.Fatalf("§14.3: the outcome names the written path %q; got %q", target, o.Path)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("§14.3/D73: the observed write's outcome never reached the queue within 10s")
	}
	stop()
	<-done

	// The control: the same write WITHOUT an observer — same listing shape,
	// same bytes, same mode.
	controlDir := t.TempDir()
	controlTarget := filepath.Join(controlDir, "observed.json")
	if err := WriteFileAtomic(controlTarget, payload, 0o600); err != nil {
		t.Fatalf("control write failed: %v", err)
	}

	// §14.3/D73: the observer adds no file of its own — the write
	// directory's listing must match the unobserved control (only the
	// target file exists).
	assertOnlyTargetFile(t, dir, filepath.Base(target))
	assertOnlyTargetFile(t, controlDir, filepath.Base(controlTarget))

	gotBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read observed file: %v", err)
	}
	if string(gotBytes) != string(payload) {
		t.Fatalf("§14.3/D73: the observed write's bytes changed: got %q, want %q", gotBytes, payload)
	}
	gotInfo, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat observed file: %v", err)
	}
	if gotInfo.Mode().Perm() != 0o600 {
		t.Fatalf("§14.3/D73: the observed write's mode changed: got %v, want 0600", gotInfo.Mode().Perm())
	}
}

// assertOnlyTargetFile fails when anything but the one expected entry exists
// under dir (the observer spilled to disk).
func assertOnlyTargetFile(t *testing.T, dir, targetName string) {
	t.Helper()
	var extra []string
	for _, n := range listDirNames(t, dir) {
		if n != targetName {
			extra = append(extra, n)
		}
	}
	if len(extra) != 0 {
		t.Fatalf("§14.3/D73: only the target file %q may exist under %s; extra entries: %v", targetName, dir, extra)
	}
}

func TestDiskObserverNeverHoldsACallerLockWhileReporting(t *testing.T) {
	// §14.3/D73: "No callback runs on the writer's goroutine, so no caller's
	// lock is re-entered and nothing routes recursively; for example a store
	// write holds its own mutex through the save and into WriteFileAtomic."
	//
	// The consumer is PARKED while the caller — holding its own mutex, the
	// §14.3 example's exact posture — performs a no-space write. The write
	// must still return (its outcome only queues), and the parked consumer's
	// later recursive write must complete: nothing routes recursively.
	outcomes, stop := StartDiskObserver()

	parkedConsumer := make(chan struct{})
	releaseConsumer := make(chan struct{})
	consumerDone := make(chan error, 1)
	go func() {
		// Park until the test says go, then consume one outcome and — while
		// still "reporting" it onward, the tracker's real posture — perform
		// the consumer's OWN write through WriteFileAtomic (nothing may
		// route recursively).
		<-parkedConsumer
		<-releaseConsumer
		var first WriteOutcome
		select {
		case first = <-outcomes:
		case <-time.After(10 * time.Second):
			consumerDone <- fmt.Errorf("consumer: the first outcome never arrived within 10s")
			return
		}
		_ = first
		recursivePath := filepath.Join(t.TempDir(), "recursive.json")
		if err := WriteFileAtomic(recursivePath, []byte("consumer"), 0o600); err != nil {
			consumerDone <- fmt.Errorf("§14.3: the consumer's recursive write failed: %v", err)
			return
		}
		consumerDone <- nil
	}()
	close(parkedConsumer) // the consumer is parked on releaseConsumer

	callerMu := make(chan struct{}, 1)
	callerMu <- struct{}{} // the "caller's lock" is held by the test goroutine

	// Fault the write with a no-space failure; the outcome must still queue —
	// the writer never waits on the parked consumer.
	restore := SetWriteFaultForTest(func(string, []byte) error { return errENOSPCProbe })

	failed := make(chan error, 1)
	go func() {
		<-callerMu // take the caller's lock — the §14.3 posture
		err := WriteFileAtomic(filepath.Join(t.TempDir(), "held-lock-nospace.json"), []byte("held-lock write"), 0o600)
		callerMu <- struct{}{} // release only after the write returned
		failed <- err
	}()
	select {
	case err := <-failed:
		if err == nil {
			t.Fatalf("fixture: the faulted write must fail")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("§14.3/D73/FR-L2-5: WriteFileAtomic did not return within 10s while the observer's consumer was parked and the caller's lock was held — a callback ran on the writer's goroutine or a lock was held while reporting")
	}

	// Lift the fault BEFORE the consumer's recursive write, then release the
	// consumer and stop observing.
	restore()
	close(releaseConsumer)
	stop()
	select {
	case err := <-consumerDone:
		if err != nil {
			t.Fatalf("%v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("§14.3: the consumer's recursive write did not complete within 10s — routing re-entered the writer")
	}
}

func TestDiskObserverReturnsTheOriginalErrorUnchanged(t *testing.T) {
	// Parallel map change 4: the observer "may only observe ... and the
	// original error is returned unchanged". The error WriteFileAtomic
	// returns must be identical (message and errors.Is chain) to the
	// pre-observer write's error, and the outcome's flags must match the
	// failure it observed.
	outcomes, stop := StartDiskObserver()
	consumed := make(chan WriteOutcome, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Forward exactly the three outcomes this test needs (success,
		// non-no-space failure, no-space failure) and exit — whether stop()
		// closes the channel is the implementation's choice.
		for i := 0; i < 3; i++ {
			select {
			case o := <-outcomes:
				consumed <- o
			case <-time.After(10 * time.Second):
				return
			}
		}
	}()
	t.Cleanup(func() { stop(); <-done })

	dir := t.TempDir()

	// Success: nil is nil, and the outcome says OK.
	if err := WriteFileAtomic(filepath.Join(dir, "ok.json"), []byte("ok"), 0o600); err != nil {
		t.Fatalf("§14.3: an observed successful write must return nil; got %v", err)
	}
	select {
	case o := <-consumed:
		if !o.OK || o.NoSpace {
			t.Fatalf("§14.3: a successful write reports {OK: true, NoSpace: false}; got %+v", o)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("§14.3: the successful write's outcome never arrived within 10s")
	}

	// A non-no-space failure: same message as the pre-observer write, same
	// sentinel; the outcome reports OK=false, NoSpace=false.
	baseline := func() error {
		restore := SetWriteFaultForTest(func(string, []byte) error { return errObserverProbe })
		defer restore()
		return WriteFileAtomic(filepath.Join(dir, "baseline.json"), []byte("x"), 0o600)
	}()
	if baseline == nil || !errors.Is(baseline, errObserverProbe) {
		t.Fatalf("fixture: the pre-observer faulted write must fail with the probe sentinel; got %v", baseline)
	}
	faultErr := func() error {
		restore := SetWriteFaultForTest(func(string, []byte) error { return errObserverProbe })
		defer restore()
		return WriteFileAtomic(filepath.Join(dir, "faulted.json"), []byte("x"), 0o600)
	}()
	if faultErr == nil {
		t.Fatalf("§14.3: the faulted write must fail")
	}
	if faultErr.Error() != baseline.Error() {
		t.Fatalf("§14.3: the observed write's error changed: got %q, want the pre-observer error %q", faultErr.Error(), baseline.Error())
	}
	if !errors.Is(faultErr, errObserverProbe) {
		t.Fatalf("§14.3: the observed write's error must still match the original sentinel via errors.Is; got %v", faultErr)
	}
	select {
	case o := <-consumed:
		if o.OK {
			t.Fatalf("§14.3: a failed write reports OK=false; got OK=true")
		}
		if o.NoSpace {
			t.Fatalf("§14.3: a non-no-space failure reports NoSpace=false; got NoSpace=true")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("§14.3: the faulted write's outcome never arrived within 10s")
	}

	// A no-space failure: same message, and the outcome reports NoSpace=true
	// (D73: a no-space failure is the disk incident's opener).
	nospaceBaseline := func() error {
		restore := SetWriteFaultForTest(func(string, []byte) error { return errENOSPCProbe })
		defer restore()
		return WriteFileAtomic(filepath.Join(dir, "nospace-baseline.json"), []byte("x"), 0o600)
	}()
	if nospaceBaseline == nil || !errors.Is(nospaceBaseline, syscall.ENOSPC) {
		t.Fatalf("fixture: the pre-observer ENOSPC write must fail with ENOSPC; got %v", nospaceBaseline)
	}
	nospaceErr := func() error {
		restore := SetWriteFaultForTest(func(string, []byte) error { return errENOSPCProbe })
		defer restore()
		return WriteFileAtomic(filepath.Join(dir, "nospace.json"), []byte("x"), 0o600)
	}()
	if nospaceErr == nil {
		t.Fatalf("§14.3: the no-space write must fail")
	}
	if nospaceErr.Error() != nospaceBaseline.Error() {
		t.Fatalf("§14.3: the observed no-space write's error changed: got %q, want %q", nospaceErr.Error(), nospaceBaseline.Error())
	}
	select {
	case o := <-consumed:
		if !o.NoSpace {
			t.Fatalf("§14.3/D73: a no-space failure reports NoSpace=true; got NoSpace=false (outcome %+v)", o)
		}
		if o.OK {
			t.Fatalf("§14.3: a failed write reports OK=false; got OK=true")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("§14.3: the no-space write's outcome never arrived within 10s")
	}
}

func TestDiskObserverFullQueueNeverDelaysWrite(t *testing.T) {
	// §14.3/D73/T-58/FR-L2-5: with the observer queue full,
	// WriteFileAtomic returns without waiting; the dropped event is counted.
	//
	// The queue is filled by real WriteFileAtomic writes with no consumer,
	// so after the capacity's worth of writes every further outcome takes
	// the drop path; the guarded write must then RETURN without waiting on
	// that full queue, with its outcome dropped and counted.
	//
	// Timing discipline: nothing here asserts real-IO speed. The fill's
	// duration is machine-dependent (hundreds of real fsyncs); the spec's
	// claim is only that a write never WAITS on the queue. Both watchdogs
	// are hang-guards with a 60s budget — generous scheduling tolerance —
	// and exist solely so the "queue blocks the writer" mutant dies with a
	// named message instead of hanging the suite.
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
		t.Fatalf("§14.3/D73: the disk observer blocked the writer during the fill — WriteFileAtomic stalled on the observer's queue instead of dropping (the T-58 mutant)")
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
	doneWriting := make(chan error, 1)
	go func() { doneWriting <- write(underFullQueue) }()
	select {
	case err := <-doneWriting:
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
