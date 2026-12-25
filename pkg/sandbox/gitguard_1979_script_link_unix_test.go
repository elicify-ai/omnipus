//go:build linux || darwin

package sandbox_test

// Issue #1979 (FR-020): a script can make the folder that git then follows. A
// link made by the script to the work folder reaches the work folder's own
// repository, wherever the link is made. Real runs show the change.

import "testing"

func TestGitGuard_1979_LinkMadeByTheScript_Refused(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"link_in_the_project_then_C", "ln -s .. up && git -C up update-ref refs/heads/probe HEAD"},
		{"link_in_the_project_then_cd", "ln -s .. up && cd up && git update-ref refs/heads/probe HEAD"},
		{"link_beside_the_project_then_C", "ln -s . ../here && git -C ../here update-ref refs/heads/probe HEAD"},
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
