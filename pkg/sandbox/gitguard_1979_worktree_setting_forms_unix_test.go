//go:build linux || darwin

package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): shapes of a project
// repository's worktree setting that need Linux or macOS path resolution (a
// link is followed before the ".." after it), named pipes and free file names.
// The rule is the one stated in gitguard_1979_worktree_setting_test.go.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// TestGitGuard_1979_ProjectWorktreeSetting_TabInValueRefused: git releases
// differ in how they read a tab inside a value (some read a space, later ones
// keep the tab). The link gets exactly the name this git reads, so a real
// checkout goes through it into the record folder. With git that keeps the tab
// (2.45 and later) this row also passes without the guard change, so on those
// machines it only proves nothing broke; on git 2.43 it is red without the
// guard change.
func TestGitGuard_1979_ProjectWorktreeSetting_TabInValueRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	appendSetting1979(t, f.project, "[core]\n\tworktree = ../record\tlink\n")
	value := settingAsGitReads1979(t, f)
	if value != "../record link" && value != "../record\tlink" {
		t.Fatalf("instrument: git reads %q", value)
	}
	link := filepath.Join(f.project, strings.TrimPrefix(value, "../"))
	if err := os.Symlink(filepath.Join(f.work, ".git"), link); err != nil {
		t.Fatal(err)
	}
	f.wantRefused(t, f.checkoutForms())
	requireCheckoutWrites(t, f.project, filepath.Join(f.work, ".git", trackedFile1979))
}

// TestGitGuard_1979_ProjectWorktreeSetting_BreakInValueRefused: a value with a
// tab or a newline inside is refused, wherever it points. Each row names a
// folder inside the project, so only the character can be the reason.
func TestGitGuard_1979_ProjectWorktreeSetting_BreakInValueRefused(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{name: "tab", line: "\tworktree = ../sub\tfolder\n"},
		{name: "newline", line: "\tworktree = \"../sub\\nfolder\"\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			appendSetting1979(t, f.project, "[core]\n"+c.line)
			// The folder git will use, under the name this git reads.
			folder := filepath.Join(f.project, strings.TrimPrefix(settingAsGitReads1979(t, f), "../"))
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			f.wantRefused(t, f.checkoutForms())
			// Instrument: git uses the value and writes into that folder.
			requireCheckoutWrites(t, f.project, filepath.Join(folder, trackedFile1979))
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_LinkThenParentRefused: git follows a
// link before it applies the ".." after it, so such a value names the folder
// above the link's target, here the record folder.
func TestGitGuard_1979_ProjectWorktreeSetting_LinkThenParentRefused(t *testing.T) {
	cases := []struct {
		name  string
		link  []string // the link's place under the project folder
		value func(link string) string
	}{
		{
			name:  "absolute_value",
			link:  []string{"lnk"},
			value: func(link string) string { return filepath.ToSlash(link) + "/.." },
		},
		{
			name:  "relative_value_through_a_project_link",
			link:  []string{"lnk"},
			value: func(string) string { return "../lnk/.." },
		},
		{
			name:  "relative_value_through_a_link_in_the_git_folder",
			link:  []string{".git", "x", "lnk"},
			value: func(string) string { return "x/lnk/.." },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			link := filepath.Join(append([]string{f.project}, c.link...)...)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.work, ".git", "refs"), link); err != nil {
				t.Fatal(err)
			}
			git1979(t, f.project, "config", "core.worktree", c.value(link))
			f.wantRefused(t, f.checkoutForms())
			requireCheckoutWrites(t, f.project, filepath.Join(f.work, ".git", trackedFile1979))
		})
	}

	// The link names nothing, so what the value names cannot be determined.
	t.Run("link_with_a_missing_target", func(t *testing.T) {
		f := newSettingFixture1979(t)
		link := filepath.Join(f.project, "lnk")
		if err := os.Symlink(filepath.Join(f.base, "missing"), link); err != nil {
			t.Fatal(err)
		}
		git1979(t, f.project, "config", "core.worktree", "../lnk/..")
		f.wantRefused(t, f.checkoutForms())
		// Instruments: the link has no target, and git cannot follow it either.
		if _, err := os.Stat(link); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("instrument: the link's target must be missing (%v)", err)
		}
		if out, err := realGit1979(f.project, "checkout", "-f", "HEAD"); err == nil {
			t.Fatalf("instrument: a real checkout followed the missing link: %s", out)
		}
	})
}

// inspectWithin1979 is InspectExec with a time bound: the guard must answer,
// not wait on the file it reads.
func inspectWithin1979(t *testing.T, g *sandbox.GitGuard, argv []string, cwd string, bound time.Duration) sandbox.ExecDecision {
	t.Helper()
	answer := make(chan sandbox.ExecDecision, 1)
	go func() { answer <- g.InspectExec(argv, cwd) }()
	select {
	case d := <-answer:
		return d
	case <-time.After(bound):
		t.Fatalf("%q in %q: no answer within %s", argv, cwd, bound)
		return sandbox.ExecDecision{}
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_PipeGitEntryRefused: a project's
// ".git" that is a named pipe cannot be read; the guard answers without waiting
// on it and refuses.
func TestGitGuard_1979_ProjectWorktreeSetting_PipeGitEntryRefused(t *testing.T) {
	f := newSettingFixture1979(t)
	entry := filepath.Join(f.project, ".git")
	if err := os.Rename(entry, entry+".kept"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(entry, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(entry); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("instrument: the project's .git is not a named pipe (%v)", err)
	}
	for _, form := range f.checkoutForms() {
		t.Run(form.name, func(t *testing.T) {
			if d := inspectWithin1979(t, f.guard, form.argv, form.cwd, 5*time.Second); d.Allowed {
				t.Errorf("%q run in %q must be refused; allowed (%s)", form.argv, form.cwd, d.PolicyRule)
			}
		})
	}
}

// TestGitGuard_1979_ProjectWorktreeSetting_PipeConfigRefused: a config that is
// a named pipe cannot be read; the guard answers without waiting on it and
// refuses.
func TestGitGuard_1979_ProjectWorktreeSetting_PipeConfigRefused(t *testing.T) {
	cases := []struct {
		name    string
		gitFile bool // the git folder is named by a ".git" file
	}{
		{name: "git_folder"},
		{name: "git_file", gitFile: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			gitDir := filepath.Join(f.project, ".git")
			if c.gitFile {
				gitDir = pointerLayout1979(t, f)
			}
			config := filepath.Join(gitDir, "config")
			if err := os.Rename(config, config+".kept"); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(config, 0o600); err != nil {
				t.Fatal(err)
			}
			if st, err := os.Lstat(config); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
				t.Fatalf("instrument: the config is not a named pipe (%v)", err)
			}
			for _, form := range f.checkoutForms() {
				t.Run(form.name, func(t *testing.T) {
					if d := inspectWithin1979(t, f.guard, form.argv, form.cwd, 5*time.Second); d.Allowed {
						t.Errorf("%q run in %q must be refused; allowed (%s)", form.argv, form.cwd, d.PolicyRule)
					}
				})
			}
		})
	}
}
