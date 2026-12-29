// rest_mcp_removal_live_test.go: what the running agents have after an MCP
// server was removed, and what happens when they cannot be refreshed.

package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func deleteRemovalServer(api *restAPI, name string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/"+name, nil))
	return w
}

// liveServiceDecision is liveDecision for the service of w.
func liveServiceDecision(t *testing.T, w *s03World) string {
	t.Helper()
	return liveDecision(t, w, s03Service)
}

// liveDecision is what the running agent of w gets for the first tool of
// service: "allow", "ask" or "deny"; "absent" when it has no such tool.
func liveDecision(t *testing.T, w *s03World, service string) string {
	t.Helper()
	inst, ok := w.loop.GetRegistry().GetAgent(s03Caller)
	require.True(t, ok, "the agent runs")
	tool, found := inst.Tools.GetIncludingHidden("mcp_" + service + "_" + s03Tools[0])
	if !found {
		return "absent"
	}
	_, policies := tools.FilterToolsByPolicy([]tools.Tool{tool}, inst.AgentType, inst.LoadToolPolicy())
	if policy, admitted := policies[tool.Name()]; admitted {
		return policy
	}
	return "deny"
}

// TestMCPRemoval_RunningAgentLosesAccess: a removed service that is added
// again under the same name gives the running agent nothing back.
func TestMCPRemoval_RunningAgentLosesAccess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove func(w *s03World) *httptest.ResponseRecorder
	}{
		{"remove button", func(w *s03World) *httptest.ResponseRecorder { return deleteRemovalServer(w.api, s03Service) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newS03World(t, false, false)
			require.Equal(t, "ask", liveServiceDecision(t, w), "instrument: the running agent has the service")

			rec := tc.remove(w)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "absent", liveServiceDecision(t, w))
			status, _, _ := w.loop.MCPServerStatus(s03Service)
			require.Equal(t, "disconnected", status)

			added := addLiveServer(t, w, s03Service)
			require.Equal(t, http.StatusCreated, added.Code, added.Body.String())
			status, _, cause := w.loop.MCPServerStatus(s03Service)
			require.Equal(t, "connected", status, "instrument: the new service is connected (%q)", cause)
			require.Equal(t, "deny", liveServiceDecision(t, w), "the running agent must not have the new service")
		})
	}
	// A settings save removes no service, so the agent keeps it.
	t.Run("settings save", func(t *testing.T) {
		w := newS03World(t, false, false)
		before := readConfigDocument(t, w.api.configPath())
		rec := putRemovalConfig(w.api, `{"tools":{"mcp":{"enabled":true,"servers":{}}}}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Contains(t, decodeError(t, rec).Error, `"`+s03Service+`"`)
		require.Equal(t, before, readConfigDocument(t, w.api.configPath()))
		require.Equal(t, "ask", liveServiceDecision(t, w))
		status, _, _ := w.loop.MCPServerStatus(s03Service)
		require.Equal(t, "connected", status)
	})
}

// TestDeleteMCPServer_SavedButNotApplied: config.json lost the server, but
// the running config could not take the save in. The answer says that the
// server was removed, its stored secret is deleted, it is disconnected, and
// the agents are reloaded, now or with the next save.
func TestDeleteMCPServer_SavedButNotApplied(t *testing.T) {
	for _, tc := range []struct {
		name       string
		reloadsToo bool
	}{{"the reload fails too", false}, {"the reload works", true}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newS03World(t, false, false)
			require.Equal(t, "ask", liveServiceDecision(t, w), "instrument: the running agent has the service")
			credStore := credentials.NewStore(filepath.Join(w.home, "credentials.json"))
			require.NoError(t, credStore.UnlockWithKey(make([]byte, 32)))
			w.api.credStore = credStore
			const ref = "mcp_github_header"
			require.NoError(t, credStore.Set(ref, "stored-secret"))
			doc := readConfigDocument(t, w.api.configPath())
			entry, _ := serversOf(t, doc)[s03Service].(map[string]any)
			entry["header_refs"] = map[string]any{"X-Key": ref}
			writeConfigDocument(t, w.api.configPath(), doc)

			// Between the save and its refresh the only agent record becomes
			// unreadable, which the refresh and the reload refuse.
			record := filepath.Join(agentstore.New(w.home).Dir(), s03Caller+".json")
			var saved []byte
			t.Cleanup(fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
				var err error
				switch {
				case path == w.api.configPath() && saved == nil:
					if saved, err = os.ReadFile(record); err == nil {
						err = os.WriteFile(record, []byte("{broken"), 0o600)
					}
				case filepath.Base(path) == "credentials.json" && tc.reloadsToo:
					err = os.WriteFile(record, saved, 0o600)
				}
				return err
			}))
			before := w.reloads.Load()

			rec := deleteRemovalServer(w.api, s03Service)
			require.NotNil(t, saved, "instrument: the record was broken during the save")
			require.NotContains(t, serversOf(t, readConfigDocument(t, w.api.configPath())), s03Service)
			require.NotContains(t, rec.Body.String(), "could not save")
			_, credErr := credStore.Get(ref)
			require.Error(t, credErr, "the stored secret must be deleted")
			status, _, _ := w.loop.MCPServerStatus(s03Service)
			require.Equal(t, "disconnected", status)
			require.Equal(t, before+1, w.reloads.Load(), "the reload must be tried")
			if tc.reloadsToo {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			} else {
				require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), mcpRemovedNotReloadedText)
				require.NoError(t, os.WriteFile(record, saved, 0o600))
				require.Equal(t, http.StatusOK, putRemovalConfig(w.api, `{"tools":{}}`).Code)
				require.Equal(t, before+2, w.reloads.Load(), "the next save must repeat the reload")
			}
			inst, ok := w.loop.GetRegistry().GetAgent(s03Caller)
			require.True(t, ok)
			require.Empty(t, inst.LoadToolPolicy().MCPServers, "the running agent must have lost the assignment")
		})
	}
}

// TestPutConfig_NextSaveRepeatsFailedReload: after a removal whose agents
// could not be reloaded, saving again reloads them, once.
func TestPutConfig_NextSaveRepeatsFailedReload(t *testing.T) {
	setup := func(t *testing.T) (*restAPI, *agentstore.Store, *atomic.Bool, *int) {
		t.Helper()
		api := newTestRestAPIWithHome(t)
		store := seedRemovalInstall(t, api, "mail", "mail2")
		fails, reloads := &atomic.Bool{}, new(int)
		fails.Store(true)
		api.agentLoop.SetReloadFunc(func() error {
			*reloads++
			if fails.Load() {
				return errors.New("scripted reload failure")
			}
			return nil
		})
		return api, store, fails, reloads
	}
	for name, again := range map[string]string{
		"the tool servers": putConfigKeepsMail2, "another section": `{"gateway":{"log_level":"info"}}`,
	} {
		t.Run("reload failed, "+name, func(t *testing.T) {
			api, store, fails, reloads := setup(t)
			require.Equal(t, http.StatusInternalServerError, deleteRemovalServer(api, "mail").Code)
			w := putRemovalConfig(api, again)
			require.Equal(t, http.StatusInternalServerError, w.Code, "still not in use: %s", w.Body.String())
			require.Contains(t, w.Body.String(), savedNotRefreshedCode)
			require.Equal(t, 2, *reloads)

			fails.Store(false)
			w = putRemovalConfig(api, again)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, 3, *reloads, "saving again must reload the agents")
			require.Equal(t, http.StatusOK, putRemovalConfig(api, again).Code)
			require.Equal(t, 3, *reloads, "nothing is owed any more")
			requireOnlyServer(t, api, store, "mail2")
		})
	}
	t.Run("the save was not taken in", func(t *testing.T) {
		api, store, fails, reloads := setup(t)
		require.Equal(t, http.StatusInternalServerError, deleteRemovalServer(api, "mail").Code)
		require.Equal(t, 1, *reloads)
		fails.Store(false)
		const edit = `{"tools":{"mcp":{"enabled":false,"servers":{"mail2":{"enabled":false,"command":"y"}}}}}`
		record := filepath.Join(store.Dir(), "agent-a.json")
		var saved []byte
		t.Cleanup(fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
			if path != api.configPath() || saved != nil {
				return nil
			}
			var err error
			if saved, err = os.ReadFile(record); err != nil {
				return err
			}
			return os.WriteFile(record, []byte("{broken"), 0o600)
		}))
		w := putRemovalConfig(api, edit)
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), savedNotRefreshedCode)
		require.Equal(t, 1, *reloads, "instrument: the refresh failed before a second reload")
		require.NoError(t, os.WriteFile(record, saved, 0o600))

		w = putRemovalConfig(api, edit)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, 2, *reloads, "saving again must reload the agents")
		requireOnlyServer(t, api, store, "mail2")
	})
}

// TestPutConfig_UnreadableSettingsSaveNothing: config.json cannot be read
// when a save changes a server. The save must not write over it, and the
// agents keep their assignments.
func TestPutConfig_UnreadableSettingsSaveNothing(t *testing.T) {
	const broken = "{broken"
	api := newTestRestAPIWithHome(t)
	store := seedRemovalInstall(t, api, "mail", "mail2")
	before := recordOf(t, store, "agent-a")
	require.NoError(t, os.WriteFile(api.configPath(), []byte(broken), 0o600))

	w := putRemovalConfig(api, putConfigEditsMail)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	stored, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	require.Equal(t, broken, string(stored), "nothing may be saved")
	require.Equal(t, before, recordOf(t, store, "agent-a"))
}

// TestMCPRemoval_UnreadableAgentIsNamed: the removal is refused and the
// answer names the agent record that cannot be read.
func TestMCPRemoval_UnreadableAgentIsNamed(t *testing.T) {
	for name, remove := range map[string]func(api *restAPI) *httptest.ResponseRecorder{
		"remove button": func(api *restAPI) *httptest.ResponseRecorder { return deleteRemovalServer(api, "mail") },
	} {
		t.Run(name, func(t *testing.T) {
			api := newTestRestAPIWithHome(t)
			store := seedRemovalInstall(t, api, "mail", "mail2")
			before := recordOf(t, store, "agent-a")
			require.NoError(t, os.WriteFile(filepath.Join(store.Dir(), "agent-broken.json"), []byte("{broken"), 0o600))

			w := remove(api)
			require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			require.Contains(t, decodeError(t, w).Error, filepath.Join("entities", "agents", "agent-broken.json"))
			require.NotContains(t, w.Body.String(), "disk space")
			require.Contains(t, serversOf(t, readConfigDocument(t, api.configPath())), "mail")
			require.Equal(t, before, recordOf(t, store, "agent-a"))
		})
	}
	// A settings save removes no server, whether the agents can be read or not.
	t.Run("settings save", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		store := seedRemovalInstall(t, api, "mail", "mail2")
		require.NoError(t, os.WriteFile(filepath.Join(store.Dir(), "agent-broken.json"), []byte("{broken"), 0o600))
		requireDropRefused(t, api, putConfigKeepsMail2, "mail")
	})
}

// TestMCPRemoval_OtherChangesKeepAssignments: a save that leaves the servers
// out of its body, or switches one off or edits it, removes nothing.
func TestMCPRemoval_OtherChangesKeepAssignments(t *testing.T) {
	put := func(body string) func(api *restAPI) *httptest.ResponseRecorder {
		return func(api *restAPI) *httptest.ResponseRecorder { return putRemovalConfig(api, body) }
	}
	patch := func(body string) func(api *restAPI) *httptest.ResponseRecorder {
		return func(api *restAPI) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodPatch, "/api/v1/mcp-servers/mail", strings.NewReader(body)))
			return w
		}
	}
	const mail2 = `"mail2":{"enabled":false,"command":"x"}`
	for _, tc := range []struct {
		name   string
		change func(api *restAPI) *httptest.ResponseRecorder
	}{
		{"save without tools", put(`{"gateway":{"log_level":"info"}}`)},
		{"save with empty tools", put(`{"tools":{}}`)},
		{"save with another tools key", put(`{"tools":{"exec":{"enable_proxy":false}}}`)},
		{"save switches a server off", put(`{"tools":{"mcp":{"enabled":true,"servers":{"mail":{"enabled":false,"command":"x"},` + mail2 + `}}}}`)},
		{"save edits a server", put(`{"tools":{"mcp":{"enabled":false,"servers":{"mail":{"enabled":false,"command":"y"},` + mail2 + `}}}}`)},
		{"switch off", patch(`{"enabled":false}`)},
		{"edit", patch(`{"command":"/nonexistent-mcp-removal-bin"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithHome(t)
			store := seedRemovalInstall(t, api, "mail", "mail2")
			before := recordOf(t, store, "agent-a")
			require.Len(t, before.Tools.MCP.Servers, 2, "instrument: both servers are assigned")
			global := removalPoliciesOf(t, readConfigDocument(t, api.configPath()))

			w := tc.change(api)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			doc := readConfigDocument(t, api.configPath())
			require.Contains(t, serversOf(t, doc), "mail")
			require.Contains(t, serversOf(t, doc), "mail2")
			require.Equal(t, before, recordOf(t, store, "agent-a"))
			after := removalPoliciesOf(t, doc)
			for _, key := range []string{"mcp_mail_*", "mcp_mail2_*"} {
				require.Equal(t, global[key], after[key])
			}
		})
	}
}
