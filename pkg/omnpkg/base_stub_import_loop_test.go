package omnpkg_test

// S9 allocation and phases; S8 W2/W3/W6/W7, U1/U2; BASE DONE item 4.
// Calls the real public loop. Only the Host's persistence/store edges are fake.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type baseGateRun struct {
	h       *baseGateHost
	plan    *omnpkg.ImportPlan
	loop    *omnpkg.ImportLoop
	journal omnpkg.JournalFile
	dir     string
	history []omnpkg.JournalFile
}

func baseGateStage(t *testing.T, h *baseGateHost, sel omnpkg.Selection) (*omnpkg.StagedUpload, omnpkg.PayloadSource) {
	t.Helper()
	file, err := omnpkg.ExportToFile(context.Background(), h, h, sel, t.TempDir(), omnpkg.ExportOptions{})
	require.NoError(t, err)
	raw, err := os.ReadFile(file.Path)
	require.NoError(t, err)
	up, err := omnpkg.StageUpload(context.Background(), bytes.NewReader(raw), t.TempDir(), omnpkg.StageOptions{ContentLength: int64(len(raw)), Ledger: omnpkg.NewDiskLedger(t.TempDir())})
	require.NoError(t, err)
	payload, err := omnpkg.OpenDiskPayload(up.PayloadDir, up.Manifest)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, payload.Close()) })
	return up, payload
}

func baseGatePlanUpload(t *testing.T, h *baseGateHost, up *omnpkg.StagedUpload, payload omnpkg.PayloadSource, preview bool) *omnpkg.ImportPlan {
	t.Helper()
	plan := &omnpkg.ImportPlan{}
	h.Run().Targets = plan
	h.Run().Op = omnpkg.RunOpApply
	if preview {
		h.Run().Op = omnpkg.RunOpPreview
	}
	require.NoError(t, omnpkg.PlanKindsInto(context.Background(), h, plan, nil, up.Manifest.Elements, payload, preview))
	return plan
}

// Persistence adapter: merge one kind checkpoint or persist the engine's whole
// item list. It does not choose phases, classify items, or dispatch any inverse.
func baseGateBind(t *testing.T, h *baseGateHost, plan *omnpkg.ImportPlan, payload omnpkg.PayloadSource) *baseGateRun {
	t.Helper()
	s := &baseGateRun{h: h, plan: plan, dir: t.TempDir(), journal: omnpkg.JournalFile{
		Version: 2, State: omnpkg.JournalStarted, Mode: "new", UndoPolicy: omnpkg.UndoAutomatic, Items: plan.Items,
	}}
	save := func() error {
		if err := omnpkg.WriteJournal(s.dir, s.journal); err != nil {
			return err
		}
		persisted, err := omnpkg.ReadJournal(s.dir)
		if err == nil {
			s.history = append(s.history, persisted)
		}
		return err
	}
	require.NoError(t, save(), "W1 fixture starts with a durable all-planned journal")
	h.persist = func(it *omnpkg.JournalItem) error {
		for i := range s.journal.Items {
			if s.journal.Items[i].Ref == it.Ref && s.journal.Items[i].Phase == it.Phase {
				s.journal.Items[i] = *it
				return save()
			}
		}
		return fmt.Errorf("BASE DONE checkpoint: item not in plan %s/%d", it.Ref, it.Phase)
	}
	s.loop = omnpkg.NewImportLoop(h, nil, payload, plan.Items, func(items []omnpkg.JournalItem) error {
		s.journal.Items = items
		return save()
	})
	return s
}

func baseGatePrepared(t *testing.T, owned bool) *baseGateRun {
	t.Helper()
	h := baseGateWorld(t)
	sel := baseGatePick()
	if !owned {
		sel.Types = []string{}
	}
	up, payload := baseGateStage(t, h, sel)
	plan := baseGatePlanUpload(t, h, up, payload, false)
	s := baseGateBind(t, h, plan, payload)
	// An outside writer owns p before the merge's exclusive creation. It must
	// never get a done receipt, and must survive either undo policy (W5/P4).
	for _, it := range plan.Items {
		if it.Kind == baseGateMerge {
			baseGateSeed(t, h, baseGateMergePart(it, "p"), "person's p")
		}
	}
	return s
}

func baseGateApply(t *testing.T, s *baseGateRun) {
	t.Helper()
	for _, phase := range []int{10, 20, 30, 40, 60} { // S9, not kind-specific dispatch
		require.NoError(t, s.loop.RunPhase(context.Background(), phase), "real RunPhase(%d)", phase)
	}
	for _, it := range s.loop.Items() {
		want := omnpkg.ItemStatePublished
		if it.Kind == baseGatePhase && it.Phase == 30 {
			want = omnpkg.ItemStateWritten
		}
		require.Equal(t, want, it.State, "both phase items must complete: %s/%d", it.Ref, it.Phase)
		if it.Action != omnpkg.ItemActionMerge {
			raw, err := os.ReadFile(baseGateItemPath(s.h, it))
			require.NoError(t, err)
			require.Equal(t, baseGateContent(it), raw, "phase's own persisted fields")
		}
	}
	warnings, causes := s.loop.AfterCommit(context.Background())
	require.Empty(t, warnings)
	require.Empty(t, causes)
	require.Empty(t, s.loop.TakeBaseline(context.Background()), "baseline taken after the real AfterCommit dispatch")
	s.journal.Items, s.journal.State = s.loop.Items(), omnpkg.JournalCommitted
	require.NoError(t, omnpkg.WriteJournal(s.dir, s.journal))
}

func baseGateApplyPhases(t *testing.T) {
	s := baseGatePrepared(t, true)
	baseGateApply(t, s)
	require.Equal(t, []string{
		"write:base_gate_root:project:10", "write:base_gate_dep:helper:10", "write:base_gate_plain:server:10", "write:base_gate_merge:list:10",
		"write:base_gate_owned:project/note:20", "write:base_gate_phase:workflow:30", "write:base_gate_phase:workflow:60",
	}, baseGateEventSubset(s.h.store.events, "write:"), "S9 phase order, including phase 60")
	require.Equal(t, []string{"publish:base_gate_phase:workflow:60"}, baseGatePhasePublishes(s.h.store.events))
	for _, it := range s.loop.Items() {
		if it.Kind == baseGateRoot {
			require.Contains(t, baseGateSortedParts(it.Baseline), baseGatePart(s.h, filepath.Join(baseGateRoom(s.h, it.Target), "initial.txt")), "U2g includes AfterCommit's initialisation")
		}
		if it.Kind == baseGateMerge {
			done, err := s.h.Run().Receipts(&it).Completed()
			require.NoError(t, err)
			require.Equal(t, []string{"q"}, done, "W5 collision p is not import-owned")
		}
	}
	for _, snap := range s.history[:1] {
		require.Len(t, snap.Items, 7, "W1 all six adapters, with two phase items")
		for _, it := range snap.Items {
			require.Equal(t, "planned", it.State)
		}
	}
}

func baseGatePhasePublishes(events []string) []string {
	return baseGateEventSubset(events, "publish:base_gate_phase:")
}

func baseGatePreviewReplace(t *testing.T) {
	h := baseGateWorld(t)
	up, payload := baseGateStage(t, h, baseGatePick())
	beforePrivate, err := h.Run().Private.List("")
	require.NoError(t, err)
	preview := baseGatePlanUpload(t, h, up, payload, true)
	var refs []string
	for _, row := range preview.Rows {
		refs = append(refs, row.Ref)
	}
	require.ElementsMatch(t, []string{"base_gate_root:project", "base_gate_dep:helper", "base_gate_owned:project/note", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}, refs)
	require.Len(t, preview.Items, 7)
	require.Empty(t, baseGateEventSubset(h.store.events, "write:"), "preview cannot write")
	privateNames, err := h.Run().Private.List("")
	require.NoError(t, err)
	require.Equal(t, beforePrivate, privateNames, "preview adds no private files or receipt plans")
	target := omnpkg.JournalItem{Ref: "base_gate_plain:server", Kind: baseGatePlain, Target: "existing-server", Phase: 10}
	baseGateSeed(t, h, target, "person's original")
	h.Run().Decisions = map[string]omnpkg.Decision{target.Ref: {Action: "replace", TargetID: target.Target}}
	before, err := baseGatePartTree(h, h.Home())
	require.NoError(t, err)
	plan := baseGatePlanUpload(t, h, up, payload, false)
	after, err := baseGatePartTree(h, h.Home())
	require.NoError(t, err)
	require.Equal(t, before, after, "replan is read-only on live stores")
	var replacement omnpkg.JournalItem
	for _, it := range plan.Items {
		if it.Ref == target.Ref {
			replacement = it
		}
	}
	require.Equal(t, "replace", replacement.Action)
	require.Equal(t, "existing-server", replacement.Target)
	require.Equal(t, baseGateHash([]byte("person's original")), replacement.TargetRevision)
	require.Empty(t, replacement.Before, "a before-image is taken at write, not inferred during preview")
	s := baseGateBind(t, h, plan, payload)
	require.NoError(t, s.loop.RunPhase(context.Background(), 10))
	var written omnpkg.JournalItem
	for _, it := range s.loop.Items() {
		if it.Ref == target.Ref {
			written = it
		}
	}
	raw, err := os.ReadFile(baseGateItemPath(h, target))
	require.NoError(t, err)
	require.Equal(t, baseGateContent(written), raw)
	original, err := baseGatePrivateRead(h, written.Before)
	require.NoError(t, err)
	require.Equal(t, "person's original", string(original), "W3 exact private before-image")
	require.Empty(t, s.loop.Undo(context.Background(), func(int) bool { return true }))
	restored, err := os.ReadFile(baseGateItemPath(h, target))
	require.NoError(t, err)
	require.Equal(t, "person's original", string(restored), "U1 restore, not deletion or planned content")
}

func baseGateBeginPerson(t *testing.T, s *baseGateRun) {
	t.Helper()
	s.h.Run().Op, s.h.Run().UndoPolicy = omnpkg.RunOpUndo, omnpkg.UndoPerson
	before, err := baseGatePartTree(s.h, s.h.Home())
	require.NoError(t, err)
	require.Empty(t, s.loop.DecidePerson(context.Background()))
	after, err := baseGatePartTree(s.h, s.h.Home())
	require.NoError(t, err)
	require.Equal(t, before, after, "U2 decide pass has no store effects")
	s.journal.State, s.journal.UndoPolicy, s.journal.Items = omnpkg.JournalRollingBack, omnpkg.UndoPerson, s.loop.Items()
	s.journal.UndoMarks = omnpkg.UndoMarks{}
	require.NoError(t, omnpkg.WriteJournal(s.dir, s.journal), "W7 decisions durable before act")
	s.loop.SetUndoMarks(s.journal.UndoMarks, func(marks omnpkg.UndoMarks) error {
		s.journal.UndoMarks = marks
		return omnpkg.WriteJournal(s.dir, s.journal)
	})
}

func baseGatePersonEdited(t *testing.T) {
	s := baseGatePrepared(t, true)
	baseGateApply(t, s)
	initialPath := filepath.Join(baseGateRoom(s.h, "project-imported"), "initial.txt")
	initial, initialErr := os.ReadFile(initialPath)
	require.NoError(t, initialErr, "Oracle: M2-PERSON-KEEP / U2g: AfterCommit's artifact exists before undo")
	require.Equal(t, []byte("initialised by AfterCommit"), initial, "Oracle: M2-PERSON-KEEP / U2g: exact fixture initialisation bytes")
	var child, owner omnpkg.JournalItem
	for _, it := range s.loop.Items() {
		if it.Kind == baseGateOwned {
			child = it
		}
		if it.Kind == baseGateRoot {
			owner = it
		}
	}
	baseGateSeed(t, s.h, child, "person edited this note")
	baseGateBeginPerson(t, s)
	for _, it := range s.loop.Items() {
		if it.Ref == child.Ref || it.Ref == owner.Ref {
			require.Equal(t, "kept", it.State, "edited child and its owner are both kept")
			require.Empty(t, it.Approved, "kept is not authorised for removal")
		}
	}
	require.Empty(t, s.loop.UndoPerson(context.Background()))
	initial, initialErr = os.ReadFile(initialPath)
	require.NoError(t, initialErr, "Oracle: M2-PERSON-KEEP / U2c, CA 71: a kept child prevents cleaning its owner's initialised artifact")
	require.Equal(t, []byte("initialised by AfterCommit"), initial, "Oracle: M2-PERSON-KEEP / U2c,U2g: kept owner's initialised artifact survives byte-for-byte")
	raw, err := os.ReadFile(baseGateItemPath(s.h, child))
	require.NoError(t, err)
	require.Equal(t, "person edited this note", string(raw))
	raw, err = os.ReadFile(baseGateItemPath(s.h, owner))
	require.NoError(t, err)
	require.Equal(t, baseGateContent(owner), raw)
	require.Empty(t, baseGateEventSubset(s.h.store.events, "clean:"), "no cleaner runs for a kept owner")
	for _, it := range s.loop.Items() {
		if it.Ref != owner.Ref && it.Ref != child.Ref {
			require.Equal(t, "undone", it.State, "independent item still undone: %s/%d", it.Ref, it.Phase)
		}
	}
}

func baseGatePersonClean(t *testing.T) {
	s := baseGatePrepared(t, true)
	baseGateApply(t, s)
	initialPath := filepath.Join(baseGateRoom(s.h, "project-imported"), "initial.txt")
	initial, initialErr := os.ReadFile(initialPath)
	require.NoError(t, initialErr, "Oracle: M2-PERSON-REMOVE / U2g: AfterCommit's artifact exists before undo")
	require.Equal(t, []byte("initialised by AfterCommit"), initial, "Oracle: M2-PERSON-REMOVE / U2g: exact fixture initialisation bytes")
	s.h.store.events = nil
	baseGateBeginPerson(t, s)
	require.Empty(t, s.loop.UndoPerson(context.Background()))
	_, removedInitialErr := os.Stat(initialPath)
	require.ErrorIs(t, removedInitialErr, os.ErrNotExist, "Oracle: M2-PERSON-REMOVE / I7,J2,U2g, CA 71/88: guarded cleaner removes AfterCommit's artifact; byte effect before call-order check")
	require.Equal(t, []string{
		"undo:base_gate_phase:workflow:60", "undo:base_gate_phase:workflow:30", "undo:base_gate_owned:project/note:20",
		"undo:base_gate_merge:list:10", "undo:base_gate_plain:server:10", "undo:base_gate_dep:helper:10",
		"clean:base_gate_root:project:project-imported:guard=true", "undo:base_gate_root:project:10",
	}, s.h.store.events, "CA 71: owned items, then guarded cleaner, then owner; reverse phases")
	_, err := os.Stat(baseGateRoom(s.h, "project-imported"))
	require.ErrorIs(t, err, os.ErrNotExist, "M2: cleanup effect, not only call occurrence")
	for _, it := range s.loop.Items() {
		require.Equal(t, "undone", it.State)
	}
	durable, err := omnpkg.ReadJournal(s.dir)
	require.NoError(t, err)
	require.Equal(t, s.loop.Items(), durable.Items)
	require.Equal(t, s.loop.UndoMarks(), durable.UndoMarks, "marks survive a journal reopen")
	require.Empty(t, s.loop.UndoPerson(context.Background()), "W6 inverse is idempotent")
}

func baseGatePersonNoOwned(t *testing.T) {
	s := baseGatePrepared(t, false)
	baseGateApply(t, s)
	initialPath := filepath.Join(baseGateRoom(s.h, "project-imported"), "initial.txt")
	initial, initialErr := os.ReadFile(initialPath)
	require.NoError(t, initialErr, "Oracle: M2-PERSON-NO-OWNED / U2g: AfterCommit initialises the room even with no travelled owned items")
	require.Equal(t, []byte("initialised by AfterCommit"), initial, "Oracle: M2-PERSON-NO-OWNED / U2g: exact fixture initialisation bytes")
	baseGateBeginPerson(t, s)
	require.Empty(t, s.loop.UndoPerson(context.Background()))
	_, removedInitialErr := os.Stat(initialPath)
	require.ErrorIs(t, removedInitialErr, os.ErrNotExist, "Oracle: M2-PERSON-NO-OWNED / I7,J2,U2g: guarded cleaner removes initialisation even without travelled owned items")
	require.Equal(t, []string{"clean:base_gate_root:project:project-imported:guard=true"}, baseGateEventSubset(s.h.store.events, "clean:"), "I7/J2: cleaner still runs with zero travelled owned items")
	_, err := os.Stat(baseGateRoom(s.h, "project-imported"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func baseGateAutomaticNoOwned(t *testing.T) {
	s := baseGatePrepared(t, false)
	baseGateApply(t, s)
	initialPath := filepath.Join(baseGateRoom(s.h, "project-imported"), "initial.txt")
	initial, initialErr := os.ReadFile(initialPath)
	require.NoError(t, initialErr, "Oracle: M2-AUTOMATIC-NO-GUARD / U2g: AfterCommit's artifact exists before undo")
	require.Equal(t, []byte("initialised by AfterCommit"), initial, "Oracle: M2-AUTOMATIC-NO-GUARD / U2g: exact fixture initialisation bytes")
	require.NoError(t, os.WriteFile(initialPath, []byte("person edited this initialisation"), 0o600), "Oracle: M2-AUTOMATIC-NO-GUARD / U1: fixture edits the import-owned artifact after apply")
	s.h.Run().UndoPolicy = omnpkg.UndoAutomatic
	s.journal.State, s.journal.Items = omnpkg.JournalRollingBack, s.loop.Items()
	require.NoError(t, omnpkg.WriteJournal(s.dir, s.journal))
	require.Empty(t, s.loop.Undo(context.Background(), func(int) bool { return true }))
	_, removedInitialErr := os.Stat(initialPath)
	require.ErrorIs(t, removedInitialErr, os.ErrNotExist, "Oracle: M2-AUTOMATIC-NO-GUARD / U1,U2e,I7,J2: guard=false means no automatic-undo guard; edited owned initialisation is removed")
	require.Equal(t, []string{"clean:base_gate_root:project:project-imported:guard=false"}, baseGateEventSubset(s.h.store.events, "clean:"), "U1/J2: automatic undo calls cleaner too, including zero travelled owned items")
	_, err := os.Stat(baseGateRoom(s.h, "project-imported"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
