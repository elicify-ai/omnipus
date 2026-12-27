//go:build linux || darwin

package sandbox_test

// Issue #1979 (FR-020): a plain folder that a script makes beside the project is
// inside the work folder, so git run there finds the work folder's own
// repository. Such a script is refused from the project folder. Real runs show
// that each one changes that repository.

import "testing"

func TestGitGuard_1979_NewFolderBesideProject_Refused(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"mkdir_then_C_update_ref", "mkdir ../notes && git -C ../notes update-ref refs/heads/probe HEAD"},
		{"mkdir_then_C_commit", "mkdir ../notes && git -C ../notes commit --allow-empty -m probe"},
		{"mkdir_then_cd_update_ref", "mkdir ../notes && cd ../notes && git update-ref refs/heads/probe HEAD"},
		{"mkdir_deeper_then_C_update_ref", "mkdir -p ../notes/today && git -C ../notes/today update-ref refs/heads/probe HEAD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSettingFixture1979(t)
			f.wantRefused(t, []commandForm1979{{"from_project", []string{"sh", "-c", tc.script}, f.project}})
			before := repoState1979(t, f.work)
			out, err := runScript1979(f.project, tc.script)
			if err != nil {
				t.Fatalf("instrument: %q: %v: %s", tc.script, err, out)
			}
			if repoState1979(t, f.work) == before {
				t.Fatalf("instrument: %q did not change the work folder's repository: %s", tc.script, out)
			}
		})
	}
}
