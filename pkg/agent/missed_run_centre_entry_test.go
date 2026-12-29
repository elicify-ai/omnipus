// missed_run_centre_entry_test.go — FR-L2-8 (notifications spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.3, §5 FR-L2-8,
// scenarios S-L2-06/S-L2-07/S-L2-08; main spec §13.6's 2026-12-23 missed-run
// line, §19 traceability row "Missed routine runs").
//
// Every missed routine run gets a centre entry of the EXISTING kind
// schedule_failed, with or without a source chat — exactly one per routine
// per boot, raised only for run times the boot sweep NEWLY records:
//
//	target       task without run_id (as the "Calendar dispatch failure" row);
//	coalesce key schedule:<task_id>;
//	title        Scheduled task "{name}" failed (§13.6);
//	body         the frozen §13.6 missed-run body with the missed local days
//	             in the routine's time zone, each "Monday 21 December", the
//	             last of two or three joined with "and".
//
// A routine from an external chat keeps the missed-run line in that chat AND
// gets the centre entry; a routine from the web chat, or one with no source
// chat, gets the centre entry and no chat line. The "waits for the
// notification centre" WARN is removed. No new kind, no contract change.
//
// RED on the pre-step-1 tree: the boot sweep raises NO notification at all —
// it only records the missed run and tells an external-chat owner on the
// outbound bus (the web-chat case still sends that line today). Every
// schedule_failed assertion below therefore fails with the sweep's silence,
// and the web-chat assertion fails with today's unwanted line.
package agent

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// wantMissedRunBody is §13.6's frozen missed-run body (2026-12-23 dated line):
// `It did not run on {value} because the server was not running then.
// Missed runs are not run later; use Run now in the task if it is still
// needed.`
func wantMissedRunBody(value string) string {
	return fmt.Sprintf("It did not run on %s because the server was not running then. Missed runs are not run later; use Run now in the task if it is still needed.", value)
}

// capturedTaskNotification is one TaskNotificationEvent as the centre's
// producer receives it.
type capturedTaskNotification struct {
	kind      string
	taskID    string
	taskTitle string
	runID     string
	cause     string
}

// taskNotificationCollector records every TaskNotificationEvent the loop
// emits (SetTaskNotificationHook is the single receiver).
type taskNotificationCollector struct {
	mu    sync.Mutex
	items []capturedTaskNotification
}

func (c *taskNotificationCollector) hook(ev TaskNotificationEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = append(c.items, capturedTaskNotification{
		kind:      string(ev.Kind),
		taskID:    ev.TaskID,
		taskTitle: ev.TaskTitle,
		runID:     ev.RunID,
		cause:     ev.Cause,
	})
}

func (c *taskNotificationCollector) ofKind(kind string) []capturedTaskNotification {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []capturedTaskNotification
	for _, it := range c.items {
		if it.kind == kind {
			out = append(out, it)
		}
	}
	return out
}

// missedRunFixture is one routine armed on a boot process, with the pieces
// the boot assertions need. The notification hook is installed before any
// boot so the sweep's first event is captured.
type missedRunFixture struct {
	al        *AgentLoop
	store     *task.Store
	clk       *triggerFakeClock
	collector *taskNotificationCollector
	storePath string
	taskID    string
	title     string
	// missedInstants are the rrule-derived instants the downtime swallowed
	// (derived from the rule and the fake clock, never from running the
	// code); the first is the rule's armed first occurrence.
	missedInstants []time.Time
}

// newMissedRunFixture builds process 1 over a FREQ=DAILY;COUNT=5 routine at
// the first 03:00 UTC strictly after the fake clock's now+1min (so the armed
// instant is always future), then stops the process — the downtime begins.
func newMissedRunFixture(t *testing.T, title, srcChannel, srcChat string) *missedRunFixture {
	t.Helper()
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	collector := &taskNotificationCollector{}
	al.SetTaskNotificationHook(collector.hook)

	dir := t.TempDir()
	f := &missedRunFixture{
		al: al, clk: newTriggerFakeClock(), collector: collector,
		storePath: filepath.Join(dir, "triggers", "jobs.json"),
		title:     title,
	}
	f.store = task.New(filepath.Join(dir, "tasks"))

	// The rule's first occurrence, derived from the fake clock by rrule
	// semantics (the #2197 fixture's derivation).
	now := f.clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}

	s1 := NewTaskTriggerScheduler(f.storePath, f.store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(f.clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	rule := "FREQ=DAILY;COUNT=5"
	tz := "UTC"
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: title, Prompt: "fixture", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: srcChannel, SourceChatID: srcChat,
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tz}},
	}
	if err := f.store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	f.taskID = tsk.ID

	armed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	if !armed.Equal(occ) {
		t.Fatalf("BLOCKED: the engine armed %s, want the rule's first daily occurrence %s", armed, occ)
	}
	s1.Stop()
	f.missedInstants = append(f.missedInstants, armed)
	return f
}

// bootAfterDowntime advances the clock past the missed instants and boots
// one fresh process over the same store (StartAfterPhysicalBoot + Reconcile
// is the boot sweep), returning the missed-run records the sweep wrote. The
// downtime always lands 2 h past the LAST missed instant, so every listed
// instant is swallowed and the next pending occurrence stays in the future.
func (f *missedRunFixture) bootAfterDowntime(t *testing.T) []task.TaskRun {
	t.Helper()
	last := f.missedInstants[len(f.missedInstants)-1]
	f.clk.Advance(last.Sub(f.clk.Now()) + 2*time.Hour)

	s := NewTaskTriggerScheduler(f.storePath, f.store, f.al.taskExecutor)
	s.dispatch = (&dispatchRecorder{}).dispatch
	s.SetClock(f.clk)
	if err := s.StartAfterPhysicalBoot(); err != nil {
		t.Fatalf("StartAfterPhysicalBoot: %v", err)
	}
	if err := s.Reconcile(); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	s.Stop()
	return missedRuns(t, f.store, f.taskID)
}

// bootQuietly boots one more process over the same store WITHOUT advancing
// past any pending occurrence (the later-boot row).
func (f *missedRunFixture) bootQuietly(t *testing.T) {
	t.Helper()
	f.clk.Advance(time.Minute)
	s := NewTaskTriggerScheduler(f.storePath, f.store, f.al.taskExecutor)
	s.dispatch = (&dispatchRecorder{}).dispatch
	s.SetClock(f.clk)
	if err := s.StartAfterPhysicalBoot(); err != nil {
		t.Fatalf("later boot StartAfterPhysicalBoot: %v", err)
	}
	if err := s.Reconcile(); err != nil {
		t.Fatalf("later boot Reconcile: %v", err)
	}
	s.Stop()
}

func TestMissedRoutineRun_WebChatGetsCentreEntryAndNoChatLine(t *testing.T) {
	// S-L2-06: a routine created from a web chat — one centre entry, NO chat
	// line (FR-L2-8: the web-chat routine gets the entry and no chat line).
	f := newMissedRunFixture(t, "Nightly sync", "webchat", "web-chat-1")

	records := f.bootAfterDowntime(t)
	if len(records) != 1 {
		t.Fatalf("BLOCKED: the sweep must record exactly one missed run; got %d", len(records))
	}
	view := a7BusRead{}
	view.collect(f.al)

	// The centre entry: exactly one schedule_failed event for this routine.
	events := f.collector.ofKind("schedule_failed")
	if len(events) != 1 {
		t.Fatalf("FR-L2-8/S-L2-06: the boot sweep must raise exactly one schedule_failed centre event for the routine (today it raises none — the missed run is only logged); got %d events, all: %+v", len(events), f.collector.items)
	}
	ev := events[0]
	if ev.taskID != f.taskID {
		t.Fatalf("FR-L2-8: the event names the routine's task id %q; got %q", f.taskID, ev.taskID)
	}
	if ev.taskTitle != f.title {
		t.Fatalf("FR-L2-8: the event carries the routine's title %q; got %q", f.title, ev.taskTitle)
	}
	if ev.runID != "" {
		t.Fatalf("FR-L2-8: the target is task WITHOUT run_id (as the Calendar dispatch-failure row); got run_id %q", ev.runID)
	}

	// The frozen §13.6 body with {value} = the missed local day, formatted
	// "Monday 21 December" in the routine's time zone (UTC here).
	day := f.missedInstants[0].Format("Monday 2 January")
	wantBody := wantMissedRunBody(day)
	if ev.cause != wantBody {
		t.Fatalf("FR-L2-8/§13.6: the missed-run body must be the frozen sentence with the missed day:\n want %q\n got  %q", wantBody, ev.cause)
	}

	// No chat line: the web chat shows nothing new (FR-L2-8 — today the
	// sweep still publishes the missed-run line for any source chat).
	if out := view.outboundTotal(); out != 0 {
		t.Fatalf("FR-L2-8/S-L2-06: a web-chat routine gets NO chat line; the outbound bus holds %d messages: %v", out, view.outboundContents())
	}
}

func TestMissedRoutineRun_NoSourceChatStillGetsCentreEntry(t *testing.T) {
	// S-L2-08: a routine created on the Calendar (no source chat) — one
	// centre entry, no chat line anywhere, and the "waits for the
	// notification centre" WARN is gone (FR-L2-8).
	f := newMissedRunFixture(t, "Calendar-only routine", "", "")
	logs := captureAgentLog(t)

	records := f.bootAfterDowntime(t)
	if len(records) != 1 {
		t.Fatalf("BLOCKED: the sweep must record exactly one missed run; got %d", len(records))
	}
	view := a7BusRead{}
	view.collect(f.al)

	events := f.collector.ofKind("schedule_failed")
	if len(events) != 1 {
		t.Fatalf("FR-L2-8/S-L2-08: a routine with no source chat still gets exactly one schedule_failed centre event (today it gets none — only the waits-for-the-centre WARN); got %d events, all: %+v", len(events), f.collector.items)
	}
	day := f.missedInstants[0].Format("Monday 2 January")
	if events[0].cause != wantMissedRunBody(day) {
		t.Fatalf("FR-L2-8/§13.6: the missed-run body must be the frozen sentence with the missed day:\n want %q\n got  %q", wantMissedRunBody(day), events[0].cause)
	}

	if out := view.outboundTotal(); out != 0 {
		t.Fatalf("FR-L2-8/S-L2-08: no chat line exists for a routine with no source chat; the outbound bus holds %d messages: %v", out, view.outboundContents())
	}
	logText := logs()
	if strings.Contains(logText, "waits for the #1604 notification centre") {
		t.Fatalf("FR-L2-8: the \"waits for the #1604 notification centre\" WARN is removed; the sweep log still carries it — log:\n%s", logText)
	}
}

func TestMissedRoutineRun_ExternalChatKeepsItsLineAndGetsTheEntry(t *testing.T) {
	// S-L2-07: a routine created from an external chat keeps the missed-run
	// line in that chat AND gets exactly one centre entry with the §13.6
	// body (FR-L2-8; #2197 A7 unchanged).
	f := newMissedRunFixture(t, "renewal-burn-sweep", "telegram", "owner-nick")

	records := f.bootAfterDowntime(t)
	if len(records) != 1 {
		t.Fatalf("BLOCKED: the sweep must record exactly one missed run; got %d", len(records))
	}
	view := a7BusRead{}
	view.collect(f.al)

	events := f.collector.ofKind("schedule_failed")
	if len(events) != 1 {
		t.Fatalf("FR-L2-8/S-L2-07: the external-chat routine gets exactly one schedule_failed centre event (today it gets none); got %d events, all: %+v", len(events), f.collector.items)
	}
	day := f.missedInstants[0].Format("Monday 2 January")
	if events[0].cause != wantMissedRunBody(day) {
		t.Fatalf("FR-L2-8/§13.6: the missed-run body must be the frozen sentence with the missed day:\n want %q\n got  %q", wantMissedRunBody(day), events[0].cause)
	}

	// The #2197 line stays, unchanged, in the external chat.
	wantLine := fmt.Sprintf(`"renewal-burn-sweep" did not run on %s: Omnipus was not running at that time.`, f.missedInstants[0].Format("Monday 2 January"))
	if m, anyPred := view.matchingOutbound(wantLine, "renewal-burn-sweep"); m != 1 || anyPred != 1 {
		t.Fatalf("#2197 A7 unchanged: the external chat must still get exactly its missed-run line (%d matching, %d for the routine; outbound: %v)", m, anyPred, view.outboundContents())
	}
}

func TestMissedRoutineRun_LaterBootDoesNotRaiseItAgain(t *testing.T) {
	// FR-L2-8: "A later boot MUST NOT raise it again for run times already
	// recorded." The second boot over the same store records nothing new,
	// so no second event appears.
	f := newMissedRunFixture(t, "Nightly sync", "", "")

	records := f.bootAfterDowntime(t)
	if len(records) != 1 {
		t.Fatalf("BLOCKED: the sweep must record exactly one missed run; got %d", len(records))
	}
	if got := len(f.collector.ofKind("schedule_failed")); got != 1 {
		t.Fatalf("FR-L2-8: the first boot raises exactly one schedule_failed event; got %d (all: %+v)", got, f.collector.items)
	}

	// The later boot: same store, no new missed instant (the clock moves
	// only within the routine's armed future — COUNT=5 keeps instants
	// pending, but none of them has passed).
	f.bootQuietly(t)

	if got := len(f.collector.ofKind("schedule_failed")); got != 1 {
		t.Fatalf("FR-L2-8: a later boot MUST NOT raise the entry again for run times already recorded; total schedule_failed events now %d (all: %+v)", got, f.collector.items)
	}
	if got := len(missedRuns(t, f.store, f.taskID)); got != 1 {
		t.Fatalf("BLOCKED: a later boot must not duplicate the missed record; got %d", got)
	}
}

func TestMissedRoutineRun_TwoMissedDaysJoinWithAnd(t *testing.T) {
	// §13.6 {value}: "Two or three days: listed, the last joined with
	// 'and'". A downtime covering two daily instants on two local days
	// yields "... on Monday 21 December and Tuesday 22 December because ...".
	f := newMissedRunFixture(t, "Nightly sync", "", "")
	// The second missed instant is the rule's next daily occurrence —
	// derived from the rrule, never from running the code.
	second := f.missedInstants[0].AddDate(0, 0, 1)
	f.missedInstants = append(f.missedInstants, second)

	records := f.bootAfterDowntime(t)
	if len(records) != 2 {
		t.Fatalf("BLOCKED: the sweep must record both missed instants; got %d", len(records))
	}

	events := f.collector.ofKind("schedule_failed")
	if len(events) != 1 {
		t.Fatalf("FR-L2-8: exactly ONE schedule_failed event per routine per boot, whatever the number of missed days; got %d events, all: %+v", len(events), f.collector.items)
	}
	wantValue := fmt.Sprintf("%s and %s",
		f.missedInstants[0].Format("Monday 2 January"), f.missedInstants[1].Format("Monday 2 January"))
	if events[0].cause != wantMissedRunBody(wantValue) {
		t.Fatalf("FR-L2-8/§13.6: two missed days join with 'and' in the frozen body:\n want %q\n got  %q", wantMissedRunBody(wantValue), events[0].cause)
	}
}
