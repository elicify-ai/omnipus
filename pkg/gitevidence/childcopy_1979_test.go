// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 child copies (complete copies with their own .git), against
// installed git. Oracles: spec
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
// .gitignore for *.log, node_modules/ and dist/) and returns its folder
// and that commit.
func ccRepo(t *testing.T) (dir, c0 string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ccGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "a.txt", "alpha\n")
	writeFile(t, dir, ".gitignore", "*.log\nnode_modules/\ndist/\n")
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

// R9 / D1 rows 13, 15, 22, 23: identity by file identity (os.SameFile),
// never by path text; symlinks resolve to the same folder; an independent
// repository nested in the working tree is a different repository; a
// linked worktree shares the record repository's git folder.
func TestChildCopy1979_SameRepositoryAt_FileIdentity(t *testing.T) {
	record, c0 := ccRepo(t)
	id := func(dir string) RepoIdentity {
		t.Helper()
		got, err := InspectRepository(dir)
		if err != nil {
			t.Fatalf("InspectRepository(%s): %v", dir, err)
		}
		return got
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(record, alias); err != nil {
		t.Fatalf("symlink fixture: %v", err)
	}
	nested := filepath.Join(record, "work", "project")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	ccGit(t, nested, "init", "-q", "-b", "main")
	linked := filepath.Join(t.TempDir(), "linked")
	ccGit(t, record, "worktree", "add", "-q", "--detach", linked, c0)

	rows := []struct {
		name   string
		source RepoIdentity
		top    string
		want   bool
	}{
		{"the record folder itself", id(record), record, true},
		{"a symlink alias of the record folder", id(alias), record, true},
		{"the record folder named through a symlink", id(record), alias, true},
		{"a linked worktree of the record repository", id(linked), record, true},
		{"the record repository against its linked worktree", id(record), linked, true},
		{"an independent repository nested inside", id(nested), record, false},
		{"a missing record folder", id(record), filepath.Join(t.TempDir(), "ghost"), false},
	}
	for _, row := range rows {
		got, err := SameRepositoryAt(row.source, row.top)
		if err != nil || got != row.want {
			t.Errorf("%s: SameRepositoryAt = %v, %v; want %v, nil", row.name, got, err, row.want)
		}
	}

	// A record folder whose git link cannot be followed is an error, never
	// a silent "different repository".
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, broken, ".git", "gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n")
	if got, err := SameRepositoryAt(id(record), broken); err == nil {
		t.Fatalf("SameRepositoryAt(broken gitdir) = %v, nil; want an error", got)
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

// ccFetch takes the copy's branch into the source and fails the test on
// error.
func ccFetch(t *testing.T, dir, copyDir, branch string) {
	t.Helper()
	if err := FetchChildCopy(context.Background(), dir, copyDir, branch); err != nil {
		t.Fatalf("FetchChildCopy: %v", err)
	}
}

// ccFiles lists every regular file below root.
func ccFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// FR-007/FR-008: the copy is a repository of its own on a new branch at the
// base, with the base's full history, the source's origin URL and author
// identity, and only one thing shared with the source: the one line naming the
// source's objects folder. A plain .git folder, no commondir, no file of the
// source's object store linked in, no history copied. The source gains no
// branch until the end-of-run fetch.
func TestChildCopy1979_Create_CompleteCopyOnNewBranchAtBase(t *testing.T) {
	dir, c0 := ccRepo(t)
	c1 := ccCommit(t, dir, "b.txt", "beta\n")
	c2 := ccCommit(t, dir, "c.txt", "gamma\n")
	ccGit(t, dir, "remote", "add", "origin", "https://example.invalid/project.git")
	ccGit(t, dir, "config", "user.name", "Source Author")
	ccGit(t, dir, "config", "user.email", "source@example.invalid")
	copyDir, branch := ccCopy(t, dir, c1, "s1")

	if got := ccGit(t, copyDir, "rev-parse", "HEAD"); got != c1 {
		t.Fatalf("copy HEAD = %s, want base %s (source HEAD is %s)", got, c1, c2)
	}
	if got := ccGit(t, copyDir, "symbolic-ref", "HEAD"); got != "refs/heads/"+branch {
		t.Fatalf("copy is on %s, want refs/heads/%s", got, branch)
	}
	if got := ccGit(t, copyDir, "rev-list", "--count", "HEAD"); got != "2" {
		t.Fatalf("copy history has %s commits, want 2 (c0 and the base)", got)
	}
	if got := ccGit(t, copyDir, "rev-parse", "HEAD~1"); got != c0 {
		t.Fatalf("copy HEAD~1 = %s, want %s: the base's history must be complete", got, c0)
	}
	ccWantOneHistoryLink(t, dir, copyDir)
	for key, want := range map[string]string{
		"remote.origin.url": "https://example.invalid/project.git",
		"user.name":         "Source Author",
		"user.email":        "source@example.invalid",
	} {
		if got := ccGit(t, copyDir, "config", "--local", "--get", key); got != want {
			t.Errorf("copy config %s = %q, want %q", key, got, want)
		}
	}
	if err := VerifyCopyGitDir(copyDir, dir); err != nil {
		t.Fatalf("VerifyCopyGitDir(fresh copy) = %v, want a plain .git of its own", err)
	}
	srcFiles := ccFiles(t, filepath.Join(dir, ".git", "objects"))
	for _, cf := range ccFiles(t, filepath.Join(copyDir, ".git", "objects")) {
		ci, err := os.Stat(cf)
		if err != nil {
			t.Fatal(err)
		}
		for _, sf := range srcFiles {
			if si, serr := os.Stat(sf); serr == nil && os.SameFile(ci, si) {
				t.Fatalf("copy object file %s is a hardlink of the source's %s", cf, sf)
			}
		}
	}
	if exists, err := BranchExists(dir, branch); err != nil || exists {
		t.Fatalf("branch %s in the source before any end fetch = %v, %v; want absent", branch, exists, err)
	}
	ccFetch(t, dir, copyDir, branch)
	if got := ccGit(t, dir, "rev-parse", "refs/heads/"+branch); got != c1 {
		t.Fatalf("fetched branch %s in the source = %s, want %s", branch, got, c1)
	}
	changed, err := CheckChildCopy(context.Background(), dir, copyDir, branch, c1)
	if err != nil || changed {
		t.Fatalf("CheckChildCopy(fresh copy) = %v, %v; want clean", changed, err)
	}
}

// ccWantOneHistoryLink fails unless the copy's alternates file is exactly one
// line naming the source's objects folder, and the copy holds no packed
// history of its own (#1979).
func ccWantOneHistoryLink(t *testing.T, source, copyDir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(copyDir, ".git", "objects", "info", "alternates"))
	if err != nil {
		t.Fatalf("the copy has no link to the source's history: %v", err)
	}
	line, ended := strings.CutSuffix(string(data), "\n")
	if !ended || line == "" || strings.ContainsAny(line, "\r\n") {
		t.Fatalf("alternates = %q, want exactly one line", data)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(source, ".git", "objects"))
	if err != nil {
		t.Fatal(err)
	}
	if got, lineErr := filepath.EvalSymlinks(line); lineErr != nil || got != want {
		t.Fatalf("alternates names %q (%q, %v), want the source's objects folder %q", line, got, lineErr, want)
	}
	packs, err := filepath.Glob(filepath.Join(copyDir, ".git", "objects", "pack", "*.pack"))
	if err != nil || len(packs) != 0 {
		t.Fatalf("the copy holds packed history %v (%v), want none", packs, err)
	}
}

// D3 rows 1-5, 7-9: what counts as a change, against the saved base; a
// nested repository counts as changed.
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
		// Ignored files: a rule base already had keeps the copy clean (build
		// and install leftovers); a rule the helper added never hides work.
		{"only files base's .gitignore hides", func(t *testing.T, c string) { writeFile(t, c, "build.log", "noise\n") }, false},
		{"install folder base ignores, with a .gitignore '*' inside a package", func(t *testing.T, c string) {
			writeFile(t, c, filepath.Join("node_modules", "pkg", ".gitignore"), "*\n")
			writeFile(t, c, filepath.Join("node_modules", "pkg", "index.js"), "module\n")
		}, false},
		{"build folder base ignores", func(t *testing.T, c string) {
			writeFile(t, c, filepath.Join("dist", "out.js"), "built\n")
		}, false},
		{"file hidden by the source's exclude settings", func(t *testing.T, c string) {
			// ccCopy puts the copy at <parent>/children/<session>, the source at <parent>/project.
			source := filepath.Join(filepath.Dir(filepath.Dir(c)), "project")
			writeFile(t, source, filepath.Join(".git", "info", "exclude"), "*.tmp\n")
			writeFile(t, c, "scratch.tmp", "leftover\n")
		}, false},
		{"base's .gitignore changed to hide everything, plus a new file", func(t *testing.T, c string) {
			writeFile(t, c, ".gitignore", "*\n")
			writeFile(t, c, "work.txt", "the helper's work\n")
		}, true},
		{"new .gitignore '*' in a folder hiding a report", func(t *testing.T, c string) {
			writeFile(t, c, filepath.Join("work", ".gitignore"), "*\n")
			writeFile(t, c, filepath.Join("work", "report.md"), "the helper's report\n")
		}, true},
		{"new rule in a subfolder hiding a file further down", func(t *testing.T, c string) {
			writeFile(t, c, filepath.Join("deep", ".gitignore"), "b/\n.gitignore\n")
			writeFile(t, c, filepath.Join("deep", "a", "b", "file.txt"), "the helper's work\n")
		}, true},
		{"change staged only", func(t *testing.T, c string) {
			writeFile(t, c, "a.txt", "staged\n")
			ccGit(t, c, "add", "a.txt")
		}, true},
		{"tracked file deleted", func(t *testing.T, c string) { deleteFile(t, c, "a.txt") }, true},
		{"tracked file renamed", func(t *testing.T, c string) { ccGit(t, c, "mv", "a.txt", "renamed.txt") }, true},
		{"nested repository", func(t *testing.T, c string) {
			nested := filepath.Join(c, "vendor", "lib")
			if err := os.MkdirAll(nested, 0o700); err != nil {
				t.Fatal(err)
			}
			ccGit(t, nested, "init", "-q")
		}, true},
		{"nested repository in an ignored folder", func(t *testing.T, c string) {
			nested := filepath.Join(c, "out.log")
			if err := os.MkdirAll(nested, 0o700); err != nil {
				t.Fatal(err)
			}
			ccGit(t, nested, "init", "-q")
		}, true},
	}
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			dir, c0 := ccRepo(t)
			copyDir, branch := ccCopy(t, dir, c0, "s-row-"+string(rune('a'+i)))
			row.mutate(t, copyDir)
			ccFetch(t, dir, copyDir, branch)
			changed, err := CheckChildCopy(context.Background(), dir, copyDir, branch, c0)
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
	ccFetch(t, dir, copyDir, branch)
	changed, err := CheckChildCopy(context.Background(), dir, copyDir, branch, c0)
	if err != nil || changed {
		t.Fatalf("CheckChildCopy against saved base = %v, %v; want clean", changed, err)
	}
}

// D3 row 6 / FR-024: a vanished folder, one whose .git is gone, or one whose
// branch cannot be read is a failed check, never "clean" (#1979 spec: "a
// branch/tag/stash/HEAD read errors ... it never guesses clean"). The check
// runs before any hand-over, so the source need not have the branch.
func TestChildCopy1979_Check_UndecidableIsAnError(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-gone")
	ccFetch(t, dir, copyDir, branch)
	if err := os.Rename(copyDir, copyDir+"-moved-away"); err != nil {
		t.Fatal(err)
	}
	changed, err := CheckChildCopy(context.Background(), dir, copyDir, branch, c0)
	if !errors.Is(err, ErrCopyMissing) || changed {
		t.Fatalf("CheckChildCopy(vanished) = %v, %v; want ErrCopyMissing", changed, err)
	}

	copy2, branch2 := ccCopy(t, dir, c0, "s-nogit")
	ccFetch(t, dir, copy2, branch2)
	if err = os.Rename(filepath.Join(copy2, ".git"), filepath.Join(copy2, "dot-git-moved")); err != nil {
		t.Fatal(err)
	}
	changed, err = CheckChildCopy(context.Background(), dir, copy2, branch2, c0)
	if !errors.Is(err, ErrCopyNotAWorktree) || changed {
		t.Fatalf("CheckChildCopy(no .git) = %v, %v; want ErrCopyNotAWorktree", changed, err)
	}

	copy3, branch3 := ccCopy(t, dir, c0, "s-unreadable")
	writeFile(t, copy3, filepath.Join(".git", "refs", "heads", branch3), "not a commit id\n")
	changed, err = CheckChildCopy(context.Background(), dir, copy3, branch3, c0)
	if err == nil || changed {
		t.Fatalf("CheckChildCopy(unreadable branch) = %v, %v; want a failed check", changed, err)
	}
}

// FR-024 / D3 row 6: the check does not need the branch in the project. A
// clean copy the project has never received is unchanged; a changed one is
// changed.
func TestChildCopy1979_Check_BeforeAnyHandOver(t *testing.T) {
	dir, c0 := ccRepo(t)
	for _, row := range []struct {
		session string
		file    string
		changed bool
	}{{"s-unsent-clean", "", false}, {"s-unsent-changed", "new.txt", true}} {
		copyDir, branch := ccCopy(t, dir, c0, row.session)
		if row.file != "" {
			writeFile(t, copyDir, row.file, "new\n")
		}
		if got := ccGit(t, dir, "for-each-ref", "refs/heads/"+branch); got != "" {
			t.Fatalf("setup: the project already has %s: %s", branch, got)
		}
		changed, err := CheckChildCopy(context.Background(), dir, copyDir, branch, c0)
		if err != nil || changed != row.changed {
			t.Fatalf("CheckChildCopy(%s) = %v, %v; want changed=%v", row.session, changed, err, row.changed)
		}
	}
}

// #1979 spec refusal R6 and edge row 12 ("branch already in repo: refused,
// branch untouched"): the hand-over never forces a branch the source already
// has. It fails for that reason, names the branch, and the source branch still
// has exactly its old commit.
func TestChildCopy1979_Fetch_NeverForcesAnExistingSourceBranch(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-taken")
	ccCommit(t, copyDir, "child.txt", "child\n")
	other := ccCommit(t, dir, "other.txt", "other\n")
	ccGit(t, dir, "branch", branch, other)
	err := FetchChildCopy(context.Background(), dir, copyDir, branch)
	if err == nil {
		t.Fatal("FetchChildCopy(existing diverged branch) succeeded, want a refusal")
	}
	for _, part := range []string{branch, "does not contain", "not replaced"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("FetchChildCopy(existing diverged branch) error = %q, want it to contain %q", err, part)
		}
	}
	if got := ccGit(t, dir, "rev-parse", "refs/heads/"+branch); got != other {
		t.Fatalf("source branch moved to %s, want it kept at %s", got, other)
	}
}

func TestChildCopy1979_Create_RefusesExistingFolderAndShortBase(t *testing.T) {
	dir, c0 := ccRepo(t)
	existing := filepath.Join(t.TempDir(), "occupied")
	writeFile(t, existing, "keep.txt", "keep\n")
	if err := CreateChildCopy(context.Background(), dir, existing, "worktree-x", c0); !errors.Is(err, ErrCopyFolderExists) {
		t.Fatalf("CreateChildCopy into an existing folder = %v, want ErrCopyFolderExists", err)
	}
	if _, err := os.Stat(filepath.Join(existing, "keep.txt")); err != nil {
		t.Fatalf("the existing folder was touched: %v", err)
	}
	if err := CreateChildCopy(context.Background(), dir, filepath.Join(t.TempDir(), "c"), "worktree-y", c0[:12]); err == nil {
		t.Fatal("CreateChildCopy with an abbreviated base succeeded, want an error")
	}
}

// D3 rows 1 and 5: a clean copy (files base's own .gitignore hides
// allowed) is removed, folder and fetched source branch.
func TestChildCopy1979_Remove_CleanCopyFolderAndBranch(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-clean")
	writeFile(t, copyDir, "build.log", "ignored\n")
	writeFile(t, copyDir, filepath.Join("node_modules", "pkg", "index.js"), "module\n")
	ccFetch(t, dir, copyDir, branch)
	res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
	if err != nil || res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy(clean) = %+v, %v; want the folder removed", res, err)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder still present (stat err %v)", statErr)
	}
	// A clean end is a folder deletion only: the project's branch of that
	// name is neither read nor deleted (FR-012).
	if exists, berr := BranchExists(dir, branch); berr != nil || !exists {
		t.Fatalf("project branch %s = %v, %v; want it left in place", branch, exists, berr)
	}
}

// Removal is never forced: a copy with an untracked file, with a commit on
// its branch, or with work hidden by a .gitignore the helper added is kept
// whole.
func TestChildCopy1979_Remove_ChangedCopyIsKeptWhole(t *testing.T) {
	rows := []struct {
		name   string
		work   string // the helper's work that must survive, relative to the copy
		mutate func(t *testing.T, c, work string)
	}{
		{"untracked file", "work.txt", func(t *testing.T, c, w string) { writeFile(t, c, w, "keep me\n") }},
		{"new commit", "work.txt", func(t *testing.T, c, w string) { ccCommit(t, c, w, "keep me\n") }},
		{"new .gitignore '*' hiding itself and the work", filepath.Join("work", "report.md"), func(t *testing.T, c, w string) {
			writeFile(t, c, filepath.Join("work", ".gitignore"), "*\n")
			writeFile(t, c, w, "keep me\n")
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			dir, c0 := ccRepo(t)
			copyDir, branch := ccCopy(t, dir, c0, "s-dirty")
			row.mutate(t, copyDir, row.work)
			ccFetch(t, dir, copyDir, branch)
			res, err := RemoveChildCopy(context.Background(), dir, copyDir, branch, c0)
			if err == nil || res.PartlyRemoved {
				t.Fatalf("RemoveChildCopy(changed) = %+v, %v; want a refusal and nothing removed", res, err)
			}
			if _, statErr := os.Stat(filepath.Join(copyDir, row.work)); statErr != nil {
				t.Fatalf("work lost: %v", statErr)
			}
			if exists, _ := BranchExists(dir, branch); !exists {
				t.Fatalf("branch %s removed although the copy was kept", branch)
			}
		})
	}
}

// The admission clean-up deletes only a real folder: a link in its place is
// refused and its target untouched; a missing folder leaves nothing.
func TestChildCopy1979_SettleAdmissionCopy(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "children")
	partial := filepath.Join(parent, "s-partial")
	writeFile(t, partial, filepath.Join(".git", "objects", "pack", "tmp_pack"), "partial\n")
	if left, err := SettleAdmissionCopy(partial); err != nil || !left.Empty() {
		t.Fatalf("SettleAdmissionCopy(partial) = %+v, %v; want removed", left, err)
	}
	if _, err := os.Lstat(partial); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial folder still present: %v", err)
	}
	if left, err := SettleAdmissionCopy(filepath.Join(parent, "s-missing")); err != nil || !left.Empty() {
		t.Fatalf("SettleAdmissionCopy(missing) = %+v, %v; want nothing left", left, err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, target, "keep.txt", "keep\n")
	link := filepath.Join(parent, "s-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	left, err := SettleAdmissionCopy(link)
	if err == nil || left.Folder != link {
		t.Fatalf("SettleAdmissionCopy(link) = %+v, %v; want refused and reported", left, err)
	}
	if _, statErr := os.Stat(filepath.Join(target, "keep.txt")); statErr != nil {
		t.Fatalf("the link target was touched: %v", statErr)
	}
}

// ccScript writes a shell script that appends name to marker. Both paths use
// forward slashes: git and the shell read a Windows backslash as an escape
// (#1979).
func ccScript(t *testing.T, marker, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name+".sh")
	body := "#!/bin/sh\necho " + name + " >> \"" + filepath.ToSlash(marker) + "\"\ncat 2>/dev/null\nexit 0\n"
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(p)
}

// D5 row 1 / FR-029: hooks, the file-system monitor and filter drivers set
// by the source repository (one through an included config file) never run
// in an engine operation. The control runs plain git in a linked worktree
// and must see them run, so "nothing ran" cannot come from broken fixtures.
func TestChildCopy1979_EngineGitRunsNoSourceCallbacks(t *testing.T) {
	dir, _ := ccRepo(t)
	marker := filepath.Join(t.TempDir(), "callbacks-ran.txt")
	writeFile(t, dir, ".gitattributes", "*.txt filter=mark\n")
	writeFile(t, dir, "b.txt", "beta\n")
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "attributes")
	base := ccGit(t, dir, "rev-parse", "HEAD")

	for _, hook := range []string{"post-checkout", "reference-transaction"} {
		if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", hook), mustRead(t, ccScript(t, marker, hook)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ccGit(t, dir, "config", "core.fsmonitor", ccScript(t, marker, "fsmonitor"))
	included := filepath.Join(t.TempDir(), "included.cfg")
	cfg := "[filter \"mark\"]\n\tsmudge = " + ccScript(t, marker, "smudge") + "\n\tclean = " + ccScript(t, marker, "clean") + "\n"
	if err := os.WriteFile(included, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ccGit(t, dir, "config", "include.path", filepath.ToSlash(included))

	ctx := context.Background()
	copyDir, branch := filepath.Join(filepath.Dir(dir), "children", "s-cb"), ChildCopyBranch("s-cb")
	if err := CreateChildCopy(ctx, dir, copyDir, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	if err := FetchChildCopy(ctx, dir, copyDir, branch); err != nil {
		t.Fatalf("FetchChildCopy: %v", err)
	}
	if changed, err := CheckChildCopy(ctx, dir, copyDir, branch, base); err != nil || changed {
		t.Fatalf("CheckChildCopy = %v, %v; want clean", changed, err)
	}
	if res, err := RemoveChildCopy(ctx, dir, copyDir, branch, base); err != nil || res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy = %+v, %v", res, err)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder still present (stat err %v)", statErr)
	}
	if got, err := os.ReadFile(marker); err == nil {
		t.Fatalf("source repository callbacks ran during engine operations:\n%s", got)
	}

	control := filepath.Join(filepath.Dir(dir), "control")
	ccGit(t, dir, "worktree", "add", "-q", "-b", "control", control, base)
	// Keep the same length so Git has to read the content.
	writeFile(t, control, "b.txt", "BETA\n")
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

// FR-029: once the helper has worked in the copy, no engine git call reads
// the copy's configuration. A copy whose config names a foreign program
// (file-system monitor, filter drivers, hooks folder, a pager) is fetched
// from, checked and removed without any of them running; the control runs
// plain git status in the copy and must see the foreign program run.
func TestChildCopy1979_EngineGitNeverRunsTheCopysConfiguredPrograms(t *testing.T) {
	dir, _ := ccRepo(t)
	writeFile(t, dir, ".gitattributes", "*.txt filter=mark\n")
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "attributes")
	base := ccGit(t, dir, "rev-parse", "HEAD")
	ctx := context.Background()
	copyDir, branch := filepath.Join(filepath.Dir(dir), "children", "s-foreign"), ChildCopyBranch("s-foreign")
	if err := CreateChildCopy(ctx, dir, copyDir, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}

	marker := filepath.Join(t.TempDir(), "copy-programs-ran.txt")
	hooks := filepath.Join(t.TempDir(), "hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"post-checkout", "reference-transaction", "pre-auto-gc"} {
		if err := os.WriteFile(filepath.Join(hooks, hook), mustRead(t, ccScript(t, marker, hook)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ccGit(t, copyDir, "config", "core.fsmonitor", ccScript(t, marker, "fsmonitor"))
	ccGit(t, copyDir, "config", "core.hooksPath", filepath.ToSlash(hooks))
	ccGit(t, copyDir, "config", "filter.mark.clean", ccScript(t, marker, "clean"))
	ccGit(t, copyDir, "config", "filter.mark.smudge", ccScript(t, marker, "smudge"))
	ccGit(t, copyDir, "config", "core.pager", ccScript(t, marker, "pager"))
	ccGit(t, copyDir, "config", "uploadpack.packObjectsHook", ccScript(t, marker, "packobjects"))
	writeFile(t, copyDir, "a.txt", "alpha\n") // rewrite the same content: the stat data changes

	if err := FetchChildCopy(ctx, dir, copyDir, branch); err != nil {
		t.Fatalf("FetchChildCopy: %v", err)
	}
	if changed, err := CheckChildCopy(ctx, dir, copyDir, branch, base); err != nil || changed {
		t.Fatalf("CheckChildCopy = %v, %v; want clean", changed, err)
	}
	if res, err := RemoveChildCopy(ctx, dir, copyDir, branch, base); err != nil || res.PartlyRemoved {
		t.Fatalf("RemoveChildCopy = %+v, %v", res, err)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder still present (stat err %v)", statErr)
	}
	if got, err := os.ReadFile(marker); err == nil {
		t.Fatalf("programs named by the copy's configuration ran during engine operations:\n%s", got)
	}

	controlDir, controlBranch := filepath.Join(filepath.Dir(dir), "children", "s-control"), ChildCopyBranch("s-control")
	if err := CreateChildCopy(ctx, dir, controlDir, controlBranch, base); err != nil {
		t.Fatalf("CreateChildCopy(control): %v", err)
	}
	ccGit(t, controlDir, "config", "core.fsmonitor", ccScript(t, marker, "fsmonitor"))
	ccGit(t, controlDir, "status", "--porcelain")
	if got, err := os.ReadFile(marker); err != nil || !strings.Contains(string(got), "fsmonitor") {
		t.Fatalf("control: plain git in the copy did not run its configured program (%v), so the fixture proves nothing", err)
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

// FR-029: the source fetches only from a copy whose .git is a plain folder
// of its own; otherwise nothing is fetched and the error says why.
func TestChildCopy1979_VerifyCopyGitDir_RefusesAnythingShared(t *testing.T) {
	dir, c0 := ccRepo(t)
	rows := []struct {
		name  string
		plain string
		setup func(t *testing.T, copyDir string)
	}{
		{"alternates file", "its link to the project's history was changed", func(t *testing.T, c string) {
			writeFile(t, c, filepath.Join(".git", "objects", "info", "alternates"), filepath.Join(dir+"-other", ".git", "objects")+"\n")
		}},
		{"commondir pointer", "its .git folder points to another repository\x27s data", func(t *testing.T, c string) {
			writeFile(t, c, filepath.Join(".git", "commondir"), filepath.Join(dir, ".git")+"\n")
		}},
		{"link inside the object store", "its .git objects folder holds a link or a special file", func(t *testing.T, c string) {
			if err := os.Symlink(filepath.Join(dir, ".git", "objects", "info"), filepath.Join(c, ".git", "objects", "linked")); err != nil {
				t.Fatal(err)
			}
		}},
		{"object store is a link", "its .git objects folder is a link", func(t *testing.T, c string) {
			objects := filepath.Join(c, ".git", "objects")
			if err := os.Rename(objects, objects+"-moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(dir, ".git", "objects"), objects); err != nil {
				t.Fatal(err)
			}
		}},
		{".git is a link", "its .git folder is a link", func(t *testing.T, c string) {
			g := filepath.Join(c, ".git")
			if err := os.Rename(g, g+"-moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(dir, ".git"), g); err != nil {
				t.Fatal(err)
			}
		}},
		{".git is a gitdir file", "its .git folder is a file, not a folder", func(t *testing.T, c string) {
			g := filepath.Join(c, ".git")
			if err := os.Rename(g, g+"-moved"); err != nil {
				t.Fatal(err)
			}
			writeFile(t, c, ".git", "gitdir: "+filepath.Join(dir, ".git")+"\n")
		}},
	}
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			session := "s-unsafe-" + string(rune('a'+i))
			copyDir, branch := ccCopy(t, dir, c0, session)
			ccCommit(t, copyDir, "child.txt", "child\n")
			row.setup(t, copyDir)
			err := VerifyCopyGitDir(copyDir, dir)
			if !errors.Is(err, ErrCopyUnsafe) {
				t.Fatalf("VerifyCopyGitDir = %v, want ErrCopyUnsafe", err)
			}
			if got := PlainCopyProblem(err); got != row.plain {
				t.Fatalf("plain reason = %q, want %q", got, row.plain)
			}
			if fetchErr := FetchChildCopy(context.Background(), dir, copyDir, branch); !errors.Is(fetchErr, ErrCopyUnsafe) {
				t.Fatalf("FetchChildCopy = %v, want ErrCopyUnsafe and no fetch", fetchErr)
			}
			if exists, existsErr := BranchExists(dir, branch); existsErr != nil || exists {
				t.Fatalf("branch %s reached the source from an unsafe copy (%v, %v)", branch, exists, existsErr)
			}
		})
	}
}

// FR-037: only this session's own leftover (a plain copy of its own,
// checked out on its branch) is a recovery candidate; it is read without
// running git.
func TestChildCopy1979_VerifyRecoveryCandidate(t *testing.T) {
	dir, c0 := ccRepo(t)
	copyDir, branch := ccCopy(t, dir, c0, "s-rec")
	if ok, err := VerifyRecoveryCandidate(copyDir, dir, branch); err != nil || !ok {
		t.Fatalf("own leftover: VerifyRecoveryCandidate = %v, %v; want true", ok, err)
	}
	if ok, err := VerifyRecoveryCandidate(copyDir, dir, ChildCopyBranch("s-other")); err != nil || ok {
		t.Fatalf("other session's branch name: = %v, %v; want false", ok, err)
	}
	if ok, err := VerifyRecoveryCandidate(filepath.Join(t.TempDir(), "missing"), dir, branch); err != nil || ok {
		t.Fatalf("missing folder: = %v, %v; want false", ok, err)
	}
	other, _ := ccRepo(t)
	if ok, err := VerifyRecoveryCandidate(other, dir, branch); err != nil || ok {
		t.Fatalf("folder of another repository: = %v, %v; want false", ok, err)
	}
	unsafe, unsafeBranch := ccCopy(t, dir, c0, "s-rec-unsafe")
	writeFile(t, unsafe, filepath.Join(".git", "objects", "info", "alternates"), filepath.Join(dir+"-other", ".git", "objects")+"\n")
	if ok, err := VerifyRecoveryCandidate(unsafe, dir, unsafeBranch); err != nil || ok {
		t.Fatalf("leftover with a changed history link: = %v, %v; want false", ok, err)
	}
	ccGit(t, copyDir, "checkout", "-q", "-b", "elsewhere")
	if ok, err := VerifyRecoveryCandidate(copyDir, dir, branch); err != nil || ok {
		t.Fatalf("leftover on another branch: = %v, %v; want false", ok, err)
	}
}
