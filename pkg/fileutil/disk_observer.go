package fileutil

import (
	"errors"
	"sync/atomic"
	"syscall"
)

// WriteOutcome is one atomic write's result as the disk observer reports it
// (notifications spec §14.3, D73): {path, no_space, ok}. It carries no file
// content.
type WriteOutcome struct {
	Path    string
	NoSpace bool
	OK      bool
}

// DiskObserverQueueSize is the bounded queue's capacity (§14.3: 256 events).
const DiskObserverQueueSize = 256

var (
	diskObserverQueue   atomic.Pointer[chan WriteOutcome]
	diskObserverDropped atomic.Uint64
)

// StartDiskObserver installs the bounded outcome queue and returns its
// receive side. One consumer (the gateway) drains it outside every lock.
// stop uninstalls this queue only while it is still the installed one, so a
// newer observer is never removed by an older stop; later writes then report
// nothing. Calling StartDiskObserver again replaces the queue.
func StartDiskObserver() (outcomes <-chan WriteOutcome, stop func()) {
	ch := make(chan WriteOutcome, DiskObserverQueueSize)
	diskObserverQueue.Store(&ch)
	return ch, func() { diskObserverQueue.CompareAndSwap(&ch, nil) }
}

// DiskObserverDropped is the number of outcomes dropped on a full queue
// since the process started (FR-L2-5).
func DiskObserverDropped() uint64 { return diskObserverDropped.Load() }

// observeWrite hands one write's outcome to the queue and returns at once.
// It only observes (map change 4, FR-L2-5):
//   - no disk access: it reads only path and err, never the file system;
//   - no lock: one atomic load and a non-blocking channel send; no callback
//     runs on the writer's goroutine, so no caller's lock is re-entered;
//   - it never delays the write: a full queue drops the outcome and counts
//     the drop (DiskObserverDropped);
//   - it returns nothing, so the writer's error reaches its caller unchanged.
//
// With no observer installed it does nothing.
func observeWrite(path string, err error) {
	q := diskObserverQueue.Load()
	if q == nil {
		return
	}
	outcome := WriteOutcome{Path: path, OK: err == nil, NoSpace: isNoSpace(err)}
	select {
	case *q <- outcome:
	default:
		diskObserverDropped.Add(1)
	}
}

// isNoSpace reports a failure for lack of disk space: ENOSPC, or on Windows
// ERROR_DISK_FULL and ERROR_HANDLE_DISK_FULL (D73).
func isNoSpace(err error) bool {
	return err != nil && (errors.Is(err, syscall.ENOSPC) || isPlatformDiskFull(err))
}
