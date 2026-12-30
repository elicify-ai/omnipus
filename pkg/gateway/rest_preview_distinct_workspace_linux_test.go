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
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewDeletion_StopsPreviewFromTheWorkingFolderWorkspace(t *testing.T) {
	home, cfg := historyD16Config(t)
	const agentID = "preview-author"
	const chatWorkspace = "chat-project"
	const folderWorkspace = "working-project"
	const command = "sh preview.sh"
	const answerText = "The preview command was called."
	cfg.Agents.List = []config.AgentConfig{{ID: agentID, Name: "Preview author", Home: cfg.Agents.Defaults.Home}}
	cfg.Gateway.PublicURL = "http://127.0.0.1"
	port := previewprocess.FreePort(t)
	cfg.Sandbox.DevServerPortRange = config.PortRange{port, port}
	cfg.Sandbox.Tier3Commands = []string{command}
	cfg.Sandbox.ToolVisibility = map[string]string{tools.ToolNameWebServe: config.VisibilityFull}
	model := &historyD16Provider{replies: []historyD16Reply{
		{calls: []providers.ToolCall{{ID: "start-preview", Type: "function", Name: tools.ToolNameWebServe,
			Arguments: map[string]any{"path": ".", "command": command, "port": port}}}},
		{content: answerText},
	}}
	env := &u1Env{home: home}
	env.seedWorkspace(t, chatWorkspace, true)
	env.seedWorkspace(t, folderWorkspace, false, agentID)
	loop := mustAgentLoop(t, cfg, bus.NewMessageBus(), model)
	api := &restAPI{agentLoop: loop, homePath: home}
	reg := workspacePreviewRegistry(t, api)
	reg.SetWorkspaceLookup(func(id string) bool { return workspace.Exists(home, id) })
	loop.WireTier13Deps(agent.Tier13Deps{ServedSubdirs: agent.NewServedSubdirs(), DevServerRegistry: reg})

	// Only the working project contains the launch script.
	work, err := workspace.EnsureWorkDir(home, folderWorkspace)
	require.NoError(t, err)
	fixture := previewprocess.New(t, t.TempDir())
	const body = "preview from the working project"
	cmd := fixture.Command("serve", "PORT", "", body)
	quoted := make([]string, 0, len(cmd.Args))
	for _, arg := range cmd.Args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\"'\"'")+"'")
	}
	require.NoError(t, os.WriteFile(filepath.Join(work, "preview.sh"), []byte("exec "+strings.Join(quoted, " ")+"\n"), 0o600))

	store := loop.GetSessionStore()
	chat, err := store.NewScheduledSession(agentID)
	require.NoError(t, err)
	scope := chatWorkspace
	require.NoError(t, store.SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &scope}))
	answer, err := loop.ProcessScheduled(t.Context(), agentID, chat.ID, "Start the development preview.", "webchat", chat.ID)
	require.NoError(t, err)
	require.Equal(t, answerText, answer)
	require.Equal(t, 1, reg.Count(), "the scheduled turn must register a running preview")
	fixture.Ready("parent")
	previewprocess.RequireListening(t, port, body)

	deletePreviewWorkspace(t, api, folderWorkspace)
	require.True(t, workspace.Exists(home, chatWorkspace), "the chat's workspace must still exist")
	require.NoError(t, previewprocess.BindError(port), "deleting the working folder's workspace stops the preview")
	require.Zero(t, reg.Count(), "the preview registration is removed with its workspace")
}
