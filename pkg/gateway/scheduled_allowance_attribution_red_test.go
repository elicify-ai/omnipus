//go:build goolm && stdjson

package gateway

// Issue "Small faults around Skills & Tools" — the audit entry that names who
// ended an allowance by a permission change made in a scheduled run. The
// expected values are the issue's sentences, not the code:
//
//   - a NEW session names the creator of the schedule;
//   - a continued or already owned session names its recorded owner;
//   - without a recorded owner the entry names "system" (the shape the entry
//     had before the fix — every row here is red with "system" on the release).
//
// The rows drive the real path from the entry point to the stored entry, with
// no hand-made context value: the schedule is stored by the real REST create
// handler, which records the authenticated caller as the schedule's creator
// (the request context the gateway's own auth injects); the real scheduled
// fire path then runs the owning agent's turn — it resolves the session (a
// new one for a schedule with no standing conversation yet, the recorded
// standing conversation otherwise), records the owner there, and the turn
// carries that conversation owner with it; the model calls
// set_agent_permissions against a second agent through the gateway's own
// composition-root wiring (r17 §7.12.2 refuses an agent's own-permission
// change before any write, so a real turn can only drive the change against
// another agent — the target holds the running allowance the change ends);
// and the approval.allowance_ended entry is read back from the audit JSONL
// the real audit logger wrote. The fire path is the one function every
// scheduler path (due-job tick, run-now) funnels into, driven directly the
// way the schedule-regression tests drive it; the cron tick itself adds
// nothing attributable.
//
// Real pieces, nothing mocked inside the behaviour: the real REST handler and
// cron store, the real scheduled runner, the real session store, the real
// sysagent set_agent_permissions tool, and a real audit logger whose file is
// read back. The provider scripts only the external model's response, never a
// fake tool.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// schedAttrFixture is the channel-attribution fixture's scheduled-run twin:
// the same real loop and tool wiring, plus the workspace flagged as the
// install's default (a person-created schedule's session lives in the owner's
// main of the default workspace) and the real cron store behind the REST
// handler.
//
// The default workspace's id is "core-sales": the shared test harness seeds
// its own is_default workspace ("gateway-test-harness-default") into the same
// fixture home, and the resolver returns the FIRST default in file-name
// order, so this fixture's default must sort before the harness's to be the
// one a schedule's session resolves into.
func schedAttrFixture(t *testing.T) (*wu6Fixture, *cron.CronService) {
	t.Helper()
	f := newWU6Fixture(t)
	require.NoError(t, writeWorkspaceFile(f.f1277.home, storedWorkspace{
		ID: "core-sales", Name: "Core Sales", Status: "active", IsDefault: true, CoreTeam: []string{"mia", "noah"},
		CreatedAt: "2020-01-01T00:00:00Z", UpdatedAt: "2020-01-01T00:00:00Z",
	}), "seed the default workspace the schedule's session lives in")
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
		cfg.Gateway.Users = []config.UserConfig{{Username: "dana"}}
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: "noah", Name: "Noah", Type: config.AgentTypeCustom})
		cfg.Sandbox.ToolPolicies["set_agent_permissions"] = "allow"
		return cfgfile.Save(f.f1277.configPath, cfg)
	}), "the operator account and the change tool's ceiling entry store")
	rc := &runContextWithOptions{
		ctx: context.Background(), homePath: f.f1277.home, configPath: f.f1277.configPath,
		cfg: f.al.GetConfig(), credStore: f.store, agentLoop: f.al, runningServices: f.svc,
	}
	rc.wireSystemTools()
	// The same rebuild the channel fixture makes: a stored-policy write
	// reaches a running agent only through a registry rebuild
	// (pkg/agent/instance.go StoreToolPolicy's note), and the loop's
	// in-memory MutateConfig swaps the config pointer without rebuilding —
	// so the scheduled agent's snapshot would keep its boot-time ask and an
	// unattended run would refuse the change.
	_, err := f.al.UpsertAgentFast(f.al.GetConfig(), "mia")
	require.NoError(t, err, "setup: mia's instance re-snapshots the granted policy")
	mia, ok := f.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "the loop registered the config's agent")
	_, ok = mia.Tools.Get("set_agent_permissions")
	require.True(t, ok, "gateway wiring registered set_agent_permissions for the scheduled agent")

	cs := cron.NewCronService(filepath.Join(f.f1277.home, "scheduled-attribution-jobs.json"))
	require.NoError(t, cs.Start(), "setup: the cron store starts")
	t.Cleanup(cs.Stop)
	f.api.cronService.Store(cs)
	return f, cs
}

// schedAttrSeedRunningAllowance gives noah — the agent the run's change
// targets — a running plan-skill allowance, so exactly one allowance ends
// when the scheduled run denies noah's plan skill.
func schedAttrSeedRunningAllowance(t *testing.T, f *wu6Fixture) {
	t.Helper()
	installPlanSkillFixture(t, f.f1277.home)
	grantPlanSkill(t, f.api, "noah")
	seedRunningAllowance(t, f.api, "noah", "plan")
}

// schedAttrCreateByCarol stores the schedule through the real REST create
// handler, authenticated as carol, and returns the stored job.
func schedAttrCreateByCarol(t *testing.T, f *wu6Fixture, cs *cron.CronService) *cron.CronJob {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/schedules", createScheduleReq(t, "mia"))
	r = withUser(r, "carol")
	f.api.HandleSchedules(w, r)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var created gen.Schedule
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotNil(t, created.CreatedBy, "the stored schedule carries its creator")
	require.Equal(t, "carol", *created.CreatedBy, "the REST create records the authenticated caller as the creator")
	job, ok := cs.GetJob(created.Id)
	require.True(t, ok, "the stored schedule reads back from the cron store")
	return &job
}

// schedAttrFire scripts the model's one change (set_agent_permissions: noah's
// plan to Deny, revision read from the store before the run) and drives the
// real scheduled fire path for the stored job.
func schedAttrFire(t *testing.T, f *wu6Fixture, job *cron.CronJob, callID string) string {
	t.Helper()
	store := agentstore.New(f.f1277.home)
	before, err := store.ReadState("noah")
	require.NoError(t, err, "setup: read the target agent's revision")
	f.provider.setDefaultScript([]providers.LLMResponse{
		wu7Call(callID, "set_agent_permissions", map[string]any{
			"id":                   "noah",
			"revision":             before.Revision,
			"skill_policy_changes": map[string]any{"set": map[string]any{"plan": "deny"}},
		}),
		{Content: "done", FinishReason: "stop"},
	})
	// The grant in the seed above goes through the fast per-agent upsert, and
	// an upserted (or newly built) instance carries the config-built provider
	// pool, not the scripted one this fixture wired at boot — the same re-wire
	// the live-reload fixture runs inside its reload executor. Without it the
	// scheduled turn would be answered by the harness's stand-in provider and
	// the scripted change would never happen.
	require.NoError(t, wireWU6ScriptedProviderPool(f.al, f.provider),
		"setup: the scripted model rides the agent's pinned connection after the grant rebuilt the instance")
	runner := newScheduledRunner(f.al, agentCheckerFunc(func(id string) bool {
		agentInstance, ok := f.al.GetRegistry().GetAgent(id)
		return ok && agentInstance != nil
	}), f.bus, nil, f.al.GetConfig)
	runner.home = f.f1277.home
	sessionID, err := runner.RunScheduled(context.Background(), job)
	require.NoError(t, err, "the real scheduled fire runs the owning agent's turn")
	return sessionID
}

// schedAttrAuditDir is where the loop's own audit logger writes: <home>/system.
func schedAttrAuditDir(f *wu6Fixture) string {
	return filepath.Join(f.f1277.home, "system")
}

func TestAllowanceEnded_ScheduledChangeNewSessionNamesTheScheduleCreator(t *testing.T) {
	f, cs := schedAttrFixture(t)
	schedAttrSeedRunningAllowance(t, f)

	job := schedAttrCreateByCarol(t, f, cs)
	sessionID := schedAttrFire(t, f, job, "sched-attr-new-session")
	require.NotEmpty(t, sessionID, "the scheduled run reports the session it ran in")

	// The session was new: the run recorded it under the schedule's creator.
	// Asserted before the entry is read, so a fixture mistake cannot
	// masquerade as the behaviour under test.
	meta, err := f.al.GetSessionStore().GetMeta(sessionID)
	require.NoError(t, err, "the session's record reads back")
	require.Equal(t, "carol", meta.Owner,
		"a NEW session is recorded under the schedule's creator")

	entries := allowanceEndedEntriesFor(t, schedAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "carol", payload["actor"],
		"a NEW session names the creator of the schedule, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}

func TestAllowanceEnded_ScheduledChangeAlreadyOwnedSessionKeepsItsOwner(t *testing.T) {
	f, cs := schedAttrFixture(t)
	schedAttrSeedRunningAllowance(t, f)

	// The standing conversation already exists, recorded under the person who
	// used it first — recorded through the store's real owner-carrying
	// creation, the way any earlier session recorded its owner.
	existing, err := f.al.GetSessionStore().GetOrCreateMainSessionOwned("core-sales", "mia", "erin")
	require.NoError(t, err, "setup: the existing session")
	require.Equal(t, "erin", existing.Owner, "setup: the existing session's recorded owner")

	job := schedAttrCreateByCarol(t, f, cs)
	sessionID := schedAttrFire(t, f, job, "sched-attr-owned-session")
	require.Equal(t, existing.ID, sessionID,
		"the scheduled run continued the recorded standing session")

	meta, err := f.al.GetSessionStore().GetMeta(sessionID)
	require.NoError(t, err, "the session's record reads back")
	require.Equal(t, "erin", meta.Owner,
		"the already owned session keeps its recorded owner under a later scheduled run")

	entries := allowanceEndedEntriesFor(t, schedAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "erin", payload["actor"],
		"a continued or already owned session names its recorded owner, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}
