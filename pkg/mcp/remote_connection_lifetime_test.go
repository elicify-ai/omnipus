package mcp

// From the repository root:
// heavy env CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -v -parallel 12 -timeout 2m -run '^TestMCPRemoteConnectionLifetime$' ./pkg/mcp
// For race detection use the same command with CGO_ENABLED=1 and go test -race.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

const (
	remoteLifetimeLimit   = 6 * time.Second // local caller deadline, not a settings timeout
	remoteRaceLimit       = 2 * time.Second
	remoteLifetimeGrace   = 2 * time.Second // time allowed for requests to end after the deadline
	remoteLifetimeSlack   = time.Second     // observation time, not an extension of the input deadline
	remoteLifetimeName    = "remote"
	remoteLifetimeTool    = "reply"
	remoteLifetimePayload = "tool ran on the remote peer"
)

func TestMCPRemoteConnectionLifetime(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"http", "sse"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			t.Run("near_limit_success_stays_usable", func(t *testing.T) {
				t.Parallel()
				remoteNearLimitStaysUsable(t, kind)
			})
			t.Run("late_reply_never_leaves_half_connection", func(t *testing.T) {
				remoteLateReplyIsAtomic(t, kind)
			})
			t.Run("slow_tool_has_its_own_lifetime", func(t *testing.T) {
				t.Parallel()
				remoteSlowToolStaysUsable(t, kind)
			})
		})
	}
}

func remoteNearLimitStaysUsable(t *testing.T, kind string) {
	started := time.Now()
	replyAt := started.Add(remoteLifetimeLimit * 9 / 10)
	gate := newRemoteLifetimeGate(replyAt)
	mgr, cfg := newRemoteLifetimePeer(t, kind, map[string]*remoteLifetimeGate{"initialize": gate}, 0)
	deadline := started.Add(remoteLifetimeLimit)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	err := remoteLifetimeConnect(t, mgr, cfg, ctx)
	connectedAt := time.Now()
	require.NoError(t, err, "initialization answered just before the deadline")
	cancel() // reconciliation also discards its connect context on return
	released := gate.releaseTime(t)
	require.True(t, released.Before(deadline), "test peer released initialization only after the deadline")
	require.GreaterOrEqual(t, released.Sub(started), remoteLifetimeLimit*9/10)
	require.True(t, connectedAt.Before(deadline), "connect finished at %s, after the caller's deadline", connectedAt.Sub(started))
	remoteRequireListedTool(t, mgr)
	remoteLifetimeWaitUntil(t, connectedAt.Add(3*remoteLifetimeLimit))
	remoteRequireListedTool(t, mgr)
	remoteLifetimeCall(t, mgr, remoteLifetimeSlack, 0)
	t.Logf("initialization released at %s; live call verified after %s", released.Sub(started), time.Since(started))
}

func remoteLateReplyIsAtomic(t *testing.T, kind string) {
	// The early and late-initialization controls exercise both permitted
	// outcomes independently of who wins the races surrounding the cutoff.
	// For the list cases initialization has already succeeded. We time both
	// the list answer and the cancellation reply; either a working session
	// (possibly without listed tools) or a clean failure is valid.
	var connected, failed atomic.Int32
	t.Cleanup(func() {
		good, bad := connected.Load(), failed.Load()
		t.Logf("%s deadline sweep: connected and usable=%d; failed and not stored=%d", kind, good, bad)
		if !t.Failed() {
			require.Positive(t, good, "sweep must observe a usable connection")
			require.Positive(t, bad, "sweep must observe a clean failure")
		}
	})
	cases := []struct {
		name       string
		initialize bool
		offset     time.Duration // relative to the connection deadline
	}{
		{"before_limit", true, -800 * time.Millisecond},
		{"late_initialize", true, 500 * time.Millisecond},
		{"initialize_past_cut", true, remoteLifetimeGrace + 800*time.Millisecond},
		{"early_grace", false, 250 * time.Millisecond},
		{"mid_grace", false, time.Second},
		{"just_before_cut", false, remoteLifetimeGrace - 25*time.Millisecond},
		{"at_cut_first", false, remoteLifetimeGrace},
		{"at_cut_second", false, remoteLifetimeGrace},
		{"just_after_cut", false, remoteLifetimeGrace + 25*time.Millisecond},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			ok := remoteLateReplyTrial(t, kind, row.initialize, row.offset)
			if ok {
				connected.Add(1)
			} else {
				failed.Add(1)
			}
		})
	}
}

func remoteLateReplyTrial(t *testing.T, kind string, initialize bool, offset time.Duration) bool {
	started := time.Now()
	deadline := started.Add(remoteRaceLimit)
	replyAt := deadline.Add(offset)
	gate := newRemoteLifetimeGate(replyAt)
	gates := map[string]*remoteLifetimeGate{"initialize": gate}
	if !initialize {
		gates = map[string]*remoteLifetimeGate{
			"tools/list":              gate,
			"notifications/cancelled": newRemoteLifetimeGate(replyAt),
		}
	}
	mgr, cfg := newRemoteLifetimePeer(t, kind, gates, 0)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	err := remoteLifetimeConnect(t, mgr, cfg, ctx)
	elapsed := time.Since(started)
	cancel()
	released := gate.releaseTime(t)
	if initialize && offset < 0 {
		require.NoError(t, err, "the early control must connect before the deadline")
	}
	if initialize && offset > remoteLifetimeGrace {
		require.Error(t, err, "an initialization with no reply until after the cutoff cannot report success")
	}
	// Inspect the final outcome once the grace has gone by. Use the known
	// remote tool name rather than relying on a list response that may be late.
	remoteLifetimeWaitUntil(t, deadline.Add(remoteLifetimeGrace+100*time.Millisecond))
	_, stored := mgr.GetServer(remoteLifetimeName)
	if err != nil {
		require.NotEmpty(t, strings.TrimSpace(err.Error()), "failure must have a reason")
		require.False(t, stored, "failed attempt published a connected entry: %v", err)
		t.Logf("reply released %s from deadline; connect returned after %s: %v", released.Sub(deadline), elapsed, err)
		return false
	}
	require.True(t, stored, "successful attempt did not publish a live connection")
	remoteLifetimeCall(t, mgr, remoteLifetimeSlack, 0)
	t.Logf("reply released %s from deadline; connect returned after %s and survived the grace", released.Sub(deadline), elapsed)
	return true
}

func remoteSlowToolStaysUsable(t *testing.T, kind string) {
	const slow = remoteLifetimeLimit + 500*time.Millisecond
	mgr, cfg := newRemoteLifetimePeer(t, kind, nil, slow)
	ctx, cancel := context.WithTimeout(t.Context(), remoteLifetimeLimit)
	defer cancel()
	require.NoError(t, remoteLifetimeConnect(t, mgr, cfg, ctx))
	cancel()
	remoteRequireListedTool(t, mgr)

	// Another server stalls only until just after its own cutoff window. This
	// exercises isolation even without the cutoff, without a wedged red run.
	const otherName = "late"
	deadline := time.Now().Add(time.Second)
	replyAt := deadline.Add(remoteLifetimeGrace + 100*time.Millisecond)
	gate := newRemoteLifetimeGate(replyAt)
	late := remoteLifetimeServer(t, kind, map[string]*remoteLifetimeGate{
		"initialize":              gate,
		"notifications/cancelled": newRemoteLifetimeGate(replyAt),
	}, 0)
	lateCtx, cancelLate := context.WithDeadline(t.Context(), deadline)
	defer cancelLate()
	lateReply := make(chan error, 1)
	go func() {
		lateReply <- mgr.ConnectServer(lateCtx, otherName, config.MCPServerConfig{Type: kind, URL: late.URL, Enabled: true})
	}()

	elapsed := remoteLifetimeCall(t, mgr, slow+remoteLifetimeSlack, slow)
	finished := time.Now()
	require.Greater(t, elapsed, remoteLifetimeLimit, "the tool call must actually outlast the initial connection limit")
	require.False(t, gate.releaseTime(t).After(finished), "the other server's delay must overlap the healthy tool call")
	select {
	case err := <-lateReply:
		require.Error(t, err, "the other server did not answer before its deadline")
	case <-time.After(remoteLifetimeSlack):
		t.Fatal("the other attempt did not settle even after its peer resumed answering")
	}
	_, stored := mgr.GetServer(otherName)
	require.False(t, stored, "the other server's failed connection must not be stored")
	remoteRequireListedTool(t, mgr)
	t.Logf("connected tool call took %s (initial connection limit %s)", elapsed, remoteLifetimeLimit)
}

func remoteLifetimeConnect(t *testing.T, mgr *Manager, cfg config.MCPServerConfig, ctx context.Context) error {
	t.Helper()
	deadline, hasDeadline := ctx.Deadline()
	require.True(t, hasDeadline, "fixture must supply an attempt deadline")
	timer := time.NewTimer(time.Until(deadline.Add(remoteLifetimeGrace + remoteLifetimeSlack)))
	defer timer.Stop()
	done := make(chan error, 1)
	go func() { done <- mgr.ConnectServer(ctx, remoteLifetimeName, cfg) }()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		t.Fatalf("connection still running at %s past its deadline", remoteLifetimeGrace+remoteLifetimeSlack)
		return nil
	}
}

func remoteRequireListedTool(t *testing.T, mgr *Manager) {
	t.Helper()
	conn, ok := mgr.GetServer(remoteLifetimeName)
	require.True(t, ok, "server must be connected")
	require.Len(t, conn.Tools, 1, "successful handshake must discover the peer's sole tool")
	require.Equal(t, remoteLifetimeTool, conn.Tools[0].Name)
}

func remoteLifetimeCall(t *testing.T, mgr *Manager, budget, minDuration time.Duration) time.Duration {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	type outcome struct {
		result *sdkmcp.CallToolResult
		err    error
	}
	started := time.Now()
	done := make(chan outcome, 1)
	go func() {
		result, err := mgr.CallTool(ctx, remoteLifetimeName, remoteLifetimeTool, map[string]any{})
		done <- outcome{result, err}
	}()
	select {
	case got := <-done:
		elapsed := time.Since(started)
		require.NoError(t, got.err, "stored connection must answer a real tool call")
		require.NotNil(t, got.result)
		require.False(t, got.result.IsError)
		require.Equal(t, []sdkmcp.Content{&sdkmcp.TextContent{Text: remoteLifetimePayload}}, got.result.Content)
		require.GreaterOrEqual(t, elapsed, minDuration)
		return elapsed
	case <-ctx.Done():
		t.Fatalf("stored connection did not answer a tool call within %s", budget)
		return 0
	}
}

func remoteLifetimeWaitUntil(t *testing.T, when time.Time) {
	t.Helper()
	timer := time.NewTimer(time.Until(when))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
		t.Fatalf("test canceled before observation time: %v", t.Context().Err())
	}
}

type remoteLifetimeGate struct {
	at       time.Time
	once     sync.Once
	released chan time.Time
}

func newRemoteLifetimeGate(at time.Time) *remoteLifetimeGate {
	return &remoteLifetimeGate{at: at, released: make(chan time.Time, 1)}
}

func (g *remoteLifetimeGate) releaseTime(t *testing.T) time.Time {
	t.Helper()
	select {
	case released := <-g.released:
		return released
	default:
	}
	timer := time.NewTimer(time.Until(g.at.Add(remoteLifetimeSlack)))
	defer timer.Stop()
	select {
	case released := <-g.released:
		return released
	case <-timer.C:
		t.Fatal("the fixture did not reach the scheduled reply")
		return time.Time{}
	}
}

func newRemoteLifetimePeer(t *testing.T, kind string, gates map[string]*remoteLifetimeGate, delay time.Duration) (*Manager, config.MCPServerConfig) {
	t.Helper()
	peer := remoteLifetimeServer(t, kind, gates, delay)
	mgr := NewManager()
	t.Cleanup(func() {
		done := make(chan error, 1)
		go func() { done <- mgr.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("close connected fixture: %v", err)
			}
		case <-time.After(remoteLifetimeSlack):
			t.Error("closing the manager did not finish promptly")
		}
	})
	return mgr, config.MCPServerConfig{Type: kind, URL: peer.URL, Enabled: true}
}

func remoteLifetimeServer(t *testing.T, kind string, gates map[string]*remoteLifetimeGate, delay time.Duration) *httptest.Server {
	t.Helper()
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "remote-peer", Version: "1"}, nil)
	server.AddTool(&sdkmcp.Tool{Name: remoteLifetimeTool, InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			if delay != 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: remoteLifetimePayload}}}, nil
		})
	// Use stateful responses so a real standalone SSE stream also survives
	// the connect context. Exercise JSON and event-stream POST responses.
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, &sdkmcp.StreamableHTTPOptions{
		JSONResponse: kind == "http",
	})
	stop := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && len(gates) != 0 && !remoteReleasePOST(w, r, gates, stop) {
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		close(stop)
		peer.CloseClientConnections()
		peer.Close()
	})
	return peer
}

func remoteReleasePOST(w http.ResponseWriter, r *http.Request, gates map[string]*remoteLifetimeGate, stop <-chan struct{}) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "could not read request", http.StatusBadRequest)
		return false
	}
	var message struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(body, &message); err != nil {
		http.Error(w, "could not read MCP method", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	gate := gates[message.Method]
	if gate == nil {
		return true
	}
	// Keep the peer on the scheduled timeline even if the client hangs up.
	// An expired client may not receive the response; that is an allowed
	// outcome, not grounds for making the peer answer early.
	timer := time.NewTimer(time.Until(gate.at))
	defer timer.Stop()
	select {
	case <-stop:
		return false
	case <-timer.C:
		gate.once.Do(func() { gate.released <- time.Now() })
		return r.Context().Err() == nil
	}
}
