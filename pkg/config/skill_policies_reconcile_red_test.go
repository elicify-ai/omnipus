// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// RED tests — Skills & Tools redesign (#1963, epic #1519 page F), order 2.
// TestSkillPolicyReconcile_NewSkillAsk: the C-2 self-heal for the skill maps
// ("same pattern as ReconcileToolPolicyCeiling, additive, never overwriting").
//
// Oracle: skills-tools-redesign-spec.md C-2 self-heal paragraph and S-17 /
// ST-Q3 B / ST-Q10 A — a skill key with no stored global permission gets
// "ask", EXCEPT a built-in skill shipped by a newer Omnipus release which
// gets "allow" (its shipped default); a skill with no stored level gets
// "name_and_description"; an existing operator value is never overwritten;
// a second run adds nothing (idempotent); retired keys are not re-added.
//
// The production reconciler does not exist at this commit. Per the qa-lead
// RED rule the test fails LOUD with BLOCKED until it lands;
// reconcileSkillMapsOf is the test-local seam the fix wires to the
// production entry point.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/nativebinding"
)

// reconcileSkillInput is one self-heal scenario: the stored skill maps plus
// the installed skills the reconciler runs over.
type reconcileSkillInput struct {
	name string
	// stored maps (nil = absent from config)
	storedSkillPolicies   map[string]string // sandbox.skill_policies
	storedSkillVisibility map[string]string // sandbox.skill_visibility
	// installed skills seen at load; builtinNewRelease marks a built-in skill
	// shipped by a newer Omnipus release (ST-Q10 A)
	installed []installedSkillInfo
	// expected maps after reconcile (complete equality)
	wantSkillPolicies   map[string]string
	wantSkillVisibility map[string]string
}

type installedSkillInfo struct {
	key               string // C-23 key: skill id or project:<W>/<slug>
	builtinNewRelease bool
}

// reconcileSkillMapsOf is the test-local seam for the C-2 self-heal
// (the skills twin of ReconcileToolPolicyCeiling). The GREEN step wires it
// to the production entry point; it stays nil here so the RED run fails
// with BLOCKED instead of panicking.
// The native input is key -> shipped-by-new-release. It contains no expected
// policy/level maps and does not require production to import a private test type.
var reconcileSkillMapsOf func(storedPolicies, storedVisibility map[string]string, installed map[string]bool) (policies, visibility map[string]string)

// TestSkillPolicyReconcile_NewSkillAsk drives the C-2 self-heal rows.
// Traces to: BDD S-17; spec C-2 (self-heal), ST-Q3 B, ST-Q10 A.
func TestSkillPolicyReconcile_NewSkillAsk(t *testing.T) {
	nativebinding.Require(t, "pkg/config", reconcileSkillMapsOf,
		"C-2/S-17: native additive skill-map reconciliation; post-GREEN load-path re-audit required")
	cases := []reconcileSkillInput{
		{
			name:                "S-17 newly installed skill starts at ask (ST-Q3 B)",
			storedSkillPolicies: map[string]string{"plan": "deny"},
			installed:           []installedSkillInfo{{key: "plan"}, {key: "weather"}},
			wantSkillPolicies:   map[string]string{"plan": "deny", "weather": "ask"},
			wantSkillVisibility: map[string]string{"plan": "name_and_description", "weather": "name_and_description"},
		},
		{
			name:                "ST-Q10 A built-in skill of a newer release starts at allow",
			storedSkillPolicies: map[string]string{},
			installed:           []installedSkillInfo{{key: "new-builtin", builtinNewRelease: true}},
			wantSkillPolicies:   map[string]string{"new-builtin": "allow"},
			wantSkillVisibility: map[string]string{"new-builtin": "name_and_description"},
		},
		{
			name: "reconcile never overwrites an operator-set value",
			storedSkillPolicies: map[string]string{
				"plan": "deny",
			},
			storedSkillVisibility: map[string]string{"plan": "hidden"},
			installed:             []installedSkillInfo{{key: "plan"}},
			wantSkillPolicies:     map[string]string{"plan": "deny"},
			wantSkillVisibility:   map[string]string{"plan": "hidden"},
		},
		{
			name:                "second run adds nothing (idempotent)",
			storedSkillPolicies: map[string]string{"weather": "ask"},
			storedSkillVisibility: map[string]string{
				"weather": "name_and_description",
			},
			installed:           []installedSkillInfo{{key: "weather"}},
			wantSkillPolicies:   map[string]string{"weather": "ask"},
			wantSkillVisibility: map[string]string{"weather": "name_and_description"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installed := make(map[string]bool, len(tc.installed))
			for _, skill := range tc.installed {
				installed[skill.key] = skill.builtinNewRelease
			}
			gotPolicies, gotVisibility := reconcileSkillMapsOf(tc.storedSkillPolicies, tc.storedSkillVisibility, installed)
			assertStringMap(t, "skill_policies", gotPolicies, tc.wantSkillPolicies)
			assertStringMap(t, "skill_visibility", gotVisibility, tc.wantSkillVisibility)
		})
	}
}

// assertStringMap compares got/want with per-key messages so a failure names
// the drifted key, not just the map.
func assertStringMap(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s[%q] = %q, want %q (spec C-2 self-heal)", what, k, got[k], v)
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			t.Fatalf("%s has unexpected key %q = %q (spec C-2 self-heal)", what, k, v)
		}
	}
	if (got == nil) != (want == nil) && len(want) > 0 {
		t.Fatalf("%s is nil, want entries (spec C-2 self-heal)", what)
	}
}

// TestSkillPolicyReconcile_LoadPathRunsTheSelfHeal is the native-path binding
// obligation for reconcileSkillMapsOf (CHECK round 4, false-green table row 6).
// TestSkillPolicyReconcile_NewSkillAsk reads an adapter that takes the stored
// maps and the installed set as inputs; it cannot show that any boot or reload
// runs the self-heal, so an additive function nothing calls passes it while a
// skill with no stored value resolves to the fail-closed deny (Dataset D1#13).
// C-2 puts the self-heal in "the same pattern as ReconcileToolPolicyCeiling" and
// after the one-time migrations of C-19; the ceiling twin runs at boot and on
// every reload from pkg/gateway/gateway_sandbox.go::repairAndValidateToolPolicyCoverage.
//
// Replaced at round-21 test-side reconciliation (item 4): the heal now binds
// through pkg/skillperm's registration (config.RegisterSkillMapHeal) into
// config.UpdateConfigFile, which the load and reload both drive (spec line
// 154), so the check this comment prescribed is writable — a config.json
// missing the skill keys is loaded through the real load path and Ask and
// name_and_description are read back, in memory and on disk. CHECK's
// obligation to mutate the bound function and watch this test die stays.
func TestSkillPolicyReconcile_LoadPathRunsTheSelfHeal(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	seed := `{"version":` + mtiItoa(CurrentVersion) + `,"agents":{"defaults":{"workspace":"./workspace"},"list":[]},` +
		`"sandbox":{"skill_policies":{"plan":"deny"}},"providers":[]}`
	if err := os.WriteFile(configPath, []byte(seed), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	// An installed non-builtin skill the heal must see (pkg/skillperm/
	// inventory.go::readInstalledSkills lists <home>/skills/<key>/SKILL.md).
	// Non-builtin on purpose: a built-in with no stored value would take the
	// ST-Q10 A newer-release Allow branch on a fresh home and mask the Ask
	// this obligation reads back.
	skillDir := filepath.Join(home, "skills", "weatherskill")
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: weatherskill\n---\n"), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}

	// The real load path (boot and reload both end here): LoadConfig runs the
	// C-2 self-heal inside its UpdateConfigFile pass (spec line 154) and
	// decodes the healed document.
	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Sandbox.SkillPolicies["weatherskill"]; got != "ask" {
		t.Errorf("in-memory skill_policies[weatherskill] = %q after the load, want \"ask\" "+
			"(ST-Q3 B: a skill key with no stored global permission gets Ask) — the load path does not run the C-2 self-heal", got)
	}
	if got := cfg.Sandbox.SkillVisibility["weatherskill"]; got != "name_and_description" {
		t.Errorf("in-memory skill_visibility[weatherskill] = %q after the load, want \"name_and_description\" "+
			"(C-2: a key with no stored level gets name_and_description)", got)
	}
	if got := cfg.Sandbox.SkillPolicies["plan"]; got != "deny" {
		t.Errorf("in-memory skill_policies[plan] = %q after the load, want the stored \"deny\" "+
			"(C-3: the heal is additive and never overwrites a stored value)", got)
	}

	// On disk: the same healed entries read back from the stored document —
	// the heal's load write must reach config.json, not only memory.
	view, err := ReadConfigView(configPath)
	if err != nil {
		t.Fatalf("read stored document: %v", err)
	}
	var stored struct {
		Sandbox struct {
			SkillPolicies   map[string]string `json:"skill_policies"`
			SkillVisibility map[string]string `json:"skill_visibility"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(view, &stored); err != nil {
		t.Fatalf("parse stored document: %v", err)
	}
	if got := stored.Sandbox.SkillPolicies["weatherskill"]; got != "ask" {
		t.Errorf("on-disk skill_policies[weatherskill] = %q, want \"ask\" — the heal's load write must reach config.json", got)
	}
	if got := stored.Sandbox.SkillVisibility["weatherskill"]; got != "name_and_description" {
		t.Errorf("on-disk skill_visibility[weatherskill] = %q, want \"name_and_description\"", got)
	}

	// The recomputed heal is settled: a second load — the heal "recomputed
	// from disk at every load" (spec line 154) — writes nothing. This is also
	// the settled shape every write-family byte-identity test of this
	// package seeds before asserting on its own feature's writer.
	settled, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read settled document: %v", err)
	}
	if _, err := LoadConfig(configPath); err != nil {
		t.Fatalf("second load: %v", err)
	}
	again, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read back after second load: %v", err)
	}
	if !bytes.Equal(settled, again) {
		t.Errorf("the second load rewrote config.json — the heal recomputed from disk must be settled once applied:\n%s", again)
	}
}
