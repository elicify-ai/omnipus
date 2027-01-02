package gateway

// From the repository root:
// heavy env CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -v -parallel 12 -timeout 4m -run '^TestMCPRemoteSettingsDeadline$' ./pkg/gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

const (
	remoteSettingsPath = "/api/v1/mcp-servers"
	// The 10 s probe and 15 s live-connect limits each allow 2 s for the
	// attempt to be cut off and 2 s of scheduling margin on a busy machine.
	remoteTestDeadline       = 14 * time.Second
	remoteEnableDeadline     = 19 * time.Second
	remoteChangeDeadline     = 27 * time.Second // 25 s for overlapping changes, plus 2 s scheduling margin
	remoteStartupBudget      = 19 * time.Second // 15 s connect, 2 s cutoff, 2 s to observe startup status
	remoteSocketBudget       = 14 * time.Second // 10 s probe, 2 s cutoff, 2 s to observe socket closure
	remoteControlBudget      = 3 * time.Second
	remoteFirstRequestBudget = 10 * time.Second
	remoteStatusPoll         = 10 * time.Millisecond
	remoteSettingsChild      = "OMNIPUS_TEST_REMOTE_SETTINGS_CASE"
	remoteSettingsReply      = "connected server answered"
)

func TestMCPRemoteSettingsDeadline(t *testing.T) {
	rows := []struct {
		name string
		run  func(*testing.T, string)
	}{
		{"test_reports_failure", func(t *testing.T, kind string) { remoteTestReportsFailure(t, kind, false) }},
		{"retry_reports_failure", func(t *testing.T, kind string) { remoteTestReportsFailure(t, kind, true) }},
		{"enable_saves_and_reports_error", remoteEnableSavesAndReportsError},
		{"add_healthy_while_connecting", remoteAddHealthyWhileConnecting},
		{"disable_while_connecting", remoteDisableWhileConnecting},
		{"startup_reports_each_server", remoteStartupReportsEachServer},
		{"attempt_closes_sockets", remoteAttemptClosesSockets},
	}
	for _, row := range rows {
		for _, kind := range []string{"http", "sse"} {
			t.Run(row.name+"/"+kind, func(t *testing.T) {
				if os.Getenv(remoteSettingsChild) == t.Name() {
					started := time.Now()
					defer func() { t.Logf("case elapsed: %s", time.Since(started)) }()
					row.run(t, kind)
					return
				}
				t.Parallel()
				remoteRunSettingsChild(t)
			})
		}
	}
}

// A gateway fixture owns its environment and config, so each parallel case
// gets a fresh test process. The outer deadline also covers a stuck cleanup.
func remoteRunSettingsChild(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 39*time.Second)
	defer cancel()
	parts := strings.Split(t.Name(), "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.v", "-test.timeout=38s", "-test.run="+strings.Join(parts, "/"))
	cmd.Env = append(os.Environ(), remoteSettingsChild+"="+t.Name())
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s:\n%s", t.Name(), output)
	require.Contains(t, string(output), "--- PASS: "+t.Name()+" (", "child must run this exact case:\n%s", output)
	t.Logf("%s", output)
}

// Test and Retry both use POST /test. Retry starts from a real recorded error.
func remoteTestReportsFailure(t *testing.T, kind string, retry bool) {
	h := newRemoteSettingsHarness(t)
	peer := h.silentPeer(!retry)
	h.configure(t, map[string]config.MCPServerConfig{"silent": remoteSettingsServer(kind, peer.server.URL, retry)})
	if retry {
		ctx, cancel := context.WithTimeout(t.Context(), remoteControlBudget)
		defer cancel()
		require.NoError(t, h.api.agentLoop.ReconcileMCP(ctx), "prime Retry with a prompt connection error")
		remoteRequireErrorStatus(t, h.status(t, "silent"))
		peer.silent.Store(true)
	}

	action := h.request(t, http.MethodPost, "/silent/test", nil)
	peer.requireRequest(t)
	w := action.reply(t, remoteTestDeadline, "Test/Retry did not return a failure from the silent server")
	var answer gen.McpServerTestResponse
	remoteDecodeResponse(t, w, http.StatusOK, &answer)
	require.False(t, answer.Success, "silent server was reported as working: %+v", answer)
	require.NotEmpty(t, strings.TrimSpace(answer.Message), "connection failure must explain what happened")
	require.Nil(t, answer.Tools, "a failed probe must not advertise tools")
}

func remoteEnableSavesAndReportsError(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	peer := h.silentPeer(true)
	h.configure(t, map[string]config.MCPServerConfig{"silent": remoteSettingsServer(kind, peer.server.URL, false)})
	before := h.status(t, "silent")
	require.Equal(t, gen.McpServerStatusDisconnected, before.Status)
	require.NotNil(t, before.Enabled)
	require.False(t, *before.Enabled)

	action := h.toggle(t, "silent", true)
	peer.requireRequest(t)
	w := action.reply(t, remoteEnableDeadline, "enabling a silent server did not finish saving")
	var saved gen.McpServer
	remoteDecodeResponse(t, w, http.StatusOK, &saved)
	require.Equal(t, "silent", saved.Id)
	require.NotNil(t, saved.Enabled)
	require.True(t, *saved.Enabled)
	remoteRequireErrorStatus(t, saved)
	remoteRequireErrorStatus(t, h.status(t, "silent"))
}

func remoteAddHealthyWhileConnecting(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	silent := h.silentPeer(true)
	healthy := h.healthyPeer()
	h.configure(t, map[string]config.MCPServerConfig{"silent": remoteSettingsServer(kind, silent.server.URL, false)})
	pending := h.toggle(t, "silent", true)
	silent.requireRequest(t)
	pending.requirePending(t)

	action := h.request(t, http.MethodPost, "", gen.McpServerCreate{
		Name: "healthy", Transport: gen.McpServerCreateTransport(kind), Url: &healthy.URL,
	})
	w := action.reply(t, remoteChangeDeadline, "adding a healthy server was held up by the silent one")
	var added gen.McpServer
	remoteDecodeResponse(t, w, http.StatusCreated, &added)
	require.Equal(t, "healthy", added.Id)
	require.Equal(t, gen.McpServerStatusConnected, added.Status, "add response must reflect a live connection: %+v", added)
	h.requireHealthy(t)
}

func remoteDisableWhileConnecting(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	peer := h.silentPeer(true)
	h.configure(t, map[string]config.MCPServerConfig{"silent": remoteSettingsServer(kind, peer.server.URL, true)})
	h.start(func() { _ = h.api.agentLoop.ReconcileMCP(t.Context()) })
	peer.requireRequest(t)
	open, _ := peer.sockets()
	require.Positive(t, open, "disable must start while the connection attempt is live")

	action := h.toggle(t, "silent", false)
	require.Eventually(t, func() bool {
		cfg, ok := h.api.agentLoop.MCPServersSnapshot()["silent"]
		return ok && !cfg.Enabled
	}, remoteControlBudget, remoteStatusPoll, "disable must take effect in settings without waiting for the ordinary connect timeout")
	w := action.reply(t, remoteChangeDeadline, "disabling a server was held up by its own silent connection attempt")
	var saved gen.McpServer
	remoteDecodeResponse(t, w, http.StatusOK, &saved)
	require.Equal(t, "silent", saved.Id)
	require.NotNil(t, saved.Enabled)
	require.False(t, *saved.Enabled)
	require.Equal(t, gen.McpServerStatusDisconnected, saved.Status)
	require.Nil(t, saved.StatusReason, "an intentionally disabled server is not an error")
	require.Equal(t, gen.McpServerStatusDisconnected, h.status(t, "silent").Status)
}

func remoteStartupReportsEachServer(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	silent := h.silentPeer(true)
	healthy := h.healthyPeer()
	h.configure(t, map[string]config.MCPServerConfig{
		"silent":  remoteSettingsServer(kind, silent.server.URL, true),
		"healthy": remoteSettingsServer(kind, healthy.URL, true),
	})
	started := time.Now()
	runCtx, stop := context.WithCancel(t.Context())
	defer stop()
	runResult := make(chan error, 1)
	h.start(func() { runResult <- h.api.agentLoop.Run(runCtx) })
	silent.requireRequest(t)

	timer := time.NewTimer(time.Until(started.Add(remoteStartupBudget)))
	defer timer.Stop()
	tick := time.NewTicker(remoteStatusPoll)
	defer tick.Stop()
	for {
		good := h.status(t, "healthy")
		bad := h.status(t, "silent")
		if good.Status == gen.McpServerStatusConnected && bad.Status == gen.McpServerStatusError {
			remoteRequireErrorStatus(t, bad)
			h.requireHealthy(t)
			return
		}
		select {
		case err := <-runResult:
			t.Fatalf("startup exited before publishing both server outcomes: %v", err)
		case <-timer.C:
			t.Fatalf("startup did not publish connected/error within %s: healthy=%+v silent=%+v", remoteStartupBudget, good, bad)
		case <-tick.C:
		}
	}
}

func remoteAttemptClosesSockets(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	peer := h.silentPeer(true)
	h.configure(t, map[string]config.MCPServerConfig{"silent": remoteSettingsServer(kind, peer.server.URL, false)})
	action := h.request(t, http.MethodPost, "/silent/test", nil)
	peer.requireRequest(t)
	open, accepted := peer.sockets()
	require.Positive(t, accepted, "fixture must observe a real TCP accept")
	require.Positive(t, open, "fixture must see an open socket before the deadline")

	timer := time.NewTimer(time.Until(action.started.Add(remoteSocketBudget)))
	defer timer.Stop()
	tick := time.NewTicker(remoteStatusPoll)
	defer tick.Stop()
	var response *remoteSettingsReplyRecord
	var closedSince time.Time
	lastAccepted := accepted
	for {
		select {
		case result := <-action.result:
			response = &result
		default:
		}
		open, accepted = peer.sockets()
		// Check after the handler has settled, and then check for any new
		// accepts. The gap between two requests is not closure of the attempt.
		if response == nil || open != 0 || lastAccepted != accepted {
			closedSince = time.Time{}
		} else if closedSince.IsZero() {
			closedSince = time.Now()
		} else if time.Since(closedSince) >= 100*time.Millisecond {
			var answer gen.McpServerTestResponse
			remoteDecodeResponse(t, response.recorder, http.StatusOK, &answer)
			require.False(t, answer.Success, "a closed socket is not a successful attempt")
			t.Logf("all %d accepted sockets closed by %s; no new accepts in the following 100 ms", accepted, closedSince.Sub(action.started))
			return
		}
		lastAccepted = accepted
		select {
		case <-timer.C:
			t.Fatalf("silent attempt did not settle with all TCP sockets closed within %s: open=%d accepted=%d reply=%t", remoteSocketBudget, open, accepted, response != nil)
		case <-tick.C:
		}
	}
}

func remoteRequireErrorStatus(t *testing.T, server gen.McpServer) {
	t.Helper()
	require.Equal(t, gen.McpServerStatusError, server.Status, "%s must report a connection error, not disconnected", server.Id)
	require.NotNil(t, server.StatusReason, "error status requires a reason")
	require.NotEmpty(t, strings.TrimSpace(*server.StatusReason), "error status requires a nonblank reason")
}

func remoteDecodeResponse(t *testing.T, w *httptest.ResponseRecorder, code int, out any) {
	t.Helper()
	require.Equal(t, code, w.Code, "response: %s", w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), out), "response: %s", w.Body.String())
}

type remoteSettingsHarness struct {
	api     *restAPI
	stop    chan struct{}
	servers []*httptest.Server
	workers []<-chan struct{}
}

func newRemoteSettingsHarness(t *testing.T) *remoteSettingsHarness {
	t.Helper()
	api := newTestRestAPIWithHome(t)
	api.mcpRegistry = tools.NewMCPRegistry()
	api.agentLoop.SetCentralMCPRegistries(api.mcpRegistry, nil)
	h := &remoteSettingsHarness{api: api, stop: make(chan struct{})}
	t.Cleanup(func() {
		// Force-release fixtures only after the assertions, so a failed row
		// can join its workers without the fixture supplying a false success.
		close(h.stop)
		for _, server := range h.servers {
			server.CloseClientConnections()
			server.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), remoteControlBudget)
		defer cancel()
		for _, done := range h.workers {
			select {
			case <-done:
			case <-ctx.Done():
				t.Error("gateway worker did not exit after the fixture stopped")
				return
			}
		}
	})
	return h
}

func (h *remoteSettingsHarness) start(work func()) {
	done := make(chan struct{})
	h.workers = append(h.workers, done)
	go func() {
		defer close(done)
		work()
	}()
}

func (h *remoteSettingsHarness) configure(t *testing.T, servers map[string]config.MCPServerConfig) {
	t.Helper()
	require.NoError(t, h.api.agentLoop.MutateConfig(func(cfg *config.Config) error {
		cfg.Tools.MCP.Enabled = true
		cfg.Tools.MCP.Servers = servers
		return nil
	}))
	data, err := json.Marshal(h.api.agentLoop.GetConfig())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(h.api.homePath, "config.json"), data, 0o600))
}

func remoteSettingsServer(kind, url string, enabled bool) config.MCPServerConfig {
	return config.MCPServerConfig{Type: kind, URL: url, Enabled: enabled}
}

type remoteSettingsReplyRecord struct {
	recorder *httptest.ResponseRecorder
	elapsed  time.Duration
}

type remoteSettingsAction struct {
	started time.Time
	result  <-chan remoteSettingsReplyRecord
}

func (a remoteSettingsAction) requirePending(t *testing.T) {
	t.Helper()
	select {
	case early := <-a.result:
		t.Fatalf("connection save is not pending: HTTP %d: %s", early.recorder.Code, early.recorder.Body.String())
	default:
	}
}

func (a remoteSettingsAction) reply(t *testing.T, budget time.Duration, reason string) *httptest.ResponseRecorder {
	t.Helper()
	return a.replyRecord(t, budget, reason).recorder
}

func (a remoteSettingsAction) replyRecord(t *testing.T, budget time.Duration, reason string) remoteSettingsReplyRecord {
	t.Helper()
	timer := time.NewTimer(time.Until(a.started.Add(budget)))
	defer timer.Stop()
	var result remoteSettingsReplyRecord
	select {
	case result = <-a.result:
	case <-timer.C:
		// Use the measured response time if both channels became ready
		// while the test goroutine was off-CPU.
		select {
		case result = <-a.result:
		default:
			t.Fatalf("%s within %s", reason, budget)
		}
	}
	t.Logf("HTTP %d returned after %s", result.recorder.Code, result.elapsed)
	require.LessOrEqual(t, result.elapsed, budget, "%s (response: %s)", reason, result.recorder.Body.String())
	return result
}

func (h *remoteSettingsHarness) request(t *testing.T, method, suffix string, body any) remoteSettingsAction {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		require.NoError(t, err)
	}
	r := httptest.NewRequestWithContext(t.Context(), method, remoteSettingsPath+suffix, bytes.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	out := make(chan remoteSettingsReplyRecord, 1)
	started := time.Now()
	h.start(func() {
		w := httptest.NewRecorder()
		serveMCPServersWithSnapshot(h.api, w, r)
		out <- remoteSettingsReplyRecord{recorder: w, elapsed: time.Since(started)}
	})
	return remoteSettingsAction{started: started, result: out}
}

func (h *remoteSettingsHarness) toggle(t *testing.T, name string, enabled bool) remoteSettingsAction {
	t.Helper()
	return h.request(t, http.MethodPatch, "/"+name, gen.McpServerUpdate{Enabled: &enabled})
}

func (h *remoteSettingsHarness) status(t *testing.T, name string) gen.McpServer {
	t.Helper()
	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(h.api, w, httptest.NewRequest(http.MethodGet, remoteSettingsPath, nil))
	var list []gen.McpServer
	remoteDecodeResponse(t, w, http.StatusOK, &list)
	for _, server := range list {
		if server.Id == name {
			return server
		}
	}
	t.Fatalf("server %s missing from settings: %s", name, w.Body.String())
	return gen.McpServer{}
}

func (h *remoteSettingsHarness) requireHealthy(t *testing.T) {
	t.Helper()
	server := h.status(t, "healthy")
	require.Equal(t, gen.McpServerStatusConnected, server.Status)
	require.Nil(t, server.StatusReason)
	require.Equal(t, 1, server.ToolCount)
	tool, found := h.api.mcpRegistry.Get("mcp_healthy_reply")
	require.True(t, found, "the healthy server must have a registered callable tool")
	ctx, cancel := context.WithTimeout(t.Context(), remoteControlBudget)
	defer cancel()
	result := tool.Execute(ctx, map[string]any{})
	require.NotNil(t, result)
	require.False(t, result.IsError, "healthy tool failed: %s", result.ForLLM)
	require.Equal(t, remoteSettingsReply, result.ForLLM)
}

func (h *remoteSettingsHarness) healthyPeer() *httptest.Server {
	sdk := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "healthy", Version: "1"}, nil)
	sdk.AddTool(&sdkmcp.Tool{Name: "reply", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: remoteSettingsReply}}}, nil
		})
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return sdk }, &sdkmcp.StreamableHTTPOptions{
		JSONResponse: true,
	})
	srv := httptest.NewServer(handler)
	h.servers = append(h.servers, srv)
	return srv
}

type remoteSilentPeer struct {
	server   *httptest.Server
	silent   atomic.Bool
	seen     chan struct{}
	seenOnce sync.Once
	mu       sync.Mutex
	open     map[net.Conn]struct{}
	accepted int
}

func (h *remoteSettingsHarness) silentPeer(silent bool) *remoteSilentPeer {
	peer := &remoteSilentPeer{seen: make(chan struct{}), open: make(map[net.Conn]struct{})}
	peer.silent.Store(silent)
	peer.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read to EOF so the HTTP server can detect a client closing the link.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		if !peer.silent.Load() {
			http.NotFound(w, r)
			return
		}
		peer.seenOnce.Do(func() { close(peer.seen) })
		select {
		case <-r.Context().Done():
		case <-h.stop:
		}
	}))
	peer.server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		peer.mu.Lock()
		defer peer.mu.Unlock()
		switch state {
		case http.StateNew:
			peer.open[conn] = struct{}{}
			peer.accepted++
		case http.StateClosed:
			delete(peer.open, conn)
		}
	}
	peer.server.Start()
	h.servers = append(h.servers, peer.server)
	return peer
}

func (p *remoteSilentPeer) requireRequest(t *testing.T) {
	t.Helper()
	select {
	case <-p.seen:
	case <-time.After(remoteFirstRequestBudget):
		open, accepted := p.sockets()
		t.Fatalf("silent fixture never received a request: open=%d accepted=%d", open, accepted)
	}
}

func (p *remoteSilentPeer) sockets() (open, accepted int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.open), p.accepted
}
