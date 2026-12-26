// Omnipus — what a near question answers when the properties index fails or
// the question's own context dies: the index fault is refused by name, a
// genuinely absent start note keeps near_unresolved, and a cancelled or
// timed-out question keeps its present message. These tests need the
// properties index, so they live in a file the no-index builds do not
// compile, instead of skipping there.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
)

// TestNear_LinkTargetIndexFailureRefusesTheWholeQuestion: the index cannot
// read ONE link target, and the whole question is refused — index_unavailable,
// no rows. Answering with the neighbourhood minus the unreadable target would
// present a silently shortened walk as complete.
func TestNear_LinkTargetIndexFailureRefusesTheWholeQuestion(t *testing.T) {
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
	store, paths := anchorTargetCorpus(t)
	deps := wiredDeps(t, context.Background(), store, paths)

	near := "[[Does Not Exist]]"
	hops := 1
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "near a start note that really does not exist", resp, err,
		generated.RecordProblemCodeNearUnresolved)
}
