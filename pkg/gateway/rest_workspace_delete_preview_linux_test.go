//go:build linux && s1seams

package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewDeletion_WorkspaceDeleteFreesOnlyItsOwnPort(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	gone := createWorkspaceViaAPI(t, api, "Remove preview workspace", "")
	kept := createWorkspaceViaAPI(t, api, "Keep preview workspace", "")
	reg := workspacePreviewRegistry(t, api)
	_, a := startWorkspaceDeletePreview(t, api, reg, gone, "agent-a", "serve")
	_, b := startWorkspaceDeletePreview(t, api, reg, kept, "agent-b", "serve")

	state := deletePreviewWorkspace(t, api, gone)
	require.Nil(t, state.Message, "a successful stop does not need a warning")
	require.NoError(t, previewprocess.BindError(a), "deleted workspace's port must be free when Delete answers")
	require.ErrorIs(t, previewprocess.BindError(b), unix.EADDRINUSE, "the other workspace's listener must stay running")
}

func TestPreviewDeletion_WorkspaceDeleteWarnsWhenStopIsRefused(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	id := createWorkspaceViaAPI(t, api, "Preview refuses to stop", "")
	reg := workspacePreviewRegistry(t, api)
	_, port := startWorkspaceDeletePreview(t, api, reg, id, "agent-a", "serve")
	reg.SetPreviewHardStopHookForTest(func() error { return unix.EPERM })
	dir := workspace.WorkspaceDir(api.homePath, id)
	reg.SetPreviewStopSignalHookForTest(func() error {
		_, err := os.Stat(dir)
		if err != nil {
			t.Errorf("the workspace folder must still exist during preview stop: %v", err)
		}
		return unix.EPERM
	})

	state := deletePreviewWorkspace(t, api, id)
	require.NotNil(t, state.Message, "a refused stop must reach the person, not only the logs")
	require.Equal(t, "Workspace deleted, but a development preview is still running. End it on the computer running Omnipus.", *state.Message)
	require.ErrorIs(t, previewprocess.BindError(port), unix.EADDRINUSE, "the injected refusal must leave the listener running")
}

func TestPreviewDeletion_PackageWorkspaceUndoStopsPendingPreview(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	reg := workspacePreviewRegistry(t, f.api)
	res, port := startWorkspaceDeletePreview(t, f.api, reg, f.id, "preview-agent", "idle")
	select {
	case early := <-res:
		t.Fatalf("preview must still be starting before Undo: %s", early.ForLLM)
	default:
	}

	out, err := f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(t.Context(), f.id, "", f.manifest, nil)
	require.NoError(t, err)
	require.False(t, out.NotFound)
	require.NoDirExists(t, workspace.WorkspaceDir(f.api.homePath, f.id))
	require.Zero(t, reg.Count(), "Undo must revoke the start before it can mint a link")
	select {
	case stopped := <-res:
		require.True(t, stopped.IsError)
		require.NotContains(t, stopped.ForLLM, "/preview/")
	case <-time.After(5 * time.Second):
		t.Fatal("preview startup did not end after Undo")
	}
	require.NoError(t, previewprocess.BindError(port))
}

func workspacePreviewRegistry(t *testing.T, api *restAPI) *sandbox.DevServerRegistry {
	t.Helper()
	reg := sandbox.NewDevServerRegistry()
	api.devServers = reg
	t.Cleanup(reg.Close)
	return reg
}

func deletePreviewWorkspace(t *testing.T, api *restAPI, id string) gen.ConfigurationMutationState {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, workspaceDeleteURL(t, api, id), nil)
	api.handleWorkspaceDelete(w, r, id)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.False(t, workspace.Exists(api.homePath, id), "Delete must remove the record")
	require.NoDirExists(t, workspace.WorkspaceDir(api.homePath, id), "Delete must remove the folder")
	state := decodeMutationState(t, w.Body.Bytes())
	require.Equal(t, gen.ConfigurationMutationStatePersistenceStatusComplete, state.PersistenceStatus)
	return state
}

// Exercise the real tool; do not inject the workspace-to-preview association.
func startWorkspaceDeletePreview(t *testing.T, api *restAPI, reg *sandbox.DevServerRegistry, id, agentID, mode string) (<-chan *tools.ToolResult, int32) {
	t.Helper()
	work := filepath.Join(workspace.WorkspaceDir(api.homePath, id), "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	return startWorkspaceDeletePreviewIn(t, reg, id, agentID, mode, work)
}

func startWorkspaceDeletePreviewIn(t *testing.T, reg *sandbox.DevServerRegistry, id, agentID, mode, work string) (<-chan *tools.ToolResult, int32) {
	t.Helper()
	fixture := previewprocess.New(t, t.TempDir())
	port := previewprocess.FreePort(t)
	cmd := fixture.Command(mode, "PORT", "", "workspace preview")
	quoted := make([]string, 0, len(cmd.Args))
	for _, arg := range cmd.Args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\"'\"'")+"'")
	}
	require.NoError(t, os.WriteFile(filepath.Join(work, "preview.sh"), []byte("exec "+strings.Join(quoted, " ")+"\n"), 0o600))
	const command = "sh preview.sh"
	cfg := &config.Config{Gateway: config.GatewayConfig{PublicURL: "http://127.0.0.1"}}
	tool := tools.NewWebServeTool(work, agentID, func() *config.Config { return cfg }, agent.NewServedSubdirs(), reg,
		tools.WebServeDevConfig{PortRange: [2]int32{port, port}, MaxConcurrent: 2, Tier3Commands: []string{command}}, nil, nil, 60, 86400)
	ctx := tools.WithTurnWorkspaceDir(tools.WithWorkspaceID(tools.WithTranscriptSessionID(t.Context(), "preview-deletion"), id), work)
	result := make(chan *tools.ToolResult, 1)
	done := make(chan struct{})
	fixture.TrackLauncher(done)
	go func() {
		defer close(done)
		result <- tool.Execute(ctx, map[string]any{"path": ".", "command": command, "port": float64(port)})
	}()
	if mode == "serve" {
		select {
		case res := <-result:
			require.False(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, fmt.Sprintf("%d", port))
		case <-time.After(5 * time.Second):
			t.Fatal("preview did not start")
		}
		require.ErrorIs(t, previewprocess.BindError(port), unix.EADDRINUSE, "preview must be running before deletion")
	} else {
		fixture.Ready("parent")
	}
	return result, port
}
