// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Row: deleting a workspace through REST while an installation runs into one
// of its work folders gives the existing partial-failure answer, and that
// answer must say that an installation is still running for this workspace,
// still name the installed programs or document cache, and carry no path of
// the data folder. On the state before the change the running-installation
// wording does not exist and the removal takes the folders away silently, so
// the row fails on its status and wording assertions. The running
// installation is held the way the product holds one: begun, never aborted
// before the delete.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceDeleteRESTNamesARunningInstall(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	id := createWorkspaceViaAPI(t, api, "Research", "notes")

	// The workspace's work folder exists and an installation runs into it.
	work := filepath.Join(api.homePath, "workspaces", id, "work")
	require.NoError(t, os.MkdirAll(work, 0o750), "the work folder must exist")
	target, err := environmentsetup.BeginInstall(api.homePath, work, environmentsetup.ScopeWorkspace)
	require.NoError(t, err, "the installation into the work folder must start")
	t.Cleanup(func() { _ = target.Abort() })

	// The workspace's current revision, read the way a person reads it.
	w := httptest.NewRecorder()
	get := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+id, nil)
	get.URL.Path = "/api/v1/workspaces/" + id
	api.HandleWorkspaces(w, get)
	require.Equal(t, http.StatusOK, w.Code, "read the workspace: %s", w.Body.String())
	var cur generated.Workspace
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cur))
	require.NotEmpty(t, cur.Revision, "the workspace carries a revision")

	del := httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+id+"?revision="+cur.Revision, nil)
	del = del.WithContext(contextWithUser(context.Background(), "alice"))
	del.URL.Path = "/api/v1/workspaces/" + id
	rec := httptest.NewRecorder()
	api.HandleWorkspaces(rec, del)

	require.Equal(t, http.StatusInternalServerError, rec.Code,
		"a delete whose place removal is refused must answer partial, got %d: %s", rec.Code, rec.Body.String())
	body := rec.Body.String()
	assert.Contains(t, body, "installed programs or document cache",
		"the answer must name the data that could not be removed")
	assert.Contains(t, body, "an installation is still running for this workspace",
		"the answer must say that an installation is still running for this workspace")
	assert.NotContains(t, body, filepath.ToSlash(api.homePath),
		"the answer for a person carries no path of the data folder")
}
