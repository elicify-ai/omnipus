package systools_test

// FR-037 / T-10 R15/R16: the existing permission tool, entity store and
// revision guard remain real. Expected Q7 refusal text comes from the spec.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestQ7T35_PermissionToolPersistsAllow(t *testing.T) {
	for _, id := range []string{"subject", "omnipus"} {
		t.Run(id, func(t *testing.T) {
			_, store, before, permission := l1WU2PermissionFixture(t, id)
			result := permission.Execute(context.Background(), map[string]any{
				"id": id, "revision": before.Revision,
				"tool_policy_changes": map[string]any{"set": map[string]any{"set_channel_outbound": "allow"}},
			})
			require.False(t, result.IsError, "#2305 §6: outbound Allow is accepted: %s", result.ForLLM)
			var body map[string]any
			require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &body))
			_, hasError := body["error"]
			require.False(t, hasError, "a saved change carries no error: %s", result.ForLLM)
			after, err := store.ReadState(id)
			require.NoError(t, err)
			require.Equal(t, after.Revision, body["revision"], "the answer carries the new revision")
			require.Equal(t, config.ToolPolicyAllow, after.Agent.Tools.Builtin.Policies["set_channel_outbound"])
		})
	}
}

func TestQ7T35_PermissionToolStoresApplicableAskDenyAndClearsToInheritance(t *testing.T) {
	for _, tc := range []struct {
		id, policy string
		refuse     bool
	}{
		{"subject", "ask", false}, {"subject", "deny", false},
		{"omnipus", "deny", false}, {"omnipus", "ask", true},
	} {
		t.Run(tc.id+"_"+tc.policy, func(t *testing.T) {
			_, store, before, permission := l1WU2PermissionFixture(t, tc.id)
			result := permission.Execute(context.Background(), map[string]any{
				"id": tc.id, "revision": before.Revision,
				"tool_policy_changes": map[string]any{"set": map[string]any{"set_channel_outbound": tc.policy}},
			})
			after, err := store.ReadState(tc.id)
			require.NoError(t, err)
			if tc.refuse {
				require.True(t, result.IsError)
				require.Contains(t, result.ForLLM, "OMNIPUS_PER_AGENT_ASK", "T-10 R16: preserve existing Omnipus Ask refusal")
				var body struct {
					Error struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &body))
				message := strings.ToLower(body.Error.Message)
				require.Contains(t, message, "clear the entry", "S-39 row 16: name the supported recovery action")
				require.Contains(t, message, "inherit", "S-39 row 16: removing the entry restores inheritance")
				require.Regexp(t, `global[^.\n]*(not\s+[^a-z]*deny|non-deny)`, message, "S-39 row 16: clearing cannot override global Deny")
				require.Equal(t, before, after)
				return
			}
			require.False(t, result.IsError, "FR-037: applicable Ask/Deny is saved: %s", result.ForLLM)
			require.Equal(t, config.ToolPolicy(tc.policy), after.Agent.Tools.Builtin.Policies["set_channel_outbound"])
			cleared := permission.Execute(context.Background(), map[string]any{
				"id": tc.id, "revision": after.Revision,
				"tool_policy_changes": map[string]any{"remove": []any{"set_channel_outbound"}},
			})
			require.False(t, cleared.IsError, "FR-037: removing the override is the supported way to inherit: %s", cleared.ForLLM)
			state, err := store.ReadState(tc.id)
			require.NoError(t, err)
			_, present := state.Agent.Tools.Builtin.Policies["set_channel_outbound"]
			require.False(t, present, "a clear never writes Ask in its place")
		})
	}
}
