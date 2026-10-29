package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
)

// Issue #1491 (scheduler-consolidation-check.md, gap G2). A /loop that was
// running when the gateway restarted must not silently stall. Requirement
// (oracle): after a restart, the loop is either re-armed (it runs again) or it
// ends with a message the user can see in the conversation.
//
// This is written as a real RED test, not a skip: it needs no unbuilt design.
// It simulates a restart with the pieces production boot uses: the first
// scheduler is stopped, time passes beyond the pending self-paced run, and a
// NEW LoopScheduler is created over the SAME store file, started, and handed to
// the agent loop.
//
// Accepted outcomes after the restart (either one satisfies the requirement):
//  1. re-armed: the loop's run count rose, so it ran again, or
//  2. ended visibly: the loop state is cleared AND the conversation transcript
//     gained at least one entry the user can see.
func TestLoopScheduler_RestartWithOverdueSelfPacedRun_ReArmsOrEndsVisibly(t *testing.T) {
	al, _ := newGoalLoopTestLoop(
		t, &selfPacedTurnProvider{marker: "LOOP_NEXT: 10m — waiting for the next check"}, nil,
	)
	agentInst, _ := al.GetRegistry().GetAgent("native-agent")
	store, sid := newGoalTestSession(t, al, agentInst.ID)

	storePath := filepath.Join(t.TempDir(), "loops", "jobs.json")
	ls1 := NewLoopScheduler(storePath, al)
	clk1 := newTriggerFakeClock()
	ls1.SetClock(clk1)
	if err := ls1.Start(); err != nil {
		t.Fatalf("SETUP: first scheduler start: %v", err)
	}
	t.Cleanup(ls1.Stop)
	al.SetLoopScheduler(ls1)

	opts := processOptions{
		TranscriptStore: store, TranscriptSessionID: sid,
		Channel: "webchat", ChatID: "c1", SessionKey: "sk1", UserInitiated: true,
	}
	matched, handled, _ := al.applyLoopCommandPrompt(context.Background(),
		bus.InboundMessage{Content: "/loop check on the deploy", UserInitiated: true}, agentInst, &opts)
	if !matched || !handled {
		t.Fatalf("SETUP: /loop not started: matched=%v handled=%v", matched, handled)
	}
	started, err := store.GetMeta(sid)
	if err != nil || started.LoopMode == "" || started.LoopJobID == "" {
		t.Fatalf("SETUP: expected an active self-paced loop with a pending run, got meta=%+v err=%v", started, err)
	}

	// The gateway goes down before the loop's first run fires.
	ls1.Stop()
	runsBefore := started.LoopRunCount
	entriesBefore, err := store.ReadTranscript(sid)
	if err != nil {
		t.Fatalf("SETUP: ReadTranscript: %v", err)
	}

	// Restart ten minutes later: new scheduler, same store file, as at boot.
	clk2 := newTriggerFakeClock()
	clk2.Advance(10 * time.Minute)
	ls2 := NewLoopScheduler(storePath, al)
	ls2.SetClock(clk2)
	if err := ls2.Start(); err != nil {
		t.Fatalf("SETUP: second scheduler start: %v", err)
	}
	t.Cleanup(ls2.Stop)
	al.SetLoopScheduler(ls2)

	// Give a re-arm every fair chance to fire: offer due jobs now, then again
	// after a further 16 minutes (past the self-paced fallback delay).
	ls2.RunDueJobs(clk2.Now())
	ls2.WaitForLane()
	clk2.Advance(16 * time.Minute)
	ls2.RunDueJobs(clk2.Now())
	ls2.WaitForLane()

	after, err := store.GetMeta(sid)
	if err != nil {
		t.Fatalf("GetMeta: %v", err)
	}
	if after.LoopRunCount > runsBefore {
		return // re-armed and ran again
	}
	entriesAfter, err := store.ReadTranscript(sid)
	if err != nil {
		t.Fatalf("ReadTranscript: %v", err)
	}
	if after.LoopMode == "" && len(entriesAfter) > len(entriesBefore) {
		return // ended, and the user was told
	}
	t.Fatalf("#1491: after a restart the self-paced loop neither ran again nor ended with a visible message: "+
		"run_count %d -> %d, loop mode %q, job count in store %d, transcript entries %d -> %d",
		runsBefore, after.LoopRunCount, after.LoopMode, len(ls2.ListEnabledJobs()),
		len(entriesBefore), len(entriesAfter))
}
