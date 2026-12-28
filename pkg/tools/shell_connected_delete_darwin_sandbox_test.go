//go:build darwin

package tools

import "testing"

// The NoLock tests already run every row with the sandbox off on the Mac.
// This file runs the same rows with the sandbox on, plus the pattern rows.
func TestConnectedFolderDelete_DarwinRowsSandboxOn(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		runMacFolderSandbox(t, func(t *testing.T) {
			cdelRunRefusedRows(t, true)
			cdelRunModeRows(t, true)
		})
	})
	t.Run("pattern-refused", func(t *testing.T) {
		runMacFolderSandbox(t, func(t *testing.T) { cdelRunPatternRefusedRows(t, true) })
	})
	t.Run("allowed", func(t *testing.T) {
		runMacFolderSandbox(t, func(t *testing.T) { cdelRunAllowedRows(t, true) })
	})
	t.Run("pattern-works", func(t *testing.T) {
		runMacFolderSandbox(t, func(t *testing.T) { cdelRunPatternWorksRows(t, true) })
	})
}
