//go:build linux && s1seams

package tools

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

// A start is given up while somebody else's stop of the server has not ended.
// The card and the agent's error say that the server may still be running, not
// that it was stopped (docs/previews.md, #2353).
func TestPreviewStartup_PendingStopSaysServerMayStillBeRunning(t *testing.T) {
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	p := prepareRepairPreview(t, reg, work, home, "self", "pending-stop", "serve", "", previewStartupBody)

	answered, publish := make(chan struct{}), make(chan struct{})
	signalling, release := make(chan struct{}), make(chan struct{})
	goPublish := sync.OnceFunc(func() { close(publish) })
	releaseStop := sync.OnceFunc(func() { close(release) })
	removed := make(chan struct{})
	removing := false
	t.Cleanup(func() { // runs before the start's own cleanup and reg.Close
		goPublish()
		releaseStop()
		if removing {
			awaitPreviewEvent(t, removed, previewprocess.SetupLimit, "agent removal did not end")
		}
	})
	p.tool.SetPreviewBeforePublishHookForTest(func() {
		close(answered)
		<-publish
	})
	atSignal := sync.OnceFunc(func() { close(signalling) })
	reg.SetPreviewStopSignalHookForTest(func() error {
		atSignal()
		<-release
		return nil
	})

	p.launch()
	process := p.fixture.Ready("parent")
	awaitPreviewEvent(t, answered, previewprocess.SetupLimit, "the preview did not answer")
	removing = true
	go func() {
		defer close(removed)
		reg.UnregisterByAgent("self")
	}()
	awaitPreviewEvent(t, signalling, previewprocess.SetupLimit, "agent removal did not start the stop")
	goPublish()

	// The start waits for that stop for a bounded time, then answers.
	result := p.await(t, 5*previewprocess.SetupLimit)
	require.False(t, process.Exited(), "control: the held stop has not ended the server")
	require.True(t, result.IsError)
	require.Contains(t, result.ForUser, "may still be running", "the card must warn")
	require.NotContains(t, result.ForUser, "is still running", "an unfinished stop is not a refused one")
	require.Contains(t, result.ForLLM, "may still be running", "the agent's error must warn")
	require.NotContains(t, result.ForLLM, "so the server was stopped")
	require.NotContains(t, result.ForLLM, "/preview/")
}

// A start whose command cannot be launched leaves nothing behind: stopping the
// workspace afterwards (a workspace delete does that) has nothing to wait for
// and nothing to warn about (docs/previews.md, #2353).
func TestPreviewStartup_LaunchFailureLeavesNothingForAWorkspaceStop(t *testing.T) {
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	const command = "omnipus-no-such-program dev"
	port := previewprocess.FreePort(t)
	tool := NewWebServeTool(home, "self", testGetConfig("http://127.0.0.1", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{port, port}, MaxConcurrent: 1, Tier3Commands: []string{command}}, nil, nil, 60, 86400)

	result := tool.Execute(cacheToolContext(work), map[string]any{"path": ".", "command": command, "port": float64(port)})
	require.True(t, result.IsError)
	require.Contains(t, result.ForLLM, "failed to start dev server", "control: the launch itself must be what failed")
	require.Zero(t, reg.Count())

	waited := false
	reg.SetPreviewStopJoinObserverForTest(func() { waited = true })
	require.NoError(t, reg.StopWorkspace("alpha"), "a launch that never happened cannot fail to stop")
	require.False(t, waited, "the workspace stop waited for a start that had already failed")
}
