package omnpkg

import "sync"

var (
	freeBytesMu sync.RWMutex
	freeBytesFn = freeBytesOS
)

// FreeBytes reports the bytes available to this process on the filesystem
// that holds dir (DLJ-10, LJ-23). dir must exist. Production code reads it
// only through the DiskLedger (LJ-36).
func FreeBytes(dir string) (int64, error) {
	freeBytesMu.RLock()
	fn := freeBytesFn
	freeBytesMu.RUnlock()
	return fn(dir)
}

// SetFreeBytesForTest replaces the operating-system call (test seam) and
// returns the function that puts it back. Production code never calls it.
func SetFreeBytesForTest(fn func(dir string) (int64, error)) (restore func()) {
	freeBytesMu.Lock()
	prev := freeBytesFn
	freeBytesFn = fn
	freeBytesMu.Unlock()
	return func() {
		freeBytesMu.Lock()
		freeBytesFn = prev
		freeBytesMu.Unlock()
	}
}
