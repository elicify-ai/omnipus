//go:build linux || darwin

package tools

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectedFolderDeleteJointUse_NoLock(t *testing.T) {
	cdelJointUseRow(t, false)
}

func cdelJointUseRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNamePlain})
	seedExpected := cdelSeedHost(t, w.host, false)
	expected := map[string]string{}
	for rel, content := range seedExpected {
		expected[rel] = content
	}

	const (
		firstFile     = "new-one.txt"
		firstContent  = "made-up joint one\n"
		secondFile    = "new-two.txt"
		secondContent = "made-up joint two\n"
	)

	beforeWork := cdelWorkspaceEntries(t, w.work)

	// Creating a new file inside the connected folder is allowed.
	cdelAllowedResult(t, w, "printf 'made-up joint one\\n' > photos/new-one.txt", "create file inside connected folder")
	cdelRequireContent(t, w.host, map[string]string{firstFile: firstContent}, firstFile)
	cdelAssertConnection(t, w)
	require.Equal(t, beforeWork, cdelWorkspaceEntries(t, w.work), "workspace entries must stay unchanged after creating inside the connected folder")

	// Deleting the connected folder itself is refused and keeps all content.
	expected[firstFile] = firstContent
	res := cdelRun(t, w, "rm -rf photos/", nil)
	cdelAssertRefusedIntact(t, w, res, expected, beforeWork)

	// Deleting the new file inside the connected folder is allowed.
	cdelAllowedResult(t, w, "rm photos/new-one.txt", "delete file inside connected folder")
	cdelRequireAbsent(t, filepath.Join(w.host, firstFile))
	cdelRequireAllFiles(t, w.host, seedExpected)
	cdelAssertConnection(t, w)
	require.Equal(t, beforeWork, cdelWorkspaceEntries(t, w.work), "workspace entries must stay unchanged after deleting inside the connected folder")

	// A second new file can be created after the refusal.
	cdelAllowedResult(t, w, "printf 'made-up joint two\\n' > photos/new-two.txt", "create second file inside connected folder")
	cdelRequireContent(t, w.host, map[string]string{secondFile: secondContent}, secondFile)
	cdelRequireAbsent(t, filepath.Join(w.host, firstFile))
	cdelRequireAllFiles(t, w.host, seedExpected)
	cdelAssertConnection(t, w)
	require.Equal(t, beforeWork, cdelWorkspaceEntries(t, w.work), "workspace entries must stay unchanged after creating the second file")
}
