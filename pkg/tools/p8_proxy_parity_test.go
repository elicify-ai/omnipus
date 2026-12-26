package tools

// P8 design rev 3 §8.1. Oracles are from §4, not the policy implementation.
import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func p8SetupFixture(t *testing.T, proxy *sandbox.EgressProxy, god bool) (*EnvironmentSetupTool, context.Context, *lifecycleTarget, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("OMNIPUS_HOME", home)
	work := filepath.Join(home, "agents", "mia")
	require.NoError(t, os.MkdirAll(work, 0700))
	// The install prefix moved out of the working folder: agent homes are
	// keyed by their real path relative to the data folder.
	prefix := filepath.Join(home, "toolchains", "environment", "local", "agents", "mia", "env")
	require.NoError(t, os.MkdirAll(prefix, 0700))
	area := &lifecycleTarget{prefix: prefix, cache: filepath.Join(prefix, "cache"), tmp: filepath.Join(prefix, "tmp")}
	base, installed := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if installed {
			sandbox.RegisterTurnPolicyBase(&base)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	// A non-proxy dev port is deliberately present to detect accidental loss.
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen, BindPorts: []uint16{18000}, ConnectPorts: []uint16{18000}})
	tool := NewEnvironmentSetupTool(EnvironmentSetupToolDeps{Home: home, AgentWorkDir: work, GodMode: god, Store: lifecycleStore{target: area}})
	tool.proxy = proxy
	ctx := WithTurnID(WithTranscriptSessionID(WithAgentID(context.Background(), "mia"), "p8-setup-chat"), "p8-setup-turn")
	return tool, ctx, area, work
}

func p8ConnectPorts(rules []sandbox.NetPortRule) []uint16 {
	ports := make([]uint16, 0, len(rules))
	for _, rule := range rules {
		ports = append(ports, rule.Port)
	}
	slices.Sort(ports)
	return ports
}

func TestP8ProxyParity(t *testing.T) {
	t.Run("T-PX-1_live_listener_port_is_connect_only", func(t *testing.T) {
		proxy, port := s1BashProxy(t)
		tool, ctx, area, work := p8SetupFixture(t, proxy, false)
		limits, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
		require.NoError(t, err)
		require.NotNil(t, limits.KernelPolicy)
		want := []uint16{53, 80, 443, 18000, port} // §4: defaults, dev range and actual proxy, no new bind.
		want = slices.Compact(slices.Sorted(slices.Values(want)))
		require.Equal(t, want, p8ConnectPorts(limits.KernelPolicy.ConnectPortRules), "T-PX-1: setup must reach the live proxy, not just ports 53/80/443")
		require.Equal(t, []uint16{18000}, p8ConnectPorts(limits.KernelPolicy.BindPortRules), "proxy use grants no bind permission")
	})
	t.Run("T-PX-2_nil_proxy_preserves_defaults_and_dev_port", func(t *testing.T) {
		tool, ctx, area, work := p8SetupFixture(t, nil, false)
		limits, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
		require.NoError(t, err)
		require.NotNil(t, limits.KernelPolicy)
		require.Equal(t, []uint16{53, 80, 443, 18000}, p8ConnectPorts(limits.KernelPolicy.ConnectPortRules))
		require.Equal(t, []uint16{18000}, p8ConnectPorts(limits.KernelPolicy.BindPortRules))
		require.Empty(t, limits.EgressProxyAddr)
	})
	t.Run("T-PX-3_invalid_proxy_refuses_and_aborts", func(t *testing.T) {
		// A non-nil zero-value proxy exposes the real invalid-address state (Addr="").
		// No unsafe mutation of sandbox.EgressProxy's private fields is used.
		tool, ctx, area, work := p8SetupFixture(t, &sandbox.EgressProxy{}, false)
		_, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
		require.Error(t, err, "T-PX-3: an invalid live proxy address must fail closed before spawning")
		require.Contains(t, err.Error(), "proxy")
		// The public run path must route this same error through area.Abort.
		result := tool.ExecuteAsync(ctx, map[string]any{"command": "echo must-not-spawn", "purpose": "invalid proxy negative control", "scope": "shared"}, nil)
		require.True(t, result.IsError, result.ForLLM)
		require.Contains(t, result.ForLLM, "proxy")
		commits, aborts := area.calls()
		require.Equal(t, 0, commits)
		require.Equal(t, 1, aborts, "failed start must release the selected installation area")
	})
	t.Run("T-PX-4_god_floor_unchanged", func(t *testing.T) {
		tool, ctx, area, work := p8SetupFixture(t, nil, true)
		without, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
		require.NoError(t, err)
		// God Mode must return before the new parser, even with an invalid proxy.
		tool.proxy = &sandbox.EgressProxy{}
		with, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
		require.NoError(t, err)
		require.Equal(t, without, with, "T-PX-4: port parity must not alter God Mode's protected floor")
	})
}
