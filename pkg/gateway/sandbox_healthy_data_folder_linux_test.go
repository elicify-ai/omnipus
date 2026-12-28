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
	healthyDataFolderPhase = "OMNIPUS_TEST_HEALTHY_DATA_FOLDER_PHASE"
	healthyFolderWorkData  = "ordinary agent work"
	healthyFolderTestKey   = "synthetic test key"
)

// A folder that contains files deliberately excluded by the child policy is
// still a healthy data folder: the folder check must not turn Enforce off.
func TestSandboxHealthyDataFolderKeepsLandlockAndProtectsKey(t *testing.T) {
	switch phase := os.Getenv(healthyDataFolderPhase); phase {
	case "boot":
		healthyDataFolderBootAndSpawn(t)
	case "probe":
		healthyDataFolderProbe(t)
	case "":
		if sandbox.ProbeLandlockABI() <= 0 {
			t.Skip("Landlock is missing on this kernel")
		}
		home, project, outside := omni2357PrepareFixture(t)
		work := healthyDataFolderWork(home)
		require.NoError(t, os.MkdirAll(work, 0o700))
		for name, text := range map[string]string{
			"master.key": healthyFolderTestKey, "credentials.json": "{}", "config.json": "{}",
		} {
			require.NoError(t, os.WriteFile(filepath.Join(home, name), []byte(text), 0o600), "create synthetic %s fixture", name)
		}
		require.NoError(t, os.WriteFile(filepath.Join(work, "in"), []byte(healthyFolderWorkData), 0o600))

		code, out := omni2357RunChild(t, healthyDataFolderPhase, "boot", omni2357ChildEnvFixture(home, project, outside)...)
		omni2357ParentVerdict(t, code, out)
		data, err := os.ReadFile(filepath.Join(work, "out"))
		require.NoError(t, err, "the restricted child must leave its work-folder result")
		require.Equal(t, healthyFolderWorkData, string(data), "the child must read and write the exact work content")
	default:
		t.Fatalf("unknown healthy data folder test phase %q", phase)
	}
}

func healthyDataFolderWork(home string) string {
	return filepath.Join(home, "workspaces", "example", "work")
}

func healthyDataFolderBootAndSpawn(t *testing.T) {
	t.Helper()
	home, _, _ := omni2357ChildDirsFromEnv()
	key, err := os.ReadFile(filepath.Join(home, "master.key"))
	require.NoError(t, err, "unrestricted control: the same user must be able to read the test key")
	require.Equal(t, healthyFolderTestKey, string(key))
	backend, ok := sandbox.NewLinuxBackend()
	require.True(t, ok, "the parent detected Landlock but the boot process could not select it")

	logs := folderCheckCaptureLogs(t)
	result, err := applySandbox(folderCheckOptions(home, sandbox.ModeEnforce, backend))
	require.NoError(t, err, "boot must succeed with a healthy data folder containing the secret files")
	require.NotNil(t, result)
	want := fmt.Sprintf("landlock-v%d", backend.ABIVersion())
	require.Equal(t, want, result.BackendName, "a healthy data folder must not fall back, even with secret files; boot logs:\n%s", logs.String())
	require.Same(t, backend, result.Backend, "boot must retain the real Linux backend")
	require.Equal(t, sandbox.ModeEnforce, result.Mode)
	require.True(t, result.ApplyState.LandlockEnforced, "boot must report actual Landlock enforcement")
	health := folderCheckHealth(t, result)
	require.Equal(t, want, health["backend"])
	require.Equal(t, true, health["applied"], "/health must report applied protection")
	require.Equal(t, true, health["landlock_enforced"], "/health must report Landlock enforcement")
	for _, record := range folderCheckLogRecords(t, logs) {
		require.NotEqual(t, folderRefusedReason, record["reason"], "the boot log must not report a healthy folder as refused")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSandboxHealthyDataFolderKeepsLandlockAndProtectsKey$", "-test.v")
	cmd.Env = append(os.Environ(), healthyDataFolderPhase+"=probe")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	require.NoError(t, sandbox.StartLocked(cmd), "spawn with the registered Linux child policy")
	require.NoError(t, cmd.Wait(), "enforced child's work and key checks:\n%s", out.String())
	require.Contains(t, out.String(), "child used the work folder and was denied the synthetic key")
}

func healthyDataFolderProbe(t *testing.T) {
	t.Helper()
	home, _, _ := omni2357ChildDirsFromEnv()
	work := healthyDataFolderWork(home)
	data, err := os.ReadFile(filepath.Join(work, "in"))
	require.NoError(t, err, "enforced child must read the work folder")
	require.Equal(t, healthyFolderWorkData, string(data))
	require.NoError(t, os.WriteFile(filepath.Join(work, "out"), data, 0o600), "enforced child must write to the work folder")
	_, err = os.ReadFile(filepath.Join(home, "master.key"))
	require.ErrorIs(t, err, os.ErrPermission, "enforced child must not be able to read the same-user key fixture")
	t.Log("child used the work folder and was denied the synthetic key")
}
