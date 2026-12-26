// Omnipus — issue #2362: the timing
// instrument for `near`. It generates about 1,300 notes chained by a declared
// relation AND an ordinary body link (both edge sources the fixed walk reads),
// runs `near` with 1 and with 2 hops ten times each, and prints the MIDDLE
// value of the ten runs. Today's run is the BEFORE figure of the fix; the same
// helper re-run on the fixed code is the AFTER figure.
//
// It is a measurement instrument, not a verdict: #2362 sets no pass/fail
// limit, so nothing here asserts a duration. The only assertions are the
// answers' exact rows, so the figure cannot be printed by a broken query.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// timingNotes is "about 1,300" — #2362's figure, kept exact so the
// before and after figures are comparable.
const timingNotes = 1300

// timingCorpus builds the generated corpus: Timing 0001 .. Timing <N>, each
// record related to the next (`next:`) and linking to the next in its body.
// One relation row and one link row per note, both resolving to the same
// neighbour — which also keeps the one-neighbour-per-pair rule visible in the
// exact-row assertions below.
func timingCorpus(t *testing.T) *linkEnv {
	t.Helper()
	b := newLinkEnvBuilder(t)

	type written struct {
		path string
		hash string
	}
	var wrote []written

	const batchSize = 2000
	batch := make([]propindex.NoteRows, 0, batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		idx, ok := b.env.store.(*propindex.Index)
		if !ok {
			t.Fatalf("timingCorpus: store is %T, not *propindex.Index", b.env.store)
		}
		if err := idx.UpsertNotes(context.Background(), batch); err != nil {
			t.Fatalf("UpsertNotes: %v", err)
		}
		for _, r := range batch {
			wrote = append(wrote, written{path: r.Path, hash: r.SourceHash})
		}
		batch = batch[:0]
	}
	for i := 1; i <= timingNotes; i++ {
		name := fmt.Sprintf("Timing %04d", i)
		src := fmt.Sprintf("---\ntype: tdoc\nid: \"TD-%04d\"\nname: %s\n", i, name)
		if i < timingNotes {
			next := fmt.Sprintf("Timing %04d", i+1)
			src += fmt.Sprintf("next: \"[[%s]]\"\n---\n\ncontinues at [[%s]].\n", next, next)
		} else {
			// The last note's chain ends here: an ordinary note with no
			// outgoing edge, so the walk has a real boundary.
			src += "---\n\nend of the line.\n"
		}
		body := []byte(src)
		rec := records.ParseRecord(name+".md", body)
		sc, _ := b.env.set.Get(rec.TypeName())
		rows := propindex.BuildNoteRows(rec, sc, body, propindex.SourceHash(body))
		batch = append(batch, rows)
		if len(batch) >= batchSize {
			flush()
		}
	}
	flush()
	// Register every path with the text stub and the resolver's NoteIndex.
	for _, w := range wrote {
		b.paths = append(b.paths, w.path)
		b.env.text.hits[w.path] = knowledgefind.TextHit{Path: w.path, SourceHash: w.hash, Score: 1}
	}
	return b.finish()
}

func TestNearTiming_MedianOf10RunsOver1300Notes(t *testing.T) {
	env := timingCorpus(t)

	cases := []struct {
		hops     int
		wantRows []string
	}{
		{1, []string{"Timing 0001.md", "Timing 0002.md"}},
		{2, []string{"Timing 0001.md", "Timing 0002.md", "Timing 0003.md"}},
	}
	for _, tc := range cases {
		runs := make([]time.Duration, 0, 10)
		for run := 0; run < 10; run++ {
			// Every run is a REAL question: the resolver is rebuilt per
			// measurement, OUTSIDE the timed window. A resolver memoises what
			// it resolved for the lifetime of one call, so reusing the
			// previous run's deps would let run 2..10 measure a warmed cache
			// and drag the median far below what a first question costs.
			deps := env.rewire()
			start := time.Now()
			resp, err := knowledgefind.Find(context.Background(), deps, nearRequest("Timing 0001", tc.hops))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("near Timing 0001 hops=%d run %d refused: %v", tc.hops, run, err)
			}
			assertExactRows(t, fmt.Sprintf("near Timing 0001 hops=%d run %d", tc.hops, run), resp, tc.wantRows)
			runs = append(runs, elapsed)
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i] < runs[j] })
		median := runs[5] // middle value of 10 runs
		t.Logf("near Timing 0001 hops=%d over %d notes: median of 10 runs = %s (min %s, max %s)",
			tc.hops, timingNotes, median, runs[0], runs[9])
	}
}
