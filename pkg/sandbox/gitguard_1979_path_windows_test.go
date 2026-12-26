package sandbox_test

// Issue #1979 (delegation-isolated-workspace-spec, FR-020), Windows: a value with
// a leading slash and no drive, and a junction on the way, are refused rather
// than interpreted.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGitGuard_1979_RootedValueWithoutDrive_Refused: git reads a leading slash as
// the root of the current drive; a matching folder below the base folder would
// satisfy a reader that takes the value as relative.
func TestGitGuard_1979_RootedValueWithoutDrive_Refused(t *testing.T) {
	cases := []struct {
		name       string
		fromGitDir bool
		set        func(t *testing.T, f settingFixture1979, value string)
	}{
		{
			name: "core_worktree", fromGitDir: true,
			set: func(t *testing.T, f settingFixture1979, v string) {
				appendSetting1979(t, f.project, "[core]\n\tworktree = "+v+"\n")
			},
		},
		{
			name: "git_file",
			set:  func(t *testing.T, f settingFixture1979, v string) { gitFile1979(t, f, "gitdir: "+v+"\n") },
		},
		{
			name: "commondir", fromGitDir: true,
			set: func(t *testing.T, f settingFixture1979, v string) {
				write1979(t, filepath.Join(f.project, ".git", "commondir"), v+"\n")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			record := filepath.Join(f.work, ".git")
			rooted := filepath.ToSlash(strings.TrimPrefix(record, filepath.VolumeName(record)))
			base := f.project
			if c.fromGitDir {
				base = filepath.Join(f.project, ".git")
			}
			emptyGitDir1979(t, filepath.Join(base, filepath.FromSlash(rooted)))
			c.set(t, f, rooted)
			f.wantRefused(t, f.checkoutForms())
		})
	}
}

// TestGitGuard_1979_JunctionInValue_Refused: a junction is not followed by the
// guard's own reading, so a value through one is refused.
func TestGitGuard_1979_JunctionInValue_Refused(t *testing.T) {
	f := newSettingFixture1979(t)
	target := filepath.Join(f.project, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(f.project, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Fatalf("instrument: no junction: %v: %s", err, out)
	}
	appendSetting1979(t, f.project, "[core]\n\tworktree = ../junction\n")
	f.wantRefused(t, f.checkoutForms())
}
