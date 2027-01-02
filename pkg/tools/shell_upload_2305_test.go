//go:build linux || darwin

package tools

// Sending a file with scp or rsync from a folder outside the workspace.
//
// An upload reads its source, so it counts as reading and is not refused as a
// write. In the default setup the shell's path check refuses it all the same:
// that check lets only its listed reading commands name a folder that isn't
// connected, and scp and rsync are not on the list. This is deliberate
// behaviour of this change: under Auto nothing is asked for such an upload, and
// connecting the folder once is the way to send the file. With the limit
// switched off the upload is let through.
//
// The two checks every command passes before it starts are called directly, so
// nothing is started and no host is contacted.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

var uploadCommands2305 = []struct {
	head string
	cmd  func(source string) string
}{
	{"scp", func(source string) string { return "scp " + source + " user@host:file" }},
	{"rsync", func(source string) string { return "rsync -av " + source + " user@host:file" }},
}

func uploadSource2305(t *testing.T) (folder, file string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	folder = filepath.Join(base, "upload-source")
	require.NoError(t, os.Mkdir(folder, 0o700))
	file = filepath.Join(folder, "report.txt")
	require.NoError(t, os.WriteFile(file, []byte("made-up report"), 0o600))
	return folder, file
}

// requireUploadLetThrough2305 passes a command through both checks that stand
// between the call and the start of the program.
func requireUploadLetThrough2305(t *testing.T, w *cdelWorld, cmd string) {
	t.Helper()
	perm, result := w.tool.enforceShellPermissionMode(withShellRunCWD(w.ctx, w.work), cmd)
	require.Nil(t, result, "the upload must be let through: %q", cmd)
	require.NotNil(t, perm)
	msg, _ := w.tool.guardCommandClassified(w.ctx, cmd, w.work, perm.grants())
	require.Empty(t, msg, "the check right before the start must let it through: %q", cmd)
	assert.Zero(t, w.requester.callCount(), "an upload leaves no card")
	for _, grant := range perm.pathGrants {
		assert.Zero(t, grant.Access&fspolicy.PathGrantAccessWrite, "no write access outside: %q", grant.Path)
	}
	assert.Empty(t, w.tool.approvalGrants.AllPathGrants(), "nothing may be stored")
}

func requireUploadCountsAsReading2305(t *testing.T, cmd, source string) {
	t.Helper()
	ops, readable := ClassifyPathOperations(cmd)
	require.True(t, readable)
	assert.Equal(t, []PathOperation{{Path: source, Access: fspolicy.PathGrantAccessRead}}, ops,
		"an upload counts as reading: %q", cmd)
}

func TestShellUpload_DefaultSetupRefusesUntilTheFolderIsConnected(t *testing.T) {
	for _, upload := range uploadCommands2305 {
		t.Run(upload.head, func(t *testing.T) {
			w := cdelNewWorld(t, true, cdelOptions{mountName: cdelNamePlain})
			folder, source := uploadSource2305(t)
			cmd := upload.cmd(source)
			requireUploadCountsAsReading2305(t, cmd, source)

			perm, result := w.tool.enforceShellPermissionMode(withShellRunCWD(w.ctx, w.work), cmd)
			require.Nil(t, perm, "a refused upload gets no file or internet access")
			require.NotNil(t, result, "not connected: the upload is refused")
			assert.True(t, result.IsError)
			assert.Nil(t, result.ExitCode, "nothing starts")
			assert.Equal(t, d7OutsidePathRefusalText(source, w.work, upload.head), result.ForLLM)
			assert.Zero(t, w.requester.callCount(), "no card")
			assert.Empty(t, w.tool.approvalGrants.AllPathGrants(), "nothing may be stored")

			connected := NewRequestMountTool(w.home).Execute(w.ctx, map[string]any{
				"host_path": folder, "reason": "send the made-up report",
			})
			require.False(t, connected.IsError, "setup: connecting the folder: %s", connected.ForLLM)

			requireUploadLetThrough2305(t, w, cmd)
		})
	}
}

func TestShellUpload_RunsWithTheWorkspaceLimitOff(t *testing.T) {
	for _, upload := range uploadCommands2305 {
		t.Run(upload.head, func(t *testing.T) {
			w := cdelNewWorld(t, true, cdelOptions{mountName: cdelNamePlain})
			unlimited, err := NewExecTool(w.work, false)
			require.NoError(t, err)
			unlimited.shellMode = w.tool.shellMode
			unlimited.approvalRequester = w.requester
			unlimited.approvalGrants = w.tool.approvalGrants
			w.tool = unlimited
			_, source := uploadSource2305(t)
			cmd := upload.cmd(source)

			requireUploadCountsAsReading2305(t, cmd, source)
			requireUploadLetThrough2305(t, w, cmd)
		})
	}
}
