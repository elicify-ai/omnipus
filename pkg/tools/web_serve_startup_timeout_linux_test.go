//go:build linux

package tools

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStartup_TimeoutReportsOutputAndStopsWaitingGroup(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	_, work, agentHome := cacheToolFixture(t)
	// Use the startup wait seam, not a cancelled context: cancellation has a
	// different contract. The stop deadlines themselves are not shortened.
	const wait = 2 * time.Second
	original := webServeDevServerStartupWait
	require.Equal(t, time.Minute, original, "production startup wait")
	webServeDevServerStartupWait = wait
	t.Cleanup(func() { webServeDevServerStartupWait = original })

	const output = "program still waiting for its listener"
	p := startPreviewStartupCall(t, work, agentHome, "never-listens", "tree-idle", "spawn", output)
	parent, child := p.waitingGroup(t)
	require.False(t, child.Exited(), "never-binding child must be live before the timeout")
	// These fixtures take the polite signal; the deadline must be shortened
	// and the normal stop need not spend its 3 s escalation budget. Allow the
	// old probe time inside this bound so the baseline fails on the result.
	result := p.await(t, wait+2*time.Second)
	require.True(t, result.IsError, "a program that never binds must time out")
	assert.GreaterOrEqual(t, p.elapsed, wait, "must wait for the startup deadline, not fail early")
	assert.Less(t, p.elapsed, 3*time.Second, "after the shortened deadline a cooperative group must stop without a fixed 3 s startup wait")
	assert.Equal(t, fmt.Sprintf("web_serve: the dev server was still running, but port %d did not answer within %d s, so it was stopped. Its last output:\n%s\nCheck that the command listens on the PORT and HOST it is given, then start the dev server again.", p.port, wait/time.Second, output), result.ForLLM)
	assert.Equal(t, "I stopped the development server because it didn’t answer in time.\n\nLast output:\n"+output, result.ForUser,
		"the chat card needs its own short sentence and this command's output")
	assert.True(t, result.Silent, "the preview error belongs on its card, not in a second chat message")
	assert.True(t, parent.Exited(), "leader must be gone when timeout is reported")
	assert.True(t, child.Exited(), "descendant must be gone when timeout is reported")
	assert.NoError(t, previewprocess.BindError(p.port), "the timed-out preview's port must be bindable")
}

func TestPreviewStartup_TimeoutTextReportsProductionMinute(t *testing.T) {
	require.Equal(t, time.Minute, webServeDevServerStartupWait, "production startup wait")
	const output = " Its last output:\nwaiting for listener\n"
	const want = "web_serve: the dev server was still running, but port 3000 did not answer within 60 s, so it was stopped. Its last output:\nwaiting for listener\nCheck that the command listens on the PORT and HOST it is given, then start the dev server again."
	require.Equal(t, want, devStartTimeoutText(3000, output))
}
