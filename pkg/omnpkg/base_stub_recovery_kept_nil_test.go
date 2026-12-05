package omnpkg

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const baseKeptNilType = "base_kept_nil"

// Only Info and Undo belong to this recovery-only store adapter. Any accidental
// forward call reaches the nil embedded interface and fails rather than faking
// a successful implementation. No production loop is replaced here.
type baseKeptNilRecoveryKind struct {
	ItemKind
	t        *testing.T
	received []JournalItem
	ops      []string
}

func (*baseKeptNilRecoveryKind) Info() KindInfo {
	return KindInfo{Type: baseKeptNilType, WritePhase: PhaseBeforeAgents}
}

func (k *baseKeptNilRecoveryKind) Undo(_ context.Context, h Host, it JournalItem) error {
	k.received = append(k.received, it)
	k.ops = append(k.ops, h.Run().Op+":"+h.Run().UndoPolicy)
	// This markerless store really contains the target. Its bytes prove no
	// ownership (P2/447); the kind leaves them alone, never restores them.
	if _, err := os.ReadFile(filepath.Join(h.Home(), it.Target)); err != nil {
		return err
	}
	// Oracle: /workspace/logs/1094/spec-base.md:447 (P2), 1007, 1031;
	// CA 104: correct keep is not an inverse failure. Never return an
	// unverified_item error in place of the checkpointed kept decision.
	it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
	if err := h.Checkpoint(&it); err != nil {
		return err
	}
	k.t.Logf("kind checkpointed ref=%s state=%s reason=%s; Undo returns nil", it.Ref, it.State, it.KeptReason)
	return nil
}

// The double is only the Host's persistence edge. Checkpoint writes the kind's
// supplied value to the real journal; it never reaches into ImportLoop.items or
// replaces the production startup undo. The later settlement must not erase it.
type baseKeptNilRecoveryHost struct {
	Host
	run          RunContext
	home         string
	dir          string
	checkpointed []JournalItem
}

func (h *baseKeptNilRecoveryHost) Run() *RunContext { return &h.run }
func (h *baseKeptNilRecoveryHost) Home() string     { return h.home }

func (h *baseKeptNilRecoveryHost) Checkpoint(it *JournalItem) error {
	j, err := ReadJournal(h.dir)
	if err != nil {
		return err
	}
	for i := range j.Items {
		if j.Items[i].Ref == it.Ref && j.Items[i].Phase == it.Phase {
			j.Items[i] = *it
			if err := WriteJournal(h.dir, j); err != nil {
				return err
			}
			h.checkpointed = append(h.checkpointed, *it)
			return nil
		}
	}
	return fmt.Errorf("recovery checkpoint names no journal item: %s/%d", it.Ref, it.Phase)
}

// TestBaseStubRecoveryApplyingKeptNil is ONE recovery crash row, not a
// replacement recovery implementation. All result oracles are independent:
// /workspace/logs/1094/spec-base.md:447 P2 (unprovable applying items are kept),
// 568 (unverified_item:<ref> leftovers), 1007 (listed by name), and 1031 (an
// applying Replace is kept, never restored). CA 104 requires checkpoint + nil.
func TestBaseStubRecoveryApplyingKeptNil(t *testing.T) {
	t.Logf("execution: HEAVY_SLOT=%s; RED base=3bc5a1f53448b030948005235808872848622c1e; CA 104", os.Getenv("HEAVY_SLOT"))
	kind := &baseKeptNilRecoveryKind{t: t}
	withOnlyKinds(t, kind) // Existing serial registry isolation; no init pollution.
	dir := t.TempDir()
	it := JournalItem{
		Ref: baseKeptNilType + ":server", Kind: baseKeptNilType, Target: "server",
		Action: ItemActionReplace, State: ItemStateApplying, Phase: PhaseBeforeAgents,
	}
	j := JournalFile{Version: JournalVersionItems, State: JournalStarted, UndoPolicy: UndoAutomatic, Items: []JournalItem{it}}
	if err := WriteJournal(dir, j); err != nil {
		t.Fatalf("set up the synced applying crash journal: %v", err)
	}
	live := filepath.Join(t.TempDir(), "server")
	const otherWritersContent = "other writer's identical replacement"
	if err := os.WriteFile(live, []byte(otherWritersContent), 0o600); err != nil {
		t.Fatalf("set up the unprovable live target: %v", err)
	}
	h := &baseKeptNilRecoveryHost{dir: dir, home: filepath.Dir(live)}

	// Run the actual production startup inverse path, before RecoverImports'
	// later retirement of staging. P2/447 and CA 104: keep is success, not
	// rollback_incomplete. No pre-decide pass or test-owned loop is inserted.
	if err := undoItems(context.Background(), dir, &j, h); err != nil {
		t.Errorf("P2/447: correct kept + nil must not be an inverse failure: %v", err)
	}
	// Instrument control for spec 1031's restart: prove recovery dispatched
	// this applying item to its kind, not a vacuous already-settled branch.
	if len(kind.received) != 1 || len(kind.ops) != 1 || kind.ops[0] != "recover:automatic" {
		t.Errorf("P2/447,1031: want one recover:automatic Undo of the applying item; received=%+v operations=%v", kind.received, kind.ops)
	} else if kind.received[0].Ref != it.Ref || kind.received[0].State != "applying" {
		t.Errorf("P2/447,1031: want the original applying ref %s; got %+v", it.Ref, kind.received[0])
	}
	// P2/447 and CA 104: the kind really completed the kept checkpoint and
	// returned nil; a recorder without a successful journal write is not proof.
	if len(h.checkpointed) != 1 || h.checkpointed[0].State != "kept" || h.checkpointed[0].KeptReason != "unverified_item" {
		t.Errorf("P2/447: want one successful kept/unverified_item checkpoint, got %+v", h.checkpointed)
	}
	got, err := ReadJournal(dir)
	if err != nil {
		t.Fatalf("read the real journal after startup undo: %v", err)
	}
	want := it
	want.State, want.KeptReason = "kept", "unverified_item"
	// P2/447,1007,1031: exact whole item list, including its ref and reason.
	// In particular, a nil Undo must NEVER turn this kept item into undone.
	gotItems, gotErr := json.Marshal(got.Items)
	wantItems, wantErr := json.Marshal([]JournalItem{want})
	if gotErr != nil || wantErr != nil {
		t.Fatalf("encode exact journal comparison: actual=%v expected=%v", gotErr, wantErr)
	}
	if string(gotItems) != string(wantItems) {
		t.Errorf("P2/447,1007,1031: kept + nil must survive settlement, never undone; want journal items=%s; got=%s", wantItems, gotItems)
	}
	// P2/447,1031: another writer's unprovable replacement is never restored.
	raw, err := os.ReadFile(live)
	if err != nil || string(raw) != otherWritersContent {
		t.Errorf("P2/447,1031: want unchanged target %q; got %q, error=%v", otherWritersContent, raw, err)
	}

	// Spec 447,568,1007,1031 also require the production leftovers list to
	// contain exactly unverified_item:<ref> for this one item. At the RED
	// base, RecoveryReport has no leftovers and undoItems returns only error;
	// UnverifiedAdditions reports a different category. Do not invent a
	// report field or manufacture the listing in this test. Dispatcher
	// accepted this explicit blocker pending the CA's reporting seam ruling.
	t.Fatal("BLOCKED: recovery named-leftovers reporting not implemented — required by spec-base.md:447,568,1007,1031; want [unverified_item:" + it.Ref + "]; no test-owned formatter is permitted")
}
