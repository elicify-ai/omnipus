// Omnipus — issue #2362, RED half: the edge limit must
// cover the ordinary-link rows and the relation rows TOGETHER, and reaching
// it must refuse with no shortened answer. Today the walk reads only the
// relation rows, so links never push a query over the bound — that is the
// fault. The counting unit is pinned: every STORED link that is read
// counts once, so the m-n pair joined by a relation AND a link contributes
// two rows, not one neighbour-counted-once.
//
// The corpus: s -relation-> m, m -relation-> n, m -link-> n (the duplicate
// pair), m -link-> q. Four stored rows. At a bound of three the fixed walk
// must refuse; today it reads two relation rows and answers instead.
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

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// boundOverRows is boundEdgeRows' corpus with a fourth note (q) and m
// carrying TWO link rows: one duplicating the m-n relation pair, one a fresh
// m-q pair. Four stored rows in total, every target resolvable.
func boundOverRows(t *testing.T) Deps {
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
			Links: []propindex.LinkRow{
				{Elem: 0, Target: "N", Raw: "[[N]]"}, // duplicate of the relation pair
				{Elem: 1, Target: "Q", Raw: "[[Q]]"},
			},
		},
		{
			Path: "bound/n.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-n", SourceHash: "h-n",
		},
		{
			Path: "bound/q.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-q", SourceHash: "h-q",
		},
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
		"bound/q.md": {Path: "bound/q.md", SourceHash: "h-q", Score: 1},
	}}
	resolve := func(w records.Wikilink) (string, bool) {
		ids := map[string]string{"S": "bd-s", "M": "bd-m", "N": "bd-n", "Q": "bd-q"}
		id, ok := ids[w.Target]
		return id, ok
	}
	resolveNear := func(near string) (string, bool) {
		paths := map[string]string{
			"S": "bound/s.md", "M": "bound/m.md", "N": "bound/n.md", "Q": "bound/q.md",
			"[[S]]": "bound/s.md", "[[M]]": "bound/m.md", "[[N]]": "bound/n.md", "[[Q]]": "bound/q.md",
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

// TestNearBound_LinksAndRelationsTogetherOverBoundRefuses: two relation rows
// plus two link rows are four stored rows against a bound of three — the
// links, not the relations, are what push this query over. The refusal must
// be the hop-traversal one, with no rows: a shortened neighbourhood presented
// as complete is the worst outcome there is.
func TestNearBound_LinksAndRelationsTogetherOverBoundRefuses(t *testing.T) {
	f := boundOverRows(t)
	withHopBound(t, 3)

	resp := mustRefuse(t, f, req(withNear("S", 2)))
	if len(resp.Problems) == 0 {
		t.Fatalf("the refusal carries no problem at all")
	}
	if resp.Problems[0].Code != generated.RecordProblemCodeHopTraversalBoundExceeded {
		t.Fatalf("code = %s, want hop_traversal_bound_exceeded — the bound this query crossed is the "+
			"edge bound reached by links and relations together", resp.Problems[0].Code)
	}
}

// refusalWordingRows is a corpus that crosses the edge bound on TODAY'S code
// (relation rows alone, so the refusal fires before any link row is read):
// four stored relation rows against a bound of three. The bound must stay
// crossed after the fix too, when link rows join the count — four stored
// rows are four either way — so the wording assertion observes the refusal
// on both sides of the change.
func refusalWordingRows(t *testing.T) Deps {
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
			Path: "bound/w.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-w", SourceHash: "h-w",
			Relations: []propindex.RelationRow{{Prop: "link", Elem: 0, Target: "M", Raw: "[[M]]"}},
		},
		{
			Path: "bound/m.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-m", SourceHash: "h-m",
			Relations: []propindex.RelationRow{
				{Prop: "link", Elem: 0, Target: "N", Raw: "[[N]]"},
				{Prop: "link", Elem: 1, Target: "Q", Raw: "[[Q]]"},
			},
		},
		{
			Path: "bound/n.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-n", SourceHash: "h-n",
			Relations: []propindex.RelationRow{{Prop: "link", Elem: 0, Target: "Q", Raw: "[[Q]]"}},
		},
		{
			Path: "bound/q.md", Kind: propindex.KindNote,
			RecordType: "bounddoc", RecordID: "bd-q", SourceHash: "h-q",
		},
	}
	for _, r := range notes {
		if err := store.UpsertNote(context.Background(), r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
	}

	text := &stubText{hits: map[string]TextHit{
		"bound/w.md": {Path: "bound/w.md", SourceHash: "h-w", Score: 1},
		"bound/m.md": {Path: "bound/m.md", SourceHash: "h-m", Score: 1},
		"bound/n.md": {Path: "bound/n.md", SourceHash: "h-n", Score: 1},
		"bound/q.md": {Path: "bound/q.md", SourceHash: "h-q", Score: 1},
	}}
	resolve := func(w records.Wikilink) (string, bool) {
		ids := map[string]string{"W": "bd-w", "M": "bd-m", "N": "bd-n", "Q": "bd-q"}
		id, ok := ids[w.Target]
		return id, ok
	}
	resolveNear := func(near string) (string, bool) {
		paths := map[string]string{
			"W": "bound/w.md", "M": "bound/m.md", "N": "bound/n.md", "Q": "bound/q.md",
			"[[W]]": "bound/w.md", "[[M]]": "bound/m.md", "[[N]]": "bound/n.md", "[[Q]]": "bound/q.md",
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

// TestNearBound_RefusalMessageNamesLinks: the bound counts the stored LINK
// rows (body links, links in undeclared header fields) beside the relation
// rows, so the refusal a link-heavy vault actually hits must say "links" —
// a reader told only about relations cannot tell why their corpus trips the
// bound, and cannot estimate the bound from what they know. One assertion on
// the word itself; the sentence around it is the contract text's job, not
// this test's.
func TestNearBound_RefusalMessageNamesLinks(t *testing.T) {
	f := refusalWordingRows(t)
	withHopBound(t, 3)

	resp := mustRefuse(t, f, req(withNear("W", 1)))
	if len(resp.Problems) == 0 {
		t.Fatalf("the refusal carries no problem at all")
	}
	if resp.Problems[0].Code != generated.RecordProblemCodeHopTraversalBoundExceeded {
		t.Fatalf("code = %s, want hop_traversal_bound_exceeded", resp.Problems[0].Code)
	}
	if !strings.Contains(resp.Problems[0].Reason, "links") {
		t.Fatalf("the hop-bound refusal says %q — the bound counts links as well as relations, "+
			"and the message must say links", resp.Problems[0].Reason)
	}
}
