// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// website_login_cascade_j2_test.go — three tests around the deletion cascade (FR-024 "Deleting the
// agent or the workspace deletes both logins"; FR-045 audit kinds
// task_login_approved / task_login_removed):
//
//  1. rolling back an import deletes the imported agent's website logins —
//     the rollback removes the agent through the same landed cascade
//     (rest_packages_apply.go compensate → removeImportedAgent →
//     RunAgentDeleteCascade), so the login deletion must live there;
//  2. deleting an agent with two logins approved on one task writes two
//     task_login_removed entries — person or acting agent, task, site and
//     label, per FR-045 — and the task has no approved login left;
//  3. the same with the audit log off: the approvals still end and nothing
//     errors.
//
// Expected values come from the spec, never from the handlers. The program
// hands the login clean-up to the agent removal itself — the rollback's
// removePublished and the import recovery both pass
// systools.WebsiteLoginCleanup beside removeImportedAgent, and the REST
// delete path runs the same cascade with it — these rows pin that wiring.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// j2WebsiteLoginRefs lists the website login references in a store. The
// cascade assertions read the store through the inventory, never through a
// helper of the code under test.
func j2WebsiteLoginRefs(t *testing.T, store *credentials.Store) []string {
	t.Helper()
	inventory, err := store.CardInventory()
	require.NoError(t, err)
	refs := []string{}
	for _, entry := range inventory {
		if entry.Secret.Recipient.Kind == credentials.KindWebsiteLogin {
			refs = append(refs, entry.Reference)
		}
	}
	return refs
}

// j2CreateDeletableAgent is j1GatewayFixture.j1CreateDeletableAgent for the
// parity fixture: the reload wiring is what the real delete path needs to
// see the agent in cfg.Agents.List.
func j2CreateDeletableAgent(t *testing.T, api *restAPI) gen.Agent {
	t.Helper()
	api.agentLoop.SetReloadFunc(func() error {
		defer api.agentLoop.ClearReloadPending()
		return api.refreshConfigAndRewireServices(api.configPath())
	})
	createW := httptest.NewRecorder()
	createR := httptest.NewRequest(http.MethodPost, "/api/v1/agents",
		strings.NewReader(`{"name": "J2 Deletable", "type": "Main", "model": "claude-sonnet-4-6", "soul": "I am deletable."}`))
	createR.Header.Set("Content-Type", "application/json")
	createR.URL.Path = "/api/v1/agents"
	api.HandleAgents(createW, createR)
	require.Equal(t, http.StatusCreated, createW.Code, "create step failed: body=%s", createW.Body.String())
	var created gen.Agent
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &created))
	require.NotEmpty(t, created.Id)
	return created
}

// TestWebsiteLogin_ImportRollback_DeletesItsWebsiteLogins — an import whose
// later step fails rolls the imported agent back through removePublished →
// removeImportedAgent; a rolled-back agent is a deleted agent, so its
// website logins go with it (same spec line as the REST delete). The call
// is the exact one compensate() makes, login clean-up included.
func TestWebsiteLogin_ImportRollback_DeletesItsWebsiteLogins(t *testing.T) {
	f := j1NewGatewayFixture(t)
	created := f.j1CreateDeletableAgent(t)
	ref := f.commitLogin(t, "j2-rollback-req", "j2_login", created.Id, "ws-j1", "Main account")
	require.Contains(t, f.j1WebsiteLoginRefs(t), ref,
		"positive control: the login is in the store before the rollback")

	// The rollback's agent removal is the exact call compensate() makes when
	// an import fails after the agent was published — including the login
	// clean-up the program hands over beside it (the recovery path passes
	// the same). Without it the removal would strip the agent's own data
	// and leave the logins behind as ownerless store rows.
	_, err := removeImportedAgent(f.home, created.Id, f.api.agentLoop.GetSessionStore(),
		func(string) string { return "" },
		systools.WebsiteLoginCleanup(f.store, f.home, nil, "", ""))
	require.NoError(t, err, "the rollback's agent removal must run")

	require.Empty(t, j2WebsiteLoginRefs(t, f.store),
		"rolling back the import deletes the agent's website logins; refs=%v", j2WebsiteLoginRefs(t, f.store))
}

// TestWebsiteLogin_AgentDelete_TwoApprovedLogins_WriteTwoRemovedEntries —
// deleting an agent with two logins approved on one task writes two
// task_login_removed entries, each naming the person or acting agent, the
// task, and the login's site and label (FR-045), and the task keeps no
// approved login and no login of its own in the store.
func TestWebsiteLogin_AgentDelete_TwoApprovedLogins_WriteTwoRemovedEntries(t *testing.T) {
	api, wsID := parityS051RestAPI(t)
	created := j2CreateDeletableAgent(t, api)
	// The created agent joins the workspace's team, the way an agent a person
	// puts on a task is a member of that workspace (a task for a non-member
	// agent is refused before any cascade could run).
	setWorkspaceCoreTeam(t, api, wsID, []string{parityS051AgentA, parityS051AgentB, created.Id})
	loginA := parityS051SeedLogin(t, api, created.Id, wsID, "first login")
	loginB := parityS051SeedLogin(t, api, created.Id, wsID, "second login")
	labels := map[string]string{loginA: "first login", loginB: "second login"}
	id := parityS051CreateTask(t, api, wsID, created.Id, "s051 agent delete",
		`"approved_login_references":["`+loginA+`","`+loginB+`"]`)

	// Positive control FIRST: creating the task with both ticks wrote exactly
	// two task_login_approved entries — the audit path is alive before the
	// deletion is asked to write anything.
	startRows := parityS051AuditRows(t, api)
	require.Equal(t, 2, parityS051CountAudit(startRows, "task_login_approved"),
		"positive control: two approved logins on creation write two task_login_approved entries")

	delW := httptest.NewRecorder()
	delR := httptest.NewRequest(http.MethodDelete, "/api/v1/agents/"+created.Id+"?revision="+created.Revision, nil)
	delR.URL.Path = "/api/v1/agents/" + created.Id
	// The person signed in does the deleting, as the UI does — the removal
	// entries name that person (FR-045).
	api.HandleAgents(delW, parityS051Auth(delR, "person"))
	require.Equal(t, http.StatusOK, delW.Code, "delete step failed: body=%s", delW.Body.String())

	// Exactly two task_login_removed entries: one per approved login.
	var removed []map[string]any
	for _, row := range parityS051AuditRows(t, api) {
		if row["event"] == "task_login_removed" {
			removed = append(removed, row)
		}
	}
	require.Len(t, removed, 2,
		"deleting the agent writes one task_login_removed entry per approved login (FR-045); got %d", len(removed))
	seen := map[string]bool{}
	for _, row := range removed {
		blob, err := json.Marshal(row)
		require.NoError(t, err)
		details, _ := row["details"].(map[string]any)
		require.Equal(t, id, details["task_id"], "the entry names the task: %s", blob)
		ref, _ := details["reference"].(string)
		require.Contains(t, []string{loginA, loginB}, ref, "the entry names one of the two logins: %s", blob)
		require.False(t, seen[ref], "one entry per login, not two for %q", ref)
		seen[ref] = true
		require.Equal(t, parityS051SeedSite, details["site"], "the entry names the login's site (FR-045): %s", blob)
		require.Equal(t, labels[ref], details["label"], "the entry names the login's label (FR-045): %s", blob)
		// FR-045: person, task, site and label — the person who deleted, or
		// the acting agent when a tool did.
		user, _ := row["user"].(string)
		actor, _ := row["agent_id"].(string)
		require.NotEmpty(t, user+actor, "the entry names the person or the acting agent (FR-045): %s", blob)
		require.NotContains(t, string(blob), "s051-secret-value",
			"an audit entry never carries contents (FR-041/FR-045): %s", blob)
	}
	require.Len(t, seen, 2, "both logins' removal was written")

	// The task has no approved login left.
	_, wire := parityS051GetTask(t, api, id)
	require.Empty(t, parityS051Approvals(t, wire),
		"the deleted agent's task keeps no approved login; approvals=%v", parityS051Approvals(t, wire))

	// And the logins are out of the store — the same spec line as the REST
	// delete row in the J1 file.
	require.Empty(t, j2WebsiteLoginRefs(t, api.credStore),
		"deleting the agent deletes its website logins; refs=%v", j2WebsiteLoginRefs(t, api.credStore))
}

// TestWebsiteLogin_AgentDelete_AuditOff_ApprovalsEnd_NoError — the same
// deletion with sandbox.audit_log off: the approvals still end, the deletion
// still answers 200, and nothing logs an error. The audit-off loop never
// gets an audit logger, so the cascade's audit write must take a nil logger
// without failing.
func TestWebsiteLogin_AgentDelete_AuditOff_ApprovalsEnd_NoError(t *testing.T) {
	api, wsID := parityS051RestAPIAudit(t, false)
	created := j2CreateDeletableAgent(t, api)
	// The created agent joins the workspace's team, as in the audit-on row: a
	// task for a non-member agent is refused before any cascade could run.
	setWorkspaceCoreTeam(t, api, wsID, []string{parityS051AgentA, parityS051AgentB, created.Id})
	loginA := parityS051SeedLogin(t, api, created.Id, wsID, "only login")
	id := parityS051CreateTask(t, api, wsID, created.Id, "s051 agent delete, audit off",
		`"approved_login_references":["`+loginA+`"]`)

	// Positive control for the capture itself: a capture that has never seen
	// an error would pass the no-error check below vacuously.
	proof := &parityS051LogCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(proof))
	slog.Error("j2 capture positive control")
	slog.SetDefault(prev)
	require.Len(t, proof.records, 1, "positive control: the capture must see an error record")

	// The deletion runs under a fresh capture, with the audit log off.
	capture := &parityS051LogCapture{}
	prev = slog.Default()
	slog.SetDefault(slog.New(capture))
	delW := httptest.NewRecorder()
	delR := httptest.NewRequest(http.MethodDelete, "/api/v1/agents/"+created.Id+"?revision="+created.Revision, nil)
	delR.URL.Path = "/api/v1/agents/" + created.Id
	api.HandleAgents(delW, parityS051Auth(delR, "person")) // the person signed in deletes, as in the audit-on row
	slog.SetDefault(prev)
	require.Equal(t, http.StatusOK, delW.Code, "delete step failed: body=%s", delW.Body.String())
	require.Empty(t, capture.records, "with the audit log off the deletion logs no error; got %v", capture.records)

	// The approval still ends, and nothing was written to the audit file.
	_, wire := parityS051GetTask(t, api, id)
	require.Empty(t, parityS051Approvals(t, wire),
		"with the audit log off the task keeps no approved login either; approvals=%v", parityS051Approvals(t, wire))
	require.Equal(t, 0, parityS051CountAudit(parityS051AuditRows(t, api), "task_login_removed"),
		"the audit log is off: no removal entry is written anywhere in the data home")
	require.Empty(t, j2WebsiteLoginRefs(t, api.credStore),
		"with the audit log off the logins are still deleted; refs=%v", j2WebsiteLoginRefs(t, api.credStore))
}
