//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 (#1979): what becomes of a
// result of a helper's own sub-helper when the run it asked for is refused
// because another result has started a run of the helper. It depends on where
// that other run is:
//
//   - working: the result is handed to it;
//   - publishing its final answer: the result starts the next round;
//   - its turn is over, the helper is not finished, and it still holds the
//     helper's turn slot when the waiting limit passes: the helper's parent is
//     told once, the result stays saved and unused and the copy is kept.
//
// A result is used at most once and the helper never runs two turns at once.
// Needs the test seam steeredWakeBeforeAdmissionTestHook and the waiting limit
// steeredWakeSettleLimit.

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// wake1979Looks is long enough for a waiting run request to look several times.
const wake1979Looks = 500 * time.Millisecond

// wake1979HoldBeforeAdmission holds the first request to run a turn for the
// first result just before it is admitted.
func wake1979HoldBeforeAdmission(t *testing.T, rig *wake1979Rig, first func() string) *wake1979Gate {
	t.Helper()
	g := newWake1979Gate(t)
	steeredWakeBeforeAdmissionTestHook = func(id, messageID string) {
		if want := first(); id == rig.parent.id && want != "" && messageID == want {
			g.hold()
		}
	}
	return g
}

// wake1979Refused is a row at the point where the first result's own run is
// about to be refused: the second result's run of the revived helper works.
type wake1979Refused struct {
	rig             *wake1979Rig
	turns           func(string) int
	first, secondID string
	generation      int           // the helper's, before it was revived
	request         *wake1979Gate // the first result's run, held before admission
	otherFinal      *wake1979Gate // the second run's final message to the parent
	releaseOther    func()        // the second run's model call
}

func wake1979UpToRefusal(t *testing.T) *wake1979Refused {
	t.Helper()
	wake1979Hooks(t)
	// Registered before the rig, so it runs after the loop has stopped.
	t.Cleanup(func() { steeredWakeBeforeAdmissionTestHook = nil })
	r := &wake1979Refused{turns: wake1979CountTurns()}
	rig := newWake1979Rig(t, false)
	r.rig = rig
	second, releaseSecond := wake1979SecondChild(t, rig)
	otherEntered, releaseOther := wake1979HoldSecondCall(t, rig)
	r.releaseOther = releaseOther

	// The first result finds the helper's turn live and is held there.
	liveCheck := newWake1979Gate(t)
	steerUpwardDelivererAfterLiveTurnCheckTestHook = func(id string, _ int) {
		if id == rig.parent.id {
			liveCheck.hold()
		}
	}
	// The helper's first final message is held, so that the first result joins
	// the finishing window; the second result is held before it wakes the helper;
	// the helper's second final message is held for the rows that need it.
	firstFinal, secondSaved := newWake1979Gate(t), newWake1979Gate(t)
	r.otherFinal = newWake1979Gate(t)
	var mu sync.Mutex
	saved, finals := 0, 0
	steerUpwardAfterInboxAppendTestHook = func(owner, id string) error {
		var hold *wake1979Gate
		mu.Lock()
		switch {
		case owner == rig.parent.id:
			if saved++; saved == 2 {
				hold = secondSaved
			}
		case owner == rig.root && strings.HasSuffix(id, ":final"):
			switch finals++; finals {
			case 1:
				hold = firstFinal
			case 2:
				hold = r.otherFinal
			}
		}
		mu.Unlock()
		if hold != nil {
			hold.hold()
		}
		return nil
	}
	var firstID atomic.Pointer[string]
	r.request = wake1979HoldBeforeAdmission(t, rig, func() string {
		if id := firstID.Load(); id != nil {
			return *id
		}
		return ""
	})

	rig.releaseChild()
	wake1979Await(t, liveCheck.reached, "the first result finding the helper's turn live")
	r.first = wake1979ChildMessage(t, rig)
	firstID.Store(&r.first)
	releaseSecond()
	wake1979Await(t, secondSaved.reached, "the second result saved")
	r.secondID = wake1979MessageFrom(t, rig, second, wake1979Result2)
	r.generation = wake1979Record(t, rig.al, rig.parent.id).Generation
	rig.releaseHelp()
	wake1979Await(t, firstFinal.reached, "the helper's first final answer")
	liveCheck.release()
	if !w1hWaitFor(t, wake1979Wait, "the first result joins the finishing window", func() bool {
		return rig.al.steering.finishingPending(rig.parent.id)
	}) {
		t.Fatalf("setup: the first result did not join the finishing window\n%s", wake1979Diag(rig))
	}
	firstFinal.release()

	wake1979Await(t, r.request.reached, "the first result's own run being asked for")
	if !w1hWaitFor(t, wake1979Wait, "the finished turn's slot is free", func() bool {
		return !wake1979SlotHeld(rig.al, rig.parent.id)
	}) {
		t.Fatal("setup: the finished turn still holds the helper's slot")
	}
	rec := wake1979Record(t, rig.al, rig.parent.id)
	if rec.Generation != r.generation+1 || rig.al.getActiveTurnState(rig.parent.id) != nil {
		t.Fatalf("setup: want the helper revived once with no turn registered yet, got generation %d (was %d)",
			rec.Generation, r.generation)
	}
	secondSaved.release()
	wake1979Delivered(t, rig, second)
	wake1979Await(t, otherEntered, "the second result's turn")
	return r
}

// sent is the two sub-helper results of the row.
func (r *wake1979Refused) sent() []wake1979Sent {
	return []wake1979Sent{{r.first, wake1979Result}, {r.secondID, wake1979Result2}}
}

// used waits until the first result is marked used; the assertions follow.
func (r *wake1979Refused) used(t *testing.T) {
	t.Helper()
	w1hWaitFor(t, wake1979Wait, "the first result is used", func() bool {
		return wake1979Consumed(t, r.rig.al, r.rig.parent.id, r.first) == 1
	})
}

func (r *wake1979Refused) toldNothing(t *testing.T, when string) {
	t.Helper()
	if errs := wake1979Errors(t, r.rig, r.first); len(errs) != 0 {
		t.Errorf("%s the helper's parent was told %d time(s) that the first result could not be consumed, "+
			"want not at all: %q", when, len(errs), errs)
	}
}

// The other result's run works when the first result's run is refused.
func TestIsolationParentWake1979_RefusedRunIsHandedToTheWorkingRun(t *testing.T) {
	r := wake1979UpToRefusal(t)
	r.request.release()
	if !w1hWaitFor(t, wake1979Wait, "the first result is taken up or given up", func() bool {
		return !wake1979Pending(r.rig, r.first) || r.rig.al.pendingSteeringCountForScope(r.rig.parent.id) > 0
	}) {
		t.Fatalf("setup: the first result's request did not return\n%s", wake1979Diag(r.rig))
	}
	r.releaseOther()
	r.used(t)
	wake1979EachUsedOnce(t, r.rig, r.turns, r.sent()...)
	if n := r.turns(r.rig.parent.id); n != 2 {
		t.Errorf("the helper ran %d turns, want 2: the first result joins the run that works (FR-038)", n)
	}
	if got := wake1979Record(t, r.rig.al, r.rig.parent.id).Generation; got != r.generation+1 {
		t.Errorf("helper generation %d at the end, want %d: no further revival", got, r.generation+1)
	}
	r.toldNothing(t, "after a hand-over to the working run")
	wake1979CopyGone(t, r.rig)
}

// The other result's run is finishing when the first result's run is refused.
func TestIsolationParentWake1979_RefusedRunStartsTheNextRound(t *testing.T) {
	r := wake1979UpToRefusal(t)
	r.releaseOther()
	wake1979Await(t, r.otherFinal.reached, "the second run's final answer")
	r.request.release()
	time.Sleep(wake1979Looks)
	if n := wake1979Consumed(t, r.rig.al, r.rig.parent.id, r.first); n != 0 {
		t.Errorf("the first result was marked used %d time(s) while the other run was finishing, want not yet", n)
	}
	r.toldNothing(t, "while the other run was finishing")
	r.otherFinal.release()
	r.used(t)
	wake1979EachUsedOnce(t, r.rig, r.turns, r.sent()...)
	if n := r.turns(r.rig.parent.id); n != 3 {
		t.Errorf("the helper ran %d turns, want 3: the first result starts the next round (FR-038)", n)
	}
	r.toldNothing(t, "after the next round")
	wake1979CopyGone(t, r.rig)
}

// The other result's run is over, the helper is not finished, and that run still
// holds the helper's turn slot when the waiting limit passes.
func TestIsolationParentWake1979_RefusedRunGivesUpAtTheLimit(t *testing.T) {
	// Registered first, so the limit is restored after the loop has stopped.
	saved := steeredWakeSettleLimit
	t.Cleanup(func() { steeredWakeSettleLimit = saved })
	const limit = time.Second
	steeredWakeSettleLimit = limit

	// Set before the rig starts; it holds nothing until the second run works.
	type slotHold struct {
		session string
		gate    *wake1979Gate
	}
	var held atomic.Pointer[slotHold]
	steeredSlotReleaseTestHook = func(id string) {
		if h := held.Load(); h != nil && h.session == id {
			h.gate.hold()
		}
	}

	r := wake1979UpToRefusal(t)
	// A third sub-helper keeps working, so the second run does not finish the
	// helper.
	wake1979ThirdChild(t, r.rig)
	// Created after the rig, so it lets the run go before the loop stops.
	slot := newWake1979Gate(t)
	held.Store(&slotHold{r.rig.parent.id, slot})
	r.releaseOther()
	r.otherFinal.release()
	wake1979Await(t, slot.reached, "the second run about to release its turn slot")
	rec := wake1979Record(t, r.rig.al, r.rig.parent.id)
	if rec.Terminal() || r.rig.al.getActiveTurnState(r.rig.parent.id) != nil ||
		!wake1979SlotHeld(r.rig.al, r.rig.parent.id) {
		t.Fatalf("setup: want the unfinished helper's turn over with the slot held, got %+v\n%s",
			rec, wake1979Diag(r.rig))
	}
	asked := time.Now()
	r.request.release()
	if !w1hWaitFor(t, wake1979Wait, "the waiting run request gives up", func() bool {
		return len(wake1979Errors(t, r.rig, r.first)) > 0
	}) {
		t.Fatalf("no notice to the helper's parent %s after the refusal although the waiting limit is %s\n%s",
			wake1979Wait, limit, wake1979Diag(r.rig))
	}
	if waited := time.Since(asked); waited < limit {
		t.Errorf("the run request gave up after %s, want not before the limit of %s", waited, limit)
	}
	time.Sleep(wake1979Quiet)
	if errs := wake1979Errors(t, r.rig, r.first); len(errs) != 1 {
		t.Errorf("the helper's parent was told %d time(s), want once: %q", len(errs), errs)
	}
	wake1979Saved(t, r.rig, r.first)
	if _, err := os.Lstat(r.rig.copyDir); err != nil {
		t.Errorf("the helper's copy is gone while its sub-helper's result waits (FR-038): %v", err)
	}

	// What happens once the slot is free is not this row's subject, except that
	// the copy stays as long as the result waits.
	slot.release()
	w1hWaitFor(t, wake1979Wait, "the helper is at rest", func() bool {
		return r.rig.al.getActiveTurnState(r.rig.parent.id) == nil && !wake1979SlotHeld(r.rig.al, r.rig.parent.id)
	})
	time.Sleep(wake1979Quiet)
	used := wake1979Consumed(t, r.rig.al, r.rig.parent.id, r.first)
	_, err := os.Lstat(r.rig.copyDir)
	if used == 0 && err != nil {
		t.Errorf("the helper's copy was removed although its sub-helper's result was never used (FR-038): %v", err)
	}
	t.Logf("after the finished run: first result used %d time(s), copy present %v, notices %d",
		used, err == nil, len(wake1979Errors(t, r.rig, r.first)))
}
