//go:build linux

package tools

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// The log is an ordinary file in the served folder. A start with any other
// kind of entry at the log name or a second name for the file must still
// return promptly, start the program, and leave the other file alone. With an
// ordinary file or none, the program output is in the log, appended after
// older content.
func TestPreviewLog_LogIsOrdinaryFileInServedFolder(t *testing.T) {
	t.Run("link_to_existing_file", func(t *testing.T) {
		_, work, agentHome := cacheToolFixture(t)
		target := filepath.Join(previewOtherTempDir(t), "existing.txt")
		const targetContent = "existing file in another temporary folder\n"
		require.NoError(t, os.WriteFile(target, []byte(targetContent), 0o600))
		require.NoError(t, os.Symlink(target, filepath.Join(work, ".dev-server.log")))

		p := startPreviewStartupCall(t, work, agentHome, "log-link-existing", "serve-report", "", previewStartupBody)
		p.assertServed(t, 4*time.Second)
		parent := p.fixture.Ready("parent")
		require.False(t, parent.Exited(), "the program must still run")
		got, err := os.ReadFile(target)
		require.NoError(t, err)
		require.Equal(t, targetContent, string(got), "the other file must be unchanged byte for byte")
		require.NotContains(t, string(got), previewStartupBody)
	})

	t.Run("link_to_missing_file", func(t *testing.T) {
		_, work, agentHome := cacheToolFixture(t)
		target := filepath.Join(previewOtherTempDir(t), "missing.txt")
		require.NoError(t, os.Symlink(target, filepath.Join(work, ".dev-server.log")))

		p := startPreviewStartupCall(t, work, agentHome, "log-link-missing", "serve-report", "", previewStartupBody)
		p.assertServed(t, 4*time.Second)
		parent := p.fixture.Ready("parent")
		require.False(t, parent.Exited(), "the program must still run")
		_, err := os.Lstat(target)
		require.ErrorIs(t, err, os.ErrNotExist, "the link target must still not exist")
	})

	t.Run("named_pipe", func(t *testing.T) {
		_, work, agentHome := cacheToolFixture(t)
		logPath := filepath.Join(work, ".dev-server.log")
		require.NoError(t, unix.Mkfifo(logPath, 0o600))

		p := startPreviewStartupCall(t, work, agentHome, "log-fifo", "serve-report", "", previewStartupBody)
		p.assertServed(t, 4*time.Second)
		parent := p.fixture.Ready("parent")
		require.False(t, parent.Exited(), "the program must still run")
		info, err := os.Lstat(logPath)
		require.NoError(t, err)
		require.NotZero(t, info.Mode()&os.ModeNamedPipe, "the named pipe must stay at the log name")
		fd, err := unix.Open(logPath, unix.O_RDONLY|unix.O_NONBLOCK, 0)
		require.NoError(t, err)
		defer unix.Close(fd)
		buf := make([]byte, len(previewStartupBody)+64)
		n, readErr := unix.Read(fd, buf)
		if readErr != nil {
			require.True(t, errors.Is(readErr, unix.EAGAIN) || errors.Is(readErr, unix.EWOULDBLOCK),
				"read the named pipe: %v", readErr)
		}
		require.Zero(t, n, "the named pipe must not receive the program output")
	})

	t.Run("second_name_for_existing_file", func(t *testing.T) {
		_, work, agentHome := cacheToolFixture(t)
		target := filepath.Join(previewOtherTempDir(t), "second-name.txt")
		const targetContent = "ordinary file with a second name\n"
		require.NoError(t, os.WriteFile(target, []byte(targetContent), 0o600))
		require.NoError(t, os.Link(target, filepath.Join(work, ".dev-server.log")))

		p := startPreviewStartupCall(t, work, agentHome, "log-hard-link", "serve-report", "", previewStartupBody)
		p.assertServed(t, 4*time.Second)
		parent := p.fixture.Ready("parent")
		require.False(t, parent.Exited(), "the program must still run")
		got, err := os.ReadFile(target)
		require.NoError(t, err)
		require.Equal(t, targetContent, string(got), "the file with the second name must be unchanged byte for byte")
		require.NotContains(t, string(got), previewStartupBody)
	})

	t.Run("ordinary_file_appends_output", func(t *testing.T) {
		_, work, agentHome := cacheToolFixture(t)
		logPath := filepath.Join(work, ".dev-server.log")
		const older = "older log line\n"
		require.NoError(t, os.WriteFile(logPath, []byte(older), 0o600))

		p := startPreviewStartupCall(t, work, agentHome, "log-existing", "serve-report", "", previewStartupBody)
		p.assertServed(t, 4*time.Second)
		parent := p.fixture.Ready("parent")
		require.False(t, parent.Exited(), "the program must still run")
		got, err := os.ReadFile(logPath)
		require.NoError(t, err)
		require.Equal(t, older+previewStartupBody, string(got), "the program output must be appended after older content")
	})

	t.Run("no_file_creates_log", func(t *testing.T) {
		_, work, agentHome := cacheToolFixture(t)
		logPath := filepath.Join(work, ".dev-server.log")

		p := startPreviewStartupCall(t, work, agentHome, "log-absent", "serve-report", "", previewStartupBody)
		p.assertServed(t, 4*time.Second)
		parent := p.fixture.Ready("parent")
		require.False(t, parent.Exited(), "the program must still run")
		got, err := os.ReadFile(logPath)
		require.NoError(t, err)
		require.Equal(t, previewStartupBody, string(got), "the created log must hold the program output")
	})
}
