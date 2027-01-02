package gateway

// From the repository root:
// heavy env CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -v -parallel 12 -timeout 4m -run '^TestMCPRemotePartialHandshakeAndClose$' ./pkg/gateway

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
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

const (
	remoteCloseReplyBudget = 4 * time.Second      // 2 s for the remote DELETE, plus 2 s scheduling margin
	remoteListReplyBudget  = 5 * time.Second      // deadline for the whole reply after the list was sent
	remoteLiveObserve      = remoteEnableDeadline // longer than the 15 s live connect limit plus the 2 s cutoff
	remotePhasedID         = "endpoint"
)

func TestMCPRemotePartialHandshakeAndClose(t *testing.T) {
	rows := []struct {
		name string
		run  func(*testing.T, string)
	}{
		{"first_get_405_control", remoteFirstGET405},
		{"first_get_stalls_test", func(t *testing.T, kind string) { remoteFirstGETProbe(t, kind, false) }},
		{"first_get_stalls_retry", func(t *testing.T, kind string) { remoteFirstGETProbe(t, kind, true) }},
		{"first_get_stalls_live_connect", remoteFirstGETLive},
		{"first_get_does_not_block_later_add", remoteFirstGETLaterAdd},
		{"delete_stalls_after_test", func(t *testing.T, kind string) { remoteCompareCloseProbeReplies(t, kind, false) }},
		{"delete_stalls_after_retry", func(t *testing.T, kind string) { remoteCompareCloseProbeReplies(t, kind, true) }},
		{"delete_stalls_on_disable", func(t *testing.T, kind string) { remoteCloseLive(t, kind, false) }},
		{"delete_stalls_on_remove", func(t *testing.T, kind string) { remoteCloseLive(t, kind, true) }},
		{"test_cutoff_preserves_other_server_sockets", func(t *testing.T, kind string) { remoteCloseKeepsHealthySockets(t, kind, false) }},
		{"disable_preserves_other_server_sockets", func(t *testing.T, kind string) { remoteCloseKeepsHealthySockets(t, kind, true) }},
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
				remoteRunPhasedChild(t)
			})
		}
	}
}

func remoteRunPhasedChild(t *testing.T) {
	t.Helper()
	// The live case includes setup, 19 seconds of observation, the 4-second
	// close window and cleanup. Isolate the per-case gateway environment.
	ctx, cancel := context.WithTimeout(t.Context(), 62*time.Second)
	defer cancel()
	parts := strings.Split(t.Name(), "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.v", "-test.timeout=61s", "-test.run="+strings.Join(parts, "/"))
	cmd.Env = append(os.Environ(), remoteSettingsChild+"="+t.Name())
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s:\n%s", t.Name(), output)
	require.Contains(t, string(output), "--- PASS: "+t.Name()+" (", "child must run this exact case:\n%s", output)
	t.Logf("%s", output)
}

func remoteFirstGET405(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	peer := h.phasedPeer(remoteGET405, false, false)
	h.configure(t, map[string]config.MCPServerConfig{remotePhasedID: remoteSettingsServer(kind, peer.server.URL, false)})
	action := h.toggle(t, remotePhasedID, true)
	peer.requireFirstGET(t)
	var saved gen.McpServer
	remoteDecodeResponse(t, action.reply(t, remoteEnableDeadline, "405 control did not connect"), http.StatusOK, &saved)
	require.Equal(t, gen.McpServerStatusConnected, saved.Status)
	peer.initialized.wait(t, "acceptance of the initialized notification after GET 405")
	remoteRequirePhasedTool(t, h)
}

func remoteFirstGETProbe(t *testing.T, kind string, retry bool) {
	h := newRemoteSettingsHarness(t)
	peer := h.phasedPeer(remoteGETSilent, false, retry)
	remoteConfigurePhasedProbe(t, h, peer, kind, retry)
	var laterURL string
	if retry {
		laterURL = h.phasedPeer(remoteGET405, false, true).server.URL
	}
	answeredAt := remoteRequireStalledFirstGETProbe(t, h, peer, laterURL)
	peer.requireNoGoodbyeOrLateRequests(t, answeredAt)
}

func remoteRequireStalledFirstGETProbe(t *testing.T, h *remoteSettingsHarness, peer *remotePhasedPeer, laterURL string) time.Time {
	t.Helper()
	action := h.request(t, http.MethodPost, "/"+remotePhasedID+"/test", nil)
	peer.requireFirstGET(t)
	require.True(t, peer.firstGETOpen(), "the event-stream request must have a live socket")
	if laterURL != "" {
		remoteRouteLaterAttempts(t, h, laterURL)
	}
	response := action.replyRecord(t, remoteTestDeadline, "Test/Retry did not settle after the first event-stream GET stalled")
	var answer gen.McpServerTestResponse
	remoteDecodeResponse(t, response.recorder, http.StatusOK, &answer)
	require.False(t, answer.Success, "initialization without a working event stream was reported successful")
	require.NotEmpty(t, strings.TrimSpace(answer.Message), "failed handshake must explain what happened")
	require.Nil(t, answer.Tools, "a failed handshake must not advertise tools")
	peer.requireClosedBy(t, action.started.Add(remoteTestDeadline))
	return action.started.Add(response.elapsed)
}

func remoteRouteLaterAttempts(t *testing.T, h *remoteSettingsHarness, laterURL string) {
	t.Helper()
	// The in-flight attempt already captured its URL. Only a fresh config read
	// can reach the second listener, which rejects promptly without going live.
	servers := h.api.agentLoop.MCPServersSnapshot()
	endpoint, exists := servers[remotePhasedID]
	require.True(t, exists, "the stalled endpoint must still be configured")
	endpoint.URL = laterURL
	require.NoError(t, h.api.agentLoop.MutateConfig(func(cfg *config.Config) error {
		cfg.Tools.MCP.Servers[remotePhasedID] = endpoint
		return nil
	}), "route later config reads without starting another connection")
}

func remoteFirstGETLive(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	peer := h.phasedPeer(remoteGETSilent, false, false)
	later := h.phasedPeer(remoteGET405, false, true)
	healthy := h.healthyPeer()
	h.configure(t, map[string]config.MCPServerConfig{
		remotePhasedID: remoteSettingsServer(kind, peer.server.URL, false),
		"healthy":      remoteSettingsServer(kind, healthy.URL, true),
	})
	action := h.toggle(t, remotePhasedID, true)
	peer.requireFirstGET(t)
	require.True(t, peer.firstGETOpen(), "the stalled GET must have opened a socket")
	remoteRouteLaterAttempts(t, h, later.server.URL)
	response := action.replyRecord(t, remoteEnableDeadline, "enabling did not settle after the first event-stream GET stalled")
	var saved gen.McpServer
	remoteDecodeResponse(t, response.recorder, http.StatusOK, &saved)
	require.Equal(t, remotePhasedID, saved.Id)
	require.NotNil(t, saved.Enabled)
	require.True(t, *saved.Enabled)
	remoteRequireErrorStatus(t, saved)
	remoteRequireErrorStatus(t, h.status(t, remotePhasedID))
	peer.requireClosedBy(t, action.started.Add(remoteEnableDeadline))
	peer.requireNoGoodbyeOrLateRequests(t, action.started.Add(response.elapsed))
	h.requireHealthy(t)
}

func remoteFirstGETLaterAdd(t *testing.T, kind string) {
	h := newRemoteSettingsHarness(t)
	peer := h.phasedPeer(remoteGETSilent, false, false)
	healthy := h.healthyPeer()
	h.configure(t, map[string]config.MCPServerConfig{remotePhasedID: remoteSettingsServer(kind, peer.server.URL, false)})
	enabling := h.toggle(t, remotePhasedID, true)
	peer.requireFirstGET(t)
	require.True(t, peer.firstGETOpen(), "the later change must start with the first event-stream GET still open")
	enabling.requirePending(t)
	action := h.request(t, http.MethodPost, "", gen.McpServerCreate{
		Name: "healthy", Transport: gen.McpServerCreateTransport(kind), Url: &healthy.URL,
	})
	var saved gen.McpServer
	remoteDecodeResponse(t, action.reply(t, remoteChangeDeadline, "a later server add was held up by the stalled first event-stream GET"), http.StatusCreated, &saved)
	require.Equal(t, "healthy", saved.Id)
	require.Equal(t, gen.McpServerStatusConnected, saved.Status)
	h.requireHealthy(t)
}

func remoteCompareCloseProbeReplies(t *testing.T, kind string, retry bool) {
	t.Helper()
	var immediate, stalled gen.McpServerTestResponse
	controlOK := t.Run("immediate_delete_control", func(t *testing.T) {
		immediate = remoteCloseProbe(t, kind, retry, false)
	})
	stallOK := t.Run("silent_delete", func(t *testing.T) {
		stalled = remoteCloseProbe(t, kind, retry, true)
	})
	if controlOK && stallOK {
		require.Equal(t, immediate, stalled, "a delayed goodbye must not change anything the person sees")
	}
}

func remoteCloseProbe(t *testing.T, kind string, retry, silent bool) gen.McpServerTestResponse {
	t.Helper()
	started := time.Now()
	defer func() { t.Logf("probe elapsed: %s", time.Since(started)) }()
	h := newRemoteSettingsHarness(t)
	// Use a 405 for Retry's event stream so that its subsequent live reconnect
	// can be present without an unrelated live socket in the probe's count.
	getMode := remoteGETOpen
	if retry {
		getMode = remoteGET405
	}
	peer := h.phasedPeer(getMode, silent, retry)
	remoteConfigurePhasedProbe(t, h, peer, kind, retry)
	action := h.request(t, http.MethodPost, "/"+remotePhasedID+"/test", nil)
	listed := peer.listSent.wait(t, "the first tool-list reply being sent")
	deleting := peer.deleteSeen.wait(t, "the temporary session's DELETE arriving")
	require.False(t, deleting.Before(listed), "the DELETE must follow the successful list")
	deadline := listed.Add(remoteListReplyBudget)
	if byDelete := deleting.Add(remoteCloseReplyBudget); byDelete.Before(deadline) {
		deadline = byDelete
	}
	var answer gen.McpServerTestResponse
	remoteDecodeResponse(t, action.reply(t, deadline.Sub(action.started), "probe did not return its tools after closing"), http.StatusOK, &answer)
	require.True(t, answer.Success, "teardown must not turn a successful list into a user-facing error: %+v", answer)
	require.NotNil(t, answer.ToolCount)
	require.Equal(t, 1, *answer.ToolCount)
	require.NotNil(t, answer.Tools)
	require.Equal(t, []string{"reply"}, *answer.Tools)
	require.NotEmpty(t, strings.TrimSpace(answer.Message), "the probe must return its connection summary")
	peer.requireClosedBy(t, deadline)
	if retry {
		remoteRequirePhasedTool(t, h)
	}
	return answer
}

func remoteConfigurePhasedProbe(t *testing.T, h *remoteSettingsHarness, peer *remotePhasedPeer, kind string, retry bool) {
	t.Helper()
	h.configure(t, map[string]config.MCPServerConfig{remotePhasedID: remoteSettingsServer(kind, peer.server.URL, retry)})
	if retry {
		ctx, cancel := context.WithTimeout(t.Context(), remoteControlBudget)
		defer cancel()
		require.NoError(t, h.api.agentLoop.ReconcileMCP(ctx), "prime Retry with a prompt connection error")
		remoteRequireErrorStatus(t, h.status(t, remotePhasedID))
		peer.reject.Store(false)
	}
}

func remoteCloseLive(t *testing.T, kind string, remove bool) {
	h := newRemoteSettingsHarness(t)
	peer := h.phasedPeer(remoteGETOpen, true, false)
	h.configure(t, map[string]config.MCPServerConfig{remotePhasedID: remoteSettingsServer(kind, peer.server.URL, false)})
	var saved gen.McpServer
	remoteDecodeResponse(t, h.toggle(t, remotePhasedID, true).reply(t, remoteEnableDeadline, "healthy setup did not connect"), http.StatusOK, &saved)
	require.Equal(t, gen.McpServerStatusConnected, saved.Status)
	peer.requireFirstGET(t)
	peer.initialized.wait(t, "acceptance of the initialized notification")
	if !remoteWaitUntil(t.Context(), remoteLiveObserve) {
		t.Fatal("case canceled before the live observation interval")
	}
	remoteRequirePhasedTool(t, h)
	require.True(t, peer.firstGETOpen(), "the established event stream must still be open")
	require.False(t, peer.deleteSeen.observed(), "the live session must not have been closed by the connect limit")

	remoteChangeAndRequireClosed(t, h, peer, remove)
}

func remoteChangeAndRequireClosed(t *testing.T, h *remoteSettingsHarness, peer *remotePhasedPeer, remove bool) {
	t.Helper()
	var action remoteSettingsAction
	if remove {
		action = h.request(t, http.MethodDelete, "/"+remotePhasedID, nil)
	} else {
		action = h.toggle(t, remotePhasedID, false)
	}
	deleting := peer.deleteSeen.wait(t, "the standing session's DELETE arriving")
	deadline := deleting.Add(remoteCloseReplyBudget)
	w := action.reply(t, deadline.Sub(action.started), "changing settings was held up by the standing session's DELETE")
	if remove {
		switch w.Code {
		case http.StatusOK:
			var removed map[string]string
			remoteDecodeResponse(t, w, http.StatusOK, &removed)
			require.Equal(t, map[string]string{"status": "removed", "id": remotePhasedID}, removed)
		case http.StatusNoContent:
			require.Empty(t, w.Body.String(), "204 must not contain a cleanup message")
		default:
			t.Fatalf("expected successful removal (HTTP 200 or 204), got %d: %s", w.Code, w.Body.String())
		}
		require.NotContains(t, h.api.agentLoop.MCPServersSnapshot(), remotePhasedID, "removed configuration must no longer be present")
	} else {
		var disabled gen.McpServer
		remoteDecodeResponse(t, w, http.StatusOK, &disabled)
		require.Equal(t, remotePhasedID, disabled.Id)
		require.NotNil(t, disabled.Enabled)
		require.False(t, *disabled.Enabled)
		require.Equal(t, gen.McpServerStatusDisconnected, disabled.Status)
		require.Nil(t, disabled.StatusReason, "an intentional disable must not report a connection error")
	}
	status, _, _ := h.api.agentLoop.MCPServerStatus(remotePhasedID)
	require.Equal(t, "disconnected", status)
	_, registered := h.api.mcpRegistry.Get("mcp_endpoint_reply")
	require.False(t, registered, "a tool from the closed session must no longer be registered")
	peer.requireClosedBy(t, deadline)
}

func remoteCloseKeepsHealthySockets(t *testing.T, kind string, disable bool) {
	h := newRemoteSettingsHarness(t)
	healthy := h.newPhasedPeer(remoteGETOpen, false, false, true)
	mode := remoteGETSilent
	if disable {
		mode = remoteGETOpen
	}
	endpoint := h.phasedPeer(mode, disable, false)
	h.configure(t, map[string]config.MCPServerConfig{
		"healthy":      remoteSettingsServer(kind, healthy.server.URL, false),
		remotePhasedID: remoteSettingsServer(kind, endpoint.server.URL, false),
	})
	remoteEnableIsolationPeer(t, h, "healthy", healthy)
	if disable {
		remoteEnableIsolationPeer(t, h, remotePhasedID, endpoint)
	}
	h.requireHealthy(t)
	before := healthy.requireIdleToolSocket(t)

	if disable {
		remoteChangeAndRequireClosed(t, h, endpoint, false)
	} else {
		remoteRequireStalledFirstGETProbe(t, h, endpoint, "")
	}
	// Observe for a full second after the Settings action and its socket checks.
	require.True(t, remoteWaitUntil(t.Context(), time.Second), "case canceled during socket observation")
	after := healthy.isolationSnapshot()
	before.requirePreserved(t, after)
	require.Equal(t, before.toolCalls, after.toolCalls, "no new tool call should be needed to keep the healthy socket open through the action")
	require.Equal(t, http.StateIdle, after.toolState, "healthy tool socket must still be idle before reuse")

	h.requireHealthy(t)
	reused := healthy.isolationSnapshot()
	before.requirePreserved(t, reused)
	require.Equal(t, after.toolCalls+1, reused.toolCalls, "the next healthy tool call must reach the fixture exactly once")
	require.Equal(t, after.accepted, reused.accepted, "the next healthy tool call must not open another socket")
	t.Logf("healthy TCP stream and idle socket survived; tool reused its socket (%d total accepted)", reused.accepted)
}

func remoteEnableIsolationPeer(t *testing.T, h *remoteSettingsHarness, id string, peer *remotePhasedPeer) {
	t.Helper()
	var saved gen.McpServer
	remoteDecodeResponse(t, h.toggle(t, id, true).reply(t, remoteEnableDeadline, "isolation peer did not connect: "+id), http.StatusOK, &saved)
	require.Equal(t, id, saved.Id)
	require.Equal(t, gen.McpServerStatusConnected, saved.Status, "isolation peer %q must be connected", id)
	peer.requireFirstGET(t)
	peer.initialized.wait(t, "acceptance of the initialized notification for "+id)
	require.True(t, peer.firstGETOpen(), "isolation peer %q must have an open event stream", id)
}

func remoteWaitUntil(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func remoteRequirePhasedTool(t *testing.T, h *remoteSettingsHarness) {
	t.Helper()
	status := h.status(t, remotePhasedID)
	require.Equal(t, gen.McpServerStatusConnected, status.Status)
	require.Equal(t, 1, status.ToolCount)
	tool, found := h.api.mcpRegistry.Get("mcp_endpoint_reply")
	require.True(t, found, "a working session must register the fixture tool")
	ctx, cancel := context.WithTimeout(t.Context(), remoteControlBudget)
	defer cancel()
	result := tool.Execute(ctx, map[string]any{})
	require.NotNil(t, result)
	require.False(t, result.IsError, "standing session did not answer a tool call: %s", result.ForLLM)
	require.Equal(t, remoteSettingsReply, result.ForLLM)
}

type remoteGETMode int

const (
	remoteGET405 remoteGETMode = iota
	remoteGETSilent
	remoteGETOpen
)

type remotePhaseSeen struct {
	ready chan struct{}
	once  sync.Once
	at    time.Time // published before ready closes
}

func newRemotePhaseSeen() *remotePhaseSeen {
	return &remotePhaseSeen{ready: make(chan struct{})}
}

func (s *remotePhaseSeen) mark() {
	s.markAt(time.Now())
}

func (s *remotePhaseSeen) markAt(at time.Time) {
	s.once.Do(func() {
		s.at = at
		close(s.ready)
	})
}

func (s *remotePhaseSeen) observed() bool {
	select {
	case <-s.ready:
		return true
	default:
		return false
	}
}

func (s *remotePhaseSeen) wait(t *testing.T, milestone string) time.Time {
	t.Helper()
	timer := time.NewTimer(remoteFirstRequestBudget)
	defer timer.Stop()
	select {
	case <-s.ready:
		return s.at
	case <-timer.C:
		t.Fatalf("fixture did not observe %s within %s", milestone, remoteFirstRequestBudget)
		return time.Time{}
	}
}

type remotePeerRequest struct {
	method    string
	startedAt time.Time
}

type remotePhasedPeer struct {
	server        *httptest.Server
	reject        atomic.Bool
	initSent      *remotePhaseSeen
	initialized   *remotePhaseSeen
	firstGET      *remotePhaseSeen
	listSent      *remotePhaseSeen
	deleteSeen    *remotePhaseSeen
	mu            sync.Mutex
	open          map[net.Conn]http.ConnState
	firstGETAddr  string
	accepted      int
	lastClosed    time.Time
	closed        int
	firstGETEnded bool
	toolCalls     int
	lastToolAddr  string
	requests      []remotePeerRequest
}

func (h *remoteSettingsHarness) phasedPeer(getMode remoteGETMode, silentDelete, reject bool) *remotePhasedPeer {
	return h.newPhasedPeer(getMode, silentDelete, reject, false)
}

func (h *remoteSettingsHarness) newPhasedPeer(getMode remoteGETMode, silentDelete, reject, keepAlive bool) *remotePhasedPeer {
	peer := &remotePhasedPeer{
		initSent: newRemotePhaseSeen(), initialized: newRemotePhaseSeen(), firstGET: newRemotePhaseSeen(),
		listSent: newRemotePhaseSeen(), deleteSeen: newRemotePhaseSeen(), open: make(map[net.Conn]http.ConnState),
	}
	peer.reject.Store(reject)
	sdk := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "phased-peer", Version: "1"}, nil)
	sdk.AddTool(&sdkmcp.Tool{Name: "reply", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: remoteSettingsReply}}}, nil
		})
	// Both configuration labels use Streamable HTTP. JSON POST responses let
	// us mark when the whole tool-list body is sent, independently of the GET.
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return sdk }, &sdkmcp.StreamableHTTPOptions{
		JSONResponse: true,
	})
	peer.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if getMode == remoteGETSilent {
			// Measure request arrival, not when a stalled handler finishes.
			request := remotePeerRequest{method: r.Method, startedAt: time.Now()}
			peer.mu.Lock()
			peer.requests = append(peer.requests, request)
			peer.mu.Unlock()
		}
		if peer.reject.Load() {
			w.Header().Set("Connection", "close")
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodPost:
			// Close finite replies normally, so idle pooling can't be mistaken
			// for a leaked request or a leaked standalone event stream.
			if !keepAlive {
				w.Header().Set("Connection", "close")
			}
			peer.servePOST(w, r, handler)
		case http.MethodGet:
			if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") || r.Header.Get("Mcp-Session-Id") == "" {
				http.Error(w, "expected the standalone stream of an initialized session", http.StatusBadRequest)
				return
			}
			peer.mu.Lock()
			first := peer.firstGETAddr == ""
			if first {
				peer.firstGETAddr = r.RemoteAddr
			}
			peer.mu.Unlock()
			if first {
				defer func() {
					peer.mu.Lock()
					peer.firstGETEnded = true
					peer.mu.Unlock()
				}()
			}
			peer.firstGET.mark()
			switch getMode {
			case remoteGETSilent:
				remoteHoldWithoutReply(r, h.stop)
			case remoteGET405:
				w.Header().Set("Connection", "close")
				w.Header().Set("Allow", "POST, DELETE")
				w.WriteHeader(http.StatusMethodNotAllowed)
			case remoteGETOpen:
				handler.ServeHTTP(w, r)
			}
		case http.MethodDelete:
			peer.deleteSeen.mark()
			if silentDelete {
				remoteHoldWithoutReply(r, h.stop)
				return
			}
			if !keepAlive {
				w.Header().Set("Connection", "close")
			}
			handler.ServeHTTP(w, r)
		default:
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	peer.server.Config.ConnState = peer.trackSocket
	if keepAlive {
		// The fixture must not expire its own idle socket during observation.
		peer.server.Config.IdleTimeout = -1
	}
	peer.server.Start()
	h.servers = append(h.servers, peer.server)
	return peer
}

func remoteHoldWithoutReply(r *http.Request, stop <-chan struct{}) {
	select {
	case <-r.Context().Done():
	case <-stop:
	}
}

func (p *remotePhasedPeer) servePOST(w http.ResponseWriter, r *http.Request, handler http.Handler) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "could not read request", http.StatusBadRequest)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var message struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(body, &message); err != nil {
		http.Error(w, "could not read MCP method", http.StatusBadRequest)
		return
	}
	writer := &remotePhaseWriter{ResponseWriter: w}
	switch message.Method {
	case "initialize":
		writer.bodySent = p.initSent
	case "notifications/initialized":
		writer.accepted = p.initialized
	case "tools/list":
		writer.bodySent = p.listSent
	case "tools/call":
		p.mu.Lock()
		p.toolCalls++
		p.lastToolAddr = r.RemoteAddr
		p.mu.Unlock()
	}
	handler.ServeHTTP(writer, r)
}

type remotePhaseWriter struct {
	http.ResponseWriter
	status   int
	accepted *remotePhaseSeen
	bodySent *remotePhaseSeen
}

func (w *remotePhaseWriter) WriteHeader(code int) {
	w.status = code
	if w.accepted != nil && code == http.StatusAccepted {
		w.accepted.mark()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *remotePhaseWriter) Write(body []byte) (int, error) {
	sendStarted := time.Now()
	n, err := w.ResponseWriter.Write(body)
	if err != nil || n == 0 || n != len(body) || w.bodySent == nil || (w.status != 0 && w.status != http.StatusOK) {
		return n, err
	}
	// Count from the start of sending the body, but only publish the
	// timestamp once a full successful write has been flushed to the client.
	if err := http.NewResponseController(w.ResponseWriter).Flush(); err != nil {
		return n, err
	}
	w.bodySent.markAt(sendStarted)
	return n, nil
}

func (p *remotePhasedPeer) requireFirstGET(t *testing.T) {
	t.Helper()
	init := p.initSent.wait(t, "the initialize reply being sent")
	get := p.firstGET.wait(t, "the first standalone event-stream GET")
	require.False(t, get.Before(init), "first event-stream GET must follow the initialize reply")
}

func (p *remotePhasedPeer) trackSocket(conn net.Conn, state http.ConnState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch state {
	case http.StateNew:
		p.open[conn] = state
		p.accepted++
	case http.StateActive, http.StateIdle:
		p.open[conn] = state
	case http.StateClosed:
		delete(p.open, conn)
		p.closed++
		p.lastClosed = time.Now()
	}
}

type remoteSocketSnapshot struct {
	accepted, closed, toolCalls int
	stream, tool                net.Conn
	streamState, toolState      http.ConnState
	streamEnded                 bool
}

func (p *remotePhasedPeer) isolationSnapshot() remoteSocketSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	snapshot := remoteSocketSnapshot{
		accepted: p.accepted, closed: p.closed, toolCalls: p.toolCalls, streamEnded: p.firstGETEnded,
	}
	for conn, state := range p.open {
		switch conn.RemoteAddr().String() {
		case p.firstGETAddr:
			snapshot.stream, snapshot.streamState = conn, state
		case p.lastToolAddr:
			snapshot.tool, snapshot.toolState = conn, state
		}
	}
	return snapshot
}

func (p *remotePhasedPeer) requireIdleToolSocket(t *testing.T) remoteSocketSnapshot {
	t.Helper()
	require.Negative(t, p.server.Config.IdleTimeout, "healthy fixture must not close its own idle socket on a timeout")
	var snapshot remoteSocketSnapshot
	timer := time.NewTimer(remoteControlBudget)
	defer timer.Stop()
	tick := time.NewTicker(remoteStatusPoll)
	defer tick.Stop()
	for {
		snapshot = p.isolationSnapshot()
		if snapshot.toolState == http.StateIdle {
			break
		}
		select {
		case <-timer.C:
			t.Fatalf("healthy fixture did not leave its tool socket idle before the action: %+v", snapshot)
		case <-tick.C:
		}
	}
	require.Equal(t, 1, snapshot.toolCalls, "the first healthy tool call must reach the fixture exactly once")
	require.NotNil(t, snapshot.stream, "healthy fixture must have accepted a stream socket")
	require.Equal(t, http.StateActive, snapshot.streamState, "healthy fixture stream socket must be active")
	require.False(t, snapshot.streamEnded, "original healthy event stream already ended before the action")
	return snapshot
}

func (before remoteSocketSnapshot) requirePreserved(t *testing.T, after remoteSocketSnapshot) {
	t.Helper()
	require.Equal(t, before.closed, after.closed, "an unrelated healthy socket closed; the fixture has no idle timeout and has not been torn down")
	require.True(t, before.stream == after.stream, "healthy event stream must stay on the original TCP connection")
	require.False(t, after.streamEnded, "the original healthy event-stream request ended")
	require.Equal(t, http.StateActive, after.streamState, "original healthy event-stream socket must stay active")
	require.True(t, before.tool == after.tool, "healthy tool socket must be the same TCP connection")
}

func (p *remotePhasedPeer) socketState() (open, accepted int, lastClosed time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.open), p.accepted, p.lastClosed
}

func (p *remotePhasedPeer) firstGETOpen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for conn := range p.open {
		if conn.RemoteAddr().String() == p.firstGETAddr {
			return true
		}
	}
	return false
}

func (p *remotePhasedPeer) requireNoGoodbyeOrLateRequests(t *testing.T, answeredAt time.Time) {
	t.Helper()
	var beforeGET bool
	var late []remotePeerRequest
	deleteCount := 0
	p.mu.Lock()
	for _, request := range p.requests {
		if request.method == http.MethodDelete {
			deleteCount++
		}
		if request.startedAt.After(answeredAt) {
			late = append(late, request)
		} else if request.method == http.MethodGet {
			beforeGET = true
		}
	}
	p.mu.Unlock()
	require.True(t, beforeGET, "the request recorder must have seen the stalled GET before the Settings reply")
	for _, request := range late {
		t.Errorf("the cutoff peer received %s %s after the Settings reply", request.method, request.startedAt.Sub(answeredAt))
	}
	require.Zero(t, deleteCount, "a cut-off handshake must not send DELETE to the original peer, even before the Settings reply")
}

func (p *remotePhasedPeer) requireClosedBy(t *testing.T, deadline time.Time) {
	t.Helper()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	tick := time.NewTicker(remoteStatusPoll)
	defer tick.Stop()
	for {
		open, accepted, lastClosed := p.socketState()
		if open == 0 {
			require.Positive(t, accepted, "fixture must have accepted real TCP connections")
			require.False(t, lastClosed.After(deadline), "last socket closed %s after the deadline", lastClosed.Sub(deadline))
			t.Logf("all %d accepted sockets closed before fixture cleanup", accepted)
			return
		}
		select {
		case <-timer.C:
			open, accepted, lastClosed = p.socketState()
			require.Zero(t, open, "%d of %d accepted sockets still open after the action returned", open, accepted)
			require.False(t, lastClosed.After(deadline), "last socket closed %s after the deadline", lastClosed.Sub(deadline))
			return
		case <-tick.C:
		}
	}
}
