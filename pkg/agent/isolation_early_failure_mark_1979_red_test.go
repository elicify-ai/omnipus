//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 and the continuation
// refusals C-1, C-2 and C-3 (#1979): a helper whose run cannot start before its
// first turn is final, and the run end step removes its clean copy with no
// finishing run open. While that removal runs, a new message to the helper is
// refused to its sender with the removed-copy text for that sender. No new round
// starts, nothing is queued, the helper's side stores nothing of the message,
// and the removal completes. No sender and no parent message asks to retry
// shortly. A person's own message, stored by the chat send before the refusal,
// stays in their chat once. A redirect still waiting for the helper to stop
// tells the parent once that it was not applied, with the removed-copy reason
// and no advice to redirect or resume again: after a final end neither can work.
//
// The helper here is a resumed one that waits for a free slot and then cannot
// start, because its agent is not registered when the slot frees. The run end
// step is held through the isolationCopyRemovingTestHook seam, so no case
// depends on timing.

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

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	isoEarly1979Occupier = "slot-occupant-early-1979"
	isoEarly1979Question = "question-early-1979"
	isoEarly1979Resume   = "continue in the copy"

	// The removed-copy texts of a helper that finished failed: C-1 for resume,
	// C-2 for steer, C-2 with the respond prefix for respond, C-3 for a person.
	isoEarly1979C1 = "delegate: resume: session <session-id> finished failed with no changes, so its isolated copy was removed at that final end. " +
		"A final end is final — delegate the work again (with isolation, if you want a new copy)."
	isoEarly1979C2 = "delegate: steer: session <session-id> finished failed with no changes, so its isolated copy was removed at that final end. " +
		"A final end is final — steer a working helper instead, or delegate new work (with isolation, if you want a new copy)."
	isoEarly1979C2Respond = "delegate: respond: session <session-id> finished failed with no changes, so its isolated copy was removed at that final end. " +
		"A final end is final — steer a working helper instead, or delegate new work (with isolation, if you want a new copy)."
	isoEarly1979C3 = "I can't wake this helper: it finished failed with no changes, so its isolated copy was removed at that final end. " +
		"A final end is final — delegate new work instead (with isolation, if you want a new copy)."
	// The reason all of them give, which the redirect report must give too.
	isoEarly1979Reason = "finished failed with no changes, so its isolated copy was removed at that final end. A final end is final"
)

// isoEarly1979Advice is advice that cannot work after a final end.
var isoEarly1979Advice = []string{
	"re-issue", "delegate redirect", "delegate resume", "use resume", `action="resume"`, `action="redirect"`,
	"redirect again", "resume again", "try again", "retry",
}

// isoEarly1979Send is one prepared message: call sends it; ownRow is the chat
// row the sender's side stored before sending, if it stored one.
type isoEarly1979Send struct {
	call   func() isoMark1979Answer
	ownRow string
}

// isoEarly1979Sender is one way a message reaches the failed helper.
type isoEarly1979Sender struct {
	name    string
	prepare func(t *testing.T, h *isoEarly1979Held) isoEarly1979Send
	judge   func(t *testing.T, h *isoEarly1979Held, got isoMark1979Answer)
	// reports is how many "redirect not applied" reports the parent gets.
	reports int
}

// isoEarly1979Exactly expects a refusal reading want.
func isoEarly1979Exactly(want string) func(*testing.T, *isoEarly1979Held, isoMark1979Answer) {
	return func(t *testing.T, h *isoEarly1979Held, got isoMark1979Answer) {
		t.Helper()
		text := strings.ReplaceAll(want, "<session-id>", h.childID)
		if !got.refused || got.text != text {
			t.Errorf("refused = %v; the sender reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, text)
		}
	}
}

// isoEarly1979Redirected expects the redirect report with the removed-copy
// reason and no advice to redirect or resume again.
func isoEarly1979Redirected(t *testing.T, h *isoEarly1979Held, got isoMark1979Answer) {
	t.Helper()
	prefix := "Redirect for session " + h.childID + " was not applied: "
	if !got.refused || !strings.HasPrefix(got.text, prefix) || !strings.Contains(got.text, isoEarly1979Reason) {
		t.Errorf("the parent is told\n%q\nwant a report starting %q with the reason %q", got.text, prefix, isoEarly1979Reason)
	}
	for _, advice := range isoEarly1979Advice {
		if strings.Contains(strings.ToLower(got.text), advice) {
			t.Errorf("the report advises %q, which cannot work after a final end:\n%q", advice, got.text)
		}
	}
}

// isoEarly1979Tool returns a call of the parent's delegate tool with args.
func isoEarly1979Tool(t *testing.T, al *AgentLoop, parentID string, args map[string]any) func() isoMark1979Answer {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: the test agent is not registered")
	}
	tool, ok := inst.Tools.Get("delegate")
	if !ok {
		t.Fatal("setup: the delegate tool is not registered")
	}
	delegate, ok := tool.(*tools.DelegateTool)
	if !ok {
		t.Fatalf("setup: delegate tool type = %T", tool)
	}
	delegate.SetSessionLauncher(NewSteerLauncher(al))
	ctx := tools.WithTranscriptSessionID(context.Background(), parentID)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithWorkspaceID(ctx, "ws-1")
	return func() isoMark1979Answer {
		res := tool.Execute(ctx, args)
		if res == nil {
			return isoMark1979Answer{text: "<no result>"}
		}
		return isoMark1979Answer{refused: res.IsError, text: res.ForLLM}
	}
}

// isoEarly1979Lines takes every waiting outbound line of the helper's chat.
func isoEarly1979Lines(f *iso1979StopFixture) []string {
	var lines []string
	for {
		select {
		case out := <-f.al.bus.OutboundChan():
			if out.ChatID == f.childID {
				lines = append(lines, out.Content)
			}
		default:
			return lines
		}
	}
}

// isoEarly1979Told returns the text of every message about the helper in the
// parent's chat.
func isoEarly1979Told(h *isoEarly1979Held) ([]string, error) {
	entries, err := h.al.GetSessionStore().ReadTranscript(h.parentID)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, e := range entries {
		if m := e.SubagentMessage; m != nil && m.ChildSessionId != nil && *m.ChildSessionId == h.childID && m.Text != nil {
			texts = append(texts, *m.Text)
		}
	}
	return texts, nil
}

// isoEarly1979Reports returns the parent's "redirect not applied" reports.
func isoEarly1979Reports(h *isoEarly1979Held) ([]string, error) {
	texts, err := isoEarly1979Told(h)
	prefix := "Redirect for session " + h.childID + " was not applied:"
	return slices.DeleteFunc(texts, func(s string) bool { return !strings.HasPrefix(s, prefix) }), err
}

func isoEarly1979Senders() []isoEarly1979Sender {
	tool := func(name, want string, args map[string]any) isoEarly1979Sender {
		return isoEarly1979Sender{name: name, judge: isoEarly1979Exactly(want),
			prepare: func(t *testing.T, h *isoEarly1979Held) isoEarly1979Send {
				t.Helper()
				args["session_id"] = h.childID
				return isoEarly1979Send{call: isoEarly1979Tool(t, h.al, h.parentID, args)}
			}}
	}
	respond := tool("the parent answers the helper's open question", isoEarly1979C2Respond,
		map[string]any{"action": "respond", "correlation_id": "corr", "text": isoMark1979Message})
	ask := respond.prepare
	respond.prepare = func(t *testing.T, h *isoEarly1979Held) isoEarly1979Send {
		t.Helper()
		question := bootQuestion(t, h.childID, h.parentID, isoEarly1979Question)
		if _, err := h.al.GetMessageInboxStore().Append(h.parentID, question); err != nil {
			t.Fatalf("setup: store the helper's question: %v", err)
		}
		return ask(t, h)
	}
	return []isoEarly1979Sender{
		tool("the parent steers with the delegate tool", isoEarly1979C2,
			map[string]any{"action": "steer", "text": isoMark1979Message}),
		respond,
		tool("the parent resumes the helper with an instruction", isoEarly1979C1,
			map[string]any{"action": "resume", "text": isoMark1979Message}),
		{name: "a person writes in the helper's chat", judge: isoEarly1979Exactly(isoEarly1979C3), prepare: isoEarly1979Person},
		{name: "a redirect that was waiting for the helper to stop", judge: isoEarly1979Redirected, reports: 1,
			prepare: isoEarly1979Redirect},
	}
}

// isoEarly1979Person stores the person's chat row first, as the chat send
// does, and hands the message on with that row's id.
func isoEarly1979Person(t *testing.T, h *isoEarly1979Held) isoEarly1979Send {
	t.Helper()
	msg := isoMark1979Person(h.childID)
	row := session.TranscriptEntry{
		ID: "early-1979-person-row", Role: "user", AgentID: testDefaultAgentID, Content: msg.Content,
		Timestamp: time.Now().UTC(), ClientMessageID: "early-1979-client",
	}
	if err := h.al.ResolveSessionStore(h.childID).AppendTranscriptWithProvenance(h.childID, row, msg.GatewayUserID); err != nil {
		t.Fatalf("setup: store the person's chat row: %v", err)
	}
	msg.TranscriptEntryID = row.ID
	return isoEarly1979Send{ownRow: row.ID, call: func() isoMark1979Answer {
		isoEarly1979Lines(h.iso1979StopFixture) // earlier lines are not the answer
		if !h.al.deliverHumanHelperInput(msg) {
			return isoMark1979Answer{text: "<not handled as a message to a helper>"}
		}
		lines := isoEarly1979Lines(h.iso1979StopFixture)
		if len(lines) == 0 {
			return isoMark1979Answer{text: "<no line in the helper's chat>"}
		}
		return isoMark1979Answer{refused: true, text: strings.Join(lines, "\n")}
	}}
}

// isoEarly1979Redirect runs the redirect's waiter for the helper directly, as
// steer_redirect_waiter_test.go does: a redirect call on a helper that is
// already final returns before any revival, so only a waiter started while the
// helper was live gets here.
func isoEarly1979Redirect(t *testing.T, h *isoEarly1979Held) isoEarly1979Send {
	t.Helper()
	if h.queued.Origin == nil || h.queued.Origin.CallID == "" {
		t.Fatal("setup: the helper has no delegate call id, so no report could reach the parent")
	}
	by := steer.Principal{Kind: steer.PrincipalKindAgent, ID: h.parentID}
	return isoEarly1979Send{call: func() isoMark1979Answer {
		h.al.awaitStoppedAndRevive(context.Background(), h.queued, by, isoMark1979Message)
		reports, err := isoEarly1979Reports(h)
		if err != nil {
			return isoMark1979Answer{text: "<the parent's chat could not be read: " + err.Error() + ">"}
		}
		if len(reports) == 0 {
			return isoMark1979Answer{text: "<no report to the parent>"}
		}
		return isoMark1979Answer{refused: true, text: strings.Join(reports, "\n")}
	}}
}

func TestIsolationMessageToEarlyFailedHelperIsRefused(t *testing.T) {
	// Registered before every helper fixture, so the hook is cleared only
	// after that helper's loop has closed.
	reset := func() { isolationCopyRemovingTestHook = nil }
	for _, sender := range isoEarly1979Senders() {
		t.Run(sender.name, func(t *testing.T) {
			t.Cleanup(reset)
			isoEarly1979Check(t, sender)
		})
	}
}

// isoEarly1979Held is a helper that failed before its turn, with its run end
// step held while it removes the copy. queued is the record while it waited.
type isoEarly1979Held struct {
	*iso1979StopFixture
	queued  *session.LifecycleRecord
	failed  *session.LifecycleRecord
	release func()
}

func (h *isoEarly1979Held) record(t *testing.T) *session.LifecycleRecord {
	t.Helper()
	rec, err := h.al.GetSessionLifecycleStore().Load(h.childID)
	if err != nil {
		t.Fatalf("load the helper record: %v", err)
	}
	return rec
}

func (h *isoEarly1979Held) copyGone() bool {
	_, err := os.Lstat(h.copyDir)
	return errors.Is(err, os.ErrNotExist)
}

// isoEarly1979Hold resumes a stopped helper while another session holds the only
// slot, lets the slot free with the helper's agent gone so the resumed round
// fails before its turn, and holds the run end step while it removes the copy.
func isoEarly1979Hold(t *testing.T) *isoEarly1979Held {
	t.Helper()
	f := newIso1979StoppedChild(t)
	al := f.al
	al.SetSteerSessionLauncher(NewSteerLauncher(al)) // as the gateway does at boot
	h := &isoEarly1979Held{iso1979StopFixture: f}

	al.GetConfig().Performance.MaxParallelAgents = 1
	if admitted, _, _ := al.steerAdmission().tryAdmit(isoEarly1979Occupier, 1); !admitted {
		t.Fatal("setup: the only slot could not be taken")
	}
	resumed, err := al.ReviveStoppedSession(context.Background(), f.childID, w1hOwner("iso-1979-owner"), isoEarly1979Resume)
	if err != nil || !resumed {
		t.Fatalf("setup: resume = %v, %v; want resumed", resumed, err)
	}
	if rec := h.record(t); rec.State != session.LifecycleQueued || al.steerAdmission().queueLen() != 1 {
		t.Fatalf("setup: the resumed helper is %s with %d waiting; want queued and 1", rec.State, al.steerAdmission().queueLen())
	}
	h.queued = h.record(t)

	gate := make(chan struct{})
	var open sync.Once
	h.release = func() { open.Do(func() { close(gate) }) }
	t.Cleanup(h.release) // runs before the loop closes
	var reached atomic.Bool
	var once sync.Once
	isolationCopyRemovingTestHook = func(id string) {
		if id != f.childID {
			return
		}
		once.Do(func() {
			reached.Store(true)
			<-gate
		})
	}

	registry := al.GetRegistry()
	inst, ok := registry.GetAgent(testDefaultAgentID)
	if !ok || !registry.RemoveAgent(testDefaultAgentID) {
		t.Fatal("setup: the helper's agent could not be removed")
	}
	restore := sync.OnceFunc(func() { registry.UpsertAgent(inst) })
	t.Cleanup(restore)
	al.drainSteerQueue(executionClaim{SessionID: isoEarly1979Occupier, Generation: 1})

	w1hWaitFor(t, isoLate1979Wait, "the run end step reaches the hold point", func() bool { return reached.Load() || h.copyGone() })
	if !reached.Load() {
		t.Fatalf("BLOCKED: the run end step removed the copy without reaching isolationCopyRemovingTestHook; "+
			"required by #1979 (FR-038): mark the copy as being removed, then call the hook before the folder is deleted (record: %+v)",
			h.record(t))
	}
	h.failed = h.record(t)
	if h.failed.State != session.LifecycleFailed || !strings.Contains(h.failed.FailedReason, "dispatch_failed") {
		t.Fatalf("setup: the helper is %s (%q) at the hold point, want failed because it could not start",
			h.failed.State, h.failed.FailedReason)
	}
	if _, err := os.Lstat(filepath.Join(f.copyDir, ".git")); err != nil {
		t.Fatalf("setup: the copy is already deleted at the hold point: %v", err)
	}
	restore() // the agent is back before anyone sends a message
	return h
}

// isoEarly1979Check holds a failed helper's run end step, sends one message as
// sender, and checks what the sender is told and that nothing follows.
func isoEarly1979Check(t *testing.T, sender isoEarly1979Sender) {
	t.Helper()
	h := isoEarly1979Hold(t)
	al := h.al

	send := sender.prepare(t, h)
	answered := make(chan isoMark1979Answer, 1)
	go func() { answered <- send.call() }()
	var got isoMark1979Answer
	select {
	case got = <-answered:
	case <-time.After(5 * time.Second):
		h.release() // a sender may be answered only once the step has ended
		select {
		case got = <-answered:
		case <-time.After(isoLate1979Wait):
			t.Fatal("the sender got no answer")
		}
	}

	sender.judge(t, h, got)
	if held, queued := al.steering.finishingPending(h.childID), al.steering.lenScope(h.childID); held || queued != 0 {
		t.Errorf("the message is queued for the helper (held for the finishing run: %v, in the queue: %d); want nothing queued",
			held, queued)
	}

	h.release()
	if !w1hWaitFor(t, isoLate1979Wait, "the removal completes", func() bool {
		return h.record(t).IsolationCopyRemoved != nil && h.copyGone()
	}) {
		rec := h.record(t)
		t.Errorf("the removal did not complete: copy gone = %v, marker = %+v, state %s at generation %d",
			h.copyGone(), rec.IsolationCopyRemoved, rec.State, rec.Generation)
	} else if outcome := h.record(t).IsolationCopyRemoved.Outcome; outcome != session.LifecycleFailed {
		t.Errorf("the removal marker names the outcome %s, want failed", outcome)
	}

	isoEarly1979NoNewRound(t, h)
	isoEarly1979Conversation(t, h, send.ownRow)
	isoEarly1979Messages(t, h, got, sender.reports)
}

// isoEarly1979Conversation checks that the helper's conversation holds nothing
// of the refused message, except the one row the sender's side stored itself.
func isoEarly1979Conversation(t *testing.T, h *isoEarly1979Held, ownRow string) {
	t.Helper()
	store := h.al.ResolveSessionStore(h.childID)
	entries, err := store.ReadTranscript(h.childID)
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
		for _, m := range store.GetHistory(h.childID) {
			if strings.Contains(m.Content, part) {
				return true
			}
		}
		return false
	}
	if !history(isoEarly1979Resume) {
		t.Fatal("setup: the model history does not show the helper's earlier instruction, so it cannot be checked")
	}
	switch {
	case !history(isoMark1979Message):
	case ownRow == "":
		t.Error("the refused message is in the helper's model history")
	default:
		t.Log("the person's refused message is also in the helper's model history")
	}
}

// isoEarly1979Messages checks the parent's messages once all has settled: the
// expected number of redirect reports, and no advice to retry shortly anywhere.
func isoEarly1979Messages(t *testing.T, h *isoEarly1979Held, got isoMark1979Answer, reports int) {
	t.Helper()
	told, err := isoEarly1979Told(h)
	if err != nil {
		t.Fatalf("read the parent's chat: %v", err)
	}
	found, err := isoEarly1979Reports(h)
	if err != nil {
		t.Fatalf("read the parent's chat: %v", err)
	}
	if len(found) != reports {
		t.Errorf("the parent got %d \"redirect not applied\" reports, want %d: %q", len(found), reports, found)
	}
	for _, text := range append(told, got.text) {
		if strings.Contains(strings.ToLower(text), "retry shortly") {
			t.Errorf("a message asks to retry shortly, which cannot work after a final end: %q", text)
		}
	}
}

// isoEarly1979NoNewRound checks for a short while that the failed helper stays
// final at its generation and that nothing waits or runs for it.
func isoEarly1979NoNewRound(t *testing.T, h *isoEarly1979Held) {
	t.Helper()
	gate := h.al.steerAdmission()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		rec := h.record(t)
		running := h.al.getActiveTurnState(h.childID) != nil
		if rec.State != session.LifecycleFailed || rec.Generation != h.failed.Generation || running ||
			gate.queueLen() != 0 || gate.hasReservation(h.childID, h.failed.Generation+1) {
			t.Errorf("a new round started: the helper is %s at generation %d (running turn: %v, waiting: %d); "+
				"want failed at generation %d and nothing running or waiting",
				rec.State, rec.Generation, running, gate.queueLen(), h.failed.Generation)
			return
		}
	}
}
