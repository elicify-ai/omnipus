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
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

func init() {
	if os.Getenv("NET5_SANDBOXED_TOOL") != "1" {
		return
	}
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		fmt.Fprintln(os.Stderr, "net5 child: kernel sandbox unavailable")
		os.Exit(90)
	}
	runtime.LockOSThread()
	outer := sandbox.SandboxPolicy{
		FilesystemRules: []sandbox.PathRule{
			{Path: "/", Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
		},
		NetworkUnhandled: true,
	}
	if err := backend.ApplyWithMode(outer, sandbox.ModeEnforce); err != nil {
		fmt.Fprintf(os.Stderr, "net5 child: outer apply failed: %v\n", err)
		os.Exit(90)
	}
}

func net5Confined(t *testing.T) bool {
	t.Helper()
	if os.Getenv("NET5_SANDBOXED_TOOL") == "1" {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.v", "-test.count=1", "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "NET5_SANDBOXED_TOOL=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 90 {
			t.Fatalf("BLOCKED: kernel sandbox unavailable for %s (child exit 90): %s", t.Name(), string(out))
		}
		t.Fatalf("%s confined child failed: %v\n%s", t.Name(), err, string(out))
	}
	text := string(out)
	if strings.Contains(text, "--- SKIP: "+t.Name()) {
		t.Fatalf("%s confined child skipped:\n%s", t.Name(), text)
	}
	pass := regexp.MustCompile(`(?m)^--- PASS: ` + regexp.QuoteMeta(t.Name()) + `(\s|$)`).MatchString(text)
	if !pass || strings.Contains(text, "--- FAIL: "+t.Name()) {
		t.Fatalf("%s confined child did not pass:\n%s", t.Name(), text)
	}
	return false
}

func net5RegisterBase(t *testing.T, home string) {
	t.Helper()
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			cp := old
			sandbox.RegisterTurnPolicyBase(&cp)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{
		HomePath: home,
		Model:    sandbox.FilesystemModelOpen,
	})
}

var net5SessionSeq atomic.Int64

func net5NewSessionID(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("net5-session-%d", net5SessionSeq.Add(1))
}

type net5ModeResolver struct {
	mode ShellMode
}

func (r net5ModeResolver) ResolveShellMode(context.Context, string, string) ShellMode {
	return r.mode
}

type net5ApprovalCounter struct {
	calls atomic.Int64
}

func (c *net5ApprovalCounter) RequestShellApproval(ctx context.Context, sessionID, agentID, toolName, toolCallID, turnID string, args map[string]any) (bool, string, time.Duration) {
	c.calls.Add(1)
	return false, "net5 approval fixture denies", 0
}

func (c *net5ApprovalCounter) count() int64 {
	return c.calls.Load()
}

func net5NewTool(t *testing.T, workdir string, mode ShellMode, proxy *sandbox.EgressProxy, source ProgramSource, mutate func(*ExecToolDeps)) (*ExecTool, *net5ApprovalCounter) {
	t.Helper()
	counter := &net5ApprovalCounter{}
	deps := ExecToolDeps{
		Proxy:             proxy,
		ShellMode:         net5ModeResolver{mode: mode},
		ApprovalRequester: counter,
		ApprovalGrants:    security.NewApprovalGrantStore(),
		Programs:          source,
	}
	if mutate != nil {
		mutate(&deps)
	}
	tool, err := NewExecToolWithDeps(workdir, true, nil, deps)
	if err != nil {
		t.Fatalf("fixture: create shell tool: %v", err)
	}
	return tool, counter
}

func net5Ctx(t *testing.T, workdir, sessionID string) context.Context {
	t.Helper()
	ctx := WithAgentID(context.Background(), "net5-agent")
	ctx = WithTranscriptSessionID(ctx, sessionID)
	ctx = WithTurnWorkspaceDir(ctx, workdir)
	ctx = WithWorkspaceID(ctx, "net5-ws")
	return ctx
}

func net5SetupHome(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	work := filepath.Join(home, "workspaces", "w1", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatalf("fixture: create work directory: %v", err)
	}
	t.Setenv(config.EnvHome, home)
	return home, work
}

func net5ClearProxyEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy",
		"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy", "GIT_HTTP_PROXY_AUTHMETHOD",
	}
	for _, key := range keys {
		old, ok := os.LookupEnv(key)
		k := key
		if ok {
			v := old
			t.Cleanup(func() { _ = os.Setenv(k, v) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(k) })
		}
		_ = os.Unsetenv(key)
	}
}

func net5RequirePython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatalf("BLOCKED: python3 not found for network row fixture: %v", err)
	}
}

func net5WriteFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("fixture: write %s: %v", path, err)
	}
	return path
}

func net5ProxyTokens(t *testing.T, p *sandbox.EgressProxy) []string {
	t.Helper()
	if p == nil {
		t.Fatal("BLOCKED: egress proxy is nil")
	}
	v := reflect.ValueOf(p)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		t.Fatal("BLOCKED: egress proxy is not a non-nil pointer")
	}
	elem := v.Elem()
	muField := elem.FieldByName("mu")
	runField := elem.FieldByName("runHosts")
	if !muField.IsValid() || !runField.IsValid() {
		t.Fatal("BLOCKED: egress proxy run-grant fields are not present")
	}
	mu := (*sync.Mutex)(unsafe.Pointer(muField.UnsafeAddr()))
	mu.Lock()
	defer mu.Unlock()
	if runField.Kind() != reflect.Map {
		t.Fatalf("BLOCKED: egress proxy runHosts kind = %s, want map", runField.Kind())
	}
	if runField.IsNil() {
		return nil
	}
	out := make([]string, 0, runField.Len())
	for _, key := range runField.MapKeys() {
		out = append(out, key.String())
	}
	return out
}

func net5TokenSet(tokens []string) map[string]bool {
	set := make(map[string]bool, len(tokens))
	for _, tok := range tokens {
		set[tok] = true
	}
	return set
}

func net5ProxyURL(addr, token string) *url.URL {
	u := &url.URL{Scheme: "http", Host: addr}
	if token != "" {
		u.User = url.UserPassword(token, "run")
	}
	return u
}

func net5RequestThroughProxy(t *testing.T, proxyAddr, token, target string) (int, string) {
	t.Helper()
	tr := &http.Transport{Proxy: http.ProxyURL(net5ProxyURL(proxyAddr, token)), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(target)
	if err != nil {
		t.Fatalf("fixture: proxy request to %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("fixture: read proxy response from %s: %v", target, err)
	}
	return resp.StatusCode, string(body)
}

const net5ToolsReasonInternal = "host not in egress allow-list, and its address is internal or reserved"

type net5ToolsAuditCapture struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (c *net5ToolsAuditCapture) add(e *audit.Entry) {
	if e == nil {
		return
	}
	c.mu.Lock()
	c.entries = append(c.entries, *e)
	c.mu.Unlock()
}

func (c *net5ToolsAuditCapture) snapshot() []audit.Entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]audit.Entry, len(c.entries))
	copy(out, c.entries)
	return out
}

func (c *net5ToolsAuditCapture) countEvent(event string) int {
	n := 0
	for _, e := range c.snapshot() {
		if e.Event == event {
			n++
		}
	}
	return n
}

func (c *net5ToolsAuditCapture) deniedReasons() []string {
	var out []string
	for _, e := range c.snapshot() {
		if e.Event != "egress_denied" {
			continue
		}
		reason, _ := e.Details["reason"].(string)
		out = append(out, reason)
	}
	return out
}

type net5LocalServer struct {
	hostPort string
	baseURL  string
	hits     *atomic.Int64
	mark     *atomic.Value
	ln       net.Listener
	srv      *http.Server
}

func net5StartLocalServer(t *testing.T, host string) *net5LocalServer {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("fixture: listen on %s: %v", host, err)
	}
	hits := &atomic.Int64{}
	mark := &atomic.Value{}
	mark.Store("")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mark.Store(r.Header.Get("X-Forwarded-For"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("fixture: listener address has type %T, want *net.TCPAddr", ln.Addr())
	}
	hp := net.JoinHostPort(host, strconv.Itoa(addr.Port))
	return &net5LocalServer{hostPort: hp, baseURL: "http://" + hp + "/", hits: hits, mark: mark, ln: ln, srv: srv}
}

func net5StartLocalServerOnPort(t *testing.T, host string, port int) (*net5LocalServer, bool) {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Logf("fixture: listen on %s:%d unavailable: %v; record checked without server", host, port, err)
		return nil, false
	}
	hits := &atomic.Int64{}
	mark := &atomic.Value{}
	mark.Store("")
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mark.Store(r.Header.Get("X-Forwarded-For"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	hp := net.JoinHostPort(host, strconv.Itoa(port))
	return &net5LocalServer{hostPort: hp, baseURL: "http://" + hp + "/", hits: hits, mark: mark, ln: ln, srv: srv}, true
}

type net5BgJSON struct {
	SessionID string  `json:"sessionId"`
	Status    string  `json:"status"`
	ExitCode  *int    `json:"exitCode"`
	Output    *string `json:"output"`
}

func net5BgStart(t *testing.T, tool *ExecTool, ctx context.Context, command string, timeoutSeconds int, label string) string {
	t.Helper()
	args := map[string]any{"command": command, "run_in_background": true}
	if timeoutSeconds > 0 {
		args["timeout_seconds"] = timeoutSeconds
	}
	res := tool.Execute(ctx, args)
	if res == nil || res.IsError {
		t.Fatalf("fixture: %s background start failed: %+v", label, res)
	}
	var out net5BgJSON
	if err := json.Unmarshal([]byte(res.ForLLM), &out); err != nil {
		t.Fatalf("fixture: %s background start JSON: %v (%q)", label, err, res.ForLLM)
	}
	if out.SessionID == "" {
		t.Fatalf("fixture: %s background start missing session id: %q", label, res.ForLLM)
	}
	return out.SessionID
}

func net5BgRead(t *testing.T, tool *ExecTool, ctx context.Context, sessionID, label string) (string, string) {
	t.Helper()
	res := tool.Execute(ctx, map[string]any{"action": "read", "session_id": sessionID})
	if res == nil || res.IsError {
		t.Fatalf("fixture: %s background read failed: %+v", label, res)
	}
	var out net5BgJSON
	if err := json.Unmarshal([]byte(res.ForLLM), &out); err != nil {
		t.Fatalf("fixture: %s background read JSON: %v (%q)", label, err, res.ForLLM)
	}
	text := ""
	if out.Output != nil {
		text = *out.Output
	}
	return out.Status, text
}

func net5BgWait(t *testing.T, tool *ExecTool, ctx context.Context, sessionID string, deadline time.Duration, label string) (string, string) {
	t.Helper()
	var output strings.Builder
	until := time.Now().Add(deadline)
	for time.Now().Before(until) {
		status, chunk := net5BgRead(t, tool, ctx, sessionID, label)
		output.WriteString(chunk)
		if status != string(StatusRunning) {
			_, rest := net5BgRead(t, tool, ctx, sessionID, label)
			output.WriteString(rest)
			return status, output.String()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fixture: %s background session %s did not finish in %s (output %q)", label, sessionID, deadline, output.String())
	return "", ""
}

func net5WaitProxyToken(t *testing.T, workdir, label string) string {
	t.Helper()
	path := filepath.Join(workdir, "proxy.txt")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			raw := strings.TrimSpace(string(data))
			if raw != "" {
				u, parseErr := url.Parse(raw)
				if parseErr == nil && u != nil && u.User != nil && u.User.Username() != "" {
					return u.User.Username()
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fixture: %s proxy file %s not written with a token", label, path)
	return ""
}

func net5HTTPProxyTokenFromRaw(t *testing.T, raw, addr, label string) string {
	t.Helper()
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.User == nil || u.Scheme != "http" || u.Host != addr {
		t.Fatalf("%s: the child did not receive an authenticated URL for the fixture proxy", label)
	}
	login := u.User.Username()
	if !regexp.MustCompile(`^once-[0-9a-f]{32}$`).MatchString(login) {
		t.Fatalf("%s: the child did not receive an unmasked one-time login", label)
	}
	if password, ok := u.User.Password(); !ok || password != "run" {
		t.Fatalf("%s: the child URL does not carry the fixed proxy password", label)
	}
	return login
}

func net5ReadChildSettings(t *testing.T, work string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(work, "child-settings.txt"))
	if err != nil {
		t.Fatal("could not read the child proxy settings fixture")
	}
	return string(data)
}

func net5FindInt(t *testing.T, output, prefix, label string) int {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, prefix))
		if idx := strings.IndexAny(raw, " \t\r"); idx >= 0 {
			raw = raw[:idx]
		}
		v, err := strconv.Atoi(raw)
		if err == nil {
			return v
		}
	}
	t.Fatalf("fixture: %s output has no %s line: %q", label, prefix, output)
	return 0
}

func net5ProbeScript(ports []string) string {
	return `#!/usr/bin/env python3
import os, socket
print("HTTP_PROXY=" + os.environ.get("HTTP_PROXY", ""), flush=True)
print("HTTPS_PROXY=" + os.environ.get("HTTPS_PROXY", ""), flush=True)
def connect(port):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.settimeout(0.5)
    try:
        s.connect(("127.0.0.1", port))
        return "0"
    except OSError as e:
        return str(e.errno)
    finally:
        s.close()
def bind(port):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    try:
        s.bind(("127.0.0.1", port))
        return "0"
    except OSError as e:
        return str(e.errno)
    finally:
        s.close()
for port in [` + strings.Join(ports, ", ") + `]:
    print("CONNECT %d %s" % (port, connect(port)), flush=True)
print("BIND 18001 %s" % bind(18001), flush=True)
`
}

func net5WriteProbe(t *testing.T, workdir string, ports []int) {
	t.Helper()
	binDir := filepath.Join(workdir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("fixture: create probe dir: %v", err)
	}
	portStrings := make([]string, 0, len(ports))
	for _, p := range ports {
		portStrings = append(portStrings, strconv.Itoa(p))
	}
	path := filepath.Join(binDir, "probe")
	if err := os.WriteFile(path, []byte(net5ProbeScript(portStrings)), 0o755); err != nil {
		t.Fatalf("fixture: write probe: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

type net5ProbeObs struct {
	httpProxy  string
	httpsProxy string
	connects   map[int]string
	bind       string
}

func net5ParseProbe(t *testing.T, output, label string) net5ProbeObs {
	t.Helper()
	obs := net5ProbeObs{connects: map[int]string{}}
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(line, "HTTP_PROXY="):
			obs.httpProxy = strings.TrimPrefix(line, "HTTP_PROXY=")
		case strings.HasPrefix(line, "HTTPS_PROXY="):
			obs.httpsProxy = strings.TrimPrefix(line, "HTTPS_PROXY=")
		case strings.HasPrefix(line, "CONNECT "):
			fields := strings.Fields(line)
			if len(fields) == 3 {
				if port, err := strconv.Atoi(fields[1]); err == nil {
					obs.connects[port] = fields[2]
				}
			}
		case strings.HasPrefix(line, "BIND 18001 "):
			fields := strings.Fields(line)
			if len(fields) == 3 {
				obs.bind = fields[2]
			}
		}
	}
	if obs.bind == "" {
		t.Fatalf("fixture: %s probe output missing bind result", label)
	}
	return obs
}

func TestNet5B1AutoProxyPortsAndToken(t *testing.T) {
	if !net5Confined(t) {
		return
	}
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	home, work := net5SetupHome(t)
	net5RegisterBase(t, home)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	_, portText, err := net.SplitHostPort(proxy.Addr())
	if err != nil {
		t.Fatalf("fixture: split proxy address %q: %v", proxy.Addr(), err)
	}
	proxyPort, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("fixture: proxy port %q: %v", portText, err)
	}
	allowedPorts := []int{53, 80, 443, proxyPort}
	net5WriteProbe(t, work, append(append([]int(nil), allowedPorts...), 45678))
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": `printf '%s' "$HTTP_PROXY" > child-settings.txt && probe && echo local-only`, "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatal("B1 Auto proxy command failed")
	}
	if !strings.Contains(res.ForLLM, "local-only") {
		t.Error("B1 Auto proxy output is missing local-only")
	}
	login := net5HTTPProxyTokenFromRaw(t, net5ReadChildSettings(t, work), proxy.Addr(), "B1")
	for _, shown := range []string{res.ForLLM, res.ForUser} {
		if !strings.Contains(shown, "HTTP_PROXY=http://[FILTERED]:run@"+proxy.Addr()+"\n") || strings.Contains(shown, login) {
			t.Fatal("B1: shown output did not hide the actual child login while retaining the proxy address")
		}
	}
	obs := net5ParseProbe(t, res.ForLLM, "B1")
	for _, port := range allowedPorts {
		got := obs.connects[port]
		if got == "" {
			t.Fatalf("fixture: B1 probe missing connect result for port %d", port)
		}
		if got == "13" || got == "1" {
			t.Errorf("B1 Auto proxy: connect port %d errno = %s, want allowed", port, got)
		}
	}
	if got := obs.connects[45678]; got != "13" {
		t.Errorf("B1 Auto proxy: connect port 45678 errno = %q, want 13", got)
	}
	if obs.bind != "13" {
		t.Errorf("B1 Auto proxy: bind port 18001 errno = %q, want 13", obs.bind)
	}
	if approvals.count() != 0 {
		t.Errorf("B1 Auto proxy: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B2AutoTwoCommandsDifferentTokens(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	var logins [2]string
	for i := range logins {
		res := tool.Execute(ctx, map[string]any{"command": `printf '%s' "$HTTP_PROXY" > child-settings.txt`, "timeout_seconds": 30})
		if res == nil || res.IsError || res.ExitCode == nil || *res.ExitCode != 0 {
			t.Fatalf("B2 Auto: command %d did not finish successfully", i)
		}
		logins[i] = net5HTTPProxyTokenFromRaw(t, net5ReadChildSettings(t, work), proxy.Addr(), "B2 Auto")
	}
	if logins[0] == logins[1] {
		t.Error("B2 Auto: the two commands received the same login")
	}
	if approvals.count() != 0 {
		t.Errorf("B2 Auto two commands: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B3AutoNoProxyPorts(t *testing.T) {
	if !net5Confined(t) {
		return
	}
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	home, work := net5SetupHome(t)
	net5RegisterBase(t, home)
	allowedPorts := []int{53, 80, 443}
	net5WriteProbe(t, work, append(append([]int(nil), allowedPorts...), 45678))
	tool, approvals := net5NewTool(t, work, ShellModeAuto, nil, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "probe && echo local-only", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("B3 Auto no proxy command failed: %+v", res)
	}
	if !strings.Contains(res.ForLLM, "local-only") {
		t.Errorf("B3 Auto no proxy: output = %q, want local-only", res.ForLLM)
	}
	obs := net5ParseProbe(t, res.ForLLM, "B3")
	if obs.httpProxy != "" {
		t.Errorf("B3 Auto no proxy: HTTP_PROXY = %q, want empty", obs.httpProxy)
	}
	if obs.httpsProxy != "" {
		t.Errorf("B3 Auto no proxy: HTTPS_PROXY = %q, want empty", obs.httpsProxy)
	}
	for _, port := range allowedPorts {
		got := obs.connects[port]
		if got == "" {
			t.Fatalf("fixture: B3 probe missing connect result for port %d", port)
		}
		if got == "13" || got == "1" {
			t.Errorf("B3 Auto no proxy: connect port %d errno = %s, want allowed", port, got)
		}
	}
	if got := obs.connects[45678]; got != "13" {
		t.Errorf("B3 Auto no proxy: connect port 45678 errno = %q, want 13", got)
	}
	if obs.bind != "13" {
		t.Errorf("B3 Auto no proxy: bind port 18001 errno = %q, want 13", obs.bind)
	}
	if approvals.count() != 0 {
		t.Errorf("B3 Auto no proxy: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B4AutoNamedInternalHostReaches(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	srv := net5StartLocalServer(t, "127.0.0.2")
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "named.py", `import sys, urllib.request, urllib.error
try:
    with urllib.request.urlopen(sys.argv[1], timeout=5) as r:
        print("STATUS=%d" % r.status, flush=True)
except urllib.error.HTTPError as e:
    print("STATUS=%d" % e.code, flush=True)
except Exception:
    print("STATUS=0", flush=True)
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	command := "python3 named.py " + srv.baseURL
	res := tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: B4 Auto named host command failed: %+v", res)
	}
	status := net5FindInt(t, res.ForLLM, "STATUS=", "B4 named host")
	if status != 200 {
		t.Errorf("B4 Auto named internal host: script status = %d, want 200", status)
	}
	if srv.hits.Load() != 1 {
		t.Errorf("B4 Auto named internal host: server hits = %d, want 1", srv.hits.Load())
	}
	if mark, _ := srv.mark.Load().(string); mark == "" {
		t.Errorf("B4 Auto named internal host: server hit has no proxy mark (X-Forwarded-For), want one")
	}
	if approvals.count() != 0 {
		t.Errorf("B4 Auto named internal host: approval requests = %d, want 0", approvals.count())
	}
}

func net5B5UnnamedRefused(t *testing.T, label, target, serverHost string) {
	t.Helper()
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	srv, bound := net5StartLocalServerOnPort(t, serverHost, 80)
	capture := &net5ToolsAuditCapture{}
	proxy, err := sandbox.NewEgressProxy(nil, capture.add)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	script := strings.Replace(`import os, urllib.request, urllib.error
for name in ("no_proxy", "NO_PROXY"):
    os.environ.pop(name, None)
url = TARGET_URL
try:
    with urllib.request.urlopen(url, timeout=5) as r:
        print("CODE=%d" % r.status, flush=True)
except urllib.error.HTTPError as e:
    print("CODE=%d" % e.code, flush=True)
except Exception:
    print("CODE=0", flush=True)
`, "TARGET_URL", strconv.Quote(target), 1)
	net5WriteFile(t, work, "fetch.py", script, 0o600)
	res := tool.Execute(ctx, map[string]any{"command": "python3 fetch.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: %s command failed: %+v", label, res)
	}
	status := net5FindInt(t, res.ForLLM, "CODE=", label)
	if status != 403 {
		t.Errorf("%s: script status = %d, want 403", label, status)
	}
	if bound && srv.hits.Load() != 0 {
		t.Errorf("%s: server saw %d requests, want 0", label, srv.hits.Load())
	}
	if got := capture.countEvent("egress_denied"); got != 1 {
		t.Errorf("%s: egress_denied audits = %d, want 1", label, got)
	}
	if reasons := capture.deniedReasons(); len(reasons) != 1 || reasons[0] != net5ToolsReasonInternal {
		t.Errorf("%s: egress_denied reason = %q, want %q", label, reasons, net5ToolsReasonInternal)
	}
	if got := capture.countEvent("egress_ssrf_blocked"); got != 0 {
		t.Errorf("%s: egress_ssrf_blocked audits = %d, want 0", label, got)
	}
	if got := capture.countEvent("egress_upstream_error"); got != 0 {
		t.Errorf("%s: egress_upstream_error audits = %d, want 0", label, got)
	}
	if approvals.count() != 0 {
		t.Errorf("%s: approval requests = %d, want 0", label, approvals.count())
	}
}

func TestNet5B5UnnamedAddressRefused(t *testing.T) {
	net5B5UnnamedRefused(t, "B5 unnamed address", "http://127.0.0.2:80/", "127.0.0.2")
}

func TestNet5B5UnnamedNameRefused(t *testing.T) {
	net5B5UnnamedRefused(t, "B5 unnamed name", "http://localhost:80/", "127.0.0.1")
}

func net5FindLine(t *testing.T, output, prefix, label string) string {
	t.Helper()
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	t.Fatalf("fixture: %s output has no %s line: %q", label, prefix, output)
	return ""
}

func TestNet5ScriptRefusedOtherPortText(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "refuse.py", `import urllib.request, urllib.error
try:
    with urllib.request.urlopen("http://refused.invalid:8080/", timeout=5) as r:
        print("CODE=%d" % r.status, flush=True)
        print("BODY=" + r.read().decode("utf-8", "replace").strip(), flush=True)
except urllib.error.HTTPError as e:
    print("CODE=%d" % e.code, flush=True)
    print("BODY=" + e.read().decode("utf-8", "replace").strip(), flush=True)
except Exception:
    print("CODE=0", flush=True)
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 refuse.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: refusal text script failed: %+v", res)
	}
	code := net5FindInt(t, res.ForLLM, "CODE=", "refusal text script")
	if code != 403 {
		t.Errorf("refusal text script: status = %d, want 403", code)
	}
	body := net5FindLine(t, res.ForLLM, "BODY=", "refusal text script")
	want := "Omnipus refused the connection to refused.invalid. To allow this address, add it to sandbox.egress_allow_list in config.json and restart Omnipus."
	if body != want {
		t.Errorf("refusal text script: body = %q, want %q", body, want)
	}
	if !strings.Contains(body, "refused.invalid") {
		t.Errorf("refusal text script: body = %q, want address refused.invalid", body)
	}
	if !strings.Contains(body, "sandbox.egress_allow_list") {
		t.Errorf("refusal text script: body = %q, want sandbox.egress_allow_list", body)
	}
	if approvals.count() != 0 {
		t.Errorf("refusal text script: approval requests = %d, want 0", approvals.count())
	}
}

const net5ToolsReasonNotListed = "host not in egress allow-list"

type net5CardAnswer struct {
	calls   atomic.Int64
	mu      sync.Mutex
	kinds   []string
	approve bool
	timeout bool
	reason  string
}

func (c *net5CardAnswer) RequestShellApproval(ctx context.Context, sessionID, agentID, toolName, toolCallID, turnID string, args map[string]any) (bool, string, time.Duration) {
	c.calls.Add(1)
	kind, _ := args["adr092_kind"].(string)
	c.mu.Lock()
	c.kinds = append(c.kinds, kind)
	c.mu.Unlock()
	if c.timeout {
		return false, "timeout", 0
	}
	if c.approve {
		return true, "", 0
	}
	if c.reason != "" {
		return false, c.reason, 0
	}
	return false, "user", 0
}

func (c *net5CardAnswer) count() int64 {
	return c.calls.Load()
}

func (c *net5CardAnswer) kindList() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.kinds))
	copy(out, c.kinds)
	return out
}

const net5FetchStatusTemplate = `import os, urllib.request, urllib.error
for name in ("no_proxy", "NO_PROXY"):
    os.environ.pop(name, None)
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
open("ran.txt", "w").write("ran")
try:
    with urllib.request.urlopen(TARGET_URL, timeout=5) as r:
        print("CODE=%d" % r.status, flush=True)
except urllib.error.HTTPError as e:
    print("CODE=%d" % e.code, flush=True)
except Exception:
    print("CODE=0", flush=True)
`

func net5FetchStatusScript(url string) string {
	return strings.Replace(net5FetchStatusTemplate, "TARGET_URL", strconv.Quote(url), 1)
}

func net5ReadProxyRaw(t *testing.T, workdir, label string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workdir, "proxy.txt"))
	if err != nil {
		t.Fatalf("fixture: %s read proxy.txt: %v", label, err)
	}
	return strings.TrimSpace(string(data))
}

func net5ProxyRawToken(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.User == nil {
		return ""
	}
	return u.User.Username()
}

func TestNet5B6AskAllowedNoProgramReaches(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "ask_fetch.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAsk, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 ask_fetch.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: B6 Ask allowed no program command failed: %+v", res)
	}
	status := net5FindInt(t, res.ForLLM, "CODE=", "B6 Ask allowed no program")
	if status != 502 {
		t.Errorf("B6 Ask allowed no program: script status = %d, want 502", status)
	}
	raw := net5ReadProxyRaw(t, work, "B6 Ask allowed no program")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("B6 Ask allowed no program: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
	if approvals.count() != 0 {
		t.Errorf("B6 Ask allowed no program: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B7AskProgramReachesOutside(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	srv := net5StartLocalServer(t, "127.0.0.2")
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	source := func(context.Context, []string) *programs.TurnPrograms {
		return &programs.TurnPrograms{Entries: []programs.ProgramEntry{{
			ID:           "net5-ask-program",
			Kind:         programs.KindCustom,
			DisplayName:  "Net5 Ask Program",
			ProgramWords: []string{"python3"},
			NetworkSites: []string{"127.0.0.2"},
		}}}
	}
	net5WriteFile(t, work, "ask_probe.py", `import os, sys, urllib.request, urllib.error
for name in ("no_proxy", "NO_PROXY"):
    os.environ.pop(name, None)
def status(url):
    try:
        with urllib.request.urlopen(url, timeout=5) as r:
            return r.status
    except urllib.error.HTTPError as e:
        return e.code
    except Exception:
        return 0
print("LOCAL=%d" % status(sys.argv[1]), flush=True)
print("REFUSED=%d" % status("http://refused.invalid/"), flush=True)
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAsk, proxy, source, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	command := "python3 ask_probe.py " + srv.baseURL
	res := tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: B7 Ask program command failed: %+v", res)
	}
	local := net5FindInt(t, res.ForLLM, "LOCAL=", "B7 Ask program")
	if local != 200 {
		t.Errorf("B7 Ask program: local status = %d, want 200", local)
	}
	refused := net5FindInt(t, res.ForLLM, "REFUSED=", "B7 Ask program")
	if refused != 502 {
		t.Errorf("B7 Ask program: refused.invalid status = %d, want 502", refused)
	}
	if srv.hits.Load() != 1 {
		t.Errorf("B7 Ask program: server hits = %d, want 1", srv.hits.Load())
	}
	raw := net5ReadProxyRaw(t, work, "B7 Ask program")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("B7 Ask program: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
	if approvals.count() != 0 {
		t.Errorf("B7 Ask program: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5D1AskApprovedForegroundReaches(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "d1.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 d1.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: D1 Ask approved foreground command failed: %+v", res)
	}
	status := net5FindInt(t, res.ForLLM, "CODE=", "D1 Ask approved foreground")
	if status != 502 {
		t.Errorf("D1 Ask approved foreground: script status = %d, want 502", status)
	}
	if answer.count() != 1 {
		t.Errorf("D1 Ask approved foreground: card answers = %d, want 1", answer.count())
	}
	raw := net5ReadProxyRaw(t, work, "D1 Ask approved foreground")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("D1 Ask approved foreground: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
}

func TestNet5D2AskApprovedBackgroundReaches(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "d2.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	sid := net5BgStart(t, tool, ctx, "python3 d2.py", 30, "D2 Ask approved background")
	status, out := net5BgWait(t, tool, ctx, sid, 15*time.Second, "D2 Ask approved background")
	if status != string(StatusDone) {
		t.Errorf("D2 Ask approved background: status = %q, want done", status)
	}
	code := net5FindInt(t, out, "CODE=", "D2 Ask approved background")
	if code != 502 {
		t.Errorf("D2 Ask approved background: script status = %d, want 502", code)
	}
	if answer.count() != 1 {
		t.Errorf("D2 Ask approved background: card answers = %d, want 1", answer.count())
	}
	raw := net5ReadProxyRaw(t, work, "D2 Ask approved background")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("D2 Ask approved background: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
}

func TestNet5D3AskDeniedNoRunNoLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "d3.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: false, reason: "user"}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 d3.py", "timeout_seconds": 30})
	if res == nil || !res.IsError {
		t.Fatalf("D3 Ask denied: result = %+v, want denial error", res)
	}
	if answer.count() != 1 {
		t.Errorf("D3 Ask denied: card answers = %d, want 1", answer.count())
	}
	if got := len(net5ProxyTokens(t, proxy)); got != 0 {
		t.Errorf("D3 Ask denied: proxy tokens = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(work, "ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("D3 Ask denied: command ran, want refusal (ran file err=%v)", err)
	}
}

func TestNet5D4AskNoAnswerNoRunNoLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "d4.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{timeout: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	base := net5Ctx(t, work, net5NewSessionID(t))
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	res := tool.Execute(ctx, map[string]any{"command": "python3 d4.py", "timeout_seconds": 30})
	if res == nil || !res.IsError {
		t.Errorf("D4 Ask no answer: result = %+v, want denial error", res)
	}
	if ctx.Err() != nil {
		t.Errorf("D4 Ask no answer: tool context ended (%v), want alive", ctx.Err())
	}
	if answer.count() != 1 {
		t.Errorf("D4 Ask no answer: card answers = %d, want 1", answer.count())
	}
	if got := len(net5ProxyTokens(t, proxy)); got != 0 {
		t.Errorf("D4 Ask no answer: proxy tokens = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(work, "ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("D4 Ask no answer: command ran, want refusal (ran file err=%v)", err)
	}
}

func TestNet5V1EarlierAllowNoCardOneLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "v1.py", `import os, time, urllib.request, urllib.error
for name in ("no_proxy", "NO_PROXY"):
    os.environ.pop(name, None)
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
try:
    with urllib.request.urlopen("http://refused.invalid/", timeout=5) as r:
        print("CODE=%d" % r.status, flush=True)
except urllib.error.HTTPError as e:
    print("CODE=%d" % e.code, flush=True)
except Exception:
    print("CODE=0", flush=True)
time.sleep(2)
`, 0o600)
	answer := &net5CardAnswer{approve: false, reason: "user"}
	resolved, err := shellrule.ResolveBinary("python3", os.Getenv("PATH"))
	if err != nil {
		t.Fatalf("fixture: resolve python3: %v", err)
	}
	store := security.NewApprovalGrantStore()
	sessionID := net5NewSessionID(t)
	if !store.RecordPrefixGrant(sessionID, "net5-agent", "bash", security.ShellPrefixGrant{Binary: resolved, ArgPrefix: "v1.py"}) {
		t.Fatalf("fixture: record prefix grant failed")
	}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.ApprovalGrants = store
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	ctx := net5Ctx(t, work, sessionID)
	before := net5TokenSet(net5ProxyTokens(t, proxy))
	resCh := make(chan *ToolResult, 1)
	go func() { resCh <- tool.Execute(ctx, map[string]any{"command": "python3 v1.py", "timeout_seconds": 30}) }()
	var observed []string
	var res *ToolResult
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var cur []string
		for _, tok := range net5ProxyTokens(t, proxy) {
			if !before[tok] {
				cur = append(cur, tok)
			}
		}
		if len(cur) > len(observed) {
			observed = cur
		}
		select {
		case res = <-resCh:
		default:
			time.Sleep(5 * time.Millisecond)
		}
		if res != nil {
			break
		}
	}
	if res == nil {
		t.Fatalf("V1 earlier Allow: command did not finish")
	}
	if res.IsError {
		t.Fatalf("V1 earlier Allow: command failed: %+v", res)
	}
	status := net5FindInt(t, res.ForLLM, "CODE=", "V1 earlier Allow")
	if status != 502 {
		t.Errorf("V1 earlier Allow: script status = %d, want 502", status)
	}
	if answer.count() != 0 {
		t.Errorf("V1 earlier Allow: card answers = %d, want 0", answer.count())
	}
	if len(observed) != 1 {
		t.Errorf("V1 earlier Allow: logins observed = %d, want 1", len(observed))
	}
	raw := net5ReadProxyRaw(t, work, "V1 earlier Allow")
	rawTok := net5ProxyRawToken(raw)
	if rawTok == "" {
		t.Errorf("V1 earlier Allow: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	} else if len(observed) == 1 && observed[0] != rawTok {
		t.Errorf("V1 earlier Allow: proxy login = %q, script token = %q, want same", observed[0], rawTok)
	}
	if remaining := len(net5ProxyTokens(t, proxy)); remaining != 0 {
		t.Errorf("V1 earlier Allow: proxy tokens after end = %d, want 0", remaining)
	}
}

func TestNet5V5TwoCommandsAutoOffDifferentLogins(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	tool, approvals := net5NewTool(t, work, ShellModeAsk, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	var logins [2]string
	for i := range logins {
		res := tool.Execute(ctx, map[string]any{"command": `printf '%s' "$HTTP_PROXY" > child-settings.txt`, "timeout_seconds": 30})
		if res == nil || res.IsError || res.ExitCode == nil || *res.ExitCode != 0 {
			t.Fatalf("V5 Auto off: command %d did not finish successfully", i)
		}
		logins[i] = net5HTTPProxyTokenFromRaw(t, net5ReadChildSettings(t, work), proxy.Addr(), "V5 Auto off")
	}
	if logins[0] == logins[1] {
		t.Error("V5 Auto off: the two commands received the same login")
	}
	if approvals.count() != 0 {
		t.Errorf("V5 Auto off two commands: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5V5AutoCardYesRunsWithLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "v5card.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAuto, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "git reset --hard; python3 v5card.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: V5 Auto card yes command failed: %+v", res)
	}
	if answer.count() != 1 {
		t.Errorf("V5 Auto card yes: card answers = %d, want 1", answer.count())
	}
	if kinds := answer.kindList(); len(kinds) != 1 || kinds[0] != "destructive" {
		t.Errorf("V5 Auto card yes: card kinds = %v, want [destructive]", kinds)
	}
	status := net5FindInt(t, res.ForLLM, "CODE=", "V5 Auto card yes")
	if status != 502 {
		t.Errorf("V5 Auto card yes: script status = %d, want 502", status)
	}
	raw := net5ReadProxyRaw(t, work, "V5 Auto card yes")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("V5 Auto card yes: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
}

func TestNet5V5AutoCardNoNoRunNoLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "v5card.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: false, reason: "user"}
	tool, _ := net5NewTool(t, work, ShellModeAuto, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "git reset --hard; python3 v5card.py", "timeout_seconds": 30})
	if res == nil || !res.IsError {
		t.Errorf("V5 Auto card no: result = %+v, want denial error", res)
	}
	if answer.count() != 1 {
		t.Errorf("V5 Auto card no: card answers = %d, want 1", answer.count())
	}
	if kinds := answer.kindList(); len(kinds) != 1 || kinds[0] != "destructive" {
		t.Errorf("V5 Auto card no: card kinds = %v, want [destructive]", kinds)
	}
	if got := len(net5ProxyTokens(t, proxy)); got != 0 {
		t.Errorf("V5 Auto card no: proxy tokens = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(work, "ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("V5 Auto card no: command ran, want refusal (ran file err=%v)", err)
	}
}

func TestNet5V5ScheduledRefusedNoRunNoLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "v5sched.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	const refusalReason = "auto-denied: approval needed and nobody can be asked in this run"
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	ctx = WithAutoDenyAsk(ctx, true)
	ctx = WithAskRefusalReason(ctx, refusalReason)
	res := tool.Execute(ctx, map[string]any{"command": "python3 v5sched.py", "timeout_seconds": 30})
	if res == nil || !res.IsError {
		t.Errorf("V5 scheduled: result = %+v, want refusal error", res)
	} else if !strings.Contains(res.ForLLM, refusalReason) {
		t.Errorf("V5 scheduled: refusal = %q, want reason %q", res.ForLLM, refusalReason)
	}
	if answer.count() != 0 {
		t.Errorf("V5 scheduled: card answers = %d, want 0", answer.count())
	}
	if got := len(net5ProxyTokens(t, proxy)); got != 0 {
		t.Errorf("V5 scheduled: proxy tokens = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(work, "ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("V5 scheduled: command ran, want refusal (ran file err=%v)", err)
	}
}

func TestNet5V5DenyRuleAutoOffNoRunNoLogin(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "v5deny.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionDeny, Binary: "python3", ArgPrefix: "v5deny.py"}}
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 v5deny.py", "timeout_seconds": 30})
	if res == nil || !res.IsError {
		t.Errorf("V5 deny Auto off: result = %+v, want denial error", res)
	} else if !strings.Contains(res.ForLLM, "Command blocked by operator rule") || !strings.Contains(res.ForLLM, "matched a deny rule") {
		t.Errorf("V5 deny Auto off: refusal = %q, want operator rule deny message", res.ForLLM)
	}
	if answer.count() != 0 {
		t.Errorf("V5 deny Auto off: card answers = %d, want 0", answer.count())
	}
	if got := len(net5ProxyTokens(t, proxy)); got != 0 {
		t.Errorf("V5 deny Auto off: proxy tokens = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(work, "ran.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("V5 deny Auto off: command ran, want refusal (ran file err=%v)", err)
	}
}

func TestNet5D5AskApprovedPort22Refused(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	capture := &net5ToolsAuditCapture{}
	proxy, err := sandbox.NewEgressProxy(nil, capture.add)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "d5.py", net5FetchStatusScript("http://refused.invalid:22/"), 0o600)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 d5.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: D5 Ask approved port 22 command failed: %+v", res)
	}
	code := net5FindInt(t, res.ForLLM, "CODE=", "D5 port 22")
	if code != 403 {
		t.Errorf("D5 port 22: script status = %d, want 403", code)
	}
	raw := net5ReadProxyRaw(t, work, "D5 port 22")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("D5 port 22: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
	if got := capture.countEvent("egress_denied"); got != 1 {
		t.Errorf("D5 port 22: egress_denied audits = %d, want 1", got)
	}
	if reasons := capture.deniedReasons(); len(reasons) != 1 || reasons[0] != net5ToolsReasonNotListed {
		t.Errorf("D5 port 22: egress_denied reason = %q, want %q", reasons, net5ToolsReasonNotListed)
	}
	if got := capture.countEvent("egress_ssrf_blocked"); got != 0 {
		t.Errorf("D5 port 22: egress_ssrf_blocked audits = %d, want 0", got)
	}
	if got := capture.countEvent("egress_upstream_error"); got != 0 {
		t.Errorf("D5 port 22: egress_upstream_error audits = %d, want 0", got)
	}
	if answer.count() != 1 {
		t.Errorf("D5 port 22: card answers = %d, want 1", answer.count())
	}
}

func TestNet5D6BashAllowAutoOffNoCardReaches(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "d6.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: false, reason: "should not ask"}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 d6.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: D6 bash Allow command failed: %+v", res)
	}
	code := net5FindInt(t, res.ForLLM, "CODE=", "D6 bash Allow")
	if code != 502 {
		t.Errorf("D6 bash Allow: script status = %d, want 502", code)
	}
	if answer.count() != 0 {
		t.Errorf("D6 bash Allow: card answers = %d, want 0", answer.count())
	}
	raw := net5ReadProxyRaw(t, work, "D6 bash Allow")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("D6 bash Allow: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
}

func TestNet5D7AllowRuleAutoOffNoCardReaches(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	net5WriteFile(t, work, "d7.py", net5FetchStatusScript("http://refused.invalid/"), 0o600)
	answer := &net5CardAnswer{approve: false, reason: "should not ask"}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAllow, Binary: "python3"}}
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 d7.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: D7 allow rule command failed: %+v", res)
	}
	code := net5FindInt(t, res.ForLLM, "CODE=", "D7 allow rule")
	if code != 502 {
		t.Errorf("D7 allow rule: script status = %d, want 502", code)
	}
	if answer.count() != 0 {
		t.Errorf("D7 allow rule: card answers = %d, want 0", answer.count())
	}
	raw := net5ReadProxyRaw(t, work, "D7 allow rule")
	if net5ProxyRawToken(raw) == "" {
		t.Errorf("D7 allow rule: HTTP_PROXY carries no token, want one (raw=%q)", raw)
	}
}

func TestNet5B8GodModeNoTokenNoProxy(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	source := func(context.Context, []string) *programs.TurnPrograms {
		return &programs.TurnPrograms{Entries: []programs.ProgramEntry{{
			ID:           "net5-god-program",
			Kind:         programs.KindCustom,
			DisplayName:  "Net5 God Program",
			ProgramWords: []string{"printf"},
			NetworkSites: []string{"127.0.0.2"},
		}}}
	}
	tool, approvals := net5NewTool(t, work, ShellModeGod, proxy, source, func(deps *ExecToolDeps) {
		deps.GodMode = true
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	command := `sleep 2; printf 'HTTP=[%s] HTTPS=[%s]\n' "$HTTP_PROXY" "$HTTPS_PROXY"`
	before := net5TokenSet(net5ProxyTokens(t, proxy))
	resCh := make(chan *ToolResult, 1)
	go func() { resCh <- tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30}) }()
	observed := 0
	var res *ToolResult
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		seen := 0
		for _, tok := range net5ProxyTokens(t, proxy) {
			if !before[tok] {
				seen++
			}
		}
		if seen > observed {
			observed = seen
		}
		select {
		case res = <-resCh:
		default:
			time.Sleep(5 * time.Millisecond)
		}
		if res != nil {
			break
		}
	}
	if res == nil {
		t.Fatalf("fixture: B8 God mode command did not finish")
	}
	if res.IsError {
		t.Fatalf("fixture: B8 God mode command failed: %+v", res)
	}
	if !strings.Contains(res.ForLLM, "HTTP=[]") || !strings.Contains(res.ForLLM, "HTTPS=[]") {
		t.Errorf("B8 God mode: output = %q, want HTTP=[] and HTTPS=[]", res.ForLLM)
	}
	if remaining := len(net5ProxyTokens(t, proxy)); remaining > observed {
		observed = remaining
	}
	if observed != 0 {
		t.Errorf("B8 God mode: proxy tokens = %d, want 0", observed)
	}
	if approvals.count() != 0 {
		t.Errorf("B8 God mode: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B9DenyRuleRefusedNoToken(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, func(deps *ExecToolDeps) {
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionDeny, Binary: "echo", ArgPrefix: "blocked"}}
	})
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "echo blocked", "timeout_seconds": 30})
	if res == nil || !res.IsError {
		t.Fatalf("B9 deny rule: result = %+v, want error refusal", res)
	}
	if !strings.Contains(res.ForLLM, "Command blocked by operator rule") || !strings.Contains(res.ForLLM, "matched a deny rule") {
		t.Errorf("B9 deny rule: refusal = %q, want operator rule deny message", res.ForLLM)
	}
	if len(net5ProxyTokens(t, proxy)) != 0 {
		t.Errorf("B9 deny rule: proxy tokens = %d, want 0", len(net5ProxyTokens(t, proxy)))
	}
	if approvals.count() != 0 {
		t.Errorf("B9 deny rule: approval requests = %d, want 0", approvals.count())
	}
}

func net5CheckProxyEnvOutput(t *testing.T, output, addr, label string) {
	t.Helper()
	values := map[string]string{}
	keys := []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"}
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		for _, key := range keys {
			prefix := key + "="
			if strings.HasPrefix(line, prefix) {
				values[key] = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			}
		}
	}
	if len(values) != len(keys) {
		t.Fatalf("B10 %s: child output is missing proxy settings", label)
	}
	first := values[keys[0]]
	for _, key := range keys {
		value := values[key]
		net5HTTPProxyTokenFromRaw(t, value, addr, label+" "+key)
		if value != first {
			t.Errorf("B10 %s: %s differs from the first child proxy setting", label, key)
		}
	}
}

func TestNet5B10ChildProxySettingsForeground(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	command := `printf 'HTTP_PROXY=%s\nHTTPS_PROXY=%s\nhttp_proxy=%s\nhttps_proxy=%s\n' "$HTTP_PROXY" "$HTTPS_PROXY" "$http_proxy" "$https_proxy" > child-settings.txt`
	res := tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatal("B10 foreground command failed")
	}
	net5CheckProxyEnvOutput(t, net5ReadChildSettings(t, work), proxy.Addr(), "foreground")
	if approvals.count() != 0 {
		t.Errorf("B10 foreground: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B10ChildProxySettingsBackground(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	command := `printf 'HTTP_PROXY=%s\nHTTPS_PROXY=%s\nhttp_proxy=%s\nhttps_proxy=%s\nGIT_HTTP_PROXY_AUTHMETHOD=%s\n' "$HTTP_PROXY" "$HTTPS_PROXY" "$http_proxy" "$https_proxy" "$GIT_HTTP_PROXY_AUTHMETHOD" > child-settings.txt`
	sid := net5BgStart(t, tool, ctx, command, 30, "B10 background")
	status, _ := net5BgWait(t, tool, ctx, sid, 10*time.Second, "B10 background")
	if status != string(StatusDone) {
		t.Errorf("B10 background: status = %q, want done", status)
	}
	output := net5ReadChildSettings(t, work)
	net5CheckProxyEnvOutput(t, output, proxy.Addr(), "background")
	gotGitAuth := ""
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "GIT_HTTP_PROXY_AUTHMETHOD=") {
			gotGitAuth = strings.TrimSpace(strings.TrimPrefix(line, "GIT_HTTP_PROXY_AUTHMETHOD="))
		}
	}
	if gotGitAuth != "basic" {
		t.Errorf("B10 background: GIT_HTTP_PROXY_AUTHMETHOD = %q, want basic", gotGitAuth)
	}
	if approvals.count() != 0 {
		t.Errorf("B10 background: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B11ScriptOnlineForeground(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "fetch.py", `import urllib.request, urllib.error
try:
    with urllib.request.urlopen("http://refused.invalid/", timeout=5) as r:
        print("CODE=%d" % r.status, flush=True)
except urllib.error.HTTPError as e:
    print("CODE=%d" % e.code, flush=True)
except Exception:
    print("CODE=0", flush=True)
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	res := tool.Execute(ctx, map[string]any{"command": "python3 fetch.py", "timeout_seconds": 30})
	if res == nil || res.IsError {
		t.Fatalf("fixture: B11 foreground command failed: %+v", res)
	}
	code := net5FindInt(t, res.ForLLM, "CODE=", "B11 foreground")
	if code != 502 {
		t.Errorf("B11 foreground: proxy returned status %d, want 502", code)
		return
	}
	if approvals.count() != 0 {
		t.Errorf("B11 foreground: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5B11ScriptOnlineBackground(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "fetch.py", `import urllib.request, urllib.error
try:
    with urllib.request.urlopen("http://refused.invalid/", timeout=5) as r:
        print("CODE=%d" % r.status, flush=True)
except urllib.error.HTTPError as e:
    print("CODE=%d" % e.code, flush=True)
except Exception:
    print("CODE=0", flush=True)
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	sid := net5BgStart(t, tool, ctx, "python3 fetch.py", 30, "B11 background")
	status, output := net5BgWait(t, tool, ctx, sid, 10*time.Second, "B11 background")
	if status != string(StatusDone) {
		t.Errorf("B11 background: status = %q, want done", status)
	}
	code := net5FindInt(t, output, "CODE=", "B11 background")
	if code != 502 {
		t.Errorf("B11 background: proxy returned status %d, want 502", code)
		return
	}
	if approvals.count() != 0 {
		t.Errorf("B11 background: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C1ForegroundTokenEnds(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "hold.py", `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("BEGIN", flush=True)
time.sleep(4)
print("END", flush=True)
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	resCh := make(chan *ToolResult, 1)
	go func() {
		resCh <- tool.Execute(ctx, map[string]any{"command": "python3 hold.py", "timeout_seconds": 30})
	}()
	token := net5WaitProxyToken(t, work, "C1 foreground")
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 502 {
		t.Errorf("C1 foreground token while command runs: status = %d, want 502", status)
	}
	var res *ToolResult
	select {
	case res = <-resCh:
	case <-time.After(20 * time.Second):
		t.Fatalf("fixture: C1 foreground command did not finish")
	}
	if res == nil || res.IsError {
		t.Fatalf("fixture: C1 foreground command failed: %+v", res)
	}
	if !strings.Contains(res.ForLLM, "END") {
		t.Errorf("C1 foreground command output = %q, want END", res.ForLLM)
	}
	status, _ = net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 403 {
		t.Errorf("C1 foreground token after end: status = %d, want 403 (token should be refused)", status)
	}
	if approvals.count() != 0 {
		t.Errorf("C1 foreground token after end: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C5BackgroundLongRunStillOnline(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close() })
	net5WriteFile(t, work, "long.py", `import os, time, urllib.request, urllib.error
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
def code():
    try:
        with urllib.request.urlopen("http://refused.invalid/", timeout=5) as r:
            return r.status
    except urllib.error.HTTPError as e:
        return e.code
    except Exception:
        return 0
# Supply another line so the stream masker can release the complete START
# line while the process is still alive; its seven-byte buffer is not a timer.
print("START=%d\nnet5-ready" % code(), flush=True)
time.sleep(65)
print("END=%d" % code(), flush=True)
`, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	started := time.Now()
	sid := net5BgStart(t, tool, ctx, "python3 long.py", 120, "C5 background long run")
	token := net5WaitProxyToken(t, work, "C5 background long run")
	var output strings.Builder
	startSeen := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && !startSeen {
		status, chunk := net5BgRead(t, tool, ctx, sid, "C5 background long run")
		output.WriteString(chunk)
		if strings.Contains(output.String(), "START=") {
			startSeen = true
			break
		}
		if status != string(StatusRunning) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !startSeen {
		t.Fatalf("fixture: C5 background long run output missing START line: %q", output.String())
	}
	for time.Since(started) < 61*time.Second {
		time.Sleep(500 * time.Millisecond)
	}
	status, chunk := net5BgRead(t, tool, ctx, sid, "C5 background long run")
	output.WriteString(chunk)
	if status != string(StatusRunning) {
		t.Fatalf("C5 background long run: status = %q at 61s, want running", status)
	}
	code, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if code != 502 {
		t.Errorf("C5 background long run: token while command runs status = %d, want 502", code)
	}
	finalStatus, finalOutput := net5BgWait(t, tool, ctx, sid, 30*time.Second, "C5 background long run")
	output.WriteString(finalOutput)
	if finalStatus != string(StatusDone) {
		t.Errorf("C5 background long run: final status = %q, want done", finalStatus)
	}
	text := output.String()
	if !strings.Contains(text, "START=502") {
		t.Errorf("C5 background long run: output missing START=502: %q", text)
	}
	if !strings.Contains(text, "END=502") {
		t.Errorf("C5 background long run: output missing END=502: %q", text)
	}
	if elapsed := time.Since(started); elapsed < 60*time.Second {
		t.Errorf("C5 background long run: elapsed = %s, want at least 60s", elapsed)
	}
	if approvals.count() != 0 {
		t.Errorf("C5 background long run: approval requests = %d, want 0", approvals.count())
	}
}
