//go:build linux

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	previewNetworkFixtureEnv = "PREVIEW_NETWORK_FIXTURE"
	previewNetworkProgram    = "--preview-network-program"
	previewNetworkListed     = "127.0.0.1"
	previewNetworkUnlisted   = "127.0.0.2"
	previewNetworkFirstPort  = 18000
	previewNetworkLastPort   = 18999
	previewNetworkOK         = "succeeded"
	previewNetworkDenied     = "denied (EACCES)"
	previewNetworkTimeout    = 3 * time.Second
)

type previewNetworkReply struct {
	Status  int    `json:"status"`
	Body    string `json:"body"`
	Failure string `json:"failure"`
}

type previewNetworkReport struct {
	Proxy    string              `json:"proxy"`
	Listed   previewNetworkReply `json:"listed"`
	Unlisted previewNetworkReply `json:"unlisted"`
	Direct   string              `json:"direct"`
	Bind     string              `json:"bind"`
	BindPeer string              `json:"bind_peer"`
}

// The test binary doubles as the preview program. It binds first; network
// observations are made when the test reads its response, not during startup.
func init() {
	if len(os.Args) < 2 || os.Args[1] != previewNetworkProgram {
		return
	}
	if len(os.Args) != 7 {
		fmt.Fprintln(os.Stderr, "invalid preview network fixture arguments")
		os.Exit(2)
	}
	if err := runPreviewNetworkProgram(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

func runPreviewNetworkProgram(args []string) error {
	listener, err := previewNetworkListenTCP(net.JoinHostPort(previewNetworkListed, os.Getenv("PORT")))
	if err != nil {
		return err
	}
	server := &http.Server{ReadHeaderTimeout: previewNetworkTimeout, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		report := previewNetworkReport{
			Proxy:  os.Getenv("HTTP_PROXY"),
			Direct: previewNetworkConnect(args[1]),
			Bind:   previewNetworkBind(args[2]),
		}
		if args[3] != "" {
			report.BindPeer = previewNetworkBind(args[3])
		}
		// Use the child's injected setting explicitly: ordinary clients may
		// bypass proxies for loopback. Never dial an unexpected address.
		if report.Proxy != "" && report.Proxy == args[4] {
			proxyURL, parseErr := url.Parse(report.Proxy)
			if parseErr != nil {
				http.Error(w, parseErr.Error(), http.StatusInternalServerError)
				return
			}
			client := &http.Client{Timeout: previewNetworkTimeout, Transport: &http.Transport{
				Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true,
			}}
			report.Listed = previewNetworkGet(client, args[0], "/probe")
			report.Unlisted = previewNetworkGet(client, args[1], "/probe")
		}
		if encodeErr := json.NewEncoder(w).Encode(report); encodeErr != nil {
			fmt.Fprintln(os.Stderr, encodeErr)
		}
	})}
	return server.Serve(listener)
}

func previewNetworkOutcome(err error) string {
	switch {
	case err == nil:
		return previewNetworkOK
	case errors.Is(err, syscall.EACCES):
		return previewNetworkDenied
	default:
		return err.Error()
	}
}

func previewNetworkConnect(addr string) string {
	conn, err := net.DialTimeout("tcp4", addr, previewNetworkTimeout)
	if err != nil {
		return previewNetworkOutcome(err)
	}
	return previewNetworkOutcome(conn.Close())
}

func previewNetworkListenTCP(addr string) (net.Listener, error) {
	// Plain TCP on every machine, like the connections of this fixture.
	var cfg net.ListenConfig
	cfg.SetMultipathTCP(false)
	return cfg.Listen(context.Background(), "tcp4", addr)
}

func previewNetworkBind(addr string) string {
	listener, err := previewNetworkListenTCP(addr)
	if err != nil {
		return previewNetworkOutcome(err)
	}
	return previewNetworkOutcome(listener.Close())
}

func previewNetworkGet(client *http.Client, addr, path string) previewNetworkReply {
	resp, err := client.Get("http://" + addr + path)
	if err != nil {
		return previewNetworkReply{Failure: previewNetworkOutcome(err)}
	}
	body, readErr := io.ReadAll(resp.Body)
	if readErr = errors.Join(readErr, resp.Body.Close()); readErr != nil {
		return previewNetworkReply{Failure: previewNetworkOutcome(readErr)}
	}
	return previewNetworkReply{Status: resp.StatusCode, Body: string(body)}
}

func TestWebServeDevProxyEnforce(t *testing.T) {
	checkPreviewNetwork(t, sandbox.ModeEnforce, true)
}

func TestWebServeDevProxyNoProxy(t *testing.T) {
	checkPreviewNetwork(t, sandbox.ModeEnforce, false)
}

func TestWebServeDevProxyPermissive(t *testing.T) {
	checkPreviewNetwork(t, sandbox.ModePermissive, true)
}

func TestWebServeDevProxyOff(t *testing.T) {
	checkPreviewNetwork(t, sandbox.ModeOff, true)
}

func checkPreviewNetwork(t *testing.T, mode sandbox.Mode, withProxy bool) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err, "find the preview fixture binary")
	if os.Getenv(previewNetworkFixtureEnv) != "1" {
		// Each mode needs a fresh process; Landlock cannot be undone.
		cmd := exec.CommandContext(t.Context(), exe, "-test.v", "-test.count=1", "-test.run", "^"+t.Name()+"$")
		cmd.Env = []string{"PATH=/usr/bin:/bin", previewNetworkFixtureEnv + "=1"}
		out, runErr := cmd.CombinedOutput()
		t.Logf("preview network fixture:\n%s", out)
		require.NoError(t, runErr, "isolated preview network test")
		require.Contains(t, "\n"+string(out), "\n--- PASS: "+t.Name()+" (", "isolated test must run and pass")
		require.NotContains(t, string(out), "--- SKIP:")
		return
	}

	home, work, agentHome := cacheToolFixture(t)
	configurePreviewNetwork(t, home, mode)
	f := newPreviewNetworkFixture(t, withProxy)
	args := []string{exe, previewNetworkProgram, f.listedAddr, f.unlistedAddr, f.bindAddr, f.bindPeer, f.proxyURL}
	for i, arg := range args {
		args[i] = "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
	}
	cacheToolWrite(t, filepath.Join(work, "preview-network.sh"), "exec "+strings.Join(args, " ")+"\n")
	report := readPreviewNetworkReport(t, work, agentHome, f.proxy)
	assertPreviewNetwork(t, mode, f, report)
}

func configurePreviewNetwork(t *testing.T, home string, mode sandbox.Mode) {
	t.Helper()
	if mode == sandbox.ModeOff {
		require.False(t, sandbox.StartLockedConfines(), "off must not enforce a child policy")
		return
	}
	backend, ok := sandbox.NewLinuxBackend()
	if !ok || backend.ABIVersion() < 4 {
		t.Fatal("BLOCKED: Landlock ABI v4 or newer is required for the preview network fixture")
	}
	// Use the real per-spawn policy as the network boundary: the outer
	// test layer must not independently refuse the fixture endpoints.
	outer := sandbox.SandboxPolicy{
		FilesystemRules:  []sandbox.PathRule{{Path: "/", Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute}},
		NetworkUnhandled: true,
	}
	applied := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // The thread exits with its Landlock domain.
		applied <- backend.ApplyWithMode(outer, mode)
	}()
	require.NoError(t, <-applied, "BLOCKED: could not activate the requested Landlock mode")
	require.Equal(t, mode == sandbox.ModeEnforce, sandbox.StartLockedConfines(), "actual child enforcement mode")
	if mode == sandbox.ModeEnforce {
		ports := linkRuleBindPorts()
		sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{
			HomePath: home, Model: sandbox.FilesystemModelOpen, BindPorts: ports, ConnectPorts: ports,
		})
		t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	}
}

type previewNetworkFixture struct {
	listedAddr, unlistedAddr string
	bindAddr, bindPeer       string
	proxyURL                 string
	proxy                    *sandbox.EgressProxy
	listedHits, unlistedHits atomic.Int32
	auditCount               atomic.Int32
	denial                   atomic.Pointer[audit.Entry]
}

func newPreviewNetworkFixture(t *testing.T, withProxy bool) *previewNetworkFixture {
	t.Helper()
	f := &previewNetworkFixture{}
	if withProxy {
		f.startProxy(t)
	}
	f.listedAddr = startPreviewNetworkUpstream(t, net.JoinHostPort(previewNetworkListed, "0"), "listed fixture", &f.listedHits)
	// Using the same destination port on different fixture hosts makes the
	// proxy's host decision independent of the destination port.
	_, upstreamPort, err := net.SplitHostPort(f.listedAddr)
	require.NoError(t, err)
	f.unlistedAddr = startPreviewNetworkUpstream(t, net.JoinHostPort(previewNetworkUnlisted, upstreamPort), "unlisted fixture", &f.unlistedHits)
	// A successful reservation and release is the unrestricted bind control.
	spare := previewNetworkListener(t, net.JoinHostPort(previewNetworkListed, "0"))
	defer func() { require.NoError(t, spare.Close(), "release the spare bind-control port") }()
	f.bindAddr = spare.Addr().String()
	requirePreviewPortOutsideBaseline(t, f.bindAddr)
	return f
}

func (f *previewNetworkFixture) startProxy(t *testing.T) {
	t.Helper()
	proxy, err := sandbox.NewEgressProxy([]string{previewNetworkListed}, func(entry *audit.Entry) {
		f.denial.Store(entry)
		f.auditCount.Add(1)
	})
	require.NoError(t, err, "start the real loopback egress proxy")
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })
	f.proxy = proxy
	f.proxyURL = "http://" + proxy.Addr()
	requirePreviewPortOutsideBaseline(t, proxy.Addr())
	_, port, err := net.SplitHostPort(proxy.Addr())
	require.NoError(t, err)
	f.bindPeer = net.JoinHostPort(previewNetworkUnlisted, port)
	require.Equal(t, previewNetworkOK, previewNetworkBind(f.bindPeer), "proxy port must be bindable on the other fixture address")
}

func previewNetworkListener(t *testing.T, addr string) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", addr)
	require.NoError(t, err, "reserve a live fixture listener")
	return listener
}

func requirePreviewPortOutsideBaseline(t *testing.T, addr string) {
	t.Helper()
	_, text, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	port, err := strconv.ParseUint(text, 10, 16)
	require.NoError(t, err)
	require.False(t, slices.Contains(linkRuleBindPorts(), uint16(port)), "fixture port %d must be outside baseline bind/connect ports", port)
	require.False(t, slices.Contains(sandbox.DefaultConnectPorts, uint16(port)), "fixture port %d must not be a default connect port", port)
}

func startPreviewNetworkUpstream(t *testing.T, host, body string, hits *atomic.Int32) string {
	t.Helper()
	listener := previewNetworkListener(t, host)
	server := &http.Server{ReadHeaderTimeout: previewNetworkTimeout, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/probe" {
			hits.Add(1)
		}
		_, writeErr := io.WriteString(w, body)
		if writeErr != nil {
			fmt.Fprintln(os.Stderr, writeErr)
		}
	})}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		require.NoError(t, server.Close())
		require.ErrorIs(t, <-done, http.ErrServerClosed)
	})
	addr := listener.Addr().String()
	requirePreviewPortOutsideBaseline(t, addr)
	client := &http.Client{Timeout: previewNetworkTimeout, Transport: &http.Transport{DisableKeepAlives: true}}
	require.Equal(t, previewNetworkReply{Status: http.StatusOK, Body: body}, previewNetworkGet(client, addr, "/control"), "unsandboxed fixture must answer")
	return addr
}

func readPreviewNetworkReport(t *testing.T, work, agentHome string, proxy *sandbox.EgressProxy) previewNetworkReport {
	t.Helper()
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	const command = "sh preview-network.sh"
	tool := NewWebServeTool(agentHome, "self", testGetConfig("http://127.0.0.1:5001", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{previewNetworkFirstPort, previewNetworkLastPort}, Tier3Commands: []string{command}}, proxy, nil, 60, 86400)
	result := tool.Execute(cacheToolContext(work), map[string]any{"path": ".", "command": command})
	require.NotNil(t, result)
	if result.IsError {
		log, logErr := os.ReadFile(filepath.Join(work, ".dev-server.log"))
		t.Fatalf("preview must start before measuring its network: %s\nchild log: %s (read error: %v)", result.ForLLM, log, logErr)
	}
	var started struct {
		Kind string `json:"kind"`
		Port int    `json:"port"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &started))
	require.Equal(t, "dev", started.Kind)
	require.GreaterOrEqual(t, started.Port, previewNetworkFirstPort)
	require.LessOrEqual(t, started.Port, previewNetworkLastPort)
	client := &http.Client{Timeout: 4 * previewNetworkTimeout, Transport: &http.Transport{DisableKeepAlives: true}}
	response := previewNetworkGet(client, net.JoinHostPort(previewNetworkListed, strconv.Itoa(started.Port)), "/")
	require.Empty(t, response.Failure, "read live preview observation")
	require.Equal(t, http.StatusOK, response.Status, "preview observation response: %s", response.Body)
	var report previewNetworkReport
	require.NoError(t, json.Unmarshal([]byte(response.Body), &report))
	return report
}

func assertPreviewNetwork(t *testing.T, mode sandbox.Mode, f *previewNetworkFixture, report previewNetworkReport) {
	t.Helper()
	t.Run("proxy_setting", func(t *testing.T) {
		require.Equal(t, f.proxyURL, report.Proxy)
	})
	wantSocket := previewNetworkOK
	if mode == sandbox.ModeEnforce {
		wantSocket = previewNetworkDenied
	}
	t.Run("unrelated_connect", func(t *testing.T) {
		require.Equal(t, wantSocket, report.Direct, "direct connection to the live unlisted fixture")
	})
	t.Run("unrelated_listen", func(t *testing.T) {
		require.Equal(t, wantSocket, report.Bind, "bind to the preflighted unrelated port")
	})
	if f.proxy == nil {
		return
	}
	t.Run("proxy_port_listen", func(t *testing.T) {
		require.Equal(t, wantSocket, report.BindPeer, "bind to the proxy port on a free address")
	})
	t.Run("listed_host", func(t *testing.T) {
		require.Empty(t, report.Listed.Failure, "listed host proxy request: %s", report.Listed.Failure)
		require.Equal(t, previewNetworkReply{Status: http.StatusOK, Body: "listed fixture"}, report.Listed)
		require.EqualValues(t, 1, f.listedHits.Load(), "listed upstream request count")
	})
	t.Run("unlisted_host", func(t *testing.T) {
		require.Empty(t, report.Unlisted.Failure, "unlisted host proxy request: %s", report.Unlisted.Failure)
		require.Equal(t, http.StatusForbidden, report.Unlisted.Status)
		require.Zero(t, f.unlistedHits.Load(), "unlisted upstream request count")
		require.EqualValues(t, 1, f.auditCount.Load(), "one refusal, no other proxy audit event")
		entry := f.denial.Load()
		require.NotNil(t, entry)
		require.Equal(t, "egress_denied", entry.Event)
		require.Equal(t, audit.DecisionDeny, entry.Decision)
		require.Equal(t, previewNetworkUnlisted, entry.Details["host"])
	})
}
