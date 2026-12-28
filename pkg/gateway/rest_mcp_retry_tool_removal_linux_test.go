//go:build linux

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func retryToolDeps(api *restAPI) *systools.Deps {
	path := filepath.Join(api.homePath, "config.json")
	return &systools.Deps{
		Home:         api.homePath,
		ConfigPath:   path,
		GetCfg:       api.agentLoop.GetConfig,
		MutateConfig: api.agentLoop.MutateConfig,
		UpdateConfigLocked: func(change func(map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
			return config.UpdateConfigFile(path, change, opts...)
		},
		LockConfigWrites: func() func() { api.configMu.Lock(); return api.configMu.Unlock },
		ReconcileMCP:     api.agentLoop.ReconcileMCP,
		MCPStatus:        api.agentLoop.MCPServerStatus,
	}
}

func retryToolRevision(t *testing.T, deps *systools.Deps, name string) string {
	t.Helper()
	res := systools.NewMCPListTool(deps).Execute(context.Background(), map[string]any{"name": name})
	require.NotNil(t, res)
	require.False(t, res.IsError, res.ForLLM)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload))
	servers, ok := payload["servers"].([]any)
	require.True(t, ok, res.ForLLM)
	require.Len(t, servers, 1, res.ForLLM)
	server, ok := servers[0].(map[string]any)
	require.True(t, ok, res.ForLLM)
	require.Equal(t, name, server["name"])
	revision, ok := server["revision"].(string)
	require.True(t, ok, res.ForLLM)
	require.NotEmpty(t, revision)
	require.NotEqual(t, "absent", revision, "removal must carry the actual configured entry's revision")
	return revision
}

func retryToolRemoved(t *testing.T, result *tools.ToolResult, name string) {
	t.Helper()
	require.NotNil(t, result)
	require.False(t, result.IsError, result.ForLLM)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &payload))
	require.Equal(t, name, payload["name"])
	require.Equal(t, true, payload["removed"])
	require.Equal(t, "absent", payload["revision"])
	require.NotContains(t, payload, "cache_cleanup_warning", result.ForLLM)
}

func TestMCPRetryAgentRemovalCancelsBeforeDeleting(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	root := filepath.Join(work, "tool-remove-running")
	cfg := retryCfg(t, root, "serve", 30*time.Second, true)
	retryConfigure(t, api, "tool-remove-running", cfg, false)
	cache := retrySeed(t, api.homePath, "tool-remove-running", true)
	deps := retryToolDeps(api)
	revision := retryToolRevision(t, deps, "tool-remove-running")
	answers := make(chan *httptest.ResponseRecorder, 1)
	go func() { answers <- retryRoute(api, http.MethodPost, "tool-remove-running", "/test") }()
	retryWait(t, func() bool { return len(retryEvents(t, root, "initialize")) == 1 }, 5*time.Second, "running connection test before tool removal")
	require.Equal(t, 1, retryLiveCount(root, "start"))
	require.Equal(t, 1, retryLiveCount(root, "helper"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	result := systools.NewMCPRemoveTool(deps).Execute(ctx, map[string]any{"name": "tool-remove-running", "confirm": true, "expected_revision": revision})
	retryToolRemoved(t, result, "tool-remove-running")
	require.Less(t, time.Since(started), 5*time.Second, "tool removal must cancel instead of waiting for the slow peer")
	require.Equal(t, 0, retryLiveCount(root, "start"), "tool returned before its connection-test program ended")
	require.Equal(t, 0, retryLiveCount(root, "helper"), "tool returned before the program's helper ended")
	select {
	case recorder := <-answers:
		answer := retryResponse(t, recorder)
		require.False(t, answer.Success)
		require.Contains(t, answer.Message, "was removed")
	case <-time.After(5 * time.Second):
		t.Fatal("tool removal did not finish the connection-test request")
	}
	_, exists := api.agentLoop.MCPServersSnapshot()["tool-remove-running"]
	require.False(t, exists)
	data, err := os.ReadFile(filepath.Join(api.homePath, "config.json"))
	require.NoError(t, err)
	var persisted config.Config
	require.NoError(t, json.Unmarshal(data, &persisted))
	_, exists = persisted.Tools.MCP.Servers["tool-remove-running"]
	require.False(t, exists)
	_, err = os.Lstat(filepath.Dir(cache.NPM))
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Len(t, retryEvents(t, root, "start"), 1, "removal must not start a later normal connection")
}

func TestMCPRetryAgentOldRemovalPreservesReplacement(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	api, work := retryFixture(t, "permissive")
	oldRoot := filepath.Join(work, "tool-old")
	oldCfg := retryCfg(t, oldRoot, "serve", 30*time.Second, false)
	retryConfigure(t, api, "tool-replacement", oldCfg, false)
	retrySeed(t, api.homePath, "tool-replacement", true)
	blockerRoot := filepath.Join(work, "tool-remove-blocker")
	blocker := retryCfg(t, blockerRoot, "gate-tools", 0, false)
	retryConfigure(t, api, "tool-remove-blocker", blocker, true)
	deps := retryToolDeps(api)
	revision := retryToolRevision(t, deps, "tool-replacement")
	oldAnswer := make(chan *httptest.ResponseRecorder, 1)
	go func() { oldAnswer <- retryRoute(api, http.MethodPost, "tool-replacement", "/test") }()
	retryWait(t, func() bool { return len(retryEvents(t, oldRoot, "initialize")) == 1 }, 5*time.Second, "old connection test running")
	removed := make(chan *tools.ToolResult, 1)
	go func() {
		removed <- systools.NewMCPRemoveTool(deps).Execute(context.Background(), map[string]any{"name": "tool-replacement", "confirm": true, "expected_revision": revision})
	}()
	retryWait(t, func() bool { return len(retryEvents(t, blockerRoot, "tools-wait")) == 1 }, 5*time.Second, "tool removal paused in real reconciliation")
	_, exists := api.agentLoop.MCPServersSnapshot()["tool-replacement"]
	require.False(t, exists)
	select {
	case recorder := <-oldAnswer:
		answer := retryResponse(t, recorder)
		require.False(t, answer.Success)
		require.Contains(t, answer.Message, "was removed")
	case <-time.After(5 * time.Second):
		t.Fatal("old connection test did not finish before re-add")
	}
	// The replacement gets new contents only after the removed test has ended.
	cache := retrySeed(t, api.homePath, "tool-replacement", true)
	nextRoot := filepath.Join(work, "tool-replacement")
	nextCfg := retryCfg(t, nextRoot, "gate-tools", 0, false)
	retryConfigure(t, api, "tool-replacement", nextCfg, false)
	nextAnswer := make(chan *httptest.ResponseRecorder, 1)
	go func() { nextAnswer <- retryRoute(api, http.MethodPost, "tool-replacement", "/test") }()
	retryWait(t, func() bool { return len(retryEvents(t, nextRoot, "tools-wait")) == 1 }, 5*time.Second, "replacement connection test admitted")
	require.Equal(t, 1, retryLiveCount(nextRoot, "start"))
	retryReleaseTools(t, blockerRoot)
	select {
	case result := <-removed:
		retryToolRemoved(t, result, "tool-replacement")
	case <-time.After(5 * time.Second):
		t.Fatal("old tool removal did not finish after reconciliation was released")
	}
	require.Equal(t, 1, retryLiveCount(nextRoot, "start"), "old tool removal cancelled the replacement")
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
	select {
	case recorder := <-nextAnswer:
		t.Fatalf("replacement ended before peer release: %s", recorder.Body.String())
	default:
	}
	current, exists := api.agentLoop.MCPServersSnapshot()["tool-replacement"]
	require.True(t, exists)
	require.Equal(t, nextCfg.Args, current.Args)
	retryReleaseTools(t, nextRoot)
	select {
	case recorder := <-nextAnswer:
		answer := retryResponse(t, recorder)
		require.True(t, answer.Success, answer.Message)
		require.NotNil(t, answer.Tools)
		require.Equal(t, []string{"alpha", "zeta"}, *answer.Tools)
	case <-time.After(5 * time.Second):
		t.Fatal("replacement connection test was not allowed to finish")
	}
}
