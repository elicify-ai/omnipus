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

// version4DDL is the real table layout of schema version 4, before the
// header_nested column was added to note_props.
const version4DDL = `
CREATE TABLE IF NOT EXISTS notes (
	note_id       INTEGER PRIMARY KEY,
	path          TEXT    NOT NULL,
	kind          TEXT    NOT NULL,
	record_type   TEXT    NOT NULL,
	record_id     BLOB    NOT NULL,
	source_hash   TEXT    NOT NULL,
	indexed_at    INTEGER NOT NULL,
	mtime         BLOB,
	ctime         BLOB,
	size          BLOB,
	declared_type TEXT    NOT NULL DEFAULT '',
	schema_fp     TEXT    NOT NULL DEFAULT '',
	parse_error   TEXT    NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS notes_by_path ON notes(path);
CREATE INDEX IF NOT EXISTS notes_narrowing ON notes(record_type, kind, path);

CREATE TABLE IF NOT EXISTS note_props (
	note_id INTEGER NOT NULL,
	prop    TEXT    NOT NULL,
	elem    INTEGER NOT NULL,
	state   INTEGER NOT NULL,
	vtype   TEXT    NOT NULL,
	v_text  BLOB,
	v_num   BLOB,
	v_time  BLOB,
	v_link  BLOB,
	v_raw   BLOB    NOT NULL,
	quoted  INTEGER NOT NULL,
	PRIMARY KEY (note_id, prop, elem)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS note_relations (
	note_id INTEGER NOT NULL,
	prop    TEXT    NOT NULL,
	elem    INTEGER NOT NULL,
	target  BLOB    NOT NULL,
	heading BLOB    NOT NULL,
	display BLOB    NOT NULL,
	raw     BLOB    NOT NULL,
	PRIMARY KEY (note_id, prop, elem)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS note_tasks (
	note_id INTEGER NOT NULL,
	line    INTEGER NOT NULL,
	status  TEXT    NOT NULL,
	text    BLOB    NOT NULL,
	PRIMARY KEY (note_id, line)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS note_tags (
	note_id INTEGER NOT NULL,
	elem    INTEGER NOT NULL,
	tag     BLOB    NOT NULL,
	PRIMARY KEY (note_id, elem)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS note_links (
	note_id INTEGER NOT NULL,
	elem    INTEGER NOT NULL,
	target  BLOB    NOT NULL,
	heading BLOB    NOT NULL,
	display BLOB    NOT NULL,
	raw     BLOB    NOT NULL,
	embed   INTEGER NOT NULL,
	PRIMARY KEY (note_id, elem)
) WITHOUT ROWID;
`

// TestSync_IndexFromPreviousSchemaVersionRewritesWrongLink: an index file in
// the real schema-version-4 layout (no header_nested column) still holds a
// wrong link row for an unchanged note. Opening it must discard what the old
// version wrote, and the normal sync then derives the right link from the
// note's bytes as they are.
func TestSync_IndexFromPreviousSchemaVersionRewritesWrongLink(t *testing.T) {
	ctx := context.Background()
	const notePath = "notes/Table.md"
	const noteSrc = "---\ntitle: Table\n---\n\n| [[Garden Lantern\\|the lantern]] |\n"
	root := syncVault(t, map[string]string{notePath: noteSrc})
	home := syncHome(t)

	idxPath, err := knowledge.PropertiesIndexPath(home, root)
	if err != nil {
		t.Fatalf("PropertiesIndexPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(idxPath), 0o700); err != nil {
		t.Fatalf("mkdir index dir: %v", err)
	}

	// Write an index file the previous schema version produced: the real
	// version-4 tables, the note's current hash, and the wrong target the old
	// reader stored for the escaped display bar.
	db, err := sql.Open("sqlite", idxPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := db.Exec(version4DDL); err != nil {
		t.Fatalf("creating version-4 tables: %v", err)
	}
	assertNoHeaderNestedColumn(t, db)
	if _, err := db.Exec(
		`INSERT INTO notes (note_id, path, kind, record_type, record_id, source_hash, indexed_at) VALUES (1, ?, 'note', '', ?, ?, 1)`,
		notePath, []byte{}, propindex.SourceHash([]byte(noteSrc)),
	); err != nil {
		t.Fatalf("inserting legacy note row: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO note_links (note_id, elem, target, heading, display, raw, embed) VALUES (1, 0, ?, ?, ?, ?, 0)`,
		[]byte("Garden Lantern\\"), []byte(""), []byte("the lantern"), []byte("[[Garden Lantern\\|the lantern]]"),
	); err != nil {
		t.Fatalf("inserting legacy wrong link row: %v", err)
	}

	const previousSchemaVersion = 4
	if _, err := db.Exec("PRAGMA user_version = 4"); err != nil {
		t.Fatalf("stamping user_version %d: %v", previousSchemaVersion, err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the legacy index connection: %v", err)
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

// assertNoHeaderNestedColumn proves the fixture really is the old layout:
// note_props has no header_nested column, so a rebuild that keeps the old
// table cannot pass by accident.
func assertNoHeaderNestedColumn(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(note_props)")
	if err != nil {
		t.Fatalf("reading note_props columns: %v", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			t.Errorf("closing table_info rows: %v", cerr)
		}
	}()
	columns := 0
	for rows.Next() {
		var (
			cid, notnull, pk int
			name, ctype      string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scanning note_props column: %v", err)
		}
		columns++
		if name == "header_nested" {
			t.Fatalf("version-4 fixture note_props has a header_nested column; the old layout must not have it")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading note_props columns: %v", err)
	}
	if columns == 0 {
		t.Fatalf("PRAGMA table_info(note_props) returned no columns")
	}
}
