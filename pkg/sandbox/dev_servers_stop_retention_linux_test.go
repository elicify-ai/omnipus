//go:build linux

package sandbox

import (
	"errors"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewRegistry_FailedStopsKeepOnlyRecentOutcomes(t *testing.T) {
	reg := NewDevServerRegistry()
	t.Cleanup(reg.Close)
	fixture := previewprocess.New(t, t.TempDir())
	const body = "listener remains after stop refusal"
	port := previewprocess.FreePort(t)
	first, assigned, err := reg.ReserveStart("agent", port, port, port, 1)
	require.NoError(t, err)
	require.Equal(t, port, assigned)
	cmd := fixture.Command("serve", strconv.Itoa(int(port)), "", body)
	require.NoError(t, cmd.Start())
	child := ownDevServerChild(cmd)
	t.Cleanup(func() {
		// Kill this exact fixture, not a bare PID.
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("end the preview fixture: %v", err)
			return
		}
		child.Collect()
	})
	process := fixture.Ready("parent")
	previewprocess.RequireListening(t, port, body)
	require.True(t, reg.ConfirmStart(first, child, "test command"))
	// Refuse both signals immediately at the OS boundary; the listener stays
	// real. Re-register it with distinct tokens to exercise retention cheaply.
	reg.mu.Lock()
	reg.hooks.beforeSignal = func() error { return unix.EPERM }
	reg.mu.Unlock()
	require.ErrorIs(t, reg.StopStartedPreview(first, child), ErrDevServerStillRunning)
	const retained = 32
	var latest string
	for i := 0; i < retained; i++ {
		entry, err := reg.Register("agent", port, process.PID, "test command", 1)
		require.NoError(t, err)
		latest = entry.Token
		require.ErrorIs(t, reg.StopPreview(latest), ErrDevServerStillRunning)
		require.Nil(t, reg.Lookup(latest), "a failed stop still takes down the link")
	}
	// A later caller, not just callers that joined before the stop finished,
	// needs the outcome to avoid saying the server was stopped.
	require.ErrorIs(t, reg.StopPreview(latest), ErrDevServerStillRunning)
	require.False(t, process.Exited(), "control: the refused stops left the process alive")
	reg.mu.Lock()
	count := len(reg.stops)
	oldest := reg.stops[first]
	reg.mu.Unlock()
	require.Equal(t, retained, count, "failed stop bookkeeping must have a fixed bound")
	require.Nil(t, oldest, "the oldest completed outcome should have been evicted")
	require.ErrorIs(t, reg.StopStartedPreview(first, child), ErrDevServerStillRunning,
		"the start that owns the child must still get its exact outcome after eviction")
}
