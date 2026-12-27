package fspolicy

import (
	"path/filepath"
	"testing"
)

// FR-010/FR-011 (#1979): the God Mode floor widening stops at a helper's own
// isolated copy; every path outside a copy keeps today's answer.
func TestWorkTreeRootFor_1979(t *testing.T) {
	home := filepath.Join(t.TempDir(), "data")
	ws := filepath.Join(home, "workspaces", "alpha")
	work := filepath.Join(ws, "work")
	copyA := filepath.Join(ws, "children", "child-a")
	outside := filepath.Join(t.TempDir(), "elsewhere")

	cases := []struct {
		name, in, want string
	}{
		{"copy root stays the copy", copyA, copyA},
		{"inside a copy widens to that copy only", filepath.Join(copyA, "src", "pkg"), copyA},
		{"copy .git widens to that copy only", filepath.Join(copyA, ".git", "objects"), copyA},
		// Unchanged from before the copy rule:
		{"children itself keeps the work-tree answer", filepath.Join(ws, "children"), work},
		{"work tree root", work, work},
		{"setup folder inside work", filepath.Join(work, "proj", ".omnipus-env"), work},
		{"workspace internal folder", filepath.Join(ws, ".omnipus", "x"), work},
		{"other workspace folder", filepath.Join(ws, "notes", "a"), work},
		{"workspace folder itself", ws, ws},
		{"home itself", home, home},
		{"outside the home", outside, outside},
		{"other workspace's copy", filepath.Join(home, "workspaces", "beta", "children", "c", "x"),
			filepath.Join(home, "workspaces", "beta", "children", "c")},
		{"differently spelled children is not a copy", filepath.Join(ws, "Children", "child-a", "x"), work},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WorkTreeRootFor(home, tc.in); got != tc.want {
				t.Fatalf("WorkTreeRootFor(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	if got := WorkTreeRootFor("", copyA); got != copyA {
		t.Fatalf("empty home must return the path unchanged, got %q", got)
	}
	if got := WorkTreeRootFor(home, ""); got != "" {
		t.Fatalf("empty path must stay empty, got %q", got)
	}
}
