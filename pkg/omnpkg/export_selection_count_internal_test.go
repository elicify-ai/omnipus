// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// export_selection_count_internal_test.go: the count refusal of the agents
// selection names the real limit (MaxBundleAgents, founder Q125: 500), not
// the slice-B2 limit of 50 (epic #1094 landing 1).

package omnpkg

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func countAgentIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "agent-" + strconv.Itoa(i)
	}
	return ids
}

func TestCheckSelectionCountNamesTheLimit(t *testing.T) {
	if err := checkSelection(Selection{AgentIDs: countAgentIDs(MaxBundleAgents)}); err != nil {
		t.Fatalf("%d distinct agents must pass the count rule: %v", MaxBundleAgents, err)
	}
	err := checkSelection(Selection{AgentIDs: countAgentIDs(MaxBundleAgents + 1)})
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodeExportSelectionInvalid {
		t.Fatalf("%d agents: err = %v, want %s", MaxBundleAgents+1, err, CodeExportSelectionInvalid)
	}
	want := "select at most " + strconv.Itoa(MaxBundleAgents) + " agents"
	if got := pe.Detail["reason"]; got != want {
		t.Fatalf("reason = %q, want %q", got, want)
	}
	if strings.Contains(pe.Detail["reason"], "at most 50 agents") {
		t.Fatalf("reason %q still names the old limit of 50", pe.Detail["reason"])
	}
	if got := pe.Detail["count"]; got != strconv.Itoa(MaxBundleAgents+1) {
		t.Fatalf("count = %q, want %d", got, MaxBundleAgents+1)
	}
}
