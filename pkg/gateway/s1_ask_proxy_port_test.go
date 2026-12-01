package gateway

// Chief Architect #1044 ruling 4: check Ask's gateway-provided extra ports
// too. This is render reachability, not a claim that a real kernel child ran.
import (
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func TestS1AskProxyPort_GatewayRender(t *testing.T) {
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })
	_, portText, err := net.SplitHostPort(proxy.Addr())
	require.NoError(t, err)
	port, err := strconv.ParseUint(portText, 10, 16)
	require.NoError(t, err)
	require.Greater(t, port, uint64(3), "instrument: a kernel-assigned listener is not :0 or the adjacent fixture ports")
	proxyPort := uint16(port)
	home := t.TempDir()
	cfg := &config.Config{}
	// Exclude random coincidence with a configured range: use one adjacent
	// dev port and a different gateway port, never the actual proxy port.
	cfg.Sandbox.DevServerPortRange = config.PortRange{int32(proxyPort) - 1, int32(proxyPort) - 1}
	cfg.Gateway.Port = int(proxyPort) - 2
	extra := sandboxExtraPorts(cfg) // the REAL producer, not a hand-built list
	require.ElementsMatch(t, []uint16{proxyPort - 1, proxyPort - 2}, extra, "instrument: configured dev/gateway ports really reach the Ask base")
	in := sandbox.TurnPolicyInput{
		HomePath: home, Model: sandbox.FilesystemModelOpen,
		ConnectPorts: extra, BindPorts: extra,
		// No NetworkAutoDeny: Ask preserves its existing boot port rules.
	}
	field := reflect.ValueOf(&in).Elem().FieldByName("EgressProxyPort")
	if !field.IsValid() {
		t.Fatal("BLOCKED: sandbox.TurnPolicyInput.EgressProxyPort uint16 not implemented — required by H-00/#1044 Chief Architect 2026-11-29 ruling 4 (Ask render)")
	}
	require.Equal(t, reflect.TypeFor[uint16](), field.Type())
	field.SetUint(port) // bash owns the live proxy and supplies this per-call fact
	policy := sandbox.DeriveKernelPolicy(fspolicy.FSPolicy{WorkDir: filepath.Join(home, "work")}, in)
	gotConnect := make([]uint16, 0, len(policy.ConnectPortRules))
	gotBind := make([]uint16, 0, len(policy.BindPortRules))
	for _, rule := range policy.ConnectPortRules {
		gotConnect = append(gotConnect, rule.Port)
	}
	for _, rule := range policy.BindPortRules {
		gotBind = append(gotBind, rule.Port)
	}
	wantConnect := []uint16{53, 80, 443, proxyPort - 1, proxyPort - 2, proxyPort}
	slices.Sort(wantConnect)
	slices.Sort(gotConnect)
	slices.Sort(gotBind)
	require.Equal(t, []uint16{proxyPort - 2, proxyPort - 1}, gotBind, "Ask keeps its existing bind rules; the proxy is connect-only")
	require.Equal(t, wantConnect, gotConnect, "H-00/#1044: an Ask child must reach the proxy, not only sandboxExtraPorts' configured listeners")
	require.False(t, policy.NetworkUnhandled, "no blanket network escape")
}
