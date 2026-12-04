package omnpkg

import (
	"errors"
	"fmt"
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
// and exports on one data folder (spec-large-files-jobs.md r2 DLJ-20, LJ-36):
// reserved bytes of running operations and retained bytes of files whose
// removal failed. An admission succeeds only when
// FreeBytes(dir) - reserved - retained >= request + LedgerMarginBytes, with
// every sum checked for overflow; admissions are serialised under one mutex.
// Writers outside Omnipus are not accounted for; a disk-full write error still
// fails the operation that meets it.
type DiskLedger struct {
	dir      string
	mu       sync.Mutex
	reserved int64
	retained []*retainedRow
}

type retainedRow struct {
	bytes  int64
	remove func() error
}

// NewDiskLedger returns the ledger for the data folder dir. Keep one per
// folder for the life of the process.
func NewDiskLedger(dir string) *DiskLedger { return &DiskLedger{dir: dir} }

// Reservation is one operation's share of the ledger.
type Reservation struct {
	l        *DiskLedger
	bytes    int64
	released bool
}

// Reserve admits n more bytes for a new operation, or refuses with
// insufficient_disk (details.needed_bytes = n + margin, details.free_bytes =
// what is free after the ledger's own reservations and retained rows).
func (l *DiskLedger) Reserve(n int64) (*Reservation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.admitLocked(n); err != nil {
		return nil, err
	}
	l.reserved += n
	return &Reservation{l: l, bytes: n}, nil
}

// Grow admits n more bytes for this reservation (an upload's manifest total
// after its body; an export whose capture counts grew). A refusal changes
// nothing.
func (r *Reservation) Grow(n int64) error {
	l := r.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.released {
		return errors.New("omnpkg: disk ledger: grow after release")
	}
	if n > math.MaxInt64-r.bytes {
		return fmt.Errorf("omnpkg: disk ledger: reservation of %d + %d bytes overflows", r.bytes, n)
	}
	if err := l.admitLocked(n); err != nil {
		return err
	}
	l.reserved += n
	r.bytes += n
	return nil
}

// Bytes is the reservation's current size.
func (r *Reservation) Bytes() int64 {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	return r.bytes
}

// Release ends the reservation after running remove (the operation's own
// clean-up; nil when nothing is left on disk). When remove fails, the bytes
// stay counted as a retained row that Sweep retries, and the error is
// returned. A second Release does nothing.
func (r *Reservation) Release(remove func() error) error {
	l := r.l
	l.mu.Lock()
	if r.released {
		l.mu.Unlock()
		return nil
	}
	r.released = true
	l.mu.Unlock()

	var err error
	if remove != nil {
		err = remove()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reserved -= r.bytes
	if err != nil {
		l.retained = append(l.retained, &retainedRow{bytes: r.bytes, remove: remove})
		return fmt.Errorf("omnpkg: disk ledger: removal failed, %d bytes kept as retained: %w", r.bytes, err)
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

// Reserved is the sum of the open reservations.
func (l *DiskLedger) Reserved() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reserved
}

// Retained is the sum of the retained rows.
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
	// reserved and retained are each at most MaxInt64 by construction; the
	// subtraction from a non-negative free count cannot overflow downwards
	// past MinInt64.
	avail := free - l.reserved - l.retainedLocked()
	if avail < needed {
		if avail < 0 {
			avail = 0
		}
		return newErr(codeInsufficientDisk,
			"needed_bytes", strconv.FormatInt(needed, 10), "free_bytes", strconv.FormatInt(avail, 10))
	}
	return nil
}
