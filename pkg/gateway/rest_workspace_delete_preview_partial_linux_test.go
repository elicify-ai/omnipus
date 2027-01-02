//go:build linux && s1seams

package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

// A workspace delete that only partly succeeds still tells the person that a
// preview could not be stopped (docs/previews.md, #2353).
func TestPreviewDeletion_PartialWorkspaceDeleteStillWarnsAboutPreview(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	id := createWorkspaceViaAPI(t, api, "Preview and leftover folder", "")
	reg := workspacePreviewRegistry(t, api)
	_, port := startWorkspaceDeletePreview(t, api, reg, id, "agent-a", "serve")
	reg.SetPreviewHardStopHookForTest(func() error { return unix.EPERM })
	reg.SetPreviewStopSignalHookForTest(func() error { return unix.EPERM })
	orig := removeAllFn
	removeAllFn = func(string) error { return errors.New("injected folder removal failure") }
	t.Cleanup(func() { removeAllFn = orig })

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, workspaceDeleteURL(t, api, id), nil)
	api.handleWorkspaceDelete(w, r, id)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	require.False(t, workspace.Exists(api.homePath, id), "control: the record is gone")
	state := decodeMutationState(t, w.Body.Bytes())
	require.NotNil(t, state.Message)
	require.Contains(t, *state.Message, "could not be fully removed", "control: the partial failure is the folder")
	require.Contains(t, *state.Message, "a development preview is still running. End it on the computer running Omnipus.")
	require.ErrorIs(t, previewprocess.BindError(port), unix.EADDRINUSE, "control: the preview really is still running")
}
