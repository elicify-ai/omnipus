// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// Skills & Tools redesign (#1963, epic #1519 page F), order 3.
// TestSkillPolicyUpgrade_FromSkillTool: the C-19 step A and step B
// translation of the old blanket `Skill` tool values into per-skill stored
// values, now driven through the two pure entries of the upgrade
// (ConvertConfigJSON for config.json, ConvertAgentRecordJSON for an agent
// record) on literal pre-release files.
//
// Oracles: skills-tools-redesign-spec.md S-16 Scenario Outline examples
// (rows 1 to 6, revision 13b), C-19 step B ("each installed and project
// skill's global value = the old global `Skill` value; none when absent, the
// self-heal then gives Ask") and step A ("an old `ask` or `deny` becomes the
// agent's override for each skill granted to it; an old `allow` is removed and
// not copied"), and Dataset D1 rows 15–16. Re-aimed from the planner functions
// PlanSkillGlobalPolicies and PlanAgentSkillOverrides (work list B-rows, "test
// author: re-aim or retire", TestSkillPolicyUpgrade_FromSkillTool): S-16 row 3
// is now "none" for Mia because the old Allow is not copied, and row 5
// (allow, ask) is new. Row 6 needs the self-heal (skillperm.HealSkillMaps),
// which this package cannot import; it is checked here only up to the point
// where the conversion writes no per-skill value, and end to end by test 69
// (pkg/config/upgrade_decides_from_data_red_test.go, S-16 rows 1–6).

import (
	"encoding/json"
	"strings"
	"testing"
)

// upgradePlanInput is one pre-upgrade state: the old blanket `Skill` values
// plus which skills exist and which the agent holds.
type upgradePlanInput struct {
	name string
	// oldGlobalSkillValue is the stored global tool policy of the `Skill`
	// tool before the upgrade ("" = no stored entry).
	oldGlobalSkillValue string
	// oldAgentSkillValue is Mia's stored per-agent `Skill` value ("" = none).
	oldAgentSkillValue string
	// installedSkills / grantedSkills name the skill keys in play.
	installedSkills []string
	grantedSkills   []string
	// wantGlobal: every installed skill's expected global value after step B
	// (nil = no per-skill global value is written; the self-heal gives Ask).
	wantGlobal map[string]string
	// wantAgentOverrides: Mia's expected tools.skills.policies after step A
	// (nil = no overrides written).
	wantAgentOverrides map[string]string
}

// preReleaseConfig is a literal config.json of the pre-release build. The
// manifest switch is present, as every pre-release file has it, so the file
// is old-shape whatever its Skill value is (a lone Skill: allow is not a
// trigger, C-19).
func preReleaseConfig(oldGlobal string) []byte {
	sandbox := ""
	if oldGlobal != "" {
		sandbox = `,"sandbox":{"tool_policies":{"Skill":"` + oldGlobal + `"}}`
	}
	return []byte(`{"version":1` + sandbox + `,"tools":{"manifest":{"compressed":true}}}`)
}

// preReleaseMia is a literal pre-release agent record for Mia.
func preReleaseMia(oldAgent string, granted []string) []byte {
	skills, _ := json.Marshal(granted)
	policies := `{}`
	if oldAgent != "" {
		policies = `{"Skill":"` + oldAgent + `"}`
	}
	return []byte(`{"id":"mia","name":"Mia","skills":` + string(skills) + `,"tools":{"builtin":{"policies":` + policies + `}}}`)
}

// skillPermissionsUpgradePlanOf converts the literal pre-release files through
// the two pure upgrade entries and returns what they store: every installed
// skill's global value and Mia's per-skill overrides. Expected maps and case
// names never enter them.
func skillPermissionsUpgradePlanOf(t *testing.T, oldGlobal, oldAgent string, installed, granted []string) (global, agentOverrides map[string]string) {
	t.Helper()
	out, _, err := ConvertConfigJSON(preReleaseConfig(oldGlobal), SkillInventory{Installed: installed, Complete: true})
	if err != nil {
		t.Fatalf("ConvertConfigJSON of the pre-release config.json failed: %v", err)
	}
	var cfgDoc struct {
		Sandbox struct {
			SkillPolicies map[string]string `json:"skill_policies"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(out, &cfgDoc); err != nil {
		t.Fatalf("the converted config.json is not valid JSON: %v\n%s", err, out)
	}
	rec, _, err := ConvertAgentRecordJSON(preReleaseMia(oldAgent, granted), nil, true)
	if err != nil {
		t.Fatalf("ConvertAgentRecordJSON of Mia's pre-release record failed: %v", err)
	}
	var recDoc struct {
		Tools struct {
			Skills struct {
				Policies map[string]string `json:"policies"`
			} `json:"skills"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rec, &recDoc); err != nil {
		t.Fatalf("the converted agent record is not valid JSON: %v\n%s", err, rec)
	}
	if strings.Contains(string(rec), `"Skill"`) {
		t.Fatalf("Mia's record still holds a per-agent Skill value after step A (C-19, C-21):\n%s", rec)
	}
	return cfgDoc.Sandbox.SkillPolicies, recDoc.Tools.Skills.Policies
}

// TestSkillPolicyUpgrade_FromSkillTool drives S-16's six examples plus
// Dataset D1 rows 15–16.
// Traces to: BDD S-16; spec C-19 steps A and B; Dataset D1 rows 15–16.
func TestSkillPolicyUpgrade_FromSkillTool(t *testing.T) {
	cases := []upgradePlanInput{
		{
			// S-16 example row 1 / D1#16 variant: allow, none
			name:                "S-16 r1 old global allow, agent none",
			oldGlobalSkillValue: "allow",
			oldAgentSkillValue:  "",
			installedSkills:     []string{"plan", "deep-research"},
			grantedSkills:       []string{"plan", "deep-research"},
			wantGlobal:          map[string]string{"plan": "allow", "deep-research": "allow"},
			wantAgentOverrides:  nil,
		},
		{
			// S-16 example row 2 / D1#16: allow, deny
			name:                "S-16 r2 old global allow, agent deny (granted skills)",
			oldGlobalSkillValue: "allow",
			oldAgentSkillValue:  "deny",
			installedSkills:     []string{"plan", "deep-research"},
			grantedSkills:       []string{"plan", "deep-research"},
			wantGlobal:          map[string]string{"plan": "allow", "deep-research": "allow"},
			wantAgentOverrides:  map[string]string{"plan": "deny", "deep-research": "deny"},
		},
		{
			// D1#15: Skill global ask, agent none -> every skill global ask
			name:                "D1#15 upgrade: Skill global ask, agent none",
			oldGlobalSkillValue: "ask",
			oldAgentSkillValue:  "",
			installedSkills:     []string{"plan"},
			grantedSkills:       []string{"plan"},
			wantGlobal:          map[string]string{"plan": "ask"},
			wantAgentOverrides:  nil,
		},
		{
			// S-16 example row 3 (revision 13b, founder rule 2026-11-28): ask,
			// allow. The old Allow is removed, not copied, so Mia has no
			// override and her effective value is Ask, as before.
			name:                "S-16 r3 old global ask, agent allow is not copied",
			oldGlobalSkillValue: "ask",
			oldAgentSkillValue:  "allow",
			installedSkills:     []string{"plan"},
			grantedSkills:       []string{"plan"},
			wantGlobal:          map[string]string{"plan": "ask"},
			wantAgentOverrides:  nil,
		},
		{
			// S-16 example row 4: deny, none
			name:                "S-16 r4 old global deny, agent none",
			oldGlobalSkillValue: "deny",
			oldAgentSkillValue:  "",
			installedSkills:     []string{"plan"},
			grantedSkills:       []string{"plan"},
			wantGlobal:          map[string]string{"plan": "deny"},
			wantAgentOverrides:  nil,
		},
		{
			// S-16 example row 5 (new in revision 13b): allow, ask. Mia's Ask
			// is kept as her override; the global stays allow.
			name:                "S-16 r5 old global allow, agent ask",
			oldGlobalSkillValue: "allow",
			oldAgentSkillValue:  "ask",
			installedSkills:     []string{"plan"},
			grantedSkills:       []string{"plan"},
			wantGlobal:          map[string]string{"plan": "allow"},
			wantAgentOverrides:  map[string]string{"plan": "ask"},
		},
		{
			// S-16 example row 6, the part of it that belongs to the
			// conversion: with no global Skill value no per-skill global
			// value is written (the self-heal gives Ask, test 69), and Mia's
			// old Allow is not copied.
			name:                "S-16 r6 no old global, agent allow writes nothing",
			oldGlobalSkillValue: "",
			oldAgentSkillValue:  "allow",
			installedSkills:     []string{"plan"},
			grantedSkills:       []string{"plan"},
			wantGlobal:          nil,
			wantAgentOverrides:  nil,
		},
		{
			// C-19 step A: only granted skills get the agent's old value;
			// a granted-after-the-upgrade skill follows the global value.
			name:                "C-19 step A ungranted installed skill gets no agent override",
			oldGlobalSkillValue: "deny",
			oldAgentSkillValue:  "deny",
			installedSkills:     []string{"plan", "verify"},
			grantedSkills:       []string{"plan"},
			wantGlobal:          map[string]string{"plan": "deny", "verify": "deny"},
			wantAgentOverrides:  map[string]string{"plan": "deny"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotGlobal, gotAgent := skillPermissionsUpgradePlanOf(t, tc.oldGlobalSkillValue, tc.oldAgentSkillValue, tc.installedSkills, tc.grantedSkills)
			assertStringMap(t, "global skill_policies plan", gotGlobal, tc.wantGlobal)
			assertStringMap(t, "agent skills.policies plan", gotAgent, tc.wantAgentOverrides)
		})
	}
}
