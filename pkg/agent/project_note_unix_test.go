//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildProjectInstructionsNote_NestedHome(t *testing.T) {
	root := resolvedMountDir(t)
	home := filepath.Join(root, "home")
	id := seedWorkspace(t, home, "")
	seedMountForInstructions(t, home, id, "project", root)
	require.NoError(t, os.WriteFile(filepath.Join(home, "master.key"), []byte("red stone"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("green hill"), 0o600))
	require.NoError(t, os.Symlink("home/master.key", filepath.Join(root, "CLAUDE.md")))

	note := buildProjectInstructionsNote(home, id)
	require.Contains(t, note, "green hill")
	require.NotContains(t, note, "red stone")
}
