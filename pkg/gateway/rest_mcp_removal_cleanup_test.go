// rest_mcp_removal_cleanup_test.go: what a removal still owes when it was
// interrupted, repeated or done through the undo of an import.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// TestDeleteMCPServer_RepeatWhileReloadIsOwed: the server is gone, but its
// agents could not be refreshed. Removing it again tries the refresh again
// and says what came of it, instead of "not found".
func TestDeleteMCPServer_RepeatWhileReloadIsOwed(t *testing.T) {
	setup := func(t *testing.T) (*restAPI, *int, *error) {
		t.Helper()
		api := newTestRestAPIWithHome(t)
		seedRemovalInstall(t, api, "mail", "mail2")
		reloads, result := new(int), new(error)
		*result = errScriptedReload
		api.agentLoop.SetReloadFunc(func() error { *reloads++; return *result })
		w := deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), mcpRemovedNotReloadedText)
		require.Equal(t, 1, *reloads)
		return api, reloads, result
	}
	t.Run("removed again", func(t *testing.T) {
		api, reloads, result := setup(t)
		w := deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), mcpRemovedNotReloadedText)
		require.Equal(t, 2, *reloads, "the refresh must be tried again")

		w = deleteRemovalServer(api, "never-there")
		require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
		require.Equal(t, 2, *reloads)

		*result = nil
		w = deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var answer map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
		require.Equal(t, map[string]string{"status": "removed", "id": "mail"}, answer)
		require.Equal(t, 3, *reloads)

		w = deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
		require.Equal(t, 3, *reloads, "nothing is owed any more")
	})
	t.Run("refreshed by a later save", func(t *testing.T) {
		api, reloads, result := setup(t)
		*result = nil
		require.Equal(t, http.StatusOK, putRemovalConfig(api, `{"gateway":{"log_level":"info"}}`).Code)
		require.Equal(t, 2, *reloads)
		require.Equal(t, http.StatusNotFound, deleteRemovalServer(api, "mail").Code)
		require.Equal(t, 2, *reloads)
	})
}

// TestDeleteMCPServer_PersonLeavesThePage: the request ends right after the
// click. The server is disconnected all the same.
func TestDeleteMCPServer_PersonLeavesThePage(t *testing.T) {
	const unused = "tracker" // no agent has it, so no reload follows
	w := newS03World(t, false, false)
	require.Equal(t, http.StatusCreated, addLiveServer(t, w, unused).Code)
	status, _, cause := w.loop.MCPServerStatus(unused)
	require.Equal(t, "connected", status, "instrument: the server is connected (%q)", cause)

	gone, leave := context.WithCancel(context.Background())
	leave()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/"+unused, nil).WithContext(gone)
	serveMCPServersWithSnapshot(w.api, httptest.NewRecorder(), req)
	require.NotContains(t, serversOf(t, readConfigDocument(t, w.api.configPath())), unused, "instrument: the server was removed")
	status, _, _ = w.loop.MCPServerStatus(unused)
	require.Equal(t, "disconnected", status)
}

// TestMCPRemoveTool_TurnIsStopped: the agent's turn is stopped right after
// remove_mcp_server saved the removal. The server is disconnected all the same.
func TestMCPRemoveTool_TurnIsStopped(t *testing.T) {
	const unused = "tracker" // no agent has it, so no refresh follows
	w := newS03World(t, false, false)
	require.Equal(t, http.StatusCreated, addLiveServer(t, w, unused).Code)
	status, _, cause := w.loop.MCPServerStatus(unused)
	require.Equal(t, "connected", status, "instrument: the server is connected (%q)", cause)

	turn, stop := context.WithCancel(context.Background())
	defer stop()
	deps := &systools.Deps{
		Home: w.home, ConfigPath: w.api.configPath(), GetCfg: w.loop.GetConfig,
		MutateConfig: w.loop.MutateConfig, MutateConfigContext: w.loop.MutateConfigContext,
		UpdateConfigLocked: func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
			require.NoError(t, turn.Err(), "instrument: the turn still runs when the removal is saved")
			defer stop()
			return config.UpdateConfigFile(w.api.configPath(), change, opts...)
		},
		LockConfigWrites: func() func() { return lockConfigWrites(&services{restAPIRef: w.api}) },
		ReconcileMCP:     w.loop.ReconcileMCP,
		MCPStatus:        w.loop.MCPServerStatus,
	}
	listed := systools.NewMCPListTool(deps).Execute(turn, map[string]any{"name": unused})
	revision := regexp.MustCompile(`"revision":\s*"([^"]+)"`).FindStringSubmatch(listed.ForLLM)
	require.Len(t, revision, 2, listed.ForLLM)
	res := systools.NewMCPRemoveTool(deps).Execute(turn, map[string]any{"name": unused, "confirm": true, "expected_revision": revision[1]})
	require.Error(t, turn.Err(), "instrument: the turn was stopped")
	require.NotContains(t, serversOf(t, readConfigDocument(t, w.api.configPath())), unused, "instrument: the server was removed")
	status, _, _ = w.loop.MCPServerStatus(unused)
	require.Equal(t, "disconnected", status, res.ForLLM)
	require.Contains(t, res.ForLLM, "Server disconnected and removed.")
}

// TestPackageUndo_EndsTestAndDeletesDownloads: undoing an import ends a test
// of the server it added and deletes that server's download folder. The
// folder of a server the import replaced stays.
func TestPackageUndo_EndsTestAndDeletesDownloads(t *testing.T) {
	folder := func(t *testing.T, f *b8GatewayFixture, name string) string {
		t.Helper()
		cache, err := environmentsetup.EnsureServerCache(f.api.homePath, name)
		require.NoError(t, err)
		return filepath.Dir(cache.NPM)
	}
	undoLive := func(t *testing.T, f *b8GatewayFixture) {
		t.Helper()
		answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		require.Empty(t, answer.KeptItems)
	}
	t.Run("live, while the server is tested", func(t *testing.T) {
		f := importConnectorOnly(t)
		t.Setenv(config.EnvHome, f.api.homePath)
		own, other := folder(t, f, "undo-mcp"), folder(t, f, "undo-mcp2")
		reached, release := make(chan struct{}, 8), make(chan struct{})
		silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reached <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer silent.Close()
		defer close(release)
		ended := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, err := mcp.RetryServer(ctx, "undo-mcp", config.MCPServerConfig{Enabled: true, Type: "http", URL: silent.URL},
				func() bool { return f.api.mcpServerExists("undo-mcp") }, func() bool { return false })
			ended <- err
		}()
		select {
		case <-reached:
		case err := <-ended:
			t.Fatalf("instrument: the test ended before it reached the server: %v", err)
		}

		undoLive(t, f)
		select {
		case err := <-ended:
			require.ErrorIs(t, err, mcp.ErrServerRemoved)
		case <-time.After(5 * time.Second):
			t.Error("the test of the removed server still runs")
		}
		require.NoDirExists(t, own)
		require.DirExists(t, other)
	})
	t.Run("start-up", func(t *testing.T) {
		f := importConnectorOnly(t)
		own, other := folder(t, f, "undo-mcp"), folder(t, f, "undo-mcp2")
		writeUndoIntent(t, f)
		f.api.recoverImportsBeforeListener(packageCtx(t))
		require.NotContains(t, serversOf(t, readConfigDocument(t, f.api.configPath())), "undo-mcp")
		require.NoDirExists(t, own)
		require.DirExists(t, other)
	})
	t.Run("replaced server", func(t *testing.T) {
		f, untouched := importReplacingServer(t)
		own := folder(t, f, "undo-mcp")
		undoLive(t, f)
		untouched(t)
		require.DirExists(t, own)
	})
}

// TestPackageUndo_SavedButNotApplied: the undo of an added server is saved,
// but the running settings cannot be refreshed. The undo is reported as
// unfinished, and the next start finishes it.
func TestPackageUndo_SavedButNotApplied(t *testing.T) {
	f := importConnectorOnly(t)
	t.Setenv(config.EnvHome, f.api.homePath)
	store := agentstore.New(f.api.homePath)
	createRemovalAgent(t, store, "agent-a", []config.AgentMCPServerBinding{{ID: "undo-mcp"}}, nil)
	cache, err := environmentsetup.EnsureServerCache(f.api.homePath, "undo-mcp")
	require.NoError(t, err)
	folder := filepath.Dir(cache.NPM)

	// The refresh after the save refuses an agent record it cannot read.
	record := filepath.Join(store.Dir(), "agent-a.json")
	var saved []byte
	restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		if path != f.api.configPath() || saved != nil {
			return nil
		}
		var readErr error
		if saved, readErr = os.ReadFile(record); readErr != nil {
			return readErr
		}
		return os.WriteFile(record, []byte("{broken"), 0o600)
	})
	defer restore()
	got := undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil)
	require.NotNil(t, saved, "instrument: the record was broken during the save")
	require.Equal(t, http.StatusInternalServerError, got.Code, "body=%s", got.Body)
	require.Contains(t, string(got.Body), string(omnpkg.CodeImportRollbackIncomplete))
	require.NotContains(t, serversOf(t, readConfigDocument(t, f.api.configPath())), "undo-mcp", "the undo is saved")
	require.DirExists(t, folder)

	require.NoError(t, os.WriteFile(record, saved, 0o600))
	f.api.recoverImportsBeforeListener(packageCtx(t))
	require.NotContains(t, f.api.agentLoop.GetConfig().Tools.MCP.Servers, "undo-mcp", "the running settings took it in")
	require.NoDirExists(t, folder)
}

// writeUndoIntent leaves an undo of f's import that has only been decided.
func writeUndoIntent(t *testing.T, f *b8GatewayFixture) {
	t.Helper()
	u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
	require.NoError(t, u.load())
	require.NoError(t, u.decide())
	require.NoError(t, u.writeIntent())
	u.close()
}

// TestPackageUndo_StartUpUsesTheChosenConfigFile: Omnipus was started with
// another config file. The unfinished undo works on that one, even when the
// config.json in the data folder cannot be read.
func TestPackageUndo_StartUpUsesTheChosenConfigFile(t *testing.T) {
	f := importConnectorOnly(t)
	store := agentstore.New(f.api.homePath)
	createRemovalAgent(t, store, "agent-a", []config.AgentMCPServerBinding{{ID: "undo-mcp"}, {ID: "undo-mcp2"}}, nil)
	writeUndoIntent(t, f)
	chosen := filepath.Join(t.TempDir(), "chosen.json")
	require.NoError(t, os.Rename(f.api.configPath(), chosen))
	require.NoError(t, os.WriteFile(f.api.configPath(), []byte("{broken"), 0o600))
	cfg, err := config.LoadConfig(chosen)
	require.NoError(t, err)
	require.Contains(t, cfg.Tools.MCP.Servers, "undo-mcp", "instrument: the chosen file has the server")

	bootRecoverImports(packageCtx(t), f.api.homePath, cfg, nil, withBootConfigPath(chosen), withBootCredentials(f.api.credStore))
	require.NotContains(t, serversOf(t, readConfigDocument(t, chosen)), "undo-mcp")
	require.NotContains(t, cfg.Tools.MCP.Servers, "undo-mcp")
	servers := recordOf(t, store, "agent-a").Tools.MCP.Servers
	require.Len(t, servers, 1)
	require.Equal(t, "undo-mcp2", servers[0].ID)
	kept, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err)
	require.Equal(t, "{broken", string(kept), "the unused file stays as it is")
}

// TestPackageHost_ConfigPathIsTheFileItWrites: ConfigPath names the file that
// UpdateConfig of the same Host writes, at start-up and while Omnipus runs.
func TestPackageHost_ConfigPathIsTheFileItWrites(t *testing.T) {
	check := func(t *testing.T, h omnpkg.Host, want string) {
		t.Helper()
		require.Equal(t, want, h.ConfigPath())
		require.NotContains(t, serversOf(t, readConfigDocument(t, want)), "marker", "instrument: not there yet")
		written, err := h.UpdateConfig(func(cfg *config.Config) error {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"marker": {Type: "http", URL: "https://marker.example.invalid/mcp"}}
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, omnpkg.PersistenceDone, written.Persistence)
		require.Contains(t, serversOf(t, readConfigDocument(t, h.ConfigPath())), "marker")
	}
	t.Run("start-up with a chosen file", func(t *testing.T) {
		home, chosen := t.TempDir(), filepath.Join(t.TempDir(), "chosen.json")
		cfg := config.DefaultConfig()
		cfg.Version = config.CurrentVersion
		require.NoError(t, os.WriteFile(chosen, b8JSON(t, cfg), 0o600))
		unused := filepath.Join(home, "config.json")
		require.NoError(t, os.WriteFile(unused, []byte("{broken"), 0o600))
		check(t, newBootPackageHost(packageHostDeps{
			home: home, configPath: chosen, configWriter: bootConfigWriter(chosen, cfg),
			config: func() *config.Config { return cfg },
		}), chosen)
		kept, err := os.ReadFile(unused)
		require.NoError(t, err)
		require.Equal(t, "{broken", string(kept))
	})
	t.Run("running", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		check(t, api.newPackageHost("", nil), api.configPath())
	})
}

// blockDownloads puts a link in the way of the download folders, which the
// clean-up refuses. The returned function takes it away again.
func blockDownloads(t *testing.T, folder string) (unblock func()) {
	t.Helper()
	parent := filepath.Dir(folder)
	require.NoError(t, os.Rename(parent, parent+"-moved"))
	require.NoError(t, os.Symlink(parent+"-moved", parent))
	return func() {
		require.NoError(t, os.Remove(parent))
		require.NoError(t, os.Rename(parent+"-moved", parent))
	}
}

// TestDeleteMCPServer_DownloadsCannotBeDeleted: the server is gone, but its
// download folder is not. The answer says so, and removing the server again
// finishes the clean-up.
func TestDeleteMCPServer_DownloadsCannotBeDeleted(t *testing.T) {
	setup := func(t *testing.T, reload func() error) (api *restAPI, folder string, unblock func()) {
		t.Helper()
		api = newTestRestAPIWithHome(t)
		seedRemovalInstall(t, api, "mail", "mail2")
		api.agentLoop.SetReloadFunc(reload)
		cache, err := environmentsetup.EnsureServerCache(api.homePath, "mail")
		require.NoError(t, err)
		folder = filepath.Dir(cache.NPM)
		unblock = blockDownloads(t, folder)
		w := deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "the server was removed, but its downloads could not be deleted")
		require.NotContains(t, serversOf(t, readConfigDocument(t, api.configPath())), "mail", "the removal is saved")
		return api, folder, unblock
	}
	t.Run("a repeat finishes it", func(t *testing.T) {
		api, folder, unblock := setup(t, func() error { return nil })
		w := deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "downloads could not be deleted")
		require.Equal(t, http.StatusNotFound, deleteRemovalServer(api, "never-there").Code)

		unblock()
		require.DirExists(t, folder, "instrument: the folder is still there")
		w = deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.NoDirExists(t, folder)
		require.Equal(t, http.StatusNotFound, deleteRemovalServer(api, "mail").Code, "nothing is left to do")
	})
	t.Run("the agents could not be refreshed either", func(t *testing.T) {
		result := errScriptedReload
		api, folder, unblock := setup(t, func() error { return result })
		w := deleteRemovalServer(api, "mail")
		require.Contains(t, w.Body.String(), "the running agents could not be refreshed")

		unblock()
		w = deleteRemovalServer(api, "mail")
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), mcpRemovedNotReloadedText)
		require.NoDirExists(t, folder)
		result = nil
		require.Equal(t, http.StatusOK, deleteRemovalServer(api, "mail").Code)
	})
}

// storedValuesFixture has one server, "wiki", with a stored header value.
func storedValuesFixture(t *testing.T) (*restAPI, *credentials.Store, string) {
	t.Helper()
	api := newTestRestAPIWithHome(t)
	store := credentials.NewStore(filepath.Join(api.homePath, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(make([]byte, 32)))
	t.Cleanup(store.Close)
	api.credStore = store
	require.Equal(t, http.StatusCreated, addServerWithHeader(t, api, "old-value").Code)
	entry, _ := serversOf(t, readConfigDocument(t, api.configPath()))["wiki"].(map[string]any)
	refs, _ := entry["header_refs"].(map[string]any)
	ref, _ := refs["X-Key"].(string)
	value, err := store.Get(ref)
	require.NoError(t, err)
	require.Equal(t, "old-value", value, "instrument: the value is stored")
	return api, store, ref
}

// addServerWithHeader adds the server "wiki" with the header X-Key.
func addServerWithHeader(t *testing.T, api *restAPI, value string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"name": "wiki", "transport": "http", "url": "http://127.0.0.1:1/mcp", "headers": map[string]string{"X-Key": value},
	})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", bytes.NewReader(body)))
	return w
}

// TestMCPRemoval_AddedAgainKeepsItsValues: a server is added again under the
// same name between the save of a removal and its clean-up. The stored values
// of the new server stay.
func TestMCPRemoval_AddedAgainKeepsItsValues(t *testing.T) {
	t.Run("removed on the page", func(t *testing.T) {
		api, store, ref := storedValuesFixture(t)
		t.Setenv(config.EnvHome, api.homePath)
		// Before it deletes anything, a removal waits for a running test of
		// the server to end: here until the server has been added again.
		reached, ended := make(chan struct{}), make(chan struct{})
		var gone bool
		var added *httptest.ResponseRecorder
		go func() {
			defer close(ended)
			_, _ = mcp.RetryServer(context.Background(), "wiki", config.MCPServerConfig{}, func() bool {
				close(reached)
				gone = pollUntil(func() bool {
					raw, err := os.ReadFile(api.configPath())
					// The file is saved a moment before the running settings follow.
					return err == nil && !bytes.Contains(raw, []byte(ref)) && !api.mcpServerExists("wiki")
				})
				added = addServerWithHeader(t, api, "new-value")
				return false
			}, func() bool { return true })
		}()
		<-reached
		removed := deleteRemovalServer(api, "wiki")
		<-ended
		require.True(t, gone, "instrument: the removal was saved")
		require.Equal(t, http.StatusCreated, added.Code, added.Body.String())
		require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
		value, err := store.Get(ref)
		require.NoError(t, err, "the new server needs its stored value")
		require.Equal(t, "new-value", value)
	})
	t.Run("removed by an agent", func(t *testing.T) {
		api, store, ref := storedValuesFixture(t)
		saves := 0
		deps := &systools.Deps{
			Home: api.homePath, ConfigPath: api.configPath(), GetCfg: api.agentLoop.GetConfig, CredStore: store,
			MutateConfig: api.agentLoop.MutateConfig, MutateConfigContext: api.agentLoop.MutateConfigContext,
			UpdateConfigLocked: func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
				return config.UpdateConfigFile(api.configPath(), change, opts...)
			},
		}
		deps.LockConfigWrites = func() func() {
			unlock := lockConfigWrites(&services{restAPIRef: api})
			return func() {
				unlock()
				if saves++; saves == 1 { // the removal is saved
					added := addServerWithHeader(t, api, "new-value")
					require.Equal(t, http.StatusCreated, added.Code, added.Body.String())
				}
			}
		}
		deps.ReconcileMCP = func(ctx context.Context) error {
			require.True(t, api.configMu.TryLock(), "the settings are not locked during the disconnect")
			api.configMu.Unlock()
			return api.agentLoop.ReconcileMCP(ctx)
		}
		listed := systools.NewMCPListTool(deps).Execute(context.Background(), map[string]any{"name": "wiki"})
		revision := regexp.MustCompile(`"revision":\s*"([^"]+)"`).FindStringSubmatch(listed.ForLLM)
		require.Len(t, revision, 2, listed.ForLLM)
		res := systools.NewMCPRemoveTool(deps).Execute(context.Background(),
			map[string]any{"name": "wiki", "confirm": true, "expected_revision": revision[1]})
		require.False(t, res.IsError, res.ForLLM)
		require.GreaterOrEqual(t, saves, 1, "instrument: the server was added again")
		value, err := store.Get(ref)
		require.NoError(t, err, "the new server needs its stored value")
		require.Equal(t, "new-value", value)
	})
}

// TestMCPRemoval_SettingsUnreadableAtCleanup: the removal is saved, but then
// the settings cannot be read, so nobody knows which stored values are still
// needed. Nothing is deleted, the answer says so, and a repeat finishes it.
func TestMCPRemoval_SettingsUnreadableAtCleanup(t *testing.T) {
	api, store, ref := storedValuesFixture(t)
	t.Setenv(config.EnvHome, api.homePath)
	var saved []byte
	reached, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = mcp.RetryServer(context.Background(), "wiki", config.MCPServerConfig{}, func() bool {
			close(reached)
			pollUntil(func() bool {
				raw, err := os.ReadFile(api.configPath())
				if err != nil || bytes.Contains(raw, []byte(ref)) {
					return false
				}
				saved = raw
				return true
			})
			// Not while the removal still reads the file back after its save.
			api.configMu.Lock()
			defer api.configMu.Unlock()
			if err := os.WriteFile(api.configPath(), []byte("{broken"), 0o600); err != nil {
				t.Error(err)
			}
			return false
		}, func() bool { return true })
	}()
	<-reached
	w := deleteRemovalServer(api, "wiki")
	<-ended
	require.NotEmpty(t, saved, "instrument: the removal was saved")
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "the server was removed, but its stored secrets could not be deleted")
	_, err := store.Get(ref)
	require.NoError(t, err, "nothing is deleted while the settings cannot be read")

	require.NoError(t, os.WriteFile(api.configPath(), saved, 0o600))
	w = deleteRemovalServer(api, "wiki")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	_, err = store.Get(ref)
	require.Error(t, err)
	require.Equal(t, http.StatusNotFound, deleteRemovalServer(api, "wiki").Code)
}
