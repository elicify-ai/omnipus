package fileutil

import (
	"errors"
	"sync/atomic"
	"syscall"
)

// WriteOutcome is one atomic write's result as the disk observer reports it
// (notifications spec §14.3, D73): the path, whether it failed for lack of
// space, and whether it succeeded.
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
// receive side. One consumer (the gateway) drains it outside every lock. A
// write never waits on it: when the queue is full the outcome is dropped and
// counted (DiskObserverDropped). stop uninstalls the queue; later writes
// report nothing. Calling StartDiskObserver again replaces the queue.
func StartDiskObserver() (outcomes <-chan WriteOutcome, stop func()) {
	ch := make(chan WriteOutcome, DiskObserverQueueSize)
	diskObserverQueue.Store(&ch)
	return ch, func() { diskObserverQueue.CompareAndSwap(&ch, nil) }
}

// DiskObserverDropped is the number of outcomes dropped on a full queue
// since the process started.
func DiskObserverDropped() uint64 { return diskObserverDropped.Load() }

// observeWrite hands one outcome to the queue without blocking and without
// running any callback on the writer's goroutine, so no caller lock is ever
// re-entered. With no observer installed it does nothing.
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

// isNoSpace reports a failure for lack of disk space.
func isNoSpace(err error) bool {
	return err != nil && (errors.Is(err, syscall.ENOSPC) || isPlatformDiskFull(err))
}
