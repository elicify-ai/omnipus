//go:build unix

package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

func checkTextRead(t *testing.T, path, outside, content string, limit int, kind string, check func() bool) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	switch kind {
	case "ordinary":
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	case "directory":
		dir := filepath.Dir(path)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		require.NoError(t, os.Rename(dir, outside))
		require.NoError(t, os.Symlink(outside, dir))
	case "link":
		require.NoError(t, os.WriteFile(outside, []byte(content), 0o600))
		require.NoError(t, os.Symlink(outside, path))
	case "oversized":
		content += strings.Repeat("a", limit+1-len(content))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	case "fifo":
		require.NoError(t, unix.Mkfifo(path, 0o600))
	}
	done := make(chan bool, 1)
	go func() { done <- check() }()
	select {
	case ok := <-done:
		require.True(t, ok)
	case <-time.After(2 * time.Second):
		t.Fatal("read blocked")
	}
}

func TestTextReadInstructions(t *testing.T) {
	for _, kind := range []string{"ordinary", "link", "directory", "oversized", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			path := instructionsPath(home, "garden")
			checkTextRead(t, path, filepath.Join(home, "outside"), "blue", maxInstructionsBytes, kind, func() bool {
				view, err := ReadInstructions(home, "garden")
				exact, exactErr := ReadInstructionsForManagement(home, "garden")
				switch kind {
				case "ordinary", "directory":
					return err == nil && exactErr == nil && view == "blue" && exact == view
				case "oversized":
					return err == nil && strings.HasPrefix(view, "blue") && strings.Contains(view, "truncated") && errors.Is(exactErr, ErrInstructionsTooLarge) && exact == ""
				default:
					return err == nil && errors.Is(exactErr, fspolicy.ErrRefused) && view == "" && exact == ""
				}
			})
		})
	}
}

func TestInstructionRead(t *testing.T) {
	home := t.TempDir()
	path := instructionsPath(home, "garden")
	require.NoError(t, os.MkdirAll(path, 0o700))
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	view, err := ReadInstructions(home, "garden")
	logger.DisableFileLogging()
	log, logErr := os.ReadFile(logPath)
	require.NoError(t, logErr)
	require.Equal(t, 1, strings.Count(string(log), path))
	require.Contains(t, string(log), "not a regular file")
	require.NoError(t, err)
	require.Empty(t, view)
}
