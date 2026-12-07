package omnpkg_test

// BASE DONE item 4, spec-base.md:806–811. These adapters define tiny stores
// at the Host/filesystem edge; none implements a selection or import loop.
// Expectations live in base_stub_kind_end_to_end_test.go and the spec, not here.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const (
	baseGateRoot  = "base_gate_root"
	baseGateDep   = "base_gate_dep"
	baseGateOwned = "base_gate_owned"
	baseGatePhase = "base_gate_phase"
	baseGatePlain = "base_gate_plain"
	baseGateMerge = "base_gate_merge"
)

// Each adapter is immutable. Per-request facts and files come only from Host.
type baseGateKind struct {
	info  omnpkg.KindInfo
	store *baseGateStore
}
type baseGateOwnedKind struct{ baseGateKind }

var (
	_ omnpkg.ItemKind      = baseGateKind{}
	_ omnpkg.ChangeChecker = baseGateKind{}
	_ omnpkg.OwnedCleaner  = baseGateOwnedKind{}
)

func baseGateWorld(t *testing.T) *baseGateHost {
	t.Helper()
	store := &baseGateStore{}
	var kinds []omnpkg.ItemKind
	for i, typ := range []string{baseGateRoot, baseGateDep, baseGatePhase, baseGateOwned, baseGatePlain, baseGateMerge} {
		info := omnpkg.KindInfo{
			Type: typ, Schema: 1, Prefix: "omnipus/base_gate/" + typ + "/",
			Order: (i + 1) * 10, MaxFileBytes: 1024, // tiny fixture metadata, not a product cap
			WritePhase: 10, PublishPhase: 10, LabelOne: typ, LabelMany: typ,
		}
		if typ == baseGatePhase {
			info.Phases, info.WritePhase, info.PublishPhase = []int{30, 60}, 30, 60 // S9
		}
		if typ == baseGateOwned {
			info.OwnerTypes, info.IncludeOption = []string{baseGateRoot}, omnpkg.IncludeMemory
			info.WritePhase, info.PublishPhase = 20, 20 // S9, zero-agent owner case
			kinds = append(kinds, baseGateOwnedKind{baseGateKind{info: info, store: store}})
		} else {
			kinds = append(kinds, baseGateKind{info: info, store: store})
		}
	}
	omnpkg.BaseStubKindsForTest(t, kinds...)
	return &baseGateHost{fakeHost: newFakeHost(t), store: store}
}

func (k baseGateKind) Info() omnpkg.KindInfo { return k.info }

func baseGateID(typ string) string {
	switch typ {
	case baseGateRoot:
		return "project"
	case baseGateDep:
		return "helper"
	case baseGateOwned:
		return "project/note"
	case baseGatePhase:
		return "workflow"
	case baseGatePlain:
		return "server"
	case baseGateMerge:
		return "list"
	default:
		panic("unknown BASE DONE adapter " + typ)
	}
}

func (k baseGateKind) Catalog(omnpkg.Host) ([]omnpkg.CatalogItem, error) {
	id := baseGateID(k.info.Type)
	row := omnpkg.CatalogItem{Ref: k.info.Type + ":" + id, Kind: k.info.Type, ID: id, Name: id, Exportable: true}
	switch k.info.Type {
	case baseGateOwned:
		row.Owner = baseGateRoot + ":project"
	case baseGateRoot, baseGatePhase:
		row.Requires = []string{baseGateDep + ":helper"}
	case baseGateDep:
		row.Requires = []string{baseGateRoot + ":project"}
	}
	return []omnpkg.CatalogItem{row}, nil
}

func (k baseGateKind) Dependencies(_ omnpkg.Host, frontier []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	var out []omnpkg.ElementRef
	for _, from := range frontier {
		if k.info.Type == baseGateDep && (from.Type == baseGateRoot || from.Type == baseGatePhase) {
			out = append(out, omnpkg.ElementRef{Type: baseGateDep, ID: "helper"})
		}
		if k.info.Type == baseGateRoot && from.Type == baseGateDep {
			out = append(out, omnpkg.ElementRef{Type: baseGateRoot, ID: "project"})
		}
	}
	return out, nil
}

func (k baseGateKind) Owned(_ omnpkg.Host, owner omnpkg.ElementRef, types []string) ([]omnpkg.ElementRef, error) {
	if k.info.Type == baseGateOwned && owner == (omnpkg.ElementRef{Type: baseGateRoot, ID: "project"}) && slices.Contains(types, omnpkg.IncludeMemory) {
		return []omnpkg.ElementRef{{Type: baseGateOwned, ID: "project/note"}}, nil
	}
	return nil, nil
}

func (k baseGateKind) Collect(_ context.Context, h omnpkg.Host, refs []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	var capture omnpkg.KindCapture
	for _, ref := range refs {
		text := ref.Type + ":" + ref.ID
		file, err := omnpkg.CaptureBytes(h, k.info.Prefix+ref.ID+"/data.txt", []byte("payload:"+text+"\n"), 0o644)
		if err != nil {
			return capture, err
		}
		el := omnpkg.ManifestElement{Type: ref.Type, Schema: 1, SourceID: ref.ID, Ref: text, Name: ref.ID}
		if ref.Type == baseGateOwned {
			el.Owner = baseGateRoot + ":project"
		}
		for _, selected := range h.Run().Selection.Items {
			dependency := selected.Ref.Type + ":" + selected.Ref.ID
			if (ref.Type == baseGateRoot || ref.Type == baseGatePhase) && selected.Ref.Type == baseGateDep {
				el.Requires = append(el.Requires, dependency)
			}
			if ref.Type == baseGateDep && selected.Ref.Type == baseGateRoot {
				el.Requires = append(el.Requires, dependency)
			}
		}
		capture.Elements = append(capture.Elements, omnpkg.BundleElement{Element: el, Files: []omnpkg.BundleFile{file}})
		capture.Rows = append(capture.Rows, omnpkg.ItemRow{Ref: text, Kind: ref.Type, SourceID: ref.ID, Name: ref.ID, Owner: el.Owner, Action: omnpkg.RowActionExport, Bytes: file.Size})
	}
	return capture, nil
}

func (k baseGateKind) Check(el omnpkg.ManifestElement, _ *omnpkg.Manifest, payload omnpkg.PayloadSource) error {
	if el.Type != k.info.Type || el.Ref != el.Type+":"+el.SourceID || el.Schema != 1 || len(el.Files) != 1 {
		return &omnpkg.PackageError{Code: omnpkg.CodeInvalidElement, Detail: map[string]string{"element": el.Ref, "reason": "fixture_shape"}}
	}
	r, err := payload.Open(el.Files[0])
	if err != nil {
		return err
	}
	raw, readErr := io.ReadAll(r)
	if err = errors.Join(readErr, r.Close()); err != nil {
		return err
	}
	if string(raw) != "payload:"+el.Ref+"\n" {
		return &omnpkg.PackageError{Code: omnpkg.CodeInvalidElement, Detail: map[string]string{"element": el.Ref, "reason": "fixture_payload"}}
	}
	return nil
}

func (k baseGateKind) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, preview bool) (omnpkg.KindPlan, error) {
	k.store.mu.Lock()
	k.store.events = append(k.store.events, fmt.Sprintf("plan:%t:%s", preview, k.info.Type))
	k.store.mu.Unlock()
	var plan omnpkg.KindPlan
	for _, el := range els {
		action, target := omnpkg.ItemActionAdd, el.SourceID+"-imported"
		if d, ok := h.Run().Decisions[el.Ref]; ok {
			action, target = d.Action, d.TargetID
		}
		if el.Type == baseGateMerge {
			action = omnpkg.ItemActionMerge
		}
		phases := k.info.Phases
		if len(phases) == 0 {
			phases = []int{k.info.WritePhase}
		}
		for _, phase := range phases {
			it := omnpkg.JournalItem{Ref: el.Ref, Kind: el.Type, Target: target, Action: action, State: omnpkg.ItemStatePlanned, Phase: phase, Owner: el.Owner}
			if action == omnpkg.ItemActionAdd && el.Type != baseGatePlain && el.Type != baseGateMerge {
				it.Identity = "base-gate-" + el.Ref
			}
			it.Fingerprint = baseGateHash(baseGateContent(it))
			if el.Owner != "" {
				var ok bool
				it.OwnerTarget, ok = h.Run().Targets.TargetOf(el.Owner)
				if !ok {
					return plan, fmt.Errorf("BASE DONE adapter: owner target missing for %s", el.Ref)
				}
				target = it.OwnerTarget + "/note"
				it.Target = target
			}
			if action == omnpkg.ItemActionReplace {
				raw, err := os.ReadFile(baseGateItemPath(h, it))
				if err != nil {
					return plan, err
				}
				it.TargetRevision = baseGateHash(raw)
			}
			if el.Type == baseGateMerge {
				it.Action, it.Receipts = omnpkg.ItemActionMerge, "base-gate-merge"
				if !preview {
					if err := h.Run().Receipts(&it).Plan([]string{"p", "q"}); err != nil {
						return plan, err
					}
				}
			}
			plan.Items = append(plan.Items, it)
		}
		plan.Rows = append(plan.Rows, omnpkg.ItemRow{Ref: el.Ref, Kind: el.Type, SourceID: el.SourceID, Name: el.Name, Action: action, TargetID: target, TargetName: target, Owner: el.Owner})
	}
	return plan, nil
}

func baseGateHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func baseGateItemPath(h omnpkg.Host, it omnpkg.JournalItem) string {
	return filepath.Join(h.Home(), "base-gate-state", it.Kind, filepath.FromSlash(it.Target), fmt.Sprintf("phase-%d", it.Phase))
}

// Write is a toy exclusive-create/compare-and-write store, not an apply loop.
// The production loop must supply and sequence the journal items itself.
func (k baseGateKind) Write(_ context.Context, h omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	k.store.events = append(k.store.events, fmt.Sprintf("write:%s:%d", it.Ref, it.Phase))
	path := baseGateItemPath(h, *it)
	if it.Action == omnpkg.ItemActionReplace {
		before, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		it.Before = "base-gate-before-" + baseGateHash([]byte(it.Ref))[:16]
		if err := baseGatePrivateWrite(h, it.Before, before); err != nil {
			return err
		}
	}
	it.State = omnpkg.ItemStateApplying
	if err := h.Checkpoint(it); err != nil {
		return err
	}
	if it.Action == omnpkg.ItemActionMerge {
		return k.writeMerge(h, it)
	}
	body := baseGateContent(*it)
	var err error
	if it.Action == omnpkg.ItemActionReplace {
		var current []byte
		current, err = os.ReadFile(path)
		if err == nil && baseGateHash(current) != it.TargetRevision {
			it.State = omnpkg.ItemStateRefused
			return errors.Join(&omnpkg.PackageError{Code: omnpkg.CodeTargetChanged}, h.Checkpoint(it))
		}
		if err == nil {
			err = os.WriteFile(path, body, 0o600)
		}
	} else {
		err = baseGateExclusive(path, body)
	}
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			it.State = omnpkg.ItemStateRefused
			return errors.Join(&omnpkg.PackageError{Code: omnpkg.CodeElementNotCreatable}, h.Checkpoint(it))
		}
		return err
	}
	// Fingerprint comes from the operation's bytes, never a post-write reread.
	it.State, it.WrittenFingerprint = omnpkg.ItemStateWritten, baseGateHash(body)
	return h.Checkpoint(it)
}

func (k baseGateKind) Publish(_ context.Context, h omnpkg.Host, it *omnpkg.JournalItem) error {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	k.store.events = append(k.store.events, fmt.Sprintf("publish:%s:%d", it.Ref, it.Phase))
	it.State = omnpkg.ItemStatePublished
	return h.Checkpoint(it)
}

func (k baseGateKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	k.store.events = append(k.store.events, fmt.Sprintf("undo:%s:%d", it.Ref, it.Phase))
	if it.State != omnpkg.ItemStateApplying && it.State != omnpkg.ItemStateWritten && it.State != omnpkg.ItemStatePublished {
		return nil
	}
	if it.State == omnpkg.ItemStateApplying {
		raw, err := os.ReadFile(baseGateItemPath(h, it))
		if errors.Is(err, os.ErrNotExist) && it.Identity != "" && it.Action == omnpkg.ItemActionAdd {
			return nil
		}
		if err != nil || it.Action != omnpkg.ItemActionAdd || it.Identity == "" || !strings.HasPrefix(string(raw), it.Identity+"\n") {
			// spec-base.md:447 P2; 568,1007,1031; CA 104:
			// correct keep is not a failed inverse; preserve it durably and name it.
			it.State = omnpkg.ItemStateKept
			it.KeptReason = omnpkg.UndoKeptUnverifiedItem
			if err := h.Checkpoint(&it); err != nil {
				return err
			}
			return nil
		}
	}
	if it.Action == omnpkg.ItemActionMerge {
		return k.undoMerge(h, it)
	}
	path := baseGateItemPath(h, it)
	end := omnpkg.UndoEndAbsent
	var before []byte
	if it.Action == omnpkg.ItemActionReplace {
		var err error
		before, err = baseGatePrivateRead(h, it.Before)
		if err != nil {
			return fmt.Errorf("before_image_missing:%s: %w", it.Ref, err)
		}
		end = baseGateHash(before)
	}
	paths := []string{path}
	if it.Kind == baseGateRoot {
		paths = append(paths, baseGateRoom(h, it.Target), filepath.Join(h.Home(), "base-gate-state", baseGateOwned, filepath.FromSlash(it.Target)))
	}
	if err := baseGateGuard(h, h.Run().Guard, paths, map[string]string{baseGatePart(h, path): end}); err != nil {
		return err
	}
	if it.Action == omnpkg.ItemActionReplace {
		return os.WriteFile(path, before, 0o600)
	}
	return baseGateRemove(path)
}

func (baseGateKind) Present(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, error) {
	if it.State != omnpkg.ItemStateWritten && it.State != omnpkg.ItemStatePublished && it.State != omnpkg.ItemStateUnchanged {
		return false, nil
	}
	raw, err := os.ReadFile(baseGateItemPath(h, it))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil && baseGateHash(raw) == it.WrittenFingerprint, err
}

func (k baseGateKind) Changed(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	changed, parts, err := baseGateChanged(h, it)
	return changed, omnpkg.UndoKeptChangedSinceImport, parts, err
}

func (k baseGateOwnedKind) CleanOwned(_ context.Context, h omnpkg.Host, owner omnpkg.ElementRef, target string, guard *omnpkg.UndoGuard) error {
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	if owner.Type != baseGateRoot {
		return fmt.Errorf("BASE DONE adapter: wrong owner type %s", owner.Type)
	}
	k.store.events = append(k.store.events, fmt.Sprintf("clean:%s:%s:%s:guard=%t", owner.Type, owner.ID, target, guard != nil))
	path := baseGateRoom(h, target)
	parts, err := baseGatePartTree(h, path)
	if err != nil {
		return err
	}
	ends := map[string]string{}
	for p := range parts {
		ends[p] = omnpkg.UndoEndAbsent
	}
	if err := baseGateGuard(h, guard, []string{path}, ends); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

func baseGateSeed(t *testing.T, h omnpkg.Host, it omnpkg.JournalItem, content string) {
	t.Helper()
	path := baseGateItemPath(h, it)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// No agent operation is expected for an item-only journal. These are only
// store-edge doubles, never an implementation of kind dispatch or recovery.
type baseGateRecoveryOps struct {
	*baseGateHost
	calls []string
}

func (o *baseGateRecoveryOps) Published(id string) (bool, error) {
	o.calls = append(o.calls, "published:"+id)
	return false, fmt.Errorf("unexpected agent query %s", id)
}
func (o *baseGateRecoveryOps) Leave(ws, id string) error {
	o.calls = append(o.calls, "leave:"+ws+":"+id)
	return fmt.Errorf("unexpected agent leave %s", id)
}
func (o *baseGateRecoveryOps) Join(ws, id string) error {
	o.calls = append(o.calls, "join:"+ws+":"+id)
	return fmt.Errorf("unexpected agent join %s", id)
}
func (o *baseGateRecoveryOps) DiscardPending(id string) error {
	o.calls = append(o.calls, "discard:"+id)
	return fmt.Errorf("unexpected pending agent %s", id)
}
func (o *baseGateRecoveryOps) UnpublishAndDiscard(id string) error {
	o.calls = append(o.calls, "unpublish:"+id)
	return fmt.Errorf("unexpected published agent %s", id)
}
func (o *baseGateRecoveryOps) PendingIDs() ([]string, error)       { return nil, nil }
func (o *baseGateRecoveryOps) Audit(_, _, _, _ string, _ []string) {}
