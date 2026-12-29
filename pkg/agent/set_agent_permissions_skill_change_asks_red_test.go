//go:build goolm && stdjson

package agent

// S-134 (#817 item 1, a rider of #1963) as changed by #2305 §1: a skill change
// made through set_agent_permissions is saved without a card under Auto-approve
// on; with Auto-approve off it still asks a person.
//
// The Auto-on rows follow #2305 FR-001 (set_agent_permissions runs under Auto,
// so the skill change is stored with no card). The Auto-off rows keep S-134's
// original Given/When/Then as the control:
//
//	Given global plan at Ask, Mia with no override, and the session's Auto-approve off
//	When Omnipus calls set_agent_permissions for Mia with skill_policy_changes: {set: {plan: allow}}
//	Then an approval card for a person is raised before anything is stored
//	And until the person approves, Mia's record has no plan override
//
// The Chief Architect's riders ruling makes this a test only, with no new rule.
// #2305 §1 puts set_agent_permissions on the runs class, so the Auto-on rows
// prove no card and a stored change; the Auto-off rows prove the card and the
// refusal path.
//
// How it drives the product. One real native turn: Omnipus (the caller) loads and calls the
// real set_agent_permissions tool through the real loop (same wiring as the T8 permission
// loop test). Only the scripted model replies and the person's answer are process-edge
// fixtures. Four rows: Auto-approve on or off, and the person refuses or approves.
//   - The refuse rows carry the claim: "until the person approves, Mia's record has no plan
//     override". Mia's stored record is compared byte for byte before and after, and is read
//     again at the moment the card is raised, which is what "raised before anything is stored" means.
//   - The approve rows are the instrument. The same call stores the override once approved, so
//     a refuse row cannot pass only because the call was invalid for another reason.
//
// Limit (a spec reading, not a product claim). The Given is "the session's Auto-approve on".
// The test turns it on through the global switch (sandbox.auto_approve) with no per-chat
// modifier, and checks the result for the card's own session through AgentLoop.SessionAutoApprove.
// The per-chat toggle is not driven: ProcessDirectAs gives a test no way to name the session
// before the turn. Both routes resolve through ResolveAutoApprove.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"
)

const (
	s134Actor  = "omnipus"
	s134Target = "mia"
	s134Skill  = "plan"
)

// s134Card is one approval card the person saw, with what was stored the moment it was raised.
type s134Card struct {
	req       PolicyApprovalReq
	autoOn    bool           // AgentLoop.SessionAutoApprove for the card's own session
	overrides map[string]any // Mia's stored per-agent skill overrides at that moment
	record    string         // Mia's stored record at that moment
	readErr   error          // any error reading the two above
}

// s134Run is one turn of the scenario.
type s134Run struct {
	home          string
	reply         string
	cards         []s134Card
	before, after string // Mia's stored record around the turn
}

func readS134Record(home string) (string, error) {
	raw, err := os.ReadFile(agentrecord.Path(home, s134Target))
	return string(raw), err
}

// runS134Turn builds the Given, runs the one scripted turn and returns what happened.
func runS134Turn(t *testing.T, autoApprove, approve bool) s134Run {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.Defaults.MaxTokens = 4096
	cfg.Agents.Defaults.MaxToolIterations = 10
	cfg.Agents.List = nil
	require.True(t, coreagent.SeedConfig(cfg), "instrument: the core roster was seeded")
	var mia config.AgentConfig
	for i := range cfg.Agents.List {
		cfg.Agents.List[i].Home = filepath.Join(home, "agents", cfg.Agents.List[i].ID)
		if cfg.Agents.List[i].ID == s134Target {
			mia = cfg.Agents.List[i]
		}
	}
	require.Equal(t, s134Target, mia.ID, "instrument: the seeded roster holds Mia")

	// Given: global plan at Ask, the Auto-approve switch as the row says, Mia stored with no override.
	cfg.Sandbox.SkillPolicies = map[string]string{s134Skill: string(config.ToolPolicyAsk)}
	cfg.Sandbox.AutoApprove = autoApprove
	store := agentstore.New(home)
	_, err := store.CreateState(s134Target, &mia, "mia soul")
	require.NoError(t, err)
	state, err := store.ReadState(s134Target)
	require.NoError(t, err)
	require.Empty(t, agentrecord.Policies(t, home, s134Target, agentrecord.Skills), "Given: Mia has no skill override")
	before, err := readS134Record(home)
	require.NoError(t, err)

	args, err := json.Marshal(map[string]any{
		"id": s134Target, "revision": state.Revision,
		"skill_policy_changes": map[string]any{"set": map[string]any{s134Skill: "allow"}},
	})
	require.NoError(t, err)
	prov := testutil.NewScenario().
		WithToolCall("ToolSearch", `{"names":["set_agent_permissions"]}`).
		WithToolCall("set_agent_permissions", string(args)).
		WithText("skill change checked")
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), prov)
	t.Cleanup(al.Close)
	t8WireRealAgentTools(t, al, home)

	// The person. Each request is recorded with what is stored at that moment; assertions run
	// later on the test goroutine, never inside the loop's.
	var mu sync.Mutex
	var cards []s134Card
	person := &autoRecordingApprover{approve: approve}
	person.onRequest = func(req PolicyApprovalReq) {
		card := s134Card{req: req, autoOn: al.SessionAutoApprove(req.SessionID)}
		var overridesErr, recordErr error
		card.overrides, overridesErr = agentrecord.ReadPolicies(home, s134Target, agentrecord.Skills)
		card.record, recordErr = readS134Record(home)
		if overridesErr != nil {
			card.readErr = overridesErr
		} else {
			card.readErr = recordErr
		}
		mu.Lock()
		cards = append(cards, card)
		mu.Unlock()
	}
	al.SetToolApprover(person)

	reply, err := al.ProcessDirectAs(context.Background(), s134Actor, "let Mia use the plan skill", "s134-turn")
	require.NoError(t, err)
	after, err := readS134Record(home)
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	return s134Run{home: home, reply: reply, cards: append([]s134Card(nil), cards...), before: before, after: after}
}

func TestSetAgentPermissions_SkillChangeAsksAPerson(t *testing.T) {
	for _, tc := range []struct {
		name        string
		autoApprove bool
		approve     bool
	}{
		{"Auto-approve on, a refusal at the answer seam must not be used", true, false},
		{"Auto-approve on, an approval at the answer seam must not be used", true, true},
		{"Auto-approve off (control), the person refuses", false, false},
		{"Auto-approve off (control), the person approves", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runS134Turn(t, tc.autoApprove, tc.approve)
			assert.Equal(t, "skill change checked", run.reply, "the scripted turn ran to its last reply")

			// Then: until the person approves, Mia's record has no plan override. Once approved, it has.
			stored := agentrecord.Policies(t, run.home, s134Target, agentrecord.Skills)
			if tc.autoApprove {
				require.Empty(t, run.cards, "#2305 FR-001: no card when Auto is on")
				require.Equal(t, map[string]any{s134Skill: "allow"}, stored, "the skill change is actually saved")
				return
			}
			if tc.approve {
				assert.Equal(t, map[string]any{s134Skill: "allow"}, stored,
					"instrument: the same call stores the override once the person approves")
			} else {
				assert.Empty(t, stored, "Then: until the person approves, Mia has no plan override")
				assert.Equal(t, run.before, run.after, "Then: nothing was stored, Mia's record is unchanged")
			}

			// Then: an approval card for a person is raised, exactly one, for this call.
			require.Len(t, run.cards, 1, "Then: one approval card for a person is raised (Auto-approve on: %v)", tc.autoApprove)
			card := run.cards[0]
			assert.Equal(t, "set_agent_permissions", card.req.ToolName)
			assert.Equal(t, s134Actor, card.req.AgentID, "the card is Omnipus's call")
			assert.Equal(t, s134Target, card.req.Args["id"], "the card names the agent being changed")
			assert.Equal(t, map[string]any{"set": map[string]any{s134Skill: "allow"}}, card.req.Args["skill_policy_changes"],
				"the card carries the skill change the person is asked to approve")
			assert.Equal(t, tc.autoApprove, card.autoOn,
				"Given: Auto-approve is %v for the session the card was raised in", tc.autoApprove)

			// Then: the card is raised before anything is stored.
			require.NoError(t, card.readErr, "instrument: Mia's record was readable when the card was raised")
			assert.Empty(t, card.overrides, "the card came before any write: Mia had no plan override yet")
			assert.Equal(t, run.before, card.record, "the card came before any write: Mia's record was untouched")
		})
	}
}
