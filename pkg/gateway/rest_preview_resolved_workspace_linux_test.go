//go:build linux && s1seams

package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewDeletion_DirectTurnUsesItsResolvedWorkspace(t *testing.T) {
	home, cfg := historyD16Config(t)
	const agentID = "preview-author"
	cfg.Agents.List = []config.AgentConfig{{ID: agentID, Name: "Preview author", Home: cfg.Agents.Defaults.Home}}
	const command = "sh preview.sh"
	cfg.Gateway.PublicURL = "http://127.0.0.1"
	port := previewprocess.FreePort(t)
	cfg.Sandbox.DevServerPortRange = config.PortRange{port, port}
	cfg.Sandbox.Tier3Commands = []string{command}
	cfg.Sandbox.ToolVisibility = map[string]string{tools.ToolNameWebServe: config.VisibilityFull}
	model := &historyD16Provider{replies: []historyD16Reply{
		{calls: []providers.ToolCall{{ID: "start-preview", Type: "function", Name: tools.ToolNameWebServe,
			Arguments: map[string]any{"path": ".", "command": command, "port": port}}}},
		{content: "The preview command was called."},
	}}
	const id = "preview-project"
	env := &u1Env{home: home}
	env.seedWorkspace(t, "default", true)
	env.seedWorkspace(t, id, false, agentID)
	loop := mustAgentLoop(t, cfg, bus.NewMessageBus(), model)
	api := &restAPI{agentLoop: loop, homePath: home}
	reg := workspacePreviewRegistry(t, api)
	reg.SetWorkspaceLookup(func(id string) bool { return workspace.Exists(home, id) })
	loop.WireTier13Deps(agent.Tier13Deps{ServedSubdirs: agent.NewServedSubdirs(), DevServerRegistry: reg})

	// Only the member workspace has the script; a start from the agent's
	// own folder cannot accidentally satisfy the listener assertion.
	work, err := workspace.EnsureWorkDir(home, id)
	require.NoError(t, err)
	fixture := previewprocess.New(t, t.TempDir())
	const body = "preview from the resolved workspace"
	cmd := fixture.Command("serve", "PORT", "", body)
	quoted := make([]string, 0, len(cmd.Args))
	for _, arg := range cmd.Args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\"'\"'")+"'")
	}
	require.NoError(t, os.WriteFile(filepath.Join(work, "preview.sh"), []byte("exec "+strings.Join(quoted, " ")+"\n"), 0o600))

	// ProcessDirectAs constructs the same workspace-less inbound shape as a
	// heartbeat. Neither the fixture nor the request attaches a workspace ID.
	answer, err := loop.ProcessDirectAs(t.Context(), agentID, "Start the development preview.", "direct-preview")
	require.NoError(t, err)
	require.Equal(t, "The preview command was called.", answer)
	require.Equal(t, 1, reg.Count(), "the turn must start the real preview tool before testing Delete")
	fixture.Ready("parent")
	previewprocess.RequireListening(t, port, body)
	deletePreviewWorkspace(t, api, id)
	require.NoError(t, previewprocess.BindError(port), "deleting the turn's resolved workspace must stop its preview")
	require.Zero(t, reg.Count(), "the deleted workspace's preview registration must be removed")
}
