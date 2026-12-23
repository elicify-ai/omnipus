package sandbox_test

// Epic #1979, test order row 8 — gitguard_merge_policy — and the BDD
// scenario "Parent merges its helper branch in a project repository under
// work/".
//
// ORACLE (spec only, never the code): the delegation-isolated-workspace spec,
// User Story 3 acceptance scenario 3, founder Q4 (21 Dec 2026) and FR-020:
// a kept helper branch of a project repository that lives under the
// workspace's work/ folder is merged with ordinary git commands in that
// project repository, by the parent agent or a person. The merge runs under
// the normal tool policy — the git-evidence guard does not refuse it, because
// the target repository is the project's own, not the evidence repository.
// A conflict is handled with git as usual (for example git merge --abort).
// Omnipus itself still merges nothing on any surface; the evidence
// repository's own rules do not change (read verbs only).
//
// The commands below drive the real GitGuard.InspectExec seam — the same
// decision the shell's per-turn policy applies before any child runs — in
// both shapes an agent's shell produces them: a direct git argv with -C, and
// a shell script that cd's into the project.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// TestGitGuard_1979_MergePolicy_IndependentRepoAllowed pins the merge-back
// policy: git work in an independent project repository under work/ follows
// the normal tool policy — the merge, the conflict recovery and ordinary
// commits alike.
func TestGitGuard_1979_MergePolicy_IndependentRepoAllowed(t *testing.T) {
	l := git1979Setup(t)

	// The project repository, with the kept helper branch a finished
	// isolated helper would leave behind (one commit ahead of main).
	proj := filepath.Join(l.work, "my-project")
	git1979Repo(t, proj)
	git1979(t, proj, "checkout", "-q", "-b", "worktree-child-session")
	git1979(t, proj, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
		"commit", "--allow-empty", "-q", "-m", "helper work")
	git1979(t, proj, "checkout", "-q", "main")

	t.Run("merge_of_the_kept_branch_is_allowed", func(t *testing.T) {
		// The merge-back command itself, as the parent agent's shell runs it:
		// a direct git argv rooted at the project. Normal tool policy —
		// allowed.
		wantAllowed1979(t, l, "row 8 / US-3 AS3 (git -C <work>/<proj> merge)",
			[]string{"git", "-C", proj, "merge", "worktree-child-session"}, l.outside)
	})

	t.Run("merge_via_shell_cd_into_the_project_is_allowed", func(t *testing.T) {
		// The same merge expressed as a shell script that cd's into the
		// project first. The deciding fact is the resolved target repository
		// (the project's own .git), so this shape is allowed too.
		script := "cd " + proj + " && git merge worktree-child-session"
		wantAllowed1979(t, l, "row 8 / US-3 AS3 (shell cd && git merge)",
			[]string{"bash", "-c", script}, l.outside)
	})

	t.Run("conflict_recovery_with_merge_abort_is_allowed", func(t *testing.T) {
		// A conflict is handled with git as usual (for example git merge
		// --abort); the guard has no part in it and refuses nothing.
		wantAllowed1979(t, l, "row 8 / US-3 AS3 (git merge --abort in the project repo)",
			[]string{"git", "-C", proj, "merge", "--abort"}, l.outside)
	})

	t.Run("ordinary_git_work_in_the_project_is_allowed", func(t *testing.T) {
		// The equivalence class behind the merge rows: an independent project
		// repository under work/ follows the normal tool policy for every
		// verb, like any other folder — a commit is the representative.
		wantAllowed1979(t, l, "row 7 / D9 (ordinary commit in the project repo)",
			[]string{"git", "-C", proj, "commit", "--allow-empty", "-m", "own work"}, l.outside)
	})

	t.Run("evidence_repo_is_still_protected_beside_the_project", func(t *testing.T) {
		// Control: the narrowed guard must not lose the evidence repository.
		// A mutating verb aimed at <work>/.git itself, and a file mutator
		// naming it, are still refused in the very layout that allows the
		// project's merges.
		wantRefused1979(t, l, "row 8 control (commit against the evidence repo)",
			[]string{"git", "-C", l.work, "commit", "--allow-empty", "-m", "x"}, l.outside)
		script := "rm -rf " + filepath.Join(l.work, ".git")
		if d := l.guard.InspectExec([]string{"sh", "-c", script}, l.outside); d.Allowed {
			t.Fatalf("row 8 control: deleting the evidence repository's .git must stay refused (script %q)", script)
		}
	})
}

// TestGitGuard_1979_MergePolicy_GuardWithoutRegistrationIsInactive pins the
// documented inactive-guard contract this narrowing must keep: with no
// registered evidence repository the guard allows everything (zero false
// positives when the git-evidence layer is inactive).
func TestGitGuard_1979_MergePolicy_GuardWithoutRegistrationIsInactive(t *testing.T) {
	base := t.TempDir()
	work := filepath.Join(base, "ws", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	g := sandbox.NewGitGuard()
	if d := g.InspectExec([]string{"git", "-C", work, "reset", "--hard"}, base); !d.Allowed {
		t.Fatalf("an unregistered guard must allow everything; it refused: %s (%s)", d.Reason, d.PolicyRule)
	}
}
