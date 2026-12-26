package agent

// plan_engine_replace_removal_error_red_test.go — the removal-error branch of
// the replace at the ENGINE caller: when removing what is installed for the
// prior tree fails, ResetMemberCheckout must report the wrapped error, hand
// back no checkout, and materialize no replacement tree.
//
// RED on the base: the base never removes what is installed for the prior
// tree, so the reset reports nothing and hands back a fresh checkout.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestResetMemberCheckoutReportsAFailedKeyFolderRemoval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	home := t.TempDir()

	// Workspace with its evidence repo and one boundary commit — the same
	// harness as the replace row beside this file.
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

	// First Play: the resume tree is materialized, and a real installation
	// sits in its keyed runtime places.
	priorTree, err := r.ResetMemberCheckout("p", "m-1", res.Hash)
	if err != nil {
		t.Fatalf("first ResetMemberCheckout: %v", err)
	}
	key := "workspaces/ws/resume/m-1"
	localRoot := filepath.Join(home, "toolchains", "environment", "local", filepath.FromSlash(key))
	cacheRoot := filepath.Join(home, "cache", "documents", filepath.FromSlash(key))
	if setupErr := os.MkdirAll(filepath.Join(localRoot, "env", "bin"), 0o755); setupErr != nil {
		t.Fatalf("seed local key folder: %v", setupErr)
	}
	if setupErr := os.WriteFile(filepath.Join(localRoot, "env", "bin", "tool"), []byte("installed"), 0o755); setupErr != nil {
		t.Fatalf("seed installed program: %v", setupErr)
	}
	if setupErr := os.MkdirAll(cacheRoot, 0o700); setupErr != nil {
		t.Fatalf("seed cache key folder: %v", setupErr)
	}
	if setupErr := os.WriteFile(filepath.Join(cacheRoot, "artifact.txt"), []byte("cached"), 0o644); setupErr != nil {
		t.Fatalf("seed cached document: %v", setupErr)
	}

	// Hold the installation in place: an env folder without the owner-write
	// bit cannot let go of its contents, so the removal below fails for an
	// ordinary user. The bit goes back before the tree is cleaned up.
	if setupErr := os.Chmod(filepath.Join(localRoot, "env"), 0o500); setupErr != nil {
		t.Fatalf("hold the installation: %v", setupErr)
	}
	t.Cleanup(func() {
		if chErr := os.Chmod(filepath.Join(localRoot, "env"), 0o755); chErr != nil {
			t.Errorf("clean-up: could not release the held installation: %v", chErr)
		}
	})

	// Second Play: the replace must pass the removal failure on.
	checkout, err := r.ResetMemberCheckout("p", "m-1", res.Hash)
	if err == nil {
		t.Fatalf("the replace must report the failed removal of what is installed for the earlier tree; checkout=%q", checkout)
	}
	if !strings.Contains(err.Error(), "remove what is installed for the earlier tree") {
		t.Fatalf("the error must name the failed removal of the installed places, got: %v", err)
	}
	if !errors.Is(err, environmentsetup.ErrPlacesRemain) {
		t.Fatalf("the error must carry the places-remain failure, got: %v", err)
	}
	// No checkout: a failed removal must not hand back a replacement tree.
	if checkout != "" {
		t.Fatalf("a replace whose removal failed must hand back no checkout, got %q", checkout)
	}
	if _, statErr := os.Stat(priorTree); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("no replacement tree may be materialized when the removal fails (statErr=%v)", statErr)
	}
}
