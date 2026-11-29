//go:build goolm && stdjson

package gateway

// Test 70, slice B2 (Skills & Tools #1963, spec rev 13b plus 072f09d2a; Dataset
// D13 rows 14, 15, 16, 19, 20, 21, the "Outcome" sentences of their `<effective>`
// column): the outcome of a REAL turn, beside the stored bytes and the two screens.
//
// Only the model is scripted (nativeConsentScript: one Skill call per literal
// prompt). The start (nsBootWith: logging and data model, step A, the config load,
// the roster, the agent loop), the loaded config, the agent's session and
// lifecycle record, the policy approver adapter and the approval registry are
// real. An outcome is read the way a person or the model would meet it:
//
//	a card whose open checks include "permission"   -> Ask
//	a card whose open checks do not include it      -> permission Allow (trust may still ask)
//	no card, the skill's instructions reached the model -> Allow
//	no card, they never reached the model            -> Deny (refused)
//
// A call that raises a card is declined, so the turn ends and the card is the
// only thing the row reads. Nothing here computes an expected product value: the
// wants are written in the scenarios from the spec's Outcome sentences.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uwWant is the outcome of one Skill call, in the words of the spec.
type uwWant string

const (
	uwWantRefused uwWant = "refused (Deny): no card, the instructions never reach the model, and the call came back with the policy refusal (permission_denied)"
	uwWantAsk     uwWant = "Ask: a card whose open checks include permission"
	uwWantAllowed uwWant = "permission Allow: the instructions load, or a card that does not ask for permission"
	uwWantOther   uwWant = "a card that is not a skill card"
	uwWantLost    uwWant = "no card, no instructions and no policy refusal (the call failed some other way)"
)

// uwTurnWant is one real call: which agent calls which skill, and the outcome the
// spec gives.
type uwTurnWant struct {
	agent string
	key   string
	want  uwWant
}

// uwSeen is what one real call came to.
type uwSeen struct {
	card       bool
	skillCard  bool
	openChecks []string
	loaded     bool     // the skill's instructions reached a model request
	denied     bool     // a tool result the model saw is the policy refusal (permission_denied)
	results    []string // every tool result the model saw
}

// kind names the outcome. A refusal counts only when the call came back with the
// policy refusal: a call that failed some other way (a skill that is not found, a
// tool that is not offered) is never read as "Deny", or a refusal by accident
// would pass for the spec's Deny.
func (s uwSeen) kind() uwWant {
	switch {
	case s.card && !s.skillCard:
		return uwWantOther
	case s.card:
		for _, check := range s.openChecks {
			if check == "permission" {
				return uwWantAsk
			}
		}
		return uwWantAllowed
	case s.loaded:
		return uwWantAllowed
	case s.denied:
		return uwWantRefused
	default:
		return uwWantLost
	}
}

func (s uwSeen) describe() string {
	results := make([]string, 0, len(s.results))
	for _, result := range s.results {
		if len(result) > 160 {
			result = result[:160] + "..."
		}
		results = append(results, result)
	}
	return fmt.Sprintf("card=%v skill card=%v open checks=%v instructions loaded=%v policy refusal=%v tool results=%q", s.card, s.skillCard, s.openChecks, s.loaded, s.denied, results)
}

// uwBootTurns is uwBoot with the model scripted and the approval path wired as
// the gateway wires it (registry, handler, policy approver adapter), so a Skill
// call that asks raises a real card.
func uwBootTurns(t *testing.T, home string) *uwStart {
	t.Helper()
	seen := len(upgradefix.ReadLogFile(t, uwLogFile(home)))
	script := &nativeConsentScript{tool: "Skill", args: map[string]any{}}
	// A turn is refused for an agent that is a member of no workspace ("agent is not
	// a member of any workspace; turn refused"), and the dataset makes only Mia a
	// member (W1's core team). Jim gets a workspace of his own with no mount, so his
	// record needs no skill list and nothing about W1 changes. Fixture completion.
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w2", Name: "W2", Status: "active", CoreTeam: []string{"jim"},
		CreatedAt: "2026-11-22T00:00:00Z", UpdatedAt: "2026-11-22T00:00:00Z",
	}), "fixture: a workspace for Jim's turns")
	ns := nsBootWith(t, home, script)
	al := ns.rc.agentLoop
	// The same binding the other native harnesses do after building a loop: each
	// agent's skill allowlist and generation grants come from its record.
	for _, record := range ns.rc.cfg.Agents.List {
		inst, ok := al.GetRegistry().GetAgent(record.ID)
		require.True(t, ok, "fixture: %s is registered in the booted loop", record.ID)
		inst.ContextBuilder.WithSkillAllowlist(record.Skills).WithSkillBindings(record.SkillGrants)
	}
	// The gateway installs the durable session stores in a later boot stage than the
	// one nsBootWith runs (gateway_boot.go); the test loop helper does the same call.
	al.SetSessionMessagingStores(
		session.NewMessageInboxStore(filepath.Join(home, "session_messages")),
		session.NewLifecycleStore(filepath.Join(home, "session_lifecycle")))
	reg := newApprovalRegistryV2(64, 30*time.Second)
	handler := newWSHandler(ns.rc.msgBus, al, "")
	handler.approvalRegV2 = reg
	al.SetToolApprover(newPolicyApproverAdapter(reg, handler))
	ns.api.approvalReg = reg
	ns.api.auditor = al.AuditLogger()
	st := &uwStart{nsStart: ns, home: home, seen: seen}
	st.turns = &nativeSkillHarness{timedCardHarness: &timedCardHarness{api: ns.api, reg: reg, handler: handler}, script: script}
	stop := ns.stop
	ns.stop = func() { handler.Wait(); stop() }
	return st
}

// skillCall runs one real turn in which the agent calls the Skill tool for the
// skill and reports what the call came to.
func (s *uwStart) skillCall(t *testing.T, agentID, key string) uwSeen {
	t.Helper()
	h := s.turns
	require.NotNil(t, h, "fixture: this start has no scripted model (start it with uwBootTurns)")
	h.seq++
	prompt := fmt.Sprintf("F18-CALL-%d", h.seq)
	h.script.mu.Lock()
	h.script.args = map[string]any{"name": key}
	h.script.mu.Unlock()
	al := s.rc.agentLoop
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err, "fixture: a chat session of %s", agentID)
	require.NoError(t, al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: meta.ID, Generation: 1, State: session.LifecycleRunning,
		AgentID: agentID, OwnerScopeKind: session.OwnerScopeHuman,
		Origin: &session.Origin{Kind: session.OriginKindChat},
	}), "fixture: the lifecycle record of an ordinary human chat of %s", agentID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, callErr := al.ProcessDirectWithChannelAs(ctx, agentID, prompt, "agent:"+agentID+":session:"+meta.ID, "webchat", meta.ID)
		done <- callErr
	}()
	var seen uwSeen
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for finished := false; !finished; {
		if rows := h.reg.pendingApprovals(); len(rows) > 0 && !seen.card {
			require.Len(t, rows, 1, "fixture: one Skill call raises at most one card")
			seen.card = true
			snap := h.handler.pendingApprovalSnapshot(rows[0])
			if snap.Skill != nil {
				seen.skillCard = true
				seen.openChecks = snap.Skill.OpenChecks
			}
			w := postToolApprovalRaw(t, h.api, rows[0].ApprovalID, `{"action":"deny"}`)
			require.Equal(t, 200, w.Code, "fixture: declining the card: %s", w.Body.String())
		}
		select {
		case callErr := <-done:
			require.NoError(t, callErr, "fixture: a real turn error is not a policy decision (%s calls %s)", agentID, key)
			finished = true
		case <-deadline.C:
			t.Fatalf("fixture UNVERIFIED: the %s call of %s reached neither a card nor its end; %s", key, agentID, seen.describe())
		case <-tick.C:
		}
	}
	// A loaded skill is the Skill tool's own result block (<skill slug="..."> then
	// <instructions>): the booted data folder replaces the dataset's literal
	// instructions of the two shipped slugs (plan, deep-research) with the shipped
	// ones, so no fixture marker can stand for "loaded". The control proves the
	// instrument sees this block.
	h.script.mu.Lock()
	defer h.script.mu.Unlock()
	for _, request := range h.script.requests[prompt] {
		for _, message := range request {
			if message.Role != "tool" {
				continue
			}
			seen.results = append(seen.results, message.Content)
			// The refusal the Skill tool returns for a Deny: the Deny control proves this
			// marker is what a real Deny gives, so a call that failed some other way is
			// never read as the spec's Deny.
			if strings.Contains(message.Content, `"error":"permission_denied"`) {
				seen.denied = true
			}
			if strings.Contains(message.Content, "<skill slug=\""+key+"\"") && strings.Contains(message.Content, "<instructions>") {
				seen.loaded = true
			}
		}
	}
	return seen
}

// uwCheckTurns asserts the spec's outcome of each real call at one start. The
// assertions are assert, not require, so one run lists every difference.
func uwCheckTurns(t *testing.T, st *uwStart, wants []uwTurnWant, why string) {
	t.Helper()
	for _, want := range wants {
		seen := st.skillCall(t, want.agent, want.key)
		// Observation only: what each call came to, so a refusal is read as a refusal
		// of the policy (and not of something else) in the log of a green run too.
		t.Logf("%s: %s calls %s: observed %s", why, want.agent, want.key, seen.describe())
		assert.Equal(t, string(want.want), string(seen.kind()),
			"%s: <effective>, the outcome of a real %s call by %s; observed: %s", why, want.key, want.agent, seen.describe())
	}
}

// uwTurnControl is the instrument check of slice B2: a row's files with no cause,
// so the first start converts everything. The harness must see what the spec says
// the converted state gives (Ask for Mia's plan and Allow for Jim's deep-research
// on row 19's files; Deny for both on row 14's), otherwise a red in a row that has
// a cause could be the harness and not the product.
func uwTurnControl(t *testing.T, sc uwScenario) {
	h, _ := uwSeedDeferred(t, sc)
	st := uwBootTurns(t, h.Dir)
	defer st.stop()
	require.Empty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "fixture (instrument): with no cause the first start converts config.json")
	// Observed before the turns, never asserted here (the settings rows assert them):
	// what the files and the agent tab say, so a red turn can be classified.
	t.Logf("control observation: Mia's stored overrides after the first start: %v", uwStoredOverrides(h.JSON(t, upgradefix.MiaRel)))
	t.Logf("control observation: loaded config sandbox.auto_approve=%v god_mode=%v skill_trust=%q", st.rc.cfg.Sandbox.AutoApprove, st.rc.cfg.Sandbox.GodMode, st.rc.cfg.Sandbox.SkillTrust)
	for _, id := range []string{"mia", "jim"} {
		tab, ok := uwTab(t, st.api, id, sc.row)
		if !ok {
			continue
		}
		for _, key := range []string{"plan", "deep-research"} {
			if entry, found := tab[key]; found {
				t.Logf("control observation: %s's tab, %s: global=%q configured=%q effective=%q", id, key, uwField(entry, "global_policy"), uwField(entry, "configured_policy"), uwField(entry, "effective_policy"))
			}
		}
	}
	uwCheckTurns(t, st, sc.turns, sc.row+", start 1 (everything converted)")
}

// uwNoCause is the no-cause start of the two controls: every skill list is complete.
var uwNoCause = uwCause{name: "no cause (control)", miaDeferred: false, installedListed: true}

// uwRowTurnControlAllow is the control on row 19's files (old global Skill allow).
func uwRowTurnControlAllow(t *testing.T) {
	uwTurnControl(t, uwScenarioAllowMaster(t, "D13 row 19 control", uwNoCause))
}

// uwRowTurnControlDeny is the control on row 14's files (old global Skill deny).
func uwRowTurnControlDeny(t *testing.T) {
	uwTurnControl(t, uwScenarioDenyMaster("D13 row 14 control", uwNoCause))
}
