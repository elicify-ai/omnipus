//go:build goolm && stdjson

package gateway

// C-21 (per-agent Skill tool value) removes the stored Skill override from
// every core-agent seed. FR-026 / US-3 AS6 keep Judge and Plan Supervisor's
// Tools tabs read-only; C-4 keeps their skill-permission writes at HTTP 403.
// These are not a claim that either agent is unable to invoke an allowed skill.
// Oracle: docs/internal/specs/skills-tools-redesign-spec.md, those clauses.
// Independent CHECK owns the seed/guard verdict. The later audit4 brief also
// commissions author-side single/paired guard probes; those do not replace CHECK.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"
	"github.com/stretchr/testify/require"
)

func TestLockedSystemAgents_SkillOverridesReadOnlyAndNoSkillToolPolicy(t *testing.T) {
	t.Run("instrument raw record reader sees a stored Skill allow", func(t *testing.T) {
		home := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(home, "entities", "agents"), 0o755))
		// A deliberately old-shape fixture, not a production mutation: the same
		// observer used below must not hide a Skill member when one exists.
		fixture := []byte(`{"id":"reader-witness","tools":{"builtin":{"policies":{"Skill":"allow","read_file":"deny"}}}}`)
		require.NoError(t, os.WriteFile(agentrecord.Path(home, "reader-witness"), fixture, 0o600))
		require.Equal(t, map[string]any{"Skill": "allow", "read_file": "deny"},
			agentrecord.Policies(t, home, "reader-witness", agentrecord.Builtin),
			"instrument: the observer sees the exact forbidden Skill member and its sibling")
	})

	t.Run("editable control accepts the same skills-only envelope", func(t *testing.T) {
		api := buildExecutorTestAPI(t)
		installPlanSkillFixture(t, api.homePath)
		grantPlanSkill(t, api, "test-agent")
		w := putAgentSkills(t, api, "test-agent", `{"policies":{"plan":"deny"}}`)
		require.Equal(t, http.StatusOK, w.Code, "C-4: a valid editable-agent skill update succeeds: %s", w.Body.String())
		require.Equal(t, map[string]any{"plan": "deny"},
			agentrecord.Policies(t, api.homePath, "test-agent", agentrecord.Skills),
			"instrument: the same request can really write the per-skill map, not only return a success code")
		entries := readAgentToolsSkills(t, api, "test-agent")
		require.Len(t, entries, 1, "C-4: exactly the one granted plan skill is returned")
		entry, ok := entries[0].(map[string]any)
		require.True(t, ok, "C-4: the skill entry is an object")
		require.Equal(t, "plan", entry["key"], "C-4: the stored override belongs to plan")
		require.Equal(t, "deny", entry["configured_policy"], "C-4: GET returns the stored Deny override")
	})

	for _, id := range []string{"judge", "plansupervisor"} {
		t.Run(id+" has no Skill override and refuses a skill-permission write", func(t *testing.T) {
			api := newSeededJudgeAPI(t) // Real SeedConfig and real entity store, for both roles.
			installPlanSkillFixture(t, api.homePath)
			cfg := api.agentLoop.GetConfig()
			var seeded *config.AgentConfig
			for i := range cfg.Agents.List {
				candidate := &cfg.Agents.List[i]
				if candidate.ID == id {
					seeded = candidate
					break
				}
			}
			require.NotNil(t, seeded, "instrument: the real fresh seed contains %s", id)
			require.Equal(t, config.AgentTypeSystem, seeded.Type, "instrument: test the actual hidden system role, not an ordinary built-in")
			require.True(t, seeded.Locked, "FR-026: the named system role remains locked")
			require.NotNil(t, seeded.Tools, "instrument: the seed carries real tool settings")
			require.NotEmpty(t, seeded.Tools.Builtin.Policies, "instrument: inspect a populated seed policy map")
			require.NotContains(t, seeded.Tools.Builtin.Policies, "Skill",
				"C-21: the %s seed must not hold any per-agent Skill entry, including Allow", id)
			stored := agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)
			require.NotEmpty(t, stored, "instrument: the real seeded entity has persisted tool policies")
			require.NotContains(t, stored, "Skill", "C-21: no Skill entry is persisted for freshly seeded %s", id)
			beforeSkills := agentrecord.Policies(t, api.homePath, id, agentrecord.Skills)
			require.NotEqual(t, "deny", beforeSkills["plan"], "instrument: the attempted plan Deny would change %s, not merely repeat its stored override", id)

			beforeRecord, err := os.ReadFile(agentrecord.Path(api.homePath, id))
			require.NoError(t, err)
			beforeConfig, err := os.ReadFile(filepath.Join(api.homePath, "config.json"))
			require.NoError(t, err)
			beforeRoster, err := json.Marshal(api.agentLoop.GetConfig().Agents.List)
			require.NoError(t, err)

			w := putAgentSkills(t, api, id, `{"policies":{"plan":"deny"}}`)
			require.Equal(t, http.StatusForbidden, w.Code,
				"FR-026 / C-4: %s skill-permission settings stay read-only (403), not editable: %s", id, w.Body.String())

			afterRecord, err := os.ReadFile(agentrecord.Path(api.homePath, id))
			require.NoError(t, err)
			require.Equal(t, beforeRecord, afterRecord, "FR-026: refused %s write leaves its complete stored record byte-identical", id)
			afterConfig, err := os.ReadFile(filepath.Join(api.homePath, "config.json"))
			require.NoError(t, err)
			require.Equal(t, beforeConfig, afterConfig, "FR-026: refused %s write changes no shared config setting", id)
			afterRoster, err := json.Marshal(api.agentLoop.GetConfig().Agents.List)
			require.NoError(t, err)
			require.Equal(t, beforeRoster, afterRoster, "FR-026: refused %s write changes no live agent setting", id)
		})
	}
}
