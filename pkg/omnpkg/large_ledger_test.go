package omnpkg_test

// LJT-28, spec-large-files-jobs.md r3 LJ-36 / DLJ-20 / LJ-S-09 / LJ-S-09b:
// one disk ledger per data folder admits a request only when
// FreeBytes - outstanding >= request + 1 GiB margin, serialises concurrent
// admissions, keeps a failed removal as a retained cleanup row that is
// retried by Sweep and is not part of the arithmetic (its bytes are physical,
// already out of FreeBytes), and refuses arithmetic overflow. Free space
// comes from the FreeBytes seam; the numbers are the spec's. The r3
// arithmetic (Wrote, Ensure) is in large_ledger_r3_test.go.

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const ljGiB = int64(1) << 30

func ljFree(t *testing.T, free *int64) {
	t.Helper()
	var mu sync.Mutex
	restore := omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		return *free, nil
	})
	t.Cleanup(restore)
}

func TestLJLedgerAdmissionBoundary(t *testing.T) {
	if omnpkg.LedgerMarginBytes != ljGiB {
		t.Fatalf("margin %d, want 1 GiB", omnpkg.LedgerMarginBytes)
	}
	const n = 5000
	free := n + ljGiB - 1
	ljFree(t, &free)
	l := omnpkg.NewDiskLedger(t.TempDir())

	_, err := l.Reserve(n)
	pe := ljPackageError(t, err, "insufficient_disk")
	if pe.Detail["needed_bytes"] != strconv.FormatInt(n+ljGiB, 10) || pe.Detail["free_bytes"] != strconv.FormatInt(free, 10) {
		t.Fatalf("details %v, want needed_bytes %d, free_bytes %d", pe.Detail, n+ljGiB, free)
	}
	if l.Reserved() != 0 {
		t.Fatalf("a refused admission left %d reserved", l.Reserved())
	}

	free = n + ljGiB
	r, err := l.Reserve(n)
	if err != nil {
		t.Fatalf("exactly request + margin must be admitted: %v", err)
	}
	if r.Bytes() != n || l.Reserved() != n {
		t.Fatalf("reservation %d, ledger %d, want %d", r.Bytes(), l.Reserved(), n)
	}
	if err = r.Release(nil); err != nil {
		t.Fatal(err)
	}
	if l.Reserved() != 0 {
		t.Fatalf("release left %d reserved", l.Reserved())
	}
	if err = r.Release(nil); err != nil || l.Reserved() != 0 {
		t.Fatalf("a second release must change nothing (err %v, reserved %d)", err, l.Reserved())
	}
}

func TestLJLedgerTwoAdmissionsSameFreeSpace(t *testing.T) {
	const n = 4 << 20
	free := n + ljGiB // room for one only
	ljFree(t, &free)
	l := omnpkg.NewDiskLedger(t.TempDir())

	first, err := l.Reserve(n)
	if err != nil {
		t.Fatalf("first admission: %v", err)
	}
	_, err = l.Reserve(n)
	pe := ljPackageError(t, err, "insufficient_disk")
	if pe.Detail["free_bytes"] != strconv.FormatInt(free-n, 10) {
		t.Fatalf("free_bytes %q, want free minus the first reservation %d", pe.Detail["free_bytes"], free-n)
	}
	if err = first.Release(nil); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Reserve(n); err != nil {
		t.Fatalf("after the first released, the second must be admitted: %v", err)
	}
}

func TestLJLedgerConcurrentAdmissions(t *testing.T) {
	const n = 1 << 20
	const room = 7
	free := room*n + ljGiB
	ljFree(t, &free)
	l := omnpkg.NewDiskLedger(t.TempDir())

	var wg sync.WaitGroup
	var mu sync.Mutex
	admitted := 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Reserve(n); err == nil {
				mu.Lock()
				admitted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if admitted != room || l.Reserved() != room*n {
		t.Fatalf("admitted %d (reserved %d), want exactly %d", admitted, l.Reserved(), room)
	}
}

func TestLJLedgerGrow(t *testing.T) {
	free := 10*ljGiB + ljGiB
	ljFree(t, &free)
	l := omnpkg.NewDiskLedger(t.TempDir())
	r, err := l.Reserve(4 * ljGiB)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Grow(6 * ljGiB); err != nil {
		t.Fatalf("grow within free space: %v", err)
	}
	if r.Bytes() != 10*ljGiB || l.Reserved() != 10*ljGiB {
		t.Fatalf("after grow: reservation %d, ledger %d", r.Bytes(), l.Reserved())
	}
	err = r.Grow(1)
	ljPackageError(t, err, "insufficient_disk")
	if r.Bytes() != 10*ljGiB || l.Reserved() != 10*ljGiB {
		t.Fatal("a refused grow changed the reservation")
	}
	if err = r.Release(nil); err != nil {
		t.Fatal(err)
	}
	if err = r.Grow(1); err == nil {
		t.Fatal("grow after release must fail")
	}
}

func TestLJLedgerRetainedRowAndSweep(t *testing.T) {
	const n = 1 << 20
	free := 2*n + ljGiB
	ljFree(t, &free)
	l := omnpkg.NewDiskLedger(t.TempDir())
	r, err := l.Reserve(n)
	if err != nil {
		t.Fatal(err)
	}
	removeErr := errors.New("folder busy")
	fail := true
	removals := 0
	remove := func() error {
		removals++
		if fail {
			return removeErr
		}
		return nil
	}
	if err = r.Release(remove); !errors.Is(err, removeErr) {
		t.Fatalf("a failed removal must be reported, got %v", err)
	}
	if l.Reserved() != 0 || l.Retained() != n {
		t.Fatalf("reserved %d retained %d, want the bytes moved to retained", l.Reserved(), l.Retained())
	}
	// The retained row is a cleanup record, not arithmetic (DLJ-20 r3): the
	// seam's free space is unchanged, so two more n fit, not three.
	if _, err = l.Reserve(n); err != nil {
		t.Fatalf("a first reservation fits: %v", err)
	}
	if _, err = l.Reserve(n); err != nil {
		t.Fatalf("a second reservation fits: the retained row is not subtracted: %v", err)
	}
	_, err = l.Reserve(n)
	ljPackageError(t, err, "insufficient_disk")

	// A sweep retries; while it still fails the row stays.
	if err = l.Sweep(); !errors.Is(err, removeErr) {
		t.Fatalf("sweep must report the failing removal, got %v", err)
	}
	if l.Retained() != n {
		t.Fatalf("retained %d after a failing sweep, want %d", l.Retained(), n)
	}
	fail = false
	if err = l.Sweep(); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if l.Retained() != 0 || removals != 3 {
		t.Fatalf("retained %d, removals %d, want 0 and 3", l.Retained(), removals)
	}
}

func TestLJLedgerOverflowAndErrors(t *testing.T) {
	free := int64(math.MaxInt64)
	ljFree(t, &free)
	l := omnpkg.NewDiskLedger(t.TempDir())

	// request + margin overflows int64: refused, never wrapped to a small number.
	if _, err := l.Reserve(math.MaxInt64 - 10); err == nil {
		t.Fatal("an overflowing request was admitted")
	}
	r, err := l.Reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Grow(math.MaxInt64); err == nil {
		t.Fatal("an overflowing grow was admitted")
	}
	if _, err = l.Reserve(-1); err == nil {
		t.Fatal("a negative request was admitted")
	}

	boom := errors.New("statfs failed")
	restore := omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 0, boom })
	defer restore()
	if _, err = l.Reserve(1); !errors.Is(err, boom) {
		t.Fatalf("a failing free-space read must be returned, got %v", err)
	}
}
