package gateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// Oracle: #2174 round-2 follow-up items 1/3 and the original RED plan. A panic
// after interactive wiring must propagate unchanged, after boot-abort cleanup
// stops each real preview handle. No test cleanup may satisfy these assertions.
func Test2174SetupAndStartServicesPanicClosesPreviewHandles(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cfg := minimalBootConfig(filepath.Join(home, "workspace"))
	require.NoError(t, os.MkdirAll(cfg.Agents.Defaults.Home, 0o700))
	// Enable a real proxy without sending an upstream request or resolving DNS.
	cfg.Sandbox.EgressAllowList = []string{"example.invalid"}
	store := newUnlockedStore(t, home)
	t.Cleanup(store.Close)
	messageBus := bus.NewMessageBus()
	loop := mustAgentLoop(t, cfg, messageBus, &restMockProvider{}) // Paid transport edge only; no turn is dispatched.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var captured, returned *services
	t.Cleanup(func() {
		// Failure-path safety net only: assertions run before this callback.
		if captured != nil {
			stopAndCleanupServices(captured, 5*time.Second, false)
		} else if returned != nil {
			stopAndCleanupServices(returned, 5*time.Second, false)
		}
		gatewayMailSessionsFor(home).Close()
	})
	t.Cleanup(func() { SetAfterWireInteractiveServicesHookForTest(nil) })
	before := preview2174Snapshot(t)
	sentinel := &struct{ reason string }{reason: "#2174 post-wiring panic sentinel"}
	hookCalls := 0
	var assertStopped func(string)
	SetAfterWireInteractiveServicesHookForTest(func(rs *services) {
		hookCalls++
		captured = rs
		require.NotNil(t, rs, "instrument: real boot supplies its running services")
		served, dev, proxy := rs.servedSubdirs, rs.devServers, rs.egressProxy
		require.NotNil(t, served, "instrument: real boot created ServedSubdirs")
		require.NotNil(t, dev, "instrument: real boot created DevServerRegistry")
		require.NotNil(t, proxy, "instrument: real boot started EgressProxy")
		owned := preview2174NewWorkers(t, before)
		for _, handle := range []string{"servedSubdirs", "devServers", "egressProxy"} {
			for id := range owned[handle] {
				t.Logf("#2174 panic instrument: %s worker=%s live before panic", handle, id)
			}
		}
		// PID 0 is an unstarted reservation, so cleanup cannot signal another
		// process. Port 3000 is only registration metadata, never a bound port.
		registration, err := dev.Register("2174-panic", 3000, 0, "2174 panic reservation", 1)
		require.NoError(t, err)
		require.Equal(t, 1, dev.Count(), "instrument: actual registration exists before panic")
		lookedUp := dev.Lookup(registration.Token) // Public lookup returns a copy.
		require.NotNil(t, lookedUp, "instrument: actual token resolves before panic")
		require.Equal(t, registration.Token, lookedUp.Token)
		require.Equal(t, "2174-panic", lookedUp.AgentID)
		address := proxy.Addr()
		connection, err := net.DialTimeout("tcp", address, time.Second)
		require.NoError(t, err, "instrument: actual egress listener accepts before panic")
		require.NoError(t, connection.Close())
		assertStopped = func(phase string) {
			t.Helper()
			// These are the original pointers, worker IDs and listener address,
			// not replacement handles or counts sampled after test cleanup.
			require.Same(t, served, captured.servedSubdirs)
			require.Same(t, dev, captured.devServers)
			require.Same(t, proxy, captured.egressProxy)
			preview2174AssertWorkersStopped(t, owned, phase)
			if got := dev.Count(); got != 0 {
				t.Errorf("#2174: %s retained %d dev-server registrations; want 0 BEFORE fixture cleanup", phase, got)
			}
			if dev.Lookup(registration.Token) != nil {
				t.Errorf("#2174: %s retained the captured dev-server token; want revoked BEFORE fixture cleanup", phase)
			}
			connection, dialErr := net.DialTimeout("tcp", address, time.Second)
			if connection != nil {
				require.NoError(t, connection.Close())
			}
			if !errors.Is(dialErr, syscall.ECONNREFUSED) {
				t.Errorf("#2174: %s egress dial error=%v; want connection refused BEFORE fixture cleanup", phase, dialErr)
			}
		}
		panic(sentinel)
	})

	var recovered any
	var bootErr error
	normalReturn := false
	func() {
		defer func() { recovered = recover() }()
		returned, bootErr = setupAndStartServices(ctx, cfg, credentials.SecretBundle{}, loop, messageBus,
			home, store, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
		normalReturn = true
	}()
	require.False(t, normalReturn, "instrument: real boot must panic, not return services=%p err=%v", returned, bootErr)
	require.Equal(t, 1, hookCalls, "instrument: exactly one post-wiring panic injected")
	require.Same(t, sentinel, recovered, "#2174: boot must propagate the identical panic value, not swallow or replace it")
	require.NotNil(t, assertStopped, "instrument: live handle controls completed before panic")
	t.Log("#2174 panic witness: identical sentinel recovered after one real post-wiring hook")
	assertStopped("panic unwind") // MUST precede either explicit cleanup below.
	for call := 1; call <= 2; call++ {
		require.NotPanics(t, func() { stopAndCleanupServices(captured, 5*time.Second, false) },
			"#2174: repeated full service cleanup call %d must be safe", call)
		assertStopped(fmt.Sprintf("repeat cleanup call %d", call))
		t.Logf("#2174 panic witness: checked all three stopped states after repeat cleanup call %d (any failure remains recorded)", call)
	}
}
