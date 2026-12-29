package systools_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// removalWithBlockedDownloads has one server, whose download folder cannot be
// deleted because a link is in the way.
func removalWithBlockedDownloads(t *testing.T, name string) (deps *systools.Deps, cfg *config.Config, folder string) {
	t.Helper()
	deps, cfg = newTestDepsWithCredStore(t)
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{name: {Enabled: true, Type: "stdio", Command: "npx"}}
	deps.ReconcileMCP = func(context.Context) error { return nil }
	cache, err := environmentsetup.EnsureServerCache(deps.Home, name)
	require.NoError(t, err)
	folder = filepath.Dir(cache.NPM)
	parent := filepath.Dir(folder)
	require.NoError(t, os.Rename(parent, parent+"-moved"))
	require.NoError(t, os.Symlink(parent+"-moved", parent))
	return deps, cfg, folder
}

// removeServer calls remove_mcp_server with the server's current revision.
func removeServer(t *testing.T, deps *systools.Deps, name string) map[string]any {
	t.Helper()
	remove := systools.NewMCPRemoveTool(deps)
	res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": name, "confirm": true}))
	return resultJSON(t, res.ForLLM)
}

// TestMCPRemove_DownloadsLeftIsNotWorking: the server is gone, only its
// downloads are left. The verdict names them.
func TestMCPRemove_DownloadsLeftIsNotWorking(t *testing.T) {
	deps, _, _ := removalWithBlockedDownloads(t, "srv")
	m := removeServer(t, deps, "srv")
	require.Equal(t, true, m["removed"])
	require.Contains(t, m, "cache_cleanup_warning", "instrument: the downloads are left")
	require.Equal(t, "partly saved", m["outcome"])
	require.Equal(t, []any{"download folder deletion"}, m["missing_parts"])
	require.Equal(t, "the server was removed but its download folder could not be deleted", m["reason"])
}

// TestMCPRemove_AddedAgainStays: a removal is unfinished and a server of the
// same name is added. Repeating the old removal is refused, whatever the
// server is called.
func TestMCPRemove_AddedAgainStays(t *testing.T) {
	for _, name := range []string{"srv", "NOT_FOUND"} {
		t.Run(name, func(t *testing.T) {
			deps, cfg, folder := removalWithBlockedDownloads(t, name)
			m := removeServer(t, deps, name)
			require.Contains(t, m, "cache_cleanup_warning", "instrument: the removal is unfinished")
			require.Equal(t, "absent", m["revision"])
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{name: {Enabled: true, Type: "stdio", Command: "npx"}}

			res := systools.NewMCPRemoveTool(deps).Execute(context.Background(),
				map[string]any{"name": name, "confirm": true, "expected_revision": "absent"})
			require.True(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, `"CONFLICT"`)
			require.Contains(t, cfg.Tools.MCP.Servers, name)
			require.DirExists(t, folder)
		})
	}
}

// TestMCPRemove_NotDisconnected: the server could not be disconnected, or a
// running test of it did not end. The verdict says so, and a repeat tries it
// again.
func TestMCPRemove_NotDisconnected(t *testing.T) {
	check := func(t *testing.T, deps *systools.Deps, repair func()) {
		t.Helper()
		m := removeServer(t, deps, "srv")
		require.Equal(t, true, m["removed"])
		require.Equal(t, "saved but not working", m["outcome"])
		require.Contains(t, m["reason"], "live disconnect not confirmed: ")

		repair()
		m = removeServer(t, deps, "srv")
		require.Equal(t, true, m["removed"], "%v", m)
		require.Equal(t, "working", m["outcome"])
		m = removeServer(t, deps, "srv")
		require.NotEqual(t, true, m["removed"], "nothing is left to do")
	}
	setup := func(t *testing.T) *systools.Deps {
		t.Helper()
		deps, cfg := newTestDepsWithCredStore(t)
		cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"srv": {Enabled: true, Type: "http", URL: "https://srv.example.invalid/mcp"}}
		deps.ReconcileMCP = func(context.Context) error { return nil }
		return deps
	}
	t.Run("the disconnect failed", func(t *testing.T) {
		deps := setup(t)
		result := errors.New("scripted disconnect failure")
		deps.ReconcileMCP = func(context.Context) error { return result }
		check(t, deps, func() { result = nil })
	})
	t.Run("a test did not end", func(t *testing.T) {
		deps := setup(t)
		reached, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(ended)
			_, _ = mcp.RetryServer(context.Background(), "srv", config.MCPServerConfig{},
				func() bool { close(reached); <-release; return false }, func() bool { return true })
		}()
		<-reached
		check(t, deps, func() { close(release); <-ended })
	})
}
