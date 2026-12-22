// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// CA optional pin row (16 Dec, relayed by the lead; #1512/2181 QA pack):
// LifecycleStore.PruneTerminal must never prune a NON-terminal record — a
// running session whose current generation carries an open Stop fence keeps
// its record however old it is and however far the retention cutoff is
// pushed — while the same call must prune an old TERMINAL record. The
// terminal contrast IS the failability proof the CA asked for: it shows the
// prune ran in this very call (a mutant that prunes nothing fails
// removed == 1; a mutant that prunes everything fails the running record's
// reload), so no bypass-the-guard mutant is needed.
//
// Spec sources: the CA's ruling (lead relay, 16 Dec) for the row's shape;
// lifecycle.go's PruneTerminal invariant comment ("a NON-terminal record is
// NEVER pruned") and Stop's doc comment (lifecycle.go, "Stop is the durable
// Stop marker on THIS session's own record (D8); nil means no Stop has been
// stamped for the record's current generation") for the open-stop shape —
// State running + Stop{Generation == record generation} is the in-flight
// fence the Stopped() predicate reads. Expected GREEN on the release base
// and on f31ebd633 (this pins existing behaviour; it is not a RED row).

package session

import (
	"errors"
	"testing"
	"time"
)

func TestLifecyclePruneTerminal_RunningWithOpenStopSurvives_2181(t *testing.T) {
	s := newTestLifecycleStore(t)

	// Persist stamps UpdatedAt with its own clock, so "old" is produced by
	// pushing the prune's `now` far past the records' time instead of
	// faking timestamps: with retentionDays = 1 the cutoff lands a day
	// AHEAD of every record written here — nothing is old by accident, and
	// the terminal contrast proves age alone decides, not the running
	// record's youth.
	testWall := time.Now()
	pruneNow := testWall.Add(48 * time.Hour)
	const retentionDays = 1

	const runningID = "prune-pin-running-2181"
	const terminalID = "prune-pin-terminal-2181"

	// The pinned shape: running, with a Stop open on its current generation.
	if err := s.Persist(&LifecycleRecord{
		SessionID:      runningID,
		Generation:     1,
		State:          LifecycleRunning,
		OwnerScopeKind: OwnerScopeHuman,
		WorkspaceID:    "ws-2181",
		AgentID:        "ray",
		Stop: &Stop{
			At:         testWall,
			Generation: 1,
			By:         Principal{Kind: PrincipalKindHuman, ID: "founder-2181"},
		},
	}); err != nil {
		t.Fatalf("persist running record with open stop: %v", err)
	}

	// The contrast: a terminal record with no descendants, old enough for
	// the same cutoff. The store's terminal set is completed/failed ONLY
	// (lifecycle.go terminalLifecycleStates) — a stopped record is
	// non-terminal by that definition (it can be revived), so the contrast
	// uses LifecycleCompleted. (First cut used LifecycleStopped with a
	// StopNote; the f31ebd633 green round failed it correctly — removed 0 —
	// receipt out-2181-ta-1512-hook-green1/pin-race.log.)
	if err := s.Persist(&LifecycleRecord{
		SessionID:      terminalID,
		Generation:     1,
		State:          LifecycleCompleted,
		OwnerScopeKind: OwnerScopeHuman,
		WorkspaceID:    "ws-2181",
		AgentID:        "ray",
	}); err != nil {
		t.Fatalf("persist terminal contrast record: %v", err)
	}

	removed, err := s.PruneTerminal(retentionDays, pruneNow)
	if err != nil {
		t.Fatalf("PruneTerminal: %v", err)
	}
	// The CA's failability proof: exactly the terminal record was removed in
	// THIS call — the prune demonstrably ran.
	if removed != 1 {
		t.Fatalf("PruneTerminal removed %d records, want exactly 1 (the terminal contrast)", removed)
	}

	// The pin: the running record still loads, still running, with its stop
	// open on the same generation.
	kept, err := s.Load(runningID)
	if err != nil {
		t.Fatalf("running record with an open stop was pruned (load: %v) — a non-terminal record must survive PruneTerminal at any age", err)
	}
	if kept.State != LifecycleRunning {
		t.Errorf("kept record state = %q, want %q", kept.State, LifecycleRunning)
	}
	if kept.Generation != 1 {
		t.Errorf("kept record generation = %d, want 1", kept.Generation)
	}
	if kept.Terminal() {
		t.Errorf("kept record reports terminal; the pin is about a running record surviving the prune")
	}
	if kept.Stop == nil {
		t.Fatalf("kept record lost its Stop — the open fence on the current generation must survive the prune")
	}
	if kept.Stop.Generation != kept.Generation {
		t.Errorf("kept record stop.generation = %d, want the record's own generation %d (an open stop belongs to the current generation)", kept.Stop.Generation, kept.Generation)
	}

	// And the contrast really is gone: loading it reports not-found, not a
	// silently retained record.
	if _, err := s.Load(terminalID); !errors.Is(err, ErrLifecycleNotFound) {
		t.Errorf("terminal contrast record after prune: err = %v, want ErrLifecycleNotFound", err)
	}
}
