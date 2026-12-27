package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020): /proc/self names the
// guard's process when the guard reads a value and git's process when git reads
// it, so a value that passes through /proc is refused.

import (
	"os"
	"path/filepath"
	"testing"
)

// TestGitGuard_1979_ProcessFolderValues_Refused uses the test process's working
// folder as the guard's own, holding only harmless folders, while git's process
// finds a link to the record folder.
func TestGitGuard_1979_ProcessFolderValues_Refused(t *testing.T) {
	record := func(f settingFixture1979) string { return filepath.Join(f.work, ".git") }
	chdirForTheGuard := func(t *testing.T, dir, value, want string) {
		t.Helper()
		t.Chdir(dir)
		got, err := filepath.EvalSymlinks(value)
		if err != nil || got != want {
			t.Fatalf("instrument: from the guard's folder %q names %q (%v), want %q", value, got, err, want)
		}
	}

	t.Run("working_folder_value", func(t *testing.T) {
		f := newSettingFixture1979(t)
		guardDir := filepath.Join(f.base, "guard-folder")
		if err := os.MkdirAll(filepath.Join(guardDir, "tmp"), 0o700); err != nil {
			t.Fatal(err)
		}
		linkTo1979(t, record(f), filepath.Join(f.project, "tmp"))
		appendSetting1979(t, f.project, "[core]\n\tworktree = /proc/self/cwd/tmp\n")
		chdirForTheGuard(t, guardDir, "/proc/self/cwd/tmp", filepath.Join(guardDir, "tmp"))
		f.wantRefused(t, f.checkoutForms())
		requireCheckoutWrites(t, f.project, filepath.Join(record(f), trackedFile1979))
	})

	t.Run("link_through_the_working_folder", func(t *testing.T) {
		f := newSettingFixture1979(t)
		guardDir := filepath.Join(f.base, "outer", "run")
		for _, dir := range []string{guardDir, filepath.Join(f.base, "outer", "tmp")} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		linkTo1979(t, record(f), filepath.Join(f.project, "tmp"))
		// Git reads the link from the project's git folder, whose parent is
		// the project.
		linkTo1979(t, "/proc/self/cwd/../tmp", filepath.Join(f.project, ".git", "x", "l"))
		appendSetting1979(t, f.project, "[core]\n\tworktree = x/l\n")
		chdirForTheGuard(t, guardDir, filepath.Join(f.project, ".git", "x", "l"), filepath.Join(f.base, "outer", "tmp"))
		f.wantRefused(t, f.checkoutForms())
		requireCheckoutWrites(t, f.project, filepath.Join(record(f), trackedFile1979))
	})

	t.Run("through_dev_fd", func(t *testing.T) {
		f := newSettingFixture1979(t)
		target := filepath.Join(f.project, "target")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		// /dev/fd is a link into /proc, so ".." from it and then "root" is "/".
		appendSetting1979(t, f.project, "[core]\n\tworktree = /dev/fd/../root"+target+"\n")
		f.wantRefused(t, f.checkoutForms())
		requireTopLevel1979(t, f.project, target)
	})
}
