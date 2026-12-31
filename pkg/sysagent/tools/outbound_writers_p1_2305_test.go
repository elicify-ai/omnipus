package systools_test

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

func TestP12305OutboundNativeWritersPersistAllow(t *testing.T) {
	const outbound = "set_channel_outbound"
	for _, id := range []string{"subject", "omnipus"} {
		t.Run("set_agent_permissions_"+id, func(t *testing.T) {
			deps, _, before, permission := l1WU2PermissionFixture(t, id)
			require.NotEqual(t, config.ToolPolicyAllow, before.Agent.Tools.Builtin.Policies[outbound])
			result := permission.Execute(context.Background(), map[string]any{
				"id": id, "revision": before.Revision,
				"tool_policy_changes": map[string]any{"set": map[string]any{outbound: "allow"}},
			})
			require.False(t, result.IsError, "set_agent_permissions must accept Allow: %s", result.ForLLM)
			state, err := agentstore.New(deps.Home).ReadState(id)
			require.NoError(t, err)
			require.NotNil(t, state.Agent.Tools)
			require.Equal(t, config.ToolPolicyAllow, state.Agent.Tools.Builtin.Policies[outbound], "fresh entity read")
		})
	}
	t.Run("create_agent", func(t *testing.T) {
		deps, _ := newTestDepsWithRealSave(t)
		t.Setenv("OMNIPUS_HOME", deps.Home)
		args := createNativeArgs("Outbound policy fixture")
		args["tool_policy_changes"] = map[string]any{"set": map[string]any{outbound: "allow"}}
		result := systools.NewAgentCreateTool(deps).Execute(context.Background(), args)
		require.False(t, result.IsError, "create_agent must accept Allow: %s", result.ForLLM)
		id, ok := parseSuccess(t, result.ForLLM)["id"].(string)
		require.True(t, ok)
		require.NotEmpty(t, id)
		state, err := agentstore.New(deps.Home).ReadState(id)
		require.NoError(t, err)
		require.NotNil(t, state.Agent.Tools)
		require.Equal(t, config.ToolPolicyAllow, state.Agent.Tools.Builtin.Policies[outbound], "fresh entity read")
		require.Equal(t, config.ToolPolicyDeny, state.Agent.Tools.Builtin.Policies["create_agent"], "connector Allow does not open the management family")
	})
}
