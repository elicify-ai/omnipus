//go:build linux

package tools

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

type previewPortSets struct {
	connect []uint16
	bind    []uint16
}

func previewPolicyPorts(t *testing.T, policy *sandbox.SandboxPolicy) previewPortSets {
	t.Helper()
	require.NotNil(t, policy, "the work folder must produce a kernel policy")
	require.False(t, policy.NetworkUnhandled, "the child policy must still handle network access")
	ports := func(rules []sandbox.NetPortRule) []uint16 {
		out := make([]uint16, 0, len(rules))
		for _, rule := range rules {
			out = append(out, rule.Port)
		}
		return out
	}
	return previewPortSets{connect: ports(policy.ConnectPortRules), bind: ports(policy.BindPortRules)}
}

func assertPreviewPortSets(t *testing.T, want, got previewPortSets) {
	t.Helper()
	sorted := func(ports []uint16) []uint16 {
		copyPorts := slices.Clone(ports)
		slices.Sort(copyPorts)
		return slices.Compact(copyPorts)
	}
	require.Equal(t, sorted(want.bind), sorted(got.bind), "preview listen port set changed")
	require.Equal(t, sorted(want.connect), sorted(got.connect), "preview connect port set changed")
}

func TestWebServeDevProxyPortSets(t *testing.T) {
	home, work, _ := cacheToolFixture(t)
	linkRuleRegisterBase(t, home)
	base, ok := sandbox.RegisteredTurnPolicyBase()
	require.True(t, ok)
	// Use one gateway port and one preview port to keep the expected sets short.
	base.BindPorts = []uint16{5000, 18000}
	base.ConnectPorts = []uint16{5000, 18000}
	sandbox.RegisterTurnPolicyBase(&base)

	authored := fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined}
	plain, err := sandbox.KernelPolicyForTurn(authored)
	require.NoError(t, err)
	baseline := previewPolicyPorts(t, plain)
	wantWith := func(port uint16) previewPortSets {
		return previewPortSets{connect: append(slices.Clone(baseline.connect), port), bind: baseline.bind}
	}

	t.Run("without_proxy", func(t *testing.T) {
		omitted, renderErr := devServerKernelPolicy(authored, nil)
		require.NoError(t, renderErr, "explicit nil proxy (devServerKernelPolicy)")
		assertPreviewPortSets(t, baseline, previewPolicyPorts(t, omitted))
		_, explicitNil, prepareErr := prepareDevServer(authored, nil)
		require.NoError(t, prepareErr, "explicit nil proxy")
		assertPreviewPortSets(t, baseline, previewPolicyPorts(t, explicitNil))
	})

	first, firstPort := s1BashProxy(t)
	require.NotContains(t, baseline.connect, firstPort)
	require.NotContains(t, baseline.bind, firstPort)
	t.Run("with_proxy", func(t *testing.T) {
		_, policy, prepareErr := prepareDevServer(authored, first)
		require.NoError(t, prepareErr)
		observed := previewPolicyPorts(t, policy)
		assertPreviewPortSets(t, wantWith(firstPort), observed)
	})

	// Reserve the second listener while the first still owns its port, so the
	// OS cannot reuse that port. Render the replacement only after closing the first.
	second, secondPort := s1BashProxy(t)
	require.NoError(t, first.Close())
	require.NotEqual(t, firstPort, secondPort)
	require.NotContains(t, baseline.connect, secondPort)
	require.NotContains(t, baseline.bind, secondPort)
	t.Run("replacement_proxy", func(t *testing.T) {
		replacement, renderErr := devServerKernelPolicy(authored, second)
		require.NoError(t, renderErr)
		assertPreviewPortSets(t, wantWith(secondPort), previewPolicyPorts(t, replacement))
	})
}
