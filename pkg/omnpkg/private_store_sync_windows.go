//go:build windows

package omnpkg

import "os"

// syncFolder is a no-op on Windows: a folder handle cannot be flushed there
// (FlushFileBuffers needs a handle with write access), and NTFS journals the
// folder entry of a file whose data was flushed.
func syncFolder(*os.Root) error { return nil }
