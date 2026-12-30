//go:build linux

package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

// previewOtherTempDir creates a second temporary folder on the same filesystem
// as the workspace fixture, for links and second names.
func previewOtherTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/var/tmp", "preview-log-other-")
	require.NoError(t, err)
	return dir
}

func TestPreviewStartup_ReplacedLogNameDoesNotEnterResult(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	const current = "current start output"
	const marker = "marker in another temporary folder"
	p := startPreviewStartupCall(t, work, agentHome, "replaced-log", "exit3", "exit", current)
	parent := p.fixture.Ready("parent")
	logPath := filepath.Join(work, ".dev-server.log")
	ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool {
		_, err := os.Lstat(logPath)
		return err == nil
	}), "the log must exist before its name is replaced")

	markerPath := filepath.Join(t.TempDir(), "marker.txt")
	require.NoError(t, os.WriteFile(markerPath, []byte(marker), 0o600))
	require.NoError(t, os.Rename(logPath, filepath.Join(work, "log-before-swap")))
	require.NoError(t, os.Symlink(markerPath, logPath))
	resolved, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Equal(t, marker, string(resolved), "the log name must now reach the marker file")

	p.fixture.Release("exit")
	result := p.await(t, 3*time.Second)
	require.True(t, result.IsError, "the command ended before binding")
	require.Equal(t, previewEarlyExitMessage(p.port, current), result.ForLLM)
	require.NotContains(t, result.ForLLM, marker)
	require.True(t, parent.Exited(), "the program must have ended when its output is reported")
}

func TestPreviewStartup_MissingLogDoesNotSuggestRemovingAFile(t *testing.T) {
	// No log was opened (for instance, the folder could not be opened).
	// The absence of captured output says nothing about the pathname's type.
	text, output := devLogSince(nil)
	require.Empty(t, output)
	require.Contains(t, text, "output could not be read back")
	require.NotContains(t, strings.ToLower(text), "remove")
}

func TestPreviewStartup_UnreadableLogSaysSo(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	const hidden = "output written where readback cannot read it"
	other := previewOtherTempDir(t)
	target := filepath.Join(other, "existing.txt")
	require.NoError(t, os.WriteFile(target, []byte("existing contents\n"), 0o600))
	require.NoError(t, os.Link(target, filepath.Join(work, ".dev-server.log")))

	p := startPreviewStartupCall(t, work, agentHome, "unreadable-log", "exit3", "", hidden)
	result := p.await(t, 3*time.Second)
	require.True(t, result.IsError, "the command ended before binding")
	require.Contains(t, result.ForLLM, "exit code 3")
	require.Contains(t, result.ForLLM, "output could not be read back")
	require.Contains(t, result.ForLLM, ".dev-server.log")
	require.NotContains(t, result.ForLLM, "It wrote no output")
	require.NotContains(t, strings.ToLower(result.ForLLM), "remove", "the hardlink is an ordinary file")
	require.NotContains(t, result.ForLLM, hidden)
	require.NoError(t, previewprocess.BindError(p.port), "port must be free after the early exit")
}

func TestPreviewStartup_DiscardedOutputWithHolderReportsEndPromptly(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	_, work, agentHome := cacheToolFixture(t)
	require.NoError(t, os.Mkdir(filepath.Join(work, ".dev-server.log"), 0o700))

	const holderOutput = "holder keeps the output open"
	p := startPreviewStartupCall(t, work, agentHome, "holder-exit", "exit-holder", "", holderOutput)
	parent := p.fixture.Ready("parent")
	holder := p.fixture.Ready("child")
	pgid, err := unix.Getpgid(holder.PID)
	require.NoError(t, err, "read output holder's process group")
	require.Equal(t, parent.PID, pgid, "the output holder must inherit the preview group")
	require.False(t, holder.Exited(), "the holder must be live before the parent exits")
	p.fixture.Release("exit")

	result := p.await(t, 3*time.Second)
	require.True(t, holder.Exited(), "the output holder must be gone when startup failure is reported")
	require.True(t, result.IsError, "the command ended before binding")
	require.Contains(t, result.ForLLM,
		fmt.Sprintf("the dev server command ended before port %d answered (exit code 3).", p.port),
		"the start must report the command end, not the time limit")
	require.Contains(t, result.ForLLM, "output could not be read back")
	require.Contains(t, result.ForLLM, "Remove .dev-server.log", "the log name really is a directory")
	require.NotContains(t, result.ForLLM, "did not answer within")
	require.NotContains(t, result.ForLLM, "still running")
	require.NoError(t, previewprocess.BindError(p.port), "port must be free after the command ended")
}
