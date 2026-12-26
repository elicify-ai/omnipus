package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): when the guard
// cannot safely read which repository a command would change, it refuses with
// one sentence, whatever the cause. A shell command carries the same sentence,
// followed by the usual hint on how to work in a project.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unreadableRefusal1979 is that sentence for the git subcommand verb.
func unreadableRefusal1979(verb string) string {
	return "git '" + verb + "' is refused: Omnipus could not safely read which repository this command would change. " +
		"Check the project's `.git` file and the core.worktree setting in `.git/config`."
}

// write1979 writes content to file, creating the folders above it.
func write1979(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// emptyGitDir1979 makes dir a git folder without commits: git accepts it, and
// it holds nothing.
func emptyGitDir1979(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write1979(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
}

// gitFile1979 replaces the project's ".git" folder with a ".git" file holding
// content, keeping the folder beside it as ".git.kept".
func gitFile1979(t *testing.T, f settingFixture1979, content string) {
	t.Helper()
	entry := filepath.Join(f.project, ".git")
	if _, err := os.Lstat(entry + ".kept"); errors.Is(err, fs.ErrNotExist) {
		if err := os.Rename(entry, entry+".kept"); err != nil {
			t.Fatal(err)
		}
	}
	write1979(t, entry, content)
}

// wantReason1979 requires the command to be refused with exactly want.
func wantReason1979(t *testing.T, f settingFixture1979, form commandForm1979, want string) {
	t.Helper()
	t.Run(form.name, func(t *testing.T) {
		d := f.guard.InspectExec(form.argv, form.cwd)
		if d.Allowed {
			t.Fatalf("%q run in %q must be refused; allowed (%s)", form.argv, form.cwd, d.PolicyRule)
		}
		if d.Reason != want {
			t.Errorf("%q: refusal reads\n got %q\nwant %q", form.argv, d.Reason, want)
		}
	})
}

// sentenceForms1979 checks one git subcommand as an argument list and as a
// shell command, from the work folder and from the project folder.
func sentenceForms1979(t *testing.T, f settingFixture1979, command ...string) {
	t.Helper()
	sentence := unreadableRefusal1979(command[0])
	script := strings.Join(command, " ")
	wantReason1979(t, f, commandForm1979{
		name: "direct_arguments",
		argv: append([]string{"git", "-C", f.project}, command...),
		cwd:  f.work,
	}, sentence)
	for _, form := range []commandForm1979{
		{"shell_from_work", []string{"sh", "-c", "git -C my-project " + script}, f.work},
		{"shell_from_project", []string{"sh", "-c", "git " + script}, f.project},
	} {
		wantReason1979(t, f, form, sentence+" "+workdirShellHint1979)
	}
}

// TestGitGuard_1979_UnreadableRepository_RefusalSentence: every cause that
// leaves the repository unreadable gives the same sentence, with the verb of the
// refused command.
func TestGitGuard_1979_UnreadableRepository_RefusalSentence(t *testing.T) {
	checkout := []string{"checkout", "-f", "HEAD"}
	brokenSettings := func(t *testing.T, f settingFixture1979) { appendSetting1979(t, f.project, "[core\n") }
	cases := []struct {
		name    string
		command []string
		spoil   func(t *testing.T, f settingFixture1979)
	}{
		{name: "broken_settings_file", command: checkout, spoil: brokenSettings},
		{name: "broken_settings_file_on_commit", command: []string{"commit", "-m", "x"}, spoil: brokenSettings},
		{
			name: "git_file_without_a_pointer", command: checkout,
			spoil: func(t *testing.T, f settingFixture1979) { gitFile1979(t, f, "not a pointer\n") },
		},
		{
			name: "git_file_naming_a_missing_folder", command: checkout,
			spoil: func(t *testing.T, f settingFixture1979) { gitFile1979(t, f, "gitdir: missing\n") },
		},
		{
			name: "commondir_naming_a_missing_folder", command: checkout,
			spoil: func(t *testing.T, f settingFixture1979) {
				write1979(t, filepath.Join(f.project, ".git", "commondir"), "missing\n")
			},
		},
		{
			name: "worktree_setting_naming_a_missing_folder", command: checkout,
			spoil: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project, "[core]\n\tworktree = ../missing\n")
			},
		},
		{
			name: "two_worktree_settings_in_one_file", command: checkout,
			spoil: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project, "[core]\n\tworktree = ..\n\tworktree = ..\n")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			c.spoil(t, f)
			sentenceForms1979(t, f, c.command...)
		})
	}

	t.Run("git_dir_option_naming_a_missing_folder", func(t *testing.T) {
		f := newSettingFixture1979(t)
		wantReason1979(t, f, commandForm1979{
			name: "direct_arguments",
			argv: []string{"git", "--git-dir=" + filepath.Join(f.base, "missing"), "checkout", "-f", "HEAD"},
			cwd:  f.project,
		}, unreadableRefusal1979("checkout"))
	})
}
