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
//     told once, the result stays saved and unused and the copy is kept;
//   - ending just as it is looked for (the record still says running, and
//     there is no turn and no held slot): one such look does not refuse. The
//     request waits about 50ms and asks for a run once more, and the result is
//     used once: when the helper has finished it is revived for it, and when
//     the helper only waits for a sub-helper of its own it goes on waiting.
//
// A wake delivered over the message bus whose one more try is refused as well,
// with nothing to act on at the second look either, tells the helper's parent
// once and leaves the result saved.
//
// A result is used at most once and the helper never runs two turns at once.
// A helper driven by an external program keeps its program conversation held
// while its results wait in a queued run.
//
// Needs the test seams steeredWakeBeforeAdmissionTestHook and
// steeredWakeSettleLoadedTestHook and the waiting limit steeredWakeSettleLimit.

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner/runnertest"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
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
	// The run that took the result up may answer: its final is not held here.
	r.otherFinal.release()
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

	// Once the slot is free, the result is used at most once; the copy stays
	// while the result waits, and is there in every turn that gets it (FR-038).
	slot.release()
	if !w1hWaitFor(t, wake1979Wait, "the helper is at rest", func() bool {
		return r.rig.al.getActiveTurnState(r.rig.parent.id) == nil && !wake1979SlotHeld(r.rig.al, r.rig.parent.id)
	}) {
		t.Errorf("the helper is still running after its turn slot was freed\n%s", wake1979Diag(r.rig))
	}
	time.Sleep(wake1979Quiet)
	used := wake1979Consumed(t, r.rig.al, r.rig.parent.id, r.first)
	if used > 1 {
		t.Errorf("the first result is marked used %d times, want at most once", used)
	}
	turns := 0
	for _, call := range r.rig.model.parentCalls() {
		n := strings.Count(call.text, wake1979Result)
		if n == 0 {
			continue
		}
		turns++
		if n > 1 {
			t.Errorf("one turn's input carries the first result %d times, want at most once", n)
		}
		if !call.copyThere || call.markedRemoved {
			t.Errorf("a turn got the first result without the helper's copy (copy there %v, marked removed %v)",
				call.copyThere, call.markedRemoved)
		}
	}
	if used > 0 && turns == 0 {
		t.Errorf("the first result is marked used but no turn got it")
	}
	_, err := os.Lstat(r.rig.copyDir)
	if used == 0 && err != nil {
		t.Errorf("the helper's copy was removed although its sub-helper's result was never used (FR-038): %v", err)
	}
	t.Logf("after the finished run: first result used %d time(s) in %d turn(s), copy present %v, notices %d",
		used, turns, err == nil, len(wake1979Errors(t, r.rig, r.first)))
}

// wake1979Looked records a run request's looks at the helper.
type wake1979Looked struct {
	mu     sync.Mutex
	starts []time.Time // when each look reached the seam
	went   time.Time   // when the first look went on
	over   bool        // the other run was over before the first look went on
}

func (l *wake1979Looked) seen() (starts []time.Time, went time.Time, over bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.starts), l.went, l.over
}

// endingTheOtherRun is the seam's body: at the first look of the first result's
// request, after it read the helper's record, the other run goes on to its end.
func (l *wake1979Looked) endingTheOtherRun(r *wake1979Refused, unfinished bool) func(id, messageID string) {
	al, helper, first := r.rig.al, r.rig.parent.id, r.first
	return func(id, messageID string) {
		if id != helper || messageID != first {
			return
		}
		l.mu.Lock()
		l.starts = append(l.starts, time.Now())
		n := len(l.starts)
		l.mu.Unlock()
		if n != 1 {
			return
		}
		r.releaseOther()
		r.otherFinal.release()
		over := false
		for end := time.Now().Add(wake1979Wait); !over && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			rec, err := al.GetSessionLifecycleStore().Load(helper)
			over = err == nil && al.getActiveTurnState(helper) == nil && !wake1979SlotHeld(al, helper) &&
				(rec.State == session.LifecycleCompleted) != unfinished
		}
		l.mu.Lock()
		l.over, l.went = over, time.Now()
		l.mu.Unlock()
	}
}

// wake1979LaterTries notes when the first result's request asks for a run again
// from now on; the body already set at the seam still runs.
func wake1979LaterTries(r *wake1979Refused) func() []time.Time {
	var mu sync.Mutex
	var at []time.Time
	helper, first, before := r.rig.parent.id, r.first, steeredWakeBeforeAdmissionTestHook
	steeredWakeBeforeAdmissionTestHook = func(id, messageID string) {
		if id == helper && messageID == first {
			mu.Lock()
			at = append(at, time.Now())
			mu.Unlock()
		}
		before(id, messageID)
	}
	return func() []time.Time {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(at)
	}
}

// The other result's run ends just as the first result's refused request looks
// for it: the record it read still says running, and there is no turn and no
// held slot.
func TestIsolationParentWake1979_RefusedRunLooksAgainWhenTheOtherRunEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		// A third sub-helper keeps working, so the other run does not finish the
		// helper: the helper waits for it after that run.
		unfinished bool
	}{
		{name: "the_other_run_finishes_the_helper"},
		{name: "the_other_run_leaves_the_helper_unfinished", unfinished: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Set before the rig starts; it does nothing until the row is ready.
			var onLook atomic.Pointer[func(id, messageID string)]
			t.Cleanup(func() { steeredWakeSettleLoadedTestHook = nil })
			steeredWakeSettleLoadedTestHook = func(id, messageID string) {
				if look := onLook.Load(); look != nil {
					(*look)(id, messageID)
				}
			}
			r := wake1979UpToRefusal(t)
			var third gitdir1979Child
			var releaseThird func()
			if tc.unfinished {
				third, releaseThird = wake1979ThirdChild(t, r.rig)
			}
			looks := &wake1979Looked{}
			look := looks.endingTheOtherRun(r, tc.unfinished)
			onLook.Store(&look)
			laterTries := wake1979LaterTries(r)

			r.request.release()
			if !w1hWaitFor(t, wake1979Wait, "the first result's request is done", func() bool {
				return !wake1979Pending(r.rig, r.first)
			}) {
				t.Fatalf("setup: the first result's request did not return\n%s", wake1979Diag(r.rig))
			}
			starts, went, over := looks.seen()
			if len(starts) == 0 || !over {
				t.Fatalf("setup: the other run did not end inside the first look (looks %d, over %v)\n%s",
					len(starts), over, wake1979Diag(r.rig))
			}
			if tc.unfinished {
				r.used(t)
				wake1979EachUsedOnce(t, r.rig, r.turns, r.sent()...)
				switch at := laterTries(); {
				case len(at) != 1:
					t.Errorf("after the first look the request asked for a run %d time(s), want once more", len(at))
				case at[0].Sub(went) < 40*time.Millisecond:
					t.Errorf("the next try came %s after the first look, want after a wait of about 50ms", at[0].Sub(went))
				}
				if n := r.turns(r.rig.parent.id); n != 3 {
					t.Errorf("the helper ran %d turns, want 3: the first result gets a run of its own (FR-038)", n)
				}
				r.toldNothing(t, "after the next try")

				// The helper goes on waiting for its own sub-helper.
				rec := wake1979Record(t, r.rig.al, r.rig.parent.id)
				if rec.State == session.LifecycleCompleted || rec.State == session.LifecycleFailed || rec.Stopped() {
					t.Errorf("helper state %s while its sub-helper still works, want it waiting", rec.State)
				}
				if _, err := os.Lstat(r.rig.copyDir); err != nil {
					t.Errorf("the helper's copy is gone while it waits for its sub-helper (FR-038): %v", err)
				}
				releaseThird()
				thirdID := wake1979MessageFrom(t, r.rig, third, wake1979Result3)
				wake1979CopyGone(t, r.rig)
				if n := wake1979Consumed(t, r.rig.al, r.rig.parent.id, thirdID); n != 1 {
					t.Errorf("the sub-helper's result was marked used %d time(s), want once", n)
				}
				r.toldNothing(t, "after the helper finished")
				return
			}
			switch {
			case len(starts) < 2:
				t.Errorf("the request looked %d time(s), want it to wait and look again", len(starts))
			case starts[1].Sub(went) < 40*time.Millisecond:
				t.Errorf("the second look came %s after the first, want after a wait of about 50ms", starts[1].Sub(went))
			}
			r.used(t)
			wake1979EachUsedOnce(t, r.rig, r.turns, r.sent()...)
			r.toldNothing(t, "after the other run ended between two looks")
			if !w1hWaitFor(t, wake1979Wait, "the next answer reaches the parent", func() bool {
				return len(wake1979Finals(t, r.rig)) == 3
			}) {
				t.Errorf("the helper's parent has %d answers of the helper, want 3, the last after the first "+
					"result was used: %q", len(wake1979Finals(t, r.rig)), wake1979Told(t, r.rig))
			}
			wake1979CopyGone(t, r.rig)
		})
	}
}

// wake1979FinishedExternalHelper is a finished helper driven by an external
// program whose conversation is still retained.
func wake1979FinishedExternalHelper(t *testing.T, al *AgentLoop) (string, *externalCLIRunSession) {
	t.Helper()
	parent := newTestSteeringSession(t, al, adr093Workspace)
	adr093Persist(t, al, adr093Record(parent, 1, session.LifecycleRunning))
	helper := newTestSteeringSession(t, al, adr093Workspace)
	if err := al.GetSessionStore().SetMeta(helper, session.MetaPatch{ParentSessionID: &parent}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	adr093Persist(t, al, &session.LifecycleRecord{
		SessionID: helper, Generation: 1, State: session.LifecycleCompleted,
		OwnerScopeKind: session.OwnerScopeHuman,
		SteeredBy:      &session.SteeredBy{SteeringSessionID: parent, RootSessionID: parent},
		WorkspaceID:    adr093Workspace, AgentID: testDefaultAgentID,
		Origin: &session.Origin{Kind: session.OriginKindDelegate, CallID: "call-wake1979-external"},
		Is3P:   true, ExternalRunStarted: true,
	})
	sess := al.externalRunSession(helper)
	sess.mu.Lock()
	sess.started, sess.driver = true, runnertest.NewFakeRunner()
	sess.mu.Unlock()
	return helper, sess
}

// wake1979QueuedWith reports whether the queued run of id has the result.
func wake1979QueuedWith(al *AgentLoop, id, messageID string) bool {
	gate := al.steerAdmission()
	gate.mu.Lock()
	defer gate.mu.Unlock()
	for _, entry := range gate.queue {
		if entry.sessionID == id && queuedSteeringWake(entry.wakeInputs, messageID) != nil {
			return true
		}
	}
	return false
}

// A finished helper driven by an external program is revived for a saved result
// while every run slot is taken, and another result's request queues its run
// first. The first result joins that queued run, and the program conversation
// the run has to resume stays held.
func TestIsolationParentWake1979_QueuedRevivalKeepsTheExternalConversation(t *testing.T) {
	t.Cleanup(func() { steeredWakeBeforeAdmissionTestHook = nil })
	al, cleanup := newSteerAL(t)
	t.Cleanup(cleanup)
	wireSteerCompletionDeps(t, al)
	helper, sess := wake1979FinishedExternalHelper(t, al)
	for _, from := range []string{"first", "second"} {
		message := pauseHandbackMessage(t, "sub-helper-"+from, "wake-"+from)
		if _, err := al.GetMessageInboxStore().Append(helper, message); err != nil {
			t.Fatalf("setup: save the %s result: %v", from, err)
		}
	}
	request := func(messageID string, generation int) error {
		_, err := al.processSteeredSystemWake(context.Background(), bus.InboundMessage{
			Channel: "system", AsyncOriginAgentID: testDefaultAgentID, AsyncTranscriptSessionID: helper,
			Content: "sub-helper result",
			Metadata: map[string]string{
				"steer_message_id": messageID, "steer_generation": strconv.Itoa(generation),
			},
		})
		return err
	}
	// The other helper that takes the only run slot; its entry goes before the loop closes.
	const other = "wake1979-another-helper"
	gate := al.steerAdmission()
	t.Cleanup(func() {
		gate.mu.Lock()
		defer gate.mu.Unlock()
		delete(gate.active, other)
	})
	var once sync.Once
	var queued bool
	var queuedErr error
	steeredWakeBeforeAdmissionTestHook = func(id, messageID string) {
		if id != helper || messageID != "wake-first" {
			return
		}
		rec, err := al.GetSessionLifecycleStore().Load(id)
		if err != nil || rec.Generation == 1 {
			return // not revived yet
		}
		once.Do(func() {
			// Every run slot is taken, and the second result's request queues the
			// revived helper's run before the first one's request asks for it.
			gate.mu.Lock()
			gate.resolveCapDetail, gate.resolveCap = nil, func() int { return 1 }
			gate.active[other] = steerQueueEntry{sessionID: other}
			gate.mu.Unlock()
			queued, queuedErr = true, request("wake-second", rec.Generation)
		})
	}

	if err := request("wake-first", 1); err != nil {
		t.Fatalf("setup: the first result's request: %v", err)
	}
	rec := wake1979Record(t, al, helper)
	if !queued || queuedErr != nil || rec.Generation != 2 || rec.State != session.LifecycleQueued ||
		!wake1979QueuedWith(al, helper, "wake-second") {
		t.Fatalf("setup: want the helper revived once and its run queued by the second result, "+
			"got queued %v, error %v, record %+v", queued, queuedErr, rec)
	}
	if !wake1979QueuedWith(al, helper, "wake-first") {
		t.Errorf("the first result did not join the queued run")
	}
	al.releaseExternalRunIfIdle(helper)
	if !driverRetained(sess) {
		t.Errorf("the helper's program conversation was let go while its results wait in the queued run (FR-038)")
	}
	sess.mu.Lock()
	holds := 0
	for hold := range sess.reservations {
		if hold.gen == rec.Generation {
			holds++
		}
	}
	sess.mu.Unlock()
	if holds == 0 {
		t.Errorf("nothing holds the program conversation for the queued run of generation %d", rec.Generation)
	}
}

// A wake delivered over the message bus is refused, finds nothing to act on,
// asks for a run once more, is refused again and finds nothing to act on again:
// the helper's parent is told once and the result stays saved. Each refusal
// comes from stamping the helper's record with another run's identity just
// before the request asks for its own, as if another run had come and gone.
func TestIsolationParentWake1979_BusWakeRefusedTwiceTellsTheParentOnce(t *testing.T) {
	wake1979Hooks(t)
	// Registered before the rig, so it runs after the loop has stopped.
	t.Cleanup(func() { steeredWakeSettleLoadedTestHook, steeredWakeBeforeAdmissionTestHook = nil, nil })
	rig := newWake1979Rig(t, false)
	al, helper := rig.al, rig.parent.id
	// The helper's turn ends while its sub-helper still works.
	rig.releaseHelp()
	if !w1hWaitFor(t, wake1979Wait, "the helper's turn is over", func() bool {
		return al.getActiveTurnState(helper) == nil && !wake1979SlotHeld(al, helper)
	}) {
		t.Fatalf("setup: the helper's turn did not end\n%s", wake1979Diag(rig))
	}
	if state := wake1979Record(t, al, helper).State; state != session.LifecycleRunning {
		t.Fatalf("setup: helper state %s, want it running while its sub-helper works", state)
	}
	const result = "wake1979-bus-result"
	if _, err := al.GetMessageInboxStore().Append(helper,
		pauseHandbackMessage(t, rig.child.id, result)); err != nil {
		t.Fatalf("setup: save the result: %v", err)
	}
	var looks, asked atomic.Int32
	steeredWakeSettleLoadedTestHook = func(id, messageID string) {
		if id == helper && messageID == result {
			looks.Add(1)
		}
	}
	steeredWakeBeforeAdmissionTestHook = func(id, messageID string) {
		if id != helper || messageID != result {
			return
		}
		other := "wake1979-other-run-" + strconv.Itoa(int(asked.Add(1)))
		if err := al.GetSessionLifecycleStore().Mutate(id, func(rec *session.LifecycleRecord) error {
			rec.ExecutionID = &session.ExecutionIdentity{RunID: other, BootSeq: al.bootEpochFor()}
			return nil
		}); err != nil {
			t.Errorf("setup: record the other run: %v", err)
		}
	}

	rec := wake1979Record(t, al, helper)
	_, err := al.processSystemMessage(context.Background(), bus.InboundMessage{
		Channel: "system", AsyncOriginAgentID: rec.AgentID, AsyncTranscriptSessionID: helper,
		Content: "sub-helper result",
		Metadata: map[string]string{
			"steer_message_id": result, "steer_generation": strconv.Itoa(rec.Generation),
		},
	})
	t.Logf("the refused wake returned: %v", err)
	if l, a := looks.Load(), asked.Load(); l != 2 || a != 2 {
		t.Errorf("the request looked %d time(s) and asked for a run %d time(s), want 2 and 2", l, a)
	}
	time.Sleep(wake1979Quiet)
	if errs := wake1979Errors(t, rig, result); len(errs) != 1 {
		t.Errorf("the helper's parent was told %d time(s) that the result could not be consumed, want exactly once: %q",
			len(errs), errs)
	}
	wake1979Saved(t, rig, result)
}
