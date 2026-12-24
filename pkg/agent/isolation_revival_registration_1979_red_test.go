//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 (#1979): a revival is
// counted directly before it saves its instruction, and while it is counted the
// run end step does not remove the helper's clean copy; it takes the same path
// as when accepted input keeps the copy. A counted revival that then fails
// before the next round begins leaves the copy there, recorded for the helper
// and named to the parent, with the finished round's outcome recorded and its
// final answer delivered once. Of two revivals under way, the first one ending
// does not release the second.
//
// Each revival is held through the revivalRegisteredTestHook seam, called after
// the revival is counted and before it saves the instruction. The run end step
// is held by a git stand-in before it decides about the copy. No case depends on
// timing.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// isoReg1979Held is a helper whose round ended clean, with its run end step
// held while it checks the copy.
type isoReg1979Held struct {
	*isoLate1979
	parentID string
	decide   func() // lets the run end step go on
}

func isoReg1979Hold(t *testing.T) *isoReg1979Held {
	t.Helper()
	f := newIsoLate1979(t)
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al)) // as the gateway does at boot
	parentID := f.record(t).SteeringSessionID()
	entered, release := isoLate1979CheckGate(t, f.copyDir)
	f.provider.free()
	if !w1hWaitFor(t, isoLate1979Wait, "the end-of-copy check reads the copy", entered) {
		t.Fatal("setup: the end-of-copy check never read the copy")
	}
	f.awaitCommitted(t)
	return &isoReg1979Held{isoLate1979: f, parentID: parentID, decide: release}
}

// resume returns a parent's resume of the helper with a new instruction.
func (h *isoReg1979Held) resume(t *testing.T) func() isoMark1979Answer {
	t.Helper()
	return isoEarly1979Tool(t, h.al, h.parentID,
		map[string]any{"action": "resume", "session_id": h.childID, "text": isoMark1979Message})
}

// told returns what the parent's inbox holds from the helper: the hand-back
// results, and every text including the notices.
func (h *isoReg1979Held) told(t *testing.T) (results, all []string) {
	t.Helper()
	entries, err := h.al.GetMessageInboxStore().Entries(h.parentID)
	if err != nil {
		t.Fatalf("read the parent's inbox: %v", err)
	}
	for _, e := range entries {
		if e.Kind != session.InboxEntryMessage || e.Message == nil {
			continue
		}
		kind, err := e.Message.Discriminator()
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "handback":
			if body, err := e.Message.AsSessionMessageHandback(); err != nil {
				t.Fatal(err)
			} else if body.SessionId == h.childID {
				results, all = append(results, body.ResultSoFar), append(all, body.ResultSoFar)
			}
		case "error":
			if body, err := e.Message.AsSessionMessageError(); err != nil {
				t.Fatal(err)
			} else if body.SessionId == h.childID {
				all = append(all, body.Text)
			}
		}
	}
	return results, all
}

// awaitResult waits until the finished round's result reaches the parent,
// which is after the run end step decided about the copy.
func (h *isoReg1979Held) awaitResult(t *testing.T) {
	t.Helper()
	if !w1hWaitFor(t, isoLate1979Wait, "the finished round's result reaches the parent", func() bool {
		results, _ := h.told(t)
		return len(results) > 0
	}) {
		t.Fatalf("the finished round's result never reached the parent (record: %+v)", h.record(t))
	}
}

// copyThere checks that the copy is there and not recorded as removed.
func (h *isoReg1979Held) copyThere(t *testing.T, when string) bool {
	t.Helper()
	_, statErr := os.Lstat(filepath.Join(h.copyDir, ".git"))
	rec := h.record(t)
	if statErr == nil && rec.IsolationCopyRemoved == nil {
		return true
	}
	t.Errorf("%s: the copy is gone or recorded removed (folder: %v, marker: %+v)", when, statErr, rec.IsolationCopyRemoved)
	return false
}

// kept checks the finished round: its outcome is recorded, the copy stays
// recorded for the helper and named in the parent's status, nothing claims a
// removal, and the final answer reached the parent once.
func (h *isoReg1979Held) kept(t *testing.T) {
	t.Helper()
	rec := h.record(t)
	c := rec.Isolation
	if rec.State != session.LifecycleCompleted || rec.Generation != 1 || c == nil || !c.Bound() || c.Survivor() || c.Path != h.copyDir {
		t.Errorf("the finished round is %s at generation %d with copy %+v; want completed at generation 1 with the copy at %s recorded",
			rec.State, rec.Generation, c, h.copyDir)
	}
	status := isoEarly1979Tool(t, h.al, h.parentID, map[string]any{"action": "status", "session_id": h.childID})()
	if status.refused || !strings.Contains(status.text, h.copyDir) {
		t.Errorf("the parent's status does not name the kept folder %s: %q", h.copyDir, status.text)
	}
	results, all := h.told(t)
	answers := 0
	for _, s := range results {
		answers += strings.Count(s, "first answer")
	}
	if answers != 1 {
		t.Errorf("the final answer reached the parent %d times, want once:\n%s", answers, strings.Join(results, "\n"))
	}
	for _, s := range append(all, status.text) {
		if strings.Contains(s, "copy was removed") || strings.Contains(s, "were removed") {
			t.Errorf("the copy is kept, but the parent is told it was removed: %q", s)
		}
	}
}

// isoReg1979Revivals holds each revival of the helper where it is counted, one
// gate per revival in the order they arrive.
type isoReg1979Revivals struct {
	arrived atomic.Int32
	open    []func()
	running sync.WaitGroup
}

func isoReg1979HoldRevivals(t *testing.T, childID string, n int) *isoReg1979Revivals {
	t.Helper()
	r := &isoReg1979Revivals{}
	t.Cleanup(r.running.Wait) // runs after the gates below are opened
	gates := make([]chan struct{}, n)
	for i := range gates {
		gate := make(chan struct{})
		gates[i] = gate
		r.open = append(r.open, sync.OnceFunc(func() { close(gate) }))
		t.Cleanup(r.open[i])
	}
	revivalRegisteredTestHook = func(id string) {
		if id != childID {
			return
		}
		if i := int(r.arrived.Add(1)) - 1; i < len(gates) {
			<-gates[i]
		}
	}
	return r
}

// start sends revival number i (from 0) and returns once it is held.
func (r *isoReg1979Revivals) start(t *testing.T, i int, call func() isoMark1979Answer) <-chan isoMark1979Answer {
	t.Helper()
	answered := make(chan isoMark1979Answer, 1)
	r.running.Add(1)
	go func() {
		defer r.running.Done()
		answered <- call()
	}()
	w1hWaitFor(t, isoLate1979Wait, "the revival is held where it is counted",
		func() bool { return int(r.arrived.Load()) > i || len(answered) == 1 })
	if int(r.arrived.Load()) <= i {
		select {
		case got := <-answered:
			t.Fatalf("BLOCKED: the revival ended without reaching revivalRegisteredTestHook (%q); required by #1979: "+
				"count the revival, call the hook, then save the instruction", got.text)
		default:
			t.Fatal("setup: the revival neither reached revivalRegisteredTestHook nor gave an answer")
		}
	}
	return answered
}

func isoReg1979Answered(t *testing.T, answered <-chan isoMark1979Answer) isoMark1979Answer {
	t.Helper()
	select {
	case got := <-answered:
		return got
	case <-time.After(isoLate1979Wait):
		t.Fatal("the revival never ended")
		return isoMark1979Answer{}
	}
}

// isoReg1979BreakChat makes every write to the helper's chat fail until the
// returned restore is called: the chat file is set aside and a folder stands in
// its place, which fails for every user, root included.
func isoReg1979BreakChat(t *testing.T, al *AgentLoop, childID string) (restore func()) {
	t.Helper()
	store := al.ResolveSessionStore(childID)
	path := filepath.Join(store.BaseDir(), childID, "transcript.jsonl")
	if err := os.Rename(path, path+".aside"); err != nil {
		t.Fatalf("setup: set the chat file aside: %v", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("setup: put a folder in the chat file's place: %v", err)
	}
	restore = sync.OnceFunc(func() {
		if err := os.Rename(path, path+".blocked"); err != nil {
			t.Errorf("move the folder out of the way: %v", err)
		}
		if err := os.Rename(path+".aside", path); err != nil {
			t.Errorf("put the chat file back: %v", err)
		}
	})
	t.Cleanup(restore)
	probe := session.TranscriptEntry{Role: "user", Content: "probe 1979", Timestamp: time.Now().UTC()}
	if err := store.AppendTranscriptStrict(childID, probe); err == nil {
		t.Fatal("setup: the helper's chat still accepts writes, so the revival cannot be made to fail")
	}
	return restore
}

func TestIsolationCountedRevivalThatFailsKeepsCopy(t *testing.T) {
	// Registered before the helper fixture, so it runs after the loop closed.
	t.Cleanup(func() { revivalRegisteredTestHook = nil })
	h := isoReg1979Hold(t)
	held := isoReg1979HoldRevivals(t, h.childID, 1)
	answered := held.start(t, 0, h.resume(t))

	h.decide()
	h.awaitResult(t)
	h.copyThere(t, "with the revival under way")

	restore := isoReg1979BreakChat(t, h.al, h.childID)
	held.open[0]()
	got := isoReg1979Answered(t, answered)
	restore()
	if !got.refused {
		t.Fatalf("setup: the revival did not fail: %q", got.text)
	}

	select {
	case <-h.provider.later:
		t.Error("the helper ran again after its revival failed")
	case <-time.After(2 * time.Second):
	}
	h.copyThere(t, "after the revival failed")
	h.kept(t)
}

func TestIsolationFirstRevivalEndingKeepsSecondCounted(t *testing.T) {
	t.Cleanup(func() { revivalRegisteredTestHook = nil })
	h := isoReg1979Hold(t)
	held := isoReg1979HoldRevivals(t, h.childID, 2)
	resumeFirst, resumeSecond := h.resume(t), h.resume(t)
	first := held.start(t, 0, resumeFirst)
	second := held.start(t, 1, resumeSecond)

	restore := isoReg1979BreakChat(t, h.al, h.childID)
	held.open[0]()
	got := isoReg1979Answered(t, first)
	restore()
	if !got.refused {
		t.Fatalf("setup: the first revival did not fail: %q", got.text)
	}

	h.decide()
	h.awaitResult(t)
	if !h.copyThere(t, "with the second revival still under way") {
		t.FailNow()
	}
	h.kept(t)

	held.open[1]()
	if got := isoReg1979Answered(t, second); got.refused {
		t.Fatalf("the second revival was refused: %q", got.text)
	}
	call := h.nextRound(t)
	if call.dir != h.copyDir || !call.copyThere || call.markedRemoved || !strings.Contains(call.text, isoMark1979Message) {
		t.Errorf("the second revival's round ran in %q (copy present %v, marked removed %v), want its instruction in the kept copy %q",
			call.dir, call.copyThere, call.markedRemoved, h.copyDir)
	}
	if !w1hWaitFor(t, isoLate1979Wait, "the second round ends", func() bool {
		rec := h.record(t)
		return rec.Generation == 2 && rec.Terminal() &&
			(rec.IsolationCopyRemoved != nil || rec.Isolation != nil && !rec.Isolation.EndUnsettled())
	}) {
		t.Errorf("the second round did not end: %+v", h.record(t))
	}
}
