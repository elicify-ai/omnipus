// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package plan

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
)

// A plan stores its creator, preserves the origin of a patch without a new
// writer, and persists the instruction writer in place of its previous value.
func TestPlanProvenance_CreateStoresAndUpdateReplaces(t *testing.T) {
	s := newStore(t)
	p := mkPlan("Provenance Plan", "ws-1", "agent-a")
	p.Provenance = joborigin.Web
	if err := s.Create(p); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := s.Get(p.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if want := joborigin.Web; got.Provenance != want {
		t.Fatalf("created provenance = %v, want %v", got.Provenance, want)
	}

	// A store patch without an explicit writer preserves the origin.
	title := "Edited by the same writer"
	edited, err := s.Update(p.ID, Patch{Title: &title})
	if err != nil {
		t.Fatalf("Update without a different writer: %v", err)
	}
	if want := joborigin.Web; edited.Provenance != want {
		t.Fatalf("after an update without a writer provenance = %v, want unchanged %v", edited.Provenance, want)
	}

	// An instruction change from another writer replaces the value.
	objective := "Changed by an agent"
	agentTurn := joborigin.Connector("a")
	replaced, err := s.Update(p.ID, Patch{Objective: &objective, Provenance: &agentTurn})
	if err != nil {
		t.Fatalf("agent Update: %v", err)
	}
	want := joborigin.Connector("a")
	if replaced.Provenance != want {
		t.Fatalf("after an agent change provenance = %v, want the writer %v", replaced.Provenance, want)
	}
	reloaded, err := s.Get(p.ID)
	if err != nil {
		t.Fatalf("Get after replacement: %v", err)
	}
	if reloaded.Provenance != want {
		t.Fatalf("persisted provenance = %v, want %v", reloaded.Provenance, want)
	}

	// A damage sentinel remains nonpermissive rather than reverting to web.
	damaged := joborigin.Damaged
	failed, err := s.Update(p.ID, Patch{Objective: &objective, Provenance: &damaged})
	if err != nil {
		t.Fatalf("damage Update: %v", err)
	}
	if failed.Provenance != joborigin.Damaged {
		t.Fatalf("the explicit damage sentinel must survive the store patch, got %v", failed.Provenance)
	}
}
