package gateway

import (
	"context"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGracefulShutdown_StopsShellEgressProxy(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := seededBootConfig(t)
	messageBus := bus.NewMessageBus()
	t.Cleanup(messageBus.Close)
	loop := mustAgentLoop(t, cfg, messageBus, &restMockProvider{})
	rs, address := liveShutdownProxyServices(t)
	rs.homePath = home

	// Cancel the context the production event loop watches for shutdown.
	ctx, cancel := context.WithCancel(t.Context())
	rc := runContextWithOptions{agentLoopCtx: ctx, runningServices: rs, agentLoop: loop, cfg: cfg}
	cancel()
	require.NoError(t, rc.serveReloadLoop())

	requireShutdownProxyRefusesConnections(t, address)
}

func TestNonReloadServiceCleanup_StopsShellEgressProxy(t *testing.T) {
	rs, address := liveShutdownProxyServices(t)
	// Boot-abort cleanup accepts a partially initialized services set.
	stopAndCleanupServices(rs, time.Second, false)
	requireShutdownProxyRefusesConnections(t, address)
}

func liveShutdownProxyServices(t *testing.T) (*services, string) {
	t.Helper()
	proxy, err := buildEgressProxyOrAbort(nil, nil, sandbox.NewEgressProxy)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })

	// A direct request with no upstream target proves the server is already
	// serving on the socket, not just that TCP can queue a connection there.
	address := proxy.Addr()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Get("http://" + address + "/")
	require.NoError(t, err, "the real proxy must respond before shutdown")
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusBadRequest, response.StatusCode, "the proxy rejects a request without an upstream target")
	return &services{egressProxy: proxy}, address
}

func requireShutdownProxyRefusesConnections(t *testing.T, address string) {
	t.Helper()
	// Poll within a bounded window instead of assuming a fixed teardown delay.
	// Test cleanup has not closed the proxy yet.
	const wait = 2 * time.Second
	const interval = 20 * time.Millisecond
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if conn != nil {
			assert.NoError(c, conn.Close())
		}
		assert.ErrorIs(c, err, syscall.ECONNREFUSED, "a fresh TCP connection to the proxy must be refused after shutdown")
	}, wait, interval, "the proxy must stop listening before fixture cleanup")
}
