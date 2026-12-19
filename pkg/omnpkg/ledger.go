package omnpkg

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"sync"
)

// CodeInsufficientDisk is the 507 refusal of the disk ledger (amendment A2;
// contracts/openapi.yaml lists it on the upload and export routes).
const CodeInsufficientDisk = "insufficient_disk"

// codeInsufficientDisk is the name this package's code and tests used
// before the contract had the code.
const codeInsufficientDisk = CodeInsufficientDisk

// LedgerMarginBytes is the free space every admission leaves untouched
// (DLJ-20).
const LedgerMarginBytes int64 = 1 << 30

// DiskLedger is the one in-process account of disk space promised to uploads
// and exports on one data folder (spec-large-files-jobs.md r3 DLJ-20, LJ-36,
// LJ2-07). It holds only outstanding promises: bytes reserved and not yet
// written or released. An admission succeeds only when
// FreeBytes(dir) - outstanding >= request + LedgerMarginBytes, with every sum
// checked for overflow; admissions are serialised under one mutex. FreeBytes
// is read fresh at each admission, so written bytes are already out of it and
// are never subtracted again. A failed removal is kept as a retained cleanup
// row that Sweep retries; its bytes are physical, so it is not part of the
// arithmetic. Writers outside Omnipus are not accounted for; a disk-full
// write error still fails the operation that meets it.
type DiskLedger struct {
	dir         string
	mu          sync.Mutex
	outstanding int64
	retained    []*retainedRow
}

type retainedRow struct {
	bytes  int64
	remove func() error
}

// NewDiskLedger returns the ledger for the data folder dir. Keep one per
// folder for the life of the process.
func NewDiskLedger(dir string) *DiskLedger { return &DiskLedger{dir: dir} }

// Reservation is one operation's share of the ledger: reserved bytes and the
// counted writes against them; outstanding = reserved - wrote, never below 0.
type Reservation struct {
	l        *DiskLedger
	bytes    int64
	wrote    int64
	released bool
}

// Reserve admits n bytes for a new operation, or refuses with
// insufficient_disk (details.needed_bytes = n + margin, details.free_bytes =
// what is free after the ledger's outstanding promises).
func (l *DiskLedger) Reserve(n int64) (*Reservation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.admitLocked(n); err != nil {
		return nil, err
	}
	l.outstanding += n
	return &Reservation{l: l, bytes: n}, nil
}

// Grow promises n more bytes for this reservation (an upload's manifest
// total after its body). A refusal changes nothing.
func (r *Reservation) Grow(n int64) error {
	l := r.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.released {
		return errors.New("omnpkg: disk ledger: grow after release")
	}
	if n < 0 || n > math.MaxInt64-r.bytes {
		return fmt.Errorf("omnpkg: disk ledger: reservation of %d + %d bytes overflows", r.bytes, n)
	}
	return r.raiseLocked(r.bytes + n)
}

// Ensure raises the reservation to total bytes when it is smaller, through a
// new admission for the shortfall only; a total within the reservation needs
// no admission (a capture drawing from the run's estimate, LJ-S-09c). A
// refusal changes nothing.
func (r *Reservation) Ensure(total int64) error {
	l := r.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.released {
		return errors.New("omnpkg: disk ledger: ensure after release")
	}
	if total <= r.bytes {
		return nil
	}
	return r.raiseLocked(total)
}

// raiseLocked sets the reservation to total (> r.bytes), admitting the rise
// in outstanding bytes.
func (r *Reservation) raiseLocked(total int64) error {
	l := r.l
	before := r.outstandingLocked()
	after := total - r.wrote
	if after < 0 {
		after = 0
	}
	if err := l.admitLocked(after - before); err != nil {
		return err
	}
	l.outstanding += after - before
	r.bytes = total
	return nil
}

// Wrote counts n bytes this operation has written: they leave the
// outstanding promise (they are now out of FreeBytes). A write beyond the
// reservation leaves outstanding at 0; a count after Release, or a negative
// count, changes nothing.
func (r *Reservation) Wrote(n int64) {
	if n <= 0 {
		return
	}
	l := r.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.released {
		return
	}
	before := r.outstandingLocked()
	if n > math.MaxInt64-r.wrote {
		r.wrote = math.MaxInt64
	} else {
		r.wrote += n
	}
	l.outstanding -= before - r.outstandingLocked()
}

// Bytes is the reservation's reserved size (written bytes included).
func (r *Reservation) Bytes() int64 {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	return r.bytes
}

// Outstanding is what the reservation still promises: reserved - wrote,
// never below 0; 0 after Release.
func (r *Reservation) Outstanding() int64 {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	if r.released {
		return 0
	}
	return r.outstandingLocked()
}

func (r *Reservation) outstandingLocked() int64 {
	if r.wrote >= r.bytes {
		return 0
	}
	return r.bytes - r.wrote
}

// Release ends the reservation after running remove (the operation's own
// clean-up; nil when nothing is left on disk): its outstanding bytes go back
// at once. When remove fails, a retained cleanup row (the reserved size, for
// the log) is kept for Sweep, and the error is returned. A second Release
// does nothing.
func (r *Reservation) Release(remove func() error) error {
	l := r.l
	l.mu.Lock()
	if r.released {
		l.mu.Unlock()
		return nil
	}
	l.outstanding -= r.outstandingLocked()
	r.released = true
	l.mu.Unlock()

	if remove == nil {
		return nil
	}
	if err := remove(); err != nil {
		l.mu.Lock()
		l.retained = append(l.retained, &retainedRow{bytes: r.bytes, remove: remove})
		l.mu.Unlock()
		return fmt.Errorf("omnpkg: disk ledger: removal failed, %d bytes kept as a retained cleanup row: %w", r.bytes, err)
	}
	return nil
}

// Sweep retries every retained removal; rows whose removal now succeeds are
// dropped. It returns the removals that still fail (joined). The ledger never
// removes anything on its own: each row's remover is the operation's own
// clean-up, so unfinished import journals stay wherever their owner keeps
// them.
func (l *DiskLedger) Sweep() error {
	l.mu.Lock()
	rows := l.retained
	l.retained = nil
	l.mu.Unlock()

	var errs []error
	var keep []*retainedRow
	for _, row := range rows {
		if err := row.remove(); err != nil {
			errs = append(errs, err)
			keep = append(keep, row)
		}
	}
	l.mu.Lock()
	l.retained = append(l.retained, keep...)
	l.mu.Unlock()
	return errors.Join(errs...)
}

// Reserved is the sum of the outstanding promises of the open reservations.
func (l *DiskLedger) Reserved() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.outstanding
}

// Retained is the sum of the retained cleanup rows (reported, not part of
// the admission arithmetic).
func (l *DiskLedger) Retained() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.retainedLocked()
}

func (l *DiskLedger) retainedLocked() int64 {
	var sum int64
	for _, row := range l.retained {
		sum += row.bytes
	}
	return sum
}

// admitLocked applies the admission rule for n more bytes.
func (l *DiskLedger) admitLocked(n int64) error {
	if n < 0 {
		return fmt.Errorf("omnpkg: disk ledger: negative request %d", n)
	}
	if n > math.MaxInt64-LedgerMarginBytes {
		return fmt.Errorf("omnpkg: disk ledger: request of %d bytes overflows", n)
	}
	needed := n + LedgerMarginBytes
	free, err := FreeBytes(l.dir)
	if err != nil {
		return fmt.Errorf("omnpkg: disk ledger: free space of the data folder: %w", err)
	}
	// outstanding is at most MaxInt64 by construction; the subtraction from
	// a non-negative free count cannot overflow downwards past MinInt64.
	// Retained rows are not subtracted: their bytes are in free already.
	avail := free - l.outstanding
	if avail < needed {
		if avail < 0 {
			avail = 0
		}
		return newErr(codeInsufficientDisk,
			"needed_bytes", strconv.FormatInt(needed, 10), "free_bytes", strconv.FormatInt(avail, 10))
	}
	return nil
}

// countedWriter counts every byte written to w on r (nil r counts nothing):
// the counted writes of DLJ-20 (upload copy, extraction write).
type countedWriter struct {
	w io.Writer
	r *Reservation
}

func (c countedWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if c.r != nil {
		c.r.Wrote(int64(n))
	}
	return n, err
}
