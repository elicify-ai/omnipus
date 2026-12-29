//go:build linux

package tools

import "testing"

func TestConnectedFolderDeleteJointUse_Lock(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	cdelJointUseRow(t, true)
}
