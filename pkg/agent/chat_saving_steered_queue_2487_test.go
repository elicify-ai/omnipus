package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// FR-002 (#2487): preserve the saved turn's wait/error decision without
// discarding an instruction accepted for the same execution.
func TestChatSaving2487CapturedDecisionAndAcceptedSteering(t *testing.T) {
	const (
		initialAnswer = "I have not finished checking the seed trays."
		instruction   = "Count the sunflower seeds in the blue tray."
		finalAnswer   = "The blue tray has seven sunflower seeds."
	)
	for _, tc := range []struct {
		name       string
		lookupErr  bool
		queueEarly bool
		queueLate  bool
	}{
		{name: "waiting_with_accepted_continuation", queueEarly: true},
		{name: "lookup_error_with_work_before_drain", lookupErr: true, queueEarly: true},
		{name: "lookup_error_with_work_after_empty_drain", lookupErr: true, queueLate: true},
		{name: "lookup_error_without_work", lookupErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OMNIPUS_HOME", t.TempDir())
			t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")
			al, _ := newSteerAL(t)
			wireSteerCompletionDeps(t, al)
			al.GetConfig().Performance.MaxParallelAgents = 2
			al.GetConfig().Performance.MaxDelegationDepth = 2
			p := &r1CompletionProvider{
				answers: []string{initialAnswer, finalAnswer}, entered: make(chan int, 2),
				release: []chan struct{}{make(chan struct{}), make(chan struct{})},
			}
			p.openAll()
			inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
			if !ok {
				t.Fatal("SETUP: registered test agent is missing")
			}
			inst.Provider = p
			ctx := context.Background()
			parent := newTestSteeringSession(t, al, "ws-1")
			child := g1LaunchQueuedChild(t, al, parent, "save-queue-2487-child")
			desc := g1LaunchQueuedChild(t, al, child.SessionID, "save-queue-2487-descendant")
			if tc.lookupErr {
				// An idle running record stays in the parent index but has
				// no live turn to block completion after the fault is gone.
				setLifecycleState1020(t, al, desc.SessionID, session.LifecycleRunning)
			}
			if waiting, err := al.hasRunningOrQueuedDescendant(child.SessionID); err != nil || waiting == tc.lookupErr {
				t.Fatalf("SETUP: healthy descendant read = (%t, %v); want waiting=%t, no error", waiting, err, !tc.lookupErr)
			}
			rec, ts := admitChatSaving2487QueueTurn(t, al, child)
			restore := func() {}
			if tc.lookupErr {
				restore = blockChatSaving2487DescendantRead(t, al, desc.SessionID)
			}
			result, runErr := al.runSteeredTurnBody(ctx, rec, ts)
			restore()
			if runErr != nil || result.finalContent != initialAnswer || len(p.Requests()) != 1 || al.liveTurnForSession(rec.SessionID) != nil {
				t.Fatalf("SETUP: initial body = (%q, %v), model calls=%d, live=%t; want one finished turn with %q",
					result.finalContent, runErr, len(p.Requests()), al.liveTurnForSession(rec.SessionID) != nil, initialAnswer)
			}
			wait := result.steeredDescendants
			if wait == nil || wait.waiting == tc.lookupErr || (wait.err != nil) != tc.lookupErr {
				t.Fatalf("SETUP: captured decision = %+v; want waiting=%t, lookup error present=%t", wait, !tc.lookupErr, tc.lookupErr)
			}
			if tc.lookupErr {
				var pathErr *os.PathError
				wantPath := filepath.Join(al.GetSessionLifecycleStore().Dir(), desc.SessionID+".jsonl")
				if !errors.As(wait.err, &pathErr) || pathErr.Path != wantPath {
					t.Fatalf("SETUP: captured error = %v; want lifecycle read error for %q", wait.err, wantPath)
				}
				if waiting, err := al.hasRunningOrQueuedDescendant(rec.SessionID); waiting || err != nil {
					t.Fatalf("SETUP: descendant read after restore = (%t, %v); want a healthy, quiet frontier", waiting, err)
				}
			}
			t.Logf("captured initial decision: waiting=%t lookup_error=%v", wait.waiting, wait.err)
			if tc.queueEarly {
				acceptChatSaving2487Steer(t, al, rec, instruction)
			}
			if !tc.lookupErr {
				err := al.completeSteeredTurnForExecution(ctx, rec, result, runErr, al.tsExecutionClaim(ts, rec.SessionID))
				if !errors.Is(err, errCompleteSteeringPending) {
					t.Errorf("recorded waiting with accepted continuation = %v; want errCompleteSteeringPending", err)
				}
				r1AssertNoFinal(t, al, rec)
				return
			}

			if !tc.queueEarly && !al.steering.scopeEmpty(rec.SessionID) {
				t.Fatal("SETUP: first drain did not start with an empty real queue")
			}
			ts, result, runErr = al.drainSteeredTurn(ctx, rec, ts, result, runErr)
			if tc.queueLate {
				if !al.steering.scopeEmpty(rec.SessionID) || len(p.Requests()) != 1 {
					t.Fatalf("SETUP: first drain must return with no queue items and one original call; queue=%d calls=%d",
						al.pendingSteeringCountForScope(rec.SessionID), len(p.Requests()))
				}
				t.Log("first drain returned with the real steering queue still empty; admitting work before disposition")
				acceptChatSaving2487Steer(t, al, rec, instruction)
			}
			if !tc.queueEarly && !tc.queueLate {
				err := al.completeSteeredTurnForExecution(ctx, rec, result, runErr, al.tsExecutionClaim(ts, rec.SessionID))
				if !errors.Is(err, wait.err) {
					t.Errorf("lookup error with no work = %v; want original captured error %v", err, wait.err)
				}
				r1AssertNoFinal(t, al, rec)
				return
			}

			al.disposeSteeredTurnResult(ts, rec, rec.Generation, result, runErr)
			assertChatSaving2487QueuedOutcome(t, al, p, rec, instruction, finalAnswer)
		})
	}
}

// Use the runtime admission primitives in their normal order. Split the real
// body, drain and disposition calls so late acceptance never races a second
// owner or depends on a test hook inside the drain.
func admitChatSaving2487QueueTurn(t *testing.T, al *AgentLoop, rec *session.LifecycleRecord) (*session.LifecycleRecord, *turnState) {
	t.Helper()
	gate := al.steerAdmission()
	gate.entryMu.Lock()
	defer gate.entryMu.Unlock()
	lifecycle := al.GetSessionLifecycleStore()
	claim := executionClaim{SessionID: rec.SessionID, Generation: rec.Generation, RunID: freshRunID(), BootSeq: al.bootEpochFor()}
	if err := stampAdmissionExecution(lifecycle, claim.SessionID, claim.Generation, claim.RunID, claim.BootSeq, rec.ExecutionID); err != nil {
		t.Fatalf("SETUP: stamp admission: %v", err)
	}
	if ok, pos, capacity := gate.tryAdmitRun(claim.SessionID, claim.Generation, claim.RunID, claim.BootSeq); !ok {
		t.Fatalf("SETUP: genuine admission did not reserve a slot: position=%d cap=%d", pos, capacity)
	}
	selected, err := al.attachSteeredExecution(claim)
	if err != nil {
		t.Fatalf("SETUP: attach execution: %v", err)
	}
	t.Cleanup(func() {
		if dispositionErr := al.finishExecutionDisposition(selected); dispositionErr != nil {
			t.Errorf("cleanup: retire execution: %v", dispositionErr)
		}
	})
	ts, err := al.reconstructSteeredTurn(rec, nil)
	if err != nil {
		t.Fatalf("SETUP: reconstruct: %v", err)
	}
	if identityErr := ts.setExecutionIdentity(claim.RunID, claim.BootSeq); identityErr != nil {
		t.Fatalf("SETUP: bind turn identity: %v", identityErr)
	}
	ts.opts.executionDisposition = selected
	if !al.registerTurnIfAbsent(ts) {
		t.Fatal("SETUP: cannot register fixture's admitted turn")
	}
	running, err := commitSteeredExecutionState(lifecycle, claim, session.LifecycleRunning, "")
	if err != nil || !claim.matches(running) || !gate.hasExecutionReservation(claim) {
		t.Fatalf("SETUP: running write/reservation mismatch: record=%+v error=%v", running, err)
	}
	al.steering.reopenScopeForGeneration(rec.SessionID, rec.Generation)
	return running, ts
}

func blockChatSaving2487DescendantRead(t *testing.T, al *AgentLoop, id string) func() {
	t.Helper()
	path := filepath.Join(al.GetSessionLifecycleStore().Dir(), id+".jsonl")
	spare := t.TempDir()
	backup := filepath.Join(spare, "record")
	if err := os.Rename(path, backup); err != nil {
		t.Fatalf("SETUP: preserve descendant lifecycle file: %v", err)
	}
	blocker, restored := false, false
	restore := func() {
		if restored {
			return
		}
		if blocker {
			if err := os.Rename(path, filepath.Join(spare, "read-blocker")); err != nil {
				t.Fatalf("SETUP: move temporary read blocker aside: %v", err)
			}
			blocker = false
		}
		if err := os.Rename(backup, path); err != nil {
			t.Fatalf("SETUP: restore descendant lifecycle file: %v", err)
		}
		restored = true
	}
	t.Cleanup(restore)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("SETUP: stage temporary lifecycle read blocker: %v", err)
	}
	blocker = true
	return restore
}

func acceptChatSaving2487Steer(t *testing.T, al *AgentLoop, rec *session.LifecycleRecord, text string) {
	t.Helper()
	const correlation = "save-queue-2487-accepted"
	id, status, err := al.EnqueueSteeringMessageWithStatus(rec.SessionID, rec.AgentID, providers.Message{Role: "user", Content: text}, correlation)
	if err != nil || id != correlation || status != EnqueueStatusNormal {
		t.Fatalf("SETUP: actual steer acceptance = (%q, %v, %v); want %q in main queue", id, status, err, correlation)
	}
	if got := al.pendingSteeringCountForScope(rec.SessionID); got != 1 {
		t.Fatalf("SETUP: queue depth after accepted steer = %d; want 1", got)
	}
	t.Logf("accepted real steering item %q, text=%q, queue depth=1", id, text)
}

func assertChatSaving2487QueuedOutcome(t *testing.T, al *AgentLoop, p *r1CompletionProvider, rec *session.LifecycleRecord, text, answer string) {
	t.Helper()
	requests := p.Requests()
	if len(requests) != 2 {
		t.Errorf("accepted steering %q ran %d follow-up requests; want exactly 1", text, len(requests)-1)
	}
	if len(requests) >= 2 {
		count := 0
		for _, msg := range requests[1] {
			if msg.Role == "user" && !msg.Volatile {
				count += strings.Count(msg.Content, text)
			}
		}
		if count != 1 {
			t.Errorf("next request contained accepted steering %q %d times; want exactly 1", text, count)
		}
	}
	if got := al.pendingSteeringCountForScope(rec.SessionID); got != 0 {
		t.Errorf("steering queue retains %d accepted items after disposition; want 0", got)
	}
	got := nestedWait2487ParentAnswers(t, al, rec.SteeringSessionID(), rec.SessionID)
	if len(got) != 1 || got[0] != answer {
		t.Errorf("parent handbacks = %q; want [%q] only", got, answer)
	}
}
