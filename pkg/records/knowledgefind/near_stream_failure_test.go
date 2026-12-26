// Omnipus — a stream that stops BEFORE its end must refuse the whole near
// question, even after it has already delivered valid edges. A stream error
// that arrives late in the walk is exactly the shape that could otherwise be
// mistaken for "the stream simply had fewer rows": a shortened neighbourhood
// presented as complete is the failure this surface exists to make
// impossible.
//
// Three rows here, one per stream (Relations, Links, HeaderLinks), each
// delivering one valid edge and then failing; and one row where the
// cancellation arrives DURING the walk, mid-stream, not before the question
// starts. The corpus is a real store; only the stop is injected, by wrapping
// the store the way the cancelled-stream tests do.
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

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// streamFaultCorpus opens a real store whose anchor carries TWO rows per
// stream — two relation rows, two body links, two links in one header field —
// all pointing at targets that exist, so every stream delivers a valid edge
// before it is asked to fail.
// streamFaultCorpus stores the anchor (two relation rows, two body links,
// two links inside one header value) and its two target notes, and returns
// the store together with the text-index hits whose hashes match, so the
// walk runs against a wired Text index — a nil Text refuses before the walk
// and would mask the very fault this file plants.
func streamFaultCorpus(t *testing.T) (propindex.Store, map[string]TextHit) {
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

	anchorSrc := "---\nrelated: \"see [[Harbour Target]] and [[Quay Target]]\"\n---\n\nwalks to [[Harbour Target]] and [[Quay Target]].\n"
	anchorBody := []byte(anchorSrc)
	anchorHash := propindex.SourceHash(anchorBody)
	anchor := records.ParseRecord("fault/anchor.md", anchorBody)
	rows := propindex.BuildNoteRows(anchor, nil, anchorBody, anchorHash)
	rows.Relations = append(rows.Relations,
		propindex.RelationRow{Prop: "link", Elem: 0, Target: "Harbour Target", Raw: "[[Harbour Target]]"},
		propindex.RelationRow{Prop: "link", Elem: 1, Target: "Quay Target", Raw: "[[Quay Target]]"},
	)
	notes := make([]propindex.NoteRows, 0, 3)
	notes = append(notes, rows)
	for _, p := range []string{"fault/harbour.md", "fault/quay.md"} {
		notes = append(notes, propindex.NoteRows{Path: p, Kind: propindex.KindNote, SourceHash: "h-" + p})
	}
	hits := map[string]TextHit{
		"fault/anchor.md": {Path: "fault/anchor.md", SourceHash: anchorHash, Score: 1},
	}
	for _, r := range notes {
		if err := store.UpsertNote(context.Background(), r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
		if r.Path != "fault/anchor.md" {
			hits[r.Path] = TextHit{Path: r.Path, SourceHash: r.SourceHash, Score: 1}
		}
	}
	return store, hits
}

// streamFailingAfter passes every stream through until its own stream has
// visited `after` rows, then fails that stream with a read error — the first
// row has already been delivered as a valid edge when the fault lands.
type streamFailingAfter struct {
	propindex.Store
	stream string
	after  int
	err    error
}

func (s *streamFailingAfter) fail(stream string) bool { return s.stream == stream }

func (s *streamFailingAfter) Relations(ctx context.Context, sel propindex.Selector, visit func(propindex.RelationHit) error) error {
	if !s.fail("Relations") {
		return s.Store.Relations(ctx, sel, visit)
	}
	seen := 0
	return s.Store.Relations(ctx, sel, func(h propindex.RelationHit) error {
		seen++
		if seen > s.after {
			return s.err
		}
		return visit(h)
	})
}

func (s *streamFailingAfter) Links(ctx context.Context, sel propindex.Selector, visit func(propindex.LinkHit) error) error {
	if !s.fail("Links") {
		return s.Store.Links(ctx, sel, visit)
	}
	seen := 0
	return s.Store.Links(ctx, sel, func(h propindex.LinkHit) error {
		seen++
		if seen > s.after {
			return s.err
		}
		return visit(h)
	})
}

func (s *streamFailingAfter) HeaderLinks(ctx context.Context, sel propindex.Selector, visit func(propindex.LinkHit) error) error {
	if !s.fail("HeaderLinks") {
		return s.Store.HeaderLinks(ctx, sel, visit)
	}
	seen := 0
	return s.Store.HeaderLinks(ctx, sel, func(h propindex.LinkHit) error {
		seen++
		if seen > s.after {
			return s.err
		}
		return visit(h)
	})
}

// TestNear_StreamFailingAfterValidEdgesRefuses: for each of the three streams,
// one valid edge delivered and then a read error must refuse the whole
// question — index_unavailable, refused, not complete, no rows. Answering
// with the edges gathered so far would be the shortened neighbourhood the
// refusal exists to prevent.
func TestNear_StreamFailingAfterValidEdgesRefuses(t *testing.T) {
	for _, stream := range []string{"Relations", "Links", "HeaderLinks"} {
		t.Run(stream, func(t *testing.T) {
			store, hits := streamFaultCorpus(t)
			sentinel := errors.New("propindex: simulated stream stop after a delivered edge: " + stream)
			d := Deps{
				Store: &streamFailingAfter{
					Store:  store,
					stream: stream,
					after:  1,
					err:    sentinel,
				},
				Text:       &stubText{hits: hits},
				PathPrefix: "",
				// The walk's guard requires Resolve to be wired (both or
				// neither, as production wires them); these questions compare
				// no relations, so a resolver that answers "no identity"
				// keeps the guard honest without touching the fault planted
				// below.
				Resolve: func(w records.Wikilink) (string, bool) {
					return "", false
				},
				ResolveNear: func(near string) (string, bool) {
					switch near {
					case "fault/anchor.md":
						return "fault/anchor.md", true
					case "Harbour Target":
						return "fault/harbour.md", true
					case "Quay Target":
						return "fault/quay.md", true
					}
					return "", false
				},
			}

			near := "fault/anchor.md"
			hops := 1
			resp, err := Find(context.Background(), d, generated.VaultFindRequest{Near: &near, Hops: &hops})
			if err == nil {
				t.Fatalf("%s stopped after a delivered edge and the question still answered "+
					"with %d rows (complete=%v): a stream that stops before its end must refuse, "+
					"never answer with the edges gathered so far", stream, len(resp.Rows), resp.Complete)
			}
			if !resp.Refused {
				t.Errorf("%s: the error came back but the response says refused:false (complete=%v)", stream, resp.Complete)
			}
			if resp.Complete {
				t.Errorf("%s: the refusal reports complete:true", stream)
			}
			if len(resp.Rows) != 0 {
				t.Errorf("%s: the refusal carried %d rows; no partial answer is ever returned", stream, len(resp.Rows))
			}
			if len(resp.Problems) == 0 || resp.Problems[0].Code != generated.RecordProblemCodeIndexUnavailable {
				t.Errorf("%s: refusal problems = %+v, want one index_unavailable", stream, resp.Problems)
			}
			if !errors.Is(err, sentinel) {
				t.Errorf("%s: the refusal error %v does not wrap the stream's own stop (%v)", stream, err, sentinel)
			}
		})
	}
}

// cancelMidWalkStore passes every stream through unchanged; the LINK stream's
// first visit cancels the question's own context and lets the row finish, so
// the cancellation lands DURING the walk — after the relation stream has run —
// not before the question starts.
type cancelMidWalkStore struct {
	propindex.Store
	cancel context.CancelFunc
}

func (s *cancelMidWalkStore) Links(ctx context.Context, sel propindex.Selector, visit func(propindex.LinkHit) error) error {
	return s.Store.Links(ctx, sel, func(h propindex.LinkHit) error {
		s.cancel()
		return visit(h)
	})
}

// TestNear_CancelledMidWalkRefuses: a question whose context dies while the
// walk is between streams must refuse with index_unavailable and no rows —
// the same contract as a cancellation before the question, reached through a
// different moment.
func TestNear_CancelledMidWalkRefuses(t *testing.T) {
	store, hits := streamFaultCorpus(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := Deps{
		Store:      &cancelMidWalkStore{Store: store, cancel: cancel},
		Text:       &stubText{hits: hits},
		PathPrefix: "",
		Resolve: func(w records.Wikilink) (string, bool) {
			return "", false
		},
		ResolveNear: func(near string) (string, bool) {
			switch near {
			case "fault/anchor.md":
				return "fault/anchor.md", true
			case "Harbour Target":
				return "fault/harbour.md", true
			case "Quay Target":
				return "fault/quay.md", true
			}
			return "", false
		},
	}

	near := "fault/anchor.md"
	hops := 1
	resp, err := Find(ctx, d, generated.VaultFindRequest{Near: &near, Hops: &hops})
	if err == nil {
		t.Fatalf("a question cancelled mid-walk answered with %d rows (complete=%v); "+
			"the walk must notice its own dead context", len(resp.Rows), resp.Complete)
	}
	if !resp.Refused || resp.Complete {
		t.Errorf("a mid-walk cancellation reported refused=%v complete=%v, want refused, not complete",
			resp.Refused, resp.Complete)
	}
	if len(resp.Rows) != 0 {
		t.Errorf("a mid-walk cancellation returned %d rows", len(resp.Rows))
	}
	if len(resp.Problems) == 0 || resp.Problems[0].Code != generated.RecordProblemCodeIndexUnavailable {
		t.Errorf("mid-walk cancellation problems = %+v, want one index_unavailable", resp.Problems)
	}
}
