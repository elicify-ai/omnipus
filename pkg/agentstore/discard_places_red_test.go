// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agentstore

// Rows for DiscardPending saying which of the pending agent's places
// survived. When the discard cannot remove everything, the returned error
// must carry, as a *DiscardError, exactly the things that remain: the
// installed-programs or document-cache folder counts as its own kind
// ("installed programs or document cache"), and a kind that was removed
// cleanly must not be named.
//
// BEFORE THE CHANGE this file does not build: *DiscardError does not exist
// yet. That build failure is the loud red the row table names ("red: the
// type does not exist"); the pre-change leg of the run excludes this file,
// because one uncompilable file would hide every other verdict in the
// package. Removal failure is injected the way the neighbouring rows do it:
// a folder with a file inside and its write right taken (0500), so only a
// non-root user sees the failure.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// discardPlacesFixture creates a pending agent with installed programs and a
// document cache at the keyed places.
func discardPlacesFixture(t *testing.T, id string) (s *Store, home string) {
	t.Helper()
	home = t.TempDir()
	s = New(home)
	_, err := s.CreatePendingState(id, pendingTestAgent(id), "soul", "")
	requireNoError(t, err)
	key := "agents/" + id
	for _, dir := range []string{
		filepath.Join(home, "toolchains", "environment", "local", key, "env", "bin"),
		filepath.Join(home, "cache", "documents", key),
	} {
		requireMkdir(t, dir)
	}
	requireWrite(t, filepath.Join(home, "toolchains", "environment", "local", key, "env", "bin", "tool"), "#!/bin/sh\n")
	requireWrite(t, filepath.Join(home, "cache", "documents", key, "doc.txt"), "document")
	return s, home
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func requireMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
}

func requireWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// takeWriteRight makes a folder unremovable for a non-root user: a file
// inside and the write right taken from the folder itself.
func takeWriteRight(t *testing.T, dir string) {
	t.Helper()
	requireWrite(t, filepath.Join(dir, "keeper.txt"), "keep")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// TestDiscardPendingNamesSurvivingProgramsOnly: only the programs folder
// cannot be removed; the pending record and the agent folder are gone, and
// the error names exactly the programs kind. Before the change this fails
// with the build of this file (the error type does not exist).
func TestDiscardPendingNamesSurvivingProgramsOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	const id = "places-only"
	s, home := discardPlacesFixture(t, id)
	key := filepath.Join(home, "toolchains", "environment", "local", "agents", id)
	takeWriteRight(t, key)

	err := s.DiscardPending(id)
	var disc *DiscardError
	requireErrorAs(t, err, &disc)
	if !disc.InstalledPlaces {
		t.Fatalf("the error must name the surviving programs kind: %#v", disc)
	}
	if disc.AgentFolder {
		t.Fatalf("the agent folder was removed; it must not be named: %#v", disc)
	}
	if disc.PendingRecord {
		t.Fatalf("the pending record was removed; it must not be named: %#v", disc)
	}
	if _, err := os.Stat(filepath.Join(home, "entities", "agents", id+".pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pending record must be gone, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents", id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the agent folder must be gone, err=%v", err)
	}
}

// TestDiscardPendingNamesSurvivingAgentFolderAndPrograms: the agent folder
// cannot be removed and the programs folder exists; the error names both,
// not the pending record.
func TestDiscardPendingNamesSurvivingAgentFolderAndPrograms(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	const id = "agent-folder-and-places"
	s, _ := discardPlacesFixture(t, id)
	takeWriteRight(t, filepath.Join(s.home, "agents", id))

	err := s.DiscardPending(id)
	var disc *DiscardError
	requireErrorAs(t, err, &disc)
	if !disc.AgentFolder || !disc.InstalledPlaces {
		t.Fatalf("the error must name the agent folder and the programs kind: %#v", disc)
	}
	if disc.PendingRecord {
		t.Fatalf("the pending record was removed; it must not be named: %#v", disc)
	}
}

// TestDiscardPendingNamesSurvivingAgentFolderOnly: no programs folder and no
// cache folder exist; the agent folder cannot be removed; the error names
// only the agent folder.
func TestDiscardPendingNamesSurvivingAgentFolderOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	const id = "agent-folder-only"
	home := t.TempDir()
	s := New(home)
	_, createErr := s.CreatePendingState(id, pendingTestAgent(id), "soul", "")
	requireNoError(t, createErr)
	takeWriteRight(t, filepath.Join(home, "agents", id))

	err := s.DiscardPending(id)
	var disc *DiscardError
	requireErrorAs(t, err, &disc)
	if !disc.AgentFolder {
		t.Fatalf("the error must name the surviving agent folder: %#v", disc)
	}
	if disc.InstalledPlaces {
		t.Fatalf("no programs folder exists; it must not be named: %#v", disc)
	}
	if disc.PendingRecord {
		t.Fatalf("the pending record was removed; it must not be named: %#v", disc)
	}
}

func requireErrorAs(t *testing.T, err error, target any) {
	t.Helper()
	if !errors.As(err, target) {
		t.Fatalf("the error must be a *DiscardError, got %T: %v", err, err)
	}
}
