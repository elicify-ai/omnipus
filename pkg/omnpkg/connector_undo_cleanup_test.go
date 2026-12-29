package omnpkg_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// disconnectHost runs atDisconnect when the running servers are reconciled.
type disconnectHost struct {
	*credHost
	atDisconnect func()
}

func (h *disconnectHost) ReconcileMCP() error {
	h.atDisconnect()
	return h.credHost.ReconcileMCP()
}

// TestConnectorUndoDownloads: undoing an added connector deletes its download
// folder, after the disconnect and only when no connector has that name again.
func TestConnectorUndoDownloads(t *testing.T) {
	setup := func(t *testing.T) (*disconnectHost, omnpkg.JournalItem, string, string) {
		t.Helper()
		h := &disconnectHost{credHost: newCredHost(t), atDisconnect: func() {}}
		items, err := planAndWrite(t, h.credHost, stdioRecord("github"))
		require.NoError(t, err)
		raw := []byte(`{"tools":{"mcp":{"servers":{"github":{}}}}}`)
		require.NoError(t, os.WriteFile(filepath.Join(h.Home(), "config.json"), raw, 0o600))
		own, err := environmentsetup.EnsureServerCache(h.Home(), "github")
		require.NoError(t, err)
		other, err := environmentsetup.EnsureServerCache(h.Home(), "github2")
		require.NoError(t, err)
		return h, *items[0], filepath.Dir(own.NPM), filepath.Dir(other.NPM)
	}

	t.Run("deleted after the disconnect", func(t *testing.T) {
		h, item, own, other := setup(t)
		h.atDisconnect = func() { require.DirExists(t, own, "the server may still use its folder") }
		require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, item))
		require.Equal(t, 1, h.ReconcileCalls)
		require.NoDirExists(t, own)
		require.DirExists(t, other)
	})
	t.Run("added again under the same name", func(t *testing.T) {
		h, item, own, _ := setup(t)
		h.atDisconnect = func() { h.Config.Tools.MCP.Servers["github"] = config.MCPServerConfig{} }
		require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, item))
		require.DirExists(t, own)
	})
	t.Run("a folder that cannot be deleted leaves the undo unfinished", func(t *testing.T) {
		h, item, own, _ := setup(t)
		// A link in the way is refused.
		parent := filepath.Dir(own)
		require.NoError(t, os.Rename(parent, parent+"-moved"))
		require.NoError(t, os.Symlink(parent+"-moved", parent))
		require.Error(t, connectorKindUnderTest(t).Undo(context.Background(), h, item))
		left := lastCheckpoint(t, h.fakeHost, item.Ref)
		require.NotEqual(t, omnpkg.ItemStateUndone, left.State)

		require.NoError(t, os.Remove(parent))
		require.NoError(t, os.Rename(parent+"-moved", parent))
		require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, left))
		require.Equal(t, omnpkg.ItemStateUndone, lastCheckpoint(t, h.fakeHost, item.Ref).State)
		require.NoDirExists(t, own)
	})
}

// notAppliedHost saves the settings, but the running ones stay as they were
// while refreshErr is set.
type notAppliedHost struct {
	*credHost
	running    *config.Config
	refreshErr error
}

func (h *notAppliedHost) RunningConfig() *config.Config { return h.running }

func (h *notAppliedHost) UpdateConfig(fn func(*config.Config) error) (omnpkg.WriteResult, error) {
	res, err := h.credHost.UpdateConfig(fn)
	if err != nil {
		return res, err
	}
	raw, err := json.Marshal(map[string]any{"tools": map[string]any{"mcp": map[string]any{"servers": h.Config.Tools.MCP.Servers}}})
	if err == nil {
		err = os.WriteFile(h.ConfigPath(), raw, 0o600)
	}
	if err != nil {
		return res, err
	}
	if h.refreshErr != nil {
		return res, h.refreshErr
	}
	h.running = h.Config
	return res, nil
}

// TestConnectorUndoSavedButNotApplied: the undo is saved, but the running
// settings still have the imported server. The undo stays unfinished until
// they took the save in and the downloads are gone.
func TestConnectorUndoSavedButNotApplied(t *testing.T) {
	h := &notAppliedHost{credHost: newCredHost(t), refreshErr: errors.New("the running settings could not be refreshed")}
	h.running = h.Config
	items, err := planAndWrite(t, h.credHost, stdioRecord("github"))
	require.NoError(t, err)
	item := *items[0]
	raw := []byte(`{"tools":{"mcp":{"servers":{"github":{}}}}}`)
	require.NoError(t, os.WriteFile(h.ConfigPath(), raw, 0o600))
	running := config.Config{Tools: h.Config.Tools}
	running.Tools.MCP.Servers = maps.Clone(h.Config.Tools.MCP.Servers)
	h.running = &running
	cache, err := environmentsetup.EnsureServerCache(h.Home(), "github")
	require.NoError(t, err)
	folder := filepath.Dir(cache.NPM)

	for range 2 { // the undo and a repeat, both without a refresh
		err := connectorKindUnderTest(t).Undo(context.Background(), h, item)
		require.ErrorIs(t, err, h.refreshErr)
		require.NotContains(t, h.Config.Tools.MCP.Servers, "github", "instrument: the undo is saved")
		require.Contains(t, h.running.Tools.MCP.Servers, "github", "instrument: but not in use")
		item = lastCheckpoint(t, h.fakeHost, item.Ref)
		require.Equal(t, omnpkg.ItemStateWritten, item.State, "the undo is not finished")
		require.DirExists(t, folder)
	}

	h.refreshErr = nil
	require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, item))
	require.NotContains(t, h.running.Tools.MCP.Servers, "github")
	require.NoDirExists(t, folder)
	require.Equal(t, omnpkg.ItemStateUndone, lastCheckpoint(t, h.fakeHost, item.Ref).State)
}
