// Omnipus — a failed index read is never remembered as "does not exist".
//
// RelationResolver.identityAt memoises two things: what a path resolved TO,
// and that a path resolved to NOTHING. Only the second store outcome —
// hit=false — may be remembered as a miss. A read that FAILED proves nothing
// about the note's existence, so the very next lookup of the same path must
// read the store again: two reads for two lookups, the second one succeeding,
// and the resolver's Err() still carrying the first read's error.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// readFaultOnceStore fails the point lookup for ONE path exactly once, then
// answers it from the real store — and counts every read of that path.
type readFaultOnceStore struct {
	propindex.Store
	mu    sync.Mutex
	path  string
	reads int
	err   error
}

func (s *readFaultOnceStore) NoteAt(ctx context.Context, path string) (propindex.NoteIdentity, bool, error) {
	if path != s.path {
		return s.Store.NoteAt(ctx, path)
	}
	s.mu.Lock()
	s.reads++
	first := s.reads == 1
	s.mu.Unlock()
	if first {
		return propindex.NoteIdentity{}, false, s.err
	}
	return s.Store.NoteAt(ctx, path)
}

func (s *readFaultOnceStore) readsOf(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if path != s.path {
		return 0
	}
	return s.reads
}

func TestRelationResolver_ReadErrorIsNotRememberedAsAMiss(t *testing.T) {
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
	company := propindex.NoteRows{
		Path: "Notes/Company.md", Kind: propindex.KindNote,
		RecordType: "company", RecordID: "CO-0001", SourceHash: "h-company",
	}
	if err := store.UpsertNote(ctx, company); err != nil {
		t.Fatalf("UpsertNote: %v", err)
	}
	paths := []string{"Notes/Company.md"}

	readErr := failingNoteAt("Notes/Company.md, first ask only")
	counting := &readFaultOnceStore{Store: store, path: "Notes/Company.md", err: readErr}
	r := NewRelationResolver(ctx, knowledge.NewNoteIndex(paths), counting)

	link := records.Wikilink{Target: "Company", Raw: "[[Company]]"}

	// First ask: the read fails, so the identity is "not resolved" and the
	// failure is kept — but nothing may be concluded about existence.
	if _, ok := r.ResolveIdentity(link); ok {
		t.Fatalf("the first lookup resolved even though the point read failed — " +
			"a failed read is not an identity")
	}
	first := r.Err()
	if first == nil {
		t.Fatalf("Err() returned nil after a failed point read — the failure must be kept, " +
			"not swallowed into a silent miss")
	}

	// Second ask, same path: the store now answers. The resolver must read
	// AGAIN (a failed read is not a miss) and hand back the real identity.
	id, ok := r.ResolveIdentity(link)
	if !ok {
		t.Fatalf("the second lookup of the same path answered not-resolved after the store healed — " +
			"the first read's error was remembered as \"does not exist\"")
	}
	if id.Path != "Notes/Company.md" || id.RecordID != "CO-0001" {
		t.Fatalf("the second lookup resolved to %+v, want the company record itself", id)
	}
	if got := counting.readsOf("Notes/Company.md"); got != 2 {
		t.Fatalf("NoteAt read the path %d times, want exactly 2 — two lookups, two reads; "+
			"a read error must never serve a later lookup from a miss cache", got)
	}
	if !errors.Is(r.Err(), first) {
		t.Fatalf("after the retried read succeeded, Err() must STILL return the first read error "+
			"(got %v) — the healed read does not un-see the failure", r.Err())
	}
}
