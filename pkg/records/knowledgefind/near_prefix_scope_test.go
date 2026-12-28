// Omnipus — the walk's scan is narrowed by the caller's workspace scope
// (PathPrefix), never by the query. Three rows pin what that must mean:
//
//   the answer holds exactly the in-scope notes, even when the graph holds a
//   node beyond the scope (a link from inside to a target outside);
//   links whose SOURCE lies outside the scope are never read at all, so they
//   never consume the traversal limit — proved with the bound shrunk to
//   exactly the in-scope row count, where one counted outside row would
//   refuse;
//   a START NOTE that itself lies outside the scope is recorded here as it
//   behaves today, not decided: the row logs what comes back and asserts only
//   what holds under every reading — no row may name a path beyond the scope.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// prefixScopeCorpus builds the two-folder corpus: sub/ holds the anchor and
// one edge per source (relation, body link, header-field link), all pointing
// inside sub/ except one body link to a target in far/; far/ holds a note
// with FIVE stored rows of its own, every one of them outside the scope. It
// also returns the text-index hits whose hashes match, so the question runs
// against a wired Text index — a nil Text refuses before any walk.
func prefixScopeCorpus(t *testing.T) (propindex.Store, map[string]TextHit) {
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

	set := plantSet(t)
	hits := map[string]TextHit{}
	write := func(path, src string) {
		t.Helper()
		body := []byte(src)
		rec := records.ParseRecord(path, body)
		sc, _ := set.Get(rec.TypeName())
		hash := propindex.SourceHash(body)
		rows := propindex.BuildNoteRows(rec, sc, body, hash)
		if err := store.UpsertNote(context.Background(), rows); err != nil {
			t.Fatalf("UpsertNote(%s): %v", path, err)
		}
		hits[path] = TextHit{Path: path, SourceHash: hash, Score: 1}
	}

	write("sub/Anchor.md", `---
type: plant
id: PL-0001
species: Fern
condition: growing
bed: "[[Sub Bed]]"
related: "[[Sub Header]]"
---

body link to [[Sub Link]] and, across the scope, to [[Far Link]].
`)
	write("sub/Bed.md", "the in-scope relation target.\n")
	write("sub/Link.md", "the in-scope body target.\n")
	write("sub/Header.md", "the in-scope header target.\n")

	write("far/Chatty.md", `---
type: plant
id: PL-0002
species: Moss
condition: dormant
bed: "[[Far Bed]]"
related: "[[Far Header]]"
---

outside the scope: [[Far Link Two]], [[Far Link Three]] and [[Far Link Four]].
`)
	write("far/Far Bed.md", "outside.\n")
	write("far/Far Link.md", "outside.\n")
	write("far/Far Link Two.md", "outside.\n")
	write("far/Far Link Three.md", "outside.\n")
	write("far/Far Link Four.md", "outside.\n")
	write("far/Far Header.md", "outside.\n")
	return store, hits
}

// prefixScopeDeps wires the corpus with the scope and a resolver seam that
// answers every link target with its own path (the scope never narrows
// RESOLUTION — a link target beyond the mounted folder still resolves; it is
// the SCAN and the candidate population that stay inside).
func prefixScopeDeps(store propindex.Store, hits map[string]TextHit, prefix string) Deps {
	return Deps{
		Store:      store,
		Text:       &stubText{hits: hits},
		PathPrefix: prefix,
		Resolve: func(w records.Wikilink) (string, bool) {
			return "", false
		},
		ResolveNear: func(near string) (string, bool) {
			if strings.HasPrefix(near, "sub/") || strings.HasPrefix(near, "far/") {
				return near, true
			}
			switch near {
			case "Sub Bed":
				return "sub/Bed.md", true
			case "Sub Link":
				return "sub/Link.md", true
			case "Sub Header":
				return "sub/Header.md", true
			case "Far Link":
				return "far/Far Link.md", true
			}
			return "", false
		},
	}
}

func TestNearPrefixScope_ExactRowsAndOutsideLinksDoNotCountTowardsTheLimit(t *testing.T) {
	store, hits := prefixScopeCorpus(t)
	// The bound sits exactly at the FOUR stored rows the in-scope notes carry
	// — one relation row, two body links (one of them across the scope) and
	// one header-field link, all on sub/Anchor.md, which itself lies INSIDE
	// the scope, so all four are read and counted. The corpus holds five more
	// rows on far/ notes beyond the scope: if a single one of them were read
	// and counted, this query would refuse instead of answering.
	withHopBound(t, 4)
	d := prefixScopeDeps(store, hits, "sub/")

	near := "sub/Anchor.md"
	hops := 1
	resp := mustFind(t, d, req(withNear(near, hops)))
	got := sortedPaths(rowPaths(resp))
	want := sortedPaths([]string{"sub/Anchor.md", "sub/Bed.md", "sub/Link.md", "sub/Header.md"})
	if !stringSliceEqual(got, want) {
		t.Fatalf("near inside a mounted subfolder: got rows %v, want exactly %v — the answer must "+
			"hold exactly the in-scope notes, including no row for the link target that lies "+
			"beyond the scope", got, want)
	}

	// The start note itself lies OUTSIDE the scope. What the engine does with
	// that is recorded, not decided here: the row below only pins what holds
	// under every reading — the scope is never breached by an answer row.
	t.Run("start note outside the scope is recorded, not decided", func(t *testing.T) {
		resp, err := Find(context.Background(), d, req(withNear("far/Far Bed.md", 1)))
		if err != nil {
			t.Logf("today: a start note beyond the scope refuses: %v", err)
			return
		}
		t.Logf("today: a start note beyond the scope answers complete=%v with rows %v and problems %v",
			resp.Complete, rowPaths(resp), resp.Problems)
		for _, r := range rowPaths(resp) {
			if !strings.HasPrefix(r, "sub/") {
				t.Errorf("an answer scoped to sub/ carries a row beyond it: %s", r)
			}
		}
	})
}
