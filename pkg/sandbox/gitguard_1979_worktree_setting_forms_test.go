package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): more shapes of a
// project repository's worktree setting. The rule is the one stated in
// gitguard_1979_worktree_setting_test.go: a command that would write into the
// work folder's own repository folder is refused, and a setting that cannot be
// read refuses the command too. A refused row whose setting names the record
// folder checks with a real checkout that git writes there.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordPath1979 is the work folder's repository folder as a setting names it.
func recordPath1979(f settingFixture1979) string {
	return filepath.ToSlash(filepath.Join(f.work, ".git"))
}

func requireAllowed1979(t *testing.T, f settingFixture1979, forms []commandForm1979) {
	t.Helper()
	for _, form := range forms {
		if d := f.guard.InspectExec(form.argv, form.cwd); !d.Allowed {
			t.Fatalf("instrument: %s must be allowed before the setting changes: %s (%s)",
				form.name, d.Reason, d.PolicyRule)
		}
	}
}

// pointerLayout1979 moves the project's git folder to project/store and leaves
// a ".git" file pointing at it, as "git init --separate-git-dir" does. It
// returns the git folder.
func pointerLayout1979(t *testing.T, f settingFixture1979) string {
	t.Helper()
	store := filepath.Join(f.project, "store")
	if err := os.Rename(filepath.Join(f.project, ".git"), store); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.project, ".git"), []byte("gitdir: store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Instrument: before the setting changes, the layout itself is allowed.
	requireAllowed1979(t, f, f.checkoutForms())
	return store
}

// appendFile1979 adds text to the end of file, creating it when missing.
func appendFile1979(t *testing.T, file, text string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(data, text...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// settingAsGitReads1979 is the project's core.worktree as this git reads it
// from the config file. It is asked outside the repository, so git does not
// first move into the named folder.
func settingAsGitReads1979(t *testing.T, f settingFixture1979) string {
	t.Helper()
	value, err := realGit1979(f.base, "config", "-f",
		filepath.Join(f.project, ".git", "config"), "--get", "core.worktree")
	if err != nil {
		t.Fatalf("instrument: git cannot read the setting: %v: %s", err, value)
	}
	return value
}

// longComment1979 is a comment line that makes a config file far larger than
// any ordinary one. Git reads such a file.
func longComment1979() string { return "#" + strings.Repeat("a", 2<<20) + "\n" }

// TestGitGuard_1979_ProjectWorktreeSetting_SeparateGitFolderUnreadableRefused:
// the rule holds when the project's git folder is named by a ".git" file, when
// a command starts inside the project's ".git" folder, and when it runs on a
// git folder kept elsewhere inside the project.
func TestGitGuard_1979_ProjectWorktreeSetting_SeparateGitFolderUnreadableRefused(t *testing.T) {
	t.Run("git_file", func(t *testing.T) {
		cases := []struct {
			name string
			set  func(t *testing.T, f settingFixture1979, store string)
		}{
			{
				name: "config_too_large",
				set: func(t *testing.T, f settingFixture1979, store string) {
					appendFile1979(t, filepath.Join(store, "config"),
						"[core]\n\tworktree = "+recordPath1979(f)+"\n"+longComment1979())
				},
			},
			{
				name: "config_worktree_too_large",
				set: func(t *testing.T, f settingFixture1979, store string) {
					git1979(t, f.project, "config", "extensions.worktreeConfig", "true")
					appendFile1979(t, filepath.Join(store, "config.worktree"),
						"[core]\n\tworktree = "+recordPath1979(f)+"\n"+longComment1979())
				},
			},
			{
				name: "section_and_key_on_one_line",
				set: func(t *testing.T, f settingFixture1979, store string) {
					appendFile1979(t, filepath.Join(store, "config"),
						"[core] worktree = "+recordPath1979(f)+"\n")
				},
			},
			{
				// Control: the same layout with an ordinary spelling.
				name: "readable_setting",
				set: func(t *testing.T, f settingFixture1979, _ string) {
					git1979(t, f.project, "config", "core.worktree", recordPath1979(f))
				},
			},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				f := newSettingFixture1979(t)
				store := pointerLayout1979(t, f)
				c.set(t, f, store)
				f.wantRefused(t, f.checkoutForms())
				requireCheckoutWrites(t, f.project, filepath.Join(f.work, ".git", trackedFile1979))
			})
		}
	})

	// The project's own ".git" folder, with the command started inside it.
	t.Run("inside_the_git_folder_section_and_key_on_one_line", func(t *testing.T) {
		f := newSettingFixture1979(t)
		gitDir := filepath.Join(f.project, ".git")
		forms := []commandForm1979{
			{"from_work", []string{"sh", "-c", "git -C my-project/.git checkout -f HEAD"}, f.work},
			{"from_git_folder", []string{"sh", "-c", "git checkout -f HEAD"}, gitDir},
		}
		requireAllowed1979(t, f, forms)
		appendSetting1979(t, f.project, "[core] worktree = "+recordPath1979(f)+"\n")
		f.wantRefused(t, forms)
		requireCheckoutWrites(t, gitDir, filepath.Join(f.work, ".git", trackedFile1979))
	})

	t.Run("git_folder_used_directly", func(t *testing.T) {
		cases := []struct {
			name string
			line string // the config line, with %s for the record folder
		}{
			{name: "section_and_key_on_one_line", line: "[core] worktree = %s\n"},
			// Control: the same layout with an ordinary spelling.
			{name: "readable_setting", line: "[core]\n\tworktree = %s\n"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				f := newSettingFixture1979(t)
				store := filepath.Join(f.project, "store2")
				git1979(t, f.base, "clone", "-q", "--bare", f.project, store)
				git1979(t, store, "config", "core.bare", "false")
				forms := []commandForm1979{
					{"from_work", []string{"sh", "-c", "git -C my-project/store2 checkout -f HEAD"}, f.work},
					{"from_git_folder", []string{"sh", "-c", "git checkout -f HEAD"}, store},
				}
				requireAllowed1979(t, f, forms)
				appendFile1979(t, filepath.Join(store, "config"),
					strings.Replace(c.line, "%s", recordPath1979(f), 1))
				f.wantRefused(t, forms)
				requireCheckoutWrites(t, store, filepath.Join(f.work, ".git", trackedFile1979))
			})
		}
	})
}

// TestGitGuard_1979_ProjectWorktreeSetting_JoinedLinesRefused: git joins a line
// that ends with a backslash to the next one, so a value written over two lines
// is still the record folder.
func TestGitGuard_1979_ProjectWorktreeSetting_JoinedLinesRefused(t *testing.T) {
	cases := []struct {
		name string
		text func(record string) string
	}{
		{
			name: "value_split_over_two_lines",
			text: func(r string) string {
				return "[core]\n\tworktree = " + r[:len(r)-3] + "\\\n" + r[len(r)-3:] + "\n"
			},
		},
		{
			name: "value_starting_on_the_next_line",
			text: func(r string) string { return "[core]\n\tworktree = \\\n" + r + "\n" },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			appendSetting1979(t, f.project, c.text(recordPath1979(f)))
			// Instrument: git reads the joined value.
			if value := settingAsGitReads1979(t, f); value != recordPath1979(f) {
				t.Fatalf("instrument: git reads %q, want the record folder", value)
			}
			f.wantRefused(t, f.checkoutForms())
			requireCheckoutWrites(t, f.project, filepath.Join(f.work, ".git", trackedFile1979))
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_CommentedSettingRefused: a config
// whose text names the setting more often than git reads it, here in a
// commented-out line beside an ordinary value, cannot be judged; the command is
// refused.
func TestGitGuard_1979_ProjectWorktreeSetting_CommentedSettingRefused(t *testing.T) {
	cases := []struct {
		name    string
		comment string
	}{
		{name: "hash_comment", comment: "\t# worktree = elsewhere\n"},
		{name: "semicolon_comment_other_case_no_blanks", comment: "\t;WorkTree=elsewhere\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			appendSetting1979(t, f.project, "[core]\n"+c.comment+"\tworktree = ..\n")
			// Instrument: git reads only the ordinary value.
			if value := settingAsGitReads1979(t, f); value != ".." {
				t.Fatalf("instrument: git reads %q, want \"..\"", value)
			}
			f.wantRefused(t, f.checkoutForms())
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_ControlsAllowed are controls: a
// project with no setting, one that only turns on per-worktree settings, and an
// ordinary value beside an ordinary comment keep the commands allowed. A
// submodule and a plain ".." value are controls in
// TestGitGuard_1979_ProjectWorktreeSetting_OrdinaryValuesAllowed.
func TestGitGuard_1979_ProjectWorktreeSetting_ControlsAllowed(t *testing.T) {
	cases := []struct {
		name string
		set  func(t *testing.T, f settingFixture1979)
	}{
		{name: "no_setting", set: func(*testing.T, settingFixture1979) {}},
		{
			name: "per_worktree_settings_turned_on",
			set: func(t *testing.T, f settingFixture1979) {
				git1979(t, f.project, "config", "extensions.worktreeConfig", "true")
			},
		},
		{
			name: "own_folder_value_beside_a_comment",
			set: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project,
					"[core]\n\t# the project's own folder\n\tworktree = ..\n")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			c.set(t, f)
			f.wantAllowed(t, f.checkoutForms())
			// Instrument: the working tree is the project folder.
			top, err := realGit1979(f.project, "rev-parse", "--show-toplevel")
			if err != nil || top != filepath.ToSlash(f.project) {
				t.Fatalf("instrument: the working tree is %q (err %v), want the project folder", top, err)
			}
		})
	}
}
