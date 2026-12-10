package gateway

import (
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/stretchr/testify/require"
)

// Brief8 item5 / CA159 Q5 and CA161 QB. Test the public row JSON, not only
// AgentAddRowFacts: choices survive an explicit Add decision too. Zero, one,
// and two candidates are the equivalence classes around the >=2 boundary.
func TestB8AgentRows_AddChoicesAtTwoCandidates(t *testing.T) {
	for _, mode := range []string{"new", "replace", "merge"} {
		for _, count := range []int{0, 1, 2} {
			name := mode + "_" + string(rune('0'+count)) + "_candidates"
			t.Run(name, func(t *testing.T) {
				f := newB8GatewayFixture(t, false)
				ids := []string{b8LiveAgentID, "82828282-8282-4282-8282-828282828282"}
				names := []string{" writer ", "WRITER"}
				for i := 0; i < count; i++ {
					seedListedAgent(t, f.api, config.AgentConfig{ID: ids[i], Name: names[i], Type: config.AgentTypeCustom})
				}
				var decisions []gen.PackageImportDecision
				if mode != "new" {
					decisions = []gen.PackageImportDecision{{Ref: "agent:" + specSourceID, Action: "add"}}
				}
				_, row := b8AgentRow(t, b8Replan(t, f, f.first, mode, decisions))
				require.Equal(t, "add", string(row.Action))
				if count < 2 {
					require.Nil(t, row.TargetChoices, "CA161 QB: zero/one candidate has no list")
					return
				}
				require.NotNil(t, row.TargetChoices, "Q5: Add must not erase the person's alternative candidates")
				gotIDs := make([]string, 0, len(*row.TargetChoices))
				gotNames := make(map[string]string, len(*row.TargetChoices))
				for _, choice := range *row.TargetChoices {
					gotIDs = append(gotIDs, choice.Id)
					gotNames[choice.Id] = choice.Name
				}
				require.ElementsMatch(t, ids, gotIDs, "exact two candidates, no excluded agent or first-only choice")
				require.Equal(t, map[string]string{ids[0]: names[0], ids[1]: names[1]}, gotNames)
			})
		}
	}
}

// Exclusion semantics derive from B8R-08b. The precise prose is not a wire
// requirement: assert each distinct reason and the exact excluded IDs, rather
// than deriving an oracle from the product's full English sentence.
func TestB8AgentRows_AddShowsEveryNotATargetReason(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			builtinID := string(coreagent.Mia().ID)
			require.True(t, coreagent.IsCoreAgent(builtinID), "instrument: real built-in catalog identity")
			seedListedAgent(t, f.api, config.AgentConfig{ID: builtinID, Name: "Writer", Type: config.AgentTypeCore})
			seedListedAgent(t, f.api, config.AgentConfig{ID: "83838383-8383-4383-8383-838383838383", Name: " writer ", Type: config.AgentTypeWorker})
			seedListedAgent(t, f.api, config.AgentConfig{ID: "84848484-8484-4484-8484-848484848484", Name: "WRITER", Type: config.AgentTypeCustom, Subagents: &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI}}})
			decisions := []gen.PackageImportDecision{{Ref: "agent:" + specSourceID, Action: "add"}}
			_, row := b8AgentRow(t, b8Replan(t, f, f.first, mode, decisions))
			require.Equal(t, "add", string(row.Action))
			require.Nil(t, row.TargetChoices, "none of these three differently excluded agents is a candidate")
			require.NotNil(t, row.Details)
			lines := strings.Join(*row.Details, "\n")
			require.Contains(t, lines, "Writer is a built-in agent")
			require.Contains(t, lines, " writer  is another type of agent")
			require.Contains(t, lines, "WRITER runs in another way")
		})
	}
}
