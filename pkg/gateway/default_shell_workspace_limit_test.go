// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultShellWorkspaceLimitRefusesOutsideWrite(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	api, live := newStartupRestartAPI(t, map[string]any{})
	require.Nil(t, live.Sandbox.WorkspacePathGuard, "the operator has not saved a workspace limit")
	require.True(t, live.Agents.Defaults.RestrictToWorkspace, "the default running limit must be on")

	workspace := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("unchanged"), 0o600))
	// Use the original loaded value used by the running tool, not the separate
	// snapshot used to describe that value in the restart notice.
	shell, err := tools.NewExecToolWithConfig(workspace, live.Agents.Defaults.RestrictToWorkspace, live)
	require.NoError(t, err)

	control := shell.Execute(context.Background(), map[string]any{"command": "echo inside-command-ran"})
	require.NotNil(t, control)
	require.False(t, control.IsError, "the real shell must execute an ordinary inside command: %s", control.ForLLM)
	require.NotNil(t, control.ExitCode, "the control must have a real child-process exit code")
	require.Equal(t, 0, *control.ExitCode)
	require.Equal(t, "inside-command-ran", strings.TrimSpace(control.ForLLM))

	result := shell.Execute(context.Background(), map[string]any{
		"command": fmt.Sprintf("echo changed > %q", filepath.ToSlash(outside)),
	})
	require.NotNil(t, result)
	assert.True(t, result.IsError, "the default workspace limit must refuse an outside write")
	assert.Contains(t, result.ForLLM, "Command blocked by safety guard (path outside working dir)",
		"a workspace-guard refusal, not an unrelated process or fixture failure, proves this limit works")
	assert.Contains(t, result.ForLLM, "Rule: bash workspace path guard (RestrictToWorkspace)")
	assert.Nil(t, result.ExitCode, "a guard refusal must happen before the command starts")
	stored, err := os.ReadFile(outside)
	require.NoError(t, err)
	assert.Equal(t, "unchanged", string(stored), "the refused command must not modify the outside file")
	t.Logf("running workspace limit=%t; pending-restart response=%+v", live.Agents.Defaults.RestrictToWorkspace, startupRestartEntries(t, api))
}
