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

// Auto opens an existing outside file for the current call without a card or
// a stored path grant. A second call also proceeds without a card.
func TestEnforceShellPermissionMode_AllowOnceDoesNotPersistPathGrant(t *testing.T) {
	tool, ctx, requester, _ := permTestFixture(t, ShellModeAuto, true)
	requester.recordGrant = false // "Allow once", not "Allow"

	outsideDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outsideFile := filepath.Join(outsideDir, "out.txt")
	require.NoError(t, os.WriteFile(outsideFile, nil, 0o600))
	cmd := "echo hi > " + outsideFile

	perm, result := tool.enforceShellPermissionMode(ctx, cmd)
	require.Nil(t, result, "an APPROVED escalation (even allow-once) must let THIS call run")
	require.NotNil(t, perm)
	require.Len(t, perm.pathGrants, 1, "the widening must still apply to the call that was just approved")
	assert.Zero(t, requester.callCount(), "#2305 §10 L781: automatic access never asks")

	// Automatic per-call access must not create a stored path grant.
	persisted := tool.approvalGrants.PathGrantsFor("session-1", "agent-1")
	assert.Empty(t, persisted, "finding #5 regression: 'Allow once' must not persist a PathGrant into the session store")

	// The next call can also proceed without asking or relying on a stored grant.
	perm2, result2 := tool.enforceShellPermissionMode(ctx, cmd)
	require.Nil(t, result2)
	require.NotNil(t, perm2)
	assert.Zero(t, requester.callCount(), "#2305 §10 L781: automatic access never asks")
}

// Auto neither asks nor stores a path grant, even when the approval stand-in
// is configured to record one if it is ever called.
func TestEnforceShellPermissionMode_AutoDoesNotPersistBetweenCalls(t *testing.T) {
	tool, ctx, requester, _ := permTestFixture(t, ShellModeAuto, true) // recordGrant defaults to approve (true)

	outsideDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outsideFile := filepath.Join(outsideDir, "out.txt")
	require.NoError(t, os.WriteFile(outsideFile, nil, 0o600))
	cmd := "echo hi > " + outsideFile

	_, result := tool.enforceShellPermissionMode(ctx, cmd)
	require.Nil(t, result)
	require.Zero(t, requester.callCount(), "#2305 §10 L781: automatic access never asks")

	persisted := tool.approvalGrants.PathGrantsFor("session-1", "agent-1")
	require.Empty(t, persisted, "Auto without a card cannot persist a timed grant")

	_, result2 := tool.enforceShellPermissionMode(ctx, cmd)
	require.Nil(t, result2)
	assert.Zero(t, requester.callCount(), "#2305 §10 L781: automatic access never asks")
}
