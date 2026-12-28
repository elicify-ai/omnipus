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

// TestEnforceShellPermissionMode_AllowOnceDoesNotPersistPathGrant is the
// regression test for review finding #5 (MEDIUM, 2026-09-23 security fix
// lane): "'Allow once' on an Auto escalation still grants for the whole
// session." Before this fix, requestPreflightApproval's underlying
// ShellApprovalRequester returned only (bool, string), so
// enforceFSPreflight could not tell "Allow once" apart from "Allow" and
// called RecordPathGrant unconditionally on any approval — a human clicking
// "Allow once" on a D7 escalation still widened the session for every LATER
// command touching the same path.
//
// This test simulates "Allow once" (approve=true, recordGrant=false) and
// proves: (a) the FIRST command still runs (the widening applies to THIS
// call), and (b) a SECOND, otherwise-identical command re-prompts rather
// than silently reusing a grant that was never supposed to survive past the
// first call.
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

	// The persistent store must hold nothing — "Allow once" recorded no
	// session grant.
	persisted := tool.approvalGrants.PathGrantsFor("session-1", "agent-1")
	assert.Empty(t, persisted, "finding #5 regression: 'Allow once' must not persist a PathGrant into the session store")

	// A second, otherwise-identical command must re-prompt — the grant did
	// not survive past the first call.
	perm2, result2 := tool.enforceShellPermissionMode(ctx, cmd)
	require.Nil(t, result2)
	require.NotNil(t, perm2)
	assert.Zero(t, requester.callCount(), "#2305 §10 L781: automatic access never asks")
}

// TestEnforceShellPermissionMode_AutoDoesNotPersistBetweenCalls is the positive
// control: "Allow" (recordGrant=true, permTestFixture's default) must keep
// working exactly as before — this is TestEnforceShellPermissionMode_
// ApprovalWidensAndSecondCommandReuses's own property, restated here next
// to its allow-once sibling for a direct side-by-side contrast.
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
