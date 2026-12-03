//go:build goolm && stdjson

package gateway

// Test 71, package import and seeds. The oracle is in
// agent_writers_skill_tool_value_red_test.go (spec C-21 row "per-agent Skill tool
// value", "Package import" paragraph, and test table row 71):
//   - a package agent's Skill ask or deny is translated over the skills the import
//     keeps (the skills named by the package that are installed here): each kept
//     skill without its own override in the package gets that value;
//   - Skill allow is dropped;
//   - the imported record never holds Skill, and an Ask or Deny is never dropped;
//   - a new-shape package without Skill imports unchanged;
//   - no seed writes a per-agent Skill value (NM-03).
//
// Not covered, by design: an old package with Skill ask or deny and NO kept skill
// (Q-IMPORT-NOKEPT). The paragraph says both "an Ask or Deny is never dropped" and
// "over the skills the import keeps", which cannot both hold when nothing is kept;
// the spec gives no outcome, so no row asserts one.

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"

	"github.com/stretchr/testify/require"
)

// swImportCase is one package: the per-agent Skill value it carries (empty: a
// new-shape package), the skills it names, its own per-skill overrides, and the
// per-skill overrides the imported record must hold.
type swImportCase struct {
	name   string
	skill  string
	grants []string
	own    map[string]any
	want   map[string]any
}

// The harness installs alpha-skill and beta-skill; gone-skill is installed nowhere.
var swImportCases = []swImportCase{
	{
		name:   "a new-shape package without Skill imports unchanged",
		grants: []string{"alpha-skill", "beta-skill"},
		want:   map[string]any{},
	},
	{
		name:   "Skill ask becomes ask for each kept skill",
		skill:  "ask",
		grants: []string{"alpha-skill", "beta-skill"},
		want:   map[string]any{"alpha-skill": "ask", "beta-skill": "ask"},
	},
	{
		name:   "Skill deny becomes deny for each kept skill",
		skill:  "deny",
		grants: []string{"alpha-skill", "beta-skill"},
		want:   map[string]any{"alpha-skill": "deny", "beta-skill": "deny"},
	},
	{
		name:   "a kept skill with its own override in the package keeps that override",
		skill:  "deny",
		grants: []string{"alpha-skill", "beta-skill"},
		own:    map[string]any{"alpha-skill": "allow"},
		want:   map[string]any{"alpha-skill": "allow", "beta-skill": "deny"},
	},
	{
		name:   "Skill allow is dropped and adds no per-skill value",
		skill:  "allow",
		grants: []string{"alpha-skill", "beta-skill"},
		want:   map[string]any{},
	},
	{
		name:   "only the skills the import keeps get the value",
		skill:  "ask",
		grants: []string{"alpha-skill", "gone-skill"},
		want:   map[string]any{"alpha-skill": "ask"},
	},
}

// swPackageRecord is the package's agent record for a case: a Main agent whose
// tools member carries read_file deny (a marker that proves the package's tool
// map reaches the imported record), the case's Skill value when it has one, and
// its own per-skill overrides.
func swPackageRecord(c swImportCase) map[string]any {
	rec := mainRecord(specSourceID, "Writer", "Drafts")
	rec["skills"] = c.grants
	policies := map[string]any{"read_file": "deny"}
	if c.skill != "" {
		policies["Skill"] = c.skill
	}
	toolsMember := map[string]any{"builtin": map[string]any{"policies": policies}}
	if c.own != nil {
		toolsMember["skills"] = map[string]any{"policies": c.own}
	}
	rec["tools"] = toolsMember
	return rec
}

// swImportRows: package import through the real routes (upload, then confirmed
// New-mode apply), reading the stored record of the created agent.
func swImportRows(t *testing.T) {
	for _, c := range swImportCases {
		t.Run(c.name, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			packageT5.Reload = func() (bool, error) { return true, nil }
			swInstallSkill(t, api.homePath, "alpha-skill")
			swInstallSkill(t, api.homePath, "beta-skill")
			ws := createWorkspaceViaAPI(t, api, "Research", "notes")

			pkg := buildAgentPackage(t, specSourceID, "Writer", swPackageRecord(c), []byte("Answer in rhyme.\n"), nil, 0)
			prev := stageUpload(t, api, pkg)
			got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
			require.Equal(t, http.StatusOK, got.Code, "%s: the import must succeed; body=%s", c.name, got.Body)
			res := decodeResult(t, got.Body)
			require.Len(t, res.Created, 1, "%s: one agent is created", c.name)
			id := res.Created[0].NewId

			require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
				"%s: instrument: the package's own tool map reached the imported record, so the Skill claims below are about a real import", c.name)
			swRequireNoSkill(t, api.homePath, id, c.name)
			require.Equal(t, c.want, agentrecord.Policies(t, api.homePath, id, agentrecord.Skills),
				"%s: the imported record holds exactly these per-skill overrides", c.name)
		})
	}
}

// swSeedRows: no seed writes a per-agent Skill value (C-21 row, NM-03).
func swSeedRows(t *testing.T) {
	t.Run("the seeded roster and the create seed hold no Skill value", func(t *testing.T) {
		cfg := config.DefaultConfig()
		require.True(t, coreagent.SeedConfig(cfg), "setup: a fresh config seeds the roster")
		require.NotEmpty(t, cfg.Agents.List, "instrument: the roster is seeded, so the sweep below looks at agents")
		withTools := 0
		for _, a := range cfg.Agents.List {
			if a.Tools == nil {
				continue
			}
			withTools++
			_, has := a.Tools.Builtin.Policies["Skill"]
			require.Falsef(t, has, "the seed of %s holds a per-agent Skill value (%v); no seed writes one (C-21 row, NM-03)",
				a.ID, a.Tools.Builtin.Policies["Skill"])
		}
		require.Positive(t, withTools, "instrument: at least one seeded agent carries a tool map")
		custom := coreagent.NewCustomAgentToolsCfg()
		require.NotEmpty(t, custom.Builtin.Policies, "instrument: the create seed carries a tool map")
		_, has := custom.Builtin.Policies["Skill"]
		require.False(t, has, "the create seed holds a per-agent Skill value; no seed writes one (C-21 row, NM-03)")
	})
	t.Run("a real start of a folder that holds only user content stores no Skill value in any agent record", func(t *testing.T) {
		nsGuardProcess(t)
		h := nsSeedUserContent(t)
		nsBoot(t, h.Dir)
		files := swRecordFiles(t, h.Dir)
		require.Contains(t, files, "mia.json", "instrument: the start stored the seeded roster")
		populated := 0
		for _, file := range files {
			id := file[:len(file)-len(".json")]
			policies := agentrecord.Policies(t, h.Dir, id, agentrecord.Builtin)
			if len(policies) > 0 {
				populated++
			}
			_, has := policies["Skill"]
			require.Falsef(t, has, "the start stored a per-agent Skill value (%v) in %s; no seed writes one (C-21 row, NM-03)",
				policies["Skill"], file)
		}
		require.Positive(t, populated, "instrument: at least one stored record carries a tool map, so the sweep read real policy maps")
	})
}
