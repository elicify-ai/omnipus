// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

// A work folder is deleted while an installation into it is still running.
// The removal of the folder's places must refuse with an error that names
// both that places remain and that an installation is running; the running
// installation's programs folder stays; the document cache is removed; and
// once the installation has aborted, a second removal clears everything, so
// nothing is left over silently.
//
// This file deliberately does not reference the install-start hook, so it
// compiles and runs on states before the hook existed: it is the direct red
// proof for this row on those states. The timing rows live in
// delete_during_install_red_test.go, which references the hook.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveWorkdirPlacesRefusedWhileInstallRunning(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "workspaces", "b", "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatalf("create the work folder: %v", err)
	}
	target, err := BeginInstall(home, work, ScopeWorkspace)
	if err != nil {
		t.Fatalf("the installation must start: %v", err)
	}
	// The workspace's document cache exists while the installation runs.
	cacheDir := filepath.Join(home, "cache", "documents", "workspaces", "b")
	if err = os.MkdirAll(cacheDir, 0o750); err != nil {
		t.Fatalf("create the document cache: %v", err)
	}
	if err = os.WriteFile(filepath.Join(cacheDir, "doc.txt"), []byte("doc\n"), 0o600); err != nil {
		t.Fatalf("write into the document cache: %v", err)
	}

	// The workspace folder goes; the places removal must refuse while the
	// installation still runs.
	if err = os.RemoveAll(filepath.Join(home, "workspaces", "b")); err != nil {
		t.Fatalf("remove the workspace folder: %v", err)
	}
	err = RemoveWorkdirPlaces(home, WorkspaceKey("b"))
	if err == nil {
		t.Fatal("the removal must refuse while an installation is running into the folder — " +
			"removing it silently under the installation is the fault this row exists for")
	}
	if !errors.Is(err, ErrPlacesRemain) {
		t.Fatalf("the refusal must name that installed programs or document cache remain: %v", err)
	}
	if !errors.Is(err, ErrInstallRunning) {
		t.Fatalf("the refusal must name that an installation is still running: %v", err)
	}
	programs := filepath.Join(home, "toolchains", "environment", "local", "workspaces", "b")
	if _, statErr := os.Lstat(programs); statErr != nil {
		t.Fatalf("the running installation's programs folder must still be there: %v", statErr)
	}
	if _, statErr := os.Lstat(cacheDir); statErr == nil {
		t.Fatal("the document cache must be gone after the refused removal")
	}

	if err = target.Abort(); err != nil {
		t.Fatalf("abort the installation: %v", err)
	}
	if err = RemoveWorkdirPlaces(home, WorkspaceKey("b")); err != nil {
		t.Fatalf("after the abort the removal must succeed: %v", err)
	}
	var left []string
	left, err = RemainingWorkdirPlaces(home, WorkspaceKey("b"))
	if err != nil {
		t.Fatalf("list what remains: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("nothing may remain under either base folder, left over: %v", left)
	}
}
