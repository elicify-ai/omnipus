package agent

// #2181 PERSON-STOP FACTS TEST (CA ruling #cross-team 1583356663010689076,
// 06:05Z; lead brief 18 Dec). NOT a frozen test and NOT E2/E4 — no existing
// test is changed. It proves two FACTS on the person's Stop path (the board's
// real cancel route PlanEngine.StopTask -> StopSession -> Registry.Stop,
// which marks the answered secret's request ResumeStopped) and the wake that
// follows it:
//
//  1. VALUE: the fake secret value appears nowhere — every transcript line,
//     the response and error texts, slog and logger output, published events
//     and notices, the model's requests, and every readable file under the
//     test home (the frozen requireNoSecretValue sweep, plus the root-chat
//     transcript and the event bus).
//  2. NOTHING RUNS ON: zero further model calls after the Stop (the scripted
//     provider's call count is snapshotted before the wake and must be
//     identical after it), the run's lifecycle record is still Stopped after
//     the wake, and the request still carries ResumeStopped.
//
// This test asserts NO notice line: which line a person's Stop shows is
// E2/E4's subject and a known defect going to a follow-up. Every expected
// value comes from the ruling, never from the product code.
//
// PROOF: green x3 with -race on 4fe0aedb45 (teamb/2181-fix2 head) — the CA's
// facts are code-read true there; if this runs red, that is a FINDING: stop
// and report, never fix. One brief-authorized mutant probe (never committed)
// must turn it red.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
)

// Test2181Facts_PersonStop_ValueNowhere_NothingRunsOn drives the real
// person-Stop route over a live run with an answered secret and proves the
// ruling's two facts. The fixture is the frozen secret-notice fixture (the
// same real StartTaskNow main-mode run, blocked provider gate, real card and
// submit); only the facts and their asserts are this ruling's.
func Test2181Facts_PersonStop_ValueNowhere_NothingRunsOn(t *testing.T) {
	slogs := captureSlogWarnings(t)
	zlogs := captureLogFile(t, logger.DEBUG)
	r := newFrozenSecretRun(t)
	r.raiseCard(t)

	wake := r.submit(t)

	sub := r.f.al.SubscribeEvents(64)
	defer r.f.al.UnsubscribeEvents(sub.ID)

	// The person's Stop through the board's own route, the same drive as the
	// frozen E2 (REST /tasks/{id}/stop -> PlanEngine.StopTask).
	planDir := t.TempDir()
	pe := NewPlanEngine(r.f.al, plan.New(filepath.Join(planDir, "plans")), GetTaskStore(r.f.al), nil)
	_, cancelErr := pe.StopTask(context.Background(), r.tk.ID, "frozen2181-person", "web")
	require.NoError(t, cancelErr, "fixture: the board's stop route accepts a live task")

	callsBefore := len(r.f.provider.calls(r.sid))
	// CA 09:55Z: total model calls — every call the fake received, not only
	// those tagged with the run's session id (an untagged continuation call
	// built on a fresh context lands outside the per-session bucket).
	r.f.provider.mu.Lock()
	totalBefore := r.f.provider.total
	r.f.provider.mu.Unlock()

	// The answered secret's wake arrives and is processed. Its own outcome
	// (which line, which refusal) is NOT this test's subject.
	resp, _, runErr := r.f.al.processSecretResume(context.Background(), wake)
	require.Eventually(t, func() bool { return r.f.al.getActiveTurnState(r.sid) == nil },
		15*time.Second, 20*time.Millisecond)

	// FACT 2: nothing runs on after the Stop.
	callsAfter := len(r.f.provider.calls(r.sid))
	r.f.provider.mu.Lock()
	totalAfter := r.f.provider.total
	r.f.provider.mu.Unlock()
	require.Equal(t, callsBefore, callsAfter,
		"ruling fact 2: zero further model calls after the Stop (before=%d, after=%d)",
		callsBefore, callsAfter)
	require.Equal(t, totalBefore, totalAfter,
		"total model calls after a person's Stop (before=%d, after=%d)",
		totalBefore, totalAfter)
	// CA 13:44Z: the immediate total read above can miss a model call fired a
	// moment later from a goroutine. Read the total again only after the run
	// is fully done: TaskExecutor.Drain (pkg/agent/task_executor.go::Drain,
	// line 326) waits for the run's dispatch goroutines to return — the same
	// primitive AgentLoop.Close uses so a still-running chain cannot outlive
	// teardown. Drain is bounded (20s); the loop belongs to this test alone.
	r.f.al.taskExecutor.Drain(20 * time.Second)
	r.f.provider.mu.Lock()
	totalSettled := r.f.provider.total
	r.f.provider.mu.Unlock()
	require.Equal(t, totalBefore, totalSettled,
		"total model calls after the run is fully done (before=%d, after=%d)",
		totalBefore, totalSettled)
	rec, err := r.f.al.GetSessionLifecycleStore().Load(r.sid)
	require.NoError(t, err)
	require.True(t, rec.Stopped(),
		"ruling fact 2: the run's lifecycle record is still Stopped after the wake (state=%s)", rec.State)
	card, err := r.f.al.SecretRequests().Get(r.card.Card.RequestId, r.card.Owner)
	require.NoError(t, err)
	require.True(t, card.ResumeStopped,
		"ruling fact 2: the request still carries ResumeStopped after the wake")

	// FACT 1: the value appears nowhere. The frozen sweep covers the run's
	// transcript, the response and error texts, slog, the logger file, the
	// model's requests and every readable file under the test home; the
	// root-chat transcript and the published events/notices are swept here.
	r.requireNoSecretValue(t, resp, "", runErr, nil, slogs, zlogs)
	_, _, rootRaw := r.noticeLinesIn(t, r.f.root)
	require.NotContains(t, rootRaw, frozen2181FakeSecret,
		"ruling fact 1: no root-chat transcript line carries the value")

	var eventBlobs []string
	drain := func() {
		for {
			select {
			case ev, ok := <-sub.C:
				if !ok {
					return
				}
				blob, mErr := json.Marshal(ev)
				if mErr != nil {
					blob = []byte(fmt.Sprintf("%+v", ev))
				}
				eventBlobs = append(eventBlobs, string(blob))
			default:
				return
			}
		}
	}
	require.Eventually(t, func() bool { drain(); return true },
		2*time.Second, 100*time.Millisecond, "fixture: the event bus settles")
	drain()
	require.NotContains(t, strings.Join(eventBlobs, "\n"), frozen2181FakeSecret,
		"ruling fact 1: no published event or notice carries the value")
}
