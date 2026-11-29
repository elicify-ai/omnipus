//go:build goolm && stdjson

package config_test

// Fix round 4, Part H item 3 (team-lead), re-aimed for the upgrade round
// (founder rule 2026-11-28, final spec rev 13b: the one-time upgrade leaves no
// upgrade state; C-19 "each file converts itself, nothing marks the upgrade").
// The real-path halves of two upgrade tests whose rows run in package config
// over the production planners:
//
//   - TestSkillPolicyUpgrade_StartupWritesThePlan: S-16 (rows 1-5; row 6 is
//     test 69's, on non-built-in skills), Dataset D1 rows 15-16 and C-19 steps
//     A and B. The real start runs on a literal OLD home and the stored values
//     are read back from config.json and Mia's agent record.
//   - TestVisibilityStartingLevels_Upgrade_StartupWritesTheConversion: C-6
//     (starting levels), C-19 step B, S-41 and Dataset D7 rows 1-14 and 16,
//     row 15 (input "any row, second start", expected "nothing written") and
//     row 17 (the old keys are gone afterwards, not kept).
//
// What "a start" is now: there is no startup upgrader function any more
// (skillperm.Run is deleted). Step A, skillperm.ConvertAgentRecords, converts
// each agent record in one write at gateway start; step B runs inside
// config.LoadConfig, before the file is decoded, in the same write as the
// self-heal of step C (C-19). startOldHome calls those two real entries in that
// order. After it, no old key may remain and no upgrade file or marker may
// exist (SC-010, Dataset D7 row 17).
//
// Why they live here and not beside the pure entries: pkg/skillperm imports
// pkg/config, so an internal pkg/config test cannot import it. This is the
// external test package, as upgrade_stop_boundaries_red_test.go already is.
//
// Oracles are the spec's tables, spelled literally below. The old homes are
// literal JSON, never marshalled from the new config structs (that could erase
// the exact old values being translated). The persisted files are read as raw
// JSON; no production planner is called to build an expected value.
//
// What a mutation must kill (CHECK): the conversion the start calls (a fixed
// Allow, a missing global value, an override for an ungranted skill, a copied
// old Allow, a wrong level for a tool or server), the write of any planned
// value, an old key that survives, and a second start that rewrites. Mutation
// proof is deferred to CHECK.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/skillperm"
	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeOldFile writes one literal file of an old home.
func writeOldFile(t *testing.T, home, relative, content string) {
	t.Helper()
	path := filepath.Join(home, relative)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// oldHomeConfig is the old config.json: the old blanket Skill tool policy, the
// old trust word and the old manifest and MCP switches. The members are the
// old-shape triggers of C-19 (sandbox.tool_policies.Skill, sandbox.skill_trust,
// tools.manifest.*, tools.mcp.servers.<id>.deferred) plus tools.mcp.discovery,
// which is read but is not a trigger.
func oldHomeConfig(t *testing.T, oldGlobalSkill string, manifest, mcp map[string]any) string {
	t.Helper()
	policies := map[string]any{"bash": "ask"}
	if oldGlobalSkill != "" {
		policies["Skill"] = oldGlobalSkill
	}
	document := map[string]any{
		"version": 1,
		"sandbox": map[string]any{"tool_policies": policies, "skill_trust": "warn_unverified"},
		"tools":   map[string]any{"manifest": manifest, "mcp": mcp},
	}
	raw, err := json.Marshal(document)
	require.NoError(t, err)
	return string(raw)
}

// seedOldSkill installs one skill folder the way an old install has it.
func seedOldSkill(t *testing.T, home, slug string) {
	t.Helper()
	writeOldFile(t, home, "skills/"+slug+"/SKILL.md", "---\nname: "+slug+"\ndescription: old home fixture.\n---\n\nLEGACY-"+slug+"-4R\n")
}

// readStoredStringMap reads sandbox.<member> of the persisted config.json as a
// string map ({} when the member is absent).
func readStoredStringMap(t *testing.T, home, member string) map[string]string {
	t.Helper()
	sandbox := upgradeChildObject(t, upgradeReadObject(t, home, "config.json"), "sandbox")
	out := map[string]string{}
	raw, present := sandbox[member]
	if !present {
		return out
	}
	object, ok := raw.(map[string]any)
	require.True(t, ok, "sandbox.%s must be an object", member)
	for key, value := range object {
		text, isString := value.(string)
		require.True(t, isString, "sandbox.%s[%q] must be a string, got %T", member, key, value)
		out[key] = text
	}
	return out
}

// startOldHome is one real start of Omnipus on a data folder (C-19): step A
// converts every agent record in one write each (skillperm.ConvertAgentRecords,
// at gateway start), then config.LoadConfig converts config.json in one write
// and runs the skill-map self-heal in the same call, before it decodes the
// file. The two calls are the real entries the gateway reaches; nothing marks
// the upgrade.
func startOldHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	_, err := skillperm.ConvertAgentRecords(home, agentstore.New(home))
	require.NoError(t, err, "the agent-record conversion of a well-formed old home finishes (C-19 step A)")
	_, err = config.LoadConfig(filepath.Join(home, "config.json"))
	require.NoError(t, err, "the config load of a well-formed old home converts config.json (C-19 step B)")
}

// assertCleanedHome asserts the clean end state of the upgrade for the files of
// this test: config.json holds none of the old keys, no agent record holds a
// Skill tool value, and no path under the folder is named after the upgrade
// (founder rule 2026-11-28; SC-010; Dataset D7 row 17).
func assertCleanedHome(t *testing.T, home string) {
	t.Helper()
	files := map[string][]byte{}
	tree := upgradefix.ReadTree(t, home)
	names := make([]string, 0, len(tree))
	for name := range tree {
		names = append(names, name)
	}
	for _, rel := range append([]string{upgradefix.ConfigRel}, names...) {
		if rel != upgradefix.ConfigRel && !isAgentRecordRel(rel) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
		require.NoError(t, err, "read %s", rel)
		files[rel] = raw
	}
	assert.Empty(t, upgradefix.CleanEndStateProblems(files, names), "clean end state: no old key, no upgrade file (C-19, SC-010)")
}

func isAgentRecordRel(rel string) bool {
	dir, file := filepath.Split(filepath.FromSlash(rel))
	return filepath.ToSlash(dir) == "entities/agents/" && filepath.Ext(file) == ".json"
}

// TestSkillPolicyUpgrade_StartupWritesThePlan: Traces to BDD S-16; spec C-19
// steps A and B; Dataset D1 rows 15-16.
func TestSkillPolicyUpgrade_StartupWritesThePlan(t *testing.T) {
	rows := []struct {
		name       string
		oldGlobal  string   // the old stored global Skill tool value
		oldAgent   string   // Mia's old stored Skill value ("" = none)
		installed  []string // installed skill folders
		granted    []string // skills granted to Mia
		wantGlobal map[string]string
		wantMiaOwn map[string]any // Mia's stored skills.policies; nil = nothing stored
	}{
		{
			name: "S-16 r1 old global allow, agent none", oldGlobal: "allow", oldAgent: "",
			installed: []string{"plan", "deep-research"}, granted: []string{"plan", "deep-research"},
			wantGlobal: map[string]string{"plan": "allow", "deep-research": "allow"}, wantMiaOwn: nil,
		},
		{
			name: "S-16 r2 old global allow, agent deny (granted skills)", oldGlobal: "allow", oldAgent: "deny",
			installed: []string{"plan", "deep-research"}, granted: []string{"plan", "deep-research"},
			wantGlobal: map[string]string{"plan": "allow", "deep-research": "allow"},
			wantMiaOwn: map[string]any{"plan": "deny", "deep-research": "deny"},
		},
		{
			name: "D1#15 old global ask, agent none", oldGlobal: "ask", oldAgent: "",
			installed: []string{"plan"}, granted: []string{"plan"},
			wantGlobal: map[string]string{"plan": "ask"}, wantMiaOwn: nil,
		},
		{
			// S-16 row 3 (rev 13b, founder rule 2026-11-28): an old per-agent Allow is
			// removed and not copied; Mia's effective value stays Ask, as before.
			name: "S-16 r3 old global ask, agent allow is not copied", oldGlobal: "ask", oldAgent: "allow",
			installed: []string{"plan"}, granted: []string{"plan"},
			wantGlobal: map[string]string{"plan": "ask"}, wantMiaOwn: nil,
		},
		{
			name: "S-16 r4 old global deny, agent none", oldGlobal: "deny", oldAgent: "",
			installed: []string{"plan"}, granted: []string{"plan"},
			wantGlobal: map[string]string{"plan": "deny"}, wantMiaOwn: nil,
		},
		{
			// S-16 row 5 (new in rev 13b): Mia's Ask is kept as her override.
			name: "S-16 r5 old global allow, agent ask", oldGlobal: "allow", oldAgent: "ask",
			installed: []string{"plan"}, granted: []string{"plan"},
			wantGlobal: map[string]string{"plan": "allow"}, wantMiaOwn: map[string]any{"plan": "ask"},
		},
		{
			// C-19 step A: only skills granted to the agent get its old value.
			name: "C-19 step A an installed skill Mia does not hold gets no override", oldGlobal: "deny", oldAgent: "deny",
			installed: []string{"plan", "verify"}, granted: []string{"plan"},
			wantGlobal: map[string]string{"plan": "deny", "verify": "deny"}, wantMiaOwn: map[string]any{"plan": "deny"},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			home := t.TempDir()
			writeOldFile(t, home, "config.json", oldHomeConfig(t, row.oldGlobal,
				map[string]any{"compressed": true}, map[string]any{"discovery": map[string]any{"enabled": false}, "servers": map[string]any{}}))
			for _, slug := range row.installed {
				seedOldSkill(t, home, slug)
			}
			skillList, err := json.Marshal(row.granted)
			require.NoError(t, err)
			builtin := `{}`
			if row.oldAgent != "" {
				builtin = `{"Skill":"` + row.oldAgent + `"}`
			}
			writeOldFile(t, home, "entities/agents/mia.json",
				`{"id":"mia","name":"Mia","skills":`+string(skillList)+`,"tools":{"builtin":{"policies":`+builtin+`}}}`)
			// Instrument: the raw fixture shows the old values before any start can change them.
			require.Equal(t, row.oldGlobal, readOldGlobalSkill(t, home), "fixture: the old global Skill value is stored")
			require.Empty(t, readStoredStringMap(t, home, "skill_policies"), "fixture: an old home has no per-skill values")

			startOldHome(t, home)

			stored := readStoredStringMap(t, home, "skill_policies")
			for slug, want := range row.wantGlobal {
				assert.Equal(t, want, stored[slug], "%s: every installed skill's global value is the old global Skill value (C-19 step B), key %q", row.name, slug)
			}
			own := agentrecord.Policies(t, home, "mia", agentrecord.Skills)
			if row.wantMiaOwn == nil {
				assert.Empty(t, own, "%s: an agent with no old ask or deny gets no override (translation, never backfill; an old Allow is not copied)", row.name)
			} else {
				assert.Equal(t, row.wantMiaOwn, own, "%s: Mia's own values are her old ask or deny, for the skills she holds (C-19 step A)", row.name)
			}
			// S-16: every row also ends with Mia's record holding no Skill value and config.json holding Skill: allow.
			mia, err := agentrecord.Read(home, "mia")
			require.NoError(t, err)
			assert.Empty(t, upgradefix.OldRecordValues(mia), "%s: Mia's record holds no per-agent Skill value (C-19 step A, C-21)", row.name)
			assert.Equal(t, "allow", readOldGlobalSkill(t, home), "%s: config.json holds Skill: allow (C-19 step B)", row.name)
			assertCleanedHome(t, home)

			// Dataset D7 row 15 ("any row, second start" gives "nothing written"), applied to these S-16
			// homes too (the spec states that row for D7 only): every byte, name and mode stays.
			before := readUpgradeTree(t, home)
			startOldHome(t, home)
			assertUpgradeTreeUnchanged(t, before, readUpgradeTree(t, home))
		})
	}
}

// readOldGlobalSkill reads the stored global Skill tool policy of config.json.
func readOldGlobalSkill(t *testing.T, home string) string {
	t.Helper()
	sandbox := upgradeChildObject(t, upgradeReadObject(t, home, "config.json"), "sandbox")
	value, _ := upgradeChildObject(t, sandbox, "tool_policies")["Skill"].(string)
	return value
}

// d7OldHome is one pre-upgrade switch state of Dataset D7 plus the rows it covers.
type d7OldHome struct {
	name      string
	manifest  map[string]any
	discovery map[string]any            // tools.mcp.discovery
	servers   map[string]map[string]any // tools.mcp.servers
	// wantTools: sandbox.tool_visibility entries the conversion must store (a subset: the spec
	// pins these rows; every other catalog tool gets a level too).
	wantTools map[string]string
	// wantSkills: sandbox.skill_visibility entries.
	wantSkills map[string]string
}

// offlineServer is an MCP server the upgrade could never reach: its command does not exist.
// The conversion is computed from the stored config alone (D7 row 13).
func offlineServer(deferred any) map[string]any {
	server := map[string]any{"enabled": true, "command": "/nonexistent/old-mcp-server", "args": []string{}}
	if deferred != nil {
		server["deferred"] = deferred
	}
	return server
}

// TestVisibilityStartingLevels_Upgrade_StartupWritesTheConversion: Traces to BDD S-41; spec C-6
// (starting levels), C-19 step B; Dataset D7 rows 1-17.
func TestVisibilityStartingLevels_Upgrade_StartupWritesTheConversion(t *testing.T) {
	homes := []d7OldHome{
		{
			name:      "compressed on, preview off, discovery on (D7 rows 1, 2, 3, 5, 6, 13, 14, 16)",
			manifest:  map[string]any{"compressed": true, "preview_all_lazy": false},
			discovery: map[string]any{"enabled": true},
			servers:   map[string]map[string]any{"github": offlineServer(nil), "visible": offlineServer(false)},
			wantTools: map[string]string{
				"read_file":        "full",                 // D7#1  the old 36-tool list
				"serve_web":        "name_and_description", // D7#2  the old previewed tool
				"browser_evaluate": "hidden",               // D7#3  search-only
				"ToolSearch":       "full",                 // D7#16 locked full
				"mcp_github_*":     "hidden",               // D7#5 (deferred unset) and D7#13 (server unreachable)
				"mcp_visible_*":    "hidden",               // D7#6  registered visible but lazy
			},
			wantSkills: map[string]string{"plan": "name_and_description", "deep-research": "name_and_description"}, // D7#14
		},
		{
			name:      "compressed on, preview on, discovery on (D7 rows 4, 7, 8)",
			manifest:  map[string]any{"compressed": true, "preview_all_lazy": true},
			discovery: map[string]any{"enabled": true},
			servers:   map[string]map[string]any{"shown": offlineServer(false), "lazy": offlineServer(nil)},
			wantTools: map[string]string{
				"browser_evaluate": "name_and_description", // D7#4 old switch on lifts the search-only tool
				"mcp_shown_*":      "name_and_description", // D7#7 visible + preview
				"mcp_lazy_*":       "hidden",               // D7#8 registered hidden stays hidden
			},
		},
		{
			name:      "compressed off, discovery on (D7 rows 9, 10, 12)",
			manifest:  map[string]any{"compressed": false},
			discovery: map[string]any{"enabled": true},
			servers:   map[string]map[string]any{"github": offlineServer(true), "plain": offlineServer(false)},
			wantTools: map[string]string{
				"browser_evaluate": "full",   // D7#9  any static tool
				"mcp_github_*":     "hidden", // D7#10 effectively deferred
				"mcp_plain_*":      "full",   // D7#12 not deferred
			},
		},
		{
			name:      "compressed off, discovery key absent (D7 row 11)",
			manifest:  map[string]any{"compressed": false},
			discovery: nil,
			servers:   map[string]map[string]any{"github": offlineServer(true)},
			wantTools: map[string]string{"mcp_github_*": "full"}, // D7#11 discovery off
		},
	}
	for _, old := range homes {
		t.Run(old.name, func(t *testing.T) {
			home := t.TempDir()
			mcp := map[string]any{"servers": old.servers}
			if old.discovery != nil {
				mcp["discovery"] = old.discovery
			}
			writeOldFile(t, home, "config.json", oldHomeConfig(t, "allow", old.manifest, mcp))
			for _, slug := range []string{"plan", "deep-research"} {
				seedOldSkill(t, home, slug)
			}
			require.NoError(t, os.MkdirAll(filepath.Join(home, "entities", "agents"), 0o700), "fixture: an old home has its agents folder")
			// Instrument: no level is stored before the upgrade, so a value found afterwards was written by it.
			require.Empty(t, readStoredStringMap(t, home, "tool_visibility"), "fixture: an old home stores no levels")
			require.Empty(t, readStoredStringMap(t, home, "skill_visibility"), "fixture: an old home stores no skill levels")
			// Instrument: the old keys this row's levels come from are in the fixture.
			require.NotEmpty(t, upgradefix.OldConfigValues(upgradeReadObject(t, home, "config.json")), "fixture: the old home holds old-shape values")

			startOldHome(t, home)

			tools := readStoredStringMap(t, home, "tool_visibility")
			for name, want := range old.wantTools {
				assert.Equal(t, want, tools[name], "%s: starting level of %q (Dataset D7; the level of the old request pipeline)", old.name, name)
			}
			skillLevels := readStoredStringMap(t, home, "skill_visibility")
			for key, want := range old.wantSkills {
				assert.Equal(t, want, skillLevels[key], "%s: starting level of skill %q (D7 row 14)", old.name, key)
			}
			for key := range old.wantSkills {
				assert.NotContains(t, tools, key, "a skill key is stored with the skills, not with the tools")
			}

			// D7 row 17: after the first start the old keys are gone, not kept (founder rule 2026-11-28).
			stored := upgradeReadObject(t, home, "config.json")
			assert.Empty(t, upgradefix.OldConfigValues(stored), "D7 row 17: config.json holds no old-shape value after the first start")
			assert.Nil(t, upgradefix.Path(stored, "tools", "manifest", "compressed"), "D7 row 17: tools.manifest.compressed is removed")
			assert.Nil(t, upgradefix.Path(stored, "tools", "manifest", "preview_all_lazy"), "D7 row 17: tools.manifest.preview_all_lazy is removed")
			for id := range old.servers {
				assert.Nil(t, upgradefix.Path(stored, "tools", "mcp", "servers", id, "deferred"), "D7 row 17: server %q holds no deferred", id)
			}
			assert.Equal(t, "ask", upgradefix.Path(stored, "sandbox", "skill_trust"), "C-3: the old word warn_unverified is replaced by ask in the same write")
			assertCleanedHome(t, home)

			// D7 row 15: a second start recomputes the same plan and writes nothing.
			before := readUpgradeTree(t, home)
			startOldHome(t, home)
			assertUpgradeTreeUnchanged(t, before, readUpgradeTree(t, home))
		})
	}
}
