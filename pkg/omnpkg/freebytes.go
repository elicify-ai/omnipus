package omnpkg

import (
	"fmt"
	"math"
	"strconv"
	"sync"
)

// codeInsufficientDisk is the 507 refusal requested of the base contract
// (spec-large-files-jobs.md, "Ask now" rows). It becomes BE1's exported
// constant once the INTERFACE commit has it.
const codeInsufficientDisk = "insufficient_disk"

var (
	freeBytesMu sync.RWMutex
	freeBytesFn = freeBytesOS
)

// FreeBytes reports the bytes available to this process on the filesystem
// that holds dir (DLJ-10, LJ-23). dir must exist.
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

// EnsureFreeSpace applies the capacity rule (ADR D-E3.3): the filesystem of
// dir must have at least twice contentBytes free, else insufficient_disk
// with details.needed_bytes and details.free_bytes.
func EnsureFreeSpace(dir string, contentBytes int64) error {
	if contentBytes < 0 {
		return fmt.Errorf("omnpkg: free space: negative content size %d", contentBytes)
	}
	needed := int64(math.MaxInt64)
	if contentBytes <= math.MaxInt64/2 {
		needed = 2 * contentBytes
	}
	free, err := FreeBytes(dir)
	if err != nil {
		return fmt.Errorf("omnpkg: free space: %w", err)
	}
	if free < needed {
		return newErr(codeInsufficientDisk,
			"needed_bytes", strconv.FormatInt(needed, 10), "free_bytes", strconv.FormatInt(free, 10))
	}
	return nil
}
