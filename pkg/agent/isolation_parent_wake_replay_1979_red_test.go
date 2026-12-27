//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 (#1979): a result of a
// helper's own sub-helper is used also when the run it asked for is refused.
// Such a wake is replayed when the result is unacknowledged, the helper is
// neither stopped nor failed and its record has a newer generation than the
// wake was published for or is completed. A replay that cannot revive the
// helper ends with the error.
//
//   - Another result's run finishes the revived helper before the first
//     result's run starts: the first result is used by a further turn, exactly
//     once, the helper never runs two turns at once and its unchanged copy is
//     removed at the end.
//   - Reviving the helper fails: one attempt, the helper's parent is told once,
//     the result stays saved and unused, the copy is kept and nothing runs.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestIsolationParentWake1979_ResultRefusedByAnotherResultsRun(t *testing.T) {
	wake1979RefusedByAnotherResultsRun(t, false, wake1979HoldAfterRevival)
}

// wake1979HoldRequest installs the point at which the first result's own run is
// held and returns the gate that holds it. first is the first result's message
// id, empty until it is known.
type wake1979HoldRequest func(t *testing.T, rig *wake1979Rig, first func() string) *wake1979Gate

// wake1979HoldAfterRevival holds the helper's first revival: the helper has its
// new run generation and no turn has been asked for yet.
func wake1979HoldAfterRevival(t *testing.T, rig *wake1979Rig, _ func() string) *wake1979Gate {
	t.Helper()
	g := newWake1979Gate(t)
	rig.al.steerCanceller().SetRevivalStateWriter(func(_ context.Context, id string, _ int) error {
		if id == rig.parent.id {
			g.hold()
		}
		return nil
	})
	return g
}

// wake1979RefusedByAnotherResultsRun: two sub-helper results arrive while the
// helper's turn is ending. The first joins the finishing window, so after the
// finish it revives the helper and asks for a turn of its own. That is held
// while the second result runs a turn of the revived helper: to its end, or
// (stillWorks) still running when the first goes on.
func wake1979RefusedByAnotherResultsRun(t *testing.T, stillWorks bool, holdRequest wake1979HoldRequest) {
	t.Helper()
	wake1979Hooks(t)
	turns := wake1979CountTurns()
	rig := newWake1979Rig(t, false)
	second, releaseSecond := wake1979SecondChild(t, rig)
	var otherEntered <-chan struct{}
	releaseOther := func() {}
	if stillWorks {
		otherEntered, releaseOther = wake1979HoldSecondCall(t, rig)
	}

	// The first result finds the helper's turn live and is held there.
	liveCheck := newWake1979Gate(t)
	steerUpwardDelivererAfterLiveTurnCheckTestHook = func(id string, _ int) {
		if id == rig.parent.id {
			liveCheck.hold()
		}
	}
	// The helper's first final answer is held inside its finishing window; the
	// second result is held before it wakes the helper.
	publish, secondSaved := newWake1979Gate(t), newWake1979Gate(t)
	wake1979HoldResults(rig, publish, nil, secondSaved)
	var firstID atomic.Pointer[string]
	request := holdRequest(t, rig, func() string {
		if id := firstID.Load(); id != nil {
			return *id
		}
		return ""
	})

	rig.releaseChild()
	wake1979Await(t, liveCheck.reached, "the first result finding the helper's turn live")
	first := wake1979ChildMessage(t, rig)
	firstID.Store(&first)
	releaseSecond()
	wake1979Await(t, secondSaved.reached, "the second result saved")
	secondID := wake1979MessageFrom(t, rig, second, wake1979Result2)
	generation := wake1979Record(t, rig.al, rig.parent.id).Generation
	rig.releaseHelp()
	wake1979Await(t, publish.reached, "the helper's first final answer")
	liveCheck.release()
	if !w1hWaitFor(t, wake1979Wait, "the first result joins the finishing window", func() bool {
		return rig.al.steering.finishingPending(rig.parent.id)
	}) {
		t.Fatalf("the result that arrived while the helper was finishing did not join its finishing window "+
			"(FR-038)\n%s", wake1979Diag(rig))
	}
	publish.release()

	wake1979Await(t, request.reached, "the first result's own run being asked for")
	if !w1hWaitFor(t, wake1979Wait, "the finished turn's slot is free", func() bool {
		return !wake1979SlotHeld(rig.al, rig.parent.id)
	}) {
		t.Fatal("setup: the finished turn still holds the helper's slot")
	}
	rec := wake1979Record(t, rig.al, rig.parent.id)
	if rec.Generation != generation+1 || rig.al.getActiveTurnState(rig.parent.id) != nil {
		t.Fatalf("setup: want the helper revived once with no turn registered yet, got generation %d (was %d)",
			rec.Generation, generation)
	}

	secondSaved.release()
	wake1979Delivered(t, rig, second)
	if stillWorks {
		wake1979Await(t, otherEntered, "the second result's turn")
	} else {
		if !w1hWaitFor(t, wake1979Wait, "the second result's turn has ended", func() bool {
			rec := wake1979Record(t, rig.al, rig.parent.id)
			return rec.State == session.LifecycleCompleted && !wake1979SlotHeld(rig.al, rig.parent.id) &&
				wake1979Consumed(t, rig.al, rig.parent.id, secondID) == 1
		}) {
			t.Fatalf("setup: the second result did not run a turn of the revived helper\n%s", wake1979Diag(rig))
		}
		if rec := wake1979Record(t, rig.al, rig.parent.id); rec.IsolationCopyRemoved != nil {
			t.Errorf("the helper's copy was removed while a result of its sub-helper waits; want it kept "+
				"(FR-038): %+v", rec.IsolationCopyRemoved)
		}
	}

	request.release()
	if stillWorks {
		if !w1hWaitFor(t, wake1979Wait, "the first result is taken up or given up", func() bool {
			return !wake1979Pending(rig, first) || rig.al.pendingSteeringCountForScope(rig.parent.id) > 0
		}) {
			t.Fatalf("setup: the first result's request did not return\n%s", wake1979Diag(rig))
		}
		releaseOther()
	}
	// A wait, not an assertion: a further turn for the first result can start a
	// moment after the held request returned.
	w1hWaitFor(t, wake1979Wait, "the first result is used", func() bool {
		return wake1979Consumed(t, rig.al, rig.parent.id, first) == 1
	})

	wake1979EachUsedOnce(t, rig, turns,
		wake1979Sent{first, wake1979Result}, wake1979Sent{secondID, wake1979Result2})
	wake1979CopyGone(t, rig)
	t.Logf("helper generation %d at the end, %d before", wake1979Record(t, rig.al, rig.parent.id).Generation, generation)
}

// wake1979Errors is every error notice in the helper's parent's conversation
// that names the message.
func wake1979Errors(t *testing.T, rig *wake1979Rig, messageID string) []string {
	t.Helper()
	entries, err := rig.al.GetSessionStore().ReadTranscript(rig.root)
	if err != nil {
		t.Fatalf("read the conversation of the helper's parent: %v", err)
	}
	var texts []string
	for _, e := range entries {
		if f := e.SubagentMessage; f != nil && f.Kind == "error" && f.Text != nil && strings.Contains(*f.Text, messageID) {
			texts = append(texts, *f.Text)
		}
	}
	return texts
}

// The result reaches the helper after the helper finished and is idle, so the
// helper has to be revived to use it, and reviving it fails.
func TestIsolationParentWake1979_RevivalFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		// fail makes the next revival of the helper fail; attempts, when not
		// nil, counts the revivals tried.
		fail func(t *testing.T, rig *wake1979Rig) (attempts func() int)
	}{
		{"the_helper_record_cannot_be_written", func(t *testing.T, rig *wake1979Rig) func() int {
			t.Helper()
			record := filepath.Join(rig.al.GetConfig().Agents.Defaults.Home, "session_lifecycle", rig.parent.id+".jsonl")
			if _, err := os.Stat(record); err != nil {
				t.Fatalf("setup: the helper's record file: %v", err)
			}
			if err := os.Chmod(record, 0o400); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(record, 0o600) })
			if f, err := os.OpenFile(record, os.O_WRONLY|os.O_APPEND, 0); err == nil {
				_ = f.Close()
				t.Skip("needs a user whose writes a read-only file stops")
			}
			return nil
		}},
		{"the_revival_cannot_be_announced", func(t *testing.T, rig *wake1979Rig) func() int {
			t.Helper()
			var calls atomic.Int32
			rig.al.steerCanceller().SetRevivalStateWriter(func(_ context.Context, id string, _ int) error {
				if id != rig.parent.id {
					return nil
				}
				calls.Add(1)
				return errors.New("wake1979 fixture: the revival cannot be announced")
			})
			return func() int { return int(calls.Load()) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wake1979Hooks(t)
			rig := newWake1979Rig(t, false)
			saved := newWake1979Gate(t)
			wake1979HoldResults(rig, nil, saved)

			rig.releaseChild()
			wake1979Await(t, saved.reached, "the result saved")
			first := wake1979ChildMessage(t, rig)
			rig.releaseHelp()
			if !w1hWaitFor(t, wake1979Wait, "the helper has finished and is idle", func() bool {
				return wake1979Record(t, rig.al, rig.parent.id).State == session.LifecycleCompleted &&
					!wake1979SlotHeld(rig.al, rig.parent.id) && rig.al.getActiveTurnState(rig.parent.id) == nil
			}) {
				t.Fatalf("setup: the helper did not finish\n%s", wake1979Diag(rig))
			}
			if rec := wake1979Record(t, rig.al, rig.parent.id); rec.IsolationCopyRemoved != nil {
				t.Errorf("the helper's copy was removed while a result of its sub-helper waits; want it kept "+
					"(FR-038): %+v", rec.IsolationCopyRemoved)
			}
			attempts := tc.fail(t, rig)
			saved.release()
			wake1979Delivered(t, rig, rig.child)

			if !w1hWaitFor(t, wake1979Wait, "the wake of the result has returned", func() bool {
				return !wake1979Pending(rig, first)
			}) {
				t.Fatalf("the wake of the result did not return within %s after the revival failed\n%s",
					wake1979Wait, wake1979Diag(rig))
			}
			w1hWaitFor(t, wake1979Wait, "the failure is reported", func() bool {
				return len(wake1979Errors(t, rig, first)) > 0
			})
			// Also after a quiet moment: no second attempt, no turn.
			wake1979NoMoreTurns(t, rig, 1)
			if told := wake1979Errors(t, rig, first); len(told) != 1 {
				t.Errorf("the helper's parent was told %d time(s) that the result could not be used, want once: %q\n%s",
					len(told), told, wake1979Diag(rig))
			}
			if attempts != nil {
				if n := attempts(); n != 1 {
					t.Errorf("the revival was tried %d time(s), want exactly once", n)
				}
			}
			wake1979Saved(t, rig, first)
			if rec := wake1979Record(t, rig.al, rig.parent.id); rec.IsolationCopyRemoved != nil {
				t.Errorf("the helper's copy was removed although the result is unused; want it kept: %+v",
					rec.IsolationCopyRemoved)
			}
			if _, err := os.Lstat(rig.copyDir); err != nil {
				t.Errorf("the helper's copy folder: %v; want it kept", err)
			}
		})
	}
}
