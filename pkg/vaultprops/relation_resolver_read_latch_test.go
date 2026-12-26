// Omnipus — the resolver's memo and its read-error latch, against a real
// properties index. These tests need the properties index, so they live in a
// file the no-index builds do not compile, instead of skipping there.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// countingStore wraps a real propindex.Store and counts the resolver's
// identity lookups (the notes-only point lookup, NoteAt — the Candidates
// override stays for readers of the older tests), so the memo can be proven
// to actually memoise rather than merely returning the right answer by chance.
type countingStore struct {
	propindex.Store
	calls int
}

func (c *countingStore) Candidates(ctx context.Context, sel propindex.Selector, visit func(propindex.Candidate) (propindex.Verdict, error)) error {
	c.calls++
	return c.Store.Candidates(ctx, sel, visit)
}

func (c *countingStore) NoteAt(ctx context.Context, path string) (propindex.NoteIdentity, bool, error) {
	c.calls++
	return c.Store.NoteAt(ctx, path)
}

// TestRelationResolver_MemoisesWithinOneResolver proves the memo: resolving
// the SAME target twice through the SAME resolver instance issues exactly
// ONE store lookup, not two. A relation is commonly many-valued and a corpus
// commonly repeats one target across many source records (every deal
// pointing at one company) — resolving each occurrence independently would
// turn one company into thousands of redundant point lookups when grouping
// or joining.
func TestRelationResolver_MemoisesWithinOneResolver(t *testing.T) {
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
		RecordType: "company", RecordID: "CO-0001", SourceHash: "bbbb",
	}); err != nil {
		t.Fatalf("UpsertNote: %v", err)
	}
	counting := &countingStore{Store: store}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(ctx, notes, counting)

	link := records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}
	for i := 0; i < 5; i++ {
		id, ok := r.Resolve(link)
		// Issue #2362, Change 2: type plus number, not the bare id.
		if !ok || id != typeNumberID("company", "CO-0001") {
			t.Fatalf("call %d: Resolve = (%q, %v), want (%q, true)", i, id, ok, typeNumberID("company", "CO-0001"))
		}
	}
	if counting.calls != 1 {
		t.Errorf("Candidates was called %d times resolving the same target 5 times, want 1 — the memo is not memoising", counting.calls)
	}
}

// TestRelationResolver_StoreErrorIsReportedAsUnresolved is ADR-068 O-5
// applied to an internal failure, not only to a genuinely absent target: we
// deliberately do not distinguish the causes at the boolean seam
// records.RelationResolver exposes, but a store failure must not panic or
// hang the query — it degrades to "not resolved", same as a target that was
// never there.
func TestRelationResolver_StoreErrorIsReportedAsUnresolved(t *testing.T) {
	ctx := context.Background()
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(ctx, notes, &failingStore{})

	if id, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); ok {
		t.Fatalf("Resolve over a failing store = (%q, true), want ok=false", id)
	}
}

type failingStore struct{ propindex.Store }

func (*failingStore) Candidates(context.Context, propindex.Selector, func(propindex.Candidate) (propindex.Verdict, error)) error {
	return errors.New("simulated store failure")
}

func (*failingStore) NoteAt(context.Context, string) (propindex.NoteIdentity, bool, error) {
	return propindex.NoteIdentity{}, false, errors.New("simulated store failure")
}

// TestRelationResolver_ErrIsNilUntilAReadFails: the resolver's read-error
// latch is silent on a healthy store — a nil Err() must never mean "there
// were errors we chose not to show".
func TestRelationResolver_ErrIsNilUntilAReadFails(t *testing.T) {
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
		RecordType: "company", RecordID: "CO-0001", SourceHash: "bbbb",
	}); err != nil {
		t.Fatalf("UpsertNote: %v", err)
	}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(ctx, notes, store)

	if _, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); !ok {
		t.Fatalf("Resolve over a healthy store must succeed")
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Err() = %v after only successful reads, want nil", err)
	}
}

// TestRelationResolver_ErrKeepsTheFirstReadError: once a read has failed, the
// resolver reports THAT error — a later, different read error must not
// replace it, the same way the memo keeps the first identity it saw.
func TestRelationResolver_ErrKeepsTheFirstReadError(t *testing.T) {
	first := errors.New("first read failed")
	second := errors.New("second read failed")
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md", "Companies/Other.md"})
	r := NewRelationResolver(context.Background(), notes, &errSequenceStore{errs: []error{first, second}})

	if _, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); ok {
		t.Fatalf("Resolve over a failing store must not succeed")
	}
	if _, ok := r.Resolve(records.Wikilink{Target: "Other", Raw: "[[Other]]"}); ok {
		t.Fatalf("the second Resolve over a failing store must not succeed either")
	}
	got := r.Err()
	if !errors.Is(got, first) || errors.Is(got, second) {
		t.Fatalf("Err() = %v, want the FIRST read error (%v) and never the later one (%v) — a later error must not replace it", got, first, second)
	}
}

// TestRelationResolver_ErrNeverCarriesACancellation and its deadline twin: a
// question that was cancelled or timed out is not an index fault. If the
// resolver stored a cancellation as its read error, a cancelled question
// would be refused as index_unavailable — sending the caller to diagnose a
// healthy index for what was only a cancelled call.
func TestRelationResolver_ErrNeverCarriesACancellation(t *testing.T) {
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(context.Background(), notes, &errSequenceStore{errs: []error{context.Canceled}})

	if _, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); ok {
		t.Fatalf("a cancelled read must not resolve")
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Err() = %v after a cancelled read, want nil — a cancellation is not an index fault", err)
	}
}
