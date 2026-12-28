// Omnipus — `near` on a record ID lands on that record's OWN note.
//
// PL-0001 and PL-0002 are shaped identically (both bed in Greenhouse, one hop
// apart from nothing), so a resolver that answers the id PL-0001 with PL-0002's
// NOTE still looks healthy to a question anchored at the shared bed: the
// neighbour rings overlap. The question that sees the difference is the one
// that STARTS at the id. This corpus walks the real resolver — the production
// wiring from find_env.go — not a fixture's own lookup table, so it pins what
// a user's question actually reaches.
//
// Both spellings a caller can use are pinned: the bare record id and the
// [[wikilink]] form.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// gardenSchemas declares the two record types of the garden corpus: a plant
// with a bed relation and an optional companion relation to another plant,
// and the bed it names.
func gardenSchemas() map[string]string {
	return map[string]string{
		"bed.yaml": `
schema_version: 1
type: bed
label: Bed
properties:
  name: { type: text, required: true }
  zone: { type: text }
`,
		"plant.yaml": `
schema_version: 1
type: plant
label: Plant
properties:
  species: { type: text, required: true }
  bed: { type: relation, to: bed }
  companion: { type: relation, to: plant }
`,
	}
}

// loadGardenSchemas loads the garden schema files the way the vault does.
func loadGardenSchemas(t *testing.T) *records.SchemaSet {
	t.Helper()
	root := t.TempDir()
	dir := records.SchemaDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for name, yaml := range gardenSchemas() {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(yaml), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	set, report, err := records.LoadSchemas(root)
	if err != nil {
		t.Fatalf("LoadSchemas: %v", err)
	}
	if !report.OK() {
		t.Fatalf("the garden schemas were rejected: %v", report.Rejections)
	}
	return set
}

// gardenCorpus builds the garden on disk rows: two beds and four plants,
// PL-0001 and PL-0002 both bedded in Greenhouse, PL-0004 companioned to
// PL-0001 — the same graph near_test.go's fixture corpus spells, here fed
// through the real resolver.
func gardenCorpus(t *testing.T) knowledgefind.Deps {
	t.Helper()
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

	set := loadGardenSchemas(t)

	notes := []string{
		`---
type: bed
id: BED-GH
name: Greenhouse
zone: greenhouse
---
`,
		`---
type: bed
id: BED-PT
name: Patio
zone: patio
---
`,
		`---
type: plant
id: PL-0001
species: Monstera
bed: "[[Greenhouse]]"
---
`,
		`---
type: plant
id: PL-0002
species: Fern
bed: "[[Greenhouse]]"
---
`,
		`---
type: plant
id: PL-0003
species: Cactus
bed: "[[Patio]]"
---
`,
		`---
type: plant
id: PL-0004
species: Basil
bed: "[[Patio]]"
companion: "[[PL-0001]]"
---
`,
	}
	paths := []string{
		"garden/beds/BED-GH.md", "garden/beds/BED-PT.md",
		"garden/plants/PL-0001.md", "garden/plants/PL-0002.md",
		"garden/plants/PL-0003.md", "garden/plants/PL-0004.md",
	}
	hits := map[string]knowledgefind.TextHit{}
	for i, src := range notes {
		body := []byte(src)
		rec := records.ParseRecord(paths[i], body)
		sc, _ := set.Get(rec.TypeName())
		rows := propindex.BuildNoteRows(rec, sc, body, propindex.SourceHash(body))
		if err := store.UpsertNote(ctx, rows); err != nil {
			t.Fatalf("UpsertNote(%s): %v", paths[i], err)
		}
		hits[paths[i]] = knowledgefind.TextHit{Path: paths[i], SourceHash: rows.SourceHash, Score: 1}
	}

	deps := knowledgefind.Deps{
		Schemas: set,
		Store:   store,
		Text:    &resolveErrStubText{hits: hits},
		Epoch:   2362,
	}
	wireLinkResolver(ctx, &deps, knowledge.NewNoteIndex(paths), store)
	return deps
}

func TestNear_StartAtPL0001ReachesItsOwnNoteAndNeighbours(t *testing.T) {
	deps := gardenCorpus(t)
	ctx := context.Background()
	plant := "plant"
	hops := 1
	want := []string{"garden/plants/PL-0001.md", "garden/plants/PL-0004.md"}
	sort.Strings(want)

	// Both spellings — the bare record id and the [[wikilink]] form — must
	// land on PL-0001's OWN note: hop 0 is that note itself, hop 1 adds its
	// own neighbours (the Greenhouse bed is filtered out by type=plant, the
	// companion PL-0004 stays). PL-0002's note, one bed away from the same
	// ring, must never stand in for the start note.
	for _, near := range []string{"PL-0001", "[[PL-0001]]"} {
		n := near
		resp, err := knowledgefind.Find(ctx, deps, generated.VaultFindRequest{
			Type: &plant, Near: &n, Hops: &hops,
		})
		if err != nil {
			t.Fatalf("near=%s: Find refused: %v", near, err)
		}
		if resp.Refused {
			t.Fatalf("near=%s: answered refused:true, want an answer: %v", near, resp.Problems)
		}
		got := make([]string, 0, len(resp.Rows))
		for _, r := range resp.Rows {
			got = append(got, r.Path)
		}
		sort.Strings(got)
		if len(got) != len(want) {
			t.Fatalf("near=%s: got rows %v, want exactly %v — the start note must be PL-0001's own note "+
				"with its own neighbours, never a same-shaped neighbour standing in for it", near, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("near=%s: got rows %v, want exactly %v — the start note must be PL-0001's own "+
					"note with its own neighbours, never a same-shaped neighbour standing in for it", near, got, want)
			}
		}
	}
}
