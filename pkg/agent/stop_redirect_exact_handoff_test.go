package agent

// Oracle: spec 00a3b7086, FR-036 (line 790), and be-report.md R3-T2/R3-T4
// (lines 208/210). The CA-approved hooks in 58affa134 hold the exact windows.
// Real redirect, Stop, admission, lifecycle and transcript/request operations;
// only the model edge is substituted. No sleeps, canned Stop result or mutant.
// Critical CHECK mutants: remove holdPendingRedirects' hand-over wait; bypass
// beginHandoff's in-flight wait; make settle(false) drop the instruction.
import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

const (
	// An instrument deadline, never an ordering oracle or a claimed duration.
	l4WindowDeadline = 10 * time.Second
	l4WindowAnswer   = "L4 exact-window instruction completed normally"
)

type l4WindowCall struct {
	ctx      context.Context
	messages []providers.Message
	finish   chan struct{}
	once     sync.Once
}

func (c *l4WindowCall) complete() { c.once.Do(func() { close(c.finish) }) }

type l4WindowProvider struct {
	ignoreFirst bool
	mu          sync.Mutex
	calls       []*l4WindowCall
	started     chan *l4WindowCall
	abort       chan struct{}
	abortOnce   sync.Once
	normal      atomic.Int32
}

func newL4WindowProvider(t *testing.T, al *AgentLoop, ignoreFirst bool) *l4WindowProvider {
	t.Helper()
	p := &l4WindowProvider{ignoreFirst: ignoreFirst, started: make(chan *l4WindowCall, 8), abort: make(chan struct{})}
	inst, ok := al.GetRegistry().GetAgent(addrReceiver)
	require.True(t, ok, "exact-window fixture: the real Main agent exists")
	inst.Provider = p
	return p
}

func (p *l4WindowProvider) Chat(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	call := &l4WindowCall{ctx: ctx, messages: append([]providers.Message(nil), messages...), finish: make(chan struct{})}
	p.mu.Lock()
	index := len(p.calls)
	p.calls = append(p.calls, call)
	p.mu.Unlock()
	select {
	case p.started <- call:
	case <-p.abort:
		return nil, context.Canceled
	}
	if p.ignoreFirst && index == 0 {
		// The previous call stays alive after the redirect's own Stop. Only
		// explicit completion below releases it, with an ordinary model answer.
		select {
		case <-call.finish:
		case <-p.abort:
			return nil, context.Canceled
		}
	} else {
		select {
		case <-call.finish:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.abort:
			return nil, context.Canceled
		}
	}
	p.normal.Add(1)
	return &providers.LLMResponse{Content: l4WindowAnswer}, nil
}

func (p *l4WindowProvider) GetDefaultModel() string { return "l4-exact-window" }
func (p *l4WindowProvider) close()                  { p.abortOnce.Do(func() { close(p.abort) }) }
func (p *l4WindowProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func l4WindowAwait(t *testing.T, done <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(l4WindowDeadline):
		t.Fatal(message)
	}
}

func l4WindowNextCall(t *testing.T, p *l4WindowProvider) *l4WindowCall {
	t.Helper()
	select {
	case call := <-p.started:
		return call
	case <-time.After(l4WindowDeadline):
		t.Fatal("exact-window fixture: the expected real model call never started")
		return nil
	}
}

type l4WindowHooks struct {
	handoff  chan struct{}
	waiters  chan string
	admitted chan string
	release  chan struct{}
	once     sync.Once
}

func l4InstallWindowHooks(t *testing.T, sessionID string) *l4WindowHooks {
	t.Helper()
	h := &l4WindowHooks{handoff: make(chan struct{}, 1), waiters: make(chan string, 8), admitted: make(chan string, 4), release: make(chan struct{})}
	previousHandoff, previousWait, previousAdmission := stopRedirectHandoffTestHook, stopRedirectWaitTestHook, ordinaryRedirectAdmittedTestHook
	t.Cleanup(func() {
		stopRedirectHandoffTestHook, stopRedirectWaitTestHook, ordinaryRedirectAdmittedTestHook = previousHandoff, previousWait, previousAdmission
	})
	stopRedirectHandoffTestHook = func(id string) {
		if id != sessionID {
			return // This hook also runs on the nil-pending continuation path.
		}
		select {
		case h.handoff <- struct{}{}:
		default:
		}
		<-h.release // No production mutex is held here (CA hook condition).
	}
	stopRedirectWaitTestHook = func(waiter string) {
		// A production mutex IS held: signal only, never block or take a lock.
		select {
		case h.waiters <- waiter:
		default:
		}
	}
	ordinaryRedirectAdmittedTestHook = func(id string) {
		if id == sessionID {
			select {
			case h.admitted <- id:
			default:
			}
		}
	}
	return h
}

func (h *l4WindowHooks) open() { h.once.Do(func() { close(h.release) }) }

type l4WindowStop struct {
	done   chan struct{}
	result StopResult
	err    error
}

func l4WindowStartStop(al *AgentLoop, sid, person string) *l4WindowStop {
	s := &l4WindowStop{done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.result, s.err = al.StopSession(context.Background(), StopRequest{
			SessionID: sid, By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: person},
		})
	}()
	return s
}

func l4WindowPending(al *AgentLoop, sid string) *pendingRedirect {
	pendingRedirectsMu.Lock()
	defer pendingRedirectsMu.Unlock()
	set := pendingRedirects[pendingRedirectKey{loop: al, sessionID: sid}]
	if len(set) == 1 {
		for pending := range set {
			return pending
		}
	}
	return nil
}

func l4WindowTranscriptCount(t *testing.T, f *addrFixture, sid, instruction string) int {
	t.Helper()
	entries, err := f.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	count := 0
	for _, entry := range entries {
		if entry.Role == "user" && strings.Contains(entry.Content, instruction) {
			count++
		}
	}
	return count
}

func l4WindowOutbound(f *addrFixture) []bus.OutboundMessage {
	var out []bus.OutboundMessage
	for {
		message, more := addrDrainOutbound(f.bus)
		if !more {
			return out
		}
		out = append(out, message)
	}
}

func TestL4ExactWindow_StopDuringHandoffWaitsForAdmission(t *testing.T) {
	for _, channel := range []string{"webchat", "connector"} {
		t.Run(channel, func(t *testing.T) {
			f, _ := bound1931Fixture(t)
			m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
			require.NoError(t, err)
			p := newL4WindowProvider(t, f.al, false)
			h := l4InstallWindowHooks(t, m.ID)
			var stop *l4WindowStop
			// Registered after hook restoration: this joins work BEFORE globals
			// are restored, including on an assertion failure, for -race.
			t.Cleanup(func() {
				h.open()
				p.close()
				if stop != nil {
					l4WindowAwait(t, stop.done, "T2 cleanup: the human Stop did not join")
				}
				await1931Requests(t, f.al)
			})
			instruction := "L4 exact T2 pre-admission instruction for " + channel
			replyChannel, replyChat := "webchat", m.ID
			if channel == "connector" {
				replyChannel, replyChat = connInst, chat1931
			}
			require.NoError(t, f.al.redirectOrdinarySession(context.Background(), m.ID, instruction, "person-l4-t2", replyChannel, replyChat))
			l4WindowAwait(t, h.handoff, "T2: redirect never reached the pre-write hand-over hold")
			require.Zero(t, p.count(), "T2 fixture: no model call before admission")
			require.Zero(t, l4WindowTranscriptCount(t, f, m.ID, instruction), "T2 fixture: hand-over is held before the first instruction write")
			require.Empty(t, captures1931(t, f, m.ID), "T2 fixture: no connector capture before releasing hand-over")
			stop = l4WindowStartStop(f.al, m.ID, "person-l4-t2-second-stop")
			select {
			case waiter := <-h.waiters:
				require.Equal(t, "stop", waiter, "T2: human Stop reaches its hand-over wait before admission")
			case <-stop.done:
				t.Fatalf("T2: Stop returned before the held hand-over admitted a turn: result=%+v err=%v", stop.result, stop.err)
			case <-time.After(l4WindowDeadline):
				t.Fatal("T2: the human Stop never reached its hand-over wait")
			}
			h.open()
			l4WindowAwait(t, stop.done, "T2: Stop did not complete after the new admission")
			require.NoError(t, stop.err)
			require.NoError(t, stop.result.RootErr)
			require.Empty(t, stop.result.Report.Unreachable)
			require.True(t, stop.result.Durable, "T2: the delayed Stop was durably accepted for the new turn")
			await1931Requests(t, f.al)
			select {
			case id := <-h.admitted:
				require.Equal(t, m.ID, id, "T2: a real new admission, not merely a post-admission Stop fixture")
			default:
				t.Fatal("T2: no new turn was admitted to receive the waiting Stop")
			}
			record, err := f.al.GetSessionLifecycleStore().Load(m.ID)
			require.NoError(t, err)
			require.Equal(t, session.LifecycleStopped, record.State, "T2 / R3-T2: the delayed human Stop must not be lost")
			require.Zero(t, p.normal.Load(), "T2 / R3-T2: instruction cannot finish normally")
			// Stop may win immediately after admission, before the model edge.
			require.LessOrEqual(t, p.count(), 1, "T2: at most the single redirected turn")
			require.Equal(t, 1, l4WindowTranscriptCount(t, f, m.ID, instruction), "T2: admitted instruction is recorded once")
			var connectorLines []string
			for _, out := range l4WindowOutbound(f) {
				require.NotEqual(t, "Stopped. Your instruction was not run.", out.Content, "T2 / FR-036: this is not the waiting-instruction L-6 case")
				require.NotEqual(t, l4WindowAnswer, out.Content, "T2: no normal instruction answer")
				if out.Channel == connInst && out.ChatID == chat1931 {
					connectorLines = append(connectorLines, out.Content)
				}
			}
			if channel == "connector" {
				require.Equal(t, []string{"Your instruction was stopped."}, connectorLines, "T2 / R3-T2: exactly L-1, not L-6 or a normal answer")
				captures := captures1931(t, f, m.ID)
				require.Len(t, captures, 1)
				for _, capture := range captures {
					require.True(t, capture.Discarded, "T2: this stopped connector instruction is withdrawn")
				}
			}
			t.Logf("L4 exact T2: channel=%s stop_wait_observed=1 admitted=1 state=%s normal_completions=%d", channel, record.State, p.normal.Load())
		})
	}
}

// A real read fault, preserving both the original file and fault directory by
// renames. No Remove/RemoveAll and no substitute Stop acceptance implementation.
func l4WindowFaultRecord(t *testing.T, recordPath string) (func() error, *os.PathError) {
	t.Helper()
	preserved := t.TempDir()
	backup, parked := filepath.Join(preserved, "original-record"), filepath.Join(preserved, "fault-directory")
	require.NoError(t, os.Rename(recordPath, backup))
	faulted := false
	restore := func() error {
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		if faulted {
			if err := os.Rename(recordPath, parked); err != nil {
				return err
			}
			faulted = false
		}
		return os.Rename(backup, recordPath)
	}
	t.Cleanup(func() { require.NoError(t, restore(), "T4 cleanup: restore the original record without deletion") })
	require.NoError(t, os.Mkdir(recordPath, 0o700))
	faulted = true
	_, readErr := os.ReadFile(recordPath)
	var pathErr *os.PathError
	require.ErrorAs(t, readErr, &pathErr, "T4 instrument: a real record read fails on the fault directory")
	return restore, pathErr
}

func TestL4ExactWindow_FailedStopInFlightDefersHandoff(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newL4WindowProvider(t, f.al, true)
	h := l4InstallWindowHooks(t, m.ID)
	ctx, cancel := context.WithCancel(context.Background())
	oldDone, redirectDone := make(chan struct{}), make(chan struct{})
	var oldErr, redirectErr error
	var stop *l4WindowStop
	var unlockCascade func()
	t.Cleanup(func() {
		cancel()
		p.close()
		h.open()
		if unlockCascade != nil {
			unlockCascade()
		}
		if stop != nil {
			l4WindowAwait(t, stop.done, "T4 cleanup: human Stop did not join")
		}
		l4WindowAwait(t, oldDone, "T4 cleanup: old turn did not join")
		l4WindowAwait(t, redirectDone, "T4 cleanup: redirect caller did not join")
		await1931Requests(t, f.al)
	})
	go func() {
		defer close(oldDone)
		_, _, oldErr = f.al.processMessage(ctx, bus.InboundMessage{
			Channel: "webchat", ChatID: m.ID, SessionID: m.ID, Content: "L4 exact T4 previous turn",
			GatewayUserID: "person-l4-t4", UserInitiated: true, Sender: bus.SenderInfo{CanonicalID: "person-l4-t4"},
			Metadata: map[string]string{"agent_id": addrReceiver},
		})
	}()
	oldCall := l4WindowNextCall(t, p)
	instruction := "L4 exact T4 instruction survives the failed in-flight Stop"
	go func() {
		defer close(redirectDone)
		redirectErr = f.al.redirectOrdinarySession(context.Background(), m.ID, instruction, "person-l4-t4", "webchat", m.ID)
	}()
	// Positive cancellation proves the redirect's own real Stop reached the
	// previous turn; it is still alive inside the uncancellable model edge.
	l4WindowAwait(t, oldCall.ctx.Done(), "T4 fixture: redirect's own Stop did not reach the previous call")
	require.Eventually(t, func() bool { return l4WindowPending(f.al, m.ID) != nil }, l4WindowDeadline, 10*time.Millisecond,
		"T4 fixture: real redirect registered before the human Stop")
	pending := l4WindowPending(f.al, m.ID)
	require.NotNil(t, pending)
	cascade := f.al.steerCanceller().cascadeLock(m.ID)
	cascade.Lock()
	var unlockOnce sync.Once
	unlockCascade = func() { unlockOnce.Do(cascade.Unlock) }
	stop = l4WindowStartStop(f.al, m.ID, "person-l4-t4-failing-stop")
	require.Eventually(t, func() bool {
		pending.mu.Lock()
		defer pending.mu.Unlock()
		return pending.inFlight == 1
	}, l4WindowDeadline, 10*time.Millisecond, "T4 fixture: human Stop is positively in flight BEFORE the old call ends")
	oldCall.complete()
	l4WindowAwait(t, oldDone, "T4: previous turn did not end")
	// The redirect deliberately stopped the old execution; its engine-level
	// cancellation classification is not the failed second Stop's oracle.
	require.Equal(t, int32(1), p.normal.Load(), "T4 instrument: the old model call returned its ordinary answer")
	t.Logf("T4 previous execution returned after explicit model completion: err=%v", oldErr)
	l4WindowAwait(t, redirectDone, "T4: redirect's own Stop did not return after old turn ended")
	require.NoError(t, redirectErr)
	select {
	case waiter := <-h.waiters:
		require.Equal(t, "redirect", waiter, "T4: redirect reached the unresolved Stop-outcome wait")
	case <-h.handoff:
		t.Fatal("T4: instruction hand-over started while the human Stop outcome was still pending")
	case <-stop.done:
		t.Fatalf("T4 fixture: human Stop resolved before releasing acceptance: result=%+v err=%v", stop.result, stop.err)
	case <-time.After(l4WindowDeadline):
		t.Fatal("T4: redirect never reached its in-flight Stop-outcome wait after the old turn ended")
	}
	pending.mu.Lock()
	inFlight, handoff := pending.inFlight, pending.handoff
	pending.mu.Unlock()
	require.Equal(t, 1, inFlight, "T4: the Stop remains unresolved at the redirect's wait")
	require.False(t, handoff, "T4 / R3-T4: no hand-over before the Stop outcome")
	require.Equal(t, 1, p.count(), "T4: no new model call while acceptance is unresolved")
	require.Zero(t, l4WindowTranscriptCount(t, f, m.ID, instruction), "T4: no early instruction write")
	restore, pathErr := l4WindowFaultRecord(t, filepath.Join(f.al.GetSessionLifecycleStore().Dir(), m.ID+".jsonl"))
	unlockCascade()
	l4WindowAwait(t, stop.done, "T4: the real acceptance-failing Stop did not return")
	// The read can fail at Stop's initial load or at the serialized acceptance
	// read. Both documented error surfaces must preserve the real path cause.
	if stop.err != nil {
		var gotPath *os.PathError
		require.ErrorAs(t, stop.err, &gotPath)
		require.Equal(t, pathErr.Path, gotPath.Path)
		require.ErrorIs(t, stop.err, pathErr.Err)
	} else {
		require.False(t, stop.result.rootStopAccepted(m.ID), "T4 fixture: the Stop really failed acceptance")
		require.Len(t, stop.result.Report.Unreachable, 1)
		require.Equal(t, m.ID, stop.result.Report.Unreachable[0].ID)
		require.Contains(t, stop.result.Report.Unreachable[0].Reason, pathErr.Path)
		require.Contains(t, stop.result.Report.Unreachable[0].Reason, pathErr.Err.Error())
	}
	require.False(t, pending.wasStopped(), "T4 / FR-036: a failed Stop MUST NOT drop the instruction")
	l4WindowAwait(t, h.handoff, "T4: failed acceptance must release the waiting instruction into hand-over")
	require.NoError(t, restore(), "T4 fixture: restore actual storage BEFORE allowing instruction writes/admission")
	h.open()
	newCall := l4WindowNextCall(t, p)
	var conversation string
	for _, message := range newCall.messages {
		if message.Role != "system" && !message.Volatile {
			conversation += message.Content + "\n"
		}
	}
	require.Contains(t, conversation, instruction, "T4: the real next turn receives the unchanged waiting instruction")
	newCall.complete()
	await1931Requests(t, f.al)
	require.Equal(t, 2, p.count(), "T4: previous turn and exactly one instruction turn")
	require.Equal(t, int32(2), p.normal.Load(), "T4: the surviving instruction finishes normally")
	require.Equal(t, 1, l4WindowTranscriptCount(t, f, m.ID, instruction), "T4: surviving instruction recorded once")
	record, err := f.al.GetSessionLifecycleStore().Load(m.ID)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleCompleted, record.State, "T4 / R3-T4: failed Stop does not stop or drop the new instruction")
	var answers []string
	for _, out := range l4WindowOutbound(f) {
		require.NotEqual(t, "Stopped. Your instruction was not run.", out.Content, "T4 / FR-036: no L-6 after failed acceptance")
		if out.Channel == "webchat" && out.ChatID == m.ID {
			answers = append(answers, out.Content)
		}
	}
	require.Equal(t, []string{l4WindowAnswer}, answers, "T4: actual redirected turn publishes its exact answer, not a not-applied notice")
	t.Logf("L4 exact T4: redirect_wait_observed=1 failed_stop=1 instruction_turns=1 state=%s", record.State)
}
