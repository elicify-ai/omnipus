// Omnipus — the relation identity key must be written so that two DIFFERENT
// records can never produce the same string. Two collisions are constructible
// with today's join spelling (declared type, a colon, the number unchanged):
//
//   a record of type `path` numbered `Ordinary.md` and the ordinary note
//   `Ordinary.md` both key as `path:Ordinary.md`;
//   a record of type `a:b` numbered `c` and a record of type `a` numbered
//   `b:c` both key as `a:b:c`.
//
// Each row observes the collision through the ANSWER — a relation filter, a
// relation grouping and a distinct count — never through the key text, which
// stays internal. The rows are red until the resolver writes the type quoted
// (the agreed form), and the third corpus adds a type whose NAME carries a
// quotation mark so that hand-added quotation marks (instead of proper
// quoting with escapes) collide where the agreed form does not — that is the
// only input that can tell the two spellings apart through an answer.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
)

// collisionSchemaYAMLs declares the ledger type whose relation values the
// rows group, filter and count, plus the record types the collisions are
// built from. The odd names are the point: each is a legal declared type, and
// each takes part in one constructible collision.
func collisionSchemaYAMLs() map[string]string {
	return map[string]string{
		"ledger.yaml": `
schema_version: 1
type: ledger
label: Ledger
properties:
  name: { type: text, required: true }
  link: { type: relation, many: true, to: company }
`,
		"company.yaml": `
schema_version: 1
type: company
label: Company
properties:
  name: { type: text, required: true }
`,
		"path.yaml": `
schema_version: 1
type: path
label: Path
properties:
  name: { type: text, required: true }
`,
		"a.yaml": `
schema_version: 1
type: a
label: A
properties:
  name: { type: text, required: true }
`,
		"acolonb.yaml": `
schema_version: 1
type: 'a:b'
label: A Colon B
properties:
  name: { type: text, required: true }
`,
		"aquoteb.yaml": `
schema_version: 1
type: 'a":b'
label: A Quote B
properties:
  name: { type: text, required: true }
`,
	}
}

func loadCollisionSchemas(t *testing.T) *records.SchemaSet {
	t.Helper()
	root := t.TempDir()
	dir := records.SchemaDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for name, yaml := range collisionSchemaYAMLs() {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(yaml), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	set, report, err := records.LoadSchemas(root)
	if err != nil {
		t.Fatalf("LoadSchemas: %v", err)
	}
	if !report.OK() {
		t.Fatalf("the fixture schemas were rejected: %v", report.Rejections)
	}
	return set
}

// collisionEnv wires the production resolver over a real store and the
// corpus above — the same wiring wireLinkResolver builds, so the keys the
// rows exercise are the keys production compares.
func collisionEnv(t *testing.T, notes []collisionNote) knowledgefind.Deps {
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

	set := loadCollisionSchemas(t)
	paths := make([]string, 0, len(notes)+1)
	hits := map[string]knowledgefind.TextHit{}
	for _, n := range notes {
		body := []byte(n.src)
		rec := records.ParseRecord(n.path, body)
		sc, _ := set.Get(rec.TypeName())
		rows := propindex.BuildNoteRows(rec, sc, body, propindex.SourceHash(body))
		if err := store.UpsertNote(context.Background(), rows); err != nil {
			t.Fatalf("UpsertNote(%s): %v", n.path, err)
		}
		paths = append(paths, n.path)
		hits[n.path] = knowledgefind.TextHit{Path: n.path, SourceHash: rows.SourceHash, Score: 1}
	}

	ctx := context.Background()
	deps := knowledgefind.Deps{
		Schemas: set,
		Store:   store,
		Text:    &resolveErrStubText{hits: hits},
		Epoch:   2362,
	}
	wireLinkResolver(ctx, &deps, knowledge.NewNoteIndex(paths), store)
	return deps
}

type collisionNote struct {
	path string
	src  string
}

// ledgerWith writes one ledger record whose link relation names one target.
func ledgerWith(path, id, target string) collisionNote {
	return collisionNote{
		path: path,
		src: fmt.Sprintf(`---
type: ledger
id: "%s"
name: %s
link: ["[[%s]]"]
---
`, id, path, target),
	}
}

// typedRecord writes one record of the given declared type and number. The
// type and the number are single-quoted so a name or number carrying colons
// or quotation marks is stored verbatim — the collisions live in the KEY the
// resolver builds, never in the spelling of the note.
func typedRecord(path, recordType, id string) collisionNote {
	return collisionNote{
		path: path,
		src: fmt.Sprintf("---\ntype: '%s'\nid: '%s'\nname: %s\n---\n",
			strings.ReplaceAll(recordType, "'", "''"), strings.ReplaceAll(id, "'", "''"), path),
	}
}

func ordinaryNote(path string) collisionNote {
	return collisionNote{path: path, src: "the ordinary note, plain body.\n"}
}

// assertLedgerFilter runs the relation filter for one target text and asserts
// exactly one ledger answers: the collision, if present, answers with both.
func assertLedgerFilter(t *testing.T, label string, deps knowledgefind.Deps, target, want string) {
	t.Helper()
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{
		Type:   &[]string{"ledger"}[0],
		Filter: relationFilterFor(target),
	})
	if err != nil {
		t.Fatalf("%s: Find refused: %v", label, err)
	}
	if resp.Refused {
		t.Fatalf("%s: answered refused:true, want an answer: %v", label, resp.Problems)
	}
	got := ledgerPaths(resp)
	if len(got) != 1 || got[0] != want {
		t.Fatalf("%s: the filter answered %v, want exactly [%s] — two different records "+
			"resolved to one identity, so a filter for one of them answers with both", label, got, want)
	}
}

// assertLedgerGroups runs the grouping over the ledgers and asserts two
// groups of one member each: the collision, if present, merges them into one
// group of two.
func assertLedgerGroups(t *testing.T, label string, deps knowledgefind.Deps, firstTarget, secondTarget, first, second string) {
	t.Helper()
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{
		Type:    &[]string{"ledger"}[0],
		GroupBy: &[]generated.VaultFindGroupBy{{Property: "link"}},
	})
	if err != nil {
		t.Fatalf("%s: Find refused: %v", label, err)
	}
	if resp.Refused {
		t.Fatalf("%s: answered refused:true, want an answer: %v", label, resp.Problems)
	}
	if resp.Groups == nil || len(*resp.Groups) != 2 {
		var got []string
		if resp.Groups != nil {
			for _, g := range *resp.Groups {
				got = append(got, fmt.Sprintf("%q x%d %v", g.Key, g.Count, g.Paths))
			}
		}
		t.Fatalf("%s: got %d groups %v, want 2 groups of one ledger each — two different records "+
			"resolved to one identity, so their values landed in one group", label, groupCount(resp), got)
	}
	byPath := map[string]string{}
	for _, g := range *resp.Groups {
		if g.Count != 1 || len(g.Paths) != 1 {
			t.Fatalf("%s: group %q holds %d members %v, want exactly one", label, g.Key, g.Count, g.Paths)
		}
		byPath[g.Paths[0]] = g.Key
	}
	if byPath[first] != "[["+firstTarget+"]]" || byPath[second] != "[["+secondTarget+"]]" {
		t.Fatalf("%s: groups %v do not split %s and %s by their own written values", label, byPath, first, second)
	}
}

// assertLedgerUnique runs the distinct count over the ledgers' link values
// and asserts two: the collision, if present, counts one.
func assertLedgerUnique(t *testing.T, label string, deps knowledgefind.Deps) {
	t.Helper()
	prop := "link"
	resp, err := knowledgefind.Find(context.Background(), deps, generated.VaultFindRequest{
		Type:      &[]string{"ledger"}[0],
		Aggregate: &[]generated.VaultFindAggregate{{Op: generated.VaultFindAggregateOpUnique, Property: &prop}},
	})
	if err != nil {
		t.Fatalf("%s: Find refused: %v", label, err)
	}
	if resp.Refused {
		t.Fatalf("%s: answered refused:true, want an answer: %v", label, resp.Problems)
	}
	if len(resp.Totals) == 0 || resp.Totals[0].Op != generated.VaultFindTotalOpUnique {
		t.Fatalf("%s: the answer carries no unique total: %+v", label, resp.Totals)
	}
	if got := resp.Totals[0].Value; got != "2" {
		t.Fatalf("%s: unique(link) = %q, want \"2\" — two different records resolved to one "+
			"identity, so the distinct count reports one target", label, got)
	}
}

// relationFilterFor builds the equality filter over the ledger's link
// relation for one written target text.
func relationFilterFor(target string) *generated.VaultFilterNode {
	property := "link"
	op := generated.VaultFilterNodeOpEqual
	value := "[[" + target + "]]"
	return &generated.VaultFilterNode{Property: &property, Op: &op, Value: &value}
}

func ledgerPaths(resp generated.VaultFindResponse) []string {
	out := make([]string, 0, len(resp.Rows))
	for _, r := range resp.Rows {
		out = append(out, r.Path)
	}
	sort.Strings(out)
	return out
}

func groupCount(resp generated.VaultFindResponse) int {
	if resp.Groups == nil {
		return 0
	}
	return len(*resp.Groups)
}

// TestRelationKey_PathNumberedLikeANoteStaysDistinct: a record of type `path`
// numbered `Ordinary.md` and the ordinary note `Ordinary.md` are two
// different records; a filter for one, a grouping over both and a distinct
// count must all see two values, never one.
func TestRelationKey_PathNumberedLikeANoteStaysDistinct(t *testing.T) {
	deps := collisionEnv(t, []collisionNote{
		ordinaryNote("Ordinary.md"),
		typedRecord("Path Record.md", "path", "Ordinary.md"),
		ledgerWith("Ledger One.md", "L-1", "Ordinary.md"),
		ledgerWith("Ledger Two.md", "L-2", "Path Record"),
	})

	assertLedgerFilter(t, "filter link=[[Ordinary.md]] (path-typed record vs the note of the same name)",
		deps, "Ordinary.md", "Ledger One.md")
	assertLedgerGroups(t, "group by link (path-typed record vs the note of the same name)",
		deps, "Ordinary.md", "Path Record", "Ledger One.md", "Ledger Two.md")
	assertLedgerUnique(t, "unique link (path-typed record vs the note of the same name)", deps)
}

// TestRelationKey_ColonCarvingStaysDistinct: type `a:b` numbered `c` and type
// `a` numbered `b:c` are two different records; today both key as the same
// string because the colon belongs to neither of them alone.
func TestRelationKey_ColonCarvingStaysDistinct(t *testing.T) {
	deps := collisionEnv(t, []collisionNote{
		typedRecord("A Rec.md", "a", "b:c"),
		typedRecord("AB Rec.md", "a:b", "c"),
		ledgerWith("Ledger Three.md", "L-3", "A Rec"),
		ledgerWith("Ledger Four.md", "L-4", "AB Rec"),
	})

	assertLedgerFilter(t, "filter link=[[A Rec]] (colon carved two ways)",
		deps, "A Rec", "Ledger Three.md")
	assertLedgerGroups(t, "group by link (colon carved two ways)",
		deps, "A Rec", "AB Rec", "Ledger Three.md", "Ledger Four.md")
	assertLedgerUnique(t, "unique link (colon carved two ways)", deps)
}

// TestRelationKey_QuotedTypeEscapesItsOwnQuoteMark: a declared type whose
// NAME carries a quotation mark, beside a type whose name carries colon and
// quote so that hand-added quotation marks collide where proper quoting with
// escapes does not. Both answers are correct today (the two keys differ), and
// both must stay correct under the agreed quoted form — this row is the one
// that can tell the two spellings apart, because hand-added marks cannot
// escape a quote that is part of the name.
func TestRelationKey_QuotedTypeEscapesItsOwnQuoteMark(t *testing.T) {
	deps := collisionEnv(t, []collisionNote{
		typedRecord("A Quote.md", "a", `b":c`),
		typedRecord("AB Quote.md", `a":b`, "c"),
		ledgerWith("Ledger Five.md", "L-5", "A Quote"),
		ledgerWith("Ledger Six.md", "L-6", "AB Quote"),
	})

	assertLedgerFilter(t, "filter link=[[A Quote]] (a type whose name carries a quote mark)",
		deps, "A Quote", "Ledger Five.md")
	assertLedgerGroups(t, "group by link (a type whose name carries a quote mark)",
		deps, "A Quote", "AB Quote", "Ledger Five.md", "Ledger Six.md")
	assertLedgerUnique(t, "unique link (a type whose name carries a quote mark)", deps)
}
