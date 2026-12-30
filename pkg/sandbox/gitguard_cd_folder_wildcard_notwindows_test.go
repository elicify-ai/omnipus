//go:build !windows

// Windows file names cannot contain "*"; this row runs only where the folder name exists.

package sandbox_test

import (
	"path/filepath"
	"testing"
)

func TestGitGuard_2305_CdFolder_WildcardNameStaysRefused(t *testing.T) {
	f := newCdFolderFixture2305(t)
	for _, root := range []string{f.s.work, f.s.outside} {
		git1979Repo(t, filepath.Join(root, "my-*"))
	}
	for _, start := range f.starts() {
		t.Run(start.name, func(t *testing.T) {
			script := "cd my-* && git commit -m x"
			d := f.s.guard.InspectExec([]string{"sh", "-c", script}, start.cwd)
			if d.Allowed {
				t.Errorf("cd form %q from %s: allowed=%t want=false (%s | %s)",
					script, start.name, d.Allowed, d.PolicyRule, d.Reason)
			}
		})
	}
}
