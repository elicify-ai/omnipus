package omnpkg

// export_b6_test.go — test hook of the workspace kinds (BE4): the no-follow
// capture is BE2's and not built yet, so kind tests supply a reader through
// this seam. Only _test files see it.

import (
	"io/fs"
	"testing"
)

// B6Capture is the capture the workspace kinds read through in a test.
type B6Capture struct {
	ReadMeta    func(h Host, rel string) ([]byte, error)
	ListDir     func(h Host, rel string) ([]fs.DirEntry, error)
	CaptureFile func(h Host, rel, pkgPath string, mode int64) (BundleFile, error)
	Bytes       func(h Host, pkgPath string, data []byte, mode int64) (BundleFile, error)
}

// SetB6CaptureForTest installs c for the test and restores the previous
// capture when it ends.
func SetB6CaptureForTest(t *testing.T, c B6Capture) {
	t.Helper()
	r, l, f, b := workspaceReadMeta, workspaceListDir, workspaceCaptureFile, workspaceCaptureBytes
	t.Cleanup(func() {
		workspaceReadMeta, workspaceListDir, workspaceCaptureFile, workspaceCaptureBytes = r, l, f, b
	})
	workspaceReadMeta, workspaceListDir, workspaceCaptureFile, workspaceCaptureBytes = c.ReadMeta, c.ListDir, c.CaptureFile, c.Bytes
}
