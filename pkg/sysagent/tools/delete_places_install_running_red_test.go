// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// Row: with an installation still running into a workspace's or an agent's
// own folder, the delete answers must still name the installed programs or
// document cache that could not be removed AND say that an installation is
// still running — for the workspace ("for this workspace") and for the agent
// ("for this agent") — and carry no server path. On the state before the
// change the running-installation wording does not exist and the removal
// takes the folders away silently, so both rows fail on their wording
// assertions. The running installation is held the same way the product
// holds one: the installation is begun and never aborted before the delete.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceDeleteNamesARunningInstall(t *testing.T) {
	deps, home := newTestDepsWithHomeAndAgents(t)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: "alpha", Name: "alpha", Status: "active"}))
	_, err := workspace.EnsureWorkDir(home, "alpha")
	require.NoError(t, err)
	work := filepath.Join(home, "workspaces", "alpha", "work")
	target, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeWorkspace)
	require.NoError(t, err, "the installation into the work folder must start")
	t.Cleanup(func() { _ = target.Abort() })

	res := systools.NewWorkspaceDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id": "alpha", "revision": currentWorkspaceRevision(t, home, "alpha"), "confirm": true,
	})
	assert.Contains(t, res.ForLLM, "installed programs or document cache",
		"the answer must name the data that could not be removed")
	assert.Contains(t, res.ForLLM, "an installation is still running for this workspace",
		"the answer must say that an installation is still running for this workspace")
	assert.NotContains(t, res.ForLLM, filepath.ToSlash(home),
		"the answer carries no server path")
}

func TestAgentDeleteNamesARunningInstall(t *testing.T) {
	deps, home, revision := wu21DeleteFixture(t)
	agentDir := filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentDir, 0o750), "the agent's own folder must exist")
	target, err := environmentsetup.BeginInstall(home, agentDir, environmentsetup.ScopeWorkspace)
	require.NoError(t, err, "the installation into the agent's own folder must start")
	t.Cleanup(func() { _ = target.Abort() })

	out := systools.RunAgentDeleteCascade(home, "self", revision, deps.DeleteSessionStore(), nil)
	assert.True(t, out.CleanupFailed,
		"a delete whose removal is refused by a running installation must surface as cleanup failure")
	warnings := strings.Join(out.Warnings, "\n")
	assert.Contains(t, warnings, "installed programs or document cache",
		"the warning must name the data that could not be removed")
	assert.Contains(t, warnings, "an installation is still running for this agent",
		"the warning must say that an installation is still running for this agent")
	assert.NotContains(t, warnings, filepath.ToSlash(home),
		"the answer carries no server path")
}
