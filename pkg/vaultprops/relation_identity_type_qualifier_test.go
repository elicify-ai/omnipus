// Omnipus — issue #2362, Change 2: a record WITH an explicit
// record number is identified by TYPE plus number, not by the number alone.
// The ratified path fallback (relation-identity-path-fallback-2026-09-07)
// stays exactly as it is: explicit number wins over path, `path:`+path is the
// fallback, unresolved stays unresolved.
//
// RED today: Resolve returns the bare number, so two records of two different
// types that share the number 0002 resolve to the SAME identity — the fault
// behind the wrong neighbours, the wrong relation filter and the wrong
// grouping the issue reports.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package vaultprops

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// typeNumberID is this test's declared reading of #2362's "type
// plus number": the record's declared type joined to its record id by a
// colon — `"partner":0002` — with the type written through strconv.Quote so
// its end is unmistakable, the same scheme-prefix style the ratified path
// fallback already uses (`path:` + path). The join spelling is a declared
// reading: #2362 names the rule but
// not the spelling, so if the fix spells it differently, this one helper and
// the five expectations edited in relation_resolver_test.go are the only
// lines to reconcile.
func typeNumberID(recordType, id string) string {
	return strconv.Quote(recordType) + ":" + id
}

// sameNumberFixture holds two records of two DIFFERENT types that share the
// number 0002 — the issue's own invented vocabulary ("Partner 0002" and
// "Item 0002" count as the same record today).
func sameNumberFixture(t *testing.T) *RelationResolver {
	t.Helper()
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	ctx := context.Background()
	store, err := propindex.Open(ctx, filepath.Join(t.TempDir(), "properties.db"), propindex.Options{})
	if err != nil {
		t.Fatalf("propindex.Open: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("closing the store: %v", cerr)
		}
	})
	rows := []propindex.NoteRows{
		{Path: "Partner Two.md", Kind: propindex.KindNote, RecordType: "partner", RecordID: "0002", SourceHash: "aaaa"},
		{Path: "Item B.md", Kind: propindex.KindNote, RecordType: "item", RecordID: "0002", SourceHash: "bbbb"},
	}
	for _, r := range rows {
		if err := store.UpsertNote(ctx, r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}
	notes := knowledge.NewNoteIndex([]string{"Partner Two.md", "Item B.md"})
	return NewRelationResolver(ctx, notes, store)
}

// TestRelationResolver_TypeQualifiedIdentity_DistinguishesSameNumberAcrossTypes
// is Change 2's own seam: with an explicit record number the identity is type
// plus number, so two records of two types that share the number can never
// compare equal again.
func TestRelationResolver_TypeQualifiedIdentity_DistinguishesSameNumberAcrossTypes(t *testing.T) {
	r := sameNumberFixture(t)

	partner, ok := r.Resolve(records.Wikilink{Target: "Partner Two", Raw: "[[Partner Two]]"})
	if !ok {
		t.Fatalf("Resolve([[Partner Two]]) did not resolve")
	}
	if want := typeNumberID("partner", "0002"); partner != want {
		t.Errorf("Resolve([[Partner Two]]) = %q, want the type-qualified identity %q — "+
			"the bare number alone is the fault the issue reports", partner, want)
	}

	item, ok := r.Resolve(records.Wikilink{Target: "Item B", Raw: "[[Item B]]"})
	if !ok {
		t.Fatalf("Resolve([[Item B]]) did not resolve")
	}
	if want := typeNumberID("item", "0002"); item != want {
		t.Errorf("Resolve([[Item B]]) = %q, want the type-qualified identity %q", item, want)
	}

	if partner == item {
		t.Fatalf("two records of two different types sharing number 0002 resolved to ONE identity %q — "+
			"this is exactly the collision the issue reports", partner)
	}
}

// TestRelationResolver_TypeQualifiedIdentity_PrefixedRecordStillQualified:
// #2362's example — the bare value "CO-0001" — must also become
// type plus number, so the identity rule is ONE rule for prefixed and
// unprefixed types alike.
func TestRelationResolver_TypeQualifiedIdentity_PrefixedRecordStillQualified(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	ctx := context.Background()
	store, err := propindex.Open(ctx, filepath.Join(t.TempDir(), "properties.db"), propindex.Options{})
	if err != nil {
		t.Fatalf("propindex.Open: %v", err)
	}
	t.Cleanup(func() {
		if cerr := store.Close(); cerr != nil {
			t.Errorf("closing the store: %v", cerr)
		}
	})
	if err := store.UpsertNote(ctx, propindex.NoteRows{
		Path: "Companies/Acme Ltd.md", Kind: propindex.KindNote,
		RecordType: "company", RecordID: "CO-0001", SourceHash: "cccc",
	}); err != nil {
		t.Fatalf("UpsertNote: %v", err)
	}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(ctx, notes, store)

	id, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"})
	if !ok {
		t.Fatalf("Resolve([[Acme Ltd]]) did not resolve")
	}
	if want := typeNumberID("company", "CO-0001"); id != want {
		t.Errorf("Resolve([[Acme Ltd]]) = %q, want %q — #2362 changes the bare-value "+
			"expectations (for example CO-0001) to type plus number", id, want)
	}
}
