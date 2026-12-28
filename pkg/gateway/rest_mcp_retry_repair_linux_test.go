//go:build linux

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPRetryReportsInstallClearFailure(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	require.NotZero(t, os.Geteuid(), "permission failure must be exercised by a non-root account")
	t.Logf("effective uid=%d: actual non-root permission test", os.Geteuid())
	api, work := retryFixture(t, "enforce")
	root := filepath.Join(work, "clear-failed")
	cfg := retryCfg(t, root, "exit", 0, false)
	missing := cfg
	missing.Command = filepath.Join(work, "absent-normal-command")
	retryConfigure(t, api, "clear-failed", missing, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, api.agentLoop.ReconcileMCP(ctx))
	status, _, _ := api.agentLoop.MCPServerStatus("clear-failed")
	require.Equal(t, "error", status, "normal start must genuinely have failed before Retry may clear")
	retryConfigure(t, api, "clear-failed", cfg, true)
	cache := retrySeed(t, api.homePath, "clear-failed", true)
	blocked := filepath.Join(cache.NPM, "_npx", "blocked")
	require.NoError(t, os.MkdirAll(blocked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(blocked, "keep"), []byte("unfinished-install"), 0o600))
	require.NoError(t, os.Chmod(blocked, 0o500))
	t.Cleanup(func() { require.NoError(t, os.Chmod(blocked, 0o700)) })
	err := os.WriteFile(filepath.Join(blocked, "write-control"), []byte("must-not-write"), 0o600)
	require.ErrorIs(t, err, os.ErrPermission, "instrument must observe actual permission denial, not a configured mode only")
	retryLimits(t, 4*time.Second, time.Second, time.Second)
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "clear-failed", "/test"))
	require.False(t, answer.Success)
	require.Equal(t, "The server did not start, and Omnipus could not clear its unfinished installation. The log has the details.", answer.Message)
	require.NotContains(t, answer.Message, blocked)
	require.Len(t, retryEvents(t, root, "start"), 1, "failed clearing must not cause another start")
	retryMarker(t, filepath.Join(blocked, "keep"), "unfinished-install")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
}

func TestMCPRetryUnsupportedProtocolEndsAttemptAndHelper(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	root := filepath.Join(work, "unsupported")
	cfg := retryCfg(t, root, "unsupported", 0, true)
	retryConfigure(t, api, "unsupported", cfg, false)
	before := retryLiveCount(root, "helper")
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "unsupported", "/test"))
	require.False(t, answer.Success)
	require.Contains(t, answer.Message, "connection failed")
	require.Len(t, retryEvents(t, root, "initialize"), 1, "control: the unsupported initialize path really ran")
	require.Len(t, retryEvents(t, root, "start"), 1)
	require.Len(t, retryEvents(t, root, "helper"), before+1, "control: the attempt started a real helper")
	require.Equal(t, 0, retryLiveCount(root, "start"), "failed handshake returned with its program still running")
	require.Equal(t, before, retryLiveCount(root, "helper"), "failed handshake returned with an extra helper")
	time.Sleep(100 * time.Millisecond)
	require.Equal(t, 0, retryLiveCount(root, "start"))
	require.Equal(t, before, retryLiveCount(root, "helper"))
}

func retryReleaseTools(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(root, "release-tools"), []byte("release"), 0o600))
}

func TestMCPRetryOldRemovalPreservesReplacement(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	oldRoot := filepath.Join(work, "old")
	oldCfg := retryCfg(t, oldRoot, "serve", 30*time.Second, false)
	retryConfigure(t, api, "replacement", oldCfg, false)
	retrySeed(t, api.homePath, "replacement", true)
	blockerRoot := filepath.Join(work, "remove-blocker")
	blocker := retryCfg(t, blockerRoot, "gate-tools", 0, false)
	retryConfigure(t, api, "remove-blocker", blocker, true)
	oldAnswer := make(chan *httptest.ResponseRecorder, 1)
	go func() { oldAnswer <- retryRoute(api, http.MethodPost, "replacement", "/test") }()
	retryWait(t, func() bool { return len(retryEvents(t, oldRoot, "initialize")) == 1 }, 5*time.Second, "old Retry running")
	removed := make(chan *httptest.ResponseRecorder, 1)
	go func() { removed <- retryRoute(api, http.MethodDelete, "replacement", "") }()
	retryWait(t, func() bool { return len(retryEvents(t, blockerRoot, "tools-wait")) == 1 }, 5*time.Second, "old removal paused in real reconciliation")
	_, exists := api.agentLoop.MCPServersSnapshot()["replacement"]
	require.False(t, exists, "old entry has gone before replacement is added")
	select {
	case recorder := <-oldAnswer:
		answer := retryResponse(t, recorder)
		require.False(t, answer.Success)
		require.Contains(t, answer.Message, "was removed")
		oldAnswer <- recorder
	case <-time.After(5 * time.Second):
		t.Fatal("old Retry has not completed its early cleanup before re-add")
	}
	// The replacement owns new contents; old contents could legitimately have
	// been removed by the cancelled Retry before this re-add.
	cache := retrySeed(t, api.homePath, "replacement", true)
	nextRoot := filepath.Join(work, "replacement")
	nextCfg := retryCfg(t, nextRoot, "gate-tools", 0, false)
	retryConfigure(t, api, "replacement", nextCfg, false)
	nextAnswer := make(chan *httptest.ResponseRecorder, 1)
	go func() { nextAnswer <- retryRoute(api, http.MethodPost, "replacement", "/test") }()
	retryWait(t, func() bool { return len(retryEvents(t, nextRoot, "tools-wait")) == 1 }, 5*time.Second, "replacement Retry admitted")
	require.Equal(t, 1, retryLiveCount(nextRoot, "start"))
	retryReleaseTools(t, blockerRoot)
	select {
	case recorder := <-removed:
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("old removal did not finish after its connecting pass was released")
	}
	require.Equal(t, 1, retryLiveCount(nextRoot, "start"), "old removal cancelled the replacement Retry")
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	select {
	case recorder := <-nextAnswer:
		t.Fatalf("replacement ended before peer release: %s", recorder.Body.String())
	default:
	}
	retryReleaseTools(t, nextRoot)
	select {
	case recorder := <-nextAnswer:
		answer := retryResponse(t, recorder)
		require.True(t, answer.Success, answer.Message)
		require.NotNil(t, answer.Tools)
		require.Equal(t, []string{"alpha", "zeta"}, *answer.Tools)
	case <-time.After(5 * time.Second):
		t.Fatal("replacement Retry was not allowed to finish")
	}
	select {
	case recorder := <-oldAnswer:
		require.False(t, retryResponse(t, recorder).Success)
	case <-time.After(5 * time.Second):
		t.Fatal("old Retry survived its removal")
	}
}

func TestMCPRetryRejectsEntryRemovedBeforeAdmission(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	root := filepath.Join(work, "stale-entry")
	cfg := retryCfg(t, root, "serve", 0, false)
	retryConfigure(t, api, "stale-entry", cfg, false)
	captured := api.agentLoop.MCPServersSnapshot()["stale-entry"]
	removed := retryRoute(api, http.MethodDelete, "stale-entry", "")
	require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tools, err := retryInvoke(ctx, "stale-entry", captured, func() bool { _, found := api.agentLoop.MCPServersSnapshot()["stale-entry"]; return found }, func() bool { return false })
	require.ErrorIs(t, err, mcp.ErrServerRemoved)
	require.Nil(t, tools)
	require.Empty(t, retryEvents(t, root, "start"), "a captured deleted entry must never start later")
	_, err = os.Lstat(filepath.Join(api.homePath, "cache", "mcp"))
	require.ErrorIs(t, err, os.ErrNotExist, "late rejected Retry must not recreate its download tree")
}

func TestMCPRetryShutdownEndsAllAttemptPrograms(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	roots := []string{filepath.Join(work, "shutdown-one"), filepath.Join(work, "shutdown-two")}
	answers := make(chan *httptest.ResponseRecorder, 2)
	for i, name := range []string{"shutdown-one", "shutdown-two"} {
		cfg := retryCfg(t, roots[i], "serve", 30*time.Second, true)
		retryConfigure(t, api, name, cfg, false)
		go func() { answers <- retryRoute(api, http.MethodPost, name, "/test") }()
	}
	for _, root := range roots {
		retryWait(t, func() bool { return len(retryEvents(t, root, "initialize")) == 1 }, 5*time.Second, "active Retry before shutdown")
		require.Equal(t, 1, retryLiveCount(root, "start"))
		require.Equal(t, 1, retryLiveCount(root, "helper"))
	}
	runGracefulShutdown(&services{homePath: api.homePath}, api.agentLoop, nil, shutdownBudget{total: 4 * time.Second, margin: time.Second}, shutdownBackgroundStops{})
	for _, root := range roots {
		require.Equal(t, 0, retryLiveCount(root, "start"), "shutdown returned with a Retry program")
		require.Equal(t, 0, retryLiveCount(root, "helper"), "shutdown returned with a Retry helper")
	}
	for range roots {
		select {
		case recorder := <-answers:
			require.False(t, retryResponse(t, recorder).Success)
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown did not finish an active Retry request")
		}
	}
}

func TestMCPRetryPreservesInstallDuringFirstConnectingPass(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	root := filepath.Join(work, "first-running")
	cfg := retryCfg(t, root, "test-only", 0, false)
	retryConfigure(t, api, "first-running", cfg, true)
	cache := retrySeed(t, api.homePath, "first-running", true)
	blockerRoot := filepath.Join(work, "first-pass-blocker")
	blocker := retryCfg(t, blockerRoot, "gate-tools", 0, false)
	retryConfigure(t, api, "first-pass-blocker", blocker, true)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	connected := make(chan error, 1)
	go func() { connected <- api.agentLoop.ReconcileMCP(ctx) }()
	retryWait(t, func() bool {
		return len(retryEvents(t, root, "tools")) == 1 && len(retryEvents(t, blockerRoot, "tools-wait")) == 1
	}, 5*time.Second, "first real pass waiting after target handshake")
	require.Equal(t, 1, retryLiveCount(root, "start"), "control: original program is actually running")
	status, _, _ := api.agentLoop.MCPServerStatus("first-running")
	require.Equal(t, "disconnected", status, "control: first pass has not published the manager yet")
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "first-running", "/test"))
	require.False(t, answer.Success)
	require.Contains(t, answer.Message, "connection failed")
	require.Len(t, retryEvents(t, root, "start"), 2, "one live normal program and exactly one failed Retry")
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
	require.Equal(t, 1, retryLiveCount(root, "start"), "first normal program must stay running")
	retryReleaseTools(t, blockerRoot)
	require.NoError(t, <-connected)
	status, _, _ = api.agentLoop.MCPServerStatus("first-running")
	require.Equal(t, "connected", status)
}

func TestMCPRetryDisabledServerNeverClearsInstall(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	cfg := retryCfg(t, filepath.Join(work, "disabled"), "exit", 0, false)
	retryConfigure(t, api, "disabled", cfg, false)
	cache := retrySeed(t, api.homePath, "disabled", true)
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "disabled", "/test"))
	require.False(t, answer.Success)
	require.Len(t, retryEvents(t, filepath.Join(work, "disabled"), "start"), 1)
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
}
