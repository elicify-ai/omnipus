//go:build linux

package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func retryLimits(t *testing.T, stdio, remote, slack time.Duration) {
	t.Helper()
	oldStdio, oldRemote, oldSlack := mcpTestStdioLimit, mcpTestRemoteLimit, mcpTestAnswerSlack
	t.Cleanup(func() { mcpTestStdioLimit, mcpTestRemoteLimit, mcpTestAnswerSlack = oldStdio, oldRemote, oldSlack })
	mcpTestStdioLimit, mcpTestRemoteLimit, mcpTestAnswerSlack = stdio, remote, slack
}

func TestMCPRetryStdioOutlastsRemoteLimitAndConnects(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	// Scale 10 s < 12 s < 120 s to 100 ms < 250 ms < 1 s.
	const remote, delay, stdio = 100 * time.Millisecond, 250 * time.Millisecond, time.Second
	retryLimits(t, stdio, remote, time.Second)
	root := filepath.Join(work, "slow-stdio")
	cfg := retryCfg(t, root, "serve", delay, false)
	retryConfigure(t, api, "slow-stdio", cfg, true)
	started := time.Now()
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "slow-stdio", "/test"))
	require.True(t, answer.Success, answer.Message)
	require.GreaterOrEqual(t, time.Since(started), delay, "peer really answered beyond the shorter remote threshold")
	require.Less(t, time.Since(started), 2*stdio, "Retry and normal connect each have a bounded response delay")
	require.NotNil(t, answer.Tools)
	require.Equal(t, []string{"alpha", "zeta"}, *answer.Tools)
	require.NotNil(t, answer.ToolCount)
	require.Equal(t, 2, *answer.ToolCount)
	status, count, reason := api.agentLoop.MCPServerStatus("slow-stdio")
	require.Equal(t, "connected", status, reason)
	require.Equal(t, 2, count)
	require.Len(t, retryEvents(t, root, "start"), 2)
}

// This checks that Retry uses the remote limit, not the limit for programs it starts.
// It does not cover an address that never answers any message: the peer answers cleanup immediately.
func TestMCPRetryHTTPUsesRemoteLimitAndClosesPromptly(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, _ := retryFixture(t, "permissive")
	const remote, stdio = 100 * time.Millisecond, 2 * time.Second
	retryLimits(t, stdio, remote, time.Second)
	var posts, initializes, deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodDelete:
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			posts.Add(1)
			var request struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode peer request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if request.Method == "initialize" && initializes.Add(1) == 1 {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(stdio):
				}
			}
			if len(request.ID) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			result := map[string]any{}
			switch request.Method {
			case "initialize":
				result["protocolVersion"] = retryProtocol("serve")
				result["capabilities"] = map[string]any{"tools": map[string]any{}}
				result["serverInfo"] = map[string]string{"name": "retry-http-peer", "version": "1"}
			case "tools/list":
				result["tools"] = []any{}
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}); err != nil {
				t.Logf("write peer response: %v", err)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	cfg := retryCfg(t, filepath.Join(api.homePath, "remote-evidence"), "serve", 0, false)
	cfg.Type, cfg.URL, cfg.Command, cfg.Args = "http", server.URL, "", nil
	retryConfigure(t, api, "slow-http", cfg, false)
	started := time.Now()
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "slow-http", "/test"))
	elapsed := time.Since(started)
	require.False(t, answer.Success)
	require.Contains(t, answer.Message, "connection failed")
	require.GreaterOrEqual(t, elapsed, remote, "must actually wait for the remote timeout")
	require.Less(t, elapsed, stdio/2, "must use the remote limit, not the longer stdio limit")
	require.GreaterOrEqual(t, posts.Load(), int32(1), "real HTTP transport must send initialize")
	require.Equal(t, int32(1), initializes.Load(), "the timed request must be the first initialize")
	t.Logf("HTTP POST=%d DELETE=%d elapsed=%s; follow-up requests answered immediately", posts.Load(), deletes.Load(), elapsed)
}

// Forward the observed deadline to the actual TCP connection, not a recorder.
type retryObservedDeadline struct {
	At, Deadline time.Time
}

type retryObservedWriter struct {
	http.ResponseWriter
	deadlines chan<- retryObservedDeadline
}

func (w *retryObservedWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines <- retryObservedDeadline{At: time.Now(), Deadline: deadline}
	return http.NewResponseController(w.ResponseWriter).SetWriteDeadline(deadline)
}

func TestMCPRetrySlowAnswerSurvivesActualHTTPWriteDeadline(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	// The actual TCP server's 30-second ceiling is scaled to 50 ms.
	const former, delay, stdio = 50 * time.Millisecond, 250 * time.Millisecond, time.Second
	// A server built with -race waits about one second before it exits. The
	// slowest measured answer took 1.4 s; the write deadline here is 5 s.
	const slack = 4 * time.Second
	retryLimits(t, stdio, 100*time.Millisecond, slack)
	cfg := retryCfg(t, filepath.Join(work, "write-deadline"), "serve", delay, false)
	retryConfigure(t, api, "write-deadline", cfg, false)
	controlDone := make(chan struct{})
	deadlines := make(chan retryObservedDeadline, 4)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unextended-control" {
			defer close(controlDone)
			time.Sleep(delay)
			_, _ = io.WriteString(w, "control")
			return
		}
		serveMCPServersWithSnapshot(api, &retryObservedWriter{ResponseWriter: w, deadlines: deadlines}, r)
	})
	url := startReloadWaitDeadlineTestServer(t, handler, former, 3*time.Second)
	transport := &http.Transport{DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: stdio + slack + 3*time.Second}
	control, controlErr := client.Get(url + "/unextended-control")
	if control != nil {
		require.NoError(t, control.Body.Close())
	}
	require.Nil(t, control, "instrument control: the unextended server must really drop a late answer")
	require.True(t, isReloadWaitConnectionDrop(controlErr), "only EOF/reset demonstrates a write deadline, got %v", controlErr)
	<-controlDone
	started := time.Now()
	response, err := client.Post(url+"/api/v1/mcp-servers/write-deadline/test", "application/json", nil)
	require.NoError(t, err, "real caller must receive the full Retry answer beyond the old server deadline")
	defer func() { require.NoError(t, response.Body.Close()) }()
	require.Equal(t, http.StatusOK, response.StatusCode)
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	var answer gen.McpServerTestResponse
	require.NoError(t, json.Unmarshal(data, &answer), string(data))
	require.True(t, answer.Success, answer.Message)
	require.GreaterOrEqual(t, time.Since(started), delay)
	require.Greater(t, time.Since(started), former)
	require.NotNil(t, answer.Tools)
	require.Equal(t, []string{"alpha", "zeta"}, *answer.Tools)
	select {
	case deadline := <-deadlines:
		require.GreaterOrEqual(t, deadline.Deadline.Sub(started), stdio+slack, "the real route must include the complete answer slack")
		require.LessOrEqual(t, deadline.Deadline.Sub(deadline.At), stdio+slack, "deadline at the real writer must not exceed transport limit plus answer slack")
	default:
		t.Fatal("Retry route never extended the actual HTTP write deadline")
	}
}
