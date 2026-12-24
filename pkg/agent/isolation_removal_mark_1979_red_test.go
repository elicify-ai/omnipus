//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 and the continuation
// refusals C-2 and C-3 (#1979): once the run end step is removing a cleanly
// finished helper's copy, a new message to that helper is refused to its
// sender with the removed-copy text for that sender. Nothing is queued, no run
// starts and the message is not stored in the helper's conversation. The step
// is held at one of two fixed points, so no case depends on timing:
//
//   - while the copy is being removed (marked, not yet deleted), through the
//     isolationCopyRemovingTestHook seam;
//   - after the copy is deleted and recorded, before the parent is told,
//     through the installed parent delivery.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	isoMark1979Message = "message after the removal mark 1979"
	// The removed-copy texts of a helper that finished done (spec C-2 for the
	// parent, as delegate steer shows it, and C-3 for a person).
	isoMark1979C2 = "delegate: steer: session <session-id> finished done with no changes, so its isolated copy was removed at that final end. " +
		"A final end is final — steer a working helper instead, or delegate new work (with isolation, if you want a new copy)."
	isoMark1979C3 = "I can't wake this helper: it finished done with no changes, so its isolated copy was removed at that final end. " +
		"A final end is final — delegate new work instead (with isolation, if you want a new copy)."
)

// isoMark1979Answer is what the sender of the message is told.
type isoMark1979Answer struct {
	refused bool
	text    string
}

// isoMark1979Sender is one way a message reaches the finished helper.
type isoMark1979Sender struct {
	name    string
	prepare func(t *testing.T, f *isoLate1979, parent string) func() isoMark1979Answer
	want    string
}

// isoMark1979Point is one fixed point of the run end step. at reports that the
// step is held there; missed that it went past without stopping there.
type isoMark1979Point struct {
	name    string
	install func(f *isoLate1979, gate <-chan struct{}) (at, missed func() bool)
	check   func(t *testing.T, f *isoLate1979)
	blocked string
}

// isoMark1979Deliverer holds the parent delivery of the notice sent after the
// helper's copy is deleted, and passes every delivery on.
type isoMark1979Deliverer struct {
	inner   steer.UpwardDeliverer
	childID string
	copyDir string
	once    sync.Once
	reached atomic.Bool
	gate    <-chan struct{}
}

func (d *isoMark1979Deliverer) Deliver(ctx context.Context, ev steer.UpwardEvent) (steer.Delivery, error) {
	if ev.ChildSessionID == d.childID && ev.Outcome == steer.OutcomeLifecycleNotice {
		if _, err := os.Lstat(d.copyDir); errors.Is(err, os.ErrNotExist) {
			d.once.Do(func() {
				d.reached.Store(true)
				<-d.gate
			})
		}
	}
	return d.inner.Deliver(ctx, ev)
}

func isoMark1979Removed(f *isoLate1979) bool {
	rec, err := f.al.GetSessionLifecycleStore().Load(f.childID)
	return err == nil && rec.IsolationCopyRemoved != nil
}

func isoMark1979Points() []isoMark1979Point {
	return []isoMark1979Point{
		{
			name: "while the copy is being removed",
			install: func(f *isoLate1979, gate <-chan struct{}) (func() bool, func() bool) {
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
				return reached.Load, func() bool {
					_, err := os.Lstat(f.copyDir)
					return errors.Is(err, os.ErrNotExist)
				}
			},
			check: func(t *testing.T, f *isoLate1979) {
				t.Helper()
				if _, err := os.Lstat(filepath.Join(f.copyDir, ".git")); err != nil {
					t.Fatalf("setup: the copy is already deleted at the hold point: %v", err)
				}
			},
			blocked: "BLOCKED: the run end step removed the copy without reaching isolationCopyRemovingTestHook; " +
				"required by #1979 (FR-038): mark the copy as being removed, then call the hook before the folder is deleted",
		},
		{
			name: "after the copy is removed, before the parent is told",
			install: func(f *isoLate1979, gate <-chan struct{}) (func() bool, func() bool) {
				held := &isoMark1979Deliverer{inner: f.al.getUpwardDeliverer(), childID: f.childID, copyDir: f.copyDir, gate: gate}
				f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), f.al.getBoundaryObserver(), held)
				return held.reached.Load, func() bool { return false }
			},
			check: func(t *testing.T, f *isoLate1979) {
				t.Helper()
				if _, err := os.Lstat(f.copyDir); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("setup: the copy is not deleted at the hold point: %v", err)
				}
				if rec := f.record(t); rec.IsolationCopyRemoved == nil {
					t.Fatal("setup: the removal is not recorded at the hold point")
				}
			},
			blocked: "setup: the run end step did not send the notice of the removed copy",
		},
	}
}

// isoMark1979Person is a person's message typed into the helper's chat.
func isoMark1979Person(childID string) bus.InboundMessage {
	return bus.InboundMessage{
		Channel: "webchat", ChatID: childID, SessionID: childID,
		Content: isoMark1979Message, UserInitiated: true, GatewayUserID: "removal-mark-1979-owner",
		Sender:   bus.SenderInfo{CanonicalID: "removal-mark-1979-owner"},
		Metadata: map[string]string{"agent_id": testDefaultAgentID, "workspace_id": "ws-1"},
	}
}

func isoMark1979Senders() []isoMark1979Sender {
	return []isoMark1979Sender{
		{
			name: "the parent steers with the delegate tool",
			want: isoMark1979C2,
			prepare: func(t *testing.T, f *isoLate1979, parent string) func() isoMark1979Answer {
				t.Helper()
				inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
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
				delegate.SetSessionLauncher(NewSteerLauncher(f.al))
				ctx := tools.WithTranscriptSessionID(context.Background(), parent)
				ctx = tools.WithAgentID(ctx, testDefaultAgentID)
				ctx = tools.WithWorkspaceID(ctx, "ws-1")
				return func() isoMark1979Answer {
					res := tool.Execute(ctx, map[string]any{"action": "steer", "session_id": f.childID, "text": isoMark1979Message})
					if res == nil {
						return isoMark1979Answer{text: "<no result>"}
					}
					return isoMark1979Answer{refused: res.IsError, text: res.ForLLM}
				}
			},
		},
		{
			// The delegate tool read the record before the final end, so it
			// queues the message instead of reviving the helper.
			name: "the parent's steer that saw the helper still running",
			want: isoMark1979C2,
			prepare: func(_ *testing.T, f *isoLate1979, _ string) func() isoMark1979Answer {
				sink := delegateSteeringSink{AgentLoop: f.al}
				return func() isoMark1979Answer {
					_, status, err := sink.EnqueueSteeringMessageWithStatus(f.childID, testDefaultAgentID,
						providers.Message{Role: "user", Content: isoMark1979Message}, "")
					if err == nil {
						return isoMark1979Answer{text: fmt.Sprintf("<accepted, status %d>", status)}
					}
					var curated interface{ RefusalText() string }
					if !errors.As(err, &curated) {
						return isoMark1979Answer{refused: true, text: "<no text for the sender> " + err.Error()}
					}
					// The delegate tool shows such a text behind this prefix.
					return isoMark1979Answer{refused: true, text: "delegate: steer: " + curated.RefusalText()}
				}
			},
		},
		{
			name: "a person writes in the helper's chat",
			want: isoMark1979C3,
			prepare: func(_ *testing.T, f *isoLate1979, _ string) func() isoMark1979Answer {
				return isoMark1979Chat(f.al, f.childID, isoMark1979Person(f.childID))
			},
		},
		{
			// The person's message path checked the helper while it was still
			// running, so the message goes to the queue and not to a revival.
			// The path has no stop between that check and the queue where a
			// message could be held, so this one carries steer_message_id, the
			// marker the revive check passes by (reviveInboundIsHumanTurn);
			// nothing else on this path reads it.
			name: "a person's message that saw the helper still running",
			want: isoMark1979C3,
			prepare: func(_ *testing.T, f *isoLate1979, _ string) func() isoMark1979Answer {
				msg := isoMark1979Person(f.childID)
				msg.Metadata["steer_message_id"] = "checked-while-running-1979"
				return isoMark1979Chat(f.al, f.childID, msg)
			},
		},
	}
}

// isoMark1979Chat delivers msg the way the helper's chat does and returns the
// line the person reads, if any.
func isoMark1979Chat(al *AgentLoop, childID string, msg bus.InboundMessage) func() isoMark1979Answer {
	return func() isoMark1979Answer {
		for len(al.bus.OutboundChan()) > 0 {
			<-al.bus.OutboundChan()
		}
		if !al.deliverHumanHelperInput(msg) {
			return isoMark1979Answer{text: "<not handled as a message to a helper>"}
		}
		var lines []string
		for {
			select {
			case out := <-al.bus.OutboundChan():
				if out.ChatID == childID {
					lines = append(lines, out.Content)
				}
			default:
				if len(lines) == 0 {
					return isoMark1979Answer{text: "<no line in the helper's chat>"}
				}
				return isoMark1979Answer{refused: true, text: strings.Join(lines, "\n")}
			}
		}
	}
}

func TestIsolationMessageAfterRemovalMarkIsRefused(t *testing.T) {
	// Registered before every helper fixture, so the hook is cleared only
	// after that helper's loop has closed.
	reset := func() { isolationCopyRemovingTestHook = nil }
	for _, point := range isoMark1979Points() {
		for _, sender := range isoMark1979Senders() {
			t.Run(point.name+"/"+sender.name, func(t *testing.T) {
				t.Cleanup(reset)
				isoMark1979Check(t, point, sender)
			})
		}
	}
}

// isoMark1979Check holds one helper's run end step at point, sends one message
// as sender, and checks what the sender is told and that nothing follows.
func isoMark1979Check(t *testing.T, point isoMark1979Point, sender isoMark1979Sender) {
	t.Helper()
	f := newIsoLate1979(t)
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al)) // as the gateway does at boot
	gate := make(chan struct{})
	var open sync.Once
	release := func() { open.Do(func() { close(gate) }) }
	t.Cleanup(release) // runs before the loop closes
	at, missed := point.install(f, gate)
	before := f.record(t)
	send := sender.prepare(t, f, before.SteeringSessionID())

	f.provider.free()
	w1hWaitFor(t, isoLate1979Wait, "the run end step reaches the hold point", func() bool { return at() || missed() })
	if !at() {
		t.Fatalf("%s (record: %+v)", point.blocked, f.record(t))
	}
	if rec := f.record(t); rec.State != session.LifecycleCompleted {
		t.Fatalf("setup: the helper is %s at the hold point, want completed", rec.State)
	}
	point.check(t, f)

	answered := make(chan isoMark1979Answer, 1)
	go func() { answered <- send() }()
	var got isoMark1979Answer
	select {
	case got = <-answered:
	case <-time.After(5 * time.Second):
		release() // a sender may be answered only once the step has ended
		select {
		case got = <-answered:
		case <-time.After(isoLate1979Wait):
			t.Fatal("the sender got no answer")
		}
	}

	want := strings.ReplaceAll(sender.want, "<session-id>", f.childID)
	if !got.refused || got.text != want {
		t.Errorf("refused = %v; the sender reads\n%q\nwant a refusal reading\n%q", got.refused, got.text, want)
	}
	if held, queued := f.al.steering.finishingPending(f.childID), f.al.steering.lenScope(f.childID); held || queued != 0 {
		t.Errorf("the message is queued for the helper (held for the finishing run: %v, in the queue: %d); want nothing queued",
			held, queued)
	}

	release()
	if !w1hWaitFor(t, isoLate1979Wait, "the removal is recorded", func() bool { return isoMark1979Removed(f) }) {
		t.Errorf("the removal is not recorded: %+v", f.record(t))
	}
	select {
	case call := <-f.provider.later:
		t.Errorf("the helper ran again (copy present: %v), want no new run", call.copyThere)
	case <-time.After(2 * time.Second):
	}
	if rec := f.record(t); rec.State != session.LifecycleCompleted || rec.Generation != before.Generation {
		t.Errorf("the helper is %s at generation %d; want completed at generation %d", rec.State, rec.Generation, before.Generation)
	}
	entries, err := f.al.ResolveSessionStore(f.childID).ReadTranscript(f.childID)
	if err != nil {
		t.Fatalf("read the helper's conversation: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Content, isoMark1979Message) {
			t.Errorf("the refused message is stored in the helper's conversation (entry %s)", e.ID)
		}
	}
}
