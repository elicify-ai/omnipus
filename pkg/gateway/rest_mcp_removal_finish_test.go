// rest_mcp_removal_finish_test.go: finishing an unfinished removal of an MCP
// server later, without touching a server that was added again since.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const finishRemoval = "?cleanup_only=true"

// requireRemovalAnswer checks the status, the code and the text of an error
// answer. An empty code means that the answer has none.
func requireRemovalAnswer(t *testing.T, w *httptest.ResponseRecorder, status int, code, text string) {
	t.Helper()
	require.Equal(t, status, w.Code, w.Body.String())
	var answer gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
	got := ""
	if answer.Code != nil {
		got = *answer.Code
	}
	require.Equal(t, code, got, w.Body.String())
	require.Equal(t, text, answer.Error)
}

const downloadsLeftText = "the server was removed, but its downloads could not be deleted; try again to finish"

// unfinishedRemoval removes the server "wiki", which an agent has and which
// has a stored header value, while its downloads cannot be deleted.
func unfinishedRemoval(t *testing.T) (api *restAPI, storedValue func() (string, error), folder string, unblock func()) {
	t.Helper()
	api, store, ref := storedValuesFixture(t)
	t.Setenv(config.EnvHome, api.homePath)
	api.agentLoop.SetReloadFunc(func() error { return nil })
	createRemovalAgent(t, agentstore.New(api.homePath), "agent-a", []config.AgentMCPServerBinding{{ID: "wiki"}}, nil)
	cache, err := environmentsetup.EnsureServerCache(api.homePath, "wiki")
	require.NoError(t, err)
	folder = filepath.Dir(cache.NPM)
	unblock = blockDownloads(t, folder)
	// The code has a test of its own: TestDeleteMCPServer_CodeOnlyWhenRemoved.
	w := deleteRemovalServer(api, "wiki")
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), downloadsLeftText)
	return api, func() (string, error) { return store.Get(ref) }, folder, unblock
}

// TestDeleteMCPServer_CleanupOnlyKeepsServerAddedAgain: a removal is
// unfinished, then a server is added under the same name. Finishing the old
// removal leaves the new server, its assignment, its stored value and its
// downloads alone.
func TestDeleteMCPServer_CleanupOnlyKeepsServerAddedAgain(t *testing.T) {
	api, storedValue, folder, unblock := unfinishedRemoval(t)
	added := addServerWithHeader(t, api, "new-value")
	require.Equal(t, http.StatusCreated, added.Code, added.Body.String())
	agents := agentstore.New(api.homePath)
	createRemovalAgent(t, agents, "agent-b", []config.AgentMCPServerBinding{{ID: "wiki"}}, nil)
	unblock()
	before, err := os.ReadFile(api.configPath())
	require.NoError(t, err)

	for range 2 {
		requireRemovalAnswer(t, deleteRemovalServer(api, "wiki"+finishRemoval), http.StatusConflict,
			"mcp_server_configured", `a server named "wiki" is set up, so it stays; nothing was changed`)
		after, err := os.ReadFile(api.configPath())
		require.NoError(t, err)
		require.Equal(t, string(before), string(after))
		require.Contains(t, serversOf(t, readConfigDocument(t, api.configPath())), "wiki", "instrument: the file has the server")
		require.True(t, api.mcpServerExists("wiki"))
		require.Equal(t, []config.AgentMCPServerBinding{{ID: "wiki"}}, recordOf(t, agents, "agent-b").Tools.MCP.Servers)
		value, err := storedValue()
		require.NoError(t, err)
		require.Equal(t, "new-value", value)
		require.DirExists(t, folder)
	}
}

// TestDeleteMCPServer_CleanupOnlyFinishes: cleanup_only tries what is left
// again, says when that worked and then that nothing is left.
func TestDeleteMCPServer_CleanupOnlyFinishes(t *testing.T) {
	api, _, folder, unblock := unfinishedRemoval(t)
	requireRemovalAnswer(t, deleteRemovalServer(api, "wiki"+finishRemoval), http.StatusInternalServerError,
		"mcp_server_removal_unfinished", downloadsLeftText)

	saved, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(api.configPath(), []byte("{broken"), 0o600))
	unblock()
	requireRemovalAnswer(t, deleteRemovalServer(api, "wiki"+finishRemoval), http.StatusInternalServerError,
		"mcp_server_removal_unfinished", "nothing was changed, because the settings could not be read; try again to finish the removal")
	require.DirExists(t, folder)
	require.NoError(t, os.WriteFile(api.configPath(), saved, 0o600))

	w := deleteRemovalServer(api, "wiki"+finishRemoval)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, `{"status":"removed","id":"wiki"}`, w.Body.String())
	require.NoDirExists(t, folder)

	w = deleteRemovalServer(api, "wiki"+finishRemoval)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	require.Empty(t, w.Body.String())
}

// TestDeleteMCPServer_OrdinaryDeleteUnchanged: without cleanup_only, or with
// false, a configured server is removed. A value that is neither true nor
// false changes nothing.
func TestDeleteMCPServer_OrdinaryDeleteUnchanged(t *testing.T) {
	for _, query := range []string{"", "?cleanup_only=false"} {
		t.Run("query "+query, func(t *testing.T) {
			api := newTestRestAPIWithHome(t)
			store := seedRemovalInstall(t, api, "mail", "mail2")
			api.agentLoop.SetReloadFunc(func() error { return nil })
			for _, bad := range []string{"?cleanup_only=", "?cleanup_only=maybe"} {
				requireRemovalAnswer(t, deleteRemovalServer(api, "mail"+bad), http.StatusBadRequest, "", "cleanup_only must be true or false")
				require.Contains(t, serversOf(t, readConfigDocument(t, api.configPath())), "mail")
			}
			w := deleteRemovalServer(api, "mail"+query)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			requireOnlyServer(t, api, store, "mail2")
			requireRemovalAnswer(t, deleteRemovalServer(api, "mail"+query), http.StatusNotFound, "", `mcp server "mail" not found`)
		})
	}
}

// TestDeleteMCPServer_CodeOnlyWhenRemoved: the code of an unfinished removal
// is also there when only the refresh of the agents is left, and it is not
// there when the removal could not be saved.
func TestDeleteMCPServer_CodeOnlyWhenRemoved(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	api.agentLoop.SetReloadFunc(func() error { return errScriptedReload })
	restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		if path == api.configPath() {
			return errors.New("scripted write failure")
		}
		return nil
	})
	w := deleteRemovalServer(api, "mail")
	restore()
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "mcp_server_removal_unfinished")
	require.Contains(t, serversOf(t, readConfigDocument(t, api.configPath())), "mail", "instrument: nothing was removed")
	require.Len(t, recordOf(t, store, "agent-a").Tools.MCP.Servers, 2)

	requireRemovalAnswer(t, deleteRemovalServer(api, "mail"), http.StatusInternalServerError, "mcp_server_removal_unfinished", mcpRemovedNotReloadedText)
	require.NotContains(t, serversOf(t, readConfigDocument(t, api.configPath())), "mail", "instrument: the server was removed")
}

const notDisconnectedText = "the server was removed, but it could not be disconnected; try again to finish"

// TestDeleteMCPServer_NotDisconnected: the server could not be disconnected in
// time, or a running test of it did not end. The answer says so, and the
// removal can be finished later.
func TestDeleteMCPServer_NotDisconnected(t *testing.T) {
	t.Run("the disconnect takes too long", func(t *testing.T) {
		const unused = "tracker" // no agent has it, so no reload follows
		w := newS03World(t, false, false)
		require.Equal(t, http.StatusCreated, addLiveServer(t, w, unused).Code)
		status, _, cause := w.loop.MCPServerStatus(unused)
		require.Equal(t, "connected", status, "instrument: the server is connected (%q)", cause)

		// The change of another server holds up the disconnect of this one.
		reached, release := make(chan struct{}, 1), make(chan struct{})
		letGo := sync.OnceFunc(func() { close(release) })
		t.Cleanup(letGo)
		w.loop.SetCredentialResolver(func(string) (string, error) {
			select {
			case reached <- struct{}{}:
			default:
			}
			<-release
			return "", errors.New("scripted: not stored")
		})
		require.NoError(t, w.loop.MutateConfig(func(cfg *config.Config) error {
			cfg.Tools.MCP.Servers["slow"] = config.MCPServerConfig{Enabled: true, Command: "unused", EnvRefs: map[string]string{"TOKEN": "slow-token"}}
			return nil
		}))
		ended := make(chan error, 1)
		go func() { ended <- w.loop.ReconcileMCP(context.Background()) }()
		select {
		case <-reached:
		case <-time.After(time.Minute):
			t.Fatal("instrument: the other change did not start")
		}
		timer := time.AfterFunc(mcpRemovalCleanupLimit+5*time.Second, letGo)
		defer timer.Stop()

		answer := deleteRemovalServer(w.api, unused)
		require.NoError(t, <-ended, "instrument: the other change ended")
		require.NotContains(t, serversOf(t, readConfigDocument(t, w.api.configPath())), unused, "instrument: the server was removed")
		status, _, _ = w.loop.MCPServerStatus(unused)
		require.Equal(t, "connected", status, "instrument: the server is still connected")
		requireRemovalAnswer(t, answer, http.StatusInternalServerError, "mcp_server_removal_unfinished", notDisconnectedText)

		require.Equal(t, http.StatusOK, deleteRemovalServer(w.api, unused+finishRemoval).Code)
		status, _, _ = w.loop.MCPServerStatus(unused)
		require.Equal(t, "disconnected", status)
		require.Equal(t, http.StatusNoContent, deleteRemovalServer(w.api, unused+finishRemoval).Code)
	})
	t.Run("a test does not end", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		t.Setenv(config.EnvHome, api.homePath)
		seedRemovalInstall(t, api, "mail", "mail2")
		api.agentLoop.SetReloadFunc(func() error { return nil })
		reached, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(ended)
			_, _ = mcp.RetryServer(context.Background(), "mail", config.MCPServerConfig{},
				func() bool { close(reached); <-release; return false }, func() bool { return true })
		}()
		<-reached
		answer := deleteRemovalServer(api, "mail")
		close(release)
		<-ended
		requireRemovalAnswer(t, answer, http.StatusInternalServerError, "mcp_server_removal_unfinished", notDisconnectedText)
		require.Equal(t, http.StatusOK, deleteRemovalServer(api, "mail"+finishRemoval).Code)
		require.Equal(t, http.StatusNoContent, deleteRemovalServer(api, "mail"+finishRemoval).Code)
	})
	t.Run("the reconcile fails after the disconnect", func(t *testing.T) {
		const unused = "tracker"
		w := newS03World(t, false, false)
		require.Equal(t, http.StatusCreated, addLiveServer(t, w, unused).Code)
		doc := readConfigDocument(t, w.api.configPath())
		tools, ok := doc["tools"].(map[string]any)
		require.True(t, ok)
		section, ok := tools["mcp"].(map[string]any)
		require.True(t, ok)
		section["discovery"] = map[string]any{"enabled": true, "use_bm25": false, "use_regex": false}
		writeConfigDocument(t, w.api.configPath(), doc)

		answer := deleteRemovalServer(w.api, unused)
		require.Error(t, w.loop.ReconcileMCP(context.Background()), "instrument: the reconcile fails with these settings")
		status, _, _ := w.loop.MCPServerStatus(unused)
		require.Equal(t, "disconnected", status, "instrument: the server is disconnected all the same")
		require.Equal(t, http.StatusOK, answer.Code, answer.Body.String())
	})
}

// TestWriteMCPServerRemoved_Texts: several things that are left read as one
// sentence.
func TestWriteMCPServerRemoved_Texts(t *testing.T) {
	const disconnect, downloads = "it could not be disconnected", "its stored secrets and downloads could not be deleted"
	for _, row := range []struct {
		left   []string
		reload error
		want   string
	}{
		{[]string{disconnect, downloads}, nil, "the server was removed, but " + disconnect + " and " + downloads + "; try again to finish"},
		{[]string{downloads}, errScriptedReload, "the server was removed, but " + downloads + " and the running agents could not be refreshed; try again to finish"},
		{[]string{disconnect, downloads}, errScriptedReload, "the server was removed, but " + disconnect + ", " + downloads + " and the running agents could not be refreshed; try again to finish"},
	} {
		w := httptest.NewRecorder()
		writeMCPServerRemoved(w, "mail", nil, row.left, row.reload)
		requireRemovalAnswer(t, w, http.StatusInternalServerError, "mcp_server_removal_unfinished", row.want)
	}
}

// addedAgainHost adds the server again right after the undo asked whether its
// stored value is still used.
type addedAgainHost struct {
	*packageHost
	addAgain func()
}

func (h *addedAgainHost) CredentialInUse(name string) (bool, error) {
	used, err := h.packageHost.CredentialInUse(name)
	h.addAgain()
	return used, err
}

// TestPackageUndo_AddedAgainKeepsItsValue: a server is added again under the
// name of an imported one while the import is undone. The value stored for the
// new server stays, and the undo does not list it as deleted.
func TestPackageUndo_AddedAgainKeepsItsValue(t *testing.T) {
	api, store, ref := storedValuesFixture(t)
	t.Setenv(config.EnvHome, api.homePath)
	host := api.newPackageHost("", &omnpkg.RunContext{Op: omnpkg.RunOpApply, UndoPolicy: omnpkg.UndoAutomatic})
	host.checkpoint = func() error { return nil }
	kind, ok := omnpkg.KindOf(omnpkg.ElementTypeConnector)
	require.True(t, ok)
	item := omnpkg.JournalItem{Ref: "connector:wiki", Kind: "connector", Target: "wiki", Action: omnpkg.ItemActionAdd,
		State: omnpkg.ItemStateWritten, Phase: omnpkg.PhaseBeforeAgents, Pending: []string{"cred:" + ref}}
	added := 0
	h := &addedAgainHost{packageHost: host, addAgain: func() {
		require.NotContains(t, serversOf(t, readConfigDocument(t, api.configPath())), "wiki", "instrument: the undo removed the server")
		w := addServerWithHeader(t, api, "new-value")
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		added++
	}}
	require.NoError(t, kind.Undo(packageCtx(t), h, item))
	require.Equal(t, 1, added, "instrument: the server was added again")
	value, err := store.Get(ref)
	require.NoError(t, err, "the new server needs its stored value")
	require.Equal(t, "new-value", value)
	require.Empty(t, host.credentialsDeleted())
}

// TestPackageHost_CredentialsStayWhileSettingsUnreadable: nobody knows which
// stored values are still used, so none is deleted.
func TestPackageHost_CredentialsStayWhileSettingsUnreadable(t *testing.T) {
	api, store, ref := storedValuesFixture(t)
	require.NoError(t, os.WriteFile(api.configPath(), []byte("{broken"), 0o600))
	written, err := api.newPackageHost("", nil).DeleteCredentials([]string{ref})
	require.Error(t, err)
	require.Equal(t, omnpkg.PersistenceNone, written.Persistence)
	_, err = store.Get(ref)
	require.NoError(t, err)
}
