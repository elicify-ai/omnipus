//go:build goolm && stdjson

package agent

// Order 56 — TestToolSurface_ConversionToolSearch (S-41, S-44; Dataset D7
// row 16; ST-06's capture rule). Oracle: skills-tools-redesign-spec.md —
//   D7 row 16 (the switch-off folder): ToolSearch is locked full and is
//        OFFERED in the normal request after the conversion, absent before.
//        Before, the old request stripped the infrastructure tools
//        (pkg/agent/tool_manifest.go::stripInfraToolDefs; ToolSearch is in
//        pkg/tools/manifest.go::infraManifestToolNames) so ToolSearch was
//        not offered; after the conversion it is offered. This is the
//        SC-003/DOC-014 named change (C-6, ST-Q4 B) and it changes no
//        permission.
//   C-19 (rev 13b): each file converts itself, nothing marks the upgrade. The
//        conversion is the config.json conversion that runs inside the one
//        write every load of an old-shape file makes (config.LoadConfig ->
//        config.UpdateConfigFile); there is no separate upgrade entry to call
//        and no marker to wait for.
//   ST-06: the comparison captures the goal-narrowed first request when there
//        is one AND the next normal request. A goal-narrowed first request
//        bypasses the normal tool surface (loop_run_turn.go
//        ::prepareToolSurface; the narrowed pair is exactly the ADR-088 D3
//        pair), so the conversion must not change it.
//
// Harness: the package's capturing provider (order 36's capturingProvider,
// extended test-locally there) for the normal request, and the real goal
// forcing evaluation (goal_first_move_test.go's helpers) for the narrowed
// capture. The "offered after" leg follows the production load order: the
// literal pre-upgrade config.json is loaded with config.LoadConfig (which
// converts and writes it in one call), and the loop is built from that loaded
// config. A config built in memory would leave Sandbox.ToolVisibility nil, the
// turn would read the fresh-install levels, and the leg could never observe the
// conversion of an install whose old switch was off.
//
// The former "absent before" leg is retired: the state it pinned — an
// uncompressed normal request that strips ToolSearch — is not a state an
// install can be in any more. The levels are the only control (C-6), ToolSearch
// is locked full on every request (S-44), and the only "before" left is the
// file on disk, which the leg below asserts at the same time as the request.
//
// RED at a6f81812d (before the upgrade round): LoadConfig does not convert, so
// the loaded config stores no ToolSearch level and the normal request of the
// switch-off install strips ToolSearch.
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

// conversionHome writes the literal pre-upgrade home D7 row 16 reads: the
// loading switch OFF (`tools.manifest.compressed` false), no levels. The file
// carries the schema version every installed config has, because the leg below
// loads it with config.LoadConfig exactly as boot does.
func conversionHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"),
		[]byte(`{"version":1,"tools":{"manifest":{"compressed":false}}}`), 0o600))
	return home
}

func TestToolSurface_ConversionToolSearch(t *testing.T) {
	t.Run("D7#16 offered after: loading the switch-off file locks ToolSearch full and the normal request offers it", func(t *testing.T) {
		home := conversionHome(t)
		t.Setenv(config.EnvHome, home)
		// Production load order: the old-shape config.json is loaded, the load
		// converts it and writes the result in the same call (C-19), then the loop
		// is built from the loaded config.
		cfg, loadErr := config.LoadConfig(filepath.Join(home, "config.json"))
		require.NoError(t, loadErr, "the old-shape config.json must load and convert")
		cfg.Agents.Defaults.Home = home
		cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "conversion-test-model"}
		cfg.Agents.Defaults.MaxTokens = 4096
		cfg.Agents.Defaults.MaxToolIterations = 2
		cfg.Agents.List = []config.AgentConfig{{ID: "mia", Home: home}}
		provider := &capturingProvider{}
		al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
		agentInst := al.registry.primaryChatAgentForTest()
		require.NotNil(t, agentInst)
		_, err := al.runAgentLoop(context.Background(), agentInst, processOptions{
			SessionKey: "session-conversion-2", Channel: "cli", ChatID: "direct",
			UserMessage: "hello", DefaultResponse: defaultResponse, SendResponse: false,
		})
		require.NoError(t, err)
		last := provider.toolNames[len(provider.toolNames)-1]
		require.Contains(t, strings.Join(last, ","),
			"ToolSearch",
			"D7#16: after the conversion ToolSearch is locked full and OFFERED in the normal request")

		// Locked: the converted level is full and locked (C-6 locked levels
		// accept only their locked value). The converted config carries it, under
		// the levels' own key (spec Storage: sandbox.tool_visibility.<key>). The
		// earlier check only looked for the text "ToolSearch" anywhere in the file,
		// which sandbox.tool_policies.ToolSearch also satisfies, so it could not
		// tell a conversion that wrote the level from one that did not.
		raw, readErr := os.ReadFile(filepath.Join(home, "config.json"))
		require.NoError(t, readErr)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored), "the converted config.json is valid JSON")
		sandboxSection, _ := stored["sandbox"].(map[string]any)
		levels, _ := sandboxSection["tool_visibility"].(map[string]any)
		require.Equal(t, "full", levels["ToolSearch"],
			"D7#16/C-6: the conversion stores ToolSearch locked at full under sandbox.tool_visibility")
	})

	t.Run("ST-06: the goal-narrowed first request is captured and stays the pair", func(t *testing.T) {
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
		require.True(t, d.layer1, "ST-06: the active goal narrows the first request")
		names := make([]string, 0, len(d.narrowed))
		for _, tl := range d.narrowed {
			names = append(names, tl.Name())
		}
		require.NotContains(t, strings.Join(names, ","), "ToolSearch",
			"ST-06: the goal-narrowed first request is exactly the pair — the conversion does not change it")
	})
}
