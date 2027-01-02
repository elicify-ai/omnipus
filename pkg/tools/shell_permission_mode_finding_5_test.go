// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An outside write is refused before the start with no card and nothing
// stored; a second call is refused the same way.
func TestEnforceShellPermissionMode_AllowOnceDoesNotPersistPathGrant(t *testing.T) {
	tool, ctx, requester, _ := permTestFixture(t, ShellModeAuto, true)
	requester.recordGrant = false // "Allow once", not "Allow"

	outsideDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outsideFile := filepath.Join(outsideDir, "out.txt")
	require.NoError(t, os.WriteFile(outsideFile, nil, 0o600))
	cmd := "echo hi > " + outsideFile

	for call := 1; call <= 2; call++ {
		perm, result := tool.enforceShellPermissionMode(ctx, cmd)
		require.Nil(t, perm, "call %d must be refused with no per-call access", call)
		require.NotNil(t, result, "call %d must be refused", call)
		assert.True(t, result.IsError)
		assert.Nil(t, result.ExitCode, "call %d must refuse before any child starts", call)
		assert.Equal(t, outsideWriteRefusal2305, result.ForLLM)
		assert.Zero(t, requester.callCount(), "#2305: a refused outside write never asks a person")
		persisted := tool.approvalGrants.PathGrantsFor("session-1", "agent-1")
		assert.Empty(t, persisted, "nothing may be stored after call %d", call)
		data, err := os.ReadFile(outsideFile)
		require.NoError(t, err)
		assert.Empty(t, data, "the file must stay unchanged after call %d", call)
	}
}

// Both calls to an outside file are refused, with no card and nothing stored,
// even when the approval stand-in is configured to record a grant if called.
func TestEnforceShellPermissionMode_AutoDoesNotPersistBetweenCalls(t *testing.T) {
	tool, ctx, requester, _ := permTestFixture(t, ShellModeAuto, true) // recordGrant defaults to approve (true)

	outsideDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outsideFile := filepath.Join(outsideDir, "out.txt")
	require.NoError(t, os.WriteFile(outsideFile, nil, 0o600))
	cmd := "echo hi > " + outsideFile

	for call := 1; call <= 2; call++ {
		perm, result := tool.enforceShellPermissionMode(ctx, cmd)
		require.Nil(t, perm, "call %d must be refused with no per-call access", call)
		require.NotNil(t, result, "call %d must be refused", call)
		assert.True(t, result.IsError)
		assert.Nil(t, result.ExitCode, "call %d must refuse before any child starts", call)
		assert.Equal(t, outsideWriteRefusal2305, result.ForLLM)
		assert.Zero(t, requester.callCount(), "#2305: a refused outside write never asks a person")
		persisted := tool.approvalGrants.PathGrantsFor("session-1", "agent-1")
		require.Empty(t, persisted, "nothing may be stored after call %d", call)
		data, err := os.ReadFile(outsideFile)
		require.NoError(t, err)
		assert.Empty(t, data, "the file must stay unchanged after call %d", call)
	}
}
