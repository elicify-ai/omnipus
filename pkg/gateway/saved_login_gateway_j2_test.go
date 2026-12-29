// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// saved_login_gateway_j2_test.go — J TESTS 2, FR-023's shared-infrastructure
// half (browser-agent-parity spec): the saved login (cookies and local
// storage) is the second of the "both logins" the spec's deletion line
// covers. The storage exists (pkg/credentials/saved_login.go:
// NewSavedLogins().Save/List/Read/Remove/
// RemoveAll), so the three cases are drivable and seed their login through
// the REAL store API the browser_login action "save" calls
// (tools_login.go::loginCall.save) — no browser needed. The tool actions
// themselves (M-38/M-70/M-71/M-74 texts, 5 MB, 1–40-character names, audit
// kinds) live in the browser package and are covered there.
//
// The two deletion rows are RED today: the agent and workspace cascades
// call nothing on the saved logins (RemoveAll is wired nowhere on the
// deletion paths). The export row is a regression PIN, honestly green
// today: the export plan packs the agent folder and the login files live
// under <home>/system/browser_logins — it fails the day an export starts
// shipping them.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const (
	j2SavedLoginName = "Portal"
	j2SavedLoginSite = "https://portal.example"
)

// j2SaveLogin seeds the test's saved login through the real storage API.
func j2SaveLogin(t *testing.T, store *credentials.Store, wsID, agentID string) {
	t.Helper()
	j2SaveLoginNamed(t, store, wsID, agentID, j2SavedLoginName)
}

// j2SaveLoginNamed seeds one saved login under an explicit name, with a
// content that names its owner so the survival asserts can tell copies
// apart.
func j2SaveLoginNamed(t *testing.T, store *credentials.Store, wsID, agentID, name string) {
	t.Helper()
	replaced, err := credentials.NewSavedLogins(store).Save(wsID, agentID, credentials.SavedLogin{
		Name:    name,
		Sites:   []string{j2SavedLoginSite},
		SavedAt: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC),
	}, []byte(name+"-cookies-and-storage-for-"+agentID))
	require.NoError(t, err, "fixture: save the login %q", name)
	require.False(t, replaced, "fixture: the first save of %q replaces nothing", name)
}

// j2RequireSavedLoginGone asserts the login is unreadable and unlisted —
// the FR-023 deletion contract, read through the same API that saved it.
func j2RequireSavedLoginGone(t *testing.T, store *credentials.Store, wsID, agentID string) {
	t.Helper()
	logins := credentials.NewSavedLogins(store)
	remaining, err := logins.List(wsID, agentID)
	require.NoError(t, err)
	require.Empty(t, remaining, "the saved login is deleted; list=%v", remaining)
	_, _, err = logins.Read(wsID, agentID, j2SavedLoginName)
	require.ErrorIs(t, err, credentials.ErrNoSavedLogin, "the saved login is gone")
}

// TestSavedLogin_DeleteAgent_DeletesIt — spec: "Deleting the agent or the
// workspace deletes both logins." The saved login half of
// TestWebsiteLogin_DeleteAgent_DeletesItsWebsiteLogins: the page storage goes
// with the deleted agent, OTHERS' stays.
// RED today: the agent delete cascade has no saved-login cleanup.
func TestSavedLogin_DeleteAgent_DeletesIt(t *testing.T) {
	f := j1NewGatewayFixture(t)
	created := f.j1CreateDeletableAgent(t)
	j2SaveLogin(t, f.store, "ws-j1", created.Id)
	// Another agent's saved login in the same workspace — the one that must
	// stay when the first agent is deleted.
	j2SaveLoginNamed(t, f.store, "ws-j1", "agent-b", "Other portal")

	// Positive control first: both logins read back before
	// the delete, or the gone-check below passes vacuously.
	got, contents, err := credentials.NewSavedLogins(f.store).Read("ws-j1", created.Id, j2SavedLoginName)
	require.NoError(t, err, "positive control: the login reads before the delete")
	require.Equal(t, j2SavedLoginName, got.Name)
	require.Equal(t, []string{j2SavedLoginSite}, got.Sites)
	require.Equal(t, j2SavedLoginName+"-cookies-and-storage-for-"+created.Id, string(contents))
	kept, _, err := credentials.NewSavedLogins(f.store).Read("ws-j1", "agent-b", "Other portal")
	require.NoError(t, err, "positive control: the other agent's login reads before the delete")
	require.Equal(t, "Other portal", kept.Name)

	delW := httptest.NewRecorder()
	delR := httptest.NewRequest(http.MethodDelete, "/api/v1/agents/"+created.Id+"?revision="+created.Revision, nil)
	delR.URL.Path = "/api/v1/agents/" + created.Id
	f.api.HandleAgents(delW, delR)
	require.Equal(t, http.StatusOK, delW.Code, "delete step failed: body=%s", delW.Body.String())

	j2RequireSavedLoginGone(t, f.store, "ws-j1", created.Id)

	// The other agent's page storage stays.
	still, stillContents, err := credentials.NewSavedLogins(f.store).Read("ws-j1", "agent-b", "Other portal")
	require.NoError(t, err, "deleting one agent must not touch another agent's saved login")
	require.Equal(t, "Other portal", still.Name)
	require.Equal(t, "Other portal-cookies-and-storage-for-agent-b", string(stillContents))
}

// TestSavedLogin_DeleteWorkspace_DeletesIt — the workspace half of the
// deletion line. RED today: the workspace cascade removes mailbox
// credentials only (M11).
func TestSavedLogin_DeleteWorkspace_DeletesIt(t *testing.T) {
	f := j1NewGatewayFixture(t)
	wsID := createWorkspaceViaAPI(t, f.api, "J2 Saved Login Workspace", "")
	j2SaveLogin(t, f.store, wsID, "agent-a")
	// Another workspace's saved login — the one that must stay when the
	// first workspace is deleted.
	j2SaveLoginNamed(t, f.store, "ws-other", "agent-a", "Other workspace portal")
	_, _, err := credentials.NewSavedLogins(f.store).Read(wsID, "agent-a", j2SavedLoginName)
	require.NoError(t, err, "positive control: the login reads before the delete")

	delW := httptest.NewRecorder()
	delR := httptest.NewRequest(http.MethodDelete, workspaceDeleteURL(t, f.api, wsID), nil)
	delR.URL.Path = "/api/v1/workspaces/" + wsID
	f.api.HandleWorkspaces(delW, delR)
	require.Equal(t, http.StatusOK, delW.Code, "delete step failed: body=%s", delW.Body.String())

	j2RequireSavedLoginGone(t, f.store, wsID, "agent-a")

	// The other workspace's page storage stays.
	still, stillContents, err := credentials.NewSavedLogins(f.store).Read("ws-other", "agent-a", "Other workspace portal")
	require.NoError(t, err, "deleting one workspace must not touch another workspace's saved login")
	require.Equal(t, "Other workspace portal", still.Name)
	require.Equal(t, "Other workspace portal-cookies-and-storage-for-agent-a", string(stillContents))
}

// TestSavedLogin_Export_ContainsNeither — spec: "An export contains
// neither." The saved login half of TestWebsiteLogin_Export_ContainsNoWebsiteLogin.
// Regression PIN (green today, and meant to stay green): the plan packs the
// agent folder, never <home>/system, so no login name, site or content byte
// can appear in it.
func TestSavedLogin_Export_ContainsNeither(t *testing.T) {
	f := j1NewGatewayFixture(t)
	created := f.j1CreateDeletableAgent(t)
	j2SaveLogin(t, f.store, "ws-j1", created.Id)

	plan, err := omnpkg.BuildExportPlan(f.api.newPackageHost("", nil), &packageExportSource{a: f.api},
		omnpkg.Selection{Scope: omnpkg.PlanScopeAgents, AgentIDs: []string{created.Id}}, packageNow())
	require.NoError(t, err, "the export plan must build")
	// Positive control first: the plan carries the agent's
	// exportable items, or the not-contains sweep passes vacuously.
	require.Positive(t, plan.SizeEstimateBytes(), "positive control: the agent's export plan has items")

	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	exported := string(raw)
	for _, forbidden := range []string{j2SavedLoginName, j2SavedLoginSite,
		j2SavedLoginName + "-cookies-and-storage-for-" + created.Id} {
		require.NotContains(t, exported, forbidden,
			"an export contains neither login: %q must not appear in the plan", forbidden)
	}
}
