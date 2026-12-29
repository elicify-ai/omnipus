// rest_mcp_removal_reload_test.go: the reload the running agents need after
// an MCP server was removed. It stays owed until it succeeds, no save or new
// server gets ahead of it, and every way to remove a server asks for it.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

var errScriptedReload = errors.New("scripted reload failure")

// addLiveServer adds a server at the address of w's service.
func addLiveServer(t *testing.T, w *s03World, name string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"name": name, "transport": "http", "url": w.remote.url})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	serveMCPServersWithSnapshot(w.api, rec, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", strings.NewReader(string(body))))
	return rec
}

// aSaveWaitsForReload reports whether a save is blocked behind the reload of
// another one.
func aSaveWaitsForReload() bool {
	buf := make([]byte, 1<<20)
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "[sync.Mutex.Lock") && strings.Contains(g, "reloadAgentsOfRemoval") {
			return true
		}
	}
	return false
}

// TestPutConfig_TwoSavesWhileReloadFails: a reload is owed. While the first
// save runs it, a second save arrives; the reload fails. Neither save may
// report success.
func TestPutConfig_TwoSavesWhileReloadFails(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	api.agentLoop.SetReloadFunc(func() error { return errScriptedReload })
	require.Equal(t, http.StatusInternalServerError, deleteRemovalServer(api, "mail").Code)

	running, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	api.agentLoop.SetReloadFunc(func() error {
		once.Do(func() { close(running); <-release })
		return errScriptedReload
	})
	first, second := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- putRemovalConfig(api, putConfigKeepsMail2) }()
	select {
	case <-running:
	case <-time.After(30 * time.Second):
		t.Fatal("the first save did not try the reload that is owed")
	}
	go func() { second <- putRemovalConfig(api, putConfigKeepsMail2) }()
	settled := pollUntil(func() bool { return len(second) == 1 || aSaveWaitsForReload() })
	close(release)
	answers := map[string]*httptest.ResponseRecorder{"first": requireAnswer(t, first), "second": requireAnswer(t, second)}
	require.True(t, settled, "instrument: the second save answered or waits for the reload")
	for name, w := range answers {
		require.Equal(t, http.StatusInternalServerError, w.Code, "%s save: %s", name, w.Body.String())
		require.Contains(t, w.Body.String(), savedNotRefreshedCode)
	}

	reloads := 0
	api.agentLoop.SetReloadFunc(func() error { reloads++; return nil })
	require.Equal(t, http.StatusOK, putRemovalConfig(api, putConfigKeepsMail2).Code)
	require.Equal(t, 1, reloads, "the reload is still owed")
	requireOnlyServer(t, api, store, "mail2")
}

// pollUntil polls done for at most 30 seconds.
func pollUntil(done func() bool) bool {
	tick, limit := time.NewTicker(time.Millisecond), time.After(30*time.Second)
	defer tick.Stop()
	for !done() {
		select {
		case <-tick.C:
		case <-limit:
			return false
		}
	}
	return true
}

// requireAnswer waits at most 30 seconds for the answer of a request.
func requireAnswer(t *testing.T, answers <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case w := <-answers:
		return w
	case <-time.After(30 * time.Second):
		t.Fatal("the request was not answered")
		return nil
	}
}

// TestPutConfig_RemovalDuringReloadStaysOwed: a save runs the reload that an
// earlier removal still owes. Meanwhile a second server is removed. The
// running reload succeeds, but it does not cover the second removal, whose
// own reload fails; so the next save must reload again.
func TestPutConfig_RemovalDuringReloadStaysOwed(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	second := make(chan *httptest.ResponseRecorder, 1)
	reloads, waits := 0, false
	api.agentLoop.SetReloadFunc(func() error {
		reloads++
		switch reloads {
		case 1, 3: // of the two removals
			return errScriptedReload
		case 2: // of the save
			go func() { second <- deleteRemovalServer(api, "mail2") }()
			waits = pollUntil(func() bool { return len(second) == 1 || aSaveWaitsForReload() })
		}
		return nil
	})
	require.Equal(t, http.StatusInternalServerError, deleteRemovalServer(api, "mail").Code)
	require.Equal(t, http.StatusOK, putRemovalConfig(api, putConfigKeepsMail2).Code)
	require.True(t, waits, "the save must run the reload that is owed, and the second removal must wait for it")
	w := requireAnswer(t, second)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.Equal(t, 3, reloads, "the second removal needs its own reload")
	require.Empty(t, recordOf(t, store, "agent-a").Tools.MCP.Servers, "instrument: the second removal is saved")

	require.Equal(t, http.StatusOK, putRemovalConfig(api, `{"tools":{}}`).Code)
	require.Equal(t, 4, reloads, "the second removal still needs its reload")
	require.Equal(t, http.StatusOK, putRemovalConfig(api, `{"tools":{}}`).Code)
	require.Equal(t, 4, reloads, "nothing is owed any more")
}

// TestPutConfig_RemovalNotAppliedDuringReload: while a save runs the reload
// that an earlier removal owes, a second removal is saved, but the running
// settings cannot take it in. The running reload succeeds without covering
// that removal, whose own reload fails; so the next save must reload again.
func TestPutConfig_RemovalNotAppliedDuringReload(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	record := filepath.Join(store.Dir(), "agent-a.json")
	second := make(chan *httptest.ResponseRecorder, 1)
	reloads, waits := 0, false
	var saved []byte // the agent record, which the refresh finds broken
	var liveAtSecondReload bool
	api.agentLoop.SetReloadFunc(func() error {
		reloads++
		switch reloads {
		case 1: // of the first removal
			return errScriptedReload
		case 2: // of the save
			restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
				if path != api.configPath() || saved != nil {
					return nil
				}
				var err error
				if saved, err = os.ReadFile(record); err != nil {
					return err
				}
				return os.WriteFile(record, []byte("{broken"), 0o600)
			})
			defer restore()
			go func() { second <- deleteRemovalServer(api, "mail2") }()
			waits = pollUntil(func() bool { return len(second) == 1 || aSaveWaitsForReload() })
		case 3: // of the second removal
			_, liveAtSecondReload = api.agentLoop.GetConfig().Sandbox.ToolPolicies["mcp_mail2_*"]
			if err := os.WriteFile(record, saved, 0o600); err != nil {
				return err
			}
			return errScriptedReload
		}
		return nil
	})
	require.Equal(t, http.StatusInternalServerError, deleteRemovalServer(api, "mail").Code)
	require.Equal(t, http.StatusOK, putRemovalConfig(api, putConfigKeepsMail2).Code)
	require.True(t, waits, "the second removal must wait for the running reload")
	w := requireAnswer(t, second)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), mcpRemovedNotReloadedText)
	require.NotNil(t, saved, "instrument: the record was broken during the save")
	require.True(t, liveAtSecondReload, "instrument: the running settings did not take the removal in")
	require.Equal(t, 3, reloads)
	require.Empty(t, serversOf(t, readConfigDocument(t, api.configPath())), "the second removal is saved")

	require.Equal(t, http.StatusOK, putRemovalConfig(api, `{"tools":{}}`).Code)
	require.Equal(t, 4, reloads, "the second removal still needs its reload")
	require.Equal(t, http.StatusOK, putRemovalConfig(api, `{"tools":{}}`).Code)
	require.Equal(t, 4, reloads, "nothing is owed any more")
}

// TestAddMCPServer_WhileReloadIsOwed: a server is added under the name of a
// removed one whose agents could not be refreshed. It is refused while they
// still cannot be; afterwards it is assigned to nobody.
func TestAddMCPServer_WhileReloadIsOwed(t *testing.T) {
	w := newS03World(t, false, false)
	require.Equal(t, "ask", liveServiceDecision(t, w), "instrument: the running agent has the service")
	works := w.reload
	w.reload = func() error { return errScriptedReload }
	rec := deleteRemovalServer(w.api, s03Service)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), mcpRemovedNotReloadedText)

	rec = addLiveServer(t, w, s03Service)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "the server was not added")
	require.Contains(t, rec.Body.String(), "restart the gateway")
	require.NotContains(t, serversOf(t, readConfigDocument(t, w.api.configPath())), s03Service)
	status, _, _ := w.loop.MCPServerStatus(s03Service)
	require.Equal(t, "disconnected", status)
	require.Equal(t, "absent", liveServiceDecision(t, w))

	w.reload = works
	rec = addLiveServer(t, w, s03Service)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	status, _, cause := w.loop.MCPServerStatus(s03Service)
	require.Equal(t, "connected", status, "instrument: the new service is connected (%q)", cause)
	require.Equal(t, "deny", liveServiceDecision(t, w), "the running agent must not have the new service")
	require.Empty(t, recordOf(t, agentstore.New(w.home), s03Caller).Tools.MCP.Servers)
}

// TestMCPRemoveTool_RunningAgentLosesAccess: remove_mcp_server, wired as the
// gateway wires it, takes the service from the running agent for good and
// leaves it another one.
func TestMCPRemoveTool_RunningAgentLosesAccess(t *testing.T) {
	const other = "tracker"
	w := newS03World(t, false, false)
	require.Equal(t, http.StatusCreated, addLiveServer(t, w, other).Code)
	_, err := agentstore.New(w.home).Update(s03Caller, func(rec *config.AgentConfig) error {
		rec.Tools.MCP.Servers = append(rec.Tools.MCP.Servers, config.AgentMCPServerBinding{ID: other})
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, w.api.triggerReloadAndWait())
	require.Equal(t, "ask", liveServiceDecision(t, w), "instrument: the running agent has the service")
	require.Equal(t, "ask", liveDecision(t, w, other), "instrument: and the other one")

	deps := &systools.Deps{
		Home: w.home, ConfigPath: w.api.configPath(), GetCfg: w.loop.GetConfig,
		MutateConfig: w.loop.MutateConfig, MutateConfigContext: w.loop.MutateConfigContext,
		UpdateConfigLocked: func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
			return config.UpdateConfigFile(w.api.configPath(), change, opts...)
		},
		LockConfigWrites:         func() func() { return lockConfigWrites(&services{restAPIRef: w.api}) },
		ReloadFunc:               w.loop.TriggerReload,
		WaitForPendingReloadFunc: func() error { return waitForPendingReload(w.loop) },
		UpsertAgentFastFunc:      sysagentFastUpsert(w.loop, w.home, w.loop.TriggerReload),
		ReconcileMCP:             w.loop.ReconcileMCP,
		MCPStatus:                w.loop.MCPServerStatus,
	}
	listed := systools.NewMCPListTool(deps).Execute(context.Background(), map[string]any{"name": s03Service})
	revision := regexp.MustCompile(`"revision":\s*"([^"]+)"`).FindStringSubmatch(listed.ForLLM)
	require.Len(t, revision, 2, listed.ForLLM)
	res := systools.NewMCPRemoveTool(deps).Execute(context.Background(),
		map[string]any{"name": s03Service, "confirm": true, "expected_revision": revision[1]})
	require.False(t, res.IsError, res.ForLLM)
	require.NotContains(t, res.ForLLM, "could not be refreshed")

	require.Equal(t, "absent", liveServiceDecision(t, w))
	require.Equal(t, http.StatusCreated, addLiveServer(t, w, s03Service).Code)
	require.Equal(t, "deny", liveServiceDecision(t, w), "the running agent must not have the new service")
	require.Equal(t, "ask", liveDecision(t, w, other), "the other service stays usable")
}

// importConnectorOnly imports a package that holds one server, undo-mcp, and
// no agent. The agents of the fixture are really reloaded.
func importConnectorOnly(t *testing.T) *b8GatewayFixture {
	t.Helper()
	f := newB8GatewayFixture(t, false)
	api := f.api
	api.credStore = credentials.NewStore(filepath.Join(api.homePath, "credentials.json"))
	require.NoError(t, api.credStore.UnlockWithKey(make([]byte, 32)))
	t.Cleanup(api.credStore.Close)
	api.agentLoop.GetConfig().Version = config.CurrentVersion
	require.NoError(t, os.WriteFile(api.configPath(), b8JSON(t, api.agentLoop.GetConfig()), 0o600))
	api.agentLoop.SetReloadFunc(func() error {
		next, err := config.LoadConfig(api.configPath())
		if err == nil {
			err = populateAgentsListFromEntityStoreStrict(next, api.homePath)
		}
		if err == nil {
			err = api.agentLoop.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, next)
		}
		return err
	})

	id := omnpkg.ConnectorSourceID("undo-mcp")
	record := omnpkg.ConnectorRecord{Schema: 1, Name: "undo-mcp", Type: "sse", URL: "https://mcp.example.invalid/sse", EnvNames: []string{}, HeaderNames: []string{}}
	b8UploadBundle(t, f, b8ExtendedBundle(t, nil, nil, b8BundleElement{
		Element: omnpkg.ManifestElement{Type: "connector", SourceID: id, Name: "undo-mcp"},
		Files:   map[string][]byte{"omnipus/connectors/" + id + ".json": b8JSON(t, record)},
	}))
	preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
	got := b8Apply(t, f, f.first, "new", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "fixture: the import applies; body=%s", got.Body)
	require.Empty(t, decodeApplyResult(t, got).Created, "fixture: the import adds no agent")
	require.Contains(t, serversOf(t, readConfigDocument(t, api.configPath())), "undo-mcp", "fixture: the import added the server")
	return f
}

// TestPackageUndo_RunningAgentLosesAddedServer: undoing an import that only
// added a server, live or at start-up, takes the server from an agent that
// is already running. No imported agent is removed that would cause a reload.
func TestPackageUndo_RunningAgentLosesAddedServer(t *testing.T) {
	for name, undo := range map[string]func(t *testing.T, f *b8GatewayFixture){
		"live": func(t *testing.T, f *b8GatewayFixture) {
			answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
			require.Len(t, answer.RemovedItems, 1)
			require.Empty(t, answer.KeptItems)
		},
		"start-up": func(t *testing.T, f *b8GatewayFixture) {
			u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
			require.NoError(t, u.load())
			require.NoError(t, u.decide())
			require.NoError(t, u.writeIntent())
			u.close()
			f.api.recoverImportsBeforeListener(packageCtx(t))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := importConnectorOnly(t)
			held := func() []string {
				inst, ok := f.api.agentLoop.GetRegistry().GetAgent("agent-a")
				require.True(t, ok, "the agent runs")
				bindings := inst.LoadToolPolicy().MCPServers
				ids := make([]string, 0, len(bindings))
				for _, binding := range bindings {
					ids = append(ids, binding.ID)
				}
				return ids
			}
			createRemovalAgent(t, agentstore.New(f.api.homePath), "agent-a",
				[]config.AgentMCPServerBinding{{ID: "undo-mcp"}, {ID: "undo-mcp2"}}, nil)
			require.NoError(t, f.api.triggerReloadAndWait())
			require.Equal(t, []string{"undo-mcp", "undo-mcp2"}, held(), "instrument: the running agent has the server")

			undo(t, f)
			require.NotContains(t, serversOf(t, readConfigDocument(t, f.api.configPath())), "undo-mcp")
			require.Equal(t, []string{"undo-mcp2"}, held(), "the running agent must have lost only the removed server")
		})
	}
}
