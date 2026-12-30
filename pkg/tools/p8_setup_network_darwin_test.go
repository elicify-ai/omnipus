//go:build darwin

package tools

// P8 §4/§8.1 T-PX-5/6. This wraps real children in their actual setup policy.
// Only PyPI's DNS/TLS upstream is a loopback fixture; the proxy is never mocked.
import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

type p8NetworkResult struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// The local upstream serves the requested PyPI name, not httptest's example.com.
// Its per-test private key remains in memory; the client trusts only this fixture.
func p8PyPICertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		DNSNames: []string{"pypi.org"},
		IsCA:     true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func p8SetupNetworkChild() {
	mode, addr := os.Getenv("P8_NET_CHILD"), os.Getenv("P8_NET_ADDR")
	out := p8NetworkResult{}
	conn, err := net.DialTimeout(map[string]string{"tcp": "tcp", "udp": "udp", "proxy": "tcp"}[mode], addr, 2*time.Second)
	if err == nil {
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		switch mode {
		case "tcp":
			out.OK = true
		case "udp":
			_, err = conn.Write([]byte("p8-udp"))
			out.OK = err == nil
		case "proxy":
			req, _ := http.NewRequest(http.MethodGet, "https://pypi.org/", nil)
			err = req.WriteProxy(conn)
			if err == nil {
				var response *http.Response
				response, err = http.ReadResponse(bufio.NewReader(conn), req)
				if err == nil {
					defer response.Body.Close()
					out.Status = response.StatusCode
					var body []byte
					body, err = io.ReadAll(response.Body)
					out.Body = string(body)
					out.OK = err == nil
				}
			}
		}
	}
	if err != nil {
		out.Error = err.Error()
	}
	_ = json.NewEncoder(os.Stdout).Encode(out)
	os.Exit(0)
}

func p8RunSetupNetworkChild(t *testing.T, lim sandbox.Limits, env []string, mode, addr string) p8NetworkResult {
	t.Helper()
	backend := sandbox.NewSeatbeltBackend()
	if !backend.Available() {
		t.Fatal("BLOCKED: real macOS Seatbelt unavailable — required by P8 T-PX-5/6")
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestP8SetupNetworkKernel$")
	cmd.Dir = lim.WorkspaceDir
	cmd.Env = append(env, "P8_NET_CHILD="+mode, "P8_NET_ADDR="+addr)
	require.NotNil(t, lim.KernelPolicy, "instrument: real setup derivation must supply a policy")
	require.NoError(t, backend.ApplyToCmd(cmd, *lim.KernelPolicy))
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, "child wrapper failed: %s", data)
	var result p8NetworkResult
	require.NoError(t, json.Unmarshal(data, &result), "child output: %s", data)
	return result
}

func TestP8SetupNetworkKernel(t *testing.T) {
	if os.Getenv("P8_NET_CHILD") != "" {
		p8SetupNetworkChild()
		return
	}
	t.Run("T-PX-5_actual_setup_policy_TCP_and_UDP_positive_and_negative", func(t *testing.T) {
		proxy, port := s1BashProxy(t)
		udp, err := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", port))
		require.NoError(t, err)
		defer udp.Close()
		for _, mode := range []string{"tcp", "udp"} {
			t.Run(mode, func(t *testing.T) {
				tool, ctx, area, work := p8SetupFixture(t, proxy, false)
				without, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
				require.NoError(t, err)
				policy := *without.KernelPolicy
				policy.ConnectPortRules = nil
				for _, rule := range without.KernelPolicy.ConnectPortRules {
					if rule.Port != port {
						policy.ConnectPortRules = append(policy.ConnectPortRules, rule)
					}
				}
				without.KernelPolicy = &policy
				denied := p8RunSetupNetworkChild(t, without, tool.setupEnv(without, area, environmentsetup.RuntimeEnv{}), mode, proxy.Addr())
				require.False(t, denied.OK, "instrument: removing the proxy rule must actually deny the child")
				require.True(t, strings.Contains(denied.Error, "operation not permitted") || strings.Contains(denied.Error, "permission denied"), denied.Error)
				with, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
				require.NoError(t, err)
				allowed := p8RunSetupNetworkChild(t, with, tool.setupEnv(with, area, environmentsetup.RuntimeEnv{}), mode, proxy.Addr())
				require.True(t, allowed.OK, "T-PX-5: live setup policy must allow %s to proxy port: %s", mode, allowed.Error)
				if mode == "udp" {
					require.NoError(t, udp.SetReadDeadline(time.Now().Add(2*time.Second)))
					data := make([]byte, 32)
					n, _, err := udp.ReadFrom(data)
					require.NoError(t, err)
					require.Equal(t, "p8-udp", string(data[:n]))
				}
			})
		}
	})
	t.Run("T-PX-6_real_proxy_default_403_custom_success_without_list_mutation", func(t *testing.T) {
		upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "pypi.org" {
				t.Errorf("expected original PyPI host, got %q", r.Host)
			}
			_, _ = io.WriteString(w, "p8-upstream-success")
		}))
		upstream.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{p8PyPICertificate(t)}}
		upstream.StartTLS()
		defer upstream.Close()
		baseTransport, ok := upstream.Client().Transport.(*http.Transport)
		require.True(t, ok, "instrument: httptest must supply its real HTTP transport")
		transport := baseTransport.Clone()
		require.NotNil(t, transport.TLSClientConfig)
		require.False(t, transport.TLSClientConfig.InsecureSkipVerify, "the proxy must retain normal certificate verification")
		require.Empty(t, transport.TLSClientConfig.ServerName, "TLS must verify the requested hostname, not a fixture override")
		_, err := upstream.Certificate().Verify(x509.VerifyOptions{DNSName: "pypi.org", Roots: transport.TLSClientConfig.RootCAs})
		require.NoError(t, err, "instrument: the fixture certificate must be trusted for the actual requested hostname")
		var hostnameError x509.HostnameError
		require.ErrorAs(t, upstream.Certificate().VerifyHostname("not-pypi.org"), &hostnameError)
		require.Equal(t, "not-pypi.org", hostnameError.Host, "instrument: an unrelated hostname must still be rejected")
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
		}
		original := http.DefaultTransport
		http.DefaultTransport = transport
		t.Cleanup(func() { http.DefaultTransport = original; transport.CloseIdleConnections() })
		defaults := []string{"registry.npmjs.org", "*.npmjs.org", "*.npmjs.com", "github.com", "raw.githubusercontent.com", "objects.githubusercontent.com", "nodejs.org"}
		configHome := t.TempDir()
		t.Setenv("OMNIPUS_HOME", configHome)
		cfgPath := filepath.Join(configHome, "config.json")
		require.NoError(t, os.WriteFile(cfgPath, []byte(fmt.Sprintf(`{"version":%d}`, config.CurrentVersion)), 0600))
		cfg, err := config.LoadConfig(cfgPath)
		require.NoError(t, err)
		require.Equal(t, defaults, cfg.Sandbox.EgressAllowList, "§6 SEC-P8-4: loaded defaults, not an unvalidated DefaultConfig value")
		for _, custom := range []bool{false, true} {
			list := append([]string(nil), defaults...)
			if custom {
				list = append(list, "pypi.org", "files.pythonhosted.org")
			}
			proxy, err := sandbox.NewEgressProxy(list, nil)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, proxy.Close()) })
			tool, ctx, area, work := p8SetupFixture(t, proxy, false)
			lim, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
			require.NoError(t, err)
			result := p8RunSetupNetworkChild(t, lim, tool.setupEnv(lim, area, environmentsetup.RuntimeEnv{}), "proxy", proxy.Addr())
			require.True(t, result.OK, "setup child must reach the real proxy: %s", result.Error)
			if custom {
				require.Equal(t, http.StatusOK, result.Status)
				require.Equal(t, "p8-upstream-success", result.Body)
			} else {
				require.Equal(t, http.StatusForbidden, result.Status)
				require.Contains(t, result.Body, "Omnipus refused the connection to pypi.org.")
			}
			require.Equal(t, list, proxy.AllowList(), "neither setup nor a request may alter the operator's list")
		}
	})
}
