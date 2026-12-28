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

// errSequenceStore fails the identity lookup with a different error per call,
// so a test can prove WHICH error the resolver kept. Everything else passes
// through to the embedded store (never dereferenced here: only NoteAt is
// called on this fake).
type errSequenceStore struct {
	propindex.Store
	errs  []error
	calls int
}

func (s *errSequenceStore) NoteAt(context.Context, string) (propindex.NoteIdentity, bool, error) {
	i := s.calls
	if i >= len(s.errs) {
		i = len(s.errs) - 1
	}
	s.calls++
	return propindex.NoteIdentity{}, false, s.errs[i]
}

func TestRelationResolver_ErrNeverCarriesATimeout(t *testing.T) {
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(context.Background(), notes, &errSequenceStore{errs: []error{context.DeadlineExceeded}})

	if _, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); ok {
		t.Fatalf("a timed-out read must not resolve")
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Err() = %v after a timed-out read, want nil — a timeout is not an index fault", err)
	}
}

// exactLookupFixture opens a store whose notes sit at the two given paths
// (company records CO-0001 and CO-0002, in that order) and returns a FRESH
// resolver for it — fresh because identityAt memoises, and each lookup row
// must exercise the store statement, not a cache entry.
func exactLookupFixture(t *testing.T, pathA, pathB string) *RelationResolver {
	t.Helper()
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
		{Path: pathA, Kind: propindex.KindNote, RecordType: "company", RecordID: "CO-0001", SourceHash: "aaaa"},
		{Path: pathB, Kind: propindex.KindNote, RecordType: "company", RecordID: "CO-0002", SourceHash: "bbbb"},
	}
	for _, r := range rows {
		if err := store.UpsertNote(ctx, r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}
	notes := knowledge.NewNoteIndex([]string{pathA, pathB})
	return NewRelationResolver(ctx, notes, store)
}

// The two exact-lookup rows: each lookup must find exactly its own note when
// a second indexed note differs from it only in ways a PATTERN would also
// match: letter case (SQLite's LIKE folds ASCII case, `path = ?` does not)
// and wildcard characters (`%` and `_` mean "any" to LIKE, nothing to `=`).
// The lookup uses `path = ?`, and identityAt also compares the returned
// note's path with the asked one.
//
// identityAt is called directly because these rows are about THE LOOKUP seam
// (the statement the SQL gate guards), not about the NoteIndex's name-matching
// rules that sit in front of it on the public Resolve path.
func TestRelationResolver_ExactLookupCaseDifferenceFindsItsOwnNote(t *testing.T) {
	// Two notes whose paths differ only in upper and lower case.
	r := exactLookupFixture(t, "vault/Bed.md", "vault/bed.md")

	id, ok := r.identityAt("vault/Bed.md")
	if !ok || id.Path != "vault/Bed.md" || id.RecordType != "company" || id.RecordID != "CO-0001" {
		t.Fatalf("identityAt(vault/Bed.md) = (%+v, %v), want its OWN note CO-0001 — "+
			"the case-differing sibling vault/bed.md must never be substituted", id, ok)
	}
	id, ok = r.identityAt("vault/bed.md")
	if !ok || id.Path != "vault/bed.md" || id.RecordType != "company" || id.RecordID != "CO-0002" {
		t.Fatalf("identityAt(vault/bed.md) = (%+v, %v), want its OWN note CO-0002 — "+
			"the case-differing sibling vault/Bed.md must never be substituted", id, ok)
	}
}

func TestRelationResolver_ExactLookupWildcardsFindTheirOwnNote(t *testing.T) {
	// A path containing `%` and `_`, next to a similar path that a LIKE
	// pattern with an unescaped `_` would also match.
	r := exactLookupFixture(t, "vault/a_b%c%.md", "vault/aXbYcZ.md")

	id, ok := r.identityAt("vault/a_b%c%.md")
	if !ok || id.Path != "vault/a_b%c%.md" || id.RecordType != "company" || id.RecordID != "CO-0001" {
		t.Fatalf("identityAt(vault/a_b%%c%%.md) = (%+v, %v), want its OWN note CO-0001 — "+
			"the pattern-similar vault/aXbYcZ.md must never be substituted", id, ok)
	}
	id, ok = r.identityAt("vault/aXbYcZ.md")
	if !ok || id.Path != "vault/aXbYcZ.md" || id.RecordType != "company" || id.RecordID != "CO-0002" {
		t.Fatalf("identityAt(vault/aXbYcZ.md) = (%+v, %v), want its OWN note CO-0002 — "+
			"the pattern-similar vault/a_b%%c%%.md must never be substituted", id, ok)
	}
}
