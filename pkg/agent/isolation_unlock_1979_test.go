// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 admission outcomes after the run is registered and the admission
// lock released (FR-009, FR-030, FR-037): D-A3 with and without a failing
// clean-up, a failed record write before any copy exists, a recovery check
// that could not run, the crash boundary "base saved, no folder", and a
// Stop that cancels a copy step that does not finish on its own.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func iso1979SetFault(t *testing.T, stage string, fault error) {
	t.Helper()
	isolationRecordWriteFault = func(got string) error {
		if got == stage {
			return fault
		}
		return nil
	}
	t.Cleanup(func() { isolationRecordWriteFault = nil })
}

func iso1979SlotFree(t *testing.T, f *iso1979Fixture, id string) {
	t.Helper()
	rec := f.record(t, id)
	if f.al.steerAdmission().hasExecutionReservation(executionClaimFor1979(rec)) {
		t.Fatal("the admission slot is still held")
	}
	if f.al.getActiveTurnState(id) != nil {
		t.Fatal("a refused admission left its run registered")
	}
}

func TestIsolationAdmission1979_BindingWriteFailsIsDA3(t *testing.T) {
	f := newIso1979Fixture(t)
	fault := errors.New("injected binding write failure")
	iso1979SetFault(t, "bind", fault)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	want := "The helper's isolated copy could not be recorded, so it was removed and the helper stopped; delegate again."
	iso1979AssertStopped(t, f, res.SessionID, err, want)
	if !errors.Is(err, fault) {
		t.Fatalf("Dispatch error %v does not keep the binding failure as its cause", err)
	}
	if exists, _ := gitevidence.BranchExists(f.proj, gitevidence.ChildCopyBranch(res.SessionID)); exists {
		t.Fatal("the branch of the removed copy is left behind")
	}
	iso1979SlotFree(t, f, res.SessionID)
}

func TestIsolationAdmission1979_BindingAndCleanupFailIsDA3Kept(t *testing.T) {
	f := newIso1979Fixture(t)
	fault := errors.New("injected binding write failure")
	cleanupFault := errors.New("injected clean-up failure")
	iso1979SetFault(t, "bind", fault)
	isolationSettleCopy = func(copyDir string) (gitevidence.AdmissionLeftover, error) {
		return gitevidence.AdmissionLeftover{Folder: copyDir}, cleanupFault
	}
	t.Cleanup(func() { isolationSettleCopy = gitevidence.SettleAdmissionCopy })
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	want := "The helper's isolated copy could not be recorded; it stays at " + copyDir + ". Remove it by hand when you no longer need it."
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || stopped.Text != want {
		t.Fatalf("Dispatch error = %v\nwant outcome %q", err, want)
	}
	if !errors.Is(err, fault) || !errors.Is(err, cleanupFault) {
		t.Fatalf("Dispatch error %v must keep both the binding and the clean-up failure", err)
	}
	if _, statErr := os.Stat(copyDir); statErr != nil {
		t.Fatalf("the copy must stay where the outcome says: %v", statErr)
	}
	rec := f.record(t, res.SessionID)
	if rec.State != session.LifecycleStopped || rec.Isolation.Bound() || rec.Isolation.AdmissionOutcome != want {
		t.Fatalf("record state %s isolation %+v, want stopped, unbound, outcome recorded", rec.State, rec.Isolation)
	}
	iso1979SlotFree(t, f, res.SessionID)
}

func TestIsolationAdmission1979_BaseWriteFailsLeavesNoFolderAndReportsTheError(t *testing.T) {
	f := newIso1979Fixture(t)
	fault := errors.New("injected base write failure")
	iso1979SetFault(t, "base", fault)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if !errors.Is(err, fault) {
		t.Fatalf("Dispatch error = %v, want the record write failure returned to the caller", err)
	}
	var stopped *tools.DelegateAdmissionStoppedError
	if errors.As(err, &stopped) {
		t.Fatalf("a store failure is returned as the error, not as a stopped outcome: %q", stopped.Text)
	}
	if _, statErr := os.Stat(isolationCopyDir(f.home, "ws-1", res.SessionID)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder after a failed base write: %v, want none", statErr)
	}
	rec := f.record(t, res.SessionID)
	if rec.State == session.LifecycleRunning || rec.Isolation.BaseCommit != "" {
		t.Fatalf("record state %s base %q, want not running and no base written", rec.State, rec.Isolation.BaseCommit)
	}
	iso1979SlotFree(t, f, res.SessionID)
}

func TestIsolationAdmission1979_RecoveryCheckThatCannotRunSaysSo(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	// The leftover exists, but its object store cannot be read: objects/info
	// is a file, so looking for objects/info/alternates fails with an error
	// other than "does not exist".
	if mkErr := os.MkdirAll(filepath.Join(copyDir, ".git", "objects"), 0o755); mkErr != nil {
		t.Fatal(mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(copyDir, ".git", "objects", "info"), []byte("not a folder\n"), 0o600); wErr != nil {
		t.Fatal(wErr)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	// #1979 spec D-A5: "a newly created, continuing or recovery copy fails the
	// unsafe-copy check (FR-029), or that check cannot decide". D-A1's "could
	// not be checked" is only for not knowing whether a folder is there, or
	// whether it is this helper's own leftover.
	head := "The helper could not start: its isolated copy at " + copyDir + " could not be checked safely ("
	tail := "). The copy stays at " + copyDir + ". Delegate new work instead."
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || !strings.HasPrefix(stopped.Text, head) || !strings.HasSuffix(stopped.Text, tail) {
		t.Fatalf("Dispatch error = %v\nwant outcome %q...%q", err, head, tail)
	}
	if strings.Contains(stopped.Text, "Rename or remove that branch") {
		t.Fatal("an unchecked leftover must never be met with advice to remove a branch")
	}
	if _, statErr := os.Lstat(copyDir); statErr != nil {
		t.Fatalf("the unchecked leftover must stay untouched: %v", statErr)
	}
	iso1979SlotFree(t, f, res.SessionID)
}

func TestIsolationCrashBeforeBinding1979_BaseSavedNoFolder(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// The crash window before the copy: base C0 recorded, no folder yet.
	if mutateErr := f.al.GetSessionLifecycleStore().Mutate(res.SessionID, func(cur *session.LifecycleRecord) error {
		cur.Isolation.BaseCommit = f.head
		return nil
	}); mutateErr != nil {
		t.Fatal(mutateErr)
	}
	moved := iso1979Commit(t, f.proj, "moved.txt", "C1") // source default moves C0 -> C1
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	c := f.record(t, res.SessionID).Isolation
	if c == nil || !c.Bound() || c.BaseCommit != f.head {
		t.Fatalf("isolation = %+v, want bound with the recorded base C0 %s", c, f.head)
	}
	if got := iso1979Git(t, copyDir, "rev-parse", "HEAD"); got != f.head || got == moved {
		t.Fatalf("copy HEAD = %s, want C0 %s (not the moved C1)", got, f.head)
	}
}

func TestIsolationAdmission1979_StopCancelsACopyStepThatHangs(t *testing.T) {
	f := newIso1979Fixture(t)
	entered := make(chan struct{})
	isolationCreateCopy = func(ctx context.Context, _, _, _, _ string) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	t.Cleanup(func() { isolationCreateCopy = gitevidence.CreateChildCopy })
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	dispatched := make(chan error, 1)
	go func() {
		_, dErr := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
		dispatched <- dErr
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the copy step never started")
	}
	if _, stopErr := NewSteerCanceller(f.al.GetSessionLifecycleStore()).StopTurns(context.Background(), res.SessionID, w1hOwner("iso-1979-owner"), false, f.al.SteerGenerationCancel); stopErr != nil {
		t.Fatalf("StopTurns: %v", stopErr)
	}
	select {
	case err = <-dispatched:
	case <-time.After(15 * time.Second):
		t.Fatal("Stop did not end the hanging copy step")
	}
	if !errors.Is(err, steer.ErrDispatchCancelled) {
		t.Fatalf("Dispatch error = %v, want a settled dispatch", err)
	}
	if !w1hWaitFor(t, 10*time.Second, "stopped", func() bool {
		return f.record(t, res.SessionID).State == session.LifecycleStopped
	}) {
		t.Fatalf("state = %s, want stopped", f.record(t, res.SessionID).State)
	}
	rec := f.record(t, res.SessionID)
	if want := "The helper was stopped while its isolated copy was being created; the copy was removed."; rec.Isolation.AdmissionOutcome != want {
		t.Fatalf("outcome = %q, want %q", rec.Isolation.AdmissionOutcome, want)
	}
	iso1979SlotFree(t, f, res.SessionID)
}
