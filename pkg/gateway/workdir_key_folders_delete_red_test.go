// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// RED row: the REST workspace delete also removes the
// workspace's <key> folders —
//
//	<data>/toolchains/environment/local/<key>
//	<data>/cache/documents/<key>
//
// with <key> = workspaces/<id>/work — and reports a failed removal instead
// of answering a clean success. Another workspace's key folders survive.
// Expected paths derive from the rules above, never from the code.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedGatewayKeyFolders creates the key folders of one workspace,
// with a program payload and a cache entry.
func seedGatewayKeyFolders(t *testing.T, home, wsID string) (localRoot, cacheRoot string) {
	t.Helper()
	key := "workspaces/" + wsID + "/work"
	localRoot = filepath.Join(home, "toolchains", "environment", "local", filepath.FromSlash(key))
	cacheRoot = filepath.Join(home, "cache", "documents", filepath.FromSlash(key))
	require.NoError(t, os.MkdirAll(filepath.Join(localRoot, "env", "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localRoot, "env", "bin", "tool"), []byte("installed"), 0o755))
	require.NoError(t, os.MkdirAll(cacheRoot, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cacheRoot, "artifact.txt"), []byte("cached"), 0o644))
	return localRoot, cacheRoot
}

// runOrdinaryDelete drives the same handler stages as the nil-guard parity
// test, so this row exercises exactly the shipped ordinary-delete path.
func runOrdinaryDelete(t *testing.T, f *b6DeleteFixture) *httptest.ResponseRecorder {
	t.Helper()
	request := func() *http.Request {
		r := httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+f.id+"?revision="+f.stateRev, nil)
		return r.WithContext(contextWithUser(context.Background(), "alice"))
	}
	response := httptest.NewRecorder()
	rd := &restAPIHandleWorkspaceDelete{a: f.api, w: response, r: request(), id: f.id}
	switch remove := any(rd.removeRecord).(type) {
	case func() bool:
		require.False(t, remove(), "ordinary delete stopped: %s", response.Body.String())
	case func(*omnpkg.UndoGuard) bool:
		require.False(t, remove(nil), "ordinary delete stopped: %s", response.Body.String())
	case func(...*omnpkg.UndoGuard) bool:
		require.False(t, remove(nil), "ordinary delete stopped: %s", response.Body.String())
	default:
		t.Fatal("BLOCKED: unsupported removeRecord signature; ordinary-delete parity must be retained")
	}
	rd.releaseRuntimeResources()
	rd.removeBrowserAndStores()
	rd.removeMediaAndDirectory()
	rd.auditAndRespond()
	return response
}

// Deleting workspace f.id through the ordinary delete path removes f.id's
// key folders; f.other's survive untouched. RED on the base: nothing knows
// the key folders, so both remain after the delete.
func TestWorkspaceDeleteRemovesTheWorkspacesKeyFoldersREST(t *testing.T) {
	stages := newB6DeleteFixture(t, 1)
	home := stages.api.homePath
	idLocal, idCache := seedGatewayKeyFolders(t, home, stages.id)
	otherLocal, otherCache := seedGatewayKeyFolders(t, home, stages.other)

	runOrdinaryDelete(t, stages)

	for _, root := range []string{idLocal, idCache} {
		_, err := os.Stat(root)
		assert.ErrorIsf(t, err, os.ErrNotExist, "the deleted workspace's key folder %s must be gone", root)
	}
	for _, root := range []string{otherLocal, otherCache} {
		probe := filepath.Join(root, "env", "bin", "tool")
		if strings.Contains(filepath.ToSlash(root), "cache/documents") {
			probe = filepath.Join(root, "artifact.txt")
		}
		_, err := os.Stat(probe)
		assert.NoErrorf(t, err, "another workspace's key folder %s must survive untouched", root)
	}
}

// A failed key-folder removal is reported to the caller as a partial
// failure, never a silent clean success (the same gate the directory wipe
// and media cascade already feed). RED on the base: the delete answers a
// clean success while the key folder remains.
// Needs a non-root user (DAC injection); root defeats permission-based
// removal failures, so the row says so instead of lying green.
func TestWorkspaceDeleteReportsAFailedKeyFolderRemovalREST(t *testing.T) {
	if os.Getuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	stages := newB6DeleteFixture(t, 1)
	idLocal, _ := seedGatewayKeyFolders(t, stages.api.homePath, stages.id)
	parent := filepath.Dir(idLocal) // toolchains/environment/local/workspaces
	require.NoError(t, os.Chmod(parent, 0o555))
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Logf("clean-up: could not restore writes on %s: %v", parent, err)
		}
	})

	response := runOrdinaryDelete(t, stages)

	assert.Equal(t, http.StatusInternalServerError, response.Code,
		"RED: a failed key-folder removal must reach the caller as a reported partial failure, got %s",
		response.Body.String())
	// A recursive removal empties the folder before it fails on the last
	// step, so the row checks the key folder itself, never its contents.
	// The body names the kind of data left behind, no server path.
	assert.DirExists(t, idLocal,
		"the injected-failure key folder must remain for a retry")
	assert.Contains(t, response.Body.String(), "installed programs or document cache",
		"RED: the failure must name the data that could not be removed")
	assert.NotContains(t, response.Body.String(), filepath.ToSlash(idLocal),
		"the body carries no server path")
	assert.NotContains(t, response.Body.String(), filepath.ToSlash(stages.api.homePath),
		"the body carries no path of the data folder")
}
