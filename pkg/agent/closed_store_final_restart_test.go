package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestClosedStoreFinalReachedParentOnceAfterRestart(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	al := newSteerALCallerCloses(t)
	closeLoop := sync.OnceFunc(al.Close)
	t.Cleanup(closeLoop)
	wireSteerCompletionDeps(t, al)

	const answer = "The helper finished before its result could be handed over."
	parent := newTestSteeringSession(t, al, "ws-1")
	child, provider := r1AdmitChild(t, al, parent, "closed-store-final", answer)
	store := al.GetSessionStore()
	lifecycle := al.GetSessionLifecycleStore()
	r1InjectBeforeCommit(t, al, child, func() {
		if err := store.Close(); err != nil {
			t.Errorf("close chat storage before handoff: %v", err)
		}
	})
	provider.open(0)
	joinGoalFixtureRuns(t, al)
	if !store.Closed() {
		t.Fatal("fixture did not close the store before the final handoff")
	}
	commitID := child.ExecutionID.RunID
	progress, _, retired, err := lifecycle.FinalDeliveryState(child.SessionID, child.Generation, commitID)
	if err != nil || retired || progress != (session.FinalDeliveryProgress{}) {
		t.Errorf("failed handoff progress=%+v retired=%v error=%v; want a committed final without delivery receipts", progress, retired, err)
	}

	al.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !al.WaitForActiveRequestsContext(ctx) {
		t.Fatal("active requests did not drain before restart")
	}
	closeLoop()

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	cfg := al.GetConfig()
	restarted := mustNewAgentLoop(t, cfg, msgBus, &mockProvider{})
	t.Cleanup(restarted.Close)
	sessions := restarted.GetSessionStore()
	if sessions == nil || sessions == store || sessions.BaseDir() != store.BaseDir() {
		t.Fatal("restart must open a new session store on the same folder")
	}
	lifecycle = session.NewLifecycleStore(lifecycle.Dir())
	inbox := session.NewMessageInboxStore(filepath.Join(cfg.Agents.Defaults.Home, "session_messages"))
	restarted.SetSessionMessagingStores(inbox, lifecycle)
	classifier := NewSteerRecordClassifier(lifecycle, sessions)
	deliverer := NewSteerUpwardDeliverer()
	restarted.SetSteerAudienceDeps(NewSteerAudienceResolver(classifier), steer.NopBoundaryObserver{}, deliverer)
	recovery := &SteerBootRecovery{Lifecycle: lifecycle, Sessions: sessions, Inbox: inbox, Classifier: classifier, Deliverer: deliverer, OperatorNotice: func(message string) { t.Log(message) }}
	// Observe the parent wake at the real bus before its consumer takes it.
	// A second delivery pass must not add another result or wake.
	for range 2 {
		if err := recovery.runFinalDeliveryPass(ctx); err != nil {
			t.Fatalf("boot final delivery pass: %v", err)
		}
	}
	finalID := fmt.Sprintf("%s:%d:final", child.SessionID, child.Generation)
	r1AssertFinals(t, restarted, child, map[string]string{finalID: answer})
	if got := len(msgBus.InboundChan()); got != 1 {
		t.Fatalf("parent wakes after repeated delivery passes = %d, want 1", got)
	}
	wake := <-msgBus.InboundChan()
	if wake.AsyncTranscriptSessionID != parent || wake.Metadata["steer_message_id"] != finalID {
		t.Fatalf("wake parent=%q result=%q; want parent=%q result=%q", wake.AsyncTranscriptSessionID, wake.Metadata["steer_message_id"], parent, finalID)
	}
}
