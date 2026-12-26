// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package environmentsetup

// Rows for the two base folders that hold every work folder's places. They
// are created at start, before any agent runs, so the sandbox rules of every
// child find both folders in place. Before the change EnsureBaseFolders
// does not exist, so this file does not build — that build failure is the
// loud red the row table names; the pre-change leg of the run excludes this
// file. This package tests with plain testing, not testify.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestEnsureBaseFoldersCreatesBothTwice: on an empty data folder both base
// folders come into existence, and a second call is without error too.
func TestEnsureBaseFoldersCreatesBothTwice(t *testing.T) {
	data := t.TempDir()

	if err := EnsureBaseFolders(data); err != nil {
		t.Fatalf("first call must succeed: %v", err)
	}
	for _, dir := range []string{
		filepath.Join(data, "toolchains", "environment", "local"),
		filepath.Join(data, "cache", "documents"),
	} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("%s must exist as a folder after the first call, err=%v", dir, err)
		}
	}

	if err := EnsureBaseFolders(data); err != nil {
		t.Fatalf("second call must succeed on existing folders: %v", err)
	}
}

// TestEnsureBaseFoldersRefusesLinkedCacheBase: the document base folder's
// parent being a link to a folder elsewhere is refused; nothing is created
// behind the link, and the programs base folder is still created all the
// same.
func TestEnsureBaseFoldersRefusesLinkedCacheBase(t *testing.T) {
	data := t.TempDir()
	outside := t.TempDir() // must exist, so the link resolves
	if err := os.Symlink(outside, filepath.Join(data, "cache")); err != nil {
		t.Fatalf("NOT RUN: symlinks are unavailable on this host: %v", err)
	}

	err := EnsureBaseFolders(data)
	if err == nil {
		t.Fatal("a linked cache base must be refused")
	}

	entries, listErr := os.ReadDir(outside)
	if listErr != nil {
		t.Fatalf("read outside folder: %v", listErr)
	}
	if len(entries) != 0 {
		t.Fatalf("nothing may be created behind the link, found %d entries", len(entries))
	}
	documents := filepath.Join(data, "cache", "documents")
	if _, statErr := os.Stat(documents); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("no documents folder may appear behind the link, err=%v", statErr)
	}
	info, err := os.Stat(filepath.Join(data, "toolchains", "environment", "local"))
	if err != nil || !info.IsDir() {
		t.Fatalf("the programs base folder must still be created, err=%v", err)
	}
}
