//go:build linux

package tools

import "testing"

func runConnectedFolderSandbox(t *testing.T, _ bool, run func(*testing.T)) {
	t.Helper()
	run(t)
}

func TestConnectedFolderDeleteRows_RefusedLock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	cdelRunRefusedRows(t, true)
	cdelRunModeRows(t, true)
}

func TestConnectedFolderDeletePattern_RefusedLock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	cdelRunPatternRefusedRows(t, true)
}

func TestConnectedFolderDeleteRows_AllowedLock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	cdelRunAllowedRows(t, true)
}
