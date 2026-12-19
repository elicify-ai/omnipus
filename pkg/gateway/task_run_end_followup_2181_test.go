package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// #2181 2(b) follow-up (CHECK 972cd1eaf8, coordinator relay): the
// two-message and Stop cases of a person's message that lands while a task
// run is ending. Each test holds the run inside its real ending window with
// runEndHoldResolver, exactly as the 2(b) test does. The revive-error case is
// proven at agent level, in
// pkg/agent/task_run_end_revive_fails_2181_test.go.

// runEndRevivedLog and runEndFailedLog are the operator log lines the hand-on
// writes; the tests read them from a file log of this test only.
const (
	runEndRevivedLog = "A message sent while a task run was ending started a new turn"
	runEndFailedLog  = "A message sent while a task run was ending could not start a new turn"
)

// runEndLogFile sends the process log to a file for this test and returns a
// reader of its content. Tests in this package run one at a time (-p 1, no
// t.Parallel), so the global log sink is this test's alone.
func runEndLogFile(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run-end.log")
	require.NoError(t, logger.EnableFileLogging(path))
	// CA 00:32Z (#cross-team 1583643248491102210): the lines these tests read
	// (runEndRevivedLog / runEndFailedLog) are INFO lines, and the global
	// level is whatever an earlier test of this binary left behind — a config
	// save in TestSkillConsent_Table case D10#12 applies the shipped default
	// "warn" (rest_config.go calls logger.SetLevelFromString) and used to
	// drop them. A test that reads INFO lines owns its level: raise it to
	// INFO here and restore the earlier level in cleanup (the
	// boot_order_test.go pattern).
	levelBefore := logger.GetLevel()
	logger.SetLevel(logger.INFO)
	t.Cleanup(func() { logger.SetLevel(levelBefore) })
	t.Cleanup(logger.DisableFileLogging)
	return func() string {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(data)
	}
}

// runEndRecorder is the run agent's model after the window: it records every
// person text it is shown and answers in plain text.
type runEndRecorder struct {
	mu    sync.Mutex
	calls int
	seen  []string
}

func (p *runEndRecorder) Chat(_ context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	for _, m := range msgs {
		if m.Role == "user" {
			p.seen = append(p.seen, m.Content)
		}
	}
	return &providers.LLMResponse{Content: "Noted."}, nil
}

func (p *runEndRecorder) GetDefaultModel() string { return "test-model" }

func (p *runEndRecorder) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *runEndRecorder) texts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.seen))
	for _, s := range p.seen {
		if len(s) > 80 {
			s = s[:80]
		}
		out = append(out, s)
	}
	return out
}

// runEndTranscript lists the run chat rows (role and the start of the text)
// for a failure message.
func runEndTranscript(t *testing.T, w *runEndWindow) []string {
	t.Helper()
	entries, err := w.h.api.agentLoop.GetSessionStore().ReadTranscript(w.runSession)
	if err != nil {
		return []string{"transcript read error: " + err.Error()}
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		c := e.Content
		if len(c) > 60 {
			c = c[:60]
		}
		out = append(out, e.Role+": "+c)
	}
	return out
}

func (p *runEndRecorder) saw(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.seen {
		if strings.Contains(s, text) {
			return true
		}
	}
	return false
}

type runEndWindow struct {
	h          *l11263Harness
	res        *runEndHoldResolver
	release    func()
	taskID     string
	runSession string
}

// openRunEndWindow runs a task to its ending and returns while the run is
// held inside the window: task terminal, run lifecycle not terminal, no turn.
func openRunEndWindow(t *testing.T) *runEndWindow {
	t.Helper()
	initial := l11263Script(l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: initial})
	res := &runEndHoldResolver{
		inner: taskMainResolver{api: h.api}, api: h.api,
		entered: make(chan struct{}), release: make(chan struct{}),
	}
	released := false
	release := func() {
		if !released {
			released = true
			close(res.release)
		}
	}
	t.Cleanup(release)
	h.api.taskExecutor.SetMainSessionResolver(res)
	created := h.createTask(t, "")
	res.mu.Lock()
	res.taskID = created.Id
	res.mu.Unlock()
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	select {
	case <-res.entered:
	case <-time.After(15 * time.Second):
		t.Fatal("SETUP: the run never reached its ending (terminal task, notice delivery)")
	}
	cur, err := h.api.taskStore.Get(created.Id)
	require.NoError(t, err)
	require.True(t, task.IsTerminal(cur.Status), "SETUP: the task is already terminal inside the window")
	rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(runSession)
	require.NoError(t, err)
	require.False(t, rec.Terminal(), "SETUP: the run session's lifecycle is not terminal yet inside the window")
	require.Nil(t, h.api.agentLoop.GetActiveTurnHookForSession(runSession), "SETUP: the run's turn has already ended")
	h.startPump(t)
	return &runEndWindow{h: h, res: res, release: release, taskID: created.Id, runSession: runSession}
}

// send types text into the run chat through the real WebSocket intake and
// returns the saved row's id once the row is saved.
func (w *runEndWindow) send(t *testing.T, text string) string {
	t.Helper()
	w.h.ws.handleChatMessage(context.Background(), w.runSession, w.runSession, text, l11263Agent,
		nil, "", testHarnessWorkspaceMembershipID, w.h.tab)
	var id string
	require.Eventually(t, func() bool {
		entries, err := w.h.api.agentLoop.GetSessionStore().ReadTranscript(w.runSession)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if e.Role == "user" && strings.Contains(e.Content, text) {
				id = e.ID
				return true
			}
		}
		return false
	}, 10*time.Second, 10*time.Millisecond, "SETUP: the person's message is saved in the run chat")
	return id
}

// letPumpQueue gives the inbound pump time to take the saved messages into
// the run's queue while the run is still ending. A message the pump takes
// only after the window would revive the run on its own path, without the
// hand-on log line the tests require, so a missed window fails the test; it
// can never pass it.
func letPumpQueue() { time.Sleep(500 * time.Millisecond) }

func TestTaskRunEnd2181_TwoMessagesInWindow_OneReviveSecondFollows(t *testing.T) {
	readLog := runEndLogFile(t)
	w := openRunEndWindow(t)
	probe := &runEndRecorder{}
	inst, ok := w.h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = probe
	const first, second = "First message while the run ends", "Second message while the run ends"
	w.send(t, first)
	w.send(t, second)
	letPumpQueue()
	w.release()
	deadline := time.Now().Add(15 * time.Second)
	for (!probe.saw(first) || !probe.saw(second)) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !probe.saw(first) || !probe.saw(second) {
		t.Fatalf("2(b): both messages reach the revived run (first seen %v, second seen %v, model calls %d, "+
			"texts shown to the model %q, run chat %v)", probe.saw(first), probe.saw(second), probe.count(),
			probe.texts(), runEndTranscript(t, w))
	}
	log := readLog()
	require.Equal(t, 1, strings.Count(log, runEndRevivedLog), "2(b): exactly one revive, through the hand-on")
	require.NotContains(t, log, runEndFailedLog, "no hand-on error")
	// CHECK C2-O5: the one hand-on carried both messages, so both were taken
	// inside the ending window; a message the pump took only after the window
	// would have revived on its own path and left count 1 here.
	require.Equal(t, 2, runEndRevivedCount(t, log),
		"2(b): the hand-on's revive carried both messages taken inside the ending window")
}

// runEndRevivedCount returns the "count" field of the one hand-on revive log
// line (the file log writes one JSON object per line).
func runEndRevivedCount(t *testing.T, log string) int {
	t.Helper()
	for _, line := range strings.Split(log, "\n") {
		if !strings.Contains(line, runEndRevivedLog) {
			continue
		}
		var fields map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &fields), "the revive log line is one JSON object: %s", line)
		count, ok := fields["count"].(float64)
		require.True(t, ok, "the revive log line carries a numeric count: %s", line)
		return int(count)
	}
	t.Fatal("no hand-on revive log line")
	return 0
}

func TestTaskRunEnd2181_PersonStopInWindow_NoReviveMessageDiscarded(t *testing.T) {
	readLog := runEndLogFile(t)
	w := openRunEndWindow(t)
	probe := &runEndRecorder{}
	inst, ok := w.h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = probe
	entryID := w.send(t, "Message just before the Stop")
	letPumpQueue()
	var discarded []agent.DiscardedInput
	_, err := w.h.api.agentLoop.StopSession(context.Background(), agent.StopRequest{
		SessionID: w.runSession,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "mia"},
		Channel:   "webchat",
		OnInputDiscarded: func(d agent.DiscardedInput) {
			discarded = append(discarded, d)
		},
	})
	require.NoError(t, err, "the person's Stop")
	w.release()
	require.Eventually(t, func() bool {
		rec, lerr := w.h.api.agentLoop.GetSessionLifecycleStore().Load(w.runSession)
		return lerr == nil && (rec.Terminal() || rec.State == session.LifecycleStopped)
	}, 10*time.Second, 10*time.Millisecond, "SETUP: the run finishes ending (ended, or stopped by the person)")
	time.Sleep(1500 * time.Millisecond) // a revive would start well inside this
	require.Equal(t, 0, probe.count(), "2(b): a run the person stopped is not revived by the message")
	require.NotContains(t, readLog(), runEndRevivedLog, "2(b): no hand-on revive after a person's Stop")
	// CHECK C2-O2 (Q-E A): the Stop discarded the message, so the run's end
	// has nothing to hand on and posts no error for it either.
	require.NotContains(t, readLog(), runEndFailedLog, "2(b): no hand-on error for a message the person's Stop discarded")
	require.Len(t, discarded, 1, "the Stop discards the waiting message and reports it")
	require.Equal(t, entryID, discarded[0].MessageID)
	dispositions, err := w.h.api.agentLoop.GetSessionStore().InputDispositions(w.runSession)
	require.NoError(t, err)
	_, labelled := dispositions[entryID]
	require.True(t, labelled, "the person sees the message marked as discarded by the Stop")
}
