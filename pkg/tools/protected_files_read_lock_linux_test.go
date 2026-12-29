//go:build linux

package tools

// The same protected-file read check with the kernel sandbox active.

import "testing"

func TestProtectedFilesReadStaysClosedThroughLinkedFolderLock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	t.Setenv("TMPDIR", "")
	runProtectedFilesReadStaysClosed(t, true)
}
