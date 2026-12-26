//go:build linux || darwin

package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): the guard reaches a
// repository the way git reaches it. Every path it reads, from a git option, a
// GIT_* assignment, a ".git" file, "commondir" or core.worktree, is followed
// step by step, a link before any later "..", and a value it cannot read safely
// is refused rather than interpreted. Where git could write into the work
// folder's own repository through the value, the row proves it with a real git
// command.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitRaw1979 runs git in dir with the extra environment env and returns its
// output without the final line end, so that a name ending in a blank or a tab
// is kept.
func gitRaw1979(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSuffix(string(out), "\n"), err
}

// shWord1979 quotes s as one shell word.
func shWord1979(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// linkTo1979 makes link point at target, creating the folders above link.
func linkTo1979(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// recordBehindLink1979 puts a link to the record folder's "refs/heads" two
// folders below decoy and returns decoy + "/y/lnk/../..": read as text it names
// decoy, on the file system it names the record folder.
func recordBehindLink1979(t *testing.T, f settingFixture1979, decoy string) string {
	t.Helper()
	linkTo1979(t, filepath.Join(f.work, ".git", "refs", "heads"), filepath.Join(decoy, "y", "lnk"))
	value := decoy + "/y/lnk/../.."
	got, err := filepath.EvalSymlinks(value)
	if err != nil || got != filepath.Join(f.work, ".git") {
		t.Fatalf("instrument: %q resolves to %q (%v), want the record folder", value, got, err)
	}
	return value
}

// wantAllowedInstrument1979 requires forms to be allowed, to show that a later
// refusal is due to the part of the value that changes.
func wantAllowedInstrument1979(t *testing.T, f settingFixture1979, forms []commandForm1979) {
	t.Helper()
	for _, form := range forms {
		if d := f.guard.InspectExec(form.argv, form.cwd); !d.Allowed {
			t.Fatalf("instrument: %s %q must be allowed: %s (%s)", form.name, form.argv, d.Reason, d.PolicyRule)
		}
	}
}

func recordHead1979(t *testing.T, f settingFixture1979) string {
	t.Helper()
	head, err := gitRaw1979(f.work, nil, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("instrument: the record has no HEAD: %v: %s", err, head)
	}
	return head
}

// requireRefWrite1979 runs, in dir, git with options and env, creating
// refs/heads/probe at the record's commit, and requires the ref to appear in the
// record: git really reaches it through the value.
func requireRefWrite1979(t *testing.T, f settingFixture1979, dir string, env []string, options ...string) {
	t.Helper()
	args := append(append([]string{}, options...), "update-ref", "refs/heads/probe", recordHead1979(t, f))
	if out, err := gitRaw1979(dir, env, args...); err != nil {
		t.Fatalf("instrument: real update-ref failed: %v: %s", err, out)
	}
	if out, err := gitRaw1979(f.work, nil, "rev-parse", "--verify", "refs/heads/probe"); err != nil {
		t.Fatalf("instrument: the record did not get the ref: %v: %s", err, out)
	}
}

// requireFileWrite1979 runs a real checkout with options and env in the project
// and requires the tracked file to appear in the record folder.
func requireFileWrite1979(t *testing.T, f settingFixture1979, env []string, options ...string) {
	t.Helper()
	args := append(append([]string{}, options...), "checkout", "-f", "HEAD")
	if out, err := gitRaw1979(f.project, env, args...); err != nil {
		t.Fatalf("instrument: real checkout failed: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.work, ".git", trackedFile1979)); err != nil {
		t.Fatalf("instrument: a real checkout did not write into the record folder: %v", err)
	}
}

// requireCommitMovesRecord1979 commits in the project and requires the record's
// branch to move.
func requireCommitMovesRecord1979(t *testing.T, f settingFixture1979) {
	t.Helper()
	before := recordHead1979(t, f)
	if out, err := gitRaw1979(f.project, nil, "-c", "user.email=fixture@example.invalid",
		"-c", "user.name=Fixture", "commit", "--allow-empty", "-q", "-m", "probe"); err != nil {
		t.Fatalf("instrument: real commit failed: %v: %s", err, out)
	}
	if after := recordHead1979(t, f); after == before {
		t.Fatalf("instrument: the record's branch did not move (%s)", after)
	}
}

// requireObjectWrite1979 stores a new object with env set and requires it to
// appear in the record's object store.
func requireObjectWrite1979(t *testing.T, f settingFixture1979, env []string) {
	t.Helper()
	write1979(t, filepath.Join(f.project, "blob-probe"), "object written through the value\n")
	id, err := gitRaw1979(f.project, env, "hash-object", "-w", "blob-probe")
	if err != nil || len(id) < 40 {
		t.Fatalf("instrument: real hash-object failed: %v: %s", err, id)
	}
	if _, err := os.Stat(filepath.Join(f.work, ".git", "objects", id[:2], id[2:])); err != nil {
		t.Fatalf("instrument: the object is not in the record: %v", err)
	}
}

// optionForms1979 is one git command with options, as an argument list and as a
// shell command, run from the project folder. An absolute value of an option
// that chooses the repository is also run as an argument list from the work
// folder; --work-tree does not choose it, so from there that command would still
// be on the work folder's own repository. From the work folder only a plain
// "git -C <folder>" shell command is decided by its value, so only that one is
// added as a shell form. The values hold no character a shell treats specially.
func optionForms1979(f settingFixture1979, absolute bool, options []string, verb ...string) []commandForm1979 {
	argv := append(append([]string{"git"}, options...), verb...)
	script := strings.Join(argv, " ")
	forms := []commandForm1979{
		{"arguments_from_project", argv, f.project},
		{"shell_from_project", []string{"sh", "-c", script}, f.project},
	}
	if absolute && !strings.HasPrefix(options[0], "--work-tree") {
		forms = append(forms, commandForm1979{"arguments_from_work", argv, f.work})
		if len(options) == 2 && options[0] == "-C" {
			forms = append(forms, commandForm1979{"shell_from_work", []string{"sh", "-c", script}, f.work})
		}
	}
	return forms
}

// assignmentForms1979 is a git command in the project with the environment
// variable name set to value, as a prefix and as an export.
func assignmentForms1979(f settingFixture1979, name, value, command string) []commandForm1979 {
	assignment := name + "=" + value
	return []commandForm1979{
		{"prefix_from_project", []string{"sh", "-c", assignment + " git " + command}, f.project},
		{"export_from_project", []string{"sh", "-c", "export " + assignment + "; git " + command}, f.project},
	}
}

// TestGitGuard_1979_OptionValues_LinkThenParentRefused: a git option or a GIT_*
// assignment whose value goes through a link and then ".." reaches the record
// folder, while its text names a harmless folder beside the link.
func TestGitGuard_1979_OptionValues_LinkThenParentRefused(t *testing.T) {
	// The commands use checkout, a subcommand a plain "git -C" shell command from
	// the work folder is decided for by its value; the real write through the
	// same options is shown with update-ref or a checkout below.
	checkout := []string{"checkout", "-f", "HEAD"}
	cases := []struct {
		name     string
		options  func(f settingFixture1979, value string) []string
		verb     []string
		relative bool // the value is relative to the project folder
		write    func(t *testing.T, f settingFixture1979, options []string)
	}{
		{
			name:    "change_folder",
			options: func(_ settingFixture1979, v string) []string { return []string{"-C", v} },
			verb:    checkout,
		},
		{
			name:     "change_folder_twice",
			options:  func(f settingFixture1979, v string) []string { return []string{"-C", f.project, "-C", v} },
			verb:     checkout,
			relative: true,
		},
		{
			name:    "git_dir_joined",
			options: func(_ settingFixture1979, v string) []string { return []string{"--git-dir=" + v} },
			verb:    checkout,
		},
		{
			name:    "git_dir_separate",
			options: func(_ settingFixture1979, v string) []string { return []string{"--git-dir", v} },
			verb:    checkout,
		},
		{
			name: "git_dir_relative_to_change_folder",
			options: func(f settingFixture1979, v string) []string {
				return []string{"-C", f.project, "--git-dir=" + v}
			},
			verb:     checkout,
			relative: true,
		},
		{
			name:    "work_tree_joined",
			options: func(_ settingFixture1979, v string) []string { return []string{"--work-tree=" + v} },
			verb:    checkout,
			write: func(t *testing.T, f settingFixture1979, o []string) {
				requireFileWrite1979(t, f, nil, o...)
			},
		},
		{
			name:    "work_tree_separate",
			options: func(_ settingFixture1979, v string) []string { return []string{"--work-tree", v} },
			verb:    checkout,
			write: func(t *testing.T, f settingFixture1979, o []string) {
				requireFileWrite1979(t, f, nil, o...)
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			decoy := filepath.Join(f.project, "d")
			emptyGitDir1979(t, decoy)
			harmless := decoy
			if c.relative {
				harmless = "d"
			}
			wantAllowedInstrument1979(t, f, optionForms1979(f, !c.relative, c.options(f, harmless), c.verb...))
			value := recordBehindLink1979(t, f, decoy)
			if c.relative {
				value = "d/y/lnk/../.."
			}
			f.wantRefused(t, optionForms1979(f, !c.relative, c.options(f, value), c.verb...))
			if c.write != nil {
				c.write(t, f, c.options(f, value))
				return
			}
			requireRefWrite1979(t, f, f.project, nil, c.options(f, value)...)
		})
	}
}

// TestGitGuard_1979_GitVariables_LinkThenParentRefused: the same for the values
// a shell command assigns to git's own variables.
func TestGitGuard_1979_GitVariables_LinkThenParentRefused(t *testing.T) {
	cases := []struct {
		variable string
		command  string
		write    func(t *testing.T, f settingFixture1979, env []string)
	}{
		{
			variable: "GIT_DIR", command: "update-ref refs/heads/probe HEAD",
			write: func(t *testing.T, f settingFixture1979, env []string) {
				requireRefWrite1979(t, f, f.project, env)
			},
		},
		{
			variable: "GIT_WORK_TREE", command: "checkout -f HEAD",
			write: func(t *testing.T, f settingFixture1979, env []string) { requireFileWrite1979(t, f, env) },
		},
		{
			// Git takes its object store from this folder.
			variable: "GIT_COMMON_DIR", command: "commit -m x",
			write: requireObjectWrite1979,
		},
	}
	for _, c := range cases {
		t.Run(c.variable, func(t *testing.T) {
			f := newSettingFixture1979(t)
			decoy := filepath.Join(f.project, "d")
			emptyGitDir1979(t, decoy)
			wantAllowedInstrument1979(t, f, assignmentForms1979(f, c.variable, decoy, c.command))
			value := recordBehindLink1979(t, f, decoy)
			f.wantRefused(t, assignmentForms1979(f, c.variable, value, c.command))
			c.write(t, f, []string{c.variable + "=" + value})
		})
	}
}

// commitForms1979 is a commit in the project, from the work folder, from the
// project folder and as an argument list.
func commitForms1979(f settingFixture1979) []commandForm1979 {
	return []commandForm1979{
		{"from_work", []string{"sh", "-c", "git -C my-project commit --allow-empty -m x"}, f.work},
		{"from_project", []string{"sh", "-c", "git commit --allow-empty -m x"}, f.project},
		{"direct_arguments", []string{"git", "-C", f.project, "commit", "--allow-empty", "-m", "x"}, f.work},
	}
}

// TestGitGuard_1979_GitFileValues_Refused: a ".git" file's value is read as git
// reads it, with only the line end removed. A link before ".." reaches the
// record; a blank or a line break inside the value names another folder than
// the trimmed text does.
func TestGitGuard_1979_GitFileValues_Refused(t *testing.T) {
	recordGitDir := func(f settingFixture1979) string { return filepath.Join(f.work, ".git") }
	cases := []struct {
		name string
		// make sets up a harmless folder and the link to the record, and
		// returns the harmless value and the value that reaches the record.
		make func(t *testing.T, f settingFixture1979) (harmless, value string)
	}{
		{
			name: "relative_link_then_parent",
			make: func(t *testing.T, f settingFixture1979) (string, string) {
				emptyGitDir1979(t, filepath.Join(f.project, "x"))
				recordBehindLink1979(t, f, filepath.Join(f.project, "x"))
				return "x", "x/y/lnk/../.."
			},
		},
		{
			name: "absolute_link_then_parent",
			make: func(t *testing.T, f settingFixture1979) (string, string) {
				decoy := filepath.Join(f.project, "x")
				emptyGitDir1979(t, decoy)
				return decoy, recordBehindLink1979(t, f, decoy)
			},
		},
		{
			name: "trailing_space",
			make: func(t *testing.T, f settingFixture1979) (string, string) {
				emptyGitDir1979(t, filepath.Join(f.project, "c", "d"))
				linkTo1979(t, recordGitDir(f), filepath.Join(f.project, "c", "d "))
				return "c/d", "c/d "
			},
		},
		{
			name: "leading_space",
			make: func(t *testing.T, f settingFixture1979) (string, string) {
				emptyGitDir1979(t, filepath.Join(f.project, "store"))
				linkTo1979(t, recordGitDir(f), filepath.Join(f.project, " store"))
				return "store", " store"
			},
		},
		{
			name: "line_break_inside",
			make: func(t *testing.T, f settingFixture1979) (string, string) {
				emptyGitDir1979(t, filepath.Join(f.project, "c", "d"))
				linkTo1979(t, recordGitDir(f), filepath.Join(f.project, "c", "d\nz"))
				return "c/d", "c/d\nz"
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			harmless, value := c.make(t, f)
			gitFile1979(t, f, "gitdir: "+harmless+"\n")
			wantAllowedInstrument1979(t, f, commitForms1979(f))
			gitFile1979(t, f, "gitdir: "+value+"\n")
			f.wantRefused(t, commitForms1979(f))
			requireCommitMovesRecord1979(t, f)
		})
	}
}

// TestGitGuard_1979_CommondirValues_Refused: the same for the "commondir" file
// of the project's git folder; a relative value counts from that folder.
func TestGitGuard_1979_CommondirValues_Refused(t *testing.T) {
	recordGitDir := func(f settingFixture1979) string { return filepath.Join(f.work, ".git") }
	cases := []struct {
		name string
		make func(t *testing.T, f settingFixture1979, gitDir string) (harmless, value string)
	}{
		{
			name: "link_then_parent",
			make: func(t *testing.T, f settingFixture1979, gitDir string) (string, string) {
				emptyGitDir1979(t, filepath.Join(gitDir, "x"))
				recordBehindLink1979(t, f, filepath.Join(gitDir, "x"))
				return "x", "x/y/lnk/../.."
			},
		},
		{
			// An ordinary link to the project folder; ".." from there is the
			// work folder.
			name: "link_to_the_project_then_parent",
			make: func(t *testing.T, f settingFixture1979, gitDir string) (string, string) {
				emptyGitDir1979(t, filepath.Join(gitDir, "x", ".git"))
				linkTo1979(t, f.project, filepath.Join(gitDir, "x", "lnk"))
				return "x/.git", "x/lnk/../.git"
			},
		},
		{
			name: "trailing_space",
			make: func(t *testing.T, f settingFixture1979, gitDir string) (string, string) {
				emptyGitDir1979(t, filepath.Join(gitDir, "c", "d"))
				linkTo1979(t, recordGitDir(f), filepath.Join(gitDir, "c", "d "))
				return "c/d", "c/d "
			},
		},
		{
			name: "line_break_inside",
			make: func(t *testing.T, f settingFixture1979, gitDir string) (string, string) {
				emptyGitDir1979(t, filepath.Join(gitDir, "c", "d"))
				linkTo1979(t, recordGitDir(f), filepath.Join(gitDir, "c", "d\nz"))
				return "c/d", "c/d\nz"
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			gitDir := filepath.Join(f.project, ".git")
			harmless, value := c.make(t, f, gitDir)
			forms := append(f.checkoutForms(), commandForm1979{
				"direct_arguments", []string{"git", "-C", f.project, "checkout", "-f", "HEAD"}, f.work,
			})
			write1979(t, filepath.Join(gitDir, "commondir"), harmless+"\n")
			wantAllowedInstrument1979(t, f, forms)
			write1979(t, filepath.Join(gitDir, "commondir"), value+"\n")
			f.wantRefused(t, forms)
			requireRefWrite1979(t, f, f.project, nil)
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_CarriageReturnRefused: git keeps a
// lone carriage return in a quoted value and reads it as a blank otherwise; a
// reader that drops it names a different, harmless folder. The link gets the
// name this git reads, so a real checkout goes through it.
func TestGitGuard_1979_ProjectWorktreeSetting_CarriageReturnRefused(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{name: "unquoted", line: "\tworktree = ../a\rb\n"},
		{name: "quoted", line: "\tworktree = \"../a\rb\"\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			if err := os.Mkdir(filepath.Join(f.project, "ab"), 0o700); err != nil {
				t.Fatal(err)
			}
			appendSetting1979(t, f.project, "[core]\n"+c.line)
			value := settingAsGitReads1979(t, f)
			if value != "../a b" && value != "../a\rb" {
				t.Fatalf("instrument: git reads %q", value)
			}
			linkTo1979(t, filepath.Join(f.work, ".git"), filepath.Join(f.project, strings.TrimPrefix(value, "../")))
			f.wantRefused(t, f.checkoutForms())
			requireCheckoutWrites(t, f.project, filepath.Join(f.work, ".git", trackedFile1979))
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_TwoValuesRefused: a file that sets
// core.worktree more than once is refused, also when every value is harmless;
// one value in each of the two settings files is ordinary.
func TestGitGuard_1979_ProjectWorktreeSetting_TwoValuesRefused(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{name: "twice_in_one_section", text: "[core]\n\tworktree = ..\n\tworktree = ..\n"},
		{name: "in_two_sections", text: "[core]\n\tworktree = ..\n[core]\n\tworktree = ..\n"},
	}
	forms := func(f settingFixture1979) []commandForm1979 {
		return append(f.checkoutForms(), commandForm1979{
			"direct_arguments", []string{"git", "-C", f.project, "checkout", "-f", "HEAD"}, f.work,
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			appendSetting1979(t, f.project, c.text)
			f.wantRefused(t, forms(f))
			top, err := realGit1979(f.project, "rev-parse", "--show-toplevel")
			if err != nil || top != f.project {
				t.Fatalf("instrument: git takes the last value: %q (%v)", top, err)
			}
		})
	}

	t.Run("one_in_each_settings_file_allowed", func(t *testing.T) {
		f := newSettingFixture1979(t)
		git1979(t, f.project, "config", "extensions.worktreeConfig", "true")
		appendSetting1979(t, f.project, "[core]\n\tworktree = ..\n")
		write1979(t, filepath.Join(f.project, ".git", "config.worktree"), "[core]\n\tworktree = ..\n")
		f.wantAllowed(t, forms(f))
	})
}

// TestGitGuard_1979_WorkTreeArgument_IntoRecordRefused: a --work-tree argument
// naming the record folder, given directly, is refused like the same words in a
// shell command.
func TestGitGuard_1979_WorkTreeArgument_IntoRecordRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	record := filepath.Join(f.work, ".git")
	checkout := []string{"checkout", "-f", "HEAD"}
	argv := func(options ...string) []string {
		return append(append([]string{"git"}, options...), checkout...)
	}
	f.wantRefused(t, []commandForm1979{
		{"relative_after_change_folder", argv("-C", f.project, "--work-tree=../.git"), f.work},
		{"relative_from_project", argv("--work-tree=../.git"), f.project},
		{"separate_from_project", argv("--work-tree", "../.git"), f.project},
		{"absolute_from_project", argv("--work-tree=" + record), f.project},
		{"absolute_separate_from_work", argv("-C", "my-project", "--work-tree", record), f.work},
	})
	requireFileWrite1979(t, f, nil, "--work-tree=../.git")
}

// TestGitGuard_1979_FilePaths_LinkThenParent: the write check for file tools and
// commands reaches a path the same way.
func TestGitGuard_1979_FilePaths_LinkThenParent(t *testing.T) {
	f := newSettingFixture1979(t)
	decoy := filepath.Join(f.project, "d")
	emptyGitDir1979(t, decoy)
	if d := f.guard.CheckGitPathWrite(filepath.Join(decoy, "HEAD")); !d.Allowed {
		t.Fatalf("instrument: writing the harmless folder's HEAD must be allowed: %s", d.Reason)
	}
	value := recordBehindLink1979(t, f, decoy) + "/HEAD"
	got, err := filepath.EvalSymlinks(value)
	if err != nil || got != filepath.Join(f.work, ".git", "HEAD") {
		t.Fatalf("instrument: %q resolves to %q (%v), want the record's HEAD", value, got, err)
	}

	t.Run("write_check", func(t *testing.T) {
		if d := f.guard.CheckGitPathWrite(value); d.Allowed {
			t.Errorf("writing %q must be refused; allowed", value)
		}
	})
	t.Run("protected_path_check", func(t *testing.T) {
		if !f.guard.IsProtectedGitPath(value) {
			t.Errorf("%q must count as a protected repository path", value)
		}
	})
	f.wantRefused(t, []commandForm1979{
		{"truncate", []string{"truncate", "-s", "0", value}, f.project},
		{"remove", []string{"rm", "-f", value}, f.work},
	})
}

// TestGitGuard_1979_OddValues_RefusalSentence: a value refused for what it holds
// gives the same sentence as an unreadable repository.
func TestGitGuard_1979_OddValues_RefusalSentence(t *testing.T) {
	cases := []struct {
		name string
		set  func(t *testing.T, f settingFixture1979)
	}{
		{
			name: "carriage_return_in_the_setting",
			set: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project, "[core]\n\tworktree = \"../a\rb\"\n")
				if err := os.Mkdir(filepath.Join(f.project, "a\rb"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "trailing_space_in_the_git_file",
			set: func(t *testing.T, f settingFixture1979) {
				emptyGitDir1979(t, filepath.Join(f.project, "store"))
				emptyGitDir1979(t, filepath.Join(f.project, "store "))
				gitFile1979(t, f, "gitdir: store \n")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			c.set(t, f)
			sentenceForms1979(t, f, "checkout", "-f", "HEAD")
		})
	}
}
