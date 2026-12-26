// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// The preview server's one start-time writer exclusion must keep allowing a
// program that runs from the workspace's installed env at its moved place:
// the keyed place under the data root is not an agent write authority, so
// the refusal ("in a folder an agent can write") cannot fire for it. Before
// the move the installed programs sat inside the work folder — a folder the
// agent can write — where this check refuses.
//
// This row is a control, not a red-first row: the check is purely
// path-based, so it passes on the base tree and must stay green through the
// move. Its value is pinning that the move does not break the preview start
// path for workspace-installed programs, with the refusal control proving
// the check still bites where it should.
func TestProgramStartCheckAllowsWorkspaceInstalledProgramAtKeyedPlace(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "workspaces", "ws1", "work")
	envBin := filepath.Join(root, "toolchains", "environment", "local", "workspaces", "ws1", "work", "env", "bin")
	for _, dir := range []string{work, envBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The agent write authorities in force during a turn at the work folder.
	roots := []component.WriteRoot{
		{Path: work, Grant: "the turn's workspace"},
	}

	if err := CheckProgramStart("the workspace's installed program", envBin, roots); err != nil {
		t.Fatalf("a program at the keyed install place must pass the start check: %v", err)
	}

	// Control: the same check still refuses a program inside the work
	// folder — an agent can write there.
	if err := CheckProgramStart("the workspace's installed program", filepath.Join(work, "bin"), roots); err == nil {
		t.Fatal("a program inside the agent-writable work folder must still be refused")
	}
}
