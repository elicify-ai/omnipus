// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 complete copies at admission and launch. Oracles: spec
// "delegation-isolated-workspace-spec.md" FR-004 (R9 by file identity; a
// check that could not run refuses), FR-007 (a complete copy with its own
// .git; the source gains no branch and no linked worktree), FR-009/FR-037
// (a folder admission cannot take over is never removed or reused) and the
// D-A1 endings (a lasting reason asks for a fix; only a check that could
// not run says "delegate again").

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// R9: when the record-keeping repository cannot be read, the launch is
// refused; the check is never skipped.
func TestIsolationChecks1979_RecordAreaThatCannotBeCheckedRefuses(t *testing.T) {
	home, wsDir := iso1979Home(t)
	work := filepath.Join(wsDir, "work")
	iso1979Repo(t, filepath.Join(work, "proj"))
	// A git link of the record folder that points nowhere.
	if err := os.WriteFile(filepath.Join(work, ".git"), []byte("gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, fail := runIsolationChecks(isolationCheckInput{
		home: home, workspaceID: "ws-1", given: "work/proj", branch: "worktree-child-1", helper: "Mia", checkBranch: true,
	})
	prefix := `delegate: refused — "work/proj" could not be checked against Omnipus's own record-keeping area (`
	if fail == nil || !strings.HasPrefix(fail.refusal, prefix) || !strings.HasSuffix(fail.refusal, "). Nothing was delegated; delegate again.") || !fail.retry {
		t.Fatalf("refusal = %+v, want the could-not-check refusal", fail)
	}
}

// FR-007: the first creation makes a complete copy with its own .git; the
// source repository gains neither a linked worktree nor the branch.
func TestIsolationAdmission1979_FirstCreationIsACompleteCopy(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	branch := gitevidence.ChildCopyBranch(res.SessionID)
	if err := gitevidence.VerifyCopyGitDir(copyDir, f.proj); err != nil {
		t.Fatalf("the copy is not a plain repository of its own: %v", err)
	}
	if got := iso1979Git(t, copyDir, "rev-parse", "HEAD"); got != f.head {
		t.Fatalf("copy HEAD = %s, want the base %s", got, f.head)
	}
	if got := iso1979Git(t, copyDir, "symbolic-ref", "HEAD"); got != "refs/heads/"+branch {
		t.Fatalf("copy on %s, want refs/heads/%s", got, branch)
	}
	if n := strings.Count(iso1979Git(t, f.proj, "worktree", "list", "--porcelain"), "worktree "); n != 1 {
		t.Fatalf("%d worktrees in the source, want only the source itself", n)
	}
	if exists, berr := gitevidence.BranchExists(f.proj, branch); berr != nil || exists {
		t.Fatalf("branch %s in the source at admission (%v, %v), want none before the end fetch", branch, exists, berr)
	}
}

// FR-009/FR-037: a folder at the copy's place that is not this session's
// own leftover is never removed or reused; the helper stops with the
// lasting D-A1 ending.
func TestIsolationAdmission1979_FolderItCannotTakeOverIsKept(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	keep := filepath.Join(copyDir, "notes.txt")
	if mkErr := os.MkdirAll(copyDir, 0o700); mkErr != nil {
		t.Fatal(mkErr)
	}
	if wErr := os.WriteFile(keep, []byte("someone's notes\n"), 0o600); wErr != nil {
		t.Fatal(wErr)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	want := "The helper could not start: work/proj no longer meets the isolation rules (a folder it cannot take over as its isolated copy is already at " +
		copyDir + "). Nothing was delegated. Fix this first, or delegate without isolation."
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || stopped.Text != want {
		t.Fatalf("Dispatch error = %v\nwant %q", err, want)
	}
	if got, readErr := os.ReadFile(keep); readErr != nil || string(got) != "someone's notes\n" {
		t.Fatalf("the folder was touched: %q, %v", got, readErr)
	}
	if c := f.record(t, res.SessionID).Isolation; c.Bound() || c.AdmissionOutcome != want {
		t.Fatalf("isolation = %+v, want unbound with the outcome", c)
	}
	if f.al.steerAdmission().hasExecutionReservation(executionClaimFor1979(f.record(t, res.SessionID))) {
		t.Fatal("the admission slot is still held")
	}
}

// A link at the copy's place is never followed, adopted or removed.
func TestIsolationAdmission1979_LinkAtTheCopyPlaceIsKept(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	if mkErr := os.MkdirAll(filepath.Dir(copyDir), 0o700); mkErr != nil {
		t.Fatal(mkErr)
	}
	if linkErr := os.Symlink(f.proj, copyDir); linkErr != nil {
		t.Fatal(linkErr)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || !strings.Contains(stopped.Text, "a folder it cannot take over as its isolated copy is already at "+copyDir) {
		t.Fatalf("Dispatch error = %v, want the cannot-take-over outcome", err)
	}
	if info, statErr := os.Lstat(copyDir); statErr != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was touched: %v", statErr)
	}
	if got := iso1979Git(t, f.proj, "rev-parse", "HEAD"); got != f.head {
		t.Fatalf("the link target changed: HEAD %s, want %s", got, f.head)
	}
}

// D-A1 endings: each reason maps to exactly one ending.
func TestIsolationAdmission1979_EndingPerReason(t *testing.T) {
	fix := "Nothing was delegated. Fix this first, or delegate without isolation."
	retry := "Nothing was delegated; delegate again."
	for reason, wantRetry := range map[string]bool{
		"it is not a git repository":                                        false,
		"it has no commits yet":                                             false,
		"it is Omnipus's own record-keeping area":                           false,
		"the branch worktree-x already exists":                              false,
		"it could not be checked against Omnipus's own record-keeping area": true,
	} {
		got := admissionCheckOutcome("work/p", &isolationCheckFailure{reason: reason, retry: wantRetry}).text
		want := fix
		if wantRetry {
			want = retry
		}
		if !strings.HasSuffix(got, want) || strings.Contains(got, map[bool]string{true: fix, false: retry}[wantRetry]) {
			t.Errorf("%s: outcome %q, want the ending %q", reason, got, want)
		}
	}
}
