//go:build goolm && stdjson

package config_test

// Test table row 69 (final spec rev 13b, founder rule 2026-11-28): the upgrade
// decides from the data in the file it converts and from nothing else.
// Spec: C-19 (the old-shape trigger table, the inventory rule, steps A, B, C,
// "Nothing is inferred from replaced values or other signals"), S-16 rows 1-6,
// S-110, Dataset D7 rows 9-12, Dataset D8 row 4 (C-18).
//
// This file holds the config.json half: the pure entry
// config.ConvertConfigJSON(raw, inv) (out, ConfigConversion, err). The agent
// record half, the integration cases and S-16 are in
// upgrade_decides_files_red_test.go. Both halves are subtests of the one test.
//
// The entries are reached only through the seams of tests/helpers/upgradefix
// (nativebinding.Require): a seam that is not wired fails "BLOCKED: native
// binding not implemented ..." before anything runs. The spec types
// config.SkillInventory and config.ConfigConversion are filled and read by
// field name (reflection), so this file compiles before they exist. Every
// input is a hand-written literal document; every expected value is written
// from the spec text, never computed by calling the code.

import (
	"bytes"
	"strings"
	"testing"

	_ "github.com/elicify-ai/omnipus/pkg/skillperm" // registers the skill inventory and the self-heal with pkg/config
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dfdNewShapeConfig is a hand-written config.json that holds no old-shape value:
// Skill allow, a new trust word, discovery on, one stdio server and unrelated
// settings. A config written by hand without an old-shape value is new shape
// (C-19); it is the base every trigger case adds ONE old-shape value to.
const dfdNewShapeConfig = `{"version":1,"agents":{"defaults":{"max_tool_iterations":3}},"sandbox":{"tool_policies":{"Skill":"allow","bash":"ask","edit_skill":"deny"},"skill_trust":"ask","god_mode":false},"tools":{"mcp":{"discovery":{"enabled":true},"servers":{"github":{"enabled":true,"command":"npx","args":["-y","github-mcp"]}}}}}`

// dfdInventory is a complete skill list: two installed skills and one project
// skill of workspace w1 (a project skill's key is project:<workspace>/<slug>, C-19).
var dfdInventory = upgradefix.Inventory{
	Installed:          []string{"plan", "deep-research"},
	ProjectByWorkspace: map[string][]string{"w1": {"project:w1/notes"}},
	Complete:           true,
}

// dfdSkillKeys are the skills that get a global value in a conversion that
// reads dfdInventory.
var dfdSkillKeys = []string{"plan", "deep-research", "project:w1/notes"}

// TestUpgrade_DecidesFromDataOnly is test 69. The subtests are named for the
// spec sentence they check; the file split is only for size.
func TestUpgrade_DecidesFromDataOnly(t *testing.T) {
	t.Run("instrument", dfdInstrument)
	t.Run("config entry: each old-shape trigger alone converts the file", dfdConfigTriggers)
	t.Run("config entry: values that are not old-shape change nothing", dfdConfigNonTriggers)
	t.Run("config entry: a key that already holds a value is kept", dfdConfigKeepsPersonsValues)
	t.Run("config entry: an incomplete skill list defers only a file that needs it", dfdConfigIncompleteList)
	t.Run("config entry: starting levels follow Dataset D7", dfdConfigLevels)
	t.Run("agent entry: the one trigger and the inventory rule", dfdAgentEntry)
	t.Run("files: config.LoadConfig converts config.json in one write", dfdLoadConfigOneWrite)
	t.Run("files: skillperm.ConvertAgentRecords converts each record in one write", dfdConvertRecordsOneWrite)
	t.Run("S-16: every skill's global value and Mia's overrides", dfdS16)
}

// ---- helpers (names start with dfd; the test 49 file owns the upgrade* ones) ----

// dfdDoc returns the base document with edit applied, as compact JSON.
func dfdDoc(t testing.TB, edit func(doc map[string]any)) []byte {
	t.Helper()
	doc := upgradefix.ParseObject(t, "new-shape base", []byte(dfdNewShapeConfig))
	if edit != nil {
		edit(doc)
	}
	return []byte(upgradefix.Marshal(t, doc))
}

func dfdParse(t testing.TB, label string, raw []byte) map[string]any {
	t.Helper()
	return upgradefix.ParseObject(t, label, raw)
}

// dfdGet reads a dotted key path ("sandbox.tool_policies.Skill"); nil when absent.
func dfdGet(doc map[string]any, path string) any {
	return upgradefix.Path(doc, strings.Split(path, ".")...)
}

// dfdHas reports whether the last key of a dotted path is present.
func dfdHas(doc map[string]any, path string) bool {
	keys := strings.Split(path, ".")
	parent := upgradefix.Path(doc, keys[:len(keys)-1]...)
	if len(keys) == 1 {
		parent = doc
	}
	object, ok := parent.(map[string]any)
	if !ok {
		return false
	}
	_, present := object[keys[len(keys)-1]]
	return present
}

func dfdSet(value any, keys ...string) func(map[string]any) {
	return func(doc map[string]any) { upgradefix.Set(doc, value, keys...) }
}

// ---- the triggers (C-19 table, the config.json rows) ----

type dfdTrigger struct {
	name      string
	edit      func(doc map[string]any)
	gone      []string // dotted paths that must be absent afterwards
	oldSkill  string   // the global Skill value of the input
	trustFrom string   // the old trust word, when the trigger is one
	trustTo   string   // its translation (C-3, Dataset D3 rows 1-3)
}

func dfdTriggers() []dfdTrigger {
	return []dfdTrigger{
		{name: "tools.manifest.compressed true", edit: dfdSet(true, "tools", "manifest", "compressed"),
			gone: []string{"tools.manifest.compressed"}, oldSkill: "allow"},
		{name: "tools.manifest.compressed false (present is the trigger)", edit: dfdSet(false, "tools", "manifest", "compressed"),
			gone: []string{"tools.manifest.compressed"}, oldSkill: "allow"},
		{name: "tools.manifest.preview_all_lazy true", edit: dfdSet(true, "tools", "manifest", "preview_all_lazy"),
			gone: []string{"tools.manifest.preview_all_lazy"}, oldSkill: "allow"},
		{name: "tools.manifest.preview_all_lazy false (present is the trigger)", edit: dfdSet(false, "tools", "manifest", "preview_all_lazy"),
			gone: []string{"tools.manifest.preview_all_lazy"}, oldSkill: "allow"},
		{name: "tools.mcp.servers.github.deferred true", edit: dfdSet(true, "tools", "mcp", "servers", "github", "deferred"),
			gone: []string{"tools.mcp.servers.github.deferred"}, oldSkill: "allow"},
		{name: "tools.mcp.servers.github.deferred false (present is the trigger)", edit: dfdSet(false, "tools", "mcp", "servers", "github", "deferred"),
			gone: []string{"tools.mcp.servers.github.deferred"}, oldSkill: "allow"},
		{name: "sandbox.skill_trust block_unverified", edit: dfdSet("block_unverified", "sandbox", "skill_trust"),
			oldSkill: "allow", trustFrom: "block_unverified", trustTo: "deny"},
		{name: "sandbox.skill_trust warn_unverified", edit: dfdSet("warn_unverified", "sandbox", "skill_trust"),
			oldSkill: "allow", trustFrom: "warn_unverified", trustTo: "ask"},
		{name: "sandbox.skill_trust allow_all", edit: dfdSet("allow_all", "sandbox", "skill_trust"),
			oldSkill: "allow", trustFrom: "allow_all", trustTo: "allow"},
		{name: "sandbox.tool_policies.Skill ask", edit: dfdSet("ask", "sandbox", "tool_policies", "Skill"), oldSkill: "ask"},
		{name: "sandbox.tool_policies.Skill deny", edit: dfdSet("deny", "sandbox", "tool_policies", "Skill"), oldSkill: "deny"},
	}
}

func dfdConfigTriggers(t *testing.T) {
	convert := upgradefix.ConvertConfigJSON(t)
	for _, trigger := range dfdTriggers() {
		t.Run(trigger.name, func(t *testing.T) {
			in := dfdDoc(t, trigger.edit)
			before := bytes.Clone(in)
			res, err := convert(in, dfdInventory)
			assert.Equal(t, before, in, "the pure entry must not change its input bytes")
			dfdAssertConverted(t, in, res, err, trigger)
		})
	}
	t.Run("a trigger with no Skill key needs no list and writes Skill allow", func(t *testing.T) {
		in := []byte(`{"version":1,"tools":{"manifest":{"compressed":true}}}`)
		res, err := convert(in, upgradefix.Inventory{
			Installed: []string{"plan"}, Complete: false, Incomplete: "the skills folder could not be read",
		})
		require.NoError(t, err)
		assert.True(t, res.Changed, "C-19: compressed present is a trigger even when nothing else is set")
		assert.False(t, res.Deferred, "C-19: a file with no Skill value needs no skill list, so an incomplete list defers nothing")
		out := dfdParse(t, "converted config", res.Out)
		assert.False(t, dfdHas(out, "tools.manifest.compressed"), "the trigger is removed in the same write")
		assert.Equal(t, "allow", dfdGet(out, "sandbox.tool_policies.Skill"), "C-19 step B: Skill = allow")
		assert.False(t, dfdHas(out, "sandbox.skill_policies.plan"),
			"C-19 step B: no old global Skill value means no skill value from the conversion (the self-heal gives Ask)")
		assert.False(t, dfdHas(out, "sandbox.skill_trust"),
			"C-3: an absent trust value is not an old-shape value and a fresh install stores none, so none is written")
	})
}

func dfdAssertConverted(t *testing.T, in []byte, res upgradefix.ConfigResult, err error, tr dfdTrigger) {
	t.Helper()
	require.NoError(t, err, "C-19: a convertible file never fails")
	assert.True(t, res.Changed, "C-19: %s alone starts the conversion of config.json", tr.name)
	assert.False(t, res.Deferred, "C-19: the skill list is complete, so nothing is deferred")
	assert.NotEqual(t, string(in), string(res.Out), "C-19: the converted document differs from the old one")
	out := dfdParse(t, "converted config", res.Out)
	assert.Empty(t, upgradefix.OldConfigValues(out), "C-19: the one write leaves no old-shape value behind")
	for _, path := range tr.gone {
		assert.False(t, dfdHas(out, path), "C-19: %s is removed in the same write", path)
	}
	assert.Equal(t, "allow", dfdGet(out, "sandbox.tool_policies.Skill"), "C-19 step B / C-6: Skill is fixed at allow")
	wantTrust := "ask"
	if tr.trustTo != "" {
		wantTrust = tr.trustTo
	}
	assert.Equal(t, wantTrust, dfdGet(out, "sandbox.skill_trust"), "C-3: the trust word is translated; an existing new word stays")
	assert.Equal(t, tr.trustFrom, res.TrustFrom, "C-19: the conversion reports the old trust word it converted (and none otherwise)")
	assert.Equal(t, tr.trustTo, res.TrustTo, "C-19: the conversion reports the new trust word it wrote (and none otherwise)")
	for _, key := range dfdSkillKeys {
		assert.Equal(t, tr.oldSkill, dfdGet(out, "sandbox.skill_policies."+key),
			"C-19 step B: skill %s gets the old global Skill value (%s) as its own global value", key, tr.oldSkill)
	}
	assert.Equal(t, "ask", dfdGet(out, "sandbox.tool_policies.mcp_github_*"),
		"C-18 / Dataset D8 row 4: an uncovered service gets mcp_github_* = ask in the same write")
	assert.Equal(t, "ask", dfdGet(out, "sandbox.tool_policies.bash"), "an unrelated setting is kept")
	assert.Equal(t, "deny", dfdGet(out, "sandbox.tool_policies.edit_skill"), "an unrelated setting is kept")
	assert.EqualValues(t, 3, dfdGet(out, "agents.defaults.max_tool_iterations"), "an unrelated setting is kept")
	assert.Equal(t, "npx", dfdGet(out, "tools.mcp.servers.github.command"), "the server entry is kept")
	assert.EqualValues(t, 1, dfdGet(out, "version"), "the document version is kept")
}

// ---- values that are not old-shape (C-19: "Skill: allow alone, an empty or absent trust
// value, and tools.mcp.discovery.enabled ... are not old-shape values") ----

func dfdConfigNonTriggers(t *testing.T) {
	convert := upgradefix.ConvertConfigJSON(t)
	for _, doc := range dfdNonTriggerDocs(t) {
		t.Run(doc.name, func(t *testing.T) {
			before := bytes.Clone(doc.raw)
			res, err := convert(doc.raw, doc.inv)
			require.NoError(t, err, "a new-shape file is never an error")
			assert.False(t, res.Changed, "C-19: nothing in this file is an old-shape value, so nothing is converted")
			assert.False(t, res.Deferred, "C-19: a file with no old-shape value is never deferred, whatever the list")
			assert.Equal(t, string(before), string(res.Out), "test table row 69: a new-shape file is returned byte-identical")
			assert.Equal(t, before, doc.raw, "the pure entry must not change its input bytes")
			assert.Empty(t, res.TrustFrom+res.TrustTo, "no trust word was converted")
		})
	}
}

type dfdDocCase struct {
	name string
	raw  []byte
	inv  upgradefix.Inventory
}

func dfdNonTriggerDocs(t testing.TB) []dfdDocCase {
	t.Helper()
	full := `{"version":1,"sandbox":{"tool_policies":{"Skill":"allow","bash":"ask","mcp_github_*":"deny"},"skill_trust":"deny","skill_policies":{"plan":"ask","project:w1/notes":"deny"},"tool_visibility":{"read_file":"full","mcp_github_*":"hidden"},"skill_visibility":{"plan":"name_and_description"}},"tools":{"mcp":{"discovery":{"enabled":true},"servers":{"github":{"enabled":true,"command":"npx"}}}}}`
	return []dfdDocCase{
		{name: "Skill: allow alone", raw: dfdDoc(t, nil), inv: dfdInventory},
		{name: "Skill: allow alone, list incomplete", raw: dfdDoc(t, nil), inv: upgradefix.Inventory{Complete: false, Incomplete: "the mount W1 could not be read"}},
		{name: "an empty trust value", raw: dfdDoc(t, dfdSet("", "sandbox", "skill_trust")), inv: dfdInventory},
		{name: "an absent trust value", raw: dfdDoc(t, func(doc map[string]any) { upgradefix.Delete(doc, "sandbox", "skill_trust") }), inv: dfdInventory},
		{name: "tools.mcp.discovery.enabled alone, off", raw: []byte(`{"version":1,"tools":{"mcp":{"discovery":{"enabled":false}}}}`), inv: dfdInventory},
		{name: "tools.mcp.discovery.enabled alone, on", raw: []byte(`{"version":1,"tools":{"mcp":{"discovery":{"enabled":true}}}}`), inv: dfdInventory},
		{name: "a document with only its version", raw: []byte(`{"version":1}`), inv: dfdInventory},
		{name: "a complete new-shape file with every new map", raw: []byte(full), inv: dfdInventory},
	}
}

// ---- "a key that already holds a value is never overwritten" (C-19 step B) ----

func dfdConfigKeepsPersonsValues(t *testing.T) {
	convert := upgradefix.ConvertConfigJSON(t)
	in := dfdDoc(t, func(doc map[string]any) {
		upgradefix.Set(doc, true, "tools", "manifest", "compressed")
		upgradefix.Set(doc, "warn_unverified", "sandbox", "skill_trust")
		upgradefix.Set(doc, "deny", "sandbox", "tool_policies", "Skill")
		// A person's own values, each different from what the conversion would write.
		upgradefix.Set(doc, "ask", "sandbox", "skill_policies", "plan")
		upgradefix.Set(doc, "hidden", "sandbox", "tool_visibility", "read_file")
		upgradefix.Set(doc, "full", "sandbox", "skill_visibility", "plan")
	})
	res, err := convert(in, dfdInventory)
	require.NoError(t, err)
	assert.True(t, res.Changed, "compressed present starts the conversion")
	out := dfdParse(t, "converted config", res.Out)
	assert.Equal(t, "ask", dfdGet(out, "sandbox.skill_policies.plan"),
		"C-19 step B: a skill key that already holds a value is a person's choice and is kept (the old global Skill is deny)")
	assert.Equal(t, "deny", dfdGet(out, "sandbox.skill_policies.deep-research"),
		"C-19 step B: a skill with no value of its own gets the old global Skill value")
	assert.Equal(t, "deny", dfdGet(out, "sandbox.skill_policies.project:w1/notes"),
		"C-19 step B: a project skill with no value of its own gets the old global Skill value")
	assert.Equal(t, "hidden", dfdGet(out, "sandbox.tool_visibility.read_file"),
		"C-19 step B: a stored tool level is kept (Dataset D7 row 1 would give full)")
	assert.Equal(t, "full", dfdGet(out, "sandbox.skill_visibility.plan"), "a stored skill level is kept")
	assert.Equal(t, "allow", dfdGet(out, "sandbox.tool_policies.Skill"), "Skill = allow")
	assert.Equal(t, "ask", dfdGet(out, "sandbox.skill_trust"), "C-3: warn_unverified becomes ask")
	kept := strings.Join(res.KeptKeys, "\n")
	assert.Contains(t, kept, "plan", "C-19: the kept skill key is reported (it is logged at Warn)")
	assert.Contains(t, kept, "read_file", "C-19: the kept tool level is reported (it is logged at Warn)")
}

// ---- the inventory rule (C-19 "A file whose skill list is incomplete is not converted at all") ----

func dfdConfigIncompleteList(t *testing.T) {
	convert := upgradefix.ConvertConfigJSON(t)
	incomplete := upgradefix.Inventory{
		Installed:  []string{"plan"},
		Complete:   false,
		Incomplete: "the mount W1 could not be read",
	}
	// own is a skill's explicit value in the file, different from the old Skill value.
	own := map[string]string{"deny": "allow", "ask": "deny", "allow": "deny"}
	for _, old := range []string{"deny", "ask", "allow"} {
		t.Run("old Skill "+old+" with a trigger", func(t *testing.T) {
			in := dfdDoc(t, func(doc map[string]any) {
				upgradefix.Set(doc, true, "tools", "manifest", "compressed")
				upgradefix.Set(doc, old, "sandbox", "tool_policies", "Skill")
				upgradefix.Set(doc, own[old], "sandbox", "skill_policies", "deep-research")
			})
			before := bytes.Clone(in)
			res, err := convert(in, incomplete)
			require.NoError(t, err, "a deferred conversion is not a failure of the load")
			assert.True(t, res.Deferred,
				"C-19: a file holding Skill (any value, allow too) with an incomplete list is deferred as a whole")
			assert.Equal(t, before, in, "the pure entry must not change its input bytes")

			// What the spec fixes about the in-memory view of a deferred file (C-19, W-02):
			// the old Skill value is taken out of the tool-policy maps because the Skill tool
			// is fixed Allow at run time, it never becomes a different value, and an explicit
			// per-skill value in the file wins over it. WHERE the view carries the old value
			// for a skill that has no value of its own is not fixed by the spec (question
			// Q-DEF), so this test does not ask for one shape; that effect (Deny stays Deny,
			// Allow stays Allow, never Ask) is asserted through the readers on real files in
			// TestUpgrade_UnwritableFileKeepsOldLimits (Dataset D13 rows 14, 16, 19, 21).
			view := dfdParse(t, "view of a deferred config", res.Out)
			master := dfdGet(view, "sandbox.tool_policies.Skill")
			assert.True(t, master == nil || master == "allow",
				"C-19 W-02: the old Skill value %s is taken out of the tool policies (the Skill tool is fixed Allow), got %v", old, master)
			assert.Equal(t, own[old], dfdGet(view, "sandbox.skill_policies.deep-research"),
				"C-19 W-02: an explicit per-skill value in the file wins over the old Skill value %s", old)
			if value, has := upgradefix.Child(upgradefix.Child(view, "sandbox"), "skill_policies")["plan"]; has {
				assert.Equal(t, old, value,
					"C-19 W-02: when the view gives plan a value it is the old Skill value, never a looser or stricter one")
			}
		})
	}
	t.Run("a trust word alone needs no list", func(t *testing.T) {
		in := dfdDoc(t, func(doc map[string]any) {
			upgradefix.Set(doc, "warn_unverified", "sandbox", "skill_trust")
			upgradefix.Delete(doc, "sandbox", "tool_policies", "Skill")
		})
		res, err := convert(in, incomplete)
		require.NoError(t, err)
		assert.True(t, res.Changed, "C-19: an old trust word starts the conversion")
		assert.False(t, res.Deferred, "C-19: the file holds no Skill value, so it needs no skill list")
		assert.Equal(t, "ask", dfdGet(dfdParse(t, "converted config", res.Out), "sandbox.skill_trust"), "C-3: warn_unverified becomes ask")
	})
}

// ---- Dataset D7: the starting levels the conversion stores (C-6) ----

// dfdServerKey is the stored key of the external service "github": one level
// for the whole service, written as mcp_<service>_* (Dataset D7 "server key").
const dfdServerKey = "mcp_github_*"

// dfdLevelRow is one input row of Dataset D7: the old switches that decided what
// a request carried, and the levels they become. required holds the levels the
// conversion MUST store, because the old switches are removed in the same write
// and the fresh-install starting level the self-heal would give afterwards (D7
// row 18: the 36 tools Full, serve_web Name and short description, every other
// static tool and every external server Hidden) is a different level. optional
// holds levels that equal that starting level: the conversion may leave them to
// the self-heal, but when it stores one it must store the table's value.
type dfdLevelRow struct {
	name      string
	compress  bool
	preview   bool
	discovery bool
	deferred  any // nil: the member is absent
	required  map[string]string
	optional  map[string]string
}

func dfdLevelRows() []dfdLevelRow {
	return []dfdLevelRow{
		{
			name: "D7 rows 1, 2, 3, 5: compressed on, preview off, deferred unset", compress: true, discovery: true,
			optional: map[string]string{"read_file": "full", "serve_web": "name_and_description", "browser_evaluate": "hidden", dfdServerKey: "hidden"},
		},
		{
			name: "D7 rows 4, 8: compressed on, preview on, deferred unset", compress: true, preview: true, discovery: true,
			required: map[string]string{"browser_evaluate": "name_and_description"},
			optional: map[string]string{dfdServerKey: "hidden"},
		},
		{
			name: "D7 row 6: compressed on, preview off, deferred false", compress: true, discovery: true, deferred: false,
			optional: map[string]string{dfdServerKey: "hidden"},
		},
		{
			name: "D7 row 7: compressed on, preview on, deferred false", compress: true, preview: true, discovery: true, deferred: false,
			required: map[string]string{dfdServerKey: "name_and_description"},
		},
		{
			name: "D7 row 9: compressed off, any static tool", compress: false, discovery: true,
			required: map[string]string{"browser_evaluate": "full", "serve_web": "full"},
			optional: map[string]string{"read_file": "full"},
		},
		{
			name: "D7 row 10: compressed off, discovery on, deferred unset", compress: false, discovery: true,
			optional: map[string]string{dfdServerKey: "hidden"},
		},
		{
			name: "D7 row 10: compressed off, discovery on, deferred true", compress: false, discovery: true, deferred: true,
			optional: map[string]string{dfdServerKey: "hidden"},
		},
		{
			name: "D7 row 11: compressed off, discovery off, deferred true", compress: false, discovery: false, deferred: true,
			required: map[string]string{dfdServerKey: "full"},
		},
		{
			name: "D7 row 12: compressed off, discovery on, deferred false", compress: false, discovery: true, deferred: false,
			required: map[string]string{dfdServerKey: "full"},
		},
	}
}

func dfdLevelDoc(t testing.TB, row dfdLevelRow) []byte {
	t.Helper()
	return dfdDoc(t, func(doc map[string]any) {
		upgradefix.Set(doc, row.compress, "tools", "manifest", "compressed")
		upgradefix.Set(doc, row.preview, "tools", "manifest", "preview_all_lazy")
		upgradefix.Set(doc, row.discovery, "tools", "mcp", "discovery", "enabled")
		if row.deferred != nil {
			upgradefix.Set(doc, row.deferred, "tools", "mcp", "servers", "github", "deferred")
		}
	})
}

func dfdConfigLevels(t *testing.T) {
	convert := upgradefix.ConvertConfigJSON(t)
	for _, row := range dfdLevelRows() {
		t.Run(row.name, func(t *testing.T) {
			res, err := convert(dfdLevelDoc(t, row), dfdInventory)
			require.NoError(t, err)
			require.True(t, res.Changed, "tools.manifest.compressed is present, so the file converts")
			require.False(t, res.Deferred, "the skill list is complete")
			out := dfdParse(t, "converted config", res.Out)
			for key, want := range row.required {
				assert.Equal(t, want, dfdGet(out, "sandbox.tool_visibility."+key),
					"Dataset D7 / C-6: the level of %s is stored, because the old switches that decided it are removed in the same write", key)
			}
			for key, want := range row.optional {
				if dfdHas(out, "sandbox.tool_visibility."+key) {
					assert.Equal(t, want, dfdGet(out, "sandbox.tool_visibility."+key),
						"Dataset D7: a stored level of %s equals the table", key)
				}
			}
			assert.Empty(t, upgradefix.OldConfigValues(out), "Dataset D7 row 17: the old keys are removed in the same write")
			again, err := convert(res.Out, dfdInventory)
			require.NoError(t, err)
			assert.False(t, again.Changed, "Dataset D7 row 15: a second start finds nothing to convert")
			assert.Equal(t, string(res.Out), string(again.Out), "Dataset D7 row 15: the converted file is new shape and returned byte-identical")
		})
	}
}
