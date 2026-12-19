package gateway

// Oracle: #2174 round-2 brief item 2. Each real preview handle must be stopped
// by stopPreviewRegistries, and a sequential second call must remain safe.
// Track the EXACT workers created by this fixture, not aggregate goroutine
// totals or the diagnostic set's two-worker scheduling allowance.

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

// not-wire-format: runtime worker identities and complete failure stacks.
type preview2174Workers map[string]map[string]string

func preview2174Snapshot(t *testing.T) preview2174Workers {
	t.Helper()
	buffer := make([]byte, 64<<10)
	for {
		n := runtime.Stack(buffer, true)
		if n == len(buffer) {
			buffer = make([]byte, len(buffer)*2)
			continue
		}
		workers := preview2174Workers{"servedSubdirs": {}, "devServers": {}, "egressProxy": {}}
		for _, stack := range strings.Split(string(buffer[:n]), "\n\n") {
			header, _, _ := strings.Cut(stack, "\n")
			var handle string
			switch {
			case strings.Contains(stack, "github.com/elicify-ai/omnipus/pkg/agent.(*ServedSubdirs).janitor("):
				handle = "servedSubdirs"
			case strings.Contains(stack, "github.com/elicify-ai/omnipus/pkg/sandbox.(*DevServerRegistry).runJanitor("):
				handle = "devServers"
			case strings.Contains(stack, "created by github.com/elicify-ai/omnipus/pkg/sandbox.NewEgressProxy"):
				handle = "egressProxy"
			}
			if handle != "" {
				// State changes from runnable to select/IO wait; the numeric ID
				// stays stable. Do not compare the mutable header's state suffix.
				id, _, _ := strings.Cut(strings.TrimPrefix(header, "goroutine "), " ")
				workers[handle][id] = stack
			}
		}
		return workers
	}
}

func preview2174NewWorkers(t *testing.T, before preview2174Workers) preview2174Workers {
	t.Helper()
	// Two seconds bounds scheduling of the just-created workers, not the
	// operation's correctness. Never widened after a failing run.
	deadline := time.Now().Add(2 * time.Second)
	for {
		after := preview2174Snapshot(t)
		ready := true
		for handle, stacks := range after {
			for id := range before[handle] {
				delete(stacks, id) // Local snapshot only; no service is altered.
			}
			if len(stacks) != 1 {
				ready = false
			}
		}
		if ready {
			return after
		}
		if time.Now().After(deadline) {
			t.Fatalf("instrument: want exactly one live worker per newly started handle; got %v", after)
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
}

func preview2174AssertWorkersStopped(t *testing.T, owned preview2174Workers, phase string) {
	t.Helper()
	// ServedSubdirs.Stop and DevServerRegistry.Close join synchronously. The
	// egress HTTP Serve goroutine can finish just after Shutdown unblocks.
	deadline := time.Now().Add(2 * time.Second)
	for {
		current := preview2174Snapshot(t)
		remaining := make(map[string]string)
		for handle, stacks := range owned {
			for id := range stacks {
				if stack, live := current[handle][id]; live {
					remaining[handle] = stack
				}
			}
		}
		if len(remaining) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, handle := range []string{"servedSubdirs", "devServers", "egressProxy"} {
				if stack, live := remaining[handle]; live {
					t.Errorf("#2174: %s left the exact %s worker running BEFORE fixture cleanup; want stopped:\n%s", phase, handle, stack)
				}
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func Test2174StopPreviewRegistriesStopsEachHandleAndIsIdempotent(t *testing.T) {
	before := preview2174Snapshot(t)
	rs := &services{servedSubdirs: agent.NewServedSubdirs(), devServers: sandbox.NewDevServerRegistry()}
	t.Cleanup(rs.servedSubdirs.Stop)
	t.Cleanup(rs.devServers.Close)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	require.NoError(t, err)
	rs.egressProxy = proxy
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })
	owned := preview2174NewWorkers(t, before)
	for _, handle := range []string{"servedSubdirs", "devServers", "egressProxy"} {
		for id := range owned[handle] {
			t.Logf("#2174 instrument: %s worker=%s is live before teardown", handle, id)
		}
	}

	// PID 0 is an intentional unstarted reservation: Close unregisters it but
	// cannot signal an unrelated OS process. The port is metadata, not bound.
	registration, err := rs.devServers.Register("2174-fixture", 3000, 0, "2174 unstarted reservation", 1)
	require.NoError(t, err)
	require.Equal(t, 1, rs.devServers.Count(), "instrument: actual registration must be present before teardown")
	connection, err := net.DialTimeout("tcp", proxy.Addr(), time.Second)
	require.NoError(t, err, "instrument: the actual egress listener accepts before teardown")
	require.NoError(t, connection.Close())

	for call := 1; call <= 2; call++ {
		stopPreviewRegistries(rs)
		phase := fmt.Sprintf("stopPreviewRegistries call %d", call)
		preview2174AssertWorkersStopped(t, owned, phase)
		if got := rs.devServers.Count(); got != 0 {
			t.Errorf("#2174: %s retained %d dev-server registrations; want 0 BEFORE fixture cleanup", phase, got)
		}
		if got := rs.devServers.Lookup(registration.Token); got != nil {
			t.Errorf("#2174: %s retained token %s; want revoked BEFORE fixture cleanup", phase, registration.Token)
		}
		connection, dialErr := net.DialTimeout("tcp", proxy.Addr(), time.Second)
		if connection != nil {
			require.NoError(t, connection.Close())
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			t.Errorf("#2174: %s egress listener dial error=%v; want connection refused BEFORE fixture cleanup", phase, dialErr)
		}
		t.Logf("#2174 checked all three handle states after call %d (any failure remains recorded)", call)
	}
}

func Test2174StopPreviewRegistriesAcceptsAbsentAndPartialHandles(t *testing.T) {
	t.Run("all_absent", func(t *testing.T) {
		rs := &services{}
		stopPreviewRegistries(rs)
		stopPreviewRegistries(rs)
		require.Nil(t, rs.servedSubdirs)
		require.Nil(t, rs.devServers)
		require.Nil(t, rs.egressProxy)
	})
	t.Run("only_dev_registry", func(t *testing.T) {
		registry := sandbox.NewDevServerRegistry()
		t.Cleanup(registry.Close)
		registration, err := registry.Register("2174-partial", 3000, 0, "2174 unstarted reservation", 1)
		require.NoError(t, err)
		require.Equal(t, 1, registry.Count())
		rs := &services{devServers: registry}
		stopPreviewRegistries(rs)
		stopPreviewRegistries(rs)
		require.Zero(t, registry.Count(), "partial boot must close its present handle")
		require.Nil(t, registry.Lookup(registration.Token), "partial boot must revoke its actual registration")
		require.Nil(t, rs.servedSubdirs)
		require.Nil(t, rs.egressProxy)
	})
}
