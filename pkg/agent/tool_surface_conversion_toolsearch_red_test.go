//go:build goolm && stdjson

package agent

// Order 56 — TestToolSurface_ConversionToolSearch (S-44, S-136; FR-037). The
// name is the spec's test-table name. Oracle: frozen spec a6fff3715, the Test
// table section, row 56: "Dataset D7 row 6 on a fresh install: ToolSearch
// locked Full and offered in the normal request; the goal-narrowed first
// request is not shaped by the levels (C-6)". Two leaves, one per half of the
// row:
//
//   - D7 row 6 on a fresh install: a config.json with nothing stored is loaded
//     as boot loads it (the load's one write is the C-2 self-heal), and the next
//     normal request offers ToolSearch. D7's own words for the input are "Input
//     (fresh install, nothing stored)" and for ToolSearch "locked full; offered
//     in every normal request". Reading the stored level as well is this file's
//     reading of the spec, not its literal text: the one-time reset table says
//     the self-heal fills "every tool and server its Dataset D7 level", and
//     ToolSearch's own D7 level is locked full. If production leaves a locked
//     tool unstored, the spec is silent there: class (c), reported, never an
//     edit of the oracle.
//   - C-6: the goal-narrowed first request bypasses the normal tool surface
//     (loop_run_turn.go::prepareToolSurface; the narrowed pair is exactly the
//     ADR-088 D3 pair), so the levels do not shape it.
//
// Harness: the package's capturing provider (capturingProvider, defined in
// full_skills_sentinel_budget_red_test.go) for the normal request, and the real
// goal forcing evaluation (goal_first_move_test.go's helpers) for the narrowed
// capture. The fresh-install leaf follows the production load order: the file
// is loaded with config.LoadConfig, and the loop is built from that loaded
// config.
//
// Removed with the start-up upgrade path (founder decision Q39 A, 2026-11-30,
// the greenfield rule): the old second leg of this row. It loaded a literal
// pre-upgrade config.json whose loading switch was off, and asserted that the
// load converted it and that the normal request then offered ToolSearch. No
// install has an old-shape config.json any more, so there is no conversion to
// observe; the row's own text withdraws "The before/after comparison of the
// conversion". The fresh-install leaf below keeps the half of that leg that is
// still the spec's: ToolSearch is locked full and offered. The goal-narrowed
// leaf stays because row 56 still states that the narrowed first request is
// not shaped by the levels (the ST-06 row that compared requests before and
// after the conversion is withdrawn).
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"

	"github.com/stretchr/testify/require"
)

// freshInstallHome writes the config.json of a fresh install: the schema
// version every installed config carries and nothing else, so no level of any
// kind is stored.
func freshInstallHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"version":1}`), 0o600))
	return home
}

func TestToolSurface_ConversionToolSearch(t *testing.T) {
	t.Run("D7 row 6 fresh install: loading the file locks ToolSearch full and the normal request offers it", func(t *testing.T) {
		home := freshInstallHome(t)
		t.Setenv(config.EnvHome, home)
		// Production load order: config.json is loaded (the self-heal fills in the
		// levels in the one write every load makes), then the loop is built from
		// the loaded config.
		cfg, loadErr := config.LoadConfig(filepath.Join(home, "config.json"))
		require.NoError(t, loadErr, "the fresh install's config.json must load")
		cfg.Agents.Defaults.Home = home
		cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "fresh-install-test-model"}
		cfg.Agents.Defaults.MaxTokens = 4096
		cfg.Agents.Defaults.MaxToolIterations = 2
		cfg.Agents.List = []config.AgentConfig{{ID: "mia", Home: home}}
		provider := &capturingProvider{}
		al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
		agentInst := al.registry.primaryChatAgentForTest()
		require.NotNil(t, agentInst)
		_, err := al.runAgentLoop(context.Background(), agentInst, processOptions{
			SessionKey: "session-fresh-install", Channel: "cli", ChatID: "direct",
			UserMessage: "hello", DefaultResponse: defaultResponse, SendResponse: false,
		})
		require.NoError(t, err)
		require.NotEmpty(t, provider.toolNames, "the fake model received at least one request")
		last := provider.toolNames[len(provider.toolNames)-1]
		require.Contains(t, last, "ToolSearch",
			"D7 row 6: on a fresh install ToolSearch is offered in the normal request")

		// Locked full, stored under the levels' own key (spec Storage:
		// sandbox.tool_visibility.<key>). Looking for the text "ToolSearch"
		// anywhere in the file would be satisfied by sandbox.tool_policies.ToolSearch
		// as well, so the leaf reads the level itself.
		raw, readErr := os.ReadFile(filepath.Join(home, "config.json"))
		require.NoError(t, readErr)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored), "the loaded config.json is valid JSON")
		sandboxSection, _ := stored["sandbox"].(map[string]any)
		levels, _ := sandboxSection["tool_visibility"].(map[string]any)
		require.Equal(t, "full", levels["ToolSearch"],
			"D7 row 6 / C-6: the self-heal stores ToolSearch locked at full under sandbox.tool_visibility")
	})

	t.Run("C-6: the goal-narrowed first request is captured and stays the pair", func(t *testing.T) {
		al, _ := newGoalLoopTestLoop(t, &capturingProvider{}, nil)
		agentInst, ok := al.GetRegistry().GetAgent("native-agent")
		require.True(t, ok, "the goal harness registers native-agent")
		allowGoalToolsPolicy(agentInst)
		store, sid := newGoalTestSession(t, al, agentInst.ID)
		setActiveGoalRecordless(t, store, sid, "goal-conversion", "build a tetris game")

		ts := &turnState{agent: agentInst, channel: "webchat", opts: processOptions{
			TranscriptStore: store, TranscriptSessionID: sid, Channel: "webchat",
		}}
		d := al.evaluateGoalForcing(ts, 1, agentInst.Tools.GetAll())
		require.True(t, d.layer1, "C-6: the active goal narrows the first request")
		names := make([]string, 0, len(d.narrowed))
		for _, tl := range d.narrowed {
			names = append(names, tl.Name())
		}
		require.NotContains(t, strings.Join(names, ","), "ToolSearch",
			"C-6: the goal-narrowed first request is exactly the pair — the levels do not shape it")
	})
}
