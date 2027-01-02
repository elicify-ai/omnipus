//go:build linux

package sandbox

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewRegistry_CloseSharesOneDeadlineWithPendingStart(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	r := NewDevServerRegistry()
	t.Cleanup(r.Close)
	expired := startPreviewLifecycleGroup(t, r, "expired", true)
	a := startPreviewLifecycleGroup(t, r, "first live preview", true)
	b := startPreviewLifecycleGroup(t, r, "second live preview", true)
	r.mu.Lock()
	// Cross the existing four-hour lifetime without waiting for wall time.
	r.entries[expired.entry.Token].CreatedAt = time.Now().Add(-4*time.Hour - time.Second)
	r.mu.Unlock()
	require.Nil(t, r.Lookup(expired.entry.Token), "control: the expired link cannot resolve")
	require.False(t, expired.child.Exited(), "control: the expired process still needs stopping")

	f := previewprocess.New(t, t.TempDir())
	stopping, _ := f.Start("serve-hold-term", "0", "", "preview already stopping")
	stopPort := f.Port()
	previewprocess.RequireListening(t, stopPort, "preview already stopping")
	stopEntry, regErr := r.Register("already-stopping", stopPort, stopping.PID, "npm run dev", 8)
	require.NoError(t, regErr)
	stopDone := make(chan bool, 1)
	go func() { stopDone <- r.Unregister(stopEntry.Token) }()
	require.Equal(t, stopping.PID, f.TERMPID())
	require.False(t, stopping.Exited(), "control: the earlier stop is still in progress")

	port := previewprocess.FreePort(t)
	token, assigned, err := r.ReserveStart("pending", port, port, port, 8)
	require.NoError(t, err)
	require.Equal(t, port, assigned)
	starter := previewprocess.New(t, t.TempDir())
	var pending *previewprocess.Process
	defer func() {
		if pending == nil {
			r.ReleaseReservation(token)
			return
		}
		r.StopUntracked(token, pending.PID)
		require.True(t, pending.Exited(), "the late starter must stop its program")
		require.NoError(t, previewprocess.BindError(port))
	}()
	pending, _ = starter.Start("serve", strconv.Itoa(int(port)), "listen", "pending preview")
	starter.Ready("parent")

	// Keep the real starter paused until Close returns. Row 5 gives Close
	// six seconds total, with half a second here for goroutine scheduling.
	const closeBound = 6500 * time.Millisecond
	done := make(chan struct{})
	start := time.Now()
	go func() {
		r.Close()
		close(done)
	}()
	select {
	case <-done:
		require.LessOrEqual(t, time.Since(start), closeBound)
	case <-time.After(closeBound):
		t.Fatal("Close exceeded its single six-second deadline while a start was still under way")
	}
	for _, g := range []previewLifecycleGroup{expired, a, b} {
		g.assertStopped(t)
		require.Nil(t, r.Lookup(g.entry.Token), "shutdown retired this preview link")
	}
	select {
	case removed := <-stopDone:
		require.True(t, removed, "the earlier stop removed its preview")
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("the earlier stop did not finish")
	}
	require.True(t, stopping.Exited(), "Close joined the earlier stop")
	require.NoError(t, previewprocess.BindError(stopPort))
	require.False(t, r.ConfirmReservation(token, pending.PID, "npm run dev"), "late startup cannot publish after Close")
}
