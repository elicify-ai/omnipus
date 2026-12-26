// Omnipus — tests for the production records.RelationResolver (D5.1, FR-031).
// License: MIT
// Copyright (c) 2026 Omnipus contributors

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

// openResolverFixture builds a real properties index over a small corpus and
// a NoteIndex over the same paths, then wraps both in a RelationResolver —
// the two steps D5.1 names, wired for real rather than faked.
func openResolverFixture(t *testing.T) (*RelationResolver, propindex.Store) {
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
		{
			Path: "Deals/Big One.md", Kind: propindex.KindNote,
			RecordType: "deal", RecordID: "DE-0001", SourceHash: "aaaa",
			Relations: []propindex.RelationRow{
				{Prop: "company", Elem: 0, Target: "Acme Ltd", Raw: "[[Acme Ltd]]"},
			},
		},
		{
			Path: "Companies/Acme Ltd.md", Kind: propindex.KindNote,
			RecordType: "company", RecordID: "CO-0001", SourceHash: "bbbb",
		},
		{
			// A note that exists, but declares no record type — a real file
			// at the end of a real wikilink with nothing for R-8 to compare.
			Path: "Notes/loose.md", Kind: propindex.KindNote, SourceHash: "cccc",
		},
	}
	for _, r := range rows {
		if err := store.UpsertNote(ctx, r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}

	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		paths = append(paths, r.Path)
	}
	notes := knowledge.NewNoteIndex(paths)
	return NewRelationResolver(ctx, notes, store), store
}

// TestRelationResolver_ForwardResolution is D5.1 itself: wikilink -> file ->
// record id.
func TestRelationResolver_ForwardResolution(t *testing.T) {
	r, _ := openResolverFixture(t)

	id, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"})
	if !ok {
		t.Fatalf("Resolve([[Acme Ltd]]) did not resolve")
	}
	// Issue #2362, Change 2: a record with an
	// explicit number is identified by TYPE plus number, never the bare
	// number. This is one of the five bare-value expectations #2362
	// names for change.
	if want := typeNumberID("company", "CO-0001"); id != want {
		t.Errorf("Resolve([[Acme Ltd]]) = %q, want %q", id, want)
	}
}

// TestRelationResolver_AsFuncMatchesResolve pins that the two entry points —
// the closure compare_oracle.go's Comparator was built against, and the
// direct method — never disagree, since a caller could reasonably reach for
// either.
func TestRelationResolver_AsFuncMatchesResolve(t *testing.T) {
	r, _ := openResolverFixture(t)
	link := records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}

	wantID, wantOK := r.Resolve(link)
	fn := r.AsFunc()
	gotID, gotOK := fn(link)
	if gotID != wantID || gotOK != wantOK {
		t.Fatalf("AsFunc()(link) = (%q, %v), Resolve(link) = (%q, %v); the two seams disagreed",
			gotID, gotOK, wantID, wantOK)
	}
}

// TestRelationResolver_IdentityIsWhatCompares proves R-8: a DIFFERENT
// wikilink spelling of the SAME target resolves to the SAME record identity
// — the property a rename or an alias must never break (D5.1: "a rename is
// safe from both directions"; D7: two spellings are one record).
func TestRelationResolver_IdentityIsWhatCompares(t *testing.T) {
	r, _ := openResolverFixture(t)

	byTarget, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"})
	if !ok {
		t.Fatalf("Resolve by target did not resolve")
	}
	// [[Acme Ltd|Acme]] — an ALIAS, same target, different display text. R-8
	// is explicit that Display is never identity.
	byAlias, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Display: "Acme", Raw: "[[Acme Ltd|Acme]]"})
	if !ok {
		t.Fatalf("Resolve by aliased link did not resolve")
	}
	if byTarget != byAlias {
		t.Fatalf("an alias of the SAME target resolved to a different identity: %q vs %q — "+
			"R-8 compares by identity, never by display text", byTarget, byAlias)
	}
}

// TestRelationResolver_UnresolvedWikilinkReportsMissing is FR-033's first
// half at the resolver's own seam: nothing in the collection carries this
// name, so there is no file, let alone an identity.
func TestRelationResolver_UnresolvedWikilinkReportsMissing(t *testing.T) {
	r, _ := openResolverFixture(t)

	if id, ok := r.Resolve(records.Wikilink{Target: "Nonexistent Co", Raw: "[[Nonexistent Co]]"}); ok {
		t.Fatalf("Resolve([[Nonexistent Co]]) = (%q, true), want ok=false — nothing names this note", id)
	}
	identity, ok := r.ResolveIdentity(records.Wikilink{Target: "Nonexistent Co", Raw: "[[Nonexistent Co]]"})
	if ok {
		t.Fatalf("ResolveIdentity([[Nonexistent Co]]) = (%+v, true), want ok=false", identity)
	}
}

// TestRelationResolver_ResolvedButNotARecord is the distinction ADR-068 O-5
// draws and pkg/knowledge/integrity.go already renders: a wikilink can
// resolve to a REAL FILE that is not a record of any declared type. R-8 has
// no identity to compare (Resolve/AsFunc report unresolved, matching
// CompareRelationUnresolved), but a caller with schema context — checking
// FR-034's "resolves, but to the wrong type" — needs to see that the file
// DID resolve, which ResolveIdentity alone still reports.
// R2-A (path fallback, 2026-09-07): a wikilink to an existing note that
// carries no explicit record id resolves to a PATH identity, so a view
// grouped by that relation buckets by the target note instead of dropping
// every row as unresolved. HasIdentity() stays false — the typed-record
// signal is unchanged; only the grouping/equality key gains the fallback.
func TestRelationResolver_ResolvedButNoIdUsesPathIdentity(t *testing.T) {
	r, _ := openResolverFixture(t)
	link := records.Wikilink{Target: "loose", Raw: "[[loose]]"}

	id, ok := r.Resolve(link)
	if !ok {
		t.Fatalf("Resolve([[loose]]) = ok=false; want a path identity — Notes/loose.md exists")
	}
	if id != "path:Notes/loose.md" {
		t.Errorf("Resolve([[loose]]) = %q, want %q", id, "path:Notes/loose.md")
	}
	// ResolveIdentity's typed-record signal is unchanged.
	identity, ok := r.ResolveIdentity(link)
	if !ok {
		t.Fatalf("ResolveIdentity([[loose]]) did not resolve the FILE, but Notes/loose.md exists")
	}
	if identity.HasIdentity() {
		t.Fatalf("HasIdentity() = true for a note declaring no record type: %+v", identity)
	}
	if identity.Path != "Notes/loose.md" {
		t.Errorf("Path = %q, want Notes/loose.md", identity.Path)
	}
}

// R2-A: an explicit record id still WINS over the path fallback, and two
// links to the same idless note return the SAME identity (so they bucket
// together), while a link to a nonexistent note stays unresolved.
func TestRelationResolver_PathFallbackHybrid(t *testing.T) {
	r, _ := openResolverFixture(t)

	// Explicit id wins: Companies/Acme Ltd.md carries RecordID CO-0001. Issue
	// #2362, Change 2: the winning value is TYPE plus number, not the bare id.
	if id, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); !ok || id != typeNumberID("company", "CO-0001") {
		t.Errorf("explicit id must win: got (%q, %v), want (%q, true)", id, ok, typeNumberID("company", "CO-0001"))
	}
	// Same idless note via two link spellings → same path identity → same bucket.
	a, aok := r.Resolve(records.Wikilink{Target: "loose", Raw: "[[loose]]"})
	b, bok := r.Resolve(records.Wikilink{Target: "Notes/loose", Raw: "[[Notes/loose]]"})
	if !aok || !bok || a != b {
		t.Errorf("two links to the same idless note must share an identity: %q vs %q", a, b)
	}
	// A link to a note that does not exist stays unresolved.
	if id, ok := r.Resolve(records.Wikilink{Target: "does-not-exist", Raw: "[[does-not-exist]]"}); ok {
		t.Errorf("nonexistent target must be unresolved, got (%q, true)", id)
	}
}

// TestRelationResolver_NilIsSafe — a resolver missing either dependency
// answers "not resolved" rather than panicking (ADR-068 O-5's posture
// applied to the resolver's own missing wiring, not only to a missing
// target).
func TestRelationResolver_NilIsSafe(t *testing.T) {
	var nilResolver *RelationResolver
	if id, ok := nilResolver.Resolve(records.Wikilink{Target: "x"}); ok {
		t.Fatalf("nil *RelationResolver.Resolve = (%q, true), want ok=false", id)
	}
	if fn := nilResolver.AsFunc(); fn != nil {
		t.Fatalf("nil *RelationResolver.AsFunc() returned a non-nil func")
	}

	noStore := NewRelationResolver(context.Background(), knowledge.NewNoteIndex(nil), nil)
	if id, ok := noStore.Resolve(records.Wikilink{Target: "x"}); ok {
		t.Fatalf("Resolve with no store = (%q, true), want ok=false", id)
	}

	noNotes := NewRelationResolver(context.Background(), nil, nil)
	if id, ok := noNotes.Resolve(records.Wikilink{Target: "x"}); ok {
		t.Fatalf("Resolve with no NoteIndex = (%q, true), want ok=false", id)
	}
}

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
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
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

// TestRelationResolver_ErrIsNilUntilAReadFails: the resolver's read-error
// latch is silent on a healthy store — a nil Err() must never mean "there
// were errors we chose not to show".
func TestRelationResolver_ErrIsNilUntilAReadFails(t *testing.T) {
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
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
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
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(context.Background(), notes, &errSequenceStore{errs: []error{context.Canceled}})

	if _, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); ok {
		t.Fatalf("a cancelled read must not resolve")
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Err() = %v after a cancelled read, want nil — a cancellation is not an index fault", err)
	}
}

func TestRelationResolver_ErrNeverCarriesATimeout(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"})
	r := NewRelationResolver(context.Background(), notes, &errSequenceStore{errs: []error{context.DeadlineExceeded}})

	if _, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"}); ok {
		t.Fatalf("a timed-out read must not resolve")
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Err() = %v after a timed-out read, want nil — a timeout is not an index fault", err)
	}
}

// TestRelationResolver_ExactPathNotJustPrefix proves identityAt does not
// trust the LIKE prefix alone: a second indexed path that merely STARTS WITH
// the resolved path must never be mistaken for it. Point-lookup-by-prefix is
// an implementation choice (propindex exposes no point lookup by exact
// path); this pins the exactness the choice depends on.
func TestRelationResolver_ExactPathNotJustPrefix(t *testing.T) {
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
		{Path: "Companies/Acme.md", Kind: propindex.KindNote, RecordType: "company", RecordID: "CO-0001", SourceHash: "aaaa"},
		// Shares "Companies/Acme.md" as a literal string PREFIX. Not a real
		// vault shape (a real collection cannot nest a file under a file),
		// but the store has no field enforcing that, and the resolver's
		// correctness must not rest on the store enforcing it either.
		{Path: "Companies/Acme.md.bak", Kind: propindex.KindNote, RecordType: "company", RecordID: "CO-9999", SourceHash: "bbbb"},
	}
	for _, r := range rows {
		if err := store.UpsertNote(ctx, r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme.md", "Companies/Acme.md.bak"})
	r := NewRelationResolver(ctx, notes, store)

	id, ok := r.Resolve(records.Wikilink{Target: "Acme.md", Raw: "[[Acme.md]]"})
	if !ok {
		t.Fatalf("Resolve([[Acme.md]]) did not resolve")
	}
	// Issue #2362, Change 2: type plus number, not the bare id.
	if want := typeNumberID("company", "CO-0001"); id != want {
		t.Fatalf("Resolve([[Acme.md]]) = %q, want %q (the EXACT match) — "+
			"a same-prefixed sibling must never be substituted for it", id, want)
	}
}

// exactLookupFixture opens a store whose notes sit at the two given paths
// (company records CO-0001 and CO-0002, in that order) and returns a FRESH
// resolver for it — fresh because identityAt memoises, and each lookup row
// must exercise the store statement, not a cache entry.
func exactLookupFixture(t *testing.T, pathA, pathB string) *RelationResolver {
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

// The two exact-lookup rows — green BEFORE the
// `path = ?` change (the Go-side c.Path == path final check carries today's
// correctness over the LIKE prefix) and green AFTER it. Each lookup must find
// exactly its own note when a second indexed note differs from it only in ways
// a PATTERN would also match: letter case (SQLite's LIKE folds ASCII case,
// `path = ?` does not) and wildcard characters (`%` and `_` mean "any" to
// LIKE, nothing to `=`).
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

// TestRelationResolver_AmbiguousResolutionIsReportedNotSwallowed is code
// review A's F9: ResolveIdentity checked only rl.State != ResolveResolved
// and dropped rl.Ambiguous / rl.Candidates entirely — an ambiguous wikilink
// resolved to the FR-040 tie-break winner exactly like an unambiguous one,
// with no way for a caller to learn a second note shared the same name.
// FR-041's own words: "the link still resolves; the ambiguity is reported
// IN ADDITION, so determinism never hides it" — this pins the "reported"
// half, which was the half missing.
//
// Two records share the basename "Acme": Companies/Acme.md (CO-0001) and
// Archive/Acme.md (CO-0002) — the exact shape code review A's scenario
// names. A relation wikilink "[[Acme]]" must resolve to ONE of them
// (FR-040's determinism), but ResolveIdentity must say so was AMBIGUOUS and
// name BOTH candidates, not silently present the winner as the only note by
// that name.
func TestRelationResolver_AmbiguousResolutionIsReportedNotSwallowed(t *testing.T) {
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
		{Path: "Companies/Acme.md", Kind: propindex.KindNote, RecordType: "company", RecordID: "CO-0001", SourceHash: "aaaa"},
		{Path: "Archive/Acme.md", Kind: propindex.KindNote, RecordType: "company", RecordID: "CO-0002", SourceHash: "bbbb"},
	}
	for _, r := range rows {
		if err := store.UpsertNote(ctx, r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}
	notes := knowledge.NewNoteIndex([]string{"Companies/Acme.md", "Archive/Acme.md"})
	r := NewRelationResolver(ctx, notes, store)
	link := records.Wikilink{Target: "Acme", Raw: "[[Acme]]"}

	identity, ok := r.ResolveIdentity(link)
	if !ok {
		t.Fatalf("ResolveIdentity([[Acme]]) did not resolve at all, want the FR-040 tie-break winner")
	}
	if !identity.Ambiguous {
		t.Fatalf("ResolveIdentity([[Acme]]) resolved to %+v without reporting Ambiguous — "+
			"two notes share this name and the caller has no way to learn that", identity)
	}
	if len(identity.Candidates) != 2 {
		t.Fatalf("Candidates = %v, want both Companies/Acme.md and Archive/Acme.md", identity.Candidates)
	}
	wantPaths := map[string]bool{"Companies/Acme.md": true, "Archive/Acme.md": true}
	for _, c := range identity.Candidates {
		if !wantPaths[c] {
			t.Errorf("Candidates named %q, which is neither of the two ambiguous notes", c)
		}
		delete(wantPaths, c)
	}
	if len(wantPaths) != 0 {
		t.Errorf("Candidates is missing: %v", wantPaths)
	}
	// The winner IS one of the two candidates' identities — resolution is
	// still deterministic (FR-040); only the SILENCE about the ambiguity is
	// what this fix removes.
	winnerIsKnownCandidate := identity.Path == "Companies/Acme.md" || identity.Path == "Archive/Acme.md"
	if !winnerIsKnownCandidate {
		t.Errorf("resolved Path %q is not one of the ambiguous candidates", identity.Path)
	}
	if identity.RecordID == "" {
		t.Errorf("the tie-break winner must still resolve to a real record identity: %+v", identity)
	}

	// The narrow records.RelationResolver shape (Resolve/AsFunc) cannot carry
	// Ambiguous/Candidates in a plain (string, bool) — it must still resolve
	// deterministically to the SAME winner ResolveIdentity named, matching
	// FR-041's "the link still resolves".
	id, ok := r.Resolve(link)
	if !ok {
		t.Fatalf("Resolve([[Acme]]) did not resolve")
	}
	// Issue #2362, Change 2: Resolve returns TYPE plus number, while
	// ResolveIdentity's RecordID stays the bare id — so the tie-break winner
	// is named by qualifying it with its own type.
	if want := typeNumberID(identity.RecordType, identity.RecordID); id != want {
		t.Errorf("Resolve([[Acme]]) = %q, want the same tie-break winner ResolveIdentity named, type-qualified (%q)",
			id, want)
	}
}
