//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The user's symptom, driven through the real bash tool: when the data folder
// sits under a restricted prefix (a root install — the stand-in here is a temp
// prefix appended to sandbox.SystemRestrictedPaths), a shell command in the
// turn's own working folder used to be refused wholesale with a sandbox policy
// error.
//
// Two runs, identical but for one wiring fact:
//   - with the managed document runtime wired (production wires it for every
//     agent, with its prefix inside the data folder): the command must run and
//     write its file;
//   - without any runtime layer inside the data folder: the command runs too —
//     which is exactly the setup that does NOT show the symptom, and the
//     evidence for where the refusal comes from.
//
// The restricted-prefix mutation is package state: no t.Parallel here.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

func restrictedDataHomeFixture(t *testing.T) (home, agentHome string, ctx context.Context) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	prefix := filepath.Join(base, "restricted-prefix")
	require.NoError(t, os.Mkdir(prefix, 0o700))
	old := sandbox.SystemRestrictedPaths
	sandbox.SystemRestrictedPaths = append(append([]string(nil), old...), prefix)
	t.Cleanup(func() { sandbox.SystemRestrictedPaths = old })

	home = filepath.Join(prefix, "data")
	agentHome = filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	t.Setenv(config.EnvHome, home)

	agent := config.AgentConfig{ID: "self", Tools: &config.AgentToolsCfg{}}
	require.NoError(t, agentstore.New(home).Create(agent.ID, &agent))
	cfg := config.DefaultConfig()
	cfg.Agents.List = []config.AgentConfig{agent}
	require.NoError(t, cfgfile.Save(filepath.Join(home, "config.json"), cfg))

	ctx = WithTranscriptSessionID(WithAgentID(context.Background(), agent.ID), "restricted-workdir-session")
	return home, agentHome, ctx
}

func registerRestrictedTurnBase(t *testing.T, home string) {
	t.Helper()
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
}

const restrictedWorkdirCommand = "printf 'TURN-WRITE-OK' > sub/turn-write.txt"

func runBashInRestrictedWorkDir(t *testing.T, wireDocumentRuntime bool) (*ToolResult, string) {
	t.Helper()
	home, agentHome, ctx := restrictedDataHomeFixture(t)
	registerRestrictedTurnBase(t, home)
	// The command writes into this pre-created subfolder of the agent's own
	// folder; a NEW file at the top of the agent folder is a different,
	// separately tracked demand and stays out of scope here.
	require.NoError(t, os.Mkdir(filepath.Join(agentHome, "sub"), 0o700))

	tool, err := NewExecToolWithDeps(agentHome, true, nil, ExecToolDeps{})
	require.NoError(t, err)
	if wireDocumentRuntime {
		layout, layoutErr := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "shared")
		require.NoError(t, layoutErr)
		tool.SetDocumentRuntime(layout)
	}

	res := tool.ExecuteAsync(ctx, map[string]any{"command": restrictedWorkdirCommand, "timeout_seconds": float64(20)}, nil)
	require.NotNil(t, res)
	return res, agentHome
}

// With the document runtime wired (its prefix lies inside the data folder),
// a shell command in the turn's own working folder must run and write its
// file. Fails before the fix: the tool refuses the command outright with a
// sandbox policy error, so the agent cannot run ANY shell command.
func TestBashToolWorkDirUnderRestrictedDataFolderRunsCommand(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	res, agentHome := runBashInRestrictedWorkDir(t, true)

	require.False(t, res.IsError, "bash tool refused the command in its own working folder: %s", res.ForLLM)
	written, err := os.ReadFile(filepath.Join(agentHome, "sub", "turn-write.txt"))
	require.NoError(t, err, "command output file missing after the run")
	require.Equal(t, "TURN-WRITE-OK", string(written))
}

// The same turn WITHOUT any runtime layer inside the data folder: the command
// runs. This is the control that locates the refusal — the data folder's own
// write rule satisfies the tool's writability check, and only a runtime layer
// overlapping that rule (production wires one for every agent) takes the write
// bit away and produces the symptom.
func TestBashToolWorkDirWithoutRuntimeLayerRunsCommand(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	res, agentHome := runBashInRestrictedWorkDir(t, false)

	require.False(t, res.IsError, "bash tool refused the command although no runtime layer lies "+
		"inside the data folder: %s", res.ForLLM)
	written, err := os.ReadFile(filepath.Join(agentHome, "sub", "turn-write.txt"))
	require.NoError(t, err, "command output file missing after the run")
	require.Equal(t, "TURN-WRITE-OK", string(written))
}
