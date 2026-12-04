package omnpkg_test

// B5-RM-03 / B5-R5-03 / L-W; CA 78 and 80; commissioned T3/T4.
// Expectations were frozen in the rollback test-plan before authoring.
// Engine tests use a file-creating fixture kind at the ItemKind input edge;
// they do NOT stand in for the separate real-memory or boot-dispatch tests.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const (
	b5RollbackType  = "leftover-fixture"
	b5RollbackRef   = b5RollbackType + ":one"
	b5RollbackPath  = "memories/.import-b5rollback-1.tmp"
	b5RollbackBytes = "CANARY_B5_UNVERIFIED_1094\x00partial\n"
)

// The engine is the unit under test, not this producer. Write really creates
// a file; Undo only lists a discovered file. No fixture deletes it, so any
// removal/overwrite by the engine is observable in the byte assertions.
type b5RollbackDiskKind struct {
	*loopKind
	room        string
	reports     []string
	reportErrs  []error
	undoErr     error
	writes      int
	undos       int
	found       int
	personGuard bool
}

func (k *b5RollbackDiskKind) Write(_ context.Context, _ omnpkg.Host, _ *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	k.writes++
	name := filepath.Join(k.room, filepath.FromSlash(b5RollbackPath))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write([]byte(b5RollbackBytes))
	err = errors.Join(werr, f.Sync(), f.Close())
	return err
}

func (k *b5RollbackDiskKind) Changed(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	// The fixture has no proven additions to remove. The uncertain file is
	// not an owned part and must not manufacture a kept-item decision.
	return false, "", omnpkg.UndoParts{}, nil
}

func (k *b5RollbackDiskKind) Undo(_ context.Context, h omnpkg.Host, _ omnpkg.JournalItem) error {
	k.undos++
	k.personGuard = h.Run().Guard != nil
	_, err := os.Stat(filepath.Join(k.room, filepath.FromSlash(b5RollbackPath)))
	if errors.Is(err, os.ErrNotExist) {
		return k.undoErr // deliberately no rediscovery and no report
	}
	if err != nil {
		return err
	}
	k.found++
	for _, p := range k.reports {
		k.reportErrs = append(k.reportErrs, h.Run().KeepUnverified(p))
	}
	return k.undoErr
}

// Checkpoint is the real journal edge even when a real kind checkpoints
// directly through Host instead of through the loop's callback.
type b5RollbackHost struct {
	*fakeHost
	checkpoint func() error
}

func (h *b5RollbackHost) Checkpoint(*omnpkg.JournalItem) error { return h.checkpoint() }

type b5RollbackDiskRun struct {
	home, dir, room string
	j               omnpkg.JournalFile
	h               *b5RollbackHost
	private         *omnpkg.DirStore
	loop            *omnpkg.ImportLoop
	kind            omnpkg.ItemKind
}

func b5RollbackOpen(t *testing.T, f *b5RollbackDiskRun) {
	t.Helper()
	if f.private != nil {
		require.NoError(t, f.private.Close(), "close the earlier run before reopening")
	}
	var err error
	f.j, err = omnpkg.ReadJournal(f.dir)
	require.NoError(t, err, "fresh disk read, not an in-memory item slice")
	f.private, err = omnpkg.OpenDirStore(filepath.Join(f.dir, omnpkg.StagingPrivateDir))
	require.NoError(t, err)
	h := newFakeHost(t)
	h.HomeDir = f.home
	h.Records["here-w"] = []byte(`{"id":"here-w","name":"Existing owner"}`)
	h.HomeDirs["here-w"] = filepath.Join(f.home, "agents", "here-w")
	h.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpRecover, Mode: "merge", UndoPolicy: f.j.UndoPolicy,
		Private: f.private, Targets: fakeTargets{"agent:w": "here-w"},
		Decisions: map[string]omnpkg.Decision{"agent:w": {Action: omnpkg.ItemActionMerge, TargetID: "here-w"}}}
	f.h = &b5RollbackHost{fakeHost: h}
	f.loop = omnpkg.NewImportLoop(f.h, []omnpkg.ItemKind{f.kind}, nil, f.j.Items, func(items []omnpkg.JournalItem) error {
		f.j.Items = items
		return omnpkg.WriteJournal(f.dir, f.j)
	})
	f.h.checkpoint = func() error {
		f.j.Items = f.loop.Items()
		return omnpkg.WriteJournal(f.dir, f.j)
	}
	f.loop.SetUndoMarks(f.j.UndoMarks, func(marks omnpkg.UndoMarks) error {
		f.j.UndoMarks = marks
		return omnpkg.WriteJournal(f.dir, f.j)
	})
}

func b5RollbackNewDiskRun(t *testing.T, policy string) (*b5RollbackDiskRun, *b5RollbackDiskKind) {
	t.Helper()
	f := &b5RollbackDiskRun{home: t.TempDir(), dir: t.TempDir()}
	f.room = filepath.Join(f.home, "agents", "here-w", ".omnipus")
	var calls []string
	k := &b5RollbackDiskKind{loopKind: &loopKind{info: omnpkg.KindInfo{Type: b5RollbackType,
		WritePhase: 20, PublishPhase: 20}, log: &calls}, room: f.room, reports: []string{b5RollbackPath}}
	f.kind = k
	f.j = omnpkg.JournalFile{Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted,
		UndoPolicy: policy, Mode: "merge", Items: []omnpkg.JournalItem{{Ref: b5RollbackRef, Kind: b5RollbackType,
			Action: omnpkg.ItemActionMerge, State: omnpkg.ItemStatePlanned, Phase: 20, Target: "here-w"}}}
	require.NoError(t, omnpkg.WriteJournal(f.dir, f.j))
	b5RollbackOpen(t, f)
	t.Cleanup(func() { require.NoError(t, f.private.Close()) })
	f.h.Run().Op = omnpkg.RunOpApply
	require.NoError(t, f.loop.RunPhase(context.Background(), 20))
	require.Equal(t, 1, k.writes, "the real loop invoked the file-creating kind")
	b5RollbackFile(t, f.room, b5RollbackPath, b5RollbackBytes)
	return f, k
}

func b5RollbackFile(t *testing.T, room, rel, want string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(room, filepath.FromSlash(rel)))
	require.NoError(t, err, "CA 78 / T4: reported file must still exist: %s", rel)
	require.Equal(t, []byte(want), raw, "CA 78 / T4: file bytes must not change: %s", rel)
}

func b5RollbackUndo(t *testing.T, f *b5RollbackDiskRun, decide bool) []error {
	t.Helper()
	f.h.Run().Op = omnpkg.RunOpUndo
	if f.j.UndoPolicy == omnpkg.UndoPerson && decide {
		require.Empty(t, f.loop.DecidePerson(context.Background()), "real person decide pass")
		require.Equal(t, "", f.loop.Items()[0].KeptReason, "an uncertain file does not keep the item")
	}
	f.j.State, f.j.Items = omnpkg.JournalRollingBack, f.loop.Items()
	require.NoError(t, omnpkg.WriteJournal(f.dir, f.j), "persist undo intent before calling the real loop")
	if f.j.UndoPolicy == omnpkg.UndoPerson {
		return f.loop.UndoPerson(context.Background())
	}
	return f.loop.Undo(context.Background(), func(int) bool { return true })
}

func b5RollbackListing(t *testing.T, f *b5RollbackDiskRun, ref, rel, state string) {
	t.Helper()
	want := []string{"unverified_addition:" + ref + "/" + rel} // CA 78, not the implementation prefix constant
	require.Equal(t, want, f.loop.UnverifiedAdditions(), "exact named room-relative listing")
	j, err := omnpkg.ReadJournal(f.dir)
	require.NoError(t, err)
	require.Len(t, j.Items, 1)
	require.Equal(t, []string{rel}, j.Items[0].Unverified, "real on-disk journal carries the path")
	require.Equal(t, state, j.Items[0].State, "benign leftover must not prevent item completion")
	require.Equal(t, "", j.Items[0].KeptReason, "stray file is not a kept item (CA 78)")
}

func b5RollbackNoCollector(t *testing.T, f *b5RollbackDiskRun) {
	t.Helper()
	before, err := os.ReadFile(filepath.Join(f.dir, omnpkg.JournalName))
	require.NoError(t, err)
	err = f.h.Run().KeepUnverified("memories/outside.tmp")
	require.Equal(t, omnpkg.ErrNoUndoCollector, err, "T3: same RunContext has no collector after Undo returns")
	after, err := os.ReadFile(filepath.Join(f.dir, omnpkg.JournalName))
	require.NoError(t, err)
	require.Equal(t, before, after, "outside call must not change persisted evidence")
}

// T4: actual kind-created file, both undo paths, then TWO independent disk
// reconstructions. This is engine restart coverage, not gateway boot coverage.
func TestB5RollbackRealFileRetainedAcrossTwoJournalStarts(t *testing.T) {
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		t.Run(policy, func(t *testing.T) {
			f, k := b5RollbackNewDiskRun(t, policy)
			require.Empty(t, b5RollbackUndo(t, f, true), "CA 78: benign leftover is a complete engine undo")
			require.Equal(t, []error{nil}, k.reportErrs, "kind called the real collector successfully")
			require.Equal(t, 1, k.undos)
			require.Equal(t, policy == omnpkg.UndoPerson, k.personGuard, "person act pass actually supplied a guard")
			for start := 0; start <= 2; start++ { // immediate, first start, second start
				if start > 0 {
					oldHost, oldLoop := f.h, f.loop
					b5RollbackOpen(t, f)
					require.NotSame(t, oldHost, f.h)
					require.NotSame(t, oldLoop, f.loop)
					require.Empty(t, b5RollbackUndo(t, f, false), "completed item remains complete on start %d", start)
				}
				b5RollbackFile(t, f.room, b5RollbackPath, b5RollbackBytes)
				b5RollbackListing(t, f, b5RollbackRef, b5RollbackPath, omnpkg.ItemStateUndone)
				b5RollbackNoCollector(t, f)
			}
			require.Equal(t, 1, k.undos, "terminal item is not replayed on either start")
		})
	}
}

func TestB5RollbackCollectorRemovedAfterUndo(t *testing.T) {
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		for _, interrupted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/interrupted=%v", policy, interrupted), func(t *testing.T) {
				f, k := b5RollbackNewDiskRun(t, policy)
				boom := errors.New("test interruption after durable unverified report")
				if interrupted {
					k.undoErr = boom
				}
				errs := b5RollbackUndo(t, f, true)
				if interrupted {
					require.Len(t, errs, 1)
					require.ErrorIs(t, errs[0], boom, "the fixture interruption is propagated, not hidden")
				} else {
					require.Empty(t, errs)
				}
				require.Equal(t, []error{nil}, k.reportErrs, "instrument: collector was active inside this undo")
				b5RollbackNoCollector(t, f)
				b5RollbackFile(t, f.room, b5RollbackPath, b5RollbackBytes)
			})
		}
	}
}

// CA 78: the listing is history, not a rescan. A person deletes the tmp
// between calls; a later ACTUAL kind undo sees no file and reports nothing.
func TestB5RollbackListingSurvivesNonRediscovery(t *testing.T) {
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		t.Run(policy, func(t *testing.T) {
			f, k := b5RollbackNewDiskRun(t, policy)
			boom := errors.New("test stop after report, before completion")
			k.undoErr = boom
			errs := b5RollbackUndo(t, f, true)
			require.Len(t, errs, 1)
			require.ErrorIs(t, errs[0], boom)
			b5RollbackListing(t, f, b5RollbackRef, b5RollbackPath, omnpkg.ItemStatePublished)
			b5RollbackFile(t, f.room, b5RollbackPath, b5RollbackBytes)
			b5RollbackNoCollector(t, f)
			// External deletion is explicit fixture input, NOT an engine removal.
			require.NoError(t, os.Remove(filepath.Join(f.room, filepath.FromSlash(b5RollbackPath))))
			for start := 1; start <= 2; start++ {
				b5RollbackOpen(t, f)
				b5RollbackListing(t, f, b5RollbackRef, b5RollbackPath, omnpkg.ItemStatePublished)
				if start == 2 {
					k.undoErr = nil
				}
				errs = b5RollbackUndo(t, f, false)
				wantState := omnpkg.ItemStatePublished
				if start == 1 {
					require.Len(t, errs, 1)
					require.ErrorIs(t, errs[0], boom)
				} else {
					require.Empty(t, errs, "later undo completes without rediscovery")
					wantState = omnpkg.ItemStateUndone
				}
				b5RollbackListing(t, f, b5RollbackRef, b5RollbackPath, wantState)
				b5RollbackNoCollector(t, f)
			}
			require.Equal(t, 3, k.undos, "initial undo plus an actual kind call on both starts")
			require.Equal(t, 1, k.found, "no later undo saw the externally deleted file")
			require.Equal(t, []error{nil}, k.reportErrs, "persisted entry survived without another collector call")
		})
	}
}

func TestB5RollbackRejectsUnsafeListing(t *testing.T) {
	cases := []struct{ name, path string }{
		{"empty", ""}, {"absolute", "/tmp/private.tmp"}, {"traversal", "../private.tmp"},
		{"nested_traversal", "memories/../../private.tmp"}, {"backslash", `memories\private.tmp`},
		{"nul", "memories/a\x00.tmp"}, {"empty_segment", "memories//a.tmp"}, {"dot_segment", "memories/./a.tmp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, k := b5RollbackNewDiskRun(t, omnpkg.UndoAutomatic)
			k.reports = []string{tc.path}
			require.Empty(t, b5RollbackUndo(t, f, true))
			require.Len(t, k.reportErrs, 1)
			require.ErrorIs(t, k.reportErrs[0], omnpkg.ErrUnsafeUnverifiedPath)
			require.Empty(t, f.loop.UnverifiedAdditions(), "invalid path must not enter the list")
			j, err := omnpkg.ReadJournal(f.dir)
			require.NoError(t, err)
			require.Empty(t, j.Items[0].Unverified, "invalid path must not reach disk")
			b5RollbackFile(t, f.room, b5RollbackPath, b5RollbackBytes)
			b5RollbackNoCollector(t, f)
		})
	}
	t.Run("slash_in_ref", func(t *testing.T) {
		f, k := b5RollbackNewDiskRun(t, omnpkg.UndoAutomatic)
		f.j.Items = f.loop.Items()
		f.j.Items[0].Ref = b5RollbackType + ":a/b"
		require.NoError(t, omnpkg.WriteJournal(f.dir, f.j))
		b5RollbackOpen(t, f)
		require.Empty(t, b5RollbackUndo(t, f, true))
		require.Len(t, k.reportErrs, 1)
		require.ErrorIs(t, k.reportErrs[0], omnpkg.ErrUnverifiedRefHasSlash)
		require.Empty(t, f.loop.UnverifiedAdditions(), "CA 80: never build an ambiguous ref/path entry")
		b5RollbackFile(t, f.room, b5RollbackPath, b5RollbackBytes)
		b5RollbackNoCollector(t, f)
	})
}

func TestB5RollbackListCapAndCount(t *testing.T) {
	for _, n := range []int{0, 1, 49, 50, 51} { // CA 80: empty/minimum, cap-1/cap/cap+1
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			all := make([]string, n)
			for i := range all {
				all[i] = fmt.Sprintf("unverified_addition:%s/memories/%03d.tmp", b5RollbackRef, i)
			}
			listed, count := omnpkg.ListLeftovers(all)
			require.Equal(t, n, count, "CA 80: full count, not the truncated length")
			require.Equal(t, all[:min(n, 50)], listed, "public ListLeftovers contract: first 50, empty array for zero")
		})
	}
}

func b5RollbackMemoryRun(t *testing.T, policy string, kind omnpkg.ItemKind) (*b5RollbackDiskRun, string) {
	t.Helper()
	f := &b5RollbackDiskRun{home: t.TempDir(), dir: t.TempDir(), kind: kind}
	if f.kind == nil {
		t.Fatal("BLOCKED: memory kind is not registered, so the real Plan/Undo route cannot reach its KeepUnverified call — required by B5-RM-03 / CA 78; concrete-kind reporting is tested separately")
	}
	require.NotNil(t, f.kind, "registered real memory kind must be reachable")
	f.j = omnpkg.JournalFile{Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted, Mode: "merge", UndoPolicy: policy}
	require.NoError(t, omnpkg.WriteJournal(f.dir, f.j))
	b5RollbackOpen(t, f)
	t.Cleanup(func() { require.NoError(t, f.private.Close()) })
	// Independent B5 M1 note fixture; no BE5 production source was used.
	const path = "omnipus/memory/agent/w/memories/n1.md"
	const note = "---\nid: n1\ntitle: One\ntype: fact\ntags: []\nconfidence: 0.900000\nstatus: active\nsupersedes: \"\"\nauthor: w\nborn_in: \"\"\n---\n\none\n"
	payload := memPayload{path: []byte(note)}
	el := omnpkg.ManifestElement{Type: "agent_memory", Schema: 1, Ref: "agent_memory:agent:w",
		SourceID: "agent:w", Owner: "agent:w", Name: "Memory", Files: []string{path}, Bytes: int64(len(note))}
	f.h.Run().Op = omnpkg.RunOpApply
	plan, err := f.kind.Plan(context.Background(), f.h, []omnpkg.ManifestElement{el}, payload, false)
	if err != nil || len(plan.Items) != 1 {
		t.Fatalf("BLOCKED: memory-kind fixture cannot reach its missing KeepUnverified reporting; Plan not implemented for B5-RM-03 / CA 78: err=%v items=%d", err, len(plan.Items))
	}
	it := plan.Items[0]
	require.NotEmpty(t, it.Identity, "B5-14: real plan mints identity, never an implementation-derived expected value")
	it.OwnerTarget, it.State = "here-w", omnpkg.ItemStateApplying
	f.j.Items = []omnpkg.JournalItem{it}
	require.NoError(t, omnpkg.WriteJournal(f.dir, f.j))
	b5RollbackOpen(t, f)
	f.room = filepath.Join(f.home, "agents", "here-w", ".omnipus")
	rel := "memories/.import-" + it.Identity + "-1.tmp" // B5-14 named crash fixture, not proof of ownership
	require.NoError(t, os.MkdirAll(filepath.Join(f.room, "memories"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(f.room, filepath.FromSlash(rel)), []byte(b5RollbackBytes), 0o600))
	b5RollbackFile(t, f.room, rel, b5RollbackBytes)
	return f, rel
}

// A crash fixture has a real planned tmp, no done entry, and no final link.
func b5RollbackMemoryAssertions(t *testing.T, kind omnpkg.ItemKind) {
	t.Helper()
	for _, policy := range []string{omnpkg.UndoAutomatic, omnpkg.UndoPerson} {
		t.Run(policy, func(t *testing.T) {
			f, rel := b5RollbackMemoryRun(t, policy, kind)
			// Resume the persisted act intent at applying: the fixture models
			// interrupted creation, not a fabricated committed memory footprint.
			errs := b5RollbackUndo(t, f, false)
			b5RollbackFile(t, f.room, rel, b5RollbackBytes)
			if len(errs) != 0 || len(f.loop.UnverifiedAdditions()) == 0 {
				t.Fatalf("BLOCKED: memory kind Undo does not report its uncertain tmp through RunContext.KeepUnverified — required by B5-R5-03 / B5-RM-03 / L-W / CA 78; errors=%v listed=%v", errs, f.loop.UnverifiedAdditions())
			}
			b5RollbackListing(t, f, "agent_memory:agent:w", rel, omnpkg.ItemStateUndone)
			for start := 1; start <= 2; start++ {
				b5RollbackOpen(t, f)
				require.Empty(t, b5RollbackUndo(t, f, false))
				b5RollbackFile(t, f.room, rel, b5RollbackBytes)
				b5RollbackListing(t, f, "agent_memory:agent:w", rel, omnpkg.ItemStateUndone)
				b5RollbackNoCollector(t, f)
			}
		})
	}
}

func TestB5RollbackBootRecoveryListsUnverified_BLOCKED(t *testing.T) {
	t.Fatal("BLOCKED: item-aware start-up recovery dispatch is not implemented on this seam; RecoverImports cannot reopen Host/ItemKind/ImportLoop for version-2 items — required by B5-27 / B5-S-33b / B5-RM-03; two disk-loop reconstructions are not two real gateway boots")
}
