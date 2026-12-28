// Omnipus — the traversal bound counts every stored edge row, and one header
// VALUE can hold two of them.
//
// The anchor below carries FOUR stored rows towards FOUR different notes:
// one relation row, one body link, and two wikilinks inside ONE header
// value. At a bound of exactly four the walk answers all four neighbours; at
// three it refuses with hop_traversal_bound_exceeded. Dropping the header
// value's SECOND link would turn the four-row corpus into a three-row one —
// the "at the limit" query would go quiet about a neighbour — and the
// one-above query would stop refusing.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// headerPairLimitCorpus stores the anchor with all three edge sources —
// one relation row appended by hand (the declared-relation shape), the body
// link and the two links of the one header value straight from the parsed
// note — plus the four plain target notes. The resolver is the test's own
// control, the way the bound tests build it: this package cannot import
// pkg/vaultprops.
func headerPairLimitCorpus(t *testing.T) Deps {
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

	anchorBody := []byte("---\nrelated: \"see [[Header One]] and [[Header Two]]\"\n---\n\nwalks to [[Body Target]] as well.\n")
	anchor := records.ParseRecord("pair/anchor.md", anchorBody)
	rows := propindex.BuildNoteRows(anchor, nil, anchorBody, propindex.SourceHash(anchorBody))
	rows.Relations = append(rows.Relations, propindex.RelationRow{
		Prop: "link", Elem: 0, Target: "Relation Target", Raw: "[[Relation Target]]",
	})
	if err := store.UpsertNote(context.Background(), rows); err != nil {
		t.Fatalf("UpsertNote(anchor): %v", err)
	}

	paths := map[string]string{
		"Relation Target": "pair/relation-target.md",
		"Body Target":     "pair/body-target.md",
		"Header One":      "pair/header-one.md",
		"Header Two":      "pair/header-two.md",
		"pair/anchor.md":  "pair/anchor.md",
	}
	for target, path := range paths {
		if path == "pair/anchor.md" {
			continue
		}
		body := []byte("the " + target + ", plain body, linking nowhere.\n")
		rec := records.ParseRecord(path, body)
		targetRows := propindex.BuildNoteRows(rec, nil, body, propindex.SourceHash(body))
		if err := store.UpsertNote(context.Background(), targetRows); err != nil {
			t.Fatalf("UpsertNote(%s): %v", path, err)
		}
	}

	resolve := func(w records.Wikilink) (string, bool) {
		ids := map[string]string{
			"Relation Target": "pr-relation", "Body Target": "pr-body",
			"Header One": "pr-header-one", "Header Two": "pr-header-two",
		}
		id, ok := ids[w.Target]
		return id, ok
	}
	resolveNear := func(near string) (string, bool) {
		p, ok := paths[near]
		return p, ok
	}
	return Deps{
		Store:       store,
		Text:        &stubText{hits: map[string]TextHit{}},
		Resolve:     resolve,
		ResolveNear: resolveNear,
		Epoch:       2362,
	}
}

func TestNearHeaderPairLimit_AtTheBoundWithAllThreeSourcesAnswers(t *testing.T) {
	d := headerPairLimitCorpus(t)
	withHopBound(t, 4) // 1 relation + 1 body link + 2 header links = exactly 4 stored rows

	resp := mustFind(t, d, req(withNear("pair/anchor.md", 1)))
	got := sortedPaths(rowPaths(resp))
	want := sortedPaths([]string{
		"pair/anchor.md", "pair/relation-target.md", "pair/body-target.md",
		"pair/header-one.md", "pair/header-two.md",
	})
	if !stringSliceEqual(got, want) {
		t.Fatalf("at the bound with all three sources (4 stored rows, bound 4): got %v, want %v — "+
			"both links of the one header value count, and the bound reached exactly must still answer",
			got, want)
	}
}

func TestNearHeaderPairLimit_OneAboveTheBoundRefuses(t *testing.T) {
	d := headerPairLimitCorpus(t)
	withHopBound(t, 3) // one row fewer than the corpus carries

	resp := mustRefuse(t, d, req(withNear("pair/anchor.md", 1)))
	if len(resp.Problems) == 0 {
		t.Fatalf("the refusal carries no problem at all")
	}
	if resp.Problems[0].Code != generated.RecordProblemCodeHopTraversalBoundExceeded {
		t.Fatalf("code = %s, want hop_traversal_bound_exceeded — header-field links count towards the "+
			"edge bound like relations and body links", resp.Problems[0].Code)
	}
}
