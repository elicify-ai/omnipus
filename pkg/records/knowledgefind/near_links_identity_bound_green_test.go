// Omnipus — issue #2362, design-note row 9, GREEN-today half: exactly the
// permitted number of stored edge rows — relations AND ordinary links read
// together — must still answer. The companion red file
// (near_links_identity_bound_red_test.go) holds the over-bound refusal.
//
// The bound is exercised the way near_test.go's own bound tests exercise it:
// MaxHopTraversalEdges is a package var precisely so a bound test can shrink
// it instead of writing 50,001 real rows. The store is real; the resolver is
// the test's own control (target -> identity, target -> path), because this
// file is in-package and pkg/vaultprops cannot be imported from here.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind

import (
	"context"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// boundEdgeRows writes three notes (s, m, n) with unique record ids, and
// returns the Deps wired for the bound tests: Resolve maps each link target
// to the record identity, ResolveNear maps each to the note's path — the two
// resolution seams #2362 names (edges resolve through
// Deps.ResolveNear; the seed resolves through Deps.Resolve).
//
// mLinksToN says how many LINK rows m carries towards n (the duplicate pair:
// m and n are joined by a relation row AND by that many link rows).
func boundEdgeRows(t *testing.T, mLinksToN int) Deps {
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

	notes := []propindex.NoteRows{
		{
			Path: "bound/s.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-s", SourceHash: "h-s",
			Relations: []propindex.RelationRow{{Prop: "link", Elem: 0, Target: "M", Raw: "[[M]]"}},
		},
		{
			Path: "bound/m.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-m", SourceHash: "h-m",
			Relations: []propindex.RelationRow{{Prop: "link", Elem: 0, Target: "N", Raw: "[[N]]"}},
		},
		{
			Path: "bound/n.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-n", SourceHash: "h-n",
		},
	}
	for i := 0; i < mLinksToN; i++ {
		notes[1].Links = append(notes[1].Links, propindex.LinkRow{
			Elem: i, Target: "N", Raw: "[[N]]",
		})
	}
	for _, r := range notes {
		if err := store.UpsertNote(context.Background(), r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}

	text := &stubText{hits: map[string]TextHit{
		"bound/s.md": {Path: "bound/s.md", SourceHash: "h-s", Score: 1},
		"bound/m.md": {Path: "bound/m.md", SourceHash: "h-m", Score: 1},
		"bound/n.md": {Path: "bound/n.md", SourceHash: "h-n", Score: 1},
	}}
	resolve := func(w records.Wikilink) (string, bool) {
		ids := map[string]string{"S": "bd-s", "M": "bd-m", "N": "bd-n"}
		id, ok := ids[w.Target]
		return id, ok
	}
	resolveNear := func(near string) (string, bool) {
		paths := map[string]string{
			"S": "bound/s.md", "M": "bound/m.md", "N": "bound/n.md",
			"[[S]]": "bound/s.md", "[[M]]": "bound/m.md", "[[N]]": "bound/n.md",
		}
		p, ok := paths[near]
		return p, ok
	}
	return Deps{
		Store:       store,
		Text:        text,
		Resolve:     resolve,
		ResolveNear: resolveNear,
		Epoch:       2362,
	}
}

// TestNearBound_AtBoundWithLinksAndRelationsSucceeds is the boundary's green
// side, stated with BOTH edge sources: two relation rows plus one link row
// (the m-n pair joined by a relation AND a link) is exactly the permitted
// number of stored rows at a bound of three, and must answer — never refuse
// defensively early. After the fix this is also the assertion that a pair
// joined by both edge kinds still walks as ONE neighbour (bound/m.md's link
// to N adds no second node).
func TestNearBound_AtBoundWithLinksAndRelationsSucceeds(t *testing.T) {
	f := boundEdgeRows(t, 1) // 2 relation rows + 1 link row = 3 stored rows
	withHopBound(t, 3)

	resp := mustFind(t, f, req(withNear("S", 2)))
	got := rowPaths(resp)
	want := []string{"bound/m.md", "bound/n.md", "bound/s.md"}
	if !stringSliceEqual(sortedPaths(got), want) {
		t.Fatalf("at the bound (3 stored rows, bound 3): got %v, want %v", got, want)
	}
}

// sortedPaths returns the row paths in ascending order; rowPaths' own order
// is the renderer's, and this file's wanted sets are compared as sorted sets.
func sortedPaths(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
