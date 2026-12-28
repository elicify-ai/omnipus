//go:build linux

package gateway

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

const (
	folderCheckChildPhase = "OMNIPUS_TEST_FOLDER_CHECK_CHILD_PHASE"
	folderCheckChildMode  = "OMNIPUS_TEST_FOLDER_CHECK_CHILD_EXPECTED"
)

// Only the folder verdict is injected. If gateway boot accidentally calls
// ApplyWithMode before falling back, this is a real Linux backend which will
// register itself and confine the later child.
type folderCheckRefusingRealBackend struct{ *sandbox.LinuxBackend }

func (*folderCheckRefusingRealBackend) CheckFolderUsable(string) error {
	return fmt.Errorf("fixture data folder unusable under the kernel policy: %w", sandbox.ErrLandlockFolderRefused)
}

func TestSandboxFolderCheckChildrenMatchEffectiveBackend(t *testing.T) {
	switch phase := os.Getenv(folderCheckChildPhase); phase {
	case "boot":
		folderCheckBootAndStartChild(t)
	case "probe":
		folderCheckRunChildProbe(t)
	default:
		if sandbox.ProbeLandlockABI() <= 0 {
			t.Skip("Landlock is missing on this kernel")
		}
		for _, mode := range []string{"fallback", "enforce"} {
			t.Run(mode, func(st *testing.T) {
				home, project, outside := omni2357PrepareFixture(st)
				work := filepath.Join(home, "workspaces", "example", "work")
				require.NoError(st, os.MkdirAll(work, 0o700))
				require.NoError(st, os.WriteFile(filepath.Join(work, "in"), []byte("fixture data"), 0o600))
				outsideFile := filepath.Join(outside, "fixture")
				require.NoError(st, os.WriteFile(outsideFile, []byte("before"), 0o600), "unrestricted control: outside fixture is writable")

				env := append(omni2357ChildEnvFixture(home, project, outside), folderCheckChildMode+"="+mode)
				code, out := omni2357RunChild(t, folderCheckChildPhase, "boot", env...)
				omni2357ParentVerdict(st, code, out)

				data, err := os.ReadFile(filepath.Join(work, "out"))
				require.NoError(st, err, "child must leave a data-folder write witness")
				require.Equal(st, "fixture data", string(data), "child read and wrote the expected data-folder bytes")
				data, err = os.ReadFile(outsideFile)
				require.NoError(st, err)
				want := "before"
				if mode == "fallback" {
					want = "child write"
				}
				require.Equal(st, want, string(data), "the outside file must change only after fallback")
			})
		}
	}
}

func folderCheckBootAndStartChild(t *testing.T) {
	t.Helper()
	home, _, _ := omni2357ChildDirsFromEnv()
	linux, ok := sandbox.NewLinuxBackend()
	require.True(t, ok, "parent detected Landlock but startup process could not select it")
	var backend sandbox.SandboxBackend = linux
	fallback := os.Getenv(folderCheckChildMode) == "fallback"
	if fallback {
		backend = &folderCheckRefusingRealBackend{linux}
	}
	result, err := applySandbox(folderCheckOptions(home, sandbox.ModeEnforce, backend))
	require.NoError(t, err, "boot must complete")
	require.NotNil(t, result)
	// Use the actual registered child spawn path, not exec.Cmd.Start. A
	// backend left registered by a late fallback is reapplied at this edge.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSandboxFolderCheckChildrenMatchEffectiveBackend$", "-test.v")
	cmd.Env = append(os.Environ(), folderCheckChildPhase+"=probe")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	require.NoError(t, sandbox.StartLocked(cmd), "start the child with the effective boot policy")
	require.NoError(t, cmd.Wait(), "child access must match boot outcome:\n%s", out.String())
	require.Contains(t, out.String(), "child access verified", "the child probe must actually run")

	if fallback {
		require.Equal(t, "fallback", result.BackendName)
		require.Nil(t, sandbox.CurrentLinuxBackend(), "fallback left a Linux backend registered for children")
		require.False(t, sandbox.TurnPolicyBaseInstalled())
	} else {
		require.Equal(t, fmt.Sprintf("landlock-v%d", linux.ABIVersion()), result.BackendName)
		require.True(t, result.ApplyState.LandlockEnforced)
		require.Same(t, linux, sandbox.CurrentLinuxBackend())
	}
}

func folderCheckRunChildProbe(t *testing.T) {
	t.Helper()
	home, _, outside := omni2357ChildDirsFromEnv()
	work := filepath.Join(home, "workspaces", "example", "work")
	data, err := os.ReadFile(filepath.Join(work, "in"))
	require.NoError(t, err, "child must be able to read its file in the data folder")
	require.Equal(t, "fixture data", string(data))
	require.NoError(t, os.WriteFile(filepath.Join(work, "out"), data, 0o600), "child must be able to write in the data folder")

	err = os.WriteFile(filepath.Join(outside, "fixture"), []byte("child write"), 0o600)
	if os.Getenv(folderCheckChildMode) == "fallback" {
		require.NoError(t, err, "test-only outside file denied after fallback: the child still received kernel restrictions")
	} else {
		require.ErrorIs(t, err, os.ErrPermission, "enforcing child must not be able to write outside its policy")
	}
	t.Log("child access verified")
}
