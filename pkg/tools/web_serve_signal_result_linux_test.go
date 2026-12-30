//go:build linux

package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStartup_NamesSignalInsteadOfNegativeExitCode(t *testing.T) {
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	p := prepareRepairPreview(t, reg, work, home, "self", "signal-ended", "idle", "", "")
	p.launch()
	process := p.fixture.Ready("parent")
	require.False(t, process.Exited(), "control: the program was running before the signal")
	require.NoError(t, process.Signal(unix.SIGKILL))
	result := p.await(t, previewprocess.SetupLimit)
	require.True(t, process.Exited(), "the named signal ended the fixture")
	require.True(t, result.IsError)
	require.NotContains(t, result.ForLLM, "exit code -1")
	require.Contains(t, strings.ToLower(result.ForLLM), "ended by signal: killed")
	require.NotContains(t, result.ForLLM, "/preview/")
}
