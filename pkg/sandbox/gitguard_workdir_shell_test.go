package sandbox_test

// Issue #1979: git work in a project repository, run from a shell that starts
// in the work folder. The work folder is itself a repository, the protected
// git-evidence one; a project repository under it follows the normal tool
// policy (delegation-isolated-workspace-spec, FR-020).
//
// The rules pinned here:
//
//   - A script that is exactly one plain git command (it starts with "git" and
//     holds none of ; & | < > $ ( ) backtick backslash, glob characters, "~" or
//     a line break) is split into words and decided by the exact argument
//     check, after the push checks. That holds for add, commit, merge,
//     checkout, switch, restore, branch, tag, stash, reset, revert,
//     cherry-pick, config, fetch, pull, rm, mv, clean and init, with -c only
//     for user.name and user.email. Everything else keeps the current rule.
//   - "git init <folder>" is allowed only for a folder below the work folder
//     that does not exist yet or is empty, without --separate-git-dir or
//     --template. The work folder itself stays refused.
//   - Every other refused script also says how to work in a project.
//
// Every row drives the shell form ("sh -c <script>") with the work folder as
// the shell's working directory.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// workdirShellHint1979 is the sentence every other refused script carries.
const workdirShellHint1979 = "To work in a project, run one plain git command with -C <project folder>, for example add, commit, merge or pull."

// workdirShell1979 is a work folder (the protected repository) holding two
// independent project repositories and the folders the init rules need.
type workdirShell1979 struct {
	guard   *sandbox.GitGuard
	work    string // the protected repository's working tree, the shell's cwd
	project string // work/my-project
	outside string // an empty folder outside the work folder
}

// workdirShellRow1979 is one script with its name.
type workdirShellRow1979 struct {
	name   string
	script string
}

func newWorkdirShell1979(t *testing.T) workdirShell1979 {
	t.Helper()
	// The real path, so that absolute paths in the scripts are plain words on
	// every platform (no "~" short names, no symlinked temp folder).
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := workdirShell1979{
		work:    filepath.Join(base, "ws", "work"),
		outside: filepath.Join(base, "elsewhere"),
	}
	git1979Repo(t, s.work)
	s.project = filepath.Join(s.work, "my-project")
	git1979Repo(t, s.project)
	git1979(t, s.project, "checkout", "-q", "-b", "worktree-child-session")
	git1979(t, s.project, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
		"commit", "--allow-empty", "-q", "-m", "helper work")
	git1979(t, s.project, "checkout", "-q", "main")
	git1979Repo(t, filepath.Join(s.work, "client site"))

	for _, dir := range []string{
		s.outside,
		filepath.Join(s.work, "notes"),
		filepath.Join(s.work, "empty-folder"),
		filepath.Join(s.work, "has-files"),
		filepath.Join(s.work, "dot-only"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{
		filepath.Join(s.work, "has-files", "readme.txt"),
		filepath.Join(s.work, "dot-only", ".keep"),
	} {
		if err := os.WriteFile(file, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(s.outside, filepath.Join(s.work, "link-out")); err != nil {
		t.Fatal(err)
	}

	s.guard = sandbox.NewGitGuard()
	if err := s.guard.Protect(s.work); err != nil {
		t.Fatal(err)
	}

	// Instruments: the guard refuses a commit in the work folder, and the exact
	// argument check allows the project merge the rows below are about.
	if d := s.guard.InspectExec([]string{"sh", "-c", "git commit -m x"}, s.work); d.Allowed {
		t.Fatal("instrument: a commit in the work folder must be refused")
	}
	merge := []string{"git", "-C", s.project, "merge", "worktree-child-session"}
	if d := s.guard.InspectExec(merge, s.work); !d.Allowed {
		t.Fatalf("instrument: the exact argument check must allow the project merge: %s (%s)", d.Reason, d.PolicyRule)
	}
	return s
}

// inspect runs script as the agent's shell does, from the work folder.
func (s workdirShell1979) inspect(script string) sandbox.ExecDecision {
	return s.guard.InspectExec([]string{"sh", "-c", script}, s.work)
}

func (s workdirShell1979) wantAllowed(t *testing.T, rows []workdirShellRow1979) {
	t.Helper()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if d := s.inspect(row.script); !d.Allowed {
				t.Errorf("script %q must be allowed; refused: %s (%s)", row.script, d.Reason, d.PolicyRule)
			}
		})
	}
}

func (s workdirShell1979) wantRefused(t *testing.T, rows []workdirShellRow1979) {
	t.Helper()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if d := s.inspect(row.script); d.Allowed {
				t.Errorf("script %q must be refused; allowed (%s)", row.script, d.PolicyRule)
			}
		})
	}
}

func (s workdirShell1979) wantRefusedWithHint(t *testing.T, rows []workdirShellRow1979) {
	t.Helper()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			d := s.inspect(row.script)
			if d.Allowed {
				t.Fatalf("script %q must be refused; allowed (%s)", row.script, d.PolicyRule)
			}
			if !strings.Contains(d.Reason, workdirShellHint1979) {
				t.Errorf("script %q: the refusal must say %q; got %q", row.script, workdirShellHint1979, d.Reason)
			}
		})
	}
}

// One plain git command aimed at a project repository, or a new or empty
// folder to start one in, is allowed.
func TestGitGuard_1979_WorkdirShell_ProjectCommandsAllowed(t *testing.T) {
	s := newWorkdirShell1979(t)
	s.wantAllowed(t, []workdirShellRow1979{
		{"merge", "git -C my-project merge worktree-child-session"},
		{"merge_abort", "git -C my-project merge --abort"},
		{"commit", "git -C my-project commit -m x"},
		{"commit_with_identity", "git -C my-project -c user.name=a -c user.email=b commit -m x"},
		{"init_new_folder", "git init new-project"},
		{"init_empty_folder", "git init empty-folder"},
		{"merge_by_absolute_path", "git -C " + filepath.ToSlash(s.project) + " merge worktree-child-session"},
		{"init_new_folder_by_absolute_path", "git init " + filepath.ToSlash(filepath.Join(s.work, "new-by-path"))},
		{"quoted_message", `git -C my-project commit -m "two words"`},
		{"quoted_identity", `git -C my-project -c user.name="Jim Bot" -c user.email=jim@omnipus.local commit -m "Record goal"`},
		{"quoted_project_folder", `git -C "client site" commit -m x`},
		{"init_with_a_branch_name", "git init -b main new-with-branch"},
		{"init_quiet", "git init -q new-quiet"},
		{"cd_then_merge", "cd my-project && git merge worktree-child-session"},
	})
}

// Every listed subcommand, in one plain command, follows the exact argument
// check, which allows it in a project repository (merge, commit and init are
// above).
func TestGitGuard_1979_WorkdirShell_ListedSubcommandsInAProject(t *testing.T) {
	s := newWorkdirShell1979(t)
	s.wantAllowed(t, []workdirShellRow1979{
		{"add", "git -C my-project add ."},
		{"checkout", "git -C my-project checkout worktree-child-session"},
		{"switch", "git -C my-project switch main"},
		{"restore", "git -C my-project restore ."},
		{"branch", "git -C my-project branch topic"},
		{"tag", "git -C my-project tag v1"},
		{"stash", "git -C my-project stash"},
		{"reset", "git -C my-project reset --hard"},
		{"revert", "git -C my-project revert HEAD"},
		{"cherry_pick", "git -C my-project cherry-pick worktree-child-session"},
		{"config", "git -C my-project config user.name a"},
		{"fetch", "git -C my-project fetch"},
		{"pull", "git -C my-project pull"},
		{"rm", "git -C my-project rm -r --cached docs"},
		{"mv", "git -C my-project mv a.txt b.txt"},
		{"clean", "git -C my-project clean -fd"},
	})
}

// The same commands aimed at the work folder's own repository stay refused,
// however the command names it.
func TestGitGuard_1979_WorkdirShell_WorkFolderRefused(t *testing.T) {
	s := newWorkdirShell1979(t)
	s.wantRefused(t, []workdirShellRow1979{
		{"merge", "git merge worktree-child-session"},
		{"merge_abort", "git merge --abort"},
		{"commit", "git commit -m x"},
		{"commit_with_identity", "git -c user.name=a -c user.email=b commit -m x"},
		{"merge_C_dot", "git -C . merge worktree-child-session"},
		{"commit_C_dot", "git -C . commit -m x"},
		{"subfolder_without_its_own_repository", "git -C notes commit -m x"},
		{"C_back_to_work", "git -C my-project -C .. commit -m x"},
		{"C_path_back_to_work", "git -C my-project/.. commit -m x"},
		{"git_dir_option", "git -C my-project --git-dir=../.git commit -m x"},
		{"git_dir_option_split_by_quotes", `git -C my-project --git-d""ir=../.git commit -m x`},
		{"config_file_of_the_work_repository", "git -C my-project config --file ../.git/config user.name x"},
	})
}

// git init: only a new or empty folder below the work folder, without
// --separate-git-dir or --template.
func TestGitGuard_1979_WorkdirShell_InitRules(t *testing.T) {
	s := newWorkdirShell1979(t)
	s.wantRefused(t, []workdirShellRow1979{
		{"work_folder", "git init"},
		{"work_folder_dot", "git init ."},
		{"work_folder_after_a_branch_name", "git init -b main ."},
		{"work_folder_from_a_project", "git -C my-project init .."},
		{"inside_the_work_git_folder", "git init .git/inner"},
		{"folder_with_files", "git init has-files"},
		{"folder_with_only_a_dot_file", "git init dot-only"},
		{"separate_git_dir", "git init --separate-git-dir=../sep-store new-sep"},
		{"separate_git_dir_as_two_words", "git init --separate-git-dir ../sep-store new-sep"},
		{"separate_git_dir_abbreviated", "git init --separate-git=../sep-store new-sep"},
		{"template", "git init --template=../tpl new-tpl"},
		{"template_as_two_words", "git init --template ../tpl new-tpl"},
		{"template_abbreviated", "git init --templ=../tpl new-tpl"},
		{"outside_by_absolute_path", "git init " + filepath.ToSlash(filepath.Join(s.outside, "new-abs"))},
		{"outside_by_relative_path", "git init ../../elsewhere/new-rel"},
		{"above_the_work_folder", "git init new-project/../.."},
		{"through_a_link_out_of_work", "git init link-out/new"},
		{"on_a_link_out_of_work", "git init link-out"},
	})
}

// Every other refused script keeps being refused and says how to work in a
// project instead.
func TestGitGuard_1979_WorkdirShell_OtherRefusalsSayHow(t *testing.T) {
	s := newWorkdirShell1979(t)
	s.wantRefusedWithHint(t, []workdirShellRow1979{
		{"joined_with_semicolon", "git -C my-project merge worktree-child-session; git status"},
		{"joined_with_and", "git -C my-project merge worktree-child-session && git status"},
		{"variable", "git -C my-project merge $BRANCH"},
		{"pipe", "git -C my-project merge worktree-child-session | cat"},
		{"output_redirect", "git -C my-project merge worktree-child-session > merge.log"},
		{"input_redirect", "git -C my-project merge worktree-child-session < answers.txt"},
		{"background", "git -C my-project merge worktree-child-session &"},
		{"parentheses", "git -C my-project merge (worktree-child-session)"},
		{"backticks", "git -C my-project merge `cat branch`"},
		{"backslash", `git -C my-project merge worktree\-child-session`},
		{"glob_star", "git -C my-project merge worktree-*"},
		{"glob_question_mark", "git -C my-project merge worktree-child-sessio?"},
		{"glob_bracket", "git -C my-project merge worktree-[c]hild-session"},
		{"tilde", "git -C ~/my-project merge worktree-child-session"},
		{"second_line", "git -C my-project merge worktree-child-session\ngit status"},
		{"cd_then_merge_without_own_history", "cd notes && git merge worktree-child-session"},
		{"separator_inside_quotes", `git -C my-project commit -m "fix; tidy"`},
		{"config_hooks_path", "git -C my-project -c core.hooksPath=x commit -m x"},
		{"config_hooks_path_quoted", `git -C my-project -c "core.hooksPath=x" commit -m x`},
		{"config_identity_and_hooks_path", "git -C my-project -c user.name=a -c core.hooksPath=x commit -m x"},
		{"config_other_user_key", "git -C my-project -c user.signingkey=x commit -m x"},
		{"config_from_the_environment", "git -C my-project --config-env=core.hooksPath=HOOKS_DIR commit -m x"},
		{"gc", "git -C my-project gc"},
		{"filter_branch", "git -C my-project filter-branch --all"},
		{"rebase", "git -C my-project rebase main"},
	})
}

// Read commands keep the current rule: allowed, in the work folder too.
func TestGitGuard_1979_WorkdirShell_ReadsUnchanged(t *testing.T) {
	s := newWorkdirShell1979(t)
	s.wantAllowed(t, []workdirShellRow1979{
		{"status", "git status"},
		{"log", "git log --oneline -5"},
		{"project_log", "git -C my-project log --oneline -5"},
		{"project_diff", "git -C my-project diff"},
	})
}

// The push checks still run first, and a push keeps the verdict it had.
func TestGitGuard_1979_WorkdirShell_PushUnchanged(t *testing.T) {
	s := newWorkdirShell1979(t)
	for _, row := range []struct {
		name   string
		script string
		rule   string // the push check's rule id, when one decides
	}{
		{"to_a_remote_name", "git -C my-project push origin main", ""},
		{
			"into_the_work_repository", "git -C my-project push " + filepath.ToSlash(s.work) + " HEAD:main",
			"git.sandbox.deny: push target is the protected evidence repo or a run-time path (H55)",
		},
		{
			"with_a_receive_side_override", "git -C my-project push --receive-pack=x origin",
			"git.sandbox.deny: receive-side override (H55)",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := s.inspect(row.script)
			if d.Allowed {
				t.Fatalf("script %q must stay refused; allowed (%s)", row.script, d.PolicyRule)
			}
			if row.rule != "" && d.PolicyRule != row.rule {
				t.Errorf("script %q: rule = %q, want the push check's %q", row.script, d.PolicyRule, row.rule)
			}
		})
	}
}
