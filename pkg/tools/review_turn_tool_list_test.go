package tools

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
)

// The review turn is the seeded Judge. Its provider request receives the
// tool list returned by FilterToolsByPolicy (the same filter the turn loop
// uses). The ordinary turn is Mia. Both rows start from the same complete
// catalog, so a tool missing from one list was removed by policy.
func TestReviewTurnToolListRefusesWrites(t *testing.T) {
	cfg := config.DefaultConfig()
	require.True(t, coreagent.SeedConfig(cfg), "seeding the built-in agents must modify a fresh config")
	catalog := GeneralBuiltinMetadata()
	catalogNames := make(map[string]bool, len(catalog))
	for _, tool := range catalog {
		catalogNames[tool.Name()] = true
	}
	for _, name := range []string{"read_file", "list_directory", "write_file", "edit_file", "append_file", "bash"} {
		require.Truef(t, catalogNames[name], "the catalog must contain %q before the policy filter runs", name)
	}

	judgeCfg, judgeType := BuildFallbackPolicyCfg(cfg, string(coreagent.IDJudge))
	require.Equal(t, string(config.AgentTypeSystem), judgeType)
	reviewTools, reviewPolicies := FilterToolsByPolicy(catalog, judgeType, judgeCfg)
	reviewNames := make(map[string]bool, len(reviewTools))
	for _, tool := range reviewTools {
		reviewNames[tool.Name()] = true
	}
	for _, name := range []string{"read_file", "list_directory"} {
		require.Truef(t, reviewNames[name], "review turn must keep read tool %q; policies=%v", name, reviewPolicies)
	}
	for _, name := range []string{"write_file", "edit_file", "append_file", "bash"} {
		require.Falsef(t, reviewNames[name], "review turn tool list must not offer %q; policy=%q", name, reviewPolicies[name])
	}

	ordinaryCfg, ordinaryType := BuildFallbackPolicyCfg(cfg, string(coreagent.IDMia))
	require.Equal(t, string(config.AgentTypeCore), ordinaryType)
	ordinaryTools, ordinaryPolicies := FilterToolsByPolicy(catalog, ordinaryType, ordinaryCfg)
	ordinaryNames := make(map[string]bool, len(ordinaryTools))
	for _, tool := range ordinaryTools {
		ordinaryNames[tool.Name()] = true
	}
	for _, name := range []string{"read_file", "write_file", "edit_file", "append_file", "bash"} {
		require.Truef(t, ordinaryNames[name], "ordinary turn must offer %q; policy=%q", name, ordinaryPolicies[name])
	}
}
