package sandbox_test

// Issue #2305: "cd <project> && git …" is allowed when "git -C <project> …"
// is allowed from the same start folder. A script with a further -C after git
// keeps the answer it has today.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	cdFolderPushSentence2305 = "To push a project that has its own git history, start git push in the project folder itself: set cwd to that folder."
	cdFolderSetCwd2305       = "Or set cwd to that folder."
)

// cdFolderFixture2305 holds two roots, the workspace's protected work folder
// and a connected folder outside it, each with a project repository named
// "project" and the folders the cases need.
type cdFolderFixture2305 struct {
	s                workdirShell1979
	workProject      string // s.work/project
	connectedProject string // s.outside/project
}

type cdFolderStart2305 struct {
	name    string
	cwd     string
	project string
}

func (f cdFolderFixture2305) starts() []cdFolderStart2305 {
	return []cdFolderStart2305{
		{name: "workspace", cwd: f.s.work, project: f.workProject},
		{name: "connected", cwd: f.s.outside, project: f.connectedProject},
	}
}

func newCdFolderFixture2305(t *testing.T) cdFolderFixture2305 {
	t.Helper()
	s := newWorkdirShell1979(t)
	f := cdFolderFixture2305{
		s:                s,
		workProject:      filepath.Join(s.work, "project"),
		connectedProject: filepath.Join(s.outside, "project"),
	}
	for _, project := range []string{f.workProject, f.connectedProject} {
		git1979Repo(t, project)
		git1979(t, project, "checkout", "-q", "-b", "worktree-child-session")
		git1979(t, project, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
			"commit", "--allow-empty", "-q", "-m", "helper work")
		git1979(t, project, "checkout", "-q", "main")
		if err := os.MkdirAll(filepath.Join(project, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(s.work, filepath.Join(project, "only-here")); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{s.work, s.outside} {
		if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
			t.Fatal(err)
		}
		git1979Repo(t, filepath.Join(root, "clients", "project"))
		for _, name := range []string{"-", "--", "~", "$D", "my_app-2.0", "café", "проект"} {
			git1979Repo(t, filepath.Join(root, name))
		}
		links := []struct{ name, target string }{
			{"to-project", filepath.Join(root, "project")},
			{"to-notes", filepath.Join(root, "notes")},
			{"to-work", s.work},
		}
		for _, l := range links {
			if err := os.Symlink(l.target, filepath.Join(root, l.name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Symlink(filepath.Join(s.outside, "notes"), filepath.Join(s.outside, "link-out")); err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(s.outside, "lib")
	git1979Repo(t, library)
	for _, item := range []struct {
		root    string
		project string
	}{
		{root: s.work, project: f.workProject},
		{root: s.outside, project: f.connectedProject},
	} {
		git1979(t, item.project, "worktree", "add", "-q", "--detach", filepath.Join(item.root, "linked"))
		git1979(t, item.project, "-c", "protocol.file.allow=always", "submodule", "add", "-q", library, "sub")
		git1979(t, item.project, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
			"commit", "-q", "-m", "add local library")
	}
	return f
}

// cdFolderRow2305 is one refusal row. atProject runs the row with the project
// folder itself as the starting folder. fixedCwd runs it with the given
// starting folder. connectedOnly runs the row only from the connected folder.
// want is the expected answer and stands in the row.
type cdFolderRow2305 struct {
	name          string
	script        string
	argv          []string
	fixedCwd      string
	atProject     bool
	connectedOnly bool
	want          bool
}

func cdFolderScript2305(name, script string) cdFolderRow2305 {
	return cdFolderRow2305{name: name, script: script, want: false}
}

func cdFolderConnectedScript2305(name, script string) cdFolderRow2305 {
	return cdFolderRow2305{name: name, script: script, connectedOnly: true, want: false}
}

func cdFolderScriptAt2305(name, script, cwd string) cdFolderRow2305 {
	return cdFolderRow2305{name: name, script: script, fixedCwd: cwd, want: false}
}

func cdFolderRows2305(f cdFolderFixture2305) []cdFolderRow2305 {
	return []cdFolderRow2305{
		cdFolderScript2305("semicolon_instead_of_and", "cd project; git commit -m x"),
		cdFolderScript2305("or_instead_of_and", "cd project || git commit -m x"),
		cdFolderScript2305("new_line", "cd project\ngit commit -m x"),
		cdFolderScript2305("command_before_cd", "mkdir a && cd project && git commit -m x"),
		cdFolderScript2305("second_git_command_after_it", "cd project && git commit -m x; git status"),
		cdFolderScript2305("second_cd", "cd project && cd project && git commit -m x"),
		cdFolderScript2305("pipe", "cd project && git commit -m x | cat"),
		cdFolderScript2305("redirection", "cd project && git commit -m x > out.log"),
		cdFolderScript2305("ampersand", "cd project && git commit -m x &"),
		cdFolderScript2305("comment_at_end", "cd project && git commit -m x # note"),
		cdFolderScript2305("bare_cd", "cd && git commit -m x"),
		cdFolderScript2305("cd_dash", "cd - && git commit -m x"),
		{name: "cd_dot", script: "cd . && git commit -m x", atProject: true, want: false},
		cdFolderScript2305("cd_dotdot", "cd .. && git commit -m x"),
		cdFolderScript2305("dot_slash_project", "cd ./project && git commit -m x"),
		cdFolderScript2305("two_levels", "cd clients/project && git commit -m x"),
		cdFolderScript2305("slash_at_end", "cd project/ && git commit -m x"),
		cdFolderScript2305("cd_double_dash", "cd -- project && git commit -m x"),
		cdFolderScript2305("pushd", "pushd project && git commit -m x"),
		cdFolderScript2305("backslash_in_name", `cd pro\ject && git commit -m x`),
		cdFolderScript2305("variable_in_name", "cd $D && git commit -m x"),
		cdFolderScript2305("quoted_variable_in_name", `cd "$D" && git commit -m x`),
		cdFolderScript2305("folder_created_by_the_same_command", "mkdir fresh && cd fresh && git commit -m x"),
		cdFolderScriptAt2305("two_dirs_back_to_work_reset", "cd .. && cd work && git reset --hard", f.s.work),
		cdFolderScriptAt2305("protected_folder_from_parent", "cd work && git commit -m x", filepath.Dir(f.s.work)),
		cdFolderScript2305("tilde_in_name", "cd ~ && git commit -m x"),
		cdFolderScript2305("backtick_in_name", "cd `pwd` && git commit -m x"),
		cdFolderScript2305("quotes_around_name", `cd "project" && git commit -m x`),
		cdFolderScript2305("missing_folder", "cd missing-folder && git commit -m x"),
		cdFolderScript2305("folder_without_its_own_history", "cd notes && git commit -m x"),
		{name: "subfolder_without_its_own_history", script: "cd src && git commit -m x", atProject: true, want: false},
		cdFolderConnectedScript2305("init_new_folder_in_connected_folder", "cd project && git init new"),
		{
			name: "bash_c",
			argv: []string{"bash", "-c", "cd project && git commit -m x"},
			want: false,
		},
		{
			name: "sh_c_with_one_more_argument",
			argv: []string{"sh", "-c", "cd project && git commit -m x", "extra"},
			want: false,
		},
	}
}

// cdFolderRuleStart2305 is one starting folder for a rule row.
type cdFolderRuleStart2305 struct {
	name string
	cwd  string
}

// cdFolderRuleRow2305 is one row of the shared rule table: the parts that
// follow "git -C <folder> " and "cd <folder> && git ". Both forms must give
// want from every start in starts.
type cdFolderRuleRow2305 struct {
	name   string
	folder string
	args   string
	want   bool
	starts []cdFolderRuleStart2305
}

func cdFolderRule2305(name, args string, want bool) cdFolderRuleRow2305 {
	return cdFolderRuleRow2305{name: name, folder: "project", args: args, want: want}
}

func cdFolderRuleFolder2305(name, folder, args string, want bool) cdFolderRuleRow2305 {
	return cdFolderRuleRow2305{name: name, folder: folder, args: args, want: want}
}

func cdFolderRuleStarts2305(name, folder, args string, want bool, starts ...cdFolderRuleStart2305) cdFolderRuleRow2305 {
	return cdFolderRuleRow2305{name: name, folder: folder, args: args, want: want, starts: starts}
}

func cdFolderRuleRows2305(f cdFolderFixture2305) []cdFolderRuleRow2305 {
	initTarget := filepath.ToSlash(filepath.Join(f.s.work, "new-project-by-path"))
	workConfig := filepath.ToSlash(filepath.Join(f.s.work, ".git", "config"))
	workGitDir := filepath.ToSlash(filepath.Join(f.s.work, ".git"))
	workDir := filepath.ToSlash(f.s.work)
	return []cdFolderRuleRow2305{
		cdFolderRule2305("merge", "merge worktree-child-session", true),
		cdFolderRule2305("merge_abort", "merge --abort", true),
		cdFolderRule2305("commit", "commit -m x", true),
		cdFolderRule2305("commit_with_identity", "-c user.name=a -c user.email=b commit -m x", true),
		cdFolderRule2305("quoted_message", `commit -m "two words"`, true),
		cdFolderRule2305("quoted_identity", `-c user.name="Jim Bot" -c user.email=jim@omnipus.local commit -m "Record goal"`, true),
		cdFolderRule2305("checkout", "checkout worktree-child-session", true),
		cdFolderRule2305("stash", "stash", true),
		cdFolderRule2305("reset", "reset --hard", true),
		cdFolderRule2305("revert", "revert HEAD", true),
		cdFolderRule2305("cherry_pick", "cherry-pick worktree-child-session", true),
		cdFolderRule2305("config", "config user.name a", true),
		cdFolderRule2305("rm", "rm -r --cached docs", true),
		cdFolderRule2305("clean", "clean -fd", true),
		cdFolderRule2305("init", "init "+initTarget, true),
		cdFolderRule2305("log", "log --oneline -5", true),
		cdFolderRule2305("diff", "diff", true),
		cdFolderRule2305("status", "status", true),
		cdFolderRuleFolder2305("my_app-2.0_allowed", "my_app-2.0", "commit -m x", true),
		cdFolderRuleFolder2305("link_to_project_allowed", "to-project", "commit -m x", true),
		cdFolderRuleFolder2305("linked_worktree_allowed", "linked", "commit -m x", true),
		cdFolderRuleFolder2305("accented_folder_allowed", "café", "commit -m x", true),
		cdFolderRuleFolder2305("non_latin_folder_allowed", "проект", "commit -m x", true),
		cdFolderRuleStarts2305("submodule", "sub", "commit -m x", true,
			cdFolderRuleStart2305{name: "workspace_project", cwd: f.workProject},
			cdFolderRuleStart2305{name: "connected_project", cwd: f.connectedProject},
		),
		cdFolderRule2305("config_file_protected_absolute", "config --file "+workConfig+" user.name x", false),
		cdFolderRule2305("git_dir_protected_absolute", "--git-dir="+workGitDir+" commit -m x", false),
		cdFolderRuleFolder2305("protected_work_folder_absolute", workDir, "commit -m x", false),
		cdFolderRuleFolder2305("link_to_protected_work", "to-work", "commit -m x", false),
		cdFolderRuleStarts2305("protected_work_folder_relative", "work", "commit -m x", false,
			cdFolderRuleStart2305{name: "parent", cwd: filepath.Dir(f.s.work)},
		),
	}
}

// cdFolderSameAnswerRow2305 is one of the rows whose two forms have answers
// written in the row for each starting folder. The cd-form expected answer is
// the same answer as before: it comes from the unchanged guard.
// The expected values are not derived from another field or from the guard.
type cdFolderSameAnswerRow2305 struct {
	name                        string
	folder                      string
	args                        string
	wantCWork                   bool
	wantCConnected              bool
	wantCDWorkSameAsBefore      bool
	wantCDConnectedSameAsBefore bool
}

type cdFolderSameAnswerCDRow2305 struct {
	name          string
	folder        string
	args          string
	wantWork      bool
	wantConnected bool
}

func cdFolderSameAnswerRows2305() []cdFolderSameAnswerRow2305 {
	return []cdFolderSameAnswerRow2305{
		{name: "git_dir_option", args: "--git-dir=../.git commit -m x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "git_dir_option_split_by_quotes", args: `--git-d""ir=../.git commit -m x`, wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "config_file_of_the_work_repository", args: "config --file ../.git/config user.name x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "joined_with_semicolon", args: "merge worktree-child-session; git status", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "joined_with_and", args: "merge worktree-child-session && git status", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "variable", args: "merge $BRANCH", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "pipe", args: "merge worktree-child-session | cat", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "output_redirect", args: "merge worktree-child-session > merge.log", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "input_redirect", args: "merge worktree-child-session < answers.txt", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "background", args: "merge worktree-child-session &", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "parentheses", args: "merge (worktree-child-session)", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "backticks", args: "merge `cat branch`", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "backslash", args: `merge worktree\-child-session`, wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "glob_star", args: "merge worktree-*", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "glob_question_mark", args: "merge worktree-child-sessio?", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "glob_bracket", args: "merge worktree-[c]hild-session", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "second_line", args: "merge worktree-child-session\ngit status", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "separator_inside_quotes", args: `commit -m "fix; tidy"`, wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "config_hooks_path", args: "-c core.hooksPath=x commit -m x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "config_hooks_path_quoted", args: `-c "core.hooksPath=x" commit -m x`, wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "config_identity_and_hooks_path", args: "-c user.name=a -c core.hooksPath=x commit -m x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "config_other_user_key", args: "-c user.signingkey=x commit -m x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "config_from_the_environment", args: "--config-env=core.hooksPath=HOOKS_DIR commit -m x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "gc", args: "gc", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "filter_branch", args: "filter-branch --all", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "rebase", args: "rebase main", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "add", args: "add .", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "switch", args: "switch main", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "restore", args: "restore .", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "branch", args: "branch topic", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "tag", args: "tag v1", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "fetch", args: "fetch", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "pull", args: "pull", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "mv", args: "mv a.txt b.txt", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: true, wantCDConnectedSameAsBefore: true},
		{name: "link-out", folder: "link-out", args: "commit -m x", wantCWork: true, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
		{name: "to-notes", folder: "to-notes", args: "commit -m x", wantCWork: false, wantCConnected: true, wantCDWorkSameAsBefore: false, wantCDConnectedSameAsBefore: false},
	}
}

// TestGitGuard_2305_CdFolder_SameAnswerAsBefore checks that these rows keep
// the same answer as before in the cd form (the unchanged guard) and the
// git -C answers written in the row.
func TestGitGuard_2305_CdFolder_SameAnswerAsBefore(t *testing.T) {
	f := newCdFolderFixture2305(t)
	rows := cdFolderSameAnswerRows2305()
	required := []string{
		"git_dir_option", "git_dir_option_split_by_quotes", "config_file_of_the_work_repository",
		"joined_with_semicolon", "joined_with_and", "variable", "pipe", "output_redirect",
		"input_redirect", "background", "parentheses", "backticks", "backslash", "glob_star",
		"glob_question_mark", "glob_bracket", "second_line", "separator_inside_quotes",
		"config_hooks_path", "config_hooks_path_quoted", "config_identity_and_hooks_path",
		"config_other_user_key", "config_from_the_environment", "gc", "filter_branch", "rebase",
		"add", "switch", "restore", "branch", "tag", "fetch", "pull", "mv",
		"link-out", "to-notes",
	}
	found := make(map[string]bool, len(rows))
	for _, row := range rows {
		found[row.name] = true
	}
	for _, name := range required {
		if !found[name] {
			t.Fatalf("required same-answer-as-before row %q is missing", name)
		}
	}
	for _, row := range rows {
		folder := row.folder
		if folder == "" {
			folder = "project"
		}
		for _, start := range f.starts() {
			t.Run(start.name+"/"+row.name, func(t *testing.T) {
				wantC, wantCD := row.wantCWork, row.wantCDWorkSameAsBefore
				if start.name == "connected" {
					wantC, wantCD = row.wantCConnected, row.wantCDConnectedSameAsBefore
				}
				withC := "git -C " + folder + " " + row.args
				withCD := "cd " + folder + " && git " + row.args
				dC := f.s.guard.InspectExec([]string{"sh", "-c", withC}, start.cwd)
				if dC.Allowed != wantC {
					t.Errorf("git -C form %q from %s: allowed=%t want=%t (%s | %s)",
						withC, start.name, dC.Allowed, wantC, dC.PolicyRule, dC.Reason)
				}
				dCD := f.s.guard.InspectExec([]string{"sh", "-c", withCD}, start.cwd)
				if dCD.Allowed != wantCD {
					t.Errorf("cd form %q from %s: allowed=%t want=%t (same answer as before; %s | %s)",
						withCD, start.name, dCD.Allowed, wantCD, dCD.PolicyRule, dCD.Reason)
				}
			})
		}
	}
	cdOnlyRows := []cdFolderSameAnswerCDRow2305{
		{name: "only-here", args: "-C only-here commit -m x", wantWork: false, wantConnected: false},
	}
	for _, row := range cdOnlyRows {
		for _, start := range f.starts() {
			t.Run(start.name+"/"+row.name, func(t *testing.T) {
				wantCD := row.wantWork
				if start.name == "connected" {
					wantCD = row.wantConnected
				}
				withCD := "cd project && git " + row.args
				dCD := f.s.guard.InspectExec([]string{"sh", "-c", withCD}, start.cwd)
				if dCD.Allowed != wantCD {
					t.Errorf("cd form %q from %s: allowed=%t want=%t (same answer as before; %s | %s)",
						withCD, start.name, dCD.Allowed, wantCD, dCD.PolicyRule, dCD.Reason)
				}
			})
		}
	}
}

func TestGitGuard_2305_CdFolder_ProjectWithoutOwnRepository(t *testing.T) {
	f := newCdFolderFixture2305(t)
	for _, start := range f.starts() {
		t.Run(start.name+"/git_C", func(t *testing.T) {
			wantC := start.name == "connected"
			withC := "git -C notes commit -m x"
			dC := f.s.guard.InspectExec([]string{"sh", "-c", withC}, start.cwd)
			if dC.Allowed != wantC {
				t.Errorf("git -C form %q from %s: allowed=%t want=%t (%s | %s)",
					withC, start.name, dC.Allowed, wantC, dC.PolicyRule, dC.Reason)
			}
		})
		t.Run(start.name+"/cd", func(t *testing.T) {
			withCD := "cd notes && git commit -m x"
			dCD := f.s.guard.InspectExec([]string{"sh", "-c", withCD}, start.cwd)
			if dCD.Allowed {
				t.Errorf("cd form %q from %s: allowed=%t want=false (%s | %s)",
					withCD, start.name, dCD.Allowed, dCD.PolicyRule, dCD.Reason)
			}
		})
	}
}

func TestGitGuard_2305_CdFolder_InitNew(t *testing.T) {
	f := newCdFolderFixture2305(t)
	const cWork, cConnected = true, true
	const cdWork, cdConnected = true, false
	for _, start := range f.starts() {
		wantC, wantCD := cWork, cdWork
		if start.name == "connected" {
			wantC, wantCD = cConnected, cdConnected
		}
		t.Run(start.name+"/git_C", func(t *testing.T) {
			withC := "git -C project init new"
			dC := f.s.guard.InspectExec([]string{"sh", "-c", withC}, start.cwd)
			if dC.Allowed != wantC {
				t.Errorf("git -C form %q from %s: allowed=%t want=%t (%s | %s)",
					withC, start.name, dC.Allowed, wantC, dC.PolicyRule, dC.Reason)
			}
		})
		t.Run(start.name+"/cd", func(t *testing.T) {
			withCD := "cd project && git init new"
			dCD := f.s.guard.InspectExec([]string{"sh", "-c", withCD}, start.cwd)
			if dCD.Allowed != wantCD {
				t.Errorf("cd form %q from %s: allowed=%t want=%t (%s | %s)",
					withCD, start.name, dCD.Allowed, wantCD, dCD.PolicyRule, dCD.Reason)
			}
		})
	}
}

func TestGitGuard_2305_CdFolder_CommitWithCwdAtProject(t *testing.T) {
	f := newCdFolderFixture2305(t)
	if err := sandbox.ProtectRepoWorkdir(f.s.work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.s.work) })
	identity := "-c user.name=Fixture -c user.email=fixture@example.invalid"
	for _, start := range f.starts() {
		t.Run(start.name, func(t *testing.T) {
			before := strings.TrimSpace(gitOutCdFolder2305(t, start.project, "rev-parse", "HEAD"))
			workBefore := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			msg := "commit-cwd-project-" + start.name
			script := "git " + identity + " commit --allow-empty -m " + msg
			res, err := sandbox.Run(context.Background(),
				[]string{"sh", "-c", script}, nil,
				sandbox.Limits{WorkspaceDir: start.project, TimeoutSeconds: 30},
			)
			if err != nil {
				t.Fatalf("Run %q failed: %v", script, err)
			}
			if res.ExitCode != 0 {
				t.Fatalf("Run %q exited %d: %s", script, res.ExitCode, res.Stderr)
			}
			after := strings.TrimSpace(gitOutCdFolder2305(t, start.project, "rev-parse", "HEAD"))
			if after == before {
				t.Errorf("commit with cwd at %s did not land: HEAD is still %s", start.project, before)
			}
			if got := strings.TrimSpace(gitOutCdFolder2305(t, start.project, "log", "-1", "--pretty=%s")); got != msg {
				t.Errorf("project commit message = %q, want %q", got, msg)
			}
			workAfter := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			if workAfter != workBefore {
				t.Errorf("commit changed the protected work folder HEAD from %s to %s", workBefore, workAfter)
			}
		})
	}
}

// The rule table asks every row in both forms, from all its start folders.
// Both forms must give the expected answer written in the row.
func TestGitGuard_2305_CdFolder_RuleTable(t *testing.T) {
	f := newCdFolderFixture2305(t)
	rows := cdFolderRuleRows2305(f)
	required := []string{
		"merge", "merge_abort", "commit", "commit_with_identity", "quoted_message", "quoted_identity",
		"checkout", "stash", "reset", "revert",
		"cherry_pick", "config", "rm", "clean", "init",
		"log", "diff", "status",
		"my_app-2.0_allowed", "link_to_project_allowed", "linked_worktree_allowed",
		"accented_folder_allowed", "non_latin_folder_allowed", "submodule",
		"config_file_protected_absolute", "git_dir_protected_absolute",
		"protected_work_folder_absolute", "link_to_protected_work", "protected_work_folder_relative",
	}
	found := make(map[string]bool, len(rows))
	for _, row := range rows {
		found[row.name] = true
	}
	for _, name := range required {
		if !found[name] {
			t.Fatalf("required rule row %q is missing", name)
		}
	}
	for _, row := range rows {
		starts := row.starts
		if len(starts) == 0 {
			for _, start := range f.starts() {
				starts = append(starts, cdFolderRuleStart2305{name: start.name, cwd: start.cwd})
			}
		}
		folder := row.folder
		if folder == "" {
			folder = "project"
		}
		for _, start := range starts {
			t.Run(start.name+"/"+row.name, func(t *testing.T) {
				withC := "git -C " + folder + " " + row.args
				withCD := "cd " + folder + " && git " + row.args
				dC := f.s.guard.InspectExec([]string{"sh", "-c", withC}, start.cwd)
				if dC.Allowed != row.want {
					t.Errorf("git -C form %q from %s: allowed=%t want=%t (%s | %s)",
						withC, start.name, dC.Allowed, row.want, dC.PolicyRule, dC.Reason)
				}
				dCD := f.s.guard.InspectExec([]string{"sh", "-c", withCD}, start.cwd)
				if dCD.Allowed != row.want {
					t.Errorf("cd form %q from %s: allowed=%t want=%t (%s | %s)",
						withCD, start.name, dCD.Allowed, row.want, dCD.PolicyRule, dCD.Reason)
				}
			})
		}
	}
}

// Every refusal row stays refused from the workspace folder and from a
// connected folder.
func TestGitGuard_2305_CdFolder_StaysRefused(t *testing.T) {
	f := newCdFolderFixture2305(t)
	rows := cdFolderRows2305(f)
	for _, start := range f.starts() {
		t.Run(start.name, func(t *testing.T) {
			for _, row := range rows {
				if row.script == "" && len(row.argv) == 0 {
					continue
				}
				if row.connectedOnly && start.name != "connected" {
					continue
				}
				t.Run(row.name, func(t *testing.T) {
					argv := row.argv
					if len(argv) == 0 {
						argv = []string{"sh", "-c", row.script}
					}
					cwd := start.cwd
					if row.fixedCwd != "" {
						cwd = row.fixedCwd
					}
					if row.atProject {
						cwd = start.project
					}
					d := f.s.guard.InspectExec(argv, cwd)
					if d.Allowed != row.want {
						t.Errorf("row from %s (cwd %s): argv=%q allowed=%t want=%t (%s | %s)",
							start.name, cwd, argv, d.Allowed, row.want, d.PolicyRule, d.Reason)
					}
				})
			}
		})
	}
}

// Push keeps its own refusal sentence in the cd form from both starts, and
// another refused command ends its refusal with the -C sentence and the cwd
// sentence. A real push works when cwd is the project folder itself, in the
// workspace folder and in a connected folder.
func TestGitGuard_2305_CdFolder_Push(t *testing.T) {
	f := newCdFolderFixture2305(t)
	for _, start := range f.starts() {
		t.Run(start.name+"/push_refused_with_its_own_sentence", func(t *testing.T) {
			script := "cd project && git push origin main"
			d := f.s.guard.InspectExec([]string{"sh", "-c", script}, start.cwd)
			if d.Allowed {
				t.Fatalf("script %q must be refused; allowed (%s)", script, d.PolicyRule)
			}
			if !strings.HasSuffix(d.Reason, cdFolderPushSentence2305) {
				t.Errorf("push refusal must end with %q; got %q", cdFolderPushSentence2305, d.Reason)
			}
			if strings.Contains(d.Reason, workdirShellHint1979) {
				t.Errorf("push refusal must use its own sentence, not %q; got %q", workdirShellHint1979, d.Reason)
			}
			if strings.Contains(d.Reason, cdFolderSetCwd2305) {
				t.Errorf("push refusal must not add %q; got %q", cdFolderSetCwd2305, d.Reason)
			}
			wantC := start.name == "connected"
			withC := "git -C project push origin main"
			dC := f.s.guard.InspectExec([]string{"sh", "-c", withC}, start.cwd)
			if dC.Allowed != wantC {
				t.Errorf("git -C push %q from %s: allowed=%t want=%t (%s | %s)",
					withC, start.name, dC.Allowed, wantC, dC.PolicyRule, dC.Reason)
			}
			if !wantC && !strings.HasSuffix(dC.Reason, cdFolderPushSentence2305) {
				t.Errorf("git -C push refusal from %s must end with %q; got %q",
					start.name, cdFolderPushSentence2305, dC.Reason)
			}
			if err := sandbox.ProtectRepoWorkdir(f.s.work); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.s.work) })
			if _, err := sandbox.Run(context.Background(),
				[]string{"sh", "-c", script}, nil,
				sandbox.Limits{WorkspaceDir: start.cwd, TimeoutSeconds: 30},
			); !errors.Is(err, sandbox.ErrGitEvidenceProtected) {
				t.Fatalf("Run %q from %s: want ErrGitEvidenceProtected, got %v", script, start.name, err)
			}
		})
	}
	for _, start := range f.starts() {
		t.Run(start.name+"/other_refused_command_keeps_the_existing_sentence", func(t *testing.T) {
			script := "cd project; git merge x"
			d := f.s.guard.InspectExec([]string{"sh", "-c", script}, start.cwd)
			if d.Allowed {
				t.Fatalf("script %q must be refused; allowed (%s)", script, d.PolicyRule)
			}
			fullHint := workdirShellHint1979 + " " + cdFolderSetCwd2305
			if !strings.HasSuffix(d.Reason, fullHint) {
				t.Errorf("refusal must end with %q; got %q", fullHint, d.Reason)
			}
			if strings.Contains(d.Reason, cdFolderPushSentence2305) {
				t.Errorf("refusal must not contain a push sentence; got %q", d.Reason)
			}
		})
	}
	for _, start := range f.starts() {
		t.Run(start.name+"/push_to_the_protected_work_refused", func(t *testing.T) {
			target := filepath.ToSlash(f.s.work)
			for _, script := range []string{
				"git -C project push " + target + " HEAD:main",
				"cd project && git push " + target + " HEAD:main",
				"git -C project push --receive-pack=x origin",
				"cd project && git push --receive-pack=x origin",
			} {
				d := f.s.guard.InspectExec([]string{"sh", "-c", script}, start.cwd)
				if d.Allowed {
					t.Errorf("push %q must stay refused from %s; allowed (%s)", script, start.name, d.PolicyRule)
				}
			}
		})
	}
	for _, start := range f.starts() {
		t.Run(start.name+"/push_with_cwd_to_the_project", func(t *testing.T) {
			if err := sandbox.ProtectRepoWorkdir(f.s.work); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.s.work) })
			bare := filepath.Join(t.TempDir(), "remote.git")
			gitOutCdFolder2305(t, filepath.Dir(bare), "init", "-q", "--bare", bare)
			gitOutCdFolder2305(t, start.project, "remote", "add", "origin", bare)
			before := strings.TrimSpace(gitOutCdFolder2305(t, start.project, "rev-parse", "HEAD"))
			workBefore := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			res, err := sandbox.Run(context.Background(),
				[]string{"sh", "-c", "git push origin main"}, nil,
				sandbox.Limits{WorkspaceDir: start.project, TimeoutSeconds: 30},
			)
			if err != nil {
				t.Fatalf("push with cwd at %s failed: %v", start.project, err)
			}
			if res.ExitCode != 0 {
				t.Fatalf("push with cwd at %s exited %d: %s", start.project, res.ExitCode, res.Stderr)
			}
			arrived := strings.TrimSpace(gitOutCdFolder2305(t, filepath.Dir(bare), "--git-dir", bare, "rev-parse", "refs/heads/main"))
			if arrived != before {
				t.Errorf("pushed commit did not arrive: bare has %s, project has %s", arrived, before)
			}
			workAfter := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			if workAfter != workBefore {
				t.Errorf("push changed the protected work folder HEAD from %s to %s", workBefore, workAfter)
			}
		})
	}
}

// A script with a further -C after git keeps its own expected answer: the
// git -C form is asked beside the cd form for each row and start folder.
func TestGitGuard_2305_CdFolder_FurtherC(t *testing.T) {
	f := newCdFolderFixture2305(t)
	rows := []struct {
		name        string
		cArgs       string
		cdArgs      string
		cWork       bool
		cConnected  bool
		cdWork      bool
		cdConnected bool
	}{
		{
			name:        "further_C_after_git",
			cArgs:       "-C src commit -m x",
			cdArgs:      "-C src commit -m x",
			cWork:       true,
			cConnected:  true,
			cdWork:      false,
			cdConnected: false,
		},
		{
			name:        "commit_reuses_message_option_C",
			cArgs:       "commit -C HEAD",
			cdArgs:      "commit -C HEAD",
			cWork:       true,
			cConnected:  true,
			cdWork:      false,
			cdConnected: false,
		},
		{
			name:        "C_back_to_work",
			cArgs:       "-C .. commit -m x",
			cdArgs:      "-C .. commit -m x",
			cWork:       false,
			cConnected:  true,
			cdWork:      false,
			cdConnected: false,
		},
	}
	for _, start := range f.starts() {
		for _, row := range rows {
			t.Run(start.name+"/"+row.name, func(t *testing.T) {
				wantC, wantCD := row.cWork, row.cdWork
				if start.name == "connected" {
					wantC, wantCD = row.cConnected, row.cdConnected
				}
				withC := "git -C project " + row.cArgs
				withCD := "cd project && git " + row.cdArgs
				dC := f.s.guard.InspectExec([]string{"sh", "-c", withC}, start.cwd)
				if dC.Allowed != wantC {
					t.Errorf("git -C form %q from %s: allowed=%t want=%t (%s | %s)",
						withC, start.name, dC.Allowed, wantC, dC.PolicyRule, dC.Reason)
				}
				dCD := f.s.guard.InspectExec([]string{"sh", "-c", withCD}, start.cwd)
				if dCD.Allowed != wantCD {
					t.Errorf("cd form %q from %s: allowed=%t want=%t (%s | %s)",
						withCD, start.name, dCD.Allowed, wantCD, dCD.PolicyRule, dCD.Reason)
				}
			})
		}
	}
}

// A submodule is committed in all three forms, from the work folder and from
// a connected folder. Each form makes a real commit in the submodule, and the
// superproject and protected work folder histories do not change.
func TestGitGuard_2305_CdFolder_SubmoduleCommits(t *testing.T) {
	f := newCdFolderFixture2305(t)
	if err := sandbox.ProtectRepoWorkdir(f.s.work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.s.work) })
	workBefore := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
	identity := "-c user.name=Fixture -c user.email=fixture@example.invalid"
	workSub := filepath.Join(f.workProject, "sub")
	connectedSub := filepath.Join(f.connectedProject, "sub")
	rows := []struct {
		name    string
		script  string
		cwd     string
		super   string
		sub     string
		message string
	}{
		{
			name:    "workspace/cd_sub",
			script:  "cd sub && git " + identity + " commit --allow-empty -m sub-cd-work",
			cwd:     f.workProject,
			super:   f.workProject,
			sub:     workSub,
			message: "sub-cd-work",
		},
		{
			name:    "workspace/git_C_sub",
			script:  "git -C sub " + identity + " commit --allow-empty -m sub-C-project-work",
			cwd:     f.workProject,
			super:   f.workProject,
			sub:     workSub,
			message: "sub-C-project-work",
		},
		{
			name:    "workspace/cwd_sub",
			script:  "git " + identity + " commit --allow-empty -m sub-cwd-work",
			cwd:     workSub,
			super:   f.workProject,
			sub:     workSub,
			message: "sub-cwd-work",
		},
		{
			name:    "workspace/git_C_from_root",
			script:  "git -C project/sub " + identity + " commit --allow-empty -m sub-C-root-work",
			cwd:     f.s.work,
			super:   f.workProject,
			sub:     workSub,
			message: "sub-C-root-work",
		},
		{
			name:    "connected/cd_sub",
			script:  "cd sub && git " + identity + " commit --allow-empty -m sub-cd-connected",
			cwd:     f.connectedProject,
			super:   f.connectedProject,
			sub:     connectedSub,
			message: "sub-cd-connected",
		},
		{
			name:    "connected/git_C_sub",
			script:  "git -C sub " + identity + " commit --allow-empty -m sub-C-project-connected",
			cwd:     f.connectedProject,
			super:   f.connectedProject,
			sub:     connectedSub,
			message: "sub-C-project-connected",
		},
		{
			name:    "connected/cwd_sub",
			script:  "git " + identity + " commit --allow-empty -m sub-cwd-connected",
			cwd:     connectedSub,
			super:   f.connectedProject,
			sub:     connectedSub,
			message: "sub-cwd-connected",
		},
		{
			name:    "connected/git_C_from_root",
			script:  "git -C project/sub " + identity + " commit --allow-empty -m sub-C-root-connected",
			cwd:     f.s.outside,
			super:   f.connectedProject,
			sub:     connectedSub,
			message: "sub-C-root-connected",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			subBefore := strings.TrimSpace(gitOutCdFolder2305(t, row.sub, "rev-parse", "HEAD"))
			superBefore := strings.TrimSpace(gitOutCdFolder2305(t, row.super, "rev-parse", "HEAD"))
			res, err := sandbox.Run(context.Background(),
				[]string{"sh", "-c", row.script}, nil,
				sandbox.Limits{WorkspaceDir: row.cwd, TimeoutSeconds: 30},
			)
			if err != nil {
				t.Fatalf("Run %q failed: %v", row.script, err)
			}
			if res.ExitCode != 0 {
				t.Fatalf("Run %q exited %d: %s", row.script, res.ExitCode, res.Stderr)
			}
			subAfter := strings.TrimSpace(gitOutCdFolder2305(t, row.sub, "rev-parse", "HEAD"))
			if subAfter == subBefore {
				t.Errorf("the submodule commit did not land: HEAD is still %s", subBefore)
			}
			if got := strings.TrimSpace(gitOutCdFolder2305(t, row.sub, "log", "-1", "--pretty=%s")); got != row.message {
				t.Errorf("submodule commit message = %q, want %q", got, row.message)
			}
			superAfter := strings.TrimSpace(gitOutCdFolder2305(t, row.super, "rev-parse", "HEAD"))
			if superAfter != superBefore {
				t.Errorf("the superproject HEAD changed from %s to %s", superBefore, superAfter)
			}
			workAfter := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			if workAfter != workBefore {
				t.Errorf("the protected work folder HEAD changed from %s to %s", workBefore, workAfter)
			}
		})
	}
}

// A script that names the protected work folder through a second -C stays
// refused, and the protected history does not change.
func TestGitGuard_2305_CdFolder_ProtectedHistoryUnchanged(t *testing.T) {
	for _, row := range []struct {
		name      string
		script    string
		connected bool
	}{
		{
			name:   "workspace_start_back_to_work_refused",
			script: "cd project && git -C .. commit --allow-empty -m x",
		},
		{
			name:      "connected_start_back_to_work_refused",
			script:    "cd project && git -C ../../ws/work commit --allow-empty -m x",
			connected: true,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCdFolderFixture2305(t)
			start := f.starts()[0]
			if row.connected {
				start = f.starts()[1]
			}
			d := f.s.guard.InspectExec([]string{"sh", "-c", row.script}, start.cwd)
			if d.Allowed {
				t.Fatalf("script %q must be refused from %s; allowed (%s)", row.script, start.name, d.PolicyRule)
			}
			if err := sandbox.ProtectRepoWorkdir(f.s.work); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.s.work) })
			before := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			if _, err := sandbox.Run(context.Background(),
				[]string{"sh", "-c", row.script}, nil,
				sandbox.Limits{WorkspaceDir: start.cwd, TimeoutSeconds: 30},
			); !errors.Is(err, sandbox.ErrGitEvidenceProtected) {
				t.Fatalf("Run %q from %s: want ErrGitEvidenceProtected, got %v", row.script, start.name, err)
			}
			after := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			if after != before {
				t.Errorf("protected history changed from %s to %s", before, after)
			}
		})
	}
}

// gitOutCdFolder2305 runs one git fixture command in dir and returns its
// output.
func gitOutCdFolder2305(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture: git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return string(out)
}

func cdFolderEnvWithout2305(env []string, key string) []string {
	out := make([]string, 0, len(env))
	prefix := key + "="
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return out
}

type cdFolderPrograms2305 struct {
	vars []string
}

func (p cdFolderPrograms2305) AttachTo(cmd *exec.Cmd) error {
	cmd.Env = append(cmd.Env, p.vars...)
	return nil
}

// With CDPATH naming a folder that holds another project of the same name,
// the shell itself goes to the other one; through sandbox.Run the CDPATH no
// longer reaches the child, so the commit lands in the right project and the
// other one stays unchanged. A variable set beside CDPATH still arrives.
func TestGitGuard_2305_CdFolder_CDPATH(t *testing.T) {
	t.Run("control_plain_shell_goes_to_the_other_project", func(t *testing.T) {
		f := newCdFolderFixture2305(t)
		decoyBase := t.TempDir()
		if err := os.MkdirAll(filepath.Join(decoyBase, "project"), 0o755); err != nil {
			t.Fatal(err)
		}
		git1979Repo(t, filepath.Join(decoyBase, "project"))
		cmd := exec.Command("sh", "-c", "cd project >/dev/null && pwd -P")
		cmd.Dir = f.s.work
		cmd.Env = append(cdFolderEnvWithout2305(os.Environ(), "CDPATH"), "CDPATH="+decoyBase)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("control shell failed: %v\n%s", err, out)
		}
		want, err := filepath.EvalSymlinks(filepath.Join(decoyBase, "project"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Errorf("control: plain shell with CDPATH went to %q, want %q", got, want)
		}
	})

	for _, row := range []struct {
		name         string
		fromPrograms bool
		keep         string
		connected    bool
	}{
		{"cdpath_from_private_variables", false, "KEEP_PRIVATE", false},
		{"cdpath_from_program_variables", true, "KEEP_PROGRAM", false},
		{"connected_cdpath_from_private_variables", false, "KEEP_PRIVATE", true},
		{"connected_cdpath_from_program_variables", true, "KEEP_PROGRAM", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCdFolderFixture2305(t)
			startRoot, rightProject := f.s.work, f.workProject
			if row.connected {
				startRoot, rightProject = f.s.outside, f.connectedProject
			}
			decoyBase := t.TempDir()
			if err := os.MkdirAll(filepath.Join(decoyBase, "project"), 0o755); err != nil {
				t.Fatal(err)
			}
			git1979Repo(t, filepath.Join(decoyBase, "project"))
			var env []string
			var programs sandbox.ChildAttachment
			if row.fromPrograms {
				programs = cdFolderPrograms2305{vars: []string{"CDPATH=" + decoyBase, row.keep + "=yes"}}
			} else {
				env = []string{"CDPATH=" + decoyBase, row.keep + "=yes"}
			}
			if err := sandbox.ProtectRepoWorkdir(f.s.work); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.s.work) })
			lim := sandbox.Limits{WorkspaceDir: startRoot, TimeoutSeconds: 30, Programs: programs}
			rightBefore := strings.TrimSpace(gitOutCdFolder2305(t, rightProject, "rev-parse", "HEAD"))
			decoyBefore := strings.TrimSpace(gitOutCdFolder2305(t, filepath.Join(decoyBase, "project"), "rev-parse", "HEAD"))
			workBefore := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			script := "cd project && git -c user.name=Fixture -c user.email=fixture@example.invalid commit --allow-empty -m x"
			res, err := sandbox.Run(context.Background(), []string{"sh", "-c", script}, env, lim)
			if err != nil {
				t.Fatalf("Run %q failed: %v", script, err)
			}
			if res.ExitCode != 0 {
				t.Fatalf("Run %q exited %d: %s", script, res.ExitCode, res.Stderr)
			}
			rightAfter := strings.TrimSpace(gitOutCdFolder2305(t, rightProject, "rev-parse", "HEAD"))
			if rightAfter == rightBefore {
				t.Errorf("the commit did not land in the right project: HEAD is still %s", rightBefore)
			}
			if got := strings.TrimSpace(gitOutCdFolder2305(t, rightProject, "log", "-1", "--pretty=%s")); got != "x" {
				t.Errorf("right project commit message = %q, want %q", got, "x")
			}
			decoyAfter := strings.TrimSpace(gitOutCdFolder2305(t, filepath.Join(decoyBase, "project"), "rev-parse", "HEAD"))
			if decoyAfter != decoyBefore {
				t.Errorf("the other project changed from %s to %s", decoyBefore, decoyAfter)
			}
			workAfter := strings.TrimSpace(gitOutCdFolder2305(t, f.s.work, "rev-parse", "HEAD"))
			if workAfter != workBefore {
				t.Errorf("the protected work folder changed from %s to %s", workBefore, workAfter)
			}
			res2, err := sandbox.Run(context.Background(),
				[]string{"sh", "-c", "echo $" + row.keep}, env, lim)
			if err != nil {
				t.Fatalf("Run for %s failed: %v", row.keep, err)
			}
			if res2.ExitCode != 0 {
				t.Fatalf("Run for %s exited %d: %s", row.keep, res2.ExitCode, res2.Stderr)
			}
			if got := strings.TrimSpace(string(res2.Stdout)); got != "yes" {
				t.Errorf("variable %s did not arrive: got %q, want %q", row.keep, got, "yes")
			}
		})
	}
}
