// Omnipus — issue #2362: `near`/hops must walk by NOTE PATH and follow
// ordinary links (body and undeclared header fields), and relation identity
// must be TYPE-qualified, not the bare record number. This file is the shared
// fixture for the companion test files beside it.
//
// ORACLE SOURCES (never the code's own output):
//   - issue #2362 body + comments (fault reports: near/filter/grouping all
//     key on the bare record number) and its accepted row set — rows 1-10,
//     the header-field row — and two edge rulings (relation+link
//     is one neighbour; every stored link read counts once in the edge
//     limit).
//   - docs/internal/specs/relation-identity-path-fallback-2026-09-07.md —
//     explicit record id wins, `path:`+path is the fallback, unresolved stays
//     unresolved. Ratified; the fix must not replace it.
//   - ADR-068 D15.3 — near/hops is undirected, the origin counts as hop 0,
//     and near composes with words/type/filter as an intersection.
//   - the kept case set recorded under #2362 — kept cases (both directions,
//     idless note mid-walk, cycle, self link, alias and heading links), the
//     timing instrument (median of 10 runs, ~1,300 notes, no pass/fail
//     limit), and the relation_resolver_test.go expectation changes.
//
// WIRING: everything is real except the text half. The properties index is a
// real SQLite store, schemas load through records.LoadSchemas, and the
// resolver is the production pkg/vaultprops.RelationResolver wired exactly
// the way find_env.go wires it (Resolve = AsFunc, ResolveNear = the same
// ResolveIdentity-to-path closure). Only knowledgefind.TextSearcher is a
// stub — the same process-edge stand-in fixture_test.go and near_test.go use,
// because a real bleve build is not what these tests are about. The external
// test package is what lets a test import pkg/vaultprops (which imports this
// package in production) without an import cycle.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/records/knowledgefind"
	"github.com/elicify-ai/omnipus/pkg/records/propindex"
	"github.com/elicify-ai/omnipus/pkg/vaultprops"
)

// ---------------------------------------------------------------------------
// schemas
// ---------------------------------------------------------------------------

// schemaYAMLs maps one schema file name to its YAML. Types WITHOUT an
// `identity:` block are the unprefixed shapes the issue is about: their
// records are numbered `0001`, `0002`, ... and the numbers are unique only
// within one type. Prefixed types carry `identity: {prefix: ...}` and are the
// green control.
func schemaYAMLs() map[string]string {
	return map[string]string{
		// Unprefixed counter types (the fault's own vocabulary, from the issue).
		"partner.yaml": `
schema_version: 1
type: partner
label: Partner
properties:
  name: { type: text, required: true }
  ally: { type: relation, to: partner }
`,
		"item.yaml": `
schema_version: 1
type: item
label: Item
properties:
  name:   { type: text, required: true }
  partner: { type: relation, to: partner }
`,
		"thing.yaml": `
schema_version: 1
type: thing
label: Thing
properties:
  name: { type: text, required: true }
`,
		// Prefixed control types.
		"hpartner.yaml": `
schema_version: 1
type: hpartner
label: Harbour Partner
identity:
  prefix: HP
properties:
  name: { type: text, required: true }
  ally: { type: relation, to: hpartner }
`,
		"hitem.yaml": `
schema_version: 1
type: hitem
label: Harbour Item
identity:
  prefix: HI
properties:
  name:    { type: text, required: true }
  partner: { type: relation, to: hpartner }
`,
		"hthing.yaml": `
schema_version: 1
type: hthing
label: Harbour Thing
identity:
  prefix: HT
properties:
  name: { type: text, required: true }
`,
		// Mixed-chain types (unique prefixed ids, so the identity fault cannot
		// confound the link-walk tests that use them). `tow` is the declared
		// relation the relation+link pair test uses.
		"barge.yaml": `
schema_version: 1
type: barge
label: Barge
identity:
  prefix: BG
properties:
  name:  { type: text, required: true }
  wharf: { type: relation, to: wharf }
  tow:   { type: relation, to: barge }
`,
		"wharf.yaml": `
schema_version: 1
type: wharf
label: Wharf
identity:
  prefix: WH
properties:
  name:  { type: text, required: true }
  moors: { type: relation, to: barge }
`,
		// A record type for the header-field test.
		"crane.yaml": `
schema_version: 1
type: crane
label: Crane
identity:
  prefix: CR
properties:
  name: { type: text, required: true }
`,
		// A record type with a declared text field and a declared list field,
		// for the guard that nested groups of declared fields stay invalid.
		"htext.yaml": `
schema_version: 1
type: htext
label: Harbour Text
identity:
  prefix: HX
properties:
  name:    { type: text, required: true }
  summary: { type: text }
  labels:  { type: text, many: true }
`,
		// The timing corpus' record type.
		"tdoc.yaml": `
schema_version: 1
type: tdoc
label: Timing Doc
identity:
  prefix: TD
properties:
  name: { type: text, required: true }
  next: { type: relation, to: tdoc }
`,
	}
}

func loadSchemas(t *testing.T) *records.SchemaSet {
	t.Helper()
	root := t.TempDir()
	dir := records.SchemaDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for name, yaml := range schemaYAMLs() {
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

// ---------------------------------------------------------------------------
// the text half — the one stub, at the process edge
// ---------------------------------------------------------------------------

// linkStubText stands in for the bleve half, the same way fixture_test.go's
// stubText does. `only` is the rank-ordered list of paths a word search may
// return; every written note carries a SourceHash so the freshness comparison
// answers fresh for rows the word half never saw.
type linkStubText struct {
	hits map[string]knowledgefind.TextHit
	only []string
}

func (s *linkStubText) Search(_ context.Context, _ string, limit int) ([]knowledgefind.TextHit, error) {
	var out []knowledgefind.TextHit
	for _, p := range s.only {
		if h, ok := s.hits[p]; ok {
			out = append(out, h)
		}
	}
	if limit >= 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *linkStubText) NearestTerms(context.Context, string, int) ([]generated.VaultTermCount, error) {
	return nil, nil
}

func (s *linkStubText) SourceHash(_ context.Context, path string) (string, bool, error) {
	h, ok := s.hits[path]
	if !ok {
		return "", false, nil
	}
	return h.SourceHash, true, nil
}

func (s *linkStubText) Populated(context.Context) (bool, error) { return true, nil }

// ---------------------------------------------------------------------------
// the environment — real store, real schemas, production resolver wiring
// ---------------------------------------------------------------------------

type linkEnv struct {
	t     *testing.T
	store propindex.Store
	set   *records.SchemaSet
	text  *linkStubText
	deps  knowledgefind.Deps
	paths []string
}

// newLinkEnv opens one environment. Notes are added with write before deps
// are finalised (finish builds the NoteIndex over every path written so far
// and wires the production resolver the way find_env.go does).
type linkEnvBuilder struct {
	env   *linkEnv
	paths []string
}

func newLinkEnvBuilder(t *testing.T) *linkEnvBuilder {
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
	return &linkEnvBuilder{
		env: &linkEnv{
			t:     t,
			store: store,
			set:   loadSchemas(t),
			text:  &linkStubText{hits: map[string]knowledgefind.TextHit{}},
		},
	}
}

// write indexes one note's source. There are no files on disk — the index is
// fed exactly what the production sync pipeline feeds it (records.ParseRecord
// + propindex.BuildNoteRows), which is what makes the ordinary body links,
// the embeds and the raw undeclared header fields land in their index tables.
func (b *linkEnvBuilder) write(path, src string) {
	b.env.t.Helper()
	body := []byte(src)
	rec := records.ParseRecord(path, body)
	sc, _ := b.env.set.Get(rec.TypeName())
	rows := propindex.BuildNoteRows(rec, sc, body, propindex.SourceHash(body))
	if err := b.env.store.UpsertNote(context.Background(), rows); err != nil {
		b.env.t.Fatalf("UpsertNote(%s): %v", path, err)
	}
	b.paths = append(b.paths, path)
	b.env.text.hits[path] = knowledgefind.TextHit{Path: path, SourceHash: rows.SourceHash, Score: 1}
}

// writeAttachment indexes a non-note row (an embeddable picture) so the
// embed-skip rule is proven against a target that REALLY exists in the index
// — not against a name that resolves to nothing anyway.
func (b *linkEnvBuilder) writeAttachment(path string) {
	b.env.t.Helper()
	rows := propindex.NoteRows{Path: path, Kind: propindex.KindAttachment, SourceHash: "att-hash"}
	if err := b.env.store.UpsertNote(context.Background(), rows); err != nil {
		b.env.t.Fatalf("UpsertNote(%s): %v", path, err)
	}
	b.paths = append(b.paths, path)
}

// finish wires Deps: the production resolver (Resolve = AsFunc) and the
// production ResolveNear closure, restated from find_env.go line for line in
// shape — the same wikilink→file→path resolution, without the identity
// requirement, so an ordinary note can be an anchor and a link target.
func (b *linkEnvBuilder) finish() *linkEnv {
	b.env.t.Helper()
	b.env.paths = append([]string(nil), b.paths...)
	b.env.deps = b.env.wired()
	return b.env
}

// wired builds one Deps value over the env's store and paths with a FRESH
// production resolver. It is the single restatement of find_env.go's wiring
// that both finish and rewire share, so the two cannot drift.
func (e *linkEnv) wired() knowledgefind.Deps {
	e.t.Helper()
	ctx := context.Background()
	notes := knowledge.NewNoteIndex(e.paths)
	rr := vaultprops.NewRelationResolver(ctx, notes, e.store)
	resolveNear := func(near string) (string, bool) {
		wl, ok := records.ParseWikilink(near)
		if !ok {
			wl = records.Wikilink{Target: near, Raw: "[[" + near + "]]"}
		}
		id, ok := rr.ResolveIdentity(wl)
		if !ok || id.Path == "" {
			return "", false
		}
		return id.Path, true
	}
	return knowledgefind.Deps{
		Schemas:     e.set,
		Store:       e.store,
		PathPrefix:  "",
		Text:        e.text,
		Resolve:     rr.AsFunc(),
		ResolveNear: resolveNear,
		Epoch:       2362,
	}
}

// rewire rebuilds deps with a fresh resolver — the wiring a real question
// starts from. A resolver memoises what it resolved for the lifetime of ONE
// call, so a measurement that reuses the previous run's deps measures a
// warmed cache, not a question. A timing test calls this BETWEEN its runs,
// outside the timed window.
func (e *linkEnv) rewire() knowledgefind.Deps {
	e.t.Helper()
	e.deps = e.wired()
	return e.deps
}

// ---------------------------------------------------------------------------
// requests and assertions
// ---------------------------------------------------------------------------

func nearRequest(near string, hops int) generated.VaultFindRequest {
	return generated.VaultFindRequest{Near: &near, Hops: &hops}
}

func relationFilter(property, target string) *generated.VaultFilterNode {
	op := generated.VaultFilterNodeOpEqual
	return &generated.VaultFilterNode{
		Property: &property,
		Op:       &op,
		Value:    &[]string{"[[" + target + "]]"}[0],
	}
}

func linkFind(t *testing.T, d knowledgefind.Deps, req generated.VaultFindRequest) generated.VaultFindResponse {
	t.Helper()
	resp, err := knowledgefind.Find(context.Background(), d, req)
	if err != nil {
		t.Fatalf("Find(%s) refused, want an answer: %v", describeRequest(req), err)
	}
	if resp.Refused {
		t.Fatalf("Find(%s) answered refused:true, want an answer", describeRequest(req))
	}
	if !resp.Complete {
		t.Fatalf("Find(%s) answered complete:false, want a complete answer: %v", describeRequest(req), resp.Problems)
	}
	return resp
}

// describeRequest renders a request for failure messages. (Refusal-side
// cases live in the IN-PACKAGE near_test.go, which cannot use a
// knowledgefind_test helper.)
func describeRequest(req generated.VaultFindRequest) string {
	near := ""
	if req.Near != nil {
		near = *req.Near
	}
	hops := 0
	if req.Hops != nil {
		hops = *req.Hops
	}
	return fmt.Sprintf("near=%q hops=%d", near, hops)
}

// rowPathsOf returns the sorted row paths — paths are unique per note, so an
// exact SET assertion on paths is exact on rows.
func rowPathsOf(resp generated.VaultFindResponse) []string {
	out := make([]string, 0, len(resp.Rows))
	for _, r := range resp.Rows {
		out = append(out, r.Path)
	}
	sort.Strings(out)
	return out
}

// assertExactRows asserts the answer is EXACTLY want (set equality, exact
// count, no extra, no missing) and says what was seen when it is not. It takes
// testing.TB, the standard helper signature, so a probe can hand it a
// recording stand-in; every real caller passes its *testing.T unchanged.
func assertExactRows(t testing.TB, label string, resp generated.VaultFindResponse, want []string) {
	t.Helper()
	got := rowPathsOf(resp)
	// Set equality means BOTH sides are order-normalised: a wanted list
	// written in an unsorted order must not fail although the answer was
	// exactly right. Content and count stay exact.
	want = sortedStrings(want)
	if len(got) != len(want) {
		t.Fatalf("%s: got %d rows %v, want exactly %d %v (complete=%v)",
			label, len(got), got, len(want), want, resp.Complete)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: got rows %v, want exactly %v — first difference at %d: %q vs %q",
				label, got, want, i, got[i], want[i])
		}
	}
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

// assertZeroRows asserts the answer is complete and holds nothing — the
// "0 records" answer the accepted #2362 rows ask for.
func assertZeroRows(t *testing.T, label string, resp generated.VaultFindResponse) {
	t.Helper()
	if len(resp.Rows) != 0 {
		t.Fatalf("%s: got %d rows %v, want 0 records", label, len(resp.Rows), rowPathsOf(resp))
	}
	if !resp.Complete {
		t.Fatalf("%s: zero rows must still be a complete answer, got complete=false: %v", label, resp.Problems)
	}
}
