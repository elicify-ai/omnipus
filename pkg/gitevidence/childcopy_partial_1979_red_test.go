package gitevidence

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Spec delegation-isolated-workspace-spec.md FR-012 and FR-027 (#1979): a
// clean end is a folder deletion and nothing else. The project's branch of
// the copy's name is neither read nor deleted, and a removal that stops
// partway is one recorded state: the copy was only partly removed.
func TestChildCopy1979_Remove_LeavesTheProjectBranchAlone(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-moved")
	ccFetch(t, dir, copyDir, branch)
	// A person moves the project's branch of that name after the hand-over.
	moved := ccCommit(t, dir, "b.txt", "beta\n")
	ccGit(t, dir, "update-ref", "refs/heads/"+branch, moved)

	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	if err != nil || res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy(clean copy) = %+v, %v; want the folder removed", res, err)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder still present (stat err %v)", statErr)
	}
	if got := ccGit(t, dir, "rev-parse", "refs/heads/"+branch); got != moved {
		t.Fatalf("project branch %s = %s, want it left at %s", branch, got, moved)
	}
}

func TestChildCopy1979_Remove_PartwayFailureIsPartlyRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not stop the superuser")
	}
	dir, _ := ccRepo(t)
	base := ccCommit(t, dir, filepath.Join("sub", "keep.txt"), "keep\n")
	copyDir, branch := ccCopy(t, dir, base, "s-partway")
	ccFetch(t, dir, copyDir, branch)
	// The folder sub cannot be emptied, so the deletion stops partway.
	locked := filepath.Join(copyDir, "sub")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, base)
	if err == nil || !res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy(locked folder) = %+v, %v; want an error and the copy partly removed", res, err)
	}
	if _, statErr := os.Lstat(filepath.Join(locked, "keep.txt")); statErr != nil {
		t.Fatalf("setup: the locked file is gone, so nothing stopped the removal: %v", statErr)
	}
	if got := ccGit(t, dir, "rev-parse", "refs/heads/"+branch); got != base {
		t.Fatalf("project branch %s = %s, want it left at %s", branch, got, base)
	}
}

// A removal that stops partway is partly removed even when the copy's own
// git folder survives whole: its working files are gone, so the folder is no
// longer an intact copy (spec dataset D3 row 10).
func TestChildCopy1979_Remove_PartwayWithWholeGitFolderIsPartlyRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not stop the superuser")
	}
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-git-locked")
	ccFetch(t, dir, copyDir, branch)
	entries, err := os.ReadDir(copyDir)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing inside the copy's git folder can be deleted; the rest can.
	setGitDirModes := func(mode os.FileMode) {
		walkErr := filepath.WalkDir(filepath.Join(copyDir, ".git"), func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			return os.Chmod(p, mode)
		})
		if walkErr != nil {
			t.Errorf("set the git folder's modes: %v", walkErr)
		}
	}
	setGitDirModes(0o500)
	t.Cleanup(func() { setGitDirModes(0o700) })

	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	if _, statErr := os.Lstat(filepath.Join(copyDir, ".git", "HEAD")); statErr != nil {
		t.Fatalf("setup: the git folder did not survive: %v", statErr)
	}
	removed := 0
	for _, e := range entries {
		if _, statErr := os.Lstat(filepath.Join(copyDir, e.Name())); e.Name() != ".git" && errors.Is(statErr, os.ErrNotExist) {
			removed++
		}
	}
	if removed == 0 {
		t.Fatalf("setup: no working file was removed (%v), so the removal did not stop partway", entries)
	}
	if err == nil || !res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy(git folder locked) = %+v, %v after %d working files were removed; want an error and the copy partly removed", res, err, removed)
	}
}

// Nor is that branch read: one that cannot be read does not stop a clean end.
func TestChildCopy1979_Remove_DoesNotReadTheProjectBranch(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-unreadable-project")
	writeFile(t, dir, filepath.Join(".git", "refs", "heads", branch), "not a commit id\n")

	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	if err != nil || res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy(clean copy, unreadable project branch) = %+v, %v; want the folder removed", res, err)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder still present (stat err %v)", statErr)
	}
}
