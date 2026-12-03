package gateway

// Base-lane gateway harness (epic #1094, landing 1, spec-base.md). The
// test-only kinds the BASE DONE gate names, registered once per test binary
// from this _test.go file (RegisterKind panics on duplicates), plus bundle
// builders for v3 documents with kind elements.
//
// Expected values come from spec-base.md (Parts 1–2, BASE-S/DBASE tables),
// never from the implementation. The kinds observe the install only through
// the Host the gateway hands them (S4) — the pending/published record paths
// under Home() are the agent store's landed layout (entities/agents/<id>).

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// ---------------------------------------------------------------------------
// Test-only kinds (BASE DONE item 3).
// ---------------------------------------------------------------------------

type baseGWKind struct {
	info omnpkg.KindInfo

	mu              sync.Mutex
	log             []string
	installed       map[string]string
	names           map[string]string
	refuseCreate    string
	failPublish     string
	presentOverride map[string]bool
}

// baseGWSeq is the one cross-kind sequence recorder: every write/publish/undo
// event of every registered test kind appends here under a shared mutex, so
// the phase and undo ORDER across kinds is assertable.
var (
	baseGWSeqMu sync.Mutex
	baseGWSeq   []string
)

func baseGWSeqRecord(event string) {
	baseGWSeqMu.Lock()
	defer baseGWSeqMu.Unlock()
	baseGWSeq = append(baseGWSeq, event)
}

func baseGWSeqEvents() []string {
	baseGWSeqMu.Lock()
	defer baseGWSeqMu.Unlock()
	return append([]string(nil), baseGWSeq...)
}

func baseGWSeqReset(t *testing.T) {
	t.Helper()
	baseGWSeqMu.Lock()
	baseGWSeq = nil
	baseGWSeqMu.Unlock()
	t.Cleanup(func() {
		baseGWSeqMu.Lock()
		baseGWSeq = nil
		baseGWSeqMu.Unlock()
	})
}

func newBaseGWKind(info omnpkg.KindInfo) *baseGWKind {
	return &baseGWKind{
		info:            info,
		installed:       map[string]string{},
		names:           map[string]string{},
		presentOverride: map[string]bool{},
	}
}

func (k *baseGWKind) reset(t *testing.T) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.log = nil
	k.installed = map[string]string{}
	k.names = map[string]string{}
	k.refuseCreate = ""
	k.failPublish = ""
	k.presentOverride = map[string]bool{}
	t.Cleanup(func() { k.reset(t) })
}

func (k *baseGWKind) record(event string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.log = append(k.log, event)
}

func (k *baseGWKind) events() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.log...)
}

func (k *baseGWKind) eventsOf(key string) []string {
	var out []string
	for _, e := range k.events() {
		if strings.HasSuffix(e, ":"+key) {
			out = append(out, e)
		}
	}
	return out
}

func (k *baseGWKind) install(id, name, body string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.installed[id] = body
	k.names[id] = name
}

func (k *baseGWKind) Info() omnpkg.KindInfo { return k.info }

func (k *baseGWKind) Catalog(_ omnpkg.Host) ([]omnpkg.CatalogItem, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make([]omnpkg.CatalogItem, 0, len(k.installed))
	for id, name := range k.names {
		out = append(out, omnpkg.CatalogItem{Ref: k.info.Type + ":" + id, Kind: k.info.Type, ID: id, Name: name, Exportable: true})
	}
	return out, nil
}

func (k *baseGWKind) Dependencies(_ omnpkg.Host, chosen []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	for _, c := range chosen {
		if k.info.Type == "dep" && c.Type == omnpkg.ElementTypeAgent {
			return []omnpkg.ElementRef{{Type: "dep", ID: "d1"}}, nil
		}
	}
	return nil, nil
}

func (k *baseGWKind) Owned(_ omnpkg.Host, owner omnpkg.ElementRef, types []string) ([]omnpkg.ElementRef, error) {
	// r3 R4: the include options decide — basememory answers only for its
	// "memory" option.
	if k.info.Type == "basememory" && owner.Type == omnpkg.ElementTypeAgent {
		for _, ty := range types {
			if ty == "memory" {
				return []omnpkg.ElementRef{{Type: "basememory", ID: owner.ID + "-mem"}}, nil
			}
		}
	}
	return nil, nil
}

func (k *baseGWKind) Collect(_ context.Context, _ omnpkg.Host, refs []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	cap := omnpkg.KindCapture{}
	for _, r := range refs {
		if r.Type != k.info.Type {
			continue
		}
		body, ok := k.installed[r.ID]
		if !ok {
			return cap, &omnpkg.PackageError{Code: k.info.Type + "_not_found", Detail: map[string]string{k.info.Type: r.ID}}
		}
		path := k.info.Prefix + r.ID + "/main.txt"
		openBody := body
		cap.Elements = append(cap.Elements, omnpkg.BundleElement{
			Element: omnpkg.ManifestElement{
				Type: k.info.Type, Schema: 1, SourceID: r.ID, Name: k.names[r.ID],
				Files: []string{path}, Bytes: int64(len(body)),
				Ref: k.info.Type + ":" + r.ID,
			},
			Files: []omnpkg.BundleFile{{
				Path: path, Mode: 0o644, Size: int64(len(openBody)),
				Open: func() (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader(openBody)), nil
				},
			}},
		})
		cap.Rows = append(cap.Rows, omnpkg.ItemRow{
			Ref: k.info.Type + ":" + r.ID, Kind: k.info.Type, KindLabel: k.info.LabelMany,
			SourceID: r.ID, Name: k.names[r.ID], Action: "export",
		})
	}
	return cap, nil
}

func (k *baseGWKind) Check(_ omnpkg.ManifestElement, _ *omnpkg.Manifest, _ omnpkg.PayloadSource) error {
	return nil
}

func (k *baseGWKind) Plan(_ context.Context, _ omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, preview bool) (omnpkg.KindPlan, error) {
	plan := omnpkg.KindPlan{}
	for _, el := range els {
		if el.Type != k.info.Type {
			continue
		}
		k.record("plan:" + el.SourceID)
		if !preview && k.refuseCreate == el.SourceID {
			return omnpkg.KindPlan{}, &omnpkg.PackageError{
				Code:   "element_not_creatable",
				Detail: map[string]string{"type": k.info.Type, "element": el.SourceID},
			}
		}
		target := el.SourceID + "-imported"
		plan.Items = append(plan.Items, omnpkg.JournalItem{
			Ref: el.Ref, Kind: k.info.Type, Target: target, Action: "add", State: "planned",
		})
		plan.Rows = append(plan.Rows, omnpkg.ItemRow{
			Ref: el.Ref, Kind: k.info.Type, KindLabel: k.info.LabelMany,
			SourceID: el.SourceID, Name: el.Name, Action: "add", ProposedName: target,
		})
	}
	return plan, nil
}

// agentRecordState lists the pending and published agent record names under
// the host home at call time — the observation BASE-S-10's phase assertions
// need ("t1 and t2 are written before A's pending record exists; m is written
// after A's pending record and before A is published").
func agentRecordState(h omnpkg.Host) (pendings, published []string) {
	dir := filepath.Join(h.Home(), "entities", "agents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	for _, de := range entries {
		name := de.Name()
		switch {
		case strings.HasSuffix(name, ".pending"):
			pendings = append(pendings, name)
		case strings.HasSuffix(name, ".json"):
			published = append(published, name)
		}
	}
	sort.Strings(pendings)
	sort.Strings(published)
	return pendings, published
}

func (k *baseGWKind) Write(_ context.Context, h omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	pendings, published := agentRecordState(h)
	event := fmt.Sprintf("write:%s@pendings=%d@published=%d", it.Target, len(pendings), len(published))
	k.record(event)
	baseGWSeqRecord(event)
	it.State = "written"
	// r3 I3/W4: the after-write content value lives in WrittenFingerprint;
	// Fingerprint keeps the plan's pre-minted value.
	it.WrittenFingerprint = "written-" + it.Target
	return nil
}

func (k *baseGWKind) Publish(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem) error {
	if k.failPublish == it.Target {
		return fmt.Errorf("base gateway test kind: publish of %s fails", it.Target)
	}
	k.record("publish:" + it.Target)
	baseGWSeqRecord("publish:" + it.Target)
	it.State = "published"
	return nil
}

func (k *baseGWKind) Undo(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) error {
	k.record("undo:" + it.Ref)
	baseGWSeqRecord("undo:" + it.Ref)
	return nil
}

func (k *baseGWKind) Present(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	if v, ok := k.presentOverride[it.Target]; ok {
		return v, nil
	}
	return it.State == "published", nil
}

var (
	baseGWGizmo = newBaseGWKind(omnpkg.KindInfo{Type: "gizmo", Schema: 1, Prefix: "omnipus/gizmos/", MaxFileBytes: 1 << 20, Order: 30, WritePhase: 10, PublishPhase: 10, LabelOne: "gizmo", LabelMany: "Gizmos"})
	baseGWDep   = newBaseGWKind(omnpkg.KindInfo{Type: "dep", Schema: 1, Prefix: "omnipus/deps/", MaxFileBytes: 1 << 20, Order: 15, WritePhase: 10, PublishPhase: 10, LabelOne: "dep", LabelMany: "Deps"})
	baseGWMem   = newBaseGWKind(omnpkg.KindInfo{Type: "basememory", Schema: 1, Prefix: "omnipus/basememory/", MaxFileBytes: 1 << 20, Order: 20, WritePhase: 20, PublishPhase: 20, OwnerTypes: []string{"agent"}, IncludeOption: "memory", LabelOne: "basememory", LabelMany: "Basememories", FreeTextNoun: ""})
	baseGWWS    = newBaseGWKind(omnpkg.KindInfo{Type: "workspace", Schema: 1, Prefix: "omnipus/workspaces/", MaxFileBytes: 1 << 20, Order: 40, WritePhase: 30, PublishPhase: 60, LabelOne: "workspace", LabelMany: "Workspaces"})
)

func init() {
	omnpkg.RegisterKind(baseGWGizmo)
	omnpkg.RegisterKind(baseGWDep)
	omnpkg.RegisterKind(baseGWMem)
	omnpkg.RegisterKind(baseGWWS)
}

func resetBaseGWKinds(t *testing.T) {
	baseGWGizmo.reset(t)
	baseGWDep.reset(t)
	baseGWMem.reset(t)
	baseGWWS.reset(t)
}

// ---------------------------------------------------------------------------
// v3 bundle builders with kind elements (manifest first, test-side).
// ---------------------------------------------------------------------------

// baseGWV3WithKinds builds a v3 bundle holding the named agents plus kind
// items. Each kind item is "kindType:id" or "kindType:id@ownerRef" (owner on
// the element, e.g. basememory:m@agent:b2-source-00).
func baseGWV3WithKinds(t *testing.T, ids []string, names []string, kindItems []string) []byte {
	t.Helper()
	parts, doc := b2GatewayParts(t, ids, names, 3)
	// v3: every element carries ref and requires (BASE-01/02) — the B2
	// builder writes format 2 shapes, so the agent rows gain the v3 fields.
	for _, el := range doc["elements"].([]map[string]any) {
		el["ref"] = "agent:" + el["source_id"].(string)
		el["requires"] = []any{}
	}
	doc["format_version"] = 3
	for _, item := range kindItems {
		parts2 := strings.SplitN(item, "@", 2)
		triple := strings.SplitN(parts2[0], ":", 2)
		kindType, id := triple[0], triple[1]
		owner := ""
		if len(parts2) == 2 {
			owner = parts2[1]
		}
		el, path, body := baseGWKindElement(kindType, id, kindType+" "+id, owner)
		doc["elements"] = append(doc["elements"].([]map[string]any), el)
		doc["files"].(map[string]any)[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
		parts = append(parts, tarPart{name: path, body: body})
	}
	doc["counts"] = map[string]int{"agent": len(ids)}
	return b2GatewayRender(t, parts, doc)
}

// baseGWKindElement renders one manifest element row for a test-kind item.
func baseGWKindElement(kindType, id, name, owner string) (map[string]any, string, []byte) {
	body := fmt.Sprintf("%s body of %s\n", kindType, id)
	path := "omnipus/" + kindType + "s/" + id + "/main.txt"
	el := map[string]any{
		"type": kindType, "schema": 1, "source_id": id, "name": name,
		"files": []string{path}, "bytes": len(body),
		"ref":      kindType + ":" + id,
		"requires": []any{},
	}
	if owner != "" {
		el["owner"] = owner
	}
	return el, path, body
}

// baseGWDecodeItems pulls the items array out of a response document.
func baseGWDecodeItems(t *testing.T, doc map[string]any, key string) []map[string]any {
	t.Helper()
	raw, ok := doc[key].([]any)
	require.True(t, ok, "%s must be an array, doc=%v", key, doc)
	out := make([]map[string]any, 0, len(raw))
	for _, row := range raw {
		m, ok := row.(map[string]any)
		require.True(t, ok, "%s rows must be objects", key)
		out = append(out, m)
	}
	return out
}
