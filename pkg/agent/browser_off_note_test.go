//go:build goolm && stdjson

package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const browserOffWords = "browser is switched off in Settings"

// browserNoteTurn runs one real turn of the agent in one chat and returns the
// system text the model got.
func browserNoteTurn(t *testing.T, al *AgentLoop, provider *testutil.ScenarioProvider, id, workspaceID string) string {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent(id)
	require.True(t, ok)
	before := len(provider.AllRequests())
	_, err := al.runAgentLoop(context.Background(), inst, processOptions{
		SessionKey: "browser-note", WorkspaceID: workspaceID, Channel: "webchat", ChatID: "operator",
		UserInitiated: true, UserMessage: "Open https://example.com/.",
	})
	require.NoError(t, err)
	requests := provider.AllRequests()
	require.Greater(t, len(requests), before, "the turn must reach the model")
	var system strings.Builder
	for _, msg := range requests[before] {
		if msg.Role == "system" {
			system.WriteString(msg.Content)
		}
	}
	require.NotEmpty(t, system.String())
	return system.String()
}

// switchBrowser applies the setting the way a saved settings change does.
func switchBrowser(t *testing.T, al *AgentLoop, provider providers.LLMProvider, on bool) {
	t.Helper()
	next, err := al.GetConfig().Clone()
	require.NoError(t, err)
	next.Tools.Browser.Enabled = on
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, next))
}

// TestBrowserOffNote_FollowsTheSwitchFromTheNextTurn: with the browser off the
// agent is told so, once; with it on it is told nothing; a switch during the
// chat counts from the next turn. The two agents whose instructions name the
// browser tools read the note after those instructions, and it overrules them.
func TestBrowserOffNote_FollowsTheSwitchFromTheNextTurn(t *testing.T) {
	for _, id := range []string{"mia", "jim"} {
		t.Run(id, func(t *testing.T) {
			provider := testutil.NewScenario().WithText("one").WithText("two").WithText("three")
			al, _, _ := l1WU2RealTurnLoop(t, id, provider)
			require.NoError(t, workspace.SaveRecord(config.OmnipusHomeDir(), workspace.Workspace{
				ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{id},
			}))

			on := browserNoteTurn(t, al, provider, id, "sales")
			require.Contains(t, on, "Browser controls:")
			require.NotContains(t, on, browserOffWords)
			require.NotContains(t, on, "\n## Mode\n")

			switchBrowser(t, al, provider, false)
			off := browserNoteTurn(t, al, provider, id, "sales")
			require.Equal(t, 1, strings.Count(off, "built-in "+browserOffWords))
			controls, note := strings.LastIndex(off, "Browser controls:"), strings.Index(off, "built-in "+browserOffWords)
			require.Less(t, controls, note, "the note must come after the instructions it overrules")
			require.Contains(t, off[note:], "not even one named in your instructions")
			require.Contains(t, off[note:], "an operator can turn it on again")
			require.Contains(t, off[note:], "don't search any further.")

			switchBrowser(t, al, provider, true)
			again := browserNoteTurn(t, al, provider, id, "sales")
			require.NotContains(t, again, browserOffWords)
			require.NotContains(t, again, "\n## Mode\n")
		})
	}
}

func TestBrowserOffNote_OffersConnectedBrowserAndOneSearch(t *testing.T) {
	provider := testutil.NewScenario().WithText("one")
	al, _, _ := l1WU2RealTurnLoop(t, "mia", provider)
	switchBrowser(t, al, provider, false)

	system := browserNoteTurn(t, al, provider, "mia", "sales")
	_, mode, found := strings.Cut(system, "\n## Mode\n")
	require.True(t, found, "the browser-off turn must carry a mode note")
	note, _, _ := strings.Cut(mode, "\n")
	const want = "The built-in browser is switched off in Settings, so its browser_* tools aren't available, not even one named in your instructions. If a connected tool server offers a browser, use that one; if you don't see it, search for it once. If there is none, tell the person that the browser is switched off in Settings and that an operator can turn it on again, ask them to write to you when it is on again, and don't search any further."
	require.Equal(t, want, note, "the mode note must match M-144 exactly")
}

// TestBrowserOffNote_OnlyTheSwitchCounts: an agent that may not use the browser
// is not told that it is switched off while it is on.
func TestBrowserOffNote_OnlyTheSwitchCounts(t *testing.T) {
	provider := testutil.NewScenario().WithText("one")
	al, _, cfg := l1WU2RealTurnLoop(t, "mia", provider)
	next, err := cfg.Clone()
	require.NoError(t, err)
	denied := 0
	for name := range next.Sandbox.ToolPolicies {
		if strings.HasPrefix(name, "browser_") {
			next.Sandbox.ToolPolicies[name] = string(config.ToolPolicyDeny)
			denied++
		}
	}
	require.Positive(t, denied, "instrument: there must be browser permissions to deny")
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, next))
	require.NotContains(t, browserNoteTurn(t, al, provider, "mia", "sales"), browserOffWords)
}

// TestBrowserOffNote_BesideTheGodModeNote: Omnipus gets both notes, each on its
// own line.
func TestBrowserOffNote_BesideTheGodModeNote(t *testing.T) {
	provider := testutil.NewScenario().WithText("one")
	al, _, cfg := l1WU2RealTurnLoop(t, "omnipus", provider)
	withGodModeAvailable(t, true)
	next, err := cfg.Clone()
	require.NoError(t, err)
	next.Sandbox.GodMode = true
	next.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, next))
	system := browserNoteTurn(t, al, provider, "omnipus", "default")
	require.Contains(t, system, "## Mode\n"+omnipusGodModeNote+"\nThe built-in "+browserOffWords)
}
