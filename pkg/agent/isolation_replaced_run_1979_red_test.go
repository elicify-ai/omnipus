//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-026 and scenario "A replaced
// execution cannot dispose the copy" (#1979): only the currently accepted
// execution outcome may dispose of the copy; a stale execution removes
// nothing, checks nothing and tells the parent nothing about the copy.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// assertCopyUntouched asserts the helper's copy is kept and nothing about it
// was reported to the parent.
func (f *isoLate1979) assertCopyUntouched(t *testing.T) *session.LifecycleRecord {
	t.Helper()
	rec := f.record(t)
	if _, err := os.Lstat(filepath.Join(f.copyDir, ".git")); err != nil {
		t.Errorf("the copy is gone: %v", err)
	}
	if rec.Isolation == nil || !rec.Isolation.Bound() || rec.IsolationCopyRemoved != nil {
		t.Errorf("record: isolation %+v, copy removed %+v; want the copy still bound", rec.Isolation, rec.IsolationCopyRemoved)
	}
	msgs, _, _, err := f.al.GetMessageInboxStore().Drain(rec.SteeringSessionID(), f.childID, "", 20)
	if err != nil {
		t.Fatalf("read the parent's inbox: %v", err)
	}
	for _, m := range msgs {
		if text := deliverySummary(m); strings.Contains(text, "isolated copy") {
			t.Errorf("the parent was told about the copy by a replaced run: %q", text)
		}
	}
	return rec
}

func TestIsolationReplacedRun1979_RemovesNothing(t *testing.T) {
	reset := func() { completeStateWriteTestHook = nil }

	t.Run("replaced before the completion decision", func(t *testing.T) {
		t.Cleanup(reset)
		f := newIsoLate1979(t)
		var once sync.Once
		replaced := make(chan error, 1)
		completeStateWriteTestHook = func(id string) {
			if id != f.childID {
				return
			}
			once.Do(func() {
				replaced <- f.al.GetSessionLifecycleStore().Mutate(f.childID, func(cur *session.LifecycleRecord) error {
					cur.ExecutionID = &session.ExecutionIdentity{RunID: "replacement-run-1979", BootSeq: cur.ExecutionID.BootSeq}
					return nil
				})
			})
		}
		f.provider.free()
		select {
		case err := <-replaced:
			if err != nil {
				t.Fatalf("setup: replace the execution: %v", err)
			}
		case <-time.After(isoLate1979Wait):
			t.Fatal("setup: the finish never reached its completion decision")
		}
		f.al.steerAdmission().turns.Wait()

		rec := f.assertCopyUntouched(t)
		if rec.ExecutionID == nil || rec.ExecutionID.RunID != "replacement-run-1979" || rec.State != session.LifecycleRunning {
			t.Errorf("record = state %s, execution %+v; want the replacement still running", rec.State, rec.ExecutionID)
		}
		if rec.Isolation != nil && rec.Isolation.EndMark != nil {
			t.Errorf("end mark = %+v; a replaced run marks no end of the copy", rec.Isolation.EndMark)
		}
	})

	t.Run("replaced after the final record, before the end step", func(t *testing.T) {
		t.Cleanup(reset)
		f := newIsoLate1979(t)
		release := f.holdBeforeEndStep(t)
		f.provider.free()
		f.awaitCommitted(t)
		before := f.record(t)
		// The parent continues the helper: a new round with its own run now
		// owns the copy, while the old round's end step has not run yet.
		if _, err := NewSteerCanceller(f.al.GetSessionLifecycleStore()).Revive(context.Background(), f.childID,
			steer.Principal{Kind: steer.PrincipalKindAgent, ID: testDefaultAgentID}); err != nil {
			t.Fatalf("setup: continue the helper: %v", err)
		}
		release()
		f.al.steerAdmission().turns.Wait()

		rec := f.assertCopyUntouched(t)
		if rec.Generation != before.Generation+1 {
			t.Errorf("record generation = %d, want the new round %d", rec.Generation, before.Generation+1)
		}
	})
}
