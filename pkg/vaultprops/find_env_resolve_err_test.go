// Omnipus — issue #2362: near refuses with index_unavailable when the index
// fails while links are being resolved, through the wiring the production
// linker builds (wireLinkResolver: Resolve, ResolveNear and ResolveErr from
// one resolver). The rows pin the observable contract:
//
//   - a link target the index cannot read refuses the WHOLE question —
//     index_unavailable, no rows, no shortened answer;
//   - a cancelled question keeps the message it shows today and is never
//     reported as an index fault;
//   - a caller who builds Deps without ResolveErr gets today's behaviour;
//   - a start note the index cannot read refuses index_unavailable, never
//     near_unresolved — a failing read is not a missing note;
//   - a start note that really does not exist stays near_unresolved.
//
// The index failure is injected by wrapping a real store: every read passes
// through except the notes-only point lookup for ONE chosen path, which fails
// with its error. Everything else in these rows is real — a real SQLite store,
// a real NoteIndex, the production resolver wiring.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package vaultprops

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// anchorTargetCorpus is the smallest walk that exercises a link target's
// identity read:
//
//	Anchor Note.md  --body link-->  Target Note.md
//
// Both are ordinary notes (no declared type, no id): an anchor needs only its
// path, and the link needs only a resolvable target.
func anchorTargetCorpus(t *testing.T) (propindex.Store, []string) {
	t.Helper()
	store, err := propindex.Open(context.Background(), filepath.Join(t.TempDir(), "properties.db"), propindex.Options{})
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
			Path: "Anchor Note.md", Kind: propindex.KindNote, SourceHash: "h-anchor",
			Links: []propindex.LinkRow{{Elem: 0, Target: "Target Note", Raw: "[[Target Note]]"}},
		},
		{
			Path: "Target Note.md", Kind: propindex.KindNote, SourceHash: "h-target",
		},
	}
	for _, r := range rows {
		if err := store.UpsertNote(context.Background(), r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}
	return store, []string{"Anchor Note.md", "Target Note.md"}
}

// onePathFailingStore passes every read through to the real store except the
// notes-only point lookup for ONE path, which fails with the given error.
type onePathFailingStore struct {
	propindex.Store
	failPath string
	err      error
}

func (s *onePathFailingStore) NoteAt(ctx context.Context, path string) (propindex.NoteIdentity, bool, error) {
	if path == s.failPath {
		return propindex.NoteIdentity{}, false, s.err
	}
	return s.Store.NoteAt(ctx, path)
}

// failingNoteAt is the failure the rows inject: what a broken index read
// looks like, as distinct from a cancellation (never carried, see the
// resolver rows) and from a path the index simply does not hold.
func failingNoteAt(what string) error {
	return &readFaultError{what: what}
}

type readFaultError struct{ what string }

func (e *readFaultError) Error() string { return "simulated index read failure: " + e.what }

// resolveErrStubText is the text half, standing in at the process edge: every
// corpus path is a hit, so nothing in these rows depends on the word index.
type resolveErrStubText struct {
	hits map[string]knowledgefind.TextHit
}

func (s *resolveErrStubText) Search(_ context.Context, _ string, limit int) ([]knowledgefind.TextHit, error) {
	var out []knowledgefind.TextHit
	for _, h := range s.hits {
		out = append(out, h)
		if limit >= 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *resolveErrStubText) NearestTerms(context.Context, string, int) ([]generated.VaultTermCount, error) {
	return nil, nil
}

func (s *resolveErrStubText) SourceHash(_ context.Context, path string) (string, bool, error) {
	h, ok := s.hits[path]
	if !ok {
		return "", false, nil
	}
	return h.SourceHash, true, nil
}

func (s *resolveErrStubText) Populated(context.Context) (bool, error) { return true, nil }

// wiredDeps builds the Deps the production linker builds — wireLinkResolver
// over a real NoteIndex and the given store — plus the text stub. The context
// is the CALLER's: in the real program one and the same context goes into the
// wiring and into Find (find_tool.go), so the resolver and the query share it.
func wiredDeps(t *testing.T, ctx context.Context, store propindex.Store, paths []string) knowledgefind.Deps {
	t.Helper()
	deps := knowledgefind.Deps{
		Store: store,
		Text:  &resolveErrStubText{hits: map[string]knowledgefind.TextHit{}},
		Epoch: 2362,
	}
	wireLinkResolver(ctx, &deps, knowledge.NewNoteIndex(paths), store)
	return deps
}

// refusedWithCode asserts the answer is a refusal with EXACTLY the wanted
// problem code, no rows, no shortened answer.
func refusedWithCode(t *testing.T, label string, resp generated.VaultFindResponse, err error, want generated.RecordProblemCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: Find returned SUCCESS with %d rows where a refusal with code %s was required — "+
			"a partial neighbourhood presented as complete is the worst outcome there is", label, len(resp.Rows), want)
	}
	if !resp.Refused {
		t.Fatalf("%s: an error came back but the response does not say refused:true (complete=%v)", label, resp.Complete)
	}
	if len(resp.Rows) != 0 {
		t.Fatalf("%s: a refusal returned %d rows; no partial answer is ever returned over a refused set", label, len(resp.Rows))
	}
	if len(resp.Problems) == 0 {
		t.Fatalf("%s: the refusal carries no problem at all", label)
	}
	if resp.Problems[0].Code != want {
		t.Fatalf("%s: refusal code = %s, want %s", label, resp.Problems[0].Code, want)
	}
}

// TestNear_LinkTargetIndexFailureRefusesTheWholeQuestion: the index cannot
// read ONE link target, and the whole question is refused — index_unavailable,
// no rows. Answering with the neighbourhood minus the unreadable target would
// present a silently shortened walk as complete.
func TestNear_LinkTargetIndexFailureRefusesTheWholeQuestion(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	store, paths := anchorTargetCorpus(t)
	wrapped := &onePathFailingStore{
		Store:    store,
		failPath: "Target Note.md",
		err:      failingNoteAt("link target"),
	}
	deps := wiredDeps(t, context.Background(), wrapped, paths)

	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "near over a link target the index cannot read", resp, err,
		generated.RecordProblemCodeIndexUnavailable)
}

// TestNear_CancelledQuestionKeepsItsPresentMessage: the wiring and the query
// share ONE context, the way the real program shares it (find_tool.go): the
// question is built first, the context is cancelled, then it is asked. What a
// cancelled near question answers must not CHANGE: the old code refused it
// index_unavailable ("could not stream relations") — proven on ccaab11c73's
// code with this exact one-shared-context shape — so index_unavailable is the
// present message this row pins; the separate question of whether that
// refusal is the right answer for a cancellation is already recorded as a
// side finding and is not this change's to answer.
func TestNear_CancelledQuestionKeepsItsPresentMessage(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, paths := anchorTargetCorpus(t)
	deps := wiredDeps(t, ctx, store, paths)

	// Everything is built on the shared context; now cancel, then ask.
	cancel()
	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "a cancelled near question keeps its present message", resp, err,
		generated.RecordProblemCodeIndexUnavailable)
}

// TestNear_TimedOutQuestionKeepsItsPresentMessage is the cancelled row's
// deadline twin: a question whose time limit has run out behaves the same way
// — the shared context expires after everything is built, and the answer is
// the OLD code's message, proven on ccaab11c73's code with this exact shape:
// index_unavailable, "could not stream relations ... context deadline
// exceeded". A timed-out question is not a missing note either.
func TestNear_TimedOutQuestionKeepsItsPresentMessage(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1)
	defer cancel()
	store, paths := anchorTargetCorpus(t)
	deps := wiredDeps(t, ctx, store, paths)

	// The limit has run out before anything was asked.
	<-ctx.Done()
	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "a timed-out near question keeps its present message", resp, err,
		generated.RecordProblemCodeIndexUnavailable)
}

// TestNear_WithoutResolveErrNearBehavesAsToday: a caller who builds Deps by
// hand — wiring Resolve and ResolveNear but never ResolveErr — gets exactly
// today's behaviour: the unreadable anchor is an unresolvable anchor, and the
// question is refused near_unresolved, never index_unavailable.
func TestNear_WithoutResolveErrNearBehavesAsToday(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	store, _ := anchorTargetCorpus(t)
	wrapped := &onePathFailingStore{
		Store:    store,
		failPath: "Anchor Note.md",
		err:      failingNoteAt("start note"),
	}

	ctx := context.Background()
	notes := knowledge.NewNoteIndex([]string{"Anchor Note.md", "Target Note.md"})
	rr := NewRelationResolver(ctx, notes, wrapped)
	deps := knowledgefind.Deps{
		Store:   wrapped,
		Text:    &resolveErrStubText{hits: map[string]knowledgefind.TextHit{}},
		Resolve: rr.AsFunc(),
		ResolveNear: func(near string) (string, bool) {
			wl, ok := records.ParseWikilink(near)
			if !ok {
				wl = records.Wikilink{Target: near, Raw: "[[" + near + "]]"}
			}
			id, ok := rr.ResolveIdentity(wl)
			if !ok || id.Path == "" {
				return "", false
			}
			return id.Path, true
		},
		Epoch: 2362,
	}

	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "near without ResolveErr behaves as today", resp, err,
		generated.RecordProblemCodeNearUnresolved)
}

// TestNear_StartNoteIndexFailureRefusesIndexUnavailableNotNearUnresolved: the
// index fails while the START note is being read. A failed read is not a
// missing note — the refusal is index_unavailable, and near_unresolved would
// lie about the vault.
func TestNear_StartNoteIndexFailureRefusesIndexUnavailableNotNearUnresolved(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	store, paths := anchorTargetCorpus(t)
	wrapped := &onePathFailingStore{
		Store:    store,
		failPath: "Anchor Note.md",
		err:      failingNoteAt("start note"),
	}
	deps := wiredDeps(t, context.Background(), wrapped, paths)

	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "near over a start note the index cannot read", resp, err,
		generated.RecordProblemCodeIndexUnavailable)
}

// TestNear_ReallyMissingStartNoteStaysNearUnresolved: a start note the index
// can read and does not hold — a genuinely absent note — keeps today's
// refusal. The index-fault refusal must not swallow it.
func TestNear_ReallyMissingStartNoteStaysNearUnresolved(t *testing.T) {
	if !records.PropertyIndexAvailable {
		t.Skip("no properties index on this build")
	}
	store, paths := anchorTargetCorpus(t)
	deps := wiredDeps(t, context.Background(), store, paths)

	near := "[[Does Not Exist]]"
	hops := 1
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "near a start note that really does not exist", resp, err,
		generated.RecordProblemCodeNearUnresolved)
}
