package sandbox

import (
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

const (
	net5ReasonNotListed = "host not in egress allow-list"
	net5ReasonInternal  = "host not in egress allow-list, and its address is internal or reserved"
)

type net5AAuditCapture struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (c *net5AAuditCapture) add(e *audit.Entry) {
	if e == nil {
		return
	}
	c.mu.Lock()
	c.entries = append(c.entries, *e)
	c.mu.Unlock()
}

func (c *net5AAuditCapture) snapshot() []audit.Entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]audit.Entry, len(c.entries))
	copy(out, c.entries)
	return out
}

func (c *net5AAuditCapture) countEvent(event string) int {
	n := 0
	for _, e := range c.snapshot() {
		if e.Event == event {
			n++
		}
	}
	return n
}

func (c *net5AAuditCapture) deniedReasons(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, e := range c.snapshot() {
		if e.Event != "egress_denied" {
			continue
		}
		reason, ok := e.Details["reason"].(string)
		if !ok {
			t.Errorf("egress_denied reason has type %T, want string", e.Details["reason"])
		}
		out = append(out, reason)
	}
	return out
}

func net5ANewProxy(t *testing.T, allowList []string) (*EgressProxy, *net5AAuditCapture) {
	t.Helper()
	capture := &net5AAuditCapture{}
	p, err := NewEgressProxy(allowList, capture.add)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := p.Close(); closeErr != nil {
			_ = closeErr
		}
	})
	return p, capture
}

type net5AServer struct {
	hostPort string
	baseURL  string
	hits     *atomic.Int64
	ln       net.Listener
	srv      *http.Server
}

func net5AStartServer(t *testing.T, host string) *net5AServer {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("fixture: listen on %s: %v", host, err)
	}
	hits := &atomic.Int64{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		if _, writeErr := w.Write([]byte("ok")); writeErr != nil {
			_ = writeErr
		}
	})}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil {
			_ = serveErr // Shutdown ends Serve with an error.
		}
	}()
	t.Cleanup(func() {
		if closeErr := srv.Close(); closeErr != nil {
			_ = closeErr
		}
		if closeErr := ln.Close(); closeErr != nil {
			_ = closeErr // The server may already have closed the listener.
		}
	})
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("fixture: listener address has type %T, want *net.TCPAddr", ln.Addr())
	}
	hp := net.JoinHostPort(host, strconv.Itoa(addr.Port))
	return &net5AServer{hostPort: hp, baseURL: "http://" + hp + "/", hits: hits, ln: ln, srv: srv}
}

func net5ACheckRefused(t *testing.T, label string, capture *net5AAuditCapture, status int, wantReason string) {
	t.Helper()
	if status != http.StatusForbidden {
		t.Errorf("%s: status = %d, want 403", label, status)
	}
	if got := capture.countEvent("egress_denied"); got != 1 {
		t.Errorf("%s: egress_denied = %d, want 1", label, got)
	}
	if reasons := capture.deniedReasons(t); len(reasons) != 1 || reasons[0] != wantReason {
		t.Errorf("%s: egress_denied reason = %q, want %q", label, reasons, wantReason)
	}
	if got := capture.countEvent("egress_ssrf_blocked"); got != 0 {
		t.Errorf("%s: egress_ssrf_blocked = %d, want 0", label, got)
	}
	if got := capture.countEvent("egress_upstream_error"); got != 0 {
		t.Errorf("%s: egress_upstream_error = %d, want 0", label, got)
	}
}

func net5AStartServerOnPort(t *testing.T, host string, port int) (*net5AServer, bool) {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Logf("fixture: listen on %s:%d unavailable: %v; record checked without server", host, port, err)
		return nil, false
	}
	hits := &atomic.Int64{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		if _, writeErr := w.Write([]byte("ok")); writeErr != nil {
			_ = writeErr
		}
	})}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil {
			_ = serveErr // Shutdown ends Serve with an error.
		}
	}()
	t.Cleanup(func() {
		if closeErr := srv.Close(); closeErr != nil {
			_ = closeErr
		}
		if closeErr := ln.Close(); closeErr != nil {
			_ = closeErr // The server may already have closed the listener.
		}
	})
	hp := net.JoinHostPort(host, strconv.Itoa(port))
	return &net5AServer{hostPort: hp, baseURL: "http://" + hp + "/", hits: hits, ln: ln, srv: srv}, true
}

func net5AProxyURL(addr, token string) *url.URL {
	u := &url.URL{Scheme: "http", Host: addr}
	if token != "" {
		u.User = url.UserPassword(token, "probe")
	}
	return u
}

func net5AHTTP(t *testing.T, proxyAddr, token, target string) (int, string) {
	t.Helper()
	tr := &http.Transport{Proxy: http.ProxyURL(net5AProxyURL(proxyAddr, token)), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(target)
	if err != nil {
		t.Fatalf("fixture: proxy request to %s: %v", target, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("fixture: read proxy response from %s: %v", target, err)
	}
	return resp.StatusCode, string(body)
}

func net5ARawProxyRequestStatus(t *testing.T, proxyAddr, token, requestLine, hostHeader string) int {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("fixture: dial proxy %s: %v", proxyAddr, err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
	if deadlineErr := conn.SetDeadline(time.Now().Add(10 * time.Second)); deadlineErr != nil {
		t.Fatalf("fixture: set proxy connection deadline: %v", deadlineErr)
	}
	var req strings.Builder
	fmt.Fprintf(&req, "%s HTTP/1.1\r\nHost: %s\r\n", requestLine, hostHeader)
	if token != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(token + ":probe"))
		fmt.Fprintf(&req, "Proxy-Authorization: Basic %s\r\n", auth)
	}
	req.WriteString("Connection: close\r\n\r\n")
	if _, writeErr := io.WriteString(conn, req.String()); writeErr != nil {
		t.Fatalf("fixture: write proxy request: %v", writeErr)
	}
	data, readErr := io.ReadAll(conn)
	if len(data) == 0 && readErr != nil {
		t.Fatalf("fixture: read proxy response: %v", readErr)
	}
	line := strings.SplitN(string(data), "\r\n", 2)[0]
	fields := strings.Fields(line)
	if len(fields) < 2 {
		t.Fatalf("fixture: malformed proxy response %q", line)
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatalf("fixture: proxy response status %q: %v", fields[1], err)
	}
	return code
}

func net5ARawConnect(t *testing.T, proxyAddr, token, hostPort string) int {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("fixture: dial proxy %s: %v", proxyAddr, err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
	if deadlineErr := conn.SetDeadline(time.Now().Add(10 * time.Second)); deadlineErr != nil {
		t.Fatalf("fixture: set proxy connection deadline: %v", deadlineErr)
	}
	var req strings.Builder
	fmt.Fprintf(&req, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", hostPort, hostPort)
	if token != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(token + ":probe"))
		fmt.Fprintf(&req, "Proxy-Authorization: Basic %s\r\n", auth)
	}
	req.WriteString("Connection: close\r\n\r\n")
	if _, writeErr := io.WriteString(conn, req.String()); writeErr != nil {
		t.Fatalf("fixture: write CONNECT request: %v", writeErr)
	}
	data, readErr := io.ReadAll(conn)
	if len(data) == 0 && readErr != nil {
		t.Fatalf("fixture: read CONNECT response: %v", readErr)
	}
	line := strings.SplitN(string(data), "\r\n", 2)[0]
	fields := strings.Fields(line)
	if len(fields) < 2 {
		t.Fatalf("fixture: malformed CONNECT response %q", line)
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatalf("fixture: CONNECT response status %q: %v", fields[1], err)
	}
	return code
}

func TestNet5A1OutsideAddressHTTPAndHTTPS(t *testing.T) {
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-a1-outside")
	status, _ := net5AHTTP(t, p.Addr(), "net5-a1-outside", "http://refused.invalid:80/")
	if status != http.StatusBadGateway {
		t.Errorf("A1 outside HTTP: status = %d, want 502", status)
	}
	status = net5ARawConnect(t, p.Addr(), "net5-a1-outside", "refused.invalid:443")
	if status != http.StatusBadGateway {
		t.Errorf("A1 outside HTTPS: status = %d, want 502", status)
	}
	if capture.countEvent("egress_denied") != 0 {
		t.Errorf("A1 outside requests: egress_denied = %d, want 0", capture.countEvent("egress_denied"))
	}
	if capture.countEvent("egress_upstream_error") < 2 {
		t.Errorf("A1 outside requests: egress_upstream_error = %d, want at least 2", capture.countEvent("egress_upstream_error"))
	}
}

func TestNet5A2InternalAddressHTTPAndHTTPS(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")

	pWebHTTP, capWebHTTP := net5ANewProxy(t, nil)
	pWebHTTP.GrantRunOutside("net5-a2-web-http")
	status, _ := net5AHTTP(t, pWebHTTP.Addr(), "net5-a2-web-http", "http://127.0.0.2:80/")
	net5ACheckRefused(t, "A2 internal HTTP port 80", capWebHTTP, status, net5ReasonInternal)

	pWebCONNECT, capWebCONNECT := net5ANewProxy(t, nil)
	pWebCONNECT.GrantRunOutside("net5-a2-web-connect")
	status = net5ARawConnect(t, pWebCONNECT.Addr(), "net5-a2-web-connect", "127.0.0.2:443")
	net5ACheckRefused(t, "A2 internal HTTPS port 443", capWebCONNECT, status, net5ReasonInternal)

	pHighHTTP, capHighHTTP := net5ANewProxy(t, nil)
	pHighHTTP.GrantRunOutside("net5-a2-high-http")
	status, _ = net5AHTTP(t, pHighHTTP.Addr(), "net5-a2-high-http", srv.baseURL)
	net5ACheckRefused(t, "A2 internal HTTP other port", capHighHTTP, status, net5ReasonNotListed)

	pHighCONNECT, capHighCONNECT := net5ANewProxy(t, nil)
	pHighCONNECT.GrantRunOutside("net5-a2-high-connect")
	status = net5ARawConnect(t, pHighCONNECT.Addr(), "net5-a2-high-connect", srv.hostPort)
	net5ACheckRefused(t, "A2 internal HTTPS other port", capHighCONNECT, status, net5ReasonNotListed)

	if srv.hits.Load() != 0 {
		t.Errorf("A2 internal server hits = %d, want 0", srv.hits.Load())
	}
}

func TestNet5A3LoopbackNameHTTPAndHTTPS(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.1")
	_, port, err := net.SplitHostPort(srv.hostPort)
	if err != nil {
		t.Fatalf("fixture: split server address %q: %v", srv.hostPort, err)
	}
	loopbackHigh := net.JoinHostPort("localhost", port)

	pWebHTTP, capWebHTTP := net5ANewProxy(t, nil)
	pWebHTTP.GrantRunOutside("net5-a3-web-http")
	status, _ := net5AHTTP(t, pWebHTTP.Addr(), "net5-a3-web-http", "http://localhost:80/")
	net5ACheckRefused(t, "A3 loopback name HTTP port 80", capWebHTTP, status, net5ReasonInternal)

	pWebCONNECT, capWebCONNECT := net5ANewProxy(t, nil)
	pWebCONNECT.GrantRunOutside("net5-a3-web-connect")
	status = net5ARawConnect(t, pWebCONNECT.Addr(), "net5-a3-web-connect", "localhost:443")
	net5ACheckRefused(t, "A3 loopback name HTTPS port 443", capWebCONNECT, status, net5ReasonInternal)

	pHighHTTP, capHighHTTP := net5ANewProxy(t, nil)
	pHighHTTP.GrantRunOutside("net5-a3-high-http")
	status, _ = net5AHTTP(t, pHighHTTP.Addr(), "net5-a3-high-http", "http://"+loopbackHigh+"/")
	net5ACheckRefused(t, "A3 loopback name HTTP other port", capHighHTTP, status, net5ReasonNotListed)

	pHighCONNECT, capHighCONNECT := net5ANewProxy(t, nil)
	pHighCONNECT.GrantRunOutside("net5-a3-high-connect")
	status = net5ARawConnect(t, pHighCONNECT.Addr(), "net5-a3-high-connect", loopbackHigh)
	net5ACheckRefused(t, "A3 loopback name HTTPS other port", capHighCONNECT, status, net5ReasonNotListed)

	if srv.hits.Load() != 0 {
		t.Errorf("A3 loopback name server hits = %d, want 0", srv.hits.Load())
	}
}

func TestNet5A4MarkedTokenNamedHostReaches(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")
	p, _ := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-a4-marked")
	p.GrantRunHosts("net5-a4-marked", []string{"127.0.0.2"})
	status, _ := net5AHTTP(t, p.Addr(), "net5-a4-marked", srv.baseURL)
	if status != http.StatusOK {
		t.Errorf("A4 marked named host: status = %d, want 200", status)
	}
	if srv.hits.Load() != 1 {
		t.Errorf("A4 marked named host: server hits = %d, want 1", srv.hits.Load())
	}
}

func TestNet5A5StaticListAllTokensReach(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")
	p, _ := net5ANewProxy(t, []string{"127.0.0.2"})
	p.GrantRunOutside("net5-a5-marked")
	p.GrantRunHosts("net5-a5-unmarked", []string{"refused.invalid"})
	for _, token := range []string{"net5-a5-marked", "net5-a5-unmarked", ""} {
		status, _ := net5AHTTP(t, p.Addr(), token, srv.baseURL)
		if status != http.StatusOK {
			t.Errorf("A5 listed address with token %q: status = %d, want 200", token, status)
		}
	}
	if srv.hits.Load() != 3 {
		t.Errorf("A5 listed address: server hits = %d, want 3", srv.hits.Load())
	}
}

func TestNet5A6UnmarkedTokensRefused(t *testing.T) {
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunHosts("net5-a6-hosts", []string{"127.0.0.2"})
	tokens := []string{"net5-a6-hosts", "net5-a6-unknown", "net5-a6-made-up", ""}
	for _, token := range tokens {
		status, _ := net5AHTTP(t, p.Addr(), token, "http://refused.invalid:80/")
		if status != http.StatusForbidden {
			t.Errorf("A6 token %q: refused.invalid status = %d, want 403", token, status)
		}
	}
	if capture.countEvent("egress_denied") != len(tokens) {
		t.Errorf("A6 unmarked tokens: egress_denied = %d, want %d", capture.countEvent("egress_denied"), len(tokens))
	}
	if capture.countEvent("egress_upstream_error") != 0 {
		t.Errorf("A6 unmarked tokens: egress_upstream_error = %d, want 0", capture.countEvent("egress_upstream_error"))
	}
}

func TestNet5A7TwoTokensOnlyOneMarked(t *testing.T) {
	p, _ := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-marked")
	p.GrantRunHosts("net5-other", []string{"127.0.0.2"})
	status, _ := net5AHTTP(t, p.Addr(), "net5-marked", "http://refused.invalid:80/")
	if status != http.StatusBadGateway {
		t.Errorf("A7 marked token: refused.invalid status = %d, want 502", status)
	}
	status, _ = net5AHTTP(t, p.Addr(), "net5-other", "http://refused.invalid:80/")
	if status != http.StatusForbidden {
		t.Errorf("A7 other token: refused.invalid status = %d, want 403", status)
	}
}

func TestNet5A8RevokeTokenRefused(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")
	p, _ := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-a8-outside")
	status, _ := net5AHTTP(t, p.Addr(), "net5-a8-outside", "http://refused.invalid:80/")
	if status != http.StatusBadGateway {
		t.Errorf("A8 outside before revoke: status = %d, want 502", status)
	}
	p.RevokeRunToken("net5-a8-outside")
	status, _ = net5AHTTP(t, p.Addr(), "net5-a8-outside", "http://refused.invalid:80/")
	if status != http.StatusForbidden {
		t.Errorf("A8 outside after revoke: status = %d, want 403", status)
	}

	p.GrantRunOutside("net5-a8-local")
	p.GrantRunHosts("net5-a8-local", []string{"127.0.0.2"})
	status, _ = net5AHTTP(t, p.Addr(), "net5-a8-local", srv.baseURL)
	if status != http.StatusOK {
		t.Errorf("A8 named host before revoke: status = %d, want 200", status)
	}
	if srv.hits.Load() != 1 {
		t.Errorf("A8 named host before revoke: hits = %d, want 1", srv.hits.Load())
	}
	p.RevokeRunToken("net5-a8-local")
	status, _ = net5AHTTP(t, p.Addr(), "net5-a8-local", srv.baseURL)
	if status != http.StatusForbidden {
		t.Errorf("A8 named host after revoke: status = %d, want 403", status)
	}
	if srv.hits.Load() != 1 {
		t.Errorf("A8 named host after revoke: hits = %d, want 1", srv.hits.Load())
	}
	status, _ = net5AHTTP(t, p.Addr(), "net5-a8-local", "http://refused.invalid:80/")
	if status != http.StatusForbidden {
		t.Errorf("A8 outside after revoke: status = %d, want 403", status)
	}
}

func TestNet5A9RefusalText(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")
	p, capture := net5ANewProxy(t, nil)
	status, body := net5AHTTP(t, p.Addr(), "", srv.baseURL)
	if status != http.StatusForbidden {
		t.Errorf("A9 refusal status = %d, want 403", status)
	}
	want := "Omnipus refused the connection to 127.0.0.2. To allow this address, add it to sandbox.egress_allow_list in config.json and restart Omnipus."
	if got := strings.TrimRight(body, "\n"); got != want {
		t.Errorf("A9 refusal text = %q, want %q", got, want)
	}
	if capture.countEvent("egress_denied") != 1 {
		t.Errorf("A9 refusal audits: egress_denied = %d, want 1", capture.countEvent("egress_denied"))
	}
}

func TestNet5A10RunnerProxyInternalAddress(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")
	capture := &net5AAuditCapture{}
	p, err := NewRunnerEgressProxy(nil, capture.add)
	if err != nil {
		t.Fatalf("fixture: create runner egress proxy: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := p.Close(); closeErr != nil {
			_ = closeErr
		}
	})
	if !p.SSRFEnabled() {
		t.Fatalf("fixture: runner proxy SSRFEnabled = false, want true")
	}
	status, body := net5AHTTP(t, p.Addr(), "", srv.baseURL)
	if status != http.StatusForbidden {
		t.Errorf("A10 runner HTTP: status = %d, want 403", status)
	}
	wantBody := "egress_proxy: destination blocked by SSRF policy"
	if got := strings.TrimSpace(body); got != wantBody {
		t.Errorf("A10 runner HTTP body = %q, want %q", got, wantBody)
	}
	if srv.hits.Load() != 0 {
		t.Errorf("A10 runner HTTP: server hits = %d, want 0", srv.hits.Load())
	}
	if capture.countEvent("egress_ssrf_blocked") != 1 || capture.countEvent("egress_denied") != 0 {
		t.Errorf("A10 runner HTTP audits: ssrf=%d denied=%d, want 1/0", capture.countEvent("egress_ssrf_blocked"), capture.countEvent("egress_denied"))
	}

	cap2 := &net5AAuditCapture{}
	p2, err := NewRunnerEgressProxy(nil, cap2.add)
	if err != nil {
		t.Fatalf("fixture: create runner egress proxy (connect): %v", err)
	}
	t.Cleanup(func() {
		if closeErr := p2.Close(); closeErr != nil {
			_ = closeErr
		}
	})
	status = net5ARawConnect(t, p2.Addr(), "", srv.hostPort)
	if status != http.StatusForbidden {
		t.Errorf("A10 runner HTTPS: status = %d, want 403", status)
	}
	if srv.hits.Load() != 0 {
		t.Errorf("A10 runner HTTPS: server hits = %d, want 0", srv.hits.Load())
	}
	if cap2.countEvent("egress_ssrf_blocked") != 1 || cap2.countEvent("egress_denied") != 0 {
		t.Errorf("A10 runner HTTPS audits: ssrf=%d denied=%d, want 1/0", cap2.countEvent("egress_ssrf_blocked"), cap2.countEvent("egress_denied"))
	}
}

func TestNet5A11EmptyOutsideTokenRefused(t *testing.T) {
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("")
	status, _ := net5AHTTP(t, p.Addr(), "", "http://refused.invalid:80/")
	if status != http.StatusForbidden {
		t.Errorf("A11 empty outside token: status = %d, want 403", status)
	}
	if capture.countEvent("egress_denied") != 1 {
		t.Errorf("A11 empty outside token: egress_denied = %d, want 1", capture.countEvent("egress_denied"))
	}
}
