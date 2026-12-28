//go:build linux

// Linux only: it uses the setsid(1) and /proc fixtures of the detached-child rows.

package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// #2291, architect ruling: every stop withdraws the one-time proxy login before
// the kill, the shutdown stop included. docs/security.md: Approve Once adds the
// address for that one command, until the command ends or is stopped.
//
// A child in its own session outlives the stop and keeps the output open, so
// the command never completes by itself: only the stop can end the login.
func TestShellOnceLoginWithdrawnOnShutdownStop2291(t *testing.T) {
	h := startHeldDetached2291(t, addressDetached2291+"setsid "+childDetached2291+"wait\n", 60)
	sid, err := unix.Getsid(h.childPID)
	require.NoError(t, err)
	require.Equal(t, h.childPID, sid, "fixture: the child must lead its own session")
	require.Equal(t, string(StatusRunning), h.shownStatus(t), "fixture: the command must be running")

	// The stop made when the application closes.
	killed, _ := h.tool.sessionManager.KillAll()
	require.GreaterOrEqual(t, killed, 1, "the shutdown stop must end the command")

	assert.Equal(t, approvalRefused2291, loginProbe2291(t, h.tool.proxy.Addr(), h.login, h.target),
		"the one-time login still works after the shutdown stop")
	assert.Equal(t, string(StatusDone), h.shownStatus(t), "the stopped command's status")
	require.False(t, processEndedDetached2291(h.childPID),
		"fixture: the child must still hold the output, so completion cannot have withdrawn the login")
}
