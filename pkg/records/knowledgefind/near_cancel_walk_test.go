// Omnipus — the walk itself must refuse a cancelled question. A cancelled
// lookup is never carried as an index fault (the resolver may only answer
// "not resolved" for it), so the one place a cancelled question can still be
// caught is the walk's own look at its context. Without it, a cancellation
// that lands inside the very last target's lookup produces a graph that is
// silently one edge short and reports itself complete.
//
// The end-to-end half (the whole question refuses, whatever step notices
// first) lives beside the production wiring: near_cancel_last_target_test.go
// in pkg/vaultprops.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

func nearWalkCorpus(t *testing.T) propindex.Store {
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

	// One anchor note carrying one row per stream, each pointing at its own
	// target, so the walk reads all three streams and the cancelled lookup is
	// the LAST row of the LAST stream — the point where nothing later would
	// notice it. The relation row and the two plain targets are stored the way
	// the bound rows store them; the body link and the header-field link come
	// out of the same parser the sync pipeline feeds.
	anchorSrc := "---\nrelated: \"[[Last Target]]\"\n---\n\nwalks to [[Mid Target]].\n"
	anchorBody := []byte(anchorSrc)
	anchor := records.ParseRecord("walk/anchor.md", anchorBody)
	rows := propindex.BuildNoteRows(anchor, nil, anchorBody, propindex.SourceHash(anchorBody))
	rows.Relations = append(rows.Relations, propindex.RelationRow{
		Prop: "link", Elem: 0, Target: "First Target", Raw: "[[First Target]]",
	})
	notes := make([]propindex.NoteRows, 0, 4)
	notes = append(notes, rows)
	for _, p := range []string{"walk/first.md", "walk/mid.md", "walk/last.md"} {
		notes = append(notes, propindex.NoteRows{Path: p, Kind: propindex.KindNote, SourceHash: "h-" + p})
	}
	for _, r := range notes {
		if err := store.UpsertNote(context.Background(), r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}
	return store
}

// TestNearWalk_CancelledDuringTheLastTargetLookupRefusesTheWalk: the
// cancellation lands inside the lookup of the very last link target. The
// resolver's only possible answer to a cancelled read is "not resolved", the
// streams themselves all end cleanly, and no index fault is ever recorded —
// so the walk must look at its own context before it calls the graph
// complete. Without that look the walk would return success with the last
// edge silently missing — that is exactly the fault this test exists to keep
// out.
func TestNearWalk_CancelledDuringTheLastTargetLookupRefusesTheWalk(t *testing.T) {
	store := nearWalkCorpus(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := Deps{
		Store:      store,
		PathPrefix: "",
		// The stub has the production resolver's documented cancelled shape:
		// a cancelled lookup answers "not resolved" and is not remembered as
		// an index fault. The cancellation lands inside the LAST target's
		// lookup, not before the walk and not inside a row read.
		ResolveNear: func(near string) (string, bool) {
			switch near {
			case "First Target":
				return "walk/first.md", true
			case "Mid Target":
				return "walk/mid.md", true
			default: // "Last Target"
				cancel()
				return "", false
			}
		},
	}

	edges := 0
	err := streamNoteEdges(ctx, d, func(from, to string) { edges++ })
	if err == nil {
		t.Fatalf("the walk reported success over a cancelled question with %d edges added; "+
			"the last target's lookup was cancelled and its edge was dropped — a walk that "+
			"cannot see its own cancellation presents a shortened graph as complete", edges)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the walk refused with %v, want an error wrapping context.Canceled", err)
	}
}
