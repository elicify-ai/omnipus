//go:build goolm && stdjson

package config_test

// Test table row 69, second half (final spec rev 13b, founder rule 2026-11-28).
// The config.json entry and the Dataset D7 levels are in
// upgrade_decides_from_data_red_test.go; this file holds the agent-record entry,
// the instrument subtests, the two integration cases on files (config.LoadConfig
// and skillperm.ConvertAgentRecords) and S-16 rows 1-6.
//
// Spec: C-19 (trigger table, inventory rule, steps A, B, C; "Nothing is inferred
// from replaced values or other signals"; "Translation, not backfill"), C-2
// (self-heal, ST-Q3 B), S-16, S-110.
//
// Skills: alpha and beta are installed, non-built-in skills. S-16 names plan and
// deep-research, which this release ships as built-ins; row 6 (no global value)
// would then also raise the new-release Allow of ST-Q10 A, so the fixture avoids
// it (question Q-S16-6 in the report).

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	dfdAlpha   = "alpha"
	dfdBeta    = "beta"
	dfdAlphaID = "aaaaaaaa-1111-2222-3333-444444444444"
	dfdBetaID  = "bbbbbbbb-1111-2222-3333-444444444444"
	dfdProject = "project:w1/notes"
)

// ---- helpers ----

// wantTrust is the trust word a converted file holds: the translation of the old
// word (C-3), or the new word the file already had.
func (tr dfdTrigger) wantTrust() string {
	if tr.trustTo != "" {
		return tr.trustTo
	}
	return "ask"
}

// dfdAgentRecord is a hand-written agent record granted alpha and beta. skill is
// the per-agent Skill tool value ("" = the record holds none); overrides are
// per-skill overrides already stored in tools.skills.policies.
func dfdAgentRecord(t testing.TB, id, skill string, overrides map[string]string) []byte {
	t.Helper()
	doc := upgradefix.ParseObject(t, "agent record", []byte(`{"id":"x","name":"X","skills":["`+dfdAlpha+`","`+dfdBeta+`"],`+
		`"skill_grants":{"`+dfdAlpha+`":"`+dfdAlphaID+`","`+dfdBeta+`":"`+dfdBetaID+`"},`+
		`"tools":{"builtin":{"policies":{"edit_skill":"deny"}}}}`))
	doc["id"] = id
	doc["name"] = strings.ToUpper(id[:1]) + id[1:]
	if skill != "" {
		upgradefix.Set(doc, skill, "tools", "builtin", "policies", "Skill")
	}
	for key, value := range overrides {
		upgradefix.Set(doc, value, "tools", "skills", "policies", key)
	}
	return []byte(upgradefix.Marshal(t, doc))
}

func dfdRecord(t testing.TB, skill string, overrides map[string]string) []byte {
	t.Helper()
	return dfdAgentRecord(t, "mia", skill, overrides)
}

// dfdOverrides is a record's stored per-skill overrides (tools.skills.policies).
func dfdOverrides(doc map[string]any) map[string]string {
	return upgradefix.StringMap(upgradefix.Child(upgradefix.Child(upgradefix.Child(doc, "tools"), "skills"), "policies"))
}

func dfdWriteCount(writes []upgradefix.WriteRecord, rel string) int {
	n := 0
	for _, w := range writes {
		if w.Path == rel {
			n++
		}
	}
	return n
}

// dfdKnownBuiltinsRel is the one record besides config.json that the spec lets
// a load write: "the heal's side effects outside config.json - growing
// system/known-builtin-skills.json and removing gone project keys from agent
// records - are idempotent and run ... after UpdateConfigFile returned" (C-19,
// "Lock order"). Its name carries no upgrade word.
const dfdKnownBuiltinsRel = "system/known-builtin-skills.json"

// dfdOtherWrites lists the written paths that are neither config.json nor the
// known-built-in-skills record. The test homes hold no agent record and no
// workspace, so the heal's agent-record cleanup has nothing to write.
func dfdOtherWrites(writes []upgradefix.WriteRecord) []string {
	var other []string
	for _, w := range writes {
		if w.Path != upgradefix.ConfigRel && w.Path != dfdKnownBuiltinsRel {
			other = append(other, w.Path)
		}
	}
	return other
}

// dfdHome is a data folder with two installed non-built-in skills and no
// workspaces (no workspaces folder lists as empty and complete: C-19).
func dfdHome(t *testing.T) *upgradefix.Home {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	h := &upgradefix.Home{Dir: dir}
	h.InstallSkill(t, dfdAlpha, dfdAlphaID)
	h.InstallSkill(t, dfdBeta, dfdBetaID)
	return h
}

// ---- the agent-record entry (C-19 step A) ----

type dfdAgentCase struct {
	name      string
	raw       []byte
	complete  bool
	project   []string          // the project skills of the agent's workspaces the inventory lists (nil: none)
	overrides map[string]string // the exact stored overrides afterwards
}

func dfdAgentChangedCases(t testing.TB) []dfdAgentCase {
	t.Helper()
	all := func(value string) map[string]string {
		return map[string]string{dfdAlpha: value, dfdBeta: value, dfdProject: value}
	}
	withProject := []string{dfdProject}
	noGrants := upgradefix.ParseObject(t, "record", dfdRecord(t, "ask", nil))
	noGrants["skills"] = []any{}
	delete(noGrants, "skill_grants")
	return []dfdAgentCase{
		{name: "Skill ask, list complete: one override per granted skill and project skill",
			raw: dfdRecord(t, "ask", nil), complete: true, project: withProject, overrides: all("ask")},
		{name: "Skill deny, list complete: one override per granted skill and project skill",
			raw: dfdRecord(t, "deny", nil), complete: true, project: withProject, overrides: all("deny")},
		{name: "Skill allow, list complete: removed and not copied",
			raw: dfdRecord(t, "allow", nil), complete: true, project: withProject, overrides: map[string]string{}},
		{name: "Skill allow, list incomplete: needs no list and is still removed",
			raw: dfdRecord(t, "allow", nil), complete: false, project: withProject, overrides: map[string]string{}},
		{name: "Skill ask with nothing granted and no project skill: removed, nothing added",
			raw: []byte(upgradefix.Marshal(t, noGrants)), complete: true, project: nil, overrides: map[string]string{}},
		{name: "Skill ask, an override that exists is kept",
			raw: dfdRecord(t, "ask", map[string]string{dfdAlpha: "deny"}), complete: true, project: withProject,
			overrides: map[string]string{dfdAlpha: "deny", dfdBeta: "ask", dfdProject: "ask"}},
		{name: "Skill deny, a looser override that exists is kept",
			raw: dfdRecord(t, "deny", map[string]string{dfdBeta: "allow"}), complete: true, project: withProject,
			overrides: map[string]string{dfdAlpha: "deny", dfdBeta: "allow", dfdProject: "deny"}},
		{name: "Skill deny, an override of another skill is kept",
			raw: dfdRecord(t, "deny", map[string]string{"gamma": "ask"}), complete: true, project: withProject,
			overrides: map[string]string{"gamma": "ask", dfdAlpha: "deny", dfdBeta: "deny", dfdProject: "deny"}},
	}
}

type dfdKeepCase struct {
	name     string
	raw      []byte
	complete bool
	noError  bool // the spec names no error for a deferred record, so an error is only checked on a new-shape record
}

func dfdAgentKeptCases(t testing.TB) []dfdKeepCase {
	t.Helper()
	return []dfdKeepCase{
		{name: "Skill ask, list incomplete: left as it is", raw: dfdRecord(t, "ask", nil), complete: false},
		{name: "Skill deny, list incomplete: left as it is", raw: dfdRecord(t, "deny", nil), complete: false},
		{name: "no Skill value, list complete", raw: dfdRecord(t, "", nil), complete: true, noError: true},
		{name: "no Skill value, list incomplete", raw: dfdRecord(t, "", nil), complete: false, noError: true},
		{name: "already converted: overrides and no Skill value",
			raw: dfdRecord(t, "", map[string]string{dfdAlpha: "ask", dfdBeta: "deny"}), complete: true, noError: true},
	}
}

func dfdAgentEntry(t *testing.T) {
	convert := upgradefix.ConvertAgentRecordJSON(t)
	project := []string{dfdProject} // the kept-record cases below: the list never matters to them
	for _, tc := range dfdAgentChangedCases(t) {
		t.Run("converts: "+tc.name, func(t *testing.T) {
			before := bytes.Clone(tc.raw)
			out, changed, err := convert(tc.raw, tc.project, tc.complete)
			require.NoError(t, err)
			assert.Equal(t, before, tc.raw, "the pure entry must not change its input bytes")
			require.True(t, changed, "C-19 step A: a per-agent Skill value is the one old-shape value of a record")
			doc := dfdParse(t, "converted record", out)
			assert.Empty(t, upgradefix.OldRecordValues(doc), "C-19: the Skill value is removed in the same write")
			assert.Equal(t, tc.overrides, dfdOverrides(doc), "C-19 step A: the stored per-skill overrides afterwards")
			assert.Equal(t, "deny", dfdGet(doc, "tools.builtin.policies.edit_skill"), "another tool's policy is kept")
			assert.Equal(t, "mia", doc["id"], "the record's identity is kept")
			again, againChanged, err := convert(out, tc.project, tc.complete)
			require.NoError(t, err)
			assert.False(t, againChanged, "C-19: a converted record holds no old-shape value and is left alone")
			assert.Equal(t, string(out), string(again), "C-19: the converted record is returned byte-identical")
		})
	}
	for _, tc := range dfdAgentKeptCases(t) {
		t.Run("left as it is: "+tc.name, func(t *testing.T) {
			before := bytes.Clone(tc.raw)
			out, changed, err := convert(tc.raw, project, tc.complete)
			if tc.noError {
				require.NoError(t, err, "a record with no Skill value is not an error")
			}
			assert.False(t, changed, "C-19: nothing is converted")
			assert.Equal(t, string(before), string(out), "test table row 69: the record is returned unchanged")
			assert.Equal(t, before, tc.raw, "the pure entry must not change its input bytes")
		})
	}
}

// ---- config.LoadConfig on files (C-19 step B, in the load) ----

func dfdLoadOneTrigger(t *testing.T, trigger dfdTrigger) {
	h := dfdHome(t)
	h.Write(t, upgradefix.ConfigRel, string(dfdDoc(t, trigger.edit)))
	writes := upgradefix.RecordWrites(t, h.Dir)

	cfg, err := config.LoadConfig(h.Path(upgradefix.ConfigRel))
	require.NoError(t, err, "config.LoadConfig converts the file it loads")
	require.NotNil(t, cfg)
	first := writes()
	assert.Equal(t, 1, dfdWriteCount(first, upgradefix.ConfigRel),
		"C-19: one load writes config.json once, as one write")
	assert.Empty(t, dfdOtherWrites(first),
		"C-19 and \"Lock order\": apart from config.json the load writes only the heal's own record %s", dfdKnownBuiltinsRel)
	assert.Empty(t, upgradefix.WriteProblems(first, upgradefix.WriteRules{}),
		"C-19: the one write is the whole conversion: a whole valid document with no old-shape value")
	stored := h.JSON(t, upgradefix.ConfigRel)
	assert.Empty(t, upgradefix.OldConfigValues(stored), "C-19: the stored file holds no old-shape value")
	assert.Equal(t, "allow", dfdGet(stored, "sandbox.tool_policies.Skill"), "C-19 step B: Skill = allow")
	assert.Equal(t, trigger.wantTrust(), dfdGet(stored, "sandbox.skill_trust"), "C-3: the trust word")
	for _, skill := range []string{dfdAlpha, dfdBeta} {
		assert.Equal(t, trigger.oldSkill, dfdGet(stored, "sandbox.skill_policies."+skill),
			"C-19 step B: installed skill %s takes the old global Skill value (%s)", skill, trigger.oldSkill)
	}

	_, err = config.LoadConfig(h.Path(upgradefix.ConfigRel))
	require.NoError(t, err)
	assert.Len(t, writes(), len(first), "C-19: a second load finds no old-shape value and writes nothing")
}

// dfdLoadNonTriggerCases hold Skill: allow and nothing old-shape. A conversion
// that read Skill: allow as an old global value would give each skill Allow; the
// spec gives a skill with no stored value Ask (C-2, ST-Q3 B).
func dfdLoadNonTriggerCases(t testing.TB) []dfdDocCase {
	t.Helper()
	return []dfdDocCase{
		{name: "Skill: allow alone", raw: dfdDoc(t, nil)},
		{name: "an empty trust value", raw: dfdDoc(t, dfdSet("", "sandbox", "skill_trust"))},
		{name: "tools.mcp.discovery.enabled alone", raw: dfdDoc(t, func(doc map[string]any) {
			upgradefix.Delete(doc, "sandbox", "skill_trust")
		})},
	}
}

func dfdLoadOneNonTrigger(t *testing.T, tc dfdDocCase) {
	h := dfdHome(t)
	h.Write(t, upgradefix.ConfigRel, string(tc.raw))
	writes := upgradefix.RecordWrites(t, h.Dir)

	_, err := config.LoadConfig(h.Path(upgradefix.ConfigRel))
	require.NoError(t, err)
	stored := h.JSON(t, upgradefix.ConfigRel)
	for _, skill := range []string{dfdAlpha, dfdBeta} {
		assert.NotEqual(t, "allow", dfdGet(stored, "sandbox.skill_policies."+skill),
			"C-19: Skill: allow alone is never read as an old global value, so skill %s is never Allow from the load (it gets Ask from the self-heal)", skill)
	}
	assert.Equal(t, "allow", dfdGet(stored, "sandbox.tool_policies.Skill"), "the Skill value is left as it was")
	assert.False(t, dfdHas(stored, "sandbox.tool_policies.mcp_github_*"),
		"C-18: a service gets its Ask key from the conversion only, and this file is not converted")
	assert.Empty(t, upgradefix.WriteProblems(writes(), upgradefix.WriteRules{}),
		"any write the load makes is one whole valid document")
}

func dfdLoadConfigOneWrite(t *testing.T) {
	t.Run("each old-shape trigger alone converts config.json in one write", func(t *testing.T) {
		for _, trigger := range dfdTriggers() {
			t.Run(trigger.name, func(t *testing.T) { dfdLoadOneTrigger(t, trigger) })
		}
	})
	t.Run("a file with no old-shape value is not converted", func(t *testing.T) {
		for _, tc := range dfdLoadNonTriggerCases(t) {
			t.Run(tc.name, func(t *testing.T) { dfdLoadOneNonTrigger(t, tc) })
		}
	})
}

// ---- skillperm.ConvertAgentRecords on files (C-19 step A) ----

func dfdConvertRecordsOneWrite(t *testing.T) {
	convert := upgradefix.ConvertAgentRecords(t)
	h := dfdHome(t)
	h.Write(t, upgradefix.MiaRel, string(dfdAgentRecord(t, "mia", "ask", nil)))
	h.Write(t, upgradefix.JimRel, string(dfdAgentRecord(t, "jim", "allow", nil)))
	h.Write(t, upgradefix.RayRel, string(dfdAgentRecord(t, "ray", "", nil)))
	rayBefore := h.Read(t, upgradefix.RayRel)
	writes := upgradefix.RecordWrites(t, h.Dir)

	converted, err := convert(h.Dir, agentstore.New(h.Dir))
	require.NoError(t, err)
	first := writes()
	paths := slices.Clone(upgradefix.WrittenPaths(first))
	slices.Sort(paths)
	assert.Equal(t, []string{upgradefix.JimRel, upgradefix.MiaRel}, paths,
		"C-19 step A: each record that holds a Skill value is written once, in one write, and no other record is written")
	assert.Empty(t, upgradefix.WriteProblems(first, upgradefix.WriteRules{}),
		"C-19: each write is one whole valid record with no old-shape value")
	assert.Len(t, converted, 2, "C-19 step A: the two converted records are reported")

	mia := h.JSON(t, upgradefix.MiaRel)
	assert.Empty(t, upgradefix.OldRecordValues(mia), "Mia's record holds no Skill value")
	assert.Equal(t, map[string]string{dfdAlpha: "ask", dfdBeta: "ask"}, dfdOverrides(mia),
		"C-19 step A: Skill ask becomes an ask override for each granted skill")
	jim := h.JSON(t, upgradefix.JimRel)
	assert.Empty(t, upgradefix.OldRecordValues(jim), "Jim's record holds no Skill value")
	assert.Empty(t, dfdOverrides(jim), "C-19 step A: an old Skill allow is removed and not copied")
	assert.Equal(t, rayBefore, h.Read(t, upgradefix.RayRel), "a record with no Skill value is not touched")

	again, err := convert(h.Dir, agentstore.New(h.Dir))
	require.NoError(t, err)
	assert.Empty(t, again, "C-19: records already converted hold no old-shape value and are left alone")
	assert.Len(t, writes(), len(first), "C-19: a second start writes nothing")
}

// ---- S-16: every row, through both real entries ----

type dfdS16Row struct {
	n                   int
	oldGlobal, oldAgent string // "absent" and "none": the value is not stored
	newGlobal, newAgent string
}

func dfdS16Rows() []dfdS16Row {
	return []dfdS16Row{
		{n: 1, oldGlobal: "allow", oldAgent: "none", newGlobal: "allow", newAgent: "none"},
		{n: 2, oldGlobal: "allow", oldAgent: "deny", newGlobal: "allow", newAgent: "deny"},
		{n: 3, oldGlobal: "ask", oldAgent: "allow", newGlobal: "ask", newAgent: "none"},
		{n: 4, oldGlobal: "deny", oldAgent: "none", newGlobal: "deny", newAgent: "none"},
		{n: 5, oldGlobal: "allow", oldAgent: "ask", newGlobal: "allow", newAgent: "ask"},
		{n: 6, oldGlobal: "absent", oldAgent: "allow", newGlobal: "ask", newAgent: "none"},
	}
}

func dfdS16(t *testing.T) {
	rows := dfdS16Rows()
	require.Len(t, rows, 6, "S-16 has six rows")
	for _, row := range rows {
		t.Run(fmt.Sprintf("S-16 row %d: global %s, Mia %s", row.n, row.oldGlobal, row.oldAgent), func(t *testing.T) {
			dfdRunS16(t, row)
		})
	}
}

func dfdRunS16(t *testing.T, row dfdS16Row) {
	convert := upgradefix.ConvertAgentRecords(t)
	h := dfdHome(t)
	cfg := upgradefix.ParseObject(t, "old config", []byte(upgradefix.OldConfig))
	if row.oldGlobal == "absent" {
		upgradefix.Delete(cfg, "sandbox", "tool_policies", "Skill")
	} else {
		upgradefix.Set(cfg, row.oldGlobal, "sandbox", "tool_policies", "Skill")
	}
	h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, cfg))
	agentSkill := row.oldAgent
	if agentSkill == "none" {
		agentSkill = ""
	}
	h.Write(t, upgradefix.MiaRel, string(dfdRecord(t, agentSkill, nil)))
	writes := upgradefix.RecordWrites(t, h.Dir)

	_, err := convert(h.Dir, agentstore.New(h.Dir))
	require.NoError(t, err)
	_, err = config.LoadConfig(h.Path(upgradefix.ConfigRel))
	require.NoError(t, err)

	stored := h.JSON(t, upgradefix.ConfigRel)
	mia := h.JSON(t, upgradefix.MiaRel)
	for _, skill := range []string{dfdAlpha, dfdBeta} {
		assert.Equal(t, row.newGlobal, dfdGet(stored, "sandbox.skill_policies."+skill),
			"S-16 row %d: skill %s's global permission", row.n, skill)
		if row.newAgent == "none" {
			assert.NotContains(t, dfdOverrides(mia), skill, "S-16 row %d: Mia has no override for %s", row.n, skill)
		} else {
			assert.Equal(t, row.newAgent, dfdOverrides(mia)[skill], "S-16 row %d: Mia's override for %s", row.n, skill)
		}
	}
	assert.Empty(t, upgradefix.OldRecordValues(mia), "S-16 row %d: Mia's record holds no Skill tool value", row.n)
	assert.Equal(t, "allow", dfdGet(stored, "sandbox.tool_policies.Skill"), "S-16 row %d: config.json holds Skill: allow", row.n)
	assert.Empty(t, upgradefix.OldConfigValues(stored), "S-16 row %d: config.json holds no old-shape value", row.n)

	wantMiaWrites := 0
	if agentSkill != "" {
		wantMiaWrites = 1
	}
	assert.Equal(t, wantMiaWrites, dfdWriteCount(writes(), upgradefix.MiaRel),
		"S-16 row %d: Mia's record is written once when it held a Skill value and not at all otherwise (translation, not backfill)", row.n)
	assert.Equal(t, 1, dfdWriteCount(writes(), upgradefix.ConfigRel), "S-16 row %d: config.json is written once", row.n)
}

// ---- instrument: the fixtures and helpers above could fail ----

func dfdInstrument(t *testing.T) {
	t.Run("every trigger document holds the old-shape value it is named for", func(t *testing.T) {
		for _, trigger := range dfdTriggers() {
			doc := dfdParse(t, trigger.name, dfdDoc(t, trigger.edit))
			assert.NotEmpty(t, upgradefix.OldConfigValues(doc), "the document for %q must hold an old-shape value", trigger.name)
		}
	})
	t.Run("no non-trigger document holds an old-shape value", func(t *testing.T) {
		docs := append(dfdNonTriggerDocs(t), dfdLoadNonTriggerCases(t)...)
		docs = append(docs, dfdDocCase{name: "the base document", raw: dfdDoc(t, nil)})
		for _, doc := range docs {
			assert.Empty(t, upgradefix.OldConfigValues(dfdParse(t, doc.name, doc.raw)), "%q must be new shape", doc.name)
		}
	})
	t.Run("every Dataset D7 document holds the switches of its row", func(t *testing.T) {
		for _, row := range dfdLevelRows() {
			doc := dfdParse(t, row.name, dfdLevelDoc(t, row))
			assert.Equal(t, row.compress, dfdGet(doc, "tools.manifest.compressed"), "%s: compressed", row.name)
			assert.Equal(t, row.preview, dfdGet(doc, "tools.manifest.preview_all_lazy"), "%s: preview_all_lazy", row.name)
			assert.Equal(t, row.discovery, dfdGet(doc, "tools.mcp.discovery.enabled"), "%s: discovery", row.name)
			if row.deferred == nil {
				assert.False(t, dfdHas(doc, "tools.mcp.servers.github.deferred"), "%s: deferred is absent", row.name)
			} else {
				assert.Equal(t, row.deferred, dfdGet(doc, "tools.mcp.servers.github.deferred"), "%s: deferred", row.name)
			}
		}
	})
	t.Run("the record builder and the record detector agree", func(t *testing.T) {
		for _, value := range []string{"ask", "deny", "allow"} {
			assert.Equal(t, []string{"tools.builtin.policies.Skill"},
				upgradefix.OldRecordValues(dfdParse(t, "record", dfdRecord(t, value, nil))), "a record with Skill %s holds the old-shape value", value)
		}
		assert.Empty(t, upgradefix.OldRecordValues(dfdParse(t, "record", dfdRecord(t, "", map[string]string{dfdAlpha: "ask"}))),
			"a record with overrides and no Skill value is new shape")
		assert.Equal(t, map[string]string{dfdAlpha: "ask"},
			dfdOverrides(dfdParse(t, "record", dfdRecord(t, "", map[string]string{dfdAlpha: "ask"}))), "the override reader sees a stored override")
	})
	t.Run("dfdOtherWrites reports a stray file and lets the heal's own record through", func(t *testing.T) {
		writes := []upgradefix.WriteRecord{
			{N: 1, Path: upgradefix.ConfigRel}, {N: 2, Path: dfdKnownBuiltinsRel},
			{N: 3, Path: "entities/agents/mia.json"}, {N: 4, Path: "system/skill-snapshot.json"},
		}
		assert.Equal(t, []string{"entities/agents/mia.json", "system/skill-snapshot.json"}, dfdOtherWrites(writes),
			"positive control: any path but the two allowed ones is reported")
		assert.Empty(t, dfdOtherWrites(writes[:2]), "negative control: config.json and the known-built-ins record alone report nothing")
	})
	t.Run("the dotted-path helpers tell present from absent", func(t *testing.T) {
		doc := dfdParse(t, "doc", []byte(`{"a":{"b":false,"c":null},"d":"x"}`))
		assert.True(t, dfdHas(doc, "a.b"), "a false value is present")
		assert.True(t, dfdHas(doc, "a.c"), "a null value is present")
		assert.False(t, dfdHas(doc, "a.z"), "a missing member is absent")
		assert.False(t, dfdHas(doc, "z.b"), "a missing parent is absent")
		assert.True(t, dfdHas(doc, "d"), "a top-level member is present")
		assert.Equal(t, false, dfdGet(doc, "a.b"))
	})
}
