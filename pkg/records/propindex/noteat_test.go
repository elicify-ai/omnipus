// Omnipus — issue #2362: the notes-only exact-path lookup. Four rows pin the
// lookup's contract, all derived from #2362's accepted lookup shape — one note
// by exact path, at most one row, only from the notes table, four fields,
// found / not found / case / wildcard-literal, and a failed read that comes
// back as an ERROR, never as "not found".
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package propindex

import (
	"context"
	"testing"
)

// TestNoteAt_FoundReturnsTheWholeRow: a path the index holds comes back with
// all four fields, found=true, err=nil.
func TestNoteAt_FoundReturnsTheWholeRow(t *testing.T) {
	store, _ := openIndex(t, Options{})
	mustUpsert(t, store, note(t, "vault/Bed.md", plantSchema(t), "---\ntype: plant\nid: PL-0001\nname: Bed\n---\n"))

	got, found, err := store.NoteAt(context.Background(), "vault/Bed.md")
	if err != nil {
		t.Fatalf("NoteAt(vault/Bed.md) errored: %v", err)
	}
	if !found {
		t.Fatalf("NoteAt(vault/Bed.md) found=false, want the one row the index holds")
	}
	if got.Path != "vault/Bed.md" || got.RecordType != "plant" || got.RecordID != "PL-0001" || got.Kind != KindNote {
		t.Fatalf("NoteAt returned %+v, want {Path: vault/Bed.md, RecordType: plant, RecordID: PL-0001, Kind: %s} — "+
			"the four fields of the notes row, nothing else", got, KindNote)
	}

	// The same lookup over an attachment row: the near-side attachment check
	// resolves targets through this lookup, so an attachment must come back by
	// its path with the attachment kind.
	rows := NoteRows{Path: "vault/logo.png", Kind: KindAttachment, SourceHash: "att-hash"}
	mustUpsert(t, store, rows)
	got, found, err = store.NoteAt(context.Background(), "vault/logo.png")
	if err != nil {
		t.Fatalf("NoteAt(vault/logo.png) errored: %v", err)
	}
	if !found || got.Kind != KindAttachment || got.Path != "vault/logo.png" {
		t.Fatalf("NoteAt(vault/logo.png) = (%+v, %v), want the attachment row with kind %s", got, found, KindAttachment)
	}
}

// TestNoteAt_NotFoundIsFoundFalseErrNil: a path the index does not hold is a
// plain miss — found=false AND err=nil, so a caller can never mistake a miss
// for a failed read.
func TestNoteAt_NotFoundIsFoundFalseErrNil(t *testing.T) {
	store, _ := openIndex(t, Options{})
	mustUpsert(t, store, note(t, "vault/Bed.md", plantSchema(t), "---\ntype: plant\nid: PL-0001\nname: Bed\n---\n"))

	got, found, err := store.NoteAt(context.Background(), "vault/Chair.md")
	if err != nil {
		t.Fatalf("a plain miss must not be an error: %v", err)
	}
	if found {
		t.Fatalf("NoteAt(vault/Chair.md) found=true with %+v, want found=false", got)
	}
	if got != (NoteIdentity{}) {
		t.Fatalf("a miss must return the zero identity, got %+v", got)
	}
}

// TestNoteAt_CaseDifferenceFindsItsOwnRow: `path = ?` compares exactly, so
// two notes whose paths differ only in case each come back as themselves —
// SQLite's LIKE would fold these together; the point lookup must not.
func TestNoteAt_CaseDifferenceFindsItsOwnRow(t *testing.T) {
	store, _ := openIndex(t, Options{})
	mustUpsert(t, store,
		note(t, "vault/Bed.md", plantSchema(t), "---\ntype: plant\nid: PL-0001\nname: Upper\n---\n"),
		note(t, "vault/bed.md", plantSchema(t), "---\ntype: plant\nid: PL-0002\nname: Lower\n---\n"),
	)

	got, found, err := store.NoteAt(context.Background(), "vault/Bed.md")
	if err != nil || !found {
		t.Fatalf("NoteAt(vault/Bed.md) = (%+v, %v, %v), want its own row", got, found, err)
	}
	if got.RecordID != "PL-0001" {
		t.Fatalf("NoteAt(vault/Bed.md) returned id %q, want PL-0001 — the uppercase row only", got.RecordID)
	}

	got, found, err = store.NoteAt(context.Background(), "vault/bed.md")
	if err != nil || !found {
		t.Fatalf("NoteAt(vault/bed.md) = (%+v, %v, %v), want its own row", got, found, err)
	}
	if got.RecordID != "PL-0002" {
		t.Fatalf("NoteAt(vault/bed.md) returned id %q, want PL-0002 — the lowercase row only", got.RecordID)
	}
}

// TestNoteAt_WildcardsAreLiteralCharacters: `%` and `_` in a path are plain
// characters under `path = ?` — a path containing them finds ITSELF, never
// the pattern-similar sibling next to it.
func TestNoteAt_WildcardsAreLiteralCharacters(t *testing.T) {
	store, _ := openIndex(t, Options{})
	mustUpsert(t, store,
		note(t, "vault/a_b%c%.md", plantSchema(t), "---\ntype: plant\nid: PL-0001\nname: Punctuated\n---\n"),
		note(t, "vault/aXbYcZ.md", plantSchema(t), "---\ntype: plant\nid: PL-0002\nname: Similar\n---\n"),
	)

	got, found, err := store.NoteAt(context.Background(), "vault/a_b%c%.md")
	if err != nil || !found {
		t.Fatalf("NoteAt(vault/a_b<pct><pct>.md) = (%+v, %v, %v), want its own row", got, found, err)
	}
	if got.RecordID != "PL-0001" {
		t.Fatalf("a path holding %% and _ must find itself (PL-0001), got %q — a LIKE would have matched the sibling", got.RecordID)
	}

	got, found, err = store.NoteAt(context.Background(), "vault/aXbYcZ.md")
	if err != nil || !found {
		t.Fatalf("NoteAt(vault/aXbYcZ.md) = (%+v, %v, %v), want its own row", got, found, err)
	}
	if got.RecordID != "PL-0002" {
		t.Fatalf("the pattern-similar sibling must be reachable by its own exact path (PL-0002), got %q", got.RecordID)
	}
}

// TestNoteAt_FailedReadIsAnErrorNotAMiss: a read that FAILS must come back as
// err != nil with found=false — visibly different from a path the index does
// not hold, where err is nil. A closed store is the deterministic way to make
// the read fail for real.
func TestNoteAt_FailedReadIsAnErrorNotAMiss(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(context.Background(), dir+"/properties.db", Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	mustUpsert(t, store, note(t, "vault/Bed.md", plantSchema(t), "---\ntype: plant\nid: PL-0001\nname: Bed\n---\n"))
	if cerr := store.Close(); cerr != nil {
		t.Fatalf("Close: %v", cerr)
	}

	got, found, err := store.NoteAt(context.Background(), "vault/Bed.md")
	if err == nil {
		t.Fatalf("a failed read must return an error; got (found=%v, err=nil) with %+v — "+
			"an error that looks like 'not found' is invisible to every caller", found, got)
	}
	if found {
		t.Fatalf("a failed read must not report found=true, got %+v", got)
	}
}
