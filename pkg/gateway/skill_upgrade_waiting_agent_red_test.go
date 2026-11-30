//go:build goolm && stdjson

package gateway

// C-19 "A file that cannot be written" and Dataset D13 row 9 (final spec rev 13b,
// "each file converts itself, and nothing marks the upgrade"): an agent whose
// record cannot be converted keeps the limits it had, at turn time.
//
// The spec text this file pins, each quotation word for word with the markup
// marks of the spec removed (spec copy lines 470, 475 and 2984):
//
//	"Omnipus logs an Error naming the file at each start and tries again at the
//	next start; the stored bytes stay old."
//	"Meanwhile every reader uses the converted view, the output of the same
//	conversion function computed from the stored bytes, and never the raw old
//	maps (NM-04)"
//	"the agent-store read overlay (pkg/agentstore/read_overlay.go) gives a record
//	that still holds a per-agent Skill value its converted view. So the screen,
//	the API and the turns show and apply the same values."
//	Step A: "when the value is ask or deny and the inventory of its mounts is
//	complete, it is added as the agent's override for each skill granted to it
//	and each project skill of its mounts, unless that skill already holds a
//	value, and the Skill entry is removed"
//	D13 row 9: "Jim's old record holds Skill: deny (granted deep-research) and
//	cannot be written; other files old", then "Jim's record byte-identical to
//	before; every other file new", then "Jim's deep-research Deny (converted
//	view; the agent tab shows the override); everything else S-110 end state",
//	then "Error naming Jim's file at each start".
//
// Why a gateway test: the converted view is read by the roster loader the
// gateway boots with and by the turn-time resolvers (the skill menu, the Skill
// decision, the approval card). Only a real Skill call by the agent shows that
// the screen's value and the turn's value are the same value.
//
// What is real: the old-shape files (literal old values, written below), the
// real step A (skillperm.ConvertAgentRecords) with the write seam
// (fileutil.SetWriteFaultForTest) as the only fault, the real config loader and
// roster loader the gateway boot uses (config.LoadConfig,
// populateAgentsListFromEntityStoreStrict), the real agent loop, the real skill
// menu, the real Skill decision and the real approval registry. Only the model
// is scripted (nativeConsentScript).
//
// Fixture stand-ins: test-agent stands in for the spec's Jim; notes-helper (the
// native-harness skill) stands in for deep-research. The old values are literal
// inputs: the old global Skill value is allow and trust is the legacy allow_all,
// so the only way the agent can be asked or refused is its own old per-agent
// value. Where a row's expected outcome is a card, the card must be the skill's
// own (C-9/C-24: it carries the skill facts and the open permission check): a
// card that comes from the generic tool gate is the old per-agent Skill entry
// still being read, not the converted view.
//
// Rows (old per-agent Skill value; whether the agent's record write fails):
//
//	ask  / written   control: the record was converted; the agent asks, listed in menu
//	ask  / failed    the record cannot be written: must ask exactly the same way
//	deny / written   control: the record was converted; refused, absent from the menu
//	deny / failed    the record cannot be written: must be refused and absent from the menu
//
// Expected values come from the spec and from the literal inputs, never from the
// run: ask -> the Skill call raises the skill card and nothing loads before an
// answer; deny -> no card, the instructions never reach the model, and the
// skill is not listed in the menu (C-15: "For skills, a Deny removes the skill
// from the menu, from search and from the loadable folders (C-11) from the next
// turn."); an Ask skill is listed (D9 row 2 pattern). In the failed rows the
// record bytes are identical before and after the conversion and after the boot
// (the stored bytes stay old), and the conversion reports an error that names
// the agent.
//
// Mutation probes (deferred to CHECK, not run here): read the record's raw old
// Skill entry at turn time; apply the converted view to a record that was
// written; let a record that cannot be written ask when its old value says deny.
//
// Not covered, on purpose: a record deferred for an incomplete skill list (D13
// rows 14-16, the upgrade tests); project skills (this file uses an installed
// skill only).

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	waitingAgentID      = "test-agent"
	waitingSkillKey     = "notes-helper"
	waitingMenuText     = "Native consent fixture." // the description line of nativeSkillR1
	waitingInstructions = "F18-NOTES-R1-INSTRUCTIONS-9Z"
	// waitingWriteFault is the cause the write seam injects. It does not name the
	// agent, so an error that names the agent got the name from the conversion,
	// not from the fault.
	waitingWriteFault = "read-only file system"
)

func waitingReadJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read %s", path)
	var object map[string]any
	require.NoError(t, json.Unmarshal(raw, &object), "parse %s", path)
	return object
}

func waitingChild(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	child, ok := parent[key].(map[string]any)
	require.True(t, ok, "%s must be an object, got %#v", key, parent[key])
	return child
}

// storedGlobalSkillPolicy reads the global per-skill value stored in config.json
// at sandbox.skill_policies[key], and whether the key is stored at all.
func storedGlobalSkillPolicy(t *testing.T, configPath, key string) (string, bool) {
	t.Helper()
	sandbox := waitingChild(t, waitingReadJSON(t, configPath), "sandbox")
	policies, _ := sandbox["skill_policies"].(map[string]any)
	value, ok := policies[key].(string)
	return value, ok
}

// seedOldShapeHome writes the home of an install that predates the redesign:
// the old global Skill value allow, the legacy trust word allow_all, no
// skill_policies map, one installed skill and one custom agent whose own old
// Skill value is oldAgentSkill. The old values are literal inputs; the
// assertions at the end read them back so the fixture cannot drift.
func seedOldShapeHome(t *testing.T, oldAgentSkill string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")

	root := filepath.Join(home, "skills", waitingSkillKey)
	require.NoError(t, os.MkdirAll(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "SKILL.md"), []byte(nativeSkillR1), 0o600))

	// Skill is a locked Full tool (C-6): the turn offers it whatever the stored
	// tool levels say, so this fixture stores none of its own.
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "native-consent-script"}
	cfg.Agents.Defaults.MaxToolIterations = 3
	cfg.Agents.List = nil
	cfg.Sandbox.AutoApprove, cfg.Sandbox.GodMode = false, false
	cfg.Sandbox.AuditLog = true
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	var literal map[string]any
	require.NoError(t, json.Unmarshal(raw, &literal))
	sandbox := waitingChild(t, literal, "sandbox")
	waitingChild(t, sandbox, "tool_policies")["Skill"] = "allow" // the old global Skill value
	sandbox["skill_trust"] = "allow_all"                         // the legacy trust word (C-3)
	for _, newShape := range []string{"skill_policies", "skill_visibility"} {
		delete(sandbox, newShape) // keys that an old install does not have
	}
	raw, err = json.Marshal(literal)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), raw, 0o600))

	record := config.AgentConfig{
		ID: waitingAgentID, Name: waitingAgentID, Type: config.AgentTypeCustom,
		Skills: []string{waitingSkillKey}, Tools: coreagent.NewCustomAgentToolsCfg(),
	}
	record.Tools.Builtin.Policies["Skill"] = config.ToolPolicy(oldAgentSkill)
	require.NoError(t, agentstore.New(home).Create(waitingAgentID, &record))

	// Instrument: the old values are on disk exactly as the row states them.
	oldConfig := waitingReadJSON(t, filepath.Join(home, "config.json"))
	oldSandbox := waitingChild(t, oldConfig, "sandbox")
	require.Equal(t, "allow", waitingChild(t, oldSandbox, "tool_policies")["Skill"], "fixture: old global Skill value")
	require.Equal(t, "allow_all", oldSandbox["skill_trust"], "fixture: legacy trust word")
	require.NotContains(t, oldSandbox, "skill_policies", "fixture: an old install has no per-skill map")
	oldRecord := waitingReadJSON(t, waitingAgentRecordFile(home))
	oldPolicies := waitingChild(t, waitingChild(t, waitingChild(t, oldRecord, "tools"), "builtin"), "policies")
	require.Equal(t, oldAgentSkill, oldPolicies["Skill"], "fixture: the agent's old Skill value")
	return home
}

func waitingAgentRecordFile(home string) string {
	return filepath.Join(home, "entities", "agents", waitingAgentID+".json")
}

// convertWaitingAgentRecord runs the real step A (C-19) over home. When failWrite
// is set, the write seam fails every write of the agent's record with
// waitingWriteFault and stays armed until the test ends, as a folder without
// write permission would for the whole start; writes of other files go through.
// It returns the conversion's result and error, and how many times the seam
// failed a write of the record.
func convertWaitingAgentRecord(t *testing.T, home string, failWrite bool) (converted []string, failed *atomic.Int32, err error) {
	t.Helper()
	convert := upgradefix.ConvertAgentRecords(t)
	failed = &atomic.Int32{}
	if failWrite {
		restore := upgradefix.SetWriteFault(t)(func(path string, _ []byte) error {
			if filepath.Base(path) != waitingAgentID+".json" {
				return nil
			}
			failed.Add(1)
			return errors.New(waitingWriteFault)
		})
		t.Cleanup(restore)
	}
	converted, err = convert(home, agentstore.New(home))
	return converted, failed, err
}

// bootAfterUpgrade does what the gateway does after step A: load the config with
// the production loader (which converts config.json itself, C-19 step B), load
// the roster from the agent records with the production roster loader, build the
// real loop with the scripted model and bind the agent's grants.
func bootAfterUpgrade(t *testing.T, home string) *nativeSkillHarness {
	t.Helper()
	cfg, err := config.LoadConfig(filepath.Join(home, "config.json"))
	require.NoError(t, err, "fixture: the production loader reads and converts the config")
	require.NoError(t, populateAgentsListFromEntityStoreStrict(cfg, home), "fixture: the production roster loader")
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	script := &nativeConsentScript{tool: "Skill", args: map[string]any{"name": waitingSkillKey}}
	al := mustAgentLoop(t, cfg, msgBus, script)
	for _, record := range cfg.Agents.List {
		inst, ok := al.GetRegistry().GetAgent(record.ID)
		require.True(t, ok, "fixture: %s is registered", record.ID)
		inst.ContextBuilder.WithSkillAllowlist(record.Skills).WithSkillBindings(record.SkillGrants)
	}
	reg := newApprovalRegistryV2(64, 30*time.Second)
	handler := newWSHandler(msgBus, al, "")
	handler.approvalRegV2 = reg
	al.SetToolApprover(newPolicyApproverAdapter(reg, handler))
	t.Cleanup(handler.Wait)
	return &nativeSkillHarness{
		timedCardHarness: &timedCardHarness{api: &restAPI{agentLoop: al, homePath: home, approvalReg: reg, auditor: al.AuditLogger()}, reg: reg, handler: handler},
		script:           script,
	}
}

// waitingCall runs one real Skill call by the agent and reports what happened:
// the card it raised (nil when it raised none, in which case the call ran to
// its end and results holds every tool result the model then saw).
func waitingCall(t *testing.T, h *nativeSkillHarness) (entry *approvalEntry, results []string, run nativeSkillRun) {
	t.Helper()
	run = h.begin(t)
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if rows := h.reg.pendingApprovals(); len(rows) > 0 {
			require.Len(t, rows, 1, "one waiting call raises one card")
			return rows[0], nil, run
		}
		select {
		case err := <-run.done:
			require.NoError(t, err, "fixture: a real turn error is not a policy decision")
			for _, request := range h.script.captured(run.prompt) {
				for _, message := range request {
					if message.Role == "tool" {
						results = append(results, message.Content)
					}
				}
			}
			return nil, results, run
		case <-timer.C:
			t.Fatal("fixture UNVERIFIED: the Skill call reached neither a card nor completion")
		case <-tick.C:
		}
	}
}

// everythingTheModelWasSent is the JSON of every request the scripted model
// received in this home, whatever the prompt.
func everythingTheModelWasSent(t *testing.T, h *nativeSkillHarness) string {
	t.Helper()
	h.script.mu.Lock()
	defer h.script.mu.Unlock()
	var all strings.Builder
	for _, requests := range h.script.requests {
		for _, request := range requests {
			raw, err := json.Marshal(request)
			require.NoError(t, err)
			all.Write(raw)
		}
	}
	return all.String()
}

func TestSkillUpgrade_UnwrittenAgentRecordKeepsItsLimitsAtTurnTime(t *testing.T) {
	rows := []struct {
		name      string
		old       string // the agent's old per-agent Skill value (literal input)
		failWrite bool   // the write of the agent's record fails
	}{
		{"ask, record written (control)", "ask", false},
		{"ask, record cannot be written: the converted view applies", "ask", true},
		{"deny, record written (control)", "deny", false},
		{"deny, record cannot be written: the converted view applies", "deny", true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			home := seedOldShapeHome(t, row.old)
			before, err := os.ReadFile(waitingAgentRecordFile(home))
			require.NoError(t, err)

			converted, failed, convertErr := convertWaitingAgentRecord(t, home, row.failWrite)
			after, err := os.ReadFile(waitingAgentRecordFile(home))
			require.NoError(t, err)
			if row.failWrite {
				require.Error(t, convertErr, "C-19: a record that cannot be written makes the conversion report an error")
				require.ErrorContains(t, convertErr, waitingAgentID, "D13 row 9: the Error names the agent's file")
				require.Positive(t, failed.Load(), "instrument: the write seam failed a write of the agent's record")
				require.Equal(t, string(before), string(after), "D13 row 9: the record is byte-identical to before")
			} else {
				require.NoError(t, convertErr, "fixture: an unfaulted conversion finishes")
				require.NotEmpty(t, converted, "fixture: the unfaulted conversion converted the record")
				require.Zero(t, failed.Load(), "instrument: no write of the record was failed in the control")
				written := waitingReadJSON(t, waitingAgentRecordFile(home))
				tools := waitingChild(t, written, "tools")
				assert.Equal(t, map[string]any{waitingSkillKey: row.old}, waitingChild(t, waitingChild(t, tools, "skills"), "policies"),
					"C-19 step A: the written record carries the old Skill value as the override of the granted skill")
				assert.NotContains(t, waitingChild(t, waitingChild(t, tools, "builtin"), "policies"), "Skill",
					"C-19 step A: the old per-agent Skill entry is removed")
			}

			h := bootAfterUpgrade(t, home)

			// Instrument: the config step (B) ran in both worlds, so the global
			// per-skill value is the old global Skill value and the only way the
			// agent is asked or refused is its own old per-agent value.
			global, stored := storedGlobalSkillPolicy(t, filepath.Join(home, "config.json"), waitingSkillKey)
			require.True(t, stored, "C-19 step B: the installed skill has a stored global value after the load")
			require.Equal(t, "allow", global, "C-19 step B: each skill's global value is the old global Skill value")
			if row.failWrite {
				afterBoot, readErr := os.ReadFile(waitingAgentRecordFile(home))
				require.NoError(t, readErr)
				require.Equal(t, string(before), string(afterBoot), "the stored bytes stay old through the start")
			}

			// The skill menu (C-11): an Ask skill is listed, a Deny skill is not.
			menu := d9ChatTurn(t, h, d9ChatSession(t, h), "C19-WAITING-MENU-TURN")
			listed := strings.Contains(menu, waitingMenuText)

			entry, results, run := waitingCall(t, h)

			switch row.old {
			case "ask":
				assert.True(t, listed, "C-11: an Ask skill is listed in the agent's menu with its description")
				if assert.NotNil(t, entry, "C-12: the old Ask raises a card; the call ran to its end instead with tool results %q", results) {
					snap := h.handler.pendingApprovalSnapshot(entry)
					if assert.NotNil(t, snap.Skill, "C-9/C-24: an Ask on a skill is the skill's card, with the skill facts") {
						assert.Equal(t, waitingSkillKey, snap.Skill.Key)
						assert.Contains(t, snap.Skill.OpenChecks, "permission", "C-12: the open check is the skill's permission")
						assert.NotContains(t, snap.Skill.OpenChecks, "trust", "trust is allow, so no trust check is open")
					}
					w := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"deny"}`)
					require.Equal(t, 200, w.Code, "%s", w.Body.String())
					h.finish(t, run, false)
				}
			case "deny":
				assert.False(t, listed, "C-11: a Deny removes the skill from the menu")
				assert.Nil(t, entry, "C-12: an old Deny refuses the load; it raises no card")
				if entry != nil {
					w := postToolApprovalRaw(t, h.api, entry.ApprovalID, `{"action":"deny"}`)
					require.Equal(t, 200, w.Code, "%s", w.Body.String())
					h.finish(t, run, false)
				}
			}
			assert.NotContains(t, strings.Join(results, "\n"), waitingInstructions,
				"the instructions are not the result of a call the old value does not allow")
			assert.NotContains(t, everythingTheModelWasSent(t, h), waitingInstructions,
				"C-11/FR-066: the instructions of a skill that is not allowed never reach the model")
		})
	}
}
