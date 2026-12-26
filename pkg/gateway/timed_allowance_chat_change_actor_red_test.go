//go:build goolm && stdjson

package gateway

// Issue #2301 point 1 — the audit log says "system" when Omnipus changes a
// permission for someone. Oracle: docs/internal/specs/skills-tools-redesign-spec.md,
// C-26 "Audit": an allowance ended by a permission change writes
// approval.allowance_ended "with agent, subject, the changed key, old and new
// value, THE ACTOR OF THE CHANGE and reason permission_changed"; row ST-32:
// "the audit log lists each ended allowance with the actor". The actor of a
// change made from a chat with Omnipus is the signed-in person who asked, so
// the entry must carry their username — the same actor shape the screen
// writers already write (audit.EmitAllowanceEnded extracts the ctxkey user,
// pkg/audit/security_change.go::extractActor) and the shape a chat turn
// already carries (pkg/agent stamps the session owner onto the turn context
// with tools.WithSessionOwner; the workspace-create tool stamps the same
// owner as attribution).
//
// The change from a chat reaches the ending through the loop's config
// mutation (set_agent_permissions -> applyStoredPermissionsLive ->
// AgentLoop's mutate hook -> endAllowancesOnReload). On the release the hook
// is contextless, so extractActor finds no user and the entry names "system";
// the fix carries the person by giving the tools a context-carrying mutate
// hook wired in the gateway's own composition root
// (pkg/gateway/gateway.go::runContextWithOptions.wireSystemTools). The chat
// row below drives the tool through exactly that wiring — no test-built
// fixture of its own — so it turns red if the wiring stops carrying the
// person along. The row names only symbols the release already has, so its
// red on the release is the failing assertion (the entry names "system"),
// not a compile error. This file pins the expected actor for that path and
// the two controls the issue names:
//
//   - a change made on the screen keeps today's actor: the signed-in
//     principal of the request (here the harness's env-token principal,
//     pkg/gateway/auth.go envTokenUser, the user the bearer middleware
//     injects);
//   - an allowance that ends by its time writes no entry at all — pinned by
//     pkg/agent/timed_allowance_end_writes_no_entry_red_test.go, which this
//     file does not duplicate;
//   - a same-value save is not a change and ends nothing (C-26 "A permission
//     change"), so no entry with any actor may appear for it.
//
// Real pieces, nothing mocked inside the behaviour: the real rest API
// harness, the real loop, the real in-memory allowance store, the sysagent
// set_agent_permissions tool the way the program hands it to a chat (through
// the gateway's own wiring and the live agent's registry), and a real audit
// logger whose JSONL is read back from disk. The one harness-supplied input
// is the turn context, built the way a chat turn builds it
// (tools.WithSessionOwner); the WS transport itself is not driven here.

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// chatActorDir is where the loop's own audit logger writes (initialized when
// cfg.Sandbox.AuditLog is on, the shipped default): <home>/system.
func chatActorDir(api *restAPI) string {
	return filepath.Join(api.homePath, "system")
}

// sysSetAgentPermissionsAsPerson drives the real set_agent_permissions tool
// the way a chat turn drives it: the turn context carries the signed-in
// person as the session owner (pkg/agent stamps it with
// tools.WithSessionOwner before tools run).
func sysSetAgentPermissionsAsPerson(t *testing.T, deps *systools.Deps, agentID string, changes map[string]any, person string) *tools.ToolResult {
	t.Helper()
	store := agentstore.New(deps.Home)
	before, err := store.ReadState(agentID)
	require.NoError(t, err, "setup: read the agent's revision")
	ctx := tools.WithSessionOwner(context.Background(), person)
	return systools.NewAgentPermissionsTool(deps).Execute(ctx, map[string]any{
		"id":                   agentID,
		"revision":             before.Revision,
		"skill_policy_changes": changes,
	})
}

func TestAllowanceEnded_ChatChangeNamesThePersonWhoMadeIt(t *testing.T) {
	api := newPermissionChangeAPI(t)
	installPlanSkillFixture(t, api.homePath)
	grantPlanSkill(t, api, "mia")
	seedRunningAllowance(t, api, "mia", "plan")

	// The tool comes the way the program hands it to a chat: the gateway's
	// own composition root wires the system tools
	// (pkg/gateway/gateway.go::runContextWithOptions.wireSystemTools) and the
	// turn resolves set_agent_permissions through the live agent's registry.
	// No test-built fixture of its own stands between the wiring and the
	// tool, so this row turns red if the wiring stops carrying the person.
	rc := &runContextWithOptions{ctx: context.Background(), homePath: api.homePath,
		configPath: filepath.Join(api.homePath, "config.json"), agentLoop: api.agentLoop,
		runningServices: &services{restAPIRef: api}}
	rc.wireSystemTools()
	mia, ok := api.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok, "the loop registered the config's agent")
	permTool, ok := mia.Tools.Get("set_agent_permissions")
	require.True(t, ok, "gateway wiring registered set_agent_permissions for the agent")

	store := agentstore.New(api.homePath)
	before, err := store.ReadState("mia")
	require.NoError(t, err, "setup: read the agent's revision")
	// The turn context the way a chat builds it: the person rides along as
	// the session owner (pkg/agent stamps tools.WithSessionOwner before the
	// tools run).
	ctx := tools.WithSessionOwner(context.Background(), "dana")
	res := permTool.Execute(ctx, map[string]any{
		"id":                   "mia",
		"revision":             before.Revision,
		"skill_policy_changes": map[string]any{"set": map[string]any{"plan": "deny"}},
	})
	require.False(t, res.IsError, "the Deny stores: %s", res.ForLLM)

	entries := allowanceEndedEntriesForDir(t, chatActorDir(api))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "dana", payload["actor"],
		"the entry names the person who made the change, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"], "C-26 Audit: the reason is permission_changed")
}

func TestAllowanceEnded_ScreenChangeKeepsNamingTheSignedInPrincipal(t *testing.T) {
	api := newPermissionChangeAPI(t)
	installPlanSkillFixture(t, api.homePath)
	grantPlanSkill(t, api, "mia")
	seedRunningAllowance(t, api, "mia", "plan")

	// The screen writer: PATCH /security/permissions, authenticated as the
	// harness's env-token principal (the user the bearer middleware injects
	// for this fixture). This row is a control: today's actor is kept.
	w := patchPermissionSettings(t, api, `{"skill_policies":{"plan":"deny"}}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	entries := allowanceEndedEntriesForDir(t, chatActorDir(api))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "_env_token", payload["actor"],
		"the screen path keeps naming the signed-in principal of the request, not %v", payload["actor"])
}

func TestAllowanceEnded_ChatSameValueSaveEndsNothing(t *testing.T) {
	api := newPermissionChangeAPI(t)
	installPlanSkillFixture(t, api.homePath)
	grantPlanSkill(t, api, "mia")
	seedRunningAllowance(t, api, "mia", "plan")

	deps := sysDepsFor(t, api)
	// First save stores Ask explicitly (no stored value -> Ask is a change)
	// and ends the allowance with one entry, whichever actor names it.
	res := sysSetAgentPermissionsAsPerson(t, deps, "mia",
		map[string]any{"set": map[string]any{"plan": "ask"}}, "dana")
	require.False(t, res.IsError, "setup: the Ask stores: %s", res.ForLLM)
	first := allowanceEndedEntriesForDir(t, chatActorDir(api))
	require.Len(t, first, 1, "setup: the change ended the one allowance")

	// The same value again is not a change: nothing ends, nothing is audited.
	res = sysSetAgentPermissionsAsPerson(t, deps, "mia",
		map[string]any{"set": map[string]any{"plan": "ask"}}, "dana")
	require.False(t, res.IsError, "the same-value save stores: %s", res.ForLLM)
	require.Len(t, allowanceEndedEntriesForDir(t, chatActorDir(api)), 1,
		"a same-value save ends nothing and writes no further entry")
}

// allowanceEndedEntriesForDir reads the approval.allowance_ended entries a
// real audit logger wrote under dir, in file order.
func allowanceEndedEntriesForDir(t *testing.T, dir string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range readAllAuditEntries(t, dir) {
		if e["event"] == "approval.allowance_ended" {
			out = append(out, e)
		}
	}
	return out
}
