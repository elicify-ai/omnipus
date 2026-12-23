// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 child copies, against installed git. Oracles: spec
// "delegation-isolated-workspace-spec.md" FR-007, FR-008, FR-012, FR-018,
// FR-024, FR-028, FR-029, FR-036, FR-037 and datasets D2 (base), D3
// (end-of-copy check and removal) and D5 (no repository callbacks).

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ccGit runs installed git in dir with a fixed identity and no system or
// global configuration, and fails the test on error.
func ccGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := ccGitErr(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(out)
}

func ccGitErr(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("installed git is required for the child-copy rows: %v", err)
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// ccRepo creates a project repository with one commit (a tracked file and a
// .gitignore for *.log) and returns its folder and that commit.
func ccRepo(t *testing.T) (dir, c0 string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ccGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "a.txt", "alpha\n")
	writeFile(t, dir, ".gitignore", "*.log\n")
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "c0")
	return dir, ccGit(t, dir, "rev-parse", "HEAD")
}

func ccCommit(t *testing.T, dir, file, content string) string {
	t.Helper()
	writeFile(t, dir, file, content)
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "change "+file)
	return ccGit(t, dir, "rev-parse", "HEAD")
}

// ccCacheOriginHead records a cached origin/HEAD at commit, as a fetch
// would leave it, without any network.
func ccCacheOriginHead(t *testing.T, dir, commit string) {
	t.Helper()
	ccGit(t, dir, "update-ref", "refs/remotes/origin/main", commit)
	ccGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
}

// ccCopy creates a child copy of dir at base and returns its folder and
// branch.
func ccCopy(t *testing.T, dir, base, session string) (copyDir, branch string) {
	t.Helper()
	copyDir = filepath.Join(filepath.Dir(dir), "children", session)
	branch = ChildCopyBranch(session)
	if err := CreateChildCopy(context.Background(), dir, copyDir, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	return copyDir, branch
}

func TestChildCopy1979_BranchName(t *testing.T) {
	if got := ChildCopyBranch("session_01ABC"); got != "worktree-session_01ABC" {
		t.Fatalf("ChildCopyBranch = %q, want worktree-session_01ABC (FR-008)", got)
	}
}

// D2 rows 1 and 4: a cached origin/HEAD is the base, and it wins over a
// detached local HEAD elsewhere.
func TestChildCopy1979_Base_CachedRemoteDefaultWinsOverDetachedHead(t *testing.T) {
	dir, c0 := ccRepo(t)
	c1 := ccCommit(t, dir, "b.txt", "beta\n")
	ccCacheOriginHead(t, dir, c0)
	ccGit(t, dir, "checkout", "-q", "--detach", c1)
	got, err := ResolveCopyBase(dir)
	if err != nil {
		t.Fatalf("ResolveCopyBase: %v", err)
	}
	if got != c0 {
		t.Fatalf("base = %s, want the cached origin/HEAD commit %s (not the detached HEAD %s)", got, c0, c1)
	}
}

// D2 row 2: remotes but no cached origin/HEAD, so the base is HEAD.
func TestChildCopy1979_Base_RemoteWithoutCachedDefaultUsesHead(t *testing.T) {
	dir, _ := ccRepo(t)
	c1 := ccCommit(t, dir, "b.txt", "beta\n")
	ccGit(t, dir, "remote", "add", "origin", filepath.Join(t.TempDir(), "nowhere"))
	got, err := ResolveCopyBase(dir)
	if err != nil {
		t.Fatalf("ResolveCopyBase: %v", err)
	}
	if got != c1 {
		t.Fatalf("base = %s, want HEAD %s", got, c1)
	}
}

// D2 row 3: no remote at all, so the base is HEAD.
func TestChildCopy1979_Base_NoRemoteUsesHead(t *testing.T) {
	dir, c0 := ccRepo(t)
	got, err := ResolveCopyBase(dir)
	if err != nil {
		t.Fatalf("ResolveCopyBase: %v", err)
	}
	if got != c0 {
		t.Fatalf("base = %s, want HEAD %s", got, c0)
	}
}

// D2 row 5: a detached HEAD with no cached default is the base.
func TestChildCopy1979_Base_DetachedHeadWithoutDefault(t *testing.T) {
	dir, c0 := ccRepo(t)
	c1 := ccCommit(t, dir, "b.txt", "beta\n")
	ccGit(t, dir, "checkout", "-q", "--detach", c0)
	got, err := ResolveCopyBase(dir)
	if err != nil {
		t.Fatalf("ResolveCopyBase: %v", err)
	}
	if got != c0 {
		t.Fatalf("base = %s, want the detached HEAD %s (main is at %s)", got, c0, c1)
	}
}

// R3 / D1 row 9: a repository without commits has nothing to base on.
func TestChildCopy1979_Base_UnbornRepositoryHasNoCommits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "empty")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ccGit(t, dir, "init", "-q", "-b", "main")
	if _, err := ResolveCopyBase(dir); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("ResolveCopyBase(unborn) error = %v, want ErrNoCommits", err)
	}
}

// R2 / D1 rows 7, 8 and 16: the named folder itself must be the repository.
func TestChildCopy1979_Inspect_NotARepository(t *testing.T) {
	dir, _ := ccRepo(t)
	plain := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(dir, "sub")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{
		"missing folder":             filepath.Join(t.TempDir(), "ghost"),
		"plain folder":               plain,
		"folder inside another repo": inside,
	} {
		if _, err := InspectRepository(p); !errors.Is(err, ErrNotARepository) {
			t.Errorf("%s: InspectRepository error = %v, want ErrNotARepository", name, err)
		}
	}
	if _, err := ResolveCopyBase(inside); !errors.Is(err, ErrNotARepository) {
		t.Errorf("ResolveCopyBase(folder inside a repo) error = %v, want ErrNotARepository (no upward search)", err)
	}
}

// R9 / D1 rows 13, 15, 22, 23: identity by resolved real paths, symlinks
// followed; an independent repository nested in the working tree is a
// different repository.
func TestChildCopy1979_Inspect_IdentityByResolvedPaths(t *testing.T) {
	record, c0 := ccRepo(t)
	recordID, err := InspectRepository(record)
	if err != nil {
		t.Fatalf("InspectRepository(record): %v", err)
	}

	alias := filepath.Join(t.TempDir(), "alias")
	if err = os.Symlink(record, alias); err != nil {
		t.Fatalf("symlink fixture: %v", err)
	}
	aliasID, err := InspectRepository(alias)
	if err != nil {
		t.Fatalf("InspectRepository(alias): %v", err)
	}
	if !SameRepository(aliasID, recordID) {
		t.Errorf("symlink alias %+v not recognised as the record repository %+v", aliasID, recordID)
	}

	nested := filepath.Join(record, "work", "project")
	if err = os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	ccGit(t, nested, "init", "-q", "-b", "main")
	nestedID, err := InspectRepository(nested)
	if err != nil {
		t.Fatalf("InspectRepository(nested): %v", err)
	}
	if SameRepository(nestedID, recordID) {
		t.Errorf("independent nested repository %+v matched the record repository %+v", nestedID, recordID)
	}

	linked := filepath.Join(t.TempDir(), "linked")
	ccGit(t, record, "worktree", "add", "-q", "--detach", linked, c0)
	linkedID, err := InspectRepository(linked)
	if err != nil {
		t.Fatalf("InspectRepository(linked worktree): %v", err)
	}
	if linkedID.CommonDir != recordID.CommonDir || !SameRepository(linkedID, recordID) {
		t.Errorf("linked worktree common dir %q, want the record repository's %q", linkedID.CommonDir, recordID.CommonDir)
	}
}

func TestChildCopy1979_BranchExists(t *testing.T) {
	dir, _ := ccRepo(t)
	ccGit(t, dir, "branch", "worktree-taken")
	for branch, want := range map[string]bool{"worktree-taken": true, "worktree-free": false} {
		got, err := BranchExists(dir, branch)
		if err != nil || got != want {
			t.Errorf("BranchExists(%s) = %v, %v; want %v, nil", branch, got, err, want)
		}
	}
}

// FR-007/FR-008: the copy is a linked worktree on its own new branch at the
// base; a clean copy checks clean.
func TestChildCopy1979_Create_LinkedWorktreeOnNewBranchAtBase(t *testing.T) {
	dir, c0 := ccRepo(t)
	c1 := ccCommit(t, dir, "b.txt", "beta\n")
	copyDir, branch := ccCopy(t, dir, c0, "s1")

	if got := ccGit(t, copyDir, "rev-parse", "HEAD"); got != c0 {
		t.Fatalf("copy HEAD = %s, want base %s (source HEAD is %s)", got, c0, c1)
	}
	if got := ccGit(t, copyDir, "symbolic-ref", "HEAD"); got != "refs/heads/"+branch {
		t.Fatalf("copy is on %s, want refs/heads/%s", got, branch)
	}
	if got := ccGit(t, dir, "rev-parse", "refs/heads/"+branch); got != c0 {
		t.Fatalf("branch %s in the source repository = %s, want %s", branch, got, c0)
	}
	changed, err := CheckChildCopy(context.Background(), copyDir, branch, c0)
	if err != nil || changed {
		t.Fatalf("CheckChildCopy(fresh copy) = %v, %v; want clean", changed, err)
	}
}

// D3 rows 1-5, 7-9: what counts as a change, against the saved base.
func TestChildCopy1979_Check_ChangedVersusClean(t *testing.T) {
	rows := []struct {
		name    string
		mutate  func(t *testing.T, copyDir string)
		changed bool
	}{
		{"nothing changed", func(*testing.T, string) {}, false},
		{"tracked file modified", func(t *testing.T, c string) { writeFile(t, c, "a.txt", "changed\n") }, true},
		{"untracked file added", func(t *testing.T, c string) { writeFile(t, c, "new.txt", "new\n") }, true},
		{"new commit, tree clean", func(t *testing.T, c string) { ccCommit(t, c, "c.txt", "gamma\n") }, true},
		{"only gitignored files", func(t *testing.T, c string) { writeFile(t, c, "build.log", "noise\n") }, false},
		{"change staged only", func(t *testing.T, c string) {
			writeFile(t, c, "a.txt", "staged\n")
			ccGit(t, c, "add", "a.txt")
		}, true},
		{"tracked file deleted", func(t *testing.T, c string) { deleteFile(t, c, "a.txt") }, true},
		{"tracked file renamed", func(t *testing.T, c string) { ccGit(t, c, "mv", "a.txt", "renamed.txt") }, true},
	}
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			dir, c0 := ccRepo(t)
			copyDir, branch := ccCopy(t, dir, c0, "s-row-"+string(rune('a'+i)))
			row.mutate(t, copyDir)
			changed, err := CheckChildCopy(context.Background(), copyDir, branch, c0)
			if err != nil {
				t.Fatalf("CheckChildCopy: %v", err)
			}
			if changed != row.changed {
				t.Fatalf("changed = %v, want %v", changed, row.changed)
			}
		})
	}
}

// D3 row 12 / FR-036: a source default that moved after admission does not
// change the comparison; the saved base decides.
func TestChildCopy1979_Check_ComparesAgainstSavedBaseNotMovedDefault(t *testing.T) {
	dir, c0 := ccRepo(t)
	ccCacheOriginHead(t, dir, c0)
	copyDir, branch := ccCopy(t, dir, c0, "s-moved")
	c1 := ccCommit(t, dir, "b.txt", "beta\n")
	ccGit(t, dir, "update-ref", "refs/remotes/origin/main", c1)
	if got, err := ResolveCopyBase(dir); err != nil || got != c1 {
		t.Fatalf("fixture: default did not move to %s (got %s, %v)", c1, got, err)
	}
	changed, err := CheckChildCopy(context.Background(), copyDir, branch, c0)
	if err != nil || changed {
		t.Fatalf("CheckChildCopy against saved base = %v, %v; want clean", changed, err)
	}
}

// D3 row 6 / FR-024: a vanished folder, or one that is no longer its own
// checkout, is a failed check, never "clean".
func TestChildCopy1979_Check_UndecidableIsAnError(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-gone")
	if err := os.Rename(copyDir, copyDir+"-moved-away"); err != nil {
		t.Fatal(err)
	}
	changed, err := CheckChildCopy(context.Background(), copyDir, branch, c0)
	if !errors.Is(err, ErrCopyMissing) || changed {
		t.Fatalf("CheckChildCopy(vanished) = %v, %v; want ErrCopyMissing", changed, err)
	}

	copy2, branch2 := ccCopy(t, dir, c0, "s-nogit")
	if err = os.Rename(filepath.Join(copy2, ".git"), filepath.Join(copy2, "dot-git-moved")); err != nil {
		t.Fatal(err)
	}
	changed, err = CheckChildCopy(context.Background(), copy2, branch2, c0)
	if !errors.Is(err, ErrCopyNotAWorktree) || changed {
		t.Fatalf("CheckChildCopy(no .git) = %v, %v; want ErrCopyNotAWorktree", changed, err)
	}
}

// R6 race and D5 row 2: an existing branch makes git refuse; the error
// quotes git's own output and no copy folder is left.
func TestChildCopy1979_Create_ExistingBranchRefusedWithGitOutput(t *testing.T) {
	dir, c0 := ccRepo(t)
	branch := ChildCopyBranch("s-taken")
	ccGit(t, dir, "branch", branch)
	copyDir := filepath.Join(filepath.Dir(dir), "children", "s-taken")
	err := CreateChildCopy(context.Background(), dir, copyDir, branch, c0)
	var ge *GitError
	if !errors.As(err, &ge) {
		t.Fatalf("CreateChildCopy(existing branch) error = %v, want *GitError", err)
	}
	if ge.Op != "worktree" || !strings.Contains(ge.Output, branch) {
		t.Fatalf("GitError = op %q output %q, want git's worktree output naming %s", ge.Op, ge.Output, branch)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder exists after the refused creation (stat err %v)", statErr)
	}
}

func TestChildCopy1979_Create_RefusesExistingFolderAndShortBase(t *testing.T) {
	dir, c0 := ccRepo(t)
	existing := filepath.Join(t.TempDir(), "occupied")
	if err := os.MkdirAll(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CreateChildCopy(context.Background(), dir, existing, "worktree-x", c0); err == nil {
		t.Fatal("CreateChildCopy into an existing folder succeeded, want an error")
	}
	if err := CreateChildCopy(context.Background(), dir, filepath.Join(t.TempDir(), "c"), "worktree-y", c0[:12]); err == nil {
		t.Fatal("CreateChildCopy with an abbreviated base succeeded, want an error")
	}
}

// D3 rows 1 and 5: a clean copy (gitignored files allowed) is removed,
// folder and branch.
func TestChildCopy1979_Remove_CleanCopyFolderAndBranch(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-clean")
	writeFile(t, copyDir, "build.log", "ignored\n")
	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	if err != nil || !res.FolderRemoved || !res.BranchRemoved {
		t.Fatalf("RemoveChildCopy(clean) = %+v, %v; want both removed", res, err)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder still present (stat err %v)", statErr)
	}
	if exists, berr := BranchExists(dir, branch); berr != nil || exists {
		t.Fatalf("branch %s still present (%v, %v)", branch, exists, berr)
	}
	if list := ccGit(t, dir, "worktree", "list", "--porcelain"); strings.Contains(list, copyDir) {
		t.Fatalf("worktree still registered:\n%s", list)
	}
}

// Removal is never forced: git refuses a copy with an untracked file, and
// nothing is removed.
func TestChildCopy1979_Remove_NeverForced(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-dirty")
	writeFile(t, copyDir, "work.txt", "keep me\n")
	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	var ge *GitError
	if !errors.As(err, &ge) || res.FolderRemoved || res.BranchRemoved {
		t.Fatalf("RemoveChildCopy(untracked file) = %+v, %v; want a git refusal and nothing removed", res, err)
	}
	if _, statErr := os.Stat(filepath.Join(copyDir, "work.txt")); statErr != nil {
		t.Fatalf("untracked work lost: %v", statErr)
	}
	if exists, _ := BranchExists(dir, branch); !exists {
		t.Fatalf("branch %s removed although the folder was kept", branch)
	}
}

// D3 row 10: the branch is deleted only while it still points at the base;
// otherwise the removal is partial and names the surviving branch.
func TestChildCopy1979_Remove_PartialWhenBranchMoved(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-partial")
	moved := ccCommit(t, copyDir, "c.txt", "gamma\n")
	ccGit(t, copyDir, "checkout", "-q", "--detach", c0)
	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	if err == nil || !res.FolderRemoved || res.BranchRemoved {
		t.Fatalf("RemoveChildCopy(branch moved) = %+v, %v; want folder removed, branch kept, error", res, err)
	}
	if got := ccGit(t, dir, "rev-parse", "refs/heads/"+branch); got != moved {
		t.Fatalf("surviving branch at %s, want the child's commit %s", got, moved)
	}
}

// D5 row 1 / FR-029: hooks, the file-system monitor and filter drivers set
// by the repository (one through an included config file) never run in an
// engine operation. The control runs the same operations through plain git
// and must see them run, so "nothing ran" cannot come from broken fixtures.
func TestChildCopy1979_EngineGitRunsNoRepositoryCallbacks(t *testing.T) {
	dir, _ := ccRepo(t)
	marker := filepath.Join(t.TempDir(), "callbacks-ran.txt")
	script := func(name string) string {
		p := filepath.Join(t.TempDir(), name+".sh")
		body := "#!/bin/sh\necho " + name + " >> \"" + marker + "\"\ncat 2>/dev/null\nexit 0\n"
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	writeFile(t, dir, ".gitattributes", "*.txt filter=mark\n")
	writeFile(t, dir, "b.txt", "beta\n")
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "attributes")
	base := ccGit(t, dir, "rev-parse", "HEAD")

	hook := script("post-checkout")
	if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "post-checkout"), mustRead(t, hook), 0o755); err != nil {
		t.Fatal(err)
	}
	ccGit(t, dir, "config", "core.fsmonitor", script("fsmonitor"))
	included := filepath.Join(t.TempDir(), "included.cfg")
	cfg := "[filter \"mark\"]\n\tsmudge = " + script("smudge") + "\n\tclean = " + script("clean") + "\n"
	if err := os.WriteFile(included, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ccGit(t, dir, "config", "include.path", included)

	ctx := context.Background()
	copyDir, branch := filepath.Join(filepath.Dir(dir), "children", "s-cb"), ChildCopyBranch("s-cb")
	if err := CreateChildCopy(ctx, dir, copyDir, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	if changed, err := CheckChildCopy(ctx, copyDir, branch, base); err != nil || changed {
		t.Fatalf("CheckChildCopy = %v, %v; want clean", changed, err)
	}
	if res, err := RemoveChildCopy(ctx, dir, copyDir, branch, base); err != nil || !res.FolderRemoved || !res.BranchRemoved {
		t.Fatalf("RemoveChildCopy = %+v, %v", res, err)
	}
	if got, err := os.ReadFile(marker); err == nil {
		t.Fatalf("repository callbacks ran during engine operations:\n%s", got)
	}

	control := filepath.Join(filepath.Dir(dir), "control")
	ccGit(t, dir, "worktree", "add", "-q", "-b", "control", control, base)
	writeFile(t, control, "b.txt", "beta changed\n")
	ccGit(t, control, "status", "--porcelain")
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("control: plain git ran no callback, so the fixture proves nothing: %v", err)
	}
	for _, want := range []string{"post-checkout", "smudge", "clean"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("control: callback %s did not run under plain git; marker:\n%s", want, got)
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FR-037: only this session's own leftover (its folder, a worktree of the
// same repository, checked out on its branch) is a recovery candidate.
func TestChildCopy1979_VerifyRecoveryCandidate(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-rec")
	if ok, err := VerifyRecoveryCandidate(dir, copyDir, branch); err != nil || !ok {
		t.Fatalf("own leftover: VerifyRecoveryCandidate = %v, %v; want true", ok, err)
	}
	if ok, err := VerifyRecoveryCandidate(dir, copyDir, ChildCopyBranch("s-other")); err != nil || ok {
		t.Fatalf("other session's branch name: = %v, %v; want false", ok, err)
	}
	if ok, err := VerifyRecoveryCandidate(dir, filepath.Join(t.TempDir(), "missing"), branch); err != nil || ok {
		t.Fatalf("missing folder: = %v, %v; want false", ok, err)
	}
	other, _ := ccRepo(t)
	if ok, err := VerifyRecoveryCandidate(dir, other, "main"); err != nil || ok {
		t.Fatalf("folder of another repository: = %v, %v; want false", ok, err)
	}
	ccGit(t, copyDir, "checkout", "-q", "-b", "elsewhere")
	if ok, err := VerifyRecoveryCandidate(dir, copyDir, branch); err != nil || ok {
		t.Fatalf("leftover on another branch: = %v, %v; want false", ok, err)
	}
}
