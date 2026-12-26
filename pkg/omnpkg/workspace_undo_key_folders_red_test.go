package omnpkg_test

// workspace_undo_key_folders_red_test.go — RED rows for the key-folder half
// of the workspace undo: a deleted workspace's installed programs and
// document cache go with it, and a failed removal is reported. Installed
// programs and the document cache live
// outside the working folder, under the data folder's
// toolchains/environment/local/<key>/ and cache/documents/<key>/; a workspace
// that is undone (undoWorkspaceFolder, the phase-10 item of a new workspace)
// must take its key folders with it and must report a failed removal instead
// of leaving them silently behind.
//
// RED on the base: undoWorkspaceFolder removes only the workspace folder and
// its two stores, so every key-folder assertion below fails today. The
// positive controls (the workspace folder itself is gone, the undo returns
// without error) are green today.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// undoKeySeed plants one workspace's key folders for key
// "workspaces/<id>/work": an installed program in the local toolchain store
// and one cached document. Returns both roots for the assertions.
func undoKeySeed(t *testing.T, home, wsID string) (localRoot, cacheRoot string) {
	t.Helper()
	key := "workspaces/" + wsID + "/work"
	localRoot = filepath.Join(home, "toolchains", "environment", "local", filepath.FromSlash(key))
	cacheRoot = filepath.Join(home, "cache", "documents", filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Join(localRoot, "env", "bin"), 0o755); err != nil {
		t.Fatalf("seed local key folder: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localRoot, "env", "bin", "tool"), []byte("installed"), 0o755); err != nil {
		t.Fatalf("seed installed program: %v", err)
	}
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		t.Fatalf("seed cache key folder: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cacheRoot, "artifact.txt"), []byte("cached"), 0o644); err != nil {
		t.Fatalf("seed cached document: %v", err)
	}
	return localRoot, cacheRoot
}

// undoKeyGone fails the test while any key folder root still exists.
func undoKeyGone(t *testing.T, roots ...string) {
	t.Helper()
	for _, root := range roots {
		if _, statErr := os.Stat(root); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("the undone workspace's key folder %s must be gone after the undo (statErr=%v)", root, statErr)
		}
	}
}

// undoRestoreDirWrites undoes a DAC failure injection so clean-up can remove
// the tree; a failed clean-up is reported, never hidden.
func undoRestoreDirWrites(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Logf("clean-up: could not restore writes on %s: %v", dir, err)
		}
	})
}

// undoWorkspaceItem is the phase-10 journal item of a new workspace: the
// folder reservation of an imported workspace, already written.
func undoWorkspaceItem(wsID string) omnpkg.JournalItem {
	return omnpkg.JournalItem{
		Ref:    "bundle:workspace-undo-key-folders",
		Kind:   omnpkg.ElementTypeWorkspace,
		Target: wsID,
		Action: omnpkg.ItemActionAdd,
		Phase:  omnpkg.PhaseBeforeAgents,
		State:  omnpkg.ItemStateWritten,
	}
}

// Undoing a new workspace's folder item removes the workspace's key folders
// together with the workspace folder. RED on the base: the undo stops at the
// workspace folder, so both key-folder roots remain.
func TestWorkspaceUndoRemovesTheWorkspacesKeyFolders(t *testing.T) {
	h := newFakeHost(t)
	home := h.HomeDir
	if err := os.MkdirAll(workspace.WorkspaceDir(home, "w1"), 0o755); err != nil {
		t.Fatalf("seed workspace folder: %v", err)
	}
	localRoot, cacheRoot := undoKeySeed(t, home, "w1")

	kind, ok := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	if !ok {
		t.Fatalf("BLOCKED: the workspace kind is not registered — required by omnpkg.KindOf")
	}
	if err := kind.Undo(context.Background(), h, undoWorkspaceItem("w1")); err != nil {
		t.Fatalf("workspace undo of a written folder item failed: %v", err)
	}

	// Positive control: the undo ran and took the workspace folder with it.
	if _, statErr := os.Stat(workspace.WorkspaceDir(home, "w1")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("workspace folder still present after the undo (statErr=%v) — the control failed, the key-folder result is void", statErr)
	}
	undoKeyGone(t, localRoot, cacheRoot)
}

// A failed key-folder removal is reported by the undo, with the failing path
// named. RED on the base: nothing touches the key folders, so the undo
// succeeds while they survive. DAC failure injection needs an unprivileged
// user; under root the row cannot inject the failure and says so instead of
// pretending to pass.
func TestWorkspaceUndoReportsAFailedKeyFolderRemoval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	h := newFakeHost(t)
	home := h.HomeDir
	if err := os.MkdirAll(workspace.WorkspaceDir(home, "w1"), 0o755); err != nil {
		t.Fatalf("seed workspace folder: %v", err)
	}
	localRoot, _ := undoKeySeed(t, home, "w1")

	// Make the workspace's local key tree undeletable: its parent keeps only
	// read+execute. Registered after the seeding so clean-up (LIFO) restores
	// writes before the fixture teardown removes the tree.
	workspacesDir := filepath.Dir(localRoot)
	if err := os.Chmod(workspacesDir, 0o555); err != nil {
		t.Fatalf("inject DAC failure on %s: %v", workspacesDir, err)
	}
	undoRestoreDirWrites(t, workspacesDir)

	kind, ok := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	if !ok {
		t.Fatalf("BLOCKED: the workspace kind is not registered — required by omnpkg.KindOf")
	}
	err := kind.Undo(context.Background(), h, undoWorkspaceItem("w1"))
	if err == nil {
		t.Fatalf("undo succeeded while the key folder %s could not be removed — the failure must be reported, with the failing path named", localRoot)
	}
	if !strings.Contains(err.Error(), filepath.ToSlash(localRoot)) {
		t.Errorf("undo failure %q does not name the failing key folder %s — an operator cannot tell what survived", err.Error(), localRoot)
	}
}
