package omnpkg_test

// LJT-28 r3, spec-large-files-jobs.md DLJ-20 / LJ-36 / LJ2-07 / LJ-S-09 /
// LJ-S-09c: the ledger holds only outstanding promises (reserved minus
// wrote). FreeBytes is read fresh at each admission, so written bytes are
// already out of it and are never subtracted again; a retained cleanup row is
// physical and is not part of the arithmetic. Ensure raises a reservation
// only by the shortfall. The free-space seam here shrinks as the test's
// writes happen, like a real disk.

import (
	"bytes"
	"errors"
	"math"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// ljDisk is a free-space seam modelled on a disk: free shrinks when the test
// writes and grows when it removes. It counts the reads (admissions).
type ljDisk struct {
	mu    sync.Mutex
	free  int64
	reads int
}

func ljNewDisk(t *testing.T, free int64) *ljDisk {
	t.Helper()
	d := &ljDisk{free: free}
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.reads++
		return d.free, nil
	}))
	return d
}

func (d *ljDisk) write(n int64) {
	d.mu.Lock()
	d.free -= n
	d.mu.Unlock()
}

func (d *ljDisk) admissions() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reads
}

// ljWrite writes n bytes on the model disk and counts them on r.
func ljWrite(d *ljDisk, r *omnpkg.Reservation, n int64) {
	d.write(n)
	r.Wrote(n)
}

func TestLJLedgerR3Arithmetic(t *testing.T) {
	t.Run("written_bytes_are_never_subtracted_again", func(t *testing.T) {
		// 10 GiB free; reserve 4 GiB and write 4 GiB; free reads 6 GiB,
		// outstanding 0: 2 GiB is admitted, and so is exactly 5 GiB.
		d := ljNewDisk(t, 10*ljGiB)
		l := omnpkg.NewDiskLedger(t.TempDir())
		r, err := l.Reserve(4 * ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		ljWrite(d, r, 4*ljGiB)
		if r.Outstanding() != 0 || l.Reserved() != 0 {
			t.Fatalf("after writing the whole reservation: outstanding %d, ledger %d, want 0", r.Outstanding(), l.Reserved())
		}
		if r.Bytes() != 4*ljGiB {
			t.Fatalf("reserved %d, want 4 GiB (writes do not change what was reserved)", r.Bytes())
		}
		r2, err := l.Reserve(2 * ljGiB)
		if err != nil {
			t.Fatalf("6 GiB free, outstanding 0, request 2 GiB: %v", err)
		}
		if err = r2.Release(nil); err != nil {
			t.Fatal(err)
		}
		r5, err := l.Reserve(5 * ljGiB)
		if err != nil {
			t.Fatalf("6 GiB free, outstanding 0, request 5 GiB (exactly free - margin): %v", err)
		}
		if err = r5.Release(nil); err != nil {
			t.Fatal(err)
		}
		_, err = l.Reserve(5*ljGiB + 1)
		ljPackageError(t, err, "insufficient_disk")
	})

	t.Run("unwritten_reservation_counts", func(t *testing.T) {
		// 10 GiB free; reserve 4 GiB, write nothing: 2 GiB admitted
		// (10 - 4 = 6 >= 3); 5.5 GiB refused (6 < 6.5) with the details.
		ljNewDisk(t, 10*ljGiB)
		l := omnpkg.NewDiskLedger(t.TempDir())
		if _, err := l.Reserve(4 * ljGiB); err != nil {
			t.Fatal(err)
		}
		r2, err := l.Reserve(2 * ljGiB)
		if err != nil {
			t.Fatalf("10 - 4 >= 2 + 1: %v", err)
		}
		if err = r2.Release(nil); err != nil {
			t.Fatal(err)
		}
		req := 5*ljGiB + ljGiB/2
		_, err = l.Reserve(req)
		pe := ljPackageError(t, err, "insufficient_disk")
		if pe.Detail["needed_bytes"] != strconv.FormatInt(req+ljGiB, 10) || pe.Detail["free_bytes"] != strconv.FormatInt(6*ljGiB, 10) {
			t.Fatalf("details %v, want needed_bytes %d, free_bytes %d", pe.Detail, req+ljGiB, 6*ljGiB)
		}
	})

	t.Run("exact_boundary_with_partly_written_reservation", func(t *testing.T) {
		// request = free - outstanding - 1 GiB is admitted; one byte more is 507.
		d := ljNewDisk(t, 10*ljGiB)
		l := omnpkg.NewDiskLedger(t.TempDir())
		r, err := l.Reserve(4 * ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		ljWrite(d, r, 3*ljGiB) // free 7 GiB, outstanding 1 GiB
		if r.Outstanding() != ljGiB || l.Reserved() != ljGiB {
			t.Fatalf("outstanding %d, ledger %d, want 1 GiB", r.Outstanding(), l.Reserved())
		}
		exact := 7*ljGiB - ljGiB - ljGiB
		_, err = l.Reserve(exact + 1)
		pe := ljPackageError(t, err, "insufficient_disk")
		if pe.Detail["free_bytes"] != strconv.FormatInt(6*ljGiB, 10) {
			t.Fatalf("free_bytes %q, want free minus outstanding %d", pe.Detail["free_bytes"], 6*ljGiB)
		}
		if _, err = l.Reserve(exact); err != nil {
			t.Fatalf("request = free - outstanding - margin must be admitted: %v", err)
		}
	})

	t.Run("a_retained_row_is_not_subtracted", func(t *testing.T) {
		// A failed removal leaves a 3 GiB folder: its bytes are physical in
		// the next free reading, counted once there, never subtracted again.
		d := ljNewDisk(t, 10*ljGiB)
		l := omnpkg.NewDiskLedger(t.TempDir())
		r, err := l.Reserve(3 * ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		ljWrite(d, r, 3*ljGiB) // free 7 GiB
		busy := errors.New("folder busy")
		if err = r.Release(func() error { return busy }); !errors.Is(err, busy) {
			t.Fatalf("a failed removal must be reported, got %v", err)
		}
		if l.Retained() != 3*ljGiB || l.Reserved() != 0 {
			t.Fatalf("retained %d, outstanding %d, want 3 GiB kept as a cleanup row and 0 outstanding", l.Retained(), l.Reserved())
		}
		if _, err = l.Reserve(6 * ljGiB); err != nil {
			t.Fatalf("7 GiB free, outstanding 0, request 6 GiB (exact): %v", err)
		}
		_, err = l.Reserve(1)
		ljPackageError(t, err, "insufficient_disk")
	})

	t.Run("release_returns_only_the_outstanding_part", func(t *testing.T) {
		d := ljNewDisk(t, 10*ljGiB)
		l := omnpkg.NewDiskLedger(t.TempDir())
		a, err := l.Reserve(4 * ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		b, err := l.Reserve(2 * ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		ljWrite(d, a, ljGiB)
		if err = a.Release(nil); err != nil {
			t.Fatal(err)
		}
		if l.Reserved() != 2*ljGiB {
			t.Fatalf("after releasing a partly written reservation the ledger holds %d, want b's 2 GiB", l.Reserved())
		}
		a.Wrote(ljGiB) // a write counted after release changes nothing
		if l.Reserved() != 2*ljGiB {
			t.Fatalf("a write after release changed the ledger to %d", l.Reserved())
		}
		if err = b.Release(nil); err != nil {
			t.Fatal(err)
		}
		if l.Reserved() != 0 {
			t.Fatalf("all released, ledger %d", l.Reserved())
		}
	})

	t.Run("a_write_beyond_the_reservation_leaves_outstanding_zero", func(t *testing.T) {
		ljNewDisk(t, 10*ljGiB)
		l := omnpkg.NewDiskLedger(t.TempDir())
		a, err := l.Reserve(ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		b, err := l.Reserve(ljGiB)
		if err != nil {
			t.Fatal(err)
		}
		a.Wrote(3 * ljGiB)
		a.Wrote(-5) // a negative count is ignored
		if a.Outstanding() != 0 || l.Reserved() != b.Outstanding() || b.Outstanding() != ljGiB {
			t.Fatalf("a %d, b %d, ledger %d: a's extra writes must not lower b's promise", a.Outstanding(), b.Outstanding(), l.Reserved())
		}
		a.Wrote(math.MaxInt64) // saturates, never wraps
		if a.Outstanding() != 0 || l.Reserved() != ljGiB {
			t.Fatalf("after an overflowing count: a %d, ledger %d", a.Outstanding(), l.Reserved())
		}
	})
}

// LJ-S-09c: a capture reservation does not promise bytes twice.
func TestLJLedgerEnsureShortfall(t *testing.T) {
	// 5 GiB free; a review with size_estimate_bytes 3 GiB and three files
	// of 1 GiB: each file draws from the estimate (no new admission),
	// outstanding falls with each write; a fourth file of 1 GiB extends by the
	// shortfall only.
	d := ljNewDisk(t, 5*ljGiB)
	l := omnpkg.NewDiskLedger(t.TempDir())
	r, err := l.Reserve(3 * ljGiB)
	if err != nil {
		t.Fatal(err)
	}
	reads := d.admissions()
	var claimed int64
	for i := 1; i <= 3; i++ {
		if err = r.Ensure(claimed + ljGiB); err != nil {
			t.Fatalf("file %d within the estimate: %v", i, err)
		}
		if d.admissions() != reads {
			t.Fatalf("file %d within the estimate asked for an admission", i)
		}
		if r.Bytes() != 3*ljGiB {
			t.Fatalf("file %d: reserved %d, want the estimate 3 GiB unchanged", i, r.Bytes())
		}
		claimed += ljGiB
		ljWrite(d, r, ljGiB)
		if want := 3*ljGiB - claimed; r.Outstanding() != want || l.Reserved() != want {
			t.Fatalf("file %d: outstanding %d, ledger %d, want %d", i, r.Outstanding(), l.Reserved(), want)
		}
	}
	// Free reads 2 GiB, outstanding 0: the shortfall of 1 GiB plus the
	// margin fits exactly; the whole total (4 GiB) would not.
	if err = r.Ensure(claimed + ljGiB); err != nil {
		t.Fatalf("a fourth file extends by the shortfall: %v", err)
	}
	if d.admissions() != reads+1 {
		t.Fatalf("the extension made %d admissions, want 1", d.admissions()-reads)
	}
	if r.Bytes() != 4*ljGiB || r.Outstanding() != ljGiB || l.Reserved() != ljGiB {
		t.Fatalf("after the extension: reserved %d, outstanding %d, ledger %d; want 4 GiB, 1 GiB, 1 GiB", r.Bytes(), r.Outstanding(), l.Reserved())
	}
	// A further extension beyond the free space is refused and changes nothing.
	err = r.Ensure(5*ljGiB + 1)
	ljPackageError(t, err, "insufficient_disk")
	if r.Bytes() != 4*ljGiB || l.Reserved() != ljGiB {
		t.Fatalf("a refused Ensure changed the reservation: reserved %d, ledger %d", r.Bytes(), l.Reserved())
	}
	if err = r.Ensure(math.MaxInt64); err == nil {
		t.Fatal("an overflowing Ensure was admitted")
	}
	if err = r.Release(nil); err != nil {
		t.Fatal(err)
	}
	if err = r.Ensure(5 * ljGiB); err == nil {
		t.Fatal("Ensure after release must fail")
	}
}

// TestLJExtractCountsItsWrites: every file the extraction writes is a counted
// write: after a successful pass the manifest total is no longer outstanding.
func TestLJExtractCountsItsWrites(t *testing.T) {
	pkg, m, _ := ljPackage(t, nil, nil, nil)
	var total int64
	for _, fi := range m.Files {
		total += fi.Size
	}
	if total == 0 {
		t.Fatal("the test package has no file bytes")
	}
	ljNewDisk(t, 1<<40)
	l := omnpkg.NewDiskLedger(t.TempDir())
	res, err := l.Reserve(0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "payload")
	if _, err = omnpkg.ExtractPackage(testCtx(t), bytes.NewReader(pkg), omnpkg.ExtractOptions{PayloadDir: dir, Reservation: res}); err != nil {
		t.Fatal(err)
	}
	if res.Bytes() != total || res.Outstanding() != 0 || l.Reserved() != 0 {
		t.Fatalf("reserved %d, outstanding %d, ledger %d; want %d, 0, 0", res.Bytes(), res.Outstanding(), l.Reserved(), total)
	}
}
