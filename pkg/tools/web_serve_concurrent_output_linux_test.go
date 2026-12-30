//go:build linux

package tools

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStartup_ConcurrentSameFolderFailuresKeepEachAgentsOwnOutput(t *testing.T) {
	data, work, home := cacheToolFixture(t)
	secondHome := filepath.Join(data, "agents", "second")
	require.NoError(t, os.Mkdir(secondHome, 0o700))
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	const firstMessage = "The first fixture could not read its settings."
	const secondMessage = "The second fixture could not open its input."
	first := prepareRepairPreview(t, reg, work, home, "self", "first-failure", "write-then-exit3", "write", firstMessage+"\n")
	second := func() *repairPreviewStart {
		// Keep the first port out of the OS's ephemeral selection until the
		// second port is selected. Neither fixture will use this listener.
		held, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", first.port))
		require.NoError(t, err)
		defer func() { require.NoError(t, held.Close()) }()
		return prepareRepairPreview(t, reg, work, secondHome, "second", "second-failure", "write-then-exit3", "write", secondMessage+"\n")
	}()
	first.launch()
	second.launch()
	firstPID := first.fixture.Ready("parent")
	secondPID := second.fixture.Ready("parent")
	// Both launches reached their own program before either wrote output.
	// Both diagnostics must be written before either start can return.
	first.fixture.Release("write")
	second.fixture.Release("write")
	require.Equal(t, firstPID.PID, first.fixture.OutputPID())
	require.Equal(t, secondPID.PID, second.fixture.OutputPID())
	first.fixture.Release("exit")
	second.fixture.Release("exit")

	for _, c := range []struct {
		start      *repairPreviewStart
		process    *previewprocess.Process
		own, other string
	}{
		{first, firstPID, firstMessage, secondMessage},
		{second, secondPID, secondMessage, firstMessage},
	} {
		result := c.start.await(t, previewprocess.SetupLimit)
		require.True(t, c.process.Exited())
		require.True(t, result.IsError)
		require.Contains(t, result.ForLLM, c.own)
		require.NotContains(t, result.ForLLM, c.other, "an agent cannot see the other start's output")
	}
}

func TestPreviewStartup_FolderInUseExplainsTheOtherStart(t *testing.T) {
	require.NotZero(t, os.Geteuid(), "fixture needs ordinary filesystem permissions")
	data, work, home := cacheToolFixture(t)
	secondHome := filepath.Join(data, "agents", "second")
	require.NoError(t, os.Mkdir(secondHome, 0o700))
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	const firstOutput = previewStartupBody
	first := prepareRepairPreview(t, reg, work, home, "self", "holds-log", "serve-report", "", firstOutput)
	first.launch()
	first.fixture.Ready("parent")
	first.assertServed(t, previewprocess.SetupLimit)

	const secondOutput = "second preview output cannot be captured"
	second := prepareRepairPreview(t, reg, work, secondHome, "second", "no-private-log", "exit3", "", secondOutput)
	info, err := os.Stat(work)
	require.NoError(t, err)
	require.NoError(t, os.Chmod(work, 0o500))
	t.Cleanup(func() { assert.NoError(t, os.Chmod(work, info.Mode().Perm())) })
	// The existing log is still writable. The other start holds its claim,
	// and the directory mode prevents the second start creating a private file.
	second.launch()
	result := second.await(t, previewprocess.SetupLimit)
	require.True(t, result.IsError)
	require.Contains(t, result.ForLLM, "exit code 3", "the second command must actually run")
	require.Contains(t, result.ForLLM, "Another dev server was running in the same folder, so this start's output was not kept. To see it, start again when the other one has ended.")
	require.NotContains(t, result.ForLLM, firstOutput, "the first start's bytes must not leak into the second result")
	require.NotContains(t, result.ForUser, secondOutput, "the card must not claim to have captured discarded output")
}
