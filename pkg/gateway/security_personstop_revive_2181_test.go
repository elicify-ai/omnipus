package gateway

// #2181 PERSON-STOP REVIVE TEST (CA ruling #cross-team 1583589217047421051,
// 20:58Z). NOT a change to any existing test: a new test beside the 2(b)
// run-end tests, on the same harness and the same oracles they use.
//
// Scenario: a person Stops a task run that has an ANSWERED secret; then a
// person types into that run chat. The ruling's assertions:
//
//  1. the revive is refused: no hand-on revive log line, revive count 0;
//  2. zero model calls after the Stop (the recorder's count is snapshotted
//     before the Stop and must be identical after the message settles);
//  3. the session record is still stopped;
//  4. the secret value appears nowhere — the run chat's transcript, the
//     texts the model was shown, the process log, the page's frames and the
//     published events.
//
// The positive controls beside it: the existing
// TestTaskRunEnd2181_TwoMessagesInWindow_OneReviveSecondFollows (revive
// count 2, both messages seen) and this file's own same-fixture control
// Test2181PersonStopControl_NoStop_TypedMessageMakesExactlyOneModelCall
// (CA 21:51Z: same Omnipus run, same answered secret, no Stop — exactly one
// model call follows the typed message). The planted-value self-check
// Test2181PersonStopSweepSelfCheck_PlantedValueIsFound proves the binding
// transcript sweep finds the value once it reaches the run chat. The events
// sweep is best effort: the bus drops events for a full subscriber buffer
// (CA 21:51Z); the transcript, log and page sweeps are the binding parts.
//
// The fixture is the 2(b) run-end harness with one addition the secret needs:
// the run's agent is Omnipus, so the run chain-roots in Omnipus's main and the
// secret card's ancestry check passes (the card must root in a chat/main the
// Omnipus agent owns, pkg/secretrequest/registry.go Create). The card is
// raised and answered through the real registry (the same Create and Submit
// shapes the frozen secret-notice fixture uses), and its continuation wake is
// left waiting on the bus, so it reaches the run only after the Stop.
// Expected values come from the ruling, never from the product code.
//
// PROOF: green x3 with -race on this worktree's head. If this runs red, that
// is a FINDING: stop and report, never fix.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// personStopRevive2181Secret is this test's fake secret value; the sweeps
// require it to appear nowhere.
const personStopRevive2181Secret = "revive2181-fake-secret-value"

// Test2181PersonStop_TypeIntoStoppedRunChat_StaysStopped_ValueNowhere drives
// the ruling's scenario on the 2(b) run-end harness and proves its four
// assertions.
func Test2181PersonStop_TypeIntoStoppedRunChat_StaysStopped_ValueNowhere(t *testing.T) {
	readLog := runEndLogFile(t)
	w := openPersonStopReviveWindow(t)
	// The event subscription starts before the card is raised, so the sweep
	// covers the answer's own events too. The bus drops events for a full
	// subscriber buffer, so this sweep is best effort (CA 21:51Z): the buffer
	// is sized generously and the transcript, log and page sweeps are the
	// binding parts of assertion 4.
	sub := w.h.api.agentLoop.SubscribeEvents(1024)
	defer w.h.api.agentLoop.UnsubscribeEvents(sub.ID)

	// The answered secret: the real registry raises the card on the run's
	// session and the person answers it. The continuation wake stays on the
	// bus (the pump is not running yet), so it reaches the run only after
	// the Stop below.
	card, err := w.h.api.agentLoop.SecretRequests().Create(context.Background(), w.runSession, "omnipus",
		"revive2181-chat", "", secretrequest.Input{Purpose: "OpenAI setup key", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err, "the run's chain roots in Omnipus's main, so it can raise a card")
	require.Equal(t, "pending", card.Card.State, "the card is pending before the person answers")
	values := map[string]string{"api_key": personStopRevive2181Secret}
	submitted, err := w.h.api.agentLoop.SecretRequests().Submit(card.Card.RequestId, card.Owner,
		gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person answers the card")
	require.Equal(t, "submitted", submitted.Card.State, "the answer is stored")

	probe := &runEndRecorder{}
	inst, ok := w.h.api.agentLoop.GetRegistry().GetAgent("omnipus")
	require.True(t, ok)
	inst.Provider = probe

	callsBefore := probe.count()

	// The person's Stop, the same drive as the 2(b) Stop case. The discard
	// callback can fire on a pump goroutine, so the slice it fills is
	// mutex-guarded.
	var discardedMu sync.Mutex
	var discarded []agent.DiscardedInput
	_, err = w.h.api.agentLoop.StopSession(context.Background(), agent.StopRequest{
		SessionID: w.runSession,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "mia"},
		Channel:   "webchat",
		OnInputDiscarded: func(d agent.DiscardedInput) {
			discardedMu.Lock()
			defer discardedMu.Unlock()
			discarded = append(discarded, d)
		},
	})
	require.NoError(t, err, "the person's Stop")
	require.Eventually(t, func() bool {
		rec, lerr := w.h.api.agentLoop.GetSessionLifecycleStore().Load(w.runSession)
		return lerr == nil && rec.Stopped()
	}, 10*time.Second, 10*time.Millisecond, "the Stop lands: the run's record is Stopped")

	// Then a person types into that run chat (the ruling's order: Stop
	// first, then the message), through the real intake, while the run is
	// still inside its ending window. The send names the run chat's own
	// agent (Omnipus owns this run session).
	w.h.startPump(t)
	messageRowID := sendPersonStopMessage(t, w, "A person's message after the stop")
	letPumpQueue()

	// THE REVIVE WINDOW — no drain here. With the person-Stop guards removed,
	// a revive dispatch waits for the run-end fence to clear, which happens
	// only after the release below; a drain before that window would refuse
	// the dispatch (task_executor.go ErrExecutorDraining) and HIDE a revive
	// that would reach the model (the Opus mutant's test-side fact). The run
	// settles here with the executor still live: fence cleared, no active
	// turn, counter equal across a quiescence window. The executor drains
	// only in the harness cleanup, after every assertion.
	w.release()
	personStopReviveSettleLive(t, w, probe)

	// ASSERTION 1: the revive is refused.
	log := readLog()
	require.NotContains(t, log, runEndRevivedLog, "ruling 1: no hand-on revive log line after the person's Stop")
	require.Equal(t, 0, strings.Count(log, runEndRevivedLog), "ruling 1: revive count 0")

	// ASSERTION 2: zero model calls after the Stop.
	require.Equal(t, callsBefore, probe.count(),
		"ruling 2: zero model calls after the Stop (before=%d, after=%d)", callsBefore, probe.count())

	// ASSERTION 3: the session record is still stopped.
	rec, err := w.h.api.agentLoop.GetSessionLifecycleStore().Load(w.runSession)
	require.NoError(t, err)
	require.True(t, rec.Stopped(),
		"ruling 3: the run's record is still stopped after the person typed into its chat (state=%s)", rec.State)

	// ASSERTION 4: the secret value appears nowhere. The transcript and the
	// model texts are read un-truncated here (this file's own full-text
	// helpers; the shared 2(b) helpers keep their cuts).
	require.NotContains(t, personStopReviveTranscriptFull(t, w), personStopRevive2181Secret,
		"ruling 4: no run-chat transcript line carries the value")
	require.NotContains(t, personStopReviveModelTexts(probe), personStopRevive2181Secret,
		"ruling 4: the model was never shown the value")
	require.NotContains(t, log, personStopRevive2181Secret,
		"ruling 4: no log line carries the value")
	require.NotContains(t, drainPersonStopFrames(t, w.h), personStopRevive2181Secret,
		"ruling 4: no page frame carries the value")
	require.NotContains(t, drainPersonStopEvents(t, sub), personStopRevive2181Secret,
		"ruling 4: no published event carries the value")

	// THE TYPED MESSAGE'S FATE (CA 21:51Z, OPEN-1), exactly as the intake
	// records it today: the row stays in the run chat (the send's own wait
	// proved it saved), and the Stop's discard path labels it discarded with
	// its stopped-before-delivery reason (pkg/session input_disposition.go's
	// constants), reports it once to the Stop's discard hook, and no turn
	// ever ran on it (assertion 2's zero).
	dispositions, err := w.h.api.agentLoop.GetSessionStore().InputDispositions(w.runSession)
	require.NoError(t, err)
	entry, labelled := dispositions[messageRowID]
	require.True(t, labelled, "the typed message is labelled in the run chat's input dispositions: %v", dispositions)
	require.Equal(t, session.InputStateDiscarded, entry.State,
		"the typed message's disposition state is discarded (got %q)", entry.State)
	require.Equal(t, session.InputReasonStoppedBeforeDelivery, entry.Reason,
		"the typed message's disposition reason is stopped_before_delivery (got %q)", entry.Reason)
	discardedMu.Lock()
	reported := make([]agent.DiscardedInput, len(discarded))
	copy(reported, discarded)
	discardedMu.Unlock()
	require.Len(t, reported, 1, "the Stop's discard hook reported the typed message once")
	require.Equal(t, messageRowID, reported[0].MessageID,
		"the Stop's discard report names the typed message")
	require.NotEqual(t, card.Card.RequestId, reported[0].MessageID,
		"the Stop's discard report names chat messages, not the answered secret")
}

// openPersonStopReviveWindow is the 2(b) run-end window with the run run by
// Omnipus (the secret card's ancestry needs the chain root in Omnipus's main)
// and WITHOUT the inbound pump: the pump starts inside the test, after the
// person's Stop, so the answered secret's continuation wake waits on the bus
// until then. Everything else is openRunEndWindow's own order: task
// terminal, run lifecycle not terminal, no turn.
func openPersonStopReviveWindow(t *testing.T) *runEndWindow {
	t.Helper()
	initial := l11263Script(l11263Claim())
	// Omnipus joins the harness's agent list so the workspace membership seed
	// covers it and the run is main-child in Omnipus's own main.
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{"omnipus": initial},
		func(cfg *config.Config) {
			cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
				ID: "omnipus", Name: "Omnipus", Type: config.AgentTypeCore,
				Home: filepath.Join(filepath.Dir(cfg.Agents.Defaults.Home), "agents", "omnipus"),
			})
		})
	// The real credential store, wired the way production boot wires it, so
	// the person's answer commits (the wu5 gateway fixture's wiring).
	home := h.api.homePath
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey([]byte{
		0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51,
		0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51,
		0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51,
		0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51, 0x51,
	}))
	t.Cleanup(store.Close)
	h.api.agentLoop.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: h.api.agentLoop.GetConfig, CredStore: store})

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

	// The task runs by Omnipus (the secret ancestry), created through the
	// real REST route like the 2(b) tests' own task creation.
	body := fmt.Sprintf(`{"title":"Approval probe","action":"llm","agent_id":"omnipus","workspace_id":%q,"criteria":%s,"dod":%s`,
		testHarnessWorkspaceMembershipID, validCriteriaJSON, validDoDJSON)
	w := postTask(t, h.api, body+"}")
	require.Equal(t, http.StatusCreated, w.Code, "real task creation: %s", w.Body.String())
	var created gen.Task
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	advanceTaskToNext(t, h.api, created.Id)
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
	require.False(t, rec.Stopped(), "SETUP: the run is not stopped inside the window")
	require.Nil(t, h.api.agentLoop.GetActiveTurnHookForSession(runSession), "SETUP: the run's turn has already ended")
	return &runEndWindow{h: h, res: res, release: release, taskID: created.Id, runSession: runSession}
}

// sendPersonStopMessage types text into the run chat through the real
// WebSocket intake and returns the saved row's id once the row is saved.
// It is the 2(b) harness's own send with one difference the run chat needs
// here: the run session is owned by Omnipus, so the intake names Omnipus.
func sendPersonStopMessage(t *testing.T, w *runEndWindow, text string) string {
	t.Helper()
	w.h.ws.handleChatMessage(context.Background(), w.runSession, w.runSession, text, "omnipus",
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

// personStopReviveFenceCleared reports whether the record carries no
// current-generation stop fence on a still-live state — the shape the agent
// reads as the in-flight fence — rebuilt here from the record's own exported
// fields, because the agent predicate is package-private.
func personStopReviveFenceCleared(rec *session.LifecycleRecord) bool {
	if rec == nil {
		return false
	}
	if rec.Terminal() || rec.Stopped() {
		return true
	}
	return rec.Stop == nil || rec.Stop.Generation != rec.Generation
}

// personStopReviveSettleLive waits for the run to settle while the executor
// is still LIVE: the run-end fence cleared, no active turn, and the
// model-call counter equal across a 2s quiescence window. A drain before
// this window would refuse any revive dispatch (ErrExecutorDraining) and
// hide it, so nothing drains here; the executor drains only in the harness
// cleanup, after every assertion.
func personStopReviveSettleLive(t *testing.T, w *runEndWindow, probe *runEndRecorder) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		rec, err := w.h.api.agentLoop.GetSessionLifecycleStore().Load(w.runSession)
		require.NoError(t, err)
		fence := personStopReviveFenceCleared(rec)
		turn := w.h.api.agentLoop.GetActiveTurnHookForSession(w.runSession) != nil
		before := probe.count()
		time.Sleep(2 * time.Second)
		after := probe.count()
		if fence && !turn && before == after {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never settled with the executor live (fence cleared=%t, active turn=%t, calls %d then %d)",
				fence, turn, before, after)
		}
	}
}

// personStopReviveTranscriptFull returns the run chat's transcript in full —
// no truncation, unlike the shared 2(b) helper — for the value sweep.
func personStopReviveTranscriptFull(t *testing.T, w *runEndWindow) string {
	t.Helper()
	entries, err := w.h.api.agentLoop.GetSessionStore().ReadTranscript(w.runSession)
	require.NoError(t, err)
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.Role+": "+e.Content)
	}
	return strings.Join(lines, "\n")
}

// personStopReviveModelTexts returns every text the recorder was shown, in
// full — no truncation, unlike the shared helper — for the value sweep.
func personStopReviveModelTexts(p *runEndRecorder) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.seen, "\n")
}

// Test2181PersonStopControl_NoStop_TypedMessageMakesExactlyOneModelCall is
// the same-fixture positive control (CA 21:51Z, OPEN-2): the same Omnipus
// run, the same answered secret, NO Stop. A message typed into the ending
// window's run chat makes EXACTLY ONE model call (assert ==1 more, measured
// after the answer's own continuation has settled, so the count isolates the
// typed message), and the model is shown the typed text. If no call gets
// through on this fixture, this test is red and the CA rules.
func Test2181PersonStopControl_NoStop_TypedMessageMakesExactlyOneModelCall(t *testing.T) {
	readLog := runEndLogFile(t)
	w := openPersonStopReviveWindow(t)

	card, err := w.h.api.agentLoop.SecretRequests().Create(context.Background(), w.runSession, "omnipus",
		"revive2181-chat", "", secretrequest.Input{Purpose: "OpenAI setup key", Endpoint: "https://api.openai.com/v1"})
	require.NoError(t, err, "the run's chain roots in Omnipus's main, so it can raise a card")
	require.Equal(t, "pending", card.Card.State, "the card is pending before the person answers")
	values := map[string]string{"api_key": personStopRevive2181Secret}
	submitted, err := w.h.api.agentLoop.SecretRequests().Submit(card.Card.RequestId, card.Owner,
		gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person answers the card")
	require.Equal(t, "submitted", submitted.Card.State, "the answer is stored")

	probe := &runEndRecorder{}
	inst, ok := w.h.api.agentLoop.GetRegistry().GetAgent("omnipus")
	require.True(t, ok)
	inst.Provider = probe

	// The pump starts while the run is still inside its ending window, so the
	// answer's continuation is processed and settled BEFORE the person types;
	// the count snapshot below then isolates the typed message's own effect.
	// The settle waits for the counter to go quiet (two equal reads), whether
	// the continuation ran a turn or was refused at admission.
	w.h.startPump(t)
	deadline := time.Now().Add(5 * time.Second)
	for {
		a := probe.count()
		time.Sleep(300 * time.Millisecond)
		if probe.count() == a || time.Now().After(deadline) {
			break
		}
	}
	callsBefore := probe.count()

	sendPersonStopMessage(t, w, "A person's message without any stop")
	letPumpQueue()
	time.Sleep(1500 * time.Millisecond)

	// The same live-settle order as the stopped case: no drain before the
	// revive window (a drain would refuse a late revive dispatch and hide
	// it); the executor drains only in the harness cleanup, after the
	// assertions.
	w.release()
	personStopReviveSettleLive(t, w, probe)

	require.Equal(t, callsBefore+1, probe.count(),
		"control: exactly one model call follows the typed message (before=%d, after=%d)",
		callsBefore, probe.count())
	require.True(t, probe.saw("A person's message without any stop"),
		"control: the model was shown the typed message (texts %q)", probe.texts())
	require.Contains(t, readLog(), runEndRevivedLog,
		"control: the hand-on revive started the turn that makes the call")
}

// Test2181PersonStopSweepSelfCheck_PlantedValueIsFound is the planted-value
// self-check (CA 21:51Z, OPEN-4, one check): the binding transcript sweep
// must FIND the fake secret value once it reaches the run chat, and must not
// find it before. The value is planted through the real intake (the typed
// row), the same surface assertion 4's sweep reads.
func Test2181PersonStopSweepSelfCheck_PlantedValueIsFound(t *testing.T) {
	w := openPersonStopReviveWindow(t)

	require.NotContains(t, personStopReviveTranscriptFull(t, w), personStopRevive2181Secret,
		"self-check: the sweep is clean before the plant")
	sendPersonStopMessage(t, w, personStopRevive2181Secret)
	require.Contains(t, personStopReviveTranscriptFull(t, w), personStopRevive2181Secret,
		"self-check: the transcript sweep finds the planted value")
}

// drainPersonStopFrames returns every frame the page's connection received,
// as one string, for the value sweep.
func drainPersonStopFrames(t *testing.T, h *l11263Harness) string {
	t.Helper()
	var sb strings.Builder
	for {
		select {
		case raw := <-h.tab.sendCh:
			sb.Write(raw)
			sb.WriteByte('\n')
		default:
			return sb.String()
		}
	}
}

// drainPersonStopEvents returns every published event currently buffered on
// the subscription, as one string, for the value sweep.
func drainPersonStopEvents(t *testing.T, sub agent.EventSubscription) string {
	t.Helper()
	var sb strings.Builder
	for {
		select {
		case ev, ok := <-sub.C:
			if !ok {
				return sb.String()
			}
			blob, err := json.Marshal(ev)
			if err != nil {
				blob = []byte(fmt.Sprintf("%+v", ev))
			}
			sb.Write(blob)
			sb.WriteByte('\n')
		default:
			return sb.String()
		}
	}
}
