//go:build goolm && stdjson

package gateway

// Issue "Small faults around Skills & Tools" — the proof rows for who a
// tool-driven permission change names when the change ends a running
// allowance. The expected values are the documented rule (docs/security.md,
// "Who ended it"), not the code:
//
//   - a change through a run names the run's conversation's recorded owner,
//     even when the context also carries a signed-in user;
//   - without a recorded owner the entry names "system" — never the
//     signed-in user from the context.
//
// These two rows set the turn context DIRECTLY — a signed-in user and, in
// the first row, a recorded conversation owner — because no start through
// the app builds a context carrying both today: an app-started member run
// detaches its request and its conversation records no owner. The rows call
// the real set_agent_permissions tool — the instance the gateway's own
// composition-root wiring registered for the agent, with the real hook
// wiring to the loop's live reload and the real audit logger — so the whole
// tool path under test is the production one; only the context is
// hand-built. The target agent (not the calling agent — a change of an
// agent's own permissions is refused before any write) holds the running
// allowance the change ends, and the approval.allowance_ended entry is read
// back from the audit JSONL the real audit logger wrote.
//
// RED WITHOUT THE FIX: before the fix the change records the context's
// signed-in user ("ben") in both rows; after the fix it records the
// conversation's owner ("alice") and, with no recorded owner, "system".

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// toolAttrChangeCtx builds the turn context the rows call the tool with: the
// calling agent's identity (a change of the calling agent's own permissions
// is refused before any write), the signed-in user, and — when the row says
// so — the conversation's recorded owner.
func toolAttrChangeCtx(owner string) context.Context {
	ctx := context.Background()
	ctx = tools.WithAgentID(ctx, "mia")
	if owner != "" {
		ctx = tools.WithSessionOwner(ctx, owner)
	}
	ctx = context.WithValue(ctx, UserContextKey{}, &config.UserConfig{Username: "ben"})
	return ctx
}

// toolAttrExecute drives the real set_agent_permissions tool once: noah's
// plan skill to deny, the revision read from the store before the call. The
// change ends noah's one running allowance.
func toolAttrExecute(t *testing.T, f *wu6Fixture, ctx context.Context) {
	t.Helper()
	mia, ok := f.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "the loop registered the config's agent")
	permTool, ok := mia.Tools.Get("set_agent_permissions")
	require.True(t, ok, "gateway wiring registered set_agent_permissions for the calling agent")
	store := agentstore.New(f.f1277.home)
	before, err := store.ReadState("noah")
	require.NoError(t, err, "setup: read the target agent's revision")
	res := permTool.Execute(ctx, map[string]any{
		"id":                   "noah",
		"revision":             before.Revision,
		"skill_policy_changes": map[string]any{"set": map[string]any{"plan": "deny"}},
	})
	require.NotNil(t, res, "the tool answers")
	require.False(t, res.IsError, "the change applies: %s", res.ForLLM)
}

func TestAllowanceEnded_ToolChangeNamesTheConversationOwnerOverTheSignedInUser(t *testing.T) {
	f := planAttrFixture(t)
	planAttrSeedRunningAllowance(t, f)

	// The context carries BOTH the signed-in user (ben) and the recorded
	// conversation owner (alice). The entry names the conversation's owner.
	toolAttrExecute(t, f, toolAttrChangeCtx("alice"))

	entries := allowanceEndedEntriesFor(t, schedAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "alice", payload["actor"],
		"a tool change names the conversation's recorded owner, not the context's signed-in user, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}

func TestAllowanceEnded_ToolChangeWithoutARecordedOwnerNamesSystem(t *testing.T) {
	f := planAttrFixture(t)
	planAttrSeedRunningAllowance(t, f)

	// The context carries the signed-in user (ben) and NO recorded
	// conversation owner. The entry names system — never the signed-in user.
	toolAttrExecute(t, f, toolAttrChangeCtx(""))

	entries := allowanceEndedEntriesFor(t, schedAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "system", payload["actor"],
		"a tool change with no recorded owner names system, not the context's signed-in user, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}
