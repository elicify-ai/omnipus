package systools_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// The clean-up of a removed server could not finish. The answer says how to go
// on, and repeating the call deletes the downloads.
func TestMCPRemove_RepeatFinishesCleanup(t *testing.T) {
	deps, cfg := newTestDepsWithCredStore(t)
	deps.Home = t.TempDir()
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"srv": {Enabled: true, Type: "stdio", Command: "npx"}}
	cache, err := environmentsetup.EnsureServerCache(deps.Home, "srv")
	if err != nil {
		t.Fatal(err)
	}
	// A link in the way of the download folders is refused.
	folder := filepath.Dir(cache.NPM)
	parent := filepath.Dir(folder)
	if err = errors.Join(os.Rename(parent, parent+"-moved"), os.Symlink(parent+"-moved", parent)); err != nil {
		t.Fatal(err)
	}
	remove := systools.NewMCPRemoveTool(deps)
	call := func() map[string]any {
		t.Helper()
		res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "srv", "confirm": true}))
		return resultJSON(t, res.ForLLM)
	}
	m := call()
	if warning, _ := m["cache_cleanup_warning"].(string); m["removed"] != true || !strings.Contains(warning, `expected_revision "absent"`) {
		t.Fatalf("want a saved removal and a warning that says how to go on, got %v", m)
	}
	if m["revision"] != "absent" {
		t.Fatalf("instrument: the repeat uses the revision of the answer, got %v", m["revision"])
	}

	if err = errors.Join(os.Remove(parent), os.Rename(parent+"-moved", parent)); err != nil {
		t.Fatal(err)
	}
	m = call()
	if warning, ok := m["cache_cleanup_warning"]; m["removed"] != true || ok {
		t.Fatalf("want a finished clean-up, got warning %v in %v", warning, m)
	}
	if _, err := os.Lstat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the download folder is still there (err=%v)", err)
	}
	if m = call(); m["removed"] == true {
		t.Fatalf("nothing is left to do, want an error, got %v", m)
	}
}

// A stored value that another server still uses stays.
func TestMCPRemove_KeepsValueOfAnotherServer(t *testing.T) {
	deps, cfg := newTestDepsWithCredStore(t)
	shared := map[string]string{"X-Key": "mcp_shared"}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"srv":   {Enabled: true, Type: "http", URL: "https://srv.example.invalid/mcp", HeaderRefs: shared},
		"other": {Enabled: true, Type: "http", URL: "https://other.example.invalid/mcp", HeaderRefs: shared},
	}
	if err := deps.CredStore.Set("mcp_shared", "value"); err != nil {
		t.Fatal(err)
	}
	remove := systools.NewMCPRemoveTool(deps)
	for _, step := range []struct {
		name   string
		stored bool
	}{{"srv", true}, {"other", false}} {
		res := remove.Execute(context.Background(), systools.WithCurrentRevisionForTest(remove, map[string]any{"name": step.name, "confirm": true}))
		if m := resultJSON(t, res.ForLLM); m["removed"] != true || m["cred_cleanup_warning"] != nil {
			t.Fatalf("remove %s: %s", step.name, res.ForLLM)
		}
		if _, err := deps.CredStore.Get("mcp_shared"); (err == nil) != step.stored {
			t.Fatalf("after removing %s: stored=%v, want %v", step.name, err == nil, step.stored)
		}
	}
}
