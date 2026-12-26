// Omnipus — the end-to-end half of the cancelled-last-target row: whatever
// step notices the dead context first, a near question whose cancellation
// lands inside the very last link target's lookup must refuse, never answer
// with a neighbourhood that is silently one edge short.
//
// The walk-level half lives in pkg/records/knowledgefind
// (near_cancel_walk_test.go), at the walk's own context check. This row stays
// green today — a later step happens to notice the dead context and refuses —
// and must stay green after the walk learns to notice it itself, so the two
// halves pin the same contract from both heights.
//
// The index is real; the only injection is the moment of the cancellation:
// the shared context is cancelled from inside the notes-only point lookup of
// the link target, exactly where a caller's cancel lands when it arrives
// mid-question.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// cancelInsideTargetLookup passes every read through to the real store, and
// cancels the caller's shared context when the point lookup of ONE chosen
// path begins — the resolver's own lookup of that link target. The real
// lookup then fails on the dead context, which the resolver answers as "not
// resolved" and never carries as an index fault.
type cancelInsideTargetLookup struct {
	propindex.Store
	onPath string
	cancel context.CancelFunc
}

func (s *cancelInsideTargetLookup) NoteAt(ctx context.Context, path string) (propindex.NoteIdentity, bool, error) {
	if path == s.onPath {
		s.cancel()
	}
	return s.Store.NoteAt(ctx, path)
}

func TestNear_CancelInsideTheLastTargetLookupRefusesTheQuestion(t *testing.T) {
	store, paths := anchorTargetCorpus(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wrapped := &cancelInsideTargetLookup{
		Store:  store,
		onPath: "Target Note.md",
		cancel: cancel,
	}
	deps := wiredDeps(t, ctx, wrapped, paths)

	near := "[[Anchor Note]]"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	refusedWithCode(t, "a cancellation inside the last link target's lookup", resp, err,
		generated.RecordProblemCodeIndexUnavailable)
}
