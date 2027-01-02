// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// website_login_gateway_j1_test.go — J TESTS 1, the REST half of FR-024
// (browser-agent-parity spec):
//   - the K6 listing (GET /api/v1/secrets, rest_secrets.go) carries the
//     contract's website_login fields (site, label; user name arrives with
//     the card's username carrier — blocked, see the pkg/agent J1 file);
//   - "Deleting the agent or the workspace deletes both logins" (spec line
//     153): DELETE /api/v1/agents/{id} and DELETE /api/v1/workspaces/{id}
//     cascade into the credential store;
//   - "An export contains neither" (same line): an export plan never
//     carries a website login.
//
// Expected values come from the spec and the SecretNameEntry contract,
// never from the handlers. The deletion cascades are RED today: the agent
// delete path has no credential cleanup and the workspace cascade removes
// mailbox credentials only.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

const (
	j1GatewaySite     = "https://shop.example"
	j1GatewayPassword = "j1-gateway-password-Ww6y-would-leak"
)

// j1GatewayFixture is newTestRestAPIWithHome plus the loop's card store
// (WireSysagentDeps with CredStore — the production wiring
// gateway_boot_credentials.go performs; CardSecretStore resolves it for
// HandleSecrets). OMNIPUS_HOME is pinned so the display-line workspace
// titles read this fixture's home, never a real data directory.
type j1GatewayFixture struct {
	api   *restAPI
	home  string
	store *credentials.Store
}

func j1NewGatewayFixture(t *testing.T) *j1GatewayFixture {
	t.Helper()
	api := newTestRestAPIWithHome(t)
	t.Setenv("OMNIPUS_HOME", api.homePath)
	store := credentials.NewStore(filepath.Join(api.homePath, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x6f}, 32)))
	t.Cleanup(store.Close)
	api.agentLoop.WireSysagentDeps(&systools.Deps{Home: api.homePath, GetCfg: api.agentLoop.GetConfig, CredStore: store})
	// Production wires ONE and the same store everywhere (gateway.go:
	// CredStore: rc.credStore alongside the sysagent deps) — the deletion
	// cascades read the API's own store, so without this field the delete
	// tests stay red for the wrong reason.
	api.credStore = store
	return &j1GatewayFixture{api: api, home: api.homePath, store: store}
}

func (f *j1GatewayFixture) commitLogin(t *testing.T, requestID, baseName, agentID, wsID, label string) string {
	t.Helper()
	receipt, err := f.store.CommitCard(requestID, "j1-session", []credentials.CardValue{{
		BaseName: baseName,
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     agentID,
			WorkspaceID: wsID,
			Site:        j1GatewaySite,
			Label:       label,
			Field:       "password",
		},
		Value: j1GatewayPassword,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login")
	require.NotEmpty(t, receipt.References)
	return receipt.References[0]
}

func (f *j1GatewayFixture) listSecretsRows(t *testing.T) []gen.SecretNameEntry {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/secrets", nil)
	r.URL.Path = "/api/v1/secrets"
	f.api.HandleSecrets(w, r)
	require.Equal(t, http.StatusOK, w.Code, "GET /api/v1/secrets must answer; body=%s", w.Body.String())
	var rows []gen.SecretNameEntry
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows), "body=%s", w.Body.String())
	return rows
}

// j1WebsiteLoginRefs lists the website login references currently in the
// store — the deletion cascades assert against this.
func (f *j1GatewayFixture) j1WebsiteLoginRefs(t *testing.T) []string {
	t.Helper()
	inventory, err := f.store.CardInventory()
	require.NoError(t, err)
	refs := []string{}
	for _, entry := range inventory {
		if entry.Secret.Recipient.Kind == credentials.KindWebsiteLogin {
			refs = append(refs, entry.Reference)
		}
	}
	return refs
}

// j1CreateDeletableAgent creates one custom agent through the real POST
// path with the reload path wired (rest_agents_delete_cascade_test.go's
// pattern), so the delete step sees it in cfg.Agents.List.
func (f *j1GatewayFixture) j1CreateDeletableAgent(t *testing.T) gen.Agent {
	t.Helper()
	f.api.agentLoop.SetReloadFunc(func() error {
		defer f.api.agentLoop.ClearReloadPending()
		return f.api.refreshConfigAndRewireServices(f.api.configPath())
	})
	createW := httptest.NewRecorder()
	createR := httptest.NewRequest(http.MethodPost, "/api/v1/agents",
		strings.NewReader(`{"name": "J1 Deletable", "type": "Main", "model": "claude-sonnet-4-6", "soul": "I am deletable."}`))
	createR.Header.Set("Content-Type", "application/json")
	createR.URL.Path = "/api/v1/agents"
	f.api.HandleAgents(createW, createR)
	require.Equal(t, http.StatusCreated, createW.Code, "create step failed: body=%s", createW.Body.String())
	var created gen.Agent
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &created))
	require.NotEmpty(t, created.Id)
	return created
}

// TestWebsiteLogin_RestSecrets_WebsiteLoginRowCarriesSiteAndLabel — FR-024:
// the screens take site, label and username "from the fields `site`, `label`
// and `username`, never from the display lines". The REST listing is the
// settings page's source, so its rows must carry the fields. RED today: no
// listing row ever carries site or label.
func TestWebsiteLogin_RestSecrets_WebsiteLoginRowCarriesSiteAndLabel(t *testing.T) {
	f := j1NewGatewayFixture(t)
	f.commitLogin(t, "j1-req-1", "j1_login", "agent-a", "ws-j1", "Main account")

	rows := f.listSecretsRows(t)
	require.Len(t, rows, 1, "one committed login is one listing row; rows=%s", j1RowsString(t, rows))
	row := rows[0]
	require.Equal(t, gen.SecretNameEntryKindWebsiteLogin, row.Kind)
	require.NotNil(t, row.Site, "the settings page reads the site field")
	require.Equal(t, j1GatewaySite, *row.Site)
	require.NotNil(t, row.Label, "the settings page reads the label field")
	require.Equal(t, "Main account", *row.Label)
	require.NotContains(t, j1RowsString(t, rows), j1GatewayPassword, "FR-041: the listing never carries the value")
}

// TestWebsiteLogin_DeleteAgent_DeletesItsWebsiteLogins — spec: "Deleting
// the agent or the workspace deletes both logins." RED today: the agent
// delete cascade has no credential cleanup, so the login survives its
// owner.
func TestWebsiteLogin_DeleteAgent_DeletesItsWebsiteLogins(t *testing.T) {
	f := j1NewGatewayFixture(t)
	created := f.j1CreateDeletableAgent(t)
	f.commitLogin(t, "j1-req-1", "j1_login", created.Id, "ws-j1", "Main account")
	require.Len(t, f.j1WebsiteLoginRefs(t), 1, "fixture: the login must be in the store before the delete")

	delW := httptest.NewRecorder()
	delR := httptest.NewRequest(http.MethodDelete, "/api/v1/agents/"+created.Id+"?revision="+created.Revision, nil)
	delR.URL.Path = "/api/v1/agents/" + created.Id
	f.api.HandleAgents(delW, delR)
	require.Equal(t, http.StatusOK, delW.Code, "delete step failed: body=%s", delW.Body.String())

	require.Empty(t, f.j1WebsiteLoginRefs(t),
		"deleting the agent deletes its website login; refs=%v", f.j1WebsiteLoginRefs(t))
}

// TestWebsiteLogin_DeleteWorkspace_DeletesItsWebsiteLogins — the same spec
// line for the workspace half. RED today: the workspace cascade removes
// mailbox credentials only (M11), so a website login bound to the workspace
// survives it.
func TestWebsiteLogin_DeleteWorkspace_DeletesItsWebsiteLogins(t *testing.T) {
	f := j1NewGatewayFixture(t)
	wsID := createWorkspaceViaAPI(t, f.api, "J1 Login Workspace", "")
	f.commitLogin(t, "j1-req-1", "j1_login", "agent-a", wsID, "Main account")
	require.Len(t, f.j1WebsiteLoginRefs(t), 1, "fixture: the login must be in the store before the delete")

	delW := httptest.NewRecorder()
	delR := httptest.NewRequest(http.MethodDelete, workspaceDeleteURL(t, f.api, wsID), nil)
	delR.URL.Path = "/api/v1/workspaces/" + wsID
	f.api.HandleWorkspaces(delW, delR)
	require.Equal(t, http.StatusOK, delW.Code, "delete step failed: body=%s", delW.Body.String())

	require.Empty(t, f.j1WebsiteLoginRefs(t),
		"deleting the workspace deletes its website logins; refs=%v", f.j1WebsiteLoginRefs(t))
}

// TestWebsiteLogin_Export_ContainsNoWebsiteLogin — spec: "An export
// contains neither." An export plan over the agent that owns a website
// login carries no login entry, no site, no label and no value — the left-
// out machinery names secrets, never ships them.
func TestWebsiteLogin_Export_ContainsNoWebsiteLogin(t *testing.T) {
	f := j1NewGatewayFixture(t)
	created := f.j1CreateDeletableAgent(t)
	f.commitLogin(t, "j1-req-1", "j1_login", created.Id, "ws-j1", "Main account")

	plan, err := omnpkg.BuildExportPlan(f.api.newPackageHost("", nil), &packageExportSource{a: f.api},
		omnpkg.Selection{Scope: omnpkg.PlanScopeAgents, AgentIDs: []string{created.Id}}, packageNow())
	require.NoError(t, err, "the export plan must build")
	// Positive control first: the plan must carry the
	// agent's exportable items, or the not-contains sweep below passes
	// vacuously on an empty plan.
	require.Positive(t, plan.SizeEstimateBytes(), "positive control: the agent's export plan has items")

	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	exported := string(raw)
	for _, forbidden := range []string{"j1_login", j1GatewaySite, "Main account", j1GatewayPassword} {
		require.NotContains(t, exported, forbidden,
			"an export contains neither login: %q must not appear in the plan (%s)", forbidden, snippet(exported, forbidden))
	}
}

func j1RowsString(t *testing.T, rows []gen.SecretNameEntry) string {
	t.Helper()
	raw, err := json.Marshal(rows)
	require.NoError(t, err)
	return string(raw)
}

// snippet shows a short window around the first hit of needle for failure
// messages — never the whole export.
func snippet(haystack, needle string) string {
	i := strings.Index(haystack, needle)
	if i < 0 {
		return fmt.Sprintf("len=%d", len(haystack))
	}
	start, end := i-40, i+len(needle)+40
	if start < 0 {
		start = 0
	}
	if end > len(haystack) {
		end = len(haystack)
	}
	return haystack[start:end]
}
