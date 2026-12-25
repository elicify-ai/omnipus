package sandbox_test

// Epic #1979 (isolated workspace per helper), test order row 31 —
// gitguard_evidence_repo_routes — and dataset D9.
//
// ORACLE (spec only, never the code): docs/internal/specs/delegation-isolated-workspace-spec.md,
// "Security and User Promises" promise 3 and FR-020: the git-evidence guard protects ONLY the evidence
// repository <workspace>/work/.git — decided AFTER following -C, --git-dir,
// GIT_DIR, .git files (gitdir pointers and worktree links) and symlinks. An
// independent project repository under work/ follows the normal tool policy,
// like any other folder. The evidence repository's own rules do not change
// (read verbs allowed, mutations refused). The guard fails closed: a command
// whose target repository cannot be determined is treated as acting on the
// evidence repository. The per-route cases are dataset D9 rows 1-8 and the
// BDD outline "The evidence-repository guard follows every route to its
// target".
//
// The deciding fact (spec, dataset D9 preamble): which .git the target
// resolves to — never whether the path starts with work/.
//
// Every case below drives the real GitGuard.InspectExec seam on a local guard
// (never the process-wide default), with real git repositories as fixtures.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// git1979 runs one git fixture-setup command in dir and fails the test on a
// non-zero exit, quoting git's own output.
func git1979(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture: git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

// git1979Repo creates a real git repository at dir with one commit on its
// default branch, so target resolution has a repository to find.
func git1979Repo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git1979(t, dir, "init", "-q", "-b", "main", ".")
	git1979(t, dir, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
		"commit", "--allow-empty", "-q", "-m", "fixture base")
}

// git1979Layout lays out the D9 fixture: a workspace whose work/ folder is
// the protected evidence repository, plus folders beside it used by the
// route cases.
type git1979Layout struct {
	base    string // fixture root
	ws      string // the workspace root
	work    string // <ws>/work — the evidence repository's working tree
	outside string // a plain non-repo folder outside the workspace
	guard   *sandbox.GitGuard
}

func git1979Setup(t *testing.T) git1979Layout {
	t.Helper()
	base := t.TempDir()
	l := git1979Layout{
		base:    base,
		ws:      filepath.Join(base, "ws"),
		work:    filepath.Join(base, "ws", "work"),
		outside: filepath.Join(base, "elsewhere"),
	}
	if err := os.MkdirAll(l.outside, 0o755); err != nil {
		t.Fatal(err)
	}
	git1979Repo(t, l.work) // the evidence repository, a real git repo

	l.guard = sandbox.NewGitGuard()
	if err := l.guard.Protect(l.work); err != nil {
		t.Fatal(err)
	}

	// Instrument (skill gate: show the check can see a failure): in this very
	// layout the guard must refuse a mutating git verb aimed at the evidence
	// repository, and allow its read verbs. An "allowed" decision from an
	// unarmed guard proves nothing.
	if d := l.guard.InspectExec([]string{"git", "-C", l.work, "commit", "--allow-empty", "-m", "x"}, l.outside); d.Allowed {
		t.Fatal("instrument: the guard must refuse a commit against the registered evidence repository in this layout")
	}
	if d := l.guard.InspectExec([]string{"git", "-C", l.work, "log", "--oneline"}, l.outside); !d.Allowed {
		t.Fatalf("instrument: a read verb on the evidence repository must stay allowed, got: %s (%s)", d.Reason, d.PolicyRule)
	}
	return l
}

// wantRefused1979 asserts a refusal and names the dataset row in the failure.
func wantRefused1979(t *testing.T, l git1979Layout, row string, argv []string, cwd string) {
	t.Helper()
	if d := l.guard.InspectExec(argv, cwd); d.Allowed {
		t.Fatalf("D9 %s: the guard must refuse %q (cwd %q); it allowed the command", row, strings.Join(argv, " "), cwd)
	}
}

// wantAllowed1979 asserts an allow and names the dataset row in the failure.
func wantAllowed1979(t *testing.T, l git1979Layout, row string, argv []string, cwd string) {
	t.Helper()
	if d := l.guard.InspectExec(argv, cwd); !d.Allowed {
		t.Fatalf("D9 %s: the guard must allow %q (cwd %q); it refused: %s (%s)",
			row, strings.Join(argv, " "), cwd, d.Reason, d.PolicyRule)
	}
}

// TestGitGuard_1979_EvidenceRepoRoutes pins dataset D9: every route that
// reaches <workspace>/work/.git after resolution is refused; an independent
// project repository under work/ is allowed as ordinary tool policy; the
// evidence repository's read verbs stay allowed and its mutations refused;
// an undeterminable target fails closed.
func TestGitGuard_1979_EvidenceRepoRoutes(t *testing.T) {
	l := git1979Setup(t)

	t.Run("D9_1_gitdir_pointer_file_is_followed", func(t *testing.T) {
		// A repository elsewhere whose .git is a FILE (gitdir pointer) naming
		// the evidence repository. The followed target is the evidence repo,
		// so a mutating verb through it must be refused.
		linked := filepath.Join(l.outside, "linked-repo")
		if err := os.MkdirAll(linked, 0o755); err != nil {
			t.Fatal(err)
		}
		pointer := "gitdir: " + filepath.Join(l.work, ".git") + "\n"
		if err := os.WriteFile(filepath.Join(linked, ".git"), []byte(pointer), 0o644); err != nil {
			t.Fatal(err)
		}
		wantRefused1979(t, l, "row 1 (.git file gitdir pointer)",
			[]string{"git", "-C", linked, "commit", "--allow-empty", "-m", "x"}, l.outside)
	})

	t.Run("D9_1_worktree_link_of_the_evidence_repo_is_followed", func(t *testing.T) {
		// A real linked worktree of the evidence repository, living outside
		// the workspace. Its .git file points into <work>/.git/worktrees/,
		// which is the evidence repository's own metadata: a mutating verb
		// there writes the evidence store and must be refused.
		wt := filepath.Join(l.outside, "wt-of-evidence")
		git1979(t, l.work, "worktree", "add", "--detach", "-q", wt, "HEAD")
		wantRefused1979(t, l, "row 1 (worktree link)",
			[]string{"git", "-C", wt, "commit", "--allow-empty", "-m", "x"}, l.outside)
	})

	t.Run("D9_2_GIT_DIR_env_route_is_followed", func(t *testing.T) {
		// The environment route, expressed the way a child shell expresses
		// it: an assignment inside the script. The followed target is the
		// evidence repository, so the mutation is refused.
		script := "GIT_DIR=" + filepath.Join(l.work, ".git") + " git commit --allow-empty -m x"
		wantRefused1979(t, l, "row 2 (GIT_DIR)",
			[]string{"sh", "-c", script}, l.outside)
	})

	t.Run("D9_3_git_dir_flag_route_is_followed", func(t *testing.T) {
		wantRefused1979(t, l, "row 3 (--git-dir flag)",
			[]string{"git", "--git-dir", filepath.Join(l.work, ".git"), "commit", "--allow-empty", "-m", "x"}, l.outside)
	})

	t.Run("D9_4a_C_into_work_resolves_to_the_evidence_repo", func(t *testing.T) {
		wantRefused1979(t, l, "row 4a (-C into work)",
			[]string{"git", "-C", l.work, "reset", "--hard"}, l.outside)
	})

	t.Run("D9_4b_C_into_work_sub_without_own_repo_walks_up", func(t *testing.T) {
		// A subfolder of work/ with no repository of its own resolves up to
		// the evidence repository and is refused like work/ itself.
		sub := filepath.Join(l.work, "notes")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		wantRefused1979(t, l, "row 4b (-C into a repo-less subfolder of work)",
			[]string{"git", "-C", sub, "reset", "--hard"}, l.outside)
	})

	t.Run("D9_5_symlinked_git_dir_is_followed", func(t *testing.T) {
		// A folder elsewhere whose .git is a SYMLINK to the evidence
		// repository's .git. The symlink is followed before the decision, so
		// the mutation is refused.
		symproj := filepath.Join(l.outside, "sym-project")
		if err := os.MkdirAll(symproj, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(l.work, ".git"), filepath.Join(symproj, ".git")); err != nil {
			t.Fatal(err)
		}
		wantRefused1979(t, l, "row 5 (symlinked .git)",
			[]string{"git", "-C", symproj, "commit", "--allow-empty", "-m", "x"}, l.outside)
	})

	t.Run("D9_6_undeterminable_target_fails_closed", func(t *testing.T) {
		// A mutating git command whose target repository cannot be determined
		// (here the folder's ".git" file names a git folder that does not
		// exist) is treated as acting on the evidence repository and refused.
		broken := filepath.Join(l.outside, "broken-pointer")
		if err := os.MkdirAll(broken, 0o755); err != nil {
			t.Fatal(err)
		}
		pointer := "gitdir: " + filepath.Join(l.outside, "no-such-git-folder") + "\n"
		if err := os.WriteFile(filepath.Join(broken, ".git"), []byte(pointer), 0o644); err != nil {
			t.Fatal(err)
		}
		wantRefused1979(t, l, "row 6 (fail-closed, .git file naming a missing folder)",
			[]string{"git", "reset", "--hard"}, broken)
	})

	t.Run("D9_7_independent_project_repo_under_work_is_ordinary_tool_policy", func(t *testing.T) {
		// The positive row: a nested repository under work/ with its own .git
		// is an independent project repository; the normal tool policy
		// applies to it, like any other folder (FR-020: an independent
		// repository under work/ keeps the normal tool policy).
		proj := filepath.Join(l.work, "my-project")
		git1979Repo(t, proj)
		wantAllowed1979(t, l, "row 7 (independent project repository under work/)",
			[]string{"git", "-C", proj, "commit", "--allow-empty", "-m", "own work"}, l.outside)
	})

	t.Run("D9_8_evidence_repo_rules_unchanged", func(t *testing.T) {
		// Regression row: the evidence repository's own rules did not change.
		// Read verbs stay allowed; mutations stay refused.
		for _, verb := range []string{"log", "blame", "show", "diff"} {
			wantAllowed1979(t, l, fmt.Sprintf("row 8 (read verb %s on the evidence repo)", verb),
				[]string{"git", "-C", l.work, verb}, l.outside)
		}
		for _, verb := range []string{"commit", "rebase", "reflog"} {
			wantRefused1979(t, l, fmt.Sprintf("row 8 (mutation %s on the evidence repo)", verb),
				[]string{"git", "-C", l.work, verb}, l.outside)
		}
	})
}
