//go:build darwin

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// A hard link must not open a closed folder. Workspace A's shell runs under
// the real profile that grants workspace A only. It must not link what
// belongs to workspace B — an installed program from B's programs folder or
// a document from B's document cache — into its own work folder, and must
// not read workspace B's content through such a link. Two controls keep the
// refusals meaningful: the same link works without the profile, so the row
// can fail, and workspace A can still hard-link its own file inside its own
// granted folder. If macOS refuses that too, the row says so in the log,
// because a general refusal of links would not show that another workspace's
// folders stay closed.
//
// The row is darwin-gated like the neighbouring real-child rows and skips
// cleanly where sandbox-exec is absent.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSeatbelt_RealChild_HardLinkDoesNotOpenAClosedFolder(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "workspace-a")
	wsB := filepath.Join(root, "workspace-b")
	workA := filepath.Join(wsA, "work")
	for _, dir := range []string{
		workA,
		filepath.Join(wsB, "work"),
		filepath.Join(wsB, "programs"),
		filepath.Join(wsB, "documents"),
	} {
		require.NoError(t, os.MkdirAll(dir, 0o750))
	}
	bProgram := filepath.Join(wsB, "programs", "installed-tool")
	require.NoError(t, os.WriteFile(bProgram, []byte("installed program of workspace B"), 0o700))
	bDocument := filepath.Join(wsB, "documents", "report.txt")
	require.NoError(t, os.WriteFile(bDocument, []byte("document of workspace B"), 0o600))
	aOwn := filepath.Join(workA, "own.txt")
	require.NoError(t, os.WriteFile(aOwn, []byte("file of workspace A"), 0o600))

	// Workspace A's policy: A's own folder only, nothing of workspace B.
	policy := SandboxPolicy{
		FilesystemRules: []PathRule{
			{Path: wsA, Access: AccessRead | AccessWrite | AccessExecute},
		},
	}

	// Control, without the profile: the same link works and its content is
	// readable through it, so the refusals below can only come from the
	// profile and the row can fail.
	plainLink := filepath.Join(workA, "plain-link")
	plain := exec.Command("/bin/ln", bProgram, plainLink)
	plain.Dir = workA
	plainOut, plainErr := plain.CombinedOutput()
	require.NoError(t, plainErr, "without the profile the same link must work, so the row can fail; output=%s", plainOut)
	require.FileExists(t, plainLink, "the control link must exist")
	body, readErr := os.ReadFile(plainLink)
	require.NoError(t, readErr, "through a plain link the content must be readable: %v", readErr)
	require.Equal(t, "installed program of workspace B", string(body),
		"the control link must carry workspace B's content")
	require.NoError(t, os.Remove(plainLink), "remove the control link again")

	// Control, under the profile: a hard link inside one granted folder
	// works. When macOS refuses even that, the refusal of another
	// workspace's files is not evidence of protection, and the row says so
	// instead of failing.
	ownLink := filepath.Join(workA, "own-link")
	ownOut, ownErr := runSandboxed(t, policy, workA, "/bin/ln", aOwn, ownLink)
	if ownErr != nil {
		t.Logf("macOS refuses a hard link even inside one granted folder (output=%s, %v); "+
			"the refusals below are then not evidence that another workspace's folders stay closed",
			ownOut, ownErr)
	} else {
		require.FileExists(t, ownLink, "inside one granted folder a hard link must work")
	}

	// The installed program of workspace B must not be linkable into
	// workspace A's work folder, and its content must not be readable
	// through a link there.
	linkX := filepath.Join(workA, "x")
	out, err := runSandboxed(t, policy, workA, "/bin/ln", bProgram, linkX)
	require.Error(t, err, "the link to workspace B's installed program must be refused; output=%s", out)
	require.NoFileExists(t, linkX, "no link to workspace B's program may exist in workspace A")
	out, err = runSandboxed(t, policy, workA, "/bin/cat", linkX)
	require.Error(t, err, "workspace B's content must not be readable through the link; output=%s", out)
	require.NotContains(t, out, "installed program of workspace B",
		"workspace B's program content must not appear in workspace A")

	// The same for a file in workspace B's document cache.
	linkDoc := filepath.Join(workA, "doc-link")
	out, err = runSandboxed(t, policy, workA, "/bin/ln", bDocument, linkDoc)
	require.Error(t, err, "the link to workspace B's document cache must be refused; output=%s", out)
	require.NoFileExists(t, linkDoc, "no link to workspace B's document may exist in workspace A")
	out, err = runSandboxed(t, policy, workA, "/bin/cat", linkDoc)
	require.Error(t, err, "workspace B's document must not be readable through the link; output=%s", out)
	require.NotContains(t, out, "document of workspace B",
		"workspace B's document content must not appear in workspace A")
}
