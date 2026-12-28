//go:build linux

// Linux only: it uses the setsid(1) and /proc fixtures of the detached-child rows.

package tools

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// #2291: every stop withdraws the one-time proxy login before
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

// #2291: the shutdown stop withdraws the one-time proxy login BEFORE the kill,
// so it is already refused while the kill is in progress and stays refused when
// the kill fails.
//
// Not parallel: it replaces the package's process-kill seam.
func TestShellOnceLoginWithdrawnBeforeTheShutdownKill2291(t *testing.T) {
	for _, tc := range []struct {
		name    string
		killErr error
		status  SessionStatus
	}{
		{name: "kill_succeeds", status: StatusDone},
		{name: "kill_fails", killErr: errors.New("made-up kill failure"), status: StatusRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startHeldDetached2291(t, addressDetached2291+"setsid "+childDetached2291+"wait\n", 60)
			sid, err := unix.Getsid(h.childPID)
			require.NoError(t, err)
			require.Equal(t, h.childPID, sid, "fixture: the child must lead its own session")
			session, err := h.tool.sessionManager.Get(h.sessionID)
			require.NoError(t, err)
			commandPID := session.PID

			original := killProcessGroupFn
			t.Cleanup(func() { killProcessGroupFn = original })
			kills, duringKill := 0, 0
			killProcessGroupFn = func(pid int) error {
				if pid != commandPID {
					return original(pid)
				}
				kills++
				duringKill = loginProbe2291(t, h.tool.proxy.Addr(), h.login, h.target)
				if tc.killErr != nil {
					return tc.killErr // the command keeps running
				}
				return original(pid)
			}
			// The stop made when the application closes.
			killed, failed := h.tool.sessionManager.KillAll()
			killProcessGroupFn = original

			require.Equal(t, 1, kills, "fixture: the shutdown stop must go through the kill seam once")
			assert.Equal(t, approvalRefused2291, duringKill,
				"the one-time login still works while the shutdown stop is killing the command")
			if tc.killErr == nil {
				assert.GreaterOrEqual(t, killed, 1, "the shutdown stop must end the command")
			} else {
				assert.GreaterOrEqual(t, failed, 1, "a failed kill must be counted")
			}
			assert.Equal(t, approvalRefused2291, loginProbe2291(t, h.tool.proxy.Addr(), h.login, h.target),
				"the one-time login still works after the shutdown stop")
			assert.Equal(t, string(tc.status), h.shownStatus(t), "the command's status")
			require.False(t, processEndedDetached2291(h.childPID),
				"fixture: the child must still hold the output, so completion cannot have withdrawn the login")
		})
	}
}
