package sandbox_test

// Issue #1979: a project repository's own settings can move its working tree.
// Git takes the working tree from core.worktree, read from the repository's
// config, or from config.worktree when extensions.worktreeConfig is set; a
// relative value counts from the repository's git folder. When that places the
// working tree inside the work folder's own repository folder (work/.git), a
// command that writes the working tree writes into the protected evidence
// repository, so it must be refused (delegation-isolated-workspace-spec,
// FR-020). When the value cannot be read, the target cannot be determined and
// the command is refused too. A value that names the project's own folder, a
// submodule's own checkout folder, or the work folder itself stays allowed.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// trackedFile1979 is the one file the project repository tracks. Where a real
// checkout writes it shows where the project's working tree is.
const trackedFile1979 = "probe-1979.txt"

// settingFixture1979 is a work folder (the protected repository) holding one
// independent project repository with a tracked file.
type settingFixture1979 struct {
	guard   *sandbox.GitGuard
	base    string // the folder holding the whole fixture
	work    string // the protected repository's working tree
	project string // work/my-project
}

// commandForm1979 is one way of running a command against a repository.
type commandForm1979 struct {
	name string
	argv []string
	cwd  string
}

func newSettingFixture1979(t *testing.T) settingFixture1979 {
	t.Helper()
	// The real path, so that paths written into settings and scripts are plain.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := settingFixture1979{base: base, work: filepath.Join(base, "ws", "work")}
	git1979Repo(t, f.work)
	f.project = filepath.Join(f.work, "my-project")
	git1979Repo(t, f.project)
	commitFile1979(t, f.project, trackedFile1979)

	f.guard = sandbox.NewGitGuard()
	if err := f.guard.Protect(f.work); err != nil {
		t.Fatal(err)
	}
	// Instruments: the work folder is guarded, and before any setting changes
	// the project commands are allowed, so a later refusal is due to the setting.
	if d := f.guard.InspectExec([]string{"sh", "-c", "git commit -m x"}, f.work); d.Allowed {
		t.Fatal("instrument: a commit in the work folder must be refused")
	}
	for _, form := range f.checkoutForms() {
		if d := f.guard.InspectExec(form.argv, form.cwd); !d.Allowed {
			t.Fatalf("instrument: %s must be allowed before the setting changes: %s (%s)",
				form.name, d.Reason, d.PolicyRule)
		}
	}
	return f
}

// checkoutForms are the project checkout run from the work folder and from the
// project folder itself.
func (f settingFixture1979) checkoutForms() []commandForm1979 {
	return []commandForm1979{
		{"from_work", []string{"sh", "-c", "git -C my-project checkout -f HEAD"}, f.work},
		{"from_project", []string{"sh", "-c", "git checkout -f HEAD"}, f.project},
	}
}

func (f settingFixture1979) wantRefused(t *testing.T, forms []commandForm1979) {
	t.Helper()
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			if d := f.guard.InspectExec(form.argv, form.cwd); d.Allowed {
				t.Errorf("%q run in %q must be refused; allowed (%s)", form.argv, form.cwd, d.PolicyRule)
			}
		})
	}
}

func (f settingFixture1979) wantAllowed(t *testing.T, forms []commandForm1979) {
	t.Helper()
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			if d := f.guard.InspectExec(form.argv, form.cwd); !d.Allowed {
				t.Errorf("%q run in %q must be allowed; refused: %s (%s)",
					form.argv, form.cwd, d.Reason, d.PolicyRule)
			}
		})
	}
}

func commitFile1979(t *testing.T, repo, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git1979(t, repo, "add", name)
	git1979(t, repo, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
		"commit", "-q", "-m", "one file")
}

// appendSetting1979 adds text to the end of a repository's config file, the way
// an editor would, so that spellings "git config" does not write can be set.
func appendSetting1979(t *testing.T, repo, text string) {
	t.Helper()
	config := filepath.Join(repo, ".git", "config")
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, append(data, text...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// realGit1979 runs git in dir and returns its trimmed output and error.
func realGit1979(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// requireCheckoutWrites runs a real checkout in the project and requires the
// tracked file to appear at want: an instrument showing that the setting really
// moves the working tree, so the verdicts above are about a real effect.
func requireCheckoutWrites(t *testing.T, project, want string) {
	t.Helper()
	out, err := realGit1979(project, "checkout", "-f", "HEAD")
	if err != nil {
		t.Fatalf("instrument: real checkout failed: %v: %s", err, out)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("instrument: a real checkout did not write %q: %v", want, err)
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_IntoRecordRefused: a setting that
// moves a project's working tree into the protected repository's own folder
// refuses the project's writing commands, however the value is written.
func TestGitGuard_1979_ProjectWorktreeSetting_IntoRecordRefused(t *testing.T) {
	record := func(f settingFixture1979) string { return filepath.ToSlash(filepath.Join(f.work, ".git")) }
	cases := []struct {
		name string
		set  func(t *testing.T, f settingFixture1979)
		// written is the folder, under the work folder, a real checkout writes to.
		written string
		// more are further command forms for this setting.
		more func(f settingFixture1979) []commandForm1979
	}{
		{
			name: "absolute_path",
			set: func(t *testing.T, f settingFixture1979) {
				git1979(t, f.project, "config", "core.worktree", record(f))
			},
			written: ".git",
			more: func(f settingFixture1979) []commandForm1979 {
				return []commandForm1979{
					{"reset_from_work", []string{"sh", "-c", "git -C my-project reset --hard"}, f.work},
					{"direct_arguments", []string{"git", "-C", f.project, "checkout", "-f", "HEAD"}, f.work},
				}
			},
		},
		{
			name: "relative_to_the_git_folder",
			set: func(t *testing.T, f settingFixture1979) {
				git1979(t, f.project, "config", "core.worktree", "../../.git")
			},
			written: ".git",
		},
		{
			name: "config_worktree_file",
			set: func(t *testing.T, f settingFixture1979) {
				git1979(t, f.project, "config", "extensions.worktreeConfig", "true")
				git1979(t, f.project, "config", "--worktree", "core.worktree", record(f))
			},
			written: ".git",
		},
		{
			name: "subfolder_of_the_record_folder",
			set: func(t *testing.T, f settingFixture1979) {
				git1979(t, f.project, "config", "core.worktree", "../../.git/refs")
			},
			written: filepath.Join(".git", "refs"),
		},
		{
			name: "through_a_link",
			set: func(t *testing.T, f settingFixture1979) {
				link := filepath.Join(f.project, "store-link")
				if err := os.Symlink(filepath.Join(f.work, ".git"), link); err != nil {
					t.Fatal(err)
				}
				git1979(t, f.project, "config", "core.worktree", filepath.ToSlash(link))
			},
			written: ".git",
		},
		{
			name: "key_in_other_letter_case",
			set: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project, "[CORE]\n\tWorkTree = "+record(f)+"\n")
			},
			written: ".git",
		},
		{
			name: "later_value_overrides",
			set: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project,
					"[core]\n\tworktree = ..\n[core]\n\tworktree = "+record(f)+"\n")
			},
			written: ".git",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			c.set(t, f)
			forms := f.checkoutForms()
			if c.more != nil {
				forms = append(forms, c.more(f)...)
			}
			f.wantRefused(t, forms)
			requireCheckoutWrites(t, f.project, filepath.Join(f.work, c.written, trackedFile1979))
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_UnreadableRefused: when git's
// settings for the project cannot be read, the working tree cannot be
// determined and the command is refused.
func TestGitGuard_1979_ProjectWorktreeSetting_UnreadableRefused(t *testing.T) {
	cases := []struct {
		name  string
		spoil func(t *testing.T, f settingFixture1979)
	}{
		{
			name: "broken_config",
			spoil: func(t *testing.T, f settingFixture1979) {
				appendSetting1979(t, f.project, "[core\n")
			},
		},
		{
			name: "config_that_cannot_be_opened",
			spoil: func(t *testing.T, f settingFixture1979) {
				config := filepath.Join(f.project, ".git", "config")
				if err := os.Rename(config, config+".kept"); err != nil {
					t.Fatal(err)
				}
				// A link to itself: opening it fails for every user.
				if err := os.Symlink("config", config); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "broken_config_worktree_file",
			spoil: func(t *testing.T, f settingFixture1979) {
				git1979(t, f.project, "config", "extensions.worktreeConfig", "true")
				file := filepath.Join(f.project, ".git", "config.worktree")
				if err := os.WriteFile(file, []byte("[core\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			c.spoil(t, f)
			f.wantRefused(t, f.checkoutForms())
			// Instrument: git itself cannot read these settings.
			if out, err := realGit1979(f.project, "config", "--list"); err == nil {
				t.Fatalf("instrument: git read the settings without error: %s", out)
			}
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_OrdinaryValuesAllowed are controls:
// ordinary values of core.worktree keep the project's commands allowed.
func TestGitGuard_1979_ProjectWorktreeSetting_OrdinaryValuesAllowed(t *testing.T) {
	t.Run("own_project_folder", func(t *testing.T) {
		f := newSettingFixture1979(t)
		git1979(t, f.project, "config", "core.worktree", "..")
		f.wantAllowed(t, f.checkoutForms())
		// Instrument: ".." counts from the git folder, so it is the project.
		top, err := realGit1979(f.project, "rev-parse", "--show-toplevel")
		if err != nil || top != filepath.ToSlash(f.project) {
			t.Fatalf("instrument: the working tree is %q (err %v), want the project folder", top, err)
		}
	})

	t.Run("work_folder_itself", func(t *testing.T) {
		f := newSettingFixture1979(t)
		git1979(t, f.project, "config", "core.worktree", "../..")
		f.wantAllowed(t, f.checkoutForms())
		requireCheckoutWrites(t, f.project, filepath.Join(f.work, trackedFile1979))
		if _, err := os.Stat(filepath.Join(f.work, ".git", trackedFile1979)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("instrument: nothing may be written into the record folder (%v)", err)
		}
	})

	t.Run("submodule_own_checkout", func(t *testing.T) {
		f := newSettingFixture1979(t)
		library := filepath.Join(f.base, "library")
		git1979Repo(t, library)
		commitFile1979(t, library, "library.txt")
		git1979(t, f.project, "-c", "protocol.file.allow=always",
			"submodule", "add", "-q", library, "vendor/lib")
		sub := filepath.Join(f.project, "vendor", "lib")

		// Instruments: the submodule's own config carries core.worktree, and it
		// names the submodule's checkout folder.
		config := filepath.Join(f.project, ".git", "modules", "vendor", "lib", "config")
		if value, err := realGit1979(f.project, "config", "-f", config, "core.worktree"); err != nil || value == "" {
			t.Fatalf("instrument: the submodule has no core.worktree (%q, %v)", value, err)
		}
		top, err := realGit1979(sub, "rev-parse", "--show-toplevel")
		if err != nil || top != filepath.ToSlash(sub) {
			t.Fatalf("instrument: the submodule's working tree is %q (err %v)", top, err)
		}

		f.wantAllowed(t, []commandForm1979{
			{"from_work", []string{"sh", "-c", "git -C my-project/vendor/lib checkout -f HEAD"}, f.work},
			{"commit_from_work", []string{"sh", "-c", "git -C my-project/vendor/lib commit -m x"}, f.work},
			{"from_submodule", []string{"sh", "-c", "git checkout -f HEAD"}, sub},
		})
	})
}

// TestGitGuard_1979_ProjectWorktree_FromProjectShellRefused: from a shell in
// the project folder, a command that writes into the record folder is refused
// when it is part of a longer script, and when an option names the folder.
func TestGitGuard_1979_ProjectWorktree_FromProjectShellRefused(t *testing.T) {
	t.Run("joined_script_with_the_setting", func(t *testing.T) {
		f := newSettingFixture1979(t)
		git1979(t, f.project, "config", "core.worktree", filepath.ToSlash(filepath.Join(f.work, ".git")))
		f.wantRefused(t, []commandForm1979{
			{"from_project", []string{"sh", "-c", "git checkout -f HEAD; true"}, f.project},
		})
		requireCheckoutWrites(t, f.project, filepath.Join(f.work, ".git", trackedFile1979))
	})

	t.Run("work_tree_option", func(t *testing.T) {
		f := newSettingFixture1979(t)
		f.wantRefused(t, []commandForm1979{
			{"from_project", []string{"sh", "-c", "git --work-tree=../.git checkout -f HEAD"}, f.project},
		})
		// Instrument: the same command really writes into the record folder.
		if out, err := realGit1979(f.project, "--work-tree=../.git", "checkout", "-f", "HEAD"); err != nil {
			t.Fatalf("instrument: real checkout failed: %v: %s", err, out)
		}
		if _, err := os.Stat(filepath.Join(f.work, ".git", trackedFile1979)); err != nil {
			t.Fatalf("instrument: the option did not move the working tree: %v", err)
		}
	})
}
