//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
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
	reader := openBackgroundLog(file)
	require.NotNil(t, reader, "fixture's ordinary diagnostic file must be readable")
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
	pipe, peer, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pipe.Close(); _ = peer.Close() })

	type outcome struct {
		out []byte
		ok  bool
	}
	done := make(chan outcome, 1)
	go func() {
		reader := openBackgroundLog(pipe)
		defer reader.Close()
		out, ok := reader.Tail(2000)
		done <- outcome{out, ok}
	}()
	// Keep the peer open and silent: EOF cannot make a blocking read pass.
	select {
	case got := <-done:
		require.False(t, got.ok, "a pipe must not be reported as a readable diagnostic file")
		require.Empty(t, got.out, "an unavailable diagnostic has no content")
	case <-time.After(time.Second):
		t.Fatal("diagnostic readback waited for a non-regular file")
	}
}
