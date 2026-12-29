// rest_mcp_removal_paths_test.go: the other writes that take an MCP server
// out of config.json behave as DELETE /api/v1/mcp-servers/{id} does.

package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// seedRemovalInstall stores servers with a global key each, and agent-a
// assigned to all of them.
func seedRemovalInstall(t *testing.T, api *restAPI, servers ...string) *agentstore.Store {
	t.Helper()
	doc := readConfigDocument(t, api.configPath())
	entries, global := map[string]any{}, map[string]any{"bash": "ask"}
	bindings := make([]config.AgentMCPServerBinding, 0, len(servers))
	own := map[string]config.ToolPolicy{}
	for _, name := range servers {
		entries[name] = map[string]any{"enabled": false, "command": "x"}
		global["mcp_"+name+"_*"] = "ask"
		bindings = append(bindings, config.AgentMCPServerBinding{ID: name})
		own["mcp_"+name+"_*"] = config.ToolPolicyDeny
	}
	doc["tools"] = map[string]any{"mcp": map[string]any{"enabled": false, "servers": entries}}
	doc["sandbox"] = map[string]any{"tool_policies": global}
	writeConfigDocument(t, api.configPath(), doc)
	store := agentstore.New(api.homePath)
	createRemovalAgent(t, store, "agent-a", bindings, own)
	return store
}

func requireOnlyServer(t *testing.T, api *restAPI, store *agentstore.Store, name string) {
	t.Helper()
	doc := readConfigDocument(t, api.configPath())
	servers := serversOf(t, doc)
	require.Len(t, servers, 1)
	require.Contains(t, servers, name)
	key := "mcp_" + name + "_*"
	for global := range removalPoliciesOf(t, doc) {
		require.True(t, !strings.HasPrefix(global, "mcp_") || global == key, "global entry %q names a removed server", global)
	}
	require.Contains(t, removalPoliciesOf(t, doc), key)
	rec := recordOf(t, store, "agent-a")
	require.Len(t, rec.Tools.MCP.Servers, 1)
	require.Equal(t, name, rec.Tools.MCP.Servers[0].ID)
	require.Equal(t, map[string]config.ToolPolicy{key: config.ToolPolicyDeny}, rec.Tools.Builtin.Policies)
}

// putConfigKeepsMail2 names only the server mail2; putConfigEditsMail names
// both and changes mail.
const putConfigEditsMail = `{"tools":{"mcp":{"enabled":false,"servers":{"mail":{"enabled":false,"command":"y"},"mail2":{"enabled":false,"command":"x"}}}}}`

const putConfigKeepsMail2 = `{"tools":{"mcp":{"enabled":false,"servers":{"mail2":{"enabled":false,"command":"x"}}}}}`

func putRemovalConfig(api *restAPI, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	api.configSnapshotMiddleware(http.HandlerFunc(api.updateConfig)).ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(body)))
	return w
}

// seedOverlappingServers stores server and server_drive, both covered by one
// global ask entry, and agent-a with an own allow entry for server_drive.
func seedOverlappingServers(t *testing.T, api *restAPI, server string) *agentstore.Store {
	t.Helper()
	doc := readConfigDocument(t, api.configPath())
	entry := map[string]any{"enabled": false, "command": "x"}
	servers := serversOf(t, doc)
	if servers == nil {
		servers = map[string]any{}
		doc["tools"] = map[string]any{"mcp": map[string]any{"enabled": false, "servers": servers}}
	}
	if servers[server] == nil {
		servers[server] = entry
	}
	servers[server+"_drive"] = entry
	doc["sandbox"] = map[string]any{"tool_policies": map[string]any{"bash": "ask", "mcp_" + server + "_*": "ask"}}
	writeConfigDocument(t, api.configPath(), doc)
	store := agentstore.New(api.homePath)
	createRemovalAgent(t, store, "agent-a", []config.AgentMCPServerBinding{{ID: server}, {ID: server + "_drive"}},
		map[string]config.ToolPolicy{"mcp_" + server + "_drive_*": config.ToolPolicyAllow})
	requireOverlappingVerdict(t, api, store, server)
	return store
}

// requireOverlappingVerdict: agent-a is asked before it uses server_drive.
func requireOverlappingVerdict(t *testing.T, api *restAPI, store *agentstore.Store, server string) {
	t.Helper()
	doc := readConfigDocument(t, api.configPath())
	require.Contains(t, serversOf(t, doc), server+"_drive")
	global := map[string]config.ToolPolicy{}
	for key, value := range removalPoliciesOf(t, doc) {
		text, _ := value.(string)
		global[key] = config.ToolPolicy(text)
	}
	cfg := &tools.ToolPolicyCfg{GlobalPolicies: global, Policies: recordOf(t, store, "agent-a").Tools.Builtin.Policies}
	require.Equal(t, "ask", tools.ResolveEffectivePolicy(cfg, "mcp_"+server+"_drive_upload"))
}

// requireDropRefused sends body, which leaves out the servers named, and
// checks that nothing of it was saved.
func requireDropRefused(t *testing.T, api *restAPI, body string, named ...string) {
	t.Helper()
	agentFile := filepath.Join(agentstore.RecordsDir(api.homePath), "agent-a.json")
	read := func() (string, string) {
		cfg, err := os.ReadFile(api.configPath())
		require.NoError(t, err)
		agent, err := os.ReadFile(agentFile)
		require.NoError(t, err)
		return string(cfg), string(agent)
	}
	cfgBefore, agentBefore := read()
	w := putRemovalConfig(api, body)
	cfgAfter, agentAfter := read()
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	answer := decodeError(t, w).Error
	for _, name := range named {
		require.Contains(t, answer, fmt.Sprintf("%q", name))
	}
	require.Equal(t, cfgBefore, cfgAfter, "config.json must stay as it was")
	require.Equal(t, agentBefore, agentAfter, "the agent must keep its assignments and permissions")
}

// TestPutConfig_LeavingOutMCPServerIsRefused: a save that would remove a
// configured server saves nothing at all and names the server. The server,
// its assignments and its permissions are still there.
func TestPutConfig_LeavingOutMCPServerIsRefused(t *testing.T) {
	const others = `"mail2":{"enabled":false,"command":"x"},"new":{"enabled":false,"command":"x"}`
	for _, tc := range []struct {
		name, body string
		named      []string
	}{
		{"one server missing", putConfigKeepsMail2, []string{"mail"}},
		{"with another change", `{"gateway":{"log_level":"debug"},` + putConfigKeepsMail2[1:], []string{"mail"}},
		{"with an added server", `{"tools":{"mcp":{"enabled":false,"servers":{` + others + `}}}}`, []string{"mail"}},
		{"no server left", `{"tools":{"mcp":{"enabled":false,"servers":{}}}}`, []string{"mail", "mail2"}},
		{"mcp without servers", `{"tools":{"mcp":{"enabled":true}}}`, []string{"mail", "mail2"}},
		{"servers null", `{"tools":{"mcp":{"servers":null}}}`, []string{"mail", "mail2"}},
		{"mcp null", `{"tools":{"mcp":null}}`, []string{"mail", "mail2"}},
		{"tools null", `{"tools":null}`, []string{"mail", "mail2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithHome(t)
			seedRemovalInstall(t, api, "mail", "mail2")
			api.agentLoop.SetReloadFunc(func() error { t.Error("nothing was removed, so nothing may reload"); return nil })
			requireDropRefused(t, api, tc.body, tc.named...)
			require.Len(t, serversOf(t, readConfigDocument(t, api.configPath())), 2, "instrument: both servers are still there")
		})
	}
	t.Run("overlapping names", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		store := seedOverlappingServers(t, api, "google")
		requireDropRefused(t, api, `{"tools":{"mcp":{"enabled":false,"servers":{"google_drive":{"enabled":false,"command":"x"}}}}}`, "google")
		requireOverlappingVerdict(t, api, store, "google")
	})
	for _, body := range []string{
		`{"tools":{"mcp":{"enabled":false,"servers":{}}}}`, `{"tools":{"mcp":{"enabled":true}}}`, `{"tools":{"mcp":null}}`, `{"tools":null}`,
	} {
		t.Run("nothing to lose, "+body, func(t *testing.T) {
			api := newTestRestAPIWithHome(t)
			require.Empty(t, serversOf(t, readConfigDocument(t, api.configPath())), "instrument: no server is configured")
			w := putRemovalConfig(api, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		})
	}
}

// TestPutConfig_AgentsNotReloadedIsAnError: the running agents were not
// refreshed after an earlier removal. A save that cannot refresh them either
// is saved, and the answer must say so.
func TestPutConfig_AgentsNotReloadedIsAnError(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	api.agentLoop.SetReloadFunc(func() error { return errors.New("scripted reload failure") })
	require.Equal(t, http.StatusInternalServerError, deleteRemovalServer(api, "mail").Code)

	w := putRemovalConfig(api, putConfigKeepsMail2)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), savedNotRefreshedCode)
	requireOnlyServer(t, api, store, "mail2")
}

// TestPutConfig_UndecodableServersRefused: a servers value that is no object
// is refused and leaves the assignments alone.
func TestPutConfig_UndecodableServersRefused(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail")
	before := recordOf(t, store, "agent-a")

	w := putRemovalConfig(api, `{"tools":{"mcp":{"servers":"none"}}}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Contains(t, serversOf(t, readConfigDocument(t, api.configPath())), "mail")
	require.Equal(t, before, recordOf(t, store, "agent-a"))
}

// TestPutConfig_FailedSaveKeepsAssignments: a save that changes a server
// fails, so the server is as it was and the agent keeps everything it has
// for it.
func TestPutConfig_FailedSaveKeepsAssignments(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	before, servers := recordOf(t, store, "agent-a"), serversOf(t, readConfigDocument(t, api.configPath()))
	hook := cpWatch(t, api.configPath(), filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(errors.New("injected write failure"), nil)

	w := putRemovalConfig(api, putConfigEditsMail)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.True(t, hook.failed(), "the injected settings write failure must actually fire")
	require.Equal(t, servers, serversOf(t, readConfigDocument(t, api.configPath())))
	require.Equal(t, before, recordOf(t, store, "agent-a"))
}

// TestDeleteMCPServer_AgentsNotReloadedIsAnError: the removal is saved but
// the running agents were not refreshed; the answer must say so.
func TestDeleteMCPServer_AgentsNotReloadedIsAnError(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	api.agentLoop.SetReloadFunc(func() error { return errors.New("scripted reload failure") })

	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/mail", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "the server was removed")
	requireWarningFixture(t, "removalNotRefreshed", w.Body.Bytes())
	requireOnlyServer(t, api, store, "mail2")
}

// TestPackageUndo_AddedMCPServerTakesAssignments: undoing an import removes
// the server it added, live and at start-up, with the assignment an agent of
// this install got for it since.
func TestPackageUndo_AddedMCPServerTakesAssignments(t *testing.T) {
	assign := func(t *testing.T, f *b8GatewayFixture) *agentstore.Store {
		t.Helper()
		doc := readConfigDocument(t, f.api.configPath())
		require.Contains(t, serversOf(t, doc), "undo-mcp", "fixture: the import added the server")
		policies := removalPoliciesOf(t, doc)
		require.NotNil(t, policies)
		policies["mcp_undo-mcp_*"], policies["mcp_undo-mcp2_*"] = "ask", "ask"
		writeConfigDocument(t, f.api.configPath(), doc)
		store := agentstore.New(f.api.homePath)
		createRemovalAgent(t, store, "agent-a",
			[]config.AgentMCPServerBinding{{ID: "undo-mcp"}, {ID: "undo-mcp2"}},
			map[string]config.ToolPolicy{"mcp_undo-mcp_*": config.ToolPolicyDeny, "mcp_undo-mcp2_*": config.ToolPolicyDeny})
		return store
	}
	check := func(t *testing.T, f *b8GatewayFixture, store *agentstore.Store) {
		t.Helper()
		doc := readConfigDocument(t, f.api.configPath())
		require.NotContains(t, serversOf(t, doc), "undo-mcp")
		require.NotContains(t, removalPoliciesOf(t, doc), "mcp_undo-mcp_*")
		require.Contains(t, removalPoliciesOf(t, doc), "mcp_undo-mcp2_*")
		rec := recordOf(t, store, "agent-a")
		require.Len(t, rec.Tools.MCP.Servers, 1)
		require.Equal(t, "undo-mcp2", rec.Tools.MCP.Servers[0].ID)
		require.Equal(t, map[string]config.ToolPolicy{"mcp_undo-mcp2_*": config.ToolPolicyDeny}, rec.Tools.Builtin.Policies)
	}

	t.Run("live", func(t *testing.T) {
		f, id := undoRaceWithKinds(t, false, true)
		store := assign(t, f)
		undoRaceUnchangedRemoved(t, f, id, false, true)
		check(t, f, store)
	})
	t.Run("overlapping names", func(t *testing.T) {
		f, id := undoRaceWithKinds(t, false, true)
		store := seedOverlappingServers(t, f.api, "undo-mcp")
		undoRaceUnchangedRemoved(t, f, id, false, true)
		require.NotContains(t, serversOf(t, readConfigDocument(t, f.api.configPath())), "undo-mcp")
		requireOverlappingVerdict(t, f.api, store, "undo-mcp")
	})
	t.Run("start-up", func(t *testing.T) {
		f, _ := undoRaceWithKinds(t, false, true)
		store := assign(t, f)
		u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
		require.NoError(t, u.load())
		require.NoError(t, u.decide())
		require.NoError(t, u.writeIntent())
		u.close()
		f.api.recoverImportsBeforeListener(packageCtx(t))
		check(t, f, store)
	})
	// No agent is removed here, so only the connector itself can cause the reload.
	reloadsOnce := func(t *testing.T, f *b8GatewayFixture) {
		t.Helper()
		reloads := 0
		f.api.agentLoop.SetReloadFunc(func() error { reloads++; return nil })
		u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
		require.NoError(t, u.load())
		require.NoError(t, u.decide())
		defer u.close()
		u.reloadAfterUndo()
		require.Zero(t, reloads, "deciding writes nothing")
		for _, it := range u.j.Items {
			if it.Target == "undo-mcp" {
				kind := slices.IndexFunc(packageImportKinds(), func(k omnpkg.ItemKind) bool { return k.Info().Type == it.Kind })
				require.NoError(t, packageImportKinds()[kind].Undo(u.ctx, u.host, it))
			}
		}
		u.reloadAfterUndo()
		require.Equal(t, 1, reloads, "the running agents must be reloaded once")
	}
	for _, assigned := range []bool{true, false} {
		t.Run(fmt.Sprintf("running agents reload once, assigned %v", assigned), func(t *testing.T) {
			f, _ := undoRaceWithKinds(t, false, true)
			var store *agentstore.Store
			if assigned {
				store = assign(t, f)
			}
			reloadsOnce(t, f)
			require.NotContains(t, serversOf(t, readConfigDocument(t, f.api.configPath())), "undo-mcp")
			if assigned {
				check(t, f, store)
			}
		})
	}
	t.Run("replaced server, running agents reload once", func(t *testing.T) {
		f, untouched := importReplacingServer(t)
		reloadsOnce(t, f)
		untouched(t)
	})
	t.Run("replaced server, live", func(t *testing.T) {
		f, untouched := importReplacingServer(t)
		reloads := 0
		f.api.agentLoop.SetReloadFunc(func() error { reloads++; return nil })
		answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		require.Empty(t, answer.KeptItems)
		untouched(t)
		require.Equal(t, 1, reloads, "one reload for the whole undo")
	})
	t.Run("replaced server, start-up", func(t *testing.T) {
		f, untouched := importReplacingServer(t)
		u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
		require.NoError(t, u.load())
		require.NoError(t, u.decide())
		require.NoError(t, u.writeIntent())
		u.close()
		f.api.recoverImportsBeforeListener(packageCtx(t))
		untouched(t)
	})
}

// importReplacingServer imports a package that replaces the server "undo-mcp"
// of an install where an agent uses it. The returned check says that the old
// server is back and that the agent and all permissions are as they were before
// the import.
func importReplacingServer(t *testing.T) (*b8GatewayFixture, func(*testing.T)) {
	t.Helper()
	const oldURL, newURL = "https://old.example.invalid/sse", "https://mcp.example.invalid/sse"
	f := newB8GatewayFixture(t, false)
	f.api.credStore = credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
	require.NoError(t, f.api.credStore.UnlockWithKey(make([]byte, 32)))
	t.Cleanup(f.api.credStore.Close)
	cfg := f.api.agentLoop.GetConfig()
	cfg.Version = config.CurrentVersion
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"undo-mcp":  {Enabled: true, Type: "sse", URL: oldURL},
		"undo-mcp2": {Enabled: true, Type: "sse", URL: "https://second.example.invalid/sse"},
	}
	if cfg.Sandbox.ToolPolicies == nil {
		cfg.Sandbox.ToolPolicies = map[string]string{}
	}
	cfg.Sandbox.ToolPolicies["mcp_undo-mcp_*"], cfg.Sandbox.ToolPolicies["mcp_undo-mcp2_*"] = "ask", "ask"
	require.NoError(t, os.WriteFile(f.api.configPath(), b8JSON(t, cfg), 0o600))
	createRemovalAgent(t, agentstore.New(f.api.homePath), "agent-a",
		[]config.AgentMCPServerBinding{{ID: "undo-mcp"}, {ID: "undo-mcp2"}},
		map[string]config.ToolPolicy{"mcp_undo-mcp_*": config.ToolPolicyDeny, "mcp_undo-mcp_search": config.ToolPolicyAsk, "mcp_undo-mcp2_*": config.ToolPolicyDeny})
	agentFile := filepath.Join(agentstore.RecordsDir(f.api.homePath), "agent-a.json")
	agentBefore, err := os.ReadFile(agentFile)
	require.NoError(t, err)
	before := readConfigDocument(t, f.api.configPath())
	require.Contains(t, removalPoliciesOf(t, before), "mcp_undo-mcp_*", "fixture: the server has a permission entry")

	id := omnpkg.ConnectorSourceID("undo-mcp")
	connector := omnpkg.ConnectorRecord{Schema: 1, Name: "undo-mcp", Type: "sse", URL: newURL, EnvNames: []string{}, HeaderNames: []string{}}
	b8UploadBundle(t, f, b8AgentRecordBundle(t, mainRecord(specSourceID, "Undo Writer", "Uses imported tools"),
		b8BundleElement{Element: omnpkg.ManifestElement{Type: "connector", SourceID: id, Name: "undo-mcp"},
			Files: map[string][]byte{"omnipus/connectors/" + id + ".json": b8JSON(t, connector)}}))
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, gen.PackageItemRowActionReplace, b8Row(t, preview.Items, "connector:"+id).Action, "fixture: the import replaces the server")
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	require.Equal(t, newURL, readPersistedMCPServer(t, f.api.homePath, "undo-mcp")["url"], "fixture: the server really was replaced")

	return f, func(t *testing.T) {
		t.Helper()
		after := readConfigDocument(t, f.api.configPath())
		require.Equal(t, oldURL, readPersistedMCPServer(t, f.api.homePath, "undo-mcp")["url"], "the old server is back")
		require.Equal(t, serversOf(t, before), serversOf(t, after), "the servers are as before the import")
		require.Equal(t, removalPoliciesOf(t, before), removalPoliciesOf(t, after), "the global permissions are as before the import")
		agentAfter, err := os.ReadFile(agentFile)
		require.NoError(t, err)
		require.Equal(t, string(agentBefore), string(agentAfter), "the agent keeps its assignments and permissions")
	}
}
