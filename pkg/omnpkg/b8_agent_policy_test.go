package omnpkg

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// Only the real compositor is supplied: no test-side resolver/ranking table.
func b8PolicyResolver(overrides map[string]config.ToolPolicy) func(map[string]config.ToolPolicy, string) string {
	global := map[string]config.ToolPolicy{
		"read_file": "allow", "write_file": "allow", "mcp_local_read": "allow", "set_channel_outbound": "allow",
	}
	for name, policy := range overrides {
		global[name] = policy
	}
	return tools.EffectivePolicyForAgentLayer(tools.ToolPolicyCfg{GlobalPolicies: global})
}

func b8PolicyRecord(policies map[string]config.ToolPolicy) config.AgentConfig {
	return config.AgentConfig{ID: "w1", Name: "Writer", Type: "custom", Tools: &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{Policies: policies}}}
}

// B8R-08a: literal effective-policy 3x3 matrix plus the original wildcard,
// ceiling, carried-tool and renamed-MCP inventory. Outputs are NOT read from
// mapPolicies, production agentFieldRules, or the real resolver as oracles.
func TestB8AgentReplace_PolicyMatrix(t *testing.T) {
	type policies = map[string]config.ToolPolicy
	cases := []struct {
		name, tool, want       string
		target, bundle, global policies
	}{
		{name: "deny_deny", tool: "read_file", target: policies{"read_file": "deny"}, bundle: policies{"read_file": "deny"}, want: "deny"},
		{name: "deny_ask", tool: "read_file", target: policies{"read_file": "deny"}, bundle: policies{"read_file": "ask"}, want: "deny"},
		{name: "deny_allow", tool: "read_file", target: policies{"read_file": "deny"}, bundle: policies{"read_file": "allow"}, want: "deny"},
		{name: "ask_deny", tool: "read_file", target: policies{"read_file": "ask"}, bundle: policies{"read_file": "deny"}, want: "deny"},
		{name: "ask_ask", tool: "read_file", target: policies{"read_file": "ask"}, bundle: policies{"read_file": "ask"}, want: "ask"},
		{name: "ask_allow", tool: "read_file", target: policies{"read_file": "ask"}, bundle: policies{"read_file": "allow"}, want: "ask"},
		{name: "allow_deny", tool: "read_file", target: policies{"read_file": "allow"}, bundle: policies{"read_file": "deny"}, want: "deny"},
		{name: "allow_ask", tool: "read_file", target: policies{"read_file": "allow"}, bundle: policies{"read_file": "ask"}, want: "ask"},
		{name: "allow_allow", tool: "read_file", target: policies{"read_file": "allow"}, bundle: policies{"read_file": "allow"}, want: "allow"},
		{name: "target_absent_ceiling_ask", tool: "read_file", bundle: policies{"read_file": "allow"}, global: policies{"read_file": "ask"}, want: "ask"},
		{name: "bundle_absent", tool: "read_file", target: policies{"read_file": "deny"}, want: "deny"},
		{name: "both_absent_ceiling_ask", tool: "read_file", global: policies{"read_file": "ask"}, want: "ask"},
		{name: "unknown_carried_tool", tool: "mcp_new_read", target: policies{"mcp_*": "deny"}, bundle: policies{"mcp_new_read": "ask"}, want: "deny"},
		{name: "outbound_allow_stays_allow", tool: "set_channel_outbound", target: policies{"set_channel_outbound": "allow"}, bundle: policies{"set_channel_outbound": "allow"}, want: "allow"},
		{name: "renamed_mcp", tool: "mcp_local_read", target: policies{"mcp_local_*": "deny"}, bundle: policies{"mcp_local_read": "ask"}, want: "deny"},
		{name: "wildcard_deny_exact_ask", tool: "mcp_local_read", target: policies{"mcp_*": "deny"}, bundle: policies{"mcp_local_read": "ask"}, want: "deny"},
		{name: "wildcard_ask_exact_allow", tool: "mcp_local_read", target: policies{"mcp_*": "ask"}, bundle: policies{"mcp_local_read": "allow"}, want: "ask"},
		{name: "exact_deny_bundle_wildcard", tool: "mcp_local_read", target: policies{"mcp_local_read": "deny"}, bundle: policies{"mcp_*": "allow"}, want: "deny"},
		{name: "global_ceiling_deny", tool: "read_file", target: policies{"read_file": "allow"}, bundle: policies{"read_file": "allow"}, global: policies{"read_file": "deny"}, want: "deny"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := policies{"write_file": "deny"} // target-only entry must survive.
			for k, v := range tc.target {
				local[k] = v
			}
			target, bundle := b8PolicyRecord(local), b8PolicyRecord(tc.bundle)
			beforeTarget, err := json.Marshal(target)
			require.NoError(t, err)
			beforeBundle, err := json.Marshal(bundle)
			require.NoError(t, err)
			data, err := json.Marshal(bundle)
			require.NoError(t, err)
			_, present, err := decodeAgentRecord(data, "w1")
			require.NoError(t, err)
			effective := b8PolicyResolver(tc.global)
			known := []string{"read_file", "write_file", "mcp_local_read", "set_channel_outbound"}
			got, err := replaceAgentRecord(target, bundle, present, effective, known)
			require.NoError(t, err)
			require.NotNil(t, got.Tools)
			require.Equal(t, tc.want, effective(got.Tools.Builtin.Policies, tc.tool), "B8R-08a literal target-relative oracle")
			require.Equal(t, config.ToolPolicyDeny, got.Tools.Builtin.Policies["write_file"], "retained target-only entry")
			afterTarget, err := json.Marshal(target)
			require.NoError(t, err)
			afterBundle, err := json.Marshal(bundle)
			require.NoError(t, err)
			require.Equal(t, beforeTarget, afterTarget, "pure replacement does not alias/mutate target")
			require.Equal(t, beforeBundle, afterBundle, "pure replacement does not mutate bundle")
		})
	}
}
