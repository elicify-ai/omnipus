//go:build linux

package sandbox

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

// Deleting an agent stops its development server (docs/previews.md). When a
// stop of that server is already running, removing the agent returns only
// after the server has really ended (#2353).
func TestPreviewRegistry_AgentRemovalWaitsForRunningStop(t *testing.T) {
	reg := NewDevServerRegistry()
	t.Cleanup(reg.Close)
	f := previewprocess.New(t, t.TempDir())
	const body = "server whose stop is slow"
	process, _ := f.Start("serve", "0", "", body)
	port := f.Port()
	previewprocess.RequireListening(t, port, body)
	entry := registerStopEdgeFixture(t, reg, port, process, "removed-agent")

	signalling, joined, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseStop := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseStop) // runs before reg.Close
	atSignal := sync.OnceFunc(func() { close(signalling) })
	reg.mu.Lock()
	reg.hooks.beforeSignal = func() error {
		atSignal()
		<-release
		return nil
	}
	reg.hooks.joined = sync.OnceFunc(func() { close(joined) })
	reg.mu.Unlock()

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		reg.Unregister(entry.Token)
	}()
	select {
	case <-signalling:
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("the first stop did not reach its signal")
	}

	endedAtReturn := make(chan bool, 1)
	go func() {
		reg.UnregisterByAgent("removed-agent")
		endedAtReturn <- process.Exited()
	}()
	select {
	case <-joined:
	case <-endedAtReturn:
		t.Fatal("agent removal returned while the stop of its preview was still running")
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("agent removal neither waited for the running stop nor returned")
	}
	require.False(t, process.Exited(), "control: the held stop has not ended the server")
	releaseStop()

	select {
	case ended := <-endedAtReturn:
		require.True(t, ended, "agent removal returned before the server had ended")
	case <-time.After(2 * devServerCloseWait):
		t.Fatal("agent removal did not return after the stop was released")
	}
	require.NoError(t, previewprocess.BindError(port), "the removed agent's port must be free")
	select {
	case <-stopped:
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("the first stop did not return")
	}
}
