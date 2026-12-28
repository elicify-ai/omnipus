// Omnipus — a caller who wires Resolve and ResolveErr but no ResolveNear (a
// hand-built dependency set) must still be told when the index failed while
// the note `near` names was being looked up. The lookup can only answer "not
// resolved", so without asking ResolveErr the question is answered as a
// complete zero — a confident "nothing is connected" over a question whose
// index read failed.
//
// The production wiring always wires all three together (wireLinkResolver);
// this row exists because the dependency set allows the narrower one, and
// narrowNear's no-ResolveNear branch must refuse on a failed read exactly the
// way the anchor branch does.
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
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
)

func TestNear_ResolveOnlyWithIndexFailureRefusesNotAnswersZero(t *testing.T) {
	store, paths := anchorTargetCorpus(t)
	wrapped := &onePathFailingStore{
		Store:    store,
		failPath: "Anchor Note.md",
		err:      failingNoteAt("the note near names"),
	}

	ctx := context.Background()
	notes := knowledge.NewNoteIndex(paths)
	rr := NewRelationResolver(ctx, notes, wrapped)
	// Resolve and ResolveErr, wired; ResolveNear deliberately absent — the
	// dependency set allows this shape, and the branch that serves it must
	// not turn a failed read into a proven absence.
	deps := knowledgefind.Deps{
		Store:      wrapped,
		Text:       &resolveErrStubText{hits: map[string]knowledgefind.TextHit{}},
		Resolve:    rr.AsFunc(),
		ResolveErr: rr.Err,
		Epoch:      2362,
	}

	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "near without ResolveNear over a failed index read", resp, err,
		generated.RecordProblemCodeIndexUnavailable)
}
