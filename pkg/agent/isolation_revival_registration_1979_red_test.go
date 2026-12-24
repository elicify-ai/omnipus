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
//
// Further rows of FR-038 and the refusals C-1, C-2, C-3 and S-1. Once the copy
// is removed, while the finishing run is still open (its final hand-back held), a
// steer, a sub-helper's result and a person's message are refused at once with
// the removed-copy text: nothing is queued or stored and the hand-back is
// delivered once. If the removal stopped partway, the refusal is the S-1 text
// (only part of the copy is left), never that it was removed. A revival that
// started before the removal, held before it reserves anything and continuing
// only after the removal has completely finished, is refused with the
// removed-copy text for its sender: the helper's conversation stores nothing and
// its generation does not change. And the mark ends with its round: after a round
// whose copy was kept, the next round of the same helper accepts messages.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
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

// isoHeld1979HandBack holds the delivery of the helper's first final hand-back
// and counts every delivery of a final one.
type isoHeld1979HandBack struct {
	inner   steer.UpwardDeliverer
	childID string
	gate    <-chan struct{}
	once    sync.Once
	reached atomic.Bool
	finals  atomic.Int32
}

func (d *isoHeld1979HandBack) Deliver(ctx context.Context, ev steer.UpwardEvent) (steer.Delivery, error) {
	if ev.ChildSessionID == d.childID && isTerminalOutcome(ev.Outcome) {
		d.finals.Add(1)
		d.once.Do(func() {
			d.reached.Store(true)
			<-d.gate
		})
	}
	return d.inner.Deliver(ctx, ev)
}

// isoHeld1979WindowOpen reports whether the helper's finishing run is still
// open, so that input can still be accepted for another round.
func isoHeld1979WindowOpen(al *AgentLoop, childID string) bool {
	al.steering.mu.Lock()
	defer al.steering.mu.Unlock()
	return al.steering.terminalizing[normalizeSteeringScope(childID)] != nil
}

// isoHeld1979Removed is a finished helper whose copy is removed, fully or
// partly, and whose final hand-back is held, so its finishing run is still open.
type isoHeld1979Removed struct {
	*isoReg1979Held
	handBack *isoHeld1979HandBack
	release  func()
}

// isoHeld1979Stick puts into the copy a folder that cannot be fully deleted. It
// holds only an empty folder, so git sees no change in the copy.
func isoHeld1979Stick(t *testing.T, copyDir string) {
	t.Helper()
	stuck := filepath.Join(copyDir, "stuck-1979")
	if err := os.MkdirAll(filepath.Join(stuck, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(stuck, 0o755); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("make the stuck folder writable again: %v", err)
		}
	})
	if err := os.Mkdir(filepath.Join(stuck, "probe"), 0o755); err == nil {
		t.Fatal("setup: this user can write into a read-only folder, so the removal cannot be made to fail")
	}
}

// isoHeld1979Hold finishes a helper clean and holds its final hand-back after the
// run end step dealt with its copy. partly makes the removal fail partway.
func isoHeld1979Hold(t *testing.T, partly bool) *isoHeld1979Removed {
	t.Helper()
	f := newIsoLate1979(t)
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al)) // as the gateway does at boot
	parentID := f.record(t).SteeringSessionID()
	gate := make(chan struct{})
	var open sync.Once
	release := func() { open.Do(func() { close(gate) }) }
	t.Cleanup(release) // runs before the loop closes
	held := &isoHeld1979HandBack{inner: f.al.getUpwardDeliverer(), childID: f.childID, gate: gate}
	f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), f.al.getBoundaryObserver(), held)

	if partly {
		isoHeld1979Stick(t, f.copyDir)
	}
	f.provider.free()
	if !w1hWaitFor(t, isoLate1979Wait, "the final hand-back is sent", held.reached.Load) {
		t.Fatalf("setup: the finished helper's hand-back was never sent (record: %+v)", f.record(t))
	}
	h := &isoHeld1979Removed{isoReg1979Held: &isoReg1979Held{isoLate1979: f, parentID: parentID}, handBack: held, release: release}
	rec := f.record(t)
	_, statErr := os.Lstat(f.copyDir)
	switch {
	case rec.State != session.LifecycleCompleted:
		t.Fatalf("setup: the helper is %s at the hold point, want completed", rec.State)
	case !partly && (rec.IsolationCopyRemoved == nil || !errors.Is(statErr, os.ErrNotExist)):
		t.Fatalf("setup: the copy is not removed and recorded so at the hold point (folder: %v, marker: %+v)",
			statErr, rec.IsolationCopyRemoved)
	case partly && (statErr != nil || rec.IsolationCopyRemoved != nil || rec.Isolation == nil || !rec.Isolation.PartlyRemoved):
		t.Fatalf("setup: the copy is not recorded partly removed at the hold point (folder: %v, marker: %+v, copy: %+v)",
			statErr, rec.IsolationCopyRemoved, rec.Isolation)
	}
	if results, _ := h.told(t); len(results) != 0 || !isoHeld1979WindowOpen(f.al, f.childID) {
		t.Fatalf("setup: at the hold point the parent has %d results and the finishing run is open = %v; want 0 and true",
			len(results), isoHeld1979WindowOpen(f.al, f.childID))
	}
	t.Logf("a live turn for the helper at this moment: %v", f.al.liveTurnForSession(f.childID) != nil)
	return h
}

// answerAtOnce returns send's answer, which must come while the hand-back is
// still held.
func (h *isoHeld1979Removed) answerAtOnce(t *testing.T, name string, send func() isoMark1979Answer) isoMark1979Answer {
	t.Helper()
	answered := make(chan isoMark1979Answer, 1)
	go func() { answered <- send() }()
	select {
	case got := <-answered:
		return got
	case <-time.After(5 * time.Second):
		t.Errorf("%s: no answer while the hand-back was held", name)
		h.release()
		return isoReg1979Answered(t, answered)
	}
}

// deliveredOnce lets the held hand-back go and checks that it reaches the parent
// exactly once, nothing is queued, no round follows and the helper's
// conversation stores nothing of the refused message.
func (h *isoHeld1979Removed) deliveredOnce(t *testing.T) {
	t.Helper()
	if held, queued := h.al.steering.finishingPending(h.childID), h.al.steering.lenScope(h.childID); held || queued != 0 {
		t.Errorf("input is queued for the helper (held for the finishing run: %v, in the queue: %d); want nothing queued",
			held, queued)
	}
	h.release()
	if !w1hWaitFor(t, isoLate1979Wait, "the hand-back is delivered and the finishing run closes", func() bool {
		results, _ := h.told(t)
		return len(results) > 0 && !isoHeld1979WindowOpen(h.al, h.childID)
	}) {
		t.Errorf("the finishing run did not end with the hand-back delivered (record: %+v)", h.record(t))
	}
	isoHeld1979NothingFollows(t, h.isoLate1979)
	results, _ := h.told(t)
	if len(results) != 1 || results[0] != "first answer" || h.handBack.finals.Load() != 1 {
		t.Errorf("the parent holds %q after %d final deliveries; want the hand-back \"first answer\" delivered exactly once",
			results, h.handBack.finals.Load())
	}
	isoHeld1979Conversation(t, h.isoLate1979, "")
}

// isoHeld1979NothingFollows watches for a short while that no round starts and
// that the finished helper stays at its first generation.
func isoHeld1979NothingFollows(t *testing.T, f *isoLate1979) {
	t.Helper()
	gate := f.al.steerAdmission()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		select {
		case call := <-f.provider.later:
			t.Errorf("the helper ran again (copy present: %v, marked removed: %v)", call.copyThere, call.markedRemoved)
			return
		case <-time.After(50 * time.Millisecond):
		}
		rec := f.record(t)
		running := f.al.getActiveTurnState(f.childID) != nil
		if rec.State != session.LifecycleCompleted || rec.Generation != 1 || running || gate.queueLen() != 0 || gate.hasReservation(f.childID, 2) {
			t.Errorf("a new round started: the helper is %s at generation %d (running turn: %v, waiting: %d); "+
				"want completed at generation 1 and nothing running or waiting", rec.State, rec.Generation, running, gate.queueLen())
			return
		}
	}
}

// isoHeld1979Conversation checks that the helper's conversation holds nothing of
// the refused message, except the one row the sender's side stored itself.
func isoHeld1979Conversation(t *testing.T, f *isoLate1979, ownRow string) {
	t.Helper()
	store := f.al.ResolveSessionStore(f.childID)
	entries, err := store.ReadTranscript(f.childID)
	if err != nil {
		t.Fatalf("read the helper's conversation: %v", err)
	}
	var found, want []string
	for _, e := range entries {
		if strings.Contains(e.Content, isoMark1979Message) {
			found = append(found, e.ID)
		}
	}
	if ownRow != "" {
		want = []string{ownRow}
	}
	if !slices.Equal(found, want) {
		t.Errorf("the helper's chat holds the message as entries %v, want %v (only the row the sender's side stored)", found, want)
	}
	history := func(part string) bool {
		for _, m := range store.GetHistory(f.childID) {
			if strings.Contains(m.Content, part) {
				return true
			}
		}
		return false
	}
	if !history(isoLate1979Task) {
		t.Fatal("setup: the model history does not show the helper's task, so it cannot be checked")
	}
	if history(isoMark1979Message) {
		t.Error("the refused message is in the helper's model history")
	}
}

// isoHeld1979MarkSender is the removal mark row's sender with this name.
func isoHeld1979MarkSender(t *testing.T, name string) isoMark1979Sender {
	t.Helper()
	for _, s := range isoMark1979Senders() {
		if s.name == name {
			return s
		}
	}
	t.Fatalf("setup: no sender named %q", name)
	return isoMark1979Sender{}
}

// isoHeld1979SubMessage is the final result of the helper's own sub-helper.
func isoHeld1979SubMessage(t *testing.T, messageID string) generated.SessionMessage {
	t.Helper()
	var msg generated.SessionMessage
	if err := msg.FromSessionMessageHandback(generated.SessionMessageHandback{
		MessageId: messageID, SessionId: "sub-helper-1979", CreatedAt: time.Now().UTC(), Depth: 2,
		SenderIdentity: "worker", Direction: generated.SessionMessageHandbackDirectionChildToParent,
		Mode: generated.SessionMessageHandbackModeFinal, ResultSoFar: "sub-helper result 1979",
		Artifacts: []string{}, OpenQuestions: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	return msg
}

// isoHeld1979SubHelper returns a sub-helper's result sent to the helper the way
// a delivery sends it into a live turn: stored in the helper's inbox, then queued
// for the helper as a wake. It covers that queue only; with no live turn a
// delivery uses WakeSession, which
// TestIsolationSubHelperResultAfterTheRemovalIsSavedOnce drives.
func isoHeld1979SubHelper(t *testing.T, f *isoLate1979) func() isoMark1979Answer {
	t.Helper()
	const messageID = "sub-helper-1979-final"
	msg := isoHeld1979SubMessage(t, messageID)
	return func() isoMark1979Answer {
		if appended, err := f.al.GetMessageInboxStore().Append(f.childID, msg); err != nil || !appended.Accepted {
			return isoMark1979Answer{text: "<the result was not stored in the helper's inbox>"}
		}
		err := f.al.EnqueueSteeringWake(f.childID, testDefaultAgentID, f.childID, messageID,
			providers.Message{Role: "user", Content: deliverySummary(msg)})
		if err != nil {
			return isoMark1979Answer{refused: true, text: err.Error()}
		}
		return isoMark1979Answer{text: "<accepted>"}
	}
}

// isoHeld1979S1 is the S-1 text of a steer (spec S-1 tool text with the
// delegate: steer: prefix, partly-removed wording of 2026-12-24), where <path> is
// the folder left behind.
const isoHeld1979S1 = "delegate: steer: session <session-id> keeps only part of its isolated copy (folder <path>), " +
	"so there is nothing to continue in. Remove that folder when you no longer need it; " +
	"a new delegation starts a fresh copy."

// isoHeld1979S1Person is the S-1 line a person reads (spec S-1 person line).
const isoHeld1979S1Person = "I can't wake this helper: only part of its isolated copy is left (folder <path>), " +
	"so there is nothing to continue in. Remove that folder when you no longer need it; " +
	"a new delegation starts a fresh copy."

// refusesPerson sends a person's message that saw the helper still running and
// checks the line the person reads; <path> in line is the helper's copy folder.
func (h *isoHeld1979Removed) refusesPerson(t *testing.T, line string) {
	t.Helper()
	person := isoHeld1979MarkSender(t, "a person's message that saw the helper still running")
	send := person.prepare(t, h.isoLate1979, h.parentID)
	want := strings.ReplaceAll(line, "<path>", h.copyDir)
	if got := h.answerAtOnce(t, "the person", send); !got.refused || got.text != want {
		t.Errorf("the person: refused = %v; the person reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, want)
	}
	h.deliveredOnce(t)
}

func TestIsolationInputWhileTheHandBackIsHeldIsRefused(t *testing.T) {
	t.Run("a person's message that saw the helper still running", func(t *testing.T) {
		isoHeld1979Hold(t, false).refusesPerson(t, isoMark1979C3)
	})

	t.Run("a partly removed copy, a person's message that saw the helper still running", func(t *testing.T) {
		isoHeld1979Hold(t, true).refusesPerson(t, isoHeld1979S1Person)
	})

	t.Run("a steer and a sub-helper's result", func(t *testing.T) {
		h := isoHeld1979Hold(t, false)
		steerer := isoHeld1979MarkSender(t, "the parent's steer that saw the helper still running")
		send := steerer.prepare(t, h.isoLate1979, h.parentID)
		sub := isoHeld1979SubHelper(t, h.isoLate1979)
		want := strings.ReplaceAll(steerer.want, "<session-id>", h.childID)
		if got := h.answerAtOnce(t, "the steer", send); !got.refused || got.text != want {
			t.Errorf("the steer: refused = %v; the parent reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, want)
		}
		removed := strings.TrimPrefix(want, "delegate: steer: ")
		if got := h.answerAtOnce(t, "the sub-helper's result", sub); !got.refused || !strings.Contains(got.text, removed) {
			t.Errorf("the sub-helper's result: refused = %v; its delivery reads\n%q\nwant a refusal containing\n%q",
				got.refused, got.text, removed)
		}
		h.deliveredOnce(t)
	})

	t.Run("a partly removed copy, a steer and a sub-helper's result", func(t *testing.T) {
		h := isoHeld1979Hold(t, true)
		steerer := isoHeld1979MarkSender(t, "the parent's steer that saw the helper still running")
		send := steerer.prepare(t, h.isoLate1979, h.parentID)
		sub := isoHeld1979SubHelper(t, h.isoLate1979)
		want := strings.NewReplacer("<session-id>", h.childID, "<path>", h.copyDir).Replace(isoHeld1979S1)
		if got := h.answerAtOnce(t, "the steer", send); !got.refused || got.text != want {
			t.Errorf("the steer: refused = %v; the parent reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, want)
		}
		left := strings.TrimPrefix(want, "delegate: steer: ")
		if got := h.answerAtOnce(t, "the sub-helper's result", sub); !got.refused || !strings.Contains(got.text, left) ||
			strings.Contains(got.text, "was removed") {
			t.Errorf("the sub-helper's result: refused = %v; its delivery reads\n%q\nwant a refusal containing\n%q"+
				"\nand not saying the copy was removed", got.refused, got.text, left)
		}
		h.deliveredOnce(t)
	})

	t.Run("the parent steers with the delegate tool", func(t *testing.T) {
		h := isoHeld1979Hold(t, false)
		steerer := isoHeld1979MarkSender(t, "the parent steers with the delegate tool")
		want := strings.ReplaceAll(steerer.want, "<session-id>", h.childID)
		got := h.answerAtOnce(t, "the steer", steerer.prepare(t, h.isoLate1979, h.parentID))
		if !got.refused || got.text != want {
			t.Errorf("the steer: refused = %v; the parent reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, want)
		}
		h.deliveredOnce(t)
	})
}

// isoHeld1979Reason is the removed-copy reason of a helper that finished done.
const isoHeld1979Reason = "finished done with no changes, so its isolated copy was removed at that final end. A final end is final"

// isoHeld1979Redirected expects the redirect report with the removed-copy reason
// and no advice to redirect or resume again.
func isoHeld1979Redirected(t *testing.T, h *isoEarly1979Held, got isoMark1979Answer) {
	t.Helper()
	prefix := "Redirect for session " + h.childID + " was not applied: "
	if !got.refused || !strings.HasPrefix(got.text, prefix) || !strings.Contains(got.text, isoHeld1979Reason) {
		t.Errorf("the parent is told\n%q\nwant a report starting %q with the reason %q", got.text, prefix, isoHeld1979Reason)
	}
	for _, advice := range isoEarly1979Advice {
		if strings.Contains(strings.ToLower(got.text), advice) {
			t.Errorf("the report advises %q, which cannot work after a final end:\n%q", advice, got.text)
		}
	}
}

// isoHeld1979Senders are the senders whose message revives a finished helper,
// with the refusal each one reads: C-1 for resume, C-2 for steer, C-3 for a
// person, the redirect report for a waiting redirect.
func isoHeld1979Senders() []isoEarly1979Sender {
	tool := func(name, want, action string) isoEarly1979Sender {
		return isoEarly1979Sender{name: name, judge: isoEarly1979Exactly(want),
			prepare: func(t *testing.T, h *isoEarly1979Held) isoEarly1979Send {
				t.Helper()
				return isoEarly1979Send{call: isoEarly1979Tool(t, h.al, h.parentID,
					map[string]any{"action": action, "session_id": h.childID, "text": isoMark1979Message})}
			}}
	}
	resumeText := strings.ReplaceAll(isoEarly1979C1, "finished failed", "finished done")
	return []isoEarly1979Sender{
		tool("the parent resumes the helper with an instruction", resumeText, "resume"),
		tool("the parent steers with the delegate tool", isoMark1979C2, "steer"),
		{name: "a person writes in the helper's chat", judge: isoEarly1979Exactly(isoMark1979C3), prepare: isoEarly1979Person},
		{name: "a redirect that was waiting for the helper to stop", judge: isoHeld1979Redirected, reports: 1,
			prepare: isoEarly1979Redirect},
	}
}

// isoHeld1979AtReservation holds the helper's first revival before it reserves
// anything, after it has read the helper's record.
func isoHeld1979AtReservation(t *testing.T, childID string) (arrived func() bool, release func()) {
	t.Helper()
	gate := make(chan struct{})
	release = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	var reached atomic.Bool
	var once sync.Once
	reviveBeforeReservationTestHook = func(id string) {
		if id != childID {
			return
		}
		once.Do(func() {
			reached.Store(true)
			<-gate
		})
	}
	return reached.Load, release
}

// isoHeld1979Outlive starts sender's revival while the run end step is still
// checking the copy, holds it before the reservation until the removal has
// completely finished, then lets it go on and checks its refusal.
func isoHeld1979Outlive(t *testing.T, sender isoEarly1979Sender) {
	t.Helper()
	f := newIsoLate1979(t)
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al)) // as the gateway does at boot
	running := f.record(t)
	reg := &isoReg1979Held{isoLate1979: f, parentID: running.SteeringSessionID()}
	entered, decide := isoLate1979CheckGate(t, f.copyDir)
	f.provider.free()
	if !w1hWaitFor(t, isoLate1979Wait, "the end-of-copy check reads the copy", entered) {
		t.Fatal("setup: the end-of-copy check never read the copy")
	}
	f.awaitCommitted(t)

	arrived, release := isoHeld1979AtReservation(t, f.childID)
	h := &isoEarly1979Held{ // the early row's senders read only these fields
		iso1979StopFixture: &iso1979StopFixture{al: f.al, parentID: reg.parentID, childID: f.childID, copyDir: f.copyDir},
		queued:             running,
		release:            release,
	}
	send := sender.prepare(t, h)
	answered := make(chan isoMark1979Answer, 1)
	go func() { answered <- send.call() }()
	w1hWaitFor(t, isoLate1979Wait, "the revival is held before the reservation", func() bool { return arrived() || len(answered) == 1 })
	if !arrived() {
		t.Fatalf("setup: the message was answered before its revival reached the hold point: %+v", isoReg1979Answered(t, answered))
	}

	decide()
	if !w1hWaitFor(t, isoLate1979Wait, "the removal finishes and the result is delivered", func() bool {
		results, _ := reg.told(t)
		return f.record(t).IsolationCopyRemoved != nil && len(results) == 1 && !isoHeld1979WindowOpen(f.al, f.childID)
	}) {
		t.Fatalf("setup: the removal did not finish while the revival was held: %+v", f.record(t))
	}
	if _, err := os.Lstat(f.copyDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup: the copy is not deleted: %v", err)
	}

	release()
	sender.judge(t, h, isoReg1979Answered(t, answered))
	isoHeld1979NothingFollows(t, f)
	isoHeld1979Conversation(t, f, send.ownRow)
	if results, _ := reg.told(t); len(results) != 1 {
		t.Errorf("the parent holds %d results, want the one hand-back: %q", len(results), results)
	}
	reports, err := isoEarly1979Reports(h)
	if err != nil {
		t.Fatalf("read the parent's chat: %v", err)
	}
	if len(reports) != sender.reports {
		t.Errorf("the parent got %d \"redirect not applied\" reports, want %d: %q", len(reports), sender.reports, reports)
	}
}

func TestIsolationRevivalContinuingAfterTheRemovalIsRefused(t *testing.T) {
	// Registered before every helper fixture, so the hook is cleared only
	// after that helper's loop has closed.
	reset := func() { reviveBeforeReservationTestHook = nil }
	for _, sender := range isoHeld1979Senders() {
		t.Run(sender.name, func(t *testing.T) {
			t.Cleanup(reset)
			isoHeld1979Outlive(t, sender)
		})
	}
}

// isoAgain1979Provider holds the first model call of the helper's next round
// until freed and records the text of every later one.
type isoAgain1979Provider struct {
	started  atomic.Bool
	entered  chan struct{}
	release  chan struct{}
	freeOnce sync.Once
	seen     chan string
}

func (p *isoAgain1979Provider) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition,
	_ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	var text strings.Builder
	for _, m := range msgs {
		text.WriteString(m.Content + "\n")
	}
	if !strings.Contains(text.String(), isoLate1979Task) {
		return &providers.LLMResponse{Content: "not the helper"}, nil
	}
	if p.started.CompareAndSwap(false, true) {
		close(p.entered)
		select {
		case <-p.release:
			return &providers.LLMResponse{Content: "working on it"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	select {
	case p.seen <- text.String():
	default:
	}
	return &providers.LLMResponse{Content: "done"}, nil
}

func (p *isoAgain1979Provider) GetDefaultModel() string { return "iso-again-1979" }

func (p *isoAgain1979Provider) free() { p.freeOnce.Do(func() { close(p.release) }) }

// isoAgain1979End lets the helper's first round end and waits until its result
// reached the parent and the finishing run closed, with the copy kept.
func isoAgain1979End(t *testing.T, f *isoLate1979) *isoReg1979Held {
	t.Helper()
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al)) // as the gateway does at boot
	h := &isoReg1979Held{isoLate1979: f, parentID: f.record(t).SteeringSessionID()}
	f.provider.free()
	if !w1hWaitFor(t, isoLate1979Wait, "the result reaches the parent and the finishing run closes", func() bool {
		results, _ := h.told(t)
		return len(results) > 0 && !isoHeld1979WindowOpen(f.al, f.childID)
	}) {
		t.Fatalf("setup: the first round did not end (record: %+v)", f.record(t))
	}
	if rec := f.record(t); rec.State != session.LifecycleCompleted || rec.IsolationCopyRemoved != nil ||
		rec.Isolation == nil || rec.Isolation.Survivor() {
		t.Fatalf("setup: the helper's copy is not kept after the first round (record: %+v)", rec)
	}
	return h
}

// nextRoundAccepts resumes the helper and, while its next round is held, sends it
// a steer, a person's message and a sub-helper's result. None is refused and each
// reaches the model.
func (h *isoReg1979Held) nextRoundAccepts(t *testing.T) {
	t.Helper()
	const steerText, personText = "steer to the next round 1979", "person message to the next round 1979"
	next := &isoAgain1979Provider{entered: make(chan struct{}), release: make(chan struct{}), seen: make(chan string, 16)}
	inst, ok := h.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: the test agent is not registered")
	}
	inst.Provider = next
	t.Cleanup(next.free)
	if got := h.resume(t)(); got.refused {
		t.Fatalf("the resume of a helper whose copy was kept is refused: %q", got.text)
	}
	select {
	case <-next.entered:
	case <-time.After(30 * time.Second):
		t.Fatalf("the next round never reached its model (record: %+v)", h.record(t))
	}

	steerCall := isoEarly1979Tool(t, h.al, h.parentID,
		map[string]any{"action": "steer", "session_id": h.childID, "text": steerText})
	if got := steerCall(); got.refused {
		t.Errorf("the parent's steer is refused: %q", got.text)
	}
	msg := isoMark1979Person(h.childID)
	msg.Content = personText
	if got := isoMark1979Chat(h.al, h.childID, msg)(); got.refused {
		t.Errorf("the person's message is refused: %q", got.text)
	}
	if got := isoHeld1979SubHelper(t, h.isoLate1979)(); got.refused {
		t.Errorf("the sub-helper's result is refused: %q", got.text)
	}
	next.free()

	missing := []string{steerText, personText, "sub-helper result 1979"}
	deadline := time.After(isoLate1979Wait)
	for len(missing) > 0 {
		select {
		case seen := <-next.seen:
			missing = slices.DeleteFunc(missing, func(m string) bool { return strings.Contains(seen, m) })
		case <-deadline:
			t.Errorf("the next round never read %q", missing)
			return
		}
	}
}

// FR-038: the removal mark ends with its round. After a round whose copy was
// kept, the next round of the same helper accepts messages. The copy is kept
// because the helper changed it, or because its removal could not start after
// the copy was marked (a link stands where the folder was).
func TestIsolationNextRoundAfterAKeptCopyAcceptsMessages(t *testing.T) {
	t.Run("the helper changed its copy", func(t *testing.T) {
		f := newIsoLate1979(t)
		if err := os.WriteFile(filepath.Join(f.copyDir, "work-1979.txt"), []byte("work\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		isoAgain1979End(t, f).nextRoundAccepts(t)
	})

	t.Run("the removal of its marked copy could not start", func(t *testing.T) {
		// Registered before the helper fixture, so it runs after the loop closed.
		t.Cleanup(func() { isolationCopyRemovingTestHook = nil })
		f := newIsoLate1979(t)
		aside := f.copyDir + ".aside"
		var marked atomic.Bool
		isolationCopyRemovingTestHook = func(id string) {
			if id != f.childID || !marked.CompareAndSwap(false, true) {
				return
			}
			if err := os.Rename(f.copyDir, aside); err != nil {
				t.Errorf("setup: set the copy aside: %v", err)
				return
			}
			if err := os.Symlink(aside, f.copyDir); err != nil {
				t.Errorf("setup: put a link in the copy's place: %v", err)
			}
		}
		h := isoAgain1979End(t, f)
		if !marked.Load() {
			t.Fatal("BLOCKED: the run end step never reached isolationCopyRemovingTestHook; required by #1979 " +
				"(FR-038): mark the copy as being removed, then call the hook before the folder is deleted")
		}
		if c := f.record(t).Isolation; c.NotRemoved == "" {
			t.Fatalf("setup: the removal was not recorded as failed: %+v", c)
		}
		if err := os.Rename(f.copyDir, f.copyDir+".link"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, f.copyDir); err != nil {
			t.Fatal(err)
		}
		h.nextRoundAccepts(t)
	})
}
