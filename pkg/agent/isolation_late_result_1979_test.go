//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 (#1979): a result of a
// helper's own sub-helper that reaches the helper after its run is over.
//
//   - The helper's copy was removed, or only part of it is left: nothing is
//     revived. The helper stays finished, the result is saved once and not
//     used, no round starts and the parent is told nothing new.
//   - That holds also when the copy is removed while the wake waits for the
//     helper's finishing run, and while a removal of the copy is under way.
//   - A helper whose copy is kept, or that has no copy of its own, is revived
//     and uses the result once.
//
// The helper of these rows has no sub-helper of its own running, so its run
// ends on its own. The result is then delivered as a delivery does it: stored
// in the helper's inbox and woken.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

const late1979Message = "sub-helper-1979-after-the-run"

func late1979Case(partly bool) string {
	if partly {
		return "copy partly removed"
	}
	return "copy removed"
}

// late1979Rig launches a helper of the person's session and holds it in its
// first model call; iso nil gives it no copy of its own.
func late1979Rig(t *testing.T, iso *steer.IsolationRequest) *wake1979Rig {
	t.Helper()
	_, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	pwWireRuntime(t, al)
	model := newWake1979Model()
	model.al = al
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	inst.Provider = model
	wake1979Run(t, al)
	rig := &wake1979Rig{al: al, model: model, log: plainReason1979Log(t)}
	rig.root = newTestSteeringSession(t, al, "ws-1")
	rig.releaseHelp = sync.OnceFunc(func() { close(model.parentGo) })
	t.Cleanup(rig.releaseHelp)
	rig.parent = wake1979Launch(t, al, rig.root, testDefaultAgentID, wake1979ParentTask, iso, nil)
	model.mu.Lock()
	model.parent = rig.parent.id
	model.mu.Unlock()
	refusal1979Dispatch(t, rig.parent)
	wake1979Await(t, model.parentEntered, "the helper's first model call")
	if iso != nil {
		rec := wake1979Record(t, al, rig.parent.id)
		if rec.Isolation == nil || !rec.Isolation.Bound() {
			t.Fatalf("setup: the helper has no bound copy: %+v", rec.Isolation)
		}
		rig.copyDir = rec.Isolation.Path
		model.mu.Lock()
		model.copyDir = rig.copyDir
		model.mu.Unlock()
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(wake1979Diag(rig))
		}
	})
	return rig
}

// late1979Isolated is late1979Rig with a copy of the project.
func late1979Isolated(t *testing.T) *wake1979Rig {
	t.Helper()
	return late1979Rig(t, &steer.IsolationRequest{Repo: "work/proj"})
}

// late1979Finished waits until the helper's run is over: completed, its
// finishing done and its turn slot free.
func late1979Finished(t *testing.T, rig *wake1979Rig) *session.LifecycleRecord {
	t.Helper()
	if !w1hWaitFor(t, wake1979Wait, "the helper's run is over", func() bool {
		rec := wake1979Record(t, rig.al, rig.parent.id)
		return rec.State == session.LifecycleCompleted && !isoHeld1979WindowOpen(rig.al, rig.parent.id) &&
			!wake1979SlotHeld(rig.al, rig.parent.id)
	}) {
		t.Fatalf("setup: the helper's run did not end: %+v", wake1979Record(t, rig.al, rig.parent.id))
	}
	return wake1979Record(t, rig.al, rig.parent.id)
}

// late1979FinishedKept runs the helper to its end with a change in its copy, so
// the copy is kept.
func late1979FinishedKept(t *testing.T, rig *wake1979Rig) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(rig.copyDir, "work-late1979.txt"), []byte("work"), 0o644); err != nil {
		t.Fatal(err)
	}
	rig.releaseHelp()
	if rec := late1979Finished(t, rig); rec.IsolationCopyRemoved != nil || rec.Isolation == nil || rec.Isolation.PartlyRemoved {
		t.Fatalf("setup: the changed copy is not kept: copy %+v, removed %+v", rec.Isolation, rec.IsolationCopyRemoved)
	}
}

// late1979Removed reports whether the record says the copy is removed, or
// only partly removed, as the case wants.
func late1979Removed(rec *session.LifecycleRecord, partly bool) bool {
	if partly {
		return rec.IsolationCopyRemoved == nil && rec.Isolation != nil && rec.Isolation.PartlyRemoved
	}
	return rec.IsolationCopyRemoved != nil
}

// late1979Messages is the ids of every message the helper sent its parent.
func late1979Messages(t *testing.T, rig *wake1979Rig) []string {
	t.Helper()
	messages := parentInbox1979(t, rig.al, rig.root, rig.parent.id)
	ids := make([]string, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, messageIDOf(m))
	}
	slices.Sort(ids)
	return ids
}

// late1979WantHandBackAndNoticeOnly asserts that the parent got one hand-back
// and one notice about the copy, and nothing else.
func late1979WantHandBackAndNoticeOnly(t *testing.T, ids []string) {
	t.Helper()
	finals, notices := 0, 0
	for _, id := range ids {
		switch {
		case strings.HasSuffix(id, ":final"):
			finals++
		case strings.HasSuffix(id, ":isolation"):
			notices++
		}
	}
	if len(ids) != 2 || finals != 1 || notices != 1 {
		t.Errorf("the parent was told %q; want one hand-back and one notice about the copy, nothing else", ids)
	}
}

// late1979Deliver stores the sub-helper's result in the helper's inbox and
// wakes the helper. A wake that reports an error ends the test: a row that
// expects nothing to start must not pass because nothing was woken.
func late1979Deliver(t *testing.T, rig *wake1979Rig) {
	t.Helper()
	msg := isoHeld1979SubMessage(t, late1979Message)
	appended, err := rig.al.GetMessageInboxStore().Append(rig.parent.id, msg)
	if err != nil || !appended.Accepted {
		t.Fatalf("setup: store the result in the helper's inbox: %+v, %v", appended, err)
	}
	res, err := rig.al.WakeSession(context.Background(), rig.parent.id, "finished", late1979Message, deliverySummary(msg))
	if err != nil {
		t.Fatalf("setup: wake the helper for the result: outcome=%v disposition=%q: %v",
			res.Outcome, res.Disposition, err)
	}
	t.Logf("WakeSession: outcome=%v disposition=%q", res.Outcome, res.Disposition)
}

// late1979Handled waits until the wake of the result is done, then a moment
// longer for anything it might still start.
func late1979Handled(t *testing.T, rig *wake1979Rig) {
	t.Helper()
	if !w1hWaitFor(t, wake1979Wait, "the wake is done", func() bool { return !wake1979Pending(rig, late1979Message) }) {
		t.Errorf("the wake of the result is still pending")
	}
	time.Sleep(wake1979Quiet)
}

// late1979Stored counts the helper's inbox entries of the result.
func late1979Stored(t *testing.T, rig *wake1979Rig) int {
	t.Helper()
	entries, err := rig.al.GetMessageInboxStore().Entries(rig.parent.id)
	if err != nil {
		t.Fatalf("read the helper's inbox: %v", err)
	}
	n := 0
	for _, e := range entries {
		if e.Kind == session.InboxEntryMessage && e.Message != nil && messageIDOf(*e.Message) == late1979Message {
			n++
		}
	}
	return n
}

// late1979WantNotRevived asserts that the result started nothing: the helper
// stays finished, the result is saved once and not used, and the helper's
// model was called once.
func late1979WantNotRevived(t *testing.T, rig *wake1979Rig) {
	t.Helper()
	rec := wake1979Record(t, rig.al, rig.parent.id)
	if rec.State != session.LifecycleCompleted || rec.Generation != rig.parent.generation {
		t.Errorf("the helper is %s at generation %d; want it finished at generation %d and not revived",
			rec.State, rec.Generation, rig.parent.generation)
	}
	if n := len(rig.model.parentCalls()); n != 1 {
		t.Errorf("the helper's model was called %d times, want once", n)
	}
	if n := late1979Stored(t, rig); n != 1 {
		t.Errorf("the result is stored %d times, want once", n)
	}
	acked, err := deliverEntryIsAcked(rig.al.GetMessageInboxStore(), rig.parent.id, "", late1979Message)
	if err != nil {
		t.Fatalf("read the acknowledgement of the result: %v", err)
	}
	if used := wake1979Consumed(t, rig.al, rig.parent.id, late1979Message); acked || used != 0 {
		t.Errorf("the result is acknowledged %v and used %d time(s); want it saved and not used", acked, used)
	}
	isoInput1979SavedOnce(t, rig.al, rig.parent.id, "after the wake")
}

// late1979WantCopyGone asserts that the record still says the copy is removed,
// or partly removed, and that a removed folder stays away.
func late1979WantCopyGone(t *testing.T, rig *wake1979Rig, partly bool) {
	t.Helper()
	rec := wake1979Record(t, rig.al, rig.parent.id)
	if rec.Generation == rig.parent.generation && !late1979Removed(rec, partly) {
		t.Errorf("the record of the copy changed: copy %+v, removed %+v", rec.Isolation, rec.IsolationCopyRemoved)
	}
	if !partly {
		if _, err := os.Lstat(rig.copyDir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the removed copy folder %s is there again (%v)", rig.copyDir, err)
		}
	}
}

// late1979WantUsedOnce asserts that one next round got the result once and that
// it is marked used once.
func late1979WantUsedOnce(t *testing.T, rig *wake1979Rig, call wake1979Call) {
	t.Helper()
	if n := strings.Count(call.text, isoInput1979Result); n != 1 {
		t.Errorf("the next round's input carries the result %d times, want once:\n%s", n, call.text)
	}
	if !w1hWaitFor(t, wake1979Wait, "the result is marked used", func() bool {
		acked, err := deliverEntryIsAcked(rig.al.GetMessageInboxStore(), rig.parent.id, "", late1979Message)
		return err == nil && acked
	}) {
		t.Errorf("the result is not acknowledged after the next round")
	}
	wake1979NoMoreTurns(t, rig, 2)
	if n := wake1979Consumed(t, rig.al, rig.parent.id, late1979Message); n != 1 {
		t.Errorf("the result is marked used %d times, want once", n)
	}
}

func TestIsolationLateResult1979_GoneCopyIsNotRevived(t *testing.T) {
	for _, partly := range []bool{false, true} {
		t.Run(late1979Case(partly), func(t *testing.T) {
			wake1979Hooks(t)
			rig := late1979Isolated(t)
			if partly {
				isoHeld1979Stick(t, rig.copyDir)
			}
			rig.releaseHelp()
			if rec := late1979Finished(t, rig); !late1979Removed(rec, partly) {
				t.Fatalf("setup: the record does not say the %s: copy %+v, removed %+v",
					late1979Case(partly), rec.Isolation, rec.IsolationCopyRemoved)
			}
			told := late1979Messages(t, rig)
			late1979WantHandBackAndNoticeOnly(t, told)
			left := isoInput1979Folder(t, rig.copyDir)

			late1979Deliver(t, rig)
			late1979Handled(t, rig)

			late1979WantNotRevived(t, rig)
			late1979WantCopyGone(t, rig, partly)
			if after := late1979Messages(t, rig); !slices.Equal(after, told) {
				t.Errorf("the parent was told something new: %q, before the result %q", after, told)
			}
			if after := isoInput1979Folder(t, rig.copyDir); !slices.Equal(after, left) {
				t.Errorf("what is left of the copy changed: %q, before the result %q", after, left)
			}
		})
	}
}

// The result arrives while the copy is still there; the finishing run removes it
// while the wake waits. The wake has to look again before it revives anything.
func TestIsolationLateResult1979_CopyRemovedWhileTheWakeWaits(t *testing.T) {
	for _, partly := range []bool{false, true} {
		t.Run(late1979Case(partly), func(t *testing.T) {
			wake1979Hooks(t)
			t.Cleanup(func() { isolationCopyRemovingTestHook = nil })
			rig := late1979Isolated(t)
			if partly {
				isoHeld1979Stick(t, rig.copyDir)
			}
			removal := newWake1979Gate(t)
			isolationCopyRemovingTestHook = func(id string) {
				if id == rig.parent.id {
					removal.hold()
				}
			}
			waiting := wake1979Waiting(rig.parent.id)
			rig.releaseHelp()
			wake1979Await(t, removal.reached, "the finishing run, before it removes the copy")

			late1979Deliver(t, rig)
			wake1979Await(t, waiting, "the wake of the result waits for the finishing run")
			if _, err := os.Lstat(filepath.Join(rig.copyDir, ".git")); err != nil {
				t.Fatalf("setup: the copy is gone before the removal was let go: %v", err)
			}
			removal.release()
			late1979Handled(t, rig)
			if !w1hWaitFor(t, wake1979Wait, "the helper's runs are over", func() bool {
				return !isoHeld1979WindowOpen(rig.al, rig.parent.id) && !wake1979SlotHeld(rig.al, rig.parent.id)
			}) {
				t.Errorf("a run of the helper is still going")
			}

			late1979WantNotRevived(t, rig)
			late1979WantCopyGone(t, rig, partly)
			// Nothing about the result reaches the parent.
			late1979WantHandBackAndNoticeOnly(t, late1979Messages(t, rig))
		})
	}
}

// A removal of the copy is under way when the wake is about to revive the
// helper: the product refuses every revival until it is over, so the result
// starts nothing and stays saved.
func TestIsolationLateResult1979_RemovalUnderWayIsNotRevived(t *testing.T) {
	wake1979Hooks(t)
	t.Cleanup(func() { steeredWakeSettleLoadedTestHook = nil })
	rig := late1979Isolated(t)
	late1979FinishedKept(t, rig)
	told := late1979Messages(t, rig)
	left := isoInput1979Folder(t, rig.copyDir)

	// The mark is the one a removal sets. It goes on at the wake's first look
	// at the finished helper and stays until the wake is done.
	marked := make(chan copyRemovalDecision, 1)
	var once sync.Once
	steeredWakeSettleLoadedTestHook = func(id, _ string) {
		if id != rig.parent.id || wake1979SlotHeld(rig.al, id) {
			return
		}
		once.Do(func() { marked <- rig.al.steering.markCopyRemoval(id, "done") })
	}
	t.Cleanup(func() { rig.al.steering.clearCopyRemoval(rig.parent.id) })

	late1979Deliver(t, rig)
	select {
	case decision := <-marked:
		if decision != copyRemovalMarked {
			t.Fatalf("setup: the removal mark was not set: %v", decision)
		}
	case <-time.After(wake1979Wait):
		t.Errorf("the wake of the result never looked at the finished helper")
	}
	late1979Handled(t, rig)
	rig.al.steering.clearCopyRemoval(rig.parent.id)

	late1979WantNotRevived(t, rig)
	if rec := wake1979Record(t, rig.al, rig.parent.id); rec.Generation == rig.parent.generation &&
		(rec.IsolationCopyRemoved != nil || rec.Isolation == nil || rec.Isolation.PartlyRemoved) {
		t.Errorf("the record of the kept copy changed: copy %+v, removed %+v", rec.Isolation, rec.IsolationCopyRemoved)
	}
	if after := late1979Messages(t, rig); !slices.Equal(after, told) {
		t.Errorf("the parent was told something new: %q, before the result %q", after, told)
	}
	if after := isoInput1979Folder(t, rig.copyDir); !slices.Equal(after, left) {
		t.Errorf("the kept copy changed: %q, before the result %q", after, left)
	}
}

func TestIsolationLateResult1979_KeptCopyIsRevived(t *testing.T) {
	wake1979Hooks(t)
	rig := late1979Isolated(t)
	late1979FinishedKept(t, rig)

	late1979Deliver(t, rig)
	next := wake1979NextTurnStarted(t, rig, "after the helper finished with its copy kept")

	if next.dir != rig.copyDir || !next.copyThere || next.markedRemoved {
		t.Errorf("the next round ran in %q (copy there %v, marked removed %v); want the kept copy %s",
			next.dir, next.copyThere, next.markedRemoved, rig.copyDir)
	}
	late1979WantUsedOnce(t, rig, next)
}

func TestIsolationLateResult1979_HelperWithoutCopyIsRevived(t *testing.T) {
	wake1979Hooks(t)
	rig := late1979Rig(t, nil)
	rig.releaseHelp()
	if rec := late1979Finished(t, rig); rec.Isolation != nil || rec.IsolationCopyRemoved != nil {
		t.Fatalf("setup: the helper has a copy: %+v", rec)
	}

	late1979Deliver(t, rig)
	next := wake1979NextTurnStarted(t, rig, "after the helper without a copy finished")

	late1979WantUsedOnce(t, rig, next)
}
