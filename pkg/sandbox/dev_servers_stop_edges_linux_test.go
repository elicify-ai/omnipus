//go:build linux

package sandbox

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewRegistry_EndOfReservationStopsUntrackedGroup(t *testing.T) {
	for _, reason := range []string{"agent_removed", "registry_closed"} {
		t.Run(reason, func(t *testing.T) {
			previewprocess.AdoptOrphans(t)
			reg := NewDevServerRegistry()
			closed := false
			t.Cleanup(func() {
				if !closed {
					reg.Close()
				}
			})
			port := previewprocess.FreePort(t)
			token, reservedPort, err := reserveStartCompat(reg, reason, port)
			require.NoError(t, err)
			require.Equal(t, port, reservedPort)
			f := previewprocess.New(t, t.TempDir())
			leader, _ := f.Start("tree-serve", strconv.Itoa(int(port)), "spawn", reason)
			f.Ready("parent")
			f.Release("spawn")
			child := f.Ready("child")
			require.Equal(t, port, f.Port())
			previewprocess.RequireListening(t, port, reason)
			pgid, err := unix.Getpgid(child.PID)
			require.NoError(t, err)
			require.Equal(t, leader.PID, pgid, "the real listener must be in the unconfirmed group")

			var closeDone chan struct{}
			if reason == "registry_closed" {
				closeDone = make(chan struct{})
				go func() {
					reg.Close()
					close(closeDone)
				}()
				ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
				require.NoError(t, previewprocess.Until(ctx, func() bool {
					reg.mu.Lock()
					defer reg.mu.Unlock()
					_, still := reg.entries[token]
					return reg.closed && !still
				}), "Close must retire the pending reservation")
				cancel()
				closed = true
			} else {
				require.True(t, reg.UnregisterByAgent(reason), "agent removal must retire its reservation")
			}
			require.True(t, !leader.Exited() && !child.Exited(), "unconfirmed processes must still exist when the reservation ends")
			const command = "npm run dev"
			confirmed := reg.ConfirmReservation(token, leader.PID, command)
			if confirmed {
				t.Cleanup(func() { reg.ConfirmReservation(token, 0, command) })
			}
			require.False(t, confirmed, "a late confirmation must not revive the reservation")
			require.NoError(t, stopUntrackedCompat(reg, token, leader.PID))
			if closeDone != nil {
				select {
				case <-closeDone:
				case <-time.After(2 * time.Second):
					t.Fatal("Close did not return after the untracked stop")
				}
			}
			require.True(t, leader.Exited(), "untracked group leader survived")
			require.True(t, child.Exited(), "untracked listening child survived")
			require.NoError(t, previewprocess.BindError(port), "untracked preview port must be reusable")
			require.Zero(t, reg.Count())
		})
	}
}

func TestPreviewRegistry_RejectsReservationAfterClose(t *testing.T) {
	reg := NewDevServerRegistry()
	reg.Close()
	port := previewprocess.FreePort(t)
	token, assigned, err := reg.ReservePort("late", port, port, port, 1)
	require.ErrorIs(t, err, ErrRegistryClosed)
	require.Empty(t, token, "closed registry must not publish a reservation token")
	require.Zero(t, assigned, "closed registry must not assign a port")
	startToken, startAssigned, startErr := reserveStartCompat(reg, "late", port)
	require.ErrorIs(t, startErr, ErrRegistryClosed)
	require.Empty(t, startToken, "closed registry must not publish a start reservation token")
	require.Zero(t, startAssigned, "closed registry must not assign a port to a start")
	require.Zero(t, reg.Count())
}

func TestPreviewRegistry_StopEndsListenerWithExitedLeaderThread(t *testing.T) {
	reg := NewDevServerRegistry()
	t.Cleanup(reg.Close)
	fixture := previewprocess.New(t, t.TempDir())
	const body = "served by a live thread"
	process, _ := fixture.Start("serve-exit-leader-ignore", "0", "", body)
	port := fixture.Port()
	ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool { return previewRegistryZombie(process.PID) }),
		"the leader thread must have ended before the stop")
	previewprocess.RequireListening(t, port, body)
	entry := registerStopEdgeFixture(t, reg, port, process, "live-thread")

	require.True(t, reg.Unregister(entry.Token))
	require.True(t, process.Exited(), "the listening thread outlived stop")
	require.NoError(t, previewprocess.BindError(port), "port is still held by a live thread")
}

func TestPreviewRegistry_StopLeavesChildInItsOwnSession(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	reg := NewDevServerRegistry()
	t.Cleanup(reg.Close)
	f := previewprocess.New(t, t.TempDir())
	const body = "served by a separate session"
	parent, _ := f.Start("tree-serve-own-session", "0", "spawn", body)
	f.Ready("parent")
	f.Release("spawn")
	// Ready verifies the child belongs to this fixture and retains its exact
	// process handle. Cleanup uses that handle, not a group signal.
	child := f.Ready("child")
	require.Greater(t, child.PID, 1)
	require.NotEqual(t, os.Getpid(), child.PID)
	sid, err := unix.Getsid(child.PID)
	require.NoError(t, err)
	require.Equal(t, child.PID, sid, "the listener must actually lead its own session")
	require.NotEqual(t, parent.PID, sid)
	port := f.Port()
	previewprocess.RequireListening(t, port, body)
	entry := registerStopEdgeFixture(t, reg, port, parent, "separate-session")

	require.True(t, reg.Unregister(entry.Token))
	require.True(t, parent.Exited(), "the original group leader must not survive the stop")
	require.False(t, child.Exited(), "a listener in its own session must survive the group stop")
	requirePreviewListener(t, port, body)
	require.ErrorIs(t, previewprocess.BindError(port), unix.EADDRINUSE, "the surviving listener still owns the port")
}

func TestPreviewRegistry_StopLeavesChildInItsOwnProcessGroup(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	reg := NewDevServerRegistry()
	t.Cleanup(reg.Close)
	f := previewprocess.New(t, t.TempDir())
	const body = "served by a separate process group"
	parent, _ := f.Start("tree-serve-own-group", "0", "spawn", body)
	f.Ready("parent")
	f.Release("spawn")
	// Ready checks the child argv and saves its own process handle. Cleanup
	// ends this surviving child by that handle, not by its process group.
	child := f.Ready("child")
	require.Greater(t, child.PID, 1)
	require.NotEqual(t, os.Getpid(), child.PID)
	pgid, err := unix.Getpgid(child.PID)
	require.NoError(t, err)
	require.Equal(t, child.PID, pgid, "the child must lead its own process group")
	require.NotEqual(t, parent.PID, pgid)
	parentSid, err := unix.Getsid(parent.PID)
	require.NoError(t, err)
	childSid, err := unix.Getsid(child.PID)
	require.NoError(t, err)
	require.Equal(t, parentSid, childSid, "the child changed its process group only, not its session")
	port := f.Port()
	previewprocess.RequireListening(t, port, body)
	entry := registerStopEdgeFixture(t, reg, port, parent, "separate-group")

	require.True(t, reg.Unregister(entry.Token))
	require.True(t, parent.Exited(), "the original group leader must not survive the stop")
	require.False(t, child.Exited(), "a program in its own process group must survive the stop")
	requirePreviewListener(t, port, body)
	require.ErrorIs(t, previewprocess.BindError(port), unix.EADDRINUSE, "the surviving listener still owns the port")
}

func TestPreviewRegistry_CloseWaitsForStopAlreadyInProgress(t *testing.T) {
	reg := NewDevServerRegistry()
	closeStarted := false
	t.Cleanup(func() {
		if !closeStarted {
			reg.Close()
		}
	})
	f := previewprocess.New(t, t.TempDir())
	const body = "server that lives past TERM"
	process, _ := f.Start("serve-hold-term", "0", "", body)
	port := f.Port()
	previewprocess.RequireListening(t, port, body)
	entry := registerStopEdgeFixture(t, reg, port, process, "stop-in-progress")
	stopped := make(chan bool, 1)
	go func() { stopped <- reg.Unregister(entry.Token) }()
	require.Equal(t, process.PID, f.TERMPID(), "start Close only after stop sent the polite signal")
	require.False(t, process.Exited(), "the process must still be live when Close begins")

	closed := make(chan bool, 1)
	closeStarted = true
	go func() {
		reg.Close()
		closed <- process.Exited()
	}()
	// The six-second shutdown contract allows half a second for scheduling.
	select {
	case exitedAtClose := <-closed:
		require.True(t, exitedAtClose, "Close returned before the in-progress stop ended")
	case <-time.After(6500 * time.Millisecond):
		t.Fatal("Close did not return within about six seconds")
	}
	select {
	case ok := <-stopped:
		require.True(t, ok, "the in-progress stop must have removed its registration")
	case <-time.After(time.Second):
		t.Fatal("Unregister did not finish after Close joined the stop")
	}
	require.NoError(t, previewprocess.BindError(port), "port must be free when Close returns")
}

func registerStopEdgeFixture(t *testing.T, reg *DevServerRegistry, port int32, p *previewprocess.Process, agentID string) *DevServerRegistration {
	t.Helper()
	const command = "npm run dev"
	entry, err := reg.Register(agentID, port, p.PID, command, 1)
	require.NoError(t, err)
	t.Cleanup(func() { reg.ConfirmReservation(entry.Token, 0, command) })
	return entry
}

func requirePreviewListener(t *testing.T, port int32, want string) {
	t.Helper()
	body, err := previewprocess.HTTPBody(port)
	require.NoError(t, err, "the actual fixture listener must answer")
	require.Equal(t, want, body)
}
