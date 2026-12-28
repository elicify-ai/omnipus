//go:build !windows

package tools

import (
	"runtime"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

// #2305 FR-009: ordinary commands show no card, with or without a network need.
func TestP8BlindCardNoteHasOnlyNetworkSentences(t *testing.T) {
	for _, row := range []struct {
		name, command string
	}{
		{"visible_host", `curl "$X" https://example.com`},
		{"no_visible_host", `echo "$X"`},
	} {
		t.Run("blind_preflight/"+row.name, func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, 0)
			perm, refused := tool.enforceShellPermissionMode(ctx, row.command)
			require.Nil(t, refused)
			require.NotNil(t, perm)
			require.Empty(t, human.requests)
		})
	}
	t.Run("fs_preflight_blind/no_network_required", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		perm, refused := tool.enforceShellPermissionMode(ctx, "echo local-only")
		require.Nil(t, refused)
		require.NotNil(t, perm)
		require.Empty(t, human.requests)
		require.Empty(t, tool.approvalGrants.EndFor(nil, "bash"))
	})
}

// P8 fix-round R7 / SEC-03: these literal expectations come from the approved
// TCP-only/UDP-unconfined correction, not the production sentence. Select only
// the actual native platform and ABI; no run establishes the other variants.
func p8ExpectedBlindReachSentence(t *testing.T) string {
	t.Helper()
	const macOS = "Approving lets this command reach any address on ports 53, 80 and 443, plus Omnipus's local proxy port when one is running. The operating system limits ports, not addresses; the proxy's address list still applies to traffic sent through it."
	const olderLinux = macOS + " Port limits are not enforced on this system, so approving allows any port."
	const tcpOnlyLinux = "Approving lets this command reach any address on TCP destination ports 53, 80 and 443, plus Omnipus's local proxy port when one is running. The operating system limits TCP ports, not addresses; UDP ports are not confined. The proxy's address list still applies to traffic sent through it."

	abi := sandbox.ProbeLandlockABI()
	t.Logf("R7 reconciled note profile: GOOS=%s; probed Landlock ABI=%d", runtime.GOOS, abi)
	if runtime.GOOS == "linux" {
		if abi >= 4 {
			return tcpOnlyLinux
		}
		return olderLinux
	}
	return macOS
}
