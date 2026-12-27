package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Spec delegation-isolated-workspace-spec.md FR-012 and the hand-back table
// row "Removal failed partway" (#1979): the parent reads `Its isolated copy
// was only partly removed (<what remains>). Nothing else was deleted.` What
// remains is the copy folder; no branch is named, the clean result stays
// recorded and the record is a partial survivor.
func TestIsolationPartialRemoval1979_HandBackNamesTheFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not stop the superuser")
	}
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	iso1979Repo(t, proj)
	if err := os.MkdirAll(filepath.Join(proj, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := iso1979Commit(t, proj, filepath.Join("sub", "keep.txt"), "keep\n")
	copyDir := isolationCopyDir(home, "ws-1", "session-partway")
	branch := gitevidence.ChildCopyBranch("session-partway")
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	locked := filepath.Join(copyDir, "sub")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	at := time.Now().UTC()
	c := session.IsolationCopy{
		Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
		BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-partway", At: at},
	}

	res := settleIsolationCopy(context.Background(), c, wsDir)
	settled := settledIsolationCopy(c, res, "helper")
	line := isolationEndLine("helper", *settled, res)

	if _, statErr := os.Lstat(filepath.Join(locked, "keep.txt")); statErr != nil {
		t.Fatalf("setup: the locked file is gone, so nothing stopped the removal: %v", statErr)
	}
	want := regexp.MustCompile(`^Its isolated copy was only partly removed \((the )?folder ` +
		regexp.QuoteMeta(copyDir) + `\)\. Nothing else was deleted\.$`)
	if !want.MatchString(line) {
		t.Errorf("hand-back = %q, want it to match %q", line, want)
	}
	if strings.Contains(line, branch) {
		t.Errorf("hand-back %q names a branch; a clean end hands none over", line)
	}
	if !settled.Survivor() || settled.Changed == nil || *settled.Changed || settled.BranchFetched {
		t.Errorf("record = %+v, want a partial survivor recorded clean, with no branch", settled)
	}
}

// FR-012 and the hand-back row "Copy removed (final end, clean)": a clean end
// is a folder deletion and nothing else. A branch of the copy's name in the
// project is not the copy's to remove, so finding one there, even moved on,
// is not a partial removal.
func TestIsolationCleanEnd1979_AProjectBranchOfThatNameIsNoPartialRemoval(t *testing.T) {
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	base := iso1979Repo(t, proj)
	copyDir := isolationCopyDir(home, "ws-1", "session-moved")
	branch := gitevidence.ChildCopyBranch("session-moved")
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	moved := iso1979Commit(t, proj, "later.txt", "later\n")
	iso1979Git(t, proj, "branch", branch, moved)
	at := time.Now().UTC()
	c := session.IsolationCopy{
		Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
		BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-moved", At: at},
	}

	res := settleIsolationCopy(context.Background(), c, wsDir)
	settled := settledIsolationCopy(c, res, "helper")
	line := isolationEndLine("helper", *settled, res)

	if want := "helper left work/proj unchanged, so its isolated copy was removed."; line != want {
		t.Errorf("hand-back = %q, want %q", line, want)
	}
	if settled.Survivor() || settled.Changed == nil || *settled.Changed || settled.BranchFetched {
		t.Errorf("record = %+v, want a removed copy recorded clean, with no branch", settled)
	}
	if _, statErr := os.Lstat(copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("copy folder still present (stat err %v)", statErr)
	}
	if got := iso1979Git(t, proj, "rev-parse", "refs/heads/"+branch); got != moved {
		t.Errorf("project branch %s = %s, want it left at %s", branch, got, moved)
	}
}
