// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// honest_messages_2181_red_test.go holds RED tests for epic #2181, family
// "honest messages": A4, A6, A7, B10. Each test fails TODAY for the reason
// named in its comment and must pass once the item is fixed. No production
// code was changed to write them (R2). Wording the issue does not fix is
// marked PROPOSED and awaits the Chief Architect.
package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // embed IANA zone data so the A7 America/Los_Angeles lookup never depends on the host (R4: no skip)

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A4 (goal_outcome.go taskGoalOutcomeInput): the outcome line a blocked task
// leaves in the owner's chat quotes the WHOLE routine prompt with %q. CA ruling
// (round 2): the line is exactly `Routine "<title>" stopped: Blocked: <reason>`,
// no word "error". The title comes from the task record the run already has
// (rec.OwnerID -> task store), not from a goal.Goal field.
func TestHonest2181_A4_BlockedOutcomeLineIsRoutineTitleStoppedBlockedReason(t *testing.T) {
	const reason = "the report is saved; the judge window cannot show the earlier calls"
	worker := newClaimingWorker(turnClaimBlocked(reason))
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
	judgeInst.Provider = &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	// Round 3 (CA ruling 17:50Z): the live title is `Routine: renewal-burn-sweep`;
	// the line shows the routine's plain name, so only the known `Routine: `
	// prefix is stripped (no new field).
	const liveTitle = "Routine: renewal-burn-sweep"
	tk := createTaskWithGoal(t, al, &task.Task{
		Title: liveTitle, Prompt: "Write report.md summarising the three supplier quotes.",
		Action: task.ActionLLM, AgentID: "native-agent", Priority: 3, WorkspaceID: "default",
		Status:   task.StatusNext,
		Criteria: []task.AcceptanceCriterion{proseCriterion("", "report.md lists all three supplier quotes")},
	}, "no credentials appear in report.md")

	final := runTaskUntilTerminal(t, al, tk.ID, 1)
	rec := waitForGoalState(t, tk.ID, generated.GoalStateExhausted)
	store := al.GetSessionStore()
	waitForGoalOutcomeEntry(t, store, final.SessionID)
	e := requireOneGoalOutcome(t, store, final.SessionID, rec.GoalID)

	stored, gerr := al.taskStore.Get(rec.OwnerID)
	if gerr != nil || stored.Title != liveTitle {
		t.Fatalf("BLOCKED: the task record the run already has gives title %q (%v), want %q", stored.Title, gerr, liveTitle)
	}
	want := fmt.Sprintf("Routine %q stopped: Blocked: %s", strings.TrimPrefix(stored.Title, "Routine: "), reason)
	if e.Content != want {
		t.Errorf("outcome line = %q, want exactly %q", e.Content, want)
	}
	if strings.Contains(strings.ToLower(e.Content), "error") {
		t.Errorf("the outcome line says error: %q", e.Content)
	}
}

// A4 (steer_audience.go deliverySummary): a fatal message whose text is a
// "Blocked: ..." task reason reaches the owner as "A delegated session reported
// an error: Blocked: ...". PROPOSED: a blocked claim is not an error and must
// not be introduced as one.
func TestHonest2181_A4_BlockedReasonIsNotIntroducedAsAnError(t *testing.T) {
	var msg generated.SessionMessage
	if err := msg.FromSessionMessageError(generated.SessionMessageError{
		Fatal: true, Text: "Blocked: the report is saved; the check could not see the earlier calls",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BLOCKED: build fixture message: %v", err)
	}
	got := deliverySummary(msg)
	if !strings.Contains(got, "Blocked: the report is saved") {
		t.Fatalf("BLOCKED: the summary lost the reason: %q", got)
	}
	if strings.Contains(strings.ToLower(got), "reported an error") {
		t.Errorf("a blocked claim is introduced as an error: %q", got)
	}
}

// A4 guard (round 3, Opus check): only the BLOCKED wording changes. A genuine
// fatal error must still be introduced as an error, so a fix that drops
// "reported an error" for every fatal message fails here. GREEN today by design;
// it protects the fix from over-reaching.
func TestHonest2181_A4_GenuineFatalErrorIsStillIntroducedAsAnError(t *testing.T) {
	var msg generated.SessionMessage
	if err := msg.FromSessionMessageError(generated.SessionMessageError{
		Fatal: true, Text: "The provider rejected the request (HTTP 400).", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BLOCKED: build fixture message: %v", err)
	}
	got := deliverySummary(msg)
	if !strings.Contains(got, "reported an error") || !strings.Contains(got, "The provider rejected the request") {
		t.Errorf("a genuine fatal error lost its error introduction or its text: %q", got)
	}
}

// a6WrapperRe is the fixed lead-in the stored task result puts before the
// run's reason when the task will be tried again.
var a6WrapperRe = regexp.MustCompile(`^The previous run of this task failed \(attempt \d+ of \d+\): `)

// a6FailedRun drives ONE failed worker turn on a task with the lifecycle store
// wired, and returns the loop, the task, the run's session id and a reader over
// everything logged at DEBUG and above.
func a6FailedRun(t *testing.T, maxAttempts *int, terr error) (*AgentLoop, *task.Task, string, *session.LifecycleStore, func() string) {
	t.Helper()
	isolateSensitiveValueReplacer(t)
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
	ls := session.NewLifecycleStore(filepath.Join(t.TempDir(), "session_lifecycle"))
	ensureOrdinaryGoalRuntimeForTest(t, al)
	al.SetSessionMessagingStores(al.GetMessageInboxStore(), ls)
	al.taskExecutor.SetLifecycleStore(ls)
	readLog := captureLogFile(t, logger.DEBUG) // DEBUG: a lowered log level must not hide the bug
	tk := newRunLoopTask(t, al, maxAttempts)
	claimed, err := al.taskStore.ClaimForRun(tk.ID, time.Now())
	if err != nil {
		t.Fatalf("ClaimForRun: %v", err)
	}
	sid, serr := al.taskExecutor.createTaskSessionSync(claimed)
	if serr != nil || sid == "" {
		t.Fatalf("createTaskSessionSync: %q %v", sid, serr)
	}
	al.taskExecutor.executeTaskRun(context.Background(), claimed, sid, "", nil,
		func(string) (string, error) { return "", terr })
	return al, tk, sid, ls, readLog
}

func a6ProviderErr(status int) error {
	return fmt.Errorf("LLM call failed after retries: %w", &common.ProviderError{Status: status, Body: "x", BodyPreview: "x"})
}

// A6 (round 3 correction): the second lifecycle transition seen on a failed
// run is `state:"stopped"` from task_executor_judge.go::supersedeTaskSession,
// called when the run restarts (attempt n of m, n < m), NOT from
// finalizeTaskLifecycle. The final attempt takes the other path
// (finalizeTaskLifecycle / task_failed); both cases are run here. The CA ruling
// is a plain code fix: do not move an already-terminal session again.
//
// The check does not depend on the log level: the log is captured at DEBUG, so
// a fix that merely logs the "immutable" error at a lower level still fails.
// Round 4 (CA ruling 17:59Z): no new seam. The cover is the stored record plus
// the DEBUG log. The stored-record check (state failed, reason execution_error)
// cannot go red on a restored second call, because the store REFUSES that
// write and the record stays as it was; the DEBUG-log check is the one that
// goes red. A fix that swallows the refusal with no log at all is an accepted
// gap, covered by the checker's diff read. Mutant for the checker: put the
// second transition call back; the DEBUG-log check must go red.
func TestHonest2181_A6_FailedRunDoesNotTransitionATerminalLifecycle(t *testing.T) {
	one := 1
	for _, tc := range []struct {
		name        string
		maxAttempts *int
	}{
		{"restart_path_attempt_1_of_3_supersedeTaskSession", nil},
		{"final_attempt_path_finalizeTaskLifecycle", &one},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, sid, ls, readLog := a6FailedRun(t, tc.maxAttempts, a6ProviderErr(404))
			rec, lerr := ls.Load(sid)
			if lerr != nil || rec.State != session.LifecycleFailed || rec.FailedReason != "execution_error" {
				t.Fatalf("BLOCKED: the run's lifecycle record is not failed/execution_error (%v, %+v)", lerr, rec)
			}
			log := readLog()
			for _, bad := range []string{"terminal record is immutable", "dual-store transition failed"} {
				if strings.Contains(log, bad) {
					t.Errorf("a failed run moved an already-terminal lifecycle record again (log carries %q):\n%s", bad, log)
				}
			}
		})
	}
}

// A6 (task_run_loop.go finishRunTurn, "execution error: "+plain): the typed
// code the turn error classified to is dropped; the stored reason carries only
// the plain sentence, which is shared by several codes. CA ruling: no new
// field; the reason text itself starts with the code. Round 3 (Opus check):
// the fixed wrapper `The previous run of this task failed (attempt n of m): `
// is stripped and the REMAINDER must start with `<code>: `; the old lead-in
// followed by a code (`execution error: <code>: ...`) is rejected; two
// different codes are tested so a fix that writes provider_error for every
// failure fails. A provider that answered with any status of 400 or more is an
// API failure (§14.1); a refused connection is a network failure. A task
// record is read outside a chat, so it carries the outside-chat sentence
// (§13.2, §13.8.4).
func TestHonest2181_A6_FailedRunStoresTheClassifiedCause(t *testing.T) {
	answered := func(status int) func(*testing.T) error {
		return func(*testing.T) error { return a6ProviderErr(status) }
	}
	// The network sentence differs by voice; the spec's outside-chat form.
	const networkOutsideChat = "The model provider can't be reached. Check your network or proxy, then retry."
	for _, tc := range []struct {
		name    string
		failure func(t *testing.T) error
		want    LLMErrorCode
		plain   string
	}{
		{"provider_error", answered(404), CodeProviderError, UserMessageForCode(CodeProviderError)},
		{"provider_error_503", answered(503), CodeProviderError, UserMessageForCode(CodeProviderError)},
		{"network_refused", refusedConnectionErr, CodeNetwork, networkOutsideChat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			terr := tc.failure(t)
			if code := TranslateTurnError(terr).Code; code != tc.want {
				t.Fatalf("BLOCKED: fixture classifies to %q, want %q", code, tc.want)
			}
			al, tk, _, _, _ := a6FailedRun(t, nil, terr)
			got, gerr := al.taskStore.Get(tk.ID)
			if gerr != nil {
				t.Fatalf("Get: %v", gerr)
			}
			reason := a6WrapperRe.ReplaceAllString(got.Result, "")
			if reason == got.Result {
				t.Fatalf("BLOCKED: the stored result %q has no fixed wrapper to strip", got.Result)
			}
			wantPrefix := string(tc.want) + ": "
			if !strings.HasPrefix(reason, wantPrefix) {
				t.Errorf("the run's reason %q does not start with %q", reason, wantPrefix)
			}
			if strings.HasPrefix(reason, "execution error: ") {
				t.Errorf("the reason still opens with the old lead-in: %q", reason)
			}
			if !strings.Contains(reason, tc.plain) {
				t.Errorf("the reason %q lost the plain message %q", reason, tc.plain)
			}
		})
	}
}

// A7 (task_trigger.go markMissedFires/recordMissed → tellOwnerMissedFires): a
// fire missed while the app was down is written as a "missed" run record, and
// the owner is told ONCE. CA ruling 22 Dec 2026 17:27Z: the ruled line goes
// straight OUT on the message bus, via bus.TryPublishOutbound
// (bus.OutboundMessage{Channel, ChatID, Content}) — the same route
// goal_reminder_pause_delivery.go::enqueueGoalReminderPause uses. The notice
// must NOT go through the AsyncNotifier: Notify puts the line on the INBOUND
// bus as a "system" message, which loop_inbound.go::processSystemMessage turns
// into a full agent turn — the person gets whatever the model writes instead
// of the ruled line, it costs a model call, and an agent could redo the
// missed job. RED today for exactly that reason: today the line goes through
// Notify, so the outbound read finds nothing and the inbound check finds a
// system message.
//
// The line itself is exact and complete:
// `"<routine>" did not run on <Weekday D Month>: Omnipus was not running at
// that time.` — nothing before it, nothing after it (matched by equality,
// not Contains; round-4 ruling F3). <day> is the weekday plus the date of
// the MISSED run in the routine's own time zone (`Thursday 10 December`).
// The fixture uses America/Los_Angeles with the missed instant at 03:00 UTC,
// so the local date differs from the UTC date, and the boot happens more
// than a day later, so the boot day differs too. The notice is sent only
// for instants this boot newly recorded as missed (the store's durable,
// once-per-instant suppression): boots 2 and 3 use a freshly opened task
// store and a new scheduler (nothing kept in memory), and the outbound bus
// must still hold exactly one line.
//
// One line per missed LOCAL day is TestHonest2181_A7_MissedFireSendsOneLinePerMissedLocalDay,
// one line for EACH of two missed local days (complete ordered line set) is
// TestHonest2181_A7_MissedFireSendsOneLineForEachMissedLocalDay; the
// no-source-chat case (FR-L2-8: centre event, no chat line) is
// TestHonest2181_A7_MissedFireWithNoSourceChatRaisesCentreEntryAndNoChatLine; the
// full-queue case (Warn, boot continues, record still saved) is
// TestHonest2181_A7_MissedFireWhenTheOutboundQueueIsFullWarnsAndTheBootContinues;
// the durable already-recorded suppression on a fresh boot is
// TestHonest2181_A7_MissedFireAlreadyRecordedOccurrenceIsNotToldAgain.
func TestHonest2181_A7_MissedFireTellsTheOwnerOnceNotTwice(t *testing.T) {
	// A real task-tool source: a routine created from an irc chat (CA steer
	// 22 Dec: the task tool never creates a web-chat source chat). The route
	// assertion checks Channel/ChatID verbatim, whatever they are.
	a7MissedFire(t, "irc", "owner-nick")
}

// The A7 tests read the two bus queues DIRECTLY after each boot returned —
// no background reader, no polling, no quiet window, no timeouts (CA steer on
// CHECK finding F5, which replaced the round-1 drain goroutine and its 250 ms
// settle). That is deterministic because the sweep's producer is synchronous
// and there is no other consumer: markMissedFires runs on the caller's stack
// inside task_trigger.go::PrepareAfterPhysicalBoot; today's Notify route
// publishes through async_notify_retry.go::publishAsyncNotify on the caller's
// stack (a blocking PublishInbound with bounded retries); the ruled route
// bus.TryPublishOutbound is non-blocking by contract. The loop fixture is
// constructed but never Run() (loop.go::Run is the only inbound consumer) and
// no channel Manager is wired, so nothing else drains or fills either queue.
type a7BusRead struct {
	outbound []bus.OutboundMessage
	inbound  []bus.InboundMessage
}

// a7DrainBus empties both bus directions without waiting and returns exactly
// what was buffered. It never blocks (each receive has a default arm). Call
// it only once no producer can still be running — true after every boot(…)
// in these tests, whose last statement is the scheduler's Stop.
func a7DrainBus(al *AgentLoop) a7BusRead {
	var r a7BusRead
	for {
		select {
		case m := <-al.bus.OutboundChan():
			r.outbound = append(r.outbound, m)
		case m := <-al.bus.InboundChan():
			r.inbound = append(r.inbound, m)
		default:
			return r
		}
	}
}

// collect drains both directions and appends them onto a running total, so
// assertions can span several boots. NOT for the full-queue test, which must
// never make room on the outbound side.
func (r *a7BusRead) collect(al *AgentLoop) {
	d := a7DrainBus(al)
	r.outbound = append(r.outbound, d.outbound...)
	r.inbound = append(r.inbound, d.inbound...)
}

// a7DrainInbound empties ONLY the inbound direction without waiting and
// returns what was buffered — the full-queue test uses this, because a both-
// direction drain would empty the outbound fillers the test later counts.
func a7DrainInbound(al *AgentLoop) []bus.InboundMessage {
	var got []bus.InboundMessage
	for {
		select {
		case m := <-al.bus.InboundChan():
			got = append(got, m)
		default:
			return got
		}
	}
}

func (r *a7BusRead) outboundTotal() int { return len(r.outbound) }
func (r *a7BusRead) inboundTotal() int  { return len(r.inbound) }

// matchingOutbound counts outbound notices that mention nameForAny at all
// (any text — the "it tried" count) and those whose Content is wantLine
// EXACTLY (the ruled line, nothing before it, nothing after it).
func (r *a7BusRead) matchingOutbound(wantLine, nameForAny string) (matching, anyPred int) {
	for _, m := range r.outbound {
		if !strings.Contains(m.Content, nameForAny) {
			continue
		}
		anyPred++
		if m.Content == wantLine {
			matching++
		}
	}
	return matching, anyPred
}

// a7Route renders a bus message's route and text for failure messages.
func a7Route(channel, chatID, content string) string {
	return channel + "|" + chatID + "|" + content
}

func (r *a7BusRead) inboundContents() []string {
	out := make([]string, 0, len(r.inbound))
	for _, m := range r.inbound {
		out = append(out, a7Route(m.Channel, m.ChatID, m.Content))
	}
	return out
}

func (r *a7BusRead) outboundContents() []string {
	out := make([]string, 0, len(r.outbound))
	for _, m := range r.outbound {
		out = append(out, a7Route(m.Channel, m.ChatID, m.Content))
	}
	return out
}

// outboundTexts returns just the Content of every drained outbound message,
// in arrival order — the complete-list oracle of the two-local-day test.
func (r *a7BusRead) outboundTexts() []string {
	out := make([]string, 0, len(r.outbound))
	for _, m := range r.outbound {
		out = append(out, m.Content)
	}
	return out
}

// wrongRoute lists outbound notices that did not address channel:chat
// DIRECTLY (the ruled shape: the outbound Channel and ChatID carry the
// routine's SourceChannel/SourceChatID verbatim — no "system" wrapping
// anywhere on this route).
func (r *a7BusRead) wrongRoute(channel, chat string) []string {
	var wrong []string
	for _, m := range r.outbound {
		if m.Channel != channel || m.ChatID != chat {
			wrong = append(wrong, a7Route(m.Channel, m.ChatID, m.Content))
		}
	}
	return wrong
}

// a7RequireOccurrenceSet requires the missed records to carry exactly the
// independently derived instants as their occurrence_ms — the SET, not only
// the count (CHECK note on the round-1 report's stronger-than-true claim).
// Both sides are compared as sorted sequences, so storage order cannot mask
// a difference, and a duplicate on either side fails.
func a7RequireOccurrenceSet(t *testing.T, records []task.TaskRun, wantMs []int64) {
	t.Helper()
	got := make([]int64, 0, len(records))
	for _, r := range records {
		if r.OccurrenceMs == nil {
			t.Fatalf("BLOCKED: a missed record for a recurring task carries no occurrence_ms: %+v", r)
		}
		got = append(got, *r.OccurrenceMs)
	}
	want := append([]int64(nil), wantMs...)
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if len(got) != len(want) {
		t.Fatalf("BLOCKED: missed-record occurrence set differs: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("BLOCKED: missed-record occurrence set differs: got %v, want %v", got, want)
		}
	}
}

// a7WarnMatchesReason reports whether the captured slog output holds ONE
// WARN-level record that names taskID, says the owner was NOT told, AND
// carries the case's own reason substring — all four on that ONE record. The
// two family phrases are the ruled not-told family
// task_trigger.go::tellOwnerMissedFires already logs ("missed fire not told
// to the owner …" for no source chat and for no notifier; "could not tell the
// owner about a missed fire" for a failed delivery); the queue-full case the
// CA ruled (22 Dec 17:27Z) is the third member of that same family. Level AND
// message AND this task's id are matched on the ONE record — never as a bare
// substring over the whole capture, which unrelated WARN records
// (recordMissed's own "recorded, not replayed", the session stats flusher)
// could satisfy (CHECK finding F2). Reason round 3 (CA ruling 23:21Z): the
// round-2 matcher accepted ANY not-told-family WARN naming the task id, so a
// Warn with the WRONG reason passed — run 1 of this round shows both call
// sites green while the two production reasons are swapped. The reason
// argument pins the case: the no-source call site requires "the routine has
// no source chat" (task_trigger.go's no-source Warn) and the queue-full call
// site requires "the outbound queue is full or closed", so the two reasons
// cannot stand in for each other. Task-id round 4 (CA ruling, ChatGPT
// re-check): the task id on the record must match EXACTLY —
// a7RecordNamesTask below — so a Warn naming a different task whose id
// merely starts with this one cannot satisfy the matcher.

// a7RecordNamesTask reports whether the ONE record line names exactly taskID
// in its task_id field: the value after task_id= IS the id and ends at a
// space, a quote, or the end of the line, in both slog text forms the logs
// really show — the unquoted form the text handler writes for values without
// special characters, and the quoted form it writes when the value needs
// quoting. The rounds-2/3 check (`strings.Contains(line, "task_id="+taskID)`)
// passed a Warn naming task `<real id>-unrelated` (re-check held-out mutant
// queue-wrong-task-prefix-run18: the queue-full test went green on it).
func a7RecordNamesTask(line, taskID string) bool {
	for off := 0; ; {
		i := strings.Index(line[off:], "task_id=")
		if i < 0 {
			return false
		}
		i += off
		val := line[i+len("task_id="):]
		if strings.HasPrefix(val, `"`) {
			// quoted form: the value ends at the next closing quote
			if end := strings.Index(val[1:], `"`); end >= 0 && val[1:1+end] == taskID {
				return true
			}
		} else if end := strings.IndexAny(val, ` "`); end >= 0 {
			// unquoted form: the value ends at the first space or quote
			if val[:end] == taskID {
				return true
			}
		} else {
			// unquoted form at end of line
			if val == taskID {
				return true
			}
		}
		off = i + len("task_id=")
	}
}

func a7WarnMatchesReason(captured, taskID, reasonSubstring string) bool {
	for _, line := range strings.Split(captured, "\n") {
		if !strings.Contains(line, "level=WARN") {
			continue
		}
		if !a7RecordNamesTask(line, taskID) {
			continue
		}
		if !strings.Contains(line, "missed fire not told to the owner") &&
			!strings.Contains(line, "could not tell the owner") {
			continue
		}
		if !strings.Contains(line, reasonSubstring) {
			continue
		}
		return true
	}
	return false
}

func a7MissedFire(t *testing.T, srcChannel, srcChat string) {
	t.Helper()
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	// The ruled route addresses the owner's chat directly on the OUTBOUND
	// bus. The old expected inbound wrapping (Channel "system", ChatID
	// "<channel>:<chat>") named the ruled-out path and goes with it.
	wantChannel, wantChat := srcChannel, srcChat
	const tz = "America/Los_Angeles"
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		t.Fatalf("BLOCKED: time zone data unavailable: %v", lerr)
	}
	var wantLine string

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	// First 03:00 UTC strictly after now+1min: 19:00 or 20:00 the day BEFORE,
	// in Los Angeles, so UTC date and local date differ.
	now := clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=WEEKLY;COUNT=5", tz
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: srcChannel, SourceChatID: srcChat,
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	missed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	// Pin the arming to the rule's own first occurrence (FREQ=WEEKLY from
	// dtstart=occ): the expected line below is derived from THAT instant by
	// rrule semantics, not from whatever the engine armed (CHECK Q1).
	if !missed.Equal(occ) {
		t.Fatalf("BLOCKED: the engine armed %s, want the rule's first weekly occurrence %s", missed, occ)
	}
	s1.Stop()
	local := missed.In(loc)
	if local.Format("2006-01-02") == missed.UTC().Format("2006-01-02") {
		t.Fatalf("BLOCKED: fixture local date equals UTC date (%s)", local)
	}
	wantLine = fmt.Sprintf(`"renewal-burn-sweep" did not run on %s: Omnipus was not running at that time.`,
		local.Format("Monday 2 January"))
	clk.Advance(missed.Sub(clk.Now()) + 26*time.Hour) // boot more than a day after the missed fire

	var view a7BusRead
	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		if err := s.StartAfterPhysicalBoot(); err != nil {
			t.Fatalf("StartAfterPhysicalBoot: %v", err)
		}
		if err := s.Reconcile(); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		s.Stop()
		view.collect(al)
	}
	boot(store)
	records := missedRuns(t, store, tsk.ID)
	if got := len(records); got != 1 {
		t.Fatalf("BLOCKED: expected one missed run record, got %d", got)
	}
	if records[0].OccurrenceMs == nil || *records[0].OccurrenceMs != occ.UnixMilli() {
		t.Fatalf("BLOCKED: the missed record's occurrence is %v, want the armed instant %d", records[0].OccurrenceMs, occ.UnixMilli())
	}
	if m, anyPred := view.matchingOutbound(wantLine, "renewal-burn-sweep"); m != 1 {
		t.Errorf("after the first boot: %d outbound notices equal %q (%d mention the routine), want exactly 1 — the ruled route is bus.TryPublishOutbound, not the AsyncNotifier", m, wantLine, anyPred)
	}
	if got := view.inboundTotal(); got != 0 {
		t.Errorf("after the first boot the INBOUND bus holds %d messages (%v), want 0 — a notice there starts a full agent turn (loop_inbound.go processSystemMessage)", got, view.inboundContents())
	}
	if wrong := view.wrongRoute(wantChannel, wantChat); len(wrong) > 0 {
		t.Errorf("the notice went somewhere other than %s:%s on the outbound bus: %v", wantChannel, wantChat, wrong)
	}
	clk.Advance(time.Minute)
	boot(task.New(tasksDir)) // fresh store and scheduler: nothing kept in memory
	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	if outCount := view.outboundTotal(); outCount != 1 {
		t.Errorf("after three boots the outbound bus holds %d notices, want exactly 1: %q", outCount, view.outboundContents())
	}
	if inCount := view.inboundTotal(); inCount != 0 {
		t.Errorf("after three boots the INBOUND bus holds %d messages (%v), want 0 (no agent turn)", inCount, view.inboundContents())
	}
	if m, anyPred := view.matchingOutbound(wantLine, "renewal-burn-sweep"); m != 1 || anyPred != 1 {
		t.Errorf("after three boots: %d matching outbound notices, %d notices for the routine; want 1 and 1 (sent durably, not repeated)", m, anyPred)
	}
	if wrong := view.wrongRoute(wantChannel, wantChat); len(wrong) > 0 {
		t.Errorf("the notice went somewhere other than %s:%s on the outbound bus: %v", wantChannel, wantChat, wrong)
	}
}

// A7, one line per missed LOCAL day (the ruled line's grouping): the fixture
// arms an FREQ=HOURLY;INTERVAL=2 rule at 10:00 UTC and boots 21 h later, so
// eleven missed instants are recorded spanning TWO UTC days that all fall on
// ONE America/Los_Angeles local day (03:00–23:00). The owner must get
// exactly ONE line for that day — grouping by UTC day or by instant both
// fail here — and later boots must not add to it. The eleven instants are
// derived from the rrule semantics (FREQ=HOURLY;INTERVAL=2 from dtstart,
// independent of the implementation), never from running the code; the
// BLOCKED guards pin the fixture's one-local-day / two-UTC-day property.
// RED today for the same route reason as the test above.
func TestHonest2181_A7_MissedFireSendsOneLinePerMissedLocalDay(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	const tz = "America/Los_Angeles"
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		t.Fatalf("BLOCKED: time zone data unavailable: %v", lerr)
	}

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	// First 10:00 UTC strictly after now+1min.
	now := clk.Now().UTC()
	arm := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC)
	for !arm.After(now.Add(time.Minute)) {
		arm = arm.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=HOURLY;INTERVAL=2", tz
	dtstart := arm.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		// A real task tool source: a routine created from an irc chat (the
		// route assertion needs Channel/ChatID verbatim — CA steer 22 Dec).
		SourceChannel: "irc", SourceChatID: "day-owner-nick",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	armed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	if !armed.Equal(arm) {
		t.Fatalf("BLOCKED: the engine armed %s, want the rule's first occurrence %s", armed, arm)
	}
	s1.Stop()

	// The window [arm, arm+21h] holds eleven INTERVAL=2 occurrences
	// (10:00 .. next day 06:00 UTC), under the documented 20-instant boot
	// cap (docs/calendar.md), so the cap cannot clip the fixture.
	var instants []time.Time
	for k := 0; k < 11; k++ {
		instants = append(instants, arm.Add(time.Duration(2*k)*time.Hour))
	}
	firstDay := instants[0].In(loc).Format("2006-01-02")
	utcDays := map[string]bool{}
	for _, ts := range instants {
		if d := ts.In(loc).Format("2006-01-02"); d != firstDay {
			t.Fatalf("BLOCKED: fixture instant %s leaves the local day %s", ts, firstDay)
		}
		utcDays[ts.UTC().Format("2006-01-02")] = true
	}
	if len(utcDays) != 2 {
		t.Fatalf("BLOCKED: fixture spans %d UTC days, want 2", len(utcDays))
	}
	wantLine := fmt.Sprintf(`"renewal-burn-sweep" did not run on %s: Omnipus was not running at that time.`,
		instants[0].In(loc).Format("Monday 2 January"))

	clk.Advance(armed.Sub(clk.Now()) + 21*time.Hour)
	var view a7BusRead
	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		if err := s.StartAfterPhysicalBoot(); err != nil {
			t.Fatalf("StartAfterPhysicalBoot: %v", err)
		}
		if err := s.Reconcile(); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		s.Stop()
		view.collect(al)
	}
	boot(store)
	records := missedRuns(t, store, tsk.ID)
	if got := len(records); got != len(instants) {
		t.Fatalf("BLOCKED: expected %d missed records for the independently derived instants, got %d", len(instants), got)
	}
	// The records must carry the DERIVED instants themselves as their
	// occurrence_ms — the set, not only the count (CHECK note; OccurrenceMs
	// is the calendar join key, pkg/task/run_store.go::TaskRun).
	wantMs := make([]int64, 0, len(instants))
	for _, ts := range instants {
		wantMs = append(wantMs, ts.UnixMilli())
	}
	a7RequireOccurrenceSet(t, records, wantMs)
	if m, _ := view.matchingOutbound(wantLine, "renewal-burn-sweep"); m != 1 {
		t.Errorf("eleven missed instants on one local day gave %d outbound notices equal %q, want exactly 1 (one line per missed LOCAL day)", m, wantLine)
	}
	if got := view.inboundTotal(); got != 0 {
		t.Errorf("the INBOUND bus holds %d messages (%v), want 0 (no agent turn)", got, view.inboundContents())
	}
	clk.Advance(time.Minute)
	boot(task.New(tasksDir)) // fresh store and scheduler: nothing kept in memory
	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	if outCount := view.outboundTotal(); outCount != 1 {
		t.Errorf("after three boots the outbound bus holds %d notices, want exactly 1 (one line, no repeats): %q", outCount, view.outboundContents())
	}
	if inCount := view.inboundTotal(); inCount != 0 {
		t.Errorf("after three boots the INBOUND bus holds %d messages (%v), want 0 (no agent turn)", inCount, view.inboundContents())
	}
}

// FR-L2-8/S-L2-08 replaces A7's no-source warning with one schedule_failed
// event. Across three boots both chat buses remain empty, the missed record
// stays unique, and the event carries the task identity and §13.6 body.
func TestHonest2181_A7_MissedFireWithNoSourceChatRaisesCentreEntryAndNoChatLine(t *testing.T) {
	slogCap := captureDefaultSlog(t, slog.LevelWarn)
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	collector := &taskNotificationCollector{}
	al.SetTaskNotificationHook(collector.hook)
	var view a7BusRead

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	now := clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=WEEKLY;COUNT=5", "UTC"
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: "", SourceChatID: "",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	missed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	s1.Stop()
	clk.Advance(missed.Sub(clk.Now()) + 26*time.Hour)

	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		if err := s.StartAfterPhysicalBoot(); err != nil {
			t.Fatalf("StartAfterPhysicalBoot: %v", err)
		}
		if err := s.Reconcile(); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		s.Stop()
		view.collect(al)
	}
	boot(store)
	if got := len(missedRuns(t, store, tsk.ID)); got != 1 {
		t.Fatalf("BLOCKED: the missed record must be written even with no source chat; got %d", got)
	}
	clk.Advance(time.Minute)
	boot(task.New(tasksDir)) // fresh store and scheduler: nothing kept in memory
	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	if outCount := view.outboundTotal(); outCount != 0 {
		t.Errorf("a routine with no source chat was told on the OUTBOUND bus anyway: %q", view.outboundContents())
	}
	if inCount := view.inboundTotal(); inCount != 0 {
		t.Errorf("a routine with no source chat was told on the INBOUND bus anyway (%v) — that starts an agent turn", view.inboundContents())
	}
	events := collector.ofKind("schedule_failed")
	if len(events) != 1 {
		t.Fatalf("FR-L2-8: three boots with one newly recorded missed run produce exactly one schedule_failed event; got %+v", events)
	}
	if events[0].taskID != tsk.ID || events[0].taskTitle != tsk.Title || events[0].runID != "" {
		t.Errorf("FR-L2-8: task target has the routine id/title and no run id; got %+v", events[0])
	}
	wantBody := wantMissedRunBody(missed.In(time.UTC).Format("Monday 2 January"))
	if events[0].cause != wantBody {
		t.Errorf("FR-L2-8/§13.6: want frozen missed-run body %q, got %q", wantBody, events[0].cause)
	}
	if got := len(missedRuns(t, task.New(tasksDir), tsk.ID)); got != 1 {
		t.Errorf("FR-L2-8: later boots must not duplicate the missed record; got %d", got)
	}
	if a7WarnMatchesReason(slogCap.String(), tsk.ID, "the routine has no source chat") ||
		a7WarnMatchesReason(slogCap.String(), tsk.ID, "waits for the #1604 notification centre") {
		t.Errorf("FR-L2-8: the no-source waiting warning is removed; log:\n%s", slogCap.String())
	}
}

// A7, full outbound queue (CA ruling 22 Dec 17:27Z, third clause): the ruled
// route bus.TryPublishOutbound is NON-BLOCKING — pkg/bus/bus.go::
// TryPublishOutbound returns false on a full buffer or a closed bus — and the
// ruling requires a WARN record when the queue is full, with the boot
// continuing and the missed bookkeeping saved. The fixture fills the outbound
// queue to capacity and never drains it (the loop is never Run() and no
// channel Manager is wired, so there is no consumer), so every enqueue the
// sweep attempts is deterministically rejected. RED today: today's route is
// the AsyncNotifier, which publishes the line on the INBOUND bus instead —
// the inbound check fails and no not-told WARN exists at all. A fix that
// BLOCKS on the full queue instead of trying once fails differently: the boot
// above hangs until the 10 s Notify-style deadline — a stuck sweep, not a
// WARN-and-continue (this shape is pinned by the ruling naming
// TryPublishOutbound, not by a timing oracle).
func TestHonest2181_A7_MissedFireWhenTheOutboundQueueIsFullWarnsAndTheBootContinues(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	// The queue-full WARN and recordMissed's own WARN both go through the
	// process-global slog default; capture at WARN into the shared race-free
	// sink (test_helpers_test.go::captureDefaultSlog, previous default
	// restored via t.Cleanup).
	slogCap := captureDefaultSlog(t, slog.LevelWarn)

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	now := clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=WEEKLY;COUNT=5", "UTC"
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: "irc", SourceChatID: "full-owner-nick",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	missed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	if !missed.Equal(occ) {
		t.Fatalf("BLOCKED: the engine armed %s, want the rule's first weekly occurrence %s", missed, occ)
	}
	s1.Stop()

	// Fill the outbound queue to capacity and pin the capacity: the fill loop
	// stops at the first rejected enqueue (64 = pkg/bus/bus.go
	// defaultBusBufferSize) and the very next call must be rejected too. No
	// consumer exists, so the queue stays full through both boots below.
	filler := bus.OutboundMessage{Channel: "irc", ChatID: "#queue-filler", Content: "queue-filler"}
	capacity := 0
	for al.bus.TryPublishOutbound(filler) {
		capacity++
	}
	if capacity != 64 {
		t.Fatalf("BLOCKED: the outbound queue took %d messages before rejecting, want the bus capacity 64 (pkg/bus/bus.go defaultBusBufferSize)", capacity)
	}
	if al.bus.TryPublishOutbound(filler) {
		t.Fatalf("BLOCKED: the outbound queue accepted a message past its fill point; the fixture queue is not full")
	}
	clk.Advance(missed.Sub(clk.Now()) + 26*time.Hour)

	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		if err := s.StartAfterPhysicalBoot(); err != nil {
			t.Fatalf("StartAfterPhysicalBoot: %v", err)
		}
		if err := s.Reconcile(); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		s.Stop()
	}
	boot(store)
	// The missed record is saved even though the notice could not be enqueued:
	// suppressing the notice must not suppress the bookkeeping.
	records := missedRuns(t, store, tsk.ID)
	if got := len(records); got != 1 {
		t.Fatalf("BLOCKED: expected the missed run record to be saved despite the full queue, got %d", got)
	}
	if records[0].OccurrenceMs == nil || *records[0].OccurrenceMs != occ.UnixMilli() {
		t.Fatalf("BLOCKED: the missed record's occurrence is %v, want the armed instant %d", records[0].OccurrenceMs, occ.UnixMilli())
	}
	// Nothing may reach the INBOUND bus: a notice there starts a full agent
	// turn (loop_inbound.go processSystemMessage) — the ruled-out route.
	// Inbound ONLY: a both-direction drain here would empty the outbound
	// fillers the next assertion counts.
	if gotIn := a7DrainInbound(al); len(gotIn) != 0 {
		t.Errorf("with the outbound queue full the INBOUND bus holds %d messages (%v), want 0 — the line must not take the inbound route", len(gotIn), inboundTexts(a7BusRead{inbound: gotIn}))
	}
	// The rejected enqueue added nothing to the full queue (and a blocking
	// route would have hung the boot above instead).
	if got := len(al.bus.OutboundChan()); got != 64 {
		t.Errorf("the outbound queue holds %d messages after the boot, want the 64 fillers (the rejected notice must not enqueue)", got)
	}
	// The ruling's WARN: a record naming THIS task, at WARN level, saying the
	// owner was not told BECAUSE the outbound queue is full or closed.
	// recordMissed's own "recorded, not replayed" record also names the task
	// at WARN — a7WarnMatchesReason requires the not-told family AND the
	// queue-full reason on the same record, so that record cannot satisfy it
	// (and the no-source reason cannot stand in for this one: reason round 3).
	if !a7WarnMatchesReason(slogCap.String(), tsk.ID, "the outbound queue is full or closed") {
		t.Errorf("no WARN record naming task %s says the owner was not told because the outbound queue is full or closed; captured log:\n%s", tsk.ID, slogCap.String())
	}
	// The boot continues: a later boot still records the NEXT missed instant
	// (a new one — weekly rule, re-anchored past the first) and tells nothing
	// inbound. The queue is still full, so this boot's notice is rejected too.
	clk.Advance(8 * 24 * time.Hour)
	boot(task.New(tasksDir)) // fresh store and scheduler: nothing kept in memory
	records2 := missedRuns(t, task.New(tasksDir), tsk.ID)
	if got := len(records2); got != 2 {
		t.Errorf("after the full-queue boot a later boot recorded %d missed records total, want 2 (the sweep must continue past the rejected enqueue)", got)
	}
	nextOcc := occ.Add(7 * 24 * time.Hour)
	a7RequireOccurrenceSet(t, records2, []int64{occ.UnixMilli(), nextOcc.UnixMilli()})
	if gotIn := a7DrainInbound(al); len(gotIn) != 0 {
		t.Errorf("the later boot told the INBOUND bus anyway (%v), want 0 (still no inbound route)", inboundTexts(a7BusRead{inbound: gotIn}))
	}
	if got := len(al.bus.OutboundChan()); got != 64 {
		t.Errorf("the outbound queue holds %d messages after the later boot, want the 64 fillers still (both notices rejected)", got)
	}
}

// inboundTexts renders a drained read's inbound messages for failure output.
func inboundTexts(d a7BusRead) []string {
	out := make([]string, 0, len(d.inbound))
	for _, m := range d.inbound {
		out = append(out, a7Route(m.Channel, m.ChatID, m.Content))
	}
	return out
}

// A7, one line for EACH missed local day (CA steer on CHECK finding F3: the
// one-day fixture cannot see a second day's line being dropped — mutant
// lines[:1] survived it). The fixture arms FREQ=HOURLY;INTERVAL=4 at 02:00
// UTC and boots 14 h later: instants 02, 06, 10, 14 UTC. In America/Los_Angeles
// the first two fall on one local day (18:00/22:00 PST or 19:00/23:00 PDT) and
// the last two on the NEXT local day (02:00/06:00) — in BOTH zone rules the
// local-day boundary hour (08:00 UTC in PST, 07:00 UTC in PDT) falls between
// the 06 and 10 UTC instants, so the fixture is DST-independent. The owner
// must get EXACTLY TWO lines, one per local day, compared as the COMPLETE
// ordered list against the rrule-derived expectation: a missing, extra,
// duplicated, reordered or wrongly worded day line all fail. Three boots add
// nothing. The four missed records must carry the derived instants as their
// occurrence_ms (set, not only count).
func TestHonest2181_A7_MissedFireSendsOneLineForEachMissedLocalDay(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	const tz = "America/Los_Angeles"
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		t.Fatalf("BLOCKED: time zone data unavailable: %v", lerr)
	}

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	// First 02:00 UTC strictly after now+1min.
	now := clk.Now().UTC()
	arm := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, time.UTC)
	for !arm.After(now.Add(time.Minute)) {
		arm = arm.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=HOURLY;INTERVAL=4", tz
	dtstart := arm.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: "irc", SourceChatID: "days-owner-nick",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	armed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	if !armed.Equal(arm) {
		t.Fatalf("BLOCKED: the engine armed %s, want the rule's first occurrence %s", armed, arm)
	}
	s1.Stop()

	// The window [arm, arm+14h] holds exactly four INTERVAL=4 occurrences
	// (02:00, 06:00, 10:00, 14:00 UTC), under the documented 20-instant boot
	// cap (docs/calendar.md), so the cap cannot clip the fixture.
	var instants []time.Time
	for k := 0; k < 4; k++ {
		instants = append(instants, arm.Add(time.Duration(4*k)*time.Hour))
	}
	day1 := instants[0].In(loc).Format("2006-01-02")
	day2 := instants[2].In(loc).Format("2006-01-02")
	if instants[1].In(loc).Format("2006-01-02") != day1 ||
		instants[3].In(loc).Format("2006-01-02") != day2 || day1 == day2 {
		t.Fatalf("BLOCKED: fixture local days are %s / %s / %s / %s, want two instants on each of two days",
			instants[0].In(loc), instants[1].In(loc), instants[2].In(loc), instants[3].In(loc))
	}
	wantLines := []string{
		fmt.Sprintf(`"renewal-burn-sweep" did not run on %s: Omnipus was not running at that time.`, instants[0].In(loc).Format("Monday 2 January")),
		fmt.Sprintf(`"renewal-burn-sweep" did not run on %s: Omnipus was not running at that time.`, instants[2].In(loc).Format("Monday 2 January")),
	}

	clk.Advance(armed.Sub(clk.Now()) + 14*time.Hour)
	var view a7BusRead
	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		if err := s.StartAfterPhysicalBoot(); err != nil {
			t.Fatalf("StartAfterPhysicalBoot: %v", err)
		}
		if err := s.Reconcile(); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		s.Stop()
		view.collect(al)
	}
	boot(store)
	records := missedRuns(t, store, tsk.ID)
	if got := len(records); got != len(instants) {
		t.Fatalf("BLOCKED: expected %d missed records for the independently derived instants, got %d", len(instants), got)
	}
	wantMs := make([]int64, 0, len(instants))
	for _, ts := range instants {
		wantMs = append(wantMs, ts.UnixMilli())
	}
	a7RequireOccurrenceSet(t, records, wantMs)
	// The COMPLETE ordered line set: every drained outbound notice, in order,
	// must be exactly the two day lines — nothing more, nothing less.
	gotLines := view.outboundTexts()
	if len(gotLines) != len(wantLines) {
		t.Errorf("two missed local days gave %d outbound notices (%v), want exactly %d (one line per missed local day)", len(gotLines), view.outboundContents(), len(wantLines))
	}
	for i, want := range wantLines {
		if i >= len(gotLines) {
			break
		}
		if gotLines[i] != want {
			t.Errorf("outbound notice %d = %q, want exactly %q (the complete ordered set of day lines)", i, gotLines[i], want)
		}
	}
	if got := view.inboundTotal(); got != 0 {
		t.Errorf("the INBOUND bus holds %d messages (%v), want 0 (no agent turn)", got, view.inboundContents())
	}
	if wrong := view.wrongRoute(tsk.SourceChannel, tsk.SourceChatID); len(wrong) > 0 {
		t.Errorf("the notices went somewhere other than %s:%s on the outbound bus: %v", tsk.SourceChannel, tsk.SourceChatID, wrong)
	}
	clk.Advance(time.Minute)
	boot(task.New(tasksDir)) // fresh store and scheduler: nothing kept in memory
	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	if outCount := view.outboundTotal(); outCount != len(wantLines) {
		t.Errorf("after three boots the outbound bus holds %d notices, want exactly %d (one line per local day, no repeats): %q", outCount, len(wantLines), view.outboundContents())
	}
	if inCount := view.inboundTotal(); inCount != 0 {
		t.Errorf("after three boots the INBOUND bus holds %d messages (%v), want 0 (no agent turn)", inCount, view.inboundContents())
	}
	gotLines = view.outboundTexts()
	for i, want := range wantLines {
		if i >= len(gotLines) {
			break
		}
		if gotLines[i] != want {
			t.Errorf("after three boots outbound notice %d = %q, want exactly %q (the set never changes)", i, gotLines[i], want)
		}
	}
}

// A7, durable suppression across a real reopen (CA steer on CHECK finding F4):
// a missed record for an occurrence ALREADY exists — an earlier boot recorded
// it and told the owner — while the persisted job is STILL overdue. The test
// then reopens the task store and the scheduler from disk and builds a NEW
// loop/executor with its own fresh bus (not the shared fixture ones), so the
// suppression decision is exercised on exactly the input that distinguishes
// it: an already-recorded, still-overdue instant. Nothing new may be told and
// no duplicate record may appear. GREEN today by design (the store's
// per-instant suppression, pkg/task/run_store.go::RecordMissedOccurrence, and
// task_trigger.go::recordMissed's `return recorded` already do this); it
// kills the mutant where recordMissed reports true even for an
// already-recorded occurrence (CHECK R16) — that tell would then fire on the
// fresh bus.
func TestHonest2181_A7_MissedFireAlreadyRecordedOccurrenceIsNotToldAgain(t *testing.T) {
	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()

	// First process: arm the recurring job the normal way (real scheduler on
	// its own loop), then stop it. The persisted job keeps the armed instant
	// as its pending occurrence.
	al0, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	s1 := NewTaskTriggerScheduler(storePath, store, al0.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	if err := s1.Start(); err != nil {
		t.Fatalf("process 1 Start: %v", err)
	}
	now := clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=WEEKLY;COUNT=5", "UTC"
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: "renewal-burn-sweep", Prompt: "audit renewals", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		SourceChannel: "irc", SourceChatID: "durable-owner-nick",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	if err := store.Create(tsk); err != nil {
		t.Fatalf("create task: %v", err)
	}
	s1.OnTaskUpserted(tsk)
	armed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	if !armed.Equal(occ) {
		t.Fatalf("BLOCKED: the engine armed %s, want the rule's first weekly occurrence %s", armed, occ)
	}
	s1.Stop()

	// The earlier boot: the occurrence was recorded missed (and told). This
	// pre-seeds that durable record directly through the store's suppression
	// API — the same write task_trigger.go::recordMissed makes.
	occMs := occ.UnixMilli()
	if _, recorded, err := store.RecordMissedOccurrence(tsk.ID, &occMs); err != nil || !recorded {
		t.Fatalf("BLOCKED: pre-seeding the earlier boot's missed record failed (recorded=%v, err=%v)", recorded, err)
	}
	if got := len(missedRuns(t, store, tsk.ID)); got != 1 {
		t.Fatalf("BLOCKED: the pre-seed left %d missed records, want 1", got)
	}

	// The job is STILL overdue at the next boot: reopen the stores and the
	// scheduler from disk and build a NEW loop/executor — not the shared ones.
	clk.Advance(occ.Sub(clk.Now()) + 26*time.Hour)
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	store2 := task.New(tasksDir)
	s2 := NewTaskTriggerScheduler(storePath, store2, al.taskExecutor)
	s2.dispatch = (&dispatchRecorder{}).dispatch
	s2.SetClock(clk)
	if err := s2.StartAfterPhysicalBoot(); err != nil {
		t.Fatalf("StartAfterPhysicalBoot: %v", err)
	}
	if err := s2.Reconcile(); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	s2.Stop()
	d := a7DrainBus(al)
	if got := len(d.outbound); got != 0 {
		t.Errorf("an already-recorded overdue occurrence was told again on the OUTBOUND bus of a fresh boot: %q", d.outboundTexts())
	}
	if got := len(d.inbound); got != 0 {
		t.Errorf("an already-recorded overdue occurrence was told again on the INBOUND bus of a fresh boot (%v) — that starts an agent turn", inboundTexts(d))
	}
	records := missedRuns(t, store2, tsk.ID)
	if got := len(records); got != 1 {
		t.Errorf("the fresh boot left %d missed records, want exactly 1 (no duplicate for the already-recorded occurrence)", got)
	}
	a7RequireOccurrenceSet(t, records, []int64{occ.UnixMilli()})
}

// B10 (address_router.go checkPeerAdmission): CA ruling (round 2, a
// CA-driven correction of the author's own earlier assertion, NOT a weakening):
// the refusal must NOT name the other workspace. It must say exactly
// `<agent> is not in this workspace. Use list_agents to see who you can
// message.` No new lookup method. The round-1 test asserted the refusal
// contained "ws-2"; that is wrong under the ruling and is replaced here, with
// a negative assertion added.
func TestHonest2181_B10_RefusalSaysNotInThisWorkspaceAndPointsToListAgents(t *testing.T) {
	f := newAddrFixture(t)
	const elsewhere = "ws-2"
	f.deps.eligible = map[string]bool{elsewhere + "/" + addrReceiver: true}
	_, err := f.r.SendPeer(context.Background(), f.peerReq()) // addressed to ws-1/<receiver>
	if err == nil {
		t.Fatal("BLOCKED: the send was admitted")
	}
	if !errors.Is(err, ErrPeerRefused) {
		t.Fatalf("BLOCKED: not a peer refusal: %v", err)
	}
	want := addrReceiver + " is not in this workspace. Use list_agents to see who you can message."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal %q does not contain %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), elsewhere) {
		t.Errorf("the refusal names the other workspace %q: %v", elsewhere, err)
	}
}

// B10 (round 3, CA ruling 17:50Z): an agent that IS in this workspace but
// cannot take messages (here a worker) is refused with exactly
// `<agent> cannot receive messages from you.`, not with "not in this
// workspace". The two cases are told apart by the agent registry the loop
// already holds (the worker is registered and is not a chat target), no new
// lookup method.
func TestHonest2181_B10_AgentInThisWorkspaceThatCannotTakeMessagesSaysSo(t *testing.T) {
	f := newAddrFixture(t)
	inst, ok := f.al.GetRegistry().GetAgent(addrReceiver)
	if !ok {
		t.Fatalf("BLOCKED: %s is not registered", addrReceiver)
	}
	inst.AgentType = string(config.AgentTypeWorker)
	if inst.IsChatTarget() {
		t.Fatal("BLOCKED: the fixture agent is still a chat target")
	}
	// Round 4 (Opus re-check): a worker in BOTH the registry and the config, so
	// a fix that reads either source (the gateway eligibility check reads the
	// config) sees the same thing.
	cfgFound := false
	for i := range f.al.GetConfig().Agents.List {
		if f.al.GetConfig().Agents.List[i].ID == addrReceiver {
			f.al.GetConfig().Agents.List[i].Type = config.AgentTypeWorker
			cfgFound = true
		}
	}
	if !cfgFound {
		t.Fatalf("BLOCKED: %s is not in the config agent list", addrReceiver)
	}
	f.deps.eligible = map[string]bool{} // a worker owns no eligible main
	_, err := f.r.SendPeer(context.Background(), f.peerReq())
	if err == nil || !errors.Is(err, ErrPeerRefused) {
		t.Fatalf("BLOCKED: expected a peer refusal, got %v", err)
	}
	want := addrReceiver + " cannot receive messages from you."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal %q does not contain %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "not in this workspace") {
		t.Errorf("an agent that is in this workspace is called absent: %v", err)
	}
}

// A6 (OPEN, not ruled by the CA; boot_sweep.go SteerBootRecovery.Run): a
// session classified invalid_edge is refused with an operator notice on EVERY
// boot (44 lines per session in the live log). The issue asks for one notice,
// then stop. Harness: the existing SteerBootRecovery fixtures and the
// steer_classify_test.go helpers. A "second boot" is another Run over the same
// stores.
func TestHonest2181_A6_InvalidEdgeSessionIsNoticedOnceAcrossBoots(t *testing.T) {
	lifecycleDir, unifiedDir := t.TempDir(), t.TempDir()
	lifecycle := session.NewLifecycleStore(lifecycleDir)
	unified, uerr := session.NewUnifiedStore(unifiedDir)
	if uerr != nil {
		t.Fatalf("NewUnifiedStore: %v", uerr)
	}
	closeLoopAndStoreAtCleanup(t, nil, unified)
	steerer := newMetaSession(t, unified, session.SessionTypeChat, "")
	imposter := newMetaSession(t, unified, session.SessionTypeChat, "")
	child := newMetaSession(t, unified, session.SessionTypeDelegate, imposter)
	if err := lifecycle.Persist(&session.LifecycleRecord{
		SessionID: child, State: session.LifecycleFailed, FailedReason: "execution_error", Generation: 1,
		OwnerScopeKind: session.OwnerScopeParentSession, OwnerScopeID: steerer,
		WorkspaceID: "ws-1", AgentID: "worker",
		Origin:    &session.Origin{Kind: session.OriginKindDelegate, CallID: "call-1"},
		SteeredBy: &session.SteeredBy{SteeringSessionID: steerer, RootSessionID: steerer},
	}); err != nil {
		t.Fatalf("Persist: %v", err)
	}
	inboxDir := filepath.Join(t.TempDir(), "session_messages")
	var notices []string
	// Round 3 (CA ruling 17:50Z): one notice across boots is the wanted
	// behaviour, and the marker must be saved durably: every boot reopens all
	// three stores from their directories, so nothing can live in memory.
	boot := func() {
		lifecycle := session.NewLifecycleStore(lifecycleDir)
		unified, err := session.NewUnifiedStore(unifiedDir)
		if err != nil {
			t.Fatalf("reopen UnifiedStore: %v", err)
		}
		closeLoopAndStoreAtCleanup(t, nil, unified)
		inbox := session.NewMessageInboxStore(inboxDir)
		r := &SteerBootRecovery{
			Lifecycle: lifecycle, Sessions: unified, Inbox: inbox,
			Classifier:     NewSteerRecordClassifier(lifecycle, unified),
			OperatorNotice: func(m string) { notices = append(notices, m) },
		}
		if err := r.Run(context.Background()); err != nil {
			t.Fatalf("boot sweep (SteerBootRecovery.Run) returned an error: %v", err)
		}
	}
	refused := func() int {
		n := 0
		for _, m := range notices {
			if strings.Contains(m, child) && strings.Contains(m, "classification invalid_edge") {
				n++
			}
		}
		return n
	}
	boot()
	if got := refused(); got != 1 {
		t.Fatalf("BLOCKED: first boot gave %d invalid_edge notices, want 1 (notices: %v)", got, notices)
	}
	boot()
	boot()
	if got := refused(); got != 1 {
		t.Errorf("invalid_edge notices after three boots = %d, want 1 (one notice, then stop)", got)
	}
	a6RequireNoOtherNotice(t, notices, child, "classification invalid_edge")
}
