package gateway

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/stretchr/testify/require"
)

// CA162 lead follow-up: New exposes matching choices as information, but it
// does not carry Replace/Merge's not-a-target detail lines. Replanning the
// same bundle between modes must not leak the preceding request's notes.
func TestB8AgentRows_NewHasNoNotTargetNotes(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	builtinID := string(coreagent.Mia().ID)
	require.True(t, coreagent.IsCoreAgent(builtinID), "control: real built-in catalog identity")
	seedListedAgent(t, f.api, config.AgentConfig{ID: builtinID, Name: "Writer", Type: config.AgentTypeCore})
	seedListedAgent(t, f.api, config.AgentConfig{ID: "83838383-8383-4383-8383-838383838383", Name: " writer ", Type: config.AgentTypeWorker})
	seedListedAgent(t, f.api, config.AgentConfig{ID: "84848484-8484-4484-8484-848484848484", Name: "WRITER", Type: config.AgentTypeCustom, Subagents: &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI}}})
	for _, mode := range []string{"new", "replace", "new"} {
		_, row := b8AgentRow(t, b8Replan(t, f, f.first, mode, nil))
		require.Equal(t, "add", string(row.Action), "all three same-name agents are excluded, mode=%s", mode)
		require.Nil(t, row.TargetChoices, "excluded agents never become valid choices, mode=%s", mode)
		if mode == "new" {
			require.Nil(t, row.Details, "New has no not-target notes, including after a Replace replan")
			continue
		}
		require.NotNil(t, row.Details, "control: this instrument can observe real not-target lines")
		lines := strings.Join(*row.Details, "\n")
		require.Contains(t, lines, "Writer is a built-in agent")
		require.Contains(t, lines, " writer  is another type of agent")
		require.Contains(t, lines, "WRITER runs in another way")
	}
}
