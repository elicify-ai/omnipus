package agent

// plan_engine_replace_key_folders_red_test.go — the isolated copy's
// key-folder row at the ENGINE caller. When a workspace is replaced, its
// teardown (ResetMemberCheckout's replace semantics) tears down a member's
// prior resume tree before materializing the next one; the prior tree's
// installed programs (toolchains/environment/local/<key>/) and document cache
// (cache/documents/<key>/) must go with it, and a failed removal must be
// reported. The key-folder contract is driven here, at the caller, because
// the caller — not the checkout teardown package — owns the decision that a
// replaced tree's runtime places die with it.
//
// RED on the base: the replace removes only the tree, so the key folders
// survive into the next Play.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// A member's resume checkout is replaced: its key folders are removed with
// the prior tree. RED on the base: the second Play reuses the tree path, the
// old tree is torn down, and the key folders remain.
func TestResetMemberCheckoutReplaceRemovesTheKeyFolders(t *testing.T) {
	home := t.TempDir()

	// Workspace with its evidence repo and one boundary commit.
	workDir, err := workspace.EnsureWorkDir(home, "ws")
	if err != nil {
		t.Fatalf("EnsureWorkDir: %v", err)
	}
	repo, err := gitevidence.Open(workDir, gitevidence.WithRedactor(func(s string) string { return s }))
	if err != nil {
		t.Fatalf("gitevidence.Open: %v", err)
	}
	if writeErr := os.WriteFile(filepath.Join(workDir, "a.txt"), []byte("v1"), 0o600); writeErr != nil {
		t.Fatalf("write a.txt: %v", writeErr)
	}
	res, err := repo.Commit(gitevidence.BoundaryTask, gitevidence.CommitMeta{TaskID: "m-1", AgentID: "owner"}, []string{"a.txt"})
	if err != nil || res.Skipped {
		t.Fatalf("boundary commit: err=%v skipped=%v", err, res.Skipped)
	}

	// Pin the ladder to the subdir rung: the row is independent of system git.
	t.Setenv("PATH", t.TempDir())

	ts := task.New(filepath.Join(t.TempDir(), "tasks"))
	mustCreateTask(t, ts, &task.Task{ID: "m-1", Title: "m-1", WorkspaceID: "ws"})
	r := NewLastMemberCommitResolver(ts, home)

	// First Play: the resume tree is materialized, and (a prior turn) an
	// install landed in its keyed runtime places. A stale marker file goes
	// into the tree so the replace control below can tell the PRIOR tree from
	// the fresh one materialized at the same path.
	priorTree, err := r.ResetMemberCheckout("p", "m-1", res.Hash)
	if err != nil {
		t.Fatalf("first ResetMemberCheckout: %v", err)
	}
	staleMarker := filepath.Join(priorTree, "stale-from-first-play.txt")
	if err := os.WriteFile(staleMarker, []byte("first play"), 0o600); err != nil {
		t.Fatalf("seed stale marker: %v", err)
	}
	key := "workspaces/ws/resume/m-1"
	localRoot := filepath.Join(home, "toolchains", "environment", "local", filepath.FromSlash(key))
	cacheRoot := filepath.Join(home, "cache", "documents", filepath.FromSlash(key))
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

	// Second Play: replace semantics tear the prior tree down.
	if _, err := r.ResetMemberCheckout("p", "m-1", res.Hash); err != nil {
		t.Fatalf("replacing ResetMemberCheckout: %v", err)
	}

	// Positive control: the PRIOR tree is gone (the fresh tree materialized at
	// the same path carries none of its files).
	if _, statErr := os.Stat(staleMarker); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the prior tree's own file %s survived the replace (statErr=%v) — the control failed, the key-folder result is void", staleMarker, statErr)
	}
	// The prior tree's key folders must be gone with it.
	for _, root := range []string{localRoot, cacheRoot} {
		if _, statErr := os.Stat(root); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("the replaced member checkout's key folder %s must be gone with the prior tree (statErr=%v)", root, statErr)
		}
	}
}
