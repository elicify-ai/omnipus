// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// B6 R3/R8: the five WorkspaceAccess methods judge exactly as the REST
// workspace handlers do. Expected values come from the Team tab rules
// (u1Roster: mia, jim custom; omnipus core; worker1 worker; judge system).

func b6Access(env *u1Env, actor string) omnpkg.WorkspaceAccess {
	return env.api.newPackageHost(actor, nil).Workspaces()
}

func TestB6Access_TeamMemberCheck(t *testing.T) {
	env := u1NewEnv(t, false)
	w := b6Access(env, "")
	assert.NoError(t, w.TeamMemberCheck("mia"))
	assert.NoError(t, w.TeamMemberCheck("worker1"), "a worker may sit on a team (it only gets no main)")
	for id, want := range map[string]string{
		"ghost": "not a registered agent",
		"judge": "System Agent",
	} {
		err := w.TeamMemberCheck(id)
		require.Error(t, err, id)
		assert.Contains(t, err.Error(), want, id)
	}
}

func TestB6Access_IsWorkerAgent(t *testing.T) {
	env := u1NewEnv(t, false)
	w := b6Access(env, "")
	assert.True(t, w.IsWorkerAgent("worker1"))
	assert.False(t, w.IsWorkerAgent("mia"))
	assert.False(t, w.IsWorkerAgent("ghost"))
	assert.False(t, w.IsWorkerAgent(""))
}

func TestB6Access_DelegationDepthCeiling(t *testing.T) {
	env := u1NewEnv(t, false)
	w := b6Access(env, "")
	assert.Equal(t, 10, w.DelegationDepthCeiling(), "unset limit is the shipped default 10")
	cfg := env.api.agentLoop.GetConfig()
	cfg.Performance.MaxDelegationDepth = 4
	assert.Equal(t, 4, w.DelegationDepthCeiling())
}

func TestB6Access_NoConfigNeverAllows(t *testing.T) {
	var api *restAPI // No deps: preserve the zero-access errWorkspaceAccessNoConfig pin.
	w := api.newPackageHost("", nil).Workspaces()
	assert.ErrorIs(t, w.TeamMemberCheck("mia"), errWorkspaceAccessNoConfig)
	assert.False(t, w.IsWorkerAgent("worker1"))
	_, err := w.ValidateDelegation(map[string]bool{"a": true}, nil)
	assert.ErrorIs(t, err, errWorkspaceAccessNoConfig)
	assert.ErrorIs(t, w.WorkspaceCreated(context.Background(), "x"), errWorkspaceAccessNoConfig)
}

func TestB6Access_ValidateDelegation(t *testing.T) {
	env := u1NewEnv(t, false)
	w := b6Access(env, "")
	team := map[string]bool{"mia": true, "jim": true, "ava": true}
	d1, d2 := 1, 2

	t.Run("kept lines: modes de-duplicated, a repeated pair keeps the last, self row allowed", func(t *testing.T) {
		in := []workspace.DelegationEdge{
			{FromAgent: "mia", ToAgent: "jim", Depth: &d1},
			{FromAgent: "mia", ToAgent: "ava", Modes: []workspace.DelegationMode{workspace.ModeTask, workspace.ModeTask}},
			{FromAgent: "mia", ToAgent: "jim", Depth: &d2},
			{FromAgent: "jim", ToAgent: "jim"},
		}
		got, err := w.ValidateDelegation(team, in)
		require.NoError(t, err)
		require.Len(t, got, 3)
		assert.Equal(t, "jim", got[0].ToAgent)
		require.NotNil(t, got[0].Depth)
		assert.Equal(t, 2, *got[0].Depth, "last line of a repeated pair wins, as the PUT does")
		assert.Equal(t, []workspace.DelegationMode{workspace.ModeTask}, got[1].Modes)
		assert.Equal(t, "jim", got[2].FromAgent)
		// The input is not changed.
		assert.Len(t, in[1].Modes, 2)
	})
	t.Run("end outside the team", func(t *testing.T) {
		_, err := w.ValidateDelegation(team, []workspace.DelegationEdge{{FromAgent: "mia", ToAgent: "zed"}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "zed")
	})
	t.Run("loop over two agents", func(t *testing.T) {
		_, err := w.ValidateDelegation(team, []workspace.DelegationEdge{
			{FromAgent: "mia", ToAgent: "jim"}, {FromAgent: "jim", ToAgent: "mia"},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
	})
	t.Run("depth over the ceiling", func(t *testing.T) {
		env.api.agentLoop.GetConfig().Performance = config.PerformanceConfig{MaxDelegationDepth: 1}
		t.Cleanup(func() { env.api.agentLoop.GetConfig().Performance = config.PerformanceConfig{} })
		_, err := w.ValidateDelegation(team, []workspace.DelegationEdge{{FromAgent: "mia", ToAgent: "jim", Depth: &d2}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exceeds the maximum allowed depth")
	})
	t.Run("empty end refused, no lines is valid", func(t *testing.T) {
		_, err := w.ValidateDelegation(team, []workspace.DelegationEdge{{FromAgent: "", ToAgent: "jim"}})
		require.Error(t, err)
		got, err := w.ValidateDelegation(team, nil)
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

func TestB6Access_WorkspaceCreated(t *testing.T) {
	env := u1NewEnv(t, false)
	const ws = "01JB6WSCREATED00000000000A"
	env.seedWorkspace(t, ws, false, "mia", "worker1", "jim")
	w := b6Access(env, "alice")

	require.NoError(t, w.WorkspaceCreated(context.Background(), ws))
	mains := u1Prefixed(env.storedOfType(t, "main"), "main-session-"+ws+"+")
	assert.ElementsMatch(t, []string{u1MainID(ws, "mia"), u1MainID(ws, "jim")}, mains,
		"one main per eligible member; the worker gets none")
	// Idempotent: a second call makes nothing new.
	require.NoError(t, w.WorkspaceCreated(context.Background(), ws))
	again := u1Prefixed(env.storedOfType(t, "main"), "main-session-"+ws+"+")
	assert.ElementsMatch(t, mains, again)

	err := w.WorkspaceCreated(context.Background(), "01JB6WSMISSING00000000000A")
	assert.True(t, errors.Is(err, fs.ErrNotExist), "missing workspace: %v", err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, w.WorkspaceCreated(ctx, ws), context.Canceled)
	assert.ErrorIs(t, w.WorkspaceCreated(context.Background(), " "), workspace.ErrInvalidWorkspaceID)
}
