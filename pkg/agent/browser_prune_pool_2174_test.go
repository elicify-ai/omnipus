package agent

// Oracle: #2174 round-2 brief item 1. Removing a browsing key must shut down
// its manager before closing that key in a present pool. The pool is REAL;
// only its Chrome executable is replaced at the operating-system boundary.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

// A copy of this test executable is the pool's configured Chrome. Intercept
// only that copy's version probe, before testing parses Chrome's flags. The
// adjacent receipt avoids relying on environment variables the child scrubber
// deliberately removes. Cancellation of the real pool startup kills this child
// and closes its real HTTP connection; no CDP or Chrome success is simulated.
func init() {
	if len(os.Args) != 2 || os.Args[1] != "--version" ||
		(filepath.Base(os.Args[0]) != "chrome-2174" && filepath.Base(os.Args[0]) != "chrome-2174.exe") {
		return
	}
	url, err := os.ReadFile(os.Args[0] + ".gate-url")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	response, err := http.Get(string(url))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	if err := response.Body.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(5)
	}
	os.Exit(6) // The parent must cancel the child, never complete this probe.
}

func Test2174ReloadPrunesAndShutsDownBrowserWithPool(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := config.DefaultConfig()
	cfg.Agents.List = nil
	provider := &mockProvider{} // Paid transport edge only; never called.
	loop := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() { loop.Stop(); loop.Close() })
	require.Empty(t, loop.GetRegistry().ListAgentIDs(), "instrument: no agent keeps the removed key live")

	managerConfig, err := browser.DefaultConfig()
	require.NoError(t, err)
	managerConfig.CDPURL = "ws://127.0.0.1:1/unreachable-by-design"
	loop.mu.Lock()
	loop.browserFactory = func(browser.BrowsingKey) (*browser.BrowserManager, error) {
		return browser.NewBrowserManager(managerConfig, security.NewSSRFChecker(nil))
	}
	loop.mu.Unlock()
	key := browserTestKey(t, "2174-pool-removed-workspace")
	manager, err := loop.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err)
	t.Cleanup(manager.Shutdown) // Safety net AFTER production-state assertions.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	_, _ = manager.SessionContext(ctx, manager.OperatorSessionID())
	require.True(t, manager.Started(), "instrument: the removed manager must really be started")

	entered := make(chan string, 1)
	cancelled := make(chan bool, 1)
	gate := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		entered <- r.URL.Path
		<-r.Context().Done()
		cancelled <- manager.Started()
	}))
	t.Cleanup(gate.Close)
	executable, err := os.Executable()
	require.NoError(t, err)
	chromeName := "chrome-2174"
	if runtime.GOOS == "windows" {
		chromeName += ".exe"
	}
	chrome := filepath.Join(home, chromeName)
	copy2174PoolExecutable(t, executable, chrome)
	require.NoError(t, os.WriteFile(chrome+".gate-url", []byte(gate.URL+"/"+key.String()), 0o600))
	poolConfig := managerConfig
	poolConfig.CDPURL = ""
	poolConfig.ExecPath = chrome
	poolConfig.ProfileDir = filepath.Join(home, "browser", "profiles", "default")
	pool := browser.NewBrowserPool(home, poolConfig)
	loop.mu.Lock()
	loop.browserPool = pool
	loop.mu.Unlock()
	require.Same(t, pool, loop.BrowserPool(), "instrument: exercise the non-nil real pool")

	acquired := make(chan error, 1)
	go func() { _, acquireErr := pool.Acquire(ctx, key); acquired <- acquireErr }()
	// Always cancel and join the process-edge fixture before closing its server.
	t.Cleanup(func() { cancel(); pool.Shutdown(); <-acquired })
	select {
	case path := <-entered:
		require.Equal(t, "/"+key.String(), path, "instrument: the removed key has a real in-progress pool startup")
	case acquireErr := <-acquired:
		acquired <- acquireErr // Leave the receipt available to fixture cleanup.
		t.Fatalf("instrument: pool startup ended before its process gate: %v", acquireErr)
	case <-ctx.Done():
		t.Fatal("instrument: pool startup never reached its process gate")
	}

	next, err := cfg.Clone()
	require.NoError(t, err)
	require.NoError(t, loop.ReloadProviderAndConfig(context.Background(), provider, next))
	require.Empty(t, loop.BrowserManagers(), "real reload must prune the removed manager")
	require.Same(t, pool, loop.BrowserPool(), "reload must retain the same pool")
	if manager.Started() {
		t.Error("#2174: pool-present reload left removed manager Started()=true; want false BEFORE fixture cleanup")
	}
	select {
	case startedAtPoolCancellation := <-cancelled:
		require.False(t, startedAtPoolCancellation, "#2174: manager must already be shut down when pool.Close(key) cancels that key's startup")
		t.Logf("#2174 pool-close witness: key=%s manager_started_at_cancellation=%v", key.String(), startedAtPoolCancellation)
	case <-time.After(2 * time.Second):
		t.Error("#2174: pool.Close(removed key) did not cancel its real in-progress startup BEFORE fixture cleanup")
	}
	select {
	case acquireErr := <-acquired:
		acquired <- acquireErr
		require.True(t, errors.Is(acquireErr, context.Canceled), "#2174: only the removed key's pool close cancels the startup; got %v", acquireErr)
	case <-time.After(2 * time.Second):
		t.Error("#2174: removed key's pool startup did not join BEFORE fixture cleanup")
	}
}

func copy2174PoolExecutable(t *testing.T, source, destination string) {
	t.Helper()
	input, err := os.Open(source)
	require.NoError(t, err)
	defer func() { require.NoError(t, input.Close()) }()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	require.NoError(t, err)
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	require.NoError(t, copyErr)
	require.NoError(t, closeErr)
}
