//go:build windows

package omnpkg

import "os"

// allocatedBytes is not measured on Windows (the test that uses it skips).
func allocatedBytes(os.FileInfo) (int64, bool) { return 0, false }
