//go:build goolm && stdjson

package gateway

// Issue "Small faults around Skills & Tools" — the audit entry that names who
// ended an allowance by a permission change made from a chat of a connected
// channel. The expected values are the issue's sentences, not the code:
//
//   - a NEW conversation names the operator account;
//   - an EXISTING conversation keeps its recorded owner and names that owner;
//   - without a recorded owner the entry names "system" (the shape the entry
//     had before the fix — every row here is red with "system" on the release).
//
// The rows drive the real path from the entry point to the stored entry, with
// no hand-made context value: a channel message is published on the loop's own
// bus the way a channel adapter publishes it (bound instance id, sender, chat
// id, NO session id); the bound-connector intake admits it and creates or
// finds the pair's main conversation (a new one under the operator account —
// the first configured account); the turn runs with the conversation's
// recorded owner; the model calls set_agent_permissions against a second
// agent through the gateway's own composition-root wiring (the same wiring a
// chat turn gets; r17 §7.12.2 refuses an agent's own-permission change
// before any write, so a real turn can only drive the change against another
// agent — the target holds the running allowance the change ends); and the
// approval.allowance_ended entry is read back from the audit JSONL the real
// audit logger wrote under the fixture home. The test never mentions the
// expected actor anywhere before its assertion: the only thing that can carry
// a name into the entry is the product path under test.
//
// Real pieces, nothing mocked inside the behaviour: the real loop and its bus
// consumer, the real session store, the real bound-connector admission, the
// real sysagent set_agent_permissions tool as the program hands it to an
// agent, and a real audit logger whose file is read back. The provider scripts
// only the external model's response (the change the model makes), never a
// fake tool.

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

// chanAttrSeedWorkspace is the workspace the channel instance is bound to.
// The channel path never consults the install's default workspace — the
// binding names it — so this row uses the plain id; the scheduled rows'
// fixture seeds its own default-workspace twin under a name chosen to sort
// first (see schedAttrFixture there).
func chanAttrSeedWorkspace(t *testing.T, home string) {
	t.Helper()
	require.NoError(t, writeWorkspaceFile(home, storedWorkspace{
		ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"mia", "noah"},
		CreatedAt: "2020-01-01T00:00:00Z", UpdatedAt: "2020-01-01T00:00:00Z",
	}), "seed the workspace the channel instance is bound to")
}

// chanAttrFixture boots the real fixture loop and wires the pieces the
// production boot wires: the operator account, the bound channel instance,
// the change tool's ceiling entry, the gateway's own tool wiring and the
// loop's real address deps. The channel instance stays disabled exactly like
// every fixture channel: binding is a config fact, and an enabled instance
// would start a real platform adapter this test does not need.
func chanAttrFixture(t *testing.T) *wu6Fixture {
	t.Helper()
	f := newWU6Fixture(t)
	chanAttrSeedWorkspace(t, f.f1277.home)
	// The change's target: a second custom agent. r17 §7.12.2 refuses an
	// agent's own-permission change before any write, so a real turn can only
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
		// The install's operator account: the one configured account.
		cfg.Gateway.Users = []config.UserConfig{{Username: "dana"}}
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: "noah", Name: "Noah", Type: config.AgentTypeCustom})
		// Shipped default is ask; an unattended turn would be refused before
		// the change could store, so this fixture grants the tool.
		cfg.Sandbox.ToolPolicies["set_agent_permissions"] = "allow"
		// The channel instance key must be "<type>.<slug>" (the config loader
		// rejects any other shape: a key like "telegram-ops" fails the save
		// with `invalid instance key ... use "telegram".<slug>`), so the
		// instance id below is the loader's own form.
		cfg.Channels["telegram.ops"] = config.ChannelInstanceConfig{
			Type: "telegram", Enabled: false, WorkspaceID: "sales",
			Identity: &config.ChannelIdentity{Kind: "agent", ID: "mia"},
		}
		return cfgfile.Save(f.f1277.configPath, cfg)
	}), "the operator account and the bound channel instance store")
	// The gateway's own composition root, the same seam a real boot runs.
	rc := &runContextWithOptions{
		ctx: context.Background(), homePath: f.f1277.home, configPath: f.f1277.configPath,
		cfg: f.al.GetConfig(), credStore: f.store, agentLoop: f.al, runningServices: f.svc,
	}
	rc.wireSystemTools()
	// A stored-policy write reaches a running agent only through a registry
	// rebuild (pkg/agent/instance.go StoreToolPolicy's note: production
	// re-snapshots each instance via TriggerReload → NewAgentRegistry), and
	// the loop's in-memory MutateConfig above swaps the config pointer
	// without rebuilding. The turn runs on mia's instance, so the fixture
	// rebuilds it through the product's own fast path — otherwise mia would
	// still hold its boot-time snapshot, the change tool would resolve to its
	// shipped ask instead of the allow this fixture grants, and an unattended
	// turn would be refused.
	_, err := f.al.UpsertAgentFast(f.al.GetConfig(), "mia")
	require.NoError(t, err, "setup: mia's instance re-snapshots the granted policy")
	// The loop's real address deps — the gateway seam the bound-connector
	// intake reads for pair eligibility.
	handler := newWSHandler(f.bus, f.al, "")
	handler.home = f.f1277.home
	f.al.SetAddressDeps(gatewayAddressDeps{h: handler})
	mia, ok := f.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "the loop registered the config's agent")
	_, ok = mia.Tools.Get("set_agent_permissions")
	require.True(t, ok, "gateway wiring registered set_agent_permissions for the channel agent")
	return f
}

// chanAttrSeedRunningAllowance gives noah — the agent the turn's change
// targets — a running plan-skill allowance, so exactly one allowance ends
// when the turn denies noah's plan skill.
func chanAttrSeedRunningAllowance(t *testing.T, f *wu6Fixture) {
	t.Helper()
	installPlanSkillFixture(t, f.f1277.home)
	grantPlanSkill(t, f.api, "noah")
	seedRunningAllowance(t, f.api, "noah", "plan")
}

// chanAttrStart scripts the model's one change (set_agent_permissions: noah's
// plan to Deny, revision read from the store before the turn) and publishes
// the channel message the way a channel adapter does — bound instance, sender,
// chat id, and no session id, so the intake itself resolves the conversation.
func chanAttrStart(t *testing.T, f *wu6Fixture, callID string) (agent.EventSubscription, string) {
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
	// turn would be answered by the harness's stand-in provider and the
	// scripted change would never happen.
	require.NoError(t, wireWU6ScriptedProviderPool(f.al, f.provider),
		"setup: the scripted model rides the agent's pinned connection after the grant rebuilt the instance")
	mainID, err := session.MainSessionID("sales", "mia")
	require.NoError(t, err, "setup: resolve the pair's main conversation id")
	events := f.al.SubscribeEvents(256)
	t.Cleanup(func() { f.al.UnsubscribeEvents(events.ID) })
	require.NoError(t, f.bus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel: "telegram", InstanceID: "telegram.ops", ChatID: "anna-chat",
		Content: "Deny the plan skill for noah.",
		Sender: bus.SenderInfo{
			Platform: "telegram", PlatformID: "anna-1",
			CanonicalID: "telegram:anna-1", Username: "anna", DisplayName: "Anna",
		},
	}), "the channel message enters the loop's own inbound bus")
	return events, mainID
}

// chanAttrWaitTurnEnd waits for the real turn in the pair's main to finish.
func chanAttrWaitTurnEnd(t *testing.T, events agent.EventSubscription, mainID string) {
	t.Helper()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event, open := <-events.C:
			require.True(t, open, "instrument: the turn subscription stays open")
			if event.Kind == agent.EventKindTurnEnd {
				end, ok := event.Payload.(agent.TurnEndPayload)
				require.True(t, ok)
				if end.SessionID == mainID {
					require.Equal(t, agent.TurnEndStatusCompleted, end.Status,
						"the channel turn completed")
					return
				}
			}
		case <-deadline.C:
			t.Fatal("the channel turn never completed")
		}
	}
}

// chanAttrAuditDir is where the loop's own audit logger writes (initialized
// when cfg.Sandbox.AuditLog is on, the shipped default): <home>/system.
func chanAttrAuditDir(f *wu6Fixture) string {
	return filepath.Join(f.f1277.home, "system")
}

func TestAllowanceEnded_ChannelChangeNewConversationNamesTheOperator(t *testing.T) {
	f := chanAttrFixture(t)
	chanAttrSeedRunningAllowance(t, f)

	events, mainID := chanAttrStart(t, f, "chan-attr-new-conversation")
	chanAttrWaitTurnEnd(t, events, mainID)

	// The conversation was new: no person created it, so it is recorded under
	// the operator account (the first configured account). This is the state
	// the entry must name — asserted before the entry is read, so a fixture
	// mistake cannot masquerade as the behaviour under test.
	meta, err := f.al.GetSessionStore().GetMeta(mainID)
	require.NoError(t, err, "the conversation's record reads back")
	require.Equal(t, "dana", meta.Owner,
		"the conversation no person created is recorded under the operator account")

	entries := allowanceEndedEntriesFor(t, chanAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "dana", payload["actor"],
		"a NEW conversation names the operator account, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}

func TestAllowanceEnded_ChannelChangeExistingConversationKeepsItsOwner(t *testing.T) {
	f := chanAttrFixture(t)
	chanAttrSeedRunningAllowance(t, f)

	// The conversation already exists, recorded under the person who used it
	// first — recorded through the store's real owner-carrying creation, the
	// way any earlier conversation recorded its owner.
	existing, err := f.al.GetSessionStore().GetOrCreateMainSessionOwned("sales", "mia", "erin")
	require.NoError(t, err, "setup: the existing conversation")
	require.Equal(t, "erin", existing.Owner, "setup: the existing conversation's recorded owner")

	events, mainID := chanAttrStart(t, f, "chan-attr-existing-conversation")
	require.Equal(t, existing.ID, mainID, "setup: the channel chat lands in the existing conversation")
	chanAttrWaitTurnEnd(t, events, mainID)

	meta, err := f.al.GetSessionStore().GetMeta(mainID)
	require.NoError(t, err, "the conversation's record reads back")
	require.Equal(t, "erin", meta.Owner,
		"the existing conversation keeps its recorded owner under a later channel chat")

	entries := allowanceEndedEntriesFor(t, chanAttrAuditDir(f))
	require.Len(t, entries, 1, "exactly one entry for the one ended allowance")
	payload := allowanceEndedPayload(entries[0])
	require.Equal(t, "erin", payload["actor"],
		"an EXISTING conversation keeps its recorded owner and names that owner, not %v", payload["actor"])
	require.Equal(t, "permission_changed", payload["reason"],
		"the entry's reason is permission_changed")
}
