//go:build darwin || linux

package tools

import (
	"slices"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/stretchr/testify/require"
)

// R7's oracle is derived from the founder-approved SEC-03 correction, not
// blindReachSentence output. Keep the exact pre-round macOS/older-ABI copy;
// the new Linux copy names TCP destination ports and the UDP exception.
// No fake OS/kernel probe, production mutation, copied function, or skip.
// A run covers ONLY its logged native platform and ABI, never all variants.
func TestP8BlindReachSentenceMatchesNativeBoundary(t *testing.T) {
	t.Run("exact-native-policy-ports", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		proxy, port := s1BashProxy(t)
		tool.proxy = proxy
		perm, refused := tool.enforceShellPermissionMode(ctx, `curl "$X" https://example.test`)
		require.Nil(t, refused)
		require.NotNil(t, perm)
		require.Empty(t, human.requests)
		policy, err := tool.turnKernelPolicy(ctx, tool.workingDir, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
		require.NoError(t, err)
		connect := []uint16{53, 80, 443, port}
		slices.Sort(connect)
		s1BashAssertPorts(t, policy, connect, []uint16{})
	})
	t.Run("unreadable-local-command-no-card", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		const command = `echo "$X"`
		perm, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		require.NotNil(t, perm)
		require.Empty(t, human.requests)
	})
}
