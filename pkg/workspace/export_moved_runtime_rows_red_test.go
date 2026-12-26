// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

// RED row: programs stay out of every export, and the left-out row that
// names them must read the NEW place —
// <data>/toolchains/environment/local/<key>/env — instead of the old
// in-work <work>/.omnipus/env. After the move the work tree carries no
// .omnipus of its own, so the row is produced by reading the work folder's
// key folder through the same no-follow, home-relative lister.
//
// The expected row paths are derived from the rules above (new place +
// key), never from the code under test.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// exportRuntimeFixture builds a data folder with one workspace whose work
// tree is clean of any runtime metadata, and whose install lives at the
// new place with two runtime folders in it.
func exportRuntimeFixture(t *testing.T) (home, id, envRoot string) {
	t.Helper()
	home = t.TempDir()
	id = "ws-exp"
	work := WorkDir(home, id)
	if err := os.MkdirAll(filepath.Join(work, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	b6Write(t, filepath.Join(work, "notes", "a.md"), "ordinary work file")
	envRoot = filepath.Join(home, "toolchains", "environment", "local", "workspaces", id, "work", "env")
	for _, rt := range []string{"pyenv", "nodeenv"} {
		dir := filepath.Join(envRoot, rt)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		b6Write(t, filepath.Join(dir, "payload.txt"), "installed program bytes")
	}
	// The keyed document cache of this work folder exists too; exports never
	// touch it, and it must not appear as a runtime row.
	if err := os.MkdirAll(filepath.Join(home, "cache", "documents", "workspaces", id, "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home, id, envRoot
}

// leftOutReason returns the recorded reason for a left-out path, "" when the
// path was not left out at all.
func leftOutReason(tree WorkTree, path string) string {
	for _, l := range tree.LeftOut {
		if l.Path == path {
			return l.Reason
		}
	}
	return ""
}

// With the install at the moved place, listing the work tree names both
// runtime folders as left-out rows at their new home-relative path, with the
// runtime reason — and nothing under them is read or listed as files.
// RED on the base: the listing finds no runtime place at all (the work tree
// carries no .omnipus), so no runtime row is produced.
func TestListWorkFilesNamesRuntimesAtTheMovedPlace(t *testing.T) {
	home, id, envRoot := exportRuntimeFixture(t)

	// Fixture pre-condition: the planted install really sits at the moved
	// place, so a missing row below can only mean the listing ignored it.
	if _, err := os.Stat(filepath.Join(envRoot, "pyenv", "payload.txt")); err != nil {
		t.Fatalf("fixture pre-condition: the planted install is missing: %v", err)
	}

	reader := &b6Reader{home: home}
	tree, err := ListWorkFiles(id, "", reader.list)
	if err != nil {
		t.Fatalf("ListWorkFiles: %v", err)
	}

	for _, rt := range []string{"pyenv", "nodeenv"} {
		wantPath := "toolchains/environment/local/workspaces/" + id + "/work/env/" + rt
		reason := leftOutReason(tree, wantPath)
		if reason == "" {
			t.Fatalf("no left-out row names the moved runtime place %q; left-out rows: %+v", wantPath, tree.LeftOut)
		}
		if reason != WorkLeftOutRuntime {
			t.Fatalf("row %q carries reason %q, want %q", wantPath, reason, WorkLeftOutRuntime)
		}
	}
	for _, f := range tree.Files {
		if strings.HasPrefix(f.Path, "toolchains/environment/local/") {
			t.Fatalf("runtime payload bytes must never be listed as work files, got %q", f.Path)
		}
		if strings.HasPrefix(f.Path, "cache/documents/") {
			t.Fatalf("the document cache must never be listed as work files, got %q", f.Path)
		}
	}
	// The ordinary work file is still listed, and the walk never entered the
	// runtime folders (only the env dir itself was named by the row reader).
	found := false
	for _, f := range tree.Files {
		if f.Path == "notes/a.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ordinary work file missing from the listing: %+v", tree.Files)
	}
	for _, asked := range reader.asked {
		if strings.HasPrefix(asked, "toolchains/environment/local/workspaces/"+id+"/work/env/pyenv/") ||
			strings.HasPrefix(asked, "toolchains/environment/local/workspaces/"+id+"/work/env/nodeenv/") {
			t.Fatalf("the runtime row reader must not descend into a runtime folder, but listed %q", asked)
		}
	}
}

// A work tree with no install anywhere — nothing at the new place and no
// stale in-work metadata — produces no runtime row at all (no false row).
func TestListWorkFilesWithoutAnyInstallProducesNoRuntimeRow(t *testing.T) {
	home := t.TempDir()
	id := "ws-bare"
	work := WorkDir(home, id)
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	b6Write(t, filepath.Join(work, "readme.md"), "plain")

	tree, err := ListWorkFiles(id, "", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatalf("ListWorkFiles: %v", err)
	}
	for _, l := range tree.LeftOut {
		if l.Reason == WorkLeftOutRuntime {
			t.Fatalf("a work tree with no install must carry no runtime row, got %+v", tree.LeftOut)
		}
	}
}

// An old in-work .omnipus (no migration: left alone and not read by the
// runtime) stays out of the export entirely and gets no row at all — not a
// runtime row, not any other; and it is never walked, so installing programs
// moving away must not turn stale app metadata into exported bytes.
func TestListWorkFilesStillLeavesStaleInWorkMetadataOut(t *testing.T) {
	home, id, _ := exportRuntimeFixture(t)
	work := WorkDir(home, id)
	stale := filepath.Join(work, ".omnipus", "env", "stale-rt")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	b6Write(t, filepath.Join(stale, "old-payload.txt"), "old bytes")

	reader := &b6Reader{home: home}
	tree, err := ListWorkFiles(id, "", reader.list)
	if err != nil {
		t.Fatalf("ListWorkFiles: %v", err)
	}
	// The stale in-work metadata gets NO row of any kind.
	for _, l := range tree.LeftOut {
		if l.Path == ".omnipus" || strings.HasPrefix(l.Path, ".omnipus/") {
			t.Fatalf("stale in-work metadata must get no row at all, got %v in %+v", l, tree.LeftOut)
		}
	}
	for _, f := range tree.Files {
		if strings.HasPrefix(f.Path, ".omnipus") {
			t.Fatalf("stale in-work metadata must never be listed as work files, got %q", f.Path)
		}
	}
	for _, asked := range reader.asked {
		if strings.HasPrefix(asked, ".omnipus/env/stale-rt/") {
			t.Fatalf("the stale runtime folder must not be walked, but listed %q", asked)
		}
	}
}
