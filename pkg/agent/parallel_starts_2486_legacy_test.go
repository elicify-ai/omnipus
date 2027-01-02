// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// #2486 / FR-030: first-copy refusal is reported after Dispatch, not from it.
func starts2486DispatchFirstCopy(t *testing.T, f *iso1979Fixture, res steer.LaunchResult) *session.LifecycleRecord {
	t.Helper()
	if c := f.record(t, res.SessionID).Isolation; c == nil || c.Bound() {
		t.Fatalf("setup: the child needs an unbound isolation request, got %+v", c)
	}
	wireSteerCompletionDeps(t, f.al)
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Errorf("Dispatch = %+v, %v; want running before any first-copy failure is reported", dr, err)
	}
	starts2486WaitLegacyRuns(t, f.al)
	rec := f.record(t, res.SessionID)
	if rec.State != session.LifecycleFailed || rec.StopNote != nil {
		t.Errorf("child state = %s, Stop note = %+v; want failed, not an accepted Stop", rec.State, rec.StopNote)
	}
	if rec.Isolation == nil || rec.Isolation.Bound() {
		t.Fatalf("isolation = %+v; want an unbound isolation request", rec.Isolation)
	}
	iso1979SlotFree(t, f, res.SessionID)
	return rec
}

func starts2486WaitLegacyRuns(t *testing.T, al *AgentLoop) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		al.steerAdmission().turns.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("steered execution did not settle")
	}
}

func starts2486CheckLegacyRefusal(t *testing.T, f *iso1979Fixture, rec *session.LifecycleRecord, want, allowedKeptPath string) {
	t.Helper()
	if rec.FailedReason != want || rec.Isolation.AdmissionOutcome != want {
		t.Errorf("FailedReason = %q, AdmissionOutcome = %q; both must equal %q", rec.FailedReason, rec.Isolation.AdmissionOutcome, want)
	}
	starts2486CheckLegacyParentFinal(t, f, rec.SessionID, want, allowedKeptPath)
}

func starts2486CheckLegacyParentFinal(t *testing.T, f *iso1979Fixture, childID, want, allowedKeptPath string) {
	t.Helper()
	finals, kept := 0, 0
	for _, msg := range parentInbox1979(t, f.al, f.steerer, childID) {
		note, err := msg.AsSessionMessageError()
		if err != nil || note.Kind != generated.SessionMessageErrorKindError || note.SessionId != childID {
			t.Errorf("unexpected parent message for %s: %+v (%v)", childID, note, err)
			continue
		}
		if note.Fatal {
			finals++
			if note.Text != want {
				t.Errorf("parent's final failure = %q; want %q", note.Text, want)
			}
		} else if allowedKeptPath != "" && strings.Contains(note.Text, "stays") && strings.Contains(note.Text, allowedKeptPath) {
			kept++
		} else {
			t.Errorf("unexpected nonfinal parent message: %q", note.Text)
		}
	}
	if finals != 1 || kept > 1 {
		t.Errorf("parent received %d final failures and %d kept-copy notices; want one final and at most one allowed kept-copy notice", finals, kept)
	}
}

func starts2486RefuseFirstCopyWithoutFolder(t *testing.T, f *iso1979Fixture, res steer.LaunchResult, want string) {
	t.Helper()
	rec := starts2486DispatchFirstCopy(t, f, res)
	starts2486CheckLegacyRefusal(t, f, rec, want, "")
	if _, err := os.Stat(isolationCopyDir(f.home, "ws-1", res.SessionID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("copy folder after a refused first admission: %v, want none", err)
	}
}

// The caller installs the existing binding/cleanup faults in its synthetic
// fixture. The stamped child is for this direct cause probe only, not for the
// full Dispatch check (which uses a fresh child).
func starts2486CheckLegacyAdmissionCause(t *testing.T, f *iso1979Fixture, faults ...error) {
	t.Helper()
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch for the direct cause check: %v", err)
	}
	if stampErr := stampAdmissionExecution(f.al.GetSessionLifecycleStore(), res.SessionID, res.Generation, freshRunID(), f.al.bootEpochFor(), nil); stampErr != nil {
		t.Fatalf("stamp the direct admission's execution identity: %v", stampErr)
	}
	rec := f.record(t, res.SessionID)
	outcome, err := f.al.admitIsolationCopy(context.Background(), rec, executionClaimFor1979(rec))
	if err != nil {
		t.Fatalf("direct admission: %v; want a refusal outcome carrying the causes", err)
	}
	for _, fault := range faults {
		if !errors.Is(outcome.cause, fault) {
			t.Errorf("admission outcome cause = %v; want it to wrap %v", outcome.cause, fault)
		}
	}
}

func starts2486CheckQuietStop(t *testing.T, al *AgentLoop, parentID, childID string, wakes func(string) int) {
	t.Helper()
	messages := parentInbox1979(t, al, parentID, childID)
	if len(messages) != 1 {
		t.Errorf("intentional Stop stored %d parent messages; want one quiet Stop notice", len(messages))
	}
	for _, msg := range messages {
		note, err := msg.AsSessionMessageError()
		if err != nil || note.Kind != generated.SessionMessageErrorKindError || note.Fatal {
			t.Errorf("intentional Stop published an unexpected or final error: %+v (%v)", note, err)
			continue
		}
		if got := wakes(note.MessageId); got != 0 {
			t.Errorf("intentional Stop notice %q woke the parent %d times; want none", note.MessageId, got)
		}
	}
}
