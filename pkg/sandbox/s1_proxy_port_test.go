package sandbox

// H-00 / #1044: oracle is the Chief Architect's 2026-11-29 proxy-port
// ruling, not the old ADR-092 "exactly defaults" wording. No real sandbox
// is installed: both the derivation and Seatbelt text renderer stay real.
import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/stretchr/testify/require"
)

// Reflection is only a compile-safe bridge over the missing input field in
// RED. A missing/wrong field fails loudly, never skips or simulates the fix.
// Once it exists, every row executes the real policy derivation unchanged.
func s1ProxyInput(t *testing.T, in TurnPolicyInput, port uint16) TurnPolicyInput {
	t.Helper()
	field := reflect.ValueOf(&in).Elem().FieldByName("EgressProxyPort")
	if !field.IsValid() {
		t.Fatal("BLOCKED: sandbox.TurnPolicyInput.EgressProxyPort uint16 not implemented — required by H-00/#1044 and Chief Architect 2026-11-29 ruling 2")
	}
	require.Equal(t, reflect.TypeFor[uint16](), field.Type(), "the new proxy input is uint16, not a range or config port")
	field.SetUint(uint64(port))
	return in
}

func s1AssertPortRules(t *testing.T, policy SandboxPolicy, connect, bind []uint16) {
	t.Helper()
	ports := func(rules []NetPortRule) []uint16 {
		out := make([]uint16, 0, len(rules))
		for _, rule := range rules {
			out = append(out, rule.Port)
		}
		slices.Sort(out)
		return out
	}
	// Sorted equality still counts duplicates; a set/membership assertion
	// would miss duplicate defaults or an unrelated extra connect port.
	require.Equal(t, connect, ports(policy.ConnectPortRules), "H-00: exact outbound ports; no dev-server range or gateway port on a grant")
	require.Equal(t, bind, ports(policy.BindPortRules), "H-00: a network grant never grants a TCP bind")
	require.False(t, policy.NetworkUnhandled, "these are confined renders, not an unconfined escape")
}

func TestS1ProxyPort_Derivation(t *testing.T) {
	for _, row := range []struct {
		name            string
		auto, granted   bool
		proxy           uint16
		needsProxyField bool
		connect, bind   []uint16
	}{
		// 0 is the no-proxy sentinel. 1/2 and 65534/65535 exercise the
		// representable uint16 boundaries; -1 and 65536 cannot be inputs.
		// 49157 represents the kernel-chosen high listener port, NOT a
		// gateway/config/dev-server port (the latter are 5000/5173 below).
		{"grant_high_proxy", true, true, 49157, true, []uint16{53, 80, 443, 49157}, []uint16{}},
		{"grant_lowest_port", true, true, 1, true, []uint16{1, 53, 80, 443}, []uint16{}},
		{"grant_next_port", true, true, 2, true, []uint16{2, 53, 80, 443}, []uint16{}},
		{"grant_penultimate_port", true, true, 65534, true, []uint16{53, 80, 443, 65534}, []uint16{}},
		{"grant_highest_port", true, true, 65535, true, []uint16{53, 80, 443, 65535}, []uint16{}},
		{"grant_dns_proxy_deduplicated", true, true, 53, true, []uint16{53, 80, 443}, []uint16{}},
		{"grant_http_proxy_deduplicated", true, true, 80, true, []uint16{53, 80, 443}, []uint16{}},
		{"grant_https_proxy_deduplicated", true, true, 443, true, []uint16{53, 80, 443}, []uint16{}},
		{"grant_zero_proxy", true, true, 0, false, []uint16{53, 80, 443}, []uint16{}},
		{"no_grant_proxy_withheld", true, false, 49157, true, []uint16{}, []uint16{}},
		{"no_grant_zero_proxy_control", true, false, 0, false, []uint16{}, []uint16{}},
		{"not_auto_unchanged_control", false, false, 0, false, []uint16{53, 80, 443, 5000, 5173}, []uint16{5173}},
		{"not_auto_ignores_grant_control", false, true, 0, false, []uint16{53, 80, 443, 5000, 5173}, []uint16{5173}},
	} {
		t.Run(row.name, func(t *testing.T) {
			home := t.TempDir()
			in := TurnPolicyInput{
				HomePath: home, Model: FilesystemModelOpen,
				NetworkAutoDeny: row.auto, NetworkGranted: row.granted,
				ConnectPorts: []uint16{5000, 5173, 80}, BindPorts: []uint16{5173},
			}
			if row.needsProxyField {
				in = s1ProxyInput(t, in, row.proxy)
			}
			policy := DeriveKernelPolicy(fspolicy.FSPolicy{WorkDir: filepath.Join(home, "work")}, in)
			s1AssertPortRules(t, policy, row.connect, row.bind)
		})
	}
}

func TestS1ProxyPort_SeatbeltGrantedProfile(t *testing.T) {
	home := t.TempDir()
	const proxyPort uint16 = 49157 // a high proxy listener, outside the dev/gateway ports
	in := s1ProxyInput(t, TurnPolicyInput{
		HomePath: home, Model: FilesystemModelOpen,
		NetworkAutoDeny: true, NetworkGranted: true,
		ConnectPorts: []uint16{5000, 5173}, BindPorts: []uint16{5173},
	}, proxyPort)
	policy := DeriveKernelPolicy(fspolicy.FSPolicy{WorkDir: filepath.Join(home, "work")}, in)
	profile, err := renderSeatbeltProfile(policy)
	require.NoError(t, err, "instrument: the real cross-platform Seatbelt renderer must complete")
	s1AssertSeatbeltNetwork(t, profile, []uint16{53, 80, 443, proxyPort})
}

func TestS1ProxyPort_SeatbeltControls(t *testing.T) {
	for _, granted := range []bool{false, true} {
		t.Run(fmt.Sprintf("no_proxy_granted_%t", granted), func(t *testing.T) {
			home := t.TempDir()
			policy := DeriveKernelPolicy(fspolicy.FSPolicy{WorkDir: filepath.Join(home, "work")}, TurnPolicyInput{
				HomePath: home, Model: FilesystemModelOpen,
				NetworkAutoDeny: true, NetworkGranted: granted,
			})
			profile, err := renderSeatbeltProfile(policy)
			require.NoError(t, err)
			want := []uint16{}
			if granted {
				want = []uint16{53, 80, 443}
			}
			s1AssertSeatbeltNetwork(t, profile, want)
		})
	}
}

func s1AssertSeatbeltNetwork(t *testing.T, profile string, ports []uint16) {
	t.Helper()
	tcp, udp := []string{}, []string{}
	for _, line := range strings.Split(profile, "\n") {
		if strings.HasPrefix(line, "(allow network-outbound (remote tcp ") {
			tcp = append(tcp, line)
		}
		if strings.HasPrefix(line, "(allow network-outbound (remote udp ") {
			udp = append(udp, line)
		}
	}
	wantTCP := make([]string, 0, len(ports))
	wantUDP := make([]string, 0, len(ports))
	for _, port := range ports {
		wantTCP = append(wantTCP, fmt.Sprintf("(allow network-outbound (remote tcp \"*:%d\"))", port))
		wantUDP = append(wantUDP, fmt.Sprintf("(allow network-outbound (remote udp \"*:%d\"))", port))
	}
	require.ElementsMatch(t, wantTCP, tcp, "H-00: the rendered profile must let curl dial the proxy, not just the destination's :443")
	require.ElementsMatch(t, wantUDP, udp, "port policy remains transport-consistent")
	require.Contains(t, profile, "(deny network*)", "the renderer keeps default-deny")
	require.NotContains(t, profile, "(allow network-bind", "Auto grants no listener rights")
	require.NotContains(t, profile, "(allow network-outbound)\n", "no blanket outbound bypass")
}
