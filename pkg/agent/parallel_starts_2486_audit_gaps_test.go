//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #2486 checks added after the test-integrity audit of the several-helpers
// change. Oracles come from the spec
// (docs/internal/specs/delegation-isolated-workspace-spec.md) and the
// decision of 31 December 2026
// (2026-12-31-several-helpers-start-together.md, Addition A, C1 and
// "What changes" item 6), never from the code under test:
//   - FR-030 (2026-12-31): "A new checkout that fails D-A5 stays unbound and
//     untouched, and the refusal names its folder."
//   - Addition A: only a first copy goes to the background; a helper that
//     continues in its existing copy keeps the immediate error, so a revived
//     helper is not turned into a failed one.
//   - Addition C1: the internal cause of a D-A1 to D-A5 refusal "must be
//     logged as a warning".

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// FR-030 (2026-12-31): a new copy refused by D-A5 stays unbound and
// untouched. Its admission was answered earlier, so the test waits for the
// background start to settle before it reads the record.
func TestIsolationAdmission2486_UnsafeNewCopyStaysUnbound(t *testing.T) {
	f := newIso1979Fixture(t)
	create := isolationCreateCopy
	isolationCreateCopy = func(ctx context.Context, repoDir, copyDir, branch, base string) error {
		if err := create(ctx, repoDir, copyDir, branch, base); err != nil {
			return err
		}
		info := filepath.Join(copyDir, ".git", "objects", "info")
		if err := os.MkdirAll(info, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(info, "alternates"), []byte(filepath.Join(repoDir+"-other", ".git", "objects")+"\n"), 0o600)
	}
	t.Cleanup(func() { isolationCreateCopy = create })

	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	want := refusal1979Sentence(refusal1979Admission, copyDir, refusal1979Borrows)

	rec := starts2486DispatchFirstCopy(t, f, res)
	if rec.State != session.LifecycleFailed {
		t.Errorf("record state = %s, want failed: the refused first copy is not an intentional Stop", rec.State)
	}
	if rec.Isolation == nil {
		t.Fatal("isolation = nil, want an unbound isolation record: a new checkout that fails D-A5 stays unbound")
	}
	if rec.Isolation.Bound() {
		t.Fatalf("isolation = %+v, want unbound: a new checkout that fails D-A5 stays unbound (FR-030, 2026-12-31)", rec.Isolation)
	}
	if rec.Isolation.AdmissionOutcome != want {
		t.Errorf("AdmissionOutcome = %q\nwant %q", rec.Isolation.AdmissionOutcome, want)
	}
	starts2486CheckLegacyRefusal(t, f, rec, want, copyDir)
	if dirs := f.provider.seen(); len(dirs) != 0 {
		t.Errorf("the helper reached its model %d times in an unsafe copy", len(dirs))
	}
	// The refused copy stays untouched: its folder and its unsafe git data
	// are still there, and the safety check still refuses it.
	if _, statErr := os.Stat(copyDir); statErr != nil {
		t.Errorf("the refused copy folder was changed: %v", statErr)
	}
	if _, readErr := os.ReadFile(filepath.Join(copyDir, ".git", "objects", "info", "alternates")); readErr != nil {
		t.Errorf("the refused copy's git data was touched: %v", readErr)
	}
	if verifyErr := gitevidence.VerifyCopyGitDir(copyDir, f.proj); verifyErr == nil {
		t.Error("the refused copy is no longer unsafe: a check that passed means the copy was touched or repaired")
	}
	iso1979SlotFree(t, f, res.SessionID)
}

// Addition A: a stopped helper revived with a cleared execution ID and an
// unbound isolation record is still a revival. It keeps the immediate
// refusal path; moving it to the background would turn a resumable helper
// into a failed one. FR-030 (2026-12-31): "Existing-copy continuation and
// revival keep their immediate refusal path."
func TestIsolationAdmission2486_RevivedStoppedHelperRefusesInline(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// The stopped-never-ran shape: a fence-less landed stop carries a landed
	// stop transition but no accepted Stop effect.
	if err = f.al.landSteeredStopReport(context.Background(), res.SessionID, res.Generation, ""); err != nil {
		t.Fatalf("setup: land the never-ran stop: %v", err)
	}
	lifecycle := f.al.GetSessionLifecycleStore()
	stopped := f.record(t, res.SessionID)
	if stopped.State != session.LifecycleStopped || stopped.Isolation == nil || stopped.Isolation.Bound() {
		t.Fatalf("setup: want a stopped helper with an unbound copy, got state %s, isolation %+v", stopped.State, stopped.Isolation)
	}
	if _, err = NewSteerCanceller(lifecycle).Revive(context.Background(), res.SessionID, w1hOwner("audit-2486-f9")); err != nil {
		t.Fatalf("setup: revive: %v", err)
	}
	revived := f.record(t, res.SessionID)
	if revived.State != session.LifecycleQueued || revived.ExecutionID != nil || revived.Isolation.Bound() {
		t.Fatalf("setup: want a revived unbound helper, got state %s, execution %v, isolation %+v", revived.State, revived.ExecutionID, revived.Isolation)
	}

	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	create := isolationCreateCopy
	isolationCreateCopy = func(ctx context.Context, repoDir, copyDir, branch, base string) error {
		if copyErr := create(ctx, repoDir, copyDir, branch, base); copyErr != nil {
			return copyErr
		}
		info := filepath.Join(copyDir, ".git", "objects", "info")
		if mkdirErr := os.MkdirAll(info, 0o700); mkdirErr != nil {
			return mkdirErr
		}
		return os.WriteFile(filepath.Join(info, "alternates"), []byte(filepath.Join(repoDir+"-other", ".git", "objects")+"\n"), 0o600)
	}
	t.Cleanup(func() {
		iso1979WaitTurn(t, f.al, res.SessionID)
		starts2486WaitLegacyRuns(t, f.al)
		isolationCreateCopy = create
	})

	dr, err := NewSteerLauncher(f.al).Dispatch(context.Background(), res.SessionID, res.Generation)
	var admissionStopped *tools.DelegateAdmissionStoppedError
	if err == nil || !errors.As(err, &admissionStopped) {
		t.Fatalf("Dispatch = %+v, %v; want the immediate *tools.DelegateAdmissionStoppedError refusal inline, not a running reply", dr, err)
	}
	if dr.State == steer.DispatchRunning {
		t.Errorf("Dispatch state = %s, want no running reply for a refused revival", dr.State)
	}
	want := refusal1979Sentence(refusal1979Admission, copyDir, refusal1979Borrows)
	if admissionStopped.Text != want {
		t.Errorf("refusal = %q\nwant %q", admissionStopped.Text, want)
	}
	if dirs := f.provider.seen(); len(dirs) != 0 {
		t.Errorf("the revived helper reached its model %d times in an unsafe copy", len(dirs))
	}
	after := f.record(t, res.SessionID)
	if after.State != session.LifecycleStopped {
		t.Errorf("record state = %s, want stopped (resumable), not failed", after.State)
	}
	if after.FailedReason != "" {
		t.Errorf("FailedReason = %q, want empty on a stopped helper", after.FailedReason)
	}
	if _, reviveErr := NewSteerCanceller(lifecycle).Revive(context.Background(), res.SessionID, w1hOwner("audit-2486-f9-again")); reviveErr != nil {
		t.Errorf("the refused helper can no longer be revived: %v", reviveErr)
	} else if again := f.record(t, res.SessionID); again.State != session.LifecycleQueued {
		t.Errorf("state after a second revival = %s, want queued", again.State)
	}
}

// Addition C1: a refusal with a text is legitimate at info level, but its
// internal cause must be logged as a warning. The injected binding-write
// failure is the cause of a D-A3 first-copy refusal.
func TestIsolationAdmission2486_WarningLogKeepsInternalCause(t *testing.T) {
	f := newIso1979Fixture(t)
	fault := errors.New("injected binding write failure 2486")
	iso1979SetFault(t, "bind", fault)
	read := plainReason1979Log(t)

	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	want := "The helper's isolated copy could not be recorded, so it was removed and the helper stopped; delegate again."
	starts2486CheckLegacyRefusal(t, f, starts2486DispatchFirstCopy(t, f, res), want, "")

	logged := read()
	for _, line := range strings.Split(logged, "\n") {
		if strings.Contains(line, `"level":"warn"`) &&
			strings.Contains(line, "steer: answered dispatch failed before the turn started") &&
			strings.Contains(line, fault.Error()) {
			return
		}
	}
	t.Errorf("no warning log line carries the internal cause %q; the log:\n%s", fault.Error(), logged)
}
