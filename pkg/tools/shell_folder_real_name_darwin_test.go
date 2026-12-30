//go:build darwin

package tools

// The link-leaving-connected-folder row with the macOS lock active.

import "testing"

func TestFolderMountNameDarwin_LinkLeavingConnectedFolderLock(t *testing.T) {
	for _, c := range folderMountNamePointOneNames() {
		t.Run(c.label, func(t *testing.T) {
			runMacFolderSandbox(t, func(t *testing.T) {
				folderMountNameLinkOutRow(t, c.name, true)
			})
		})
	}
}
