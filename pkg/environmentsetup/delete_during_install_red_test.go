// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

// Timing rows for a workspace deleted while an installation starts or runs.
// The install-start hook fires between the lock file's open and its lock, so
// a test can remove the work folder (or its places) inside that window and
// prove what the starting installation then does:
//
//   - an installation whose work folder was removed while it started must
//     refuse, must clean up its own empty folders, and must leave nothing
//     behind under either base folder;
//   - the same refusal must hold whether or not an earlier installation had
//     left its lock file behind, and whether or not the removal already ran;
//   - a second start after a refused one must work when the work folder is
//     still there;
//   - a key folder that is a link is removed as the link alone; the folder it
//     points at and everything in it stay.
//
// This file references the hook, so it builds only on states that have it.
// The direct red proof for the refusal-while-running row on earlier states
// lives in delete_during_install_row23_red_test.go, which does not.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removeWhileInstallStarts sets the hook to run do inside the start window.
// The hook clears itself first: the work below takes locks of its own, and
// the hook fires again on every lock open.
func removeWhileInstallStarts(t *testing.T, do func()) {
	t.Helper()
	prev := testInstallLockOpened
	testInstallLockOpened = func() {
		testInstallLockOpened = nil
		do()
	}
	t.Cleanup(func() { testInstallLockOpened = prev })
}

// refuseWant asserts the start refused because the work folder was gone.
func refuseWant(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("the installation must refuse: the work folder was removed while it was starting")
	}
	if !errors.Is(err, errWorkFolderGone) {
		t.Fatalf("the refusal must be the removed-work-folder kind: %v", err)
	}
	if !strings.Contains(err.Error(), "the work folder was removed while the installation was starting") {
		t.Fatalf("the refusal must say so in plain words: %v", err)
	}
}

// nothingRemains asserts neither base folder holds anything for the key.
func nothingRemains(t *testing.T, home, key string) {
	t.Helper()
	left, err := RemainingWorkdirPlaces(home, key)
	if err != nil {
		t.Fatalf("list what remains: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("nothing may remain under either base folder, left over: %v", left)
	}
}

func TestBeginInstallRefusesWorkFolderRemovedDuringStart(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "workspaces", "b", "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatalf("create the work folder: %v", err)
	}
	// An earlier installation existed and is gone; its lock file stays.
	first, err := BeginInstall(home, work, ScopeWorkspace)
	if err != nil {
		t.Fatalf("the earlier installation must start: %v", err)
	}
	if err = first.Abort(); err != nil {
		t.Fatalf("abort the earlier installation: %v", err)
	}
	removeWhileInstallStarts(t, func() {
		if rerr := os.RemoveAll(filepath.Join(home, "workspaces", "b")); rerr != nil {
			t.Errorf("remove the workspace folder: %v", rerr)
		}
		if rerr := RemoveWorkdirPlaces(home, WorkspaceKey("b")); rerr != nil {
			t.Errorf("the removal must succeed once the earlier installation is gone: %v", rerr)
		}
	})
	target, err := BeginInstall(home, work, ScopeWorkspace)
	if err == nil {
		defer func() { _ = target.Abort() }()
	}
	refuseWant(t, err)
	nothingRemains(t, home, WorkspaceKey("b"))
}

func TestBeginInstallRefusesRemovedWorkFolderWithoutEarlierInstall(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "workspaces", "b", "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatalf("create the work folder: %v", err)
	}
	removeWhileInstallStarts(t, func() {
		if rerr := os.RemoveAll(filepath.Join(home, "workspaces", "b")); rerr != nil {
			t.Errorf("remove the workspace folder: %v", rerr)
		}
		if rerr := RemoveWorkdirPlaces(home, WorkspaceKey("b")); rerr != nil {
			t.Errorf("the removal must succeed: %v", rerr)
		}
	})
	_, err := BeginInstall(home, work, ScopeWorkspace)
	refuseWant(t, err)
	nothingRemains(t, home, WorkspaceKey("b"))
}

func TestBeginInstallRefusalCleansItsOwnEmptyFolders(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "workspaces", "b", "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatalf("create the work folder: %v", err)
	}
	removeWhileInstallStarts(t, func() {
		// Only the workspace folder goes; no removal of the places runs.
		if rerr := os.RemoveAll(filepath.Join(home, "workspaces", "b")); rerr != nil {
			t.Errorf("remove the workspace folder: %v", rerr)
		}
	})
	_, err := BeginInstall(home, work, ScopeWorkspace)
	refuseWant(t, err)
	// The start's own empty folders are gone; the owner-level folder stays.
	if _, statErr := os.Lstat(filepath.Join(home, "toolchains", "environment", "local", "workspaces", "b")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the start's empty key folder must be gone: %v", statErr)
	}
	if _, statErr := os.Lstat(filepath.Join(home, "toolchains", "environment", "local", "workspaces")); statErr != nil {
		t.Fatalf("the owner-level folder must stay: %v", statErr)
	}
	nothingRemains(t, home, WorkspaceKey("b"))
}

func TestBeginInstallAfterRefusalWorksWhenWorkFolderStays(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "workspaces", "b", "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatalf("create the work folder: %v", err)
	}
	// As when an agent is deleted: only the places go, the work folder stays.
	removeWhileInstallStarts(t, func() {
		if rerr := RemoveWorkdirPlaces(home, WorkspaceKey("b")); rerr != nil {
			t.Errorf("the removal must succeed: %v", rerr)
		}
	})
	first, err := BeginInstall(home, work, ScopeWorkspace)
	if err == nil {
		defer func() { _ = first.Abort() }()
	}
	refuseWant(t, err)
	second, err := BeginInstall(home, work, ScopeWorkspace)
	if err != nil {
		t.Fatalf("the second start must work: the work folder is still there: %v", err)
	}
	if err = second.Abort(); err != nil {
		t.Fatalf("abort the second installation: %v", err)
	}
}

func TestRemoveWorkdirPlacesOnKeyLinkRemovesTheLinkAlone(t *testing.T) {
	home := t.TempDir()
	if err := EnsureBaseFolders(home); err != nil {
		t.Fatalf("create the base folders: %v", err)
	}
	other := filepath.Join(home, "elsewhere")
	if err := os.MkdirAll(other, 0o750); err != nil {
		t.Fatalf("create the folder the link points at: %v", err)
	}
	if err := os.WriteFile(filepath.Join(other, ".install.lock"), []byte(""), 0o600); err != nil {
		t.Fatalf("write the lock file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local", "workspaces"), 0o750); err != nil {
		t.Fatalf("create the workspaces folder under the programs base: %v", err)
	}
	if err := os.Symlink(other, filepath.Join(home, "toolchains", "environment", "local", "workspaces", "b")); err != nil {
		t.Fatalf("plant the link: %v", err)
	}
	if err := RemoveWorkdirPlaces(home, WorkspaceKey("b")); err != nil {
		t.Fatalf("the removal of a linked key folder must succeed: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(home, "toolchains", "environment", "local", "workspaces", "b")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the link must be gone: %v", statErr)
	}
	if _, statErr := os.Lstat(other); statErr != nil {
		t.Fatalf("the folder the link pointed at must stay: %v", statErr)
	}
	if _, statErr := os.Lstat(filepath.Join(other, ".install.lock")); statErr != nil {
		t.Fatalf("the lock file in that folder must stay: %v", statErr)
	}
}
