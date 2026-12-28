// Omnipus — what the operator's log says when a walk meets ambiguous names.
//
// The resolver warns once per DISTINCT ambiguous target text
// (RelationResolver.warnAmbiguousOnce). On a `near`/`hops` walk that per-name
// line is noise: one question over five ambiguous names must write ONE line
// for the whole walk, quoting the number and at most three example names —
// while an ambiguous START NOTE keeps its own warning (the caller asked for
// that note by name), and the comparison paths (relation filter, grouping,
// join) keep warning per name, because there each name is its own deliberate
// question.
//
// These tests read the LOG LINE that comes out (slog's default logger), never
// any internal field: the contract is what an operator can see.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"log/slog"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// lineCapture is a slog handler that keeps every warning as the one line an
// operator would read: message, then each attribute as key=value.
type lineCapture struct {
	mu    sync.Mutex
	lines []string
}

func (c *lineCapture) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }

func (c *lineCapture) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" ")
		b.WriteString(a.Key)
		b.WriteString("=")
		b.WriteString(a.Value.String())
		return true
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, b.String())
	return nil
}

func (c *lineCapture) WithAttrs(_ []slog.Attr) slog.Handler { return c }
func (c *lineCapture) WithGroup(_ string) slog.Handler      { return c }

// captureWarnings installs the capture as the default slog handler and
// returns a reader for the lines gathered so far. The previous default is
// restored when the test ends.
func captureWarnings(t *testing.T) func() []string {
	t.Helper()
	capture := &lineCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() []string {
		capture.mu.Lock()
		defer capture.mu.Unlock()
		return append([]string(nil), capture.lines...)
	}
}

// ambiguityLines keeps only the ambiguity warnings.
func ambiguityLines(lines []string) []string {
	var out []string
	for _, l := range lines {
		if strings.Contains(l, "ambiguous") {
			out = append(out, l)
		}
	}
	return out
}

// lineCarriesAttr reports whether the captured line carries key=value as one
// whole space-delimited attribute. The handler renders each attribute as
// key=value, so a whole-token match demands the attribute's own value — not a
// digit that happens to appear inside another number or name on the line.
func lineCarriesAttr(line, key, value string) bool {
	for _, field := range strings.Fields(line) {
		if field == key+"="+value {
			return true
		}
	}
	return false
}

// ambiguousWalkCorpus builds a plain-note corpus with an anchor whose body
// links to FIVE differently named targets, each of which is ambiguous (two
// notes share its basename), plus a second Anchor note that makes the start
// name of the second test ambiguous too.
func ambiguousWalkCorpus(t *testing.T) (propindex.Store, []string) {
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

	names := []string{"Harbour", "Quay", "Pier", "Beacon", "Cove"}
	anchorLinks := make([]propindex.LinkRow, 0, len(names))
	for i, n := range names {
		anchorLinks = append(anchorLinks, propindex.LinkRow{Elem: i, Target: n, Raw: "[[" + n + "]]"})
	}
	rows := make([]propindex.NoteRows, 0, 3+2*len(names))
	rows = append(rows,
		propindex.NoteRows{Path: "Walk/Anchor.md", Kind: propindex.KindNote, SourceHash: "h-anchor", Links: anchorLinks},
		propindex.NoteRows{Path: "Far/Anchor.md", Kind: propindex.KindNote, SourceHash: "h-anchor-far"},
		propindex.NoteRows{Path: "Walk/Lighthouse.md", Kind: propindex.KindNote, SourceHash: "h-lighthouse"},
	)
	for _, n := range names {
		for _, side := range []string{"East", "West"} {
			rows = append(rows, propindex.NoteRows{
				Path: side + "/" + n + ".md", Kind: propindex.KindNote, SourceHash: "h-" + n,
			})
		}
	}
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		if err := store.UpsertNote(context.Background(), r); err != nil {
			t.Fatalf("UpsertNote(%s): %v", r.Path, err)
		}
		paths = append(paths, r.Path)
	}
	return store, paths
}

// ambiguousWalkDeps wires the corpus through the real resolver — the same
// wiring whose slog warnings these tests read.
func ambiguousWalkDeps(t *testing.T, ctx context.Context, store propindex.Store, paths []string) knowledgefind.Deps {
	t.Helper()
	deps := knowledgefind.Deps{
		Store: store,
		Text:  &resolveErrStubText{hits: map[string]knowledgefind.TextHit{}},
		Epoch: 2362,
	}
	wireLinkResolver(ctx, &deps, knowledge.NewNoteIndex(paths), store)
	return deps
}

func TestNearWalk_AmbiguousTargetsWriteOneLineForTheWholeWalk(t *testing.T) {
	ctx := context.Background()
	store, paths := ambiguousWalkCorpus(t)
	deps := ambiguousWalkDeps(t, ctx, store, paths)

	read := captureWarnings(t)
	near := "Walk/Anchor.md"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	if err != nil {
		t.Fatalf("Find refused: %v", err)
	}
	if len(resp.Rows) == 0 {
		t.Fatalf("the walk answered no rows — the corpus must walk out of the anchor for the log to have anything to summarise")
	}

	lines := ambiguityLines(read())
	if len(lines) != 1 {
		t.Fatalf("one near question over five ambiguous names wrote %d ambiguity lines, want exactly ONE line "+
			"for the whole walk; lines seen:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	line := lines[0]
	if !lineCarriesAttr(line, "ambiguous_names", "5") {
		t.Fatalf("the walk's one line does not carry the attribute ambiguous_names=5 for the five ambiguous "+
			"targets (a mere digit 5 somewhere on the line is not the count): %q", line)
	}
	examples := 0
	for _, n := range []string{"Harbour", "Quay", "Pier", "Beacon", "Cove"} {
		if strings.Contains(line, n) {
			examples++
		}
	}
	if examples < 1 || examples > 3 {
		t.Fatalf("the walk's one line quotes %d of the five names, want between 1 and 3 examples: %q", examples, line)
	}
}

func TestNear_AmbiguousStartNoteKeepsItsOwnWarning(t *testing.T) {
	ctx := context.Background()
	store, paths := ambiguousWalkCorpus(t)
	deps := ambiguousWalkDeps(t, ctx, store, paths)

	read := captureWarnings(t)
	near := "[[Anchor]]"
	hops := 1
	resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{Near: &near, Hops: &hops})
	if err != nil {
		t.Fatalf("Find refused: %v", err)
	}
	if len(resp.Rows) == 0 {
		t.Fatalf("the ambiguous start note did not walk at all — the tie-break winner must still anchor the walk")
	}

	kept := 0
	for _, l := range ambiguityLines(read()) {
		if strings.Contains(l, "target=Anchor") {
			kept++
		}
	}
	if kept == 0 {
		t.Fatalf("no ambiguity warning names the start note itself — an ambiguous start note keeps its own "+
			"per-name warning even when the walk summarises its targets in one line; lines seen:\n%s",
			strings.Join(ambiguityLines(read()), "\n"))
	}
}

func TestRelationFilter_AmbiguousTargetsStillWarnPerName(t *testing.T) {
	deps := collisionEnv(t, []collisionNote{
		ledgerWith("Ledgers/L-0009.md", "L-0009", "Ambiguous Co"),
		ledgerWith("Ledgers/L-0010.md", "L-0010", "Twin Depot"),
		typedRecord("North/Ambiguous Co.md", "company", "CO-0901"),
		typedRecord("South/Ambiguous Co.md", "company", "CO-0902"),
		typedRecord("Depot One/Twin Depot.md", "company", "CO-0903"),
		typedRecord("Depot Two/Twin Depot.md", "company", "CO-0904"),
	})

	read := captureWarnings(t)
	// One deliberate question per name: each ambiguous filter value keeps its
	// OWN per-name warning — never a merged, walk-style summary.
	assertLedgerFilter(t, "filter for the first ambiguous name", deps, "Ambiguous Co", "Ledgers/L-0009.md")
	assertLedgerFilter(t, "filter for the second ambiguous name", deps, "Twin Depot", "Ledgers/L-0010.md")

	lines := ambiguityLines(read())
	for _, name := range []string{"Ambiguous Co", "Twin Depot"} {
		count := 0
		for _, l := range lines {
			if strings.Contains(l, "target="+name) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("the comparison path wrote %d ambiguity lines naming %q, want exactly one per name "+
				"(the walk's one-line summary must not eat the comparison paths' own warnings); lines seen:\n%s",
				count, name, strings.Join(lines, "\n"))
		}
	}
}
