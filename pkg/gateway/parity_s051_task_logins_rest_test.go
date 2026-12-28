// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-051, REST half (S-051 without typing): person-only approvals on the
// unified /api/v1/tasks surface, the reference validation and its refusal,
// the approval lifecycle on agent change and ordinary edits, the wire
// shape, and the locked-store read.
//
// Oracle: docs/internal/specs/browser-agent-parity-spec.md —
//
//	"Only a signed-in person. ... A request to POST or PATCH /tasks that
//	 carries the field approved_login_references needs the existing check
//	 for a signed-in person (RequirePersonSession): with the CLI token or
//	 in bypass mode it gets 403 person_session_required. Without the field
//	 these requests work as today."
//	"Only current ones of the task's agent in the task's workspace.
//	 Otherwise 400: The login you chose was replaced or deleted, or does
//	 not belong to this agent and workspace. Nothing was saved. Choose
//	 again."
//	"A refused request changes nothing, not even the other fields in it."
//	Lifecycle table (stays / agent change clears / same ticks again).
//	TaskApprovedLogin: reference, site, label, approved_at, valid.
//
// The handlers, the task store and the credential store are all real. The
// website logins are seeded through the real credential store's card path
// with the contract's kind ("website_login") and its stored agent and
// workspace bindings; the versioned reference the store returns is the
// name an approval names exactly.
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

const (
	// parityS051AgentA/B are registered custom agents on the test workspace
	// (team membership set in the fixture, as the H2 hardening test does).
	parityS051AgentA = "01JXS051AGENTASTART0001"
	parityS051AgentB = "01JXS051AGENTBSTART0001"
	// parityS051StrangerAgent names a login that belongs to no task's agent.
	parityS051StrangerAgent = "01JXS051STRANGERAGNT01"
	// parityS051Person is the signed-in person the happy requests use.
	parityS051Person = "person-one"
	// parityS051Refusal400 is the spec's exact validation refusal (FR-051,
	// "Which logins").
	parityS051Refusal400 = "The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again."
)

// parityS051RestAPI builds the unified-tasks fixture with two registered
// agents on the workspace team and a REAL unlocked credential store.
func parityS051RestAPI(t *testing.T) (*restAPI, string) {
	t.Helper()
	return parityS051RestAPIAudit(t, true)
}

// parityS051RestAPIAudit is parityS051RestAPI with the audit log explicitly
// on or off — sandbox.audit_log, the product switch. The deletion tests that
// must behave with the audit log off boot their loop through this, so the
// loop never gets an audit logger at all (al.AuditLogger() is nil), exactly
// as in production.
func parityS051RestAPIAudit(t *testing.T, auditOn bool) (*restAPI, string) {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	tmpDir := t.TempDir()
	wsAgents := []struct{ id string }{{parityS051AgentA}, {parityS051AgentB}}
	agentCfgs := make([]config.AgentConfig, 0, len(wsAgents))
	for _, a := range wsAgents {
		home := filepath.Join(tmpDir, "agents", a.id)
		require.NoError(t, os.MkdirAll(home, 0o700))
		agentCfgs = append(agentCfgs, config.AgentConfig{ID: a.id, Name: a.id, Type: config.AgentTypeCustom, Home: home})
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		// S051_18 reads real audit rows (task_login_approved / task_login_removed):
		// the audit log must be ON and the restAPI must carry the loop's auditor,
		// or nothing ever writes and the no-new-entry assertions hold trivially.
		// The audit-off variant of this fixture boots with the flag off, so a
		// test that reads audit rows there fails loudly, never vacuously.
		Sandbox: config.OmnipusSandboxConfig{AuditLog: auditOn},
		Agents: config.AgentsConfig{
			// The PRODUCTION shape: agents.defaults.home sits UNDER the data
			// home (<OMNIPUS_HOME>/workspace) — the loop derives its home —
			// and the audit log's directory — from dir(agents.defaults.home),
			// so with the flat tmpDir the audit file lands OUTSIDE
			// api.homePath and every audit count passes vacuously.
			Defaults: config.AgentDefaults{Home: filepath.Join(tmpDir, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096},
			List:     agentCfgs,
		},
	}
	minimalCfg := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`)
	// A real installation boots with the reconciled global tool-policy
	// ceiling (the boot path repairs before it validates). Without it the
	// create-agent path's coverage check refuses every new agent with 400,
	// and the deletion rows would stop at their create step, never reaching
	// the cascade they pin.
	if gaps := repairAndValidateToolPolicyCoverage(cfg); len(gaps) > 0 {
		t.Fatalf("fixture: the reconciled tool-policy ceiling still leaves gaps: %v", gaps)
	}
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"), minimalCfg, 0o600))

	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	credStore := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, credentials.Unlock(credStore), "the fixture's credential store must unlock")
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		homePath:      tmpDir,
		taskStore:     task.New(tmpDir + "/tasks"),
		taskLock:      task.TaskFileLock,
		credStore:     credStore,
		auditor:       al.AuditLogger(),
	}
	t.Cleanup(func() { api.agentLoop.WaitForActiveRequests() })
	wsID := ensureTestWorkspace(t, api)
	setWorkspaceCoreTeam(t, api, wsID, []string{parityS051AgentA, parityS051AgentB})
	return api, wsID
}

// parityS051Auth attaches the caller identity the way the authentication
// middleware would: a person session, the CLI token, or development bypass
// (bypass with a user attached, to prove bypass refuses even then).
func parityS051Auth(r *http.Request, mode string) *http.Request {
	user := &config.UserConfig{Username: parityS051Person}
	snap := &config.Config{Gateway: config.GatewayConfig{Users: []config.UserConfig{*user}}}
	if mode == "bypass" {
		snap.Gateway.DevModeBypass = true
	}
	ctx := context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, snap)
	ctx = context.WithValue(ctx, UserContextKey{}, user)
	if mode == "cli" {
		ctx = context.WithValue(ctx, CLITokenContextKey{}, true)
	}
	return r.WithContext(ctx)
}

// parityS051Do issues one request against the real HandleTasks dispatch.
func parityS051Do(t *testing.T, api *restAPI, method, path, body, mode string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.URL.Path = path
	api.HandleTasks(w, parityS051Auth(r, mode))
	return w
}

// parityS051SeedLogin commits one website login into the real credential
// store — kind website_login (the contract's kind), bound to the agent and
// workspace the approval checks against. Returns the versioned reference
// the store issued (the name an approval names exactly). Repeating baseName
// replaces: the FIRST returned reference becomes the replaced one.
// parityS051SeedSite is every seeded login's website: the tests bind logins
// by agent and workspace (the 400-refusal rows), so one shared site is
// enough; S051_18 asserts the site travels into the audit entry, and one
// constant keeps that assertion readable.
const parityS051SeedSite = "https://shop.example"

func parityS051SeedLogin(t *testing.T, api *restAPI, agentID, wsID, baseName string) string {
	t.Helper()
	receipt, err := api.credStore.CommitCard(
		fmt.Sprintf("%s-%d", baseName, time.Now().UnixNano()),
		"s051-session",
		[]credentials.CardValue{{
			BaseName: baseName,
			Recipient: credentials.CardRecipient{
				Kind:        credentials.KindWebsiteLogin,
				AgentID:     agentID,
				WorkspaceID: wsID,
				Site:        parityS051SeedSite,
				Label:       baseName,
				Field:       "password",
			},
			Value: "s051-secret-value",
		}},
		time.Now(),
	)
	require.NoError(t, err, "seed login %q through the real credential store", baseName)
	require.NotEmpty(t, receipt.References)
	return receipt.References[0]
}

// parityS051CreateTask creates a task through the real POST path as the
// signed-in person, with or without the references field.
func parityS051CreateTask(t *testing.T, api *restAPI, wsID, agentID, title, refsJSON string) string {
	t.Helper()
	refsPart := ""
	if refsJSON != "" {
		refsPart = refsJSON + ","
	}
	body := fmt.Sprintf(`{"title":%q,"action":"llm","workspace_id":%q,"prompt":"do it","agent_id":%q,%s%s}`,
		title, wsID, agentID, refsPart, minimalCriteriaDodJSON)
	w := parityS051Do(t, api, http.MethodPost, "/api/v1/tasks", body, "person")
	require.Equal(t, http.StatusCreated, w.Code, "task create must succeed; body=%s", w.Body.String())
	var created struct {
		Id string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotEmpty(t, created.Id)
	return created.Id
}

// parityS051GetTask reads one task back through the real GET path (the
// wire the screens read) and returns it as raw JSON.
func parityS051GetTask(t *testing.T, api *restAPI, id string) (int, map[string]any) {
	t.Helper()
	w := parityS051Do(t, api, http.MethodGet, "/api/v1/tasks/"+id, "", "person")
	if w.Code != http.StatusOK {
		return w.Code, nil
	}
	var doc map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
	return w.Code, doc
}

// parityS051Approvals pulls approved_logins out of a wire task map.
func parityS051Approvals(t *testing.T, wire map[string]any) []map[string]any {
	t.Helper()
	raw, _ := wire["approved_logins"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, a := range raw {
		m, ok := a.(map[string]any)
		require.True(t, ok, "approved_logins entries must be objects, got %T", a)
		out = append(out, m)
	}
	return out
}

// parityS051RequireApproval asserts the wire carries exactly one approval
// and returns it — the shared precondition of every lifecycle test: the
// person's save must have stored the approval, named exactly that stored
// version.
func parityS051RequireApproval(t *testing.T, wire map[string]any, wantRef string) map[string]any {
	t.Helper()
	approvals := parityS051Approvals(t, wire)
	require.Len(t, approvals, 1,
		"BLOCKED: the task wire carries no approved_logins for the saved references — required by FR-051 (what is stored); wire=%v", wire["approved_logins"])
	require.Equal(t, wantRef, approvals[0]["reference"],
		"the approval names exactly that stored version (FR-051)")
	return approvals[0]
}

// TestParity_S051_9_PersonSessionRequiredForApprovedLoginReferences: a
// request carrying the field needs a signed-in person — CLI token and
// bypass mode get 403 person_session_required, on POST (no task created)
// and on PATCH (title and approval unchanged).
//
// Fails today because neither handler reads the field: the CLI and bypass
// requests succeed (201/200) as if it were absent.
func TestParity_S051_9_PersonSessionRequiredForApprovedLoginReferences(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)

	t.Run("CLI token on POST", func(t *testing.T) {
		body := fmt.Sprintf(`{"title":"s051 nine cli post","action":"llm","workspace_id":%q,"prompt":"do it","agent_id":%q,"approved_login_references":["shop login v1"],%s}`,
			wsID, parityS051AgentA, minimalCriteriaDodJSON)
		w := parityS051Do(t, api, http.MethodPost, "/api/v1/tasks", body, "cli")
		require.Equal(t, http.StatusForbidden, w.Code,
			"a CLI token carrying approved_login_references must get 403, got %d body=%s", w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "person_session_required",
			"the refusal carries the person_session_required code (FR-051)")
		tasks, err := api.taskStore.List(task.Filter{})
		require.NoError(t, err)
		for _, tk := range tasks {
			assert.NotEqual(t, "s051 nine cli post", tk.Title,
				"a refused POST creates no task (FR-051)")
		}
	})

	t.Run("bypass mode on POST", func(t *testing.T) {
		body := fmt.Sprintf(`{"title":"s051 nine bypass post","action":"llm","workspace_id":%q,"prompt":"do it","agent_id":%q,"approved_login_references":["shop login v1"],%s}`,
			wsID, parityS051AgentA, minimalCriteriaDodJSON)
		w := parityS051Do(t, api, http.MethodPost, "/api/v1/tasks", body, "bypass")
		require.Equal(t, http.StatusForbidden, w.Code,
			"bypass mode carrying the field must get 403, got %d body=%s", w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "person_session_required",
			"the refusal carries the person_session_required code (FR-051)")
	})

	// PATCH legs: the task exists, is unchanged by the refused request.
	for _, mode := range []string{"cli", "bypass"} {
		t.Run(mode+" on PATCH", func(t *testing.T) {
			id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 nine patch", "")
			body := `{"title":"renamed without a person","approved_login_references":["shop login v1"]}`
			w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id, body, mode)
			require.Equal(t, http.StatusForbidden, w.Code,
				"%s carrying the field on PATCH must get 403, got %d body=%s", mode, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "person_session_required",
				"the refusal carries the person_session_required code (FR-051)")
			_, wire := parityS051GetTask(t, api, id)
			require.NotNil(t, wire)
			assert.Equal(t, "s051 nine patch", wire["title"],
				"a refused request changes nothing, not even the other fields in it (FR-051)")
			assert.Empty(t, parityS051Approvals(t, wire),
				"a refused request stores no approval (FR-051)")
		})
	}
}

// TestParity_S051_11_RefusedReferencesGet400AndChangeNothing: a signed-in
// person naming a login of another agent, of another workspace, or a
// replaced one gets the spec's exact 400 on POST and on PATCH — six
// requests — and nothing changes: no task created, title unchanged.
//
// Fails today because the field is not read: every request succeeds
// (201/200) and stores nothing.
func TestParity_S051_11_RefusedReferencesGet400AndChangeNothing(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)

	refOtherAgent := parityS051SeedLogin(t, api, parityS051StrangerAgent, wsID, "stranger login")
	refOtherWs := parityS051SeedLogin(t, api, parityS051AgentA, "ws-other-s051", "other workspace login")
	replacedOld := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "replaced login") // superseded by:
	_ = parityS051SeedLogin(t, api, parityS051AgentA, wsID, "replaced login")

	cases := []struct{ name, ref string }{
		{"login of another agent", refOtherAgent},
		{"login of another workspace", refOtherWs},
		{"a replaced login", replacedOld},
	}
	for _, tc := range cases {
		for _, method := range []string{http.MethodPost, http.MethodPatch} {
			t.Run(tc.name+" on "+method, func(t *testing.T) {
				var w *httptest.ResponseRecorder
				var patchTarget string
				if method == http.MethodPost {
					body := fmt.Sprintf(`{"title":"s051 eleven post","action":"llm","workspace_id":%q,"prompt":"do it","agent_id":%q,"approved_login_references":[%q],%s}`,
						wsID, parityS051AgentA, tc.ref, minimalCriteriaDodJSON)
					w = parityS051Do(t, api, method, "/api/v1/tasks", body, "person")
				} else {
					patchTarget = parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 eleven patch", "")
					body := fmt.Sprintf(`{"title":"renamed","approved_login_references":[%q]}`, tc.ref)
					w = parityS051Do(t, api, method, "/api/v1/tasks/"+patchTarget, body, "person")
				}
				require.Equal(t, http.StatusBadRequest, w.Code,
					"a %s (%s) must be refused with 400, got %d body=%s", method, tc.name, w.Code, w.Body.String())
				assert.Contains(t, w.Body.String(), parityS051Refusal400,
					"the 400 carries the spec's exact refusal text (FR-051, Which logins)")
				if method == http.MethodPost {
					tasks, err := api.taskStore.List(task.Filter{})
					require.NoError(t, err)
					for _, tk := range tasks {
						assert.NotEqual(t, "s051 eleven post", tk.Title,
							"a refused POST creates no task (FR-051)")
					}
				} else {
					got, err := api.taskStore.Get(patchTarget)
					require.NoError(t, err)
					assert.Equal(t, "s051 eleven patch", got.Title,
						"a refused PATCH changes nothing, not even the other fields in it (FR-051)")
				}
			})
		}
	}
}

// TestParity_S051_6_NewAgentAndItsLoginInOneSave_ApprovesExactlyThatLogin:
// a person moves the task to agent B and ticks B's login in one save —
// exactly B's login is approved, none of A's.
//
// Fails today because the save ignores the field: no approval is ever
// stored, so the first checkpoint BLOCKs on the missing storage.
func TestParity_S051_6_NewAgentAndItsLoginInOneSave_ApprovesExactlyThatLogin(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")
	loginB := parityS051SeedLogin(t, api, parityS051AgentB, wsID, "agent b login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 six", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	first := parityS051RequireApproval(t, wire, loginA)
	assert.Equal(t, true, first["valid"], "a freshly saved approval is valid")

	w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"agent_id":%q,"approved_login_references":[%q]}`, parityS051AgentB, loginB), "person")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())

	_, wire = parityS051GetTask(t, api, id)
	approvals := parityS051Approvals(t, wire)
	require.Len(t, approvals, 1,
		"exactly B's login is approved (S-051.6); stored: %v", approvals)
	assert.Equal(t, loginB, approvals[0]["reference"],
		"the approval names exactly B's stored version (S-051.6)")
	assert.NotEqual(t, loginA, approvals[0]["reference"],
		"A's approval never passes to agent B's save (S-051.6)")
}

// TestParity_S051_5_AgentChangeByPatchClearsTheApprovals: PATCH to another
// agent clears all approvals, and setting the first agent again does not
// bring them back (S-051.5's PATCH leg; the Calendar leg is a screen test,
// the update_task leg lives in pkg/tools/parity_s051_task_tools_test.go).
//
// Fails today because no approval can be stored in the first place — the
// precondition BLOCKs on the missing storage.
// TestParity_S051_5_AgentChangeByPatchClearsTheApprovals — another agent by
// PATCH clears the approvals; the first agent again brings none back.
//
// covers S-051.16's REST half: change the agent, save, open again — the tick
// is gone. The screen-only lines are the screens pack's.
func TestParity_S051_5_AgentChangeByPatchClearsTheApprovals(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 five", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	parityS051RequireApproval(t, wire, loginA)

	w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"agent_id":%q}`, parityS051AgentB), "person")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	_, wire = parityS051GetTask(t, api, id)
	assert.Empty(t, parityS051Approvals(t, wire),
		"the task really gets another agent → all gone (FR-051 lifecycle); stored: %v", wire["approved_logins"])

	w = parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"agent_id":%q}`, parityS051AgentA), "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	assert.Empty(t, parityS051Approvals(t, wire),
		"the first agent again → still no approval (S-051.5)")
}

// TestParity_S051_4_TitleEditsAndSameAgentKeepTheApproval: a person's title
// edit and a PATCH that names the same agent again keep the approval —
// same reference, same approved_at (S-051.4's person legs; the update_task
// leg is in pkg/tools; "fires twice" needs the run and is typed later).
//
// covers S-051.16's REST half: open, tick, save, open again — the tick is
// kept with its date. The screen-only lines of S-051.16 (the panel keeps its
// state without loading the calendar again) are the screens pack's.
//
// Fails today because the wire carries no approvals — the precondition
// BLOCKs on the missing storage.
func TestParity_S051_4_TitleEditsAndSameAgentKeepTheApproval(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 four", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	first := parityS051RequireApproval(t, wire, loginA)
	approvedAt, _ := first["approved_at"].(string)
	require.NotEmpty(t, approvedAt, "the approval carries its approval date (TaskApprovedLogin.approved_at)")

	w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id, `{"title":"renamed by the person"}`, "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	kept := parityS051RequireApproval(t, wire, loginA)
	assert.Equal(t, approvedAt, kept["approved_at"],
		"an ordinary edit keeps the approval with its date (lifecycle)")
	assert.Equal(t, "renamed by the person", wire["title"], "the edit itself must apply")

	w = parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"agent_id":%q}`, parityS051AgentA), "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	kept = parityS051RequireApproval(t, wire, loginA)
	assert.Equal(t, approvedAt, kept["approved_at"],
		"the same agent chosen again keeps the approval (lifecycle)")
}

// TestParity_S051_10_MissingFieldAndEmptyListSemantics: without the field
// nothing changes — not for the CLI token, not for a person; an empty list
// removes all approvals (S-051.10).
//
// Fails today because no approval can be stored — the precondition BLOCKs.
func TestParity_S051_10_MissingFieldAndEmptyListSemantics(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 ten", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	parityS051RequireApproval(t, wire, loginA)

	// CLI token, only a title, NO field: works as today, approval stays.
	w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id, `{"title":"cli renamed"}`, "cli")
	require.Equal(t, http.StatusOK, w.Code, "a PATCH without the field works as today even for the CLI token; body=%s", w.Body.String())
	_, wire = parityS051GetTask(t, api, id)
	parityS051RequireApproval(t, wire, loginA)

	// Person, only a title: stays.
	w = parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id, `{"title":"person renamed"}`, "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	parityS051RequireApproval(t, wire, loginA)

	// Person, title and an empty list: the approval is gone.
	w = parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		`{"title":"person emptied","approved_login_references":[]}`, "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	assert.Empty(t, parityS051Approvals(t, wire),
		"an empty list removes all approvals (FR-051: a list replaces the whole list); stored: %v", wire["approved_logins"])
}

// parityS051ReadAuditRows reads the audit log under home and returns its
// JSON rows. A missing file reads as zero rows. A non-empty line that is not
// JSON is an error naming the file and the line number: dropping it silently
// would let a "no new entry" count hold for the wrong reason.
func parityS051ReadAuditRows(home string) ([]map[string]any, error) {
	var rows []map[string]any
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "audit.jsonl" {
			return nil //nolint:nilerr // ignore errors: a missing file is a legitimate zero
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var row map[string]any
			if jerr := json.Unmarshal([]byte(line), &row); jerr != nil {
				return fmt.Errorf("%s:%d: audit line is not JSON: %w", path, i+1, jerr)
			}
			rows = append(rows, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// parityS051AuditRows walks api.homePath, where the program's audit log
// lives WITH the production-shaped fixture: the audit directory is
// dir(agents.defaults.home)/system (loop_construct.go), so with
// agents.defaults.home = <home>/workspace the audit file sits at
// <home>/system/audit.jsonl — inside api.homePath. An earlier version of
// this fixture used a flat agents.defaults.home, which put the audit file
// OUTSIDE api.homePath and made every count pass vacuously. A missing file still reads as zero
// rows; the tests that count from here carry a positive control FIRST so a
// wrong folder fails at once.
func parityS051AuditRows(t *testing.T, api *restAPI) []map[string]any {
	t.Helper()
	rows, err := parityS051ReadAuditRows(api.homePath)
	require.NoError(t, err, "the audit log under the test home must read as JSON")
	return rows
}

// TestParity_S051_AuditRows_DamagedLineFailsNamingFileAndLine — the audit
// reader returns the good rows and refuses a non-empty line it cannot read
// as JSON, naming the file and the line number of the damaged record.
func TestParity_S051_AuditRows_DamagedLineFailsNamingFileAndLine(t *testing.T) {
	home := t.TempDir()
	auditDir := filepath.Join(home, "system")
	require.NoError(t, os.MkdirAll(auditDir, 0o700))
	path := filepath.Join(auditDir, "audit.jsonl")

	t.Run("a good line is read", func(t *testing.T) {
		require.NoError(t, os.WriteFile(path, []byte("\n{\"event\":\"task_login_approved\",\"n\":1}\n\n"), 0o600))
		rows, err := parityS051ReadAuditRows(home)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, "task_login_approved", rows[0]["event"])
		assert.Equal(t, float64(1), rows[0]["n"])
	})

	t.Run("a damaged line fails with file and line number", func(t *testing.T) {
		content := "{\"event\":\"task_login_approved\"}\nnot json at all\n"
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		_, err := parityS051ReadAuditRows(home)
		require.Error(t, err)
		assert.Contains(t, err.Error(), path, "the error names the file with the damaged line")
		assert.Contains(t, err.Error(), path+":2:", "the error names the line number of the damaged record")
	})
}

func parityS051CountAudit(rows []map[string]any, event string) int {
	n := 0
	for _, r := range rows {
		if r["event"] == event {
			n++
		}
	}
	return n
}

// TestParity_S051_17_StoreUnreadable_TaskReadsValidFalse (backend half —
// the screen's "error with Retry" and the M-57 refusal of the run are the
// screens' and the run's own rows): while the encrypted store cannot be
// read, the approval is KEPT, shown with valid false, and the log gets an
// error; when the store can be read again, the approval holds again.
//
// Fails today because the wire carries no approvals at all — the first
// checkpoint BLOCKs on the missing storage.
func TestParity_S051_17_StoreUnreadable_TaskReadsValidFalse(t *testing.T) {
	api, wsID := parityS051RestAPI(t) // serial: it swaps slog.Default
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 seventeen", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	first := parityS051RequireApproval(t, wire, loginA)
	assert.Equal(t, true, first["valid"], "with the store readable the approval is valid")

	// The unreadable store: a real store that was never unlocked.
	good := api.credStore
	api.credStore = credentials.NewStore(filepath.Join(t.TempDir(), "locked-credentials.json"))

	capture := &parityS051LogCapture{}
	oldDefault := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() {
		slog.SetDefault(oldDefault)
		api.credStore = good
	})

	_, wire = parityS051GetTask(t, api, id)
	approvals := parityS051Approvals(t, wire)
	require.Len(t, approvals, 1,
		"BLOCKED: the task wire carries no approvals — required by FR-051 (the store can't be read → kept, shown with valid false)")
	assert.Equal(t, false, approvals[0]["valid"],
		"valid is false while the encrypted store can't be read (lifecycle)")
	assert.Equal(t, loginA, approvals[0]["reference"],
		"the approval is kept, naming exactly that stored version (lifecycle)")
	assert.True(t, capture.hasErrorAboutStore(),
		"the log gets an error while the store is unreadable (lifecycle)")

	// Readable again: the approval holds again.
	api.credStore = good
	_, wire = parityS051GetTask(t, api, id)
	approvals = parityS051Approvals(t, wire)
	require.Len(t, approvals, 1)
	assert.Equal(t, true, approvals[0]["valid"],
		"when the store can be read again, the approval holds again (lifecycle)")
}

// TestParity_S051_18_SameTicksAgain_KeepsDateAndWritesNoAudit: saving the
// same ticks again keeps the old approval date and writes no new audit
// entry; then saving A and B gives B the new date and writes exactly one
// new task_login_approved entry, for B (S-051.18).
//
// covers S-051.16's REST half: saving the same ticks again is one of the
// lifecycle table's states ("stays with its old date"). The screen-only
// lines are the screens pack's.
//
// Fails today because no approval can be stored — the precondition BLOCKs.
// The audit row's site and label come from the stored login (J's fields);
// this pack asserts task and reference, never site/label wording, and
// never the password (FR-045).
func TestParity_S051_18_SameTicksAgain_KeepsDateAndWritesNoAudit(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")
	loginB := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent b login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 eighteen", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	first := parityS051RequireApproval(t, wire, loginA)
	atA, _ := first["approved_at"].(string)
	require.NotEmpty(t, atA, "A's approval carries its approval date")

	// Positive control FIRST: the first approval — the
	// task created with A's login — must have written exactly one
	// task_login_approved entry. A wrong audit folder or a broken write
	// fails HERE, and never as a vacuous "nothing was written" below.
	firstRows := parityS051AuditRows(t, api)
	rowsBefore := parityS051CountAudit(firstRows, "task_login_approved")
	require.Equal(t, 1, rowsBefore,
		"positive control: the first approval of A writes exactly one task_login_approved entry; audit rows read: %d", len(firstRows))
	// The log's first line is the program's own startup entry, not the
	// approval's: the approval's entry is found by its event, never by its
	// position in the log.
	var approvedRow map[string]any
	for _, r := range firstRows {
		if r["event"] == "task_login_approved" {
			approvedRow = r
			break
		}
	}
	require.NotNil(t, approvedRow, "positive control: the approval's audit entry is present")
	blob, err := json.Marshal(approvedRow)
	require.NoError(t, err)
	require.Contains(t, string(blob), loginA, "the entry names A's login")
	require.Contains(t, string(blob), id, "the entry names the task")

	// The same ticks saved again.
	w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"title":"s051 eighteen","approved_login_references":[%q]}`, loginA), "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	approvals := parityS051Approvals(t, wire)
	require.Len(t, approvals, 1)
	assert.Equal(t, atA, approvals[0]["approved_at"],
		"the same ticks saved again keep the old date (lifecycle)")
	rowsNow := parityS051CountAudit(parityS051AuditRows(t, api), "task_login_approved")
	assert.Equal(t, rowsBefore, rowsNow,
		"the same ticks saved again write no new audit entry (lifecycle)")

	// Then A and B.
	w = parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"title":"s051 eighteen","approved_login_references":[%q,%q]}`, loginA, loginB), "person")
	require.Equal(t, http.StatusOK, w.Code)
	_, wire = parityS051GetTask(t, api, id)
	approvals = parityS051Approvals(t, wire)
	require.Len(t, approvals, 2, "A and B are both approved; stored: %v", approvals)
	for _, a := range approvals {
		if a["reference"] == loginA {
			assert.Equal(t, atA, a["approved_at"], "A still has its date (S-051.18)")
		}
		if a["reference"] == loginB {
			got, _ := a["approved_at"].(string)
			assert.NotEmpty(t, got, "B has the new approval date (S-051.18)")
		}
	}

	rows := parityS051AuditRows(t, api)
	var newRows []map[string]any
	for _, r := range rows {
		if r["event"] != "task_login_approved" {
			continue
		}
		blob, _ := json.Marshal(r)
		if strings.Contains(string(blob), loginB) {
			newRows = append(newRows, r)
		}
	}
	assert.Len(t, newRows, 1,
		"exactly one new task_login_approved entry, for B (S-051.18); got %d", len(newRows))
	if len(newRows) == 1 {
		blob, _ := json.Marshal(newRows[0])
		// FR-045: the audit entry names the person who saved, the task, and
		// the login's site and name — never the stored contents.
		assert.Contains(t, string(blob), id, "the entry names the task (FR-045: person, task, site and name)")
		assert.Contains(t, string(blob), parityS051Person, "the entry names the person who saved (FR-045)")
		assert.Contains(t, string(blob), parityS051SeedSite, "the entry names the login's site (FR-045)")
		assert.Contains(t, string(blob), "agent b login", "the entry names the login (FR-045)")
		assert.NotContains(t, string(blob), "s051-secret-value",
			"an audit entry never carries contents (FR-045)")
	}
}

// parityS051LogCapture is a slog handler capturing error-level records, so
// the locked-store read can be checked against "the log gets an error".
// Serial use only (it swaps slog.Default); the keyword filter keeps other
// sessions' error lines from satisfying the assertion.
type parityS051LogCapture struct {
	mu      sync.Mutex
	records []string
}

func (c *parityS051LogCapture) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelError
}

func (c *parityS051LogCapture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, r.Message)
	return nil
}

func (c *parityS051LogCapture) WithAttrs(_ []slog.Attr) slog.Handler { return c }
func (c *parityS051LogCapture) WithGroup(_ string) slog.Handler      { return c }

func (c *parityS051LogCapture) hasErrorAboutStore() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, msg := range c.records {
		if strings.Contains(strings.ToLower(msg), "store") {
			return true
		}
	}
	return false
}

// TestParity_S051_3_ReplacedAndDeletedLogin_ValidityEnds — covers S-051.3's
// entry half and S-051.12's REST half.
// covers S-051.12 (REST half).
// The approval names exactly that
// stored version; a replaced or a deleted login ends it, and the entry shows
// it as no longer valid (the wire's valid false — "No longer valid" is the
// screen's rendering). The refused save of the stale entry (S-051.12's Save)
// changes nothing, and the new login is in the store while the approval is
// not on it: the entry shows the new login unticked. The fire half — the
// refused fill with M-56 (replaced) and M-75 (deleted) — is the agent-side
// fire row and is typed there, not here.
func TestParity_S051_3_ReplacedAndDeletedLogin_ValidityEnds(t *testing.T) {
	// No t.Parallel anywhere in this file: the fixture calls t.Setenv, and
	// Setenv after Parallel panics and takes the whole package run down.
	api, wsID := parityS051RestAPI(t)
	loginA := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")

	id := parityS051CreateTask(t, api, wsID, parityS051AgentA, "s051 three", `"approved_login_references":["`+loginA+`"]`)
	_, wire := parityS051GetTask(t, api, id)
	first := parityS051RequireApproval(t, wire, loginA)
	assert.Equal(t, true, first["valid"], "the fresh approval is valid")

	// The login is replaced: a new stored version of the same destination.
	// The approval never passes to the new version (FR-051 lifecycle).
	superseding := parityS051SeedLogin(t, api, parityS051AgentA, wsID, "agent a login")
	require.NotEqual(t, loginA, superseding,
		"fixture: the replacement is a new stored version with its own reference")

	// The stale Calendar entry saves its tick on the old reference: refused
	// with the spec's text, and nothing changes (S-051.12's Save).
	w := parityS051Do(t, api, http.MethodPatch, "/api/v1/tasks/"+id,
		fmt.Sprintf(`{"title":"s051 three renamed","approved_login_references":[%q]}`, loginA), "person")
	require.Equal(t, http.StatusBadRequest, w.Code,
		"the stale tick is refused with 400, got %d body=%s", w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), parityS051Refusal400,
		"the 400 carries the spec's exact refusal text (FR-051, Which logins)")

	_, wire = parityS051GetTask(t, api, id)
	approvals := parityS051Approvals(t, wire)
	require.Len(t, approvals, 1, "the approval is kept, naming the old version")
	assert.Equal(t, loginA, approvals[0]["reference"],
		"the approval still names exactly that stored version — the refused save changed nothing")
	assert.Equal(t, "s051 three", wire["title"],
		"a refused request changes nothing, not even the other fields in it (FR-051)")
	assert.Equal(t, false, approvals[0]["valid"],
		"a replaced login ends the approval: the entry shows it as no longer valid (S-051.3)")

	// The new login is in the store while the task's approval is not on it:
	// the entry's list shows the new login, not ticked (S-051.12).
	current, curErr := api.credStore.CurrentWebsiteLogins(wsID, parityS051AgentA)
	require.NoError(t, curErr, "the store lists the agent's current logins")
	refs := make([]string, 0, len(current))
	for _, entry := range current {
		refs = append(refs, entry.Reference)
	}
	require.Contains(t, refs, superseding, "the list carries the new login")
	require.NotContains(t, refs, loginA, "the replaced version is gone from the current logins")
	assert.NotContains(t, wireString(wire), superseding,
		"the new login is not approved on the task: shown unticked")

	// Deleted: the same ended state (the fire leg refuses with M-75 — no
	// login is left at all).
	_, removeErr := api.credStore.RemoveReference(loginA)
	require.NoError(t, removeErr,
		"fixture: the approved version is deleted")
	_, wire = parityS051GetTask(t, api, id)
	approvals = parityS051Approvals(t, wire)
	require.Len(t, approvals, 1, "the approval is kept, naming the deleted version")
	assert.Equal(t, loginA, approvals[0]["reference"],
		"the approval still names exactly that stored version")
	assert.Equal(t, false, approvals[0]["valid"],
		"a deleted login ends the approval: the entry shows it as no longer valid (S-051.3)")
}

// wireString renders a wire task map for reference sweeps.
func wireString(wire map[string]any) string {
	data, _ := json.Marshal(wire)
	return string(data)
}
