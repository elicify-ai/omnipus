// Omnipus — an index file written by the previous schema version and holding
// a wrong link becomes right after the normal sync, with the note unchanged.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// TestSync_IndexFromPreviousSchemaVersionRewritesWrongLink: an index stamped
// with the previous schema number (4) still holds a wrong link row for an
// unchanged note. Opening it must discard what the old number wrote, and the
// normal sync then derives the right link from the note's bytes as they are.
func TestSync_IndexFromPreviousSchemaVersionRewritesWrongLink(t *testing.T) {
	ctx := context.Background()
	const notePath = "notes/Table.md"
	const noteSrc = "| [[Garden Lantern\\|the lantern]] |\n"
	root := syncVault(t, map[string]string{notePath: noteSrc})
	home := syncHome(t)

	idxPath, err := knowledge.PropertiesIndexPath(home, root)
	if err != nil {
		t.Fatalf("PropertiesIndexPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(idxPath), 0o700); err != nil {
		t.Fatalf("mkdir index dir: %v", err)
	}

	// Write an index file the previous schema number produced: the note's
	// current hash, and the wrong target the old reader stored for the
	// escaped display bar.
	store, err := propindex.Open(ctx, idxPath, propindex.Options{})
	if err != nil {
		t.Fatalf("propindex.Open: %v", err)
	}
	legacy := propindex.NoteRows{
		Path:       notePath,
		Kind:       propindex.KindNote,
		SourceHash: propindex.SourceHash([]byte(noteSrc)),
		Links: []propindex.LinkRow{
			{
				Elem:    0,
				Target:  "Garden Lantern\\",
				Display: "the lantern",
				Raw:     "[[Garden Lantern\\|the lantern]]",
			},
		},
	}
	if err := store.UpsertNote(ctx, legacy); err != nil {
		t.Fatalf("UpsertNote(legacy): %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	const previousSchemaVersion = 4
	db, err := sql.Open("sqlite", idxPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := db.Exec("PRAGMA user_version = 4"); err != nil {
		t.Fatalf("stamping user_version %d: %v", previousSchemaVersion, err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the stamping connection: %v", err)
	}

	if _, err := Sync(ctx, home, root, SyncOptions{}); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	after, err := propindex.Open(ctx, idxPath, propindex.Options{})
	if err != nil {
		t.Fatalf("reopening after sync: %v", err)
	}
	defer func() {
		if cerr := after.Close(); cerr != nil {
			t.Errorf("Close: %v", cerr)
		}
	}()

	var got []propindex.LinkRow
	if err := after.Links(ctx, propindex.Selector{}, func(h propindex.LinkHit) error {
		if h.Path == notePath {
			got = append(got, h.Link)
		}
		return nil
	}); err != nil {
		t.Fatalf("Links: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("after sync the index holds %d links %+v for %q, want exactly 1", len(got), got, notePath)
	}
	want := propindex.LinkRow{
		Elem:    0,
		Target:  "Garden Lantern",
		Heading: "",
		Display: "the lantern",
		Raw:     "[[Garden Lantern\\|the lantern]]",
		Embed:   false,
	}
	if got[0] != want {
		t.Fatalf("after sync the index holds link %+v, want %+v (wrong target %q must be gone)",
			got[0], want, "Garden Lantern\\")
	}

	onDisk, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(notePath)))
	if err != nil {
		t.Fatalf("reading the note back: %v", err)
	}
	if string(onDisk) != noteSrc {
		t.Fatalf("the note changed during sync: got %q, want %q", string(onDisk), noteSrc)
	}
}
