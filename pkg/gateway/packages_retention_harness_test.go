package gateway

// packages_retention_harness_test.go — the staging folder a successful
// import leaves behind (epic #1094 spec B8 D8-14, B8R-30): the package and
// payload/ go at once, the journal stays for "Undo this import" during
// omnpkg.UndoWindow, and nothing else remains except the run's private/
// folder when the run made one (asserted in pkg/omnpkg, where it is made).

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func requireRetainedStaging(t *testing.T, home, stagingID string) {
	t.Helper()
	dir := filepath.Join(home, "backups", ".staging", stagingID)
	require.NoFileExists(t, filepath.Join(dir, omnpkg.StagedPackageName), "D8-14: the package goes at once")
	require.NoDirExists(t, filepath.Join(dir, omnpkg.StagedPayloadDir), "D8-14: the payload goes at once")
	require.FileExists(t, filepath.Join(dir, omnpkg.JournalName), "D8-14: the journal stays for Undo")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		if e.Name() == omnpkg.JournalName || (e.Name() == omnpkg.StagingPrivateDir && e.IsDir()) {
			continue
		}
		require.Failf(t, "D8-14: only the journal and private/ remain", "unexpected %q in %s", e.Name(), dir)
	}
}
