// Omnipus — two records with the same number and different types, seen through GROUPING,
// and the key written out by hand once.
//
// Each row puts two ledgers beside two targets whose OLD identity key
// (declared type, a colon, the number unchanged) was the SAME STRING. With
// the quoted key the two targets resolve to two different identities, so the
// ledgers group into two groups of one member each — never one shared group.
//
//   row A: a record whose TYPE is called `path`, numbered like the ordinary
//          note beside it (the note's own fallback key would read the same);
//   row B: type `a` numbered `b:1`, beside type `a:b` numbered `1` — a
//          colon carved two different ways.
//
// The third test spells the key out character by character — a double quote,
// the type, a double quote, a colon, the number — not through the helper and
// not through strconv.Quote: one place in the suite carries the exact shape.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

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

// TestRelationKey_ChiefRows_TwoGroupsPerPair groups four ledgers over the
// two collision pairs. Under the quoted key every ledger stands in its own
// group; under the old key text each pair collapses into one group of two.
func TestRelationKey_ChiefRows_TwoGroupsPerPair(t *testing.T) {
	deps := collisionEnv(t, []collisionNote{
		ledgerWith("Ledgers/LA-1.md", "LA-1", "Ordinary.md"),
		ledgerWith("Ledgers/LA-2.md", "LA-2", "Path Record"),
		ledgerWith("Ledgers/LB-1.md", "LB-1", "A Rec"),
		ledgerWith("Ledgers/LB-2.md", "LB-2", "AB Rec"),
		ordinaryNote("Ordinary.md"),
		typedRecord("Path Record.md", "path", "Ordinary.md"),
		typedRecord("A Rec.md", "a", "b:1"),
		typedRecord("AB Rec.md", "a:b", "1"),
	})

	resp, err := groupLedgers(t, deps)
	if err != nil {
		t.Fatalf("the grouping query refused: %v", err)
	}
	if resp.Refused {
		t.Fatalf("grouping over the four ledgers answered refused:true: %v", resp.Problems)
	}
	if resp.Groups == nil || len(*resp.Groups) != 4 {
		var got []string
		if resp.Groups != nil {
			for _, g := range *resp.Groups {
				got = append(got, g.Key)
			}
		}
		t.Fatalf("the two collision rows answered %d groups (%v), want FOUR groups — one per ledger; "+
			"a merged pair means two different records still share one identity key", len(got), got)
	}
	seenKey := map[string]bool{}
	seenPath := map[string]bool{}
	for _, g := range *resp.Groups {
		if g.Count != 1 || len(g.Paths) != 1 {
			t.Fatalf("group %q holds %d members %v, want exactly one — two different targets "+
				"resolved to one identity and dragged their ledgers into one group", g.Key, g.Count, g.Paths)
		}
		if seenKey[g.Key] {
			t.Fatalf("group key %q appears twice — two different targets still share one identity", g.Key)
		}
		seenKey[g.Key] = true
		if seenPath[g.Paths[0]] {
			t.Fatalf("ledger %s sits in two groups, want one ledger per group", g.Paths[0])
		}
		seenPath[g.Paths[0]] = true
	}
}

// TestRelationKey_TheKeyWrittenOutByHand resolves one record through the real
// resolver and compares the identity with the key SPELLED OUT — a double
// quote, the type, a double quote, a colon, the number. The helper and
// strconv.Quote are deliberately not used here: this row pins the exact
// bytes, so a different join spelling cannot satisfy it by accident.
func TestRelationKey_TheKeyWrittenOutByHand(t *testing.T) {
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
		RecordType: "company", RecordID: "CO-0001", SourceHash: "cccc",
	}); err != nil {
		t.Fatalf("UpsertNote: %v", err)
	}
	r := NewRelationResolver(ctx, knowledge.NewNoteIndex([]string{"Companies/Acme Ltd.md"}), store)

	id, ok := r.Resolve(records.Wikilink{Target: "Acme Ltd", Raw: "[[Acme Ltd]]"})
	// The key, written out by hand: a double quote, company, a double quote,
	// a colon, the number.
	const want = "\"company\":CO-0001"
	if !ok {
		t.Fatalf("Resolve([[Acme Ltd]]) did not resolve, want the identity %q", want)
	}
	if id != want {
		t.Fatalf("Resolve([[Acme Ltd]]) = %q, want the key written out exactly: %q", id, want)
	}
}

// groupLedgers runs the grouping query the row asserts on, through the same
// request shape the ledger rows beside it use.
func groupLedgers(t *testing.T, deps knowledgefind.Deps) (generated.VaultFindResponse, error) {
	t.Helper()
	ledgerType := "ledger"
	return knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{
		Type:    &ledgerType,
		GroupBy: &[]generated.VaultFindGroupBy{{Property: "link"}},
	})
}
