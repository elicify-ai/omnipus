package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// R-S4 / security S4 / FR-037: both create request policy forms must use the
// same policy writer guard as update (Allow/Ask/Deny). The registered route
// and its auth/validation middleware remain real, as do entity persistence
// and live publication.
func TestQ7FollowupS4_RegisteredCreateStoresAllowAskAndDeny(t *testing.T) {
	for _, form := range []string{"sparse", "complete"} {
		for _, policy := range []string{"allow", "ask", "deny"} {
			t.Run(form+"_"+policy, func(t *testing.T) {
				f := q7PolicyFixture(t)
				// Production gateway_boot registers the exact collection route in
				// addition to rest.go's slash subtree; retain both, without a redirect.
				f.mux.Handle("/api/v1/agents", f.api.withAuth(f.api.HandleAgents))
				store := agentstore.New(f.f1277.home)
				body := map[string]any{"type": "Main", "name": "Q7 create policy probe", "soul": "A test colleague."}
				if form == "sparse" {
					body["tool_policy_changes"] = map[string]any{"set": map[string]string{"set_channel_outbound": policy}}
				} else {
					full := fullBuiltinPolicyMap("deny") // Complete input scaffolding, not the expected verdict.
					// C-21: `Skill` has no per-agent permission; a complete map leaves it out.
					delete(full, "Skill")
					full["set_channel_outbound"] = policy
					body["tools_cfg"] = map[string]any{"builtin": map[string]any{"policies": full}}
				}
				raw, err := json.Marshal(body)
				require.NoError(t, err)
				rec := t14Request(t, f.wu6Fixture, http.MethodPost, "/api/v1/agents", string(raw), true)
				require.Equal(t, http.StatusCreated, rec.Code, "S4: valid %s create remains accepted: %s", policy, rec.Body.String())
				created := decodeAgentResp(t, rec.Body.Bytes())
				require.NotEmpty(t, created.Id)
				state, err := store.ReadState(created.Id)
				require.NoError(t, err)
				require.NotNil(t, state.Agent.Tools)
				require.Equal(t, config.ToolPolicy(policy), state.Agent.Tools.Builtin.Policies["set_channel_outbound"], "S4: accepted create stores the exact requested Allow/Ask/Deny")
			})
		}
	}
}
