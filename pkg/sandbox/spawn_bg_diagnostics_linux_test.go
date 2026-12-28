//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestPreviewDiagnosticReader_KeepsOriginalFileAndCurrentBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "diagnostic.txt")
	other := filepath.Join(t.TempDir(), "marker.txt")
	const previous = "previous invocation\n"
	const marker = "unrelated fixture marker"
	const current = "current invocation only"
	require.NoError(t, os.WriteFile(path, []byte(previous), 0o600))
	require.NoError(t, os.WriteFile(other, []byte(marker), 0o600))
	file, err := os.OpenFile(path, os.O_APPEND|os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	info, err := file.Stat()
	require.NoError(t, err)
	reader := &BackgroundLog{f: file, from: info.Size()}
	require.NotNil(t, reader, "the ordinary diagnostic file handle must be readable")
	t.Cleanup(reader.Close)

	require.NoError(t, os.Rename(path, filepath.Join(dir, "original.txt")))
	require.NoError(t, os.Symlink(other, path))
	resolved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, marker, string(resolved), "fixture path no longer names the original file")
	_, err = file.WriteString(current)
	require.NoError(t, err)

	out, ok := reader.Tail(2000)
	require.True(t, ok, "the original diagnostic is still readable")
	require.Equal(t, current, string(out), "diagnostic must exclude both earlier bytes and the unrelated fixture marker")
}

func TestPreviewDiagnosticReader_RejectsPipeWithoutWaitingForData(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, unix.Mkfifo(filepath.Join(dir, backgroundLogName), 0o600))
	res := startPreviewSpawnWithTimeout(t, []string{"sh", "-c", "true"}, dir, dir, 2*time.Second)
	require.NoError(t, res.err, "the program must still start when the log name is a pipe")
	require.Nil(t, res.log, "a pipe must not be reported as a readable diagnostic file")
	finishPreviewSpawn(t, res.cmd, 2*time.Second)
}
