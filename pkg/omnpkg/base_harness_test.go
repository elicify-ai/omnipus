package omnpkg_test

// Base-lane test harness (epic #1094, landing 1, spec-base.md). Test-only
// kinds registered from this _test.go file (BASE DONE item 3), a fake Host
// (the process edge the gateway fills in production), and spec-derived
// helpers. Expected values come from spec-base.md Parts 1–2 and the
// BASE-S/DBASE tables, never from the implementation
// (elicify-test-writing: oracle independence).
//
// Registration happens once per test binary: RegisterKind panics on a
// duplicate Type, so every kind is registered from this file's init() and
// the tests reconfigure the shared instances through resetBaseKinds.

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Test-only kinds. Spec S3: one kind is one or two files of its own behind
// ItemKind; the test kinds below are the B6-free stand-ins the spec's
// scenarios name ("gizmo", "dep", a memory-like owned kind, a workspace kind
// with two-agent Dependencies).
// ---------------------------------------------------------------------------

// baseKind is one registered test kind. The exported fields are the per-test
// configuration; everything else is the call log the loop tests assert on.
type baseKind struct {
	info omnpkg.KindInfo

	mu              sync.Mutex
	log             []string             // "plan:<target>", "write:<target>", "publish:<target>", "undo:<ref>", "check:<ref>"
	installed       map[string]string    // export-side store: source id → body (a gizmo's one file)
	names           map[string]string    // source id → display name
	refuseCreate    string               // Plan (preview=false) refuses this target: element_not_creatable
	failPublish     string               // Publish fails for this target
	checkFault      string               // Check refuses this source id: invalid_element
	presentBroken   bool                 // Present returns false for everything (recovery K5 row)
	presentOverride map[string]bool      // per-target Present override (false wins)
	undoErr         string               // Undo fails for this ref
	failOpen        string               // BundleFile.Open fails for this source id
	executable      map[string]bool      // source id → its file is executable (0755)
	renames         omnpkg.ImportRenames // Plan returns these as KindPlan.Renames

	// Store truth for the ownership rules (r3 O1–O3, T07a): the marker the
	// store keeps per ref (O1) and the content fingerprint currently at each
	// target (O3, U1). Write populates both; the T07a tests seed and edit
	// them to model crash states and post-import edits.
	markers map[string]string // ref → the marker the store keeps for the item
	storeFP map[string]string // target → the fingerprint of the content now at the target
}

func newBaseKind(info omnpkg.KindInfo) *baseKind {
	return &baseKind{
		info:            info,
		installed:       map[string]string{},
		names:           map[string]string{},
		presentOverride: map[string]bool{},
		executable:      map[string]bool{},
	}
}

func (k *baseKind) reset(t *testing.T) {
	t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.log = nil
	k.installed = map[string]string{}
	k.names = map[string]string{}
	k.refuseCreate = ""
	k.failPublish = ""
	k.checkFault = ""
	k.presentBroken = false
	k.presentOverride = map[string]bool{}
	k.undoErr = ""
	k.failOpen = ""
	k.executable = map[string]bool{}
	k.renames = omnpkg.ImportRenames{}
	k.markers = map[string]string{}
	k.storeFP = map[string]string{}
	t.Cleanup(func() { k.reset(t) })
}

func (k *baseKind) record(event string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.log = append(k.log, event)
}

// eventsOf returns the recorded events for one target/ref.
func (k *baseKind) eventsOf(key string) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []string
	for _, e := range k.log {
		if strings.HasSuffix(e, ":"+key) {
			out = append(out, e)
		}
	}
	return out
}

func (k *baseKind) install(id, name, body string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.installed[id] = body
	k.names[id] = name
}

// seedMarker models a store marker that outlives the journal's knowledge —
// the O1 state (a create whose checkpoint was lost, r3 O1/O3).
func (k *baseKind) seedMarker(ref, marker string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.markers[ref] = marker
}

// seedContent models content already at a target with the given fingerprint —
// the O3 probe input (current content vs the journal's pre-minted fingerprint).
func (k *baseKind) seedContent(target, fp string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.storeFP[target] = fp
}

// EditTarget models an edit after the import: the content at the target no
// longer matches what the import wrote (U1 must still undo it).
func (k *baseKind) EditTarget(target string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.storeFP[target] = "edited-" + target
}

// ownedByImport applies the r3 ownership rules O1–O3 to one item:
//   - O1: the store keeps a marker equal to the item's Identity;
//   - O2: no marker, item state ≥ written (the checkpoint after the create);
//   - O3: no marker, state planned, and the content at the target still has
//     the journal's pre-minted fingerprint.
func (k *baseKind) ownedByImport(it omnpkg.JournalItem) bool {
	if marker, ok := k.markers[it.Ref]; ok {
		return it.Identity != "" && marker == it.Identity // O1
	}
	switch it.State {
	case "written", "published": // O2
		return true
	case "planned": // O3
		fp, ok := k.storeFP[it.Target]
		return ok && it.Fingerprint != "" && fp == it.Fingerprint
	}
	return false
}

func (k *baseKind) Info() omnpkg.KindInfo { return k.info }

func (k *baseKind) Catalog(_ omnpkg.Host) ([]omnpkg.CatalogItem, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make([]omnpkg.CatalogItem, 0, len(k.installed))
	for id, name := range k.names {
		out = append(out, omnpkg.CatalogItem{
			Ref:        k.info.Type + ":" + id,
			Kind:       k.info.Type,
			ID:         id,
			Name:       name,
			Exportable: true,
		})
	}
	return out, nil
}

// Dependencies answers for chosen refs of OTHER kinds: an agent chosen pulls
// this kind's d1 in (BASE-S-08 "a test kind that every agent requires"); a
// workspace chosen pulls its two agents (DBASE-2 workspace row). Kinds that
// own the chosen refs answer nothing.
func (k *baseKind) Dependencies(_ omnpkg.Host, chosen []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	for _, c := range chosen {
		switch {
		case k.info.Type == "dep" && c.Type == omnpkg.ElementTypeAgent:
			return []omnpkg.ElementRef{{Type: "dep", ID: "d1"}}, nil
		case k.info.Type == "workspace" && c.Type == "workspace":
			return []omnpkg.ElementRef{
				{Type: omnpkg.ElementTypeAgent, ID: "ws-agent-1"},
				{Type: omnpkg.ElementTypeAgent, ID: "ws-agent-2"},
			}, nil
		}
	}
	return nil, nil
}

// Owned answers per the include options (r3 R4): basememory matches only its
// "memory" option; ownedthing deliberately matches ANY non-empty option list
// (a wildcard stand-in) so the resolver's absent-vs-[] rule is observable
// without naming the pending EverythingDefaultTypes value (Q-BASE-2).
func (k *baseKind) Owned(_ omnpkg.Host, owner omnpkg.ElementRef, types []string) ([]omnpkg.ElementRef, error) {
	switch {
	case k.info.Type == "basememory" && owner.Type == omnpkg.ElementTypeAgent:
		for _, ty := range types {
			if ty == "memory" {
				return []omnpkg.ElementRef{{Type: "basememory", ID: owner.ID + "-mem"}}, nil
			}
		}
	case k.info.Type == "ownedthing" && len(types) > 0:
		return []omnpkg.ElementRef{{Type: "ownedthing", ID: owner.ID + "-thing"}}, nil
	}
	return nil, nil
}

func (k *baseKind) Collect(_ context.Context, _ omnpkg.Host, refs []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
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
		name := k.names[r.ID]
		path := k.info.Prefix + r.ID + "/main.txt"
		openBody := body
		openID := r.ID
		mode := int64(0o644)
		executable := []string(nil)
		if k.executable[openID] {
			mode = 0o755
			executable = []string{path}
		}
		cap.Elements = append(cap.Elements, omnpkg.BundleElement{
			Element: omnpkg.ManifestElement{
				Type:     k.info.Type,
				Schema:   1,
				SourceID: r.ID,
				Name:     name,
				Files:    []string{path},
				Bytes:    int64(len(body)),
				// BASE-01/02: format 3 writes ref on every element.
				Ref:        k.info.Type + ":" + r.ID,
				Executable: executable,
			},
			Files: []omnpkg.BundleFile{{
				Path: path,
				Mode: mode,
				Size: int64(len(openBody)),
				Open: func() (io.ReadCloser, error) {
					if k.failOpen == openID {
						return nil, fmt.Errorf("base test kind: open of %s fails", openID)
					}
					k.record("open:" + openID)
					return io.NopCloser(strings.NewReader(openBody)), nil
				},
			}},
		})
		cap.Rows = append(cap.Rows, baseItemRow(k.info, "export", r.ID, name, ""))
	}
	return cap, nil
}

func (k *baseKind) Check(el omnpkg.ManifestElement, _ *omnpkg.Manifest, _ omnpkg.PayloadSource) error {
	k.record("check:" + el.Ref)
	if k.checkFault != "" && el.SourceID == k.checkFault {
		// S13: invalid_element carries element_type, element, file.
		return &omnpkg.PackageError{Code: "invalid_element", Detail: map[string]string{
			"element_type": el.Type,
			"element":      el.SourceID,
			"file":         firstOfFileList(el.Files),
		}}
	}
	return nil
}

func firstOfFileList(files []string) string {
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

func (k *baseKind) Plan(_ context.Context, _ omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, preview bool) (omnpkg.KindPlan, error) {
	plan := omnpkg.KindPlan{Renames: k.renames}
	for _, el := range els {
		if el.Type != k.info.Type {
			continue
		}
		k.record("plan:" + el.SourceID)
		action := "add"
		if !preview && k.refuseCreate == el.SourceID {
			// S9: the first item refused by its own create rule answers
			// 422 element_not_creatable with details.type and details.element.
			return omnpkg.KindPlan{}, &omnpkg.PackageError{
				Code:   "element_not_creatable",
				Detail: map[string]string{"type": k.info.Type, "element": el.SourceID},
			}
		}
		target := el.SourceID + "-imported"
		plan.Items = append(plan.Items, omnpkg.JournalItem{
			Ref:    el.Ref,
			Kind:   k.info.Type,
			Target: target,
			Action: action,
			// r3 W1/S3 Plan contract: the plan returns items with Identity
			// (the O1 marker this fake store keeps), the pre-minted
			// Fingerprint, Target, TargetRevision and Added filled in.
			Identity:    "gen-" + el.SourceID,
			Fingerprint: "fp-" + target,
			State:       "planned",
		})
		plan.Rows = append(plan.Rows, baseItemRow(k.info, action, el.SourceID, el.Name, target))
	}
	return plan, nil
}

func (k *baseKind) Write(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	k.record("write:" + it.Target)
	it.State = "written"
	// r3 I3/W4: the content AFTER the write goes to WrittenFingerprint;
	// Fingerprint stays the pre-minted value the plan returned. The store
	// now holds the created target (marker + content) under the import's
	// ownership.
	it.WrittenFingerprint = "written-" + it.Target
	k.markers[it.Ref] = it.Identity
	k.storeFP[it.Target] = it.Fingerprint
	return nil
}

func (k *baseKind) Publish(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem) error {
	if k.failPublish == it.Target {
		return fmt.Errorf("base test kind: publish of %s fails", it.Target)
	}
	k.record("publish:" + it.Target)
	it.State = "published"
	return nil
}

// Undo acts on an item the import owns (r3 I4/U3): an item that is not owned
// is never touched — the kind refuses (no log entry), which is the strongest
// observable "never touched".
func (k *baseKind) Undo(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) error {
	if !k.ownedByImport(it) {
		return nil // U3: never touch an item the import does not own
	}
	if k.undoErr == it.Ref {
		return fmt.Errorf("base test kind: undo of %s fails", it.Ref)
	}
	k.record("undo:" + it.Ref)
	return nil
}

// Present means "owned by the import and this item's step is complete"
// (r3 I5). The harness answers through marker state the tests control.
func (k *baseKind) Present(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	if k.presentBroken {
		return false, nil
	}
	if v, ok := k.presentOverride[it.Target]; ok {
		return v, nil
	}
	return k.ownedByImport(it) && it.State == "published", nil
}

// baseItemRow builds the generic row a kind contributes (S10). Field names
// follow the frozen PackageItemRow members (Part 2); this is the one
// structural assumption the rebase fixes mechanically if BE1 named a field
// differently (flagged in the lane report).
func baseItemRow(info omnpkg.KindInfo, action, sourceID, name, target string) omnpkg.ItemRow {
	row := omnpkg.ItemRow{
		Ref:       info.Type + ":" + sourceID,
		Kind:      info.Type,
		KindLabel: info.LabelMany,
		SourceID:  sourceID,
		Name:      name,
		Action:    action,
	}
	if target != "" {
		row.ProposedName = target
	}
	return row
}

// ---------------------------------------------------------------------------
// The registered instances (once per binary; init runs before any test).
// ---------------------------------------------------------------------------

var (
	baseGizmo    = newBaseKind(omnpkg.KindInfo{Type: "gizmo", Schema: 1, Prefix: "omnipus/gizmos/", MaxFileBytes: 1 << 20, Order: 30, WritePhase: 10, PublishPhase: 10, LabelOne: "gizmo", LabelMany: "Gizmos"})
	baseDep      = newBaseKind(omnpkg.KindInfo{Type: "dep", Schema: 1, Prefix: "omnipus/deps/", MaxFileBytes: 1 << 20, Order: 15, WritePhase: 10, PublishPhase: 10, LabelOne: "dep", LabelMany: "Deps"})
	baseMem      = newBaseKind(omnpkg.KindInfo{Type: "basememory", Schema: 1, Prefix: "omnipus/basememory/", MaxFileBytes: 1 << 20, Order: 20, WritePhase: 20, PublishPhase: 20, OwnerTypes: []string{"agent"}, IncludeOption: "memory", LabelOne: "basememory", LabelMany: "Basememories", FreeTextNoun: ""})
	baseWS       = newBaseKind(omnpkg.KindInfo{Type: "workspace", Schema: 1, Prefix: "omnipus/workspaces/", MaxFileBytes: 1 << 20, Order: 40, WritePhase: 30, PublishPhase: 60, LabelOne: "workspace", LabelMany: "Workspaces"})
	baseMemOwner = newBaseKind(omnpkg.KindInfo{Type: "ownedthing", Schema: 1, Prefix: "omnipus/ownedthing/", MaxFileBytes: 1 << 20, Order: 35, WritePhase: 20, PublishPhase: 20, OwnerTypes: []string{"gizmo"}, LabelOne: "ownedthing", LabelMany: "Ownedthings"})
	// baseBigGizmo shares gizmo's prefix tree one segment deeper with a larger
	// cap, so the longest-prefix rule of S3 (MaxFileBytes) is observable.
	baseBigGizmo = newBaseKind(omnpkg.KindInfo{Type: "biggizmo", Schema: 1, Prefix: "omnipus/gizmos/big/", MaxFileBytes: 10 << 20, Order: 31, WritePhase: 10, PublishPhase: 10, LabelOne: "biggizmo", LabelMany: "Biggizmos"})
)

func init() {
	omnpkg.RegisterKind(baseGizmo)
	omnpkg.RegisterKind(baseDep)
	omnpkg.RegisterKind(baseMem)
	omnpkg.RegisterKind(baseWS)
	omnpkg.RegisterKind(baseMemOwner)
	omnpkg.RegisterKind(baseBigGizmo)
}

// resetBaseKinds clears every test kind's state and arms the cleanup.
func resetBaseKinds(t *testing.T) {
	t.Helper()
	baseGizmo.reset(t)
	baseDep.reset(t)
	baseMem.reset(t)
	baseWS.reset(t)
	baseMemOwner.reset(t)
	baseBigGizmo.reset(t)
}

// ---------------------------------------------------------------------------
// Fake Host (S4). The gateway's real implementation is T13's subject; here it
// is the in-memory edge the engine tests need.
// ---------------------------------------------------------------------------

type baseFakeHost struct {
	home          string
	actor         string
	reconcile     int
	credentials   []string
	credErr       error
	deleted       []string
	records       map[string][]byte
	homeDirs      map[string]string
	builtin       map[string]bool
	grants        []string
	updateErr     error
	checkpointErr error // W4: a failed checkpoint is a step failure
	checkpoints   []string
}

func newBaseFakeHost(t *testing.T) *baseFakeHost {
	t.Helper()
	return &baseFakeHost{
		home:     t.TempDir(),
		records:  map[string][]byte{},
		homeDirs: map[string]string{},
		builtin:  map[string]bool{},
	}
}

func (h *baseFakeHost) Home() string  { return h.home }
func (h *baseFakeHost) Actor() string { return h.actor }

func (h *baseFakeHost) RunningConfig() *config.Config { return &config.Config{} }

func (h *baseFakeHost) UpdateConfig(_ func(*config.Config) error) error { return h.updateErr }

// Checkpoint is the I2 host method: persist one item's state durably. The
// fake records the call and can fail it (W4's step-failure path).
func (h *baseFakeHost) Checkpoint(it *omnpkg.JournalItem) error {
	if h.checkpointErr != nil {
		return h.checkpointErr
	}
	h.checkpoints = append(h.checkpoints, it.Ref+"="+it.State)
	return nil
}

func (h *baseFakeHost) ReconcileMCP() error { h.reconcile++; return nil }

func (h *baseFakeHost) CredentialNames() ([]string, error) { return h.credentials, h.credErr }

func (h *baseFakeHost) DeleteCredentials(names []string) error {
	h.deleted = append(h.deleted, names...)
	return nil
}

func (h *baseFakeHost) AgentRecord(id string) ([]byte, error) {
	raw, ok := h.records[id]
	if !ok {
		return nil, fmt.Errorf("agent %q not found", id)
	}
	return raw, nil
}

func (h *baseFakeHost) AgentHomeDir(id string) (string, error) {
	dir, ok := h.homeDirs[id]
	if !ok {
		return "", fmt.Errorf("agent %q not found", id)
	}
	return dir, nil
}

func (h *baseFakeHost) IsBuiltinSkill(_ string) bool { return false }

func (h *baseFakeHost) RemoveSkillGrants(slug string) error {
	h.grants = append(h.grants, slug)
	return nil
}

func (h *baseFakeHost) Workspaces() omnpkg.WorkspaceAccess { return nil }

// baseRef is the one construction site of an engine ElementRef in the base
// tests, so a field-name mismatch at the rebase is a one-line fix.
func baseRef(kind, id string) omnpkg.ElementRef {
	return omnpkg.ElementRef{Type: kind, ID: id}
}

// baseRefs maps kind:id pairs.
func baseRefs(pairs ...string) []omnpkg.ElementRef {
	out := make([]omnpkg.ElementRef, 0, len(pairs))
	for _, p := range pairs {
		parts := strings.SplitN(p, ":", 2)
		out = append(out, baseRef(parts[0], parts[1]))
	}
	return out
}
