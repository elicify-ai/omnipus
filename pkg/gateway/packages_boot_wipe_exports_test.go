package gateway

// packages_boot_wipe_exports_test.go — start-up removal of export and
// review run folders (epic #1094 large files DLJ-2, LJ-11): "Every
// .exports/ sub-folder is deleted at gateway start". Driven through the real
// start-up (b2Boot: credential store, config, recovery, roster), not a
// direct call.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestBootWipesExportRuns(t *testing.T) {
	t.Run("DLJ-2 a stale export run folder is gone after start-up and staging is untouched", func(t *testing.T) {
		home := b2BootHome(t, nil)
		stale := filepath.Join(omnpkg.ExportsDir(home), "11111111-1111-4111-8111-111111111111")
		require.NoError(t, os.MkdirAll(filepath.Join(stale, omnpkg.ExportPrivateDir), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(stale, omnpkg.ExportPartName), []byte("half a bundle"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(stale, omnpkg.ExportPrivateDir, "capture-1"), []byte("captured"), 0o600))
		// A neighbour that is not an export run: the staging folder.
		keep := filepath.Join(home, "backups", ".staging", "keep.txt")
		require.NoError(t, os.MkdirAll(filepath.Dir(keep), 0o700))
		require.NoError(t, os.WriteFile(keep, []byte("not an export"), 0o600))

		b2Boot(t, home)

		ents, err := os.ReadDir(omnpkg.ExportsDir(home))
		require.NoError(t, err)
		require.Empty(t, ents, "every .exports sub-folder is deleted at start-up")
		got, err := os.ReadFile(keep)
		require.NoError(t, err, "the staging folder is not touched")
		require.Equal(t, "not an export", string(got))
	})

	t.Run("DLJ-2 a wipe that fails is logged at error level and does not stop start-up", func(t *testing.T) {
		home := b2BootHome(t, nil)
		// backups/.exports is a file, not a folder: the wipe cannot list it.
		require.NoError(t, os.MkdirAll(filepath.Join(home, "backups"), 0o700))
		require.NoError(t, os.WriteFile(omnpkg.ExportsDir(home), []byte("not a folder"), 0o600))

		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		rc := b2Boot(t, home) // fails the test if start-up stopped
		require.NotNil(t, rc)

		var found map[string]any
		for _, line := range strings.Split(logs.String(), "\n") {
			if !strings.Contains(line, "export run folders") {
				continue
			}
			require.NoError(t, json.Unmarshal([]byte(line), &found), "log line %q", line)
			break
		}
		require.NotNil(t, found, "the failed wipe is logged; logs=%s", logs.String())
		require.Equal(t, "ERROR", found["level"])
		require.Contains(t, found["error"], ".exports", "the log names what could not be removed")
	})
}
