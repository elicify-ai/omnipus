// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// RED rows: deleting a workspace or an agent must
// also remove its <key> folders —
//
//	<data>/toolchains/environment/local/<key>   (installed programs)
//	<data>/cache/documents/<key>                (document cache)
//
// with <key> the work folder's real path relative to the data folder — and
// a failed removal is reported, never silent. Every other workspace's and
// agent's key folders must survive untouched. Expected paths derive from the
// rules above, never from the code under test.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedKeyFolders creates the key folders for one key, with a program
// payload and a cache entry, and returns their roots.
func seedKeyFolders(t *testing.T, home, key string) (localRoot, cacheRoot string) {
	t.Helper()
	localRoot = filepath.Join(home, "toolchains", "environment", "local", filepath.FromSlash(key))
	cacheRoot = filepath.Join(home, "cache", "documents", filepath.FromSlash(key))
	require.NoError(t, os.MkdirAll(filepath.Join(localRoot, "env", "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localRoot, "env", "bin", "tool"), []byte("installed"), 0o755))
	require.NoError(t, os.MkdirAll(cacheRoot, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cacheRoot, "artifact.txt"), []byte("cached"), 0o644))
	return localRoot, cacheRoot
}

func keyGone(t *testing.T, roots ...string) {
	t.Helper()
	for _, root := range roots {
		_, err := os.Stat(root)
		assert.ErrorIsf(t, err, os.ErrNotExist, "key folder %s must be gone after the delete", root)
	}
}

func keyIntact(t *testing.T, roots ...string) {
	t.Helper()
	for _, root := range roots {
		probe := filepath.Join(root, "env", "bin", "tool")
		if strings.Contains(filepath.ToSlash(root), "cache/documents") {
			probe = filepath.Join(root, "artifact.txt")
		}
		_, err := os.Stat(probe)
		assert.NoErrorf(t, err, "another workspace's or agent's key folder %s must survive untouched", root)
	}
}

// restoreDirWrites undoes a DAC failure injection so clean-up can remove the
// tree; a failed clean-up is reported, never hidden.
func restoreDirWrites(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Logf("clean-up: could not restore writes on %s: %v", dir, err)
		}
	})
}

// Deleting workspace alpha through the delete_workspace tool removes alpha's
// key folders; beta's survive. RED on the base: nothing knows the key
// folders, so both alpha roots remain.
func TestWorkspaceDeleteRemovesTheWorkspacesKeyFolders(t *testing.T) {
	deps, home := newTestDepsWithHomeAndAgents(t)
	for _, id := range []string{"alpha", "beta"} {
		require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: id, Name: id, Status: "active"}))
		_, err := workspace.EnsureWorkDir(home, id)
		require.NoError(t, err)
	}
	alphaLocal, alphaCache := seedKeyFolders(t, home, "workspaces/alpha/work")
	betaLocal, betaCache := seedKeyFolders(t, home, "workspaces/beta/work")

	res := systools.NewWorkspaceDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id": "alpha", "revision": currentWorkspaceRevision(t, home, "alpha"), "confirm": true,
	})
	require.False(t, res.IsError, "delete_workspace must succeed: %s", res.ForLLM)

	keyGone(t, alphaLocal, alphaCache)
	keyIntact(t, betaLocal, betaCache)
}

// A failed key-folder removal is reported by the delete_workspace tool, not
// swallowed: the result must say some data could not be removed while the
// folder remains for a retry. RED on the base: the key folders are unknown,
// so the tool reports a clean success while they remain.
// Needs a non-root user (DAC injection); root defeats permission-based
// removal failures, so the row says so instead of lying green.
func TestWorkspaceDeleteReportsAFailedKeyFolderRemoval(t *testing.T) {
	if os.Getuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	deps, home := newTestDepsWithHomeAndAgents(t)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: "alpha", Name: "alpha", Status: "active"}))
	_, err := workspace.EnsureWorkDir(home, "alpha")
	require.NoError(t, err)
	alphaLocal, _ := seedKeyFolders(t, home, "workspaces/alpha/work")

	parent := filepath.Dir(alphaLocal) // toolchains/environment/local/workspaces
	require.NoError(t, os.Chmod(parent, 0o555))
	restoreDirWrites(t, parent)

	res := systools.NewWorkspaceDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id": "alpha", "revision": currentWorkspaceRevision(t, home, "alpha"), "confirm": true,
	})
	assert.Contains(t, res.ForLLM, "could not be removed",
		"RED: a failed key-folder removal must be reported, never silent")
	// A recursive removal empties the folder before it fails on the last
	// step, so the row checks the key folder itself, never its contents —
	// and the answer names the kind of data left behind, no server path.
	assert.DirExists(t, alphaLocal,
		"the injected-failure key folder must remain for a retry")
	assert.Contains(t, res.ForLLM, "installed programs or document cache",
		"RED: the failure must name the data that could not be removed")
	assert.NotContains(t, res.ForLLM, filepath.ToSlash(alphaLocal),
		"the answer carries no server path")
}

// Deleting an agent through RunAgentDeleteCascade removes the agent home's
// key folders; another agent's survive. RED on the base: both remain.
func TestAgentDeleteCascadeRemovesTheAgentsKeyFolders(t *testing.T) {
	deps, home, revision := wu21DeleteFixture(t)
	selfLocal, selfCache := seedKeyFolders(t, home, "agents/self")
	otherLocal, otherCache := seedKeyFolders(t, home, "agents/other")

	out := systools.RunAgentDeleteCascade(home, "self", revision, deps.DeleteSessionStore(), nil)
	require.False(t, out.CleanupFailed, "healthy delete must not report cleanup warnings: %v", out.Warnings)
	require.NoError(t, out.DeletionErr)

	keyGone(t, selfLocal, selfCache)
	keyIntact(t, otherLocal, otherCache)
}

// The guarded cascade (person undo) removes the same key folders under one
// hold of the agent store lock. RED on the base: both remain.
func TestAgentDeleteCascadeGuardedRemovesTheAgentsKeyFolders(t *testing.T) {
	deps, home, revision := wu21DeleteFixture(t)
	selfLocal, selfCache := seedKeyFolders(t, home, "agents/self")
	otherLocal, otherCache := seedKeyFolders(t, home, "agents/other")

	out := systools.RunAgentDeleteCascadeGuarded(home, "self", revision, deps.DeleteSessionStore(), nil, nil, nil)
	require.False(t, out.CleanupFailed, "healthy guarded delete must not report cleanup warnings: %v", out.Warnings)
	require.NoError(t, out.DeletionErr)

	keyGone(t, selfLocal, selfCache)
	keyIntact(t, otherLocal, otherCache)
}

// A failed key-folder removal in the agent cascade keeps the record visible
// for retry and says the agent is only partly deleted (FR-037's contract,
// extended to the new folders). RED on the base: the cascade reports a clean
// success while the key folders remain.
// Needs a non-root user (DAC injection).
func TestAgentDeleteCascadeReportsAFailedKeyFolderRemoval(t *testing.T) {
	if os.Getuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	deps, home, revision := wu21DeleteFixture(t)
	selfLocal, _ := seedKeyFolders(t, home, "agents/self")

	parent := filepath.Dir(selfLocal) // toolchains/environment/local/agents
	require.NoError(t, os.Chmod(parent, 0o555))
	restoreDirWrites(t, parent)

	out := systools.RunAgentDeleteCascade(home, "self", revision, deps.DeleteSessionStore(), nil)
	assert.True(t, out.CleanupFailed, "RED: a failed key-folder removal must surface as CleanupFailed, got %+v", out)
	assert.NotEmpty(t, out.Warnings, "RED: the failure must be reported as a warning, never silent")
	// A recursive removal empties the folder before it fails on the last
	// step, so the row checks the key folder itself, never its contents.
	// The warnings flow into the answer, so they carry the data's name and
	// no server path — the same shape the answer row below pins.
	warnings := strings.Join(out.Warnings, "\n")
	assert.DirExists(t, selfLocal,
		"the injected-failure key folder must remain for a retry")
	assert.Contains(t, warnings, "could not be removed",
		"RED: the warning must say the removal failed")
	assert.Contains(t, warnings, "installed programs or document cache",
		"RED: the warning must name the data left behind")
	assert.NotContains(t, warnings, filepath.ToSlash(selfLocal),
		"the warnings carry no server path")
	assert.NotContains(t, warnings, filepath.ToSlash(home),
		"the warnings carry no path of the data folder")
}

// The delete_agent answer for a failed key-folder removal names the data
// left behind and carries no server path: it says the removal could not be
// done and names "installed programs or document cache", it names neither
// the key folder's path nor the data folder's path, the agent's record is
// still there for a retry, and the key folder still exists.
// RED on the base: the cascade knows no key folders there, so no failure is
// reported at all — the positive halves fail while the path-only checks
// would be green.
// Needs a non-root user (DAC injection).
func TestAgentDeleteAnswerNamesTheDataWithoutServerPaths(t *testing.T) {
	if os.Getuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	deps, home, revision := wu21DeleteFixture(t)
	selfLocal, _ := seedKeyFolders(t, home, "agents/self")

	parent := filepath.Dir(selfLocal) // toolchains/environment/local/agents
	require.NoError(t, os.Chmod(parent, 0o555))
	restoreDirWrites(t, parent)

	res := systools.NewAgentDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id": "self", "revision": revision, "confirm": true,
	})
	answer := res.ForLLM
	assert.Contains(t, answer, "could not be removed",
		"RED: the answer must say the removal failed, never a clean success")
	assert.Contains(t, answer, "installed programs or document cache",
		"RED: the answer must name the data left behind")
	assert.NotContains(t, answer, filepath.ToSlash(selfLocal),
		"the answer carries no server path")
	assert.NotContains(t, answer, filepath.ToSlash(home),
		"the answer carries no path of the data folder")
	_, recordErr := agentstore.New(home).Get("self")
	assert.NoError(t, recordErr, "the agent's record must stay in place for a retry")
	assert.DirExists(t, selfLocal,
		"the injected-failure key folder must remain for a retry")
}

// Discarding a pending (never-published) agent import removes the pending
// agent folder AND its key folders. RED on the base: the key folders remain.
func TestDiscardPendingRemovesThePendingAgentsKeyFolders(t *testing.T) {
	_, home := newTestDepsWithHomeAndAgents(t)
	store := agentstore.New(home)
	_, err := store.CreatePendingState("pending-one", &config.AgentConfig{ID: "pending-one", Name: "Pending"}, "soul", "md")
	require.NoError(t, err)
	selfLocal, selfCache := seedKeyFolders(t, home, "agents/pending-one")
	otherLocal, otherCache := seedKeyFolders(t, home, "agents/kept-agent")

	require.NoError(t, store.DiscardPending("pending-one"))

	keyGone(t, selfLocal, selfCache)
	keyIntact(t, otherLocal, otherCache)
}
