package coreagent_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestCreateImageExistingInstallInheritsPermissionsAndKeepsSavedDenials(t *testing.T) {
	const tool, main = "create_image", "picture-main"
	const omnipus = string(coreagent.IDOmnipus)
	roster := []struct {
		id   string
		kind config.AgentType
		want string
	}{
		{main, config.AgentTypeCustom, "allow"},
		{string(coreagent.IDWorker), config.AgentTypeWorker, "allow"},
		{string(coreagent.IDJudge), config.AgentTypeSystem, "deny"},
		{string(coreagent.IDPlanSupervisor), config.AgentTypeSystem, "deny"},
		{omnipus, config.AgentTypeCore, "allow"},
	}
	known := map[string]struct{}{}
	for _, name := range coreagent.AllStaticToolNames() {
		known[name] = struct{}{}
	}
	require.Contains(t, known, tool, "the new tool must be in the boot catalog")
	for _, tc := range []struct {
		name      string
		savedDeny bool
	}{
		{name: "missing permissions inherit on start"},
		{name: "saved denials survive start", savedDeny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			priorCeiling := make(map[string]string, len(cfg.Sandbox.ToolPolicies))
			for name, policy := range cfg.Sandbox.ToolPolicies {
				if name != tool {
					priorCeiling[name] = policy
				}
			}
			cfg.Sandbox.ToolPolicies = priorCeiling
			saved := make([]config.AgentConfig, 0, len(roster))
			for _, row := range roster {
				policies := map[string]config.ToolPolicy{"read_file": config.ToolPolicyAllow}
				if tc.savedDeny && (row.id == main || row.id == omnipus) {
					policies[tool] = config.ToolPolicyDeny
				}
				saved = append(saved, config.AgentConfig{
					ID: row.id, Type: row.kind,
					Tools: &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{Policies: policies}},
				})
			}
			cfg.Agents.List = saved

			assertPolicies := func(start string) {
				t.Helper()
				assert.Equal(t, "allow", cfg.Sandbox.ToolPolicies[tool], "%s: installed global permission", start)
				for _, row := range roster {
					ac := l1WU2SeededAgent(t, cfg, row.id)
					want := row.want
					if tc.savedDeny && (row.id == main || row.id == omnipus) {
						want = "deny"
						require.NotNil(t, ac.Tools)
						assert.Equal(t, config.ToolPolicyDeny, ac.Tools.Builtin.Policies[tool], "%s: %s keeps its saved denial", start, row.id)
					}
					policy, kind := tools.BuildFallbackPolicyCfg(cfg, row.id)
					assert.Equal(t, string(row.kind), kind, "%s: role of %s", start, row.id)
					assert.Equal(t, want, tools.ResolveEffectivePolicy(policy, tool), "%s: effective picture permission for %s", start, row.id)
				}
			}

			require.Contains(t, config.ReconcileToolPolicyCeiling(cfg, known), tool+"=allow", "start adds the missing global permission")
			coreagent.SeedConfig(cfg)
			assertPolicies("first start")
			first, err := json.Marshal([]any{cfg, cfg.Agents.List})
			require.NoError(t, err)

			assert.Empty(t, config.ReconcileToolPolicyCeiling(cfg, known), "second start adds no global permissions")
			assert.False(t, coreagent.SeedConfig(cfg), "second start needs no seed changes")
			assertPolicies("second start")
			second, err := json.Marshal([]any{cfg, cfg.Agents.List})
			require.NoError(t, err)
			assert.Equal(t, first, second, "second start leaves the config and saved roster unchanged")
		})
	}
}
