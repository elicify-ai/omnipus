//go:build linux || darwin

package tools

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestConnectedFolderDelete_LibraryDisconnectKeepsPersonFiles(t *testing.T) {
	// Use only literal, relative removal targets in these private fixtures.
	cases := []struct{ name, command string }{
		{cdelNamePlain, "rm -rf 'photos/'"},
		{cdelNameSpace, "rm -rf 'Fotos fuer Oma/'"},
		{cdelNameAccentNFC, "rm -rf 'Fotos f\u00fcr Oma/'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := cdelNewWorld(t, false, cdelOptions{mountName: c.name})
			expected := cdelSeedHost(t, w.host, false)
			beforeWork := cdelWorkspaceEntries(t, w.work)
			beforeHost := cdelEntries(t, w.host)
			sub := filepath.Join(w.host, "sub")
			beforeSub := cdelEntries(t, sub)

			res := cdelRun(t, w, c.command, nil)
			cdelAssertRefusedIntact(t, w, res, expected, beforeWork)
			require.Equal(t, beforeHost, cdelEntries(t, w.host), "refusal must leave the person's folder unchanged")
			require.Equal(t, beforeSub, cdelEntries(t, sub), "refusal must leave the person's subfolder unchanged")

			// docs/library.md, “How to mount a folder from your Mac”: the
			// Library shows the mount, and Unmount removes access, not files.
			lib, err := library.OpenRoot(w.home, w.wsID)
			require.NoError(t, err)
			before, err := lib.List("", false)
			require.NoError(t, err)
			require.Len(t, before, 1, "Library should show the one connected folder")
			require.Equal(t, c.name, before[0].Name, "Library should show the exact connected name")
			require.True(t, before[0].IsDir, "the connection should appear as a folder")
			require.NotNil(t, before[0].Mount, "the folder should be marked as a mount")
			require.Equal(t, w.hostReal, before[0].Mount.HostPath, "Library should show the real folder path")

			require.NoError(t, workspace.DeleteMount(w.home, w.wsID, c.name), "Library unmount must succeed")
			cdelRequireAbsent(t, w.link)
			mounts, ok := workspace.LoadMounts(w.home, w.wsID)
			require.True(t, ok, "mount records must still be readable after disconnect")
			require.Empty(t, mounts, "stored connection must be gone after disconnect")
			lib, err = library.OpenRoot(w.home, w.wsID)
			require.NoError(t, err)
			after, err := lib.List("", false)
			require.NoError(t, err)
			require.Empty(t, after, "Library must no longer show the disconnected folder")

			cdelRequireAllFiles(t, w.host, expected)
			require.Equal(t, beforeHost, cdelEntries(t, w.host), "disconnect must leave the person's folder unchanged")
			require.Equal(t, beforeSub, cdelEntries(t, sub), "disconnect must leave the person's subfolder unchanged")
		})
	}
}
