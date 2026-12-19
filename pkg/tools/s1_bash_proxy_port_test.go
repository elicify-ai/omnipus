package tools

// H-00/#1044: the actual bash permission -> per-turn policy seam. A real
// running proxy supplies the port; no test port is inserted into the policy.
import (
	"net"
	"slices"
	"strconv"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func s1BashProxy(t *testing.T) (*sandbox.EgressProxy, uint16) {
	t.Helper()
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	require.NoError(t, err, "instrument: the real proxy must be listening before rendering")
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })
	host, portText, err := net.SplitHostPort(proxy.Addr())
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", host, "the running proxy is loopback-only")
	port, err := strconv.ParseUint(portText, 10, 16)
	require.NoError(t, err)
	require.NotZero(t, port, "Addr must expose the assigned port, never the listen request's :0")
	return proxy, uint16(port)
}

func s1BashAssertPorts(t *testing.T, policy *sandbox.SandboxPolicy, connect, bind []uint16) {
	t.Helper()
	require.NotNil(t, policy, "instrument: a registered turn-policy base must produce a real child policy")
	ports := func(rules []sandbox.NetPortRule) []uint16 {
		out := make([]uint16, 0, len(rules))
		for _, rule := range rules {
			out = append(out, rule.Port)
		}
		slices.Sort(out)
		return out
	}
	require.False(t, policy.NetworkUnhandled, "proxy reachability must not unconfine the child's network")
	require.Equal(t, bind, ports(policy.BindPortRules), "H-00: connect to the proxy must not grant binding its port")
	require.Equal(t, connect, ports(policy.ConnectPortRules), "H-00/#1044: bash must carry the real proxy listener through its turn-policy input; destination ports alone cannot reach HTTP_PROXY")
}

func TestS1BashProxyPort_GrantedAuto(t *testing.T) {
	for _, sessionGrant := range []bool{false, true} {
		name := "approve_once"
		if sessionGrant {
			name = "session_grant"
		}
		t.Run(name, func(t *testing.T) {
			tool, ctx, requester, cwd := permTestFixture(t, ShellModeAuto, true)
			requester.recordGrant = sessionGrant
			proxy, proxyPort := s1BashProxy(t)
			tool.proxy = proxy // the same dependency the real bash constructor receives
			base, ok := sandbox.RegisteredTurnPolicyBase()
			require.True(t, ok)
			// Deliberately unrelated boot ports must NOT leak onto an Auto grant.
			base.BindPorts = []uint16{5173}
			base.ConnectPorts = []uint16{5000, 5173}
			sandbox.RegisterTurnPolicyBase(&base)

			perm, refused := tool.enforceShellPermissionMode(ctx, "curl -sI https://github.com")
			require.Nil(t, refused, "instrument: the actual network escalation was approved")
			require.NotNil(t, perm)
			require.Equal(t, ShellModeAuto, perm.mode)
			require.True(t, perm.networkGranted, "the tested render must be the granted one")
			require.NotEmpty(t, perm.egressToken, "the approved run must present a real proxy credential")
			require.Equal(t, 1, requester.callCount(), "one actual human network-approval edge")
			require.Equal(t, "network_preflight", requester.lastArg["adr092_kind"])
			require.Equal(t, []string{"github.com"}, requester.lastArg["hosts"])
			require.Equal(t, sessionGrant, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))

			policy, err := tool.turnKernelPolicy(ctx, cwd, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
			require.NoError(t, err)
			want := []uint16{53, 80, 443, proxyPort} // Chief Architect: ONLY defaults + this listener
			slices.Sort(want)
			s1BashAssertPorts(t, policy, want, []uint16{})
		})
	}
}

func TestS1BashProxyPort_UngrantedAutoControl(t *testing.T) {
	tool, ctx, requester, cwd := permTestFixture(t, ShellModeAuto, false)
	proxy, _ := s1BashProxy(t)
	tool.proxy = proxy
	perm, refused := tool.enforceShellPermissionMode(ctx, "echo local-only")
	require.Nil(t, refused)
	require.NotNil(t, perm)
	require.False(t, perm.networkGranted)
	require.Empty(t, perm.egressToken)
	require.Equal(t, 0, requester.callCount(), "no network need means no approval")
	policy, err := tool.turnKernelPolicy(ctx, cwd, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
	require.NoError(t, err)
	s1BashAssertPorts(t, policy, []uint16{}, []uint16{})
}

func TestS1BashProxyPort_NoProxyControl(t *testing.T) {
	tool, ctx, requester, cwd := permTestFixture(t, ShellModeAuto, true)
	require.Nil(t, tool.proxy, "instrument: this render has no proxy")
	perm, refused := tool.enforceShellPermissionMode(ctx, "curl -sI https://github.com")
	require.Nil(t, refused)
	require.NotNil(t, perm)
	require.True(t, perm.networkGranted)
	require.Empty(t, perm.egressToken)
	require.Equal(t, 1, requester.callCount())
	policy, err := tool.turnKernelPolicy(ctx, cwd, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
	require.NoError(t, err)
	s1BashAssertPorts(t, policy, []uint16{53, 80, 443}, []uint16{})
}

func TestS1BashProxyPort_Ask(t *testing.T) {
	tool, ctx, requester, cwd := permTestFixture(t, ShellModeAsk, true)
	proxy, proxyPort := s1BashProxy(t)
	tool.proxy = proxy
	base, ok := sandbox.RegisteredTurnPolicyBase()
	require.True(t, ok)
	// Model the boot extras supplied by gateway's sandboxExtraPorts: a dev
	// port and the gateway listener, neither being the egress proxy listener.
	// Derive these fixture ports from the assigned listener so coincidence
	// with a dev/gateway port can never make a missing proxy rule pass.
	devPort, gatewayPort := proxyPort-1, proxyPort-2
	base.BindPorts = []uint16{devPort, gatewayPort}
	base.ConnectPorts = []uint16{devPort, gatewayPort}
	sandbox.RegisterTurnPolicyBase(&base)
	perm, refused := tool.enforceShellPermissionMode(ctx, "curl -sI https://github.com")
	require.Nil(t, refused)
	require.NotNil(t, perm)
	require.Equal(t, ShellModeAsk, perm.mode)
	require.Equal(t, 0, requester.callCount(), "Ask's approval is upstream, never a second Auto pre-flight")
	policy, err := tool.turnKernelPolicy(ctx, cwd, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
	require.NoError(t, err)
	connect := []uint16{53, 80, 443, devPort, gatewayPort, proxyPort}
	bind := []uint16{devPort, gatewayPort}
	slices.Sort(connect)
	slices.Sort(bind)
	s1BashAssertPorts(t, policy, connect, bind)
}
