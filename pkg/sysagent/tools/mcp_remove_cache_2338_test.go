package systools_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// #2338: a server removed by an agent leaves no cache folder behind, and the
// folder is still there while the server is being disconnected.
func TestMCPRemove_RemovesItsCacheFolder(t *testing.T) {
	deps, cfg := newTestDeps(t)
	deps.Home = t.TempDir()
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"srv": {Enabled: true, Type: "stdio", Command: "npx"},
	}
	cache, err := environmentsetup.EnsureServerCache(deps.Home, "srv")
	if err != nil {
		t.Fatal(err)
	}
	var thereAtDisconnect bool
	deps.ReconcileMCP = func(context.Context) error {
		_, statErr := os.Stat(cache.NPM)
		thereAtDisconnect = statErr == nil
		return nil
	}
	remove := systools.NewMCPRemoveTool(deps)
	res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "srv", "confirm": true}))
	m := resultJSON(t, res.ForLLM)
	if m["removed"] != true {
		t.Fatalf("remove failed: %s", res.ForLLM)
	}
	if warning, ok := m["cache_cleanup_warning"]; ok {
		t.Fatalf("unexpected warning: %v", warning)
	}
	if !thereAtDisconnect {
		t.Fatal("the cache folder was removed before the server was disconnected")
	}
	if _, err := os.Lstat(filepath.Dir(cache.NPM)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the cache folder is still there (err=%v)", err)
	}
}
