//go:build linux

package tools

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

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
