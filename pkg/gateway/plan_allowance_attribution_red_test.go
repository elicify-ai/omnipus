//go:build goolm && stdjson

package gateway

// Issue "Small faults around Skills & Tools" — the audit entry that names who
// ended an allowance by a permission change made inside a plan member's run
// that another account started. The expected values are the documented rule
// (docs/security.md, "Who ended it"), not the code:
//
//   - a permission change an agent's tool makes inside a run names the run's
//     conversation's recorded owner; an existing conversation keeps its
//     owner;
//   - WITHOUT a recorded owner the entry names "system" — never the person
//     who started the run, and never anyone else from the request.
//
// A plan member's run records no conversation owner today, so this row's
// entry names "system". GUARD, NOT PROOF: the row is green with and without
// the attribution fix — it pins that the run's start (made by the second
// account through REST) never leaks into the entry, and keeps guarding that
// shape while the product changes. The fix's proof lives in the
// tool-context rows (tool_allowance_owner_precedence_red_test.go).
//
// The row drives the real path from the REST entry point to the stored
// entry: the plan and its member task are real stored records (the member
// runs isolated, the task owned by the first account); the second account
// starts the plan through the real approve handler and then starts the
// member's run through the real POST /api/v1/tasks/{id}/runs handler (the
// Run-now entry point); the run claims the task under the real plan gate,
// mints the member's real task session through the executor's own
// synchronous provisioning, and turns the member's agent on the background
// goroutine the executor launches; the model calls set_agent_permissions
// against a second agent through the gateway's own composition-root wiring
// (r17 §7.12.2 refuses an agent's own-permission change before any write, so
// a real run can only drive the change against another agent — the target
// holds the running allowance the change ends); and the
// approval.allowance_ended entry is read back from the audit JSONL the real
// audit logger wrote under the fixture home.
//
// Real pieces, nothing mocked inside the behaviour: the real REST handlers,
// the real task store and plan store, the real task executor and steer
// launcher the gateway boot installs, the real session store, the real
// sysagent set_agent_permissions tool, and a real audit logger whose file is
// read back. The provider scripts only the external model's response, never
// a fake tool.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// planAttrFixture is the scheduled-attribution fixture's plan-run twin: the
// same real loop, tool wiring and default workspace, with TWO configured
// accounts (the task's owner and the account that starts the plan and the
// run), the real plan and task stores behind the REST handlers, and the
// executor wired with the gateway's own session launcher and plan store the
// way gateway boot does (pkg/gateway/gateway_boot.go).
//
// The default workspace's id is "core-sales": the shared test harness seeds
// its own is_default workspace ("gateway-test-harness-default") into the same
// fixture home, and the resolver returns the FIRST default in file-name
// order, so this fixture's default must sort before the harness's to be the
// one the member's run resolves into.
func planAttrFixture(t *testing.T) *wu6Fixture {
	t.Helper()
	f := newWU6Fixture(t)
	require.NoError(t, writeWorkspaceFile(f.f1277.home, storedWorkspace{
		ID: "core-sales", Name: "Core Sales", Status: "active", IsDefault: true, CoreTeam: []string{"mia", "noah"},
		CreatedAt: "2020-01-01T00:00:00Z", UpdatedAt: "2020-01-01T00:00:00Z",
	}), "seed the default workspace the member's run lives in")
	// The change's target: a second custom agent. r17 §7.12.2 refuses an
	// agent's own-permission change before any write, so a real run can only
	// drive the change against another agent. noah is created in the entity
	// store (the roster's source of truth) and appended to the running
	// config's list, the only place the change's live activation looks
	// (pkg/sysagent/tools/agent_permissions_live.go skips an id the list does
	// not carry).
	require.NoError(t, agentstore.New(f.f1277.home).Create("noah", &config.AgentConfig{ID: "noah", Name: "Noah", Type: config.AgentTypeCustom}),
		"setup: the change's target agent exists")
	require.NoError(t, f.al.MutateConfig(func(cfg *config.Config) error {
		everyToolFull(cfg)
		cfg.Gateway.DevModeBypass = true
		cfg.Sandbox.AutoApprove = false
		// The two accounts: the first owns the member's task, the second
		// starts the plan and the run through REST.
		cfg.Gateway.Users = []config.UserConfig{{Username: "alice"}, {Username: "ben"}}
		cfg.Sandbox.ToolPolicies["set_agent_permissions"] = "allow"
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: "noah", Name: "Noah", Type: config.AgentTypeCustom})
		return cfgfile.Save(f.f1277.configPath, cfg)
	}), "the two accounts and the change tool's ceiling entry store")
	rc := &runContextWithOptions{
		ctx: context.Background(), homePath: f.f1277.home, configPath: f.f1277.configPath,
		cfg: f.al.GetConfig(), credStore: f.store, agentLoop: f.al, runningServices: f.svc,
	}
	rc.wireSystemTools()
	// A stored-policy write reaches a running agent only through a registry
	// rebuild (pkg/agent/instance.go StoreToolPolicy's note), and the loop's
	// in-memory MutateConfig swaps the config pointer without rebuilding —
	// so the member agent's snapshot would keep its boot-time ask and an
	// unattended run would refuse the change.
	_, err := f.al.UpsertAgentFast(f.al.GetConfig(), "mia")
	require.NoError(t, err, "setup: mia's instance re-snapshots the granted policy")
	mia, ok := f.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "the loop registered the config's agent")
	_, ok = mia.Tools.Get("set_agent_permissions")
	require.True(t, ok, "gateway wiring registered set_agent_permissions for the member's agent")
	// The grant above went through the fast per-agent upsert, and an upserted
	// instance carries the config-built provider pool, not the scripted one
	// this fixture wired at boot — the same re-wire the scheduled-attribution
	// fixture runs before its turn. Without it the member's turn would be
	// answered by the harness's stand-in provider and the scripted change
	// would never happen.
	require.NoError(t, wireWU6ScriptedProviderPool(f.al, f.provider),
		"setup: the scripted model rides the agent's pinned connection after the grant rebuilt the instance")

	// The gateway boot seam, on the fixture: the real plan and task stores
	// behind the REST handlers, and the executor wired with them plus the
	// gateway's own session launcher (pkg/gateway/gateway_boot.go installs
	// agent.NewSteerLauncher(loop) on the executor the same way).
	f.api.taskStore = task.New(f.f1277.home + "/tasks")
	f.api.taskLock = task.TaskFileLock
	f.api.planStore = plan.New(f.f1277.home + "/plans")
	f.api.taskExecutor = agent.GetTaskExecutor(f.al)
	executor := agent.GetTaskExecutor(f.al)
	executor.SetPlanStore(f.api.planStore)
	executor.SetSessionLauncher(agent.NewSteerLauncher(f.al))
	return f
}

// planAttrSeedRunningAllowance gives noah — the agent the run's change
// targets — a running plan-skill allowance, so exactly one allowance ends
// when the run denies noah's plan skill.
func planAttrSeedRunningAllowance(t *testing.T, f *wu6Fixture) {
	t.Helper()
	installPlanSkillFixture(t, f.f1277.home)
	grantPlanSkill(t, f.api, "noah")
	seedRunningAllowance(t, f.api, "noah", "plan")
}

// planAttrSeedPlan stores the member's parent plan as a real record in the
// draft state — the only state that may still gain member tasks (a plan's
// membership freezes at approval), and the state the row's second account
// starts from through the real approve handler.
func planAttrSeedPlan(t *testing.T, f *wu6Fixture) {
	t.Helper()
	require.NoError(t, f.api.planStore.Create(&plan.Plan{
		ID: "plan-attr-run", Title: "Sales handover checklist", State: plan.StateDraft,
		WorkspaceID: "core-sales", Owner: "alice", CreatedBy: "alice",
		OwnerAgentID: "mia",
		CreatedAt:    "2020-01-01T00:00:00Z",
	}), "setup: the member's parent plan stores in the draft state")
}

// planAttrCreateTaskAsAlice creates the member task through the real REST
// create handler, authenticated as alice (the create records the
// authenticated caller as the task's owner), running isolated under the
// plan, assigned to mia. The member carries one acceptance criterion and one
// distinct Definition-of-Done item — the create handler refuses a task with
// criteria but no DoD, and the approve handler refuses a plan whose members
// have no criteria, so both are setup, not part of the claim.
func planAttrCreateTaskAsAlice(t *testing.T, f *wu6Fixture) string {
	t.Helper()
	body := `{"title":"Collect the sales handover checklist","workspace_id":"core-sales",` +
		`"agent_id":"mia","plan_id":"plan-attr-run","run_isolated":true,` +
		`"criteria":[{"text":"the checklist step is recorded","author":{"kind":"user","id":"alice"},"status":"pending"}],` +
		`"dod":[{"text":"the run's own record shows the checklist step completed","author":{"kind":"user","id":"alice"},"status":"pending"}],` +
		`"prompt":"Work through the sales handover checklist and record each step."}`
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = withUser(r, "alice")
	f.api.HandleTasks(w, r)
	require.Equal(t, http.StatusCreated, w.Code, "setup: create the member task: %s", w.Body.String())
	var created gen.Task
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotEmpty(t, created.Id, "setup: the created task carries its id")
	// The task's recorded owner is the creating account, and the plan and the
	// run are started by the OTHER account — both facts asserted before the
	// entry is read, so a fixture mistake cannot masquerade as the behaviour
	// under test. Neither name may reach the entry: the run's conversation
	// records no owner, so the documented rule names "system".
	stored, err := f.api.taskStore.Get(created.Id)
	require.NoError(t, err, "setup: the member task reads back")
	require.Equal(t, "alice", stored.Owner, "setup: the task is owned by the account that created it")
	require.True(t, stored.RunIsolated, "setup: the member runs isolated")
	require.Equal(t, "plan-attr-run", stored.PlanID, "setup: the member belongs to the plan")
	return created.Id
}

// planAttrApproveAsBen starts the plan through the real approve handler —
// the REST verb that turns a draft plan's membership loose (the draft state
// froze it). The handler reads no request identity at all: the start of a
// plan names nobody.
func planAttrApproveAsBen(t *testing.T, f *wu6Fixture) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/plans/plan-attr-run/approve", nil)
	r.URL.Path = "/api/v1/plans/plan-attr-run/approve"
	r = withUser(r, "ben")
	f.api.HandlePlans(w, r)
	require.Equal(t, http.StatusOK, w.Code, "the plan starts through the real approve handler: %s", w.Body.String())
	approved, err := f.api.planStore.Get("plan-attr-run")
	require.NoError(t, err, "the started plan reads back")
	require.Equal(t, plan.StateApproved, approved.State,
		"setup: the plan is in the state whose members a run may start")
}

// planAttrScriptChange scripts the model's one change (set_agent_permissions:
// noah's plan skill to deny, revision read from the store before the run);
// the member's turn picks it up from the pinned connection the fixture
// wired.
func planAttrScriptChange(t *testing.T, f *wu6Fixture) {
	t.Helper()
	store := agentstore.New(f.f1277.home)
	before, err := store.ReadState("noah")
	require.NoError(t, err, "setup: read the target agent's revision")
	f.provider.setDefaultScript([]providers.LLMResponse{
		wu7Call("plan-attr-run", "set_agent_permissions", map[string]any{
			"id":                   "noah",
			"revision":             before.Revision,
			"skill_policy_changes": map[string]any{"set": map[string]any{"plan": "deny"}},
		}),
		{Content: "done", FinishReason: "stop"},
	})
}

// planAttrStartAsBen starts the member's run through the real Run-now REST
// handler, authenticated as ben — the account that did not create the task
// or the plan.
func planAttrStartAsBen(t *testing.T, f *wu6Fixture, taskID string) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+taskID+"/runs", strings.NewReader(`{}`))
	r.Header.Set("Content-Type", "application/json")
	r = withUser(r, "ben")
	f.api.HandleTasks(w, r)
	require.Equal(t, http.StatusAccepted, w.Code, "the run starts through the real Run-now handler: %s", w.Body.String())
}

// planAttrTaskSession reads the member task's bound session id back through
// the real store; the executor binds it synchronously during the start.
func planAttrTaskSession(t *testing.T, f *wu6Fixture, taskID string) string {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		stored, err := f.api.taskStore.Get(taskID)
		require.NoError(t, err, "the member task reads back")
		if stored.SessionID != "" {
			return stored.SessionID
		}
		select {
		case <-deadline.C:
			t.Fatal("the started run never bound a session to the member task")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// planAttrWaitTurnEnd waits for the run's one turn to finish.
func planAttrWaitTurnEnd(t *testing.T, events agent.EventSubscription, sessionID string) {
	t.Helper()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event, open := <-events.C:
			require.True(t, open, "instrument: the run's turn subscription stays open")
			if event.Kind == agent.EventKindTurnEnd {
				end, ok := event.Payload.(agent.TurnEndPayload)
				require.True(t, ok)
				if end.SessionID == sessionID {
					require.Equal(t, agent.TurnEndStatusCompleted, end.Status,
						"the member run's turn completed")
					return
				}
			}
		case <-deadline.C:
			t.Fatal("the member run's turn never completed")
		}
	}
}

// TestAllowanceEnded_PlanMemberRunWithNoRecordedOwnerNamesSystem — the
// guard: a permission change inside a plan member's run whose conversation
// records no owner names "system", not the person who started the plan or
// the run, and not the task's owner. Green with and without the attribution
// fix — the fix's proof rows live in
// tool_allowance_owner_precedence_red_test.go.
func TestAllowanceEnded_PlanMemberRunWithNoRecordedOwnerNamesSystem(t *testing.T) {
	f := planAttrFixture(t)
	planAttrSeedRunningAllowance(t, f)
	planAttrSeedPlan(t, f)
	taskID := planAttrCreateTaskAsAlice(t, f)
	planAttrApproveAsBen(t, f)
	planAttrScriptChange(t, f)

	events := f.al.SubscribeEvents(256)
	t.Cleanup(func() { f.al.UnsubscribeEvents(events.ID) })
	planAttrStartAsBen(t, f, taskID)
	sessionID := planAttrTaskSession(t, f, taskID)
	planAttrWaitTurnEnd(t, events, sessionID)

	entries := allowanceEndedEntriesFor(t, schedAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "system", payload["actor"],
		"the member run's conversation records no owner, so the entry names system — not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}

func TestAllowanceEnded_PlanMemberScreenChangeByTheRunnerKeepsNamingTheRunner(t *testing.T) {
	f := planAttrFixture(t)
	planAttrSeedRunningAllowance(t, f)

	// The screen writer: PATCH /security/permissions authenticated as ben
	// (the context user the real auth middleware injects). This row is a
	// control: the screen's own change names the signed-in principal.
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/security/permissions",
		strings.NewReader(`{"skill_policies":{"plan":"deny"}}`))
	r.Header.Set("Content-Type", "application/json")
	r = withUser(r, "ben")
	f.api.HandlePermissionSettings(w, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	entries := allowanceEndedEntriesFor(t, schedAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "ben", payload["actor"],
		"a change made on the screen names the signed-in principal, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}
