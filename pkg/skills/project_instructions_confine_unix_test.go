//go:build unix

package skills

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectInstructions_RejectOutsideSymlink(t *testing.T) {
	root := resolvedMountDir(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	require.NoError(t, os.WriteFile(outside, []byte("outside instructions"), 0o600))
	target, err := filepath.Rel(root, outside)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(target, filepath.Join(root, "CLAUDE.md")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("fallback instructions"), 0o600))

	content, name, ok := SelectProjectInstructionFile(root, t.TempDir())
	assert.True(t, ok)
	assert.Equal(t, "AGENTS.md", name)
	assert.Equal(t, "fallback instructions", content)
	composed, truncated := ComposeProjectInstructions([]ProjectInstructionMount{{Name: "m", Root: root}}, t.TempDir())
	assert.Equal(t, "### m\n\nfallback instructions", composed)
	assert.False(t, truncated)
}

func TestProjectInstructions_BoundedRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefix string
	}{
		{"text", strings.Repeat("a", MaxInstructionsBytes+1)},
		{"trailing newlines", "first" + strings.Repeat("\n", MaxInstructionsBytes+1-len("first"))},
		{"only newlines", strings.Repeat("\n", MaxInstructionsBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := resolvedMountDir(t)
			body := tc.prefix + strings.Repeat("more text", MaxInstructionsBytes)
			require.NoError(t, os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte(body), 0o600))

			content, _, ok := SelectProjectInstructionFile(root, t.TempDir())
			require.True(t, ok)
			assert.LessOrEqual(t, len(content), MaxInstructionsBytes+1)
			composed, truncated := ComposeProjectInstructions([]ProjectInstructionMount{{Name: "m", Root: root}}, t.TempDir())
			assert.True(t, truncated)
			assert.Contains(t, composed, "project instructions truncated")
			assert.LessOrEqual(t, len(composed), MaxInstructionsBytes)
		})
	}
}

func TestProjectInstructions_RejectFIFO(t *testing.T) {
	root := resolvedMountDir(t)
	path := filepath.Join(root, "CLAUDE.md")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	done := make(chan bool, 1)
	go func() {
		_, _, ok := SelectProjectInstructionFile(root, t.TempDir())
		done <- ok
	}()

	select {
	case ok := <-done:
		assert.False(t, ok)
	case <-time.After(time.Second):
		// Release a blocking open and send EOF before failing the test.
		writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		<-done
		t.Fatal("SelectProjectInstructionFile blocked on a FIFO without a writer")
	}
}

func TestProjectInstructions_AllowInternalSymlink(t *testing.T) {
	root := resolvedMountDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("instructions"), 0o600))
	require.NoError(t, os.Symlink("AGENTS.md", filepath.Join(root, "CLAUDE.md")))

	content, name, ok := SelectProjectInstructionFile(root, t.TempDir())
	require.True(t, ok)
	assert.Equal(t, "CLAUDE.md", name)
	assert.Equal(t, "instructions", content)
}
